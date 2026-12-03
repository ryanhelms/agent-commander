package isolatedcontainer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAttachedStreamWithoutDocker(t *testing.T) {
	for _, cancelStream := range []bool{false, true} {
		name := "eof"
		if cancelStream {
			name = "cancellation"
		}
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
			defer listener.Close()
			reservation, err := Prepare()
			if err != nil {
				t.Fatal(err)
			}
			image := "sha256:" + strings.Repeat("b", 64)
			docker := filepath.Join(dir, "docker")
			script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" image inspect "*) echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null}}]' ;;
  *" run -i "*) printf 'READY\n'; IFS= read -r value || exit 1; printf 'ACK:%%s\n' "$value"; IFS= read -r ignored || true ;;
  *" inspect "*) echo '[{"Id":"%s","Config":{"Labels":{"agentcommander.instance":"%s"}},"State":{"Running":false}}]' ;;
  *" rm "*) exit 0 ;;
  *) exit 1 ;;
esac
`, image, runtime.GOARCH, strings.Repeat("c", 64), reservation)
			if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			inRead, inWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer inRead.Close()
			defer inWrite.Close()
			outRead, outWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer outRead.Close()
			defer outWrite.Close()
			deadline := time.Now().Add(10 * time.Second)
			if err := inWrite.SetWriteDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if err := outRead.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			parent, stopDeadline := context.WithDeadline(context.Background(), deadline)
			defer stopDeadline()
			ctx, cancel := context.WithCancelCause(parent)
			defer cancel(nil)
			type result struct {
				outcome Outcome
				err     error
			}
			done := make(chan result, 1)
			go func() {
				outcome, err := Run(ctx, reservation, Config{Docker: docker, Socket: socket, ImageID: image, Checkout: dir, Entrypoint: "/bin/sh", Stdin: inRead, Stdout: outWrite, Command: []string{"-c", "true"}})
				done <- result{outcome, err}
			}()
			reader := bufio.NewReader(outRead)
			if line, err := reader.ReadString('\n'); err != nil || line != "READY\n" {
				t.Fatalf("fixture readiness: %q %v", line, err)
			}
			if _, err := fmt.Fprintln(inWrite, "synthetic"); err != nil {
				t.Fatal(err)
			}
			if line, err := reader.ReadString('\n'); err != nil || line != "ACK:synthetic\n" {
				t.Fatalf("fixture reply: %q %v", line, err)
			}
			var revoked error
			if cancelStream {
				revoked = errors.New("fixture cancellation")
				cancel(revoked)
			} else if err := inWrite.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-done:
				if cancelStream {
					if got.outcome != Unknown || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked) {
						t.Fatalf("canceled stream: %v %v", got.outcome, got.err)
					}
				} else if got.outcome != ConfirmedStopped || got.err != nil {
					t.Fatalf("completed stream: %v %v", got.outcome, got.err)
				}
			case <-parent.Done():
				t.Fatal("fake Docker runner did not return")
			}
			for _, file := range []*os.File{inRead, outWrite} {
				if _, err := file.Stat(); err != nil {
					t.Fatalf("runner closed caller-owned descriptor: %v", err)
				}
			}
		})
	}
}

func TestRunRequiresPreparedIdentityAndDeadline(t *testing.T) {
	id, err := Prepare()
	if err != nil || !reservationID.MatchString(id) {
		t.Fatalf("prepare: %q %v", id, err)
	}
	c := Config{Docker: "/bin/true", Socket: "/tmp/docker", ImageID: "sha256:" + strings.Repeat("a", 64), Checkout: "/tmp", Entrypoint: "/bin/sh", Command: []string{"-c", "true"}}
	if result, err := Run(context.Background(), id, c); result != NotStarted || err == nil {
		t.Fatalf("missing deadline: %v %v", result, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if result, err := Run(ctx, "invalid", c); result != NotStarted || err == nil {
		t.Fatalf("invalid identity: %v %v", result, err)
	}
}

func TestRunPreservesCancellationCauseBeforeDispatch(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
	defer listener.Close()
	id, err := Prepare()
	if err != nil {
		t.Fatal(err)
	}
	image := "sha256:" + strings.Repeat("b", 64)
	docker, dispatched := filepath.Join(dir, "docker"), filepath.Join(dir, "dispatched")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" image inspect "*) echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null}}]' ;;
  *" run "*) touch %q ;;
  *) exit 1 ;;
esac
`, image, runtime.GOARCH, dispatched)
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline, stopDeadline := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopDeadline()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	revoked := errors.New("fixture lease revoked")
	called := false
	got, err := run(ctx, id, Config{Docker: docker, Socket: socket, ImageID: image, Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}}, func() {
		called = true
		cancel(revoked)
	})
	if !called || got != NotStarted || !errors.Is(err, context.Canceled) || !errors.Is(err, revoked) {
		t.Fatalf("before dispatch: called=%t outcome=%v error=%v", called, got, err)
	}
	if _, err := os.Stat(dispatched); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run dispatched despite cancellation: %v", err)
	}
}

