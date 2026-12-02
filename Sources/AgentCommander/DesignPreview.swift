import AppKit
import SwiftUI

// ATOMIC LEVEL: Pages (design previews).
// One preview window shows every concept state as a native page filled with sample values. The
// cockpit states go through the production CockpitScreen; the other states go through the same
// shell with their own page. Nothing here is reachable in a normal launch and nothing contacts the
// service. Quit the cockpit before selecting a new launch scenario, then use the canonical app:
//
//   open "dist/Agent Commander.app" --args --design-preview <state>
//
//   <state>: any slug in DesignPreviewScenario (coordinator-wall … accessible-worker, then the
//            redesigned shell: shell-a, shell-b, shell-c, needs-you, … chat-inbox), or "gallery" to
//            start at the first view.
//
// Inside the window, the title-bar gallery control (and ⌥⌘← / ⌥⌘→) browses all states, and the
// navigation rail moves between views. Interactions change in-memory sample state only; choosing a
// view from the gallery resets it. Optional environment switches for captures:
//
//   AGENT_COMMANDER_PREVIEW_STATIC=1        start with live sample activity off
//   AGENT_COMMANDER_PREVIEW_GALLERY=hidden  leave the gallery control out of the title bar
//   AGENT_COMMANDER_PREVIEW_DISCONNECT=<worker ID>        show that sample worker as disconnected,
//                                           with its pending request kept and its reply closed
//                                           (W-047 Timeout cases on build-01 carries Q-018)
//   AGENT_COMMANDER_PREVIEW_RECONNECT=<worker ID>         show that sample worker with its persistent
//                                           SSH link reconnecting: its own status is kept and its
//                                           reply stays open (W-047 carries Q-018; W-044 Retry
//                                           telemetry on build-01 is working with no request).
//                                           PREVIEW_DISCONNECT wins for the same worker
//   AGENT_COMMANDER_PREVIEW_DELIVERY_UNKNOWN=<worker ID>  show that sample worker with an accepted
//                                           answer whose delivery is unknown
//   AGENT_COMMANDER_PREVIEW_SOURCE=<worker ID>            open that sample worker's source inspector
//                                           once the window is up. Claude Code and Codex samples
//                                           have a provider session; the MCP sample (W-045) has
//                                           none and offers no inspector. Provider has two pages,
//                                           a gap and an inline image; Live is empty except for
//                                           W-047; Journal fails
//   AGENT_COMMANDER_PREVIEW_ASSIGNMENT=long               give the sample run a long assignment, so
//                                           the coordinator's assignment sheet wraps and scrolls
//   AGENT_COMMANDER_PREVIEW_FLOATING_PIP=1  show the PiP presentation in the live app's floating
//                                           panel (FloatingAttentionController) instead of inside
//                                           the window, placed over this window's workspace. The
//                                           Side panel is unchanged, so the presentation menu
//                                           compares both. Its placement and size are kept in a
//                                           throwaway defaults domain, emptied at launch, so the
//                                           fixture starts unplaced and never touches the app's own
//   AGENT_COMMANDER_PREVIEW_PIP_TOPLEFT=<x>,<y>           with FLOATING_PIP: start from a saved
//                                           placement, the panel's top-left in screen points (y up)
//   AGENT_COMMANDER_PREVIEW_WINDOW=<w>x<h>[+<x>+<y>]      the window's size, and optionally its
//                                           offset from the screen's top-left, for a compact or
//                                           offset cockpit. Never below 800 x 540
//
// Preview mode asks for a 1600 x 1000 window frame placed 62 pt below the top of the screen, as in
// the concept captures, unless AGENT_COMMANDER_PREVIEW_WINDOW asks for another. Production windows
// get no special sizing.

enum DesignPreviewScenario: String, CaseIterable, Identifiable {
    case coordinatorWall = "coordinator-wall"
    case focusedWorker = "focused-worker"
    case tileControls = "tile-controls"
    case attentionPip = "attention-pip"
    case pipArrival = "pip-arrival"
    case attentionQueue = "attention-queue"
    case attentionPanel = "attention-panel"
    case attentionSwitch = "attention-switch"
    case allAgents = "all-agents"
    case project = "project"
    case smartView = "smart-view"
    case linkCheckout = "link-checkout"
    case startRun = "start-run"
    case delegateWorker = "delegate-worker"
    case integration = "integration"
    case integrationBlocked = "integration-blocked"
    case history = "history"
    case crossRun = "cross-run"
    case firstRun = "first-run"
    case hosts = "hosts"
    case clients = "clients"
    case adoption = "adoption"
    case recovery = "recovery"
    case operationDetail = "operation-detail"
    case preferences = "preferences"
    case reducedTransparency = "reduced-transparency"
    case accessibleWall = "accessible-wall"
    case accessibleWorker = "accessible-worker"
    // The redesigned main-window shell (ShellPreview.swift).
    case shellA = "shell-a"
    case shellB = "shell-b"
    case shellC = "shell-c"
    case needsYou = "needs-you"
    case needsYouReview = "needs-you-review"
    // The full-size network pages, in sidebar B (NetworkPagesPreview.swift).
    case networkServers = "network-servers"
    case networkDirectory = "network-directory"
    case networkApprovals = "network-approvals"
    case networkHandoffs = "network-handoffs"
    case networkThreads = "network-threads"
    case networkAudit = "network-audit"
    case networkFanout = "network-fanout"
    case networkShared = "network-shared"
    case people = "people"
    // The full-size Teams pages, in sidebar B (TeamsPagesPreview.swift).
    case teamsWorkspace = "teams-workspace"
    case teamsBoard = "teams-board"
    case teamsGroups = "teams-groups"
    case teamsHosts = "teams-hosts"
    case teamsKnowledge = "teams-knowledge"
    case teamsDirectory = "teams-directory"
    case teamsAdmin = "teams-admin"
    // The Harnesses mode, in sidebar B (HarnessesPage.swift), from HarnessFixture.
    case harnesses = "harnesses"
    case harnessesAvailable = "harnesses-available"
    // A third-party plugin's harness in the list, with its own name and accent.
    case harnessesPlugin = "harnesses-plugin"

    // The Plugins mode, in sidebar B (PluginsPage.swift, MQTTPanel.swift), from PluginFixture and MQTTFixture.
    case plugins = "plugins"
    case pluginsProblem = "plugins-problem"
    case pluginsGrant = "plugins-grant"
    // Install from a GitHub release (PluginInstallViews.swift), from PluginReleaseFixture: the
    // install field with two staged releases, and the consent sheet over it. Provisional.
    case pluginsInstall = "plugins-install"
    case pluginsConsent = "plugins-consent"
    // The plugin index and the update notices (item 6.3). Provisional.
    case pluginsBrowse = "plugins-browse"
    case pluginsUpdates = "plugins-updates"
    case pluginsMQTT = "plugins-mqtt"
    case pluginsMQTTOffline = "plugins-mqtt-offline"
    // A third-party plugin's declarative page (PluginPageViews.swift), from PluginPageFixture: one
    // node of every kind of the page vocabulary.
    case pluginsPage = "plugins-page"
    case pluginsPageStale = "plugins-page-stale"
    // The same place opened while the service is down: the row reads "Offline" and the page says so.
    case pluginsPageOffline = "plugins-page-offline"
    // The AC Chat inbox on the rail's Inbox cell, in sidebar B (ChatInboxPage.swift), from
    // ChatInboxFixture (issue #400). The last has no source, as the live window is today.
    case chatInbox = "chat-inbox"
    case chatInboxEmpty = "chat-inbox-empty"
    case chatInboxUnavailable = "chat-inbox-unavailable"

    /// The Plugins place a scenario opens on.
    var pluginPlace: String? {
        switch self {
        case .plugins, .pluginsGrant, .pluginsInstall, .pluginsConsent: PluginPlace.installed
        case .pluginsProblem: PluginPlace.problems
        case .pluginsBrowse: PluginPlace.browse
        case .pluginsUpdates: PluginPlace.updates
        case .pluginsMQTT, .pluginsMQTTOffline: PluginPlace.mqtt
        case .pluginsPage, .pluginsPageStale, .pluginsPageOffline: PluginPageFixture.place
        default: nil
        }
    }

    /// The Harnesses place a scenario opens on.
    var harnessPlace: String? {
        switch self {
        case .harnesses, .harnessesPlugin: HarnessPlace.installed
        case .harnessesAvailable: HarnessPlace.available
        default: nil
        }
    }

    struct Info {
        let title: String
        let group: String
        let crumbs: [String]
        /// Title of the navigation row that is selected on this view.
        let active: String
        let summary: String
    }

    static let groups = ["Cockpit", "Workspace", "Delegation", "Setup & recovery", "Main window redesign"]

    var id: String { rawValue }
    var number: Int { (Self.allCases.firstIndex(of: self) ?? 0) + 1 }
    var menuTitle: String { String(format: "%02d  %@", number, info.title) }

    /// States drawn by the production CockpitScreen.
    var isCockpit: Bool {
        switch self {
        case .coordinatorWall, .focusedWorker, .tileControls, .attentionPip, .pipArrival, .attentionPanel,
             .attentionSwitch, .startRun, .accessibleWall, .accessibleWorker:
            true
        default:
            false
        }
    }

    /// States drawn by the redesigned shell: its own navigation, toolbar and canvas.
    var isShell: Bool {
        self == .shellA || self == .shellB || self == .shellC || self == .needsYou || self == .needsYouReview
            || networkPlace != nil || teamsPlace != nil || harnessPlace != nil || pluginPlace != nil || chatPlace != nil
    }

    /// States shown with the reduced-transparency and increased-contrast roles.
    var usesAccessibleAppearance: Bool {
        self == .reducedTransparency || self == .accessibleWall || self == .accessibleWorker
    }

