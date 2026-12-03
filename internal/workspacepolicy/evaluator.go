// Package workspacepolicy evaluates trusted in-memory policy snapshots. It is
// not wired to authentication, storage, service routes, or runtime isolation.
// Callers must authenticate principals and resolve targets before evaluation.
package workspacepolicy

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"agentcommander/internal/authorization"
)

type TargetLevel string

const (
	Workspace  TargetLevel = "workspace"
	Project    TargetLevel = "project"
	Attachment TargetLevel = "attachment"
)

type ProjectMode string

const (
	Inherit  ProjectMode = "inherit"
	Restrict ProjectMode = "restrict"
)

type ProviderMode string

const (
	NoProvider       ProviderMode = "none"
	ProviderRequired ProviderMode = "required"
)

// Snapshot is supplied by a trusted publisher. It is copied before use and is
// never persisted by this package. Revisions must increase on every change to
// policy or other evidence used in a decision.
type Snapshot struct {
	// InstanceID and PolicyEpoch are supplied by the trusted policy owner, not
	// persisted in the snapshot body; the protected envelope stores them.
	InstanceID           string `json:"-"`
	PolicyEpoch          string `json:"-"`
	Revision             uint64
	Principals           []Principal
	Workspaces           []WorkspacePolicy
	Projects             []ProjectPolicy
	Attachments          []RepositoryAttachment
	Operations           []Operation
	Approvals            []Approval
	Runs                 []Run
	Workers              []Worker
	Hosts                []Host
	ProviderCapabilities []ProviderCapability
}

type Principal struct {
	Identity authorization.Principal
	Verified bool
	Active   bool
}

type Grant struct {
	Principal        authorization.Principal
	Operations       []authorization.Operation
	ApprovalRequired bool
}

type WorkspacePolicy struct {
	ID     string
	Grants []Grant
}

// A missing ProjectMember inherits the workspace ceiling. An override may
// explicitly inherit or restrict it. A restriction cannot add an operation
// outside the workspace ceiling.
type ProjectMember struct {
	Principal        authorization.Principal
	Mode             ProjectMode
	Operations       []authorization.Operation
	ApprovalRequired bool
}

type ProjectPolicy struct {
	ID          string
	WorkspaceID string
	Members     []ProjectMember
}

type RepositoryAttachment struct {
	ID               string
	ProjectID        string
	Overrides        []AttachmentOverride
	Identity         RepositoryIdentity
	IdentityVerified bool
}

// An absent override inherits the workspace and project grants. An explicit
// restriction can narrow those grants and can add an approval requirement.
type AttachmentOverride struct {
	Principal        authorization.Principal
	Mode             ProjectMode
	Operations       []authorization.Operation
	ApprovalRequired bool
}

// Provider must be explicit. Required operations name a provider action.
// Result delivery uses a separate registered
// operation from the operation that created the result.
type Operation struct {
	Identity                authorization.Operation
	Target                  TargetLevel
	ApprovalRequired        bool
	Provider                ProviderMode
	ProviderAction          string
	ResultSharing           bool
	RequiresActiveExecution bool
	// HistoryMetadataOnly permits project-scoped run status metadata, without
	// attachment content, for a currently authorized observer.
	HistoryMetadataOnly bool
}

// Approval is trusted evidence, not an approval issuance or consumption API.
// The executing service must atomically reserve any one-use approval.
type Approval struct {
	ID              string
	InstanceID      string
	PolicyEpoch     string
	Principal       authorization.Principal
	Recipient       authorization.Principal
	Execution       authorization.Execution
	Target          authorization.Target
	Operation       authorization.Operation
	ArgumentsDigest authorization.ArgumentDigest
	Revision        uint64
	ExpiresAt       time.Time
	Approved        bool
}

type projectEntry struct {
	workspace string
	members   map[authorization.Principal]projectMember
}

type projectMember struct {
	mode             ProjectMode
	operations       map[authorization.Operation]bool
	approvalRequired bool
}

type workspaceGrant struct {
	operations       map[authorization.Operation]bool
	approvalRequired bool
}

