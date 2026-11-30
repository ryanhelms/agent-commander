// Package pluginfixture is a page plugin for tests: a hand-written JSON-RPC
// loop over stdio, with no MCP SDK, so the tests exercise the wire format
// itself. Test binaries run it in place of their tests (see ServePages).
//
// The plugin's ID comes from AGENT_COMMANDER_PLUGIN_ID. It serves one page,
// <id>.broker, which declares the sources <id>.messages and <id>.figures.
// Its commands let a test drive it:
//
//   - <id>.push {"count", "bytes", "source"}: sends count page/data
//     notifications before it answers, each carrying a detail of bytes bytes.
//   - <id>.changed: sends page/changed for the page.
//   - <id>.ask {"method"}: sends the host a request and keeps the reply.
//   - <id>.status: the open pages, the host's contract API and the last reply.
//   - <id>.select {"id"}: answers {"selected": id}.
//
// It answers agentcommander/route/request for any route with {"request":
// params, "events": topics}, where topics lists every agentcommander/event
// it has received, in order, and each agentcommander/hook/observed as
// hook:<operation>:<outcome>. It answers agentcommander/hook/check as hook
// describes.
package pluginfixture

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type fixture struct {
	id      string
	out     *bufio.Writer
	open    []string
	hostAPI any
	asked   json.RawMessage
	events  []string
}

// ServePages answers on stdin and stdout until stdin closes.
func ServePages() { Serve(os.Stdin, os.Stdout, os.Getenv("AGENT_COMMANDER_PLUGIN_ID")) }

// Serve runs the fixture for plugin id over in and out.
func Serve(in io.Reader, out io.Writer, id string) {
	f := &fixture{id: id, out: bufio.NewWriter(out)}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	for scanner.Scan() {
		var m message
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" {
			if string(m.ID) == `"fixture-ask"` {
				f.asked = scanner.Bytes()
				f.asked = append([]byte(nil), f.asked...)
			}
			continue
		}
		result, err := f.handle(m)
		if m.ID == nil {
			continue
		}
		if err != nil {
			f.send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32602, "message": err.Error()}})
		} else {
			f.send(map[string]any{"id": m.ID, "result": result})
		}
	}
}

func (f *fixture) send(m map[string]any) {
	m["jsonrpc"] = "2.0"
	raw, _ := json.Marshal(m)
	f.out.Write(append(raw, '\n'))
	f.out.Flush()
}

func (f *fixture) notify(method string, params any) {
	f.send(map[string]any{"method": method, "params": params})
}