    var info: Info {
        switch self {
        case .coordinatorWall:
            Info(title: "Coordinator wall", group: "Cockpit", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "The resizable coordinator stays left while five workers stream on the right.")
        case .focusedWorker:
            Info(title: "Focused worker", group: "Cockpit", crumbs: ["Relay", "Retry policy", "Timeout cases"], active: "Relay",
                 summary: "Zoom fills only the worker area. The control marker and handback identify who can type.")
        case .tileControls:
            Info(title: "Worker actions", group: "Cockpit", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "Inspect the assignment, send a follow-up, interrupt, or stop a specific worker from its tile.")
        case .attentionPip:
            Info(title: "Picture-in-picture reply", group: "Cockpit", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "A question from Event schema appears over Retry policy. Answer inline or expand its terminal.")
        case .pipArrival:
            Info(title: "An incoming request", group: "Cockpit", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "A PiP arrives while keyboard focus and terminal control stay on Backoff strategy.")
        case .attentionQueue:
            Info(title: "Attention queue", group: "Cockpit", crumbs: ["Workspace", "Attention"], active: "Attention",
                 summary: "Review pending decisions across runs, inspect the terminal context, and respond.")
        case .attentionPanel:
            Info(title: "Attention side panel", group: "Cockpit", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "Keep the coordinator and wall in view while inspecting a decision in a drawer.")
        case .attentionSwitch:
            Info(title: "Switch to a blocked run", group: "Cockpit", crumbs: ["Relay", "Event schema"], active: "Relay",
                 summary: "Follow an interruption into another run and return to the worker you were viewing.")
        case .allAgents:
            Info(title: "All agents", group: "Workspace", crumbs: ["Workspace", "All agents"], active: "All agents",
                 summary: "Watch live consoles across projects. A disconnected terminal keeps its last output.")
        case .project:
            Info(title: "Project overview", group: "Workspace", crumbs: ["Projects", "Relay"], active: "Relay",
                 summary: "A directory's coordinators, nested workers, and linked checkouts across hosts.")
        case .smartView:
            Info(title: "Saved smart view", group: "Workspace", crumbs: ["Smart views", "Remote workers"], active: "Remote workers",
                 summary: "Filter remote agents across runs and inspect the rules that determine membership.")
        case .linkCheckout:
            Info(title: "Link a checkout", group: "Workspace", crumbs: ["Relay", "Linked checkouts"], active: "Relay",
                 summary: "Compare an ambiguous remote copy with the project before linking it.")
        case .startRun:
            Info(title: "Start a coordinator", group: "Delegation", crumbs: ["Relay", "New run"], active: "Relay",
                 summary: "Set the assignment, allowable resources, worker limit, and disconnect policy.")
        case .delegateWorker:
            Info(title: "Delegate a worker", group: "Delegation", crumbs: ["Relay", "Retry policy", "Delegate"], active: "Relay",
                 summary: "Pick a host and review which local changes a coding worker will inherit.")
        case .integration:
            Info(title: "Integrate worker changes", group: "Delegation", crumbs: ["Relay", "Integrations"], active: "Integrations",
                 summary: "Review worker handoffs, test the combined revision, and inspect each attempt.")
        case .integrationBlocked:
            Info(title: "A blocked integration", group: "Delegation", crumbs: ["Relay", "Integrations"], active: "Integrations",
                 summary: "A failed combined test blocks the branch update and keeps the candidate for investigation.")
        case .history:
            Info(title: "Search run history", group: "Delegation", crumbs: ["Workspace", "History"], active: "History",
                 summary: "Search recorded terminal output and jump to the worker, timestamp, and line.")
        case .crossRun:
            Info(title: "Cross-run access", group: "Delegation", crumbs: ["Relay", "Event schema"], active: "Relay",
                 summary: "A peer coordinator reads a worker's shared transcript and can ask its owner a question.")
        case .firstRun:
            Info(title: "Connect a workspace", group: "Setup & recovery", crumbs: ["Workspace", "Setup"], active: "Hosts",
                 summary: "Open a project, choose hosts, and check the first connection.")
        case .hosts:
            Info(title: "Hosts and capabilities", group: "Setup & recovery", crumbs: ["Workspace", "Hosts"], active: "Hosts",
                 summary: "Local, persistent-helper, and SSH-only hosts and their disconnect capabilities.")
        case .clients:
            Info(title: "Clients and MCP", group: "Setup & recovery", crumbs: ["Workspace", "Clients & MCP"], active: "Clients & MCP",
                 summary: "Configure a client's launch profile and inspect the capabilities available to agents.")
        case .adoption:
            Info(title: "Adopt an existing session", group: "Setup & recovery", crumbs: ["Relay", "Discovery"], active: "Relay",
                 summary: "Verify the pane, conversation, and pending work before enabling control.")
        case .recovery:
            Info(title: "Recover a connection", group: "Setup & recovery", crumbs: ["Hosts", "build-01", "Recovery"], active: "Hosts",
                 summary: "Inspect gaps, control ownership, and an uncertain delivery after SSH reconnects.")
        case .operationDetail:
            Info(title: "Provider sign-in", group: "Setup & recovery", crumbs: ["Attention", "OP-208"], active: "Attention",
                 summary: "Handle a provider step that needs a person, then resume the same operation.")
        case .preferences:
            Info(title: "Workspace preferences", group: "Setup & recovery", crumbs: ["Workspace", "Settings"], active: "Settings",
                 summary: "Choose an attention presentation and transcript retention rules.")
        case .reducedTransparency:
            Info(title: "Reduced transparency", group: "Setup & recovery", crumbs: ["Workspace", "Settings"], active: "Settings",
                 summary: "The same preferences under Reduce Transparency and Increase Contrast.")
        case .accessibleWall:
            Info(title: "Reduced transparency · PiP", group: "Setup & recovery", crumbs: ["Relay", "Retry policy"], active: "Relay",
                 summary: "The opaque cockpit keeps the incoming request, input owner, and keyboard focus distinct.")
        case .accessibleWorker:
            Info(title: "Reduced transparency · worker", group: "Setup & recovery",
                 crumbs: ["Relay", "Retry policy", "Timeout cases"], active: "Relay",
                 summary: "The focused worker under increased contrast, with its request and explicit handback.")
        case .shellA:
            Info(title: "Sidebar A · grouped", group: "Main window redesign", crumbs: ["Workspace", "All agents"], active: "All agents",
                 summary: "Every place in one grouped list. Presence and server health sit in the toolbar.")
        case .shellB:
            Info(title: "Sidebar B · mode rail", group: "Main window redesign", crumbs: ["Workspace", "All agents"], active: "All agents",
                 summary: "A narrow rail switches mode and a second column lists that mode's pages.")
        case .shellC:
            Info(title: "Sidebar C · Needs you first", group: "Main window redesign", crumbs: ["Workspace", "All agents"], active: "All agents",
                 summary: "The combined inbox is pinned at the top. Profile and presence sit in the sidebar footer.")
        case .needsYou:
            Info(title: "Needs you inbox", group: "Main window redesign", crumbs: ["Workspace", "Needs you"], active: "Needs you",
                 summary: "One list of local and network requests in order of urgency, decided in place.")
        case .needsYouReview:
            Info(title: "Needs you review", group: "Main window redesign", crumbs: ["Workspace", "Needs you"], active: "Needs you",
                 summary: "One request read in full beside the list or as a full view, then answered there.")
        case .networkServers:
            Info(title: "Network · Servers", group: "Main window redesign", crumbs: ["Network", "Servers"], active: "Servers",
                 summary: "Every saved server, with the open one's certificate review or settings beside it.")
        case .networkDirectory:
            Info(title: "Network · Directory", group: "Main window redesign", crumbs: ["Network", "Directory"], active: "Directory",
                 summary: "What friends offer on your servers, and what you can do with each.")
        case .networkApprovals:
            Info(title: "Network · Approvals", group: "Main window redesign", crumbs: ["Network", "Approvals"], active: "Approvals",
                 summary: "Uses of your resources that wait for you, and access requests in both directions.")
        case .networkHandoffs:
            Info(title: "Network · Hand-offs", group: "Main window redesign", crumbs: ["Network", "Hand-offs"], active: "Hand-offs",
                 summary: "Hand-offs and reviews you sent, with the open one's status, result and artifacts.")
        case .networkThreads:
            Info(title: "Network · Threads", group: "Main window redesign", crumbs: ["Network", "Threads"], active: "Threads",
                 summary: "The comments on each request you sent.")
        case .networkAudit:
            Info(title: "Network · Audit", group: "Main window redesign", crumbs: ["Network", "Audit"], active: "Audit",
                 summary: "Every use of a shared resource, as a table.")
        case .networkFanout:
            Info(title: "Network · Fan-out", group: "Main window redesign", crumbs: ["Network", "Fan-out"], active: "Fan-out",
                 summary: "One prompt sent to several workers, with their answers side by side.")
        case .networkShared:
            Info(title: "Network · Shared", group: "Main window redesign", crumbs: ["Network", "Shared"], active: "Shared",
                 summary: "What you share, who can use it and for how long.")
        case .people:
            Info(title: "People", group: "Main window redesign", crumbs: ["People"], active: "People",
                 summary: "Friend requests, friends by server, your profile and the activity feed.")
        case .teamsWorkspace:
            Info(title: "Teams · Workspace", group: "Main window redesign", crumbs: ["Workspaces", "Relay launch"], active: "Relay launch",
                 summary: "A workspace’s goal and its combined view: every member’s workers, claims, branches and checks.")
        case .teamsBoard:
            Info(title: "Teams · Board", group: "Main window redesign", crumbs: ["Workspaces", "Relay launch"], active: "Relay launch",
                 summary: "Open, claimed and done columns, with the open card beside them.")
        case .teamsGroups:
            Info(title: "Teams · Groups", group: "Main window redesign", crumbs: ["Team tools", "Groups"], active: "Groups",
                 summary: "The groups you are in, with the open one’s members.")
        case .teamsHosts:
            Info(title: "Teams · Hosts", group: "Main window redesign", crumbs: ["Team tools", "Hosts"], active: "Hosts",
                 summary: "Hardware you lend and hardware friends lend, with a run and its output.")
        case .teamsKnowledge:
            Info(title: "Teams · Knowledge", group: "Main window redesign", crumbs: ["Team tools", "Knowledge"], active: "Knowledge",
                 summary: "The library, an item’s versions, sharing and installing.")
        case .teamsDirectory:
            Info(title: "Teams · Directory", group: "Main window redesign", crumbs: ["Team tools", "Directory"], active: "Directory",
                 summary: "Search a server, then a resource’s reputation and endorsements.")
        case .teamsAdmin:
            Info(title: "Teams · Admin", group: "Main window redesign", crumbs: ["Team tools", "Admin"], active: "Admin",
                 summary: "A relay’s policy, and its members and devices.")
        case .harnesses:
            Info(title: "Harnesses · Installed", group: "Main window redesign", crumbs: ["Harnesses", "Installed"], active: "Installed",
                 summary: "The harnesses on this Mac, with the chosen one’s install, sign-in, adapter and settings.")
        case .harnessesAvailable:
            Info(title: "Harnesses · Available", group: "Main window redesign", crumbs: ["Harnesses", "Available"], active: "Available",
                 summary: "Harnesses that aren’t installed yet, each with its own install command.")
        case .harnessesPlugin:
            Info(title: "Harnesses · From a plugin", group: "Main window redesign", crumbs: ["Harnesses", "Installed"], active: "Installed",
                 summary: "A harness a third-party plugin contributes, with its own name and accent.")
        case .pluginsInstall:
            Info(title: "Plugins · Install from GitHub", group: "Main window redesign", crumbs: ["Plugins", "Installed"], active: "Installed",
                 summary: "The install field, two releases waiting for consent, and a plugin’s source with the way back. Provisional.")
        case .pluginsBrowse:
            Info(title: "Plugins · Browse", group: "Main window redesign", crumbs: ["Plugins", "Browse"], active: "Browse",
                 summary: "The plugin index the person pointed at, read on a press. Each entry stages a release for the consent sheet. Provisional.")
        case .pluginsUpdates:
            Info(title: "Plugins · Updates", group: "Main window redesign", crumbs: ["Plugins", "Updates"], active: "Updates",
                 summary: "The update notices that wait, what the last check found, and the way back to a previous version. Provisional.")
        case .pluginsConsent:
            Info(title: "Plugins · Consent", group: "Main window redesign", crumbs: ["Plugins", "Installed"], active: "Installed",
                 summary: "The consent sheet: source, publisher key and every capability an update asks for. Provisional.")
        case .plugins:
            Info(title: "Plugins · Installed", group: "Main window redesign", crumbs: ["Plugins", "Installed"], active: "Installed",
                 summary: "The installed tool plugins, with the chosen one’s tools, grants per project and log.")
        case .pluginsProblem:
            Info(title: "Plugins · Problem", group: "Main window redesign", crumbs: ["Plugins", "Problems"], active: "Problems",
                 summary: "A plugin the service refuses because its files no longer match its digest.")
        case .pluginsGrant:
            Info(title: "Plugins · Grant", group: "Main window redesign", crumbs: ["Plugins", "Installed"], active: "Installed",
                 summary: "The grant sheet after a Save the settings schema refused, with each problem beside its field.")
        case .pluginsMQTT:
            Info(title: "Plugins · MQTT", group: "Main window redesign", crumbs: ["Plugins", "Panels", "MQTT"], active: "MQTT",
                 summary: "The MQTT Bridge panel: broker figures, the topic tree, live messages and a payload.")
        case .pluginsMQTTOffline:
            Info(title: "Plugins · MQTT offline", group: "Main window redesign", crumbs: ["Plugins", "Panels", "MQTT"], active: "MQTT",
                 summary: "The MQTT Bridge panel while the bridge doesn’t answer.")
        case .pluginsPage:
            Info(title: "Plugins · Declarative page", group: "Main window redesign", crumbs: ["Plugins", "Plant Monitor", "Line 1"], active: "Line 1",
                 summary: "A third-party plugin’s page drawn by the host: every kind of the page vocabulary.")
        case .pluginsPageStale:
            Info(title: "Plugins · Declarative page, stale", group: "Main window redesign", crumbs: ["Plugins", "Plant Monitor", "Line 1"], active: "Line 1",
                 summary: "The same page after the service stopped answering and a press was refused.")
        case .pluginsPageOffline:
            Info(title: "Plugins · Declarative page, offline", group: "Main window redesign", crumbs: ["Plugins", "Plant Monitor", "Line 1"], active: "Line 1",
                 summary: "A third-party place opened while the service is down: the row reads Offline and the page says why.")
        case .chatInbox:
            Info(title: "Inbox · AC Chat", group: "Main window redesign", crumbs: ["Inbox"], active: "Inbox",
                 summary: "One inbox for every account and relay, on the rail's envelope cell: topics or conversations beside the open one. Sample messages only.")
        case .chatInboxEmpty:
            Info(title: "Inbox · Empty", group: "Main window redesign", crumbs: ["Inbox"], active: "Inbox",
                 summary: "The inbox signed in with no message yet.")
        case .chatInboxUnavailable:
            Info(title: "Inbox · Unavailable", group: "Main window redesign", crumbs: ["Inbox"], active: "Inbox",
                 summary: "The inbox with no source to read from, as the live window shows it until one is connected. No message is listed.")
        }
    }

