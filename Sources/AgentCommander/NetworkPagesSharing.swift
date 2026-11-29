import SwiftUI

// ATOMIC LEVEL: Organisms and pages (Network: Directory, Approvals, Shared).
// Three collections at the page's full width. What a row opens lies in the page's trailing aside
// (`pageAside`), over the collection without resizing it, each page with its own remembered width;
// a detail the person chose to see Full covers the page instead (`ReviewDetailLayout`). The tables
// are the main window's; what a detail holds is the tray's organism for that thing, used as it is:
// the directory card, the request-access form and the grant sheet. An approval opens in the Needs
// you review, a Directory entry and one of your resources in the sharing detail
// (NetworkApprovalReview.swift, NetworkSharingReview.swift). The queues' rows open their detail;
// the answers are in it.
//
//   NetworkGrantInspector       the grant sheet, with Cancel and Share (organism)
//   NetworkDirectoryTable       what friends offer (organism)
//   NetworkDirectoryPage        (page)
//   NetworkApprovalTable        uses of your resources that wait for you (organism)
//   NetworkAccessTable          access requests, both ways (organism)
//   NetworkApprovalsPage        (page)
//   NetworkSharedTable          your resources and who can use them (organism)
//   NetworkSharedInspector      one resource's grants and who holds control (organism)
//   NetworkSharedPage           (page)

// MARK: - Grant sheet

/// The tray's grant sheet in an inspector. Granting answers an access request it was opened from.
struct NetworkGrantInspector: View {
    let server: String
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        if let host = pages.grantHost {
            // The network model's own sheet, with its footer: Share reports its result there, and a
            // refusal stays on the sheet.
            // It opens in the page's aside, which is always in view, so it needs no reveal.
            NetworkInspector(title: "Share", serverID: server, serverName: state.serverName(server), close: actions.closeGrant) {
                host(server)
            }
        } else {
            sample
        }
    }

    /// The sheet drawn from values, for the previews.
    private var sample: some View {
        let state = pages.content, actions = pages.actions
        let found = state.server(server)
        return NetworkInspector(title: "Share", serverID: server, serverName: state.serverName(server), note: state.grantHint,
                         close: actions.closeGrant) {
            if let refusal = state.grantRefusal {
                MultiplayerBand { MultiplayerBanner(kind: .failure, message: refusal) }
                    .accessibilityIdentifier("network-grant-refusal")
            }
            MultiplayerGrantSheet(draft: pages.drafts.grant, servers: state.online.map(\.summary),
                                  friends: found?.friends ?? [], resources: found?.resources ?? [],
                                  resource: state.grantResource, companions: state.grantCompanions,
                                  onServer: actions.setGrantServer, onResourceChange: actions.reconcileGrant,
                                  onToggle: actions.toggleGrantAction)
        } footer: {
            Button("Cancel", action: actions.closeGrant).buttonStyle(MultiplayerTrayButtonStyle())
            Button("Share", action: actions.confirmGrant)
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(!state.canGrant)
                .accessibilityIdentifier("network-grant-share")
        }
    }
}

// MARK: - Directory

/// What friends offer. A row is one button that opens its entry: it takes the keyboard back when
/// the entry closes, Space and Return open it, and its menu copies the entry's link. `compact`
/// keeps the resource and your access for the column beside the open entry.
struct NetworkDirectoryTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkDirectoryRow]
    let selected: String?
    var compact = false
    /// Copies the link that opens a row. Nil offers no link.
    var copyLink: ((NetworkDirectoryRow) -> Void)? = nil
    /// The row keyboard focus goes back to when the entry closes, by row ID.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The selected row is kept in view: the list beside an open entry.
    var revealsSelected = false
    let open: (NetworkDirectoryRow) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let name = ShellColumn(title: "resource")
    private static let owner = ShellColumn(title: "owner", width: NetworkLayout.personColumn)
    private static let agent = ShellColumn(title: "runs on", width: 190)
    private static let access = ShellColumn(title: "your access", width: 84)

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.name, Self.access] : [Self.name, Self.owner, Self.agent, Self.access], items: rows,
                   empty: "No friend has published a resource yet. When one does, it shows here with what it offers.") { row in
            let entry = row.entry
            let isSelected = row.id == selected
            NetworkSharingRow(id: row.id, spoken: spoken(row), identifier: "network-directory-\(row.id)", isSelected: isSelected,
                              help: "Show what this resource offers", focus: focus, open: { open(row) },
                              copyLink: copyLink.map { copy in { copy(row) } }) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerResourceKind.symbol(for: entry.kind),
                                    tone: entry.granted.isEmpty ? .neutral : .working, size: 20)
                    ShellCellText(title: entry.name.multiplayerDisplay,
                                  detail: compact ? "\(owner(row)), \(row.serverName)" : actions(entry))
                }
                .shellCell(Self.name)
                if !compact {
                    ShellPersonCell(name: owner(row), serverID: row.server, serverName: row.serverName)
                        .shellCell(Self.owner)
                    Group {
                        if let chip = entry.capabilities, chip.headline != nil {
                            MultiplayerAgentChip(capabilities: chip)
                        } else {
                            Text(MultiplayerResourceKind.title(for: entry.kind).multiplayerDisplay)
                                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        }
                    }
                    .shellCell(Self.agent)
                }
                MultiplayerStateLabel(lamp: NetworkDirectoryPage.lamp(row), text: row.access.title, tone: row.access.tone)
                    .shellCell(Self.access)
            }
            .padding(.vertical, Space.xs)
            // The open row, and the row a closed entry returns to, are brought into view.
            .modifier(NeedsYouRowReveal(id: reveal(row, isSelected: isSelected)))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(\.id), selectedID: selected, focus: focus))
    }

    private func owner(_ row: NetworkDirectoryRow) -> String {
        row.entry.owner.isEmpty ? "a friend" : row.entry.owner.multiplayerDisplay
    }

    private func reveal(_ row: NetworkDirectoryRow, isSelected: Bool) -> String? {
        if revealsSelected && isSelected { return "network-directory-open-\(row.id)" }
        if let returnTo, returnTo.id == row.id { return "network-directory-return-\(row.id)-\(returnTo.token)" }
        return nil
    }

    /// The actions a row names: what is granted, then how many more are offered.
    private func actions(_ entry: MultiplayerDirectoryEntry) -> String {
        let shown = entry.offered.filter { !MultiplayerSharePolicy.isCompanion($0) }
        let granted = shown.filter(entry.granted.contains).map(MultiplayerCapability.title)
        let more = shown.count - granted.count
        if granted.isEmpty { return shown.map(MultiplayerCapability.title).joined(separator: ", ") }
        return granted.joined(separator: ", ") + (more > 0 ? ", \(more) more offered" : "")
    }

    private func spoken(_ row: NetworkDirectoryRow) -> String {
        "\(row.entry.name.multiplayerDisplay), \(row.entry.owner.multiplayerDisplay) on \(row.serverName), \(row.access.title)"
    }
}

