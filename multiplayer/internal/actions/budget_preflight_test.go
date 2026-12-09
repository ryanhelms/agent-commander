package actions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"agentcommander.network/hostkit/argumentdigest"
)

func TestCheckBudgetFailsClosedOnUnreadableReceipts(t *testing.T) {
	grant := Grant{ID: "grant", Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 7}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	newConfig := func(t *testing.T) Config { t.Helper(); return Config{StateDir: t.TempDir(), Grants: []Grant{grant}} }
	t.Run("missing directory", func(t *testing.T) {
		if err := CheckBudget(newConfig(t), req); err != nil {
			t.Fatalf("missing empty ledger: %v", err)
		}
	})
	t.Run("no grant retains behavior", func(t *testing.T) {
		cfg := newConfig(t)
		cfg.Grants = nil
		if err := CheckBudget(cfg, req); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("bad path", func(t *testing.T) {
		cfg := newConfig(t)
		if err := os.WriteFile(receiptDir(cfg), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		err := CheckBudget(cfg, req)
		if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), cfg.StateDir) {
			t.Fatalf("bad receipt parent not sanitized: %v", err)
		}
	})
	t.Run("dangling ledger", func(t *testing.T) {
		cfg := newConfig(t)
		if err := os.Symlink("missing", receiptDir(cfg)); err != nil {
			t.Fatal(err)
		}
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("dangling receipt ledger: %v", err)
		}
	})
	t.Run("dangling ancestor", func(t *testing.T) {
		cfg := newConfig(t)
		link := filepath.Join(cfg.StateDir, "dangling")
		if err := os.Symlink("missing", link); err != nil {
			t.Fatal(err)
		}
		cfg.StateDir = filepath.Join(link, "account")
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("dangling ancestor: %v", err)
		}
	})
	t.Run("genuinely missing ancestors", func(t *testing.T) {
		cfg := newConfig(t)
		cfg.StateDir = filepath.Join(cfg.StateDir, "fresh", "account")
		if err := CheckBudget(cfg, req); err != nil {
			t.Fatalf("fresh account: %v", err)
		}
	})
	t.Run("invalid inventory", func(t *testing.T) {
		cfg := newConfig(t)
		dir := receiptDir(cfg)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.json"), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("invalid inventory: %v", err)
		}
	})
	t.Run("invalid existing replay", func(t *testing.T) {
		cfg := newConfig(t)
		dir := receiptDir(cfg)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, receiptID(req.Peer, req.ID)+".json")
		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("invalid replay: %v", err)
		}
	})
	t.Run("stat error", func(t *testing.T) {
		cfg := newConfig(t)
		dir := receiptDir(cfg)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, receiptID(req.Peer, req.ID)+".json")
		if err := os.Symlink(filepath.Base(path), path); err != nil {
			t.Fatal(err)
		}
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("stat error: %v", err)
		}
	})
	for _, name := range []string{"other.json", receiptID(req.Peer, req.ID) + ".json"} {
		t.Run("named pipe "+name, func(t *testing.T) {
			cfg := newConfig(t)
			dir := receiptDir(cfg)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(dir, name), 0600); err != nil {
				t.Fatal(err)
			}
			if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("named pipe receipt: %v", err)
			}
		})
	}
	t.Run("spent and valid replays", func(t *testing.T) {
		cfg := newConfig(t)
		dir := receiptDir(cfg)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := save(filepath.Join(dir, "prior.json"), receipt{Digest: strings.Repeat("a", 64), Grant: grant.ReceiptKey(), Status: "completed", Result: []byte(`{"tokens":7}`)}); err != nil {
			t.Fatal(err)
		}
		if err := CheckBudget(cfg, req); !errors.Is(err, ErrBudgetExhausted) {
			t.Fatalf("spent budget: %v", err)
		}
		path := filepath.Join(dir, receiptID(req.Peer, req.ID)+".json")
		for _, status := range []string{"started", "completed", "failed"} {
			if err := save(path, receipt{Digest: strings.Repeat("a", 64), Grant: grant.ReceiptKey(), Status: status}); err != nil {
				t.Fatal(err)
			}
			if err := CheckBudget(cfg, req); err != nil {
				t.Fatalf("replay %s denied: %v", status, err)
			}
		}
	})
}

