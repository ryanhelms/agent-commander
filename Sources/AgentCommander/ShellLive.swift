import SwiftUI

// ATOMIC LEVEL: Values and the live page pieces (main-window shell, live).
// What the live main window needs from the network model, as plain values, and the two builders
// that turn live state into the shell's values: the navigation and the Needs you inbox. The
// Network feature projects live model values before the shell reads them. Each action returns to
// the model that owns it.
//
//   ShellNetwork          the network model's state the shell shows, as values
//   ShellContext          the window's sessions, how the toolbar is drawn and the contribution
//                         registry in force; given to CockpitScreen by the live page
//   LiveShell             place IDs, navigation(…) assembled from the contribution registry and places(…)

/// The network model's state as the main window shows it.
struct ShellNetwork: Equatable {
    /// The server facts the shell uses for names, health, and the fixed preview profile.
    struct Server: Equatable {
        let id: String
        let displayName: String
        let isOnline: Bool
        let signedInHandle: String?
    }

    /// The Teams navigation facts for one workspace.
    struct Workspace: Equatable {
        let id: String
        let name: String
        let claimCount: Int
    }

    var servers: [Server] = []
    var pendingApprovalCount = 0
    var workspaces: [Workspace] = []
    /// Everything the person sent that Hand-offs lists: hand-offs and reviews together.
    var sent = 0
    var friendsOnline = 0
    /// The person is an admin on at least one server, so Teams lists Admin. The plugin that owns
    /// the account knows it: the window's navigation inputs carry it here (SystemPluginList.swift).
    var isAdmin = false
    /// Membership requests waiting on the person, across the servers they administer.
    var membershipRequests = 0
    /// Why the last network action didn't go through.
    var failure: String?
    /// The network helper is missing or the server list can't be read.
    var isUnavailable = false

    init() {}

    var health: CommanderServerHealth {
        CommanderServerHealth(online: servers.filter(\.isOnline).count, total: servers.count)
    }
}

extension WindowSessions {
    /// The network's state now. Empty in a window without a network session.
    var network: ShellNetwork { networkSession?.network ?? ShellNetwork() }
}

/// What the live page hands the cockpit so it draws the redesigned shell. It names no feature:
/// each system plugin keeps what it reads for this window in its own session (WindowSessions.swift).
struct ShellContext {
    /// One session per system plugin, for the lifetime of the window.
    var sessions: WindowSessions
    /// `.hosted` in a window: the cockpit fills the native toolbar. `.drawn` for a headless render.
    var chrome = ShellChrome.hosted
    /// A fixed time for a render or a test. Nil reads the clock each second.
    var now: Date? = nil
    /// The contributions in force: the system plugins, and the third-party half as the service's
    /// registry last sent it (ContributionMirror.swift). The navigation and the pages come from it.
    var registry: ContributionRegistry = .system
    /// The feed of a third-party place's page (PluginPlacePage.swift). Nil leaves the placeholder.
    var pluginPages: PluginPagesContext? = nil

    /// Without sessions every system plugin shows what it shows with nothing to read.
    @MainActor init(sessions: WindowSessions = WindowSessions(), chrome: ShellChrome = .hosted, now: Date? = nil,
                    registry: ContributionRegistry = .system, pluginPages: PluginPagesContext? = nil) {
        self.sessions = sessions
        self.chrome = chrome
        self.now = now
        self.registry = registry
        self.pluginPages = pluginPages
    }
}

enum LiveShell {
    /// The coordinator wall, the run chooser, the new-run form and the empty state.
    static let wall = "runs"
    static let needsYou = "needs-you"
    static let newRun = "new-run"
    static let settings = "settings"
    /// The services the app can talk to: this Mac and the headless hosts.
    static let hosts = "hosts"
    static let people = "network.people"
    static let servers = "network.servers"
    static let approvals = "network.approvals"
    /// Shown in Teams while the person works in no workspace.
    static let workspaces = "teams.workspaces"

    /// The keys held with a mode's number. ⌘1 stays the coordinator's.
    static let modeModifiers: EventModifiers = [.command, .option]

    /// Records a folder as a project. It is an action, never the window's place.
    static let openFolder = "open-folder"

    /// A project's place, by its row's key: the project ID, or the directory of runs that name
    /// no project (`ProjectEntry.key`).
    static func project(_ key: String) -> String { "project:\(key)" }
    static func team(_ workspace: ShellNetwork.Workspace) -> String { "team:\(workspace.id)" }

    /// The key of a project place.
    static func projectKey(of placeID: String) -> String? {
        placeID.hasPrefix("project:") ? String(placeID.dropFirst("project:".count)) : nil
    }

    // MARK: Navigation

