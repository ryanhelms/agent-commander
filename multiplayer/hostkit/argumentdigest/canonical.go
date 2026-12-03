// Package argumentdigest implements a bounded, versioned JSON representation
// and an HMAC primitive. It does not authenticate callers, apply defaults,
// validate a schema, or establish that the encoded arguments will be executed.
package argumentdigest

import (
	"bytes"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// Version identifies this encoding, which is deliberately not RFC 8785.
	Version   = "commander-argument-hmac-sha256-v1"
	MaxInput  = 64 << 10
	MaxDepth  = 64
	MaxNumber = 128
	MaxValues = 16384
)

var ErrInvalid = errors.New("invalid canonical arguments")

type member struct {
	key   string
	value node
}
type node struct {
	kind   byte
	value  string
	array  []node
	object []member
}
type parser struct {
	raw             []byte
	pos, values     int
	validationOnly  bool
	minimumBytes    int
	validationLimit int
}

// CanonicalV1 parses one JSON object and returns its v1 bytes. Numeric source
// lexemes are preserved: 1, 1.0, and 1e0 are distinct. Strings are decoded to
// Unicode scalars, with no Unicode normalization. Member names that are equal
// under Unicode simple case folding are rejected within each object. The
// runtime's Unicode tables determine that conservative rejection set; future
// table updates may reject a previously accepted input. Keys sort by their decoded
// UTF-8 bytes. Quote, backslash, and control characters are escaped; all other
// Unicode scalars are emitted as UTF-8. Inputs whose canonical output would
// exceed MaxInput are rejected, so accepted output can be parsed again. The
// result may contain secret data.
// A caller must still validate and bind the exact effective values executed;
// rejecting case aliases does not make an unrelated decoder safe.
func CanonicalV1(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > MaxInput || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	p := parser{raw: raw}
	p.space()
	if p.pos == len(raw) || raw[p.pos] != '{' {
		return nil, ErrInvalid
	}
	n, err := p.parse(1)
	if err != nil {
		return nil, ErrInvalid
	}
	p.space()
	if p.pos != len(raw) {
		return nil, ErrInvalid
	}
	var out bytes.Buffer
	writeNode(&out, n)
	if out.Len() > MaxInput {
		return nil, ErrInvalid
	}
	return out.Bytes(), nil
}

// ValidateNetworkObject rejects duplicate decoded names and invalid Unicode
// without producing canonical bytes. Exact decoded duplicate names are rejected, while distinct names with
// different case remain valid. The input may contain arbitrarily much whitespace
// or escaping: only
// a lower bound on its eventual re-encoded size is limited to 1 MiB, matching
// the network device's request-body ceiling. The device still checks the actual
// encoded body; this function does not authorize or authenticate a request.
// Raw input work is linear in its size; transport and SDK parsing happen first.
// It is not a substitute for a MAC or an effective-value schema binder.
func ValidateNetworkObject(raw []byte) error {
	return validateObject(raw, networkBodyLimit)
}

// MigrationObjectMaxInput bounds the separate reject-only migration profile.
const MigrationObjectMaxInput = 16 << 20

// ValidateMigrationObject rejects invalid Unicode and exact decoded duplicate
// names at every depth, while preserving case-distinct names. It checks one
// object with a hard raw size limit and the same depth limit as network JSON.
// It does not validate typed fields, authenticate bytes or authorize migration.
func ValidateMigrationObject(raw []byte) error {
	if len(raw) > MigrationObjectMaxInput {
		return ErrInvalid
	}
	return validateObject(raw, MigrationObjectMaxInput)
}

func validateObject(raw []byte, limit int) error {
	if len(raw) == 0 || !utf8.Valid(raw) {
		return ErrInvalid
	}
	p := parser{raw: raw, validationOnly: true, validationLimit: limit}
	p.space()
	if p.pos == len(raw) || raw[p.pos] != '{' {
		return ErrInvalid
	}
	if _, err := p.parse(1); err != nil {
		return ErrInvalid
	}
	p.space()
	if p.pos != len(raw) {
		return ErrInvalid
	}
	return nil
}

const networkBodyLimit = 1 << 20
const networkJSONMaxDepth = 10000 // encoding/json's nesting limit

