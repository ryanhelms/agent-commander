package hostdeploy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"agentcommander.network/hostkit/sshx"

	"agentcommander/internal/headless"
	"agentcommander/internal/plugins"
)

// Runner runs a shell script on a server. sshx.Target is one; tests use a
// fake that runs the server side in process.
type Runner interface {
	Platform(ctx context.Context) (goos, arch string, err error)
	Run(ctx context.Context, script string, stdin io.Reader) ([]byte, error)
}

// PluginOptions control a plugin deploy.
type PluginOptions struct {
	Target      Runner
	Destination string
	// StateDir is this Mac's Commander state directory, which holds the
	// installed plugin and the consent the owner gave for it.
	StateDir string
	ID       string
	Progress func(headless.Step)
}

// PluginResult is a plugin deploy's outcome.
type PluginResult struct {
	Destination string          `json:"destination"`
	ID          string          `json:"id"`
	Version     string          `json:"version,omitempty"`
	Digest      string          `json:"digest,omitempty"`
	Tools       []string        `json:"tools,omitempty"`
	Steps       []headless.Step `json:"steps"`
	OK          bool            `json:"ok"`
}

func (r *PluginResult) add(o PluginOptions, s headless.Step) bool {
	r.Steps = append(r.Steps, s)
	if o.Progress != nil {
		o.Progress(s)
	}
	return s.OK || !s.Required
}

var errOlderServer = errors.New("the server's Commander does not take plugins; deploy a newer release with agentctl host deploy first")

// DeployPlugin sends a plugin installed on this Mac to the headless service
// on the target. The package goes exactly as installed here, with a statement
// of its version, digest and the consent the owner gave on this Mac. The
// server installs it only when all three match what it received, so the
// server never installs anything the owner did not consent to here.
// Installing grants nothing: a tool still needs a project grant on the host.
func DeployPlugin(ctx context.Context, o PluginOptions) PluginResult {
	r := PluginResult{Destination: o.Destination, ID: o.ID}
	goos, arch, err := o.Target.Platform(ctx)
	if err == nil && goos != "linux" {
		err = fmt.Errorf("the server runs %s; the headless service needs Linux", goos)
	}
	if !r.add(o, step("connect", err, "linux/"+arch)) {
		return r
	}
	archive, err := os.CreateTemp("", "agent-commander-plugin-*.tar.gz")
	if !r.add(o, step("prepare", err, "")) {
		return r
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	statement, err := plugins.ExportForHost(o.StateDir, o.ID, archive)
	if err == nil {
		_, err = archive.Seek(0, io.SeekStart)
	}
	if !r.add(o, step("package", err, statement.Version+" "+statement.Digest)) {
		return r
	}
	r.Version, r.Digest = statement.Version, statement.Digest
	encoded, err := json.Marshal(statement)
	if !r.add(o, step("statement", err, fmt.Sprintf("%d consent items", len(statement.Consent.Capabilities)))) {
		return r
	}
	script := `current=` + remoteData + `/current/agentctl
if [ ! -x "$current" ]; then echo "the headless service is not installed on this server; run agentctl host deploy first" >&2; exit 3; fi
exec "$current" host plugin-install --statement ` + sshx.Quote(base64.StdEncoding.EncodeToString(encoded))
	out, err := o.Target.Run(ctx, script, archive)
	var installed plugins.Record
	// An older agentctl does not know plugin-install: it prints its usage and fails.
	var remote *sshx.Error
	if errors.As(err, &remote) && strings.Contains(remote.Stderr, "usage:") {
		err = errOlderServer
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(out), &installed); jerr != nil || installed.ID == "" {
		if err == nil {
			err = errOlderServer
		}
	} else if installed.ID != statement.ID || installed.Version != statement.Version || installed.Digest != statement.Digest {
		err = fmt.Errorf("the server reports %s %s %s, not the package that was sent", installed.ID, installed.Version, installed.Digest)
	}
	if !r.add(o, step("install", err, installed.ID+" "+installed.Version)) {
		return r
	}
	for _, tool := range installed.Tools {
		r.Tools = append(r.Tools, tool.ID)
	}
	r.OK = true
	return r
}
