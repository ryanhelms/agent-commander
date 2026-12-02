package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Status is one harness as the cockpit reads it. See design/HARNESSES.md.
type Status struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Vendor     string    `json:"vendor"`
	Kind       string    `json:"kind"`
	Group      string    `json:"group"`
	Website    string    `json:"website,omitempty"`
	Managed    bool      `json:"managed"`
	Verified   bool      `json:"verified"`
	Installed  bool      `json:"installed"`
	Executable string    `json:"executable,omitempty"`
	Version    string    `json:"version,omitempty"`
	Auth       Auth      `json:"auth"`
	ACP        ACP       `json:"acp"`
	Install    Action    `json:"install"`
	Login      Action    `json:"login"`
	Settings   Settings  `json:"settings"`
	Models     []string  `json:"models,omitempty"`
	CheckedAt  time.Time `json:"checked_at"`
	// RunBlocker says why Commander cannot start a run with a managed harness
	// right now, in the launcher's own words. Empty means it can.
	RunBlocker string `json:"run_blocker,omitempty"`
	Changed    string `json:"changed,omitempty"`
	// Plugin and PluginVersion name the third-party plugin that contributes
	// the harness; both are absent for a catalog harness.
	Plugin        string `json:"plugin,omitempty"`
	PluginVersion string `json:"plugin_version,omitempty"`
	// Accent is the contributed default accent, #RRGGBB.
	Accent string `json:"accent,omitempty"`
}

