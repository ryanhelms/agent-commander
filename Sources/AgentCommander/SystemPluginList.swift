import Foundation

// ATOMIC LEVEL: Values (main-window shell, the composition root of the system plugins).
// The one place that names every compiled-in system plugin. Each plugin is declared with its
// feature; the shell reads this list through the contribution registry and names none of them.

extension SystemPlugins {
    /// The compiled-in plugins, in registration order.
    static let all: [any CommanderSystemPlugin] = [
        AgentsSystemPlugin(), NeedsYouSystemPlugin(), HostsSystemPlugin(), NetworkSystemPlugin(),
        PeopleSystemPlugin(), TeamsSystemPlugin(), HarnessesSystemPlugin(), PluginsSystemPlugin(),
        // The Inbox reads AC Chat history through the owner-local network helper.
        InboxSystemPlugin(source: ChatMailboxSource.live),
        SettingsSystemPlugin(), AppearanceSystemPlugin()
    ]
}
