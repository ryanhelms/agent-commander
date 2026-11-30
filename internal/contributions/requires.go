package contributions

import (
	"errors"
	"strconv"
	"strings"
)

// A version range in a manifest's requires.plugins. The host reads a small,
// fixed set of forms, all on dotted numeric versions: "*" for any version,
// "1.2.3" for exactly 1.2.3, "^1.2" for 1.2.0 or later before 2.0.0 (before
// 0.3.0 for "^0.2"), "~1.2" for 1.2.0 or later before 1.3.0, and ">=1.2.3"
// for 1.2.3 or later.
//
// Missing parts count as 0. A pre-release or build suffix on the installed
// version ("1.2.3-beta", "1.2.3+mac") is compared by its numbers alone, so a
// range never refuses a build tag.
type versionRange struct {
	op    byte // '*', '=', '^', '~' or '>'
	floor [3]int
}

// CheckRange reports whether a requires.plugins range is one the host reads.
func CheckRange(text string) error {
	_, err := parseRange(text)
	return err
}

// Satisfies reports whether version falls in the range. A range the host
// cannot read, or a version with no leading number, never matches.
func Satisfies(version, text string) bool {
	r, err := parseRange(text)
	if err != nil {
		return false
	}
	if r.op == '*' {
		return true
	}
	v, ok := numbers(version, true)
	if !ok {
		return false
	}
	switch r.op {
	case '=':
		return v == r.floor
	case '>':
		return compare(v, r.floor) >= 0
	case '~':
		return compare(v, r.floor) >= 0 && v[0] == r.floor[0] && v[1] == r.floor[1]
	default: // '^': the first non-zero part may not change.
		if compare(v, r.floor) < 0 {
			return false
		}
		switch {
		case r.floor[0] != 0:
			return v[0] == r.floor[0]
		case r.floor[1] != 0:
			return v[0] == 0 && v[1] == r.floor[1]
		default:
			return v[0] == 0 && v[1] == 0 && v[2] == r.floor[2]
		}
	}
}

var errRange = errors.New(`a version range is "*", "1.2.3", "^1.2", "~1.2" or ">=1.2.3"`)

func parseRange(text string) (versionRange, error) {
	text = strings.TrimSpace(text)
	if text == "*" {
		return versionRange{op: '*'}, nil
	}
	r := versionRange{op: '='}
	switch {
	case strings.HasPrefix(text, ">="):
		r.op, text = '>', text[2:]
	case strings.HasPrefix(text, "^"):
		r.op, text = '^', text[1:]
	case strings.HasPrefix(text, "~"):
		r.op, text = '~', text[1:]
	}
	floor, ok := numbers(text, false)
	if !ok {
		return versionRange{}, errRange
	}
	r.floor = floor
	return r, nil
}

// numbers reads up to three dotted numbers. With suffix, the text after the
// numbers may hold a "-" or "+" suffix, which is ignored.
func numbers(text string, suffix bool) ([3]int, bool) {
	var out [3]int
	if suffix {
		if i := strings.IndexAny(text, "-+"); i >= 0 {
			text = text[:i]
		}
	}
	parts := strings.Split(text, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, part := range parts {
		if part == "" || len(part) > 9 || strings.TrimLeft(part, "0123456789") != "" {
			return out, false
		}
		out[i], _ = strconv.Atoi(part)
	}
	return out, true
}

func compare(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
