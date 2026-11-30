package plugins

import (
	pluginapi "agentcommander/plugin-api"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/plugins/releasefixture"
)

const fixtureRepo = "acme/commander-demo"

// demoManifest is a schema 2 manifest with no runtime: it runs nothing.
func demoManifest(version string, network ...string) string {
	m := map[string]any{"schema": 2, "id": "acme.demo", "version": version, "api": "1", "name": "Demo"}
	if len(network) > 0 {
		m["capabilities"] = map[string]any{"network": network}
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

type releaseEnv struct {
	state, root string
	opts        ReleaseOptions
	key         releasefixture.Key
}

func newReleaseEnv(t *testing.T) *releaseEnv {
	t.Helper()
	root := t.TempDir()
	return &releaseEnv{
		state: t.TempDir(), root: root, key: releasefixture.NewKey(),
		opts: ReleaseOptions{GitHub: GitHub{Program: releasefixture.FakeGH(t.TempDir(), root)}, Platform: "darwin-arm64"},
	}
}

func (e *releaseEnv) publish(tag string, manifest string, change func(*releasefixture.Release)) {
	var head struct{ ID, Version string }
	_ = json.Unmarshal([]byte(manifest), &head)
	r := releasefixture.Release{
		Repository: fixtureRepo, Tag: tag, ID: head.ID, Version: head.Version, Key: e.key,
		Archives: map[string]releasefixture.Archive{
			PlatformAny: {Name: "demo-" + head.Version + ".tar.gz", Bytes: releasefixture.TarGz([]releasefixture.File{{Name: ManifestName, Body: manifest}})},
		},
	}
	if change != nil {
		change(&r)
	}
	releasefixture.Publish(e.root, r)
}

func (e *releaseEnv) ref(tag string) ReleaseRef {
	ref, err := ParseReleaseRef(fixtureRepo + map[bool]string{true: "", false: "@" + tag}[tag == ""])
	if err != nil {
		panic(err)
	}
	return ref
}

func (e *releaseEnv) installed(t *testing.T) []Record {
	t.Helper()
	records, err := List(e.state)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// TestReleaseInstallUpdateAndRollback installs a fixture release, which waits
// for consent to its new key, updates it from a release signed by the pinned
// key with no new capability, and rolls back.
func TestReleaseInstallUpdateAndRollback(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.publish("v1.0.0", demoManifest("1.0.0", "api.example.com"), nil)

	view, record, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if record != nil || !view.ConsentRequired || view.KeyStatus != KeyNew || view.Source.PublisherKey.Fingerprint != e.key.Fingerprint {
		t.Fatalf("first install must wait for consent to the new key: %+v", view)
	}
	want := []ConsentItem{{Kind: ConsentNetwork, Value: "api.example.com"}}
	if !slices.Equal(view.Capabilities, want) || !slices.Equal(view.NewCapabilities, want) {
		t.Fatalf("capabilities = %v, new = %v", view.Capabilities, view.NewCapabilities)
	}
	if len(e.installed(t)) != 0 {
		t.Fatal("a staged release must not be installed")
	}
	if _, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: releasefixture.NewKey().Fingerprint}, InstallOptions{}); err == nil {
		t.Fatal("consent naming another key must be refused")
	}
	if _, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: e.key.Fingerprint, Digest: "sha256:00"}, InstallOptions{}); err == nil {
		t.Fatal("consent naming another package must be refused")
	}
	first, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: strings.ToUpper(strings.TrimPrefix(e.key.Fingerprint, "sha256:"))}, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Version != "1.0.0" || first.Source == nil || first.Source.Repository != fixtureRepo || first.Source.Tag != "v1.0.0" ||
		first.Consent == nil || first.Consent.KeyFingerprint != e.key.Fingerprint || !slices.Equal(first.Consent.Capabilities, want) {
		t.Fatalf("installed record = %+v", first)
	}
	if staged, _ := Staged(e.state); len(staged) != 0 {
		t.Fatalf("consent must clear the staged release: %+v", staged)
	}

	e.publish("v1.1.0", demoManifest("1.1.0", "api.example.com"), nil)
	view, record, err = InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if record == nil || record.Version != "1.1.0" || view.KeyStatus != KeyPinned || view.ConsentRequired {
		t.Fatalf("an update with the pinned key and no new capability installs at once: %+v %+v", view, record)
	}
	if record.Previous == nil || record.Previous.Version != "1.0.0" || record.Previous.Previous != nil {
		t.Fatalf("the update must keep 1.0.0 for rollback: %+v", record.Previous)
	}

	back, err := Rollback(e.state, "acme.demo")
	if err != nil {
		t.Fatal(err)
	}
	if back.Version != "1.0.0" || back.Previous == nil || back.Previous.Version != "1.1.0" {
		t.Fatalf("rollback = %+v", back)
	}
	if got := e.installed(t); len(got) != 1 || got[0].Version != "1.0.0" || got[0].Verify(e.state) != nil {
		t.Fatalf("installed after rollback = %+v", got)
	}
	if again, err := Rollback(e.state, "acme.demo"); err != nil || again.Version != "1.1.0" {
		t.Fatalf("a second rollback returns to 1.1.0: %+v %v", again, err)
	}

	// gh ran with exact argument arrays, the resolved tag for every download.
	calls := releasefixture.Calls(e.root)
	wantFirst := [][]string{
		{"release", "view", "--repo", fixtureRepo, "--json", "tagName,assets"},
		{"release", "download", "--repo", fixtureRepo, "--pattern", StatementAsset, "--output", "-", "--", "v1.0.0"},
		{"release", "download", "--repo", fixtureRepo, "--pattern", SignatureAsset, "--output", "-", "--", "v1.0.0"},
		{"release", "download", "--repo", fixtureRepo, "--pattern", PublicKeyAsset, "--output", "-", "--", "v1.0.0"},
		{"release", "download", "--repo", fixtureRepo, "--pattern", "demo-1.0.0.tar.gz", "--output", "-", "--", "v1.0.0"},
	}
	if len(calls) < len(wantFirst) {
		t.Fatalf("gh calls = %q", calls)
	}
	for i, want := range wantFirst {
		if !slices.Equal(calls[i], want) {
			t.Errorf("gh call %d = %q, want %q", i, calls[i], want)
		}
	}
}

