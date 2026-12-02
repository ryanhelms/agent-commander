package workspacepolicy

import (
	"errors"
	"slices"

	"agentcommander/internal/authorization"
)

// AttachmentPermission records operations frozen for one project attachment.
type AttachmentPermission struct {
	AttachmentID string
	Operations   []authorization.Operation
}

// ExecutionScope is a frozen set, not a grant. Attachments must be non-nil:
// the publisher resolves an omitted launch selection before publishing it,
// while a non-nil empty slice records an explicit selection of none.
type ExecutionScope struct {
	Operations  []authorization.Operation
	Attachments []AttachmentPermission
}

// Host status comes from the trusted snapshot publisher. This evaluator does
// not probe or authenticate hosts.
type Host struct {
	ID        string
	Verified  bool
	Available bool
}

type Run struct {
	ID            string
	WorkspaceID   string
	ProjectID     string
	Principal     authorization.Principal
	HostID        string
	CoordinatorID string
	Active        bool
	Scope         ExecutionScope
}

type Worker struct {
	ID       string
	RunID    string
	ParentID string
	HostID   string
	Active   bool
	Scope    ExecutionScope
}

type frozenScope struct {
	operations  map[authorization.Operation]bool
	attachments map[string]map[authorization.Operation]bool
}

type runEntry struct {
	workspace, project, host, coordinator string
	principal                             authorization.Principal
	active                                bool
	scope                                 frozenScope
}

type workerEntry struct {
	run, parent, host string
	active            bool
	scope             frozenScope
}

// RequestedScope uses attachment IDs only and must be sorted and unique.
// The caller normalizes it before evaluation; nil and empty remain distinct.
func canonicalScope(scope []string) bool {
	for i, id := range scope {
		if id == "" || (i > 0 && scope[i-1] >= id) {
			return false
		}
	}
	return true
}

func cloneScope(scope []string) []string {
	if scope == nil {
		return nil
	}
	return append(make([]string, 0, len(scope)), scope...)
}

func sameExecution(a, b authorization.Execution) bool {
	return a.Actor == b.Actor && a.HostID == b.HostID && a.RunID == b.RunID && a.WorkerID == b.WorkerID &&
		(a.RequestedScope == nil) == (b.RequestedScope == nil) && slices.Equal(a.RequestedScope, b.RequestedScope)
}

func compileScope(s *policySnapshot, project string, input ExecutionScope) (frozenScope, error) {
	if input.Attachments == nil {
		return frozenScope{}, errors.New("frozen attachment selection is unresolved")
	}
	scope := frozenScope{operations: operationSet(input.Operations), attachments: make(map[string]map[authorization.Operation]bool)}
	for op := range scope.operations {
		if registered, ok := s.operations[op]; !ok || registered.Target != Project {
			return frozenScope{}, errors.New("invalid project operation in execution scope")
		}
	}
	for _, permission := range input.Attachments {
		if s.attachments[permission.AttachmentID] != project {
			return frozenScope{}, errors.New("execution attachment belongs to another project")
		}
		if _, ok := scope.attachments[permission.AttachmentID]; ok {
			return frozenScope{}, errors.New("duplicate execution attachment")
		}
		operations := operationSet(permission.Operations)
		for op := range operations {
			if registered, ok := s.operations[op]; !ok || registered.Target == Workspace {
				return frozenScope{}, errors.New("invalid attachment operation in execution scope")
			}
		}
		scope.attachments[permission.AttachmentID] = operations
	}
	return scope, nil
}

func scopeSubset(child, parent frozenScope) bool {
	for op := range child.operations {
		if !parent.operations[op] {
			return false
		}
	}
	for attachment, operations := range child.attachments {
		parentOperations, ok := parent.attachments[attachment]
		if !ok {
			return false
		}
		for op := range operations {
			if !parentOperations[op] {
				return false
			}
		}
	}
	return true
}

