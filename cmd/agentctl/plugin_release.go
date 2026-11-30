package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"agentcommander/internal/plugins"
)

// releaseArg reads an install argument as owner/repo[@tag]. A path that
// exists, or one starting with ".", "/" or "~", is a local folder.
func releaseArg(arg string) (plugins.ReleaseRef, bool) {
	if strings.HasPrefix(arg, ".") || strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") {
		return plugins.ReleaseRef{}, false
	}
	if _, err := os.Lstat(arg); err == nil {
		return plugins.ReleaseRef{}, false
	}
	ref, err := plugins.ParseReleaseRef(arg)
	return ref, err == nil
}

func releaseOptions() plugins.ReleaseOptions {
	return plugins.ReleaseOptions{InstallOptions: plugins.InstallOptions{Reserved: compiledToolIDs()}}
}

// installRelease stages a release and installs it when it needs no new
// consent; otherwise it prints what consent covers and leaves it staged.
func installRelease(ctx context.Context, stateDir string, ref plugins.ReleaseRef, out *json.Encoder) error {
	view, record, err := plugins.InstallRelease(ctx, stateDir, ref, releaseOptions())
	if err != nil {
		return err
	}
	if record != nil {
		fmt.Fprintf(os.Stderr, "Updated %s to %s from %s (tag %s), signed by the pinned key %s. It asks for nothing new.\n",
			record.ID, record.Version, view.Source.Repository, view.Source.Tag, view.Source.PublisherKey.Fingerprint)
		return out.Encode(record)
	}
	describeStaged(os.Stderr, view)
	return out.Encode(view)
}

// describeStaged prints a staged release for the person deciding on consent.
func describeStaged(w io.Writer, view plugins.StagedView) {
	fmt.Fprintf(w, "Staged %s %s from github.com/%s (tag %s). Nothing from it has run.\n",
		view.ID, view.Version, view.Source.Repository, view.Source.Tag)
	if view.InstalledVersion != "" {
		fmt.Fprintf(w, "Installed now: %s.\n", view.InstalledVersion)
	}
	if view.KeyStatus == plugins.KeyNew {
		fmt.Fprintf(w, "Publisher key (new, not trusted yet): %s\n", view.Source.PublisherKey.Fingerprint)
		fmt.Fprintln(w, "Check this fingerprint with the publisher. Commander pins it, and refuses later updates signed by another key.")
	} else {
		fmt.Fprintf(w, "Publisher key (pinned): %s\n", view.Source.PublisherKey.Fingerprint)
	}
	fmt.Fprintln(w, "It asks for:")
	if len(view.Capabilities) == 0 {
		fmt.Fprintln(w, "  nothing")
	}
	for _, item := range view.Capabilities {
		marker := ""
		if contains(view.NewCapabilities, item) && view.InstalledVersion != "" {
			marker = "  (new)"
		}
		fmt.Fprintf(w, "  %s%s\n", describeItem(item), marker)
	}
	if view.ConsentRequired {
		fmt.Fprintf(w, "To consent and install: agentctl plugin consent %s --key %s --digest %s\n", view.ID, view.Source.PublisherKey.Fingerprint, view.Digest)
		fmt.Fprintf(w, "To drop it: agentctl plugin discard %s\n", view.ID)
	}
}

func contains(items []plugins.ConsentItem, item plugins.ConsentItem) bool {
	for _, i := range items {
		if i == item {
			return true
		}
	}
	return false
}

func describeItem(item plugins.ConsentItem) string {
	switch item.Kind {
	case plugins.ConsentProcess:
		return "run a process on this Mac"
	case plugins.ConsentEnv:
		return "read the environment variable " + item.Value
	case plugins.ConsentNetwork:
		return "reach the network host " + item.Value
	case plugins.ConsentEvents:
		return "receive events " + item.Value
	case plugins.ConsentUI:
		return "show a " + item.Value
	}
	return item.Kind + " " + item.Value
}

