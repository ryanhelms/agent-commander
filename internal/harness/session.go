package harness

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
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

func (p codexProfile) directoryID() string {
	if p.info != nil {
		if stat, ok := p.info.Sys().(*syscall.Stat_t); ok {
			device := uint64(stat.Dev)
			if runtime.GOOS == "darwin" {
				device = uint64(uint32(stat.Dev))
			}
			return fmt.Sprintf("%d:%d", device, uint64(stat.Ino))
		}
	}
	return ""
}

// Login starts the harness's own login command in a dedicated tmux session.
func (m *Monitor) Login(ctx context.Context, id string) (Attachment, error) {
	e, ok := m.entry(id)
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
	status, err := m.Check(ctx, id)
	if err != nil {
		return Attachment{}, err
	}
	if !status.Login.Available || status.Executable == "" {
		return Attachment{}, ErrNoCommand
	}
	return m.sessions.open(ctx, e, "login", append([]string{status.Executable}, e.Login...), profile)
}

// Install starts the harness's install command in a dedicated tmux session.
func (m *Monitor) Install(ctx context.Context, id string) (Attachment, error) {
	e, ok := m.entry(id)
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
	} else if path := m.env.lookPath(argv[0]); path != "" {
		argv = append([]string{path}, argv[1:]...)
	}
	return m.sessions.open(ctx, e, "install", argv, codexProfile{})
}

func (s *sessions) open(ctx context.Context, e Entry, purpose string, argv []string, profile codexProfile) (Attachment, error) {
	tmux, err := s.tmux()
	if err != nil {
		return Attachment{}, err
	}
	name := purpose + "-" + e.ID
	directoryID := profile.directoryID()
	if directoryID != "" {
		scope := sha256.Sum256([]byte(profile.path + "\x00" + directoryID))
		name += fmt.Sprintf("-%x", scope[:12])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	alive := s.alive(ctx, tmux, name)
	if directoryID != "" && !profile.matches(observeCodexProfile(s.env, e)) {
		return Attachment{}, errLoginProfileChanged
	}
	if !alive {
		if err := s.start(ctx, tmux, name, e, purpose, argv, profile); err != nil {
			return Attachment{}, err
		}
	}
	// The tmux server outlives a service restart, so also track sessions adopted here.
	attachment, err := s.track(ctx, tmux, name, e.ID, purpose)
	if err == nil && directoryID != "" && !profile.matches(observeCodexProfile(s.env, e)) {
		return Attachment{}, errLoginProfileChanged
	}
	return attachment, err
}

func (s *sessions) start(ctx context.Context, tmux, name string, e Entry, purpose string, argv []string, profile codexProfile) error {
	home := profile.path
	command := []string{"/bin/sh", "-c", holdOpen, "sh"}
	if home == "" {
		home = s.env.profileHome(e)
	} else {
		command = profile.loginCommand()
	}
	dir := s.env.Home
	if home != "" {
		dir = home
	}
	args := []string{"-L", s.label, "-f", "/dev/null", "new-session", "-d", "-s", name, "-x", "120", "-y", "32", "-c", dir}
	for _, kv := range s.env.commandEnv(e, home) {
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
