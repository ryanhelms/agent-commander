package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Attachment names the tmux session a login or install runs in. The cockpit
// attaches to it with the native terminal viewer.
type Attachment struct {
	HarnessID  string `json:"harness_id"`
	Purpose    string `json:"purpose"`
	SocketPath string `json:"socket_path"`
	SessionID  string `json:"session_id"`
}

// ErrNoCommand reports a harness without a login or install command.
var ErrNoCommand = errors.New("this harness has no command for that")

// ErrAlreadyInstalled reports a request to install a harness that is already present.
var ErrAlreadyInstalled = errors.New("this harness is already installed")

var errCatalogEntryChanged = fmt.Errorf("%w: the Harnesses catalog entry changed before dispatch", ErrNoCommand)

var errLoginProfileChanged = fmt.Errorf("%w: the managed Codex profile changed before sign-in", ErrNoCommand)

// tmux session IDs are unique only within one lifetime of the server.
type tmuxSession struct {
	serverPID, serverStarted string
	id, socket               string
}

type sessions struct {
	env     Env
	label   string
	tmux    func() (string, error)
	onEnd   func(id string)
	mu      sync.Mutex
	running map[tmuxSession]struct{}
}

func newSessions(stateDir string, env Env, onEnd func(string)) *sessions {
	sum := sha256.Sum256([]byte(stateDir))
	s := &sessions{env: env, label: fmt.Sprintf("ac-harness-%x", sum[:6]), onEnd: onEnd, running: map[tmuxSession]struct{}{}}
	s.tmux = func() (string, error) {
		if path := env.Getenv("AGENT_COMMANDER_TMUX"); path != "" {
			if !filepath.IsAbs(path) {
				return "", errors.New("AGENT_COMMANDER_TMUX must contain an absolute path")
			}
			return path, nil
		}
		if path := env.lookPath("tmux"); path != "" {
			return path, nil
		}
		return "", errors.New("tmux is required to run a harness login")
	}
	return s
}

var tmuxSessionID = regexp.MustCompile(`^\$[0-9]+$`)

// holdOpen runs the command, then waits for Return so its output stays readable.
const holdOpen = `"$@"; code=$?; printf '\n%s exited with status %s. Press Return to close.' "$1" "$code"; read _; exit $code`

// tmux can start a shell outside its requested cwd if that path disappears.
// Check the physical directory inside the pane before invoking Codex.
const managedCodexLogin = `expected=$1; profile=$2; stat_flag=$3; stat_format=$4; shift 4
actual=$(/usr/bin/stat "$stat_flag" "$stat_format" . 2>/dev/null)
matches=no
if [ "$CODEX_HOME" = "$profile" ] && [ "$profile" -ef . ]; then
    case "$actual" in "$expected":*00) matches=yes;; esac
fi
if [ "$matches" != yes ]; then
    printf '%s\n' 'The managed Codex profile changed before sign-in.'
    exit 1
fi
` + holdOpen

// Login starts the harness's own login command in a dedicated tmux session.
func (m *Monitor) Login(ctx context.Context, id string) (Attachment, error) {
	e, generation, ok := m.actionEntry(id)
	if !ok {
		return Attachment{}, ErrUnknown
	}
	// A plugin's harness never runs a command Commander did not ship.
	if e.Contribution != nil {
		return Attachment{}, ErrNoCommand
	}
	profile := observeCodexProfile(m.env, e)
	if e.ID == "codex" && e.Managed && profile.directoryID() == "" {
		return Attachment{}, ErrNoCommand
	}
	m.syncCatalog()
	status, err := m.waitStatus(ctx, id, true, &generation)
	if err != nil {
		return Attachment{}, err
	}
	if !status.Login.Available || status.Executable == "" {
		return Attachment{}, ErrNoCommand
	}
	return m.openCurrentSession(ctx, e, generation, "login", append([]string{status.Executable}, e.Login...), profile)
}

// Install starts the harness's install command in a dedicated tmux session.
func (m *Monitor) Install(ctx context.Context, id string) (Attachment, error) {
	e, generation, ok := m.actionEntry(id)
	if !ok {
		return Attachment{}, ErrUnknown
	}
	// A plugin's harness never runs a command Commander did not ship.
	if e.Contribution != nil {
		return Attachment{}, ErrNoCommand
	}
	if _, installed := m.env.installation(e); installed {
		return Attachment{}, ErrAlreadyInstalled
	}
	install := installAction(m.env, e)
	if !install.Available {
		return Attachment{}, ErrNoCommand
	}
	argv := e.Install
	if e.InstallScript != "" {
		argv = []string{"/bin/sh", "-c", e.InstallScript}
	} else {
		path := m.env.lookPath(argv[0])
		if path == "" {
			return Attachment{}, ErrNoCommand
		}
		argv = append([]string{path}, argv[1:]...)
	}
	return m.openCurrentSession(ctx, e, generation, "install", argv, codexProfile{})
}

func (m *Monitor) actionEntry(id string) (Entry, uint64, bool) {
	m.syncCatalog()
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entryLocked(id)
	return e, m.entryGenerations[id], ok
}

func (m *Monitor) openCurrentSession(ctx context.Context, e Entry, generation uint64, purpose string, argv []string, profile codexProfile) (Attachment, error) {
	return m.sessions.openGuarded(ctx, e, purpose, argv, profile, true, func(dispatch func() error) error {
		return m.withCatalogEntry(ctx, e, generation, dispatch)
	})
}

func catalogSessionSuffix(argv []string, profile ...string) string {
	raw, _ := json.Marshal([2][]string{argv, profile})
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("-%x", digest[:12])
}

