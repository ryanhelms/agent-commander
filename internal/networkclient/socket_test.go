package networkclient

import (
	"path/filepath"
	"testing"
)

func TestSocketUsesManagedOverrideOrUserHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct{ override, want string }{
		{"", filepath.Join(home, ".agent-commander", "network.sock")},
		{"/custom/network.sock", "/custom/network.sock"},
		{"relative.sock", "relative.sock"},
	} {
		got, err := Socket(tc.override)
		if err != nil || got != tc.want {
			t.Fatalf("Socket(%q) = %q, %v; want %q", tc.override, got, err, tc.want)
		}
	}
}
