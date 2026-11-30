package plugins

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"agentcommander/internal/plugins/releasefixture"
	pluginapi "agentcommander/plugin-api"
)

// installFixture installs v1.0.0 of the demo through stage and consent.
func (e *releaseEnv) installFixture(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	e.publish("v1.0.0", demoManifest("1.0.0", "api.example.com"), nil)
	view, err := StageRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: view.Source.PublisherKey.Fingerprint, Digest: view.Digest}, e.opts.InstallOptions); err != nil {
		t.Fatal(err)
	}
}

func modes(calls [][]string) []string {
	var out []string
	for _, c := range calls {
		mode := c[1]
		if mode == "download" {
			mode += " " + c[slices.Index(c, "--pattern")+1]
		}
		out = append(out, mode)
	}
	return out
}

// TestUpdateCheckReadsOnlyTheSignedStatement checks a newer release signed
// by the pinned key: the check reads the release view and its three small
// signed assets, downloads no archive, stages and installs nothing, and the
// result stops applying once the plugin is updated.
func TestUpdateCheckReadsOnlyTheSignedStatement(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.installFixture(t)
	before := len(releasefixture.Calls(e.root))

	// The newest release is the installed one: one view call, no download.
	checks, err := CheckUpdates(ctx, e.state, "", e.opts.GitHub)
	if err != nil || len(checks) != 1 || checks[0].Status != UpdateCurrent {
		t.Fatalf("checks = %+v, %v", checks, err)
	}
	if got := modes(releasefixture.Calls(e.root)[before:]); !slices.Equal(got, []string{"view"}) {
		t.Fatalf("an up-to-date check ran %v", got)
	}

	e.publish("v1.1.0", demoManifest("1.1.0", "api.example.com", "uploads.example.com"), nil)
	before = len(releasefixture.Calls(e.root))
	checks, err = CheckUpdates(ctx, e.state, "acme.demo", e.opts.GitHub)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].Status != UpdateAvailable || checks[0].LatestVersion != "1.1.0" ||
		checks[0].LatestTag != "v1.1.0" || checks[0].KeyFingerprint != e.key.Fingerprint || checks[0].InstalledVersion != "1.0.0" {
		t.Fatalf("checks = %+v", checks)
	}
	want := []string{"view", "download " + StatementAsset, "download " + SignatureAsset, "download " + PublicKeyAsset}
	if got := modes(releasefixture.Calls(e.root)[before:]); !slices.Equal(got, want) {
		t.Fatalf("the check ran %v, want %v", got, want)
	}
	if records := e.installed(t); len(records) != 1 || records[0].Version != "1.0.0" {
		t.Fatalf("a check must not install: %+v", records)
	}
	if staged, err := Staged(e.state); err != nil || len(staged) != 0 {
		t.Fatalf("a check must not stage: %+v, %v", staged, err)
	}
	if saved, err := Updates(e.state); err != nil || len(saved) != 1 || saved[0].Status != UpdateAvailable {
		t.Fatalf("saved = %+v, %v", saved, err)
	}

	// Taking the update makes the saved check stale.
	if _, _, err := InstallRelease(ctx, e.state, e.ref("v1.1.0"), e.opts); err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: e.key.Fingerprint}, e.opts.InstallOptions); err != nil {
		t.Fatal(err)
	}
	if saved, err := Updates(e.state); err != nil || len(saved) != 0 {
		t.Fatalf("a check of 1.0.0 must not apply to 1.1.0: %+v, %v", saved, err)
	}
}

// TestUpdateCheckRefusesOtherKeysAndOlderReleases covers a newest release
// signed by another key, an older one, one signed for another plugin, and a
// gh failure.
func TestUpdateCheckRefusesOtherKeysAndOlderReleases(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.installFixture(t)

	other := releasefixture.NewKey()
	e.publish("v2.0.0", demoManifest("2.0.0"), func(r *releasefixture.Release) { r.Key = other })
	checks, err := CheckUpdates(ctx, e.state, "", e.opts.GitHub)
	if err != nil || len(checks) != 1 || checks[0].Status != UpdateKeyChanged || checks[0].KeyFingerprint != other.Fingerprint {
		t.Fatalf("checks = %+v, %v", checks, err)
	}

	e.publish("v0.9.0", demoManifest("0.9.0"), nil)
	if checks, _ = CheckUpdates(ctx, e.state, "", e.opts.GitHub); checks[0].Status != UpdateCurrent {
		t.Fatalf("an older release is not an update: %+v", checks)
	}

	e.publish("v3.0.0", demoManifest("3.0.0"), func(r *releasefixture.Release) {
		r.Mutate = func(s *releasefixture.Statement) { s.ID = "acme.other" }
	})
	if checks, _ = CheckUpdates(ctx, e.state, "", e.opts.GitHub); checks[0].Status != UpdateFailed || checks[0].Error == "" {
		t.Fatalf("a release for another plugin must fail the check: %+v", checks)
	}

	if err := os.WriteFile(filepath.Join(e.root, "acme", "commander-demo", "latest"), []byte("v9.9.9"), 0o600); err != nil {
		t.Fatal(err)
	}
	if checks, _ = CheckUpdates(ctx, e.state, "", e.opts.GitHub); checks[0].Status != UpdateFailed {
		t.Fatalf("a gh failure must fail the check: %+v", checks)
	}
	if _, err := CheckUpdates(ctx, e.state, "acme.missing", e.opts.GitHub); err == nil {
		t.Fatal("checking a plugin that is not installed must fail")
	}
}

