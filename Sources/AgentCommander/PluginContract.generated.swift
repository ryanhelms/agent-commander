// Code generated from plugin-api/*.schema.json by `make generate`. DO NOT EDIT.

import Foundation

/// A value the contract leaves open.
enum ContractJSON: Codable, Equatable, Sendable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([ContractJSON])
    case object([String: ContractJSON])

    init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer()
        if value.decodeNil() {
            self = .null
        } else if let bool = try? value.decode(Bool.self) {
            self = .bool(bool)
        } else if let number = try? value.decode(Double.self) {
            self = .number(number)
        } else if let string = try? value.decode(String.self) {
            self = .string(string)
        } else if let array = try? value.decode([ContractJSON].self) {
            self = .array(array)
        } else {
            self = .object(try value.decode([String: ContractJSON].self))
        }
    }

    func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        switch self {
        case .null: try value.encodeNil()
        case .bool(let bool): try value.encode(bool)
        case .number(let number): try value.encode(number)
        case .string(let string): try value.encode(string)
        case .array(let array): try value.encode(array)
        case .object(let object): try value.encode(object)
        }
    }
}

/// A key known only when the value is read.
struct ContractKey: CodingKey {
    let stringValue: String
    var intValue: Int? { nil }
    init(_ value: String) { stringValue = value }
    init?(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}

/// Mirrors internal/plugins/manifest.go. The host keeps reading it.
struct ContractManifestV1: Codable, Equatable, Sendable {
    var command: [String]
    var contributes: ContractManifestV1Contributes
    var description: String?
    var envAllow: [String]?
    var id: String
    var name: String
    var schema: Int
    var settingsSchema: ContractJSON?
    var version: String

    enum CodingKeys: String, CodingKey {
        case command
        case contributes
        case description
        case envAllow = "env_allow"
        case id
        case name
        case schema
        case settingsSchema = "settings_schema"
        case version
    }
}

struct ContractManifestV1Contributes: Codable, Equatable, Sendable {
    var tools: [ContractTool]

    enum CodingKeys: String, CodingKey {
        case tools
    }
}

struct ContractManifestV2: Codable, Equatable, Sendable {
    var api: String
    var capabilities: ContractManifestV2Capabilities?
    var contributes: ContractManifestV2Contributes?
    var description: String?
    var extensionPoints: [ContractManifestV2ExtensionPoints]?
    var id: String
    var methods: [ContractManifestV2Methods]?
    var name: String
    var requires: ContractManifestV2Requires?
    var runtime: ContractManifestV2Runtime?
    var schema: Int
    var settingsSchema: ContractJSON?
    var version: String

    enum CodingKeys: String, CodingKey {
        case api
        case capabilities
        case contributes
        case description
        case extensionPoints = "extension_points"
        case id
        case methods
        case name
        case requires
        case runtime
        case schema
        case settingsSchema = "settings_schema"
        case version
    }
}

/// Shown for consent at install.
struct ContractManifestV2Capabilities: Codable, Equatable, Sendable {
    var events: [String]?
    var network: [String]?
    var observe: [ContractHookOperation]?
    var ui: [ContractManifestV2CapabilitiesUI]?
    var veto: [ContractHookOperation]?

    enum CodingKeys: String, CodingKey {
        case events
        case network
        case observe
        case ui
        case veto
    }
}

enum ContractHookOperation: String, Codable, Equatable, Sendable, CaseIterable {
    case runStart = "run.start"
    case toolCall = "tool.call"
    case handoff
    case commit
}

enum ContractManifestV2CapabilitiesUI: String, Codable, Equatable, Sendable, CaseIterable {
    case page
    case panel
}

/// Kernel points by name. Any other dotted key is a plugin-defined point, which the host validates against its owner's schema.
struct ContractManifestV2Contributes: Codable, Equatable, Sendable {
    var commands: [ContractCommand]?
    var events: [ContractEvent]?
    var hooksOperations: [ContractHookEntry]?
    var layouts: [ContractLayout]?
    var navGroups: [ContractNavGroup]?
    var navModes: [ContractNavMode]?
    var navPlaces: [ContractNavPlace]?
    var pages: [ContractPage]?
    var routes: [ContractRoute]?
    var stateSections: [ContractStateSection]?
    var themes: [ContractTheme]?
    var tools: [ContractTool]?
    /// The plugin-defined points, by point ID.
    var extensions: [String: [ContractJSON]] = [:]

