import AppKit
import SwiftUI

// ATOMIC LEVEL: Values, molecules, organisms and a template (Network: Hand-offs, Threads, Audit
// and Fan-out, one item read in place).
// A hand-off, a review, a thread or a fan-out opens where it is listed, beside the list or as a
// full view, on the template the Needs you review, Network Approvals and a project's runs use
// (`ReviewDetailLayout`, `ReviewRowOpening`, `ReviewRowReturn`, `ObjectDetailBar`). Audit has no
// detail: its one selected item is the resource whose entries the log shows.
//
// Which item is open stays where it was: the window's own route (`NetworkPagesContent.sharePage`),
// because the thread and the audit entries are read for the route. What is kept here is only how
// each item is shown, the row the keyboard returns to, and a target a link asked for that the
// route can't hold yet. Nothing here answers, applies, posts or sends: every such action stays the
// page's own `NetworkPagesActions`, with its confirmation.
//
//   NetworkWorkTarget        one hand-off, review, thread, fan-out or audited resource, by server and ID
//   NetworkWorkReviewState   each item's mode, each place's return row and awaited link target
//   NetworkWorkSubject       the open item: listed, or what is said while nothing lists it
//   NetworkWorkReviewStore   that state for this launch, and the one way a link names a target
//   NetworkWorkChrome        how the open item is shown and what its bar asks for
//   NetworkWorkCopyLink      copies a link and says so for a moment (molecule)
//   NetworkWorkAwaitedNote   a linked target nothing lists, on a page with no detail (molecule)
//   NetworkWorkUnlisted      the same, in the detail (molecule)
//   NetworkWorkAlert         what the network is doing now, in the detail (molecule)
//   NetworkWorkCompactList   the page's rows in the column beside the open item (organism)
//   NetworkWorkDetail        the open item: bar, title, the tray's organism, actions (organism)
//   NetworkWorkReviewPage    a work page with one of its items open in place (template)

/// One item of the four work pages, by the network's own IDs.
struct NetworkWorkTarget: Hashable, Sendable {
    enum Kind: String, Sendable {
        case handoff, review, thread, fanout
        /// One resource's audit entries.
        case audit
    }

    let kind: Kind
    let server: String
    /// The request's ID, or the resource's for an audit log.
    let id: String

    init(kind: Kind, server: String, id: String) {
        self.kind = kind
        self.server = server
        self.id = id
    }

    /// The item a window request names. Nil for an item of another page, and for the audit log of
    /// every resource, which is the Audit place itself.
    init?(item: CommanderOpenRequest.Item, server: String) {
        switch item {
        case .handoff(let request): self.init(kind: .handoff, server: server, id: request)
        case .review(let request): self.init(kind: .review, server: server, id: request)
        case .thread(let request, _): self.init(kind: .thread, server: server, id: request)
        case .fanout(let request): self.init(kind: .fanout, server: server, id: request)
        case .audit(let resource) where !resource.isEmpty: self.init(kind: .audit, server: server, id: resource)
        default: return nil
        }
    }

    /// The item the window's route is on. Nil for a list, a composer and any other page.
    init?(page: MultiplayerSharePage, server: String) {
        switch page {
        case .handoffDetail(let request): self.init(kind: .handoff, server: server, id: request)
        case .review(let request): self.init(kind: .review, server: server, id: request)
        case .thread(let request, _): self.init(kind: .thread, server: server, id: request)
        case .compare(let request): self.init(kind: .fanout, server: server, id: request)
        case .audit(let resource) where !resource.isEmpty: self.init(kind: .audit, server: server, id: resource)
        default: return nil
        }
    }

    /// A row of one of the pages. Hand-offs lists reviews too; Threads lists every kind as a thread.
    init(row: NetworkWorkRow, on place: String) {
        let kind: Kind = switch place {
        case NetworkPlace.threads: .thread
        case NetworkPlace.fanout: .fanout
        default: row.kind == .review ? .review : .handoff
        }
        self.init(kind: kind, server: row.server, id: row.request)
    }

    /// The key an item's mode is kept under. The kind is part of it: a hand-off and its thread
    /// share a request ID and are shown each in its own way.
    var key: String { "\(kind.rawValue):\(server)/\(id)" }

    /// The page that lists the item.
    var place: String {
        switch kind {
        case .handoff, .review: NetworkPlace.handoffs
        case .thread: NetworkPlace.threads
        case .fanout: NetworkPlace.fanout
        case .audit: NetworkPlace.audit
        }
    }

