// Package registry holds the relay's named extension points. Each point lists
// the compiled-in implementations by name and contract version, so a binary
// refuses to start when two share a name or one was written for another
// contract. Third-party implementations are a later phase.
package registry

import (
	"errors"
	"fmt"
	"regexp"
)

var (
	// ErrDuplicate means two implementations of one point share a name.
	ErrDuplicate = errors.New("duplicate implementation name")
	// ErrIncompatible means an implementation targets another contract version.
	ErrIncompatible = errors.New("incompatible implementation version")
	// ErrInvalid means a point or entry is malformed.
	ErrInvalid = errors.New("invalid registration")
	// ErrUnknown means no implementation has the requested name.
	ErrUnknown = errors.New("unknown implementation")
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// Entry is one implementation. Version is the contract major version it was
// written against, from 1.
type Entry[T any] struct {
	Name    string
	Version int
	Impl    T
}

// Point is one extension point: its name, the contract major version this
// binary speaks, and its implementations in registration order. Order is kept
// because some points, such as discovery, rank earlier entries first.
type Point[T any] struct {
	name    string
	version int
	entries []Entry[T]
}

// New checks every entry against the point and returns the first problem: an
// invalid name, a repeated name or a version other than the point's own.
func New[T any](name string, version int, entries ...Entry[T]) (*Point[T], error) {
	if !namePattern.MatchString(name) || version < 1 {
		return nil, fmt.Errorf("%w: point %q version %d", ErrInvalid, name, version)
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		switch {
		case !namePattern.MatchString(e.Name):
			return nil, fmt.Errorf("%w: %s implementation %q", ErrInvalid, name, e.Name)
		case seen[e.Name]:
			return nil, fmt.Errorf("%w: %s has two implementations named %q", ErrDuplicate, name, e.Name)
		case e.Version != version:
			return nil, fmt.Errorf("%w: %s implementation %q targets version %d, this build speaks version %d", ErrIncompatible, name, e.Name, e.Version, version)
		}
		seen[e.Name] = true
	}
	return &Point[T]{name: name, version: version, entries: append([]Entry[T](nil), entries...)}, nil
}

// Name returns the point's name.
func (p *Point[T]) Name() string { return p.name }

// Version returns the contract major version the point speaks.
func (p *Point[T]) Version() int { return p.version }

// Lookup returns the implementation with this name.
func (p *Point[T]) Lookup(name string) (T, error) {
	for _, e := range p.entries {
		if e.Name == name {
			return e.Impl, nil
		}
	}
	var zero T
	return zero, fmt.Errorf("%w: %s has no implementation named %q", ErrUnknown, p.name, name)
}

// Entries returns a copy of the implementations in registration order.
func (p *Point[T]) Entries() []Entry[T] { return append([]Entry[T](nil), p.entries...) }

// Names returns the implementation names in registration order.
func (p *Point[T]) Names() []string {
	names := make([]string, len(p.entries))
	for i, e := range p.entries {
		names[i] = e.Name
	}
	return names
}
