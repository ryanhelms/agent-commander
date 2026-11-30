package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"agentcommander.network/hostkit/release"
	"agentcommander.network/hostkit/sshx"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/headless"
	"agentcommander/internal/hostdeploy"
	"agentcommander/internal/localapi"
	"agentcommander/internal/plugins"
)

const hostUsage = `usage:
  On the server:
    agentctl host install [--sudo-linger] [--timeout DURATION] [--source FILE --version V]
    agentctl host doctor
    agentctl host status | rollback | remove
    agentctl host version
    agentctl host plugin-install --statement STATEMENT < PACKAGE.tar.gz
  From the Mac:
    agentctl host releases [--repo OWNER/NAME]
    agentctl host deploy DESTINATION [--version V] [--force] [--sudo-linger] [--install-prerequisites]
                         [--archive FILE --sums SHA256SUMS]
    agentctl host status | rollback | remove DESTINATION
    agentctl host list                     Headless hosts this Mac deployed to
    agentctl host forget DESTINATION
    agentctl host connect DESTINATION      Forward the host's service socket; one JSON event per line
    agentctl host plugin-deploy DESTINATION --plugin ID
                                           Send a plugin installed and consented to on this Mac to the
                                           host; it installs only that version with that consent. A
                                           headless host runs plugins with no UI only
  DESTINATION is an OpenSSH destination such as ops@server or a host alias.
  SSH options: --ssh-port N, -i KEY, -F CONFIG, -o NAME=VALUE.`

// hostCommand runs a host subcommand. Without a destination it acts on this
// machine; with one it acts on that SSH host.
func hostCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(hostUsage)
	}
	verb, rest := args[0], args[1:]
	if remote, err := remoteHostCommand(ctx, verb, rest); remote {
		return err
	}
	layout, err := headless.DefaultLayout()
	if err != nil {
		return err
	}
	var report headless.Report
	switch verb {
	case "install":
		fs := flag.NewFlagSet("host install", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		sudoLinger := fs.Bool("sudo-linger", false, "enable linger with passwordless sudo")
		timeout := fs.Duration("timeout", 30*time.Second, "health wait")
		source := fs.String("source", "", "install this agentctl binary instead of the running one")
		version := fs.String("version", "", "the release tag of --source")
		if err := fs.Parse(rest); err != nil || fs.NArg() != 0 || (*source == "") != (*version == "") {
			return errors.New(hostUsage)
		}
		if *source == "" {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			*source, *version = exe, buildinfo.Current()
		}
		layout.SudoLinger = *sudoLinger
		report = layout.Install(ctx, headless.Options{Source: *source, Version: *version, Timeout: *timeout})
	case "version":
		enc := json.NewEncoder(os.Stdout)
		return enc.Encode(map[string]any{"version": buildinfo.Current(), "api": buildinfo.APIVersion})
	case "doctor":
		if len(rest) != 0 {
			return errors.New(hostUsage)
		}
		report = layout.Doctor(ctx)
	case "status":
		report = layout.Status(ctx)
	case "rollback":
		report = layout.Rollback(ctx, 30*time.Second)
	case "remove":
		report = layout.Remove()
	case "plugin-install":
		return hostPluginInstall(ctx, layout, rest)
	default:
		return errors.New(hostUsage)
	}
	return printReport(report)
}

func printStep(s headless.Step) {
	mark := "ok"
	if !s.OK {
		mark = "--"
		if s.Required {
			mark = "!!"
		}
	}
	fmt.Fprintf(os.Stderr, "%s %-14s %s\n", mark, s.Step, s.Detail)
}

