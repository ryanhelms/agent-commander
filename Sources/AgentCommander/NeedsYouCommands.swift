import SwiftUI

// ATOMIC LEVEL: Values (the Needs you command).
// Next request, its default key, and what it does in a window. The Needs you plugin value is
// still declared with the shell (ShellSystemPlugins.swift); its command lives here, with the
// feature, and the shell reaches it through the contribution registry (CockpitShortcuts.swift).

/// The Needs you command, named by the plugin and the command's own ID.
extension CockpitCommand {
    static let nextRequest = CockpitCommand.contribution(plugin: "commander.needs-you", id: "next-request")
}

extension NeedsYouSystemPlugin {
    static let nextRequest = CockpitShortcut(.nextRequest, "Next request", "a", [.command, .shift])

    var commands: [CockpitShortcut] { [Self.nextRequest] }

    /// What Next request does in a window. The legacy Attention row carries ⇧⌘A itself. A
    /// supplied navigation model and the shell have their own rows, so the window binds the key
    /// for them. The handler steps to a pending request, and does nothing when none waits.
    @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction] {
        [.nextRequest: CockpitCommandAction(isEnabled: { window.fixtureNavigation != nil || window.shell != nil },
                                            perform: { window.nextRequest() })]
    }
}

/// The Needs you key as its plugin declares it.
extension CockpitShortcuts {
    static let nextRequest = NeedsYouSystemPlugin.nextRequest
}
