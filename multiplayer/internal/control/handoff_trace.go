package control

import (
	"log"
	"os"
	"regexp"
	"time"
)

var handoffTraceChildID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func handoffTraceEnabled() bool { return os.Getenv("AC_HANDOFF_TRACE") == "1" }

// Both query variants have the same scan shape. The disabled variant does no
// workspace lookup. The stage records use only the existing correlation ID.
func (s *Service) handoffWorkspaceField() string {
	if !s.traceHandoffs {
		return "false"
	}
	return `c.action='agent.handoff' AND EXISTS (
		SELECT FROM mp_resources r WHERE r.id=c.resource AND r.workspace_id<>'')`
}

func (s *Service) logHandoffStage(stage, child string, started, ended time.Time) {
	if s.traceHandoffs && handoffTraceChildID.MatchString(child) {
		log.Printf("handoff_trace side=relay stage=%s child=%s elapsed_us=%d at=%s", stage, child,
			ended.Sub(started).Microseconds(), ended.UTC().Format(time.RFC3339Nano))
	}
}
