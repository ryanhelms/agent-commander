import SwiftUI

// ATOMIC LEVEL: Molecule, organism and the page template (main-window network pages).
// What only the network's own pages draw, on the shell's shared pieces (NetworkPageMolecules.swift):
// each takes the pages' values (`NetworkPages`) and emits one targeted action.
//
//   NetworkPageScaffold   header, telemetry strip, alert band, then the page's bands (template)
//   NetworkComposerPanel  the open network composer in an inspector panel (organism)
//   NetworkRowVerbs       a row's answers, or how the answer just given ended (molecule)

/// A network page: the header with its one action, the telemetry strip, what the network is
/// doing now, then the page's bands. Without a helper or a server it says so instead of the bands.
struct NetworkPageScaffold<Actions: View, Content: View>: View {
    @Environment(\.theme) private var theme
    let place: String
    let pages: NetworkPages
    /// Whether the composer opens on the page above the bands. A page that shows it in its
    /// `.pageAside` passes `false` and places `NetworkComposerPanel` there itself.
    var showsComposerInline: Bool = true
    @ViewBuilder var actions: Actions
    @ViewBuilder var content: Content

    var body: some View {
        let state = pages.content
        WorkspacePage {
            PageHeader(kicker: NetworkPlace.kicker(place), title: NetworkPlace.title(place), subtitle: state.summary(for: place)) {
                actions
            }
        } content: {
            VStack(alignment: .leading, spacing: theme.space.sectionGap) {
                if state.isUnavailable || state.servers.isEmpty {
                    ShellLoadNote(text: state.isUnavailable
                                  ? "Commander can’t reach the network helper, so there is nothing to show here."
                                  : place == NetworkPlace.servers && pages.actions.addServer != nil
                                  ? "No server yet. Add server opens the form beside this page."
                                  : "Add a server in the network panel. Its \(NetworkPlace.title(place).lowercased()) show here once you sign in.",
                                  lamp: state.isUnavailable ? .error : .off)
                    if let open = pages.actions.openPanel {
                        Button("Open network panel", action: open).buttonStyle(ThemeButtonStyle())
                    }
                } else {
                    ShellReadoutStrip(cells: state.readouts(for: place), large: true)
                    if let working = state.working {
                        ShellAlertBand(kind: .progress, text: working)
                    } else if let failure = state.failure {
                        ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure)
                    } else if let notice = state.notice {
                        ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice)
                    }
                    composer
                    bands
                }
            }
        }
        .accessibilityIdentifier("network-page-\(place)")
    }

    /// The composer open on the page, under the telemetry strip and above the bands, at its full
    /// height because the page scrolls. A page that opens its composer in an aside opts out.
    @ViewBuilder private var composer: some View {
        if showsComposerInline, NetworkComposerPanel.isShown(pages) {
            NetworkComposerPanel(pages: pages)
                .frame(maxWidth: NetworkLayout.inspectorWidth + 120, alignment: .leading)
        }
    }

    private var bands: some View { ShellPageBands { content } }
}

extension NetworkPageScaffold where Actions == EmptyView {
    init(place: String, pages: NetworkPages, showsComposerInline: Bool = true,
         @ViewBuilder content: () -> Content) {
        self.init(place: place, pages: pages, showsComposerInline: showsComposerInline,
                  actions: { EmptyView() }, content: content)
    }
}

/// The open composer: the network model's own host in an inspector panel with its title and
/// close. It takes the width it is given; the inline scaffold and an aside each size it.
/// Add server is not shown here: it opens in the Servers page's own aside (`NetworkServersPage`).
struct NetworkComposerPanel: View {
    let pages: NetworkPages

    /// Whether a composer is open that this panel shows.
    static func isShown(_ pages: NetworkPages) -> Bool {
        guard let composer = pages.selection.composer else { return false }
        return composer != .addServer && pages.composerHost != nil
    }

    var body: some View {
        if let composer = pages.selection.composer, composer != .addServer, let host = pages.composerHost {
            NetworkInspector(title: composer.title, serverID: composer.server,
                             serverName: composer.server.map { pages.content.serverName($0) },
                             close: pages.actions.closeComposer) {
                host(composer)
            }
            // A composer keeps its own draft: another target is another composer.
            .id(composer)
            .accessibilityIdentifier("network-composer")
        }
    }
}

/// A row's answers, or how the answer just given ended: a spinner while it runs, then "Done" for a
/// moment. After a failure the answers stay, and the row's own text says why.
struct NetworkRowVerbs: View {
    let isRunning: Bool
    let result: NetworkActionResult?
    /// How the row was answered, while the network still lists it: the outcome takes the verbs' place.
    var answer: MultiplayerAnswer? = nil
    /// The outcome's word when the request names it its own way. A declined workspace hand-off
    /// reads "Declined" in secondary ink, not as a refusal. Nil uses the answer's own word.
    var answerTitle: String? = nil
    let verbs: [MultiplayerRowVerb]

    var body: some View {
        if isRunning {
            MultiplayerSpinner().accessibilityLabel("In progress")
        } else if let answer {
            let text = answerTitle ?? answer.title
            let refused = answer == .denied && text == MultiplayerAnswer.denied.title
            MultiplayerStateLabel(lamp: answer == .approved ? .on : refused ? .error : .off, text: text,
                                  tone: answer == .approved ? .working : refused ? .failure : .neutral)
                .accessibilityIdentifier("network-row-answered")
        } else if result?.isDone == true {
            MultiplayerStateLabel(lamp: .on, text: "Done", tone: .working)
                .accessibilityIdentifier("network-row-done")
        } else {
            MultiplayerVerbStrip(verbs: verbs)
        }
    }
}

extension NetworkActionResult {
    /// What a row says under its title once an action ended, in place of its usual detail.
    var rowText: String? { isDone ? message : reason }
    var rowTone: Tone { isDone ? .working : .failure }
}
