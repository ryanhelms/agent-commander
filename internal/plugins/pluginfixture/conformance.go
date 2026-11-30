package pluginfixture

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// BreakVariable names the environment variable that picks how
// ServeConformance breaks the contract. Empty serves a conforming plugin.
const BreakVariable = "PLUGIN_FIXTURE_BREAK"

// The ways ServeConformance breaks the contract, one per conformance check.
const (
	BreakHandshake    = "handshake"    // lists none of its tools
	BreakVersion      = "version"      // advertises contract api "2"
	BreakDeadlines    = "deadlines"    // renders after two seconds
	BreakCancellation = "cancellation" // exits on notifications/cancelled
	BreakShutdown     = "shutdown"     // keeps running after stdin closes
	BreakLimits       = "limits"       // sends a 70 KiB update on page/open
	BreakCapabilities = "capabilities" // updates an undeclared source and calls an unknown host method
)

var conformingVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// ServeConformance is a hand-written page plugin for the conformance suite's
// tests. It serves the tool echo and the page <id>.broker with the sources
// <id>.messages and <id>.figures, and breaks the one rule BreakVariable names.
func ServeConformance() {
	id, mode := os.Getenv("AGENT_COMMANDER_PLUGIN_ID"), os.Getenv(BreakVariable)
	out := bufio.NewWriter(os.Stdout)
	var mu sync.Mutex
	send := func(m map[string]any) {
		m["jsonrpc"] = "2.0"
		raw, _ := json.Marshal(m)
		mu.Lock()
		defer mu.Unlock()
		out.Write(append(raw, '\n'))
		out.Flush()
	}
	notify := func(method string, params any) { send(map[string]any{"method": method, "params": params}) }
	items := func(n int, detail string) map[string]any {
		list := []any{}
		for i := range n {
			list = append(list, map[string]any{"id": fmt.Sprintf("m%d", i+1), "title": fmt.Sprintf("topic/%d", i+1), "detail": detail})
		}
		return map[string]any{"items": list}
	}
	count := 1
	handle := func(method string, params map[string]any) (any, error) {
		switch method {
		case "initialize":
			version, _ := params["protocolVersion"].(string)
			if !slices.Contains(conformingVersions, version) {
				version = conformingVersions[0]
			}
			api := "1"
			if mode == BreakVersion {
				api = "2"
			}
			return map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}, "experimental": map[string]any{"agentcommander": map[string]any{"api": api}}},
				"serverInfo":      map[string]any{"name": id, "version": "1.0.0"},
			}, nil
		case "ping":
			return map[string]any{}, nil
		case "tools/list":
			tools := []any{map[string]any{"name": "echo", "description": "Echo text.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}}}
			if mode == BreakHandshake {
				tools = []any{}
			}
			return map[string]any{"tools": tools}, nil
		case "agentcommander/page/render":
			if mode == BreakDeadlines {
				time.Sleep(2 * time.Second)
			}
			messages := 1
			if mode != BreakDeadlines {
				messages = count
			}
			return map[string]any{
				"tree": map[string]any{"title": "Broker", "nodes": []any{
					map[string]any{"kind": "page_header", "title": "Broker",
						"actions": []any{map[string]any{"label": "Add", "command": id + ".add"}}},
					map[string]any{"kind": "fact_column", "source": id + ".figures"},
					map[string]any{"kind": "live_list", "source": id + ".messages", "command": id + ".select", "empty": "Waiting for messages"},
				}},
				"data": map[string]any{id + ".figures": map[string]any{"facts": []any{map[string]any{"label": "Messages", "value": fmt.Sprint(messages)}}}},
			}, nil
		case "agentcommander/page/open":
			detail := ""
			if mode == BreakLimits {
				detail = strings.Repeat("x", 70<<10)
			}
			notify("agentcommander/page/data", map[string]any{"source": id + ".messages", "value": items(count, detail)})
			if mode == BreakCapabilities {
				notify("agentcommander/page/data", map[string]any{"source": id + ".undeclared", "value": items(1, "")})
				send(map[string]any{"id": "fixture-extensions", "method": "agentcommander/extensions/list", "params": map[string]any{}})
			}
			return nil, nil
		case "agentcommander/page/close":
			return nil, nil
		case "agentcommander/page/command":
			switch params["command"] {
			case id + ".add":
				count++
				notify("agentcommander/page/data", map[string]any{"source": id + ".messages", "value": items(count, "")})
				return map[string]any{"count": count}, nil
			case id + ".select":
				args, _ := params["args"].(map[string]any)
				return map[string]any{"selected": args["id"]}, nil
			}
			return nil, fmt.Errorf("unknown command %v", params["command"])
		case "notifications/cancelled":
			if mode == BreakCancellation {
				os.Exit(3)
			}
			return nil, nil
		}
		return nil, fmt.Errorf("method not found: %s", method)
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	for scanner.Scan() {
		var m message
		if json.Unmarshal(scanner.Bytes(), &m) != nil || m.Method == "" {
			continue
		}
		var params map[string]any
		_ = json.Unmarshal(m.Params, &params)
		reply := func() {
			result, err := handle(m.Method, params)
			switch {
			case m.ID == nil:
			case err != nil:
				code := -32602
				if strings.HasPrefix(err.Error(), "method not found") {
					code = -32601
				}
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": code, "message": err.Error()}})
			default:
				send(map[string]any{"id": m.ID, "result": result})
			}
		}
		if mode == BreakDeadlines && m.Method == "agentcommander/page/render" {
			// The slow render must not hold up the rest of the conversation.
			go reply()
		} else {
			reply()
		}
	}
	if mode == BreakShutdown {
		time.Sleep(time.Hour)
	}
}
