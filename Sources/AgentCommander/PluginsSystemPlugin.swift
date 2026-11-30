import SwiftUI

// ATOMIC LEVEL: Values (the Plugins system plugin).
// What Plugins contributes to the main window, in one place: its mode and places, which also
// host third-party places; the pages that draw them; and the mode's key. The shell reaches all
// of it through the contribution registry (ShellContributions.swift, ShellPages.swift,
// CockpitShortcuts.swift).

struct PluginsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.plugins"
    let name = "Plugins"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        NavigationContribution(mode: PluginPlace.mode(state.plugins), order: 600, places: PluginPlace.places(state.plugins),
                               hostsPluginPlaces: true)
    }

    // MARK: Pages

    /// The MQTT Bridge's panel is asked first. Without its bridge the place shows the Plugins page.
    var pages: [PageContribution] {
        [PageContribution("\(id).mqtt", places: [PluginPlace.mqtt]) { context in
            context.shell.mqtt.map { AnyView(MQTTPanelPage(crumbs: context.crumbs, context: $0)) }
        },
         PageContribution("\(id).plugins", draws: { PluginPlace.hasPage($0) }) { $0.cockpit.plugins() }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(5, name)] }
}

extension PluginPlace {
    /// Where the window goes when third-party places change from `old` to `new`: Installed when
    /// the place it shows was withdrawn, nil when it stays where it is.
    static func afterWithdrawal(of selection: String, from old: Set<String>, to new: Set<String>) -> String? {
        old.contains(selection) && !new.contains(selection) ? installed : nil
    }
}
