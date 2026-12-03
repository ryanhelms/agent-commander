//go:build !darwin && !linux

package main

import "testing"

func TestUnsupportedPlatformFailsClosed(t *testing.T) {
	if _, err := openInput("any"); err == nil {
		t.Fatal("unsupported platform opened input")
	}
}
