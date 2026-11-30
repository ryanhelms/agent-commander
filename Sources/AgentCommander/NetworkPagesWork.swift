import SwiftUI

// ATOMIC LEVEL: Organisms and pages (Network: Hand-offs, Threads, Audit, Fan-out).
// What you sent and what came back. The hand-off detail, the review, the thread and the fan-out
// composer are the tray's organisms, used as they are. Two things are drawn again at page scale
// because the tray's forms are fixed to its width: the audit list becomes a table, and the
// compare columns fill the page instead of scrolling at 196 pt each.
//
// A hand-off, a review, a thread and a fan-out open where they are listed, beside the list or as
// a full view, on the shared review template (NetworkWorkReview.swift). The window's route still
// says which one is open, and every action keeps its workflow and its confirmation.
//
//   NetworkWorkTable        requests you sent: hand-offs, reviews, fan-outs or answers (organism)
//   NetworkHandoffsPage     (page)
//   NetworkThreadsPage      (page)
//   NetworkAuditTable       every use of a shared resource (organism)
//   NetworkAuditPage        (page)
//   NetworkCompareColumns   a fan-out's answers side by side (organism)
//   NetworkFanoutPage       (page)

/// Requests you sent. `compact` leaves out the server and time columns for a narrow list. A row is
/// one button that opens its item: it takes the keyboard back when the item closes, Space and
/// Return open it, and its menu copies the item's link.
struct NetworkWorkTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkWorkRow]
    let selected: String?
    let now: Date
    var compact = false
    let empty: String
    /// The page the rows are on, which says what a row opens.
    var place = NetworkPlace.handoffs
    /// Copies the link that opens a row. Nil offers no link.
    var copyLink: ((NetworkWorkRow) -> Void)? = nil
    /// The row keyboard focus goes back to when its item closes, by row ID.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The selected row is kept in view: the list beside an open item.
    var revealsSelected = false
    let open: (NetworkWorkRow) -> Void
    /// The row whose button has keyboard focus, and the one VoiceOver is on, by row ID.
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let title = ShellColumn(title: "request")
    private static let server = ShellColumn(title: "server", width: NetworkLayout.serverColumn)
    private static let sent = ShellColumn(title: "sent", width: NetworkLayout.timeColumn, alignment: .trailing)
    private static let state = ShellColumn(title: "state", width: NetworkLayout.stateColumn, alignment: .trailing)
    private static let narrowState = ShellColumn(title: "state", width: 112, alignment: .trailing)

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.title, Self.narrowState] : [Self.title, Self.server, Self.sent, Self.state],
                   items: rows, empty: empty) { row in
            let target = NetworkWorkTarget(row: row, on: place)
            let isSelected = row.id == selected
            // The whole row is one button, laid out as `ShellTableRow` lays out its cells, so it
            // lines up with the header.
            Button { open(row) } label: {
                HStack(spacing: Space.m) {
                    HStack(spacing: Space.s) {
                        MultiplayerMark(symbol: row.kind.symbol, tone: row.tone == .failure ? .failure : .neutral, size: 20)
                        ShellCellText(title: row.title, detail: compact ? "\(row.target), \(row.serverName)" : row.target)
                    }
                    .shellCell(Self.title)
                    if !compact {
                        ShellServerTag(id: row.server, name: row.serverName).shellCell(Self.server)
                        ShellCellFigure(text: MultiplayerActivityRow.time(row.at, now: now)).shellCell(Self.sent)
                    }
                    Text(row.state).themeType(theme.type.state).lineLimit(1)
                        .foregroundStyle(.theme(row.tone == .neutral ? \.color.secondary : row.tone.role))
                        .shellCell(compact ? Self.narrowState : Self.state)
                }
                .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight, alignment: .leading)
                .padding(.horizontal, Space.m)
                .contentShape(Rectangle())
            }
            .buttonStyle(ShellRowButtonStyle(isSelected: isSelected))
            .modifier(ReviewRowOpening(id: row.id, spoken: Self.spoken(row),
                                       identifier: "network-work-\(row.id)", isSelected: isSelected,
                                       help: "Show this \(target.noun)", copyTitle: target.copyTitle, focus: focus,
                                       open: { open(row) },
                                       // No link is offered for a kind the codec has no address for.
                                       copyLink: target.link == nil ? nil : copyLink.map { copy in { copy(row) } }))
            .accessibilityHint(isSelected ? "Shown in the detail" : "Opens the detail")
            // The open row, and the row a closed item returns to, are brought into view.
            .modifier(NeedsYouRowReveal(id: revealName(row, isSelected: isSelected)))
            .padding(.vertical, compact ? Space.xs : 0)
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(\.id), selectedID: selected, focus: focus))
    }

    private static func spoken(_ row: NetworkWorkRow) -> String {
        "\(row.kind.title): \(row.title), \(row.target) on \(row.serverName)" + (row.state.isEmpty ? "" : ", \(row.state)")
    }

    private func revealName(_ row: NetworkWorkRow, isSelected: Bool) -> String? {
        if revealsSelected && isSelected { return "network-work-open-\(row.id)" }
        if let returnTo, returnTo.id == row.id { return "network-work-return-\(row.id)-\(returnTo.token)" }
        return nil
    }
}

