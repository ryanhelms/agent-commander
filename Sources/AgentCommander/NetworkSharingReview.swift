import AppKit
import SwiftUI

// ATOMIC LEVEL: Values, molecules and organisms (Network: Directory and Shared, one resource read
// in place).
// A resource a friend offers, or one you share, opens where it is listed: beside the table or as a
// full view, on the template the Needs you review and Network Approvals use (`ReviewDetailLayout`,
// `ReviewRowOpening`, `ReviewRowReturn`, `ObjectDetailBar`). Which resource is open, how each is
// shown and the row focus returns to are a `NeedsYouReviewState` per page, in the window's own
// selection (`NetworkPagesSelection.directoryReview`, `.sharedReview`).
//
// Nothing here asks, shares, revokes or takes control back. Every such action stays the page's
// own `NetworkPagesActions`, with its confirmation, and names the exact entry, resource or grant
// of the row it was pressed on. A link only says which resource is open and which grant is marked.
//
//   NetworkSharingTarget        one offered or shared resource, and optionally one grant on it
//   NetworkSharingSubject       the open resource: listed, or what is said while nothing lists it
//   NetworkSharingReview        the subject of a page, and the pasteboard
//   NetworkSharingChrome        how the open resource is shown and what its bar asks for
//   NetworkSharingRow           a table row whose cells are the one way into its resource (molecule)
//   NetworkSharingUnlisted      a resource nothing lists, with what was asked for (molecule)
//   NetworkSharingGrantNote     a linked grant the resource doesn't hold (molecule)
//   NetworkSharingCompactList   the page's rows in the column beside the open resource (organism)
//   NetworkSharingDetail        the open resource: bar, title, the tray's organism, actions (organism)

/// One resource of Directory or Shared, by the network's own IDs, and optionally one grant on a
/// shared resource.
struct NetworkSharingTarget: Hashable, Sendable {
    enum Kind: String, Sendable {
        /// A resource a friend offers, on Directory.
        case offer
        /// One of your resources, on Shared.
        case shared
    }

    let kind: Kind
    let server: String
    let resource: String
    /// One grant on the resource, by its ID. Only a shared resource has grants to name.
    let grant: String?

    init(kind: Kind, server: String, resource: String, grant: String? = nil) {
        self.kind = kind
        self.server = server
        self.resource = resource
        self.grant = kind == .shared ? grant : nil
    }

    /// The target a row's ID names (`server/resource`). Nil for any other text.
    init?(rowID: String, kind: Kind, grant: String? = nil) {
        guard let slash = rowID.firstIndex(of: "/") else { return nil }
        let server = String(rowID[..<slash]), resource = String(rowID[rowID.index(after: slash)...])
        guard !server.isEmpty, !resource.isEmpty else { return nil }
        self.init(kind: kind, server: server, resource: resource, grant: grant)
    }

    /// The row that lists the resource, as `NetworkDirectoryRow.id` and `NetworkSharedRow.id`.
    var rowID: String { "\(server)/\(resource)" }

    /// The grant as the page keys it (`NetworkPagesSelection.revoking`, `.sharedGrant`).
    var grantKey: String? { grant.map { "\(server)/\($0)" } }

    /// The page that lists the resource.
    var place: String { kind == .offer ? NetworkPlace.directory : NetworkPlace.shared }

    /// The resource in a sentence: "this resource".
    var noun: String { "resource" }

    /// What a menu calls the link.
    var copyTitle: String { grant == nil ? "Copy Link to Resource" : "Copy Link to Grant" }

    /// The same resource with one of its grants named, or with none.
    func naming(grant: String?) -> NetworkSharingTarget {
        NetworkSharingTarget(kind: kind, server: server, resource: resource, grant: grant)
    }

    /// The request that opens the target: the Command the router and the codec share. Nil for a
    /// target the window has no request for.
    var request: CommanderOpenRequest? {
        switch kind {
        case .offer: CommanderOpenRequest(place: NetworkPlace.directory, server: server, item: .offer(resource: resource))
        case .shared: CommanderOpenRequest(place: NetworkPlace.shared, server: server, item: .shared(resource: resource, grant: grant))
        }
    }

    /// The target's link, exactly as the codec writes it. Nil when the codec declares no address
    /// for it or an ID can't be linked: no link is then offered.
    var link: String? { request.flatMap { CommanderLinkCodec.url(for: $0)?.absoluteString } }