func TestBudgetPreflightReceiptCompatibilityAndAmbiguity(t *testing.T) {
	grant := Grant{Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 10}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	digest := strings.Repeat("a", 64)
	makeReceipt := func(status, result string) string {
		return fmt.Sprintf(`{"digest":%q,"grant":%q,"status":%q,"result":%s}`, digest, grant.ReceiptKey(), status, result)
	}
	for _, raw := range []string{
		makeReceipt("started", "null"), makeReceipt("completed", "{}"), makeReceipt("failed", "null"),
		makeReceipt("completed", `{"tokens":0}`), makeReceipt("completed", `{"tokens":2}`),
		fmt.Sprintf(`{"digest":%q,"grant":%q,"status":"completed"}`, digest, grant.ReceiptKey()),
	} {
		t.Run("compatible legacy receipt", func(t *testing.T) {
			cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
			dir := receiptDir(cfg)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "legacy.json"), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if err := CheckBudget(cfg, req); err != nil {
				t.Fatalf("valid historical receipt denied: %v", err)
			}
		})
	}
	for _, tc := range []struct{ name, raw string }{
		{"null", `null`}, {"empty", `{}`},
		{"missing digest", fmt.Sprintf(`{"grant":%q,"status":"started"}`, grant.ReceiptKey())},
		{"bad digest", fmt.Sprintf(`{"digest":"invalid","grant":%q,"status":"started"}`, grant.ReceiptKey())},
		{"missing grant", fmt.Sprintf(`{"digest":%q,"status":"started"}`, digest)},
		{"blank grant", fmt.Sprintf(`{"digest":%q,"grant":" ","status":"started"}`, digest)},
		{"missing status", fmt.Sprintf(`{"digest":%q,"grant":%q}`, digest, grant.ReceiptKey())},
		{"unknown status", makeReceipt("mystery", `{}`)},
		{"negative tokens", makeReceipt("completed", `{"tokens":-1}`)},
		{"fractional tokens", makeReceipt("completed", `{"tokens":1.5}`)},
		{"overflow tokens", makeReceipt("completed", `{"tokens":9223372036854775808}`)},
		{"null tokens", makeReceipt("completed", `{"tokens":null}`)},
		{"string tokens", makeReceipt("completed", `{"tokens":"2"}`)},
		{"boolean tokens", makeReceipt("completed", `{"tokens":true}`)},
		{"duplicate tokens", makeReceipt("completed", `{"tokens":1,"Tokens":2}`)},
		{"exact nested duplicate", makeReceipt("completed", `{"files":{"Readme":1,"Rea\u0064me":2}}`)},
		{"duplicate field", fmt.Sprintf(`{"digest":%q,"Digest":%q,"grant":%q,"status":"started"}`, digest, digest, grant.ReceiptKey())},
		{"trailing object", makeReceipt("completed", `{}`) + ` {}`},
		{"trailing text", makeReceipt("completed", `{}`) + ` bad`},
		{"invalid unicode", makeReceipt("completed", `{"text":"\ud800"}`)},
		{"invalid utf8", makeReceipt("completed", "{\"text\":\"\xff\"}")},
	} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/same=%t", tc.name, same), func(t *testing.T) {
				cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
				dir := receiptDir(cfg)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				name := "other.json"
				if same {
					name = receiptID(req.Peer, req.ID) + ".json"
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(tc.raw), 0600); err != nil {
					t.Fatal(err)
				}
				if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
					t.Fatalf("ambiguous receipt was not unavailable: %v", err)
				}
			})
		}
	}
}

func TestBudgetPreflightAcceptsLargeHistoricalResultsWithinReceiptLimit(t *testing.T) {
	grant := Grant{Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 10}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	prefix := fmt.Sprintf(`{"digest":%q,"grant":%q,"status":"completed","result":`, strings.Repeat("a", 64), grant.ReceiptKey())
	host := prefix + `{"command":"fixture","exitCode":0,"output":"` + strings.Repeat("x", 64<<10) + `","seconds":1}}`
	plugin := prefix + `{"blocks":[{"type":"text","text":"` + strings.Repeat("x", (128<<10)-1024) + `"}]}}`
	largePrefix, suffix := prefix+`{"output":"`, `"}}`
	boundary := largePrefix + strings.Repeat("x", (256<<10)-len(largePrefix)-len(suffix)) + suffix
	if len(boundary) != 256<<10 {
		t.Fatal("invalid boundary fixture")
	}
	for _, tc := range []struct{ name, raw string }{{"host output", host}, {"plugin response", plugin}, {"receipt limit", boundary}} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/same=%t", tc.name, same), func(t *testing.T) {
				cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
				dir := receiptDir(cfg)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				name := "other.json"
				if same {
					name = receiptID(req.Peer, req.ID) + ".json"
				}
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := load(path); err != nil {
					t.Fatalf("legacy decoder could not read fixture: %v", err)
				}
				if err := CheckBudget(cfg, req); err != nil {
					t.Fatalf("valid large historical receipt: %v", err)
				}
			})
		}
	}
	// The old reader stops after the first value even if a larger file follows.
	// The preflight instead rejects the complete oversized file as uncertain.
	cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
	dir := receiptDir(cfg)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "other.json")
	padded := host + strings.Repeat(" ", (256<<10)-len(host)+1)
	if err := os.WriteFile(path, []byte(padded), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(path); err != nil {
		t.Fatalf("legacy decoder did not accept completed prefix: %v", err)
	}
	if err := CheckBudget(cfg, req); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("oversized full file accepted: %v", err)
	}
}