func TestRunCancellationDuringImageInspectionDoesNotDispatch(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
	defer listener.Close()
	id, err := Prepare()
	if err != nil {
		t.Fatal(err)
	}
	docker, inspecting, dispatched := filepath.Join(dir, "docker"), filepath.Join(dir, "inspecting"), filepath.Join(dir, "dispatched")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" image inspect "*) touch %q; exec sleep 30 ;;
  *" run "*) touch %q ;;
  *) exit 1 ;;
esac
`, inspecting, dispatched)
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline, stopDeadline := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopDeadline()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	type result struct {
		outcome Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		o, err := Run(ctx, id, Config{Docker: docker, Socket: socket, ImageID: "sha256:" + strings.Repeat("b", 64), Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}})
		done <- result{o, err}
	}()
	for {
		if _, err := os.Stat(inspecting); err == nil {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("image inspection did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	revoked := errors.New("fixture lease revoked")
	cancel(revoked)
	got := <-done
	if got.outcome != NotStarted || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked) {
		t.Fatalf("inspection cancellation: %v %v", got.outcome, got.err)
	}
	if _, err := os.Stat(dispatched); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run dispatched during canceled inspection: %v", err)
	}
}

func TestRunCancellationReturnsUnknownAndCleansOnlyMatchingIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		matching bool
		signal   bool
	}{{"matching", true, false}, {"mismatched", false, false}, {"signal", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
			defer listener.Close()
			id, err := Prepare()
			if err != nil {
				t.Fatal(err)
			}
			label := id
			if !tc.matching {
				label = strings.Repeat("a", 32)
			}
			image := "sha256:" + strings.Repeat("b", 64)
			marker, removed := filepath.Join(dir, "started"), filepath.Join(dir, "removed")
			docker := filepath.Join(dir, "docker")
			run := fmt.Sprintf("touch %q; exec sleep 30", marker)
			if tc.signal {
				run = fmt.Sprintf("touch %q; kill -TERM $$; exit 1", marker)
			}
			script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" image inspect "*) echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null}}]' ;;
  *" run "*) %s ;;
  *" inspect "*) echo '[{"Id":"%s","Config":{"Labels":{"agentcommander.instance":"%s"}},"State":{"Running":false}}]' ;;
  *" rm "*) touch %q ;;
  *) exit 1 ;;
esac
`, image, runtime.GOARCH, run, strings.Repeat("c", 64), label, removed)
			if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			deadline, stopDeadline := context.WithTimeout(context.Background(), 10*time.Second)
			defer stopDeadline()
			ctx, cancel := context.WithCancelCause(deadline)
			defer cancel(nil)
			revoked := errors.New("fixture lease revoked")
			type result struct {
				outcome Outcome
				err     error
			}
			done := make(chan result, 1)
			go func() {
				o, err := Run(ctx, id, Config{Docker: docker, Socket: socket, ImageID: image, Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}})
				done <- result{o, err}
			}()
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("fake run did not start")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if !tc.signal {
				cancel(revoked)
			}
			got := <-done
			if got.outcome != Unknown || got.err == nil || (!tc.signal && (!errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked))) {
				t.Fatalf("cancellation result: %v %v", got.outcome, got.err)
			}
			_, err = os.Stat(removed)
			if tc.matching != (err == nil) {
				t.Fatalf("cleanup matching=%t: %v", tc.matching, err)
			}
		})
	}
}

