package device

import (
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var handoffTraceID = regexp.MustCompile("^[a-f0-9]{32}$")

// The per-server marker enables a pilot without restarting the signed helper.
// The network logger keeps the trace private and rotates it by size.
func (a *Agent) handoffTraceEnabled() bool {
	if a.cfg.Log == nil {
		return false
	}
	if os.Getenv("AC_HANDOFF_TRACE") == "1" {
		return true
	}
	info, err := os.Stat(filepath.Join(a.cfg.Dir, "handoff-trace.enabled"))
	return err == nil && info.Mode().IsRegular()
}

func (a *Agent) traceHandoff(side, stage, child, request string, started, ended time.Time, ok bool) {
	if !handoffTraceID.MatchString(child) || !a.handoffTraceEnabled() {
		return
	}
	if !handoffTraceID.MatchString(request) {
		request = ""
	}
	a.cfg.Log.Info("handoff_trace", "side", side, "stage", stage, "child", child, "request", request,
		"at", ended.UTC(), "elapsed_us", ended.Sub(started).Microseconds(), "ok", ok)
}

func traceSubmission(a *Agent, stage string, wire outbound, started, ended time.Time, ok bool) {
	for _, child := range wire.Children {
		if child.Action == "agent.handoff" {
			a.traceHandoff("sender", stage, child.ID, wire.ID, started, ended, ok)
		}
	}
}
