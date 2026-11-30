package pluginfixture

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// ServeCalls is a hand-written plugin for the tests of calls between
// plugins. It answers agentcommander/plugins/handle for methods named
// <id>.<verb>:
//
//   - echo returns the call, caller, depth and params the host sent.
//   - bounce calls the first of params.targets that is not its own method
//     through the host, passing its own call ID as the parent, and returns
//     that reply as "inner".
//   - fresh does the same without the parent.
//   - big returns a 20 KiB string.
//   - slow answers after ten seconds.
//   - fail answers with a JSON-RPC error.
//   - extensions calls agentcommander/extensions/list and returns it.
func ServeCalls() {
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
	var pendingMu sync.Mutex
	pending := map[string]chan map[string]any{}
	next := 0
	// ask sends one request to the host and waits for its reply.
	ask := func(method string, params any) map[string]any {
		pendingMu.Lock()
		next++
		id := fmt.Sprintf("fixture-%d", next)
		reply := make(chan map[string]any, 1)
		pending[id] = reply
		pendingMu.Unlock()
		send(map[string]any{"id": id, "method": method, "params": params})
		select {
		case r := <-reply:
			delete(r, "jsonrpc")
			delete(r, "id")
			return r
		case <-time.After(20 * time.Second):
			return map[string]any{"error": "no reply"}
		}
	}
	handle := func(method string, params map[string]any) (any, error) {
		switch method {
		case "initialize":
			return map[string]any{"protocolVersion": params["protocolVersion"], "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "calls", "version": "1"}}, nil
		case "tools/list":
			return map[string]any{"tools": []any{}}, nil
		case "ping":
			return map[string]any{}, nil
		case "agentcommander/plugins/handle":
			name, _ := params["method"].(string)
			verb := name[strings.LastIndex(name, ".")+1:]
			inner, _ := params["params"].(map[string]any)
			switch verb {
			case "echo":
				return map[string]any{"call": params["call"], "caller": params["caller"], "depth": params["depth"], "params": params["params"]}, nil
			case "bounce", "fresh":
				var target string
				targets, _ := inner["targets"].([]any)
				for _, t := range targets {
					if s, _ := t.(string); !strings.HasPrefix(s, os.Getenv("AGENT_COMMANDER_PLUGIN_ID")+".") {
						target = s
						break
					}
				}
				request := map[string]any{"method": target, "params": inner}
				if verb == "bounce" {
					request["parent"] = params["call"]
				}
				return map[string]any{"depth": params["depth"], "inner": ask("agentcommander/plugins/call", request)}, nil
			case "big":
				return map[string]any{"text": strings.Repeat("x", 20<<10)}, nil
			case "slow":
				time.Sleep(10 * time.Second)
				return map[string]any{}, nil
			case "extensions":
				return ask("agentcommander/extensions/list", map[string]any{}), nil
			}
			return nil, fmt.Errorf("no such method %s", name)
		}
		return nil, fmt.Errorf("method not found: %s", method)
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 4<<20)
	for scanner.Scan() {
		var msg map[string]any
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			continue
		}
		id, hasID := msg["id"]
		method, _ := msg["method"].(string)
		if method == "" {
			key, _ := id.(string)
			pendingMu.Lock()
			reply := pending[key]
			delete(pending, key)
			pendingMu.Unlock()
			if reply != nil {
				reply <- msg
			}
			continue
		}
		if !hasID {
			continue
		}
		params, _ := msg["params"].(map[string]any)
		go func() {
			result, err := handle(method, params)
			if err != nil {
				send(map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
				return
			}
			send(map[string]any{"id": id, "result": result})
		}()
	}
}
