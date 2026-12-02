package argumentdigest

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"
)

// ObjectMemberMaxInput (16 MiB) and ObjectMemberMaxCount (131,072) bound the
// separate, validation-only large-object profile. CanonicalV1's limits are
// unchanged, including its 64 KiB limit per wrapped member.
const (
	ObjectMemberMaxInput = 16 << 20
	ObjectMemberMaxCount = 131072
)

// ValidateObjectMembersV1 checks a bounded JSON object whose total size may
// exceed CanonicalV1's input limit. Each individual key/value member, wrapped
// as an object, must fit and pass CanonicalV1; decoded keys across all members
// must be unique under the same Unicode simple folding used by that function.
// It returns no canonical bytes and does not authenticate input, bind an
// operation, or establish permission. Numbers remain lexical, as in
// CanonicalV1; consumers must validate their own types and numeric ranges.
func ValidateObjectMembersV1(raw []byte) error {
	if len(raw) == 0 || len(raw) > ObjectMemberMaxInput || !utf8.Valid(raw) {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return ErrInvalid
	}
	seen := make(map[string]struct{})
	for dec.More() {
		if len(seen) >= ObjectMemberMaxCount {
			return ErrInvalid
		}
		start := dec.InputOffset()
		token, err := dec.Token()
		if err != nil {
			return ErrInvalid
		}
		key, ok := token.(string)
		if !ok {
			return ErrInvalid
		}
		keyRaw := raw[start:dec.InputOffset()]
		quote := bytes.IndexByte(keyRaw, '"')
		if quote < 0 {
			return ErrInvalid
		}
		keyRaw = keyRaw[quote:]
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return ErrInvalid
		}
		// The limits below also make the length calculation safe from overflow.
		if len(keyRaw) > MaxInput || len(value) > MaxInput || len(keyRaw)+len(value)+3 > MaxInput {
			return ErrInvalid
		}
		member := make([]byte, 0, len(keyRaw)+len(value)+3)
		member = append(member, '{')
		member = append(member, keyRaw...)
		member = append(member, ':')
		member = append(member, value...)
		member = append(member, '}')
		if _, err := CanonicalV1(member); err != nil {
			return ErrInvalid
		}
		folded := foldName(key)
		if _, exists := seen[folded]; exists {
			return ErrInvalid
		}
		seen[folded] = struct{}{}
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') {
		return ErrInvalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return ErrInvalid
	}
	return nil
}