    /// What Copy link says it does, with the window's own words for where the link lands.
    var linkHelp: String? {
        guard link != nil, let request else { return nil }
        return "Copy a link that opens this \(grant == nil ? noun : "grant") in \(request.landingCrumbs.joined(separator: " › ")) on this Mac"
    }

    /// What was asked for, shown while nothing lists it. Every value is the target's own ID.
    var facts: [NeedsYouFact] {
        var facts = [NeedsYouFact(label: "Resource", value: resource, isData: true)]
        if let grant { facts.append(NeedsYouFact(label: "Grant", value: grant, isData: true)) }
        facts.append(NeedsYouFact(label: "Server", value: server, isData: true))
        return facts
    }

    /// One sentence for a resource nothing lists. It says the same for one that never existed, one
    /// that is gone and one this person may not see.
    func statement(_ phase: NeedsYouReviewPhase) -> String {
        if phase == .loading { return "Looking for this \(noun). It shows here as soon as it is listed." }
        switch kind {
        case .offer:
            return "Commander can’t find this \(noun) in the Directory. Its owner may have stopped offering it, or it is on a server you have left."
        case .shared:
            return "Commander can’t find this \(noun) among the ones you share. It may be removed, on a server you have left, or shared from another Mac."
        }
    }
}

/// The open resource of a page as it is drawn.
enum NetworkSharingSubject: Equatable {
    /// The page lists it, by its row's ID.
    case listed(String)
    /// Nothing lists it: being looked for, or not found.
    case unlisted(String, NeedsYouReviewPhase)

    var id: String {
        switch self {
        case .listed(let id), .unlisted(let id, _): id
        }
    }
}

enum NetworkSharingReview {
    /// The open resource of a page, or nil when none is open.
    ///   rows        the IDs of the rows the page lists now
    ///   hasLoaded   the network has been read once
    /// A resource a link named reads as being looked for until the lists have had time to arrive,
    /// and never as missing before that.
    static func subject(_ review: NeedsYouReviewState, rows: [String], hasLoaded: Bool) -> NetworkSharingSubject? {
        guard let id = review.selectedID else { return nil }
        if rows.contains(id) { return .listed(id) }
        return .unlisted(id, hasLoaded && review.isSettled ? .missing : .loading)
    }

    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

extension NetworkPagesSelection {
    /// The review state of Directory or of Shared.
    func sharingReview(_ kind: NetworkSharingTarget.Kind) -> NeedsYouReviewState {
        kind == .offer ? directoryReview : sharedReview
    }

    /// Opens a resource in its page's detail. One thing is open at a time: on Shared a Revoke that
    /// waited on another resource is put away, and only the grant this target names is marked.
    ///   settled   false for a link that arrives before the lists are read
    mutating func openSharing(_ target: NetworkSharingTarget, settled: Bool = true) {
        switch target.kind {
        case .offer:
            directoryReview.open(target.rowID, settled: settled)
        case .shared:
            if sharedReview.selectedID != target.rowID { revoking = nil }
            sharedReview.open(target.rowID, settled: settled)
            sharedGrant = target.grantKey
        }
    }

    /// Closes a page's detail and names the row focus returns to: the resource's own row when it
    /// is still listed, otherwise the first row. A Revoke that waited is put away, never sent.
    ///   rows   the row IDs in the order shown
    mutating func closeSharing(_ kind: NetworkSharingTarget.Kind, rows: [String]) {
        switch kind {
        case .offer:
            directoryReview.close(rows: rows)
        case .shared:
            sharedReview.close(rows: rows)
            revoking = nil
            sharedGrant = nil
        }
    }

    /// Sets how the open resource of a page is shown. Only that resource's mode changes.
    mutating func setSharingMode(_ mode: NeedsYouReviewMode, on kind: NetworkSharingTarget.Kind) {
        switch kind {
        case .offer: directoryReview.setMode(mode)
        case .shared: sharedReview.setMode(mode)
        }
    }
}

extension NetworkPagesLiveState {
    /// Opens a Directory entry, one of your resources or one of its grants from a link. Nothing is
    /// checked or changed here: the page reads the resource from the live lists, and says it is
    /// looking until they have had time to arrive. A request-access form open on another entry
    /// gives way to the entry the link names; the tray's route is never read.
    func open(linked target: NetworkSharingTarget, grace: Duration = CockpitPresentationState.needsYouLinkGrace) {
        if target.kind == .offer, case .share(let server, .requestAccess(let resource)) = route,
           server != target.server || resource != target.resource {
            open(.home)
        }
        selection.openSharing(target, settled: false)
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.selection.sharingReview(target.kind).selectedID == target.rowID else { return }
            switch target.kind {
            case .offer: self.selection.directoryReview.isSettled = true
            case .shared: self.selection.sharedReview.isSettled = true
            }
        }
    }
}

