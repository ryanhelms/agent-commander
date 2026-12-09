package privatestore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Resolve actual directory-entry spelling too: ext4 can enable case folding.
func canonicalDirectoryPath(path string, expected os.FileInfo) (string, error) {
	current := string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(path, current), current) {
		if part == "" {
			continue
		}
		requested := filepath.Join(current, part)
		target, err := os.Stat(requested)
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return "", err
		}
		var match string
		for _, entry := range entries {
			if entry.Name() == part {
				match = part
				break
			}
			info, err := os.Stat(filepath.Join(current, entry.Name()))
			if err == nil && os.SameFile(target, info) {
				if match != "" {
					return "", errors.New("ambiguous directory alias")
				}
				match = entry.Name()
			}
		}
		if match == "" {
			return "", errors.New("directory entry unavailable")
		}
		current = filepath.Join(current, match)
	}
	info, err := os.Stat(current)
	if err != nil || !os.SameFile(expected, info) {
		return "", errors.New("service state directory changed")
	}
	return current, nil
}
