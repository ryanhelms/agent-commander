package hostdeploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agentcommander.network/hostkit/sshx"

	"agentcommander/internal/plugins"
)

// fakeHost runs the server half of a plugin deploy in process, against its
// own state directory, as `agentctl host plugin-install` would over SSH.
type fakeHost struct {
	goos, state string
	scripts     []string
}

var statementArg = regexp.MustCompile(`host plugin-install --statement '?([A-Za-z0-9+/=]+)'?`)

func (h *fakeHost) Platform(context.Context) (string, string, error) { return h.goos, "arm64", nil }

func (h *fakeHost) Run(ctx context.Context, script string, stdin io.Reader) ([]byte, error) {
	h.scripts = append(h.scripts, script)
	match := statementArg.FindStringSubmatch(script)
	if match == nil {
		return nil, errors.New("unexpected script")
	}
	raw, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		return nil, err
	}
	var statement plugins.HostStatement
	if err := json.Unmarshal(raw, &statement); err != nil {
		return nil, err
	}
	record, err := plugins.InstallForHost(ctx, h.state, stdin, statement, plugins.InstallOptions{})
	if err != nil {
		return nil, err
	}
	return json.Marshal(record)
}

func installQuiet(t *testing.T, mac string, extra string) {
	t.Helper()
	pkg := t.TempDir()
	manifest := `{"schema":2,"id":"example.quiet","version":"1.2.0","api":"1","name":"Quiet"` + extra + `}`
	if err := os.WriteFile(filepath.Join(pkg, plugins.ManifestName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.Install(context.Background(), mac, pkg, plugins.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestDeployPluginSendsTheConsentedPackage(t *testing.T) {
	mac, host := t.TempDir(), &fakeHost{goos: "linux", state: t.TempDir()}
	installQuiet(t, mac, "")
	result := DeployPlugin(context.Background(), PluginOptions{Target: host, Destination: "ops@lab", StateDir: mac, ID: "example.quiet"})
	if !result.OK || result.Version != "1.2.0" || !strings.HasPrefix(result.Digest, "sha256:") {
		t.Fatalf("result = %+v", result)
	}
	installed, err := plugins.List(host.state)
	if err != nil || len(installed) != 1 || installed[0].Digest != result.Digest || installed[0].Consent == nil {
		t.Fatalf("host holds %+v, %v", installed, err)
	}
	if script := host.scripts[0]; !strings.Contains(script, `/current/agentctl`) || !strings.Contains(script, "exec ") {
		t.Fatalf("script = %s", script)
	}
}

func TestDeployPluginRefusesWithoutSendingAnything(t *testing.T) {
	mac := t.TempDir()
	installQuiet(t, mac, `,"capabilities":{"ui":["page"]}`)
	for name, tc := range map[string]struct {
		goos, id, want string
	}{
		"a macOS server":   {"darwin", "example.quiet", "needs Linux"},
		"a UI plugin":      {"linux", "example.quiet", "headless host"},
		"a missing plugin": {"linux", "example.absent", "not installed"},
	} {
		t.Run(name, func(t *testing.T) {
			host := &fakeHost{goos: tc.goos, state: t.TempDir()}
			result := DeployPlugin(context.Background(), PluginOptions{Target: host, Destination: "ops@lab", StateDir: mac, ID: tc.id})
			last := result.Steps[len(result.Steps)-1]
			if result.OK || !strings.Contains(last.Detail, tc.want) || len(host.scripts) != 0 {
				t.Fatalf("result = %+v, scripts %d", result, len(host.scripts))
			}
		})
	}
}

func TestDeployPluginReportsAnOlderServer(t *testing.T) {
	mac := t.TempDir()
	installQuiet(t, mac, "")
	// An older agentctl prints its usage to stderr and exits 1.
	older := runnerFunc(func(context.Context, string, io.Reader) ([]byte, error) {
		return nil, &sshx.Error{Err: errors.New("exit status 1"), Stderr: "usage:\n  On the server:"}
	})
	result := DeployPlugin(context.Background(), PluginOptions{Target: older, Destination: "ops@lab", StateDir: mac, ID: "example.quiet"})
	if result.OK || result.Steps[len(result.Steps)-1].Detail != errOlderServer.Error() {
		t.Fatalf("result = %+v", result)
	}
	// A refusal from a current server passes through.
	refused := runnerFunc(func(context.Context, string, io.Reader) ([]byte, error) {
		return nil, &sshx.Error{Err: errors.New("exit status 1"), Stderr: "agentctl: the package is sha256:1, not the sha256:2 that was consented to on the Mac"}
	})
	result = DeployPlugin(context.Background(), PluginOptions{Target: refused, Destination: "ops@lab", StateDir: mac, ID: "example.quiet"})
	if result.OK || !strings.Contains(result.Steps[len(result.Steps)-1].Detail, "consented to on the Mac") {
		t.Fatalf("refused result = %+v", result)
	}
}

type runnerFunc func(context.Context, string, io.Reader) ([]byte, error)

func (f runnerFunc) Platform(context.Context) (string, string, error) { return "linux", "amd64", nil }
func (f runnerFunc) Run(ctx context.Context, script string, stdin io.Reader) ([]byte, error) {
	return f(ctx, script, stdin)
}