type Auth struct {
	State     string     `json:"state"`
	Account   string     `json:"account,omitempty"`
	Plan      string     `json:"plan,omitempty"`
	Method    string     `json:"method,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Source    string     `json:"source"`
	Detail    string     `json:"detail,omitempty"`
}

type ACP struct {
	Adapter   string `json:"adapter,omitempty"`
	Installed bool   `json:"installed"`
	Mode      string `json:"mode"`
}

type Action struct {
	Available bool   `json:"available"`
	Display   string `json:"display,omitempty"`
}

type Settings struct {
	Enabled      bool   `json:"enabled"`
	DefaultModel string `json:"default_model"`
}

const (
	SignedIn     = "signed_in"
	SignedOut    = "signed_out"
	Expired      = "expired"
	NotRequired  = "not_required"
	Unknown      = "unknown"
	NotInstalled = "not_installed"
)

// Env gives a probe the process environment and filesystem view. Tests replace it.
type Env struct {
	Home    string
	Getenv  func(string) string
	Now     func() time.Time
	Run     func(ctx context.Context, dir string, env []string, argv ...string) (stdout []byte, exitCode int, err error)
	Timeout time.Duration
	// SystemDirs are searched after PATH and the home folder's usual bin folders.
	SystemDirs []string
}

// DefaultEnv reads the real process environment.
func DefaultEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{Home: home, Getenv: os.Getenv, Now: time.Now, Run: runCommand, Timeout: 10 * time.Second,
		SystemDirs: []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}}
}

func runCommand(ctx context.Context, dir string, env []string, argv ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, nil
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.WaitDelay = time.Second
	if err := startCatalogProbe(ctx, cmd); err != nil {
		return nil, -1, err
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.Bytes(), exit.ExitCode(), nil
	}
	if err != nil {
		return out.Bytes(), -1, err
	}
	return out.Bytes(), 0, nil
}

// SearchDirs are the folders searched for harness binaries beyond PATH,
// because a Finder-launched process lacks a login shell's PATH.
func (e Env) SearchDirs() []string {
	dirs := filepath.SplitList(e.Getenv("PATH"))
	for _, d := range []string{".local/bin", ".npm-global/bin", ".bun/bin", ".cargo/bin", ".volta/bin", "go/bin"} {
		dirs = append(dirs, filepath.Join(e.Home, d))
	}
	return append(dirs, e.SystemDirs...)
}

func (e Env) pathValue() string {
	return strings.Join(unique(e.SearchDirs()), string(filepath.ListSeparator))
}

func (e Env) lookPath(name string) string {
	for _, dir := range e.SearchDirs() {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return candidate
		}
	}
	return ""
}

// executable resolves the native command used for version, status, and login.
func (e Env) executable(entry Entry) string {
	if override := nativeOverride[entry.ID]; override != "" {
		return e.managedExecutable(entry.ID, override, entry.ID == "codex")
	}
	for _, name := range entry.Binaries {
		if path := e.lookPath(name); path != "" {
			return path
		}
	}
	return ""
}

var nativeOverride = map[string]string{"claude": "AGENT_COMMANDER_CLAUDE", "codex": "AGENT_COMMANDER_CODEX"}

// configuredExecutable mirrors the managed provider's precedence. A configured
// value is authoritative even if relative, missing, or unusable.
func (e Env) configuredExecutable(name, override string, fromHarnessDir bool) (path string, configured bool) {
	if path := e.Getenv(override); path != "" {
		return path, true
	}
	if dir := e.Getenv("AGENT_ACP_HARNESS_DIR"); fromHarnessDir && dir != "" {
		return filepath.Join(dir, "node_modules", ".bin", name), true
	}
	return "", false
}

func (e Env) managedExecutable(name, override string, fromHarnessDir bool) string {
	if path, configured := e.configuredExecutable(name, override, fromHarnessDir); configured {
		return executableAt(path)
	}
	// Managed launch searches PATH, .local/bin, and the system locations.
	// Other catalog entries retain the wider Finder-friendly search.
	dirs := filepath.SplitList(e.Getenv("PATH"))
	dirs = append(dirs, filepath.Join(e.Home, ".local", "bin"))
	for _, dir := range e.SystemDirs {
		if dir != "/bin" {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path := executableAt(filepath.Join(dir, name)); path != "" {
			return path
		}
	}
	return ""
}

func executableAt(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	found, _ := exec.LookPath(path)
	return found
}

func (e Env) expand(path string) string {
	if path == "~" {
		return e.Home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(e.Home, path[2:])
	}
	return path
}

// profileHome is the dedicated home Commander uses for this harness, or "".
// It applies the launcher's rules: a private directory, apart from the default home.
func (e Env) profileHome(entry Entry) string {
	dir, _ := e.profileDirectory(entry)
	return dir
}

func (e Env) profileDirectory(entry Entry) (string, os.FileInfo) {
	if entry.Profile == nil {
		return "", nil
	}
	dir := e.Getenv(entry.Profile.Env)
	if !filepath.IsAbs(dir) {
		return "", nil
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", nil
	}
	if standard, err := os.Stat(filepath.Join(e.Home, "."+entry.ID)); err == nil && os.SameFile(standard, info) {
		return "", nil
	}
	return dir, info
}

// needsProfile reports a harness Commander can only use through a dedicated home that is not set up.
func (e Env) needsProfile(entry Entry) bool {
	return entry.Profile != nil && e.profileHome(entry) == ""
}

// claudeConfigDir is the configuration selected for the built-in Claude CLI.
func (e Env) claudeConfigDir(entry Entry) string {
	if entry.ID == "claude" {
		return e.Getenv("CLAUDE_CONFIG_DIR")
	}
	return ""
}

// CommandEnv is the environment a probe, login or install runs with.
func (e Env) CommandEnv(entry Entry) []string {
	return e.commandEnv(entry, e.profileHome(entry), e.claudeConfigDir(entry))
}

func (e Env) commandEnv(entry Entry, profile, claudeConfig string) []string {
	env := []string{"PATH=" + e.pathValue(), "HOME=" + e.Home, "TERM=xterm-256color", "NO_COLOR=1"}
	for _, key := range []string{"USER", "LOGNAME", "SHELL", "LANG", "TMPDIR", "SSH_AUTH_SOCK"} {
		if v := e.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	for _, key := range entry.CredentialEnv {
		if v := e.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	if profile != "" {
		env = append(env, entry.Profile.HomeEnv+"="+profile)
	}
	if claudeConfig != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+claudeConfig)
	}
	return env
}

// WatchPaths are the files and folders the native watcher subscribes to.
func (e Env) WatchPaths(entry Entry) []string {
	paths, profileFiles, profileRoots := e.watchPaths(entry)
	return unique(append(append(profileFiles, paths...), profileRoots...))
}

func (e Env) declaredWatchPaths(entry Entry) (paths []string) {
	if entry.Profile == nil {
		config := e.claudeConfigDir(entry)
		for _, p := range entry.Watch {
			if relative, ok := strings.CutPrefix(p, "~/.claude/"); config != "" && ok {
				dir := config
				if !filepath.IsAbs(dir) {
					dir = filepath.Join(e.Home, dir)
				}
				paths = appendAbsoluteWatchPath(paths, filepath.Join(dir, relative))
			} else {
				paths = append(paths, e.expand(p))
			}
		}
	}
	return paths
}

// Keep profile roots separate from credentials. Native notifications need both,
// while fingerprints read only the root's identity and mode.
func (e Env) watchPaths(entry Entry) (paths, profileFiles, profileRoots []string) {
	paths = e.declaredWatchPaths(entry)
	for _, p := range entry.Credentials {
		paths = append(paths, e.expand(p))
	}
	paths = append(paths, entry.Apps...)
	if override := nativeOverride[entry.ID]; override != "" {
		path, configured := e.configuredExecutable(entry.ID, override, entry.ID == "codex")
		if !configured {
			path = e.executable(entry)
		}
		paths = appendAbsoluteWatchPath(paths, path)
	}
	if override := acpOverride[entry.ACPAdapter]; override != "" {
		path, configured := e.configuredExecutable(entry.ACPAdapter, override, true)
		if !configured {
			path = e.adapterPath(entry.ACPAdapter)
		}
		paths = appendAbsoluteWatchPath(paths, path)
	}
	if entry.Profile != nil {
		if profile := e.Getenv(entry.Profile.Env); filepath.IsAbs(profile) {
			profileRoots = appendAbsoluteWatchPath(profileRoots, profile)
			for _, p := range entry.Profile.Watch {
				profileFiles = appendAbsoluteWatchPath(profileFiles, filepath.Join(profile, p))
			}
		}
	}
	return unique(paths), unique(profileFiles), unique(profileRoots)
}

// appendExecutableWatchPaths follows overrides even when they are missing,
// and the known names that already exist on PATH. A file can become runnable
// with chmod, which does not change its directory.
func (e Env) appendExecutableWatchPaths(files []string, entry Entry, searchDirs []string) []string {
	binaries := slices.Clone(entry.Binaries)
	if override := nativeOverride[entry.ID]; override != "" {
		if path, configured := e.configuredExecutable(entry.ID, override, entry.ID == "codex"); configured {
			files = appendAbsoluteWatchPath(files, path)
			binaries = nil
		}
	}
	if c := entry.Contribution; c != nil {
		files = appendAbsoluteWatchPath(files, c.Adapter)
	} else if entry.ACPAdapter != "" {
		if path, configured := e.configuredExecutable(entry.ACPAdapter, acpOverride[entry.ACPAdapter], true); configured {
			files = appendAbsoluteWatchPath(files, path)
		} else {
			binaries = append(binaries, entry.ACPAdapter)
		}
	}
	for _, dir := range searchDirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range binaries {
			path := filepath.Join(dir, name)
			if info, err := os.Lstat(path); err == nil && (info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
				files = appendAbsoluteWatchPath(files, path)
			}
		}
	}
	return files
}

func (e Env) managedCredentialPaths(entry Entry) (files, directories []string) {
	switch entry.ID {
	case "claude":
		// Watch the root's lexical parent as well as its resolved inode. A
		// Keychain-only selector can be rebound while the old root survives.
		directories = appendAbsoluteWatchPath(directories, claudeConfigPath(e.Home, e.claudeConfigDir(entry)))
		for _, path := range e.declaredWatchPaths(entry) {
			files = appendAbsoluteWatchPath(files, path)
		}
	case "codex":
		if entry.Profile == nil {
			break
		}
		// Keep the directory observable until it exists and is private.
		// Only a validated managed profile contributes credential files.
		directories = appendAbsoluteWatchPath(directories, e.Getenv(entry.Profile.Env))
		if profile := e.profileHome(entry); profile != "" {
			for _, path := range entry.Profile.Watch {
				files = appendAbsoluteWatchPath(files, filepath.Join(profile, path))
			}
		}
	}
	return unique(files), unique(directories)
}

// Watch the configured spelling for replacement and the underlying path for
// changes made directly to a symlink target, even when a child is missing.
func appendAbsoluteWatchPath(paths []string, path string) []string {
	if !filepath.IsAbs(path) {
		return paths
	}
	paths = append(paths, path)
	candidate := filepath.Clean(path)
	if candidate != path {
		// A parent traversal after a symlink is interpreted by the filesystem.
		// Do not guess a target from a cleaned path when that traversal fails.
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			paths = append(paths, resolved)
		}
		return paths
	}
	for parent := candidate; ; parent = filepath.Dir(parent) {
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			// A dangling symlink can become usable without changing the link.
			resolved, err = os.Readlink(parent)
			if err == nil && !filepath.IsAbs(resolved) {
				dir := filepath.Dir(parent)
				if targetDir, dirErr := filepath.EvalSymlinks(dir); dirErr == nil {
					dir = targetDir
				}
				resolved = filepath.Join(dir, resolved)
			}
		}
		if err == nil {
			if suffix, err := filepath.Rel(parent, candidate); err == nil {
				paths = append(paths, filepath.Join(resolved, suffix))
			}
			break
		}
		if filepath.Dir(parent) == parent {
			break
		}
	}
	return paths
}

var versionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+.][0-9A-Za-z.-]+)?`)

