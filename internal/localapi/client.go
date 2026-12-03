// Package localapi connects Commander clients to the per-user Unix socket.
package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Paths struct {
	State  string
	Socket string
}

func Config() (Paths, error) {
	state := os.Getenv("AGENT_COMMANDER_HOME")
	if state == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, err
		}
		state = filepath.Join(base, "Agent Commander")
	}
	state, err := filepath.Abs(state)
	if err != nil {
		return Paths{}, err
	}
	socket := os.Getenv("AGENT_COMMANDER_SOCKET")
	if socket == "" {
		socket = filepath.Join(state, "service.sock")
	}
	socket, err = filepath.Abs(socket)
	return Paths{state, socket}, err
}

type Client struct {
	http  *http.Client
	token string
}

// HasBearerToken reports whether this client will send a bearer credential.
// It does not establish that an uncredentialed caller is an owner.
func (c *Client) HasBearerToken() bool { return c != nil && c.token != "" }

// ResponseError retains the status so callers can distinguish a refused
// operation from a temporary service failure.
type ResponseError struct {
	StatusCode int
	message    string
}

func (e *ResponseError) Error() string { return e.message }

// FixedRefusal maps one exact, complete non-success response to trusted text.
// Its fields must come from client configuration, never from the peer.
type FixedRefusal struct {
	StatusCode int
	Body       string
	Message    string
}

func (r FixedRefusal) valid() bool {
	return r.StatusCode >= 300 && r.StatusCode <= 599 && len(r.Body) > 0 && len(r.Body) <= 1024 &&
		len(r.Message) > 0 && len(r.Message) <= 256 && utf8.ValidString(r.Message) &&
		strings.IndexFunc(r.Message, unicode.IsControl) == -1
}

var errOnceResponseTooLarge = errors.New("Commander API response exceeds 4 MiB")

// onceResponseReadError retains the cause without exposing an incomplete body
// or a transport error's potentially sensitive text in the error message.
type onceResponseReadError struct{ cause error }

func (e *onceResponseReadError) Error() string { return "failed to read Commander API response" }
func (e *onceResponseReadError) Unwrap() error { return e.cause }

// onceBadSuccess is returned directly only after an unusable 2xx response.
type onceBadSuccess struct{ cause error }

func (e *onceBadSuccess) Error() string { return e.cause.Error() }
func (e *onceBadSuccess) Unwrap() error { return e.cause }

// These direct markers distinguish failures before client.Do from errors
// after it begins without exposing caller-controlled error text.
type oncePrepareError struct{ cause error }

func (*oncePrepareError) Error() string   { return "could not prepare Commander API request" }
func (e *oncePrepareError) Unwrap() error { return e.cause }

type onceTransportError struct{ cause error }

func (*onceTransportError) Error() string   { return "Commander API request failed" }
func (e *onceTransportError) Unwrap() error { return e.cause }

type onceContextError struct{ cancellation, cause error }

func (*onceContextError) Error() string { return "local API context ended before sending" }
func (e *onceContextError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.cancellation}
	}
	return []error{e.cancellation, e.cause}
}

func New(socket, token string) *Client {
	dial := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial.DialContext(ctx, "unix", socket)
	}}
	return &Client{http: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, token: token}
}

func Segment(s string) (string, error) {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\?#%") {
		return "", errors.New("invalid or missing identifier")
	}
	return url.PathEscape(s), nil
}

func (c *Client) Do(ctx context.Context, method, path string, input any) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/v1/") {
		return nil, errors.New("expected a /v1/ API path")
	}
	return c.exchange(c.http, ctx, method, path, input, nil)
}

// DoOnce uses a fresh, non-reusable connection for a mutation whose caller
// must not transparently retry it. It preserves HTTP status through
// ResponseError and treats any post-dispatch failure as an unknown outcome.
func (c *Client) DoOnce(ctx context.Context, method, path string, input any) (json.RawMessage, error) {
	return c.doOnce(ctx, method, path, input, nil)
}

