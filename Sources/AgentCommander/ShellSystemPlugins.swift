import Foundation

// ATOMIC LEVEL: Values (main-window shell, the system plugins' navigation).
// Each system feature registers its modes, groups and places here. The values are the ones the
// live window drew before the registry: the same IDs, titles, marks, counts and order.
//
//   SystemPlugins.all    the compiled-in plugins, in registration order
//   Agents               the Agents mode: Runs, New run, Open folder…, and the Projects group
//   Needs you            the Needs you place and the pinned inbox
//   Hosts                the Hosts place
//   Network              the Network mode and its eight places
//   People               the People mode and the profile row
//   Teams                the Teams mode: the workspaces, then the team tools
//   Harnesses, Plugins   their modes; Plugins also hosts third-party places
//   Settings             the Settings mode, at the foot of the rail
//   Appearance           no place: the Black glass and Console themes, and the three
//                        navigation layouts
//
// A mode's `order` fixes its cell on the rail, so its ⌘-number never moves.
// Each plugin's pages are registered in ShellPages.swift and its commands, with their default
// keys, in CockpitShortcuts.swift. Themes merge by the rules in ThemeContributions.swift and
// layouts by the rules in LayoutContributions.swift.

enum SystemPlugins {
    static let all: [any CommanderSystemPlugin] = [
        AgentsSystemPlugin(), NeedsYouSystemPlugin(), HostsSystemPlugin(), NetworkSystemPlugin(),
        PeopleSystemPlugin(), TeamsSystemPlugin(), HarnessesSystemPlugin(), PluginsSystemPlugin(),
        SettingsSystemPlugin(), AppearanceSystemPlugin()
    ]

    /// The Agents mode's first section. Needs you and Hosts place a row in it.
    static let workspaceGroup = "workspace"

    /// A row of a mode's context list.
    fileprivate static func row(_ id: String, _ title: String, _ symbol: String, count: Int = 0, figure: String? = nil,
                                hot: Bool = false, noun: String = "waiting") -> CommanderPlace {
        CommanderPlace(id: id, title: title, mark: .symbol(symbol), count: count, figure: figure,
                       isHot: hot && count > 0, isDetail: true, countNoun: noun)
    }
}

extension ContributionRegistry {
    /// The registry of the live window: every system plugin, and no third party yet.
    static let system = ContributionRegistry(system: SystemPlugins.all)
}

struct AgentsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.agents"
    let name = "Agents"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let group = SystemPlugins.workspaceGroup
        var places = [
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.wall, title: "Runs", mark: .symbol("rectangle.split.2x1"),
                                                               count: state.runCount, countNoun: "runs"), group: group, order: 20),
            // A run can't start while the local service is offline, so the row is off like ⌘N.
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.newRun, title: "New run", mark: .symbol("plus"),
                                                               isDisabled: !state.isOnline), group: group, order: 30)
        ]
        if state.canOpenFolder {
            // A folder can't be recorded while the service is offline either.
            places.append(NavigationContribution.Place(
                place: CommanderPlace(id: LiveShell.openFolder, title: "Open folder…", mark: .symbol("folder.badge.plus"),
                                      isDisabled: !state.isOnline), group: group, order: 40))
        }
        places += state.projects.map { entry in
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.project(entry.key), title: entry.name,
                                                               mark: .letter(String(entry.name.prefix(1)).uppercased()), canShare: true),
                                         group: "projects")
        }
        return NavigationContribution(
            modes: [.init(id: "agents", title: "Agents", symbol: "terminal", order: 100)],
            groups: [.init(id: group, title: "Workspace", mode: "agents", order: 10),
                     .init(id: "projects", title: "Projects", mode: "agents", order: 20)],
            places: places)
    }
}

struct NeedsYouSystemPlugin: CommanderSystemPlugin {
    let id = "commander.needs-you"
    let name = "Needs you"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let place = CommanderPlace(id: LiveShell.needsYou, title: "Needs you", mark: .symbol("tray"),
                                   count: state.needsYou, isHot: state.needsYou > 0)
        return NavigationContribution(places: [.init(place: place, group: SystemPlugins.workspaceGroup, order: 10)],
                                      inbox: CommanderInbox(placeID: LiveShell.needsYou, absorbs: [LiveShell.approvals]))
    }
}

