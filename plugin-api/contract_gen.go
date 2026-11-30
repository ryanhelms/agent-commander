// Code generated from plugin-api/*.schema.json by `make generate`. DO NOT EDIT.

package pluginapi

import (
	"encoding/json"
	"maps"
	"slices"
)

// ManifestV1: Mirrors internal/plugins/manifest.go. The host keeps reading it.
type ManifestV1 struct {
	Command        []string              `json:"command"`
	Contributes    ManifestV1Contributes `json:"contributes"`
	Description    string                `json:"description,omitempty"`
	EnvAllow       []string              `json:"env_allow,omitempty"`
	ID             string                `json:"id"`
	Name           string                `json:"name"`
	Schema         int                   `json:"schema"`
	SettingsSchema json.RawMessage       `json:"settings_schema,omitempty"`
	Version        string                `json:"version"`
}

type ManifestV1Contributes struct {
	Tools []Tool `json:"tools"`
}

type ManifestV2 struct {
	API             string                      `json:"api"`
	Capabilities    *ManifestV2Capabilities     `json:"capabilities,omitempty"`
	Contributes     *ManifestV2Contributes      `json:"contributes,omitempty"`
	Description     string                      `json:"description,omitempty"`
	ExtensionPoints []ManifestV2ExtensionPoints `json:"extension_points,omitempty"`
	ID              string                      `json:"id"`
	Methods         []ManifestV2Methods         `json:"methods,omitempty"`
	Name            string                      `json:"name"`
	Requires        *ManifestV2Requires         `json:"requires,omitempty"`
	Runtime         *ManifestV2Runtime          `json:"runtime,omitempty"`
	Schema          int                         `json:"schema"`
	SettingsSchema  json.RawMessage             `json:"settings_schema,omitempty"`
	Version         string                      `json:"version"`
}

// ManifestV2Capabilities: Shown for consent at install.
type ManifestV2Capabilities struct {
	Events  []string                   `json:"events,omitempty"`
	Network []string                   `json:"network,omitempty"`
	Observe []HookOperation            `json:"observe,omitempty"`
	UI      []ManifestV2CapabilitiesUI `json:"ui,omitempty"`
	Veto    []HookOperation            `json:"veto,omitempty"`
}

type HookOperation string

const (
	HookOperationRunStart HookOperation = "run.start"
	HookOperationToolCall HookOperation = "tool.call"
	HookOperationHandoff  HookOperation = "handoff"
	HookOperationCommit   HookOperation = "commit"
)

type ManifestV2CapabilitiesUI string

const (
	ManifestV2CapabilitiesUIPage  ManifestV2CapabilitiesUI = "page"
	ManifestV2CapabilitiesUIPanel ManifestV2CapabilitiesUI = "panel"
)

// ManifestV2Contributes: Kernel points by name. Any other dotted key is a plugin-defined point, which the host validates against its owner's schema.
type ManifestV2Contributes struct {
	Commands        []Command      `json:"commands,omitempty"`
	Events          []Event        `json:"events,omitempty"`
	HooksOperations []HookEntry    `json:"hooks.operations,omitempty"`
	Layouts         []Layout       `json:"layouts,omitempty"`
	NavGroups       []NavGroup     `json:"nav.groups,omitempty"`
	NavModes        []NavMode      `json:"nav.modes,omitempty"`
	NavPlaces       []NavPlace     `json:"nav.places,omitempty"`
	Pages           []Page         `json:"pages,omitempty"`
	Routes          []Route        `json:"routes,omitempty"`
	StateSections   []StateSection `json:"state.sections,omitempty"`
	Themes          []Theme        `json:"themes,omitempty"`
	Tools           []Tool         `json:"tools,omitempty"`
	// Extensions holds the plugin-defined points, by point ID.
	Extensions map[string][]json.RawMessage `json:"-"`
}

var manifestV2ContributesKeys = []string{"commands", "events", "hooks.operations", "layouts", "nav.groups", "nav.modes", "nav.places", "pages", "routes", "state.sections", "themes", "tools"}

// UnmarshalJSON keeps every key the contract does not name in Extensions.
func (v *ManifestV2Contributes) UnmarshalJSON(raw []byte) error {
	type known ManifestV2Contributes
	var out known
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(all)) {
		if slices.Contains(manifestV2ContributesKeys, key) {
			continue
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(all[key], &entries); err != nil {
			return err
		}
		if out.Extensions == nil {
			out.Extensions = map[string][]json.RawMessage{}
		}
		out.Extensions[key] = entries
	}
	*v = ManifestV2Contributes(out)
	return nil
}

// MarshalJSON writes Extensions back beside the named keys.
func (v ManifestV2Contributes) MarshalJSON() ([]byte, error) {
	type known ManifestV2Contributes
	raw, err := json.Marshal(known(v))
	if err != nil || len(v.Extensions) == 0 {
		return raw, err
	}
	all := map[string]any{}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	for key, entries := range v.Extensions {
		if !slices.Contains(manifestV2ContributesKeys, key) {
			all[key] = entries
		}
	}
	return json.Marshal(all)
}