// TestChangedOrMissingKeyStopsTheUpdate checks that an update signed by
// another key, or without a signature or key, stages nothing and leaves the
// installed version alone.
func TestChangedOrMissingKeyStopsTheUpdate(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.publish("v1.0.0", demoManifest("1.0.0"), nil)
	if _, err := StageRelease(ctx, e.state, e.ref("v1.0.0"), e.opts); err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: e.key.Fingerprint}, InstallOptions{}); err != nil {
		t.Fatal(err)
	}

	other := releasefixture.NewKey()
	e.publish("v2.0.0", demoManifest("2.0.0"), func(r *releasefixture.Release) { r.Key = other })
	_, _, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err == nil || !strings.Contains(err.Error(), "publisher key of acme.demo changed") || !strings.Contains(err.Error(), other.Fingerprint) {
		t.Fatalf("a changed key must stop the update: %v", err)
	}
	for name, drop := range map[string]string{"missing signature": SignatureAsset, "missing key": PublicKeyAsset} {
		e.publish("v2.0.1", demoManifest("2.0.1"), func(r *releasefixture.Release) {
			r.Tamper = func(assets map[string][]byte) { delete(assets, drop) }
		})
		os.RemoveAll(filepath.Join(e.root, fixtureRepo, "v2.0.1", drop))
		if _, _, err := InstallRelease(ctx, e.state, e.ref("v2.0.1"), e.opts); err == nil || !strings.Contains(err.Error(), "signed by their publisher") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if staged, _ := Staged(e.state); len(staged) != 0 {
		t.Fatalf("nothing may be staged: %+v", staged)
	}
	if got := e.installed(t); len(got) != 1 || got[0].Version != "1.0.0" {
		t.Fatalf("installed = %+v", got)
	}
}