struct HostsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.hosts"
    let name = "Hosts"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        guard state.showsHosts else { return NavigationContribution() }
        let place = CommanderPlace(id: LiveShell.hosts, title: "Hosts", mark: .symbol("desktopcomputer"), figure: state.serviceHost)
        return NavigationContribution(places: [.init(place: place, group: SystemPlugins.workspaceGroup, order: 50)])
    }
}

struct NetworkSystemPlugin: CommanderSystemPlugin {
    let id = "commander.network"
    let name = "Network"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let network = state.network, health = network.health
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

struct PeopleSystemPlugin: CommanderSystemPlugin {
    let id = "commander.people"
    let name = "People"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let place = SystemPlugins.row(LiveShell.people, "People", "person.2", count: state.network.friendsOnline, noun: "friends online")
        let mode = CommanderMode(id: "people", title: "People", symbol: "person.2", sections: [
            CommanderPlaceGroup(id: "people", title: "People", placeIDs: [place.id])
        ])
        var contribution = NavigationContribution(mode: mode, order: 300, places: [place])
        contribution.profile = state.network.profile
        return contribution
    }
}

struct TeamsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.teams"
    let name = "Teams"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let network = state.network
        let teams = network.workspaces.map { pending in
            CommanderPlace(id: LiveShell.team(pending), title: pending.item.name.multiplayerDisplay,
                           mark: .letter(String(pending.item.name.prefix(1)).uppercased()),
                           count: pending.item.claims.count, countNoun: pending.item.claims.count == 1 ? "claim" : "claims")
        }
        // The Workspaces row stands in while the person works in no workspace.
        let workspaces = teams.isEmpty ? [SystemPlugins.row(LiveShell.workspaces, "Workspaces", "rectangle.3.group")] : teams
        let mode = CommanderMode(id: "teams", title: "Teams", symbol: "rectangle.3.group",
                                 sections: LiveShell.teamsSections(workspaces: workspaces.map(\.id), isAdmin: network.isAdmin))
        return NavigationContribution(mode: mode, order: 400,
                                      places: workspaces + LiveShell.teamTools(isAdmin: network.isAdmin, requests: network.membershipRequests))
    }
}

struct HarnessesSystemPlugin: CommanderSystemPlugin {
    let id = "commander.harnesses"
    let name = "Harnesses"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        NavigationContribution(mode: HarnessPlace.mode(state.harnesses), order: 500, places: HarnessPlace.places(state.harnesses))
    }
}

struct PluginsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.plugins"
    let name = "Plugins"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        NavigationContribution(mode: PluginPlace.mode(state.plugins), order: 600, places: PluginPlace.places(state.plugins),
                               hostsPluginPlaces: true)
    }
}

struct SettingsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.settings"
    let name = "Settings"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let place = CommanderPlace(id: LiveShell.settings, title: "Settings", mark: .symbol("gearshape"))
        let mode = CommanderMode(id: LiveShell.settings, title: "Settings", symbol: "gearshape", sections: [
            CommanderPlaceGroup(id: LiveShell.settings, title: "Settings", placeIDs: [place.id])
        ], isTrailing: true)
        return NavigationContribution(mode: mode, places: [place])
    }
}

/// The built-in themes, as the tokens in ThemeTokens.swift hold them, and the host's three
/// navigation templates as layouts. Preferences lists them first, and they draw with the service
/// stopped. The mode rail comes first: it is the layout until the person chooses another.
struct AppearanceSystemPlugin: CommanderSystemPlugin {
    let id = "commander.appearance"
    let name = "Appearance"

    var themes: [ThemeContribution] {
        [ThemeContribution(theme: .blackGlass, detail: "Glass navigation, rounded cards and soft depth."),
         ThemeContribution(theme: .console, detail: "Hairline grids, square corners and monospaced data.")]
    }

    var layouts: [LayoutContribution] {
        [LayoutContribution(id: .modeRail, title: NavigationTemplate.modeRail.title, layout: NavigationLayout(template: .modeRail),
                            detail: "A rail of modes beside the chosen mode’s places."),
         LayoutContribution(id: .groupedSidebar, title: NavigationTemplate.groupedSidebar.title,
                            layout: NavigationLayout(template: .groupedSidebar),
                            detail: "Every place in one list, grouped as the modes group them."),
         LayoutContribution(id: .needsYouFirst, title: NavigationTemplate.needsYouFirst.title,
                            layout: NavigationLayout(template: .needsYouFirst),
                            detail: "The inbox pinned on top, groups that fold, and your presence at the foot.")]
    }
}