type ManifestV2ExtensionPoints struct {
	ID      string          `json:"id"`
	Schema  json.RawMessage `json:"schema"`
	Version int             `json:"version"`
}

type ManifestV2Methods struct {
	Description string `json:"description,omitempty"`
	Name        string `json:"name"`
}

type ManifestV2Requires struct {
	Plugins map[string]string `json:"plugins,omitempty"`
}

// ManifestV2Runtime: Absent for a plugin with no process.
type ManifestV2Runtime struct {
	Command  []string `json:"command"`
	EnvAllow []string `json:"env_allow,omitempty"`
}

// NavMode: One entry of contributes["nav.modes"].
type NavMode struct {
	ID       string `json:"id"`
	Order    *int   `json:"order,omitempty"`
	Symbol   string `json:"symbol"`
	Title    string `json:"title"`
	Trailing bool   `json:"trailing,omitempty"`
}

// NavGroup: One entry of contributes["nav.groups"].
type NavGroup struct {
	Collapsible bool   `json:"collapsible,omitempty"`
	ID          string `json:"id"`
	Mode        string `json:"mode"`
	Order       *int   `json:"order,omitempty"`
	Title       string `json:"title"`
}

// NavPlace: One entry of contributes["nav.places"].
type NavPlace struct {
	Count  *NavPlaceCount  `json:"count,omitempty"`
	Detail bool            `json:"detail,omitempty"`
	Group  string          `json:"group,omitempty"`
	ID     string          `json:"id"`
	Mark   json.RawMessage `json:"mark"`
	Order  *int            `json:"order,omitempty"`
	Page   string          `json:"page"`
	Title  string          `json:"title"`
}

// NavPlaceCount: A data source that supplies the count and its hot state.
type NavPlaceCount struct {
	Noun   string `json:"noun,omitempty"`
	Source string `json:"source"`
}

// Page: One entry of contributes["pages"]. A declarative page's tree uses the page vocabulary (page-tree.schema.json).
type Page struct {
	Entry   string   `json:"entry,omitempty"`
	ID      string   `json:"id"`
	Kind    PageKind `json:"kind"`
	Source  string   `json:"source,omitempty"`
	Sources []string `json:"sources,omitempty"`
	Title   string   `json:"title"`
	View    string   `json:"view,omitempty"`
}

type PageKind string

const (
	PageKindNative      PageKind = "native"
	PageKindDeclarative PageKind = "declarative"
	PageKindPanel       PageKind = "panel"
)

// Theme: One entry of contributes["themes"].
type Theme struct {
	File   string       `json:"file"`
	ID     string       `json:"id"`
	Title  string       `json:"title"`
	Tokens *ThemeTokens `json:"tokens,omitempty"`
}

// ThemeTokens: The roles of design/system/tokens.json themes, including the Increase Contrast and Reduce Transparency roles. A theme that misses a role is refused.
type ThemeTokens struct {
	Color    ThemeTokensColor    `json:"color"`
	Contrast ThemeTokensContrast `json:"contrast"`
	Line     ThemeTokensLine     `json:"line"`
	Material ThemeTokensMaterial `json:"material"`
	Motion   ThemeTokensMotion   `json:"motion"`
	Name     string              `json:"name"`
	PageType ThemeTokensPageType `json:"pageType"`
	Radius   ThemeTokensRadius   `json:"radius"`
	Source   string              `json:"source,omitempty"`
	Space    ThemeTokensSpace    `json:"space"`
	Style    ThemeTokensStyle    `json:"style"`
	Surface  ThemeTokensSurface  `json:"surface"`
	Type     ThemeTokensType     `json:"type"`
	Wall     ThemeTokensWall     `json:"wall"`
}

type ThemeTokensColor struct {
	Attention  string `json:"attention"`
	Border     string `json:"border"`
	Failure    string `json:"failure"`
	Focus      string `json:"focus"`
	Foreground string `json:"foreground"`
	Hair       string `json:"hair"`
	Live       string `json:"live"`
	OnAccent   string `json:"onAccent"`
	Panel      string `json:"panel"`
	Secondary  string `json:"secondary"`
	Selection  string `json:"selection"`
	Well       string `json:"well"`
	Window     string `json:"window"`
	Working    string `json:"working"`
}

type ThemeTokensContrast struct {
	StrongBorder    string `json:"strongBorder"`
	StrongSecondary string `json:"strongSecondary"`
}

type ThemeTokensLine struct {
	FocusedField   float64 `json:"focusedField"`
	Hairline       float64 `json:"hairline"`
	SelectedMarker float64 `json:"selectedMarker"`
}

type ThemeTokensMaterial struct {
	CanvasFill       json.RawMessage           `json:"canvasFill"`
	OpaqueCanvasFill json.RawMessage           `json:"opaqueCanvasFill"`
	Window           ThemeTokensMaterialWindow `json:"window"`
	WindowFill       json.RawMessage           `json:"windowFill"`
}

type ThemeTokensMaterialWindow string

const (
	ThemeTokensMaterialWindowGlass  ThemeTokensMaterialWindow = "glass"
	ThemeTokensMaterialWindowOpaque ThemeTokensMaterialWindow = "opaque"
)

