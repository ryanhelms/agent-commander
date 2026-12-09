//go:build !darwin || !cgo

package brokertransport

import "context"

func Probe(ctx context.Context) error {
	if ctx == nil {
		return ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrUnavailable
}
