package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentcommander/internal/plugins/pluginfixture"
)

// conformancePackage writes the Go conformance fixture as a page plugin with
// one tool, served by this test binary.
func conformancePackage(t *testing.T, id string) string {
	return pagePackage(t, id, func(m map[string]any) {
		m["runtime"].(map[string]any)["env_allow"] = []string{fixtureMode, pluginfixture.BreakVariable, "GORACE"}
		m["contributes"].(map[string]any)["tools"] = []any{
			map[string]any{"mcp_tool": "echo", "id": id + ".echo", "version": 1, "action": "read"},
		}
	})
}

func conformanceEnv(mode string) func() []string {
	return func() []string {
		// The fixture copies this test binary, so under -race the runtime's
		// exit delay otherwise exceeds the real 500ms shutdown check. Keep
		// user options, including an explicit later atexit_sleep_ms setting.
		race := "atexit_sleep_ms=0"
		if existing := os.Getenv("GORACE"); existing != "" {
			race += " " + existing
		}
		return append(os.Environ(), fixtureMode+"=conformance", pluginfixture.BreakVariable+"="+mode, "GORACE="+race)
	}
}

func TestConformanceFixtureRaceEnvironment(t *testing.T) {
	manifest, err := ReadManifest(conformancePackage(t, "test.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{"", "atexit_sleep_ms=0"},
		{"halt_on_error=1 exitcode=66", "atexit_sleep_ms=0 halt_on_error=1 exitcode=66"},
		{"atexit_sleep_ms=25", "atexit_sleep_ms=0 atexit_sleep_ms=25"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Setenv("GORACE", tc.input)
			fixture := launch{envAllow: manifest.Runtime.EnvAllow, environ: conformanceEnv("version")}
			if !slices.Contains(fixture.env(), "GORACE="+tc.want) {
				t.Fatalf("fixture did not preserve requested race options: %v", fixture.env())
			}
			ordinary := launch{environ: conformanceEnv("version")}
			if slices.ContainsFunc(ordinary.env(), func(entry string) bool { return strings.HasPrefix(entry, "GORACE=") }) {
				t.Fatal("undeclared GORACE leaked into an ordinary plugin")
			}
		})
	}
}

func statuses(report ConformanceReport) map[string]string {
	out := map[string]string{}
	for _, check := range report.Checks {
		out[check.Name] = check.Status
	}
	return out
}

var allChecks = []string{CheckHandshake, CheckVersion, CheckDeadlines, CheckCancellation, CheckLimits, CheckCapabilities}

func TestConformanceFixturePassesEveryCheck(t *testing.T) {
	t.Parallel()
	dir := conformancePackage(t, "test.conform")
	report := Conform(t.Context(), dir, ConformanceOptions{Press: true, Settle: 200 * time.Millisecond, environ: conformanceEnv("")})
	if !report.Passed || len(report.Checks) != len(allChecks) {
		t.Fatalf("the conforming fixture failed: %+v", report)
	}
	for i, check := range report.Checks {
		if check.Name != allChecks[i] || check.Status != ConformancePass {
			t.Fatalf("check %d: %+v", i, check)
		}
	}
	if report.Plugin != "test.conform" || report.Version != "1.0.0" {
		t.Fatalf("report names %s %s", report.Plugin, report.Version)
	}
}