type ThemeTokensMotion struct {
	Curve    ThemeTokensMotionCurve `json:"curve"`
	Fast     float64                `json:"fast"`
	Pulse    float64                `json:"pulse"`
	Slow     float64                `json:"slow"`
	Standard float64                `json:"standard"`
	Travel   float64                `json:"travel"`
}

type ThemeTokensMotionCurve string

const (
	ThemeTokensMotionCurveEaseOut   ThemeTokensMotionCurve = "easeOut"
	ThemeTokensMotionCurveEaseInOut ThemeTokensMotionCurve = "easeInOut"
)

type ThemeTokensPageType struct {
	Control      json.RawMessage `json:"control"`
	DetailTitle  json.RawMessage `json:"detailTitle"`
	GroupTitle   json.RawMessage `json:"groupTitle"`
	Meta         json.RawMessage `json:"meta"`
	PageTitle    json.RawMessage `json:"pageTitle"`
	SectionTitle json.RawMessage `json:"sectionTitle"`
}

type ThemeTokensRadius struct {
	Chip    float64 `json:"chip"`
	Control float64 `json:"control"`
	Tile    float64 `json:"tile"`
}

type ThemeTokensSpace struct {
	BandBottom         float64 `json:"bandBottom"`
	BandTop            float64 `json:"bandTop"`
	ChipHeightMax      float64 `json:"chipHeightMax"`
	ChipHeightMin      float64 `json:"chipHeightMin"`
	ControlHeight      float64 `json:"controlHeight"`
	ControlHeightLarge float64 `json:"controlHeightLarge"`
	FieldHeight        float64 `json:"fieldHeight"`
	PageInset          float64 `json:"pageInset"`
	RowHeight          float64 `json:"rowHeight"`
	RowIcon            float64 `json:"rowIcon"`
	SectionGap         float64 `json:"sectionGap"`
	SectionInset       float64 `json:"sectionInset"`
	TabHeight          float64 `json:"tabHeight"`
}

type ThemeTokensStyle struct {
	ButtonShape ThemeTokensStyleButtonShape `json:"buttonShape"`
	StatusMark  ThemeTokensStyleStatusMark  `json:"statusMark"`
	SwitchShape ThemeTokensStyleSwitchShape `json:"switchShape"`
}

type ThemeTokensStyleButtonShape string

const (
	ThemeTokensStyleButtonShapeCapsule   ThemeTokensStyleButtonShape = "capsule"
	ThemeTokensStyleButtonShapeRectangle ThemeTokensStyleButtonShape = "rectangle"
)

type ThemeTokensStyleStatusMark string

const (
	ThemeTokensStyleStatusMarkDot  ThemeTokensStyleStatusMark = "dot"
	ThemeTokensStyleStatusMarkLamp ThemeTokensStyleStatusMark = "lamp"
)

type ThemeTokensStyleSwitchShape string

const (
	ThemeTokensStyleSwitchShapeNative ThemeTokensStyleSwitchShape = "native"
	ThemeTokensStyleSwitchShapeSquare ThemeTokensStyleSwitchShape = "square"
)

type ThemeTokensSurface struct {
	AttentionEdge  string          `json:"attentionEdge"`
	AttentionFill  json.RawMessage `json:"attentionFill"`
	ChipFill       json.RawMessage `json:"chipFill"`
	ControlEdge    string          `json:"controlEdge"`
	ControlFill    json.RawMessage `json:"controlFill"`
	ControlInk     string          `json:"controlInk"`
	FieldEdge      string          `json:"fieldEdge"`
	FieldFill      json.RawMessage `json:"fieldFill"`
	FooterFill     json.RawMessage `json:"footerFill"`
	HeaderFill     json.RawMessage `json:"headerFill"`
	HighlightFill  json.RawMessage `json:"highlightFill"`
	HighlightInk   string          `json:"highlightInk"`
	HitFill        json.RawMessage `json:"hitFill"`
	HitMarker      string          `json:"hitMarker"`
	MarkEdge       string          `json:"markEdge"`
	MarkFill       json.RawMessage `json:"markFill"`
	PanelEdge      string          `json:"panelEdge"`
	PanelFill      json.RawMessage `json:"panelFill"`
	PanelShadow    json.RawMessage `json:"panelShadow"`
	PrimaryEdge    string          `json:"primaryEdge"`
	PrimaryFill    json.RawMessage `json:"primaryFill"`
	QuietInk       string          `json:"quietInk"`
	SelectedEdge   string          `json:"selectedEdge"`
	SelectedFill   json.RawMessage `json:"selectedFill"`
	SoftInk        string          `json:"softInk"`
	SwitchTint     string          `json:"switchTint"`
	TagEdge        string          `json:"tagEdge"`
	TagFill        json.RawMessage `json:"tagFill"`
	UnselectedEdge string          `json:"unselectedEdge"`
	UnselectedFill json.RawMessage `json:"unselectedFill"`
}

