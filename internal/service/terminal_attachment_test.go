package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type terminalFixtureLauncher struct {
	continuityLauncher
	resolve func(string) (TerminalAttachment, error)
}

func (p terminalFixtureLauncher) ResolveTerminal(_ context.Context, id string) (TerminalAttachment, error) {
	return p.resolve(id)
}

func TestTerminalAttachmentOwnerAndRunnerIdentity(t *testing.T) {
	f := newFixture(t)
	var calls int
	var resolveErr error
	launcher := terminalFixtureLauncher{continuityLauncher: continuityLauncher{recorder: f.p}}
	launcher.resolve = func(id string) (TerminalAttachment, error) {
		calls++
		return TerminalAttachment{WorkerID: id, SocketPath: "/tmp/test.sock", SessionID: "$17"}, resolveErr
	}
	var err error
	if f.api, err = New(f.dir, launcher); err != nil {
		t.Fatal(err)
	}
	coord := f.run()
	worker := f.delegate(coord, "local")
	path := "/v1/workers/" + worker.ID + "/terminal"
	var got TerminalAttachment
	if err := json.Unmarshal(f.call("GET", path, "", nil, 200, ""), &got); err != nil ||
		got.WorkerID != worker.ID || got.SessionID != "$17" || got.SocketPath != "/tmp/test.sock" {
		t.Fatalf("unexpected attachment: %+v, %v", got, err)
	}
	f.call("GET", path, worker.Token, nil, 403, "")
	f.call("GET", path, coord.Token, nil, 403, "")
	f.call("GET", "/v1/workers/missing/terminal", "", nil, 404, "")
	f.call("POST", "/v1/runs/"+coord.RunID+"/workers", "", map[string]string{
		"name": "remote", "task": "remote worker", "host": "linux-build",
	}, 201, "")
	remote := f.launched()
	remotePath := "/v1/workers/" + remote.ID + "/terminal"
	if err := json.Unmarshal(f.call("GET", remotePath, "", nil, 200, ""), &got); err != nil || got.WorkerID != remote.ID {
		t.Fatalf("unexpected attachment for SSH runner: %+v, %v", got, err)
	}
	f.call("GET", remotePath, remote.Token, nil, 403, "")
	if calls != 2 {
		t.Fatalf("resolved %d times; only owner lookups should reach tmux", calls)
	}
	resolveErr = errors.New("fixture resolver failure")
	var failure struct{ Error string }
	if err := json.Unmarshal(f.call("GET", path, "", nil, 409, ""), &failure); err != nil ||
		failure.Error != "the original dedicated tmux terminal is unavailable" {
		t.Fatalf("unexpected terminal conflict: %+v, %v", failure, err)
	}
}