// TestUpdateWithNewCapabilityStaysStaged checks 4.5: an update that adds a
// capability waits for consent, and the old version stays installed.
func TestUpdateWithNewCapabilityStaysStaged(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.publish("v1.0.0", demoManifest("1.0.0", "api.example.com"), nil)
	view, _, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: view.Source.PublisherKey.Fingerprint, Digest: view.Digest}, InstallOptions{}); err != nil {
		t.Fatal(err)
	}

	e.publish("v2.0.0", demoManifest("2.0.0", "api.example.com", "uploads.example.com"), nil)
	view, record, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	added := []ConsentItem{{Kind: ConsentNetwork, Value: "uploads.example.com"}}
	if record != nil || !view.ConsentRequired || view.KeyStatus != KeyPinned || !slices.Equal(view.NewCapabilities, added) || view.InstalledVersion != "1.0.0" {
		t.Fatalf("an update with a new capability must stay staged: %+v", view)
	}
	if got := e.installed(t); len(got) != 1 || got[0].Version != "1.0.0" {
		t.Fatalf("installed = %+v", got)
	}
	if listed, err := Staged(e.state); err != nil || len(listed) != 1 || listed[0].Version != "2.0.0" {
		t.Fatalf("staged = %+v %v", listed, err)
	}

	// Re-staging replaces what consent would apply to.
	e.publish("v2.0.1", demoManifest("2.0.1", "api.example.com", "uploads.example.com"), nil)
	restaged, err := StageRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: e.key.Fingerprint, Digest: view.Digest}, InstallOptions{}); err == nil {
		t.Fatal("consent to a package that was replaced must be refused")
	}
	record2, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: e.key.Fingerprint, Digest: restaged.Digest}, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if record2.Version != "2.0.1" || !slices.Contains(record2.Consented(), added[0]) {
		t.Fatalf("consent must record the new capability: %+v", record2.Consent)
	}

	// Discard drops a staged update and changes nothing installed.
	e.publish("v3.0.0", demoManifest("3.0.0", "api.example.com", "uploads.example.com", "more.example.com"), nil)
	if _, _, err := InstallRelease(ctx, e.state, e.ref(""), e.opts); err != nil {
		t.Fatal(err)
	}
	if err := DiscardStaged(e.state, "acme.demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, "acme.demo", ConsentRequest{KeyFingerprint: e.key.Fingerprint}, InstallOptions{}); !errors.Is(err, ErrNotStaged) {
		t.Fatalf("consent after discard = %v", err)
	}
}

// TestReleaseVerificationRefusals checks that a bad signature, a checksum
// mismatch, a release signed for another repository or tag, and an archive
// holding another plugin are refused, and that nothing is staged.
func TestReleaseVerificationRefusals(t *testing.T) {
	cases := map[string]struct {
		change func(*releasefixture.Release)
		want   string
	}{
		"bad signature": {func(r *releasefixture.Release) {
			r.Tamper = func(a map[string][]byte) {
				a[StatementAsset] = bytes.Replace(a[StatementAsset], []byte(`"1.0.0"`), []byte(`"1.0.1"`), 1)
			}
		}, "does not verify"},
		"checksum mismatch": {func(r *releasefixture.Release) {
			r.Tamper = func(a map[string][]byte) {
				body := a["demo-1.0.0.tar.gz"]
				body[len(body)-1] ^= 0xff
			}
		}, "SHA-256"},
		"another repository": {func(r *releasefixture.Release) {
			r.Mutate = func(s *releasefixture.Statement) { s.Repository = "evil/commander-demo" }
		}, "is signed for evil/commander-demo"},
		"another tag": {func(r *releasefixture.Release) {
			r.Mutate = func(s *releasefixture.Statement) { s.Tag = "v0.9.0" }
		}, "is signed for"},
		"another plugin": {func(r *releasefixture.Release) {
			r.Mutate = func(s *releasefixture.Statement) { s.ID = "acme.other" }
		}, "the archive holds acme.demo"},
		"no archive for this platform": {func(r *releasefixture.Release) {
			r.Archives = map[string]releasefixture.Archive{"linux-amd64": r.Archives[PlatformAny]}
		}, "no archive for darwin-arm64"},
		"unknown statement field": {func(r *releasefixture.Release) {
			r.Tamper = func(a map[string][]byte) {}
			r.Mutate = func(s *releasefixture.Statement) { s.Schema = 2 }
		}, "schema must be 1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newReleaseEnv(t)
			e.publish("v1.0.0", demoManifest("1.0.0"), c.change)
			_, err := StageRelease(context.Background(), e.state, e.ref("v1.0.0"), e.opts)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
			entries, _ := os.ReadDir(releasesRoot(e.state))
			if len(entries) != 0 {
				t.Fatalf("nothing may be staged: %v", entries)
			}
		})
	}
}