    private static let known: Set<String> = ["commands", "events", "hooks.operations", "layouts", "nav.groups", "nav.modes", "nav.places", "pages", "routes", "state.sections", "themes", "tools"]

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: ContractKey.self)
        commands = try values.decodeIfPresent([ContractCommand].self, forKey: ContractKey("commands"))
        events = try values.decodeIfPresent([ContractEvent].self, forKey: ContractKey("events"))
        hooksOperations = try values.decodeIfPresent([ContractHookEntry].self, forKey: ContractKey("hooks.operations"))
        layouts = try values.decodeIfPresent([ContractLayout].self, forKey: ContractKey("layouts"))
        navGroups = try values.decodeIfPresent([ContractNavGroup].self, forKey: ContractKey("nav.groups"))
        navModes = try values.decodeIfPresent([ContractNavMode].self, forKey: ContractKey("nav.modes"))
        navPlaces = try values.decodeIfPresent([ContractNavPlace].self, forKey: ContractKey("nav.places"))
        pages = try values.decodeIfPresent([ContractPage].self, forKey: ContractKey("pages"))
        routes = try values.decodeIfPresent([ContractRoute].self, forKey: ContractKey("routes"))
        stateSections = try values.decodeIfPresent([ContractStateSection].self, forKey: ContractKey("state.sections"))
        themes = try values.decodeIfPresent([ContractTheme].self, forKey: ContractKey("themes"))
        tools = try values.decodeIfPresent([ContractTool].self, forKey: ContractKey("tools"))
        for key in values.allKeys where !Self.known.contains(key.stringValue) {
            extensions[key.stringValue] = try values.decode([ContractJSON].self, forKey: key)
        }
    }

    func encode(to encoder: Encoder) throws {
        var values = encoder.container(keyedBy: ContractKey.self)
        try values.encodeIfPresent(commands, forKey: ContractKey("commands"))
        try values.encodeIfPresent(events, forKey: ContractKey("events"))
        try values.encodeIfPresent(hooksOperations, forKey: ContractKey("hooks.operations"))
        try values.encodeIfPresent(layouts, forKey: ContractKey("layouts"))
        try values.encodeIfPresent(navGroups, forKey: ContractKey("nav.groups"))
        try values.encodeIfPresent(navModes, forKey: ContractKey("nav.modes"))
        try values.encodeIfPresent(navPlaces, forKey: ContractKey("nav.places"))
        try values.encodeIfPresent(pages, forKey: ContractKey("pages"))
        try values.encodeIfPresent(routes, forKey: ContractKey("routes"))
        try values.encodeIfPresent(stateSections, forKey: ContractKey("state.sections"))
        try values.encodeIfPresent(themes, forKey: ContractKey("themes"))
        try values.encodeIfPresent(tools, forKey: ContractKey("tools"))
        for (key, entries) in extensions where !Self.known.contains(key) {
            try values.encode(entries, forKey: ContractKey(key))
        }
    }
}

struct ContractManifestV2ExtensionPoints: Codable, Equatable, Sendable {
    var id: String
    var schema: ContractJSON
    var version: Int

    enum CodingKeys: String, CodingKey {
        case id
        case schema
        case version
    }
}

struct ContractManifestV2Methods: Codable, Equatable, Sendable {
    var description: String?
    var name: String

    enum CodingKeys: String, CodingKey {
        case description
        case name
    }
}

struct ContractManifestV2Requires: Codable, Equatable, Sendable {
    var plugins: [String: String]?

    enum CodingKeys: String, CodingKey {
        case plugins
    }
}

/// Absent for a plugin with no process.
struct ContractManifestV2Runtime: Codable, Equatable, Sendable {
    var command: [String]
    var envAllow: [String]?

    enum CodingKeys: String, CodingKey {
        case command
        case envAllow = "env_allow"
    }
}

/// One entry of contributes["nav.modes"].
struct ContractNavMode: Codable, Equatable, Sendable {
    var id: String
    var order: Int?
    var symbol: String
    var title: String
    var trailing: Bool?

    enum CodingKeys: String, CodingKey {
        case id
        case order
        case symbol
        case title
        case trailing
    }
}

/// One entry of contributes["nav.groups"].
struct ContractNavGroup: Codable, Equatable, Sendable {
    var collapsible: Bool?
    var id: String
    var mode: String
    var order: Int?
    var title: String

    enum CodingKeys: String, CodingKey {
        case collapsible
        case id
        case mode
        case order
        case title
    }
}

/// One entry of contributes["nav.places"].
struct ContractNavPlace: Codable, Equatable, Sendable {
    var count: ContractNavPlaceCount?
    var detail: Bool?
    var group: String?
    var id: String
    var mark: ContractJSON
    var order: Int?
    var page: String
    var title: String

    enum CodingKeys: String, CodingKey {
        case count
        case detail
        case group
        case id
        case mark
        case order
        case page
        case title
    }
}

/// A data source that supplies the count and its hot state.
struct ContractNavPlaceCount: Codable, Equatable, Sendable {
    var noun: String?
    var source: String

    enum CodingKeys: String, CodingKey {
        case noun
        case source
    }
}

/// One entry of contributes["pages"]. A declarative page's tree uses the page vocabulary (page-tree.schema.json).
struct ContractPage: Codable, Equatable, Sendable {
    var entry: String?
    var id: String
    var kind: ContractPageKind
    var source: String?
    var sources: [String]?
    var title: String
    var view: String?

    enum CodingKeys: String, CodingKey {
        case entry
        case id
        case kind
        case source
        case sources
        case title
        case view
    }
}

enum ContractPageKind: String, Codable, Equatable, Sendable, CaseIterable {
    case native
    case declarative
    case panel
}

/// One entry of contributes["themes"].
struct ContractTheme: Codable, Equatable, Sendable {
    var file: String
    var id: String
    var title: String
    var tokens: ContractThemeTokens?

    enum CodingKeys: String, CodingKey {
        case file
        case id
        case title
        case tokens
    }
}

