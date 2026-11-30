package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"agentcommander/internal/buildinfo"
	pluginapi "agentcommander/plugin-api"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The conformance checks, in the order the suite runs them.
const (
	CheckHandshake    = "handshake"
	CheckVersion      = "version"
	CheckDeadlines    = "deadlines"
	CheckCancellation = "cancellation"
	CheckLimits       = "limits"
	CheckCapabilities = "capabilities"
)

// Check statuses.
const (
	ConformancePass = "pass"
	ConformanceFail = "fail"
	ConformanceSkip = "skip"
)

// earlierProtocolVersion is the MCP version the version check offers in
// place of the host's own, so a host built with an older SDK still connects.
const earlierProtocolVersion = "2025-06-18"

// ConformanceOptions adjusts a conformance run. The zero value uses the
// host's own budget.
type ConformanceOptions struct {
	// Press also sends every page header action and button control the
	// rendered pages name, with the args the tree gives. A press may have
	// side effects in the plugin, so it is off unless the author asks.
	Press bool
	// Limits replaces the host's page budget; tests shorten the deadline.
	Limits Limits
	// Settle is how long an open page is watched for data; Grace how long
	// the plugin has to exit after its input closes.
	Settle, Grace time.Duration
	// environ supplies the parent environment; tests replace it.
	environ func() []string
}

// ConformanceReport is the result of one run against a plugin folder.
type ConformanceReport struct {
	Plugin  string             `json:"plugin,omitempty"`
	Version string             `json:"version,omitempty"`
	Passed  bool               `json:"passed"`
	Checks  []ConformanceCheck `json:"checks"`
	// Stderr is the end of what the plugin wrote to stderr, kept when a
	// check fails.
	Stderr string `json:"stderr,omitempty"`
}

