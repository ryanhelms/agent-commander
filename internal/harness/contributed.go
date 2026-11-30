package harness

import (
	"os"
	"path/filepath"
)

// Contribution says which third-party plugin contributes an entry, through
// the harnesses.entries point. Such an entry carries only identity, models,
// the CLI names to look up and the adapter: no install, sign-in or status
// command, and no credential paths.
type Contribution struct {
	Plugin, PluginVersion string
	Accent                string
	// Adapter is the absolute path of the ACP adapter inside the installed
	// package, or empty when it does not resolve there.
	Adapter string
	// AdapterName is the adapter as the entry names it, shown in the status.
	AdapterName string
}

// checkContributed reports a contributed harness without running anything:
// it looks the CLI names up on PATH and checks that the adapter is an
// executable file. Commander does not read the harness's sign-in.
func checkContributed(env Env, e Entry, settings Settings) Status {
	c := e.Contribution
	s := Status{ID: e.ID, Name: e.Name, Vendor: e.Vendor, Kind: e.Kind, Group: e.Group, Website: e.Website,
		Managed: true, Models: e.Models, Settings: settings, CheckedAt: env.Now().UTC(),
		Plugin: c.Plugin, PluginVersion: c.PluginVersion, Accent: c.Accent}
	s.ACP = ACP{Adapter: filepath.Base(c.AdapterName), Mode: "adapter_missing"}
	if info, err := os.Stat(c.Adapter); c.Adapter != "" && err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o100 != 0 {
		s.ACP.Installed, s.ACP.Mode = true, "acp"
	}
	if len(e.Binaries) == 0 {
		s.Installed = s.ACP.Installed
		if s.Installed {
			s.Executable = c.Adapter
		}
	}
	for _, name := range e.Binaries {
		if path := env.lookPath(name); path != "" {
			s.Executable, s.Installed = path, true
			break
		}
	}
	switch {
	case !s.Installed:
		s.Auth = Auth{State: NotInstalled, Source: "none"}
	case e.Kind == "runner":
		s.Auth = Auth{State: NotRequired, Source: "none"}
	default:
		s.Auth = Auth{State: Unknown, Source: "none", Detail: "The plugin's adapter handles sign-in; Commander does not read it."}
	}
	return s
}