func compileExecutions(s *policySnapshot, runs []Run, workers []Worker) error {
	for _, run := range runs {
		project, ok := s.projects[run.ProjectID]
		if run.ID == "" || !ok || project.workspace != run.WorkspaceID || run.Principal.Kind == "" || run.Principal.ID == "" {
			return errors.New("run has invalid identity or project")
		}
		if _, ok := s.runs[run.ID]; ok {
			return errors.New("duplicate run")
		}
		scope, err := compileScope(s, run.ProjectID, run.Scope)
		if err != nil {
			return err
		}
		s.runs[run.ID] = runEntry{workspace: run.WorkspaceID, project: run.ProjectID, principal: run.Principal,
			host: run.HostID, coordinator: run.CoordinatorID, active: run.Active, scope: scope}
	}
	for _, worker := range workers {
		run, ok := s.runs[worker.RunID]
		if worker.ID == "" || !ok {
			return errors.New("worker has invalid identity or run")
		}
		if _, ok := s.workers[worker.ID]; ok {
			return errors.New("duplicate worker")
		}
		scope, err := compileScope(s, run.project, worker.Scope)
		if err != nil {
			return err
		}
		if !scopeSubset(scope, run.scope) {
			return errors.New("worker scope exceeds run scope")
		}
		s.workers[worker.ID] = workerEntry{run: worker.RunID, parent: worker.ParentID, host: worker.HostID, active: worker.Active, scope: scope}
	}
	for id, worker := range s.workers {
		run := s.runs[worker.run]
		seen := map[string]bool{}
		currentID := id
		for {
			if seen[currentID] {
				return errors.New("worker parent cycle")
			}
			seen[currentID] = true
			current := s.workers[currentID]
			if current.parent == "" {
				if currentID != run.coordinator {
					return errors.New("worker ancestry does not reach coordinator")
				}
				break
			}
			parent, ok := s.workers[current.parent]
			if !ok || parent.run != worker.run {
				return errors.New("worker parent belongs to another run")
			}
			if !scopeSubset(current.scope, parent.scope) {
				return errors.New("worker scope exceeds parent scope")
			}
			currentID = current.parent
		}
	}
	for id, run := range s.runs {
		coordinator, ok := s.workers[run.coordinator]
		if run.active && (!ok || coordinator.run != id || coordinator.parent != "") {
			return errors.New("active run has no coordinator")
		}
	}
	return nil
}

func (s *policySnapshot) permitsExecution(request authorization.Request, op Operation) bool {
	execution := request.Execution
	if execution.RunID == "" {
		return !op.RequiresActiveExecution && execution.HostID == "" && execution.WorkerID == "" && execution.RequestedScope == nil
	}
	run, ok := s.runs[execution.RunID]
	if !ok || request.Target.WorkspaceID != run.workspace || request.Target.ProjectID != run.project {
		return false
	}
	if execution.Actor.Kind == "worker" && run.principal != request.Principal {
		return false
	}
	selected := run.scope
	var worker workerEntry
	if execution.WorkerID != "" {
		worker, ok = s.workers[execution.WorkerID]
		if !ok || worker.run != execution.RunID || (execution.HostID != "" && execution.HostID != worker.host) {
			return false
		}
		selected = worker.scope
	} else if execution.HostID != "" && execution.HostID != run.host {
		return false
	}
	if !op.RequiresActiveExecution {
		// The caller must ensure a metadata-only operation never returns
		// attachment content. Artifact provenance is not modeled yet.
		return op.HistoryMetadataOnly && request.Target.AttachmentID == "" && len(execution.RequestedScope) == 0
	}
	coordinator, present := s.workers[run.coordinator]
	if !run.active || !present || !coordinator.active || run.principal != request.Principal ||
		!s.hosts[run.host] || !s.hosts[coordinator.host] || run.host != coordinator.host {
		return false
	}
	if execution.WorkerID != "" {
		if !s.hosts[worker.host] {
			return false
		}
		current := worker
		for {
			if !current.active {
				return false
			}
			if current.parent == "" {
				break
			}
			current = s.workers[current.parent]
		}
	} else {
		selected = coordinator.scope
	}
	if op.Target == Workspace {
		return false
	}
	if op.Target == Project && !selected.operations[request.Operation] {
		return false
	}
	if op.Target == Attachment {
		if !selected.attachments[request.Target.AttachmentID][request.Operation] {
			return false
		}
		if execution.RequestedScope != nil && !slices.Contains(execution.RequestedScope, request.Target.AttachmentID) {
			return false
		}
	}
	if execution.RequestedScope == nil {
		if op.Target == Attachment {
			return true
		}
		for _, operations := range selected.attachments {
			if !operations[request.Operation] {
				return false
			}
		}
		return true
	}
	for _, attachment := range execution.RequestedScope {
		if !selected.attachments[attachment][request.Operation] {
			return false
		}
	}
	return true
}

// permitsAttachments applies current attachment restrictions to every
// attachment selected by the operation. Frozen execution scope is checked
// separately and can never grant access on its own.
func (s *policySnapshot) permitsAttachments(request authorization.Request, op Operation) (bool, bool) {
	attachments := s.selectedAttachments(request, op)
	approvalRequired := false
	for _, id := range attachments {
		if s.attachments[id] != request.Target.ProjectID {
			return false, false
		}
		override := s.attachmentOverrides[id][request.Principal]
		if override.mode == Restrict && !override.operations[request.Operation] {
			return false, false
		}
		approvalRequired = approvalRequired || override.approvalRequired
	}
	return true, approvalRequired
}

func (s *policySnapshot) selectedAttachments(request authorization.Request, op Operation) []string {
	attachments := request.Execution.RequestedScope
	if attachments == nil {
		if op.Target == Attachment {
			attachments = []string{request.Target.AttachmentID}
		} else if op.RequiresActiveExecution && request.Execution.RunID != "" {
			run := s.runs[request.Execution.RunID]
			selected := s.workers[run.coordinator].scope
			if request.Execution.WorkerID != "" {
				selected = s.workers[request.Execution.WorkerID].scope
			}
			for id := range selected.attachments {
				attachments = append(attachments, id)
			}
		}
	}
	return attachments
}
