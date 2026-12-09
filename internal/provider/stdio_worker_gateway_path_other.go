//go:build !linux

package provider

import (
	"errors"
	"os"
)

func openGatewaySocketDir(string) (*os.File, string, error) {
	return nil, "", errors.New("worker stdio gateway guest requires Linux private tmpfs")
}
