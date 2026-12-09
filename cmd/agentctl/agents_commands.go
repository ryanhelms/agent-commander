package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"agentcommander/internal/agentsoperations"
	"agentcommander/internal/localapi"
	"agentcommander/internal/provider"
	"agentcommander/internal/service"
	"agentcommander/internal/toolregistry"
)

// The Agents system plugin's agentctl subcommands: runs, projects, workers,
// sessions and the processes the launcher starts. They moved out of main.go
// unchanged; the composition root (system_plugins.go) lists them.

func openAgentLauncher(ctx context.Context, paths localapi.Paths, binary string, companions *toolregistry.CompanionRegistry) (serviceHandlerBuilder, func(), error) {
	launcher, err := provider.NewWithToolRegistry(paths.State, paths.Socket, binary, companions)
	if err != nil {
		return nil, nil, err
	}
	closeLauncher, err := launcher.EnableACPBroker(ctx, os.Getenv("AGENT_COMMANDER_ACP_BROKER"))
	if err != nil {
		return nil, nil, err
	}
	buildHandler := func(tools service.ToolSource) (http.Handler, error) {
		return service.NewWithTools(paths.State, launcher, tools)
	}
	return buildHandler, closeLauncher, nil
}

var runCommand = command{
	name: "run",
	usage: `  agentctl run [--open] [--client ID] DIRECTORY TASK
                                         Start a managed coordinator
  agentctl run [--open] [--client ID] --cwd TASK
                                         Start in the calling directory`,
	call: func(args []string) (apiCall, error) {
		for _, arg := range args {
			if !utf8.ValidString(arg) {
				return apiCall{}, errInvalidArgs
			}
		}
		args, destination := cockpitLaunchArgs(args)
		client := "claude"
		runArgs := args[1:]
		if len(runArgs) > 0 && runArgs[0] == "--client" {
			if len(runArgs) < 3 || strings.TrimSpace(runArgs[1]) == "" {
				return apiCall{}, errInvalidArgs
			}
			client, runArgs = runArgs[1], runArgs[2:]
		}
		if len(runArgs) < 2 {
			return apiCall{}, errInvalidArgs
		}
		directory := runArgs[0]
		if directory == "--cwd" {
			directory = "."
		}
		dir, err := filepath.Abs(directory)
		if err != nil {
			return apiCall{}, err
		}
		if !utf8.ValidString(dir) {
			return apiCall{}, errors.New("project path is not valid UTF-8")
		}
		info, err := os.Stat(dir)
		if err != nil {
			return apiCall{}, err
		}
		if !info.IsDir() {
			return apiCall{}, errors.New("project must be a directory")
		}
		return withCockpit(apiCall{method: "POST", path: "/v1/runs", input: map[string]string{"project": filepath.Base(dir), "path": dir, "task": strings.Join(runArgs[1:], " "), "client": client}}, destination), nil
	},
}

var projectCommand = command{
	name: "project",
	usage: `  agentctl project open [--open] [DIRECTORY]
                                         Register a project (defaults to the calling directory)
  agentctl project list [--workspace WORKSPACE_ID]
                                         List registered projects
  agentctl project run [--open] [--client ID] PROJECT_ID TASK
                                         Start in a registered project
  agentctl project root get PROJECT HOST
  agentctl project root set PROJECT HOST ROOT
                                         Read or set a host's project root`,
	call: func(args []string) (apiCall, error) {
		if len(args) >= 2 && args[1] == "run" {
			return projectRunCall(args[2:])
		}
		args, destination := cockpitLaunchArgs(args)
		method, path, input, err := projectOperation(args[1:])
		if err != nil {
			return apiCall{}, err
		}
		call := apiCall{method: method, path: path, input: input}
		if len(args) == 4 && args[1] == "list" && args[2] == "--workspace" {
			workspace := args[3]
			call.validateResponse = func(raw json.RawMessage) error {
				return validateScopedListResponse(raw, "projects", "workspace_id", workspace)
			}
		}
		return withCockpit(call, destination), nil
	},
}

// withCockpit opens the cockpit on the result when the command asked for it.
func withCockpit(call apiCall, destination string) apiCall {
	if destination != "" {
		call.open = func(ctx context.Context, result []byte) error {
			return openCockpitResult(ctx, destination, result)
		}
	}
	return call
}