type policySnapshot struct {
	instanceID           string
	policyEpoch          string
	revision             uint64
	principals           map[authorization.Principal]bool
	workspaces           map[string]map[authorization.Principal]workspaceGrant
	projects             map[string]projectEntry
	attachments          map[string]string
	attachmentOverrides  map[string]map[authorization.Principal]projectMember
	attachmentIdentities map[string]RepositoryIdentity
	providerCapabilities map[providerCapabilityKey]ProviderCapability
	operations           map[authorization.Operation]Operation
	approvals            map[string]Approval
	runs                 map[string]runEntry
	workers              map[string]workerEntry
	hosts                map[string]bool
}

// evaluator publishes immutable policy snapshots. Publication order must follow
// the authoritative policy source; this type refuses an older revision.
type evaluator struct {
	mu      sync.Mutex
	current atomic.Pointer[policySnapshot]
}

func newEvaluator(snapshot Snapshot) (*evaluator, error) {
	e := &evaluator{}
	if err := e.replace(snapshot); err != nil {
		return nil, err
	}
	return e, nil
}

// replace validates and defensively copies a complete new snapshot.
func (e *evaluator) replace(input Snapshot) error {
	next, err := compile(input)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if current := e.current.Load(); current != nil && next.revision <= current.revision {
		return authorization.ErrStaleRevision
	}
	e.current.Store(next)
	return nil
}

