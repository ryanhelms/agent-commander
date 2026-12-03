package isolatedcontainer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type checkedFixture struct {
	dir, id, reservation, image, inspectFile, eventFile string
	config                                              Config
	record                                              map[string]any
}

func newCheckedFixture(t *testing.T, createAction, startAction string) *checkedFixture {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ac-checked-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	reservation, err := Prepare()
	if err != nil {
		t.Fatal(err)
	}
	f := &checkedFixture{dir: dir, id: strings.Repeat("c", 64), reservation: reservation, image: "sha256:" + strings.Repeat("b", 64), inspectFile: filepath.Join(dir, "inspect.json"), eventFile: filepath.Join(dir, "events")}
	docker := filepath.Join(dir, "docker")
	f.config = Config{Docker: docker, Socket: socket, ImageID: f.image, Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}}
	f.record = map[string]any{
		"Id": f.id, "Image": f.image,
		"State":      map[string]any{"Status": "created", "Running": false, "ExitCode": 0},
		"Config":     map[string]any{"User": "65534:65534", "WorkingDir": "/workspace", "AttachStdin": true, "OpenStdin": true, "Tty": false, "Entrypoint": []string{"/bin/sh"}, "Cmd": []string{"-c", "true"}, "Env": []string{}, "Volumes": nil, "Labels": map[string]string{"agentcommander.instance": reservation}, "Healthcheck": map[string]any{"Test": []string{"NONE"}}},
		"HostConfig": map[string]any{"NetworkMode": "none", "PidMode": "", "IpcMode": "private", "UTSMode": "", "UsernsMode": "", "CgroupnsMode": "private", "Privileged": false, "ReadonlyRootfs": true, "AutoRemove": false, "CapAdd": nil, "CapDrop": []string{"ALL"}, "SecurityOpt": []string{"no-new-privileges"}, "PidsLimit": 64, "Memory": 256 << 20, "NanoCpus": 1_000_000_000, "Devices": nil, "DeviceRequests": nil, "DeviceCgroupRules": nil, "VolumesFrom": nil, "Binds": nil, "GroupAdd": nil, "PortBindings": nil, "Tmpfs": map[string]string{"/tmp": "rw,nosuid,nodev,noexec,size=32m,mode=1777"}, "Mounts": []any{map[string]any{"Type": "bind", "Source": dir, "Target": "/workspace"}}},
		"Mounts":     []any{map[string]any{"Type": "bind", "Source": dir, "Destination": "/workspace", "RW": true, "Propagation": "rprivate"}},
	}
	f.record["HostConfig"].(map[string]any)["PublishAllPorts"] = false
	f.record["HostConfig"].(map[string]any)["RestartPolicy"] = map[string]any{"Name": "no", "MaximumRetryCount": 0}
	f.record["HostConfig"].(map[string]any)["Links"] = nil
	f.record["HostConfig"].(map[string]any)["Runtime"] = "runc"
	f.record["HostConfig"].(map[string]any)["OomKillDisable"] = false
	f.writeRecord(t)
	exitedFile, startedFile := filepath.Join(dir, "exited.json"), filepath.Join(dir, "started")
	f.record["State"] = map[string]any{"Status": "exited", "Running": false, "ExitCode": 0}
	exited, err := json.Marshal([]any{f.record})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exitedFile, exited, 0600); err != nil {
		t.Fatal(err)
	}
	f.record["State"] = map[string]any{"Status": "created", "Running": false, "ExitCode": 0}
	if createAction == "" {
		createAction = "echo " + f.id
	}
	if startAction == "" {
		startAction = fmt.Sprintf("touch %q; exit 0", startedFile)
	}
	script := fmt.Sprintf(`#!/bin/sh
for arg; do last=$arg; done
case " $* " in
 *" image inspect "*) echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null,"Env":[]}}]' ;;
 *" create -i "*) echo create >> %q; %s ;;
 *" inspect "*) echo "inspect:$last" >> %q; if test -f %q; then cat %q; else cat %q; fi ;;
 *" start -a -i "*) echo "start:$last" >> %q; %s ;;
 *" kill "*) echo "kill:$last" >> %q ;;
 *" rm "*) echo "rm:$last" >> %q ;;
 *) exit 1 ;;
esac
`, f.image, runtime.GOARCH, f.eventFile, createAction, f.eventFile, startedFile, exitedFile, f.inspectFile, f.eventFile, startAction, f.eventFile, f.eventFile)
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *checkedFixture) writeRecord(t *testing.T) {
	t.Helper()
	raw, err := json.Marshal([]any{f.record})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.inspectFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *checkedFixture) events(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(f.eventFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRunCheckedCreateInspectAndStart(t *testing.T) {
	f := newCheckedFixture(t, "", "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	called := 0
	got, err := RunChecked(ctx, f.reservation, f.config, func(_ context.Context, p PreStart) error {
		called++
		if p != (PreStart{Reservation: f.reservation, ContainerID: f.id, ImageID: f.image}) {
			t.Fatalf("observation: %+v", p)
		}
		return nil
	})
	if got != ConfirmedStopped || err != nil || called != 1 {
		t.Fatalf("run: %v %v calls=%d", got, err, called)
	}
	want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\nrm:" + f.id + "\n"
	if log := f.events(t); log != want {
		t.Fatalf("events %q want %q", log, want)
	}
}

func TestRunCheckedRejectsUnverifiedContainers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*checkedFixture)
	}{
		{"image", func(f *checkedFixture) { f.record["Image"] = "sha256:" + strings.Repeat("d", 64) }},
		{"identity", func(f *checkedFixture) { f.record["Id"] = strings.Repeat("d", 64) }},
		{"missing_privileged", func(f *checkedFixture) { delete(f.record["HostConfig"].(map[string]any), "Privileged") }},
		{"privileged", func(f *checkedFixture) { f.record["HostConfig"].(map[string]any)["Privileged"] = true }},
		{"network", func(f *checkedFixture) { f.record["HostConfig"].(map[string]any)["NetworkMode"] = "host" }},
		{"runtime", func(f *checkedFixture) { f.record["HostConfig"].(map[string]any)["Runtime"] = "unexpected-runtime" }},
		{"oom_disabled", func(f *checkedFixture) { f.record["HostConfig"].(map[string]any)["OomKillDisable"] = true }},
		{"sysctls", func(f *checkedFixture) {
			f.record["HostConfig"].(map[string]any)["Sysctls"] = map[string]string{"kernel.hostname": "unexpected"}
		}},
		{"extra_mount", func(f *checkedFixture) {
			f.record["Mounts"] = append(f.record["Mounts"].([]any), map[string]any{"Type": "bind", "Source": "/", "Destination": "/other", "RW": true, "Propagation": "rprivate"})
		}},
		{"already_running", func(f *checkedFixture) { f.record["State"] = map[string]any{"Status": "running", "Running": true} }},
		{"label", func(f *checkedFixture) {
			f.record["Config"].(map[string]any)["Labels"] = map[string]string{"agentcommander.instance": "other"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckedFixture(t, "", "")
			tc.mutate(f)
			f.writeRecord(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			called := false
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { called = true; return nil })
			if got != Unknown || err == nil || called {
				t.Fatalf("unverified container: %v %v called=%t", got, err, called)
			}
			if log := f.events(t); log != "create\ninspect:"+f.id+"\n" {
				t.Fatalf("unexpected actions: %q", log)
			}
		})
	}
}

func TestRunCheckedDenialAndPostCheckChange(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			f := newCheckedFixture(t, "", "")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			denied := errors.New("fixture denied")
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error {
				if changed {
					f.record["Image"] = "sha256:" + strings.Repeat("d", 64)
					f.writeRecord(t)
					return nil
				}
				return denied
			})
			wantLog := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\n"
			if changed {
				if got != Unknown || err == nil {
					t.Fatalf("changed: %v %v", got, err)
				}
			} else {
				wantLog += "rm:" + f.id + "\n"
				if got != NotStarted || !errors.Is(err, denied) {
					t.Fatalf("denied: %v %v", got, err)
				}
			}
			if log := f.events(t); log != wantLog {
				t.Fatalf("unexpected actions: %q", log)
			}
		})
	}
}