type ThemeTokensType struct {
	Body        json.RawMessage `json:"body"`
	Data        json.RawMessage `json:"data"`
	Figure      json.RawMessage `json:"figure"`
	Fingerprint json.RawMessage `json:"fingerprint"`
	Heading     json.RawMessage `json:"heading"`
	Label       json.RawMessage `json:"label"`
	Mono        json.RawMessage `json:"mono"`
	Name        json.RawMessage `json:"name"`
	State       json.RawMessage `json:"state"`
	Sub         json.RawMessage `json:"sub"`
	Title       json.RawMessage `json:"title"`
}

type ThemeTokensWall struct {
	CountEdge      string          `json:"countEdge"`
	CountFill      json.RawMessage `json:"countFill"`
	CountInk       string          `json:"countInk"`
	CountRadius    float64         `json:"countRadius"`
	CountType      json.RawMessage `json:"countType"`
	GroupEdge      string          `json:"groupEdge"`
	GroupFill      json.RawMessage `json:"groupFill"`
	GroupNoteType  json.RawMessage `json:"groupNoteType"`
	GroupRadius    float64         `json:"groupRadius"`
	GroupTitleType json.RawMessage `json:"groupTitleType"`
	HeadingInk     string          `json:"headingInk"`
	HeadingType    json.RawMessage `json:"headingType"`
}

// Layout: One entry of contributes["layouts"].
type Layout struct {
	Arrangement  *LayoutArrangement `json:"arrangement,omitempty"`
	Density      LayoutDensity      `json:"density"`
	ID           string             `json:"id"`
	Template     LayoutTemplate     `json:"template,omitempty"`
	TemplateFile string             `json:"template_file,omitempty"`
	Title        string             `json:"title"`
}

type LayoutDensity string

const (
	LayoutDensityComfortable LayoutDensity = "comfortable"
	LayoutDensityCompact     LayoutDensity = "compact"
)

type LayoutTemplate string

const (
	LayoutTemplateGroupedSidebar LayoutTemplate = "grouped-sidebar"
	LayoutTemplateModeRail       LayoutTemplate = "mode-rail"
	LayoutTemplateNeedsYouFirst  LayoutTemplate = "needs-you-first"
)

// LayoutArrangement: A declarative navigation template: the file a layouts entry names in template_file. It arranges the host's navigation parts in one or two columns. The host draws every part, and it draws Settings, every mode and Needs you whatever the file says. Provisional (plan item 3.6).
type LayoutArrangement struct {
	Columns     []LayoutArrangementColumns `json:"columns"`
	FoldsGroups bool                       `json:"folds_groups,omitempty"`
	Format      int                        `json:"format"`
}

type LayoutArrangementColumns struct {
	Parts []LayoutArrangementColumnsParts `json:"parts"`
}

type LayoutArrangementColumnsParts string

const (
	LayoutArrangementColumnsPartsModeRail   LayoutArrangementColumnsParts = "mode-rail"
	LayoutArrangementColumnsPartsBrand      LayoutArrangementColumnsParts = "brand"
	LayoutArrangementColumnsPartsModeTitle  LayoutArrangementColumnsParts = "mode-title"
	LayoutArrangementColumnsPartsInbox      LayoutArrangementColumnsParts = "inbox"
	LayoutArrangementColumnsPartsModePlaces LayoutArrangementColumnsParts = "mode-places"
	LayoutArrangementColumnsPartsAllPlaces  LayoutArrangementColumnsParts = "all-places"
	LayoutArrangementColumnsPartsProfile    LayoutArrangementColumnsParts = "profile"
)

// Command: One entry of contributes["commands"]. Shortcuts and menu positions are fields of the command.
type Command struct {
	ID    string       `json:"id"`
	Key   *CommandKey  `json:"key,omitempty"`
	Menu  *CommandMenu `json:"menu,omitempty"`
	Opens string       `json:"opens,omitempty"`
	Title string       `json:"title"`
}

// CommandKey: The default shortcut.
type CommandKey struct {
	Key       string                `json:"key"`
	Modifiers []CommandKeyModifiers `json:"modifiers"`
}

type CommandKeyModifiers string

const (
	CommandKeyModifiersCommand CommandKeyModifiers = "command"
	CommandKeyModifiersOption  CommandKeyModifiers = "option"
	CommandKeyModifiersControl CommandKeyModifiers = "control"
	CommandKeyModifiersShift   CommandKeyModifiers = "shift"
)

type CommandMenu struct {
	Group string `json:"group,omitempty"`
	Menu  string `json:"menu"`
	Order *int   `json:"order,omitempty"`
}

// Route: One entry of contributes["routes"].
type Route struct {
	Auth           RouteAuth       `json:"auth"`
	Description    string          `json:"description,omitempty"`
	Method         RouteMethod     `json:"method"`
	Path           string          `json:"path"`
	RequestSchema  json.RawMessage `json:"request_schema,omitempty"`
	ResponseSchema json.RawMessage `json:"response_schema,omitempty"`
}

type RouteAuth string

const (
	RouteAuthOwner  RouteAuth = "owner"
	RouteAuthWorker RouteAuth = "worker"
	RouteAuthDevice RouteAuth = "device"
	RouteAuthPlugin RouteAuth = "plugin"
)