// Check probes one harness. It runs at most its version and status commands.
func Check(ctx context.Context, env Env, entry Entry, settings Settings) Status {
	return check(ctx, env, entry, settings, observeCodexProfile(env, entry), nil)
}

func check(ctx context.Context, env Env, entry Entry, settings Settings, profile codexProfile, claude *claudeCredentialProbe) Status {
	s := catalogEntryStatus(entry, settings)
	s.CheckedAt = env.Now().UTC()
	s.Executable, s.Installed = env.installation(entry)
	if !s.Installed {
		s.Install = installAction(env, entry)
	}
	if s.Executable != "" && entry.Login != nil && !env.needsProfile(entry) {
		s.Login = Action{Available: true, Display: strings.TrimSpace(filepath.Base(s.Executable) + " " + strings.Join(entry.Login, " "))}
	}
	s.ACP = acpState(env, entry)
	if s.Executable != "" && len(entry.VersionArgs) > 0 {
		out, code, err := env.run(ctx, entry, append([]string{s.Executable}, entry.VersionArgs...))
		if err == nil && code == 0 {
			s.Version = versionPattern.FindString(firstLine(out))
		}
	}
	s.Auth = authState(ctx, env, entry, s, profile, claude)
	return s
}

func catalogEntryStatus(entry Entry, settings Settings) Status {
	return Status{ID: entry.ID, Name: entry.Name, Vendor: entry.Vendor, Kind: entry.Kind, Group: entry.Group,
		Website: entry.Website, Managed: entry.Managed, Verified: entry.Verified, Models: entry.Models,
		Settings: settings, Auth: Auth{State: Unknown, Source: "none"}}
}

