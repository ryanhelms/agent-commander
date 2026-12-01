package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// HarnessPoint is the extension point the Harnesses system plugin declares.
// A third-party entry adds a harness that runs through an ACP adapter in the
// plugin's own package.
const HarnessPoint = "harnesses.entries"

var harnessExtensionPolicy = extensionPolicy{
	point:       HarnessPoint,
	runsProgram: true,
	check:       checkManifestHarnessEntries,
}

// A harness outside the plugin's namespace would install and never appear.
func checkManifestHarnessEntries(owner string, entries []json.RawMessage) error {
	for _, raw := range entries {
		var entry struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return fmt.Errorf("%s entry: %w", HarnessPoint, err)
		}
		if err := CheckHarnessID(owner, entry.ID); err != nil {
			return err
		}
	}
	return nil
}

// ErrNoHarness reports a harness ID that no enabled plugin contributes.
var ErrNoHarness = errors.New("no enabled plugin contributes this harness")

// HarnessEntry is one harness a plugin contributes, with the plugin that
// owns it.
type HarnessEntry struct {
	Owner, OwnerVersion string
	Entry               pluginapi.HarnessEntry
}

// CheckHarnessID refuses a harness ID outside the owner's namespace. The
// point's schema cannot see the owner, so every reader of the point applies
// this rule: a plugin cannot name Claude, Codex, a catalog harness or another
// plugin's harness.
func CheckHarnessID(owner, id string) error {
	if !pluginID.MatchString(id) || len(id) > 64 || !strings.HasPrefix(id, owner+".") {
		return fmt.Errorf("harness id %q must start with the plugin id %q", id, owner+".")
	}
	return nil
}

// HarnessEntries reads the contribution snapshot's harnesses.entries. It
// keeps third-party entries whose ID the owner may use and that no other
// plugin also contributes. Problems lists the rest by owner.
func HarnessEntries(snapshot pluginapi.ContributionSnapshot) (entries []HarnessEntry, problems map[string][]string) {
	problems = map[string][]string{}
	owners := map[string][]string{}
	var candidates []HarnessEntry
	for _, c := range snapshot.Contributions {
		if c.Point != HarnessPoint || c.System {
			continue
		}
		var entry pluginapi.HarnessEntry
		if err := json.Unmarshal(c.Value, &entry); err != nil {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: %v", HarnessPoint, err))
			continue
		}
		if err := CheckHarnessID(c.Owner, entry.ID); err != nil {
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: %v", HarnessPoint, err))
			continue
		}
		if !slices.Contains(owners[entry.ID], c.Owner) {
			owners[entry.ID] = append(owners[entry.ID], c.Owner)
		}
		candidates = append(candidates, HarnessEntry{Owner: c.Owner, OwnerVersion: c.OwnerVersion, Entry: entry})
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		switch {
		case len(owners[c.Entry.ID]) > 1:
			problems[c.Owner] = append(problems[c.Owner], duplicateHarness(c.Entry.ID, owners[c.Entry.ID]))
		case seen[c.Entry.ID]:
			problems[c.Owner] = append(problems[c.Owner], fmt.Sprintf("%s entry: harness id %q is repeated", HarnessPoint, c.Entry.ID))
		default:
			seen[c.Entry.ID] = true
			entries = append(entries, c)
		}
	}
	for owner, list := range problems {
		problems[owner] = slices.Compact(list)
	}
	return entries, problems
}

func duplicateHarness(id string, owners []string) string {
	return fmt.Sprintf("%s entry: harness id %q is contributed by more than one plugin (%s)", HarnessPoint, id, strings.Join(slices.Sorted(slices.Values(owners)), ", "))
}