type RouteMethod string

const (
	RouteMethodGET    RouteMethod = "GET"
	RouteMethodPOST   RouteMethod = "POST"
	RouteMethodPUT    RouteMethod = "PUT"
	RouteMethodPATCH  RouteMethod = "PATCH"
	RouteMethodDELETE RouteMethod = "DELETE"
)

// Event: One entry of contributes["events"]. A subscription also needs a matching capabilities.events pattern.
type Event struct {
	Description   string          `json:"description,omitempty"`
	Direction     EventDirection  `json:"direction"`
	PayloadSchema json.RawMessage `json:"payload_schema,omitempty"`
	Topic         string          `json:"topic"`
}

type EventDirection string

const (
	EventDirectionPublish   EventDirection = "publish"
	EventDirectionSubscribe EventDirection = "subscribe"
)

// Tool: One entry of contributes["tools"].
type Tool struct {
	Action      ToolAction `json:"action"`
	Description string     `json:"description,omitempty"`
	ID          string     `json:"id"`
	MCPTool     string     `json:"mcp_tool"`
	Version     int        `json:"version"`
}

type ToolAction string

const (
	ToolActionRead  ToolAction = "read"
	ToolActionWrite ToolAction = "write"
)

// StateSection: One entry of contributes["state.sections"]. A plugin reads and writes its own sections only.
type StateSection struct {
	ID           string            `json:"id"`
	MigratesFrom []int             `json:"migrates_from,omitempty"`
	Schema       json.RawMessage   `json:"schema"`
	Scope        StateSectionScope `json:"scope"`
	Version      int               `json:"version"`
}

type StateSectionScope string

const (
	StateSectionScopeDevice  StateSectionScope = "device"
	StateSectionScopeProject StateSectionScope = "project"
)

// Contribution: One entry of the service's contribution registry, as GET /v1/plugins/contributions and its event stream send it.
type Contribution struct {
	Owner        string          `json:"owner"`
	OwnerVersion string          `json:"owner_version"`
	Point        string          `json:"point"`
	System       bool            `json:"system"`
	Value        json.RawMessage `json:"value"`
}

// ContributionSnapshot: Every registered contribution at one revision. GET /v1/plugins/contributions returns one, and each frame of GET /v1/plugins/contributions/events is one.
type ContributionSnapshot struct {
	Contributions []Contribution `json:"contributions"`
	Revision      int            `json:"revision"`
}

// PageAction: A press the host draws as a button. It sends command, with args, to the plugin through agentcommander/page/command.
type PageAction struct {
	Args    json.RawMessage `json:"args,omitempty"`
	Command string          `json:"command"`
	Label   string          `json:"label"`
	Symbol  string          `json:"symbol,omitempty"`
}