// ConformanceCheck is one check's outcome. Problems say why it failed;
// Notes say what it could not exercise.
type ConformanceCheck struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Problems []string `json:"problems,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// Check returns the named check, or a zero value.
func (r ConformanceReport) Check(name string) ConformanceCheck {
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	return ConformanceCheck{}
}

// Conform runs the plugin in dir through the conformance suite: handshake,
// version negotiation, deadlines, cancellation, size limits and undeclared
// capabilities. It runs a copy of the folder, with a scratch data directory,
// and installs nothing. It is a Test Message probe: each check starts a
// fresh process from a copy of the folder, drives it through the host's own
// client and rules, and compares what comes back with the contract.
func Conform(ctx context.Context, dir string, opts ConformanceOptions) ConformanceReport {
	if opts.Limits == (Limits{}) {
		opts.Limits = DefaultLimits
	}
	if opts.Settle <= 0 {
		opts.Settle = time.Second
	}
	if opts.Grace <= 0 {
		opts.Grace = terminateGrace
	}
	if opts.environ == nil {
		opts.environ = os.Environ
	}
	report := ConformanceReport{}
	rest := []string{CheckVersion, CheckDeadlines, CheckCancellation, CheckLimits, CheckCapabilities}
	skipRest := func(why string) ConformanceReport {
		for _, name := range rest {
			report.Checks = append(report.Checks, ConformanceCheck{Name: name, Status: ConformanceSkip, Notes: []string{why}})
		}
		report.Passed = report.Checks[0].Status == ConformancePass
		return report
	}
	manifest, err := ReadManifest(dir)
	if err == nil {
		err = checkPackage(manifest, dir)
	}
	if err != nil {
		report.Checks = append(report.Checks, failed(CheckHandshake, "manifest: "+err.Error()))
		return skipRest("the manifest failed")
	}
	report.Plugin, report.Version = manifest.ID, manifest.Version
	if manifest.Runtime == nil {
		report.Checks = append(report.Checks, ConformanceCheck{Name: CheckHandshake, Status: ConformancePass,
			Notes: []string{"the plugin has no runtime; only its manifest and files were checked"}})
		return skipRest("the plugin has no runtime")
	}
	scratch, err := os.MkdirTemp("", "agentcommander-conformance-")
	if err != nil {
		report.Checks = append(report.Checks, failed(CheckHandshake, err.Error()))
		return skipRest("the suite could not start")
	}
	defer os.RemoveAll(scratch)
	// The plugin runs from a copy, as install runs it, so a file the copy
	// refuses or drops fails here rather than after install.
	pkg := filepath.Join(scratch, "pkg")
	if err := os.Mkdir(pkg, 0o700); err == nil {
		err = copyPackage(dir, pkg)
		if err == nil {
			_, err = Digest(pkg)
		}
		if err != nil {
			err = fmt.Errorf("copy plugin package: %w", err)
		}
	}
	if err == nil && reservedVersion(manifest.Version) {
		err = fmt.Errorf("plugin version %q is reserved", manifest.Version)
	}
	if err != nil {
		report.Checks = append(report.Checks, failed(CheckHandshake, "package: "+err.Error()))
		return skipRest("the package failed")
	}
	c := newConformer(manifest, pkg, scratch, opts)
	report.Checks = append(report.Checks, c.handshake(ctx))
	if report.Checks[0].Status != ConformancePass {
		report.Stderr = c.stderr()
		return skipRest("the handshake failed")
	}
	report.Checks = append(report.Checks, c.version(ctx))
	cycle := c.pageCycle(ctx)
	report.Checks = append(report.Checks, cycle.deadlines, c.cancellation(ctx), cycle.limits, cycle.capabilities)
	report.Passed = true
	for _, check := range report.Checks {
		if check.Status == ConformanceFail {
			report.Passed = false
		}
	}
	if !report.Passed {
		report.Stderr = c.stderr()
	}
	return report
}

// checkPackage applies the install-time file checks to a folder in place.
func checkPackage(m pluginapi.ManifestV2, dir string) error {
	for _, file := range packageFiles(m) {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%s names %s, which is not a file in the package", ManifestName, file)
		}
	}
	if err := checkAppearance(m, dir); err != nil {
		return err
	}
	return checkStaticPages(m, dir)
}

func failed(name string, problems ...string) ConformanceCheck {
	return ConformanceCheck{Name: name, Status: ConformanceFail, Problems: problems}
}

// verdict closes a check: it fails when it found a problem.
func verdict(check ConformanceCheck) ConformanceCheck {
	check.Status = ConformancePass
	if len(check.Problems) > 0 {
		check.Status = ConformanceFail
	}
	return check
}

type conformer struct {
	opts     ConformanceOptions
	manifest pluginapi.ManifestV2
	record   Record
	launch   launch
	// pages are the declarative pages the running plugin renders.
	pages []pluginapi.Page
}

func newConformer(m pluginapi.ManifestV2, dir, scratch string, opts ConformanceOptions) *conformer {
	record := Record{
		ID: m.ID, Version: m.Version, Name: m.Name, API: m.API,
		Command: m.Runtime.Command, EnvAllow: m.Runtime.EnvAllow,
		Capabilities: m.Capabilities, Contributes: m.Contributes,
	}
	c := &conformer{opts: opts, manifest: m, record: record, launch: launch{
		id: m.ID, version: m.Version, dir: dir, dataDir: filepath.Join(scratch, "data"),
		logPath: filepath.Join(scratch, logName), command: m.Runtime.Command, envAllow: m.Runtime.EnvAllow,
		environ: opts.environ,
	}}
	if m.Contributes != nil {
		for _, page := range m.Contributes.Pages {
			if page.Kind == pluginapi.PageKindDeclarative && page.Source == "" {
				c.pages = append(c.pages, page)
			}
		}
	}
	return c
}

// stderr returns the end of the plugin's log.
func (c *conformer) stderr() string {
	raw, err := os.ReadFile(c.launch.logPath)
	if err != nil {
		return ""
	}
	if len(raw) > 4<<10 {
		raw = raw[len(raw)-4<<10:]
	}
	return string(bytes.TrimSpace(raw))
}

// probe is one plugin process the suite drives: the host's MCP client, the
// contract pipe, and a page hub that applies the host's rules to every
// agentcommander/* message the plugin sends.
type probe struct {
	session *mcp.ClientSession
	pipe    *pipe
	hub     *pageHub
	cmd     *exec.Cmd
	log     *os.File

	mu    sync.Mutex
	lines []string
}

// open starts the plugin and completes the handshake the way the host does.
// An empty version offers the host's own MCP version.
func (c *conformer) open(ctx context.Context, version string) (*probe, error) {
	program, err := c.launch.program()
	if err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(c.launch.dataDir); err != nil {
		return nil, err
	}
	logFile, err := openLog(c.launch.logPath)
	if err != nil {
		return nil, err
	}
	p := &probe{log: logFile}
	p.hub = newPageHub(c.record.principal(), c.opts.Limits, time.Now, p.logf)
	p.pipe = newPipe(p.hub.dispatch)
	p.cmd = exec.Command(program, c.launch.command[1:]...)
	p.cmd.Dir, p.cmd.Env, p.cmd.Stderr = c.launch.dir, c.launch.env(), logFile
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	transport := p.pipe.transport(&mcp.CommandTransport{Command: p.cmd, TerminateDuration: c.opts.Grace})
	client := mcp.NewClient(&mcp.Implementation{Name: "agent-commander-conformance", Version: buildinfo.Current()},
		&mcp.ClientOptions{Capabilities: clientCapabilities})
	ctx, cancel := context.WithTimeout(ctx, defaultStartTimeout)
	defer cancel()
	p.session, err = client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		killGroup(p.cmd)
		logFile.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the handshake did not finish within %s: %w", defaultStartTimeout, err)
		}
		return nil, err
	}
	return p, nil
}

func (p *probe) logf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lines = append(p.lines, fmt.Sprintf(format, args...))
}

// logged returns the host lines that match keep.
func (p *probe) logged(keep func(string) bool) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, line := range p.lines {
		if keep(line) {
			out = append(out, line)
		}
	}
	return out
}

// close shuts the plugin down as the host does, closing its input first. It
// reports whether the process exited on its own rather than by a signal.
func (p *probe) close() bool {
	_ = p.session.Close()
	exited := p.cmd.ProcessState != nil && p.cmd.ProcessState.Exited()
	killGroup(p.cmd)
	p.pipe.close()
	p.log.Close()
	return exited
}

// within runs a call under the page deadline and reports whether it missed it.
func (c *conformer) within(ctx context.Context, call func(context.Context) error) (error, bool) {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Limits.Deadline)
	defer cancel()
	err := call(ctx)
	return err, errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// handshake checks the manifest (done by Conform), that install's probe
// succeeds — the host's own client connects, including its server/discover
// fallback, and every contributed tool is listed with an object input
// schema — and that the plugin answers ping.
func (c *conformer) handshake(ctx context.Context) ConformanceCheck {
	check := ConformanceCheck{Name: CheckHandshake}
	if _, err := probeTools(ctx, c.launch, toolContributions(c.manifest)); err != nil {
		check.Problems = append(check.Problems, "install probe: "+err.Error())
		return verdict(check)
	}
	p, err := c.open(ctx, "")
	if err != nil {
		check.Problems = append(check.Problems, "connect: "+err.Error())
		return verdict(check)
	}
	defer p.close()
	if err, late := c.within(ctx, func(ctx context.Context) error { return p.session.Ping(ctx, nil) }); err != nil {
		check.Problems = append(check.Problems, describe("ping", err, late, c.opts.Limits.Deadline))
	}
	return verdict(check)
}

// version checks that the plugin answers the host's MCP version and an
// earlier one with versions the host accepts, and that a contract API it
// advertises in initialize is the one this host speaks.
func (c *conformer) version(ctx context.Context) ConformanceCheck {
	check := ConformanceCheck{Name: CheckVersion}
	p, err := c.open(ctx, "")
	if err != nil {
		check.Problems = append(check.Problems, "connect: "+err.Error())
		return verdict(check)
	}
	result := p.session.InitializeResult()
	p.close()
	if result != nil && result.Capabilities != nil {
		if raw, ok := result.Capabilities.Experimental["agentcommander"]; ok {
			contract, _ := raw.(map[string]any)
			api, _ := contract["api"].(string)
			if api != SupportedAPI {
				check.Problems = append(check.Problems, fmt.Sprintf(
					"initialize advertises contract api %v; this host speaks %q and the manifest says %q", contract["api"], SupportedAPI, c.manifest.API))
			}
		} else {
			check.Notes = append(check.Notes, "initialize does not advertise experimental.agentcommander.api")
		}
	}
	earlier, err := c.open(ctx, earlierProtocolVersion)
	if err != nil {
		check.Problems = append(check.Problems, fmt.Sprintf("offered MCP %s: %v", earlierProtocolVersion, err))
		return verdict(check)
	}
	earlier.close()
	return verdict(check)
}

// cancellation checks that the plugin keeps serving after the host cancels
// a request, and exits on its own once its input closes.
func (c *conformer) cancellation(ctx context.Context) ConformanceCheck {
	check := ConformanceCheck{Name: CheckCancellation}
	p, err := c.open(ctx, "")
	if err != nil {
		check.Problems = append(check.Problems, "connect: "+err.Error())
		return verdict(check)
	}
	method, params := "tools/list", any(map[string]any{})
	if len(c.pages) > 0 {
		method, params = MethodPageRender, pluginapi.PageRequest{Page: c.pages[0].ID}
	}
	// The ID carries the pipe's prefix, so a late reply stops at the pipe.
	id, _ := jsonrpc.MakeID(callIDPrefix + "cancelled")
	raw, _ := json.Marshal(params)
	sendCtx, cancel := context.WithTimeout(ctx, c.opts.Limits.Deadline)
	err = p.pipe.write(sendCtx, &jsonrpc.Request{ID: id, Method: method, Params: raw})
	if err == nil {
		err = p.pipe.notify(sendCtx, "notifications/cancelled", map[string]any{"requestId": callIDPrefix + "cancelled", "reason": "conformance"})
	}
	cancel()
	if err != nil {
		check.Problems = append(check.Problems, "send a cancelled "+method+": "+err.Error())
	} else if err, late := c.within(ctx, func(ctx context.Context) error { return p.session.Ping(ctx, nil) }); err != nil {
		check.Problems = append(check.Problems, describe("ping after notifications/cancelled for "+method, err, late, c.opts.Limits.Deadline))
	}
	if !p.close() {
		check.Problems = append(check.Problems, fmt.Sprintf(
			"the plugin did not exit within %s of its stdin closing and was stopped with a signal; exit when stdin closes", c.opts.Grace))
	}
	return verdict(check)
}

// cycle is what one session of page traffic showed, as three checks.
type cycle struct {
	deadlines, limits, capabilities ConformanceCheck
}

// press is one command a rendered tree names, with the args it gives.
type press struct {
	page, command string
	args          json.RawMessage
}

// pageCycle drives one process the way the app does: it lists tools,
// renders each page, opens it, watches its data, presses its commands if
// asked, and closes it. Deadlines, limits and capabilities are read from
// what happened.
func (c *conformer) pageCycle(ctx context.Context) cycle {
	out := cycle{
		deadlines:    ConformanceCheck{Name: CheckDeadlines},
		limits:       ConformanceCheck{Name: CheckLimits},
		capabilities: ConformanceCheck{Name: CheckCapabilities},
	}
	p, err := c.open(ctx, "")
	if err != nil {
		for _, check := range []*ConformanceCheck{&out.deadlines, &out.limits, &out.capabilities} {
			check.Problems = append(check.Problems, "connect: "+err.Error())
		}
		return out.close()
	}
	deadline := c.opts.Limits.Deadline
	late := func(what string) {
		out.deadlines.Problems = append(out.deadlines.Problems, fmt.Sprintf(
			"%s took longer than %s; the host stops a plugin that misses a deadline", what, deadline))
	}
	if len(toolContributions(c.manifest)) > 0 {
		if _, missed := c.within(ctx, func(ctx context.Context) error {
			_, err := p.session.ListTools(ctx, nil)
			return err
		}); missed {
			late("tools/list")
		}
	}
	var presses []press
	for _, page := range c.pages {
		var raw json.RawMessage
		err, missed := c.within(ctx, func(ctx context.Context) error {
			var err error
			raw, err = p.pipe.call(ctx, MethodPageRender, pluginapi.PageRequest{Page: page.ID})
			return err
		})
		var wire *jsonrpc.Error
		switch {
		case missed:
			late("render of " + page.ID)
			out.limits.Notes = append(out.limits.Notes, "page "+page.ID+" was not checked: its render missed the deadline")
		case errors.As(err, &wire):
			out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("page %s: the plugin refused render: %s", page.ID, wire.Message))
		case err != nil:
			out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("page %s: render: %v", page.ID, err))
		default:
			tree, _, err := checkRenderResult(raw, page, c.opts.Limits)
			if err != nil {
				out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("page %s: %v", page.ID, err))
			} else {
				presses = append(presses, pressable(page.ID, tree.Nodes)...)
			}
		}
		_ = c.notify(ctx, p, MethodPageOpen, page.ID)
	}
	if len(c.pages) > 0 {
		time.Sleep(c.opts.Settle)
	}
	switch {
	case !c.opts.Press && len(presses) > 0:
		out.deadlines.Notes = append(out.deadlines.Notes, fmt.Sprintf("%d page commands were not pressed; run with --press to send them", len(presses)))
	case c.opts.Press:
		for _, press := range presses {
			c.press(ctx, p, press, &out, late)
		}
	}
	for _, page := range c.pages {
		_ = c.notify(ctx, p, MethodPageClose, page.ID)
	}
	// A ping is answered after every notification the plugin sent before it.
	_, _ = c.within(ctx, func(ctx context.Context) error { return p.session.Ping(ctx, nil) })
	p.close()

	dropped := func(line string) bool { return strings.Contains(line, ": dropped an update to ") }
	for _, page := range c.pages {
		_, sources := p.hub.snapshot(page)
		for _, source := range sources {
			if source.Dropped > 0 {
				out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("the host dropped %d updates to %s", source.Dropped, source.Source))
			}
		}
	}
	if len(out.limits.Problems) > 0 {
		out.limits.Problems = append(out.limits.Problems, p.logged(dropped)...)
	}
	if n := p.hub.refusedCount(); n > 0 {
		out.capabilities.Problems = append(out.capabilities.Problems, fmt.Sprintf("the host refused %d messages from the plugin", n))
		out.capabilities.Problems = append(out.capabilities.Problems, p.logged(func(line string) bool { return !dropped(line) })...)
	}
	if len(c.pages) == 0 {
		out.limits.Notes = append(out.limits.Notes, "the plugin renders no pages; only the handshake traffic was checked")
	}
	return out.close()
}

func (out cycle) close() cycle {
	out.deadlines, out.limits, out.capabilities = verdict(out.deadlines), verdict(out.limits), verdict(out.capabilities)
	return out
}

func (c *conformer) notify(ctx context.Context, p *probe, method, page string) error {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Limits.Deadline)
	defer cancel()
	return p.pipe.notify(ctx, method, pluginapi.PageRequest{Page: page})
}

// press sends one command and checks its deadline and result size.
func (c *conformer) press(ctx context.Context, p *probe, press press, out *cycle, late func(string)) {
	params := pluginapi.PageCommand{Page: press.page, Command: press.command, Args: press.args}
	var raw json.RawMessage
	err, missed := c.within(ctx, func(ctx context.Context) error {
		var err error
		raw, err = p.pipe.call(ctx, MethodPageCommand, params)
		return err
	})
	what := "command " + press.command + " on " + press.page
	var wire *jsonrpc.Error
	switch {
	case missed:
		late(what)
	case errors.As(err, &wire):
		out.limits.Notes = append(out.limits.Notes, fmt.Sprintf("%s was refused: %s", what, wire.Message))
	case err != nil:
		out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("%s: %v", what, err))
	case len(raw) > c.opts.Limits.MessageBytes:
		out.limits.Problems = append(out.limits.Problems, fmt.Sprintf("%s: the result is %d bytes; the limit is %d", what, len(raw), c.opts.Limits.MessageBytes))
	default:
		if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
			out.limits.Problems = append(out.limits.Problems, what+": the result is not a JSON object")
		}
	}
}

// pressable lists the page header actions and button controls of a tree:
// the commands that carry their own args. Row, item and form commands need a
// value the suite can't choose.
func pressable(page string, nodes []pluginapi.PageNode) []press {
	var out []press
	for _, node := range nodes {
		for _, action := range node.Actions {
			out = append(out, press{page: page, command: action.Command, args: action.Args})
		}
		if node.Control != nil && node.Control.Type == pluginapi.PageNodeControlTypeButton {
			out = append(out, press{page: page, command: node.Control.Command})
		}
		out = append(out, pressable(page, node.Children)...)
	}
	return slices.CompactFunc(out, func(a, b press) bool { return a.command == b.command && bytes.Equal(a.args, b.args) })
}

func describe(what string, err error, late bool, deadline time.Duration) string {
	if late {
		return fmt.Sprintf("%s took longer than %s", what, deadline)
	}
	return fmt.Sprintf("%s: %v", what, err)
}
