package localapi

import (
	"encoding/json"
	"errors"
)

// PreparedJSON owns immutable, validated JSON bytes. DoOnce sends these bytes
// directly; its constructor copies the caller's buffer.
type PreparedJSON struct{ raw string }

func NewPreparedJSON(raw []byte) (PreparedJSON, error) {
	if !json.Valid(raw) {
		return PreparedJSON{}, errors.New("invalid prepared JSON")
	}
	return PreparedJSON{raw: string(raw)}, nil
}

// MarshalJSON keeps the type usable by callers that only inspect JSON.
func (p PreparedJSON) MarshalJSON() ([]byte, error) {
	if !json.Valid([]byte(p.raw)) {
		return nil, errors.New("invalid prepared JSON")
	}
	return []byte(p.raw), nil
}