// PageTreeNode: One node of a tree component's nodes, with its children.
type PageTreeNode struct {
	Children []PageTreeNode `json:"children,omitempty"`
	Count    *int           `json:"count,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Tone     Tone           `json:"tone,omitempty"`
}

type Tone string

const (
	ToneWorking   Tone = "working"
	ToneAttention Tone = "attention"
	ToneFailure   Tone = "failure"
	ToneFocus     Tone = "focus"
	ToneNeutral   Tone = "neutral"
)

// PageData: The data a component draws: inline in a node's data, or the value of the data source the node names. Each kind reads its own fields: data_table rows, fact_column facts, tree nodes, live_list items, log_tail lines, inspector fields and text, setting_row and schema_form value, filter_chips value (option by chip ID); title, detail and tone update a page_header or callout; selection marks a row, item or node.
type PageData struct {
	Detail    string           `json:"detail,omitempty"`
	Facts     []PageDataFacts  `json:"facts,omitempty"`
	Fields    []PageDataFields `json:"fields,omitempty"`
	Items     []PageDataItems  `json:"items,omitempty"`
	Lines     []string         `json:"lines,omitempty"`
	Nodes     []PageTreeNode   `json:"nodes,omitempty"`
	Rows      []PageDataRows   `json:"rows,omitempty"`
	Selection string           `json:"selection,omitempty"`
	Text      string           `json:"text,omitempty"`
	Title     string           `json:"title,omitempty"`
	Tone      Tone             `json:"tone,omitempty"`
	Value     json.RawMessage  `json:"value,omitempty"`
}

type PageDataFacts struct {
	Label string `json:"label"`
	Tone  Tone   `json:"tone,omitempty"`
	Value string `json:"value"`
}

type PageDataFields struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type PageDataItems struct {
	Detail string `json:"detail,omitempty"`
	ID     string `json:"id"`
	Time   string `json:"time,omitempty"`
	Title  string `json:"title"`
	Tone   Tone   `json:"tone,omitempty"`
}

type PageDataRows struct {
	Cells []string `json:"cells"`
	ID    string   `json:"id"`
	Tone  Tone     `json:"tone,omitempty"`
}

// PageNode: One host component of a declarative page. kind names the component; the fields each kind reads are listed in plugin-api/README.md. data holds inline data; source names a data source whose current value replaces data.
type PageNode struct {
	Actions  []PageAction      `json:"actions,omitempty"`
	Children []PageNode        `json:"children,omitempty"`
	Chips    []PageNodeChips   `json:"chips,omitempty"`
	Columns  []PageNodeColumns `json:"columns,omitempty"`
	Command  string            `json:"command,omitempty"`
	Control  *PageNodeControl  `json:"control,omitempty"`
	Data     *PageData         `json:"data,omitempty"`
	Detail   string            `json:"detail,omitempty"`
	Empty    string            `json:"empty,omitempty"`
	Format   PageNodeFormat    `json:"format,omitempty"`
	ID       string            `json:"id,omitempty"`
	Kicker   string            `json:"kicker,omitempty"`
	Kind     PageNodeKind      `json:"kind"`
	Schema   json.RawMessage   `json:"schema,omitempty"`
	Source   string            `json:"source,omitempty"`
	Submit   *PageAction       `json:"submit,omitempty"`
	Subtitle string            `json:"subtitle,omitempty"`
	Symbol   string            `json:"symbol,omitempty"`
	Title    string            `json:"title,omitempty"`
	Tone     Tone              `json:"tone,omitempty"`
}

type PageNodeChips struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Options []string `json:"options"`
	Symbol  string   `json:"symbol,omitempty"`
}

type PageNodeColumns struct {
	Title  string   `json:"title"`
	Weight *float64 `json:"weight,omitempty"`
}

// PageNodeControl: setting_row: the control at its trailing edge. A change sends command with args {"value": the new value}.
type PageNodeControl struct {
	Command string              `json:"command"`
	Label   string              `json:"label,omitempty"`
	Options []string            `json:"options,omitempty"`
	Type    PageNodeControlType `json:"type"`
}

type PageNodeControlType string

const (
	PageNodeControlTypeToggle PageNodeControlType = "toggle"
	PageNodeControlTypeButton PageNodeControlType = "button"
	PageNodeControlTypeMenu   PageNodeControlType = "menu"
)

type PageNodeFormat string

const (
	PageNodeFormatPlain PageNodeFormat = "plain"
	PageNodeFormatJson  PageNodeFormat = "json"
)

type PageNodeKind string

const (
	PageNodeKindPageHeader  PageNodeKind = "page_header"
	PageNodeKindDataTable   PageNodeKind = "data_table"
	PageNodeKindFactColumn  PageNodeKind = "fact_column"
	PageNodeKindCallout     PageNodeKind = "callout"
	PageNodeKindSettingRow  PageNodeKind = "setting_row"
	PageNodeKindFilterChips PageNodeKind = "filter_chips"
	PageNodeKindSchemaForm  PageNodeKind = "schema_form"
	PageNodeKindTree        PageNodeKind = "tree"
	PageNodeKindLiveList    PageNodeKind = "live_list"
	PageNodeKindInspector   PageNodeKind = "inspector"
	PageNodeKindLogTail     PageNodeKind = "log_tail"
	PageNodeKindAside       PageNodeKind = "aside"
)

// PageTree: A declarative page: the nodes Commander draws, top to bottom. A static pages entry's source file holds one.
type PageTree struct {
	Nodes []PageNode `json:"nodes"`
	Title string     `json:"title,omitempty"`
}

// PageRequest: Params of agentcommander/page/render, page/open and page/close (host to plugin), and of page/changed (plugin to host).
type PageRequest struct {
	Page string `json:"page"`
}

type PageRenderResult struct {
	Data map[string]PageData `json:"data,omitempty"`
	Tree PageTree            `json:"tree"`
}

// PageCommand: A press on a page, sent host to plugin. command is one the rendered tree names. The result is any JSON object, which the host returns to the app.
type PageCommand struct {
	Args    json.RawMessage `json:"args,omitempty"`
	Command string          `json:"command"`
	Page    string          `json:"page"`
}

// PageDataUpdate: A notification, plugin to host: the new value of one data source. It replaces the source's value. The host drops an update over its size or rate budget and logs it.
type PageDataUpdate struct {
	Source string   `json:"source"`
	Value  PageData `json:"value"`
}

// PageSource: One data source as the service holds it: in GET /v1/plugins/{id}/pages/{page} and as each data frame of its event stream.
type PageSource struct {
	Dropped  int       `json:"dropped"`
	Revision int       `json:"revision"`
	Source   string    `json:"source"`
	Value    *PageData `json:"value,omitempty"`
}

// PageView: The body of GET /v1/plugins/{id}/pages/{page}: the tree the plugin rendered and the current value of each source the page declares.
type PageView struct {
	Page     string       `json:"page"`
	Plugin   string       `json:"plugin"`
	Revision int          `json:"revision"`
	Sources  []PageSource `json:"sources"`
	Title    string       `json:"title"`
	Tree     PageTree     `json:"tree"`
	Version  string       `json:"version"`
}

// HarnessEntry: One entry of contributes["harnesses.entries"], the extension point the Harnesses system plugin declares. A third-party entry adds a harness that runs through an ACP adapter shipped in the plugin's package. The schema is self-contained because the registry compiles a point's schema on its own.
type HarnessEntry struct {
	Accent   string            `json:"accent,omitempty"`
	Acp      HarnessEntryAcp   `json:"acp"`
	Binaries []string          `json:"binaries,omitempty"`
	Group    HarnessEntryGroup `json:"group,omitempty"`
	ID       string            `json:"id"`
	Kind     HarnessEntryKind  `json:"kind,omitempty"`
	Models   []string          `json:"models,omitempty"`
	Name     string            `json:"name"`
	Vendor   string            `json:"vendor,omitempty"`
	Website  string            `json:"website,omitempty"`
}

type HarnessEntryAcp struct {
	Args    []string `json:"args,omitempty"`
	Command string   `json:"command"`
}

type HarnessEntryGroup string

const (
	HarnessEntryGroupVendor     HarnessEntryGroup = "vendor"
	HarnessEntryGroupOpenSource HarnessEntryGroup = "open_source"
	HarnessEntryGroupIde        HarnessEntryGroup = "ide"
	HarnessEntryGroupRunner     HarnessEntryGroup = "runner"
)

type HarnessEntryKind string

const (
	HarnessEntryKindAgent  HarnessEntryKind = "agent"
	HarnessEntryKindRunner HarnessEntryKind = "runner"
)

// RouteRequest: One request to a route the plugin contributes, sent host to plugin after the host admitted the caller. path is the route's path as the manifest declares it; params holds each {name} segment of the request. The host forwards no headers. The result is any JSON object, which the host returns to the caller with status 200.
type RouteRequest struct {
	Body   json.RawMessage     `json:"body,omitempty"`
	Method RouteRequestMethod  `json:"method"`
	Params map[string]string   `json:"params,omitempty"`
	Path   string              `json:"path"`
	Query  map[string][]string `json:"query,omitempty"`
}

type RouteRequestMethod string

const (
	RouteRequestMethodGET    RouteRequestMethod = "GET"
	RouteRequestMethodPOST   RouteRequestMethod = "POST"
	RouteRequestMethodPUT    RouteRequestMethod = "PUT"
	RouteRequestMethodPATCH  RouteRequestMethod = "PATCH"
	RouteRequestMethodDELETE RouteRequestMethod = "DELETE"
)

// EventMessage: One event on a topic the plugin subscribes to, sent host to plugin as a notification. It carries the topic only: the host removes every payload before delivery.
type EventMessage struct {
	Topic string `json:"topic"`
}

// PluginIndex: index.json in the public plugin index repository: the list the Browse page reads. The index is untrusted data. An entry suggests a repository; it never grants trust. Install still stages the release, verifies its publisher signature, pins the key on first install and asks for consent. Versions are not listed: the release is the source of truth.
type PluginIndex struct {
	Plugins []PluginIndexPlugins `json:"plugins"`
	Schema  int                  `json:"schema"`
}

type PluginIndexPlugins struct {
	Description             string   `json:"description,omitempty"`
	ID                      string   `json:"id"`
	Name                    string   `json:"name"`
	PublisherKeyFingerprint string   `json:"publisher_key_fingerprint,omitempty"`
	Repository              string   `json:"repository"`
	Tags                    []string `json:"tags,omitempty"`
}

// Notice: One entry of the notice bus, as GET /v1/notices and GET /v1/notices/events send it. The service sends the whole current set each time, so a notice that is gone has ended. The action is a closed set of kinds the app maps to its own calls; a notice never carries a path or URL to open.
type Notice struct {
	Action  *NoticeAction  `json:"action,omitempty"`
	ID      string         `json:"id"`
	Kind    NoticeKind     `json:"kind"`
	Source  string         `json:"source"`
	Subject *NoticeSubject `json:"subject,omitempty"`
	Text    string         `json:"text"`
	Title   string         `json:"title"`
	Tone    Tone           `json:"tone"`
}

// NoticeAction: What the notice offers. stage_release: POST /v1/plugins/releases with the subject's repository and tag, then show the consent sheet for the staged release. review_staged: show the consent sheet for the subject's plugin from GET /v1/plugins/staged. Neither installs anything by itself.
type NoticeAction struct {
	Kind  NoticeActionKind `json:"kind"`
	Label string           `json:"label"`
}

type NoticeActionKind string

const (
	NoticeActionKindStageRelease NoticeActionKind = "stage_release"
	NoticeActionKindReviewStaged NoticeActionKind = "review_staged"
)

type NoticeKind string

const (
	NoticeKindAdapterUpdateStaged   NoticeKind = "adapter.update_staged"
	NoticeKindPluginUpdateAvailable NoticeKind = "plugin.update_available"
	NoticeKindPluginUpdateRefused   NoticeKind = "plugin.update_refused"
	NoticeKindPluginReleaseStaged   NoticeKind = "plugin.release_staged"
)

// NoticeSubject: What the notice is about. Each kind fills the fields it needs.
type NoticeSubject struct {
	Adapter          string `json:"adapter,omitempty"`
	AvailableVersion string `json:"available_version,omitempty"`
	Digest           string `json:"digest,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	KeyFingerprint   string `json:"key_fingerprint,omitempty"`
	Plugin           string `json:"plugin,omitempty"`
	Repository       string `json:"repository,omitempty"`
	Tag              string `json:"tag,omitempty"`
}