// hostPluginInstall installs a plugin package a Mac sent on stdin, bound to
// the statement of the consent the owner gave there. The running service
// binds it without a restart.
func hostPluginInstall(ctx context.Context, layout headless.Layout, args []string) error {
	fs := flag.NewFlagSet("host plugin-install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	encoded := fs.String("statement", "", "the base64 JSON statement the Mac sent")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *encoded == "" {
		return errors.New(hostUsage)
	}
	raw, err := base64.StdEncoding.DecodeString(*encoded)
	if err != nil {
		return fmt.Errorf("read the plugin statement: %w", err)
	}
	var statement plugins.HostStatement
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&statement); err != nil {
		return fmt.Errorf("read the plugin statement: %w", err)
	}
	record, err := plugins.InstallForHost(ctx, layout.Paths.State, os.Stdin, statement, plugins.InstallOptions{Reserved: compiledToolIDs()})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(record)
}

func printReport(report headless.Report) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return err
	}
	if !report.OK {
		return reportError(report)
	}
	return nil
}

func reportError(report headless.Report) error {
	for _, s := range report.Steps {
		if s.Required && !s.OK {
			if s.Fix != "" {
				return fmt.Errorf("%s: %s (fix: %s)", s.Step, s.Detail, s.Fix)
			}
			return fmt.Errorf("%s: %s", s.Step, s.Detail)
		}
	}
	return errors.New("the operation did not complete")
}

// remoteHostCommand handles the Mac-side forms. It reports false when verb
// and args name a local operation.
func remoteHostCommand(ctx context.Context, verb string, args []string) (bool, error) {
	switch verb {
	case "releases":
		fs, src := releaseFlags("host releases")
		if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
			return true, errors.New(hostUsage)
		}
		return true, listReleases(ctx, *src)
	case "deploy":
		fs, src := releaseFlags("host deploy")
		version := fs.String("version", "", "release tag; default the newest release with headless assets")
		force := fs.Bool("force", false, "deploy even when the API version differs")
		sudoLinger := fs.Bool("sudo-linger", false, "enable linger with passwordless sudo on the server")
		prereq := fs.Bool("install-prerequisites", false, "install git, tmux and curl with the server's package manager")
		archive := fs.String("archive", "", "deploy this local headless archive instead of a release")
		sums := fs.String("sums", "", "SHA256SUMS for --archive")
		target, err := parseTarget(fs, args)
		if err != nil {
			return true, err
		}
		if (*archive == "") != (*sums == "") {
			return true, errors.New("--archive and --sums go together")
		}
		result := hostdeploy.Deploy(ctx, hostdeploy.Options{Target: target, Source: *src, Version: *version,
			Archive: *archive, Sums: *sums, Force: *force, SudoLinger: *sudoLinger, InstallPrerequisites: *prereq,
			Progress: printStep})
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			return true, err
		}
		if !result.OK {
			return true, fmt.Errorf("deploy to %s failed", target.Destination)
		}
		if reg, err := registry(); err == nil && result.Server != nil {
			if err := reg.Save(hostdeploy.Host{Destination: target.Destination, Options: target.Options,
				Version: result.Server.Version, API: result.Server.API}); err != nil {
				fmt.Fprintln(os.Stderr, "agentctl: could not save the host:", err)
			}
		}
		return true, nil
	case "list":
		if len(args) != 0 {
			return true, errors.New(hostUsage)
		}
		reg, err := registry()
		if err != nil {
			return true, err
		}
		hosts, err := reg.List()
		if err != nil {
			return true, err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return true, enc.Encode(hosts)
	case "forget":
		if len(args) != 1 {
			return true, errors.New(hostUsage)
		}
		reg, err := registry()
		if err != nil {
			return true, err
		}
		return true, reg.Forget(args[0])
	case "connect":
		fs := flag.NewFlagSet("host connect", flag.ContinueOnError)
		target, err := parseTarget(fs, args)
		if err != nil {
			return true, err
		}
		target = savedTarget(target)
		paths, err := localapi.Config()
		if err != nil {
			return true, err
		}
		return true, hostdeploy.Connect(ctx, paths.State, target, os.Stdout)
	case "plugin-deploy":
		fs := flag.NewFlagSet("host plugin-deploy", flag.ContinueOnError)
		id := fs.String("plugin", "", "the installed plugin's ID")
		target, err := parseTarget(fs, args)
		if err != nil {
			return true, err
		}
		if *id == "" {
			return true, errors.New(hostUsage)
		}
		paths, err := localapi.Config()
		if err != nil {
			return true, err
		}
		target = savedTarget(target)
		result := hostdeploy.DeployPlugin(ctx, hostdeploy.PluginOptions{Target: target, Destination: target.Destination,
			StateDir: paths.State, ID: *id, Progress: printStep})
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			return true, err
		}
		if !result.OK {
			return true, fmt.Errorf("deploying %s to %s failed", *id, target.Destination)
		}
		return true, nil
	case "status", "rollback", "remove":
		if len(args) == 0 {
			return false, nil
		}
		fs := flag.NewFlagSet("host "+verb, flag.ContinueOnError)
		target, err := parseTarget(fs, args)
		if err != nil {
			return true, err
		}
		report, err := hostdeploy.Remote(ctx, savedTarget(target), verb)
		if err != nil {
			return true, err
		}
		return true, printReport(report)
	}
	return false, nil
}

