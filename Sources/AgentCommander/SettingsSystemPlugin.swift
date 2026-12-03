import SwiftUI

// ATOMIC LEVEL: Values (the Settings system plugin).
// What Settings contributes to the main window, in one place: its mode at the foot of the rail,
// the page that draws it, the mode's key, and the Attention and Recording sections of
// Preferences. The shell reaches all of it through the contribution registry
// (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift, ShellPreferences.swift).

struct SettingsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.settings"
    /// The Preferences page. The window draws it from its own choices (CockpitPages).
    static let preferencesPage = "\(pluginID).preferences"
    let id = SettingsSystemPlugin.pluginID
    let name = "Settings"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let place = CommanderPlace(id: LiveShell.settings, title: "Settings", mark: .symbol("gearshape"))
        let mode = CommanderMode(id: LiveShell.settings, title: "Settings", symbol: "gearshape", sections: [
            CommanderPlaceGroup(id: LiveShell.settings, title: "Settings", placeIDs: [place.id])
        ], isTrailing: true)
        return NavigationContribution(mode: mode, places: [place])
    }

    // MARK: Pages

    var pages: [PageContribution] {
        [PageContribution(Self.preferencesPage, places: [LiveShell.settings]) { $0.cockpit.page(Self.preferencesPage) }]
    }

    // MARK: Preference sections

    /// How a pending decision is presented, then what is recorded. They follow Appearance's.
    var preferenceSections: [PreferenceSectionContribution] {
        [PreferenceSectionContribution("\(id).attention", title: "Attention", order: 400) {
            AnyView(PreferenceAttentionSection(context: $0))
        },
         PreferenceSectionContribution("\(id).recording", title: "Recording & retention", order: 500) { context in
             context.showsRecording ? AnyView(PreferenceRecordingSection(context: context)) : nil
         }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(7, name)] }
}