/// The roles of design/system/tokens.json themes, including the Increase Contrast and Reduce Transparency roles. A theme that misses a role is refused.
struct ContractThemeTokens: Codable, Equatable, Sendable {
    var color: ContractThemeTokensColor
    var contrast: ContractThemeTokensContrast
    var line: ContractThemeTokensLine
    var material: ContractThemeTokensMaterial
    var motion: ContractThemeTokensMotion
    var name: String
    var pageType: ContractThemeTokensPageType
    var radius: ContractThemeTokensRadius
    var source: String?
    var space: ContractThemeTokensSpace
    var style: ContractThemeTokensStyle
    var surface: ContractThemeTokensSurface
    var type: ContractThemeTokensType
    var wall: ContractThemeTokensWall

    enum CodingKeys: String, CodingKey {
        case color
        case contrast
        case line
        case material
        case motion
        case name
        case pageType
        case radius
        case source
        case space
        case style
        case surface
        case type
        case wall
    }
}

struct ContractThemeTokensColor: Codable, Equatable, Sendable {
    var attention: String
    var border: String
    var failure: String
    var focus: String
    var foreground: String
    var hair: String
    var live: String
    var onAccent: String
    var panel: String
    var secondary: String
    var selection: String
    var well: String
    var window: String
    var working: String

    enum CodingKeys: String, CodingKey {
        case attention
        case border
        case failure
        case focus
        case foreground
        case hair
        case live
        case onAccent
        case panel
        case secondary
        case selection
        case well
        case window
        case working
    }
}

struct ContractThemeTokensContrast: Codable, Equatable, Sendable {
    var strongBorder: String
    var strongSecondary: String

    enum CodingKeys: String, CodingKey {
        case strongBorder
        case strongSecondary
    }
}

struct ContractThemeTokensLine: Codable, Equatable, Sendable {
    var focusedField: Double
    var hairline: Double
    var selectedMarker: Double

    enum CodingKeys: String, CodingKey {
        case focusedField
        case hairline
        case selectedMarker
    }
}

struct ContractThemeTokensMaterial: Codable, Equatable, Sendable {
    var canvasFill: ContractJSON
    var opaqueCanvasFill: ContractJSON
    var window: ContractThemeTokensMaterialWindow
    var windowFill: ContractJSON

    enum CodingKeys: String, CodingKey {
        case canvasFill
        case opaqueCanvasFill
        case window
        case windowFill
    }
}

enum ContractThemeTokensMaterialWindow: String, Codable, Equatable, Sendable, CaseIterable {
    case glass
    case opaque
}

struct ContractThemeTokensMotion: Codable, Equatable, Sendable {
    var curve: ContractThemeTokensMotionCurve
    var fast: Double
    var pulse: Double
    var slow: Double
    var standard: Double
    var travel: Double

    enum CodingKeys: String, CodingKey {
        case curve
        case fast
        case pulse
        case slow
        case standard
        case travel
    }
}

enum ContractThemeTokensMotionCurve: String, Codable, Equatable, Sendable, CaseIterable {
    case easeOut
    case easeInOut
}

struct ContractThemeTokensPageType: Codable, Equatable, Sendable {
    var control: ContractJSON
    var detailTitle: ContractJSON
    var groupTitle: ContractJSON
    var meta: ContractJSON
    var pageTitle: ContractJSON
    var sectionTitle: ContractJSON

    enum CodingKeys: String, CodingKey {
        case control
        case detailTitle
        case groupTitle
        case meta
        case pageTitle
        case sectionTitle
    }
}

struct ContractThemeTokensRadius: Codable, Equatable, Sendable {
    var chip: Double
    var control: Double
    var tile: Double

    enum CodingKeys: String, CodingKey {
        case chip
        case control
        case tile
    }
}

struct ContractThemeTokensSpace: Codable, Equatable, Sendable {
    var bandBottom: Double
    var bandTop: Double
    var chipHeightMax: Double
    var chipHeightMin: Double
    var controlHeight: Double
    var controlHeightLarge: Double
    var fieldHeight: Double
    var pageInset: Double
    var rowHeight: Double
    var rowIcon: Double
    var sectionGap: Double
    var sectionInset: Double
    var tabHeight: Double

    enum CodingKeys: String, CodingKey {
        case bandBottom
        case bandTop
        case chipHeightMax
        case chipHeightMin
        case controlHeight
        case controlHeightLarge
        case fieldHeight
        case pageInset
        case rowHeight
        case rowIcon
        case sectionGap
        case sectionInset
        case tabHeight
    }
}

struct ContractThemeTokensStyle: Codable, Equatable, Sendable {
    var buttonShape: ContractThemeTokensStyleButtonShape
    var statusMark: ContractThemeTokensStyleStatusMark
    var switchShape: ContractThemeTokensStyleSwitchShape

    enum CodingKeys: String, CodingKey {
        case buttonShape
        case statusMark
        case switchShape
    }
}

enum ContractThemeTokensStyleButtonShape: String, Codable, Equatable, Sendable, CaseIterable {
    case capsule
    case rectangle
}

enum ContractThemeTokensStyleStatusMark: String, Codable, Equatable, Sendable, CaseIterable {
    case dot
    case lamp
}

enum ContractThemeTokensStyleSwitchShape: String, Codable, Equatable, Sendable, CaseIterable {
    case native
    case square
}