/// Network, Directory.
///
/// A row's one action opens its entry here: in the page's aside, or over the page when the person
/// chose Full, per entry. The entry shows the tray's directory card, and Request access and the
/// entry's composers open in the same detail. Every action names the entry it was pressed on.
/// Closing returns the keyboard to the entry's row.
struct NetworkDirectoryPage: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = NetworkSharingReview.copy

    static func lamp(_ row: NetworkDirectoryRow) -> MultiplayerLamp.Kind {
        row.entry.granted.isEmpty ? (row.isWaiting ? .waiting : .off) : .on
    }

    /// The entry the request-access form is open on, by row ID. The form is the route's composer.
    private var asking: String? {
        guard let page = pages.content.sharePage, case .requestAccess(let resource) = page.page else { return nil }
        return "\(page.server)/\(resource)"
    }

    /// The entry composer open on a row, by row ID: Watch, Consult, Hand off or Request review on
    /// that entry's own server. Nil for any other composer, or one on another entry.
    static func composer(_ selection: NetworkPagesSelection, on rowID: String?) -> NetworkComposer? {
        guard let rowID, let composer = selection.composer else { return nil }
        switch composer {
        case .consult(let server, let resource), .handoff(let server, let resource),
             .reviewRequest(let server, let resource), .watch(let server, let resource):
            return "\(server)/\(resource)" == rowID ? composer : nil
        case .addFriend, .invite, .membership, .addServer:
            return nil
        }
    }

    /// The pages the page under an open entry draws. The open entry's composer shows in its detail,
    /// so the page under it leaves that composer out: one host, never two.
    static func underneath(_ pages: NetworkPages, open rowID: String?) -> NetworkPages {
        guard composer(pages.selection, on: rowID) != nil else { return pages }
        var under = pages
        under.selection.composer = nil
        return under
    }

    /// The width key of the Directory aside: a resource, its access request and its composers share it.
    static let asideKey = "network.directory.resource"

    var body: some View {
        let state = pages.content
        let rows = state.directoryRows
        let review = pages.selection.directoryReview
        let subject = NetworkSharingReview.subject(review, rows: rows.map(\.id), hasLoaded: state.hasLoaded)
        // Full, when the person chose it, covers the page; otherwise the entry lies in the aside.
        ReviewDetailLayout(mode: subject != nil && review.mode == .full ? .full : nil) {
            page(rows, review: review, subject: subject)
        } list: {
            EmptyView()
        } detail: { _, _ in
            if let subject { detail(subject, rows: rows, shown: .full) }
        }
        .onAppear(perform: adopt)
        .onChange(of: asking) { _, _ in adopt() }
    }

    private func page(_ rows: [NetworkDirectoryRow], review: NeedsYouReviewState, subject: NetworkSharingSubject?) -> some View {
        let beside = subject != nil && review.mode == .aside
        return NetworkPageScaffold(place: NetworkPlace.directory, pages: Self.underneath(pages, open: subject?.id)) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Offered by friends", count: "\(rows.count)")
                NetworkDirectoryTable(rows: rows, selected: review.selectedID, copyLink: copyLink,
                                      returnTo: review.returnTo, open: open)
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: beside,
                       label: subject.flatMap { s in rows.first { $0.id == s.id }?.entry.name.multiplayerDisplay } ?? "Resource") {
                if beside, let subject { detail(subject, rows: rows, shown: .aside).fillsPageAside() }
            }
        }
    }

    /// The open entry, beside the page or Full. The aside fits at every width, so Beside is always offered.
    @ViewBuilder private func detail(_ subject: NetworkSharingSubject, rows: [NetworkDirectoryRow], shown: NeedsYouReviewMode) -> some View {
        if let target = NetworkSharingTarget(rowID: subject.id, kind: .offer) {
            detail(subject, target: target, rows: rows,
                   chrome: NetworkSharingChrome(shown: shown, mode: pages.selection.directoryReview.mode, offersAside: true,
                                                close: { close(rows) },
                                                setMode: { mode in update { $0.setSharingMode(mode, on: .offer) } },
                                                copy: copy))
        }
    }

    @ViewBuilder private func detail(_ subject: NetworkSharingSubject, target: NetworkSharingTarget, rows: [NetworkDirectoryRow],
                                     chrome: NetworkSharingChrome) -> some View {
        let state = pages.content, actions = pages.actions
        if case .listed(let id) = subject, let row = rows.first(where: { $0.id == id }),
           let composer = Self.composer(pages.selection, on: row.id), let host = pages.composerHost {
            // The entry's composer in place of its card: the network model's own host, with its
            // own Cancel. Cancelling returns to this entry's card.
            NetworkSharingDetail(target: target, title: row.entry.name.multiplayerDisplay, serverName: row.serverName,
                                 chrome: chrome, state: (Self.lamp(row), row.access.title, row.access.tone), pages: pages) {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: composer.title)
                    host(composer)
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.vertical, Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                // A composer keeps its own draft: another target is another composer.
                .id(composer)
                .accessibilityIdentifier("network-composer")
            }
        } else if case .listed(let id) = subject, let row = rows.first(where: { $0.id == id }) {
            let isAsking = asking == row.id
            NetworkSharingDetail(target: target, title: row.entry.name.multiplayerDisplay, serverName: row.serverName,
                                 chrome: chrome, state: (Self.lamp(row), row.access.title, row.access.tone),
                                 note: isAsking && pages.drafts.access.wrappedValue.actions.isEmpty ? "Choose at least one action." : nil,
                                 pages: pages) {
                if isAsking {
                    MultiplayerRequestAccessPage(entry: row.entry, draft: pages.drafts.access)
                } else {
                    MultiplayerDirectoryPage(entries: [row.entry], isBusy: state.isBusy || state.server(row.server)?.isOnline != true,
                                             isWaiting: { _ in row.isWaiting },
                                             onRequest: { actions.requestAccess($0, row.server) },
                                             onConsult: { actions.consult?($0, row.server) },
                                             onHandOff: { actions.handOff?($0, row.server) })
                }
            } footer: {
                if isAsking {
                    Button("Cancel", action: actions.back).buttonStyle(MultiplayerTrayButtonStyle())
                    Button("Send request", action: actions.sendAccessRequest)
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(state.isBusy || !pages.drafts.access.wrappedValue.canSend)
                } else {
                    if row.entry.canReview, let review = actions.requestReview {
                        Button("Request review") { review(row.entry, row.server) }.buttonStyle(MultiplayerTrayButtonStyle())
                            .help("Ask this worker to review a diff or a pull request")
                    }
                    if row.entry.canWatch, let watch = actions.watch {
                        Button("Watch") { watch(row.entry, row.server) }.buttonStyle(MultiplayerTrayButtonStyle())
                            .help("Read the worker’s live output and send it a suggestion")
                    }
                }
            }
        } else {
            let phase: NeedsYouReviewPhase = if case .unlisted(_, let phase) = subject { phase } else { .missing }
            NetworkSharingDetail(target: target, title: target.resource, serverName: state.serverName(target.server), chrome: chrome) {
                NetworkSharingUnlisted(target: target, phase: phase)
            }
        }
    }

    // MARK: Intents

    private func open(_ row: NetworkDirectoryRow) {
        // A request-access form open on another entry gives way.
        if let asking, asking != row.id { pages.actions.back() }
        let open = pages.selection.directoryReview.selectedID
        update { next in
            // So does an entry composer open on another entry.
            if open != row.id, Self.composer(next, on: open) != nil { next.composer = nil }
            next.openSharing(NetworkSharingTarget(kind: .offer, server: row.server, resource: row.entry.id))
        }
    }

    private func copyLink(_ row: NetworkDirectoryRow) {
        if let link = NetworkSharingTarget(kind: .offer, server: row.server, resource: row.entry.id).link { copy(link) }
    }

    /// Closes the entry, its request-access form and its composer. Nothing is sent.
    private func close(_ rows: [NetworkDirectoryRow]) {
        if asking != nil { pages.actions.back() }
        update { next in
            if Self.composer(next, on: next.directoryReview.selectedID) != nil { next.composer = nil }
            next.closeSharing(.offer, rows: rows.map(\.id))
        }
    }

    /// Opens the entry a request-access form is on, so the form shows in that entry's detail.
    private func adopt() {
        guard let asking, pages.selection.directoryReview.selectedID != asking,
              let target = NetworkSharingTarget(rowID: asking, kind: .offer) else { return }
        update { $0.openSharing(target) }
    }

    /// Writes the window's selection, changed.
    private func update(_ change: (inout NetworkPagesSelection) -> Void) {
        var next = pages.selection
        change(&next)
        guard next != pages.selection else { return }
        pages.actions.select(next)
    }
}