    /// The state named on the command line or in the environment. An unknown value such as
    /// "gallery" opens the first view.
    static let requested: DesignPreviewScenario? = {
        let process = ProcessInfo.processInfo
        var value = process.environment["AGENT_COMMANDER_DESIGN_PREVIEW"]
        let arguments = process.arguments
        if let index = arguments.firstIndex(of: "--design-preview"), index + 1 < arguments.count {
            value = arguments[index + 1]
        }
        if let inline = arguments.first(where: { $0.hasPrefix("--design-preview=") }) {
            value = String(inline.dropFirst("--design-preview=".count))
        }
        guard let value, !value.isEmpty else { return nil }
        return DesignPreviewScenario(rawValue: value) ?? .coordinatorWall
    }()

    static let startsStatic = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_STATIC"] == "1"
    static let hidesGallery = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_GALLERY"] == "hidden"
}

/// Preview only: the parts of a design-preview launch that set up the floating PiP fixture.
enum FloatingPiPFixture {
    /// The PiP presentation opens in the floating panel (AGENT_COMMANDER_PREVIEW_FLOATING_PIP=1).
    static let isRequested = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_FLOATING_PIP"] == "1"

    /// The window frame AGENT_COMMANDER_PREVIEW_WINDOW asks for.
    static let requestedWindow = windowFrame(ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_WINDOW"])

    /// The panel's throwaway placement and size, emptied at launch and seeded from
    /// AGENT_COMMANDER_PREVIEW_PIP_TOPLEFT when it is set. The app's own defaults are never read
    /// or written, whatever bundle the preview runs from.
    @MainActor static let defaults: UserDefaults = {
        let domain = "local.agentcommander.design-preview.floating-pip"
        // A fixed name that is neither the app's bundle identifier nor the global domain is
        // always accepted.
        let defaults = UserDefaults(suiteName: domain)!
        defaults.removePersistentDomain(forName: domain)
        if let raw = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_PIP_TOPLEFT"] {
            let values = raw.split(separator: ",").compactMap { Double($0.trimmingCharacters(in: .whitespaces)) }
            if values.count == 2 {
                defaults.set(NSStringFromPoint(NSPoint(x: values[0], y: values[1])),
                             forKey: FloatingAttentionController.placementKey)
            }
        }
        return defaults
    }()

    /// `<width>x<height>`, optionally `+<x>+<y>` from the screen's top-left corner, as in
    /// `AGENT_COMMANDER_PREVIEW_WINDOW=1100x700+120+160`. The size never goes below the cockpit's
    /// 800 × 540 minimum. Nil for a missing or unreadable value.
    static func windowFrame(_ raw: String?) -> (size: NSSize, offset: NSPoint?)? {
        guard let raw else { return nil }
        let parts = raw.split(separator: "+", omittingEmptySubsequences: false).map(String.init)
        let sides = parts[0].lowercased().split(separator: "x").compactMap { Double($0) }
        guard sides.count == 2, parts.count == 1 || parts.count == 3 else { return nil }
        let size = NSSize(width: max(800, sides[0]), height: max(540, sides[1]))
        guard parts.count == 3 else { return (size, nil) }
        guard let x = Double(parts[1]), let y = Double(parts[2]) else { return nil }
        return (size, NSPoint(x: x, y: y))
    }
}

/// Preview only: how many workers the sample run "Retry policy" has. Stepping through the stages
/// changes the wall inside the one cockpit that is already on screen, the way the service would
/// report workers arriving, finishing, dropping and being cleared, so the coordinator, its focus
/// and its draft can be watched across each change. It exists only in a design-preview launch:
/// the gallery menu's "Worker wall" choices, ⌥⌘↓ and ⌥⌘↑, or `AGENT_COMMANDER_PREVIEW_WALL` for
/// the stage to start in. The live app has no route to it.
enum PreviewWallStage: String, CaseIterable, Identifiable {
    /// The concept's wall: three standalone workers and the nested group.
    case concept
    case none
    case one
    case two
    case three
    /// The same three, after Retry telemetry delegated its first nested worker: it moves from
    /// the standalone row into a new group.
    case regrouped
    /// Seven standalone workers and the nested group: an incomplete row and a wall that scrolls.
    case many
    /// The concept's wall with a deeper branch for group zoom: Failure paths delegated Timeout
    /// cases and Partial bodies, and Partial bodies delegated two workers of its own.
    case nested
    /// One worker left, and its turn has completed.
    case finished
    /// One worker left, and its host has dropped.
    case disconnected
    /// The last worker is no longer listed.
    case cleared

    var id: String { rawValue }

    var title: String {
        switch self {
        case .concept: "Concept wall, 5 workers"
        case .none: "No workers"
        case .one: "1 worker"
        case .two: "2 workers"
        case .three: "3 workers"
        case .regrouped: "3 workers, one gains a nested worker"
        case .many: "9 workers"
        case .nested: "Concept wall with a nested branch, 8 workers"
        case .finished: "Last worker finished"
        case .disconnected: "Last worker disconnected"
        case .cleared: "Cleared"
        }
    }

    /// The nested group, with Timeout cases and its request, is on the wall.
    var hasGroup: Bool { self == .concept || self == .many || self == .nested }

    /// Preview only: the groups to open in the worker pane at launch, outermost first, by their
    /// parents' IDs in `AGENT_COMMANDER_PREVIEW_GROUP` ("W-046" or "W-046,W-066"). It applies to
    /// the coordinator wall. A group the stage does not list is not drawn.
    static let requestedGroups: [String] = {
        (ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_GROUP"] ?? "")
            .split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }()

    /// The stage `offset` steps on, staying at either end.
    func stepped(_ offset: Int) -> PreviewWallStage {
        let all = Self.allCases
        let index = (all.firstIndex(of: self) ?? 0) + offset
        return all[min(max(index, 0), all.count - 1)]
    }

    /// The stage named in the environment, otherwise the concept's wall.
    static let requested: PreviewWallStage = {
        ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_WALL"].flatMap(PreviewWallStage.init(rawValue:)) ?? .concept
    }()
}

// MARK: - Preview state

/// In-memory state of the preview: which view is showing and what the developer has changed in
/// the sample workspace (answers, input control, typed lines). It stands in for the feature model.
@Observable @MainActor
final class PreviewStore {
    var scenario: DesignPreviewScenario
    var ui: CockpitPresentationState
    private let runSetup: RunSetupCapabilities
    var sidebarExpanded = true
    var selectedRunID = "R-042"
    /// Bumped on every navigation so pages start from their sample state.
    var visit = 0

    var answers: [String: String] = [:]
    var resolvedLog: [ResolvedRequest] = []
    var taken = Set<String>()
    var released = Set<String>()
    var typed: [String: [String]] = [:]
    var coordinatorNotes: [String: [String]] = [:]
    var interrupted = Set<String>()
    var stopped = Set<String>()

    var presentation = AttentionPresentation.drawer
    var agentProject = "All projects"
    var liveActivity = !DesignPreviewScenario.startsStatic
    var tick = 0

    var liveTick: Int { liveActivity ? tick : 0 }

    /// The sample run's worker wall. Changing it keeps the page that is on screen: nothing else
    /// in the sample workspace is reset and the cockpit is not rebuilt.
    var wallStage = PreviewWallStage.requested

    /// Sample source records, read through the production model and the production envelope reader.
    let source = ConsoleSourceModel { workerID, kind, cursor in
        try await SourceFixture.page(workerID: workerID, source: kind, cursor: cursor)
    }

    init(scenario: DesignPreviewScenario, runSetup: RunSetupCapabilities = RunSetupCapabilities()) {
        self.scenario = scenario
        self.runSetup = runSetup
        self.ui = DesignFixture.state(for: scenario, runSetup: runSetup)
        self.selectedRunID = scenario == .attentionSwitch ? "R-039" : "R-042"
        SystemPlugins.installConsoleIntents(DesignFixture.consoleIntents(source: source), in: ui)
    }

