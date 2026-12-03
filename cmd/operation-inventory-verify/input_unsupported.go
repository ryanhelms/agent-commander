//go:build !darwin && !linux

package main

import (
	"errors"
	"os"
)

// Do not silently fall back to a path-following reader on other platforms.
func openInput(string) (*os.File, error) {
	return nil, errors.New("safe input opening is not supported on this platform")
}
