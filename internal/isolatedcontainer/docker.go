// Package isolatedcontainer contains an unwired Docker experiment. It is not
// an authorization, credential-delivery, or production isolation boundary.
package isolatedcontainer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type Outcome uint8

const (
	NotStarted Outcome = iota
	ConfirmedStopped
	Unknown
)

// ErrWorkloadInterrupted means cleanup found the container still running and
// had to attempt termination; its workload result must be treated as uncertain.
var ErrWorkloadInterrupted = errors.New("container required termination; workload result is uncertain")

// Config is for trusted host code only. ImageID and Command are selected by
// that host, never by a worker. Docker records Command in inspectable metadata;
// arguments must contain no credentials. Entrypoint and the pinned image's
// environment are also trusted profile inputs. Checkout is a disposable standalone
// checkout, not the source repository or an authorization capability.
// Docker daemon trust, source/mount identity and nested mounts are not proven.
// Stdin, Stdout and Stderr remain caller-owned; Run does not close them. They
// must be suitable for a child process, and the caller must coordinate their
// lifetime and cancellation. A stream does not authenticate its peer.
type Config struct {
	Docker, Socket, ImageID, Checkout, Entrypoint string
	Command                                       []string
	Stdin, Stdout, Stderr                         *os.File
}

var imageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)
var reservationID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Prepare returns a non-secret identity for one launch attempt. A future
// caller must durably reserve it before dispatch and never reuse it, including
// after restart. This package does not provide that persistence or fencing.
func Prepare() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]), nil
}

// Run starts one disposable container. On cancellation or ambiguous Docker
// failure it returns Unknown, even if best-effort cleanup finds nothing:
// a request may still be in flight at the daemon. Callers must reconcile such
// outcomes before retrying. No result establishes isolation or policy access.
func Run(ctx context.Context, reservation string, c Config) (Outcome, error) {
	return run(ctx, reservation, c, nil)
}

// afterInspect is a test-only barrier for the transition before dispatch.
func run(ctx context.Context, reservation string, c Config, afterInspect func()) (Outcome, error) {
	return runMode(ctx, reservation, c, afterInspect, nil)
}

func runMode(ctx context.Context, reservation string, c Config, afterInspect func(), check PreStartCheck) (Outcome, error) {
	if ctx == nil || !reservationID.MatchString(reservation) || !filepath.IsAbs(c.Docker) || !filepath.IsAbs(c.Socket) || !filepath.IsAbs(c.Checkout) || !filepath.IsAbs(c.Entrypoint) || !imageID.MatchString(c.ImageID) || len(c.Command) == 0 {
		return NotStarted, errors.New("invalid trusted container configuration")
	}
	if _, ok := ctx.Deadline(); !ok {
		return NotStarted, errors.New("container operation requires a deadline")
	}
	unknown := func(err error) (Outcome, error) {
		return Unknown, errors.Join(err, ctx.Err(), context.Cause(ctx))
	}
	if strings.ContainsAny(c.Checkout, ",\n\r") {
		return NotStarted, errors.New("invalid checkout mount")
	}
	resolved, err := filepath.EvalSymlinks(c.Checkout)
	if err != nil || resolved != filepath.Clean(c.Checkout) {
		return NotStarted, errors.New("checkout mount must be a resolved directory")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return NotStarted, errors.New("checkout mount is not a directory")
	}
	socket, err := os.Stat(c.Socket)
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		return NotStarted, errors.New("selected local Docker socket is unavailable")
	}
	configDir, err := os.MkdirTemp("", "commander-docker-config-")
	if err != nil {
		return NotStarted, err
	}
	defer os.RemoveAll(configDir)
	command := func(ctx context.Context, args ...string) *exec.Cmd {
		args = append([]string{"--config", configDir, "--host", "unix://" + c.Socket}, args...)
		cmd := exec.CommandContext(ctx, c.Docker, args...)
		cmd.Env = []string{"HOME=" + configDir, "DOCKER_CONFIG=" + configDir, "PATH=/usr/bin:/bin"}
		cmd.WaitDelay = time.Second
		return cmd
	}
	var images []struct {
		ID           string
		OS           string
		Architecture string
		Config       struct {
			Volumes map[string]json.RawMessage
			Env     []string
		}
	}
	imageInspect := command(ctx, "image", "inspect", c.ImageID)
	imageOutput := &boundedOutput{limit: 64 << 10}
	imageInspect.Stdout = imageOutput
	err = imageInspect.Run()
	data := imageOutput.Bytes()
	if err != nil || json.Unmarshal(data, &images) != nil || len(images) != 1 || images[0].ID != c.ImageID || images[0].OS != "linux" || images[0].Architecture != runtime.GOARCH || len(images[0].Config.Volumes) != 0 {
		if ctx.Err() != nil {
			return NotStarted, errors.Join(ctx.Err(), context.Cause(ctx))
		}
		return NotStarted, errors.New("pinned local worker image is unavailable or unsupported")
	}
	if check != nil && !validImageInspection(data) {
		return NotStarted, errors.New("pinned image inspection is ambiguous or incomplete")
	}
	if afterInspect != nil {
		afterInspect()
	}
	if check != nil {
		return runChecked(ctx, command, reservation, c, resolved, images[0].Config.Env, check)
	}
	instance := reservation
	name := "commander-isolated-" + instance
	args := append([]string{"run"}, profileArgs(reservation, c, resolved)...)
	cmd := command(ctx, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	if err := cmd.Start(); err != nil {
		return NotStarted, errors.Join(err, ctx.Err(), context.Cause(ctx))
	}
	waitErr := cmd.Wait()
	runErr := errors.Join(waitErr, ctx.Err(), context.Cause(ctx))
	// Docker CLI exit 125 can mean its create request collided with an
	// existing name. Never inspect, kill or remove that other container.
	exit, normalExit := waitErr.(*exec.ExitError)
	if normalExit && exit.ExitCode() == 125 {
		return unknown(runErr)
	}
	abnormalExit := waitErr != nil && (!normalExit || exit.ExitCode() < 0)
	return finishContainer(ctx, command, name, instance, "", runErr, abnormalExit)
}

