import SwiftUI

// ATOMIC LEVEL: Values (the Needs you command and link).
// Next request, its default key, and what it does in a window. The Needs you plugin value is
// still declared with the shell (ShellSystemPlugins.swift); its command lives here, with the
// feature, and the shell reaches it through the contribution registry (CockpitShortcuts.swift).
// The plugin's link handler is here too; the app delegate asks every plugin (SingleInstanceLaunch.swift).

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

extension NeedsYouSystemPlugin {
    /// `agentcommander://needs-you?request=<ID>`: the main window opens Needs you with that
    /// request in its review. Launch Services may deliver several links at once; the first one
    /// opens. It only navigates, through the window router, so a link that arrives at a cold
    /// launch waits for the cockpit.
    @MainActor func open(urls: [URL]) {
        guard let request = CommanderExternalLink.first(in: urls).needsYou else { return }
        CommanderWindowRouter.shared.open(CommanderOpenRequest(needsYou: request))
    }
}

/// The Needs you key as its plugin declares it.
extension CockpitShortcuts {
    static let nextRequest = NeedsYouSystemPlugin.nextRequest
}
