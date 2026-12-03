package service

import (
	"path/filepath"
	"strings"
)

// normalizeWorkingRoot checks only the configured spelling. It does not
// resolve symlinks, inspect a host filesystem or confer path access.
func normalizeWorkingRoot(value string, absolute bool) (string, error) {
	if strings.ContainsRune(value, 0) {
		return "", bad("provide a root, or an empty string to clear it")
	}
	if value == "" {
		return "", nil
	}
	if strings.TrimSpace(value) == "" {
		return "", bad("root cannot be blank")
	}
	root := filepath.Clean(value)
	if absolute && !filepath.IsAbs(root) {
		return "", bad("workspace root must be absolute")
	}
	if !filepath.IsAbs(root) && (root == ".." || strings.HasPrefix(root, ".."+string(filepath.Separator))) {
		return "", bad("project root cannot escape the workspace root")
	}
	return root, nil
}

func resolveWorkspaceWorkingRoot(host, configured string) workingRoot {
	return workingRoot{Host: host, ConfiguredRoot: configured, ResolvedRoot: configured, Source: "workspace", Resolved: configured != ""}
}

// resolveProjectWorkingRoot computes a lexical location preference only.
// Resolved means a nonempty spelling exists, not that a filesystem path exists
// or stays beneath the workspace after symlink resolution.
func resolveProjectWorkingRoot(host, workspaceRoot, override string) workingRoot {
	result := workingRoot{Host: host, ConfiguredRoot: override, ResolvedRoot: workspaceRoot, Source: "inherited"}
	if override != "" {
		result.Source = "overridden"
		if filepath.IsAbs(override) {
			result.ResolvedRoot = override
		} else if workspaceRoot != "" {
			result.ResolvedRoot = filepath.Join(workspaceRoot, override)
		} else {
			result.ResolvedRoot = ""
		}
	}
	result.Resolved = result.ResolvedRoot != ""
	return result
}