// MARK: - Hand-offs

/// Network, Hand-offs: hand-offs and reviews you sent. The open one shows its status, result and
/// artifacts beside the list or as a full view.
struct NetworkHandoffsPage: View {
    let pages: NetworkPages
    /// How each item is shown and where focus returns: the window's, for this launch.
    var store: NetworkWorkReviewStore = .launch
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = NetworkWorkReview.copy

    var body: some View {
        let state = pages.content, actions = pages.actions
        let rows = state.workRows
        NetworkWorkReviewPage(place: NetworkPlace.handoffs, pages: pages, store: store, rows: rows,
                              heading: "Sent by you", count: "\(rows.count)", empty: "You have handed nothing off yet.", copy: copy,
                              open: { row in
                                  if row.kind == .review { actions.openReview(row.request, row.server) } else { actions.openHandoff(row.request, row.server) }
                              }) {
            EmptyView()
        } page: { selected, returnTo, open, copyLink in
            NetworkPageScaffold(place: NetworkPlace.handoffs, pages: pages) {
                NetworkSplit {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ShellBandHeading(title: "Sent by you", count: state.sent.figure,
                                         note: "Hand off a task from a friend’s agent in the Directory.")
                        NetworkWorkTable(rows: rows, selected: selected, now: state.now,
                                         empty: "You have handed nothing off yet.", place: NetworkPlace.handoffs,
                                         copyLink: copyLink, returnTo: returnTo, open: open)
                    }
                } inspector: {
                    NetworkInspectorNote(text: "Choose a hand-off to check its run, read its result and see what it left to apply.")
                }
            }
        } detail: { target, chrome in
            detail(target, chrome)
        }
    }

    @ViewBuilder private func detail(_ target: NetworkWorkTarget, _ chrome: NetworkWorkChrome) -> some View {
        let state = pages.content, actions = pages.actions
        let server = state.server(target.server)
        let name = state.serverName(target.server)
        let row = state.workRows.first { NetworkWorkTarget(row: $0, on: NetworkPlace.handoffs) == target }
        if target.kind == .handoff, let row, let sent = server?.handoffs.first(where: { $0.request == target.id }) {
            let draft = pages.selection.apply.flatMap { $0.server == target.server && $0.request == sent.request ? $0 : nil }
            NetworkWorkDetail(target: target, serverName: name, chrome: chrome,
                              note: actions.apply == nil ? "Apply an artifact from the network panel." : nil, pages: pages) {
                // First in the detail, so the confirmation and each result are in view without scrolling.
                NetworkApplyBand(outcomes: NetworkApplyOutcome.list(for: sent.request, on: target.server,
                                                                    artifacts: state.reports[sent.request]?.artifacts ?? [],
                                                                    results: state.results, running: state.running),
                                 draft: draft, isBusy: state.isBusy,
                                 cancel: actions.cancelApply, confirm: actions.confirmApply)
                MultiplayerHandoffDetail(row: sent, target: row.target, state: state.state(of: sent),
                                         report: state.reports[sent.request], now: state.now,
                                         // One artifact at a time: a waiting confirmation holds the others.
                                         isBusy: state.isBusy || draft != nil || (actions.apply == nil && actions.openPanel == nil),
                                         onApply: { index, artifact in
                                             if let apply = actions.apply { apply(index, artifact, sent, target.server) } else { actions.openPanel?() }
                                         })
            } footer: {
                Button("Thread") {
                    actions.go(NetworkPlace.threads)
                    actions.openThread(sent.request, sent.title, target.server)
                }
                .buttonStyle(MultiplayerTrayButtonStyle())
                Button("Check status") { actions.check(sent, target.server, false) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(state.isBusy || sent.run == nil)
                Button("Get result") { actions.check(sent, target.server, true) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(state.isBusy || sent.run == nil)
                    .help("Reads the run’s report and artifacts. Nothing is applied until you choose to.")
            }
        } else if target.kind == .review, let row, let sent = server?.reviews.first(where: { $0.request == target.id }) {
            NetworkWorkDetail(target: target, serverName: name, chrome: chrome, pages: pages) {
                MultiplayerReviewPage(row: sent, target: row.target, review: MultiplayerReview(sent.value), now: state.now,
                                      link: pages.drafts.reviewLink, posted: state.posted[sent.request],
                                      confirming: state.confirmingPost, problem: state.postProblem, isBusy: state.isBusy,
                                      onCancel: actions.cancelPost, onConfirm: actions.confirmPost)
            } footer: {
                Button("Thread") {
                    actions.go(NetworkPlace.threads)
                    actions.openThread(sent.request, sent.title, target.server)
                }
                .buttonStyle(MultiplayerTrayButtonStyle())
                Button("Post to PR…", action: actions.askPost)
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(state.isBusy || state.confirmingPost || state.postProblem != nil)
                    .help(state.postProblem ?? "Shows what will be posted, then asks you to confirm")
            }
        } else {
            NetworkWorkDetail(target: target, serverName: name, chrome: chrome) {
                NetworkWorkUnlisted(target: target, phase: .gone)
            }
        }
    }
}

// MARK: - Apply

/// How applying one artifact of a hand-off's result ended, or that it is running.
struct NetworkApplyOutcome: Identifiable, Equatable {
    enum State: Equatable { case running, done(String), failed(String) }

    let index: Int
    let name: String
    let state: State

    var id: Int { index }

    var lamp: MultiplayerLamp.Kind {
        switch state {
        case .running: .waiting
        case .done: .on
        case .failed: .error
        }
    }

    var word: String {
        switch state {
        case .running: "Applying"
        case .done: "Done"
        case .failed: "Not applied"
        }
    }

    var tone: Tone {
        switch state {
        case .running: .neutral
        case .done: .working
        case .failed: .failure
        }
    }

    /// The sentence under the artifact's name.
    var sentence: String {
        switch state {
        case .running: "Writing it into the checkout…"
        case .done(let message): message
        case .failed(let reason): reason
        }
    }

    /// One outcome per artifact that was applied or is being applied, in the artifacts' order.
    static func list(for request: String, on server: String, artifacts: [MultiplayerArtifact],
                     results: [String: NetworkActionResult], running: Set<String>) -> [NetworkApplyOutcome] {
        artifacts.enumerated().compactMap { index, artifact in
            let key = NetworkApplyDraft.key(request: request, index: index, on: server)
            let name = artifact.name.multiplayerDisplay
            if running.contains(key) { return NetworkApplyOutcome(index: index, name: name, state: .running) }
            switch results[key] {
            case .done(_, _, let message)?:
                return NetworkApplyOutcome(index: index, name: name, state: .done(message ?? "Done. Nothing was overwritten."))
            case .failed(_, _, let reason)?:
                return NetworkApplyOutcome(index: index, name: name, state: .failed(reason))
            case nil:
                return nil
            }
        }
    }
}

/// Under a hand-off's artifacts: the confirmation for the artifact about to be applied, naming
/// the checkout, and how each artifact applied so far ended. It sits in the tray's hand-off
/// detail, so it is built from the tray's own band, well and state label.
struct NetworkApplyBand: View {
    static let confirmation = "network-apply-confirmation"

    let outcomes: [NetworkApplyOutcome]
    let draft: NetworkApplyDraft?
    let isBusy: Bool
    let cancel: () -> Void
    let confirm: () -> Void

    var body: some View {
        if draft != nil || !outcomes.isEmpty {
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.s) {
                    MultiplayerBandHeading(title: outcomes.isEmpty ? "Apply to a checkout" : "Applied", count: outcomes.isEmpty ? nil : "\(outcomes.count)")
                    ForEach(outcomes) { outcome in
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                                Text(outcome.name).font(MultiplayerTheme.data).foregroundStyle(MultiplayerTheme.foreground)
                                    .lineLimit(1).truncationMode(.middle)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                if outcome.state == .running { MultiplayerSpinner() }
                                MultiplayerStateLabel(lamp: outcome.lamp, text: outcome.word, tone: outcome.tone)
                            }
                            Text(outcome.sentence)
                                .font(MultiplayerTheme.sub)
                                .foregroundStyle(outcome.tone == .failure ? AnyShapeStyle(MultiplayerTheme.failure) : AnyShapeStyle(.inkSecondary))
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                        }
                        .accessibilityElement(children: .combine)
                        .accessibilityLabel("\(outcome.name): \(outcome.word). \(outcome.sentence)")
                        .multiplayerArriving()
                    }
                    if let draft {
                        MultiplayerWell(edge: MultiplayerTheme.attention.opacity(0.6)) {
                            VStack(alignment: .leading, spacing: Space.s) {
                                Text(draft.question)
                                    .font(MultiplayerTheme.name)
                                    .foregroundStyle(MultiplayerTheme.foreground)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .accessibilityAddTraits(.isHeader)
                                Text(draft.shownPath)
                                    .font(MultiplayerTheme.mono)
                                    .foregroundStyle(MultiplayerTheme.focus)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .textSelection(.enabled)
                                    .accessibilityLabel("Checkout folder: \(draft.shownPath)")
                                Text(draft.consequence)
                                    .font(MultiplayerTheme.sub)
                                    .foregroundStyle(.inkSecondary)
                                    .fixedSize(horizontal: false, vertical: true)
                                HStack(spacing: Space.s) {
                                    Spacer(minLength: 0)
                                    Button(draft.isPatch ? "Don’t apply" : "Don’t save", action: cancel)
                                        .buttonStyle(MultiplayerTrayButtonStyle())
                                        .keyboardShortcut(.cancelAction)
                                    Button(draft.confirmTitle, action: confirm)
                                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                                        .disabled(isBusy)
                                }
                            }
                        }
                        .multiplayerArriving()
                        .id(Self.confirmation)
                        .accessibilityIdentifier(Self.confirmation)
                    }
                }
                .multiplayerStreaming(draft)
            }
        }
    }
}