    /// The item in a sentence: "this hand-off".
    var noun: String {
        switch kind {
        case .handoff: "hand-off"
        case .review: "review"
        case .thread: "thread"
        case .fanout: "fan-out"
        case .audit: "audit log"
        }
    }

    /// The detail's title.
    var title: String {
        switch kind {
        case .handoff: "Hand-off"
        case .review: "Review"
        case .thread: "Thread"
        case .fanout: "Fan-out"
        case .audit: "Audit log"
        }
    }

    /// The request that opens the item: the Command the router, the tray and the codec share. A
    /// review's is the one the wall's review row sends (`CommanderOpenRequest.init(page:server:)`).
    var request: CommanderOpenRequest {
        switch kind {
        case .handoff: CommanderOpenRequest(place: NetworkPlace.handoffs, server: server, item: .handoff(request: id))
        case .review: CommanderOpenRequest(place: LiveShell.wall, server: server, item: .review(request: id))
        // A link names the thread by its request alone. The page reads the title from its row.
        case .thread: CommanderOpenRequest(place: NetworkPlace.threads, server: server, item: .thread(request: id, title: ""))
        case .fanout: CommanderOpenRequest(place: NetworkPlace.fanout, server: server, item: .fanout(request: id))
        case .audit: CommanderOpenRequest(place: NetworkPlace.audit, server: server, item: .audit(resource: id))
        }
    }

    /// The item's link, exactly as the codec writes it. Nil while the codec declares no address
    /// for this kind, or when an ID can't be linked: no link is then offered.
    var link: String? { CommanderLinkCodec.url(for: request)?.absoluteString }

    /// What the row's menu calls its link: "Copy Link to Hand-off".
    var copyTitle: String { kind == .audit ? "Copy Link to This Resource’s Log" : "Copy Link to \(title)" }

    /// What a link asked for, shown while nothing lists it. Both values are the link's own.
    var facts: [NeedsYouFact] {
        [NeedsYouFact(label: kind == .audit ? "Resource" : title, value: id, isData: true),
         NeedsYouFact(label: "Server", value: server, isData: true)]
    }

    /// The state word for an item nothing lists. Needs you's "No longer waiting" names a request;
    /// a hand-off, a thread, a fan-out and a log are listed or not.
    func stateTitle(_ phase: NeedsYouReviewPhase) -> String {
        phase == .gone ? "No longer listed" : phase.title
    }

    /// One sentence for an item nothing lists. It says the same for an item that never existed,
    /// one that is gone and one this person may not see.
    func statement(_ phase: NeedsYouReviewPhase) -> String {
        switch phase {
        case .loading: "Looking for this \(noun). It shows here as soon as it is listed."
        case .gone: "Commander can’t find this \(noun) any more."
        default: "No \(noun) with this link is listed here. It may be removed, on a server you have left, or belong to another Mac."
        }
    }
}

extension NetworkPagesContent {
    /// Whether the network lists the item for the signed-in person, as the pages read it now.
    func lists(_ target: NetworkWorkTarget) -> Bool {
        switch target.kind {
        case .handoff: server(target.server)?.handoffs.contains { $0.request == target.id } ?? false
        case .review: server(target.server)?.reviews.contains { $0.request == target.id } ?? false
        case .fanout: server(target.server)?.fanouts.contains { $0.request == target.id } ?? false
        case .thread: threadRows.contains { $0.server == target.server && $0.request == target.id }
        // The log of a resource you share, on a server whose session is online.
        case .audit: server(target.server).map { $0.isOnline && $0.resources.contains { $0.id == target.id } } ?? false
        }
    }
}

// MARK: - State

/// Presentation state of the four work pages. It says nothing about which item is open: that is
/// the window's route.
struct NetworkWorkReviewState: Equatable, Sendable {
    /// A target a link named, until the route is on it or the person turns away from it.
    struct Awaited: Equatable, Sendable {
        let target: NetworkWorkTarget
        /// False while the lists that would hold the target may still arrive.
        var isSettled = false
    }

    /// The mode each item was last shown in, by `NetworkWorkTarget.key`.
    private(set) var modes: [String: NeedsYouReviewMode] = [:]
    /// The row the keyboard goes back to, by place and row ID.
    private(set) var returns: [String: NeedsYouReviewState.Return] = [:]
    private(set) var awaited: [String: Awaited] = [:]

