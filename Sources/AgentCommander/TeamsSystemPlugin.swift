import SwiftUI

// ATOMIC LEVEL: Values (the Teams system plugin).
// What Teams contributes to the main window, in one place: its mode with the workspaces and the
// team tools, the page that draws them, and the mode's key. The shell reaches all of it through
// the contribution registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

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

    // MARK: Pages

    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { TeamsPlace.hasPage($0) }) { context in
            context.shell.teamsPage.map { $0(context.place, context.show) }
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
