package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentcommander/internal/plugins"
)

// conformanceCommand runs a plugin folder through the conformance suite. It
// prints the report as JSON on stdout, a line per check on stderr, and fails
// when any check fails.
func conformanceCommand(ctx context.Context, args []string) error {
	usage := errors.New("usage: agentctl plugin conformance [--press] DIRECTORY")
	opts := plugins.ConformanceOptions{}
	if len(args) == 2 && args[0] == "--press" {
		opts.Press, args = true, args[1:]
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return usage
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	report := plugins.Conform(ctx, dir, opts)
	for _, check := range report.Checks {
		line := fmt.Sprintf("%-4s %s", strings.ToUpper(check.Status), check.Name)
		for _, text := range append(check.Problems, check.Notes...) {
			line += "\n     " + text
		}
		fmt.Fprintln(os.Stderr, line)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(report); err != nil {
		return err
	}
	if !report.Passed {
		return errors.New("the plugin failed conformance")
	}
	return nil
}