func compile(input Snapshot) (*policySnapshot, error) {
	if input.Revision == 0 || !validPolicyInstance(input.InstanceID) || !validPolicyInstance(input.PolicyEpoch) {
		return nil, errors.New("policy instance, epoch and revision are required")
	}
	s := &policySnapshot{
		instanceID: input.InstanceID, policyEpoch: input.PolicyEpoch, revision: input.Revision,
		principals: make(map[authorization.Principal]bool),
		workspaces: make(map[string]map[authorization.Principal]workspaceGrant),
		projects:   make(map[string]projectEntry), attachments: make(map[string]string),
		attachmentOverrides:  make(map[string]map[authorization.Principal]projectMember),
		attachmentIdentities: make(map[string]RepositoryIdentity),
		providerCapabilities: make(map[providerCapabilityKey]ProviderCapability),
		operations:           make(map[authorization.Operation]Operation), approvals: make(map[string]Approval),
		runs: make(map[string]runEntry), workers: make(map[string]workerEntry),
		hosts: make(map[string]bool),
	}
	for _, p := range input.Principals {
		if p.Identity.Kind == "" || p.Identity.ID == "" {
			return nil, errors.New("invalid principal")
		}
		if _, ok := s.principals[p.Identity]; ok {
			return nil, errors.New("duplicate principal")
		}
		s.principals[p.Identity] = p.Verified && p.Active
	}
	for _, host := range input.Hosts {
		if host.ID == "" || strings.TrimSpace(host.ID) != host.ID || strings.ContainsFunc(host.ID, unicode.IsControl) {
			return nil, errors.New("invalid host ID")
		}
		if _, exists := s.hosts[host.ID]; exists {
			return nil, errors.New("duplicate host")
		}
		s.hosts[host.ID] = host.Verified && host.Available
	}
	versions := make(map[string]bool)
	for _, op := range input.Operations {
		if op.Identity.ID == "" || op.Identity.Version < 1 || op.Identity.Action == "" ||
			(op.Target != Workspace && op.Target != Project && op.Target != Attachment) ||
			(op.Provider != NoProvider && op.Provider != ProviderRequired) ||
			(op.Provider == ProviderRequired && !validProviderValue(op.ProviderAction)) ||
			(op.Provider == NoProvider && op.ProviderAction != "") ||
			(op.HistoryMetadataOnly && (op.Target != Project || op.RequiresActiveExecution || op.ResultSharing)) {
			return nil, errors.New("invalid operation")
		}
		key := fmt.Sprintf("%s\x00%d", op.Identity.ID, op.Identity.Version)
		if versions[key] {
			return nil, errors.New("duplicate operation version")
		}
		versions[key] = true
		s.operations[op.Identity] = op
	}
	for _, workspace := range input.Workspaces {
		if workspace.ID == "" {
			return nil, errors.New("workspace ID is required")
		}
		if _, ok := s.workspaces[workspace.ID]; ok {
			return nil, errors.New("duplicate workspace")
		}
		grants := make(map[authorization.Principal]workspaceGrant)
		for _, grant := range workspace.Grants {
			if _, ok := grants[grant.Principal]; ok {
				return nil, errors.New("duplicate workspace grant")
			}
			grants[grant.Principal] = workspaceGrant{operations: operationSet(grant.Operations), approvalRequired: grant.ApprovalRequired}
		}
		s.workspaces[workspace.ID] = grants
	}
	for _, project := range input.Projects {
		if project.ID == "" || s.workspaces[project.WorkspaceID] == nil {
			return nil, errors.New("project has no known workspace")
		}
		if _, ok := s.projects[project.ID]; ok {
			return nil, errors.New("duplicate project")
		}
		entry := projectEntry{workspace: project.WorkspaceID, members: make(map[authorization.Principal]projectMember)}
		for _, member := range project.Members {
			if member.Mode != Inherit && member.Mode != Restrict {
				return nil, errors.New("invalid project membership mode")
			}
			if member.Mode == Inherit && len(member.Operations) != 0 {
				return nil, errors.New("inherited membership cannot contain restrictions")
			}
			if _, ok := entry.members[member.Principal]; ok {
				return nil, errors.New("duplicate project member")
			}
			entry.members[member.Principal] = projectMember{mode: member.Mode, operations: operationSet(member.Operations), approvalRequired: member.ApprovalRequired}
		}
		s.projects[project.ID] = entry
	}
	for _, attachment := range input.Attachments {
		if attachment.ID == "" {
			return nil, errors.New("attachment ID is required")
		}
		if _, ok := s.projects[attachment.ProjectID]; !ok {
			return nil, errors.New("attachment has no known project")
		}
		if _, ok := s.attachments[attachment.ID]; ok {
			return nil, errors.New("duplicate attachment")
		}
		s.attachments[attachment.ID] = attachment.ProjectID
		if attachment.IdentityVerified {
			if !validRepositoryIdentity(attachment.Identity) {
				return nil, errors.New("invalid verified repository identity")
			}
			s.attachmentIdentities[attachment.ID] = attachment.Identity
		}
		overrides := make(map[authorization.Principal]projectMember)
		for _, override := range attachment.Overrides {
			if override.Mode != Inherit && override.Mode != Restrict {
				return nil, errors.New("invalid attachment override mode")
			}
			if override.Mode == Inherit && len(override.Operations) != 0 {
				return nil, errors.New("inherited attachment cannot contain restrictions")
			}
			if _, ok := overrides[override.Principal]; ok {
				return nil, errors.New("duplicate attachment override")
			}
			overrides[override.Principal] = projectMember{mode: override.Mode, operations: operationSet(override.Operations), approvalRequired: override.ApprovalRequired}
		}
		s.attachmentOverrides[attachment.ID] = overrides
	}
	for _, capability := range input.ProviderCapabilities {
		if !validProviderValue(capability.Principal.Kind) || !validProviderValue(capability.Principal.ID) ||
			!validRepositoryIdentity(capability.Identity) || !validProviderValue(capability.Action) {
			return nil, errors.New("invalid provider capability")
		}
		key := providerCapabilityKey{principal: capability.Principal, identity: capability.Identity, action: capability.Action}
		if _, exists := s.providerCapabilities[key]; exists {
			return nil, errors.New("duplicate provider capability")
		}
		s.providerCapabilities[key] = capability
	}
	for _, approval := range input.Approvals {
		if approval.ID == "" {
			return nil, errors.New("approval ID is required")
		}
		if _, ok := s.approvals[approval.ID]; ok {
			return nil, errors.New("duplicate approval")
		}
		if !canonicalScope(approval.Execution.RequestedScope) {
			return nil, errors.New("approval scope must be sorted and unique")
		}
		approval.Execution.RequestedScope = cloneScope(approval.Execution.RequestedScope)
		s.approvals[approval.ID] = approval
	}
	if err := compileExecutions(s, input.Runs, input.Workers); err != nil {
		return nil, err
	}
	return s, nil
}

func operationSet(operations []authorization.Operation) map[authorization.Operation]bool {
	set := make(map[authorization.Operation]bool, len(operations))
	for _, op := range operations {
		set[op] = true
	}
	return set
}

type evaluatorFunc func(context.Context, authorization.Request) (authorization.Decision, error)

func (f evaluatorFunc) Evaluate(ctx context.Context, request authorization.Request) (authorization.Decision, error) {
	return f(ctx, request)
}