struct ContractThemeTokensSurface: Codable, Equatable, Sendable {
    var attentionEdge: String
    var attentionFill: ContractJSON
    var chipFill: ContractJSON
    var controlEdge: String
    var controlFill: ContractJSON
    var controlInk: String
    var fieldEdge: String
    var fieldFill: ContractJSON
    var footerFill: ContractJSON
    var headerFill: ContractJSON
    var highlightFill: ContractJSON
    var highlightInk: String
    var hitFill: ContractJSON
    var hitMarker: String
    var markEdge: String
    var markFill: ContractJSON
    var panelEdge: String
    var panelFill: ContractJSON
    var panelShadow: ContractJSON
    var primaryEdge: String
    var primaryFill: ContractJSON
    var quietInk: String
    var selectedEdge: String
    var selectedFill: ContractJSON
    var softInk: String
    var switchTint: String
    var tagEdge: String
    var tagFill: ContractJSON
    var unselectedEdge: String
    var unselectedFill: ContractJSON

    enum CodingKeys: String, CodingKey {
        case attentionEdge
        case attentionFill
        case chipFill
        case controlEdge
        case controlFill
        case controlInk
        case fieldEdge
        case fieldFill
        case footerFill
        case headerFill
        case highlightFill
        case highlightInk
        case hitFill
        case hitMarker
        case markEdge
        case markFill
        case panelEdge
        case panelFill
        case panelShadow
        case primaryEdge
        case primaryFill
        case quietInk
        case selectedEdge
        case selectedFill
        case softInk
        case switchTint
        case tagEdge
        case tagFill
        case unselectedEdge
        case unselectedFill
    }
}

struct ContractThemeTokensType: Codable, Equatable, Sendable {
    var body: ContractJSON
    var data: ContractJSON
    var figure: ContractJSON
    var fingerprint: ContractJSON
    var heading: ContractJSON
    var label: ContractJSON
    var mono: ContractJSON
    var name: ContractJSON
    var state: ContractJSON
    var sub: ContractJSON
    var title: ContractJSON

    enum CodingKeys: String, CodingKey {
        case body
        case data
        case figure
        case fingerprint
        case heading
        case label
        case mono
        case name
        case state
        case sub
        case title
    }
}

struct ContractThemeTokensWall: Codable, Equatable, Sendable {
    var countEdge: String
    var countFill: ContractJSON
    var countInk: String
    var countRadius: Double
    var countType: ContractJSON
    var groupEdge: String
    var groupFill: ContractJSON
    var groupNoteType: ContractJSON
    var groupRadius: Double
    var groupTitleType: ContractJSON
    var headingInk: String
    var headingType: ContractJSON

    enum CodingKeys: String, CodingKey {
        case countEdge
        case countFill
        case countInk
        case countRadius
        case countType
        case groupEdge
        case groupFill
        case groupNoteType
        case groupRadius
        case groupTitleType
        case headingInk
        case headingType
    }
}

/// One entry of contributes["layouts"].
struct ContractLayout: Codable, Equatable, Sendable {
    var arrangement: ContractLayoutArrangement?
    var density: ContractLayoutDensity
    var id: String
    var template: ContractLayoutTemplate?
    var templateFile: String?
    var title: String

    enum CodingKeys: String, CodingKey {
        case arrangement
        case density
        case id
        case template
        case templateFile = "template_file"
        case title
    }
}

enum ContractLayoutDensity: String, Codable, Equatable, Sendable, CaseIterable {
    case comfortable
    case compact
}

enum ContractLayoutTemplate: String, Codable, Equatable, Sendable, CaseIterable {
    case groupedSidebar = "grouped-sidebar"
    case modeRail = "mode-rail"
    case needsYouFirst = "needs-you-first"
}

/// A declarative navigation template: the file a layouts entry names in template_file. It arranges the host's navigation parts in one or two columns. The host draws every part, and it draws Settings, every mode and Needs you whatever the file says. Provisional (plan item 3.6).
struct ContractLayoutArrangement: Codable, Equatable, Sendable {
    var columns: [ContractLayoutArrangementColumns]
    var foldsGroups: Bool?
    var format: Int

    enum CodingKeys: String, CodingKey {
        case columns
        case foldsGroups = "folds_groups"
        case format
    }
}

struct ContractLayoutArrangementColumns: Codable, Equatable, Sendable {
    var parts: [ContractLayoutArrangementColumnsParts]

    enum CodingKeys: String, CodingKey {
        case parts
    }
}

enum ContractLayoutArrangementColumnsParts: String, Codable, Equatable, Sendable, CaseIterable {
    case modeRail = "mode-rail"
    case brand
    case modeTitle = "mode-title"
    case inbox
    case modePlaces = "mode-places"
    case allPlaces = "all-places"
    case profile
}

/// One entry of contributes["commands"]. Shortcuts and menu positions are fields of the command.
struct ContractCommand: Codable, Equatable, Sendable {
    var id: String
    var key: ContractCommandKey?
    var menu: ContractCommandMenu?
    var opens: String?
    var title: String

    enum CodingKeys: String, CodingKey {
        case id
        case key
        case menu
        case opens
        case title
    }
}

/// The default shortcut.
struct ContractCommandKey: Codable, Equatable, Sendable {
    var key: String
    var modifiers: [ContractCommandKeyModifiers]

    enum CodingKeys: String, CodingKey {
        case key
        case modifiers
    }
}

enum ContractCommandKeyModifiers: String, Codable, Equatable, Sendable, CaseIterable {
    case command
    case option
    case control
    case shift
}