// MARK: - Threads

/// Network, Threads: every request you sent. The open one's comments show beside the list or as
/// a full view.
struct NetworkThreadsPage: View {
    let pages: NetworkPages
    var store: NetworkWorkReviewStore = .launch
    var copy: (String) -> Void = NetworkWorkReview.copy

    /// The widest a thread runs.
    private static let measure: CGFloat = 680

    var body: some View {
        let state = pages.content, actions = pages.actions
        let rows = state.threadRows
        NetworkWorkReviewPage(place: NetworkPlace.threads, pages: pages, store: store, rows: rows,
                              heading: "Requests", count: "\(rows.count)", empty: "Nothing you sent has a thread yet.",
                              // A thread opened from a fan-out answer reads itself, whatever the list holds.
                              routedAlwaysShows: true, copy: copy,
                              open: { row in actions.openThread(row.request, row.title, row.server) }) {
            EmptyView()
        } page: { selected, returnTo, open, copyLink in
            NetworkPageScaffold(place: NetworkPlace.threads, pages: pages) {
                CollectionInspector(collectionWidth: NetworkLayout.listWidth + 60, spacing: Space.l) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ShellBandHeading(title: "Requests", count: "\(rows.count)")
                        NetworkWorkTable(rows: rows, selected: selected, now: state.now, compact: true,
                                         empty: "Nothing you sent has a thread yet.", place: NetworkPlace.threads,
                                         copyLink: copyLink, returnTo: returnTo, open: open)
                    }
                } inspector: {
                    NetworkInspectorNote(text: "Choose a request to read its thread and add a comment.")
                        .frame(maxWidth: Self.measure, alignment: .leading)
                }
            }
        } detail: { target, chrome in
            NetworkWorkDetail(target: target, serverName: state.serverName(target.server), chrome: chrome,
                              note: "⌘Return posts.", measure: Self.measure, pages: pages,
                              // A thread read before its list holds it has no link that would find it yet.
                              offersLink: state.lists(target)) {
                MultiplayerThreadPage(title: title(of: target, in: rows), state: state.thread, draft: pages.drafts.comment,
                                      now: state.now, onRetry: actions.reload)
            } footer: {
                Button("Refresh", action: actions.reload).buttonStyle(MultiplayerTrayButtonStyle())
                Button("Post comment", action: actions.postComment)
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .keyboardShortcut(.return, modifiers: .command)
                    .disabled(!state.canComment)
            }
        }
    }

    /// The thread's title: the one it was opened with, or its row's when a link named it by its
    /// request alone.
    private func title(of target: NetworkWorkTarget, in rows: [NetworkWorkRow]) -> String {
        if let page = pages.content.sharePage, case .thread(let request, let title) = page.page,
           request == target.id, !title.isEmpty { return title }
        return rows.first { $0.server == target.server && $0.request == target.id }?.title ?? ""
    }
}

