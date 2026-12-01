import SwiftUI

// ATOMIC LEVEL: Values (the People system plugin).
// What People contributes to the main window, in one place: its mode with the People place and
// the profile row, the page that draws the place, and the mode's key. The shell reaches all of
// it through the contribution registry (ShellContributions.swift, ShellPages.swift,
// CockpitShortcuts.swift).

struct PeopleSystemPlugin: CommanderSystemPlugin {
    let id = "commander.people"
    let name = "People"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        // Friends online and the profile row are the network's.
        let network = state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] ?? ShellNetwork()
        let place = SystemPlugins.row(LiveShell.people, "People", "person.2", count: network.friendsOnline, noun: "friends online")
        let mode = CommanderMode(id: "people", title: "People", symbol: "person.2", sections: [
            CommanderPlaceGroup(id: "people", title: "People", placeIDs: [place.id])
        ])
        var contribution = NavigationContribution(mode: mode, order: 300, places: [place])
        contribution.profile = network.profile
        return contribution
    }

    // MARK: Pages

    /// People is drawn by the network page, so its state stays when the window comes from Network.
    var pages: [PageContribution] {
        [PageContribution("\(id).people", places: [NetworkPlace.people]) { context in
            context.shell.sessions.networkSession?.page.map { $0(context.place, context.show) }
        }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(2, name)] }
}