struct ContractCommandMenu: Codable, Equatable, Sendable {
    var group: String?
    var menu: String
    var order: Int?

    enum CodingKeys: String, CodingKey {
        case group
        case menu
        case order
    }
}

/// One entry of contributes["routes"].
struct ContractRoute: Codable, Equatable, Sendable {
    var auth: ContractRouteAuth
    var description: String?
    var method: ContractRouteMethod
    var path: String
    var requestSchema: ContractJSON?
    var responseSchema: ContractJSON?

    enum CodingKeys: String, CodingKey {
        case auth
        case description
        case method
        case path
        case requestSchema = "request_schema"
        case responseSchema = "response_schema"
    }
}

enum ContractRouteAuth: String, Codable, Equatable, Sendable, CaseIterable {
    case owner
    case worker
    case device
    case plugin
}

enum ContractRouteMethod: String, Codable, Equatable, Sendable, CaseIterable {
    case GET
    case POST
    case PUT
    case PATCH
    case DELETE
}

/// One entry of contributes["events"]. A subscription also needs a matching capabilities.events pattern.
struct ContractEvent: Codable, Equatable, Sendable {
    var description: String?
    var direction: ContractEventDirection
    var payloadSchema: ContractJSON?
    var topic: String

    enum CodingKeys: String, CodingKey {
        case description
        case direction
        case payloadSchema = "payload_schema"
        case topic
    }
}

enum ContractEventDirection: String, Codable, Equatable, Sendable, CaseIterable {
    case publish
    case subscribe
}

/// One entry of contributes["tools"].
struct ContractTool: Codable, Equatable, Sendable {
    var action: ContractToolAction
    var description: String?
    var id: String
    var mcpTool: String
    var version: Int

    enum CodingKeys: String, CodingKey {
        case action
        case description
        case id
        case mcpTool = "mcp_tool"
        case version
    }
}

enum ContractToolAction: String, Codable, Equatable, Sendable, CaseIterable {
    case read
    case write
}

/// One entry of contributes["state.sections"]. A plugin reads and writes its own sections only.
struct ContractStateSection: Codable, Equatable, Sendable {
    var id: String
    var migratesFrom: [Int]?
    var schema: ContractJSON
    var scope: ContractStateSectionScope
    var version: Int

    enum CodingKeys: String, CodingKey {
        case id
        case migratesFrom = "migrates_from"
        case schema
        case scope
        case version
    }
}

enum ContractStateSectionScope: String, Codable, Equatable, Sendable, CaseIterable {
    case device
    case project
}

/// One entry of the service's contribution registry, as GET /v1/plugins/contributions and its event stream send it.
struct ContractContribution: Codable, Equatable, Sendable {
    var owner: String
    var ownerVersion: String
    var point: String
    var system: Bool
    var value: ContractJSON

    enum CodingKeys: String, CodingKey {
        case owner
        case ownerVersion = "owner_version"
        case point
        case system
        case value
    }
}

/// Every registered contribution at one revision. GET /v1/plugins/contributions returns one, and each frame of GET /v1/plugins/contributions/events is one.
struct ContractContributionSnapshot: Codable, Equatable, Sendable {
    var contributions: [ContractContribution]
    var revision: Int

    enum CodingKeys: String, CodingKey {
        case contributions
        case revision
    }
}

/// A press the host draws as a button. It sends command, with args, to the plugin through agentcommander/page/command.
struct ContractPageAction: Codable, Equatable, Sendable {
    var args: ContractJSON?
    var command: String
    var label: String
    var symbol: String?

    enum CodingKeys: String, CodingKey {
        case args
        case command
        case label
        case symbol
    }
}

/// One node of a tree component's nodes, with its children.
struct ContractPageTreeNode: Codable, Equatable, Sendable {
    var children: [ContractPageTreeNode]?
    var count: Int?
    var detail: String?
    var id: String
    var title: String
    var tone: ContractTone?

    enum CodingKeys: String, CodingKey {
        case children
        case count
        case detail
        case id
        case title
        case tone
    }
}

enum ContractTone: String, Codable, Equatable, Sendable, CaseIterable {
    case working
    case attention
    case failure
    case focus
    case neutral
}

/// The data a component draws: inline in a node's data, or the value of the data source the node names. Each kind reads its own fields: data_table rows, fact_column facts, tree nodes, live_list items, log_tail lines, inspector fields and text, setting_row and schema_form value, filter_chips value (option by chip ID); title, detail and tone update a page_header or callout; selection marks a row, item or node.
struct ContractPageData: Codable, Equatable, Sendable {
    var detail: String?
    var facts: [ContractPageDataFacts]?
    var fields: [ContractPageDataFields]?
    var items: [ContractPageDataItems]?
    var lines: [String]?
    var nodes: [ContractPageTreeNode]?
    var rows: [ContractPageDataRows]?
    var selection: String?
    var text: String?
    var title: String?
    var tone: ContractTone?
    var value: ContractJSON?

    enum CodingKeys: String, CodingKey {
        case detail
        case facts
        case fields
        case items
        case lines
        case nodes
        case rows
        case selection
        case text
        case title
        case tone
        case value
    }
}

struct ContractPageDataFacts: Codable, Equatable, Sendable {
    var label: String
    var tone: ContractTone?
    var value: String

