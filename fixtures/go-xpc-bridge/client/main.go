//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -fobjc-arc -fblocks -I../../../internal/brokertransport
#cgo LDFLAGS: -framework Foundation -framework Security
#include <stdlib.h>
#include "bridge.h"
ac_probe *ac_fixture_start(const char *, const char *, int);
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
	"unsafe"

	"agentcommander/internal/brokertransport/driver"
)

type session struct{ handle *C.ac_probe }

func (s session) Wait(interval time.Duration) int {
	return int(C.ac_probe_wait(s.handle, C.int(interval.Milliseconds())))
}
func (s session) Close() { C.ac_probe_close(s.handle) }

func main() {
	if len(os.Args) != 5 {
		os.Exit(2)
	}
	version, err := strconv.Atoi(os.Args[3])
	if err != nil {
		os.Exit(2)
	}
	limit, err := strconv.Atoi(os.Args[4])
	if err != nil || limit <= 0 || limit > 5000 {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limit)*time.Millisecond)
	defer cancel()
	err = driver.Run(ctx, func() driver.Session {
		name, hash := C.CString(os.Args[1]), C.CString(os.Args[2])
		defer C.free(unsafe.Pointer(name))
		defer C.free(unsafe.Pointer(hash))
		handle := C.ac_fixture_start(name, hash, C.int(version))
		if handle == nil {
			return nil
		}
		return session{handle}
	})
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(os.Stderr, "diagnostic deadline")
		os.Exit(3)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "diagnostic unavailable")
		os.Exit(1)
	}
	fmt.Println("diagnostic complete")
}
