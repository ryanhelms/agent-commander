//go:build darwin && cgo

package brokertransport

/*
#cgo CFLAGS: -fobjc-arc -fblocks
#cgo LDFLAGS: -framework Foundation -framework Security
#include "bridge.h"
*/
import "C"

import (
	"context"
	"time"

	"agentcommander/internal/brokertransport/driver"
)

// Probe attempts a non-secret handshake using this Go process's own fixed
// service role. It sends no security state and is not an admission decision.
// An interrupted OS signature check can outlive the caller; if it returns,
// the background starter closes its connection instead of publishing it.
func Probe(ctx context.Context) error {
	return driver.Run(ctx, func() driver.Session {
		handle := C.ac_probe_start()
		if handle == nil {
			return nil
		}
		return nativeSession{handle}
	})
}

type nativeSession struct{ handle *C.ac_probe }

func (s nativeSession) Wait(interval time.Duration) int {
	return int(C.ac_probe_wait(s.handle, C.int(interval.Milliseconds())))
}
func (s nativeSession) Close() { C.ac_probe_close(s.handle) }