func finishContainer(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, lookup, instance, expectedID string, runErr error, abnormalExit bool) (Outcome, error) {
	unknown := func(err error) (Outcome, error) {
		return Unknown, errors.Join(err, ctx.Err(), context.Cause(ctx))
	}
	// Cleanup uses an independent deadline after caller cancellation. A missing
	// container is still ambiguous: docker run may have been interrupted while
	// the daemon was processing creation.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id, running, status, exitCode, inspectErr := inspect(cleanupCtx, command, lookup, instance, expectedID != "")
	if inspectErr != nil {
		return unknown(errors.Join(runErr, inspectErr))
	}
	if expectedID != "" && id != expectedID {
		return unknown(errors.Join(runErr, errors.New("container identity changed")))
	}
	forced := running
	if running {
		runErr = errors.Join(runErr, ErrWorkloadInterrupted)
		if err := command(cleanupCtx, "kill", id).Run(); err != nil {
			return unknown(errors.Join(runErr, err))
		}
		priorID := id
		id, running, status, exitCode, inspectErr = inspect(cleanupCtx, command, lookup, instance, expectedID != "")
		if inspectErr != nil || running || id != priorID {
			return unknown(errors.Join(runErr, inspectErr, errors.New("container stop was not confirmed")))
		}
	}
	if expectedID != "" && !forced && !abnormalExit && ctx.Err() == nil {
		expectedExit := 0
		var exit *exec.ExitError
		if errors.As(runErr, &exit) {
			expectedExit = exit.ExitCode()
		}
		if status != "exited" || exitCode == nil || *exitCode != expectedExit {
			return unknown(errors.Join(runErr, errors.New("container completion was not confirmed")))
		}
	}
	if err := command(cleanupCtx, "rm", id).Run(); err != nil {
		return unknown(errors.Join(runErr, fmt.Errorf("remove stopped container: %w", err)))
	}
	if ctx.Err() != nil || abnormalExit {
		return unknown(runErr)
	}
	return ConfirmedStopped, runErr
}

func profileArgs(reservation string, c Config, checkout string) []string {
	args := []string{"-i", "--name", "commander-isolated-" + reservation, "--label", "agentcommander.instance=" + reservation,
		"--pull", "never", "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--user", "65534:65534", "--pids-limit", "64", "--memory", "256m", "--cpus", "1", "--runtime", "runc", "--oom-kill-disable=false", "--no-healthcheck",
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777", "--workdir", "/workspace",
		"--mount", "type=bind,src=" + checkout + ",dst=/workspace", "--entrypoint", c.Entrypoint, c.ImageID}
	return append(args, c.Command...)
}

func inspect(ctx context.Context, command func(context.Context, ...string) *exec.Cmd, name, instance string, strict bool) (string, bool, string, *int, error) {
	var entries []struct {
		ID     string
		Config struct{ Labels map[string]string }
		State  struct {
			Running  *bool
			Status   string
			ExitCode *int
		}
	}
	cmd := command(ctx, "inspect", name)
	output := &boundedOutput{limit: 64 << 10}
	cmd.Stdout = output
	err := cmd.Run()
	data := output.Bytes()
	if err != nil || strict && !validCompletionInspection(data) || json.NewDecoder(bytes.NewReader(data)).Decode(&entries) != nil || len(entries) != 1 || !containerID.MatchString(entries[0].ID) || entries[0].Config.Labels["agentcommander.instance"] != instance || entries[0].State.Running == nil {
		return "", false, "", nil, errors.New("container identity or state unavailable")
	}
	return entries[0].ID, *entries[0].State.Running, entries[0].State.Status, entries[0].State.ExitCode, nil
}