    enum CodingKeys: String, CodingKey {
        case label
        case tone
        case value
    }
}

struct ContractPageDataFields: Codable, Equatable, Sendable {
    var label: String
    var value: String

    enum CodingKeys: String, CodingKey {
        case label
        case value
    }
}

struct ContractPageDataItems: Codable, Equatable, Sendable {
    var detail: String?
    var id: String
    var time: String?
    var title: String
    var tone: ContractTone?

    enum CodingKeys: String, CodingKey {
        case detail
        case id
        case time
        case title
        case tone
    }
}

struct ContractPageDataRows: Codable, Equatable, Sendable {
    var cells: [String]
    var id: String
    var tone: ContractTone?

    enum CodingKeys: String, CodingKey {
        case cells
        case id
        case tone
    }
}

/// One host component of a declarative page. kind names the component; the fields each kind reads are listed in plugin-api/README.md. data holds inline data; source names a data source whose current value replaces data.
struct ContractPageNode: Codable, Equatable, Sendable {
    var actions: [ContractPageAction]?
    var children: [ContractPageNode]?
    var chips: [ContractPageNodeChips]?
    var columns: [ContractPageNodeColumns]?
    var command: String?
    var control: ContractPageNodeControl?
    var data: ContractPageData?
    var detail: String?
    var empty: String?
    var format: ContractPageNodeFormat?
    var id: String?
    var kicker: String?
    var kind: ContractPageNodeKind
    var schema: ContractJSON?
    var source: String?
    var submit: ContractPageAction?
    var subtitle: String?
    var symbol: String?
    var title: String?
    var tone: ContractTone?

    enum CodingKeys: String, CodingKey {
        case actions
        case children
        case chips
        case columns
        case command
        case control
        case data
        case detail
        case empty
        case format
        case id
        case kicker
        case kind
        case schema
        case source
        case submit
        case subtitle
        case symbol
        case title
        case tone
    }
}

struct ContractPageNodeChips: Codable, Equatable, Sendable {
    var id: String
    var name: String
    var options: [String]
    var symbol: String?

    enum CodingKeys: String, CodingKey {
        case id
        case name
        case options
        case symbol
    }
}

struct ContractPageNodeColumns: Codable, Equatable, Sendable {
    var title: String
    var weight: Double?

    enum CodingKeys: String, CodingKey {
        case title
        case weight
    }
}

/// setting_row: the control at its trailing edge. A change sends command with args {"value": the new value}.
struct ContractPageNodeControl: Codable, Equatable, Sendable {
    var command: String
    var label: String?
    var options: [String]?
    var type: ContractPageNodeControlType

    enum CodingKeys: String, CodingKey {
        case command
        case label
        case options
        case type
    }
}

enum ContractPageNodeControlType: String, Codable, Equatable, Sendable, CaseIterable {
    case toggle
    case button
    case menu
}

enum ContractPageNodeFormat: String, Codable, Equatable, Sendable, CaseIterable {
    case plain
    case json
}

enum ContractPageNodeKind: String, Codable, Equatable, Sendable, CaseIterable {
    case pageHeader = "page_header"
    case dataTable = "data_table"
    case factColumn = "fact_column"
    case callout
    case settingRow = "setting_row"
    case filterChips = "filter_chips"
    case schemaForm = "schema_form"
    case tree
    case liveList = "live_list"
    case inspector
    case logTail = "log_tail"
    case aside
}

/// A declarative page: the nodes Commander draws, top to bottom. A static pages entry's source file holds one.
struct ContractPageTree: Codable, Equatable, Sendable {
    var nodes: [ContractPageNode]
    var title: String?

    enum CodingKeys: String, CodingKey {
        case nodes
        case title
    }
}

/// Params of agentcommander/page/render, page/open and page/close (host to plugin), and of page/changed (plugin to host).
struct ContractPageRequest: Codable, Equatable, Sendable {
    var page: String

    enum CodingKeys: String, CodingKey {
        case page
    }
}

struct ContractPageRenderResult: Codable, Equatable, Sendable {
    var data: [String: ContractPageData]?
    var tree: ContractPageTree

    enum CodingKeys: String, CodingKey {
        case data
        case tree
    }
}

/// A press on a page, sent host to plugin. command is one the rendered tree names. The result is any JSON object, which the host returns to the app.
struct ContractPageCommand: Codable, Equatable, Sendable {
    var args: ContractJSON?
    var command: String
    var page: String

    enum CodingKeys: String, CodingKey {
        case args
        case command
        case page
    }
}

/// A notification, plugin to host: the new value of one data source. It replaces the source's value. The host drops an update over its size or rate budget and logs it.
struct ContractPageDataUpdate: Codable, Equatable, Sendable {
    var source: String
    var value: ContractPageData

    enum CodingKeys: String, CodingKey {
        case source
        case value
    }
}

/// One data source as the service holds it: in GET /v1/plugins/{id}/pages/{page} and as each data frame of its event stream.
struct ContractPageSource: Codable, Equatable, Sendable {
    var dropped: Int
    var revision: Int
    var source: String
    var value: ContractPageData?

    enum CodingKeys: String, CodingKey {
        case dropped
        case revision
        case source
        case value
    }
}

/// The body of GET /v1/plugins/{id}/pages/{page}: the tree the plugin rendered and the current value of each source the page declares.
struct ContractPageView: Codable, Equatable, Sendable {
    var page: String
    var plugin: String
    var revision: Int
    var sources: [ContractPageSource]
    var title: String
    var tree: ContractPageTree
    var version: String

