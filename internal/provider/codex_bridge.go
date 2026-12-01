package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const codexBridgeEnv = "AGENT_COMMANDER_CODEX_BRIDGE"

type codexBridgeConfig struct {
	Executable, Profile string
	Policy              codexPolicy
}

func (cfg codexBridgeConfig) validate() error {
	if !filepath.IsAbs(cfg.Executable) || !filepath.IsAbs(cfg.Profile) ||
		!filepath.IsAbs(cfg.Policy.Checkout) || !filepath.IsAbs(cfg.Policy.Server.Command) ||
		len(cfg.Policy.Tools) == 0 {
		return errors.New("managed Codex requires absolute provider, profile, checkout and MCP paths")
	}
	info, err := os.Stat(cfg.Profile)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("managed Codex requires a private, dedicated profile directory")
	}
	return nil
}

type codexNativeReader struct {
	mu            sync.Mutex
	threadID      string
	startID       string
	preflight     chan error
	skillsPending map[string]struct{}
	skillsIdle    chan struct{}
}

const codexPreflightID = `"commander-config-check"`

// The ACP runtime gives its adapter one second to exit after closing stdin.
const codexSkillsDrainTimeout = 400 * time.Millisecond

// RunCodexBridge is a private CODEX_PATH entry point for the managed ACP
// profile. The normal Codex binary and its user configuration are independent.
func RunCodexBridge(ctx context.Context, input io.Reader, output io.Writer) error {
	var cfg codexBridgeConfig
	if err := json.Unmarshal([]byte(os.Getenv(codexBridgeEnv)), &cfg); err != nil {
		return errors.New("missing managed Codex bridge configuration")
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	if cfg.Policy.Coding != nil {
		if err := (managedCodex{Executable: cfg.Executable}).checkCodingVersion(ctx); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.Executable, "app-server", "--listen", "stdio://")
	cmd.Dir = cfg.Profile
	for _, kv := range cmd.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case codexBridgeEnv, "CODEX_HOME", "CODEX_PATH", "CODEX_CONFIG":
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+cfg.Profile)
	childIn, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	childOut, err := cmd.StdoutPipe()
	if err != nil {
		_ = childIn.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = childIn.Close()
		_ = childOut.Close()
		return err
	}
	defer func() {
		cancel()
		_ = childIn.Close()
		_ = childOut.Close()
		_ = cmd.Wait()
	}()
	state := &codexNativeReader{preflight: make(chan error, 1)}
	var writeMu sync.Mutex
	write := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err := output.Write(append(data, '\n'))
		return err
	}
	nativeDone, adapterDone := make(chan error, 1), make(chan error, 1)
	go func() {
		nativeDone <- state.readNative(childOut, cfg.Policy, write)
	}()
	go func() {
		adapterDone <- state.readAdapter(ctx, input, childIn, cfg.Policy, write)
	}()
	select {
	case err := <-nativeDone:
		return err
	case err := <-adapterDone:
		if err != nil {
			return err
		}
		// Codex ACP can refresh available commands after a prompt finishes.
		// Keep already-forwarded skill queries alive on orderly shutdown.
		return state.drainSkills(ctx, nativeDone)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *codexNativeReader) beginSkillsRequest(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.skillsPending) == 0 {
		s.skillsIdle = make(chan struct{})
		s.skillsPending = make(map[string]struct{})
	}
	s.skillsPending[id] = struct{}{}
}

func (s *codexNativeReader) finishSkillsRequest(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, pending := s.skillsPending[id]; !pending {
		return
	}
	delete(s.skillsPending, id)
	if len(s.skillsPending) == 0 {
		close(s.skillsIdle)
		s.skillsIdle = nil
	}
}

func (s *codexNativeReader) drainSkills(ctx context.Context, nativeDone <-chan error) error {
	s.mu.Lock()
	idle := s.skillsIdle
	s.mu.Unlock()
	if idle == nil {
		return nil
	}
	timer := time.NewTimer(codexSkillsDrainTimeout)
	defer timer.Stop()
	select {
	case <-idle:
		return nil
	case err := <-nativeDone:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func scanCodexLines(in io.Reader, action func([]byte) error) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 16<<10), 8<<20)
	for scan.Scan() {
		if err := action(scan.Bytes()); err != nil {
			return err
		}
	}
	return scan.Err()
}

