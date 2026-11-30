import SwiftUI

// ATOMIC LEVEL: Values (the Settings system plugin).
// What Settings contributes to the main window, in one place: its mode at the foot of the rail,
// the page that draws it, the mode's key, and the Attention and Recording sections of
// Preferences. The shell reaches all of it through the contribution registry
// (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift, ShellPreferences.swift).

struct SettingsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.settings"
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
        [PageContribution("\(id).preferences", places: [LiveShell.settings]) { context in
            AnyView(PreferencesPage(context: context.cockpit.preferences))
        }]
    }

    // MARK: Preference sections

    /// How a pending decision is presented, then what is recorded. They follow Appearance's.
    var preferenceSections: [PreferenceSectionContribution] {
        [PreferenceSectionContribution("\(id).attention", order: 400) { AnyView(PreferenceAttentionSection(context: $0)) },
         PreferenceSectionContribution("\(id).recording", order: 500) { context in
             context.showsRecording ? AnyView(PreferenceRecordingSection(context: context)) : nil
         }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(6, name)] }
}
