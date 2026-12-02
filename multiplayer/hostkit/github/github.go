// Package github contains the shared GitHub repository and request adapter.
// A successful provider request is not an authorization decision.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("invalid GitHub request or repository")
	ErrDenied      = errors.New("GitHub request denied")
	ErrRateLimited = errors.New("GitHub rate limit exceeded")
	ErrUnavailable = errors.New("GitHub service unavailable")
	ErrUncertain   = errors.New("GitHub write outcome uncertain")
	repositoryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
)

// ParseOrigin accepts the same credential-free github.com origins used for
// existing collaboration resources. A name is not a provider-stable identity.
func ParseOrigin(remote string) (string, error) {
	var slug string
	if strings.HasPrefix(remote, "git@github.com:") {
		slug = strings.TrimPrefix(remote, "git@github.com:")
	} else {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
			return "", ErrInvalid
		}
		slug = strings.TrimPrefix(u.Path, "/")
	}
	slug = strings.TrimSuffix(slug, ".git")
	if !validName(slug) {
		return "", ErrInvalid
	}
	return strings.ToLower(slug), nil
}

func validName(slug string) bool {
	return repositoryName.MatchString(slug) && !strings.Contains(slug, "..") && path.Base(slug) != "."
}

// Client always uses its configured endpoint, never a URL returned by a remote
// server, and never stores or reads credentials. Callers supply fresh tokens.
type Client struct {
	base string
	http *http.Client
}

func newClient(base string) *Client {
	return &Client{base: base, http: &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// New uses GitHub's public API. GitHub Enterprise requires a separately
// configured and authenticated instance adapter.
func New() *Client { return newClient("https://api.github.com") }

// NewLoopbackFixture is for isolated fixture servers only. It never accepts
// hostnames, non-loopback addresses, user information or URL paths.
func NewLoopbackFixture(base string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" {
		return nil, ErrInvalid
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrInvalid
	}
	return newClient(base), nil
}

// Request sends a bounded API request with no redirects or ambient proxy.
// Callers must authorize the action and select a scoped token before calling.
func (c *Client) Request(ctx context.Context, token, method, endpoint string, body any) ([]byte, error) {
	return c.request(ctx, token, method, endpoint, body, false)
}

// classifyRead is reserved for the resolver; existing actions preserve their
// original status and cancellation behavior through Request.
func (c *Client) request(ctx context.Context, token, method, endpoint string, body any, classifyRead bool) ([]byte, error) {
	if c == nil || c.http == nil || token == "" || len(token) > 4096 || strings.ContainsAny(token, "\r\n\x00") || (!strings.HasPrefix(endpoint, "/repos/") && !(classifyRead && method == http.MethodGet && endpoint == "/user")) || strings.ContainsAny(endpoint, "\r\n#") {
		return nil, ErrInvalid
	}
	var input []byte
	if body != nil {
		var err error
		input, err = json.Marshal(body)
		if err != nil {
			return nil, ErrInvalid
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+endpoint, bytes.NewReader(input))
	if err != nil || req.URL.Host != strings.TrimPrefix(strings.TrimPrefix(c.base, "https://"), "http://") {
		return nil, ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if classifyRead && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if method != http.MethodGet {
			return nil, ErrUncertain
		}
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if classifyRead {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusForbidden && (res.Header.Get("X-RateLimit-Remaining") == "0" || res.Header.Get("Retry-After") != "") {
				return nil, ErrRateLimited
			}
			if res.StatusCode >= 500 {
				return nil, ErrUnavailable
			}
		}
		if method != http.MethodGet && res.StatusCode >= 500 {
			return nil, ErrUncertain
		}
		return nil, ErrDenied
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		if classifyRead && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if method != http.MethodGet {
			return nil, ErrUncertain
		}
		return nil, ErrUnavailable
	}
	return raw, nil
}

// ResolveAccount returns the authenticated account's stable numeric ID. It
// neither stores the credential nor grants access. This dedicated endpoint is
// not exposed by Request, and the host must bind the result to its verified
// principal and selected credential before enrollment or migration.
func (c *Client) ResolveAccount(ctx context.Context, token string) (string, error) {
	if ctx == nil {
		return "", ErrInvalid
	}
	raw, err := c.request(ctx, token, http.MethodGet, "/user", nil, true)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	identity, err := decodeIdentity(raw, "")
	if err != nil || identity.ID <= 0 {
		return "", ErrUnavailable
	}
	return strconv.FormatInt(identity.ID, 10), nil
}

// RepositoryIdentity resolves a GitHub name to its immutable numeric ID. It
// intentionally returns no token, path, permission or provider assertion.
type RepositoryIdentity struct {
	ID            string
	CanonicalName string
}

func (c *Client) ResolveRepository(ctx context.Context, token, name string) (RepositoryIdentity, error) {
	if !validName(name) {
		return RepositoryIdentity{}, ErrInvalid
	}
	raw, err := c.request(ctx, token, http.MethodGet, "/repos/"+name, nil, true)
	if err != nil {
		return RepositoryIdentity{}, err
	}
	if err := ctx.Err(); err != nil {
		return RepositoryIdentity{}, err
	}
	result, err := decodeRepository(raw)
	if err != nil || result.ID <= 0 || !validName(result.FullName) || !strings.EqualFold(result.FullName, name) {
		return RepositoryIdentity{}, ErrUnavailable
	}
	return RepositoryIdentity{ID: strconv.FormatInt(result.ID, 10), CanonicalName: result.FullName}, nil
}

// decodeRepository rejects duplicate keys so the checked identity cannot
// depend on a JSON parser's choice between conflicting provider values.
func decodeRepository(raw []byte) (struct {
	ID       int64
	FullName string
}, error) {
	identity, err := decodeIdentity(raw, "full_name")
	return struct {
		ID       int64
		FullName string
	}{ID: identity.ID, FullName: identity.Name}, err
}

// decodeIdentity rejects duplicate case-folded keys, including escaped keys,
// so identity does not depend on a JSON parser's duplicate-key behavior.
func decodeIdentity(raw []byte, nameField string) (struct {
	ID   int64
	Name string
}, error) {
	var result struct {
		ID   int64
		Name string
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return result, ErrUnavailable
	}
	seen := map[string]bool{}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return result, ErrUnavailable
		}
		name, ok := key.(string)
		if !ok {
			return result, ErrUnavailable
		}
		name = strings.ToLower(name)
		if seen[name] {
			return result, ErrUnavailable
		}
		seen[name] = true
		switch {
		case name == "id":
			err = decoder.Decode(&result.ID)
		case nameField != "" && name == nameField:
			err = decoder.Decode(&result.Name)
		default:
			var ignored json.RawMessage
			err = decoder.Decode(&ignored)
		}
		if err != nil {
			return result, ErrUnavailable
		}
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return result, ErrUnavailable
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return result, ErrUnavailable
	}
	return result, nil
}
