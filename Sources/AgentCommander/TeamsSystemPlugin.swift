import SwiftUI

// ATOMIC LEVEL: Values (the Teams system plugin).
// What Teams contributes to the main window, in one place: its mode with the workspaces and the
// team tools, the page that draws them, and the mode's key. The shell reaches all of it through
// the contribution registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

/// The page that draws one window's Teams places: a workspace or a team tool.
@MainActor final class TeamsWindowSession: WindowSession {
    let page: NetworkWindowSession.Page
    let linkedPlace: @MainActor () -> String?

    init(page: @escaping NetworkWindowSession.Page, linkedPlace: @escaping @MainActor () -> String? = { nil }) {
        self.page = page
        self.linkedPlace = linkedPlace
    }
}

struct TeamsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.teams"
    static let linkedWorkspaceNavigationKey = pluginID + ".linked-workspace"
    let id = TeamsSystemPlugin.pluginID
    let name = "Teams"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        // The workspaces and the admin's requests are the network's.
        let network = state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] ?? ShellNetwork()
        let teams = network.workspaces.map { pending in
            CommanderPlace(id: LiveShell.team(pending), title: pending.item.name.multiplayerDisplay,
                           mark: .letter(String(pending.item.name.prefix(1)).uppercased()),
                           count: pending.item.claims.count, countNoun: pending.item.claims.count == 1 ? "claim" : "claims")
        }
        // The Workspaces row stands in while the person works in no workspace.
        var workspaces = teams.isEmpty ? [SystemPlugins.row(LiveShell.workspaces, "Workspaces", "rectangle.3.group")] : teams
        if let place = state.requestedPlace,
           place == TeamsPlace.workspaceLink ||
            (place == state[Self.linkedWorkspaceNavigationKey, as: String.self] && !workspaces.contains { $0.id == place }) {
            workspaces.append(SystemPlugins.row(place, "Workspace link", "link"))
        }
        let mode = CommanderMode(id: "teams", title: "Teams", symbol: "rectangle.3.group",
                                 sections: LiveShell.teamsSections(workspaces: workspaces.map(\.id), isAdmin: network.isAdmin))
        return NavigationContribution(mode: mode, order: 400,
                                      places: workspaces + LiveShell.teamTools(isAdmin: network.isAdmin, requests: network.membershipRequests))
    }

    // MARK: Pages

    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { TeamsPlace.hasPage($0) }) { context in
            context.shell.sessions.session(TeamsWindowSession.self, for: TeamsSystemPlugin.pluginID)?
                .page(context.place, context.show)
        }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(3, name)] }
}

// MARK: The Teams places

extension LiveShell {
    /// A place of the Teams mode: a workspace, the row shown while there is none, or a team tool.
    static func isTeamsPlace(_ id: String) -> Bool { TeamsPlace.hasPage(id) }

    /// The team tools as places. Admin is listed only for an admin, and counts the membership
    /// requests waiting on them.
    static func teamTools(isAdmin: Bool, requests: Int = 0) -> [CommanderPlace] {
        TeamsPlace.tools.filter { isAdmin || $0 != TeamsPlace.admin }.map {
            let waiting = $0 == TeamsPlace.admin ? requests : 0
            return CommanderPlace(id: $0, title: TeamsPlace.title($0), mark: .symbol(TeamsPlace.symbol($0)), count: waiting,
                                  isHot: waiting > 0, isDetail: true, countNoun: waiting == 1 ? "request waiting" : "requests waiting")
        }
    }

    /// The Teams mode's context list: the workspaces, then the team tools.
    static func teamsSections(workspaces: [String], isAdmin: Bool) -> [CommanderPlaceGroup] {
        [CommanderPlaceGroup(id: "teams", title: "Workspaces", placeIDs: workspaces),
         CommanderPlaceGroup(id: "team-tools", title: "Team tools", placeIDs: teamTools(isAdmin: isAdmin).map(\.id))]
    }
}