    /// An item never opened is shown beside the list, as on Needs you.
    func mode(for target: NetworkWorkTarget) -> NeedsYouReviewMode { modes[target.key] ?? .aside }

    /// Sets the mode of one item only.
    mutating func setMode(_ mode: NeedsYouReviewMode, for target: NetworkWorkTarget) { modes[target.key] = mode }

    func returnTo(on place: String) -> NeedsYouReviewState.Return? { returns[place] }
    func awaited(on place: String) -> Awaited? { awaited[place] }

    /// Closes the open item of a place and names the row focus returns to: the item's own row
    /// when it is still listed, otherwise the first row, otherwise none.
    ///   row    the open item's row ID, nil when nothing lists it
    ///   rows   the row IDs in the order shown
    mutating func close(row: String?, on place: String, rows: [String]) {
        let target = row.flatMap { rows.contains($0) ? $0 : nil } ?? rows.first
        awaited[place] = nil
        returns[place] = target.map { NeedsYouReviewState.Return(id: $0, token: (returns[place]?.token ?? 0) + 1) }
    }

    /// A link named this target. A newer link to the same place replaces one still waiting.
    mutating func await(_ target: NetworkWorkTarget) { awaited[target.place] = Awaited(target: target) }

    /// The lists have had time to arrive: a target still unlisted reads as not found.
    mutating func settle(_ target: NetworkWorkTarget) {
        guard awaited[target.place]?.target == target else { return }
        awaited[target.place]?.isSettled = true
    }

    /// The route is on the awaited target, or the person chose something else.
    mutating func adopt(on place: String) { awaited[place] = nil }
}

/// The open item of a place as it is drawn.
enum NetworkWorkSubject: Equatable {
    /// The route is on it and the network lists it.
    case listed(NetworkWorkTarget)
    /// Nothing lists it: being looked for, not found, or no longer listed.
    case unlisted(NetworkWorkTarget, NeedsYouReviewPhase)

    var target: NetworkWorkTarget {
        switch self {
        case .listed(let target), .unlisted(let target, _): target
        }
    }
}

extension NetworkWorkReviewState {
    /// The open item of a place, or nil when none is open.
    ///   routed              the item the window's route is on, when it is one of this place
    ///   hasLoaded           the network has been read once
    ///   routedAlwaysShows   the place shows a routed item whatever its list holds (a thread opened
    ///                       from a fan-out answer reads itself)
    /// A linked target comes first: it is what was asked for last. While the network lists it the
    /// page is opening it, so it reads as being looked for and never as missing.
    func subject(on place: String, routed: NetworkWorkTarget?, hasLoaded: Bool, routedAlwaysShows: Bool = false,
                 isListed: (NetworkWorkTarget) -> Bool) -> NetworkWorkSubject? {
        if let waiting = awaited[place], waiting.target != routed {
            if isListed(waiting.target) { return .unlisted(waiting.target, .loading) }
            return .unlisted(waiting.target, hasLoaded && waiting.isSettled ? .missing : .loading)
        }
        guard let routed, routed.place == place else { return nil }
        if routedAlwaysShows || isListed(routed) { return .listed(routed) }
        return .unlisted(routed, hasLoaded ? .gone : .loading)
    }

    /// The linked target the page can open now: the network lists it and the route is elsewhere.
    func adoptable(on place: String, routed: NetworkWorkTarget?, isListed: (NetworkWorkTarget) -> Bool) -> NetworkWorkTarget? {
        guard let waiting = awaited[place], waiting.target != routed, isListed(waiting.target) else { return nil }
        return waiting.target
    }
}

/// The work pages' presentation state for this launch, as `NewRunDraftStore` keeps a draft: never
/// written to disk and never sent. The pages read it and write only their own place.
@Observable @MainActor
final class NetworkWorkReviewStore {
    /// The state of this launch's window.
    static let launch = NetworkWorkReviewStore()

    var state = NetworkWorkReviewState()

    init() {}

    /// A link named an item of a work page. Nothing is checked or opened here: the page reads the
    /// item from the live lists, opens it when they hold it, and says it is looking until they
    /// have had time to arrive. Returns false for an item of another page.
    @discardableResult
    func open(linked item: CommanderOpenRequest.Item, on server: String,
              grace: Duration = CockpitPresentationState.needsYouLinkGrace) -> Bool {
        guard let target = NetworkWorkTarget(item: item, server: server) else { return false }
        state.await(target)
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            self?.state.settle(target)
        }
        return true
    }
}

