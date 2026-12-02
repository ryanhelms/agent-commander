import SwiftUI

// ATOMIC LEVEL: Values (the Harnesses system plugin).
// What Harnesses contributes to the main window, in one place: its mode and places, the page
// that draws them, the mode's key, and its title-bar notice and sheet. The shell reaches all of
// it through the contribution registry (ShellContributions.swift, ShellPages.swift,
// CockpitShortcuts.swift, ShellWindowSurfaces.swift).

/// The harnesses as one window reads them, with the harness its page inspects. The inbox sets
/// that selection too, so it is a binding to where the window keeps it.
@MainActor final class HarnessesWindowSession: WindowSession {
    private let read: @MainActor () -> HarnessesContext?
    let shown: Binding<String?>
    /// Staged adapter updates, for the title-bar notice. Nil in a window that follows none.
    let adapterUpdates: AdapterUpdateFeed?

    init(harnesses: @escaping @MainActor () -> HarnessesContext?, shown: Binding<String?> = .constant(nil),
         adapterUpdates: AdapterUpdateFeed? = nil) {
        read = harnesses
        self.shown = shown
        self.adapterUpdates = adapterUpdates
    }

    var harnesses: HarnessesContext? { read() }

    /// The sign-in requests Harnesses contributes to Needs you.
    func inboxItems(at now: Date) -> [NeedsYouItem] {
        guard let alerts = read()?.alerts else { return [] }
        return alerts.map { alert in
            NeedsYouItem(id: alert.inboxID, kind: .harnessSignIn, origin: .worker(name: alert.name, host: "This Mac"),
                         title: alert.title,
                         detail: alert.expired ? "Its sign-in ran out. Sign in again to keep using \(alert.name)."
                                               : "It was signed in and no longer is. Sign in again to keep using \(alert.name).",
                         waiting: max(0, now.timeIntervalSince(alert.since)))
        }
    }

    func inboxDetail(for id: String) -> NeedsYouDetail? {
        guard let harness = HarnessAlert.harnessID(inboxID: id),
              let alert = read()?.alerts.first(where: { $0.harnessID == harness }) else { return nil }
        return NeedsYouDetail(reference: alert.harnessID,
                              prompt: alert.expired ? "\(alert.name)’s sign-in ran out. Sign in again to keep using it."
                                                    : "\(alert.name) was signed in and no longer is. Sign in again to keep using it.",
                              identity: [NeedsYouFact(label: "Harness", value: alert.name),
                                         NeedsYouFact(label: "Host", value: "This Mac")],
                              scope: [NeedsYouFact(label: "Affects", value: "New runs and workers that use \(alert.name)")],
                              sourceTitle: "Open in Harnesses",
                              leavesNote: "Sign in opens \(alert.name)’s own sign-in in a sheet. This request stays selected until the harness is signed in.")
    }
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

    // MARK: Window surfaces

    /// The staged adapter updates' notice in the title bar, and a harness's sign-in or install
    /// in its own terminal sheet. The sheet closes when the command ends; the harness list then
    /// carries the new state. The sheet is attached after the Plugins sheets (orders 100 and
    /// 200), as it was when the window declared all three.
    @MainActor func windowSurfaces(in window: WindowSurfaceContext) -> WindowSurfaces {
        guard let session = window.sessions.harnessesSession else { return WindowSurfaces() }
        let theme = window.theme
        var surfaces = WindowSurfaces()
        if let feed = session.adapterUpdates {
            surfaces.toolbar = [AdapterUpdateToolbarItem.item(id: "\(id).adapter-updates", feed: feed)]
        }
        // Every sheet is scoped: its presentation ends its own session when it leaves the
        // window. The slot's dismissal names no session, so it ends nothing.
        surfaces.sheets = [WindowSheetSlot(id: "\(id).session", order: 300, item: {
            session.harnesses.flatMap { Self.sheet(for: $0, theme: theme) }
        }, dismiss: {})]
        return surfaces
    }

    /// The sheet for the session the harnesses show now. Terminal completion, Close and the
    /// sheet's disappearance share one closure, which names this session and keeps the actions
    /// it was shown with, so a sheet that ends after the service changed can't end the next
    /// service's session. `endSession` ignores a session that already ended, so the
    /// disappearance after Close or completion ends nothing more.
    @MainActor static func sheet(for harnesses: HarnessesContext, theme: Theme) -> WindowSheet? {
        guard let shown = harnesses.session else { return nil }
        let end = harnesses.actions.endSession
        let ended = { (code: Int32?, line: String?) in end(shown.id, code, line) }
        return WindowSheet(id: "\(shown.id)", ended: { ended(nil, nil) }) {
            AnyView(HarnessSessionSheet(session: shown, ended: ended).environment(\.theme, theme))
        }
    }
}