    /// Opens a view in its concept state and discards changes made to the sample workspace.
    func go(to scenario: DesignPreviewScenario, zoom workerID: String? = nil, run: String? = nil, project: String? = nil) {
        answers = [:]
        resolvedLog = []
        taken = []
        released = []
        typed = [:]
        coordinatorNotes = [:]
        interrupted = []
        stopped = []
        tick = 0
        wallStage = .concept
        source.inspect(nil)
        agentProject = project ?? "All projects"
        self.scenario = scenario
        selectedRunID = run ?? (scenario == .attentionSwitch ? "R-039" : "R-042")
        let state = DesignFixture.state(for: scenario, runSetup: runSetup)
        if let workerID { state.zoomedWorkerID = workerID }
        SystemPlugins.installConsoleIntents(DesignFixture.consoleIntents(source: source), in: state)
        ui = state
        sidebarExpanded = true
        visit += 1
    }

    func step(_ offset: Int) {
        let all = DesignPreviewScenario.allCases
        guard let index = all.firstIndex(of: scenario) else { return }
        let target = index + offset
        if all.indices.contains(target) { go(to: all[target]) }
    }

    func resolve(_ requestID: String, answer: String) {
        guard answers[requestID] == nil else { return }
        answers[requestID] = answer
        let name = DesignFixture.requests.first { $0.id == requestID }?.workerName ?? requestID
        resolvedLog.insert(ResolvedRequest(id: requestID, workerName: name, time: "just now"), at: 0)
    }

    func take(_ workerID: String) {
        taken.insert(workerID)
        released.remove(workerID)
    }

    func release(_ workerID: String) {
        released.insert(workerID)
        taken.remove(workerID)
    }

    func open(_ request: RequestPresentation, takingControl: Bool = false) {
        if request.runID == "R-039" { go(to: .attentionSwitch) } else { go(to: .focusedWorker) }
        if takingControl { take(request.workerID) }
    }

    func open(agent: AgentConsole) {
        switch agent.id {
        case "timeout": go(to: .focusedWorker)
        case "backoff": go(to: .coordinatorWall, zoom: "W-043")
        case "telemetry": go(to: .coordinatorWall, zoom: "W-044")
        case "api-compat": go(to: .coordinatorWall, zoom: "W-045")
        case "failure-paths": go(to: .coordinatorWall, zoom: "W-046")
        case "event-schema": go(to: .coordinatorWall, run: "R-039")
        case "schema-migration": go(to: .coordinatorWall, zoom: "W-053", run: "R-039")
        case "queue-migration": go(to: .recovery)
        default: go(to: .coordinatorWall)
        }
    }

    func open(worker name: String) {
        switch name {
        case "Timeout cases": go(to: .focusedWorker)
        case "Backoff strategy": go(to: .coordinatorWall, zoom: "W-043")
        case "Retry telemetry": go(to: .coordinatorWall, zoom: "W-044")
        case "Failure paths": go(to: .coordinatorWall, zoom: "W-046")
        default: go(to: .coordinatorWall)
        }
    }

    /// Selecting a presentation from the queue opens the view that presentation produces.
    func choose(_ mode: AttentionPresentation) {
        presentation = mode
        switch mode {
        case .pip: go(to: .attentionPip)
        case .drawer: go(to: .attentionPanel)
        case .switchRun: go(to: .attentionSwitch)
        case .queue: break
        }
    }

    /// Advances the changing sample lines while live activity is on. The first change comes after
    /// a pause, so a capture taken right after launch shows the concept state.
    func runActivity() async {
        try? await Task.sleep(for: .seconds(6))
        while !Task.isCancelled {
            if liveActivity { tick += 1 }
            try? await Task.sleep(for: .milliseconds(2600))
        }
    }

    /// Presentation that can only be applied once the view is in the window.
    func settle(visit: Int) async {
        let inspected = scenario.isCockpit ? SourceFixture.inspectedWorkerID : nil
        guard scenario == .tileControls || inspected != nil else { return }
        try? await Task.sleep(for: .milliseconds(700))
        guard !Task.isCancelled, self.visit == visit else { return }
        if scenario == .tileControls { ui.actionMenuWorkerID = "W-043" }
        if let inspected { SystemPlugins.consoleInspectors(for: ui).sourceWorkerID = inspected }
    }
}

// MARK: - Preview page

struct DesignPreviewPage: View {
    @State private var store: PreviewStore
    @Environment(ConsoleDisclosureStore.self) private var disclosures: ConsoleDisclosureStore?
    // Handed to the floating PiP fixture's panel, as the live cockpit hands over its model's.
    @Environment(ToolDetailStore.self) private var toolDetails: ToolDetailStore?
    @Environment(CompactionSummaryStore.self) private var compactions: CompactionSummaryStore?
    @Environment(ReplyAttachmentStore.self) private var replyAttachments: ReplyAttachmentStore?
    @Environment(SessionMessageStore.self) private var sessionMessages: SessionMessageStore?

    init(scenario: DesignPreviewScenario) {
        _store = State(initialValue: PreviewStore(scenario: scenario, runSetup: DesignFixture.referenceRunSetup))
    }

    private var gallery: AnyView? {
        DesignPreviewScenario.hidesGallery ? nil : AnyView(PreviewGalleryControl(store: store))
    }

    var body: some View {
        page
            .id(store.visit)
            .environment(\.reduceTransparencyOverride, store.scenario.usesAccessibleAppearance)
            .environment(\.increaseContrastOverride, store.scenario.usesAccessibleAppearance)
            .background(PreviewWindowFrame())
            .background { if store.scenario.isCockpit { PreviewWallKeys(store: store) } }
            .task { await store.runActivity() }
            .task(id: store.visit) { await store.settle(visit: store.visit) }
            .task(id: store.visit) { await floatPiP() }
    }

    /// The floating PiP fixture: the live app's panel, fed from this visit's sample state, for as
    /// long as the visit lasts. A visit replaces the presentation state, so each gets its own.
    private func floatPiP() async {
        guard FloatingPiPFixture.isRequested, store.scenario.isCockpit else { return }
        let store = self.store
        let controller = FloatingAttentionController(
            content: { DesignFixture.content(for: store) }, ui: store.ui, actions: DesignFixture.actions(for: store),
            stores: AttentionPanelStores(disclosures: disclosures, toolDetails: toolDetails, compactions: compactions,
                                         replyAttachments: replyAttachments, sessionMessages: sessionMessages),
            defaults: FloatingPiPFixture.defaults)
        controller.start()
        while !Task.isCancelled { try? await Task.sleep(for: .seconds(3600)) }
        controller.stop()
    }

    @ViewBuilder private var page: some View {
        if store.scenario.isShell {
            ShellPreviewPage(store: store, gallery: gallery)
        } else if store.scenario.isCockpit {
            CockpitScreen(content: DesignFixture.content(for: store), ui: store.ui,
                          actions: DesignFixture.actions(for: store),
                          fixtureNavigation: DesignFixture.navigation(for: store),
                          toolbarAccessory: gallery)
        } else {
            WorkspaceScreen(crumbs: store.scenario.info.crumbs, connection: .online,
                            navigation: DesignFixture.navigation(for: store),
                            sidebarExpanded: $store.sidebarExpanded,
                            search: { store.go(to: .history) },
                            toolbarAccessory: gallery) {
                PreviewCanvas(store: store)
            }
        }
    }
}

/// Preview only: ⌥⌘↓ and ⌥⌘↑ step the sample run's worker wall through its stages, in the cockpit
/// that is on screen. The keys work with the gallery control hidden.
struct PreviewWallKeys: View {
    let store: PreviewStore

    var body: some View {
        Group {
            Button("Next worker wall stage") { store.wallStage = store.wallStage.stepped(1) }
                .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                .accessibilityIdentifier("preview-wall-next")
            Button("Previous worker wall stage") { store.wallStage = store.wallStage.stepped(-1) }
                .keyboardShortcut(.upArrow, modifiers: [.command, .option])
                .accessibilityIdentifier("preview-wall-previous")
        }
        .opacity(0)
        .frame(width: 0, height: 0)
        .accessibilityHidden(true)
    }
}

/// Title-bar control that browses every preview state. The menu is grouped like the concept
/// gallery; the arrows (⌥⌘← and ⌥⌘→) step through the states in order.
struct PreviewGalleryControl: View {
    @Bindable var store: PreviewStore
    /// The persisted theme choice, so every preview view can be seen in either theme.
    @AppStorage(ThemeChoice.key) private var storedTheme = ThemeChoice.fallback.rawValue

    private var themeID: Binding<ThemeID> {
        Binding(get: { ThemeChoice.id(for: storedTheme) }, set: { storedTheme = $0.rawValue })
    }

    var body: some View {
        HStack(spacing: 2) {
            Button { store.step(-1) } label: { Image(systemName: "chevron.left") }
                .keyboardShortcut(.leftArrow, modifiers: [.command, .option])
                .disabled(store.scenario.number == 1)
                .help("Previous view (⌥⌘←)")
                .accessibilityLabel("Previous preview view")
                .accessibilityIdentifier("preview-gallery-previous")
                .id("preview-gallery-previous")
            Menu {
                ForEach(DesignPreviewScenario.groups, id: \.self) { group in
                    Section(group) {
                        ForEach(DesignPreviewScenario.allCases.filter { $0.info.group == group }) { scenario in
                            Button { store.go(to: scenario) } label: {
                                if scenario == store.scenario {
                                    Label(scenario.menuTitle, systemImage: "checkmark")
                                } else {
                                    Text(scenario.menuTitle)
                                }
                            }
                        }
                    }
                }
                Divider()
                Picker("Theme", selection: themeID) {
                    ForEach(ThemeID.builtIn) { id in Text(Theme.named(id).name).tag(id) }
                }
                .pickerStyle(.inline)
                if store.scenario.isCockpit {
                    Divider()
                    // Changes the sample run's workers in the cockpit that is on screen (⌥⌘↓, ⌥⌘↑).
                    Picker("Worker wall", selection: $store.wallStage) {
                        ForEach(PreviewWallStage.allCases) { stage in Text(stage.title).tag(stage) }
                    }
                    .pickerStyle(.inline)
                }
                Divider()
                Toggle("Live sample activity", isOn: $store.liveActivity)
                Button("Reset sample data") { store.go(to: store.scenario) }
            } label: {
                Text(store.scenario.menuTitle).font(.system(size: 12, weight: .medium))
            }
            .help(store.scenario.info.summary)
            .accessibilityLabel("Preview view \(store.scenario.number) of \(DesignPreviewScenario.allCases.count): \(store.scenario.info.title)")
            .accessibilityIdentifier("preview-gallery-menu")
            .id("preview-gallery-menu")
            Button { store.step(1) } label: { Image(systemName: "chevron.right") }
                .keyboardShortcut(.rightArrow, modifiers: [.command, .option])
                .disabled(store.scenario.number == DesignPreviewScenario.allCases.count)
                .help("Next view (⌥⌘→)")
                .accessibilityLabel("Next preview view")
                .accessibilityIdentifier("preview-gallery-next")
                .id("preview-gallery-next")
            Button {
                let all = ThemeID.builtIn
                let index = all.firstIndex(of: themeID.wrappedValue) ?? 0
                themeID.wrappedValue = all[(index + 1) % all.count]
            } label: { Image(systemName: "circle.lefthalf.filled") }
                .keyboardShortcut("t", modifiers: [.command, .option])
                .help("Switch theme: \(Theme.named(themeID.wrappedValue).name) (⌥⌘T)")
                .accessibilityLabel("Switch theme")
                .accessibilityValue(Theme.named(themeID.wrappedValue).name)
                .accessibilityIdentifier("preview-gallery-theme")
                .id("preview-gallery-theme")
        }
    }
}

/// The page for each state that is not drawn by CockpitScreen, filled with sample values.
struct PreviewCanvas: View {
    let store: PreviewStore