func releaseCommand(ctx context.Context, stateDir string, args []string, out *json.Encoder) error {
	switch args[0] {
	case "update":
		if len(args) != 2 && len(args) != 3 {
			return errors.New("usage: agentctl plugin update ID [TAG]")
		}
		records, err := plugins.List(stateDir)
		if err != nil {
			return err
		}
		for _, r := range records {
			if r.ID != args[1] {
				continue
			}
			if r.Source == nil {
				return fmt.Errorf("plugin %s was installed from a local folder; install the folder again to upgrade it", r.ID)
			}
			source := r.Source.Repository
			if len(args) == 3 {
				source += "@" + args[2]
			}
			ref, err := plugins.ParseReleaseRef(source)
			if err != nil {
				return err
			}
			return installRelease(ctx, stateDir, ref, out)
		}
		return fmt.Errorf("%w: %s", plugins.ErrNotInstalled, args[1])
	case "updates":
		return updatesCommand(ctx, stateDir, args[1:], out)
	case "staged":
		if len(args) != 1 {
			return errors.New("usage: agentctl plugin staged")
		}
		staged, err := plugins.Staged(stateDir)
		if err != nil {
			return err
		}
		for _, view := range staged {
			describeStaged(os.Stderr, view)
		}
		return out.Encode(staged)
	case "consent":
		usage := errors.New("usage: agentctl plugin consent ID --key FINGERPRINT [--digest DIGEST]")
		if len(args) != 4 && len(args) != 6 {
			return usage
		}
		var consent plugins.ConsentRequest
		for rest := args[2:]; len(rest) > 0; rest = rest[2:] {
			switch rest[0] {
			case "--key":
				consent.KeyFingerprint = rest[1]
			case "--digest":
				consent.Digest = rest[1]
			default:
				return usage
			}
		}
		if consent.KeyFingerprint == "" {
			return usage
		}
		if consent.Digest == "" {
			// Without --digest, consent applies to what is staged now; show it.
			view, err := plugins.StagedOne(stateDir, args[1])
			if err != nil {
				return err
			}
			describeStaged(os.Stderr, view)
			consent.Digest = view.Digest
		}
		record, err := plugins.ConsentRelease(ctx, stateDir, args[1], consent, releaseOptions().InstallOptions)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Installed %s %s from %s and pinned key %s.%s\n",
			record.ID, record.Version, record.Source.Repository, record.Source.PublisherKey.Fingerprint, grantHint(record))
		return out.Encode(record)
	case "discard":
		if len(args) != 2 {
			return errors.New("usage: agentctl plugin discard ID")
		}
		if err := plugins.DiscardStaged(stateDir, args[1]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Discarded the staged release of %s.\n", args[1])
		return nil
	case "rollback":
		if len(args) != 2 {
			return errors.New("usage: agentctl plugin rollback ID")
		}
		record, err := plugins.Rollback(stateDir, args[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Rolled %s back to %s. Roll back again to return to %s.\n", record.ID, record.Version, record.Previous.Version)
		return out.Encode(record)
	}
	return errors.New(pluginUsage)
}

// updatesCommand prints the last update check, or with --check reads the
// newest release of each plugin installed from GitHub first. Only --check
// runs gh, and it stages and installs nothing.
func updatesCommand(ctx context.Context, stateDir string, args []string, out *json.Encoder) error {
	check, id := false, ""
	for _, arg := range args {
		switch {
		case arg == "--check" && !check:
			check = true
		case !strings.HasPrefix(arg, "-") && id == "":
			id = arg
		default:
			return errors.New("usage: agentctl plugin updates [--check] [ID]")
		}
	}
	var updates []plugins.UpdateCheck
	var err error
	if check {
		updates, err = plugins.CheckUpdates(ctx, stateDir, id, plugins.GitHub{})
	} else {
		updates, err = plugins.Updates(stateDir)
	}
	if err != nil {
		return err
	}
	shown := updates[:0:0]
	for _, u := range updates {
		if id != "" && u.ID != id {
			continue
		}
		shown = append(shown, u)
		switch u.Status {
		case plugins.UpdateAvailable:
			fmt.Fprintf(os.Stderr, "%s %s is available (%s is installed). To take it: agentctl plugin update %s %s; it waits for consent if it asks for anything new\n",
				u.ID, u.LatestVersion, u.InstalledVersion, u.ID, u.LatestTag)
		case plugins.UpdateCurrent:
			fmt.Fprintf(os.Stderr, "%s %s is up to date.\n", u.ID, u.InstalledVersion)
		case plugins.UpdateKeyChanged:
			fmt.Fprintf(os.Stderr, "%s: %s. The update is stopped.\n", u.ID, u.Error)
		default:
			fmt.Fprintf(os.Stderr, "%s: the check failed: %s\n", u.ID, u.Error)
		}
	}
	if len(shown) == 0 && !check {
		fmt.Fprintln(os.Stderr, "No update check is recorded. Run agentctl plugin updates --check to read the newest releases through gh.")
	}
	return out.Encode(shown)
}
