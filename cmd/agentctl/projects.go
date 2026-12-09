package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentcommander/internal/localapi"
)

func projectOperation(args []string) (string, string, any, error) {
	switch {
	case len(args) > 0 && args[0] == "root":
		call, err := workingRootCall("projects", args)
		return call.method, call.path, call.input, err
	case len(args) == 1 && args[0] == "list":
		return "GET", "/v1/projects", nil, nil
	case len(args) == 3 && args[0] == "list" && args[1] == "--workspace" && args[2] != "" && utf8.ValidString(args[2]):
		return "GET", "/v1/projects?" + url.Values{"workspace_id": {args[2]}}.Encode(), nil, nil
	case len(args) >= 1 && len(args) <= 2 && args[0] == "open":
		path := "."
		if len(args) == 2 {
			path = args[1]
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", "", nil, err
		}
		if !utf8.ValidString(absolute) {
			return "", "", nil, errors.New("project path is not valid UTF-8")
		}
		return "POST", "/v1/projects", map[string]string{"path": absolute}, nil
	default:
		return "", "", nil, errors.New("usage: agentctl project list [--workspace WORKSPACE_ID] | project open [--open] [DIRECTORY] | project run [--open] [--client ID] PROJECT_ID TASK | project root get PROJECT HOST | project root set PROJECT HOST ROOT")
	}
}

func projectRunCall(args []string) (apiCall, error) {
	for _, arg := range args {
		if !utf8.ValidString(arg) {
			return apiCall{}, errInvalidArgs
		}
	}
	client, destination := "claude", ""
	clientSet := false
	for len(args) > 0 {
		switch args[0] {
		case "--open":
			if destination != "" {
				return apiCall{}, errInvalidArgs
			}
			destination, args = "run", args[1:]
		case "--client":
			if clientSet || len(args) < 2 || strings.TrimSpace(args[1]) == "" || args[1] == "--open" || args[1] == "--client" {
				return apiCall{}, errInvalidArgs
			}
			client, clientSet, args = args[1], true, args[2:]
		default:
			if len(args) < 2 || !utf8.ValidString(args[0]) || strings.TrimSpace(args[0]) != args[0] || strings.ContainsFunc(args[0], unicode.IsControl) {
				return apiCall{}, errInvalidArgs
			}
			if _, err := localapi.Segment(args[0]); err != nil {
				return apiCall{}, err
			}
			return withCockpit(apiCall{method: "POST", path: "/v1/runs", input: map[string]string{"project_id": args[0], "task": strings.Join(args[1:], " "), "client": client}}, destination), nil
		}
	}
	return apiCall{}, errInvalidArgs
}

// Only consume an option before the directory and task. Once the task starts,
// every argument is prompt text.
func cockpitLaunchArgs(args []string) ([]string, string) {
	if len(args) >= 2 && args[0] == "run" && args[1] == "--open" {
		return slices.Delete(slices.Clone(args), 1, 2), "run"
	}
	if len(args) >= 4 && args[0] == "run" && args[1] == "--client" && args[3] == "--open" {
		return slices.Delete(slices.Clone(args), 3, 4), "run"
	}
	if len(args) >= 3 && args[0] == "project" && args[1] == "open" && args[2] == "--open" {
		return slices.Delete(slices.Clone(args), 2, 3), "project"
	}
	return args, ""
}

var cockpitTargetID = regexp.MustCompile(`^[rp]-[0-9a-f]{32}$`)

func cockpitResultURL(kind string, result []byte) (string, error) {
	var target struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(result, &target); err != nil {
		return "", err
	}
	if (kind != "run" && kind != "project") || !cockpitTargetID.MatchString(target.ID) ||
		!strings.HasPrefix(target.ID, kind[:1]+"-") {
		return "", errors.New("Commander returned an invalid destination")
	}
	return "agentcommander://" + kind + "/" + target.ID, nil
}

func openCockpitResult(ctx context.Context, kind string, result []byte) error {
	link, err := cockpitResultURL(kind, result)
	if err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		return errors.New("opening the cockpit is only available on macOS")
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "-b", "local.agentcommander.cockpit", link).Run()
}
