package service

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	"agentcommander/internal/pluginstate"
	pluginapi "agentcommander/plugin-api"
)

const (
	networkPluginID       = "commander.network"
	networkOperationLimit = 64
)

var (
	networkOperationSourceID = regexp.MustCompile(`^[0-9a-f]{64}$`)
	networkReceiptID         = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type networkOperationReceipt struct {
	ID          string    `json:"receipt_id"`
	State       string    `json:"state"`
	HandoffID   string    `json:"handoff_id,omitempty"`
	DeliveredAt time.Time `json:"delivered_at,omitzero"`
	AcceptedAt  time.Time `json:"accepted_at,omitzero"`
	VerifiedAt  time.Time `json:"verified_at,omitzero"`
}

type networkOperation struct {
	RunID       string                    `json:"run_id"`
	WorkerID    string                    `json:"worker_id"`
	OperationID string                    `json:"operation_id"`
	SubmittedAt time.Time                 `json:"submitted_at"`
	ObservedAt  time.Time                 `json:"observed_at"`
	State       string                    `json:"state"`
	Receipts    []networkOperationReceipt `json:"receipts"`
}

type networkOperationUpdate struct {
	networkOperation
	SourceID string `json:"source_id"`
}

type networkOperationState struct {
	Operations []networkOperationUpdate `json:"operations"`
}

func (op networkOperation) matches(other networkOperation) bool {
	return op.RunID == other.RunID && op.WorkerID == other.WorkerID && op.OperationID == other.OperationID
}

func (op networkOperationUpdate) validShape() bool {
	if !networkCommanderID.MatchString(op.RunID) || !networkCommanderID.MatchString(op.WorkerID) ||
		!networkCommanderID.MatchString(op.OperationID) || !networkOperationSourceID.MatchString(op.SourceID) ||
		op.SubmittedAt.IsZero() || op.ObservedAt.Before(op.SubmittedAt) ||
		len(op.Receipts) == 0 || len(op.Receipts) > 32 {
		return false
	}
	seen := make(map[string]bool, len(op.Receipts))
	for _, r := range op.Receipts {
		if !networkReceiptID.MatchString(r.ID) || seen[r.ID] || !r.valid() {
			return false
		}
		seen[r.ID] = true
	}
	return op.State == aggregateNetworkReceipts(op.Receipts)
}

// Keep precedence in sync with the sender's aggregateCoordinatorReceipts.
func aggregateNetworkReceipts(receipts []networkOperationReceipt) string {
	queued, processing, completed, failed, revoked := false, false, false, false, false
	for _, receipt := range receipts {
		switch receipt.State {
		case "pending":
			queued = true
		case "processing":
			processing = true
		case "completed":
			completed = true
		case "revoked":
			revoked = true
		case "declined", "denied", "expired", "rejected":
			failed = true
		default:
			return "delivery_unknown"
		}
	}
	switch {
	case processing:
		return "processing"
	case queued:
		return "queued"
	case failed || revoked && completed:
		return "failed"
	case revoked:
		return "cancelled"
	case completed:
		return "completed"
	default:
		return "delivery_unknown"
	}
}

func (r networkOperationReceipt) valid() bool {
	switch r.State {
	case "pending", "processing", "completed", "declined", "denied", "expired", "revoked", "rejected", "delivery_unknown":
	default:
		return false
	}
	if r.HandoffID == "" {
		return r.DeliveredAt.IsZero() && r.AcceptedAt.IsZero() && r.VerifiedAt.IsZero()
	}
	return r.State == "completed" && networkReceiptID.MatchString(r.HandoffID) && !r.DeliveredAt.IsZero() &&
		(r.AcceptedAt.IsZero() || !r.AcceptedAt.Before(r.DeliveredAt)) &&
		(r.VerifiedAt.IsZero() || !r.AcceptedAt.IsZero() && !r.VerifiedAt.Before(r.AcceptedAt))
}

func (r networkOperationReceipt) preserves(previous networkOperationReceipt) bool {
	switch previous.State {
	case "completed", "declined", "denied", "expired", "revoked", "rejected":
		if r.State != previous.State {
			return false
		}
	}
	return (previous.HandoffID == "" || previous.HandoffID == r.HandoffID) &&
		(previous.DeliveredAt.IsZero() || previous.DeliveredAt.Equal(r.DeliveredAt)) &&
		(previous.AcceptedAt.IsZero() || previous.AcceptedAt.Equal(r.AcceptedAt)) &&
		(previous.VerifiedAt.IsZero() || previous.VerifiedAt.Equal(r.VerifiedAt))
}

// The cache retains only the newest submitted operations across local runs.
// The source and frozen receipt set fence a scoped ID from another enrollment.
func (state *networkOperationState) merge(update networkOperationUpdate) (bool, error) {
	index := slices.IndexFunc(state.Operations, func(op networkOperationUpdate) bool {
		return update.matches(op.networkOperation)
	})
	if index >= 0 {
		prev := state.Operations[index]
		if prev.SourceID != update.SourceID || !prev.SubmittedAt.Equal(update.SubmittedAt) ||
			len(prev.Receipts) != len(update.Receipts) {
			return false, &apiError{http.StatusConflict, "network operation binding changed"}
		}
		for i, receipt := range prev.Receipts {
			if update.Receipts[i].ID != receipt.ID {
				return false, &apiError{http.StatusConflict, "network operation receipt identity changed"}
			}
		}
		if !update.ObservedAt.After(prev.ObservedAt) {
			return false, nil
		}
		switch prev.State {
		case "completed", "failed", "cancelled":
			if update.State != prev.State {
				return false, &apiError{http.StatusConflict, "network operation terminal state changed"}
			}
		}
		for i, receipt := range prev.Receipts {
			if !update.Receipts[i].preserves(receipt) {
				return false, &apiError{http.StatusConflict, "network operation terminal evidence changed"}
			}
		}
		state.Operations[index] = update
		return true, nil
	}

	index, _ = slices.BinarySearchFunc(state.Operations, update, compareNetworkOperations)
	if index >= networkOperationLimit {
		return false, nil
	}
	state.Operations = slices.Insert(state.Operations, index, update)
	if len(state.Operations) > networkOperationLimit {
		state.Operations = slices.Delete(state.Operations, networkOperationLimit, len(state.Operations))
	}
	return true, nil
}

func compareNetworkOperations(a, b networkOperationUpdate) int {
	return cmp.Or(b.SubmittedAt.Compare(a.SubmittedAt), cmp.Compare(a.RunID, b.RunID),
		cmp.Compare(a.WorkerID, b.WorkerID), cmp.Compare(a.OperationID, b.OperationID))
}

func (state networkOperationState) valid() bool {
	if state.Operations == nil || len(state.Operations) > networkOperationLimit {
		return false
	}
	type identity struct{ run, worker, operation string }
	seen := make(map[identity]bool, len(state.Operations))
	for i, op := range state.Operations {
		id := identity{op.RunID, op.WorkerID, op.OperationID}
		if !op.validShape() || seen[id] || (i > 0 && compareNetworkOperations(state.Operations[i-1], op) >= 0) {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *service) networkOperationOwner(op networkOperation) bool {
	run, worker := s.worker(op.WorkerID)
	return run != nil && run.ID == op.RunID && run.CoordinatorID == worker.ID &&
		worker.Role == "coordinator" && (worker.Host == "" || worker.Host == "localhost")
}

func (s *service) projectNetworkOperations(state networkOperationState) error {
	var projection struct {
		Operations []networkOperation `json:"coordinator_operations"`
	}
	for _, row := range state.Operations {
		if s.networkOperationOwner(row.networkOperation) {
			projection.Operations = append(projection.Operations, row.networkOperation)
		}
	}
	if len(projection.Operations) == 0 {
		return s.projectPlugin(networkPluginID, nil)
	}
	return s.projectPlugin(networkPluginID, projection)
}

func (s *service) networkCacheUnavailable() error {
	projection := struct {
		Status    string `json:"status"`
		Retryable bool   `json:"retryable"`
	}{Status: "degraded", Retryable: true}
	if err := s.projectPlugin(networkPluginID, projection); err != nil {
		return err
	}
	return &apiError{http.StatusServiceUnavailable, "Network coordinator operation cache is unavailable"}
}

func loadNetworkOperations(section *pluginstate.Handle) (networkOperationState, error) {
	var state networkOperationState
	raw, err := section.Get("")
	if err != nil || raw == nil {
		return state, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		section.Forget("")
		return networkOperationState{}, err
	}
	if !state.valid() {
		section.Forget("")
		return networkOperationState{}, errors.New("invalid Network coordinator operation cache")
	}
	return state, nil
}

// Register and reproject before the service starts accepting workspace readers.
func (s *service) startNetworkOperations() (*pluginstate.Handle, error) {
	section, err := s.registerStateSection(networkPluginID, pluginstate.Section{StateSection: pluginapi.StateSection{
		ID: "network.coordinator_operations", Scope: pluginapi.StateSectionScopeDevice, Version: 1,
		Schema: json.RawMessage(`{"type":"object","required":["operations"],"additionalProperties":false,"properties":{"operations":{"type":"array","maxItems":64,"items":{"type":"object"}}}}`),
	}})
	if err != nil {
		return nil, err
	}
	state, err := loadNetworkOperations(section)
	if err != nil {
		_ = s.networkCacheUnavailable()
		return section, nil
	}
	return section, s.projectNetworkOperations(state)
}

func (s *service) recordNetworkOperation(section *pluginstate.Handle) endpoint {
	return func(req *http.Request, _ string) (outcome, error) {
		var update networkOperationUpdate
		if err := decode(req, &update); err != nil {
			return outcome{}, err
		}
		if !update.validShape() || update.ObservedAt.After(time.Now().Add(time.Minute)) {
			return outcome{}, bad("invalid coordinator operation receipt")
		}
		// An already submitted operation can settle after its coordinator exits.
		if !s.networkOperationOwner(update.networkOperation) {
			return outcome{}, denied()
		}

		state, err := loadNetworkOperations(section)
		if err != nil {
			return outcome{}, s.networkCacheUnavailable()
		}
		updated, err := state.merge(update)
		if err != nil {
			return outcome{}, err
		}
		if updated {
			raw, err := json.Marshal(state)
			if err != nil {
				return outcome{}, err
			}
			if err := section.Set("", raw); err != nil {
				return outcome{}, s.networkCacheUnavailable()
			}
		}
		return read(struct{}{}), s.projectNetworkOperations(state)
	}
}