// HookEntry: One entry of contributes["hooks.operations"], a kernel point. An observe hook hears about an operation after it ends; a veto hook is asked before it and may block it. The host requires the ID to start with the plugin's ID and a dot, a runtime to answer, and a capabilities.observe or capabilities.veto entry, consented at install, for the operation.
type HookEntry struct {
	Description string        `json:"description,omitempty"`
	ID          string        `json:"id"`
	Mode        HookEntryMode `json:"mode"`
	Operation   HookOperation `json:"operation"`
}

type HookEntryMode string

const (
	HookEntryModeObserve HookEntryMode = "observe"
	HookEntryModeVeto    HookEntryMode = "veto"
)

// HookCheck: Host to plugin, a request: may this operation go ahead? The plugin answers with a hook-decision before the host's deadline. A late, failed or malformed answer blocks the operation.
type HookCheck struct {
	Hook      string          `json:"hook"`
	Operation HookOperation   `json:"operation"`
	Subject   json.RawMessage `json:"subject"`
}

// HookDecision: The plugin's answer to a hook check. block needs a reason, which the caller and Needs you show beside the plugin's name.
type HookDecision struct {
	Decision HookDecisionDecision `json:"decision"`
	Reason   string               `json:"reason,omitempty"`
}

type HookDecisionDecision string

