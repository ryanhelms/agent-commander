package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agentcommander/internal/hostdeploy"
	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
	"agentcommander/internal/plugins/releasefixture"
	"agentcommander/internal/toolregistry"
)

const (
	helloID      = "example.hello"
	helloVersion = "1.0.0"
	echoTool     = helloID + ".echo"
	helloRepo    = "rehearsal/commander-hello"
	profileID    = "headless-rehearsal"
	remoteDir    = "/home/ops/plugin-rehearsal"
	credential   = remoteDir + "/coordinator-token"
	project      = remoteDir + "/project"
)

func consentHello() plugins.Record {
	step("stage and consent to a signed Hello release in an isolated Mac profile")
	releases, bin := filepath.Join(work, "plugin-releases"), filepath.Join(work, "bin")
	must(os.Mkdir(bin, 0700))
	releasefixture.FakeGH(bin, releases)
	key := releasefixture.NewKey()
	example := filepath.Join(root, "examples/plugins/hello")
	archive := releasefixture.TarGz([]releasefixture.File{
		{Name: plugins.ManifestName, Body: string(mustRead(filepath.Join(example, plugins.ManifestName)))},
		{Name: "server.mjs", Body: string(mustRead(filepath.Join(example, "server.mjs")))},
	})
	releasefixture.Publish(releases, releasefixture.Release{
		Repository: helloRepo, Tag: "v" + helloVersion, ID: helloID, Version: helloVersion, Key: key,
		Archives: map[string]releasefixture.Archive{
			plugins.PlatformAny: {Name: "hello.tar.gz", Bytes: archive},
		},
	})
	path := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	out, err := cli(path, "plugin", "install", helloRepo+"@v"+helloVersion)
	must(err)
	var staged plugins.StagedView
	must(json.Unmarshal([]byte(out), &staged))
	expect(staged.ID == helloID && staged.Version == helloVersion && staged.Digest != "" &&
		staged.ConsentRequired && staged.InstalledVersion == "" && staged.Source.PublisherKey.Fingerprint == key.Fingerprint,
		"the signed Hello release was not staged for consent")

	out, err = cli(path, "plugin", "consent", helloID, "--key", key.Fingerprint, "--digest", staged.Digest)
	must(err)
	var record plugins.Record
	must(json.Unmarshal([]byte(out), &record))
	expect(record.ID == helloID && record.Version == helloVersion && record.Digest == staged.Digest &&
		record.Consent != nil && record.Consent.KeyFingerprint == key.Fingerprint,
		"the Mac did not install the consented Hello release")
	fmt.Println("consented to", helloID, helloVersion, record.Digest, "with publisher key", key.Fingerprint)
	return record
}

// Register the fixture before the first systemd start. Each installed
// version starts with the same ordinary, owner-local ACP profile.
func installFixtureProfile() {
	profiles := fmt.Sprintf(`{%q:{"command":"/usr/bin/node","args":[%q,%q]}}`,
		profileID, remoteDir+"/fixture-agent.mjs", credential)
	path := filepath.Join(work, "acp-profiles.json")
	must(os.WriteFile(path, []byte(profiles), 0600))
	_, err := ssh("mkdir -m 700 " + remoteDir + " && mkdir -m 700 " + project)
	must(err)
	ok("scp", "-q", "-F", sshConfig, path, filepath.Join(root, "deploy/headless/testhost/fixture-agent.mjs"), "acx:"+remoteDir+"/")
	_, err = ssh(`state="$HOME/.config/Agent Commander"; mkdir -p -m 700 "$state" &&
		install -m 600 ` + remoteDir + `/acp-profiles.json "$state/acp-profiles.json"`)
	must(err)
}

