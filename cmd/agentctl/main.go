package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"agentcommander/internal/service"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var busy serviceBusyError
		var grants serviceGrantError
		switch {
		case errors.As(err, &busy):
			os.Exit(serviceBusyExitCode)
		case errors.As(err, &grants):
			os.Exit(serviceGrantConfigExitCode)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usageText())
		return nil
	}
	paths, err := localapi.Config()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	token := os.Getenv("AGENT_COMMANDER_TOKEN")
	env := commandEnv{paths: paths, api: localapi.New(paths.Socket, token)}
	cmd, ok := findCommand(args[0])
	if ok && cmd.run != nil {
		return cmd.run(ctx, env, args)
	}
	if !ok || cmd.call == nil {
		return invalidArgs(args[0])
	}
	call, err := cmd.call(args)
	if err == errInvalidArgs {
		return invalidArgs(args[0])
	}
	if err != nil {
		return err
	}
	b, err := executeAPICall(ctx, env.api, call)
	if err != nil {
		return err
	}
	// Preserve number spellings while retaining the existing JSON formatting.
	var pretty any
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if err = decoder.Decode(&pretty); err != nil {
		if call.once {
			return fmt.Errorf("response could not be read; the request may have taken effect, reconcile before retrying: %w", err)
		}
		return err
	}
	if call.once {
		brokenPipe := make(chan os.Signal, 1)
		signal.Notify(brokenPipe, syscall.SIGPIPE)
		defer signal.Stop(brokenPipe)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(pretty); err != nil {
		if call.once {
			return fmt.Errorf("response could not be written; the request may have taken effect, reconcile before retrying: %w", err)
		}
		return err
	}
	if call.open != nil {
		if err := call.open(ctx, b); err != nil {
			fmt.Fprintf(os.Stderr, "Saved in Commander. Could not open the cockpit: %v\n", err)
		}
	}
	return nil
}

func executeAPICall(ctx context.Context, api *localapi.Client, call apiCall) (json.RawMessage, error) {
	if call.ownerOnly && api.HasBearerToken() {
		return nil, errors.New("protected run requires owner access; no request sent")
	}
	var b json.RawMessage
	var err error
	if call.once && call.refusal != nil {
		b, err = api.DoOnceWithRefusal(ctx, call.method, call.path, call.input, *call.refusal)
	} else if call.once {
		b, err = api.DoOnce(ctx, call.method, call.path, call.input)
	} else {
		b, err = api.Do(ctx, call.method, call.path, call.input)
	}
	return validateCallResponse(call, b, err)
}

// validateCallResponse keeps transport errors intact and validates only
// responses from successful calls that have a feature-owned result contract.
func validateCallResponse(call apiCall, result json.RawMessage, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	if call.validateResponse != nil {
		if err := call.validateResponse(result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func invalidArgs(name string) error {
	return fmt.Errorf("invalid arguments for %s\n%s", name, usageText())
}

const (
	serviceBusyExitCode        = 75
	serviceGrantConfigExitCode = 78
)

type serviceBusyError string

func (e serviceBusyError) Error() string { return string(e) }

type serviceGrantError struct{ error }

func (e serviceGrantError) Unwrap() error { return e.error }

func start(ctx context.Context, p localapi.Paths) error {
	// Health is an owner route, so the probe sends no token, even from a worker
	// shell that has one in its environment.
	api := localapi.New(p.Socket, "")
	if _, err := api.Do(ctx, "GET", "/v1/health", nil); err == nil {
		return nil
	}
	if err := os.MkdirAll(p.State, 0700); err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(p.State, "service.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(binary, "serve")
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	// Reap the child if startup fails. The daemon continues when this CLI exits.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case childErr := <-exited:
			var exit *exec.ExitError
			if errors.As(childErr, &exit) {
				switch exit.ExitCode() {
				case serviceBusyExitCode:
					// A concurrent start can own the lock before its listener is ready.
					exited = nil
					continue
				case serviceGrantConfigExitCode:
					return fmt.Errorf("service exited before readiness while loading tool-grants.json (%w); see %s", childErr, logPath)
				}
			}
			if childErr == nil {
				return fmt.Errorf("service exited before readiness; see %s", logPath)
			}
			return fmt.Errorf("service exited before readiness (%w); see %s", childErr, logPath)
		case <-deadline.C:
			return fmt.Errorf("service did not become ready; see %s", logPath)
		case <-ticker.C:
			if _, err := api.Do(ctx, "GET", "/v1/health", nil); err == nil {
				return nil
			}
		}
	}
}

func lockServiceFile(path, busyMessage string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, serviceBusyError(busyMessage)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return lock, nil
}

// serviceStartup supplies the built-in launcher and optional additional access.
type serviceStartup struct {
	openLauncher  func(context.Context, localapi.Paths, string) (serviceHandlerBuilder, func(), error)
	prepareAccess func(context.Context, string, http.Handler) (serviceAccess, error)
}

type serviceHandlerBuilder func(service.ToolSource) (http.Handler, error)

type serviceAccess struct {
	serve func() error // nil when no additional listener should be served
	close func()       // releases resources acquired while preparing access
}

func serve(ctx context.Context, p localapi.Paths) error {
	if err := os.MkdirAll(p.State, 0700); err != nil {
		return err
	}
	stateLock, err := lockServiceFile(filepath.Join(p.State, "service.lock"), "a Commander service already owns this data directory")
	if err != nil {
		return err
	}
	defer stateLock.Close()
	// Distinct homes can target the same API socket. Serialize stale-socket
	// recovery with bind and close so a losing process cannot unlink the winner.
	socketLock, err := lockServiceFile(p.Socket+".agentctl-lock", "this API socket is in use")
	if err != nil {
		return err
	}
	defer socketLock.Close()
	if fi, err := os.Lstat(p.Socket); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("existing path is not a socket: %s", p.Socket)
		}
		conn, dialErr := net.DialTimeout("unix", p.Socket, time.Second)
		if dialErr == nil {
			conn.Close()
			return serviceBusyError("this API socket is in use")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) && !errors.Is(dialErr, os.ErrNotExist) {
			return dialErr
		}
		if err := os.Remove(p.Socket); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	pluginHost := plugins.NewHost(p.State)
	defer pluginHost.Close()
	startup := systemStartup()
	buildHandler, closeLauncher, err := startup.openLauncher(ctx, p, binary)
	if err != nil {
		return err
	}
	defer closeLauncher()
	handler, err := buildHandler(service.ToolSource{
		Compiled: service.CompiledTools(p.State), Plugins: pluginHost,
	})
	var grantErr service.ToolGrantError
	if errors.As(err, &grantErr) {
		return serviceGrantError{err}
	}
	if err != nil {
		return err
	}
	syscall.Umask(0077)
	listener, err := net.Listen("unix", p.Socket)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", p.Socket, err)
	}
	defer listener.Close()
	if err := os.Chmod(p.Socket, 0600); err != nil {
		return err
	}
	server := http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	access, err := startup.prepareAccess(ctx, p.State, handler)
	if err != nil {
		return err
	}
	if access.close != nil {
		defer access.close()
	}
	if access.serve == nil {
		err = server.Serve(listener)
	} else {
		defer server.Close()
		done := make(chan error, 2)
		go func() { done <- server.Serve(listener) }()
		go func() { done <- access.serve() }()
		err = <-done
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