/// How the open resource is shown, and what its bar asks for.
struct NetworkSharingChrome {
    let shown: NeedsYouReviewMode
    let mode: NeedsYouReviewMode
    /// False when the window is too narrow to show the resource beside the table.
    let offersAside: Bool
    let close: () -> Void
    let setMode: (NeedsYouReviewMode) -> Void
    let copy: (String) -> Void
}

// MARK: - Molecules

/// A table row whose cells are the one way into its resource. It is laid out as `ShellTableRow`
/// lays out its cells and verbs, so it lines up with the header. The cells take the keyboard back
/// when the detail closes, Space and Return open it, and their menu copies the resource's link.
/// The verbs after them stay their own buttons.
struct NetworkSharingRow<Cells: View, Verbs: View>: View {
    @Environment(\.theme) private var theme
    /// The row's ID, as the page's review state keys it.
    let id: String
    let spoken: String
    let identifier: String
    var isSelected = false
    var help = "Show this resource"
    /// The room kept for the verbs, so every row's cells line up with the header.
    var trailing: CGFloat = 0
    let focus: NeedsYouRowFocus
    let open: () -> Void
    /// Copies the link that opens the row. Nil offers no link.
    var copyLink: (() -> Void)? = nil
    @ViewBuilder var cells: Cells
    @ViewBuilder var verbs: Verbs

    var body: some View {
        HStack(spacing: Space.m) {
            Button(action: open) {
                HStack(spacing: Space.m) { cells }
                    .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .modifier(ReviewRowOpening(id: id, spoken: spoken, identifier: identifier, isSelected: isSelected, help: help,
                                       copyTitle: "Copy Link to Resource", focus: focus, open: open, copyLink: copyLink))
            .accessibilityHint(isSelected ? "Shown in the details" : "Shows its details")
            if trailing > 0 {
                ZStack(alignment: .trailing) {
                    Color.clear.frame(width: trailing, height: 1)
                    verbs
                }
            }
        }
        .padding(.horizontal, Space.m)
        .frame(minHeight: theme.space.rowHeight)
        .modifier(ShellSelectable(isSelected: isSelected))
    }
}

extension NetworkSharingRow where Verbs == EmptyView {
    init(id: String, spoken: String, identifier: String, isSelected: Bool = false, help: String = "Show this resource",
         focus: NeedsYouRowFocus, open: @escaping () -> Void, copyLink: (() -> Void)? = nil, @ViewBuilder cells: () -> Cells) {
        self.init(id: id, spoken: spoken, identifier: identifier, isSelected: isSelected, help: help, trailing: 0,
                  focus: focus, open: open, copyLink: copyLink, cells: cells) { EmptyView() }
    }
}

/// A resource nothing lists, as the body of the detail: one sentence and what was asked for.
struct NetworkSharingUnlisted: View {
    @Environment(\.theme) private var theme
    let target: NetworkSharingTarget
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
        .accessibilityIdentifier("network-sharing-unlisted")
    }
}

/// A grant a link named that the open resource doesn't hold. The resource's own grants show under
/// it as they are.
struct NetworkSharingGrantNote: View {
    @Environment(\.theme) private var theme
    /// The grant's ID, as the link gave it.
    let grant: String
    let resourceName: String
    let dismiss: () -> Void

    private var statement: String {
        "Commander can’t find this grant on \(resourceName). It may be revoked, or it has run out."
    }

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            VStack(alignment: .leading, spacing: Space.s) {
                MultiplayerStateLabel(lamp: .off, text: NeedsYouReviewPhase.missing.title, tone: NeedsYouReviewPhase.missing.tone)
                Text(statement).themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                NeedsYouFactList(facts: [NeedsYouFact(label: "Grant", value: grant, isData: true)])
            }
            Spacer(minLength: Space.s)
            Button("Dismiss", action: dismiss).buttonStyle(ThemeButtonStyle(compact: true))
                .help("Put this note away")
        }
        .padding(.horizontal, theme.space.sectionInset)
        .padding(.vertical, Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(NeedsYouReviewPhase.missing.title): \(statement)")
        .accessibilityIdentifier("network-sharing-grant-missing")
    }
}