func rehearsePlugin(socket string, mac plugins.Record) {
	step("deploy the signed plugin over SSH and call it through the forwarded service")
	pid, err := ssh("systemctl --user show -p MainPID --value agent-commander.service")
	must(err)
	expect(strings.TrimSpace(pid) != "0" && strings.TrimSpace(pid) != "", "the headless service has no main PID")
	out, err := host(nil, "plugin-deploy", "acx", "--plugin", helloID)
	must(err)
	var deployed hostdeploy.PluginResult
	must(json.Unmarshal([]byte(out), &deployed))
	expect(deployed.OK && deployed.ID == mac.ID && deployed.Version == mac.Version && deployed.Digest == mac.Digest &&
		slices.Contains(deployed.Tools, echoTool), "unexpected plugin deploy result: %s", out)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	owner := localapi.New(socket, "")
	// The service polls installed.json. Wait for the running generation before
	// making the grant or opening a run, which pins that generation.
	for {
		raw, err := owner.Do(ctx, http.MethodGet, "/v1/plugins", nil)
		must(err)
		var state struct {
			LoadError string `json:"load_error"`
			Plugins   []struct {
				ID, Version, Digest, Problem string
				Loaded                       bool
				Source                       *plugins.ReleaseSource
				Tools                        []struct{ Grants []json.RawMessage }
			}
		}
		must(json.Unmarshal(raw, &state))
		expect(state.LoadError == "", "the hosted service could not bind plugins: %s", state.LoadError)
		if len(state.Plugins) == 1 && state.Plugins[0].Loaded {
			p := state.Plugins[0]
			expect(p.ID == mac.ID && p.Version == mac.Version && p.Digest == mac.Digest && p.Problem == "" &&
				p.Source != nil && p.Source.PublisherKey.Fingerprint == mac.Consent.KeyFingerprint,
				"the hosted service did not load the same signed release: %s", raw)
			for _, tool := range p.Tools {
				expect(len(tool.Grants) == 0, "the deploy granted a tool")
			}
			break
		}
		pollPlugin(ctx, "the hosted service did not load the deployed plugin")
	}
	_, err = owner.Do(ctx, http.MethodPost, "/v1/plugins/grants", map[string]any{
		"tool": echoTool, "version": 1, "project": project, "settings": map[string]string{"greeting": "Hello from Debian"},
	})
	must(err)
	raw, err := owner.Do(ctx, http.MethodPost, "/v1/runs", map[string]string{
		"path": project, "client": profileID, "task": "Hold the run open for the headless plugin rehearsal.",
	})
	must(err)
	var run struct {
		ID          string
		Coordinator string `json:"coordinator_id"`
	}
	must(json.Unmarshal(raw, &run))
	runID, err := localapi.Segment(run.ID)
	must(err)
	// Also ask the host to stop the run after an assertion failure. Give this
	// its own deadline in case the rehearsal's context has expired.
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := owner.Do(stopCtx, http.MethodPost, "/v1/runs/"+runID+"/stop", nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "stop fixture run:", err)
		}
	}()
	workerID, err := localapi.Segment(run.Coordinator)
	must(err)
	var token string
	for token == "" {
		out, err := ssh("if test -s " + credential + "; then cat " + credential + " && rm " + credential + "; fi")
		must(err)
		token = strings.TrimSpace(out)
		if token == "" {
			pollPlugin(ctx, "the hosted ACP fixture did not start")
		}
	}

	scoped := localapi.New(socket, token)
	path := "/v1/runs/" + runID + "/workers/" + workerID + "/tools"
	raw, err = scoped.Do(ctx, http.MethodGet, path, nil)
	must(err)
	var tools struct{ Tools []toolregistry.Descriptor }
	must(json.Unmarshal(raw, &tools))
	expect(len(tools.Tools) == 1 && tools.Tools[0].ID == echoTool &&
		tools.Tools[0].Version == 1 && tools.Tools[0].Action == toolregistry.Read,
		"expected only the granted read tool in the scoped catalog: %s", raw)
	raw, err = scoped.CallScopedTool(ctx, path+"/calls", toolregistry.Invocation{
		ID: echoTool, Version: 1, Arguments: json.RawMessage(`{"text":"from the Mac over SSH"}`),
	})
	must(err)
	var result struct {
		Greeting, Text string
		Scope          map[string]string
	}
	must(json.Unmarshal(raw, &result))
	expect(result.Text == "from the Mac over SSH" && result.Greeting == "Hello from Debian" &&
		result.Scope["project_path"] == project && result.Scope["run_id"] == run.ID && result.Scope["worker_id"] == run.Coordinator,
		"unexpected hosted echo result: %s", raw)
	after, err := ssh("systemctl --user show -p MainPID --value agent-commander.service")
	must(err)
	expect(after == pid, "the headless service restarted during plugin deploy or invocation")
	fmt.Printf("%s returned %q with greeting %q and the expected project, run and coordinator scope\n",
		echoTool, result.Text, result.Greeting)
}

func pollPlugin(ctx context.Context, waiting string) {
	select {
	case <-ctx.Done():
		panic(waiting)
	case <-time.After(250 * time.Millisecond):
	}
}