// MARK: - Approvals

struct NetworkApprovalTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkApprovalRow]
    /// The approval whose review is open, by review key (`NetworkApprovalReview.id`).
    let selected: String?
    /// Opens a row's review. It is the row's one action: Approve and Deny are in the review.
    let open: (NetworkApprovalRow) -> Void
    /// Copies the link that opens a row. Nil offers no link.
    var copyLink: ((NetworkApprovalRow) -> Void)? = nil
    /// The row keyboard focus goes back to when the review closes, by review key.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The row whose one button has keyboard focus, and the one VoiceOver is on, by review key.
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let who = ShellColumn(title: "from", width: NetworkLayout.personColumn)
    private static let wants = ShellColumn(title: "wants to")
    private static let clock = ShellColumn(title: "time", width: NeedsYouLayout.clockWidth, alignment: .trailing)
    private static let verbs: CGFloat = 150

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: [Self.who, Self.wants, Self.clock], trailing: Self.verbs, items: rows,
                   empty: "Nothing is waiting for you", emptyLamp: .on) { row in
            let key = NetworkApprovalReview.id(row)
            // The whole row is one button. It is laid out as `ShellTableRow` lays out its cells
            // and verbs, so it lines up with the header.
            Button { open(row) } label: {
                HStack(spacing: Space.m) {
                    HStack(spacing: Space.m) {
                        ShellPersonCell(name: row.who, serverID: row.server, serverName: row.serverName).shellCell(Self.who)
                        ShellCellText(title: row.approval.headline,
                                      detail: row.result?.rowText
                                        ?? (row.approval.request.isEmpty ? row.resourceName : "\(row.resourceName): \(row.approval.request)"),
                                      detailTone: row.result?.rowTone ?? .neutral)
                            .shellCell(Self.wants)
                        NeedsYouClockLabel(waiting: row.waiting, expiresIn: row.expiresIn).shellCell(Self.clock)
                    }
                    .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight, alignment: .leading)
                    ZStack(alignment: .trailing) {
                        Color.clear.frame(width: Self.verbs, height: 1)
                        // An answer on its way and the held outcome take the cue's place.
                        if row.isRunning || row.answer != nil || row.result?.isDone == true {
                            // A hand-off's outcome reads in its own words (#250).
                            NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer,
                                            answerTitle: row.answer.map(row.approval.outcomeTitle), verbs: [])
                        } else {
                            NeedsYouReviewCue()
                        }
                    }
                }
                .padding(.horizontal, Space.m)
                .padding(.vertical, Space.xs)
                .frame(minHeight: theme.space.rowHeight)
            }
            .buttonStyle(ShellRowButtonStyle(isSelected: key == selected))
            .modifier(ReviewRowOpening(id: key,
                                       // A hand-off names its own summary, so same-headline rows stay distinct (#250).
                                       spoken: "\(row.approval.spokenSubject), \(row.resourceName) on \(row.serverName)"
                                        + NetworkSpoken.suffix(row.answer.map(row.approval.outcomeTitle)
                                                               ?? NetworkSpoken.clock(waiting: row.waiting, expiresIn: row.expiresIn)),
                                       identifier: "network-approval-\(row.id)", isSelected: key == selected,
                                       help: "Review this request and the grant it runs under",
                                       copyTitle: "Copy Link to Approval", focus: focus, open: { open(row) },
                                       copyLink: copyLink.map { copy in { copy(row) } }))
            // The row a closed review returns to is brought into view when it isn't.
            .modifier(NeedsYouRowReveal(id: returnTo?.id == key ? "network-approval-return-\(key)-\(returnTo?.token ?? 0)" : nil))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(NetworkApprovalReview.id), selectedID: selected, focus: focus))
    }
}