// DoOnceWithRefusal retains one caller-specified fixed message when the entire
// response and status match exactly. It does not make the outcome certain.
func (c *Client) DoOnceWithRefusal(ctx context.Context, method, path string, input any, refusal FixedRefusal) (json.RawMessage, error) {
	if !refusal.valid() {
		return nil, errors.New("invalid fixed refusal")
	}
	return c.doOnce(ctx, method, path, input, &refusal)
}

func (c *Client) doOnce(ctx context.Context, method, path string, input any, refusal *FixedRefusal) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/v1/") {
		return nil, errors.New("expected a /v1/ API path")
	}
	if c == nil || c.http == nil {
		return nil, errors.New("uninitialized local API client")
	}
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok || transport == nil {
		return nil, errors.New("unsupported local API transport")
	}
	if ctx == nil {
		return nil, errors.New("local API context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, &onceContextError{cancellation: err, cause: context.Cause(ctx)}
	}
	fresh := transport.Clone()
	fresh.DisableKeepAlives = true
	fresh.Protocols = new(http.Protocols)
	fresh.Protocols.SetHTTP1(true)
	defer fresh.CloseIdleConnections()
	client := *c.http
	client.Transport = fresh
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	const responseLimit = 4 << 20
	result, err := c.exchangeWithRefusal(&client, ctx, method, path, input, nil, responseLimit, refusal)
	if err != nil {
		switch err.(type) {
		case *oncePrepareError:
			return nil, err
		case *onceBadSuccess, *onceTransportError:
			return nil, fmt.Errorf("request may have been accepted; outcome is unknown, reconcile before retrying: %w", err)
		}
		return nil, fmt.Errorf("request may have been accepted; outcome is unknown, reconcile before retrying: %w", err)
	}
	return result, err
}

// WaitWorkerControl shares the client's transport but bounds a server-side wait
// with its own timeout. Ordinary local API calls keep their shorter timeout.
func (c *Client) WaitWorkerControl(ctx context.Context, path string) (json.RawMessage, error) {
	client := *c.http
	client.Timeout = 30 * time.Second
	return c.exchange(&client, ctx, http.MethodGet, path, nil, nil)
}

// CallScopedTool posts a scoped tool call. The service may hold a write
// tool's call until the local owner answers, so the client sets no timeout;
// the service bounds the wait, and ctx ending cancels the call.
func (c *Client) CallScopedTool(ctx context.Context, path string, input any) (json.RawMessage, error) {
	client := *c.http
	client.Timeout = 0
	return c.exchange(&client, ctx, http.MethodPost, path, input, nil)
}

// AwaitElicitation lets the service hold the addressed interaction until the
// user resolves it, the caller cancels it, or the service deadline expires.
func (c *Client) AwaitElicitation(ctx context.Context, path string, input any) (json.RawMessage, error) {
	client := *c.http
	client.Timeout = 0
	return c.exchange(&client, ctx, http.MethodPost, path, input, nil)
}

// Coordinator sends the actor binding to the local multiplayer device process.
// The daemon independently verifies it with the active Commander's private API.
func (c *Client) Coordinator(ctx context.Context, op, run, worker string, input any) (json.RawMessage, error) {
	switch op {
	case "discover", "submit", "receipt", "inbox":
	default:
		return nil, errors.New("unknown coordinator network operation")
	}
	if c.token == "" || run == "" || worker == "" {
		return nil, errors.New("managed coordinator credentials are required")
	}
	headers := http.Header{"X-Commander-Run": []string{run}, "X-Commander-Worker": []string{worker}}
	return c.exchange(c.http, ctx, http.MethodPost, "/coordinator/"+op, input, headers)
}

func (c *Client) exchange(client *http.Client, ctx context.Context, method, path string, input any, headers http.Header) (json.RawMessage, error) {
	return c.exchangeWithLimit(client, ctx, method, path, input, headers, 0)
}

