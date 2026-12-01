import SwiftUI

// ATOMIC LEVEL: Values (the Harnesses system plugin).
// What Harnesses contributes to the main window, in one place: its mode and places, the page
// that draws them, and the mode's key. The shell reaches all of it through the contribution
// registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

/// The harnesses as one window reads them, with the harness its page inspects. The inbox sets
/// that selection too, so it is a binding to where the window keeps it.
@MainActor final class HarnessesWindowSession: WindowSession {
    private let read: @MainActor () -> HarnessesContext?
    let shown: Binding<String?>

    init(harnesses: @escaping @MainActor () -> HarnessesContext?, shown: Binding<String?> = .constant(nil)) {
        read = harnesses
        self.shown = shown
    }

    var harnesses: HarnessesContext? { read() }
}

extension WindowSessions {
    var harnessesSession: HarnessesWindowSession? {
        session(HarnessesWindowSession.self, for: HarnessesSystemPlugin.pluginID)
    }
    /// The harnesses this Mac can run, with the sign-in and install intents. Nil shows the
    /// Harnesses mode as unavailable.
    var harnesses: HarnessesContext? { harnessesSession?.harnesses }
}

struct HarnessesSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.harnesses"
    let id = HarnessesSystemPlugin.pluginID
    let name = "Harnesses"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let tally = state[id, as: HarnessTally.self] ?? HarnessTally()
        return NavigationContribution(mode: HarnessPlace.mode(tally), order: 500, places: HarnessPlace.places(tally))
    }

    // MARK: Pages

    var pages: [PageContribution] {
        [PageContribution("\(id).harnesses", draws: { HarnessPlace.hasPage($0) }) { context in
            AnyView(HarnessesPage(place: context.place, crumbs: context.crumbs,
                                  context: context.shell.sessions.harnesses ?? Self.noHarnesses,
                                  shown: context.shell.sessions.harnessesSession?.shown ?? .constant(nil)))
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