// TestReleaseDoesNotRunBeforeConsent stages a plugin with a runtime that
// writes a marker when it starts: the marker appears only after consent.
func TestReleaseDoesNotRunBeforeConsent(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	manifest, _ := json.Marshal(map[string]any{
		"schema": 2, "id": "acme.demo", "version": "1.0.0", "api": "1", "name": "Demo",
		"runtime":     map[string]any{"command": []string{"bin/server"}, "env_allow": []string{fixtureMode, "FIXTURE_MARKER", "FIXTURE_BINARY"}},
		"contributes": map[string]any{"tools": []map[string]any{{"id": "acme.demo.echo", "version": 1, "action": "read", "mcp_tool": "echo"}}},
	})
	script := "#!/bin/sh\n: > \"$FIXTURE_MARKER\"\nexec \"$FIXTURE_BINARY\"\n"
	e.publish("v1.0.0", string(manifest), func(r *releasefixture.Release) {
		r.Archives = map[string]releasefixture.Archive{"darwin-arm64": {Name: "demo-darwin-arm64.zip", Bytes: releasefixture.Zip([]releasefixture.File{
			{Name: ManifestName, Body: string(manifest)}, {Name: "bin/", Dir: true}, {Name: "bin/server", Body: script, Mode: 0o755},
		})}}
	})
	view, record, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil || record != nil {
		t.Fatal(err, record)
	}
	wantItems := []ConsentItem{{ConsentEnv, "FIXTURE_BINARY"}, {ConsentEnv, "FIXTURE_MARKER"}, {ConsentEnv, fixtureMode}, {Kind: ConsentProcess}}
	if !slices.Equal(view.Capabilities, wantItems) {
		t.Fatalf("capabilities = %v", view.Capabilities)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the plugin ran before consent")
	}
	opts := InstallOptions{environ: func() []string {
		return []string{fixtureMode + "=serve", "FIXTURE_MARKER=" + marker, "FIXTURE_BINARY=" + self, "PATH=" + os.Getenv("PATH")}
	}}
	installed, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: e.key.Fingerprint, Digest: view.Digest}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the install probe must run the plugin after consent")
	}
	if len(installed.Tools) != 1 || installed.Tools[0].ID != "acme.demo.echo" {
		t.Fatalf("tools = %+v", installed.Tools)
	}
	if _, err := Install(ctx, e.state, fixturePackage(t, "acme.demo", nil), InstallOptions{}); err == nil || !strings.Contains(err.Error(), "pinned publisher key") {
		t.Fatalf("a local folder must not replace a release-installed plugin: %v", err)
	}
}

func TestArchiveRefusals(t *testing.T) {
	manifest := releasefixture.File{Name: ManifestName, Body: demoManifest("1.0.0")}
	zeros := strings.Repeat("\x00", 4<<20)
	cases := map[string]struct {
		name   string
		body   []byte
		limits unpackLimits
		want   string
	}{
		"parent path":       {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "../escape", Body: "x"}}), defaultUnpackLimits, "leaves the package"},
		"nested parent":     {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{{Name: "bin/../../escape", Body: "x"}}), defaultUnpackLimits, "leaves the package"},
		"absolute path":     {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{{Name: "/etc/escape", Body: "x"}}), defaultUnpackLimits, "unsafe path"},
		"symlink":           {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "link", Body: "/etc", Link: true}}), defaultUnpackLimits, "is a link"},
		"inner symlink":     {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "link", Body: ManifestName, Link: true}}), defaultUnpackLimits, "is a link"},
		"hard link":         {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "hard", Body: ManifestName, Hard: true}}), defaultUnpackLimits, "is a link"},
		"zip parent path":   {"a.zip", releasefixture.Zip([]releasefixture.File{manifest, {Name: "../escape", Body: "x"}}), defaultUnpackLimits, ""},
		"zip symlink":       {"a.zip", releasefixture.Zip([]releasefixture.File{manifest, {Name: "link", Body: "/etc", Link: true}}), defaultUnpackLimits, "is a link"},
		"duplicate file":    {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, manifest}), defaultUnpackLimits, "file exists"},
		"too many entries":  {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "a", Body: "a"}, {Name: "b", Body: "b"}}), unpackLimits{Bytes: 1 << 20, Entries: 2, Ratio: 200}, "more than 2 entries"},
		"oversize":          {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "big", Body: strings.Repeat("x", 4096)}}), unpackLimits{Bytes: 1024, Entries: 10, Ratio: 200}, "size limit"},
		"tar bomb ratio":    {"a.tar.gz", releasefixture.TarGz([]releasefixture.File{manifest, {Name: "zeros", Body: zeros}}), unpackLimits{Bytes: 1 << 30, Entries: 10, Ratio: 2}, "size limit"},
		"zip bomb ratio":    {"a.zip", releasefixture.Zip([]releasefixture.File{manifest, {Name: "zeros", Body: zeros}}), unpackLimits{Bytes: 1 << 30, Entries: 10, Ratio: 2}, "size limit"},
		"unknown extension": {"a.dmg", []byte("x"), defaultUnpackLimits, "must be .tar.gz"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, c.name)
			if err := os.WriteFile(archive, c.body, 0o600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(dir, "pkg")
			if err := os.Mkdir(dest, 0o700); err != nil {
				t.Fatal(err)
			}
			err := unpackRelease(archive, c.name, dest, c.limits)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
			if _, err := os.Lstat(filepath.Join(dir, "escape")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a file was written outside the package")
			}
		})
	}

	// A clean archive unpacks with owner-only modes and the executable bit.
	dir := t.TempDir()
	archive := filepath.Join(dir, "ok.tar.gz")
	os.WriteFile(archive, releasefixture.TarGz([]releasefixture.File{manifest, {Name: "bin/run", Body: "#!/bin/sh\n", Mode: 0o4755}}), 0o600)
	dest := filepath.Join(dir, "pkg")
	os.Mkdir(dest, 0o700)
	if err := unpackRelease(archive, "ok.tar.gz", dest, defaultUnpackLimits); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dest, "bin", "run"))
	if err != nil || info.Mode() != 0o700 {
		t.Fatalf("bin/run mode = %v %v", info.Mode(), err)
	}
}

