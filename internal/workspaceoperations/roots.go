// Package workspaceoperations adapts workspace-owned operations to existing routes.
package workspaceoperations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"agentcommander/internal/localapi"
)

const (
	WorkspaceRootGetID    = "commander.workspaces.root.get"
	WorkspaceRootSetID    = "commander.workspaces.root.set"
	ProjectRootGetID      = "commander.workspaces.projects.root.get"
	ProjectRootSetID      = "commander.workspaces.projects.root.set"
	RootVersion           = 1
	WorkspaceRootGetRoute = "GET /v1/workspaces/{workspace}/roots/{host}"
	WorkspaceRootSetRoute = "POST /v1/workspaces/{workspace}/roots/{host}"
	ProjectRootGetRoute   = "GET /v1/projects/{project}/roots/{host}"
	ProjectRootSetRoute   = "POST /v1/projects/{project}/roots/{host}"
)

type RootResource string

const (
	Workspace RootResource = "workspaces"
	Project   RootResource = "projects"
)

// RootRequest constructs only one of the fixed root routes. A nil root selects
// GET; a non-nil root selects POST and an empty value explicitly clears it.
// Callers adapting structured SET input must reject an omitted or null root
// before calling this function, rather than treating it as GET or clear.
func RootRequest(resource RootResource, id, host string, root *string) (string, string, any, error) {
	if resource != Workspace && resource != Project {
		return "", "", nil, errors.New("invalid root resource")
	}
	id, err := localapi.Segment(id)
	if err != nil {
		return "", "", nil, err
	}
	host, err = localapi.Segment(host)
	if err != nil {
		return "", "", nil, err
	}
	path := "/v1/" + string(resource) + "/" + id + "/roots/" + host
	if root == nil {
		return http.MethodGet, path, nil, nil
	}
	if !utf8.ValidString(*root) {
		return "", "", nil, errors.New("root must contain valid UTF-8")
	}
	return http.MethodPost, path, map[string]string{"root": *root}, nil
}

// GetRoot and SetRoot send requests through the caller's existing client. The
// service enforces admission; these functions confer no owner authority.
func GetRoot(ctx context.Context, client *localapi.Client, resource RootResource, id, host string) (json.RawMessage, error) {
	if ctx == nil || client == nil {
		return nil, errors.New("root operation requires a context and client")
	}
	method, path, body, err := RootRequest(resource, id, host, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(ctx, method, path, body)
}

// SetRoot requires an explicit value; nil is rejected and "" clears a root.
// Cancellation does not prove that a dispatched update had no side effects.
func SetRoot(ctx context.Context, client *localapi.Client, resource RootResource, id, host string, root *string) (json.RawMessage, error) {
	if ctx == nil || client == nil {
		return nil, errors.New("root operation requires a context and client")
	}
	if root == nil {
		return nil, errors.New("root is required; use an empty string to clear it")
	}
	method, path, body, err := RootRequest(resource, id, host, root)
	if err != nil {
		return nil, err
	}
	return client.Do(ctx, method, path, body)
}

// RootDescriptors describes the four fixed operations, not an authority or
// executable dispatch mechanism. The routes remain owner-only and non-hosted.
func RootDescriptors() []json.RawMessage {
	result := json.RawMessage(`{"type":"object","required":["host","configured_root","resolved_root","source","resolved"],"additionalProperties":false,"properties":{"host":{"type":"string"},"configured_root":{"type":"string"},"resolved_root":{"type":"string"},"source":{"type":"string","enum":["workspace","inherited","overridden"]},"resolved":{"type":"boolean"}}}`)
	descriptors := []struct {
		id, target, action, description string
		set                             bool
	}{
		{WorkspaceRootGetID, "workspace_id", "workspace.root.read", "Read a workspace working root for a host.", false},
		{WorkspaceRootSetID, "workspace_id", "workspace.root.write", "Set or clear a workspace working root for a host.", true},
		{ProjectRootGetID, "project_id", "project.root.read", "Read the effective project working root for a host.", false},
		{ProjectRootSetID, "project_id", "project.root.write", "Set or clear a project working root for a host.", true},
	}
	out := make([]json.RawMessage, 0, len(descriptors))
	for _, d := range descriptors {
		required := []string{d.target, "host"}
		properties := map[string]any{d.target: map[string]any{"type": "string", "minLength": 1}, "host": map[string]any{"type": "string", "minLength": 1}}
		if d.set {
			required = append(required, "root")
			properties["root"] = map[string]any{"type": "string"}
		}
		entry, err := json.Marshal(map[string]any{"id": d.id, "version": RootVersion, "description": d.description, "input_schema": map[string]any{"type": "object", "required": required, "additionalProperties": false, "properties": properties}, "result_schema": result, "error_schema": map[string]any{"type": "object"}, "authority": map[string]any{"action": d.action}, "retry": "none", "progress": "none"})
		if err != nil {
			panic(err)
		}
		out = append(out, entry)
	}
	return out
}
