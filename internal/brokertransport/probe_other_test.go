//go:build !darwin || !cgo

package brokertransport

import (
	"context"
	"errors"
	"testing"
)

func TestUnsupportedFailsClosed(t *testing.T) {
	if !errors.Is(Probe(context.Background()), ErrUnavailable) {
		t.Fatal("unsupported probe was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(Probe(ctx), context.Canceled) {
		t.Fatal("cancellation was lost")
	}
}