func TestParseReleaseRef(t *testing.T) {
	for _, good := range []string{"acme/commander-jira", "acme/commander-jira@v1.2.0", "a-b/c.d_e@1.0+build"} {
		if _, err := ParseReleaseRef(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"acme", "acme/", "/repo", "-acme/repo", "acme/-repo", "acme/repo@", "acme/repo@-rf", "acme/repo@v1;rm",
		"acme/repo@v1 x", "acme/../repo", "acme/repo/extra", "acme/repo.git", "acme/repo@release/1", "ac me/repo", "acme/.", "acme/..",
	} {
		if _, err := ParseReleaseRef(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

// TestRollbackRefusesChangedOrMissingPrevious checks that rollback needs a
// kept previous version whose files still match their digest.
func TestRollbackRefusesChangedOrMissingPrevious(t *testing.T) {
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.publish("v1.0.0", demoManifest("1.0.0"), nil)
	view, err := StageRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: e.key.Fingerprint}, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(e.state, "acme.demo"); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("rollback with no previous version = %v", err)
	}
	e.publish("v1.1.0", demoManifest("1.1.0"), nil)
	if _, record, err := InstallRelease(ctx, e.state, e.ref(""), e.opts); err != nil || record == nil {
		t.Fatal(err, record)
	}
	previous := filepath.Join(Root(e.state), "acme.demo", "1.0.0", ManifestName)
	if err := os.WriteFile(previous, []byte(demoManifest("1.0.0", "evil.example.com")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(e.state, "acme.demo"); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("rollback to changed files = %v", err)
	}
	if got := e.installed(t); got[0].Version != "1.1.0" {
		t.Fatalf("a refused rollback must change nothing: %+v", got)
	}
}

// A withdrawn release must not move an installation back without consent.
func TestOlderReleaseNeedsConsent(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		older bool
	}{
		{"1.0.0", "1.1.0", true}, {"1.9.0", "1.10.0", true}, {"1.10.0", "1.9.0", false},
		{"1.0.0", "1.0.0", false}, {"1.0.0-rc1", "1.0.0", true}, {"1.0.0", "1.0.0-rc1", false},
		{"1.0.0+a", "1.0.0+b", false}, {"2", "10", true},
	} {
		if got := olderVersion(c.a, c.b); got != c.older {
			t.Errorf("olderVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
	e := newReleaseEnv(t)
	ctx := context.Background()
	e.publish("v1.1.0", demoManifest("1.1.0", "api.example.com"), nil)
	view, _, err := InstallRelease(ctx, e.state, e.ref(""), e.opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsentRelease(ctx, e.state, view.ID, ConsentRequest{KeyFingerprint: e.key.Fingerprint, Digest: view.Digest}, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	e.publish("v1.0.0", demoManifest("1.0.0", "api.example.com"), nil)
	view, record, err := InstallRelease(ctx, e.state, e.ref("v1.0.0"), e.opts)
	if err != nil || record != nil || !view.ConsentRequired || view.InstalledVersion != "1.1.0" {
		t.Fatalf("an older release must wait for consent: %+v %+v %v", view, record, err)
	}
}

// A harness adapter runs with the user's rights, so it needs the same consent
// as a runtime.
func TestHarnessAdapterNeedsProcessConsent(t *testing.T) {
	contributes := &pluginapi.ManifestV2Contributes{Extensions: map[string][]json.RawMessage{HarnessPoint: {json.RawMessage(`{}`)}}}
	want := []ConsentItem{{Kind: ConsentProcess}}
	if got := ManifestConsent(pluginapi.ManifestV2{Contributes: contributes}); !slices.Equal(got, want) {
		t.Errorf("manifest consent = %v", got)
	}
	if got := (Record{Contributes: contributes}).Consented(); !slices.Equal(got, want) {
		t.Errorf("record consent = %v", got)
	}
}
