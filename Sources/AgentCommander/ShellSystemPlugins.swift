import Foundation

// ATOMIC LEVEL: Values (main-window shell, the system plugins' navigation).
// Each system feature registers its modes, groups and places. The values are the ones the live
// window drew before the registry: the same IDs, titles, marks, counts and order.
//
//   SystemPlugins        the shared values: the Workspace group and a context-list row. The
//                        compiled-in list, `SystemPlugins.all`, is in SystemPluginList.swift
//   Needs you            the Needs you place and the pinned inbox, counted from its own input
//   Network              the Network mode and its eight places. The window's network session
//                        is beside the values it reads, in ShellLive.swift
//
// The other plugins hold their navigation, pages and commands in their own files:
// AgentsSystemPlugin.swift, CommanderHostsSystemPlugin.swift, PeopleSystemPlugin.swift,
// TeamsSystemPlugin.swift, HarnessSystemPlugin.swift, PluginsSystemPlugin.swift,
// InboxSystemPlugin.swift, SettingsSystemPlugin.swift and AppearanceSystemPlugin.swift.
//
// A mode's `order` fixes its cell on the rail, so its ⌘-number never moves.
// A plugin still declared here has its pages in ShellPages.swift and its commands, with their
// default keys, in CockpitShortcuts.swift.

enum SystemPlugins {
    /// The Agents mode's first section. Needs you and Hosts place a row in it.
    static let workspaceGroup = "workspace"

    /// A row of a mode's context list.
    static func row(_ id: String, _ title: String, _ symbol: String, count: Int = 0, figure: String? = nil,
                                hot: Bool = false, noun: String = "waiting") -> CommanderPlace {
        CommanderPlace(id: id, title: title, mark: .symbol(symbol), count: count, figure: figure,
                       isHot: hot && count > 0, isDetail: true, countNoun: noun)
    }
}

extension ContributionRegistry {
    /// The registry of the live window: every system plugin, and no third party yet.
    static let system = ContributionRegistry(system: SystemPlugins.all)
}

/// What Needs you reads to build its place: how many requests wait now.
struct NeedsYouNavigationInput: Equatable {
    var waiting = 0
}

struct NeedsYouSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.needs-you"
    /// The inbox page. The window draws it from its own requests and drafts (CockpitPages).
    static let inboxPage = "\(pluginID).inbox"
    let id = NeedsYouSystemPlugin.pluginID
    let name = "Needs you"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let waiting = state[id, as: NeedsYouNavigationInput.self]?.waiting ?? 0
        let place = CommanderPlace(id: LiveShell.needsYou, title: "Needs you", mark: .symbol("tray"),
                                   count: waiting, isHot: waiting > 0)
        return NavigationContribution(places: [.init(place: place, group: SystemPlugins.workspaceGroup, order: 10)],
                                      inbox: CommanderInbox(placeID: LiveShell.needsYou, absorbs: [LiveShell.approvals]))
    }
}

struct NetworkSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.network"
    let id = NetworkSystemPlugin.pluginID
    let name = "Network"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let network = state[id, as: ShellNetwork.self] ?? ShellNetwork(), health = network.health
        let places = [
            SystemPlugins.row(LiveShell.servers, "Servers", "server.rack", figure: health.total > 0 ? health.figure : nil),
            SystemPlugins.row("network.directory", "Directory", "magnifyingglass"),
            SystemPlugins.row(LiveShell.approvals, "Approvals", "checkmark.shield", count: network.waitingApprovals.count, hot: true),
            SystemPlugins.row("network.handoffs", "Hand-offs", "arrow.up.right", count: network.sent, noun: "sent"),
            SystemPlugins.row("network.threads", "Threads", "bubble.left.and.bubble.right"),
            SystemPlugins.row("network.audit", "Audit", "list.bullet.rectangle"),
            SystemPlugins.row("network.fanout", "Fan-out", "arrow.triangle.branch"),
            SystemPlugins.row("network.shared", "Shared", "square.and.arrow.up.on.square")
        ]
        let mode = CommanderMode(id: "network", title: "Network", symbol: "network", sections: [
            CommanderPlaceGroup(id: "network", title: "Network", placeIDs: places.map(\.id))
        ])
        return NavigationContribution(mode: mode, order: 200, places: places)
    }
}
