import SwiftUI

// ATOMIC LEVEL: Values (the Needs you system plugin, issue #317).
// What Needs you contributes to the main window's navigation and page router: its place in the
// Workspace group with the pinned inbox, counted from its own input, and the inbox page. The
// shell reaches both through the contribution registry (ShellContributions.swift,
// ShellPages.swift).
//
//   NeedsYouNavigationInput   how many requests wait now
//   NeedsYouSystemPlugin      the plugin's ID, its place, the inbox and the inbox page
//
// The plugin's commands are in NeedsYouCommands.swift and its overlays in NeedsYouOverlays.swift.
// The composition root (SystemPluginList.swift) lists the plugin, sets its input and registers
// the page's builder.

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

// MARK: The page

extension NeedsYouSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution(Self.inboxPage, places: [LiveShell.needsYou]) { $0.cockpit.page(Self.inboxPage) }]
    }
}