func registry() (hostdeploy.Registry, error) {
	paths, err := localapi.Config()
	if err != nil {
		return hostdeploy.Registry{}, err
	}
	return hostdeploy.NewRegistry(paths.State), nil
}

// savedTarget fills in the SSH options saved for a known host when the
// command gave none.
func savedTarget(t sshx.Target) sshx.Target {
	if len(t.Options) > 0 {
		return t
	}
	if reg, err := registry(); err == nil {
		return reg.Find(t.Destination).Target()
	}
	return t
}

func releaseFlags(name string) (*flag.FlagSet, *release.Source) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	src := &release.Source{}
	fs.StringVar(&src.Repo, "repo", envOr("AGENT_COMMANDER_REPO", hostdeploy.DefaultRepo), "GitHub repository owner/name")
	fs.StringVar(&src.Mirror, "mirror", os.Getenv("AGENT_COMMANDER_RELEASE_MIRROR"), "read releases from this directory or URL")
	return fs, src
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// parseTarget reads ssh options and one destination. Flags may come before
// or after the destination.
func parseTarget(fs *flag.FlagSet, args []string) (sshx.Target, error) {
	fs.SetOutput(io.Discard)
	var options []string
	addOpt := func(flagName string) func(string) error {
		return func(v string) error { options = append(options, flagName, v); return nil }
	}
	fs.Func("ssh-port", "SSH port", addOpt("-p"))
	fs.Func("i", "SSH identity file", addOpt("-i"))
	fs.Func("F", "SSH config file", addOpt("-F"))
	fs.Func("o", "SSH option NAME=VALUE", addOpt("-o"))
	var destination string
	for {
		if err := fs.Parse(args); err != nil {
			return sshx.Target{}, errors.New(hostUsage)
		}
		if fs.NArg() == 0 {
			break
		}
		if destination != "" {
			return sshx.Target{}, errors.New(hostUsage)
		}
		destination, args = fs.Arg(0), fs.Args()[1:]
	}
	if destination == "" {
		return sshx.Target{}, errors.New(hostUsage)
	}
	return sshx.Target{Destination: destination, Options: options}, nil
}

func listReleases(ctx context.Context, src release.Source) error {
	all, err := src.List(ctx)
	if err != nil {
		return err
	}
	type row struct {
		Tag        string   `json:"tag"`
		Prerelease bool     `json:"prerelease"`
		Published  string   `json:"published"`
		Headless   []string `json:"headless"`
	}
	rows := []row{}
	for _, r := range all {
		var arches []string
		for _, arch := range []string{"amd64", "arm64"} {
			if r.Has(hostdeploy.ArchiveName(arch), "SHA256SUMS") {
				arches = append(arches, arch)
			}
		}
		if len(arches) > 0 {
			rows = append(rows, row{r.Tag, r.Prerelease, r.PublishedAt.Format("2006-01-02"), arches})
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}
