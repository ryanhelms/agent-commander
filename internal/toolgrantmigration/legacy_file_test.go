package toolgrantmigration

import (
	"bytes"
	"errors"
	"testing"
)

type changingLegacySource struct {
	first, second []byte
	err           error
	reads         int
}

func (s *changingLegacySource) ReadEntry(name string, limit int64) ([]byte, bool, error) {
	if name != legacyGrantFile || limit != maxBytes {
		panic("unexpected legacy file request")
	}
	s.reads++
	if s.err != nil {
		return nil, false, s.err
	}
	if s.reads == 1 {
		return bytes.Clone(s.first), s.first != nil, nil
	}
	return bytes.Clone(s.second), s.second != nil, nil
}

func TestStageLegacyFileDetectsChangeAndPreservesStagedCopy(t *testing.T) {
	old := []byte(`{"projects":[]}`)
	newer := []byte("{\n\"projects\": []\n}")
	for _, after := range [][]byte{newer, nil} {
		source := &changingLegacySource{first: old, second: after}
		target := &memoryStore{}
		if err := stageLegacyFile(target, source); !errors.Is(err, ErrLegacyChanged) {
			t.Fatalf("changed source: %v", err)
		}
		if !bytes.Equal(target.data, old) {
			t.Fatal("staged bytes changed or were removed")
		}
	}
}

func TestStageLegacyFileMissingAndReadFailureDoNotCreateCopy(t *testing.T) {
	for _, source := range []*changingLegacySource{{}, {err: errors.New("inventory unavailable")}} {
		target := &memoryStore{}
		if err := stageLegacyFile(target, source); err == nil {
			t.Fatal("accepted unavailable source")
		}
		if target.data != nil {
			t.Fatal("unavailable source created a staged record")
		}
	}
}