// MARK: - Organisms

/// The page's rows in the column beside the open resource: the page's title, the band's heading
/// and the page's own narrow table. A row's one action opens it.
struct NetworkSharingCompactList<Table: View>: View {
    let place: String
    let heading: String
    let count: String
    @ViewBuilder var table: Table

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: NetworkPlace.kicker(place), title: NetworkPlace.title(place)) { EmptyView() }
        } content: {
            VStack(alignment: .leading, spacing: Space.s + 2) {
                ShellBandHeading(title: heading, count: count)
                table
            }
        }
        .accessibilityIdentifier("network-sharing-compact")
    }
}

/// The open resource. Its first row is the way back, how it is shown, its link and close; then
/// what the network is doing, the resource's name and server, the tray's organism for it, and its
/// actions at the foot. Beside the table or as a full view it is the same organism; only its
/// measure changes.
struct NetworkSharingDetail<Content: View, Footer: View>: View {
    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let target: NetworkSharingTarget
    let title: String
    let serverName: String
    let chrome: NetworkSharingChrome
    var state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil
    /// One line of context at the foot, beside the actions.
    var note: String? = nil
    /// The network's own alert is drawn here too: the page is under the open resource.
    var pages: NetworkPages? = nil
    /// A part of the body to bring into view, by the ID it carries: a confirmation that opened in
    /// answer to a press, or the grant a link named.
    var reveal: String? = nil
    @ViewBuilder var content: Content
    @ViewBuilder var footer: Footer
    @AccessibilityFocusState private var titleFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: target.noun, heading: "Details", shown: chrome.shown, mode: chrome.mode,
                            offersAside: chrome.offersAside, link: target.naming(grant: nil).link,
                            backTitle: NetworkPlace.title(target.place),
                            close: chrome.close, setMode: chrome.setMode, copy: chrome.copy)
            ThemeRule()
            if let pages, pages.content.working != nil || pages.content.failure != nil || pages.content.notice != nil {
                alert(pages).padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                ThemeRule()
            }
            ScrollViewReader { proxy in
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 0) {
                        head
                        ThemeRule()
                        content
                    }
                    .frame(maxWidth: chrome.shown == .full ? NeedsYouReviewLayout.measure : .infinity, alignment: .topLeading)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .onAppear { show(reveal, with: proxy) }
                .onChange(of: reveal) { _, next in show(next, with: proxy) }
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
        .accessibilityLabel("Details of \(title)")
        .accessibilityIdentifier("network-sharing-detail")
        // VoiceOver lands on the resource's name. The keyboard stays where it was.
        .onAppear { titleFocused = true }
        .onChange(of: target.rowID) { titleFocused = true }
    }

    /// The resource's name and the server it is on, as the inspector's header drew them.
    private var head: some View {
        HStack(alignment: .center, spacing: Space.s) {
            MultiplayerSwatch(color: MultiplayerTheme.swatch(for: target.server))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader).accessibilityFocused($titleFocused)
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

    /// What the network is doing now, why its last action failed, or what it last confirmed.
    @ViewBuilder private func alert(_ pages: NetworkPages) -> some View {
        let state = pages.content
        if let working = state.working {
            ShellAlertBand(kind: .progress, text: working)
        } else if let failure = state.failure {
            ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure)
        } else if let notice = state.notice {
            ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice)
        }
    }

    /// Scrolls the body the least that shows a part of it, after the layout that added the part.
    private func show(_ id: String?, with proxy: ScrollViewProxy) {
        guard let id else { return }
        DispatchQueue.main.async {
            withAnimation(reduceMotion ? nil : theme.motion.animation(theme.motion.standard)) { proxy.scrollTo(id) }
        }
    }
}

extension NetworkSharingDetail where Footer == EmptyView {
    init(target: NetworkSharingTarget, title: String, serverName: String, chrome: NetworkSharingChrome,
         state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil, note: String? = nil,
         pages: NetworkPages? = nil, reveal: String? = nil, @ViewBuilder content: () -> Content) {
        self.init(target: target, title: title, serverName: serverName, chrome: chrome, state: state, note: note,
                  pages: pages, reveal: reveal, content: content) { EmptyView() }
    }
}
