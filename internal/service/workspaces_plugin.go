package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"agentcommander/internal/buildinfo"
	"agentcommander/internal/contributions"
	"agentcommander/internal/pluginstate"
	"agentcommander/internal/workspaceoperations"
	pluginapi "agentcommander/plugin-api"
)

// LocalWorkspace is the owner-local workspace that contains projects migrated
// from the directory-based project catalog. Shared workspace policy remains
// owned by the relay until that data is migrated.
type LocalWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type workspacesState struct {
	Personal       *LocalWorkspace
	WorkspaceRoots map[string]map[string]string
	ProjectRoots   map[string]map[string]string
	section        *pluginstate.Handle
}

const workspaceSectionID = "commander.workspaces.catalog"

type workspaceDocument struct {
	Personal       *LocalWorkspace              `json:"personal_workspace"`
	WorkspaceRoots map[string]map[string]string `json:"workspace_roots,omitempty"`
	ProjectRoots   map[string]map[string]string `json:"project_roots,omitempty"`
}

// workspaceSection declares the one schema used by startup and read-only
// validation of a workspace section document.
func workspaceSection() pluginstate.Section {
	return pluginstate.Section{StateSection: pluginapi.StateSection{
		ID: workspaceSectionID, Version: 1, Scope: pluginapi.StateSectionScopeDevice,
		Schema: json.RawMessage(`{"type":"object","required":["personal_workspace"],"properties":{"personal_workspace":{"type":"object","required":["id","name"],"properties":{"id":{"type":"string","minLength":1},"name":{"type":"string","minLength":1}},"additionalProperties":false},"workspace_roots":{"type":"object","additionalProperties":{"type":"object","additionalProperties":{"type":"string"}}},"project_roots":{"type":"object","additionalProperties":{"type":"object","additionalProperties":{"type":"string"}}}},"additionalProperties":false}`),
	}}
}

// startWorkspaces imports the prototype fields once. The versioned section is
// authoritative after its first successful write, including across downgrades.
func (s *service) startWorkspaces() error {
	section, err := s.registerStateSection("commander.workspaces", workspaceSection())
	if err != nil {
		return err
	}
	state := stateOwner[workspacesState](&s.state)
	state.section = section
	value, err := section.Get("")
	if err != nil {
		return err
	}
	if value == nil {
		personal := state.Personal
		if personal == nil {
			personal = &LocalWorkspace{ID: randomID("ws-"), Name: "Personal"}
		}
		document := workspaceDocument{Personal: personal, WorkspaceRoots: state.WorkspaceRoots, ProjectRoots: state.ProjectRoots}
		value, err = json.Marshal(document)
		if err != nil {
			return err
		}
		if err := section.Set("", value); err != nil {
			return fmt.Errorf("persist personal workspace: %w", err)
		}
	}
	var document workspaceDocument
	if err := json.Unmarshal(value, &document); err != nil {
		return err
	}
	state.Personal, state.WorkspaceRoots, state.ProjectRoots = document.Personal, document.WorkspaceRoots, document.ProjectRoots
	return nil
}

// updateRoots commits only the section. A failed state.json write cannot undo
// this operation, so callers do not mark it as a core state mutation.
func (s *service) updateRoots(project bool, id, host, root string) error {
	state := stateOwner[workspacesState](&s.state)
	if state.section == nil {
		return fmt.Errorf("workspace state section is unavailable")
	}
	var document workspaceDocument
	err := state.section.Update("", func(current json.RawMessage) (json.RawMessage, error) {
		if err := json.Unmarshal(current, &document); err != nil {
			return nil, err
		}
		if project {
			setRoot(&document.ProjectRoots, id, host, root)
		} else {
			setRoot(&document.WorkspaceRoots, id, host, root)
		}
		return json.Marshal(document)
	})
	if err != nil {
		return err
	}
	state.Personal, state.WorkspaceRoots, state.ProjectRoots = document.Personal, document.WorkspaceRoots, document.ProjectRoots
	s.notifyConsole()
	return nil
}

func (s *service) registerWorkspacesState() {
	state := &workspacesState{}
	registerStateOwner(&s.state, state)
	bindStateField(&s.state, "personal_workspace", &state.Personal, nil, func(w *LocalWorkspace) bool { return w != nil })
	bindStateField(&s.state, "workspace_roots", &state.WorkspaceRoots, nil, hasStateEntries)
	bindStateField(&s.state, "project_roots", &state.ProjectRoots, nil, hasStateEntries)
}

func (s *service) ensurePersonalWorkspace() *LocalWorkspace {
	state := stateOwner[workspacesState](&s.state)
	if state.Personal == nil {
		state.Personal = &LocalWorkspace{ID: randomID("ws-"), Name: "Personal"}
	}
	return state.Personal
}

func (s *service) registerWorkspaceRoutes(mux *routeMux, operations *operationRoutes) {
	mux.handle("GET /v1/workspaces", ownerOnly, s.handle(s.listLocalWorkspaces))
	owner := contributions.Owner{ID: workspacesPluginID, Version: buildinfo.Current(), System: true}
	operations.handle(mux, owner, workspaceoperations.WorkspaceRootGetID, workspaceoperations.RootVersion, workspaceoperations.WorkspaceRootGetRoute, ownerOnly, s.handle(s.workspaceRoot))
	operations.handle(mux, owner, workspaceoperations.WorkspaceRootSetID, workspaceoperations.RootVersion, workspaceoperations.WorkspaceRootSetRoute, ownerOnly, s.handle(s.setWorkspaceRoot))
	operations.handle(mux, owner, workspaceoperations.ProjectRootGetID, workspaceoperations.RootVersion, workspaceoperations.ProjectRootGetRoute, ownerOnly, s.handle(s.projectRoot))
	operations.handle(mux, owner, workspaceoperations.ProjectRootSetID, workspaceoperations.RootVersion, workspaceoperations.ProjectRootSetRoute, ownerOnly, s.handle(s.setProjectRoot))
}

func (s *service) listLocalWorkspaces(_ *http.Request, _ string) (outcome, error) {
	workspaces := []*LocalWorkspace{}
	if personal := stateOwner[workspacesState](&s.state).Personal; personal != nil {
		workspaces = append(workspaces, personal)
	}
	return read(map[string][]*LocalWorkspace{"workspaces": workspaces}), nil
}

// Roots are location preferences for a host. They do not grant access to any path.
type workingRoot struct {
	Host           string `json:"host"`
	ConfiguredRoot string `json:"configured_root"`
	ResolvedRoot   string `json:"resolved_root"`
	Source         string `json:"source"`
	Resolved       bool   `json:"resolved"`
}

var workingRootHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)

func rootHost(r *http.Request) (string, error) {
	host := r.PathValue("host")
	if !workingRootHost.MatchString(host) {
		return "", bad("invalid host")
	}
	return host, nil
}

func rootInput(r *http.Request, absolute bool) (string, error) {
	var in struct {
		Root *string `json:"root"`
	}
	if err := decode(r, &in); err != nil {
		return "", err
	}
	if in.Root == nil || strings.ContainsRune(*in.Root, 0) {
		return "", bad("provide a root, or an empty string to clear it")
	}
	if *in.Root == "" {
		return "", nil
	}
	if strings.TrimSpace(*in.Root) == "" {
		return "", bad("root cannot be blank")
	}
	root := filepath.Clean(*in.Root)
	if absolute && !filepath.IsAbs(root) {
		return "", bad("workspace root must be absolute")
	}
	if !filepath.IsAbs(root) && (root == ".." || strings.HasPrefix(root, ".."+string(filepath.Separator))) {
		return "", bad("project root cannot escape the workspace root")
	}
	return root, nil
}

func (s *service) localWorkspace(id string) (*LocalWorkspace, error) {
	workspace := stateOwner[workspacesState](&s.state).Personal
	if workspace == nil || workspace.ID != id {
		return nil, missing("workspace")
	}
	return workspace, nil
}

func setRoot(roots *map[string]map[string]string, id, host, root string) {
	if root == "" {
		delete((*roots)[id], host)
		if len((*roots)[id]) == 0 {
			delete(*roots, id)
		}
		return
	}
	if *roots == nil {
		*roots = make(map[string]map[string]string)
	}
	if (*roots)[id] == nil {
		(*roots)[id] = make(map[string]string)
	}
	(*roots)[id][host] = root
}

func (s *service) workspaceRoot(r *http.Request, _ string) (outcome, error) {
	workspace, err := s.localWorkspace(r.PathValue("workspace"))
	if err != nil {
		return outcome{}, err
	}
	host, err := rootHost(r)
	if err != nil {
		return outcome{}, err
	}
	root := stateOwner[workspacesState](&s.state).WorkspaceRoots[workspace.ID][host]
	return read(workingRoot{Host: host, ConfiguredRoot: root, ResolvedRoot: root, Source: "workspace", Resolved: root != ""}), nil
}

func (s *service) setWorkspaceRoot(r *http.Request, actor string) (outcome, error) {
	workspace, err := s.localWorkspace(r.PathValue("workspace"))
	if err != nil {
		return outcome{}, err
	}
	host, err := rootHost(r)
	if err != nil {
		return outcome{}, err
	}
	root, err := rootInput(r, true)
	if err != nil {
		return outcome{}, err
	}
	if err := s.updateRoots(false, workspace.ID, host, root); err != nil {
		return outcome{}, err
	}
	result, err := s.workspaceRoot(r, actor)
	if err != nil {
		return outcome{}, err
	}
	return result, nil
}

func (s *service) projectRoot(r *http.Request, _ string) (outcome, error) {
	project := s.projectByID(r.PathValue("project"))
	if project == nil {
		return outcome{}, missing("project")
	}
	if _, err := s.localWorkspace(project.WorkspaceID); err != nil {
		return outcome{}, err
	}
	host, err := rootHost(r)
	if err != nil {
		return outcome{}, err
	}
	state := stateOwner[workspacesState](&s.state)
	workspaceRoot := state.WorkspaceRoots[project.WorkspaceID][host]
	override := state.ProjectRoots[project.ID][host]
	result := workingRoot{Host: host, ConfiguredRoot: override, ResolvedRoot: workspaceRoot, Source: "inherited"}
	if override != "" {
		result.Source = "overridden"
		if filepath.IsAbs(override) {
			result.ResolvedRoot = override
		} else if workspaceRoot != "" {
			result.ResolvedRoot = filepath.Join(workspaceRoot, override)
		} else {
			result.ResolvedRoot = ""
		}
	}
	result.Resolved = result.ResolvedRoot != ""
	return read(result), nil
}

func (s *service) setProjectRoot(r *http.Request, actor string) (outcome, error) {
	project := s.projectByID(r.PathValue("project"))
	if project == nil {
		return outcome{}, missing("project")
	}
	if _, err := s.localWorkspace(project.WorkspaceID); err != nil {
		return outcome{}, err
	}
	host, err := rootHost(r)
	if err != nil {
		return outcome{}, err
	}
	root, err := rootInput(r, false)
	if err != nil {
		return outcome{}, err
	}
	if err := s.updateRoots(true, project.ID, host, root); err != nil {
		return outcome{}, err
	}
	result, err := s.projectRoot(r, actor)
	if err != nil {
		return outcome{}, err
	}
	return result, nil
}