    var body: some View {
        switch store.scenario {
        case .attentionQueue:
            AttentionQueuePage(
                // The queue lists Timeout cases (Q-018) first and selects it, as in the concept; the
                // PiP stack keeps its own arrival order.
                pending: Array(DesignFixture.pending(for: store).reversed()),
                resolved: store.resolvedLog + PreviewSample.resolvedToday,
                sending: [],
                presentation: store.presentation,
                worker: { request in DesignFixture.worker(for: request, store: store) },
                reply: { requestID, answer in
                    store.resolve(requestID, answer: answer)
                    return true
                },
                takeControl: { request in store.open(request, takingControl: true) },
                openWorker: { request in store.open(request) },
                choosePresentation: { mode in store.choose(mode) })
        case .allAgents:
            AllAgentsPage(agents: PreviewSample.agents(tick: store.liveTick), project: store.agentProject,
                          open: { agent in store.open(agent: agent) },
                          startRun: { store.go(to: .startRun) },
                          saveView: { store.go(to: .smartView) })
        case .project:
            ProjectPage(name: "Relay", path: "~/Developer/relay", identity: "git.example / infra / relay",
                        runs: DesignFixture.runs(for: store), checkouts: PreviewSample.checkouts,
                        openRun: { run in store.go(to: .coordinatorWall, run: run.id) },
                        openWorker: { run, worker in store.go(to: .coordinatorWall, zoom: worker.id, run: run.id) },
                        startCoordinator: { store.go(to: .startRun) },
                        linkCheckout: { store.go(to: .linkCheckout) })
        case .smartView:
            SmartViewPage(name: "Remote workers", rules: PreviewSample.smartViewRules,
                          agents: PreviewSample.remoteAgents(tick: store.liveTick),
                          open: { agent in store.open(agent: agent) })
        case .linkCheckout:
            LinkCheckoutPage(projectName: "Relay", checks: PreviewSample.identityChecks,
                             noticeTitle: "Repository identity needs confirmation",
                             noticeDetail: "The directory name and commit match. This checkout has no remote origin. Linking it adds its runs to Relay.",
                             decided: { _ in })
        case .delegateWorker:
            DelegateWorkerPage(setup: PreviewSample.delegation,
                               delegate: { _ in store.go(to: .coordinatorWall) },
                               cancel: { store.go(to: .coordinatorWall) })
        case .integration:
            IntegrationPage(review: PreviewSample.integration(blocked: false))
        case .integrationBlocked:
            IntegrationPage(review: PreviewSample.integration(blocked: true))
        case .history:
            HistoryPage(kicker: "RELAY / HISTORY",
                        subtitle: "15:02 · Search the Relay project’s recorded output, including conversations owned by another coordinator.",
                        query: "timeout budget", project: "Relay", matches: PreviewSample.transcriptMatches,
                        sharingNote: "Project history shared across its coordinators.", retention: "Retention · 30 days",
                        openWorker: { match in store.open(worker: match.worker) },
                        openRun: { _ in store.go(to: .coordinatorWall) })
        case .crossRun:
            CrossRunPage(access: PreviewSample.crossRun, openTranscript: { store.go(to: .history) })
        case .firstRun:
            FirstRunPage(projectName: "Relay", projectKind: "Git repository", projectPath: "~/Developer/relay",
                         hosts: PreviewSample.setupHosts, selected: ["Mac Studio", "build-01"],
                         sessions: PreviewSample.discoveredSessions,
                         steps: ["Discover workspace", "Connect client MCP", "Review & adopt sessions"],
                         proceed: { store.go(to: .clients) })
        case .hosts:
            HostsPage(subtitle: "Local and SSH execution environments for Relay.", hosts: PreviewSample.hosts,
                      selection: "build-01", capabilities: PreviewSample.hostCapabilities, configPath: "~/.ssh/config",
                      policyTitle: "Run disconnect policy",
                      policyDetail: "Retry policy can finish current assignments on build-01. Further delegation waits for reconnect.",
                      policyStatus: "Hold delegation",
                      enroll: { store.go(to: .firstRun) },
                      recover: { _ in store.go(to: .recovery) })
        case .clients:
            ClientsPage(profiles: PreviewSample.clients, selection: "generic")
        case .adoption:
            AdoptionPage(panes: PreviewSample.panes, selection: "p1", runLabel: "Retry policy", runID: "R-042")
        case .recovery:
            RecoveryPage(report: PreviewSample.recovery, openWorker: { name in store.open(worker: name) })
        case .operationDetail:
            OperationDetailPage(operation: PreviewSample.operation,
                                openPrompt: { store.go(to: .coordinatorWall, zoom: "W-044") })
        case .preferences, .reducedTransparency:
            PreferencesPage(projectName: "Relay", retention: "30 days",
                            retentionOptions: ["7 days", "30 days", "90 days", "1 year"],
                            showsSystemAppearance: store.scenario == .reducedTransparency,
                            presentation: store.presentation,
                            choosePresentation: { mode in store.presentation = mode },
                            chooseTheme: { id in ThemeChoice.select(id) })
        case .coordinatorWall, .focusedWorker, .tileControls, .attentionPip, .pipArrival, .attentionPanel,
             .attentionSwitch, .startRun, .accessibleWall, .accessibleWorker,
             .shellA, .shellB, .shellC, .needsYou, .needsYouReview, .networkServers, .networkDirectory, .networkApprovals, .networkHandoffs,
             .networkThreads, .networkAudit, .networkFanout, .networkShared, .people,
             .teamsWorkspace, .teamsBoard, .teamsGroups, .teamsHosts, .teamsKnowledge, .teamsDirectory, .teamsAdmin,
             .harnesses, .harnessesAvailable, .harnessesPlugin,
             .plugins, .pluginsProblem, .pluginsGrant, .pluginsInstall, .pluginsConsent, .pluginsBrowse, .pluginsUpdates, .pluginsMQTT, .pluginsMQTTOffline, .pluginsPage, .pluginsPageStale, .pluginsPageOffline,
             .chatInbox, .chatInboxEmpty, .chatInboxUnavailable:
            // Drawn by CockpitScreen or ShellPreviewPage in DesignPreviewPage.
            EmptyView()
        }
    }
}

/// Requests the concept's outer window frame for preview captures.
private struct PreviewWindowFrame: NSViewRepresentable {
    final class Probe: NSView {
        private var applied = false

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard window != nil, !applied else { return }
            applied = true
            applyFrame()
            // SwiftUI may apply its own default size after the view attaches; ask once more.
            Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(300))
                self?.applyFrame()
            }
        }

        private func applyFrame() {
            guard let window else { return }
            let requested = FloatingPiPFixture.requestedWindow
            let size = requested?.size ?? NSSize(width: 1600, height: 1000)
            let screen = window.screen?.frame ?? NSScreen.main?.frame ?? NSRect(origin: .zero, size: size)
            var origin = NSPoint(x: (screen.midX - size.width / 2).rounded(),
                                 y: (screen.maxY - 62 - size.height).rounded())
            if let offset = requested?.offset {
                origin = NSPoint(x: screen.minX + offset.x, y: screen.maxY - offset.y - size.height)
            }
            window.setFrame(NSRect(origin: origin, size: size), display: true)
        }
    }

    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ view: Probe, context: Context) {}
}

// MARK: - Source fixtures

/// Sample source pages for the inspector. Each page is written as the service's JSON envelope and
/// read by the production reader, so the preview shows what a real response would.
enum SourceFixture {
    /// The sample worker whose inspector opens with the window, when a capture asks for one.
    static let inspectedWorkerID = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_SOURCE"]

    /// Claude Code and Codex samples are bound to a provider session. The MCP sample is not, as a
    /// legacy worker would be.
    static func session(workerID: String, client: AgentClient) -> NativeSession? {
        switch client {
        case .claude: NativeSession(harnessInstance: "claude-code-acp", sessionID: "sess-\(workerID.lowercased())-7f3a91c2")
        case .codex: NativeSession(harnessInstance: "codex-acp", sessionID: "sess-\(workerID.lowercased())-0b54de18")
        default: nil
        }
    }

    static func page(workerID: String, source: ConsoleSourceKind, cursor: String?) async throws -> SourcePage {
        try await Task.sleep(for: .milliseconds(450))
        let session = #"{"harnessInstance":"codex-acp","sessionId":"sess-\#(workerID.lowercased())-0b54de18"}"#
        let json: String
        switch (source, cursor) {
        case (.provider, nil):
            json = """
            {"observations":[
              {"session":\(session),"cursor":"c-001","turnId":"turn-4c1d92aa","text":{"speaker":"user","text":"Cover timeout behavior before headers, after headers, and after the first body chunk."}},
              {"session":\(session),"cursor":"c-002","turnId":"turn-4c1d92aa","text":{"speaker":"assistant","text":"Pre-header retry is covered. Checking the streaming path against the public client contract in src/client/stream.ts. See https://example.invalid/contract for the published text."}},
              {"session":\(session),"cursor":"c-003","turnId":"turn-4c1d92aa","tool":{"callId":"call_81f2","name":"shell","phase":"completed","summary":"$ pnpm test timeout --reporter=spec\\n✓ connect timeout retries inside the request budget\\n✓ exhausted retries return the upstream timeout\\nsrc/client/timeout.test.ts  3 passed"}},
              {"cursor":"c-004","gap":{"reason":"provider compacted 14 earlier records"}},
              {"session":\(session),"cursor":"c-005","turnId":"turn-4c1d92aa","extension":{"type":"codex/screenshot","mediaType":"image/png","data":"\(sampleImage)"}},
              {"session":\(session),"cursor":"c-006","turnId":"turn-4c1d92aa","input":{"prompt":"Should the client retry after response body bytes have already been delivered?","choices":["Retry only idempotent requests","Never retry after the first byte",{"id":"ask","label":"Ask the coordinator"}]}},
              {"session":\(session),"cursor":"c-007","turnId":"turn-4c1d92aa","turnEnded":{"reason":"awaiting_input"}}
            ],"nextCursor":"page-2"}
            """
        case (.provider, _):
            json = """
            {"observations":[
              {"session":\(session),"cursor":"c-008","turnId":"turn-2e07b6f1","tool":{"callId":"call_81f3","name":"apply_patch","phase":"started","summary":"src/client/retry.ts"}},
              {"session":\(session),"cursor":"c-009","turnId":"turn-2e07b6f1","extension":{"type":"codex/plan","mediaType":"application/json","data":"eyJzdGVwcyI6WyJtYXAgdGltZW91dHMiLCJ3cml0ZSB0ZXN0cyIsInJlcG9ydCBhbWJpZ3VvdXMgY2FzZXMiXX0="}},
              {"session":{"harnessInstance":"codex-acp","sessionId":"sess-earlier-55aa01"},"cursor":"c-010","turnId":"turn-09aa3c5d","text":{"speaker":"assistant","text":"Carried over from the session this worker resumed."}},
              {"cursor":"c-011","vendorNote":{"kind":"unmapped"}}
            ]}
            """
        case (.live, _) where workerID == "W-047":
            json = """
            {"observations":[
              {"session":\(session),"turnId":"turn-4c1d92aa","text":{"speaker":"assistant","text":"? partial response body · policy decision required"}},
              {"session":\(session),"turnId":"turn-4c1d92aa","turnEnded":{}}
            ]}
            """
        case (.live, _):
            json = #"{"observations":[]}"#
        case (.journal, _):
            throw ServiceError.rejected("No version-tested journal reader matches this session's records.")
        }
        return try SourcePage(envelope: Data(json.utf8))
    }