struct NetworkAccessTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkAccessRow]
    /// The row in the aside.
    var selected: String? = nil
    let now: Date
    /// Opens the request in the page's aside, where it is shared, declined or withdrawn.
    let review: (NetworkAccessRow) -> Void

    private static let who = ShellColumn(title: "who", width: NetworkLayout.personColumn)
    private static let what = ShellColumn(title: "asks for")
    private static let way = ShellColumn(title: "sent", width: 56)
    private static let sent = ShellColumn(title: "when", width: 72, alignment: .trailing)
    private static let verbs: CGFloat = 96

    var body: some View {
        ShellTable(columns: [Self.who, Self.what, Self.way, Self.sent], trailing: Self.verbs, items: rows,
                   empty: "No access request is open. Ask for access from the Directory.") { row in
            let request = row.request
            ShellTableRow(isSelected: row.id == selected, spoken: spoken(row), hint: "Shows the request",
                          select: { review(row) }, trailing: Self.verbs) {
                ShellPersonCell(name: row.who, serverID: row.server, serverName: row.serverName).shellCell(Self.who)
                ShellCellText(title: row.resourceName, detail: row.result?.rowText ?? MultiplayerAccessRequestsPage.detail(request),
                              detailTone: row.result?.rowTone ?? .neutral)
                    .shellCell(Self.what)
                MultiplayerBadge(text: row.isIncoming ? "to you" : "by you", tone: row.isIncoming ? .attention : .neutral)
                    .shellCell(Self.way)
                ShellCellFigure(text: MultiplayerActivityRow.time(request.createdAt, now: now)).shellCell(Self.sent)
            } verbs: {
                // Review is the queue's one verb; Share, Decline and Withdraw are in the aside.
                if row.isIncoming || request.isPending {
                    NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer, verbs: [
                        MultiplayerRowVerb(id: "review", title: "Review", isPrimary: row.isIncoming,
                                           hint: row.isIncoming ? "Review \(row.who)’s request"
                                                                : "Review your request for \(row.resourceName)",
                                           action: { review(row) })
                    ])
                } else {
                    MultiplayerStateLabel(lamp: request.status == "granted" ? .on : .off, text: request.statusTitle,
                                          tone: request.status == "granted" ? .working : .neutral)
                }
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-access-\(row.id)")
        }
    }

    private func spoken(_ row: NetworkAccessRow) -> String {
        let when = MultiplayerActivityRow.time(row.request.createdAt, now: now)
        let sent = when.isEmpty ? "" : " Sent \(when)."
        return row.isIncoming
            ? "\(row.who) asks for \(row.resourceName) on \(row.serverName). \(MultiplayerAccessRequestsPage.detail(row.request))\(sent)"
            : "You asked \(row.who) for \(row.resourceName) on \(row.serverName). \(row.request.statusTitle).\(sent)"
    }
}

/// Network, Approvals.
///
/// A row's one action is Review. It opens the approval here, in the review Needs you draws for a
/// network approval: in the page's aside, or over the page when the person chose Full, per
/// approval. Approve and Deny are in the review and go out as the page's `decide` action. The
/// page stays under the review at its full width and its own scroll position, and closing returns
/// the keyboard to the approval's row. An access request opens in the same aside with Share,
/// Decline or Withdraw. The grant sheet takes the aside; closing it shows the same approval or
/// request.
struct NetworkApprovalsPage: View {
    let pages: NetworkPages
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = NetworkApprovalReview.copy
    /// What the person pressed in the review, by approval, for a result that names no outcome.
    @State private var pressed: [String: NeedsYouDecision] = [:]

    /// The approval the window's route names. It is opened in the review and the route is put away.
    private var routed: String? { NetworkApprovalReview.routed(pages.content.sharePage) }

    /// The review state as it is drawn: an unlisted approval is being looked for until the network
    /// has been read once.
    private var review: NeedsYouReviewState {
        NetworkApprovalReview.state(pages.selection.approvalReview, routed: routed, hasLoaded: pages.content.hasLoaded)
    }

    /// The review state as it is kept: what the window holds, with a routed approval opened in it.
    /// What is drawn only while the network loads is never written back.
    private var kept: NeedsYouReviewState {
        NetworkApprovalReview.state(pages.selection.approvalReview, routed: routed, hasLoaded: true)
    }

    var body: some View {
        let state = pages.content
        let approvals = state.approvalRows
        let review = review
        let open = approvals.first { NetworkApprovalReview.id($0) == review.selectedID }
        let detail = open.map { NetworkApprovalReview.detail($0, in: state) }
        // The grant sheet is a form in the aside: while it is open the aside shows it, not the review.
        let subject = pages.selection.grant == nil
            ? review.subject(in: NetworkApprovalReview.inbox(approvals, pressed: pressed), detail: detail, now: state.now) : nil
        // Full, when the person chose it, covers the page; otherwise the review lies in the aside.
        ReviewDetailLayout(mode: subject != nil && review.mode == .full ? .full : nil) {
            page(approvals, review: review, subject: subject, isSending: open?.isRunning == true)
        } list: {
            EmptyView()
        } detail: { _, _ in
            if let subject { approvalReview(subject, shown: .full, mode: review.mode, isSending: open?.isRunning == true) }
        }
        .onAppear {
            adopt()
            keep(subject, detail)
        }
        .onChange(of: routed) { _, _ in adopt() }
        .onChange(of: subject) { _, next in keep(next, detail) }
    }