func TestRunClassifiesDockerCleanupOutcomes(t *testing.T) {
	const owned = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const other = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	for _, tc := range []struct {
		name                           string
		runExit, killExit, removeExit  int
		running, wrongLabel, changedID bool
		want                           Outcome
		wantErr                        bool
		events                         string
	}{
		{name: "normal", want: ConfirmedStopped, events: "image\nrun\ninspect\nrm:" + owned + "\n"},
		{name: "normal_nonzero", runExit: 42, want: ConfirmedStopped, wantErr: true, events: "image\nrun\ninspect\nrm:" + owned + "\n"},
		{name: "name_collision", runExit: 125, want: Unknown, wantErr: true, events: "image\nrun\n"},
		{name: "running_then_kill", running: true, want: ConfirmedStopped, wantErr: true, events: "image\nrun\ninspect\nkill:" + owned + "\ninspect\nrm:" + owned + "\n"},
		{name: "kill_fails", running: true, killExit: 1, want: Unknown, wantErr: true, events: "image\nrun\ninspect\nkill:" + owned + "\n"},
		{name: "identity_mismatch", wrongLabel: true, want: Unknown, wantErr: true, events: "image\nrun\ninspect\n"},
		{name: "identity_changes_after_kill", running: true, changedID: true, want: Unknown, wantErr: true, events: "image\nrun\ninspect\nkill:" + owned + "\ninspect\n"},
		{name: "remove_fails", removeExit: 1, want: Unknown, wantErr: true, events: "image\nrun\ninspect\nrm:" + owned + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
			defer listener.Close()
			reservation, err := Prepare()
			if err != nil {
				t.Fatal(err)
			}
			label := reservation
			if tc.wrongLabel {
				label = strings.Repeat("f", 32)
			}
			secondID := owned
			if tc.changedID {
				secondID = other
			}
			image := "sha256:" + strings.Repeat("b", 64)
			first := fmt.Sprintf(`[{"Id":%q,"Config":{"Labels":{"agentcommander.instance":%q}},"State":{"Running":%t}}]`, owned, label, tc.running)
			second := fmt.Sprintf(`[{"Id":%q,"Config":{"Labels":{"agentcommander.instance":%q}},"State":{"Running":false}}]`, secondID, label)
			docker, events, inspected := filepath.Join(dir, "docker"), filepath.Join(dir, "events"), filepath.Join(dir, "inspected")
			script := fmt.Sprintf(`#!/bin/sh
for arg; do last=$arg; done
case " $* " in
  *" image inspect "*) echo image >> %q; echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null}}]' ;;
  *" run -i "*) echo run >> %q; exit %d ;;
  *" inspect "*) echo inspect >> %q; if test -f %q; then echo '%s'; else touch %q; echo '%s'; fi ;;
  *" kill "*) echo "kill:$last" >> %q; exit %d ;;
  *" rm "*) echo "rm:$last" >> %q; exit %d ;;
  *) exit 1 ;;
esac
`, events, image, runtime.GOARCH, events, tc.runExit, events, inspected, second, inspected, first, events, tc.killExit, events, tc.removeExit)
			if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := Run(ctx, reservation, Config{Docker: docker, Socket: socket, ImageID: image, Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}})
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("outcome=%v error=%v", got, err)
			}
			if errors.Is(err, ErrWorkloadInterrupted) != tc.running {
				t.Fatalf("interrupted result for running=%t: %v", tc.running, err)
			}
			log, err := os.ReadFile(events)
			if err != nil || string(log) != tc.events {
				t.Fatalf("events %q, want %q: %v", log, tc.events, err)
			}
		})
	}
}

func TestRunPreservesCancellationCauseDuringCleanup(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ac-container-test-")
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
	defer listener.Close()
	id, err := Prepare()
	if err != nil {
		t.Fatal(err)
	}
	image := "sha256:" + strings.Repeat("b", 64)
	docker, entered, release := filepath.Join(dir, "docker"), filepath.Join(dir, "entered"), filepath.Join(dir, "release")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" image inspect "*) echo '[{"Id":"%s","Os":"linux","Architecture":"%s","Config":{"Volumes":null}}]' ;;
  *" run "*) exit 0 ;;
  *" inspect "*) touch %q; while test ! -f %q; do sleep .01; done; echo '[{"Id":"%s","Config":{"Labels":{"agentcommander.instance":"%s"}},"State":{"Running":false}}]' ;;
  *" rm "*) exit 0 ;;
  *) exit 1 ;;
esac
`, image, runtime.GOARCH, entered, release, strings.Repeat("c", 64), id)
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	deadline, stopDeadline := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopDeadline()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	type result struct {
		outcome Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		o, err := Run(ctx, id, Config{Docker: docker, Socket: socket, ImageID: image, Checkout: dir, Entrypoint: "/bin/sh", Command: []string{"-c", "true"}})
		done <- result{o, err}
	}()
	for {
		if _, err := os.Stat(entered); err == nil {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("cleanup inspection did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	revoked := errors.New("fixture lease revoked")
	cancel(revoked)
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.outcome != Unknown || !errors.Is(got.err, context.Canceled) || !errors.Is(got.err, revoked) {
		t.Fatalf("cleanup cancellation: %v %v", got.outcome, got.err)
	}
}
