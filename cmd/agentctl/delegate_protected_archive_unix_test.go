//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestOldServiceArchiveFailureReapsProducer(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyRead.Close()
	defer readyWrite.Close()
	producer := exec.CommandContext(ctx, executable, "-test.run=^TestOldServiceArchiveHelper$")
	producer.Env = []string{"AGENT_COMMANDER_TEST_INTEGRATION=1", "AC_OLD_ARCHIVE_HELPER=producer"}
	producer.ExtraFiles = []*os.File{readyWrite}
	extractor := exec.CommandContext(ctx, executable, "-test.run=^TestOldServiceArchiveHelper$")
	extractor.Env = []string{"AGENT_COMMANDER_TEST_INTEGRATION=1", "AC_OLD_ARCHIVE_HELPER=extractor"}
	extractor.ExtraFiles = []*os.File{readyRead}
	if err := runOldServiceArchive(producer, extractor); err == nil || !strings.Contains(err.Error(), "producer-pipe-full") || ctx.Err() != nil || producer.ProcessState == nil {
		t.Fatalf("expected bounded failure with reaped producer: %v, context %v", err, ctx.Err())
	}
}

func TestOldServiceArchiveHelper(t *testing.T) {
	if os.Getenv("AGENT_COMMANDER_TEST_INTEGRATION") != "1" {
		t.Skip("set AGENT_COMMANDER_TEST_INTEGRATION=1")
	}
	switch os.Getenv("AC_OLD_ARCHIVE_HELPER") {
	case "producer":
		if err := syscall.SetNonblock(1, true); err != nil {
			os.Exit(3)
		}
		block := make([]byte, 32<<10)
		for {
			_, err := syscall.Write(1, block)
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
				if _, err := syscall.Write(3, []byte{1}); err != nil {
					os.Exit(4)
				}
				<-time.After(30 * time.Second)
				os.Exit(5)
			}
			if err != nil && !errors.Is(err, syscall.EINTR) {
				os.Exit(1)
			}
		}
	case "extractor":
		var signal [1]byte
		if n, err := syscall.Read(3, signal[:]); err != nil || n != 1 || signal[0] != 1 {
			os.Exit(4)
		}
		_, _ = fmt.Fprint(os.Stderr, "producer-pipe-full")
		os.Exit(2)
	default:
		t.Skip("archive helper subprocess")
	}
}
