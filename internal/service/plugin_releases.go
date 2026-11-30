package service

import (
	"errors"
	"net/http"

	"agentcommander/internal/linear"
	"agentcommander/internal/plugins"
)

// releaseInstallOptions keeps a release from claiming a compiled tool's ID,
// as agentctl plugin install does.
func releaseInstallOptions() plugins.InstallOptions {
	return plugins.InstallOptions{Reserved: []string{linear.IssueReadID}}
}

// registerReleases adds the owner routes the install consent sheet uses:
// stage a GitHub release, list what is staged, consent to or discard it, and
// roll an installed plugin back to its previous version. Staging runs gh and
// never runs the plugin; only consent installs it, which starts the plugin
// once to read its tools.
func (p *pluginRoutes) registerReleases(mux *routeMux) {
	mux.handle("POST /v1/plugins/releases", ownerOnly, p.reportErrors(p.stageRelease))
	mux.handle("GET /v1/plugins/staged", ownerOnly, p.reportErrors(p.listStaged))
	mux.handle("POST /v1/plugins/staged/{id}/consent", ownerOnly, p.reportErrors(p.consentStaged))
	mux.handle("POST /v1/plugins/staged/{id}/discard", ownerOnly, p.reportErrors(p.discardStaged))
	mux.handle("POST /v1/plugins/{id}/rollback", ownerOnly, p.reportErrors(p.rollback))
	p.registerUpdates(mux)
}

// StagedList is the body of GET /v1/plugins/staged.
type StagedList struct {
	Staged []plugins.StagedView `json:"staged"`
}

func (p *pluginRoutes) stageRelease(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
	}
	if err := decodePluginBody(r, &body); err != nil {
		return err
	}
	source := body.Repository
	if body.Tag != "" {
		source += "@" + body.Tag
	}
	ref, err := plugins.ParseReleaseRef(source)
	if err != nil {
		return bad(err.Error())
	}
	// Staging writes only the staging area, so it does not hold the lock
	// that grant changes wait on while gh downloads.
	view, err := plugins.StageRelease(r.Context(), p.stateDir, ref, plugins.ReleaseOptions{GitHub: p.github})
	p.noticesChanged()
	if err != nil {
		return bad(err.Error())
	}
	writeHarnessJSON(w, view)
	return nil
}

func (p *pluginRoutes) listStaged(w http.ResponseWriter, _ *http.Request) error {
	staged, err := plugins.Staged(p.stateDir)
	if err != nil {
		return &apiError{http.StatusServiceUnavailable, "read staged releases: " + err.Error()}
	}
	writeHarnessJSON(w, StagedList{Staged: staged})
	return nil
}

func (p *pluginRoutes) consentStaged(w http.ResponseWriter, r *http.Request) error {
	var body plugins.ConsentRequest
	if err := decodePluginBody(r, &body); err != nil {
		return err
	}
	if body.KeyFingerprint == "" || body.Digest == "" {
		return bad(`consent needs {"key_fingerprint": string, "digest": string} as GET /v1/plugins/staged showed them`)
	}
	p.mu.Lock()
	_, err := plugins.ConsentRelease(r.Context(), p.stateDir, r.PathValue("id"), body, releaseInstallOptions())
	p.mu.Unlock()
	p.noticesChanged()
	if errors.Is(err, plugins.ErrNotStaged) {
		return missing("staged release")
	}
	if err != nil {
		return bad(err.Error())
	}
	p.sync()
	return p.respond(w)
}

func (p *pluginRoutes) discardStaged(w http.ResponseWriter, r *http.Request) error {
	p.mu.Lock()
	err := plugins.DiscardStaged(p.stateDir, r.PathValue("id"))
	p.mu.Unlock()
	p.noticesChanged()
	if errors.Is(err, plugins.ErrNotStaged) {
		return missing("staged release")
	}
	if err != nil {
		return bad(err.Error())
	}
	return p.listStaged(w, r)
}

func (p *pluginRoutes) rollback(w http.ResponseWriter, r *http.Request) error {
	p.mu.Lock()
	_, err := plugins.Rollback(p.stateDir, r.PathValue("id"))
	p.mu.Unlock()
	p.noticesChanged()
	switch {
	case errors.Is(err, plugins.ErrNotInstalled):
		return missing("plugin")
	case errors.Is(err, plugins.ErrNoPrevious):
		return conflict(err.Error())
	case err != nil:
		return bad(err.Error())
	}
	p.sync()
	return p.respond(w)
}