    enum CodingKeys: String, CodingKey {
        case page
        case plugin
        case revision
        case sources
        case title
        case tree
        case version
    }
}

/// One entry of contributes["harnesses.entries"], the extension point the Harnesses system plugin declares. A third-party entry adds a harness that runs through an ACP adapter shipped in the plugin's package. The schema is self-contained because the registry compiles a point's schema on its own.
struct ContractHarnessEntry: Codable, Equatable, Sendable {
    var accent: String?
    var acp: ContractHarnessEntryAcp
    var binaries: [String]?
    var group: ContractHarnessEntryGroup?
    var id: String
    var kind: ContractHarnessEntryKind?
    var models: [String]?
    var name: String
    var vendor: String?
    var website: String?

    enum CodingKeys: String, CodingKey {
        case accent
        case acp
        case binaries
        case group
        case id
        case kind
        case models
        case name
        case vendor
        case website
    }
}

struct ContractHarnessEntryAcp: Codable, Equatable, Sendable {
    var args: [String]?
    var command: String

    enum CodingKeys: String, CodingKey {
        case args
        case command
    }
}

enum ContractHarnessEntryGroup: String, Codable, Equatable, Sendable, CaseIterable {
    case vendor
    case openSource = "open_source"
    case ide
    case runner
}

enum ContractHarnessEntryKind: String, Codable, Equatable, Sendable, CaseIterable {
    case agent
    case runner
}

/// One request to a route the plugin contributes, sent host to plugin after the host admitted the caller. path is the route's path as the manifest declares it; params holds each {name} segment of the request. The host forwards no headers. The result is any JSON object, which the host returns to the caller with status 200.
struct ContractRouteRequest: Codable, Equatable, Sendable {
    var body: ContractJSON?
    var method: ContractRouteRequestMethod
    var params: [String: String]?
    var path: String
    var query: [String: [String]]?

    enum CodingKeys: String, CodingKey {
        case body
        case method
        case params
        case path
        case query
    }
}

enum ContractRouteRequestMethod: String, Codable, Equatable, Sendable, CaseIterable {
    case GET
    case POST
    case PUT
    case PATCH
    case DELETE
}

/// One event on a topic the plugin subscribes to, sent host to plugin as a notification. It carries the topic only: the host removes every payload before delivery.
struct ContractEventMessage: Codable, Equatable, Sendable {
    var topic: String

    enum CodingKeys: String, CodingKey {
        case topic
    }
}

/// index.json in the public plugin index repository: the list the Browse page reads. The index is untrusted data. An entry suggests a repository; it never grants trust. Install still stages the release, verifies its publisher signature, pins the key on first install and asks for consent. Versions are not listed: the release is the source of truth.
struct ContractPluginIndex: Codable, Equatable, Sendable {
    var plugins: [ContractPluginIndexPlugins]
    var schema: Int

    enum CodingKeys: String, CodingKey {
        case plugins
        case schema
    }
}

struct ContractPluginIndexPlugins: Codable, Equatable, Sendable {
    var description: String?
    var id: String
    var name: String
    var publisherKeyFingerprint: String?
    var repository: String
    var tags: [String]?

    enum CodingKeys: String, CodingKey {
        case description
        case id
        case name
        case publisherKeyFingerprint = "publisher_key_fingerprint"
        case repository
        case tags
    }
}

/// One entry of the notice bus, as GET /v1/notices and GET /v1/notices/events send it. The service sends the whole current set each time, so a notice that is gone has ended. The action is a closed set of kinds the app maps to its own calls; a notice never carries a path or URL to open.
struct ContractNotice: Codable, Equatable, Sendable {
    var action: ContractNoticeAction?
    var id: String
    var kind: ContractNoticeKind
    var source: String
    var subject: ContractNoticeSubject?
    var text: String
    var title: String
    var tone: ContractTone

    enum CodingKeys: String, CodingKey {
        case action
        case id
        case kind
        case source
        case subject
        case text
        case title
        case tone
    }
}

/// What the notice offers. stage_release: POST /v1/plugins/releases with the subject's repository and tag, then show the consent sheet for the staged release. review_staged: show the consent sheet for the subject's plugin from GET /v1/plugins/staged. Neither installs anything by itself.
struct ContractNoticeAction: Codable, Equatable, Sendable {
    var kind: ContractNoticeActionKind
    var label: String

    enum CodingKeys: String, CodingKey {
        case kind
        case label
    }
}

enum ContractNoticeActionKind: String, Codable, Equatable, Sendable, CaseIterable {
    case stageRelease = "stage_release"
    case reviewStaged = "review_staged"
}

enum ContractNoticeKind: String, Codable, Equatable, Sendable, CaseIterable {
    case adapterUpdateStaged = "adapter.update_staged"
    case pluginUpdateAvailable = "plugin.update_available"
    case pluginUpdateRefused = "plugin.update_refused"
    case pluginReleaseStaged = "plugin.release_staged"
}

/// What the notice is about. Each kind fills the fields it needs.
struct ContractNoticeSubject: Codable, Equatable, Sendable {
    var adapter: String?
    var availableVersion: String?
    var digest: String?
    var installedVersion: String?
    var keyFingerprint: String?
    var plugin: String?
    var repository: String?
    var tag: String?