var listCommand = command{
	name:  "list",
	usage: "  agentctl list [--project PROJECT_ID]   List runs",
	call: func(args []string) (apiCall, error) {
		if len(args) == 1 {
			return apiCall{method: "GET", path: "/v1/runs"}, nil
		}
		if len(args) != 3 || args[1] != "--project" || !utf8.ValidString(args[2]) || strings.TrimSpace(args[2]) != args[2] || strings.ContainsFunc(args[2], unicode.IsControl) {
			return apiCall{}, errInvalidArgs
		}
		if _, err := localapi.Segment(args[2]); err != nil {
			return apiCall{}, err
		}
		project := args[2]
		return apiCall{method: "GET", path: "/v1/runs?" + url.Values{"project_id": {project}}.Encode(), validateResponse: func(raw json.RawMessage) error {
			return validateScopedListResponse(raw, "runs", "project_id", project)
		}}, nil
	},
}

// runID reads the run or request ID that follows the command's name.
func runID(args []string) (string, error) {
	if len(args) < 2 {
		return "", errInvalidArgs
	}
	return localapi.Segment(args[1])
}

var showCommand = command{
	name:  "show",
	usage: "  agentctl show RUN                      Inspect a run and its consoles",
	call: func(args []string) (apiCall, error) {
		id, err := runID(args)
		if err != nil {
			return apiCall{}, err
		}
		if len(args) != 2 {
			return apiCall{}, errInvalidArgs
		}
		return apiCall{method: "GET", path: "/v1/runs/" + id}, nil
	},
}

var stopCommand = command{
	name:  "stop",
	usage: "  agentctl stop RUN                      Stop this run's managed workers",
	call: func(args []string) (apiCall, error) {
		id, err := runID(args)
		if err != nil {
			return apiCall{}, err
		}
		if len(args) != 2 {
			return apiCall{}, errInvalidArgs
		}
		return apiCall{method: "POST", path: "/v1/runs/" + id + "/stop", input: struct{}{}}, nil
	},
}

var reconcileCommand = command{
	name:  "reconcile",
	usage: "  agentctl reconcile REQUEST             Check original SSH history for reply delivery",
	call: func(args []string) (apiCall, error) {
		id, err := runID(args)
		if err != nil {
			return apiCall{}, err
		}
		if len(args) != 2 {
			return apiCall{}, errInvalidArgs
		}
		return apiCall{method: "POST", path: "/v1/requests/" + id + "/reconcile", input: struct{}{}}, nil
	},
}

var integrateCommand = command{
	name:  "integrate",
	usage: "  agentctl integrate RUN KEY WORKER...   Test and integrate selected coding handoffs",
	call: func(args []string) (apiCall, error) {
		id, err := runID(args)
		if err != nil {
			return apiCall{}, err
		}
		if len(args) < 4 {
			return apiCall{}, errInvalidArgs
		}
		return apiCall{method: "POST", path: "/v1/runs/" + id + "/integrations", input: map[string]any{"worker_ids": args[3:], "idempotency_key": args[2]}}, nil
	},
}