    /// A small PNG drawn here and carried as base64, the way a provider would send one inline.
    private static let sampleImage: String = {
        let width = 320, height = 120
        guard let context = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                                      space: CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return "" }
        context.setFillColor(CGColor(red: 0.07, green: 0.08, blue: 0.11, alpha: 1))
        context.fill(CGRect(x: 0, y: 0, width: width, height: height))
        let bars: [(CGFloat, CGColor)] = [
            (0.86, CGColor(red: 0.66, green: 0.88, blue: 0.75, alpha: 1)),
            (0.62, CGColor(red: 0.66, green: 0.88, blue: 0.75, alpha: 1)),
            (0.34, CGColor(red: 0.95, green: 0.77, blue: 0.53, alpha: 1))
        ]
        for (index, bar) in bars.enumerated() {
            context.setFillColor(bar.1)
            context.fill(CGRect(x: 20, y: height - 34 - index * 30, width: Int(CGFloat(width - 40) * bar.0), height: 16))
        }
        guard let image = context.makeImage(),
              let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { return "" }
        return data.base64EncodedString()
    }()
}

// MARK: - Cockpit fixtures

@MainActor
enum DesignFixture {
    // MARK: Presentation state per scenario

    static func state(for scenario: DesignPreviewScenario, runSetup: RunSetupCapabilities) -> CockpitPresentationState {
        let ui = CockpitPresentationState()
        ui.offersReturnNavigation = true
        // The floating PiP fixture: the PiP presentation leaves the window for the live panel,
        // which DesignPreviewPage starts for the cockpit states only.
        ui.floatsPiP = FloatingPiPFixture.isRequested && scenario.isCockpit
        let newRun = SystemPlugins.newRunSession(for: ui)
        newRun.capabilities = runSetup
        switch scenario {
        case .coordinatorWall:
            ui.dismissedRequests = ["Q-018", "Q-021"]
            SystemPlugins.wallNavigation(for: ui).setPreviewGroups(PreviewWallStage.requestedGroups)
        case .focusedWorker, .accessibleWorker:
            ui.zoomedWorkerID = "W-047"
            ui.dismissedRequests = ["Q-021"]
        case .tileControls:
            // The action list for Backoff strategy opens once the window is up (PreviewStore.settle).
            ui.dismissedRequests = ["Q-018", "Q-021"]
            ui.initialPaneFocus = "W-043"
        case .attentionPip:
            // Pinned to the PiP: this view shows that presentation whatever the default is.
            ui.attentionPresentation = .pip
            ui.activeRequestID = "Q-021"
            ui.drafts["Q-021"] = "Server owns emitted field names."
            ui.initialReplyFocus = "Q-021"
        case .pipArrival, .accessibleWall:
            ui.attentionPresentation = .pip
            ui.activeRequestID = "Q-021"
            ui.initialPaneFocus = "W-043"
        case .attentionPanel:
            ui.attentionPresentation = .drawer
            ui.activeRequestID = "Q-018"
        case .attentionSwitch:
            ui.zoomedWorkerID = "W-052"
            ui.dismissedRequests = ["Q-018"]
            ui.returnTarget = ReturnTarget(runID: "R-042", runTitle: "Retry policy", workerID: "W-047",
                                           workerName: "Timeout cases", requestLabel: "Field ownership · Q-021")
        case .startRun:
            ui.sidebarExpanded = true
            ui.composingRun = true
            newRun.draft = NewRunDraft(
                title: "Retry policy",
                path: NSHomeDirectory() + "/Developer/relay",
                task: "Plan and implement a retry policy for upstream requests. Keep non-idempotent calls safe.")
        default:
            break
        }
        return ui
    }

    // MARK: Content

    static let requests: [RequestPresentation] = [fieldOwnershipRequest, timeoutRequest].map { withSampleConnection($0) }

    /// The sample worker shown as disconnected, when a capture asks for one. Its pending request
    /// stays in place with the reply closed, on the wall, in the focused worker and in the PiP.
    static let disconnectedWorkerID = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_DISCONNECT"]
    /// The sample worker whose persistent SSH link is shown reconnecting, when a capture asks for
    /// one. It keeps its own status, and a pending request can still be answered.
    static let reconnectingWorkerID: String? = {
        let id = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_RECONNECT"]
        return id == disconnectedWorkerID ? nil : id
    }()
    /// The sample worker shown with an accepted answer whose delivery is unknown.
    static let unconfirmedWorkerID = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_DELIVERY_UNKNOWN"]

    static func disconnectReason(host: String) -> String {
        "SSH connection to \(host) lost at 14:34:11. Last output is shown. Waiting to reconnect and reconcile."
    }

    private static func withSampleConnection(_ request: RequestPresentation) -> RequestPresentation {
        var request = request
        if request.workerID == reconnectingWorkerID { request.hostIsReconnecting = true }
        guard request.workerID == disconnectedWorkerID else { return request }
        request.disconnectReason = disconnectReason(host: request.host)
        return request
    }

    /// Whether the developer controls a sample worker: the one rule the sample workspace reads
    /// for its control cue, its request and Attention, as `WorkerInputRoute` is for the service's
    /// runs. Take control and Hand back in the preview decide it; before either, the view does.
    ///
    /// Field ownership (W-052) is held in every view, so its Q-021 is the sample request of the
    /// PiP, queue and side panel. Timeout cases (W-047) is held in the views that answer its
    /// Q-018, and directed by Failure paths in the others, where its tile shows the request as
    /// its owner's. Backoff strategy (W-043) is the worker being typed into when a request arrives.
    static func holds(_ workerID: String, store: PreviewStore) -> Bool {
        if store.released.contains(workerID) { return false }
        if store.taken.contains(workerID) { return true }
        switch workerID {
        case "W-052": return true
        case "W-047":
            return [.focusedWorker, .accessibleWorker, .attentionQueue, .attentionPanel].contains(store.scenario)
        case "W-043": return store.scenario == .pipArrival || store.scenario == .accessibleWall
        default: return false
        }
    }

    /// The pending requests the developer answers across both runs, in arrival order for the
    /// stack. A request whose worker the developer does not control stays with that worker's
    /// owner: it is on the worker's tile as status and is not listed here.
    static func pending(for store: PreviewStore) -> [RequestPresentation] {
        requests.filter { request in
            // Timeout cases asks only while the wall stage has its group.
            store.answers[request.id] == nil && holds(request.workerID, store: store)
                && (request.workerID != "W-047" || store.wallStage.hasGroup)
        }
    }

    static func runs(for store: PreviewStore) -> [RunContent] {
        [retryPolicyRun(store), eventSchemaRun(store)]
    }

    static func worker(for request: RequestPresentation, store: PreviewStore) -> WorkerPresentation? {
        for run in runs(for: store) {
            if let match = run.wall.workers.first(where: { $0.id == request.workerID }) { return match }
            if let coordinator = run.coordinator, coordinator.id == request.workerID { return coordinator }
        }
        return nil
    }

    static func content(for store: PreviewStore) -> WorkspacePresentation {
        let all = runs(for: store)
        let relay = NSHomeDirectory() + "/Developer/relay"
        return WorkspacePresentation(
            connection: .online, notice: nil, isStopping: false,
            runs: [
                RunSummary(id: "R-042", project: "Relay", path: relay, title: "Retry policy", status: .running),
                RunSummary(id: "R-039", project: "Relay", path: relay, title: "Event schema", status: .running),
                RunSummary(id: "R-038", project: "Beacon", path: NSHomeDirectory() + "/Developer/beacon",
                           title: "Queue migration", status: .disconnected)
            ],
            selected: all.first { $0.id == store.selectedRunID } ?? all.first,
            pending: pending(for: store),
            sending: [])
    }

    /// In-memory intents. Each changes the sample workspace the way the service would report it.
    static func actions(for store: PreviewStore) -> WorkspaceIntents {
        WorkspaceIntents(
            selectRun: { id in
                if id == "R-038" { store.go(to: .allAgents, project: "Beacon") } else { store.selectedRunID = id }
            },
            reply: { requestID, answer in
                // As in the service: a disconnected worker's request cannot be answered.
                if requests.contains(where: { $0.id == requestID && $0.isWorkerDisconnected }) { return false }
                store.resolve(requestID, answer: answer)
                return true
            },
            stopRun: { _ in },
            reconnect: {},
            dismissNotice: {},
            createRun: { _, _, _, _ in store.go(to: .coordinatorWall) },
            handBack: { workerID in store.release(workerID) },
            sendFollowUp: { workerID, text in
                store.typed[workerID, default: []].append(text)
                return true
            },
            messageCoordinator: { runID, text in store.coordinatorNotes[runID, default: []].append(text) },
            searchWorkspace: { store.go(to: .history) },
            chooseWallGrouping: {},
            takeControl: { workerID in store.take(workerID) },
            interruptWorker: { workerID in store.interrupted.insert(workerID) },
            stopWorker: { workerID in store.stopped.insert(workerID) })
    }

    static func consoleIntents(source: ConsoleSourceModel) -> AgentsConsoleIntents {
        AgentsConsoleIntents(source: ConsoleSourceIntents(
            inspection: { source.inspection },
            inspect: { workerID in source.inspect(workerID) },
            select: { kind in source.select(kind) },
            loadMore: { source.loadMore() },
            retry: { source.retry() },
            follow: { source.follow() }),
            records: sampleRecordDetail.map { ConsoleRecordAccess(detail: $0) })
    }