    /// The width key of the Approvals aside: the approval, the access request and the grant sheet
    /// it opens share it.
    static let asideKey = "network.approvals.request"

    /// The review Needs you draws for a network approval. The aside fits at every width, so Beside
    /// is always offered.
    private func approvalReview(_ subject: NeedsYouReviewSubject, shown: NeedsYouReviewMode, mode: NeedsYouReviewMode,
                                isSending: Bool) -> some View {
        NeedsYouReview(subject: subject, shown: shown, mode: mode, offersAside: true,
                       link: NetworkApprovalReview.link(to: subject.id), draft: .constant(""),
                       isSending: isSending,
                       backTitle: NetworkApprovalReview.backTitle,
                       linkHelp: NetworkApprovalReview.linkHelp(for: subject.id),
                       unlistedFacts: NetworkApprovalReview.unlistedFacts(for: subject.id)) { action in
            act(action, on: subject)
        }
        .accessibilityIdentifier("network-approval-review")
    }

    private func page(_ approvals: [NetworkApprovalRow], review: NeedsYouReviewState, subject: NeedsYouReviewSubject?,
                      isSending: Bool) -> some View {
        let state = pages.content, actions = pages.actions
        let access = state.accessRows
        let request = access.first { $0.id == pages.selection.access }
        let beside = subject.flatMap { review.mode == .aside ? $0 : nil }
        return NetworkPageScaffold(place: NetworkPlace.approvals, pages: pages) {
            VStack(alignment: .leading, spacing: Space.l) {
                VStack(alignment: .leading, spacing: Space.s) {
                    // An answered row still shows its outcome, but it no longer waits and isn't counted.
                    ShellBandHeading(title: "Waiting on you", count: "\(approvals.filter { $0.answer == nil }.count)",
                                     note: approvals.isEmpty ? nil : "A grant set to Ask each time stops here until you answer.")
                    NetworkApprovalTable(rows: approvals, selected: review.selectedID,
                                         open: { row in
                                             // One thing in the aside: an open grant sheet or access request gives way.
                                             var next = pages.selection
                                             next.access = nil
                                             next.grant = nil
                                             var opened = kept
                                             opened.open(NetworkApprovalReview.id(row))
                                             next.approvalReview = opened
                                             actions.select(next)
                                         },
                                         copyLink: { row in
                                             if let link = NetworkApprovalReview.link(to: NetworkApprovalReview.id(row)) { copy(link) }
                                         },
                                         returnTo: review.returnTo)
                }
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Access requests", count: "\(access.filter { $0.answer == nil }.count)",
                                     note: "Review shows the request. Sharing it answers the request.")
                    NetworkAccessTable(rows: access, selected: request?.id, now: state.now,
                                       review: { row in select(access: row.id) })
                }
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: pages.selection.grant != nil || request != nil || beside != nil,
                       label: pages.selection.grant != nil ? "Share" : request != nil ? "Access request" : "Approval") {
                // The grant sheet wins: Share on an access request turns the aside into it, and
                // Cancel returns to the same request because its selection is kept.
                if let server = pages.selection.grant {
                    NetworkGrantInspector(server: server, pages: pages)
                } else if let request {
                    accessInspector(request)
                } else if let beside {
                    approvalReview(beside, shown: .aside, mode: review.mode, isSending: isSending).fillsPageAside()
                }
            }
        }
    }

    // MARK: The review's intents

    /// Writes the review state the page draws, changed, into the window's own selection.
    private func update(_ change: (inout NeedsYouReviewState) -> Void) {
        var next = pages.selection, changed = kept
        change(&changed)
        guard changed != next.approvalReview else { return }
        next.approvalReview = changed
        pages.actions.select(next)
    }

    /// Takes an approval the route names into the review, and puts the route away: the review
    /// state is then the one place that says which approval is open, so it stays open while
    /// another network page uses the route.
    private func adopt() {
        guard routed != nil else { return }
        update { _ in }
        pages.actions.close()
    }

    /// Keeps what the list says about the open approval, so its outcome outlives its row.
    private func keep(_ subject: NeedsYouReviewSubject?, _ detail: NeedsYouDetail?) {
        guard let subject, let item = subject.item, pages.content.approvalRows.contains(where: { NetworkApprovalReview.id($0) == subject.id }),
              let next = kept.remembering(item, detail: detail, now: pages.content.now) else { return }
        update { $0 = next }
    }

    private func act(_ action: NeedsYouReviewAction, on subject: NeedsYouReviewSubject) {
        let actions = pages.actions
        switch action {
        case .close:
            update { $0.close(rows: pages.content.approvalRows.map(NetworkApprovalReview.id)) }
            if routed != nil { actions.close() }
        case .setMode(let mode):
            update { $0.setMode(mode) }
        case .copy(let text):
            copy(text)
        case .openSource:
            // Earlier uses of this resource. The approval stays selected here.
            guard let target = NetworkApprovalReview.target(of: subject.id),
                  let row = pages.content.approvalRows.first(where: { NetworkApprovalReview.id($0) == subject.id }) else { return }
            actions.go(NetworkPlace.audit)
            actions.openAudit(row.approval.resource, target.server)
        case .choose(let verb):
            // The approval is read again from the list as it stands. One that is answered, has an
            // answer on its way, has lapsed or is no longer listed is not sent; the review says which.
            // A workspace hand-off's Start and Decline take the same approve and deny calls (#250).
            guard let decision = verb.decision,
                  let row = pages.content.approvalRows.first(where: { NetworkApprovalReview.id($0) == subject.id }),
                  let approve = NetworkApprovalReview.approves(decision, handoff: row.approval.workspaceHandoff),
                  NetworkApprovalReview.canAnswer(row) else { return }
            pressed[subject.id] = decision
            actions.decide(row.approval, row.server, approve)
        case .answer:
            // A network approval takes no written answer.
            break
        }
    }

    /// Chooses an access request, or none, in one selection: `select` replaces the whole selection,
    /// so two writes would undo each other. Choosing one closes the grant sheet and the open
    /// approval without sending the keyboard back to the approval's row: the person is on the
    /// request's row.
    private func select(access id: String?) {
        // An approval a route still names would open again over the request.
        if id != nil, routed != nil { pages.actions.close() }
        var next = pages.selection
        next.access = id
        next.grant = nil
        if id != nil, next.approvalReview.isOpen {
            var closed = kept
            closed.close(rows: [])
            next.approvalReview = closed
        }
        pages.actions.select(next)
    }

    /// An access request, with the answers that were the row's: Share and Decline on one sent to
    /// you, Withdraw on one you sent that still waits.
    private func accessInspector(_ row: NetworkAccessRow) -> some View {
        let state = pages.content, actions = pages.actions
        let request = row.request, now = state.now
        var lines: [(label: String, value: String)] = [
            (row.isIncoming ? "From" : "To", row.who),
            ("Resource", row.resourceName),
            ("Actions", request.actionsTitle)
        ]
        let when = MultiplayerActivityRow.time(request.createdAt, now: now)
        if !when.isEmpty { lines.append(("Sent", when)) }
        if !row.isIncoming { lines.append(("State", request.statusTitle)) }
        // The whole note, cleaned and redacted as the row's is, without the row's 140-character cut.
        let note = MultiplayerText.clean(request.note, limit: max(request.note.count, 1), redact: true)
        let settled = row.isRunning || row.answer != nil || row.result?.isDone == true
        let explanation = row.isIncoming
            ? "Share opens the share sheet with what they asked for. Sharing answers the request; Decline refuses it and they can ask again."
            : "\(row.who) decides. Withdraw takes the request back."
        return NetworkInspector(title: "Access request", serverID: row.server, serverName: row.serverName,
                                state: row.isRunning ? (.waiting, "Sending", .neutral) : nil,
                                note: row.result?.rowText, close: { select(access: nil) }) {
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.s) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                        MultiplayerSummaryLine(label: line.label, value: line.value)
                    }
                    if !note.isEmpty {
                        Text("“\(note)”").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            .accessibilityLabel("Note: \(note)")
                            .accessibilityIdentifier("network-access-note")
                    }
                    Text(explanation).font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        } footer: {
            if row.isIncoming {
                Button("Decline") { actions.removeAccess(request, row.server, true) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(settled)
                    .accessibilityLabel("Decline \(row.who)’s request")
                    .accessibilityIdentifier("network-access-decline")
                Button("Share…") { actions.reviewAccess(request, row.server) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(state.isBusy || settled)
                    .help("Open the share sheet with what \(row.who) asked for")
                    .accessibilityIdentifier("network-access-share")
            } else if request.isPending {
                Button("Withdraw") { actions.removeAccess(request, row.server, false) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(settled)
                    .accessibilityLabel("Withdraw your request for \(row.resourceName)")
                    .accessibilityIdentifier("network-access-withdraw")
            }
        }
    }
}

// MARK: - Shared

/// Your resources. A row's cells are one button that opens the resource, as on Directory; Share…
/// stays its own button after them. `compact` keeps the resource and its grant count for the
/// column beside the open resource, with no verbs.
struct NetworkSharedTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkSharedRow]
    let selected: String?
    let now: Date
    let isBusy: Bool
    var compact = false
    /// Copies the link that opens a row. Nil offers no link.
    var copyLink: ((NetworkSharedRow) -> Void)? = nil
    /// The row keyboard focus goes back to when the resource closes, by row ID.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The selected row is kept in view: the list beside an open resource.
    var revealsSelected = false
    let open: (NetworkSharedRow) -> Void
    let share: (NetworkSharedRow) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let name = ShellColumn(title: "resource")
    private static let people = ShellColumn(title: "shared with", width: 176)
    private static let grants = ShellColumn(title: "grants", width: 48, alignment: .trailing)
    private static let lapses = ShellColumn(title: "first lapses", width: 132, alignment: .trailing)
    private static let verbs: CGFloat = 64

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.name, Self.grants] : [Self.name, Self.people, Self.grants, Self.lapses],
                   trailing: compact ? 0 : Self.verbs, items: rows,
                   empty: "You share nothing yet. Share a worker or a repository from its menu on the wall.") { row in
            let isSelected = row.id == selected
            NetworkSharingRow(id: row.id, spoken: spoken(row), identifier: "network-shared-\(row.id)", isSelected: isSelected,
                              help: "Show who can use this resource", trailing: compact ? 0 : Self.verbs, focus: focus,
                              open: { open(row) }, copyLink: copyLink.map { copy in { copy(row) } }) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerResourceKind.symbol(for: row.resource.kind),
                                    tone: row.grants.isEmpty ? .neutral : .working, size: 20)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: Space.s) {
                            ShellCellText(title: row.resource.name.multiplayerDisplay)
                            Text(MultiplayerResourceKind.title(for: row.resource.kind).multiplayerDisplay)
                                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                        }
                        HStack(spacing: Space.s) {
                            ShellServerTag(id: row.server, name: row.serverName)
                            if let holder = row.holders.first { MultiplayerHolderBadge(who: holder.who) }
                        }
                    }
                }
                .shellCell(Self.name)
                if !compact { people(row).shellCell(Self.people) }
                ShellCellFigure(text: "\(row.grants.count)").shellCell(Self.grants)
                if !compact {
                    ShellCellFigure(text: row.nextExpiry.map { MultiplayerTime.display($0, now: now) } ?? "–").shellCell(Self.lapses)
                }
            } verbs: {
                if !compact {
                    MultiplayerVerbStrip(verbs: [
                        MultiplayerRowVerb(id: "share", title: "Share…", isEnabled: !isBusy,
                                           hint: "Share \(row.resource.name.multiplayerDisplay) with a friend", action: { share(row) })
                    ])
                }
            }
            .padding(.vertical, Space.xs)
            // The open row, and the row a closed resource returns to, are brought into view.
            .modifier(NeedsYouRowReveal(id: reveal(row, isSelected: isSelected)))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(\.id), selectedID: selected, focus: focus))
    }

    private func reveal(_ row: NetworkSharedRow, isSelected: Bool) -> String? {
        if revealsSelected && isSelected { return "network-shared-open-\(row.id)" }
        if let returnTo, returnTo.id == row.id { return "network-shared-return-\(row.id)-\(returnTo.token)" }
        return nil
    }

    /// The first three people as avatars, then how many more.
    @ViewBuilder private func people(_ row: NetworkSharedRow) -> some View {
        let people = row.people
        if people.isEmpty {
            Text("no one yet").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
        } else {
            HStack(spacing: Space.xs) {
                ForEach(people.prefix(3), id: \.self) { MultiplayerAvatar(image: nil, name: $0, size: 18) }
                Text(people.prefix(2).map(\.multiplayerDisplay).joined(separator: ", ") + (people.count > 2 ? " +\(people.count - 2)" : ""))
                    .themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
            }
        }
    }

    private func spoken(_ row: NetworkSharedRow) -> String {
        let who = row.people.isEmpty ? "shared with no one" : "shared with \(row.people.map(\.multiplayerDisplay).formatted(.list(type: .and)))"
        return "\(row.resource.name.multiplayerDisplay) on \(row.serverName), \(who)"
    }
}

