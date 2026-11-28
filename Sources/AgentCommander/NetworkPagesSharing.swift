import SwiftUI

// ATOMIC LEVEL: Organisms and pages (Network: Directory, Approvals, Shared).
// Three collections with an inspector. The tables are the main window's; what the inspector holds
// is the tray's organism for that thing, used as it is: the directory card, the request-access
// form and the grant sheet. An approval opens in the Needs you review, beside the table or over
// the page (NetworkApprovalReview.swift, ReviewDetail.swift).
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
        let found = state.server(server)
        if let host = pages.grantHost {
            // The network model's own sheet, with its footer: Share reports its result there, and a
            // refusal stays on the sheet.
            NetworkInspector(title: "Share", serverID: server, serverName: state.serverName(server), close: actions.closeGrant) {
                host(server)
            }
            // A sheet opened by Review or Share may be under the table in a narrow window.
            .shellRevealed("grant-sheet", anchor: .top)
        } else {
            sample.shellRevealed("grant-sheet", anchor: .top)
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

struct NetworkDirectoryTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkDirectoryRow]
    let selected: String?
    let select: (NetworkDirectoryRow) -> Void

    private static let name = ShellColumn(title: "resource")
    private static let owner = ShellColumn(title: "owner", width: NetworkLayout.personColumn)
    private static let agent = ShellColumn(title: "runs on", width: 190)
    private static let access = ShellColumn(title: "your access", width: 84)

    var body: some View {
        ShellTable(columns: [Self.name, Self.owner, Self.agent, Self.access], items: rows,
                   empty: "No friend has published a resource yet. When one does, it shows here with what it offers.") { row in
            let entry = row.entry
            ShellTableRow(isSelected: row.id == selected, spoken: spoken(row), hint: "Shows what it offers",
                          select: { select(row) }) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerResourceKind.symbol(for: entry.kind),
                                    tone: entry.granted.isEmpty ? .neutral : .working, size: 20)
                    ShellCellText(title: entry.name.multiplayerDisplay, detail: actions(entry))
                }
                .shellCell(Self.name)
                ShellPersonCell(name: entry.owner.isEmpty ? "a friend" : entry.owner.multiplayerDisplay,
                                serverID: row.server, serverName: row.serverName)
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
                MultiplayerStateLabel(lamp: entry.granted.isEmpty ? (row.isWaiting ? .waiting : .off) : .on,
                                      text: row.access.title, tone: row.access.tone)
                    .shellCell(Self.access)
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-directory-\(row.id)")
        }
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
struct NetworkDirectoryPage: View {
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        let rows = state.directoryRows
        NetworkPageScaffold(place: NetworkPlace.directory, pages: pages) {
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Offered by friends", count: "\(rows.count)")
                    NetworkDirectoryTable(rows: rows, selected: selected(in: rows)?.id) { row in
                        var next = pages.selection
                        next.directory = row.id
                        actions.select(next)
                    }
                }
            } inspector: {
                inspector(selected(in: rows))
            }
        }
    }

    /// The entry being asked for wins; otherwise the row the person chose.
    private func selected(in rows: [NetworkDirectoryRow]) -> NetworkDirectoryRow? {
        if let page = pages.content.sharePage, case .requestAccess(let resource) = page.page {
            return rows.first { $0.server == page.server && $0.entry.id == resource }
        }
        return rows.first { $0.id == pages.selection.directory }
    }

    @ViewBuilder private func inspector(_ row: NetworkDirectoryRow?) -> some View {
        let state = pages.content, actions = pages.actions
        if let row {
            let asking = state.sharePage.map { $0.server == row.server && $0.page == .requestAccess(resource: row.entry.id) } ?? false
            if asking {
                NetworkInspector(title: "Request access", serverID: row.server, serverName: row.serverName,
                                 note: pages.drafts.access.wrappedValue.actions.isEmpty ? "Choose at least one action." : nil,
                                 close: actions.back) {
                    MultiplayerRequestAccessPage(entry: row.entry, draft: pages.drafts.access)
                } footer: {
                    Button("Cancel", action: actions.back).buttonStyle(MultiplayerTrayButtonStyle())
                    Button("Send request", action: actions.sendAccessRequest)
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(state.isBusy || !pages.drafts.access.wrappedValue.canSend)
                }
            } else {
                NetworkInspector(title: row.entry.name.multiplayerDisplay, serverID: row.server, serverName: row.serverName,
                                 note: nil) {
                    MultiplayerDirectoryPage(entries: [row.entry], isBusy: state.isBusy || state.server(row.server)?.isOnline != true,
                                             isWaiting: { _ in row.isWaiting },
                                             onRequest: { actions.requestAccess($0, row.server) },
                                             onConsult: { actions.consult?($0, row.server) },
                                             onHandOff: { actions.handOff?($0, row.server) })
                } footer: {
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
            NetworkInspectorNote(text: "Choose a resource to see what it offers and what you can do with it.")
        }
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
                            NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer, verbs: [])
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
                                       spoken: "\(row.approval.headline), \(row.resourceName) on \(row.serverName)"
                                        + NetworkSpoken.suffix(row.answer?.title ?? NetworkSpoken.clock(waiting: row.waiting, expiresIn: row.expiresIn)),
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
    /// The row in the inspector.
    var selected: String? = nil
    let now: Date
    let isBusy: Bool
    /// Shows a request in the inspector. Nil leaves the rows as text.
    var select: ((NetworkAccessRow) -> Void)? = nil
    let review: (NetworkAccessRow) -> Void
    /// Declines a request sent to you, or withdraws one you sent.
    let remove: (NetworkAccessRow) -> Void

    private static let who = ShellColumn(title: "who", width: NetworkLayout.personColumn)
    private static let what = ShellColumn(title: "asks for")
    private static let way = ShellColumn(title: "sent", width: 56)
    private static let sent = ShellColumn(title: "when", width: 72, alignment: .trailing)
    private static let verbs: CGFloat = 150

    var body: some View {
        ShellTable(columns: [Self.who, Self.what, Self.way, Self.sent], trailing: Self.verbs, items: rows,
                   empty: "No access request is open. Ask for access from the Directory.") { row in
            let request = row.request
            ShellTableRow(isSelected: row.id == selected, spoken: spoken(row), hint: "Shows the request",
                          select: select.map { select in { select(row) } }, trailing: Self.verbs) {
                ShellPersonCell(name: row.who, serverID: row.server, serverName: row.serverName).shellCell(Self.who)
                ShellCellText(title: row.resourceName, detail: row.result?.rowText ?? MultiplayerAccessRequestsPage.detail(request),
                              detailTone: row.result?.rowTone ?? .neutral)
                    .shellCell(Self.what)
                MultiplayerBadge(text: row.isIncoming ? "to you" : "by you", tone: row.isIncoming ? .attention : .neutral)
                    .shellCell(Self.way)
                ShellCellFigure(text: MultiplayerActivityRow.time(request.createdAt, now: now)).shellCell(Self.sent)
            } verbs: {
                if row.isIncoming {
                    NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer, verbs: [
                        MultiplayerRowVerb(id: "decline", title: "Decline",
                                           hint: "Decline \(row.who)’s request", action: { remove(row) }),
                        MultiplayerRowVerb(id: "review", title: "Review", isPrimary: true, isEnabled: !isBusy,
                                           hint: "Review \(row.who)’s request in the share sheet", action: { review(row) })
                    ])
                } else if request.isPending {
                    NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer, verbs: [
                        MultiplayerRowVerb(id: "withdraw", title: "Withdraw",
                                           hint: "Withdraw your request for \(row.resourceName)", action: { remove(row) })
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
/// network approval: beside the table when both fit, otherwise over the page, chosen per approval
/// (`ReviewDetailLayout`). Approve and Deny are in the review and go out as the page's `decide`
/// action. The page stays under the review at its own scroll position, and closing returns the
/// keyboard to the approval's row. The grant sheet covers the review; closing it shows the same
/// approval.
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
        // The grant sheet is a form on the page: while it is open the page shows, not the review.
        let subject = pages.selection.grant == nil
            ? review.subject(in: NetworkApprovalReview.inbox(approvals, pressed: pressed), detail: detail, now: state.now) : nil
        ReviewDetailLayout(mode: subject.map { _ in review.mode }) {
            page(approvals, review: review)
        } list: {
            NetworkApprovalCompactList(rows: approvals, pressed: pressed, selectedID: review.selectedID,
                                       accessCount: state.accessRows.filter { $0.answer == nil }.count,
                                       open: { id in update { $0.open(id) } },
                                       copyLink: { id in if let link = NetworkApprovalReview.link(to: id) { copy(link) } })
        } detail: { shown, offersAside in
            if let subject {
                NeedsYouReview(subject: subject, shown: shown, mode: review.mode, offersAside: offersAside,
                               link: NetworkApprovalReview.link(to: subject.id), draft: .constant(""),
                               isSending: open?.isRunning == true,
                               backTitle: NetworkApprovalReview.backTitle,
                               linkHelp: NetworkApprovalReview.linkHelp(for: subject.id),
                               unlistedFacts: NetworkApprovalReview.unlistedFacts(for: subject.id)) { action in
                    act(action, on: subject)
                }
                .accessibilityIdentifier("network-approval-review")
            }
        }
        .onAppear {
            adopt()
            keep(subject, detail)
        }
        .onChange(of: routed) { _, _ in adopt() }
        .onChange(of: subject) { _, next in keep(next, detail) }
    }

    private func page(_ approvals: [NetworkApprovalRow], review: NeedsYouReviewState) -> some View {
        let state = pages.content, actions = pages.actions
        let access = state.accessRows
        return NetworkPageScaffold(place: NetworkPlace.approvals, pages: pages) {
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.l) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        // An answered row still shows its outcome, but it no longer waits and isn't counted.
                        ShellBandHeading(title: "Waiting on you", count: "\(approvals.filter { $0.answer == nil }.count)",
                                         note: approvals.isEmpty ? nil : "A grant set to Ask each time stops here until you answer.")
                        NetworkApprovalTable(rows: approvals, selected: review.selectedID,
                                             open: { row in
                                                 // One thing open at a time: the access request gives way.
                                                 var next = pages.selection
                                                 next.access = nil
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
                                         note: "Review opens the share sheet. Granting it answers the request.")
                        NetworkAccessTable(rows: access, selected: pages.selection.access,
                                           now: state.now, isBusy: state.isBusy,
                                           select: { row in select(access: row.id) },
                                           review: { actions.reviewAccess($0.request, $0.server) },
                                           remove: { actions.removeAccess($0.request, $0.server, $0.isIncoming) })
                    }
                }
            } inspector: {
                if let server = pages.selection.grant {
                    NetworkGrantInspector(server: server, pages: pages)
                } else if let row = access.first(where: { $0.id == pages.selection.access }) {
                    accessInspector(row)
                } else {
                    NetworkInspectorNote(text: "Review opens an approval with the request and the grant it runs under. Choose an access request to see who asks and for what.")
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
            guard let decision = verb.decision, decision == .approved || decision == .denied,
                  let row = pages.content.approvalRows.first(where: { NetworkApprovalReview.id($0) == subject.id }),
                  NetworkApprovalReview.canAnswer(row) else { return }
            pressed[subject.id] = decision
            actions.decide(row.approval, row.server, decision == .approved)
        case .answer:
            // A network approval takes no written answer.
            break
        }
    }

    private func select(access id: String?) {
        var next = pages.selection
        next.access = id
        pages.actions.select(next)
    }

    private func accessInspector(_ row: NetworkAccessRow) -> some View {
        let request = row.request, now = pages.content.now
        var lines: [(label: String, value: String)] = [
            (row.isIncoming ? "From" : "To", row.who),
            ("Resource", row.resourceName),
            ("Asks to", MultiplayerAccessRequestsPage.detail(request))
        ]
        let when = MultiplayerActivityRow.time(request.createdAt, now: now)
        if !when.isEmpty { lines.append(("Sent", when)) }
        if !row.isIncoming { lines.append(("State", request.statusTitle)) }
        return NetworkRequestInspector(title: "Access request", serverID: row.server, serverName: row.serverName, lines: lines,
                                       note: row.isIncoming
                                        ? "Review opens the share sheet with what they asked for. Sharing answers the request; Decline refuses it and they can ask again."
                                        : "\(row.who) decides. Withdraw takes the request back.",
                                       close: { select(access: nil) })
    }
}

// MARK: - Shared

struct NetworkSharedTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkSharedRow]
    let selected: String?
    let now: Date
    let isBusy: Bool
    let select: (NetworkSharedRow) -> Void
    let share: (NetworkSharedRow) -> Void

    private static let name = ShellColumn(title: "resource")
    private static let people = ShellColumn(title: "shared with", width: 176)
    private static let grants = ShellColumn(title: "grants", width: 48, alignment: .trailing)
    private static let lapses = ShellColumn(title: "first lapses", width: 132, alignment: .trailing)
    private static let verbs: CGFloat = 64

    var body: some View {
        ShellTable(columns: [Self.name, Self.people, Self.grants, Self.lapses], trailing: Self.verbs, items: rows,
                   empty: "You share nothing yet. Share a worker or a repository from its menu on the wall.") { row in
            ShellTableRow(isSelected: row.id == selected, spoken: spoken(row), hint: "Shows its grants",
                          select: { select(row) }, trailing: Self.verbs) {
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
                people(row).shellCell(Self.people)
                ShellCellFigure(text: "\(row.grants.count)").shellCell(Self.grants)
                ShellCellFigure(text: row.nextExpiry.map { MultiplayerTime.display($0, now: now) } ?? "–").shellCell(Self.lapses)
            } verbs: {
                MultiplayerVerbStrip(verbs: [
                    MultiplayerRowVerb(id: "share", title: "Share…", isEnabled: !isBusy,
                                       hint: "Share \(row.resource.name.multiplayerDisplay) with a friend", action: { share(row) })
                ])
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-shared-\(row.id)")
        }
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

/// One of your resources: every grant on it, and who holds control now.
struct NetworkSharedInspector: View {
    let row: NetworkSharedRow
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        NetworkInspector(title: row.resource.name.multiplayerDisplay, serverID: row.server, serverName: row.serverName,
                         note: actions.revoke == nil ? "Revoke a grant from the server’s page in the network panel." : nil) {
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
                        if pages.selection.revoking == key, let revoke = actions.revoke {
                            MultiplayerInlineConfirm(
                                message: "Revoke \(MultiplayerCapability.title(grant.capability)) from \(grant.handle.multiplayerDisplay)? \(grant.handle.multiplayerDisplay) can no longer use \(row.resource.name.multiplayerDisplay) this way. Requests already running finish. You can share it again later.",
                                keepTitle: "Keep grant", confirmTitle: "Revoke", isBusy: state.isBusy,
                                onCancel: { select(revoking: nil) },
                                onConfirm: {
                                    select(revoking: nil)
                                    revoke(grant, row.server)
                                })
                                .shellRevealed("revoke-\(key)")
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

    /// "Consult, up to 10 uses, until 14:30".
    static func caption(_ grant: MultiplayerGrant, now: Date) -> String {
        var parts = [MultiplayerCapability.title(grant.capability)]
        if let uses = grant.maxUses { parts.append("up to \(MultiplayerGrantLimits.usesTitle(uses))") }
        if let expiresAt = grant.expiresAt { parts.append("until \(MultiplayerTime.display(expiresAt, now: now))") }
        return parts.joined(separator: ", ")
    }
}

/// Network, Shared.
struct NetworkSharedPage: View {
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        let rows = state.sharedRows
        let selected = rows.first { $0.id == pages.selection.shared }
        NetworkPageScaffold(place: NetworkPlace.shared, pages: pages) {
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "You share", count: "\(rows.count)")
                    NetworkSharedTable(rows: rows, selected: selected?.id, now: state.now, isBusy: state.isBusy,
                                       select: { row in
                                           var next = pages.selection
                                           next.shared = row.id
                                           actions.select(next)
                                       },
                                       share: { actions.share($0.server, nil, $0.resource.id) })
                }
            } inspector: {
                if let server = pages.selection.grant {
                    NetworkGrantInspector(server: server, pages: pages)
                } else if let selected {
                    NetworkSharedInspector(row: selected, pages: pages)
                } else {
                    NetworkInspectorNote(text: "Choose a resource to see who can use it, for how long, and who holds control.")
                }
            }
        }
    }
}
