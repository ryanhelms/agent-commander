package argumentdigest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"strings"
)

const (
	MinKeySize       = 32
	MaxKeySize       = 64
	MaxContextFields = 32
	MaxContextBytes  = 64 << 10
)

// MACV1 authenticates a versioned key ID, ordered context and strict v1 arguments.
// The caller must supply trusted context in a fixed typed order, generate and
// securely manage a cryptographically random key of 32 to 64 bytes, bind these
// exact effective arguments to execution, and check policy independently.
// Context fields and arguments are encoded as a count and length-prefixed bytes.
// Key IDs use "v1:" followed by 1 to 64 ASCII letters, digits, '.', '_' or '-'.
func MACV1(keyID string, key []byte, context [][]byte, raw []byte) ([sha256.Size]byte, error) {
	var result [sha256.Size]byte
	if len(key) < MinKeySize || len(key) > MaxKeySize || !validKeyID(keyID) || len(context) == 0 || len(context) > MaxContextFields {
		return result, ErrInvalid
	}
	total := 0
	for _, field := range context {
		if len(field) == 0 || len(field) > MaxContextBytes-total {
			return result, ErrInvalid
		}
		total += len(field)
	}
	canonical, err := CanonicalV1(raw)
	if err != nil {
		return result, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(Version))
	writeSize(mac, uint64(len(keyID)))
	mac.Write([]byte(keyID))
	writeSize(mac, uint64(len(context)))
	for _, field := range context {
		writeSize(mac, uint64(len(field)))
		mac.Write(field)
	}
	writeSize(mac, uint64(len(canonical)))
	mac.Write(canonical)
	copy(result[:], mac.Sum(nil))
	return result, nil
}

func writeSize(h hash.Hash, size uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], size)
	h.Write(b[:])
}

// VerifyV1 recomputes and compares a fixed-size tag in constant time.
func VerifyV1(keyID string, key []byte, context [][]byte, raw, tag []byte) (bool, error) {
	if len(tag) != sha256.Size {
		return false, ErrInvalid
	}
	got, err := MACV1(keyID, key, context, raw)
	if err != nil {
		return false, err
	}
	return hmac.Equal(got[:], tag), nil
}

func validKeyID(id string) bool {
	if !strings.HasPrefix(id, "v1:") || len(id) < 4 || len(id) > 67 {
		return false
	}
	for _, c := range id[3:] {
		if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') && !('0' <= c && c <= '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
