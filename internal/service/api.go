package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"agentcommander/internal/hosted"
)

type apiError struct {
	code    int
	message string
}

func (e *apiError) Error() string   { return e.message }
func bad(message string) error      { return &apiError{400, message} }
func denied() error                 { return &apiError{403, "operation outside this worker's scope"} }
func missing(what string) error     { return &apiError{404, what + " not found"} }
func conflict(message string) error { return &apiError{409, message} }

type outcome struct {
	body    any
	code    int
	mutated bool
	after   func()
	commit  func() // after durable acceptance, while the service lock is still held
}

func read(v any) outcome    { return outcome{body: v, code: 200} }
func changed(v any) outcome { return outcome{body: v, code: 200, mutated: true} }

type endpoint func(*http.Request, string) (outcome, error)

// An endpoint may request preparation before it mutates state. Preparation
// runs outside the service lock, then dispatch rechecks authorization and
// calls the endpoint with the prepared request and current state.
type endpointPreparation interface {
	error
	prepareRequest(*http.Request) (*http.Request, error)
}

func (s *service) handle(op endpoint) http.HandlerFunc {
	return s.handleJSON(func(r *http.Request, actor string) (outcome, error) {
		return s.applyEndpoint(r, actor, op)
	})
}

func (s *service) handleJSON(op endpoint) http.HandlerFunc {
	return s.handleJSONLimit(op, 1<<20)
}

func (s *service) handleJSONLimit(op endpoint, limit int64) http.HandlerFunc {
	return s.handlePreparedJSON(op, limit, nil)
}

func (s *service) handlePreparedJSON(op endpoint, limit int64, prepare func(*http.Request, []byte) (*http.Request, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		// Read the bounded body before taking the shared state lock.
		if r.Method == "POST" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				respondError(w, bad("request exceeds size limit or could not be read"))
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, raw))
			if prepare != nil {
				r, err = prepare(r, raw)
				if err != nil {
					respondError(w, err)
					return
				}
			}
		}
		res, body, err := s.dispatchJSON(r, op)
		if err != nil {
			respondError(w, err)
			return
		}
		if res.after != nil {
			go res.after()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.code)
		_, _ = w.Write(append(body, '\n'))
	}
}

// dispatchJSON keeps state validation and persistence in one transaction.
func (s *service) dispatchJSON(r *http.Request, op endpoint) (outcome, []byte, error) {
	s.mu.Lock()
	actor, err := s.requestActor(r)
	var res outcome
	if err == nil {
		res, err = op(r, actor)
	}
	var preparation endpointPreparation
	if errors.As(err, &preparation) {
		s.mu.Unlock()
		prepared, err := preparation.prepareRequest(r)
		if err != nil {
			return outcome{}, nil, err
		}
		return s.dispatchJSON(prepared, op)
	}
	var body []byte
	if err == nil {
		body, err = json.Marshal(res.body)
	}
	s.mu.Unlock()
	return res, body, err
}

// requestActor requires the service lock.
func (s *service) requestActor(r *http.Request) (string, error) {
	var actor string
	if _, present := r.Header["Authorization"]; present {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		actor = s.credentials.Tokens[digest(bearer)]
		if !ok || bearer == "" || actor == "" {
			return "", &apiError{401, "invalid worker credential"}
		}
	}
	if access := hosted.From(r.Context()); access != nil && !access.Allowed() {
		return "", denied()
	}
	return actor, nil
}

// applyEndpoint runs with the service lock held. A streaming command shares
// the same durable acceptance and rollback as its ordinary JSON endpoint.
func (s *service) applyEndpoint(r *http.Request, actor string, op endpoint) (outcome, error) {
	if access := hosted.From(r.Context()); access != nil && !access.Allowed() {
		return outcome{}, denied()
	}
	var before []byte
	if r.Method == "POST" {
		var err error
		before, err = json.Marshal(s.state.document(false))
		if err != nil {
			return outcome{}, fmt.Errorf("snapshot Commander state: %w", err)
		}
	}
	res, err := op(r, actor)
	if err != nil || !res.mutated {
		return res, err
	}
	if err := s.persist(); err != nil {
		if restoreErr := s.state.restore(before); restoreErr != nil {
			panic(restoreErr)
		}
		return outcome{}, fmt.Errorf("persist Commander state: %w", err)
	}
	if res.commit != nil {
		res.commit()
	}
	return res, nil
}

func respondError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var e *apiError
	if errors.As(err, &e) {
		status = e.code
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

type bodyKey struct{}

func decode(r *http.Request, fields any) error {
	b, _ := r.Context().Value(bodyKey{}).([]byte)
	if err := json.Unmarshal(b, fields); err != nil {
		return bad("expected a JSON object")
	}
	return nil
}

// An empty retry key opts out. Bind a supplied key to the actor, endpoint,
// resource and original arguments; a different payload cannot reuse it.
func (s *service) receipt(req *http.Request, actor string, input any) (key, intent, target string, err error) {
	raw := req.Header.Get("Idempotency-Key")
	var envelope struct {
		Key string `json:"idempotency_key"`
	}
	if e := decode(req, &envelope); e != nil {
		err = e
		return
	}
	if raw != "" && envelope.Key != "" && raw != envelope.Key {
		err = bad("conflicting idempotency keys")
		return
	}
	if raw == "" {
		raw = envelope.Key
	}
	if raw == "" {
		return
	}
	if len(raw) > 256 {
		err = bad("Idempotency-Key exceeds 256 bytes")
		return
	}
	payload, _ := json.Marshal(input)
	key = receiptKey(receiptActor(req, actor), req.URL.Path, raw)
	intent = digest(string(payload))
	if rec, ok := s.credentials.Receipts[key]; ok {
		if rec.Intent != intent {
			err = conflict("idempotency key already used for another operation")
			return
		}
		target = rec.Target
	}
	return
}

func receiptKey(actor, path, requestID string) string {
	return digest(actor + "\x00" + path + "\x00" + requestID)
}

func receiptActor(r *http.Request, local string) string {
	if access := hosted.From(r.Context()); access != nil {
		return access.ReceiptActor()
	}
	return local
}
func (s *service) remember(key, intent, target string) {
	if key != "" {
		s.credentials.Receipts[key] = retryReceipt{Intent: intent, Target: target}
	}
}
