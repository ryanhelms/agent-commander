// Package networkclient contains shared Network plugin client behavior.
package networkclient

import (
	"os"
	"path/filepath"
)

// Socket resolves the device socket with the same override used by managed MCP.
func Socket(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agent-commander", "network.sock"), nil
}