enum NetworkWorkReview {
    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

/// How the open item is shown, and what its bar asks for.
struct NetworkWorkChrome {
    let shown: NeedsYouReviewMode
    let mode: NeedsYouReviewMode
    /// False when the window is too narrow to show the item beside the list.
    let offersAside: Bool
    let close: () -> Void
    let setMode: (NeedsYouReviewMode) -> Void
    let copy: (String) -> Void
}

// MARK: - Molecules

/// Copies a link and names what it did for a moment: "Copy link", then "Copied link".
struct NetworkWorkCopyLink: View {
    @Environment(\.theme) private var theme
    let link: String
    /// What the link opens, for the help tag and VoiceOver: "this resource’s log".
    let subject: String
    let copy: (String) -> Void
    @State private var copied = false

    var body: some View {
        Button {
            copy(link)
            copied = true
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1.6))
                copied = false
            }
        } label: {
            HStack(spacing: Space.xs + 1) {
                Image(systemName: copied ? "checkmark" : "link").font(.system(size: 9.5, weight: .semibold))
                    .accessibilityHidden(true)
                Text(copied ? "Copied link" : "Copy link")
            }
        }
        .buttonStyle(ThemeButtonStyle(compact: true))
        .help("Copy a link that opens \(subject) in Agent Commander on this Mac")
        .accessibilityLabel(copied ? "Copied link" : "Copy link to \(subject)")
        .accessibilityIdentifier("network-work-copy-link")
        .animation(theme.motion.animation(theme.motion.fast), value: copied)
    }
}

/// A linked target nothing lists, as one note with what the link asked for: the state word, one
/// sentence, the link's own IDs and a way to put the note away.
struct NetworkWorkAwaitedNote: View {
    @Environment(\.theme) private var theme
    let target: NetworkWorkTarget
    let phase: NeedsYouReviewPhase
    let dismiss: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            VStack(alignment: .leading, spacing: Space.s) {
                MultiplayerStateLabel(lamp: phase == .loading ? .waiting : .off, text: target.stateTitle(phase), tone: phase.tone)
                Text(target.statement(phase)).themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                NeedsYouFactList(facts: target.facts)
            }
            Spacer(minLength: Space.s)
            Button("Dismiss", action: dismiss).buttonStyle(ThemeButtonStyle(compact: true))
                .help("Put this note away")
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, theme.space.bandTop)
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(target.stateTitle(phase)): \(target.statement(phase))")
        .accessibilityIdentifier("network-work-awaited")
    }
}

/// The same, as the body of the detail.
struct NetworkWorkUnlisted: View {
    @Environment(\.theme) private var theme
    let target: NetworkWorkTarget
    let phase: NeedsYouReviewPhase

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            Text(target.statement(phase)).themeType(theme.type.body).lineSpacing(3)
                .foregroundStyle(.theme(\.color.foreground))
                .fixedSize(horizontal: false, vertical: true)
            NeedsYouFactList(facts: target.facts)
        }
        .padding(.horizontal, theme.space.sectionInset)
        .padding(.vertical, Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityIdentifier("network-work-unlisted")
    }
}

/// What the network is doing now, why its last action failed, or what it last confirmed. The page
/// draws this band under its telemetry strip; the page is under the open item, so the detail
/// draws it too.
struct NetworkWorkAlert: View {
    let pages: NetworkPages

    var body: some View {
        let state = pages.content
        if let working = state.working {
            ShellAlertBand(kind: .progress, text: working)
        } else if let failure = state.failure {
            ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure)
        } else if let notice = state.notice {
            ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice)
        }
    }
}

// MARK: - Organisms

/// The page's rows in the column beside the open item: the page's title with its one action, the
/// band's heading and the page's own narrow table. A row's one action opens it.
struct NetworkWorkCompactList<Action: View>: View {
    let place: String
    let heading: String
    let count: String
    let rows: [NetworkWorkRow]
    let selected: String?
    let now: Date
    let empty: String
    let open: (NetworkWorkRow) -> Void
    var copyLink: ((NetworkWorkRow) -> Void)? = nil
    /// The page's one way to start something, kept in reach while an item is open.
    @ViewBuilder var action: Action

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: NetworkPlace.kicker(place), title: NetworkPlace.title(place)) { action }
        } content: {
            VStack(alignment: .leading, spacing: Space.s + 2) {
                ShellBandHeading(title: heading, count: count)
                NetworkWorkTable(rows: rows, selected: selected, now: now, compact: true, empty: empty,
                                 place: place, copyLink: copyLink, revealsSelected: true, open: open)
            }
        }
        .accessibilityIdentifier("network-work-compact")
    }
}