// installation recognizes both command-line binaries and catalog application bundles.
func (e Env) installation(entry Entry) (executable string, installed bool) {
	if executable = e.executable(entry); executable != "" {
		return executable, true
	}
	if nativeOverride[entry.ID] == "" {
		for _, app := range entry.Apps {
			if _, err := os.Stat(app); err == nil {
				return "", true
			}
		}
	}
	return "", false
}

func (e Env) run(ctx context.Context, entry Entry, argv []string) ([]byte, int, error) {
	profile := e.profileHome(entry)
	dir := e.Home
	if profile != "" {
		dir = profile
	}
	return e.runIn(ctx, dir, e.commandEnv(entry, profile, e.claudeConfigDir(entry)), argv)
}

func (e Env) runIn(ctx context.Context, dir string, env, argv []string) ([]byte, int, error) {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, -1, err
	}
	out, code, err := e.Run(ctx, dir, env, argv...)
	if ctx.Err() != nil {
		return out, -1, errors.New("timed out")
	}
	return out, code, err
}

func installAction(env Env, entry Entry) Action {
	if override := nativeOverride[entry.ID]; override != "" {
		if _, configured := env.configuredExecutable(entry.ID, override, entry.ID == "codex"); configured {
			return Action{}
		}
	}
	if entry.InstallScript != "" {
		return Action{Available: env.lookPath("bash") != "" || env.lookPath("sh") != "", Display: entry.InstallScript}
	}
	if len(entry.Install) == 0 {
		return Action{}
	}
	return Action{Available: env.lookPath(entry.Install[0]) != "", Display: strings.Join(entry.Install, " ")}
}