    private static var sampleRecordDetail: (@MainActor (String, String) -> ConsoleRecordDetail?)? {
        guard ConversationFixture.isRequested else { return nil }
        return { workerID, entryID in
            ConversationFixture.detail(workerID: workerID, entryID: entryID, name: workerID,
                                       host: HostPlatform.serviceLocalMarker)
        }
    }

    /// The whole navigation model of the concepts. Every row opens the matching preview view.
    static func navigation(for store: PreviewStore) -> FixtureNavigation {
        let active = store.scenario.info.active
        func row(_ title: String, _ mark: NavigationItem.Mark, badge: Int = 0,
                 action: @escaping () -> Void) -> NavigationItem {
            NavigationItem(id: "preview-\(title)", title: title, mark: mark, badge: badge,
                           isActive: active == title, action: action)
        }
        let workspace = [
            row("All agents", .symbol("square.grid.2x2")) { store.go(to: .allAgents) },
            row("Attention", .symbol("bell"), badge: pending(for: store).count) { store.go(to: .attentionQueue) },
            row("History", .symbol("clock.arrow.circlepath")) { store.go(to: .history) },
            row("Integrations", .symbol("arrow.triangle.merge")) { store.go(to: .integration) }
        ]
        let projects = [
            row("Relay", .letter("R")) { store.go(to: .project) },
            row("Beacon", .letter("B")) { store.go(to: .allAgents, project: "Beacon") }
        ]
        let smart = [
            row("Remote workers", .symbol("line.3.horizontal.decrease")) { store.go(to: .smartView) }
        ]
        let footer = [
            NavigationItem(id: "preview-new-run", title: "New run", mark: .symbol("plus"),
                           isActive: store.scenario == .startRun,
                           shortcut: KeyboardShortcut("n", modifiers: .command),
                           action: { store.go(to: .startRun) }),
            row("Hosts", .symbol("server.rack")) { store.go(to: .hosts) },
            row("Clients & MCP", .symbol("terminal")) { store.go(to: .clients) },
            row("Settings", .symbol("gearshape")) { store.go(to: .preferences) }
        ]
        return FixtureNavigation(
            groups: [NavigationGroup(id: "workspace", title: "Workspace", items: workspace),
                     NavigationGroup(id: "projects", title: "Projects", items: projects),
                     NavigationGroup(id: "smart", title: "Smart views", items: smart)],
            footer: footer)
    }

    // MARK: Runs

    private static func retryPolicyRun(_ store: PreviewStore) -> RunContent {
        // The wall and PiP show the compact tail with the pending question; the zoomed worker
        // shows the expanded turn.
        let timeoutOutput = store.ui.zoomedWorkerID == "W-047" ? timeoutTranscript : timeoutTail
        let run = "Retry policy"
        let stage = store.wallStage
        let concept = WallLayout(
            leaves: [
                // The worker every stage keeps: the last one left finishes or drops.
                worker(store, id: "W-043", name: "Backoff strategy", client: .codex, host: .macStudio,
                       branch: "feat/backoff", state: stage == .finished ? .completed : .working,
                       started: "14:16:34", run: run, disconnected: stage == .disconnected,
                       task: "Implement capped exponential backoff with jitter. Keep the retry budget per request.",
                       output: backoffOutput),
                worker(store, id: "W-044", name: "Retry telemetry", client: .codex, host: .build01,
                       branch: "feat/telemetry", state: .working, started: "14:16:32", run: run,
                       task: "Add retry counters and structured backoff events. Return the changed revision and the telemetry test results.",
                       output: telemetryOutput),
                worker(store, id: "W-045", name: "API compatibility", client: .mcp, host: .macStudio,
                       branch: "main", state: .idle, started: "14:16:19", run: run,
                       task: "Check that the public client options stay compatible with the new retry defaults.",
                       output: compatibilityOutput)
            ],
            groups: [
                WorkerGroup(
                    parent: worker(store, id: "W-046", name: "Failure paths", client: .claude, host: .build01,
                                   branch: "main", state: .working, started: "14:16:28", run: run,
                                   task: "Map every failure path and decide which are safe to retry. Delegate edge cases that need their own tests.",
                                   output: failurePathsOutput),
                    members: [
                        worker(store, id: "W-047", name: "Timeout cases", client: .codex, host: .build01,
                               branch: "main", state: .needsInput, started: "14:12:41", run: run,
                               parents: ["Failure paths"], parentID: "W-046", request: timeoutRequest,
                               task: "Cover timeout behavior before headers, after headers, and after the first body chunk.\nReport any ambiguous cases.",
                               output: timeoutOutput)
                    ])
            ])
        let wall = staged(concept, stage: stage, store: store, run: run)
        let lead = coordinator(store, runID: "R-042", id: "W-042", name: "Claude Code", client: .claude,
                               run: run, task: assignment, started: "14:08:02", output: coordinatorOutput)
        return RunContent(
            id: "R-042", shortID: "R-042", project: "Relay", path: NSHomeDirectory() + "/Developer/relay",
            title: run, task: assignment, client: .claude, branch: "main", startedAt: "14:08",
            status: .running, canStop: true, coordinator: lead, wall: wall,
            awaiting: wall.workers.compactMap(\.request))
    }

    /// The concept's wall cut down or filled out for a preview wall stage. Workers keep their IDs
    /// and their order from stage to stage, as a run's workers do.
    private static func staged(_ concept: WallLayout, stage: PreviewWallStage, store: PreviewStore, run: String) -> WallLayout {
        switch stage {
        case .concept: return concept
        case .none, .cleared: return WallLayout()
        case .one, .finished, .disconnected: return WallLayout(leaves: Array(concept.leaves.prefix(1)))
        case .two: return WallLayout(leaves: Array(concept.leaves.prefix(2)))
        case .three: return WallLayout(leaves: concept.leaves)
        case .regrouped:
            let nested = worker(store, id: "W-065", name: "Counter names", client: .codex, host: .build01,
                                branch: "feat/telemetry", state: .working, started: "14:17:44", run: run,
                                parents: ["Retry telemetry"], parentID: "W-044",
                                task: "Check the new counter names against the metrics naming guide.",
                                output: telemetryOutput)
            return WallLayout(leaves: [concept.leaves[0], concept.leaves[2]],
                              groups: [WorkerGroup(parent: concept.leaves[1], members: [nested])])
        case .many:
            let more = [
                worker(store, id: "W-061", name: "Budget accounting", client: .codex, host: .macStudio,
                       branch: "feat/budget", state: .working, started: "14:17:02", run: run,
                       task: "Track the retry budget per request and release it when the request ends.",
                       output: backoffOutput),
                worker(store, id: "W-062", name: "Idempotency keys", client: .claude, host: .build01,
                       branch: "feat/idempotency", state: .idle, started: "14:17:09", run: run,
                       task: "List the calls that carry an idempotency key and confirm each is safe to retry.",
                       output: compatibilityOutput),
                worker(store, id: "W-063", name: "Circuit breaker", client: .codex, host: .lab02,
                       branch: "feat/breaker", state: .working, started: "14:17:21", run: run,
                       task: "Open the circuit after repeated upstream failures and close it on the first success.",
                       output: telemetryOutput),
                worker(store, id: "W-064", name: "Changelog", client: .mcp, host: .macStudio,
                       branch: "main", state: .completed, started: "14:17:30", run: run,
                       task: "Describe the new retry defaults for the release notes.",
                       output: compatibilityOutput)
            ]
            return WallLayout(leaves: concept.leaves + more, groups: concept.groups)
        case .nested:
            // A true hierarchy under Failure paths: two direct children, one with two of its own.
            guard let group = concept.groups.first else { return concept }
            let branch = ["Failure paths", "Partial bodies"]
            let deeper = [
                worker(store, id: "W-066", name: "Partial bodies", client: .claude, host: .build01,
                       branch: "main", state: .working, started: "14:13:05", run: run,
                       parents: ["Failure paths"], parentID: "W-046",
                       task: "Decide what a retry may do once part of a response body has arrived. Delegate the cases that need a test.",
                       output: failurePathsOutput),
                worker(store, id: "W-067", name: "Chunk boundaries", client: .codex, host: .build01,
                       branch: "main", state: .working, started: "14:13:52", run: run,
                       parents: branch, parentID: "W-066",
                       task: "Test a retry that starts between two body chunks.",
                       output: telemetryOutput),
                worker(store, id: "W-068", name: "Trailer handling", client: .codex, host: .lab02,
                       branch: "main", state: .idle, started: "14:14:10", run: run,
                       parents: branch, parentID: "W-066",
                       task: "Check that trailers from a failed attempt never reach the caller.",
                       output: compatibilityOutput)
            ]
            return WallLayout(leaves: concept.leaves,
                              groups: [WorkerGroup(parent: group.parent, members: group.members + deeper)])
        }
    }

    private static func eventSchemaRun(_ store: PreviewStore) -> RunContent {
        let run = "Event schema"
        let task = "Define the event schema and settle ownership of the fields clients emit."
        let wall = WallLayout(
            leaves: [
                worker(store, id: "W-052", name: "Field ownership", client: .claude, host: .macStudio,
                       branch: "main", state: .needsInput, started: "14:05:11", run: run, request: fieldOwnershipRequest,
                       task: "Trace public event payloads and recommend which side should define field names.",
                       output: fieldOwnershipOutput),
                worker(store, id: "W-053", name: "Schema migration", client: .codex, host: .lab02,
                       branch: "main", state: .working, started: "14:06:40", run: run,
                       task: "Check that existing consumers accept both field names during the migration.",
                       output: schemaMigrationOutput)
            ])
        let lead = coordinator(store, runID: "R-039", id: "W-050", name: "Codex", client: .codex,
                               run: run, task: task, started: "14:03:17", output: eventCoordinatorOutput)
        return RunContent(
            id: "R-039", shortID: "R-039", project: "Relay", path: NSHomeDirectory() + "/Developer/relay",
            title: run, task: task, client: .codex, branch: "main", startedAt: "14:03",
            status: .running, canStop: true, coordinator: lead, wall: wall,
            awaiting: wall.workers.compactMap(\.request))
    }

    // MARK: Sample workers

    /// A sample worker with the developer's in-memory changes applied: an answered request, input
    /// control, typed lines, interrupt and stop, and the changing tail while live activity is on.
    /// A sample execution host. Its platform is stated here as explicit fixture metadata, the way
    /// a host record would carry it; nothing reads the platform out of the name.
    private struct SampleHost {
        let name: String
        let platform: HostPlatform

        /// The Mac that Commander runs on.
        static let macStudio = SampleHost(name: "Mac Studio", platform: .localMac)
        /// A Linux build host reached over SSH.
        static let build01 = SampleHost(name: "build-01", platform: .remoteLinux)
        /// A second Mac reached over SSH.
        static let lab02 = SampleHost(name: "lab-02", platform: .remoteMac)
    }