// MARK: - Audit

/// Every use of a shared resource as a table. The tray's audit page is a list at 400 pt; this is
/// its form at page scale, with the same words for each outcome.
struct NetworkAuditTable: View {
    @Environment(\.theme) private var theme
    let entries: [MultiplayerAuditEntry]
    let resourceName: (String) -> String
    let now: Date
    /// Copies the link to the log of an entry's resource. Nil offers no link.
    var copyLink: ((MultiplayerAuditEntry) -> Void)? = nil

    private static let when = ShellColumn(title: "when", width: NetworkLayout.timeColumn)
    private static let who = ShellColumn(title: "who", width: NetworkLayout.personColumn)
    private static let action = ShellColumn(title: "did", width: 136)
    private static let resource = ShellColumn(title: "on", width: 136)
    private static let summary = ShellColumn(title: "summary")
    private static let took = ShellColumn(title: "took", width: 60, alignment: .trailing)
    private static let tokens = ShellColumn(title: "tokens", width: 72, alignment: .trailing)
    private static let outcome = ShellColumn(title: "outcome", width: 112, alignment: .trailing)

    var body: some View {
        ShellTable(columns: [Self.when, Self.who, Self.action, Self.resource, Self.summary, Self.took, Self.tokens, Self.outcome],
                   items: entries,
                   empty: "Nothing has run yet. Each request a friend sends, and each one you send, is recorded here with its outcome.") { entry in
            ShellTableRow(spoken: spoken(entry)) {
                ShellCellFigure(text: MultiplayerActivityRow.time(entry.started ?? entry.ended, now: now)).shellCell(Self.when)
                HStack(spacing: Space.xs + 2) {
                    MultiplayerAvatar(image: nil, name: entry.peer.isEmpty ? "?" : entry.peer, size: 18)
                    ShellCellFigure(text: entry.peer.isEmpty ? "someone" : entry.peer.multiplayerDisplay)
                }
                .shellCell(Self.who)
                Text(MultiplayerCapability.title(entry.action)).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).shellCell(Self.action)
                ShellCellFigure(text: resourceName(entry.resource)).shellCell(Self.resource)
                Text(MultiplayerText.clean(entry.summary, limit: 200, redact: true)).themeType(theme.type.sub)
                    .foregroundStyle(.theme(\.color.secondary)).lineLimit(1).textSelection(.enabled)
                    .shellCell(Self.summary)
                ShellCellFigure(text: Self.duration(entry) ?? "–").shellCell(Self.took)
                ShellCellFigure(text: entry.tokens > 0 ? entry.tokens.formatted() : "–").shellCell(Self.tokens)
                Text(entry.outcomeTitle).themeType(theme.type.state).lineLimit(1)
                    .foregroundStyle(.theme(entry.outcomeTone == .neutral ? \.color.secondary : entry.outcomeTone.role))
                    .shellCell(Self.outcome)
            }
            .contextMenu {
                if let copyLink, !entry.resource.isEmpty {
                    Button("Copy Link to This Resource’s Log") { copyLink(entry) }
                }
            }
        }
    }

    /// How long a request ran: "42 s" or "3 min".
    static func duration(_ entry: MultiplayerAuditEntry) -> String? {
        guard let started = entry.started, let ended = entry.ended, ended > started else { return nil }
        let seconds = Int(ended.timeIntervalSince(started).rounded())
        return seconds < 60 ? "\(max(seconds, 1)) s" : "\(seconds / 60) min"
    }

    private func spoken(_ entry: MultiplayerAuditEntry) -> String {
        let who = entry.peer.isEmpty ? "Someone" : entry.peer.multiplayerDisplay
        return "\(who): \(MultiplayerCapability.title(entry.action).lowercasedFirst), "
            + MultiplayerAuditPage.caption(entry, resourceName: resourceName, now: now) + ", \(entry.outcomeTitle)"
    }
}

