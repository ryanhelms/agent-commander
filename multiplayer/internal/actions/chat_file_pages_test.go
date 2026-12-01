package actions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestManagedChatIndexResumesAtVerifiedUTF8Boundary(t *testing.T) {
	dir := t.TempDir()
	bodyPath := filepath.Join(dir, "body")
	// The rune straddles a hash block, and three index passes force a durable restart.
	data := append(bytes.Repeat([]byte("x"), managedChatBlockBytes-1), []byte("€")...)
	data = append(data, bytes.Repeat([]byte("y"), managedChatBlockBytes)...)
	if err := os.WriteFile(bodyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	body, err := os.Open(bodyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	sum := sha256.Sum256(data)
	attachment := ChatAttachment{Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	stamp, err := chatFileBodyStamp(body, attachment.Size)
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(dir, "verified-blocks")
	for pass := 1; pass <= 3; pass++ {
		done, err := advanceManagedChatBlockIndex(t.Context(), indexPath, body, attachment, stamp, 1)
		if err != nil || done != (pass == 3) {
			t.Fatalf("index pass %d: done=%t, error=%v", pass, done, err)
		}
		if !done {
			if _, err := os.Stat(indexPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial index was visible after pass %d: %v", pass, err)
			}
		}
	}
	index, err := os.Open(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	offset := int64(managedChatBlockBytes - 1)
	checked := &managedChatBlockReader{body: body, index: index, size: attachment.Size, offset: offset}
	if got, err := io.ReadAll(checked); err != nil || !bytes.Equal(got, data[offset:]) {
		t.Fatalf("verified range length %d, error=%v", len(got), err)
	}
	data[offset+2] = '!'
	if err := os.WriteFile(bodyPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	checked = &managedChatBlockReader{body: body, index: index, size: attachment.Size, offset: offset + 2}
	if got, err := io.ReadAll(checked); len(got) != 0 || !errors.Is(err, ErrInvalid) {
		t.Fatalf("unverified bytes were accepted: %q, error=%v", got, err)
	}
}
