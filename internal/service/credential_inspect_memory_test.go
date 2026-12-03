package service

import (
	"bytes"
	"errors"
	"testing"
)

// These fixtures are in memory and contain synthetic credentials only.
type inspectCredentialSource struct {
	value  []byte
	exists bool
	err    error
	reads  int
}

func (s *inspectCredentialSource) ReadEntry(string, int64) ([]byte, bool, error) {
	s.reads++
	return bytes.Clone(s.value), s.exists, s.err
}

type inspectCredentialTarget struct {
	value  []byte
	onRead func()
}

func (s *inspectCredentialTarget) ReadEntry(string, int64) ([]byte, bool, error) {
	if s.onRead != nil {
		s.onRead()
	}
	return bytes.Clone(s.value), true, nil
}

func (*inspectCredentialTarget) UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error {
	return errors.New("unexpected write")
}

func TestCredentialInspectionRechecksSourceMemory(t *testing.T) {
	initial := []byte(`{"tokens":{"synthetic":"worker-a"},"receipts":{},"other":"before"}`)
	stage, err := credentialStageBytes(initial)
	if err != nil {
		t.Fatal(err)
	}
	readFailure := errors.New("synthetic source read failure")
	for _, tc := range []struct {
		name   string
		change func(*inspectCredentialSource)
		want   error
	}{
		{"credential changed", func(s *inspectCredentialSource) {
			s.value = []byte(`{"tokens":{"synthetic":"worker-b"},"receipts":{},"other":"before"}`)
		}, ErrCredentialSourceChanged},
		{"receipt changed", func(s *inspectCredentialSource) {
			s.value = []byte(`{"tokens":{"synthetic":"worker-a"},"receipts":{"sample":{"intent":"synthetic","target":"run-a"}},"other":"before"}`)
		}, ErrCredentialSourceChanged},
		{"unrelated state changed", func(s *inspectCredentialSource) {
			s.value = []byte(`{"tokens":{"synthetic":"worker-a"},"receipts":{},"other":"after"}`)
		}, nil},
		{"source disappeared", func(s *inspectCredentialSource) { s.exists = false }, ErrCredentialSourceMissing},
		{"source read failed", func(s *inspectCredentialSource) { s.err = readFailure }, readFailure},
		{"source became malformed", func(s *inspectCredentialSource) { s.value = []byte(`{"tokens":`) }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &inspectCredentialSource{value: bytes.Clone(initial), exists: true}
			target := &inspectCredentialTarget{value: stage, onRead: func() { tc.change(source) }}
			err := inspectLegacyCredentials(target, source)
			if tc.name == "source became malformed" {
				if err == nil {
					t.Fatal("malformed second source read was accepted")
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if source.reads != 2 {
				t.Fatalf("source reads %d, want 2", source.reads)
			}
		})
	}
}