func (s *sessions) open(ctx context.Context, e Entry, purpose string, argv []string, profile codexProfile) (Attachment, error) {
	return s.openGuarded(ctx, e, purpose, argv, profile, false, func(dispatch func() error) error { return dispatch() })
}

func (s *sessions) openGuarded(ctx context.Context, e Entry, purpose string, argv []string, profile codexProfile, bindCommand bool, dispatch func(func() error) error) (Attachment, error) {
	tmux, err := s.tmux()
	if err != nil {
		return Attachment{}, err
	}
	home := profile.path
	if home == "" {
		home = s.env.profileHome(e)
	}
	claudeConfig := s.env.claudeConfigDir(e)
	name := purpose + "-" + e.ID
	if bindCommand {
		// Reuse an interactive session by the command it actually launched
		// and its selected profile. Catalog display metadata can change.
		info, _ := os.Stat(argv[0])
		name += catalogSessionSuffix(argv, credentialDirectoryID(info), home, claudeConfig, observeClaudeProfile(s.env, e).id)
	}
	identity := profile.identity()
	if identity != "" {
		name += "-" + identity[:24]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	alive := s.alive(ctx, tmux, name)
	err = dispatch(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if identity != "" && !profile.matches(observeCodexProfile(s.env, e)) {
			return errLoginProfileChanged
		}
		if alive {
			return nil
		}
		return s.start(ctx, tmux, name, e, purpose, argv, profile, home, claudeConfig)
	})
	if err != nil {
		return Attachment{}, err
	}
	// The tmux server outlives a service restart, so also track sessions adopted here.
	attachment, err := s.track(ctx, tmux, name, e.ID, purpose)
	if err == nil && identity != "" && !profile.matches(observeCodexProfile(s.env, e)) {
		return Attachment{}, errLoginProfileChanged
	}
	return attachment, err
}

func (s *sessions) start(ctx context.Context, tmux, name string, e Entry, purpose string, argv []string, profile codexProfile, home, claudeConfig string) error {
	command := []string{"/bin/sh", "-c", holdOpen, "sh"}
	if profile.path != "" {
		command = profile.loginCommand()
	}
	dir := s.env.Home
	if home != "" {
		dir = home
	}
	args := []string{"-L", s.label, "-f", "/dev/null", "new-session", "-d", "-s", name, "-x", "120", "-y", "32", "-c", dir}
	for _, kv := range s.env.commandEnv(e, home, claudeConfig) {
		args = append(args, "-e", kv)
	}
	args = append(args, command...)
	args = append(args, argv...)
	if out, err := exec.CommandContext(ctx, tmux, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("could not start the %s session: %s", purpose, strings.TrimSpace(string(out)))
	}
	// The cockpit's sheet already names the command, so tmux's own status bar stays off.
	_ = exec.CommandContext(ctx, tmux, "-N", "-L", s.label, "set-option", "-t", "="+name+":", "status", "off").Run()
	return nil
}

func (p codexProfile) loginCommand() []string {
	flag, format := "-c", "%d:%i:%a"
	if runtime.GOOS == "darwin" {
		flag, format = "-f", "%Ud:%Ui:%OLp"
	}
	return []string{"/bin/sh", "-c", managedCodexLogin, "sh", p.directoryID(), p.path, flag, format}
}

// track records a live session and re-checks its harness when it ends. The caller holds s.mu.
func (s *sessions) track(ctx context.Context, tmux, name, id, purpose string) (Attachment, error) {
	session, err := s.readSession(ctx, tmux, "="+name+":")
	if err != nil {
		return Attachment{}, fmt.Errorf("could not read the %s session: %w", purpose, err)
	}
	if _, tracked := s.running[session]; !tracked {
		s.running[session] = struct{}{}
		go s.awaitEnd(tmux, session, id)
	}
	return Attachment{HarnessID: id, Purpose: purpose, SocketPath: session.socket, SessionID: session.id}, nil
}

func (s *sessions) readSession(ctx context.Context, tmux, target string) (tmuxSession, error) {
	// -u preserves Unicode socket paths even when the service runs under a C locale.
	raw, err := exec.CommandContext(ctx, tmux, "-u", "-N", "-L", s.label, "display-message", "-p", "-t", target,
		"#{pid} #{start_time} #{session_id} #{socket_path}").Output()
	if err != nil {
		return tmuxSession{}, err
	}
	// The first three fields have no spaces. A missing session can yield an empty ID.
	fields := strings.SplitN(strings.TrimSuffix(string(raw), "\n"), " ", 4)
	if len(fields) != 4 || fields[0] == "" || fields[1] == "" || !tmuxSessionID.MatchString(fields[2]) || !filepath.IsAbs(fields[3]) {
		return tmuxSession{}, errors.New("tmux returned an unexpected session")
	}
	return tmuxSession{serverPID: fields[0], serverStarted: fields[1], id: fields[2], socket: fields[3]}, nil
}

func (s *sessions) alive(ctx context.Context, tmux, name string) bool {
	return exec.CommandContext(ctx, tmux, "-N", "-L", s.label, "has-session", "-t", "="+name).Run() == nil
}

// awaitEnd checks once a second, only while the session is open, and re-probes when it ends.
func (s *sessions) awaitEnd(tmux string, session tmuxSession, id string) {
	for {
		time.Sleep(time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		current, err := s.readSession(ctx, tmux, session.id+":")
		cancel()
		if err != nil || current != session {
			break
		}
	}
	s.mu.Lock()
	delete(s.running, session)
	s.mu.Unlock()
	s.onEnd(id)
}