// TestUpdateCheckSkipsLocalFolders never runs gh for a plugin installed
// from a folder.
func TestUpdateCheckSkipsLocalFolders(t *testing.T) {
	e := newReleaseEnv(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(demoManifest("1.0.0")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), e.state, dir, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	checks, err := CheckUpdates(context.Background(), e.state, "", e.opts.GitHub)
	if err != nil || len(checks) != 0 || len(releasefixture.Calls(e.root)) != 0 {
		t.Fatalf("checks = %+v, %v, gh calls %v", checks, err, releasefixture.Calls(e.root))
	}
	if _, err := CheckUpdates(context.Background(), e.state, "acme.demo", e.opts.GitHub); err == nil {
		t.Fatal("checking a folder install by ID must say it has no releases")
	}
}

func TestParseIndex(t *testing.T) {
	valid := `{"schema":1,"plugins":[{"id":"acme.jira","repository":"acme/commander-jira","name":"Jira",
		"publisher_key_fingerprint":"sha256:` + string(make64('a')) + `"}]}`
	index, err := ParseIndex([]byte(valid))
	if err != nil || len(index.Plugins) != 1 || index.Plugins[0].Repository != "acme/commander-jira" {
		t.Fatalf("index = %+v, %v", index, err)
	}
	for name, raw := range map[string]string{
		"duplicate id":         `{"schema":1,"plugins":[{"id":"acme.a","repository":"acme/a","name":"A"},{"id":"acme.a","repository":"acme/b","name":"B"}]}`,
		"duplicate repository": `{"schema":1,"plugins":[{"id":"acme.a","repository":"acme/a","name":"A"},{"id":"acme.b","repository":"ACME/a","name":"B"}]}`,
		"trust field":          `{"schema":1,"plugins":[{"id":"acme.a","repository":"acme/a","name":"A","trusted":true}]}`,
		"git suffix":           `{"schema":1,"plugins":[{"id":"acme.a","repository":"acme/a.git","name":"A"}]}`,
		"not json":             `{"schema":1,`,
		"too large":            `{"schema":1,"plugins":[]}` + string(make([]byte, MaxIndexBytes)),
	} {
		if _, err := ParseIndex([]byte(raw)); err == nil {
			t.Errorf("%s: the index must be refused", name)
		}
	}
}

func make64(c byte) []byte {
	b := make([]byte, 64)
	for i := range b {
		b[i] = c
	}
	return b
}

// TestIndexEntryCanOnlyRefuse compares a staged release with index entries:
// a matching entry passes, and another ID, repository or key fingerprint is
// refused. Passing changes nothing about consent.
func TestIndexEntryCanOnlyRefuse(t *testing.T) {
	e := newReleaseEnv(t)
	e.publish("v1.0.0", demoManifest("1.0.0"), nil)
	view, err := StageRelease(context.Background(), e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	entry := pluginapi.PluginIndexPlugins{ID: "acme.demo", Repository: fixtureRepo, Name: "Demo", PublisherKeyFingerprint: e.key.Fingerprint}
	if err := CheckIndexEntry(entry, view); err != nil {
		t.Fatal(err)
	}
	if !view.ConsentRequired {
		t.Fatal("a matching index entry must not remove the need for consent")
	}
	for _, change := range []func(*pluginapi.PluginIndexPlugins){
		func(p *pluginapi.PluginIndexPlugins) { p.ID = "acme.other" },
		func(p *pluginapi.PluginIndexPlugins) { p.Repository = "acme/other" },
		func(p *pluginapi.PluginIndexPlugins) { p.PublisherKeyFingerprint = releasefixture.NewKey().Fingerprint },
	} {
		changed := entry
		change(&changed)
		if err := CheckIndexEntry(changed, view); err == nil {
			t.Errorf("entry %+v must refuse the release", changed)
		}
	}
}
