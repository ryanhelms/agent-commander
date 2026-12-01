import SwiftUI

// ATOMIC LEVEL: Values (the Hosts system plugin).
// What Hosts contributes to the main window, in one place: the Hosts place in the Workspace
// group and the page that draws it. The shell reaches both through the contribution registry
// (ShellContributions.swift, ShellPages.swift). Hosts names no command.

/// What Hosts reads to build its place: whether the window lists hosts, and the one in use.
struct HostsNavigationInput: Equatable {
    var showsHosts = false
    /// The headless host in use, shown as the Hosts row's figure.
    var serviceHost: String? = nil
}

/// The services one window can talk to, and the choice of one, read from the source each time.
@MainActor final class HostsWindowSession: WindowSession {
    private let read: @MainActor () -> CommanderHostsContext?

    init(hosts: @escaping @MainActor () -> CommanderHostsContext?) { read = hosts }

    var hosts: CommanderHostsContext? { read() }
}

extension WindowSessions {
    /// Nil leaves the Hosts place out.
    var hosts: CommanderHostsContext? { session(HostsWindowSession.self, for: HostsSystemPlugin.pluginID)?.hosts }
}

struct HostsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.hosts"
    let id = HostsSystemPlugin.pluginID
    let name = "Hosts"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        guard let input = state[id, as: HostsNavigationInput.self], input.showsHosts else { return NavigationContribution() }
        let place = CommanderPlace(id: LiveShell.hosts, title: "Hosts", mark: .symbol("desktopcomputer"), figure: input.serviceHost)
        return NavigationContribution(places: [.init(place: place, group: SystemPlugins.workspaceGroup, order: 50)])
    }

    // MARK: Pages

    /// Without a host list the page has nothing to draw, and the place keeps the placeholder.
    var pages: [PageContribution] {
        [PageContribution("\(id).hosts", places: [LiveShell.hosts]) { context in
            context.shell.sessions.hosts.map { AnyView(CommanderHostsPage(hosts: $0)) }
        }]
    }
}