/// The open item. Its first row is the way back, how it is shown, its link and close; then what
/// the network is doing, the item's title and server, the tray's organism for it, and its actions
/// at the foot. Beside the list or as a full view it is the same organism; only its measure changes.
struct NetworkWorkDetail<Content: View, Footer: View>: View {
    @Environment(\.theme) private var theme
    let target: NetworkWorkTarget
    let serverName: String
    let chrome: NetworkWorkChrome
    var state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil
    /// One line of context at the foot, beside the actions.
    var note: String? = nil
    /// The widest the body runs in a full view. Nil lets it take the canvas (a fan-out's columns).
    var measure: CGFloat? = NeedsYouReviewLayout.measure
    var pages: NetworkPages? = nil
    /// False when a link to the item would not find it: a thread shown before its list holds it.
    var offersLink = true
    @ViewBuilder var content: Content
    @ViewBuilder var footer: Footer
    @AccessibilityFocusState private var titleFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: target.noun, heading: "Details", shown: chrome.shown, mode: chrome.mode,
                            offersAside: chrome.offersAside, link: offersLink ? target.link : nil, backTitle: NetworkPlace.title(target.place),
                            close: chrome.close, setMode: chrome.setMode, copy: chrome.copy)
            ThemeRule()
            if let pages, pages.content.working != nil || pages.content.failure != nil || pages.content.notice != nil {
                NetworkWorkAlert(pages: pages)
                    .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                ThemeRule()
            }
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    head
                    ThemeRule()
                    content
                }
                .frame(maxWidth: chrome.shown == .full ? measure ?? .infinity : .infinity, alignment: .topLeading)
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            if Footer.self != EmptyView.self || note != nil {
                ThemeRule()
                HStack(spacing: Space.s) {
                    if let note {
                        Text(note).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 0)
                    footer
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.vertical, Space.s)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(theme.surface.footerFill.color)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.surface.panelFill.style)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(target.title)
        .accessibilityIdentifier("network-work-detail")
        // VoiceOver lands on the item's title. The keyboard stays where it was.
        .onAppear { titleFocused = true }
        .onChange(of: target) { titleFocused = true }
    }

    /// The item's title and the server it is on, as the inspector's header drew them.
    private var head: some View {
        HStack(alignment: .center, spacing: Space.s) {
            MultiplayerSwatch(color: MultiplayerTheme.swatch(for: target.server))
            VStack(alignment: .leading, spacing: 2) {
                Text(target.title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).accessibilityAddTraits(.isHeader).accessibilityFocused($titleFocused)
                if !serverName.isEmpty {
                    Text(serverName).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
            }
            Spacer(minLength: Space.s)
            if let state { MultiplayerStateLabel(lamp: state.lamp, text: state.text, tone: state.tone) }
        }
        .padding(.horizontal, theme.space.sectionInset)
        .frame(minHeight: theme.space.tabHeight + Space.s)
    }
}

extension NetworkWorkDetail where Footer == EmptyView {
    init(target: NetworkWorkTarget, serverName: String, chrome: NetworkWorkChrome,
         state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil, note: String? = nil,
         measure: CGFloat? = NeedsYouReviewLayout.measure, pages: NetworkPages? = nil, offersLink: Bool = true,
         @ViewBuilder content: () -> Content) {
        self.init(target: target, serverName: serverName, chrome: chrome, state: state, note: note, measure: measure,
                  pages: pages, offersLink: offersLink, content: content) { EmptyView() }
    }
}

// MARK: - Template