/// Network, Audit: one server's log, for every resource or one. The one resource the log is
/// narrowed to is the page's selected item: it has a link, and a link to it opens the log on it.
struct NetworkAuditPage: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages
    var store: NetworkWorkReviewStore = .launch
    var copy: (String) -> Void = NetworkWorkReview.copy

    var body: some View {
        let state = pages.content, actions = pages.actions
        let open = openAudit
        let routed = routed
        let review = store.state
        // A resource a link named: opened when the network lists it, otherwise said to be looked
        // for and then not found. Nothing is read for a resource that is not listed.
        let adoptable = review.adoptable(on: NetworkPlace.audit, routed: routed, isListed: state.lists)
        let awaited = review.subject(on: NetworkPlace.audit, routed: routed, hasLoaded: state.hasLoaded,
                                     routedAlwaysShows: true, isListed: state.lists)
        NetworkPageScaffold(place: NetworkPlace.audit, pages: pages) {
            Button("Refresh", action: actions.reload).buttonStyle(ThemeButtonStyle()).disabled(open == nil)
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                if case .unlisted(let target, let phase)? = awaited {
                    NetworkWorkAwaitedNote(target: target, phase: phase) { store.state.adopt(on: NetworkPlace.audit) }
                }
                HStack(spacing: Space.m) {
                    ShellBandHeading(title: "Log", count: state.audit.value.map { "\($0.count)" },
                                     note: "The latest 200 entries, kept on this Mac.")
                    if state.online.count > 1 {
                        ShellSegments(options: state.online.map { (value: $0.id, title: $0.name, help: "The audit log of \($0.name)") },
                                      selection: open?.server ?? "", choose: { choose("", on: $0) })
                            .accessibilityLabel("Server")
                    }
                    if let open, let server = state.server(open.server), !server.resources.isEmpty {
                        Menu {
                            Button("Every resource") { choose("", on: open.server) }
                            Divider()
                            ForEach(server.resources) { resource in
                                Button(resource.name.multiplayerDisplay) { choose(resource.id, on: open.server) }
                            }
                        } label: {
                            Text(open.resource.isEmpty ? "Every resource" : state.resourceName(open.resource, on: open.server))
                        }
                        .menuStyle(.button)
                        .buttonStyle(ThemeButtonStyle(compact: true))
                        .fixedSize()
                        .accessibilityLabel("Resource")
                    }
                    if let link = routed?.link {
                        NetworkWorkCopyLink(link: link, subject: "this resource’s log", copy: copy)
                    }
                }
                if let open {
                    switch state.audit {
                    case .loading:
                        ShellNote(text: "Reading the audit log…", lamp: .waiting).themePanel()
                    case .failed(let message):
                        HStack {
                            ShellNote(text: message, lamp: .error)
                            Button("Try again", action: actions.reload).buttonStyle(ThemeButtonStyle(compact: true))
                                .padding(.trailing, Space.m)
                        }
                        .themePanel()
                    case .loaded(let entries):
                        NetworkAuditTable(entries: entries, resourceName: { state.resourceName($0, on: open.server) }, now: state.now,
                                          copyLink: { entry in
                                              let target = NetworkWorkTarget(kind: .audit, server: open.server, id: entry.resource)
                                              if let link = target.link { copy(link) }
                                          })
                    }
                } else {
                    ShellNote(text: state.online.isEmpty ? "Sign in to a server to read its audit log." : "Choose a server to read its audit log.")
                        .themePanel()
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

    private var openAudit: (server: String, resource: String)? {
        guard let page = pages.content.sharePage, case .audit(let resource) = page.page else { return nil }
        return (page.server, resource)
    }

    /// The one resource the log is narrowed to. Nil for the log of every resource.
    private var routed: NetworkWorkTarget? {
        pages.content.sharePage.flatMap { NetworkWorkTarget(page: $0.page, server: $0.server) }.flatMap { $0.kind == .audit ? $0 : nil }
    }

    /// The person chose a server or a resource: what a link was waiting for gives way.
    private func choose(_ resource: String, on server: String) {
        store.state.adopt(on: NetworkPlace.audit)
        pages.actions.openAudit(resource, server)
    }

    /// Opens the log on a linked resource the network lists now.
    private func adopt(_ target: NetworkWorkTarget?) {
        guard let target else { return }
        pages.actions.openAudit(target.id, target.server)
    }

    /// The log is on the linked resource: it is no longer waited for.
    private func settle(_ routed: NetworkWorkTarget?) {
        guard let routed, store.state.awaited(on: NetworkPlace.audit)?.target == routed else { return }
        store.state.adopt(on: NetworkPlace.audit)
    }
}

// MARK: - Fan-out

/// A fan-out's answers side by side, each column as wide as the page allows. More columns than
/// fit keep a readable measure and scroll sideways.
struct NetworkCompareColumns: View {
    @Environment(\.theme) private var theme
    let columns: [MultiplayerComparePage.Column]
    let winner: String?
    let choose: (MultiplayerFanoutChild) -> Void
    let thread: (MultiplayerFanoutChild) -> Void

    var body: some View {
        ViewThatFits(in: .horizontal) {
            grid(width: nil).frame(minWidth: CGFloat(columns.count) * NetworkLayout.answerColumn)
            ScrollView(.horizontal) { grid(width: NetworkLayout.answerColumn) }
                .scrollIndicators(.visible)
                .accessibilityLabel("Answers, \(columns.count) columns")
        }
        .animation(theme.motion.animation(theme.motion.standard), value: winner)
    }

    private func grid(width: CGFloat?) -> some View {
        HStack(alignment: .top, spacing: 0) {
            ForEach(Array(columns.enumerated()), id: \.element.id) { index, column in
                if index > 0 { ThemeRule(vertical: true) }
                cell(column)
                    .frame(width: width)
                    .frame(maxWidth: width == nil ? .infinity : nil, maxHeight: .infinity, alignment: .top)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func cell(_ column: MultiplayerComparePage.Column) -> some View {
        let child = column.child
        let isWinner = winner == child.id
        return VStack(alignment: .leading, spacing: Space.s) {
            VStack(alignment: .leading, spacing: 3) {
                Text(column.name.multiplayerDisplay).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.middle)
                Text(column.owner.multiplayerDisplay).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                if let chip = column.capabilities, chip.headline != nil { MultiplayerAgentChip(capabilities: chip) }
                MultiplayerStateLabel(lamp: child.succeeded ? .on : child.isSettled ? .error : .waiting,
                                      text: MultiplayerRequestState.title(child.status),
                                      tone: MultiplayerRequestState.tone(child.status))
                    .padding(.top, 2)
            }
            .accessibilityElement(children: .combine)
            ThemeRule()
            if child.succeeded {
                Text(child.answer).themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else if child.isSettled {
                Text(MultiplayerSentRequest(request: child.id, status: child.status).refusal ?? "No answer.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                HStack(spacing: Space.xs + 2) {
                    MultiplayerSpinner(size: 10)
                    Text("Waiting for this worker.").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                }
                .accessibilityElement(children: .combine)
            }
            Spacer(minLength: 0)
            HStack(spacing: Space.s) {
                if child.succeeded {
                    Button(isWinner ? "Winner" : "Choose winner") { choose(child) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: isWinner ? .primary : .standard))
                        .help(isWinner ? "Clear this choice" : "Mark this answer as the one you’ll use")
                        .accessibilityLabel(isWinner ? "\(column.name.multiplayerDisplay) is the winner"
                                                     : "Choose \(column.name.multiplayerDisplay) as the winner")
                        .accessibilityHint(isWinner ? "Clears the choice" : "Recorded on this Mac only")
                        .accessibilityAddTraits(isWinner ? .isSelected : [])
                }
                Spacer(minLength: 0)
                SymbolButton(symbol: "bubble.left.and.bubble.right", label: "Thread with \(column.name.multiplayerDisplay)") { thread(child) }
                    .foregroundStyle(.theme(\.color.secondary))
            }
        }
        .padding(Space.m)
        .background(isWinner ? theme.color.selection.opacity(0.35).color : Color.clear)
        .overlay(alignment: .top) {
            Rectangle().fill(isWinner ? theme.color.focus.color : Color.clear).frame(height: theme.line.selectedMarker)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(column.name.multiplayerDisplay), \(column.owner.multiplayerDisplay)\(isWinner ? ", winner" : "")")
    }
}

/// Network, Fan-out: the fan-outs you sent, and the composer. The open fan-out's answers show
/// beside the list or as a full view.
struct NetworkFanoutPage: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages
    var store: NetworkWorkReviewStore = .launch
    var copy: (String) -> Void = NetworkWorkReview.copy

    var body: some View {
        let state = pages.content, actions = pages.actions
        let rows = state.fanoutRows
        // The composer is a form on the page: while it is open the page shows, not a fan-out.
        let composing = state.sharePage.flatMap { $0.page == .fanout ? $0.server : nil }
        NetworkWorkReviewPage(place: NetworkPlace.fanout, pages: pages, store: store, rows: rows,
                              heading: "Sent by you", count: "\(rows.count)", empty: "You have sent no fan-out yet.",
                              isBlocked: composing != nil, copy: copy,
                              open: { row in actions.openFanout(row.request, row.server) }) {
            newFanout
        } page: { selected, returnTo, open, copyLink in
            NetworkPageScaffold(place: NetworkPlace.fanout, pages: pages) {
                newFanout
            } content: {
                CollectionInspector(collectionWidth: NetworkLayout.listWidth, spacing: Space.l) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ShellBandHeading(title: "Sent by you", count: "\(rows.count)")
                        NetworkWorkTable(rows: rows, selected: selected, now: state.now, compact: true,
                                         empty: "You have sent no fan-out yet.", place: NetworkPlace.fanout,
                                         copyLink: copyLink, returnTo: returnTo, open: open)
                    }
                } inspector: {
                    if let composing {
                        composer(on: composing)
                    } else {
                        NetworkInspectorNote(text: "Choose a fan-out to compare its answers, or start a new one.")
                    }
                }
            }
        } detail: { target, chrome in
            if let fanout = state.server(target.server)?.fanouts.first(where: { $0.request == target.id }) {
                compare(fanout, target, chrome)
            } else {
                NetworkWorkDetail(target: target, serverName: state.serverName(target.server), chrome: chrome) {
                    NetworkWorkUnlisted(target: target, phase: .gone)
                }
            }
        }
    }

    /// The page's one way to start something. It stays in reach while a fan-out is open.
    @ViewBuilder private var newFanout: some View {
        let state = pages.content, actions = pages.actions
        let servers = state.online.filter { $0.fanoutTargets.count >= MultiplayerFanoutDraft.targetRange.lowerBound }
        if servers.count == 1, let only = servers.first {
            Button("New fan-out…") { actions.startFanout(only.id) }.buttonStyle(ThemeButtonStyle(prominent: true))
                .disabled(state.isBusy)
        } else {
            Menu("New fan-out…") {
                ForEach(servers) { server in Button("On \(server.name)") { actions.startFanout(server.id) } }
            }
            .menuStyle(.button)
            .buttonStyle(ThemeButtonStyle(prominent: true))
            .fixedSize()
            .disabled(state.isBusy || servers.isEmpty)
            .help(servers.isEmpty ? "A fan-out needs two workers you may consult on one server" : "Choose the server to fan out on")
        }
    }

    private func composer(on server: String) -> some View {
        let state = pages.content, actions = pages.actions
        let count = pages.drafts.fanout.wrappedValue.targets.count
        return NetworkInspector(title: "Fan out", serverID: server, serverName: state.serverName(server),
                                note: count < 2 ? "Choose at least 2 workers." : nil, close: actions.back) {
            MultiplayerFanoutComposer(draft: pages.drafts.fanout, targets: state.server(server)?.fanoutTargets ?? [],
                                      onToggle: actions.toggleFanoutTarget)
        } footer: {
            Button("Cancel", action: actions.back).buttonStyle(MultiplayerTrayButtonStyle())
            Button("Send to \(max(count, 2))", action: actions.sendFanout)
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(!state.canSendFanout)
        }
        .frame(maxWidth: NetworkLayout.inspectorWidth + 60, alignment: .leading)
    }

    /// The open fan-out: what was asked and how far it is, then its answers side by side. The
    /// columns take the detail's whole width, so a full view fits more of them.
    private func compare(_ fanout: MultiplayerFanout, _ target: NetworkWorkTarget, _ chrome: NetworkWorkChrome) -> some View {
        let state = pages.content, actions = pages.actions
        let server = target.server
        let columns = fanout.children.map { child -> MultiplayerComparePage.Column in
            let entry = state.entry(child.resource, on: server)
            return MultiplayerComparePage.Column(child: child, name: entry?.name ?? child.resource, owner: entry?.owner ?? "",
                                                 capabilities: entry?.capabilities)
        }
        return NetworkWorkDetail(target: target, serverName: state.serverName(server), chrome: chrome,
                                 state: (fanout.isSettled ? .on : .waiting, fanout.progress, fanout.isSettled ? .working : .attention),
                                 note: "The winner is a note on this Mac. Nothing is sent.", measure: nil, pages: pages) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(fanout.title.isEmpty ? "Untitled fan-out" : fanout.title.multiplayerDisplay)
                            .themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                            .fixedSize(horizontal: false, vertical: true).accessibilityAddTraits(.isHeader)
                        Text("\(columns.count) workers on \(state.serverName(server)), sent \(MultiplayerActivityRow.time(fanout.at, now: state.now))")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    }
                    Spacer(minLength: Space.s)
                    if fanout.answered > 0 { MultiplayerSignedBadge() }
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.vertical, Space.m)
                ThemeRule()
                if columns.isEmpty {
                    ShellNote(text: "Commander no longer has this fan-out’s targets. Send it again to compare.")
                } else {
                    NetworkCompareColumns(columns: columns, winner: state.winner(of: fanout.request, on: server),
                                          choose: { actions.chooseWinner($0.id, fanout.request, server) },
                                          thread: { child in
                                              let name = state.entry(child.resource, on: server)?.name ?? child.resource
                                              actions.go(NetworkPlace.threads)
                                              actions.openThread(child.id, "\(name.multiplayerDisplay): \(fanout.title)", server)
                                          })
                }
            }
            .accessibilityIdentifier("network-compare")
        }
    }
}
