package service

import (
	"net/http"
	"regexp"
	"slices"
	"time"

	"agentcommander/internal/hosted"
)

const networkOperationLimit = 256

var networkOperationSourceID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// networkOperation is the private cockpit's bounded view of the device's
// receipt. It carries no recipient details, credentials, or operation payload.
type networkOperation struct {
	OperationID string    `json:"operation_id"`
	WorkerID    string    `json:"worker_id"`
	State       string    `json:"state"`
	ObservedAt  time.Time `json:"observed_at"`
}

type networkOperationUpdate struct {
	RunID    string `json:"run_id"`
	SourceID string `json:"source_id"`
	networkOperation
}

// Source IDs are persistently bound to each retained public ID, but never
// included in Run or returned on any workspace wire.
type networkOperationSource struct {
	First     string
	Ambiguous bool `json:",omitempty"`
}

func (n networkOperation) scopeKey(runID string) string {
	return digest(runID + "\x00" + n.WorkerID + "\x00" + n.OperationID)
}

func (s *service) recordNetworkOperation(req *http.Request, actor string) (outcome, error) {
	if actor != "" || hosted.From(req.Context()) != nil {
		return outcome{}, denied()
	}
	var update networkOperationUpdate
	if err := decode(req, &update); err != nil {
		return outcome{}, err
	}
	if !networkCommanderID.MatchString(update.OperationID) ||
		!networkOperationSourceID.MatchString(update.SourceID) || update.ObservedAt.IsZero() ||
		update.ObservedAt.After(time.Now().Add(time.Minute)) {
		return outcome{}, bad("invalid network operation ID, source ID, or observation time")
	}
	switch update.State {
	case "queued", "processing", "completed", "failed", "cancelled", "delivery_unknown":
	default:
		return outcome{}, bad("invalid network operation state")
	}

	run, worker := s.worker(update.WorkerID)
	if run == nil || run.ID != update.RunID || run.CoordinatorID != worker.ID ||
		worker.Role != "coordinator" || worker.Host != "" && worker.Host != "localhost" {
		return outcome{}, denied()
	}
	// The relay can settle its work after the originating coordinator has exited.
	update.ObservedAt = update.ObservedAt.UTC()
	if !s.reconcileNetworkOperation(run, update) {
		return read(struct{}{}), nil
	}
	return changed(struct{}{}), nil
}

func (s *service) reconcileNetworkOperation(run *Run, update networkOperationUpdate) bool {
	next := update.networkOperation
	key := next.scopeKey(run.ID)
	source := s.state.NetworkOperationSources[key]
	previousSource := source
	if source.First == "" {
		source.First = update.SourceID
	} else if source.First != update.SourceID {
		source.Ambiguous = true
	}

	at := slices.IndexFunc(run.NetworkOperations, func(previous networkOperation) bool {
		return previous.WorkerID == next.WorkerID && previous.OperationID == next.OperationID
	})
	switch {
	case at >= 0:
		previous := run.NetworkOperations[at]
		if !next.ObservedAt.After(previous.ObservedAt) {
			if source == previousSource {
				return false
			}
			next = previous
		}
	case len(run.NetworkOperations) == networkOperationLimit:
		at = 0
		for i := 1; i < len(run.NetworkOperations); i++ {
			if run.NetworkOperations[i].ObservedAt.Before(run.NetworkOperations[at].ObservedAt) {
				at = i
			}
		}
		oldest := run.NetworkOperations[at]
		if !next.ObservedAt.After(oldest.ObservedAt) {
			return false
		}
		delete(s.state.NetworkOperationSources, oldest.scopeKey(run.ID))
	}
	if source.Ambiguous {
		next.State = "delivery_unknown"
	}
	if at >= 0 {
		run.NetworkOperations[at] = next
	} else {
		run.NetworkOperations = append(run.NetworkOperations, next)
	}
	if s.state.NetworkOperationSources == nil {
		s.state.NetworkOperationSources = make(map[string]networkOperationSource)
	}
	s.state.NetworkOperationSources[key] = source
	return true
}

func (r *Run) withNetworkOperationAccess(owner bool) *Run {
	if owner || len(r.NetworkOperations) == 0 {
		return r
	}
	sanitized := *r
	sanitized.NetworkOperations = nil
	return &sanitized
}
