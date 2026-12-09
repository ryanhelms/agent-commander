package networkclient

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSubmitAttemptErrorPreservesCauseAndQuotesID(t *testing.T) {
	err := SubmitAttemptError("id\ninjected", context.Canceled)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), `"id\ninjected"`) || strings.Contains(err.Error(), "id\ninjected") || !strings.Contains(err.Error(), "commander_network_receipt") || !strings.Contains(err.Error(), "network-receipt") {
		t.Fatalf("uncertain error: %q", err)
	}
}