/// One of your resources in its detail: every grant on it, and who holds control now. A grant a
/// link named is marked and brought into view, never revoked: Revoke… still asks under its row.
struct NetworkSharedInspector: View {
    let row: NetworkSharedRow
    let pages: NetworkPages
    let chrome: NetworkSharingChrome
    /// Puts a grant's link on the pasteboard.
    var copy: (String) -> Void = NetworkSharingReview.copy

    private var target: NetworkSharingTarget {
        NetworkSharingTarget(kind: .shared, server: row.server, resource: row.resource.id)
    }

    /// The grant a link named, as `server/grant`, when it is on this resource.
    private var marked: String? {
        guard let key = pages.selection.sharedGrant, row.grants.contains(where: { "\(row.server)/\($0.id)" == key }) else { return nil }
        return key
    }

    /// The grant a link named that this resource doesn't hold, by its ID.
    private var missingGrant: String? {
        guard let key = pages.selection.sharedGrant, marked == nil else { return nil }
        let prefix = "\(row.server)/"
        return key.hasPrefix(prefix) ? String(key.dropFirst(prefix.count)) : key
    }

    /// A Revoke that waits is brought into view first; otherwise the marked grant.
    private var reveal: String? {
        if let revoking = pages.selection.revoking { return "revoke-\(revoking)" }
        return marked.map { "grant-\($0)" }
    }

