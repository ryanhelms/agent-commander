package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	pluginapi "agentcommander/plugin-api"
)

// CapabilityPanel is the capabilities.ui entry a plugin declares to show a
// web panel: static files from its package in the app's sandboxed web view.
const CapabilityPanel = "panel"

// MaxPanelFileBytes caps one file the host serves to a web panel.
const MaxPanelFileBytes = 4 << 20

// Errors the panel methods return, for the service to map to a status.
var (
	ErrNoPanel         = errors.New("the plugin contributes no web panel with this ID")
	ErrPanelCapability = errors.New(`the plugin does not hold the person's consent to capabilities.ui "panel"`)
	ErrNoPanelFile     = errors.New("the panel's package has no such file")
	ErrPanelCommand    = errors.New("the plugin declares no such command for its panel")
)

// panelPage finds a web panel of the record and checks the plugin declares
// capabilities.ui "panel" and the person consented to it.
func panelPage(record Record, id string) (pluginapi.Page, error) {
	var page pluginapi.Page
	found := false
	if record.Contributes != nil {
		for _, p := range record.Contributes.Pages {
			if p.ID == id && p.Kind == pluginapi.PageKindPanel {
				page, found = p, true
				break
			}
		}
	}
	if !found {
		return page, ErrNoPanel
	}
	if !record.principal().Holds(CapabilityPanel) ||
		!slices.Contains(record.Consented(), ConsentItem{Kind: ConsentUI, Value: CapabilityPanel}) {
		return page, ErrPanelCapability
	}
	return page, nil
}

// IsPanel reports whether the record contributes a web panel with this ID.
func (r Record) IsPanel(id string) bool {
	if r.Contributes == nil {
		return false
	}
	return slices.ContainsFunc(r.Contributes.Pages, func(p pluginapi.Page) bool {
		return p.ID == id && p.Kind == pluginapi.PageKindPanel
	})
}

// answersPanels reports whether the plugin's process answers a web panel's
// commands: it has a runtime, a panel, and a command sent to the plugin.
func (r Record) answersPanels() bool {
	if len(r.Command) == 0 || r.Contributes == nil {
		return false
	}
	hasPanel := slices.ContainsFunc(r.Contributes.Pages, func(p pluginapi.Page) bool { return p.Kind == pluginapi.PageKindPanel })
	return hasPanel && slices.ContainsFunc(r.Contributes.Commands, func(c pluginapi.Command) bool { return c.Opens == "" })
}

// panelCommand reports whether the record declares command as a
// contributes.commands entry whose press is sent to the plugin: one without
// opens. Install already requires the ID to start with the plugin's ID.
func (r Record) panelCommand(command string) bool {
	if r.Contributes == nil {
		return false
	}
	return slices.ContainsFunc(r.Contributes.Commands, func(c pluginapi.Command) bool {
		return c.ID == command && c.Opens == ""
	})
}

// PanelFile returns one file of a web panel's package, by its path inside
// the installed version's directory as unescaped segments. It serves only a
// regular file of at most MaxPanelFileBytes that resolves inside that
// directory, following no link out of it. Anything else is ErrNoPanelFile.
func (h *Host) PanelFile(record Record, id string, segments []string) ([]byte, error) {
	if _, err := panelPage(record, id); err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, ErrNoPanelFile
	}
	for _, s := range segments {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\\x00") {
			return nil, ErrNoPanelFile
		}
	}
	rel := path.Join(segments...)
	root, err := os.OpenRoot(record.Dir(h.stateDir))
	if err != nil {
		return nil, ErrNoPanelFile
	}
	defer root.Close()
	file, err := root.Open(rel)
	if err != nil {
		return nil, ErrNoPanelFile
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxPanelFileBytes {
		return nil, ErrNoPanelFile
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxPanelFileBytes+1))
	if err != nil || len(data) > MaxPanelFileBytes {
		return nil, ErrNoPanelFile
	}
	return data, nil
}

// PanelCommand sends a web panel's command to its own plugin with
// agentcommander/page/command, page set to the panel's ID, and returns the
// plugin's result. A panel has no tree, so the command must be one the
// plugin declares in contributes.commands without opens; args is a JSON
// object or empty. The device routes never call it: panels do not travel.
func (h *Host) PanelCommand(ctx context.Context, record Record, id, command string, args json.RawMessage) (json.RawMessage, error) {
	page, err := panelPage(record, id)
	if err != nil {
		return nil, err
	}
	if !record.panelCommand(command) {
		return nil, ErrPanelCommand
	}
	return h.press(ctx, record, page, command, args)
}
