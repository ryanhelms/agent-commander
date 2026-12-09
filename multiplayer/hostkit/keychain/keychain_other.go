//go:build !darwin || !cgo

package keychain

func platformBackend() backend { return nil }