// evaluateRequest refuses a decision if its snapshot changes before the final check.
// Policy can change immediately after that check. The operation caller must
// reauthorize atomically at execution and again at result delivery.
func (e *evaluator) evaluateRequest(ctx context.Context, request authorization.Request) (authorization.Decision, error) {
	if e == nil {
		return authorization.Decision{Outcome: authorization.Deny}, authorization.ErrUnavailable
	}
	snapshot := e.current.Load()
	decision, err := authorization.Evaluate(ctx, evaluatorFunc(e.evaluate), request)
	if err != nil {
		return decision, err
	}
	if e.current.Load() != snapshot {
		return authorization.Decision{Outcome: authorization.Deny}, authorization.ErrStaleRevision
	}
	return decision, nil
}

func (e *evaluator) evaluate(_ context.Context, request authorization.Request) (authorization.Decision, error) {
	s := e.current.Load()
	if s == nil {
		return authorization.Decision{Outcome: authorization.Deny}, authorization.ErrUnavailable
	}
	if request.InstanceID != s.instanceID || request.PolicyEpoch != s.policyEpoch {
		return authorization.Decision{Outcome: authorization.Deny}, authorization.ErrInvalidRequest
	}
	revision := strconv.FormatUint(s.revision, 10)
	deny := authorization.Decision{Outcome: authorization.Deny, Revision: revision, InstanceID: s.instanceID, PolicyEpoch: s.policyEpoch}
	if request.ExpectedRevision != "" && request.ExpectedRevision != revision {
		return deny, authorization.ErrStaleRevision
	}
	if request.Recipient != (authorization.Principal{}) || !canonicalScope(request.Execution.RequestedScope) {
		return deny, nil
	}
	op, ok := s.operations[request.Operation]
	if !ok || op.ResultSharing || !s.principals[request.Principal] {
		return deny, nil
	}
	grants, ok := s.workspaces[request.Target.WorkspaceID]
	grant := grants[request.Principal]
	if !ok || !grant.operations[request.Operation] {
		return deny, nil
	}
	approvalRequired := op.ApprovalRequired || grant.approvalRequired
	if op.Target == Workspace {
		if request.Target.ProjectID != "" || request.Target.AttachmentID != "" {
			return deny, nil
		}
	} else {
		project, found := s.projects[request.Target.ProjectID]
		if !found || project.workspace != request.Target.WorkspaceID {
			return deny, nil
		}
		member := project.members[request.Principal]
		if member.mode == Restrict && !member.operations[request.Operation] {
			return deny, nil
		}
		approvalRequired = approvalRequired || member.approvalRequired
		if op.Target == Project && request.Target.AttachmentID != "" {
			return deny, nil
		}
		if op.Target == Attachment && (request.Target.AttachmentID == "" || s.attachments[request.Target.AttachmentID] != request.Target.ProjectID) {
			return deny, nil
		}
	}
	if !s.permitsExecution(request, op) {
		return deny, nil
	}
	allowed, attachmentApproval := s.permitsAttachments(request, op)
	if !allowed {
		return deny, nil
	}
	if op.Provider == ProviderRequired && !s.permitsProvider(request, op) {
		return deny, nil
	}
	approvalRequired = approvalRequired || attachmentApproval
	if approvalRequired || request.ApprovalID != "" {
		if request.ApprovalID == "" {
			return authorization.Decision{Outcome: authorization.ApprovalRequired, Revision: revision, InstanceID: s.instanceID, PolicyEpoch: s.policyEpoch}, nil
		}
		approval, found := s.approvals[request.ApprovalID]
		if !found || !approval.Approved || approval.Revision != s.revision || approval.InstanceID != request.InstanceID || approval.PolicyEpoch != request.PolicyEpoch || !time.Now().Before(approval.ExpiresAt) ||
			approval.Principal != request.Principal || approval.Recipient != request.Recipient || approval.Target != request.Target || approval.Operation != request.Operation || approval.ArgumentsDigest != request.ArgumentsDigest || !sameExecution(approval.Execution, request.Execution) {
			return deny, nil
		}
	}
	return authorization.Decision{Outcome: authorization.Allow, Revision: revision, InstanceID: s.instanceID, PolicyEpoch: s.policyEpoch}, nil
}
