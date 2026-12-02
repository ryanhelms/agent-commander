//go:build !darwin && !linux

package devicekeys

import "errors"

// System selects the native credential store for this build.
func System(string) (Store, error) {
	return nil, errors.New("this operating system has no Commander device keystore adapter")
}