func (s *codexNativeReader) readNative(input io.Reader, policy codexPolicy, write func([]byte) error) error {
	return scanCodexLines(input, func(line []byte) error {
		var msg struct {
			ID     json.RawMessage
			Method string
			Error  json.RawMessage
			Result json.RawMessage
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			return err
		}
		if msg.Method != "" || len(msg.ID) == 0 {
			return write(line)
		}
		if string(msg.ID) == codexPreflightID {
			s.preflight <- validateCodexEffectiveConfig(msg.Result, policy.Coding != nil)
			return nil
		}
		s.mu.Lock()
		isStart := s.startID == string(msg.ID)
		threadID := s.threadID
		s.mu.Unlock()
		var assignedThread string
		if isStart && (len(msg.Error) == 0 || string(msg.Error) == "null") {
			var err error
			assignedThread, err = policy.attestSession(msg.Result, policy.resumeTarget(threadID))
			if err != nil {
				return err
			}
		}
		if isStart {
			s.mu.Lock()
			if assignedThread != "" {
				s.threadID = assignedThread
			}
			s.startID = ""
			s.mu.Unlock()
		}
		if err := write(line); err != nil {
			return err
		}
		s.finishSkillsRequest(string(msg.ID))
		return nil
	})
}

func (s *codexNativeReader) readAdapter(ctx context.Context, input io.Reader, out io.Writer, policy codexPolicy, write func([]byte) error) error {
	encode := json.NewEncoder(out)
	return scanCodexLines(input, func(line []byte) error {
		var r codexRPC
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		// Responses to native callbacks have no method and must retain their body.
		if r.Method == "" {
			_, err := out.Write(append(line, '\n'))
			return err
		}
		s.mu.Lock()
		threadID, starting := s.threadID, s.startID != ""
		s.mu.Unlock()
		reject := func(err error) error {
			if len(r.ID) == 0 {
				return err
			}
			return write(rpcValue(map[string]any{"id": r.ID, "error": map[string]any{"code": -32602, "message": err.Error()}}))
		}
		sessionRequest := r.Method == "thread/start" || r.Method == "thread/resume"
		if string(r.ID) == codexPreflightID || starting && (sessionRequest || r.Method == "turn/start") {
			return reject(errors.New("native request conflicts with the current managed session"))
		}
		if err := policy.apply(&r, threadID); err != nil {
			return reject(err)
		}
		if sessionRequest || r.Method == "turn/start" {
			// Read effective profile and host configuration outside the checkout
			// before allowing App Server to start MCP processes.
			if err := encode.Encode(codexRPC{ID: json.RawMessage(codexPreflightID), Method: "config/read",
				Params: map[string]json.RawMessage{"includeLayers": rpcValue(false)}}); err != nil {
				return err
			}
			select {
			case err := <-s.preflight:
				if err != nil {
					return reject(err)
				}
			case <-ctx.Done():
				return ctx.Err()
			}
			if policy.Coding != nil && !policy.Coding.matchesCheckout(ctx, policy.Checkout) {
				return reject(errors.New("the managed Codex checkout no longer matches its assigned worktree, branch, or base revision"))
			}
			if sessionRequest {
				s.mu.Lock()
				s.startID = string(r.ID)
				s.mu.Unlock()
			}
		}
		if r.Method == "skills/list" && len(r.ID) != 0 {
			s.beginSkillsRequest(string(r.ID))
		}
		return encode.Encode(r)
	})
}

func validateCodexEffectiveConfig(result json.RawMessage, coding bool) error {
	var data struct{ Config map[string]json.RawMessage }
	if err := json.Unmarshal(result, &data); err != nil || data.Config == nil {
		return errors.New("unable to validate the managed Codex profile")
	}
	keys := []string{"mcp_servers", "hooks", "plugins", "skills"}
	if coding {
		keys = append(keys, "permissions", "sandbox_mode", "sandbox_workspace_write")
	}
	for _, key := range keys {
		raw := strings.TrimSpace(string(data.Config[key]))
		if raw != "" && raw != "null" && raw != "{}" && raw != "[]" {
			return fmt.Errorf("managed Codex profile contains additional %s configuration", key)
		}
	}
	return nil
}