// A decoded string needs at least its UTF-8 bytes plus quotes on re-encoding.
// Containers, keys and scalars likewise consume at least these bytes; omitted
// commas and escaping only make the final encoding larger.
func (p *parser) addMinimum(n int) bool {
	if !p.validationOnly {
		return true
	}
	if n > p.validationLimit-p.minimumBytes {
		return false
	}
	p.minimumBytes += n
	return true
}

func (p *parser) space() {
	for p.pos < len(p.raw) {
		switch p.raw[p.pos] {
		case ' ', '\n', '\r', '\t':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) parse(depth int) (node, error) {
	p.space()
	p.values++
	if (!p.validationOnly && (depth > MaxDepth || p.values > MaxValues)) || (p.validationOnly && depth > networkJSONMaxDepth+1) || p.pos >= len(p.raw) {
		return node{}, ErrInvalid
	}
	switch p.raw[p.pos] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		s, err := p.string()
		if err == nil && !p.addMinimum(len(s)+2) {
			err = ErrInvalid
		}
		return node{kind: 's', value: s}, err
	case 't':
		return p.literal("true")
	case 'f':
		return p.literal("false")
	case 'n':
		return p.literal("null")
	default:
		return p.number()
	}
}

func (p *parser) literal(s string) (node, error) {
	if !bytes.HasPrefix(p.raw[p.pos:], []byte(s)) || !p.addMinimum(len(s)) {
		return node{}, ErrInvalid
	}
	p.pos += len(s)
	return node{kind: 'l', value: s}, nil
}

func (p *parser) object(depth int) (node, error) {
	if p.validationOnly && depth > networkJSONMaxDepth {
		return node{}, ErrInvalid
	}
	if !p.addMinimum(2) {
		return node{}, ErrInvalid
	}
	p.pos++
	p.space()
	out := node{kind: 'o'}
	seen := make(map[string]struct{})
	if p.take('}') {
		return out, nil
	}
	for {
		p.space()
		if p.pos >= len(p.raw) || p.raw[p.pos] != '"' {
			return node{}, ErrInvalid
		}
		key, err := p.string()
		if err != nil {
			return node{}, err
		}
		if !p.addMinimum(len(key) + 3) {
			return node{}, ErrInvalid
		}
		folded := key
		if !p.validationOnly {
			folded = foldName(key)
		}
		if _, exists := seen[folded]; exists {
			return node{}, ErrInvalid
		}
		seen[folded] = struct{}{}
		p.space()
		if !p.take(':') {
			return node{}, ErrInvalid
		}
		value, err := p.parse(depth + 1)
		if err != nil {
			return node{}, err
		}
		if !p.validationOnly {
			out.object = append(out.object, member{key: key, value: value})
		}
		p.space()
		if p.take('}') {
			break
		}
		if !p.take(',') {
			return node{}, ErrInvalid
		}
	}
	sort.Slice(out.object, func(i, j int) bool { return out.object[i].key < out.object[j].key })
	return out, nil
}

// foldName uses the least rune in each Unicode simple-fold cycle, matching the
// equivalence used by Go's case-insensitive JSON struct field matching. Map
// lookup makes duplicate detection linear in the total decoded key length.
func foldName(name string) string {
	var folded strings.Builder
	folded.Grow(len(name))
	for _, r := range name {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
		folded.WriteRune(r)
	}
	return folded.String()
}

func (p *parser) array(depth int) (node, error) {
	if p.validationOnly && depth > networkJSONMaxDepth {
		return node{}, ErrInvalid
	}
	if !p.addMinimum(2) {
		return node{}, ErrInvalid
	}
	p.pos++
	p.space()
	out := node{kind: 'a'}
	if p.take(']') {
		return out, nil
	}
	for {
		value, err := p.parse(depth + 1)
		if err != nil {
			return node{}, err
		}
		if !p.validationOnly {
			out.array = append(out.array, value)
		}
		p.space()
		if p.take(']') {
			break
		}
		if !p.take(',') {
			return node{}, ErrInvalid
		}
	}
	return out, nil
}

func (p *parser) take(c byte) bool {
	if p.pos < len(p.raw) && p.raw[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

func (p *parser) string() (string, error) {
	p.pos++
	var out []byte
	for p.pos < len(p.raw) {
		if p.validationOnly && len(out) > p.validationLimit-p.minimumBytes {
			return "", ErrInvalid
		}
		c := p.raw[p.pos]
		p.pos++
		if c == '"' {
			return string(out), nil
		}
		if c < 0x20 {
			return "", ErrInvalid
		}
		if c != '\\' {
			out = append(out, c)
			continue
		}
		if p.pos >= len(p.raw) {
			return "", ErrInvalid
		}
		esc := p.raw[p.pos]
		p.pos++
		switch esc {
		case '"', '\\', '/':
			out = append(out, esc)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, ok := p.hex4()
			if !ok {
				return "", ErrInvalid
			}
			if r >= 0xD800 && r <= 0xDBFF {
				if p.pos+2 > len(p.raw) || p.raw[p.pos] != '\\' || p.raw[p.pos+1] != 'u' {
					return "", ErrInvalid
				}
				p.pos += 2
				low, ok := p.hex4()
				if !ok || low < 0xDC00 || low > 0xDFFF {
					return "", ErrInvalid
				}
				r = utf16.DecodeRune(r, low)
			} else if r >= 0xDC00 && r <= 0xDFFF {
				return "", ErrInvalid
			}
			out = utf8.AppendRune(out, r)
		default:
			return "", ErrInvalid
		}
	}
	return "", ErrInvalid
}

func (p *parser) hex4() (rune, bool) {
	if p.pos+4 > len(p.raw) {
		return 0, false
	}
	var result rune
	for _, c := range p.raw[p.pos : p.pos+4] {
		result <<= 4
		switch {
		case c >= '0' && c <= '9':
			result += rune(c - '0')
		case c >= 'a' && c <= 'f':
			result += rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			result += rune(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	p.pos += 4
	return result, true
}

func digit(c byte) bool { return c >= '0' && c <= '9' }
func (p *parser) number() (node, error) {
	start := p.pos
	p.take('-')
	if p.pos >= len(p.raw) {
		return node{}, ErrInvalid
	}
	if p.take('0') {
		if p.pos < len(p.raw) && digit(p.raw[p.pos]) {
			return node{}, ErrInvalid
		}
	} else {
		if p.raw[p.pos] < '1' || p.raw[p.pos] > '9' {
			return node{}, ErrInvalid
		}
		for p.pos < len(p.raw) && digit(p.raw[p.pos]) {
			p.pos++
		}
	}
	if p.take('.') {
		startDigits := p.pos
		for p.pos < len(p.raw) && digit(p.raw[p.pos]) {
			p.pos++
		}
		if p.pos == startDigits {
			return node{}, ErrInvalid
		}
	}
	if p.pos < len(p.raw) && (p.raw[p.pos] == 'e' || p.raw[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.raw) && (p.raw[p.pos] == '+' || p.raw[p.pos] == '-') {
			p.pos++
		}
		startDigits := p.pos
		for p.pos < len(p.raw) && digit(p.raw[p.pos]) {
			p.pos++
		}
		if p.pos == startDigits {
			return node{}, ErrInvalid
		}
	}
	length := p.pos - start
	if (!p.validationOnly && length > MaxNumber) || !p.addMinimum(length) {
		return node{}, ErrInvalid
	}
	if p.validationOnly {
		return node{kind: 'n'}, nil
	}
	return node{kind: 'n', value: string(p.raw[start:p.pos])}, nil
}

const hexDigits = "0123456789abcdef"

func writeString(out *bytes.Buffer, s string) {
	out.WriteByte('"')
	for _, c := range []byte(s) {
		switch {
		case c == '"' || c == '\\':
			out.WriteByte('\\')
			out.WriteByte(c)
		case c < 0x20:
			out.WriteString("\\u00")
			out.WriteByte(hexDigits[c>>4])
			out.WriteByte(hexDigits[c&15])
		default:
			out.WriteByte(c)
		}
	}
	out.WriteByte('"')
}
func writeNode(out *bytes.Buffer, n node) {
	switch n.kind {
	case 's':
		writeString(out, n.value)
	case 'l', 'n':
		out.WriteString(n.value)
	case 'a':
		out.WriteByte('[')
		for i, v := range n.array {
			if i > 0 {
				out.WriteByte(',')
			}
			writeNode(out, v)
		}
		out.WriteByte(']')
	case 'o':
		out.WriteByte('{')
		for i, v := range n.object {
			if i > 0 {
				out.WriteByte(',')
			}
			writeString(out, v.key)
			out.WriteByte(':')
			writeNode(out, v.value)
		}
		out.WriteByte('}')
	}
}
