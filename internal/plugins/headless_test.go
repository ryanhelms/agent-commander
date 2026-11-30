package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	pluginapi "agentcommander/plugin-api"
)

// exportFixture installs the echo fixture on a "Mac" state directory and
// exports it for a host.
func exportFixture(t *testing.T) (HostStatement, []byte) {
	t.Helper()
	mac := t.TempDir()
	install(t, mac, "example.hello")
	var archive bytes.Buffer
	statement, err := ExportForHost(mac, "example.hello", &archive)
	if err != nil {
		t.Fatal(err)
	}
	return statement, archive.Bytes()
}

func TestHostInstallsTheConsentedPackageAndItsToolRuns(t *testing.T) {
	statement, archive := exportFixture(t)
	if statement.Schema != HostStatementSchema || statement.Version != "1.0.0" || !strings.HasPrefix(statement.Digest, "sha256:") ||
		len(statement.Consent.Capabilities) == 0 {
		t.Fatalf("statement = %+v", statement)
	}
	host, project := t.TempDir(), t.TempDir()
	record, err := InstallForHost(context.Background(), host, bytes.NewReader(archive), statement, InstallOptions{environ: fixtureEnv})
	if err != nil {
		t.Fatal(err)
	}
	if record.Digest != statement.Digest || record.Consent == nil || record.Consent.At != statement.Consent.At || len(record.Tools) != 3 {
		t.Fatalf("host record = %+v", record)
	}
	// Installing grants nothing; the owner grants the tool on the host.
	_, registry := loadRegistry(t, host)
	if _, ok := registry.Project(project).Lookup("example.hello.echo", 1); ok {
		t.Fatal("the deploy granted the tool")
	}
	if err := Grant(host, "example.hello.echo", 1, project, nil); err != nil {
		t.Fatal(err)
	}
	_, registry = loadRegistry(t, host)
	out, err := runTool(t, registry.Project(project), "example.hello.echo", 10*time.Second, `{"text":"from the Mac"}`)
	if err != nil || out["text"] != "from the Mac" {
		t.Fatalf("echo on the host = %v, %v", out, err)
	}
}

func TestHostRefusesAnythingTheOwnerDidNotConsentTo(t *testing.T) {
	statement, archive := exportFixture(t)
	for name, tc := range map[string]struct {
		edit    func(*HostStatement)
		archive []byte
		want    string
	}{
		"another digest":  {edit: func(s *HostStatement) { s.Digest = "sha256:" + strings.Repeat("0", 64) }, want: "not the"},
		"another version": {edit: func(s *HostStatement) { s.Version = "1.0.1" }, want: "consent was given for"},
		"another plugin":  {edit: func(s *HostStatement) { s.ID = "example.other" }, want: "consent was given for"},
		"a missing item": {edit: func(s *HostStatement) {
			s.Consent.Capabilities = s.Consent.Capabilities[1:]
		}, want: "other consent items"},
		"an extra item": {edit: func(s *HostStatement) {
			s.Consent.Capabilities = append(s.Consent.Capabilities, ConsentItem{Kind: ConsentNetwork, Value: "example.test"})
		}, want: "other consent items"},
		"no consent": {edit: func(s *HostStatement) { s.Consent.Capabilities = nil }, want: "no consent"},
		"a key and no release": {edit: func(s *HostStatement) {
			s.Consent.KeyFingerprint = "sha256:" + strings.Repeat("1", 64)
		}, want: "no release"},
		"a newer statement": {edit: func(s *HostStatement) { s.Schema = 2 }, want: "schema"},
		"a cut archive":     {archive: append([]byte{}, archive[:len(archive)/2]...), want: "unpack"},
	} {
		t.Run(name, func(t *testing.T) {
			st := statement
			st.Consent.Capabilities = append([]ConsentItem{}, statement.Consent.Capabilities...)
			if tc.edit != nil {
				tc.edit(&st)
			}
			body := archive
			if tc.archive != nil {
				body = tc.archive
			}
			host := t.TempDir()
			_, err := InstallForHost(context.Background(), host, bytes.NewReader(body), st, InstallOptions{environ: fixtureEnv})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if installed, _ := List(host); len(installed) != 0 {
				t.Fatalf("installed %+v", installed)
			}
		})
	}
}

func TestMacExportsOnlyAConsentedEnabledBackendPlugin(t *testing.T) {
	mac := t.TempDir()
	record := install(t, mac, "example.hello")
	var sink bytes.Buffer
	if _, err := ExportForHost(mac, "example.absent", &sink); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("absent: %v", err)
	}
	for name, edit := range map[string]func(*Record){
		"turned off": func(r *Record) { r.Disabled = true },
		"no consent": func(r *Record) { r.Consent = nil },
		"an added item": func(r *Record) {
			r.Consent.Capabilities = r.Consent.Capabilities[1:]
		},
		"another digest": func(r *Record) { r.Digest = "sha256:" + strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			changed := record
			consent := *record.Consent
			consent.Capabilities = append([]ConsentItem{}, record.Consent.Capabilities...)
			changed.Consent = &consent
			edit(&changed)
			if err := saveInstalled(mac, []Record{changed}); err != nil {
				t.Fatal(err)
			}
			if _, err := ExportForHost(mac, record.ID, &sink); err == nil {
				t.Fatal("exported")
			}
		})
	}
}

func TestHeadlessHostsRunNoUI(t *testing.T) {
	parse := func(t *testing.T, contributes, extra string) pluginapi.ManifestV2 {
		t.Helper()
		raw := `{"schema":2,"id":"example.ui","version":"1.0.0","api":"1","name":"UI"` + extra
		if contributes != "" {
			raw += `,"contributes":` + contributes
		}
		var m pluginapi.ManifestV2
		if err := json.Unmarshal([]byte(raw+"}"), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if err := HeadlessRefusal(parse(t, `{"tools":[],"events":[]}`, "")); err != nil {
		t.Fatalf("a backend plugin was refused: %v", err)
	}
	for name, m := range map[string]pluginapi.ManifestV2{
		"a page":          parse(t, `{"pages":[{"id":"main","title":"Main","file":"page.json"}]}`, ""),
		"a theme":         parse(t, `{"themes":[{"id":"example.ui.dark","name":"Dark","file":"t.json"}]}`, ""),
		"a plugin point":  parse(t, `{"example.other.cards":[{}]}`, ""),
		"a harness":       parse(t, `{"harnesses.entries":[{}]}`, ""),
		"a UI capability": parse(t, "", `,"capabilities":{"ui":["page"]}`),
		"its own point":   parse(t, "", `,"extension_points":[{"id":"example.ui.cards","schema":{}}]`),
	} {
		if err := HeadlessRefusal(m); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
