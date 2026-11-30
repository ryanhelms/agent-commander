import SwiftUI

// ATOMIC LEVEL: Values (the Harnesses system plugin).
// What Harnesses contributes to the main window, in one place: its mode and places, the page
// that draws them, and the mode's key. The shell reaches all of it through the contribution
// registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

struct HarnessesSystemPlugin: CommanderSystemPlugin {
    let id = "commander.harnesses"
    let name = "Harnesses"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        NavigationContribution(mode: HarnessPlace.mode(state.harnesses), order: 500, places: HarnessPlace.places(state.harnesses))
    }

    // MARK: Pages

    var pages: [PageContribution] {
        [PageContribution("\(id).harnesses", draws: { HarnessPlace.hasPage($0) }) { context in
            AnyView(HarnessesPage(place: context.place, crumbs: context.crumbs,
                                  context: context.shell.harnesses ?? Self.noHarnesses, shown: context.cockpit.harnessShown))
        }]
    }

    /// Where nothing reports harnesses, the mode says so and offers no action.
    private static var noHarnesses: HarnessesContext {
        var context = HarnessesContext()
        context.link = .unavailable
        return context
    }

    /// Needs sign-in leaves the list once every harness is signed in. The mode stays open.
    func fallbackPlace(for place: String) -> String? {
        HarnessPlace.hasPage(place) ? HarnessPlace.installed : nil
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(4, name)] }
}