    enum CodingKeys: String, CodingKey {
        case adapter
        case availableVersion = "available_version"
        case digest
        case installedVersion = "installed_version"
        case keyFingerprint = "key_fingerprint"
        case plugin
        case repository
        case tag
    }
}

/// One entry of contributes["hooks.operations"], a kernel point. An observe hook hears about an operation after it ends; a veto hook is asked before it and may block it. The host requires the ID to start with the plugin's ID and a dot, a runtime to answer, and a capabilities.observe or capabilities.veto entry, consented at install, for the operation.
struct ContractHookEntry: Codable, Equatable, Sendable {
    var description: String?
    var id: String
    var mode: ContractHookEntryMode
    var operation: ContractHookOperation

    enum CodingKeys: String, CodingKey {
        case description
        case id
        case mode
        case operation
    }
}

enum ContractHookEntryMode: String, Codable, Equatable, Sendable, CaseIterable {
    case observe
    case veto
}

/// Host to plugin, a request: may this operation go ahead? The plugin answers with a hook-decision before the host's deadline. A late, failed or malformed answer blocks the operation.
struct ContractHookCheck: Codable, Equatable, Sendable {
    var hook: String
    var operation: ContractHookOperation
    var subject: ContractJSON

    enum CodingKeys: String, CodingKey {
        case hook
        case operation
        case subject
    }
}

/// The plugin's answer to a hook check. block needs a reason, which the caller and Needs you show beside the plugin's name.
struct ContractHookDecision: Codable, Equatable, Sendable {
    var decision: ContractHookDecisionDecision
    var reason: String?

    enum CodingKeys: String, CodingKey {
        case decision
        case reason
    }
}

enum ContractHookDecisionDecision: String, Codable, Equatable, Sendable, CaseIterable {
    case allow
    case block
}

/// Host to plugin, a notification: an operation an observe hook watches has ended. It is sent after the caller has its answer and never delays the operation.
struct ContractHookObservation: Codable, Equatable, Sendable {
    var blockedBy: ContractHookObservationBlockedBy?
    var hook: String
    var operation: ContractHookOperation
    var outcome: ContractHookObservationOutcome
    var subject: ContractJSON

    enum CodingKeys: String, CodingKey {
        case blockedBy = "blocked_by"
        case hook
        case operation
        case outcome
        case subject
    }
}

struct ContractHookObservationBlockedBy: Codable, Equatable, Sendable {
    var hook: String
    var plugin: String
    var reason: String

    enum CodingKeys: String, CodingKey {
        case hook
        case plugin
        case reason
    }
}

enum ContractHookObservationOutcome: String, Codable, Equatable, Sendable, CaseIterable {
    case completed
    case failed
    case blocked
    case refused
}

/// One entry of contributes["integrations.tasks"], the extension point the Agents system plugin declares. An entry names an issue tracker and the plugin's own tools that reach it. It carries no credential: a tracker's key stays with the tool that uses it, and the host never passes a Commander-held credential to a plugin. The schema is self-contained because the registry compiles a point's schema on its own.
struct ContractTaskIntegration: Codable, Equatable, Sendable {
    var description: String?
    var id: String
    var name: String
    var tools: ContractTaskIntegrationTools
    var website: String?

    enum CodingKeys: String, CodingKey {
        case description
        case id
        case name
        case tools
        case website
    }
}

/// The tools entries that reach the tracker. Each is a tool of the same plugin; an agent still reaches it only through a project grant.
struct ContractTaskIntegrationTools: Codable, Equatable, Sendable {
    var readIssue: String

    enum CodingKeys: String, CodingKey {
        case readIssue = "read_issue"
    }
}

/// One entry of contributes["integrations.vcs"], the extension point the Agents system plugin declares. An entry names a version control system and how to recognise its checkout. Run worktrees, commits and integration still use Git; an entry is listed and runs nothing. It carries no credential. The schema is self-contained because the registry compiles a point's schema on its own.
struct ContractVCSIntegration: Codable, Equatable, Sendable {
    var description: String?
    var id: String
    var markers: [String]?
    var name: String
    var website: String?

    enum CodingKeys: String, CodingKey {
        case description
        case id
        case markers
        case name
        case website
    }
}

/// One entry of contributes["agent.packs"], the extension point the Teams system plugin declares. A pack lists prompts, skills, instructions and run templates, each a text file in the plugin's package. A pack is listed only: no run, prompt or agent receives its files until a per-project grant for packs exists. The schema is self-contained because the registry compiles a point's schema on its own.
struct ContractAgentPack: Codable, Equatable, Sendable {
    var description: String?
    var id: String
    var items: [ContractAgentPackItems]
    var name: String

    enum CodingKeys: String, CodingKey {
        case description
        case id
        case items
        case name
    }
}

struct ContractAgentPackItems: Codable, Equatable, Sendable {
    var description: String?
    var file: String
    var id: String
    var kind: ContractAgentPackItemsKind
    var name: String

    enum CodingKeys: String, CodingKey {
        case description
        case file
        case id
        case kind
        case name
    }
}

enum ContractAgentPackItemsKind: String, Codable, Equatable, Sendable, CaseIterable {
    case prompt
    case skill
    case instructions
    case runTemplate = "run_template"
}
