import SwiftUI

// ATOMIC LEVEL: Values (the Hosts system plugin).
// What Hosts contributes to the main window, in one place: the Hosts place in the Workspace
// group and the page that draws it. The shell reaches both through the contribution registry
// (ShellContributions.swift, ShellPages.swift). Hosts names no command.

struct HostsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.hosts"
    let name = "Hosts"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        guard state.showsHosts else { return NavigationContribution() }
        let place = CommanderPlace(id: LiveShell.hosts, title: "Hosts", mark: .symbol("desktopcomputer"), figure: state.serviceHost)
        return NavigationContribution(places: [.init(place: place, group: SystemPlugins.workspaceGroup, order: 50)])
    }

    // MARK: Pages

    /// Without a host list the page has nothing to draw, and the place keeps the placeholder.
    var pages: [PageContribution] {
        [PageContribution("\(id).hosts", places: [LiveShell.hosts]) { context in
            context.shell.hosts.map { AnyView(CommanderHostsPage(hosts: $0)) }
        }]
    }
}