const (
	HookDecisionDecisionAllow HookDecisionDecision = "allow"
	HookDecisionDecisionBlock HookDecisionDecision = "block"
)

// HookObservation: Host to plugin, a notification: an operation an observe hook watches has ended. It is sent after the caller has its answer and never delays the operation.
type HookObservation struct {
	BlockedBy *HookObservationBlockedBy `json:"blocked_by,omitempty"`
	Hook      string                    `json:"hook"`
	Operation HookOperation             `json:"operation"`
	Outcome   HookObservationOutcome    `json:"outcome"`
	Subject   json.RawMessage           `json:"subject"`
}

type HookObservationBlockedBy struct {
	Hook   string `json:"hook"`
	Plugin string `json:"plugin"`
	Reason string `json:"reason"`
}

type HookObservationOutcome string

const (
	HookObservationOutcomeCompleted HookObservationOutcome = "completed"
	HookObservationOutcomeFailed    HookObservationOutcome = "failed"
	HookObservationOutcomeBlocked   HookObservationOutcome = "blocked"
	HookObservationOutcomeRefused   HookObservationOutcome = "refused"
)

// TaskIntegration: One entry of contributes["integrations.tasks"], the extension point the Agents system plugin declares. An entry names an issue tracker and the plugin's own tools that reach it. It carries no credential: a tracker's key stays with the tool that uses it, and the host never passes a Commander-held credential to a plugin. The schema is self-contained because the registry compiles a point's schema on its own.
type TaskIntegration struct {
	Description string               `json:"description,omitempty"`
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Tools       TaskIntegrationTools `json:"tools"`
	Website     string               `json:"website,omitempty"`
}

// TaskIntegrationTools: The tools entries that reach the tracker. Each is a tool of the same plugin; an agent still reaches it only through a project grant.
type TaskIntegrationTools struct {
	ReadIssue string `json:"read_issue"`
}

// VCSIntegration: One entry of contributes["integrations.vcs"], the extension point the Agents system plugin declares. An entry names a version control system and how to recognise its checkout. Run worktrees, commits and integration still use Git; an entry is listed and runs nothing. It carries no credential. The schema is self-contained because the registry compiles a point's schema on its own.
type VCSIntegration struct {
	Description string   `json:"description,omitempty"`
	ID          string   `json:"id"`
	Markers     []string `json:"markers,omitempty"`
	Name        string   `json:"name"`
	Website     string   `json:"website,omitempty"`
}

// AgentPack: One entry of contributes["agent.packs"], the extension point the Teams system plugin declares. A pack lists prompts, skills, instructions and run templates, each a text file in the plugin's package. A pack is listed only: no run, prompt or agent receives its files until a per-project grant for packs exists. The schema is self-contained because the registry compiles a point's schema on its own.
type AgentPack struct {
	Description string           `json:"description,omitempty"`
	ID          string           `json:"id"`
	Items       []AgentPackItems `json:"items"`
	Name        string           `json:"name"`
}

type AgentPackItems struct {
	Description string             `json:"description,omitempty"`
	File        string             `json:"file"`
	ID          string             `json:"id"`
	Kind        AgentPackItemsKind `json:"kind"`
	Name        string             `json:"name"`
}

type AgentPackItemsKind string

const (
	AgentPackItemsKindPrompt       AgentPackItemsKind = "prompt"
	AgentPackItemsKindSkill        AgentPackItemsKind = "skill"
	AgentPackItemsKindInstructions AgentPackItemsKind = "instructions"
	AgentPackItemsKindRunTemplate  AgentPackItemsKind = "run_template"
)