// Each broken variant fails its own check, and only that check.
func TestConformanceBrokenFixtureFailsEachCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mode, check, problem string
	}{
		{pluginfixture.BreakHandshake, CheckHandshake, `does not serve the MCP tool "echo"`},
		{pluginfixture.BreakVersion, CheckVersion, "contract api 2"},
		{pluginfixture.BreakDeadlines, CheckDeadlines, "render of test.broken_deadlines.broker took longer than 1s"},
		{pluginfixture.BreakCancellation, CheckCancellation, "ping after notifications/cancelled"},
		{pluginfixture.BreakShutdown, CheckCancellation, "did not exit within"},
		{pluginfixture.BreakLimits, CheckLimits, "exceeds the 65536 byte limit"},
		{pluginfixture.BreakCapabilities, CheckCapabilities, "agentcommander/extensions/list"},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			id := "test.broken_" + tc.mode
			opts := ConformanceOptions{Press: true, Settle: 200 * time.Millisecond, Grace: 500 * time.Millisecond, environ: conformanceEnv(tc.mode)}
			if tc.mode == pluginfixture.BreakDeadlines {
				opts.Limits = DefaultLimits
				opts.Limits.Deadline = time.Second
			}
			report := Conform(t.Context(), conformancePackage(t, id), opts)
			if report.Passed {
				t.Fatalf("the broken fixture passed: %+v", report)
			}
			got := report.Check(tc.check)
			if got.Status != ConformanceFail || !strings.Contains(strings.Join(got.Problems, "\n"), tc.problem) {
				t.Fatalf("%s: want a failure naming %q, got %+v", tc.check, tc.problem, got)
			}
			for name, status := range statuses(report) {
				want := ConformancePass
				if name == tc.check {
					want = ConformanceFail
				} else if tc.check == CheckHandshake {
					want = ConformanceSkip
				}
				if status != want {
					t.Errorf("%s is %s, want %s: %+v", name, status, want, report.Check(name))
				}
			}
		})
	}
}

func TestConformanceRefusesABrokenManifest(t *testing.T) {
	t.Parallel()
	dir := conformancePackage(t, "test.manifest")
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(`{"schema": 2, "id": "test.manifest"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	report := Conform(t.Context(), dir, ConformanceOptions{environ: conformanceEnv("")})
	if report.Passed || report.Check(CheckHandshake).Status != ConformanceFail ||
		!strings.HasPrefix(report.Check(CheckHandshake).Problems[0], "manifest: ") {
		t.Fatalf("a broken manifest passed: %+v", report)
	}
	if report.Check(CheckCapabilities).Status != ConformanceSkip {
		t.Fatalf("later checks ran: %+v", report)
	}
}

// The examples in this repository pass, run with node as an author would.
func TestConformanceExamplesPass(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("the examples need node on PATH")
	}
	for _, name := range []string{"pages", "hello", "harbor"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "plugins", name))
			if err != nil {
				t.Fatal(err)
			}
			report := Conform(t.Context(), dir, ConformanceOptions{Press: true})
			if !report.Passed {
				t.Fatalf("%s failed conformance: %+v", name, report)
			}
			if name == "pages" && slices.ContainsFunc(report.Checks, func(c ConformanceCheck) bool { return c.Status != ConformancePass }) {
				t.Fatalf("the page example skipped a check: %+v", report)
			}
		})
	}
}

// The page example also installs and renders through the host.
func TestPageExampleInstallsAndRenders(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("the example needs node on PATH")
	}
	dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "plugins", "pages"))
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if _, err := Install(context.Background(), state, dir, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	host := NewHost(state)
	t.Cleanup(host.Close)
	set, err := host.Read()
	if err != nil || len(set.Records) != 1 || len(set.Problems) != 0 {
		t.Fatalf("read: %v %+v", err, set)
	}
	record := set.Records[0]
	view, err := host.RenderPage(t.Context(), record, "example.pages.feed")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Tree.Nodes) == 0 {
		t.Fatalf("empty tree: %+v", view)
	}
	if _, err := host.PageCommand(t.Context(), record, "example.pages.feed", "example.pages.add", nil); err != nil {
		t.Fatal(err)
	}
	_, sources, err := host.PageState(record, "example.pages.feed")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		if source.Source == "example.pages.entries" {
			if source.Value == nil || len(source.Value.Items) == 0 {
				t.Fatalf("the add action pushed no entries: %+v", source)
			}
			return
		}
	}
	t.Fatalf("no entries source in %+v", sources)
}
