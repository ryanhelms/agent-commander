package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectOpenPathUTF8Memory(t *testing.T) {
	invalid := string([]byte{'/', 'p', '-', 0xff})
	if call, err := projectCommand.call([]string{"project", "open", invalid}); err == nil || call.path != "" || strings.Contains(err.Error(), invalid) {
		t.Fatalf("invalid path was not refused before dispatch: call=%+v err=%v", call, err)
	}
	const path = "/synthetic/p-\ufffd"
	call, err := projectCommand.call([]string{"project", "open", path})
	if err != nil || call.method != "POST" || call.path != "/v1/projects" {
		t.Fatalf("valid path was refused: %+v %v", call, err)
	}
	body, err := json.Marshal(call.input)
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(body, &input); err != nil || input.Path != path {
		t.Fatalf("path changed during JSON encoding: %q %v", input.Path, err)
	}
}