func TestRunCheckedAmbiguousCreateDoesNotCleanByName(t *testing.T) {
	for _, action := range []string{"exit 125", "echo invalid-id"} {
		t.Run(action, func(t *testing.T) {
			f := newCheckedFixture(t, action, "")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { t.Fatal("unexpected check"); return nil })
			if got != Unknown || err == nil {
				t.Fatalf("ambiguous create: %v %v", got, err)
			}
			if log := f.events(t); log != "create\n" {
				t.Fatalf("unexpected cleanup: %q", log)
			}
		})
	}
}

func TestRunCheckedRejectsAmbiguousImageBeforeCreate(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"duplicate", `{"Id":`, `{"Id":"other","Id":`},
		{"missing_environment", `"Env":[]`, `"Other":[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckedFixture(t, "", "")
			raw, err := os.ReadFile(f.config.Docker)
			if err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(string(raw), tc.old, tc.replacement, 1)
			if changed == string(raw) {
				t.Fatal("image fixture mutation failed")
			}
			if err := os.WriteFile(f.config.Docker, []byte(changed), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { t.Fatal("unexpected check"); return nil })
			if got != NotStarted || err == nil {
				t.Fatalf("image inspection: %v %v", got, err)
			}
			if _, err := os.Stat(f.eventFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("create attempted: %v", err)
			}
		})
	}
}

func TestRunCheckedRejectsDuplicateInspectionKeys(t *testing.T) {
	f := newCheckedFixture(t, "", "")
	raw, err := os.ReadFile(f.inspectFile)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(raw), `"Id":`, `"Id":"other","Id":`, 1)
	if changed == string(raw) {
		t.Fatal("missing fixture ID")
	}
	if err := os.WriteFile(f.inspectFile, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { t.Fatal("unexpected check"); return nil })
	if got != Unknown || err == nil {
		t.Fatalf("duplicate key: %v %v", got, err)
	}
	if log := f.events(t); log != "create\ninspect:"+f.id+"\n" {
		t.Fatalf("unexpected actions: %q", log)
	}
}

func TestRunCheckedCancellationDuringCreateIsUnknown(t *testing.T) {
	f := newCheckedFixture(t, "exec sleep 30", "")
	deadline, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	type result struct {
		outcome Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		o, e := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
		done <- result{o, e}
	}()
	for {
		if log, err := os.ReadFile(f.eventFile); err == nil && string(log) == "create\n" {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("create did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cause := errors.New("fixture cancellation")
	cancel(cause)
	got := <-done
	if got.outcome != Unknown || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, cause) {
		t.Fatalf("create cancellation: %v %v", got.outcome, got.err)
	}
	if log := f.events(t); log != "create\n" {
		t.Fatalf("unexpected cleanup: %q", log)
	}
}

func TestRunCheckedCancellationAfterRecheckDoesNotStart(t *testing.T) {
	f := newCheckedFixture(t, "", "")
	deadline, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	cause := errors.New("fixture lease canceled")
	got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { cancel(cause); return nil })
	if got != NotStarted || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("pre-start cancellation: %v %v", got, err)
	}
	want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nrm:" + f.id + "\n"
	if log := f.events(t); log != want {
		t.Fatalf("unexpected actions: %q", log)
	}
}

func TestRunCheckedSignalDuringStartIsUnknown(t *testing.T) {
	f := newCheckedFixture(t, "", "kill -TERM $$; exit 1")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
	if got != Unknown || err == nil {
		t.Fatalf("signal: %v %v", got, err)
	}
	want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\nrm:" + f.id + "\n"
	if log := f.events(t); log != want {
		t.Fatalf("unexpected actions: %q", log)
	}
}

func TestRunCheckedSuccessfulCLIWithoutContainerExitIsUnknown(t *testing.T) {
	f := newCheckedFixture(t, "", "exit 0")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
	if got != Unknown || err == nil {
		t.Fatalf("unconfirmed container completion: %v %v", got, err)
	}
	want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\n"
	if log := f.events(t); log != want {
		t.Fatalf("unexpected actions: %q", log)
	}
}

func TestRunCheckedReportsMatchingNonzeroWorkloadExit(t *testing.T) {
	f := newCheckedFixture(t, "", fmt.Sprintf("touch %q; exit 42", filepath.Join("PLACEHOLDER", "started")))
	// Use only this fixture's marker and synthetic exit record.
	docker, err := os.ReadFile(f.config.Docker)
	if err != nil {
		t.Fatal(err)
	}
	docker = []byte(strings.Replace(string(docker), filepath.Join("PLACEHOLDER", "started"), filepath.Join(f.dir, "started"), 1))
	if err := os.WriteFile(f.config.Docker, docker, 0700); err != nil {
		t.Fatal(err)
	}
	f.record["State"] = map[string]any{"Status": "exited", "Running": false, "ExitCode": 42}
	raw, err := json.Marshal([]any{f.record})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "exited.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
	var exit *exec.ExitError
	if got != ConfirmedStopped || !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("nonzero exit: %v %v", got, err)
	}
	want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\nrm:" + f.id + "\n"
	if log := f.events(t); log != want {
		t.Fatalf("unexpected actions: %q", log)
	}
}

func TestRunCheckedRejectsAmbiguousCompletionInspection(t *testing.T) {
	for _, mode := range []string{"duplicate_id", "running_alias", "oversize", "valid_overflow"} {
		t.Run(mode, func(t *testing.T) {
			f := newCheckedFixture(t, "", "")
			path := filepath.Join(f.dir, "exited.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			changed := string(raw)
			switch mode {
			case "duplicate_id":
				changed = strings.Replace(changed, `"Id":`, `"Id":"other","Id":`, 1)
			case "running_alias":
				changed = strings.Replace(changed, `"Running":false`, `"Running":true,"running":false`, 1)
			case "oversize":
				changed = strings.Repeat(" ", (64<<10)+1)
			case "valid_overflow":
				changed += strings.Repeat(" ", 70<<10)
			}
			if changed == string(raw) {
				t.Fatal("fixture mutation failed")
			}
			if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
			if got != Unknown || err == nil {
				t.Fatalf("completion inspection: %v %v", got, err)
			}
			want := "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\n"
			if log := f.events(t); log != want {
				t.Fatalf("unexpected cleanup: %q", log)
			}
		})
	}
}

func TestRunCheckedRejectsOversizedValidOutputAtEveryPhase(t *testing.T) {
	for _, phase := range []string{"image", "create", "created_inspect", "completion_inspect"} {
		t.Run(phase, func(t *testing.T) {
			f := newCheckedFixture(t, "", "")
			var path, content, want string
			switch phase {
			case "image":
				path = filepath.Join(f.dir, "image-output")
				content = fmt.Sprintf(`[{"Id":%q,"Os":"linux","Architecture":%q,"Config":{"Volumes":null,"Env":[]}}]`, f.image, runtime.GOARCH) + strings.Repeat(" ", 70<<10)
			case "create":
				path = filepath.Join(f.dir, "create-output")
				content = f.id + strings.Repeat(" ", 512)
				want = "create\n"
			case "created_inspect":
				path = f.inspectFile
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				content = string(raw) + strings.Repeat(" ", (1<<20)+1)
				want = "create\ninspect:" + f.id + "\n"
			case "completion_inspect":
				path = filepath.Join(f.dir, "exited.json")
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				content = string(raw) + strings.Repeat(" ", 70<<10)
				want = "create\ninspect:" + f.id + "\ninspect:" + f.id + "\nstart:" + f.id + "\ninspect:" + f.id + "\n"
			}
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			if phase == "image" || phase == "create" {
				script, err := os.ReadFile(f.config.Docker)
				if err != nil {
					t.Fatal(err)
				}
				var old string
				if phase == "image" {
					old = fmt.Sprintf(`echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null,"Env":[]}}]'`, f.image, runtime.GOARCH)
				} else {
					old = "echo " + f.id
				}
				changed := strings.Replace(string(script), old, fmt.Sprintf("cat %q", path), 1)
				if changed == string(script) {
					t.Fatal("fixture script mutation failed")
				}
				if err := os.WriteFile(f.config.Docker, []byte(changed), 0700); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := RunChecked(ctx, f.reservation, f.config, func(context.Context, PreStart) error { return nil })
			expected := Unknown
			if phase == "image" {
				expected = NotStarted
			}
			if got != expected || err == nil {
				t.Fatalf("oversized %s output: %v %v", phase, got, err)
			}
			log, readErr := os.ReadFile(f.eventFile)
			if phase == "image" && errors.Is(readErr, os.ErrNotExist) {
				return
			}
			if readErr != nil || string(log) != want {
				t.Fatalf("unexpected actions: %q %v", log, readErr)
			}
		})
	}
}
