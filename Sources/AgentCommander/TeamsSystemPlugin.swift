import SwiftUI

// ATOMIC LEVEL: Values (the Teams system plugin).
// What Teams contributes to the main window, in one place: its mode with the workspaces and the
// team tools, the page that draws them, and the mode's key. The shell reaches all of it through
// the contribution registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

/// The page that draws one window's Teams places: a workspace or a team tool.
@MainActor final class TeamsWindowSession: WindowSession {
    let page: NetworkWindowSession.Page

    init(page: @escaping NetworkWindowSession.Page) { self.page = page }
}

struct TeamsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.teams"
    let id = TeamsSystemPlugin.pluginID
    let name = "Teams"

    static func workspaceNavigation(_ workspaces: [MultiplayerPending<MultiplayerWorkspace>]) -> [ShellNetwork.Workspace] {
        workspaces.map { pending in
            ShellNetwork.Workspace(id: pending.id, name: pending.item.name, claimCount: pending.item.claims.count)
        }
    }

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        // The workspaces and the admin's requests are the network's.
        let network = state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] ?? ShellNetwork()
        let linkedKey = state.requestedPlace.flatMap(TeamsPlace.linkedWorkspaceKey)
        let teams = network.workspaces.map { workspace in
            let place = LiveShell.team(workspace)
            let key = TeamsPlace.workspaceKey(of: place)
            let selection = key == linkedKey ? state.requestedPlace ?? place : place
            return CommanderPlace(id: selection, title: workspace.name.multiplayerDisplay,
                           mark: .letter(String(workspace.name.prefix(1)).uppercased()),
                           count: workspace.claimCount, countNoun: workspace.claimCount == 1 ? "claim" : "claims")
        }
        // The Workspaces row stands in while the person works in no workspace.
        var workspaces = teams.isEmpty ? [SystemPlugins.row(LiveShell.workspaces, "Workspaces", "rectangle.3.group")] : teams
        if let place = state.requestedPlace,
           (place == TeamsPlace.workspaceLink || linkedKey != nil), !workspaces.contains(where: { $0.id == place }) {
            workspaces.append(SystemPlugins.row(place, "Workspace link", "link"))
        }
        let mode = CommanderMode(id: "teams", title: "Teams", symbol: "rectangle.3.group",
                                 sections: LiveShell.teamsSections(workspaces: workspaces.map(\.id), isAdmin: network.isAdmin))
        return NavigationContribution(mode: mode, order: 400,
                                      places: workspaces + LiveShell.teamTools(isAdmin: network.isAdmin, requests: network.membershipRequests))
    }

    /// A missing Teams place falls back to the first listed workspace or Workspaces.
    func fallbackPlace(for place: String, in state: ShellNavigationState) -> String? {
        guard TeamsPlace.hasPage(place) else { return nil }
        let network = state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] ?? ShellNetwork()
        return network.workspaces.first.map(LiveShell.team) ?? LiveShell.workspaces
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