    var body: some View {
        let state = pages.content, actions = pages.actions
        NetworkSharingDetail(target: target, title: row.resource.name.multiplayerDisplay, serverName: row.serverName, chrome: chrome,
                             note: actions.revoke == nil ? "Revoke a grant from the server’s page in the network panel." : nil,
                             pages: pages, reveal: reveal) {
            if let missingGrant {
                NetworkSharingGrantNote(grant: missingGrant, resourceName: row.resource.name.multiplayerDisplay,
                                        dismiss: { mark(nil) })
                ThemeRule()
            }
            if !row.holders.isEmpty {
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.s) {
                        MultiplayerBandHeading(title: "Control", count: "\(row.holders.count)")
                        ForEach(row.holders) { holder in
                            MultiplayerHolderRow(handover: holder, resourceName: row.resource.name.multiplayerDisplay,
                                                 now: state.now, isBusy: state.isBusy,
                                                 onTakeBack: { actions.takeBack(holder, row.server) })
                        }
                    }
                }
            }
            MultiplayerBand {
                VStack(alignment: .leading, spacing: 2) {
                    MultiplayerBandHeading(title: "Grants", count: row.grants.isEmpty ? nil : "\(row.grants.count)")
                    if row.grants.isEmpty {
                        Text("No one can use this yet.").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
                    }
                    ForEach(row.grants) { grant in
                        let key = "\(row.server)/\(grant.id)"
                        let result = state.results[NetworkActionResult.key(.grant, grant.id, on: row.server)]
                        let isRunning = state.running.contains(NetworkActionResult.key(.grant, grant.id, on: row.server))
                        let link = target.naming(grant: grant.id).link
                        MultiplayerRow(symbol: MultiplayerCapability.symbol(grant.capability), tone: .working,
                                       title: grant.handle, caption: result?.reason ?? Self.caption(grant, now: state.now)) {
                            if isRunning {
                                MultiplayerSpinner()
                            } else if actions.revoke != nil {
                                // The first press asks; the confirm under the row ends the grant.
                                Button("Revoke…") { select(revoking: key) }
                                    .buttonStyle(MultiplayerTrayButtonStyle())
                                    .disabled(state.isBusy || pages.selection.revoking == key)
                                    .accessibilityLabel("Revoke \(MultiplayerCapability.title(grant.capability)) from \(grant.handle.multiplayerDisplay)")
                            }
                        }
                        .modifier(ShellSelectable(isSelected: marked == key))
                        .contextMenu {
                            if let link {
                                Button("Copy Link to Grant") { copy(link) }
                            }
                        }
                        .accessibilityValue(marked == key ? "Linked" : "")
                        .accessibilityIdentifier("network-shared-grant-\(grant.id)")
                        .id("grant-\(key)")
                        if pages.selection.revoking == key, let revoke = actions.revoke {
                            MultiplayerInlineConfirm(
                                message: "Revoke \(MultiplayerCapability.title(grant.capability)) from \(grant.handle.multiplayerDisplay)? \(grant.handle.multiplayerDisplay) can no longer use \(row.resource.name.multiplayerDisplay) this way. Requests already running finish. You can share it again later.",
                                keepTitle: "Keep grant", confirmTitle: "Revoke", isBusy: state.isBusy,
                                onCancel: { select(revoking: nil) },
                                onConfirm: {
                                    select(revoking: nil)
                                    revoke(grant, row.server)
                                })
                                .id("revoke-\(key)")
                        }
                    }
                }
            }
        } footer: {
            Button("Audit") {
                actions.go(NetworkPlace.audit)
                actions.openAudit(row.resource.id, row.server)
            }
            .buttonStyle(MultiplayerTrayButtonStyle())
            .help("See every use of this resource")
            Button("Share…") { actions.share(row.server, nil, row.resource.id) }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(state.isBusy)
        }
    }

    private func select(revoking key: String?) {
        var next = pages.selection
        next.revoking = key
        pages.actions.select(next)
    }

    private func mark(_ key: String?) {
        var next = pages.selection
        next.sharedGrant = key
        pages.actions.select(next)
    }

    /// "Consult, up to 10 uses, until 14:30".
    static func caption(_ grant: MultiplayerGrant, now: Date) -> String {
        var parts = [MultiplayerCapability.title(grant.capability)]
        if let uses = grant.maxUses { parts.append("up to \(MultiplayerGrantLimits.usesTitle(uses))") }
        if let expiresAt = grant.expiresAt { parts.append("until \(MultiplayerTime.display(expiresAt, now: now))") }
        return parts.joined(separator: ", ")
    }
}