/// A work page with one of its items open in place. It reads the open item from the window's
/// route and the store, lays the page, the compact list and the detail on `ReviewDetailLayout`,
/// and turns the bar's presses into the store's values and the page's own `close`.
///   page     the page as it is with nothing open, given the selected row, the row to return
///            focus to, and what a row's press and its menu do
///   detail   the organism for a listed item
struct NetworkWorkReviewPage<Page: View, Detail: View, Action: View>: View {
    let place: String
    let pages: NetworkPages
    let store: NetworkWorkReviewStore
    let rows: [NetworkWorkRow]
    /// The compact list's band: its title, count and what it says when empty.
    let heading: String
    let count: String
    let empty: String
    /// The place shows a routed item whatever its list holds.
    var routedAlwaysShows = false
    /// A form is open on the page: the page shows, not an item.
    var isBlocked = false
    var copy: (String) -> Void = NetworkWorkReview.copy
    /// Puts the window's route on a row's item, as the page always has.
    let open: (NetworkWorkRow) -> Void
    @ViewBuilder var action: Action
    @ViewBuilder var page: (_ selected: String?, _ returnTo: NeedsYouReviewState.Return?,
                            _ open: @escaping (NetworkWorkRow) -> Void, _ copyLink: @escaping (NetworkWorkRow) -> Void) -> Page
    @ViewBuilder var detail: (NetworkWorkTarget, NetworkWorkChrome) -> Detail

    /// The item of this place the window's route is on.
    private var routed: NetworkWorkTarget? {
        guard !isBlocked, let page = pages.content.sharePage,
              let target = NetworkWorkTarget(page: page.page, server: page.server), target.place == place else { return nil }
        return target
    }

    private func row(of target: NetworkWorkTarget) -> NetworkWorkRow? {
        rows.first { NetworkWorkTarget(row: $0, on: place) == target }
    }

    var body: some View {
        let content = pages.content, review = store.state
        let routed = routed
        let subject = isBlocked ? nil : review.subject(on: place, routed: routed, hasLoaded: content.hasLoaded,
                                                        routedAlwaysShows: routedAlwaysShows, isListed: content.lists)
        let adoptable = isBlocked ? nil : review.adoptable(on: place, routed: routed, isListed: content.lists)
        let selected = subject.flatMap { row(of: $0.target) }?.id
        ReviewDetailLayout(mode: subject.map { review.mode(for: $0.target) }) {
            page(selected, review.returnTo(on: place), press, copyLink)
        } list: {
            NetworkWorkCompactList(place: place, heading: heading, count: count, rows: rows, selected: selected,
                                   now: content.now, empty: empty, open: press, copyLink: copyLink) { action }
        } detail: { shown, offersAside in
            if let subject {
                let target = subject.target
                let chrome = NetworkWorkChrome(shown: shown, mode: review.mode(for: target), offersAside: offersAside,
                                               close: { close(target) },
                                               setMode: { store.state.setMode($0, for: target) }, copy: copy)
                switch subject {
                case .listed:
                    detail(target, chrome)
                case .unlisted(_, let phase):
                    NetworkWorkDetail(target: target, serverName: "", chrome: chrome,
                                      state: (phase == .loading ? .waiting : .off, target.stateTitle(phase), phase.tone)) {
                        NetworkWorkUnlisted(target: target, phase: phase)
                    }
                }
            }
        }
        .onAppear {
            adopt(adoptable)
            settle(routed)
        }
        .onChange(of: adoptable) { _, next in adopt(next) }
        .onChange(of: routed) { _, next in settle(next) }
    }

    /// A row was pressed: whatever a link was waiting for gives way to what the person chose.
    /// The open item's own row changes nothing: a thread is not read again under a draft.
    private func press(_ row: NetworkWorkRow) {
        store.state.adopt(on: place)
        guard routed != NetworkWorkTarget(row: row, on: place) else { return }
        open(row)
    }

    private func copyLink(_ row: NetworkWorkRow) {
        if let link = NetworkWorkTarget(row: row, on: place).link { copy(link) }
    }

    /// Opens a linked target the network lists now, through the page's own open.
    private func adopt(_ target: NetworkWorkTarget?) {
        guard let target, let row = row(of: target) else { return }
        open(row)
    }

    /// The route is on the linked target: it is no longer waited for.
    private func settle(_ routed: NetworkWorkTarget?) {
        guard let routed, store.state.awaited(on: place)?.target == routed else { return }
        store.state.adopt(on: place)
    }

    private func close(_ target: NetworkWorkTarget) {
        // A linked target shown over an open item: putting it away leaves the open item as it was.
        if let routed, routed != target {
            store.state.adopt(on: place)
            return
        }
        store.state.close(row: row(of: target)?.id, on: place, rows: rows.map(\.id))
        if routed != nil { pages.actions.close() }
    }
}
