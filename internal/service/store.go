package service

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentcommander/internal/acpprocessor"
	"agentcommander/internal/events"
	"agentcommander/internal/pluginstate"
	"agentcommander/internal/toolregistry"
)

// ConsoleEvent preserves a provider event for structured conversation views.
type ConsoleEvent struct {
	ACP      *acpprocessor.Activity `json:"acp,omitempty"`
	Sequence int                    `json:"sequence"`
	Kind     string                 `json:"kind"`
	ToolID   string                 `json:"tool_id,omitempty"`
	// Only the validated request or operation ID from a Commander call's ACP raw input.
	CommanderInput string `json:"commander_input,omitempty"`
	Name           string `json:"name,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Text           string `json:"text,omitempty"`
	// TextID addresses one provider text block across console events. TextOp
	// appends to or replaces that block's displayed text.
	TextID string `json:"text_id,omitempty"`
	TextOp string `json:"text_op,omitempty"`
}

type retryReceipt struct {
	Intent string `json:"intent"`
	Target string `json:"target"`
}

type credentialState struct {
	Tokens   map[string]string // SHA-256(token) to worker ID
	Receipts map[string]retryReceipt
}

func (s *service) registerCredentials() {
	s.credentials.Tokens = make(map[string]string)
	s.credentials.Receipts = make(map[string]retryReceipt)
	bindStateField(&s.state, "tokens", &s.credentials.Tokens, nil, nil)
	bindStateField(&s.state, "receipts", &s.credentials.Receipts, nil, nil)
}

// builtInState assembles state.json from the flat fields registered by each
// owner. All fields share one atomic write and one endpoint rollback.
type builtInState struct {
	owners map[any]any
	fields map[string]stateField
}

type stateField struct {
	capture func(bool) (any, bool)
	reset   func()
	decode  func(*json.Decoder) error
}

func registerStateOwner[T any](state *builtInState, value *T) {
	if state.owners == nil {
		state.owners = make(map[any]any)
	}
	state.owners[(*T)(nil)] = value
}

func stateOwner[T any](state *builtInState) *T {
	return state.owners[(*T)(nil)].(*T)
}

// disk can filter live data for persistence. Snapshots always take the
// unfiltered value. include implements the original omitempty fields.
func bindStateField[T any](state *builtInState, key string, value *T, disk func() T, include func(T) bool) {
	if state.fields == nil {
		state.fields = make(map[string]stateField)
	}
	if _, exists := state.fields[key]; exists {
		panic("duplicate Commander state field: " + key)
	}
	state.fields[key] = stateField{
		capture: func(durable bool) (any, bool) {
			field := *value
			if durable && disk != nil {
				field = disk()
			}
			return field, include == nil || include(field)
		},
		reset: func() {
			var zero T
			*value = zero
		},
		decode: func(decoder *json.Decoder) error {
			return decoder.Decode(value)
		},
	}
}

func hasStateEntries[K comparable, V any](value map[K]V) bool { return len(value) != 0 }

func (state *builtInState) document(durable bool) map[string]any {
	doc := make(map[string]any, len(state.fields))
	for key, field := range state.fields {
		if value, include := field.capture(durable); include {
			doc[key] = value
		}
	}
	return doc
}

func (state *builtInState) fieldForKey(key string) (stateField, bool) {
	if field, ok := state.fields[key]; ok {
		return field, true
	}
	for name, field := range state.fields {
		if strings.EqualFold(name, key) {
			return field, true
		}
	}
	return stateField{}, false
}

func (state *builtInState) restore(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	open, err := decoder.Token()
	if err != nil {
		return err
	}
	if open != nil && open != json.Delim('{') {
		return fmt.Errorf("expected a Commander state object")
	}
	// Start from zero so absent fields disappear on rollback. Decode repeated
	// keys into the same value in input order, as the old tagged struct did.
	for _, field := range state.fields {
		field.reset()
	}
	if open != nil {
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key := token.(string) // An object key is always a string.
			if field, ok := state.fieldForKey(key); ok {
				if err := field.decode(decoder); err != nil {
					return fmt.Errorf("%s: %w", key, err)
				}
			} else {
				var ignored json.RawMessage
				if err := decoder.Decode(&ignored); err != nil {
					return err
				}
			}
		}
		if _, err := decoder.Token(); err != nil {
			return err
		}
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err != nil {
			return err
		}
		return fmt.Errorf("unexpected data after Commander state")
	}
	return nil
}

type service struct {
	liveOutputBatches   map[string]outputReceipt // disposable with the native console window
	mu                  sync.Mutex
	process             sync.Mutex // order launches and stops across their external effects
	integrateBranch     sync.Mutex // serialize checked-out branch updates
	path                string
	state               builtInState
	credentials         credentialState
	stateCommitted      func()
	activeToolUsers     func() map[string]bool
	scopedToolAccess    func(*http.Request, string) (toolregistry.Scope, error)
	tools               *toolBinding
	events              *events.Bus // created on first use under mu
	operationObservers  map[chan struct{}]string
	workspace           *workspaceProjection // owner-only workspace cache, guarded by mu
	consoleInstance     string
	controlChanged      chan struct{}
	readingHistory      map[string]bool
	stoppedHistoryReads map[string]int
	frontendRounds      map[string][]*frontendRound
	liveSource          liveSourceStore
	elicitations        map[string]*activeElicitation
	details             toolDetailStore
	pluginState         *pluginstate.Store         // plugin state sections, outside state and its rollback
	pluginProjections   map[string]json.RawMessage // each plugin's workspace projection section, guarded by mu
	toolApprovals       map[string]string          // live write tool approvals: question ID to call digest, guarded by mu
	approveWrite        writeApprover              // asks the owner about a write tool call; set by the Needs you plugin
	hooks               *hookRunner                // the hooks point's observe and veto hooks
}

func randomID(prefix string) string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(id[:])
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (s *service) load(stateDir string) error {
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	s.path = filepath.Join(stateDir, "state.json")
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.state.restore(data); err != nil {
		return fmt.Errorf("read Commander state: %w", err)
	}
	if s.credentials.Tokens == nil {
		s.credentials.Tokens = make(map[string]string)
	}
	if s.credentials.Receipts == nil {
		s.credentials.Receipts = make(map[string]retryReceipt)
	}
	return nil
}

func (s *service) persist() error {
	if err := writeStateJSON(s.path, s.state.document(true)); err != nil {
		return err
	}
	if s.controlChanged != nil {
		close(s.controlChanged)
		s.controlChanged = nil
	}
	if s.stateCommitted != nil {
		s.stateCommitted()
	}
	return nil
}

func writeStateJSON(path string, value any) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = json.NewEncoder(tmp).Encode(value); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}

// Workspace topics carry no payload: a console subscriber treats each event
// as a wake and reads the projection's next frame.
const (
	topicWorkspaceChanged = "workspace.changed" // a durable commit
	topicWorkspaceOutput  = "workspace.output"  // one worker's live output
)

// eventBus returns the service's event bus. The caller holds s.mu, and
// always takes it before the bus's own lock.
func (s *service) eventBus() *events.Bus {
	if s.events == nil {
		s.events = events.New()
	}
	return s.events
}

func (s *service) publish(topic string) {
	if err := s.eventBus().Publish(events.Event{Topic: topic}); err != nil {
		log.Printf("cannot publish %s: %v", topic, err)
	}
}

func (s *service) saveBackground() {
	if err := s.persist(); err != nil {
		log.Printf("cannot persist managed worker transition: %v", err)
	}
}

func timestamp() string { return time.Now().UTC().Format(time.RFC3339) }