func (c *Client) exchangeWithLimit(client *http.Client, ctx context.Context, method, path string, input any, headers http.Header, responseLimit int) (json.RawMessage, error) {
	return c.exchangeWithRefusal(client, ctx, method, path, input, headers, responseLimit, nil)
}

func (c *Client) exchangeWithRefusal(client *http.Client, ctx context.Context, method, path string, input any, headers http.Header, responseLimit int, refusal *FixedRefusal) (json.RawMessage, error) {
	var body io.Reader
	if input != nil {
		var prepared *PreparedJSON
		if headers == nil && responseLimit > 0 {
			switch value := input.(type) {
			case PreparedJSON:
				prepared = &value
			case *PreparedJSON:
				if value == nil {
					return nil, &oncePrepareError{cause: errors.New("invalid prepared JSON")}
				}
				prepared = value
			}
		}
		if prepared != nil {
			if !json.Valid([]byte(prepared.raw)) {
				return nil, &oncePrepareError{cause: errors.New("invalid prepared JSON")}
			}
			body = strings.NewReader(prepared.raw)
		} else {
			b, err := json.Marshal(input)
			if err != nil {
				if headers == nil && responseLimit > 0 {
					return nil, &oncePrepareError{cause: err}
				}
				return nil, err
			}
			body = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, body)
	if err != nil {
		if headers == nil && responseLimit > 0 {
			return nil, &oncePrepareError{cause: err}
		}
		return nil, err
	}
	for k, values := range headers {
		for _, value := range values {
			req.Header.Add(k, value)
		}
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		if headers == nil && responseLimit > 0 {
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = errors.Join(err, ctxErr, context.Cause(ctx))
			}
			return nil, &onceTransportError{cause: err}
		}
		return nil, fmt.Errorf("Commander service: %w", err)
	}
	defer resp.Body.Close()
	var reader io.Reader = resp.Body
	const networkLimit = 4 << 20
	if headers != nil {
		reader = io.LimitReader(reader, networkLimit+1)
	} else if responseLimit > 0 {
		reader = io.LimitReader(reader, int64(responseLimit)+1)
	}
	b, err := io.ReadAll(reader)
	if headers != nil && len(b) > networkLimit {
		return nil, errors.New("network daemon response exceeds 4 MiB")
	}
	if headers == nil && responseLimit > 0 {
		var bodyErr error
		if len(b) > responseLimit {
			bodyErr = errOnceResponseTooLarge
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = errors.Join(err, ctxErr, context.Cause(ctx))
			}
			bodyErr = errors.Join(bodyErr, &onceResponseReadError{cause: err})
		}
		if bodyErr != nil {
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				bodyErr = errors.Join(&ResponseError{resp.StatusCode, fmt.Sprintf("Commander API (HTTP %d)", resp.StatusCode)}, bodyErr)
			} else {
				bodyErr = &onceBadSuccess{cause: bodyErr}
			}
			return nil, bodyErr
		}
	} else if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if headers == nil && responseLimit > 0 {
			// A one-shot mutation may have reached an untrusted peer. Do not
			// return its body or status reason as client-visible text.
			if refusal != nil && refusal.StatusCode == resp.StatusCode && string(b) == refusal.Body {
				return nil, &ResponseError{resp.StatusCode, fmt.Sprintf("Commander API (%d): %s", resp.StatusCode, refusal.Message)}
			}
			return nil, &ResponseError{resp.StatusCode, fmt.Sprintf("Commander API (HTTP %d)", resp.StatusCode)}
		}
		var result struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &result) == nil && result.Error != "" {
			return nil, &ResponseError{resp.StatusCode, fmt.Sprintf("Commander API (%d): %s", resp.StatusCode, result.Error)}
		}
		return nil, &ResponseError{resp.StatusCode, fmt.Sprintf("Commander API (%s): %s", resp.Status, strings.TrimSpace(string(b)))}
	}
	if !json.Valid(b) {
		err := errors.New("invalid JSON response from Commander service")
		if headers == nil && responseLimit > 0 {
			return nil, &onceBadSuccess{cause: err}
		}
		return nil, err
	}
	return b, nil
}