func delegateFlagSet(name string) (*flag.FlagSet, map[string]*string, error) {
	specs, err := agentsoperations.DelegateOptions(agentsoperations.DelegateDescriptor())
	if err != nil {
		return nil, nil, err
	}
	options := flag.NewFlagSet(name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	values := make(map[string]*string, len(specs))
	for _, spec := range specs {
		values[spec.Field] = options.String(spec.Name, spec.Default, "")
	}
	return options, values, nil
}

func delegateOptionDiscovery() ([]commandOption, error) {
	specs, err := agentsoperations.DelegateOptions(agentsoperations.DelegateDescriptor())
	if err != nil {
		return nil, err
	}
	options, _, err := delegateFlagSet("delegate")
	if err != nil {
		return nil, err
	}
	byName := make(map[string]agentsoperations.DelegateOption, len(specs))
	for _, spec := range specs {
		byName[spec.Name] = spec
	}
	result := make([]commandOption, 0, len(specs))
	options.VisitAll(func(f *flag.Flag) {
		spec, ok := byName[f.Name]
		getter, isGetter := f.Value.(flag.Getter)
		if !ok || !isGetter || f.DefValue != spec.Default {
			return
		}
		if _, isString := getter.Get().(string); !isString {
			return
		}
		result = append(result, commandOption{Field: spec.Field, Name: f.Name, Type: "string", Default: f.DefValue})
	})
	if len(result) != len(specs) {
		return nil, errors.New("delegation flags differ from descriptor")
	}
	return result, nil
}

func delegateCall(args []string) (apiCall, error) {
	options, values, err := delegateFlagSet(args[0])
	if err != nil {
		return apiCall{}, err
	}
	if err := options.Parse(args[1:]); err != nil {
		return apiCall{}, errInvalidArgs
	}
	positional := append([]string{args[0]}, options.Args()...)
	id, err := runID(positional)
	if err != nil {
		return apiCall{}, err
	}
	if len(positional) < 5 {
		return apiCall{}, errInvalidArgs
	}
	input := agentsoperations.DelegateCLIInput(positional[3], strings.Join(positional[4:], " "), values)
	if args[0] == agentsoperations.DelegateCodingCLIName {
		if input.Kind != "" && input.Kind != "coding" {
			return apiCall{}, errors.New("delegate-coding requires kind coding")
		}
		input.Kind = "coding"
	}
	return apiCall{method: "POST", path: "/v1/runs/" + id + "/workers", input: agentsoperations.DelegateCLIRequest(positional[2], input)}, nil
}

var delegateCommand = command{
	name: agentsoperations.DelegateCLIName,
	usage: `  agentctl delegate [--client ID] [--host HOST] [--kind KIND] [--idempotency-key KEY] RUN PARENT NAME TASK
                                         Create a worker under PARENT`,
	call:    delegateCall,
	options: delegateOptionDiscovery,
}

var delegateCodingCommand = command{
	name: agentsoperations.DelegateCodingCLIName,
	usage: `  agentctl delegate-coding [--client ID] [--host HOST] [--kind coding] [--idempotency-key KEY] RUN PARENT NAME TASK
                                         Create an isolated coding worker`,
	call:    delegateCall,
	options: delegateOptionDiscovery,
}

var delegateProtectedCommand = command{
	name: agentsoperations.ProtectedDelegateCLIName,
	usage: `  agentctl delegate-protected [--client ID] [--host HOST] [--kind KIND] [--idempotency-key KEY] RUN PARENT NAME TASK
                                         Request protected delegation`,
	options: delegateOptionDiscovery,
	call: func(args []string) (apiCall, error) {
		for _, arg := range args {
			if !utf8.ValidString(arg) {
				return apiCall{}, errors.New("protected delegation arguments must be valid UTF-8")
			}
		}
		options, values, err := delegateFlagSet(args[0])
		if err != nil {
			return apiCall{}, err
		}
		if err := options.Parse(args[1:]); err != nil {
			return apiCall{}, errInvalidArgs
		}
		positional := append([]string{args[0]}, options.Args()...)
		id, err := runID(positional)
		if err != nil {
			return apiCall{}, err
		}
		if len(positional) < 5 {
			return apiCall{}, errInvalidArgs
		}
		input := agentsoperations.DelegateCLIInput(positional[3], strings.Join(positional[4:], " "), values)
		request, err := agentsoperations.ProtectedDelegateBody(positional[2], input)
		if err != nil {
			return apiCall{}, err
		}
		refusal := agentsoperations.ProtectedDelegateRefusal()
		return apiCall{method: "POST", path: "/v1/runs/" + id + agentsoperations.ProtectedDelegateRouteSuffix, input: request, once: true, validateResponse: agentsoperations.ValidateProtectedDelegateResponse, refusal: &refusal}, nil
	},
}

var sessionCommand = command{
	name: "session",
	usage: `  agentctl session status WORKER            Read negotiated and usable provider capabilities
  agentctl session list WORKER [CURSOR]     Discover provider sessions in this worker's checkout
  agentctl session reattach WORKER GENERATION OPERATION_ID [--acknowledge-unknown]`,
	call: func(args []string) (apiCall, error) {
		if len(args) < 3 {
			return apiCall{}, errInvalidArgs
		}
		id, err := localapi.Segment(args[2])
		if err != nil {
			return apiCall{}, err
		}
		path := "/v1/workers/" + id
		switch args[1] {
		case "status":
			if len(args) == 3 {
				return apiCall{method: "GET", path: path + "/session"}, nil
			}
		case "list":
			switch len(args) {
			case 3:
				return apiCall{method: "GET", path: path + "/provider-sessions"}, nil
			case 4:
				return apiCall{method: "GET", path: path + "/provider-sessions?cursor=" + url.QueryEscape(args[3])}, nil
			}
		case "reattach":
			if len(args) != 5 && (len(args) != 6 || args[5] != "--acknowledge-unknown") {
				return apiCall{}, errInvalidArgs
			}
			generation, err := strconv.Atoi(args[3])
			if err != nil || generation <= 0 || strings.TrimSpace(args[4]) == "" {
				return apiCall{}, errInvalidArgs
			}
			return apiCall{method: "POST", path: path + "/reattach", input: map[string]any{
				"generation": generation, "idempotency_key": args[4],
				"acknowledge_delivery_unknown": len(args) == 6,
			}}, nil
		}
		return apiCall{}, errInvalidArgs
	},
}

var terminalCommand = command{
	name:  "terminal",
	usage: "  agentctl terminal observe WORKER       Watch a managed worker’s tmux terminal read-only",
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) != 3 || args[1] != "observe" {
			return errors.New("usage: agentctl terminal observe WORKER")
		}
		return observeTerminal(ctx, env.api, args[2])
	},
}