// harnessEntries returns the record's harness entries that match the point's
// schema and the owner's namespace, as the registry would publish them.
func (r Record) harnessEntries() []pluginapi.HarnessEntry {
	if r.Contributes == nil || len(r.Contributes.Extensions[HarnessPoint]) == 0 {
		return nil
	}
	schema, err := pluginapi.Schema("harness-entry")
	if err != nil {
		return nil
	}
	var out []pluginapi.HarnessEntry
	for _, raw := range r.Contributes.Extensions[HarnessPoint] {
		var document any
		var entry pluginapi.HarnessEntry
		if json.Unmarshal(raw, &document) != nil || schema.Validate(document) != nil ||
			json.Unmarshal(raw, &entry) != nil || CheckHarnessID(r.ID, entry.ID) != nil {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// Harness is one contributed harness of an installed plugin, resolved from
// installed.json.
type Harness struct {
	Entry  pluginapi.HarnessEntry
	Plugin Record
}

// FindHarness returns the harness with this ID. It refuses one that a
// disabled plugin contributes, that more than one enabled plugin contributes,
// or whose plugin's files no longer match the digest pinned at install. It
// returns ErrNoHarness when no installed plugin contributes the ID.
func FindHarness(stateDir, id string) (Harness, error) {
	records, err := List(stateDir)
	if err != nil {
		return Harness{}, fmt.Errorf("read installed plugins: %w", err)
	}
	var found []Harness
	var disabled string
	for _, record := range records {
		for _, entry := range record.harnessEntries() {
			if entry.ID != id {
				continue
			}
			if record.Disabled {
				disabled = record.ID
				continue
			}
			found = append(found, Harness{Entry: entry, Plugin: record})
		}
	}
	switch {
	case len(found) == 0 && disabled != "":
		return Harness{}, fmt.Errorf("plugin %s is disabled, so its harness %s cannot run", disabled, id)
	case len(found) == 0:
		return Harness{}, ErrNoHarness
	case len(found) > 1:
		owners := make([]string, 0, len(found))
		for _, h := range found {
			owners = append(owners, h.Plugin.ID)
		}
		return Harness{}, errors.New(duplicateHarness(id, slices.Compact(owners)))
	}
	h := found[0]
	if err := h.Plugin.check(stateDir); err != nil {
		return Harness{}, fmt.Errorf("plugin %s %s refused: %w", h.Plugin.ID, h.Plugin.Version, err)
	}
	return h, nil
}

// AdapterPath resolves the entry's adapter to an executable file inside the
// installed package. A symbolic link that leaves the package is refused.
func (h Harness) AdapterPath(stateDir string) (string, error) {
	command := h.Entry.Acp.Command
	clean := filepath.Clean(command)
	if command == "" || filepath.IsAbs(command) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(command, 0) {
		return "", fmt.Errorf("harness %s adapter %q must be a file inside the package", h.Entry.ID, command)
	}
	dir, err := filepath.EvalSymlinks(h.Plugin.Dir(stateDir))
	if err != nil {
		return "", fmt.Errorf("harness %s package: %w", h.Entry.ID, err)
	}
	path, err := filepath.EvalSymlinks(filepath.Join(dir, clean))
	if err != nil {
		return "", fmt.Errorf("harness %s adapter %s is not in the package: %w", h.Entry.ID, command, err)
	}
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return "", fmt.Errorf("harness %s adapter %s leaves the package", h.Entry.ID, command)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		return "", fmt.Errorf("harness %s adapter %s is not an executable file in the package", h.Entry.ID, command)
	}
	return path, nil
}

// AdapterEnv is the adapter's environment: the same allowlist every plugin
// process gets, built from environ. Commander's token, sockets and every
// AGENT_COMMANDER_* setting of the parent stay out, even if installed.json
// was changed by hand to allow them.
func (h Harness) AdapterEnv(stateDir string, environ []string) []string {
	l := h.Plugin.launch(stateDir)
	l.envAllow = slices.DeleteFunc(slices.Clone(l.envAllow), reservedEnv)
	l.environ = func() []string { return environ }
	return l.env()
}

// harnessPoll is how often a running adapter checks that its plugin is still
// enabled at the version it started from.
var harnessPoll = time.Second

// RunHarnessAdapter starts a contributed harness's adapter on this process's
// standard input and output, and stops it when the plugin is disabled or
// removed. An update leaves it running, as a running worker keeps the
// versions it started with; new launches and reattaches use the new version. The runner starts it through agentctl, so the adapter
// never inherits the runner's environment. pluginID, version and digest are
// the plugin the session was bound to; a plugin that has changed since is
// refused.
func RunHarnessAdapter(ctx context.Context, stateDir, pluginID, version, digest, harnessID string) error {
	h, err := FindHarness(stateDir, harnessID)
	if err != nil {
		return err
	}
	if h.Plugin.ID != pluginID || h.Plugin.Version != version || h.Plugin.Digest != digest {
		return fmt.Errorf("harness %s now comes from plugin %s %s, not %s %s, which this session was bound to", harnessID, h.Plugin.ID, h.Plugin.Version, pluginID, version)
	}
	program, err := h.AdapterPath(stateDir)
	if err != nil {
		return err
	}
	if err := ensurePrivateDir(h.Plugin.DataDir(stateDir)); err != nil {
		return err
	}
	cmd := exec.Command(program, h.Entry.Acp.Args...)
	cmd.Env = h.AdapterEnv(stateDir, os.Environ())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start harness %s adapter: %w", harnessID, err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	ticker := time.NewTicker(harnessPoll)
	defer ticker.Stop()
	signature := installedSignature(stateDir)
	stop := func(reason error) error {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(terminateGrace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
		return reason
	}
	for {
		select {
		case err := <-exited:
			killGroupPid(cmd.Process.Pid)
			return err
		case <-ctx.Done():
			return stop(ctx.Err())
		case <-ticker.C:
			next := installedSignature(stateDir)
			if next == signature {
				continue
			}
			signature = next
			if err := h.Plugin.stillEnabled(stateDir); err != nil {
				return stop(fmt.Errorf("harness %s stopped: %w", harnessID, err))
			}
		}
	}
}

// stillEnabled reports whether installed.json still holds this plugin,
// enabled, at any version.
func (r Record) stillEnabled(stateDir string) error {
	records, err := List(stateDir)
	if err != nil {
		return fmt.Errorf("read installed plugins: %w", err)
	}
	for _, current := range records {
		if current.ID != r.ID {
			continue
		}
		if current.Disabled {
			return fmt.Errorf("plugin %s was disabled", r.ID)
		}
		return nil
	}
	return fmt.Errorf("plugin %s was removed", r.ID)
}

// installedSignature identifies installed.json as it is now. Commander
// replaces it by rename, so every write changes the inode.
func installedSignature(stateDir string) string {
	info, err := os.Lstat(filepath.Join(Root(stateDir), installedName))
	if err != nil {
		return "-"
	}
	var dev, ino uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		dev, ino = uint64(st.Dev), st.Ino
	}
	return fmt.Sprintf("%d:%d:%d:%d", dev, ino, info.Size(), info.ModTime().UnixNano())
}

// killGroupPid stops anything the adapter left running in its group.
func killGroupPid(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }
