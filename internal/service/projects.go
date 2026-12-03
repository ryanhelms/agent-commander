package service

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"agentcommander.network/hostkit/argumentdigest"
)

// Project represents one directory on the service's host. Runs retain their
// launch paths even when several path spellings resolve to this directory.
type Project struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspace_id,omitempty"`
}

func existingProjectDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", bad("an absolute project path is required")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err == nil && utf8.ValidString(resolved) {
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			return resolved, nil
		}
	}
	return "", bad("project path must be an existing directory")
}

func (s *service) projectByID(id string) *Project {
	for _, p := range s.agentsState().Projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (s *service) ensureProject(path, name string) (*Project, bool) {
	for _, p := range s.agentsState().Projects {
		if p.Path == path {
			return p, false
		}
	}
	if name == "" {
		name = filepath.Base(path)
	}
	p := &Project{ID: randomID("p-"), Path: path, Name: name, WorkspaceID: s.ensurePersonalWorkspace().ID}
	s.agentsState().Projects = append(s.agentsState().Projects, p)
	return p, true
}

func (s *service) recoverProjects() bool {
	dirty := false
	for _, run := range s.agentsState().Runs {
		if run.ProjectID != "" || !filepath.IsAbs(run.Path) {
			continue
		}
		path, err := existingProjectDirectory(run.Path)
		if err != nil {
			path = filepath.Clean(run.Path)
		}
		p, _ := s.ensureProject(path, run.Project)
		run.ProjectID = p.ID
		dirty = true
	}
	for _, project := range s.agentsState().Projects {
		if project.WorkspaceID == "" {
			project.WorkspaceID = s.ensurePersonalWorkspace().ID
			dirty = true
		}
	}
	return dirty
}

func (s *service) listProjects(req *http.Request, actor string) (outcome, error) {
	projects := s.agentsState().Projects
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return outcome{}, bad("invalid project query")
	}
	if ids, present := query["workspace_id"]; present {
		if len(ids) != 1 || ids[0] == "" {
			return outcome{}, bad("provide one nonempty workspace_id")
		}
		if _, err := s.localWorkspace(ids[0]); err != nil {
			return outcome{}, err
		}
		projects = make([]*Project, 0)
		for _, project := range s.agentsState().Projects {
			if project.WorkspaceID == ids[0] {
				projects = append(projects, project)
			}
		}
	}
	if ids, present := query["workspace_id"]; present {
		return read(map[string]any{"projects": append([]*Project{}, projects...), "applied_filter": map[string]string{"workspace_id": ids[0]}}), nil
	}
	return read(map[string][]*Project{"projects": append([]*Project{}, projects...)}), nil
}

func (s *service) openProject(req *http.Request, actor string) (outcome, error) {
	raw, _ := req.Context().Value(bodyKey{}).([]byte)
	// Reject JSON that would change or collapse a path before the typed decoder
	// or the filesystem preparation observes it.
	if err := argumentdigest.ValidateNetworkObject(raw); err != nil {
		return outcome{}, bad("invalid project input")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return outcome{}, bad("invalid project input")
	}
	pathFields := 0
	for key := range fields {
		if strings.EqualFold(key, "path") {
			pathFields++
		}
	}
	if pathFields > 1 {
		return outcome{}, bad("invalid project input")
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := decode(req, &input); err != nil {
		return outcome{}, err
	}
	prepared, err := s.prepareLaunch(req.Context(), launchPrerequisites{path: input.Path, projectOnly: true})
	if err != nil {
		return outcome{}, err
	}
	if !utf8.ValidString(prepared.projectPath) {
		return outcome{}, bad("resolved project path is not valid UTF-8")
	}
	p, created := s.ensureProject(prepared.projectPath, "")
	if !created {
		return read(p), nil
	}
	return outcome{body: p, code: http.StatusCreated, mutated: true}, nil
}