// workerCall maps the worker input and stop commands to their API calls.
func workerCall(args []string) (apiCall, error) {
	if len(args) < 2 {
		return apiCall{}, errInvalidArgs
	}
	id, err := localapi.Segment(args[1])
	if err != nil {
		return apiCall{}, err
	}
	path := "/v1/workers/" + id
	switch args[0] {
	case "interrupt", "stop-worker":
		if len(args) != 2 {
			return apiCall{}, errInvalidArgs
		}
		action := strings.TrimSuffix(args[0], "-worker")
		return apiCall{method: "POST", path: path + "/" + action, input: struct{}{}}, nil
	}
	if len(args) < 3 {
		return apiCall{}, errInvalidArgs
	}
	generation, err := strconv.Atoi(args[2])
	if err != nil || generation < 1 {
		return apiCall{}, errors.New("generation must be a positive integer from the worker's control state")
	}
	if args[0] == "follow-up" && len(args) >= 4 {
		return apiCall{method: "POST", path: path + "/messages", input: map[string]any{"generation": generation, "text": strings.Join(args[3:], " ")}}, nil
	}
	if args[0] != "follow-up" && len(args) == 3 {
		return apiCall{method: "POST", path: path + "/control", input: map[string]any{"generation": generation, "held": args[0] == "take"}}, nil
	}
	return apiCall{}, errInvalidArgs
}

var takeCommand = command{
	name:  "take",
	usage: "  agentctl take WORKER GENERATION        Acquire worker input for the developer",
	call:  workerCall,
}

var handBackCommand = command{
	name:  "hand-back",
	usage: "  agentctl hand-back WORKER GENERATION   Return worker input to its coordinator",
	call:  workerCall,
}

var followUpCommand = command{
	name:  "follow-up",
	usage: "  agentctl follow-up WORKER GEN TEXT     Send a follow-up while holding worker input",
	call:  workerCall,
}

var interruptCommand = command{
	name:  "interrupt",
	usage: "  agentctl interrupt WORKER              Interrupt a single worker's active turn",
	call:  workerCall,
}

var stopWorkerCommand = command{
	name:  "stop-worker",
	usage: "  agentctl stop-worker WORKER            Stop one managed worker",
	call:  workerCall,
}

// The processes the launcher starts through agentctl. They have no usage line.

var appServerCommand = command{
	name: "app-server",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("unexpected managed Codex startup arguments")
		}
		return provider.RunCodexBridge(ctx, os.Stdin, os.Stdout)
	},
}

var runnerCommand = command{
	name: "runner",
	run: func(_ context.Context, _ commandEnv, args []string) error {
		if len(args) != 2 {
			return errors.New("runner needs a job file")
		}
		return provider.Runner(args[1])
	},
}

var runnerHistoryCommand = command{
	name: "runner-history",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("runner-history takes its request on stdin")
		}
		return provider.RunSSHHistory(ctx, os.Stdin, os.Stdout)
	},
}

var persistentACPCommand = command{
	name: "persistent-acp",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		return provider.RunPersistentACP(ctx, args[1:], os.Stdin, os.Stdout)
	},
}