func (f *fixture) handle(m message) (any, error) {
	var params map[string]any
	_ = json.Unmarshal(m.Params, &params)
	page, _ := params["page"].(string)
	switch m.Method {
	case "initialize":
		capabilities, _ := params["capabilities"].(map[string]any)
		experimental, _ := capabilities["experimental"].(map[string]any)
		if contract, ok := experimental["agentcommander"].(map[string]any); ok {
			f.hostAPI = contract["api"]
		}
		return map[string]any{
			"protocolVersion": params["protocolVersion"],
			"capabilities":    map[string]any{"tools": map[string]any{}, "experimental": map[string]any{"agentcommander": map[string]any{"api": "1"}}},
			"serverInfo":      map[string]any{"name": f.id, "version": "1.0.0"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{}}, nil
	case "agentcommander/page/render":
		if page != f.id+".broker" {
			return nil, fmt.Errorf("no page %s", page)
		}
		return f.render(), nil
	case "agentcommander/page/open":
		if !slices.Contains(f.open, page) {
			f.open = append(f.open, page)
		}
		return nil, nil
	case "agentcommander/page/close":
		f.open = slices.DeleteFunc(f.open, func(p string) bool { return p == page })
		return nil, nil
	case "agentcommander/page/command":
		args, _ := params["args"].(map[string]any)
		return f.command(page, params["command"].(string), args)
	case "agentcommander/event":
		topic, _ := params["topic"].(string)
		f.events = append(f.events, topic)
		return nil, nil
	case "agentcommander/route/request":
		return map[string]any{"request": params, "events": append([]string{}, f.events...)}, nil
	case "agentcommander/hook/check":
		return f.hook(params)
	case "agentcommander/hook/observed":
		operation, _ := params["operation"].(string)
		outcome, _ := params["outcome"].(string)
		f.events = append(f.events, "hook:"+operation+":"+outcome)
		return nil, nil
	}
	return nil, fmt.Errorf("method not found: %s", m.Method)
}

// hook answers agentcommander/hook/check by the hook ID's last segment:
// allow, block (with a reason naming the operation), slow (answers after
// two seconds), crash (exits) or garbled (an answer outside the contract).
func (f *fixture) hook(params map[string]any) (any, error) {
	id, _ := params["hook"].(string)
	operation, _ := params["operation"].(string)
	switch id[strings.LastIndex(id, ".")+1:] {
	case "block":
		return map[string]any{"decision": "block", "reason": "fixture policy refuses " + operation}, nil
	case "slow":
		time.Sleep(2 * time.Second)
		return map[string]any{"decision": "allow"}, nil
	case "crash":
		os.Exit(3)
	case "garbled":
		return map[string]any{"decision": "block"}, nil
	}
	return map[string]any{"decision": "allow"}, nil
}

func (f *fixture) render() map[string]any {
	return map[string]any{
		"tree": map[string]any{"title": "Broker", "nodes": []any{
			map[string]any{"kind": "page_header", "kicker": "Fixture", "title": "Broker",
				"actions": []any{map[string]any{"label": "Push", "command": f.id + ".push", "args": map[string]any{"count": 1}}}},
			map[string]any{"kind": "fact_column", "source": f.id + ".figures"},
			map[string]any{"kind": "live_list", "source": f.id + ".messages", "command": f.id + ".select", "empty": "Waiting for messages"},
			map[string]any{"kind": "aside", "title": "Controls", "children": []any{
				map[string]any{"kind": "setting_row", "title": "Changed", "detail": "Ask the host to read the page again.",
					"control": map[string]any{"type": "button", "command": f.id + ".changed", "label": "Changed"}},
				map[string]any{"kind": "setting_row", "title": "Status", "detail": "Report what the plugin knows.",
					"control": map[string]any{"type": "button", "command": f.id + ".status", "label": "Status"}},
				map[string]any{"kind": "setting_row", "title": "Ask", "detail": "Call the host.",
					"control": map[string]any{"type": "button", "command": f.id + ".ask", "label": "Ask"}},
			}},
		}},
		"data": map[string]any{f.id + ".figures": map[string]any{"facts": []any{map[string]any{"label": "Messages", "value": "0"}}}},
	}
}

func (f *fixture) command(page, command string, args map[string]any) (any, error) {
	switch strings.TrimPrefix(command, f.id+".") {
	case "push":
		count, _ := args["count"].(float64)
		size, _ := args["bytes"].(float64)
		source, _ := args["source"].(string)
		if source == "" {
			source = f.id + ".messages"
		}
		for i := range int(count) {
			f.notify("agentcommander/page/data", map[string]any{"source": source, "value": map[string]any{
				"items": []any{map[string]any{"id": fmt.Sprintf("m%d", i+1), "title": "topic/" + fmt.Sprint(i+1), "detail": strings.Repeat("x", int(size))}},
			}})
		}
		return map[string]any{"sent": int(count)}, nil
	case "changed":
		f.notify("agentcommander/page/changed", map[string]any{"page": page})
		return map[string]any{}, nil
	case "ask":
		method, _ := args["method"].(string)
		f.send(map[string]any{"id": "fixture-ask", "method": method, "params": map[string]any{"page": page}})
		return map[string]any{}, nil
	case "status":
		status := map[string]any{"open": append([]string{}, f.open...), "host_api": f.hostAPI}
		if f.asked != nil {
			status["asked"] = json.RawMessage(f.asked)
		}
		return status, nil
	case "select":
		return map[string]any{"selected": args["id"]}, nil
	}
	return nil, fmt.Errorf("unknown command %s", command)
}