func TestBudgetPreflightAcceptsLegacyOpaqueCaseDistinctKeys(t *testing.T) {
	grant := Grant{Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 10}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprintf("same=%t", same), func(t *testing.T) {
			cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
			dir := receiptDir(cfg)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// The original receipt structure has no action or resource fields.
			legacy := receipt{Digest: strings.Repeat("a", 64), Grant: grant.ReceiptKey(), Status: "completed", Result: []byte(`{"files":{"Readme":"one","README":"two"},"view":{"id":"one","ID":"two"},"tokens":0}`)}
			name := "legacy.json"
			if same {
				name = receiptID(req.Peer, req.ID) + ".json"
			}
			path := filepath.Join(dir, name)
			if err := save(path, legacy); err != nil {
				t.Fatal(err)
			}
			if _, err := load(path); err != nil {
				t.Fatalf("legacy decoder rejected fixture: %v", err)
			}
			if err := CheckBudget(cfg, req); err != nil {
				t.Fatalf("case-distinct opaque result rejected: %v", err)
			}
		})
	}
}

func TestBudgetPreflightAcceptsWideAndDeepLegacyOpaqueResults(t *testing.T) {
	grant := Grant{Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 10}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	prefix := fmt.Sprintf(`{"digest":%q,"grant":%q,"status":"completed","result":`, strings.Repeat("a", 64), grant.ReceiptKey())
	deep := func(n int) string {
		return `{"tree":` + strings.Repeat("[", n) + `0` + strings.Repeat("]", n) + `,"tokens":0}`
	}
	for _, tc := range []struct{ name, result string }{
		{"wide 17001", `{"items":[` + strings.Repeat("0,", 17000) + `0],"tokens":0}`},
		{"deep 65", deep(65)},
		{"go depth boundary", deep(9998)},
		{"long opaque number", `{"value":` + strings.Repeat("9", 129) + `,"tokens":0}`},
	} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/same=%t", tc.name, same), func(t *testing.T) {
				cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
				dir := receiptDir(cfg)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				name := "other.json"
				if same {
					name = receiptID(req.Peer, req.ID) + ".json"
				}
				path := filepath.Join(dir, name)
				raw := []byte(prefix + tc.result + `}`)
				if _, err := argumentdigest.CanonicalV1(raw); !errors.Is(err, argumentdigest.ErrInvalid) {
					t.Fatalf("canonical v1 unexpectedly accepted fixture: %v", err)
				}
				if _, err := argumentdigest.MACV1("v1:fixture", make([]byte, argumentdigest.MinKeySize), [][]byte{[]byte("scope")}, raw); !errors.Is(err, argumentdigest.ErrInvalid) {
					t.Fatalf("MAC v1 unexpectedly accepted fixture: %v", err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := load(path); err != nil {
					t.Fatalf("legacy decoder could not read fixture: %v", err)
				}
				if err := CheckBudget(cfg, req); err != nil {
					t.Fatalf("valid opaque result rejected: %v", err)
				}
			})
		}
	}
}

func TestBudgetPreflightAttributesTokenFieldsToCurrentGrant(t *testing.T) {
	grant := Grant{Peer: "peer", Resource: "resource", Action: "agent.ask", ExpiresAt: time.Now().Add(time.Hour), BudgetTokens: 10}
	req := Request{ID: "request", Peer: grant.Peer, Resource: grant.Resource, Action: grant.Action}
	for _, tc := range []struct {
		name, grantID, action, result string
		unavailable                   bool
	}{
		{"other grant opaque string", "other-grant", "agent.watch", `{"tokens":"plugin metadata"}`, false},
		{"other grant case distinct", "other-grant", "agent.watch", `{"tokens":"one","Tokens":"two"}`, false},
		{"other grant large numeric usage", "other-grant", "agent.ask", `{"tokens":1000}`, false},
		{"same grant follow-up opaque", grant.ReceiptKey(), "agent.status", `{"tokens":"plugin metadata"}`, false},
		{"same grant other action is charged", grant.ReceiptKey(), "agent.watch", `{"tokens":"not a count"}`, true},
		{"same grant legacy blank action is charged", grant.ReceiptKey(), "", `{"tokens":"not a count"}`, true},
		{"same grant token aliases are ambiguous", grant.ReceiptKey(), "agent.ask", `{"tokens":1,"Tokens":2}`, true},
	} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/same=%t", tc.name, same), func(t *testing.T) {
				cfg := Config{StateDir: t.TempDir(), Grants: []Grant{grant}}
				dir := receiptDir(cfg)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				name := "other.json"
				if same {
					name = receiptID(req.Peer, req.ID) + ".json"
				}
				entry := receipt{Digest: strings.Repeat("a", 64), Grant: tc.grantID, Action: tc.action, Status: "completed", Result: json.RawMessage(tc.result)}
				if err := save(filepath.Join(dir, name), entry); err != nil {
					t.Fatal(err)
				}
				err := CheckBudget(cfg, req)
				if tc.unavailable && !errors.Is(err, ErrUnavailable) {
					t.Fatalf("relevant malformed usage was not unavailable: %v", err)
				}
				if !tc.unavailable && err != nil {
					t.Fatalf("unrelated result blocked budget preflight: %v", err)
				}
			})
		}
	}
}
