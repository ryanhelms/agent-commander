package device

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHandoffTraceUsesOptInAndOpaqueIDs(t *testing.T) {
	t.Setenv("AC_HANDOFF_TRACE", "")
	var out bytes.Buffer
	a := Agent{cfg: Config{Dir: t.TempDir(), Log: slog.New(slog.NewJSONHandler(&out, nil))}}
	child := "0123456789abcdef0123456789abcdef"
	start := time.Now()
	end := start.Add(time.Millisecond)
	a.traceHandoff("sender", "discover", child, "", start, end, true)
	if out.Len() != 0 {
		t.Fatal("logged without opt-in")
	}
	if err := os.WriteFile(filepath.Join(a.cfg.Dir, "handoff-trace.enabled"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.traceHandoff("sender", "discover", "caller-defined-input", "", start, end, true)
	if out.Len() != 0 {
		t.Fatal("logged a nonstandard child identifier")
	}
	a.traceHandoff("sender", "discover", child, "caller-defined-input", start, end, true)
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["msg"] != "handoff_trace" || row["child"] != child || row["request"] != "" ||
		row["stage"] != "discover" || row["elapsed_us"] != float64(1000) || row["ok"] != true {
		t.Fatalf("unexpected handoff trace: %v", row)
	}
}