    private static func worker(_ store: PreviewStore, id: String, name: String, client: AgentClient, host: SampleHost,
                               branch: String, state: TaskState, started: String, run: String,
                               parents: [String] = [], parentID: String? = nil, request: RequestPresentation? = nil,
                               disconnected: Bool = false,
                               task: String, output: String) -> WorkerPresentation {
        let holder = parents.last ?? run
        var output = output
        var state = state
        let transcript = ConversationFixture.transcript(workerID: id)
        var pending = request.map { request in
            var pending = withSampleConnection(request)
            var console = pending.console
            console.contextEntries = TranscriptEntry.recent(transcript)
            console.turnEntries = TranscriptEntry.currentTurn(transcript)
            pending.details = console.details
            return pending
        }
        var error: String? = nil
        if let asked = request, let answer = store.answers[asked.id] {
            pending = nil
            state = .working
            output += "\n\n14:19:02 YOU\n\(answer)\n\nApplying the decision and continuing."
        }
        for line in store.typed[id] ?? [] { output += "\n$ \(line)" }
        if store.stopped.contains(id) {
            state = .stopped
            output += "\n\nWorker stopped from Commander."
        } else if store.interrupted.contains(id) {
            state = .idle
            output += "\n\n^C Turn interrupted from Commander."
        } else if id == disconnectedWorkerID || disconnected {
            // The worker keeps its last output and its pending request; only the connection changed.
            state = .disconnected
            error = disconnectReason(host: host.name)
        } else if state == .working, let script = liveScripts[id] {
            for line in script.prefix(store.liveTick % (script.count + 1)) { output += "\n" + line }
        }
        // As the service's control record would decide it: while the developer controls the
        // worker its request is theirs; handed back, the same request is its owner's again and
        // stays on the worker as status.
        let held = holds(id, store: store)
        let control = held ? InputControl.held : InputControl.observing(holder: holder)
        return WorkerPresentation(
            id: id, shortID: id, name: name, client: client, host: host.name, platform: host.platform,
            location: branch, locationIsBranch: true, task: task, output: output, error: error,
            state: state, isCoordinator: false, lineage: [run] + parents + [name], parentID: parentID,
            control: control, request: held ? pending : nil, startedAt: started,
            // Only the link changed: status, output and the pending request are as they were.
            hostIsReconnecting: id == reconnectingWorkerID && state != .stopped,
            session: SourceFixture.session(workerID: id, client: client),
            observedRequests: held ? [] : (pending.map { [$0] } ?? []),
            details: WorkerConsolePresentation(
                transcript: transcript,
                unconfirmedReply: id == unconfirmedWorkerID ? "Q-016" : nil,
                inputOwner: held ? nil : WorkerInputOwner(parentName: parents.last)).details)
    }

    private static func coordinator(_ store: PreviewStore, runID: String, id: String, name: String,
                                    client: AgentClient, run: String, task: String, started: String,
                                    output: String) -> WorkerPresentation {
        var output = output
        for note in store.coordinatorNotes[runID] ?? [] { output += "\n\n14:19:10 YOU\n\(note)" }
        return WorkerPresentation(
            id: id, shortID: id, name: name, client: client,
            host: SampleHost.macStudio.name, platform: SampleHost.macStudio.platform,
            location: "main", locationIsBranch: true, task: task, output: output, error: nil,
            state: .working, isCoordinator: true, lineage: [run],
            control: .observing(holder: name), request: nil, startedAt: started,
            session: SourceFixture.session(workerID: id, client: client),
            details: WorkerConsolePresentation(transcript: ConversationFixture.transcript(workerID: id)).details)
    }

    /// Lines that arrive one at a time on working tiles while live activity is on.
    private static let liveScripts: [String: [String]] = [
        "W-043": ["✓ delay doubles until the cap", "✓ jitter is deterministic under a seed", "", "$ pnpm lint retry/"],
        "W-044": ["✓ retry_attempt_total increments", "✓ retry_exhausted_total increments", "", "$ pnpm test telemetry"],
        "W-046": ["", "Waiting for Timeout cases…", "Drafting the eligibility table."],
        "W-053": ["✓ consumer billing accepts sourceName", "✓ consumer audit accepts sourceName"]
    ]

    private static let assignment: String = {
        let short = "Plan and implement a retry policy for upstream requests. Keep non-idempotent calls safe."
        guard ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_ASSIGNMENT"] == "long" else { return short }
        // Long enough to wrap and scroll in the assignment sheet, with a line that has no spaces
        // and a last line that shows the end was reached.
        let steps = (1...40).map { step in
            "\(step). Review failure path \(step): state which calls are safe to retry, the budget each "
                + "request keeps, and the test that proves it. Report anything ambiguous before changing it."
        }
        return ([short, "", "relay/internal/upstream/retry/" + String(repeating: "policy_", count: 30) + "test.go", ""]
                + steps + ["", "End of assignment."]).joined(separator: "\n")
    }()

    private static let timeoutRequest = RequestPresentation(
        id: "Q-018", shortID: "Q-018",
        question: "Should the client retry after response body bytes have already been delivered?",
        workerID: "W-047", workerName: "Timeout cases", workerIsCoordinator: false, client: .codex,
        runID: "R-042", runTitle: "Retry policy", project: "Relay",
        host: SampleHost.build01.name, platform: SampleHost.build01.platform,
        inputHolder: "Failure paths",
        contextTail: ["$ pnpm test timeout", "✓ connection can retry"],
        workerSession: SourceFixture.session(workerID: "W-047", client: .codex))

    private static let fieldOwnershipRequest = RequestPresentation(
        id: "Q-021", shortID: "Q-021",
        question: "Should the server or client own the emitted field names?",
        workerID: "W-052", workerName: "Field ownership", workerIsCoordinator: false, client: .claude,
        runID: "R-039", runTitle: "Event schema", project: "Relay",
        host: SampleHost.macStudio.name, platform: SampleHost.macStudio.platform,
        inputHolder: "Event schema",
        contextTail: ["$ rg 'source_name' packages/events", "emit.ts:42 · source_name"],
        workerSession: SourceFixture.session(workerID: "W-052", client: .claude))

    private static let coordinatorOutput = """
    14:08:07 CLAUDE CODE
    I’ll map the failure paths first, then split the
    backoff and telemetry changes into separate worktrees.

    ▸ delegate Backoff strategy  ✓ done
      Codex · Mac Studio
    ▸ delegate Failure paths  ✓ done
      Claude Code · build-01
    ▸ delegate Retry telemetry  ✓ done
      Codex · build-01
    ▸ delegate API compatibility  ✓ done
      MCP client · Mac Studio

    14:16:28 CLAUDE CODE
    The retry budget is scoped per request. The remaining
    decision is whether a partially consumed response can
    be retried.
    """

    private static let eventCoordinatorOutput = """
    14:03:22 CODEX
    I’ll compare the producer contract with existing
    consumers, then reconcile the field names.

    ▸ delegate Field ownership  ✓ done
      Claude Code · Mac Studio
    ▸ delegate Schema migration  ✓ done
      Codex · lab-02

    14:18:05 CODEX
    Both contracts allow a field rename. Ownership
    determines which implementation changes first.
    """

    private static let backoffOutput = """
    ▾ shell $ git diff --stat  ✓ done
    │ retry/backoff.ts  | 42 ++++++
    │ retry/budget.ts   | 18 +++
    │ 2 files changed

    ▾ shell $ pnpm test backoff  ✓ done
    │ ✓ jitter stays within cap
    │ ✓ budget resets per request
    """

    private static let telemetryOutput = """
    $ rg 'retry.count' src/
    src/metrics/requests.ts:41

    Editing metrics/requests.ts
    + retry_attempt_total
    + retry_exhausted_total

    Updating metric assertions…
    """

    private static let compatibilityOutput = """
    Reading public exports…

    Checked RequestOptions and
    the HTTP client constructor.

    ✓ Defaults remain compatible
    Review result sent to coordinator.
    """

    private static let failurePathsOutput = """
    Mapped retry eligibility across
    connect, headers and body reads.

    ▸ delegate Timeout cases  … running
      Validate partial-body behavior.
    """

    /// Terminal tail from the wall and PiP concepts.
    private static let timeoutTail = """
    $ pnpm test timeout
    ✓ connection can retry

    ? Should the client retry after response body bytes have
    already been delivered?
    """

    /// Expanded turn from the focused-worker concept.
    private static let timeoutTranscript = """
    14:14:03 CODEX
    Pre-header retry is covered. I’m checking the streaming path against the public client contract.

    ▸ read `retry/timeout.ts`  ✓ done
    ▾ shell $ pnpm test timeout --reporter=spec  ✓ done
    │ ✓ connect timeout retries inside the request budget
    │ ✓ exhausted retries return the upstream timeout
    │ ? partial response body • policy decision required

    14:16:28 CODEX
    The partial-body case needs a policy decision before I change `retry/timeout.ts`.
    """

    /// Expanded turn from the switch-to-run concept.
    private static let fieldOwnershipOutput = """
    14:16:40 CLAUDE CODE
    The producer emits `source_name`; the client maps it to `sourceName`. Moving ownership determines where future aliases live.

    ▾ shell $ rg 'source_name|sourceName' packages/  ✓ done
    │ packages/events/emit.ts:42       source_name
    │ packages/client/normalize.ts:18  sourceName
    """

    private static let schemaMigrationOutput = """
    $ pnpm migrate --dry-run
    Reading schema/events.json

    ✓ 3 consumers accept both field names
    Waiting for the ownership decision…
    """

    /// Capabilities drawn in the start-run concept that the local service does not offer yet.
    static let referenceRunSetup = RunSetupCapabilities(
        localHostName: "Mac Studio",
        coordinatorModel: "Sonnet",
        allowedClients: ["Claude Code", "Codex", "Generic MCP client"],
        allowedModels: "Sonnet · Codex default",
        workerLimit: "10 across all levels",
        disconnectChoices: [
            .init(id: "finish", title: "Finish current assignments",
                  detail: "Hold new delegation until the host reconnects.", isSelected: true),
            .init(id: "continue", title: "Continue where supported",
                  detail: "Allow reachable helpers to delegate within this run’s limits.", isSelected: false)
        ],
        remoteHosts: [
            .init(id: "build-01", symbol: "server.rack", name: "build-01", detail: "SSH · persistent helper")
        ],
        previewRows: [
            .init(key: "Project / branch", value: "Relay · main"),
            .init(key: "Run ID", value: "R-042", monospaced: true),
            .init(key: "Root assignment", value: "A-042", monospaced: true),
            .init(key: "Allowed hosts", value: "Mac Studio · build-01")
        ],
        delegation: .init(title: "Commander MCP connected",
                          detail: "Claude Code can delegate workers into this run."),
        limitsNote: "Limits apply to every descendant, including workers launched by another worker.",
        footerNote: "Run policy applies from launch.",
        showsTaskEditor: false)
}