// acpOverride names the variable that points the service at an adapter, as in internal/provider.
var acpOverride = map[string]string{"claude-agent-acp": "AGENT_COMMANDER_CLAUDE_ACP", "codex-acp": "AGENT_COMMANDER_CODEX_ACP"}

func (e Env) adapterPath(name string) string {
	if override := acpOverride[name]; override != "" {
		return e.managedExecutable(name, override, true)
	}
	if dir := e.Getenv("AGENT_ACP_HARNESS_DIR"); filepath.IsAbs(dir) {
		path := filepath.Join(dir, "node_modules", ".bin", name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
		return ""
	}
	return e.lookPath(name)
}

func acpState(env Env, entry Entry) ACP {
	a := ACP{Adapter: entry.ACPAdapter, Mode: "unsupported"}
	if entry.ACPAdapter == "" {
		return a
	}
	a.Installed = env.adapterPath(entry.ACPAdapter) != ""
	_, configured := env.configuredExecutable(entry.ACPAdapter, acpOverride[entry.ACPAdapter], true)
	mode := env.Getenv("AGENT_COMMANDER_RUNTIME")
	legacy := mode == "legacy" || env.Getenv("AGENT_COMMANDER_FOCUSED_PROOF") == "1"
	switch {
	case a.Installed:
		a.Mode = "acp"
	case entry.ID == "claude" && (legacy || !configured && mode != "acp"):
		// The ordinary Claude CLI fallback applies only when the launcher can use it.
		a.Mode = "legacy"
	default:
		a.Mode = "adapter_missing"
	}
	return a
}

func authState(ctx context.Context, env Env, entry Entry, s Status, profile codexProfile, claude *claudeCredentialProbe) Auth {
	if entry.Kind == "runner" {
		if !s.Installed {
			return Auth{State: NotInstalled, Source: "none"}
		}
		return Auth{State: NotRequired, Source: "none"}
	}
	if !s.Installed {
		return Auth{State: NotInstalled, Source: "none"}
	}
	managedCodex := entry.ID == "codex" && entry.Managed && entry.Profile != nil
	if managedCodex && profile.info == nil || !managedCodex && env.needsProfile(entry) {
		return Auth{State: Unknown, Source: "none", Detail: "Commander needs a dedicated, private profile. Set " + entry.Profile.Env + " to it."}
	}
	if entry.Status != nil && s.Executable != "" {
		return probeAuth(ctx, env, entry, s.Executable, profile, claude)
	}
	for _, path := range entry.Credentials {
		if info, err := os.Stat(env.expand(path)); err == nil && info.Size() > 0 {
			return Auth{State: SignedIn, Source: "credential_file", Detail: "Found " + path + "."}
		}
	}
	for _, key := range entry.CredentialEnv {
		if env.Getenv(key) != "" {
			return Auth{State: SignedIn, Source: "environment", Method: "api_key", Detail: key + " is set."}
		}
	}
	if len(entry.Credentials) > 0 {
		return Auth{State: SignedOut, Source: "credential_file", Detail: "No stored sign-in found."}
	}
	return Auth{State: Unknown, Source: "none", Detail: "This harness does not report its sign-in."}
}

func probeAuth(ctx context.Context, env Env, entry Entry, executable string, profile codexProfile, claude *claudeCredentialProbe) Auth {
	p := entry.Status
	argv := append([]string{executable}, p.Args...)
	var out []byte
	var code int
	var err error
	boundClaude := claude != nil && claude.profile.id != ""
	switch {
	case profile.info != nil:
		if !profile.matches(observeCodexProfile(env, entry)) {
			return codexProfileChangedAuth()
		}
		out, code, err = env.runIn(ctx, profile.path, env.commandEnv(entry, profile.path, ""), argv)
	case boundClaude:
		if claude.profile != observeClaudeProfile(env, entry) {
			claude.changed = true
			return claudeProfileChangedAuth()
		}
		out, code, err = env.runIn(ctx, env.Home, env.commandEnv(entry, "", claude.profile.configured), argv)
	default:
		out, code, err = env.run(ctx, entry, argv)
	}
	if !profile.matches(observeCodexProfile(env, entry)) {
		return codexProfileChangedAuth()
	}
	if boundClaude && claude.profile != observeClaudeProfile(env, entry) {
		claude.changed = true
		return claudeProfileChangedAuth()
	}
	if err != nil {
		return Auth{State: Unknown, Source: "status_command", Detail: "The status command failed: " + err.Error()}
	}
	a := Auth{Source: "status_command"}
	if env.profileHome(entry) != "" {
		a.Detail = "Commander's dedicated profile."
	}
	switch p.Parse {
	case "exit":
		switch {
		case code == 0:
			a.State = SignedIn
			a.Method = firstLine(out)
		case p.SignedOutMatch == "" || code == 1 && contains(strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), p.SignedOutMatch):
			a.State = SignedOut
		default:
			return Auth{State: Unknown, Source: "status_command", Detail: "The status command could not confirm sign-in."}
		}
	case "text":
		a.State = SignedOut
		if code == 0 && (p.SignedOutMatch == "" || !bytes.Contains(out, []byte(p.SignedOutMatch))) {
			a.State = SignedIn
		}
	case "json":
		var fields map[string]any
		start := bytes.IndexByte(out, '{')
		if start < 0 || json.Unmarshal(out[start:], &fields) != nil {
			return Auth{State: Unknown, Source: "status_command", Detail: "The status command returned unreadable output."}
		}
		signed, known := fields[p.SignedInField].(bool)
		if !known {
			return Auth{State: Unknown, Source: "status_command", Detail: "The status command did not report whether the harness is signed in."}
		}
		a.State = SignedOut
		if signed {
			a.State = SignedIn
		}
		a.Account, a.Plan, a.Method = text(fields, p.AccountField), text(fields, p.PlanField), text(fields, p.MethodField)
		if raw := text(fields, p.ExpiresField); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				t = t.UTC()
				a.ExpiresAt = &t
				if a.State == SignedIn && !t.After(env.Now()) {
					a.State = Expired
				}
			}
		}
		if boundClaude {
			claude.record(fields, a)
		}
	}
	return a
}

func codexProfileChangedAuth() Auth {
	return Auth{State: Unknown, Source: "status_command", Detail: "The managed Codex profile changed during the status check."}
}

func text(fields map[string]any, key string) string {
	if key == "" {
		return ""
	}
	v, _ := fields[key].(string)
	return v
}

func firstLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

func unique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}