    /// The whole navigation of the live window.
    ///   Agents    Needs you, Runs, New run, Open folder, Hosts, then one place per project
    ///   Network   Servers, Directory, Approvals, Hand-offs, Threads, Audit, Fan-out, Shared
    ///   People    People
    ///   Teams     one place per workspace, then the team tools: Groups, Hosts, Knowledge, Directory
    ///             and, for an admin, Admin
    ///   Harnesses Needs sign-in (while a harness needs it), Installed, Available
    ///   Plugins   Installed, Problems (while a plugin is refused), panels, then third-party places
    ///   Inbox     Inbox: the AC Chat inbox
    ///   Settings  Settings, at the foot of the rail
    /// `place` is where the window is. A project's place shows its overview. On the wall the
    /// selected row is the open run's project, and the new-run form selects New run.
    /// `serviceHost` is the headless host in use, shown as the Hosts row's figure; `showsHosts`
    /// lists the Hosts place.
    /// `projects` is the Projects group (`ProjectEntry.list`); without it the group is the
    /// directories the runs name. `openRunID` finds the open run's project by the run itself,
    /// before its directory. `canOpenFolder` lists Open folder.
    /// `inputs` holds what the window's sessions file for their own plugins, such as the person's
    /// profile and the plugin tally. Empty lets each plugin use its default.
    /// Every mode, group and place is a contribution in `registry` (ShellContributions.swift): each
    /// system plugin gives its own from this live state, and the registry merges them in order.
    static func navigation(runs: [RunSummary], openRunPath: String?, composing: Bool, place: String,
                           needsYou: Int, network: ShellNetwork, isOnline: Bool = true,
                           showsHosts: Bool = false, serviceHost: String? = nil,
                           harnesses: HarnessTally = HarnessTally(),
                           projects entries: [ProjectEntry]? = nil, openRunID: String? = nil,
                           canOpenFolder: Bool = false,
                           inputs: ShellNavigationState = ShellNavigationState(),
                           registry: ContributionRegistry = .system) -> CommanderNavigation {
        let entries = entries ?? ProjectEntry.list(catalog: [], runs: runs)
        // The open run's project: the row that holds the run, else the row for its directory.
        let openProject = openRunID.flatMap { id in entries.first { $0.runIDs.contains(id) } }
            ?? openRunPath.flatMap { path in entries.first { $0.path == path } }
        // Each plugin reads the input filed under its own ID (SystemPluginList.swift).
        let state = ShellNavigationState.system(isOnline: isOnline, runCount: runs.count, projects: entries,
                                                canOpenFolder: canOpenFolder, needsYou: needsYou, network: network,
                                                showsHosts: showsHosts, serviceHost: serviceHost,
                                                harnesses: harnesses, inputs: inputs)
        var navigation = registry.navigation(state, selection: place)

        let known = Set(navigation.places.map(\.id))
        let selection: String
        if composing {
            selection = newRun
        } else if !known.contains(place), let fallback = registry.fallbackPlace(for: place, in: state) {
            // A place its plugin no longer lists goes where the plugin says, so its mode stays open.
            selection = fallback
        } else if place == wall || place == openFolder || !known.contains(place) {
            // Open folder is an action, so it is never where the window is.
            selection = openProject.map { project($0.key) } ?? wall
        } else {
            selection = place
        }
        navigation.selection = selection
        return navigation
    }

    /// Every place the network gives the navigation, for a request from outside the window
    /// (CommanderWindowRouter.swift). Runs and projects are the cockpit's own and are left out.
    static func places(network: ShellNetwork, inputs: ShellNavigationState = ShellNavigationState()) -> Set<String> {
        Set(navigation(runs: [], openRunPath: nil, composing: false, place: wall, needsYou: 0, network: network,
                       inputs: inputs).places.map(\.id))
    }

    /// True while the selected row means the cockpit's own canvas: the coordinator wall, the
    /// new-run form, the empty state, or a project, whose row is selected both on its overview
    /// and on the wall of one of its runs.
    static func showsWall(_ selection: String) -> Bool {
        selection == wall || selection == newRun || projectKey(of: selection) != nil
    }

    /// The project whose overview the window shows: the place names it and it is still listed.
    /// Nil on the wall, in the new-run form and once the project is gone.
    static func shownProject(place: String, composing: Bool, in projects: [ProjectEntry]) -> ProjectEntry? {
        guard !composing, let key = projectKey(of: place) else { return nil }
        return projects.first { $0.key == key }
    }

    /// What a place without a page yet says.
    static func note(for placeID: String, network: ShellNetwork) -> String {
        if network.isUnavailable { return "The network helper isn’t available on this Mac, so there is nothing to show here." }
        if network.servers.isEmpty { return "No server yet. Add one in the network panel; this page arrives with the network pages." }
        if placeID.hasPrefix("team:") { return "This workspace’s goal, claims, board and merge queue arrive with the Teams pages. Open it in the network panel until then." }
        switch placeID {
        case workspaces: return "You work in no workspace yet. Workspaces arrive here with the Teams pages."
        case people: return "Your friends, their presence and their agents arrive with the network pages. They are in the network panel until then."
        case servers: return "Server health, certificates and settings arrive with the network pages. They are in the network panel until then."
        case approvals: return "Decide these in Needs you. The full list arrives with the network pages."
        case "network.shared": return "What you share and what friends share with you arrives with the network pages."
        default: return "This page arrives with the network pages. It is in the network panel until then."
        }
    }
}