/// Network, Shared.
///
/// A row's cells open the resource here, in the page's aside or Full, as on Directory. Its grants,
/// Revoke… with its confirmation, Take back, Audit and Share… are in the detail and name that
/// resource. Share… turns the aside into the grant sheet, and closing it shows the same resource.
struct NetworkSharedPage: View {
    let pages: NetworkPages
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = NetworkSharingReview.copy

    var body: some View {
        let state = pages.content
        let rows = state.sharedRows
        let review = pages.selection.sharedReview
        let subject = pages.selection.grant == nil
            ? NetworkSharingReview.subject(review, rows: rows.map(\.id), hasLoaded: state.hasLoaded) : nil
        // Full, when the person chose it, covers the page; otherwise the resource lies in the aside.
        ReviewDetailLayout(mode: subject != nil && review.mode == .full ? .full : nil) {
            page(rows, review: review, subject: subject)
        } list: {
            EmptyView()
        } detail: { _, _ in
            if let subject { detail(subject, rows: rows, shown: .full) }
        }
    }

    /// The width key of the Shared aside: a resource and the grant sheet it opens share it.
    static let asideKey = "network.shared.resource"

    private func page(_ rows: [NetworkSharedRow], review: NeedsYouReviewState, subject: NetworkSharingSubject?) -> some View {
        let state = pages.content
        let beside = subject.flatMap { review.mode == .aside ? $0 : nil }
        let shown = beside.flatMap { s in rows.first { $0.id == s.id } }
        return NetworkPageScaffold(place: NetworkPlace.shared, pages: pages) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "You share", count: "\(rows.count)")
                NetworkSharedTable(rows: rows, selected: review.selectedID, now: state.now, isBusy: state.isBusy,
                                   copyLink: copyLink, returnTo: review.returnTo, open: open, share: share)
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: pages.selection.grant != nil || beside != nil,
                       label: pages.selection.grant != nil ? "Share" : shown?.resource.name.multiplayerDisplay ?? "Resource") {
                // Share… turns the aside into the grant sheet; Cancel returns to the same resource.
                if let server = pages.selection.grant {
                    NetworkGrantInspector(server: server, pages: pages)
                } else if let beside {
                    detail(beside, rows: rows, shown: .aside).fillsPageAside()
                }
            }
        }
    }

    /// The open resource, beside the page or Full. The aside fits at every width, so Beside is always offered.
    @ViewBuilder private func detail(_ subject: NetworkSharingSubject, rows: [NetworkSharedRow], shown: NeedsYouReviewMode) -> some View {
        let state = pages.content, review = pages.selection.sharedReview
        if let target = NetworkSharingTarget(rowID: subject.id, kind: .shared) {
            let chrome = NetworkSharingChrome(shown: shown, mode: review.mode, offersAside: true,
                                              close: { update { $0.closeSharing(.shared, rows: rows.map(\.id)) } },
                                              setMode: { mode in update { $0.setSharingMode(mode, on: .shared) } },
                                              copy: copy)
            if case .listed(let id) = subject, let row = rows.first(where: { $0.id == id }) {
                NetworkSharedInspector(row: row, pages: pages, chrome: chrome, copy: copy)
            } else {
                let phase: NeedsYouReviewPhase = if case .unlisted(_, let phase) = subject { phase } else { .missing }
                NetworkSharingDetail(target: target.naming(grant: grantID(of: target)), title: target.resource,
                                     serverName: state.serverName(target.server), chrome: chrome) {
                    NetworkSharingUnlisted(target: target.naming(grant: grantID(of: target)), phase: phase)
                }
            }
        }
    }

    /// The grant ID a link marked on an unlisted resource, for what was asked for.
    private func grantID(of target: NetworkSharingTarget) -> String? {
        let prefix = "\(target.server)/"
        guard let key = pages.selection.sharedGrant, key.hasPrefix(prefix) else { return nil }
        return String(key.dropFirst(prefix.count))
    }

    // MARK: Intents

    private func open(_ row: NetworkSharedRow) {
        update { $0.openSharing(NetworkSharingTarget(kind: .shared, server: row.server, resource: row.resource.id)) }
    }

    private func share(_ row: NetworkSharedRow) {
        pages.actions.share(row.server, nil, row.resource.id)
    }

    private func copyLink(_ row: NetworkSharedRow) {
        if let link = NetworkSharingTarget(kind: .shared, server: row.server, resource: row.resource.id).link { copy(link) }
    }

    /// Writes the window's selection, changed.
    private func update(_ change: (inout NetworkPagesSelection) -> Void) {
        var next = pages.selection
        change(&next)
        guard next != pages.selection else { return }
        pages.actions.select(next)
    }
}

fileprivate extension View {
    /// A detail that scrolls on its own and keeps its actions at its foot (`NetworkSharingDetail`,
    /// `NeedsYouReview`), drawn in a page aside. It takes the aside's whole height and, past the
    /// aside's padding, its whole width, so the aside's own scroll view has nothing to scroll and
    /// the detail's footer stays in view.
    func fillsPageAside() -> some View {
        containerRelativeFrame(.vertical).padding(-Space.m)
    }
}
