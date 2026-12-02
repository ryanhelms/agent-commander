import SwiftUI

// ATOMIC LEVEL: Organisms and pages (Network: Directory, Approvals, Shared).
// Three collections at the page's full width. What a row opens lies in the page's trailing aside
// (`pageAside`), over the collection without resizing it, each page with its own remembered width.
// The tables are the main window's; the aside holds the tray's organism for that thing, used as it
// is: the directory card, the request-access form, the approval page and the grant sheet. The
// queues' rows carry Review alone; their answers are in the aside.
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
                ThemeBand{ MultiplayerBanner(kind: .failure, message: refusal) }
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

/// The resource as offered by one relay. A public resource ID alone can occur on another relay.
struct NetworkDirectoryTarget: Equatable, Sendable {
    let server: String
    let resource: String

    var rowID: String { "\(server.utf8.count):\(server)\(resource)" }

    init(server: String, resource: String) {
        self.server = server
        self.resource = resource
    }

    init?(composer: NetworkComposer?) {
        switch composer {
        case .consult(let server, let resource)?, .handoff(let server, let resource)?,
             .reviewRequest(let server, let resource)?, .watch(let server, let resource)?:
            self.init(server: server, resource: resource)
        default:
            return nil
        }
    }

    init?(accessRoute: MultiplayerTrayRoute) {
        guard case .share(let server, .requestAccess(let resource)) = accessRoute else { return nil }
        self.init(server: server, resource: resource)
    }

    func listed(in rows: [NetworkDirectoryRow]) -> NetworkDirectoryRow? {
        rows.first { $0.target == self }
    }
}

extension NetworkDirectoryRow {
    var target: NetworkDirectoryTarget { NetworkDirectoryTarget(server: server, resource: entry.id) }
}

extension WindowFocus {
    var offeredResourceRows: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "offered-resource") }
    var offeredResourcePicker: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "offered-resource-picker") }
}

struct NetworkDirectoryTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkDirectoryRow]
    let selected: NetworkDirectoryTarget?
    var compact = false
    var returnTo: NeedsYouReviewState.Return? = nil
    let focus: WindowFocusScope
    let spokenRow: AccessibilityFocusState<String?>.Binding
    let select: (NetworkDirectoryRow) -> Void

    private static let name = ShellColumn(title: "resource")
    private static let owner = ShellColumn(title: "owner", width: NetworkLayout.personColumn)
    private static let agent = ShellColumn(title: "runs on", width: 190)
    private static let access = ShellColumn(title: "your access", width: 84)

    var body: some View {
        ShellTable(columns: compact ? [Self.name, Self.access] : [Self.name, Self.owner, Self.agent, Self.access], items: rows,
                   empty: "No friend has published a resource yet. When one does, it shows here with what it offers.") { row in
            let entry = row.entry
            ShellTableRow(isSelected: row.target == selected, spoken: spoken(row), hint: "Shows what it offers",
                          select: { select(row) }, focus: (scope: focus, voiceOver: spokenRow, key: row.target.rowID)) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerResourceKind.symbol(for: entry.kind),
                                    tone: entry.granted.isEmpty ? .neutral : .working, size: 20)
                    ShellCellText(title: entry.name.multiplayerDisplay,
                                  detail: compact ? "\(owner(row)), \(row.serverName)" : actions(entry))
                }
                .shellCell(Self.name)
                if !compact {
                    ShellPersonCell(name: owner(row),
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
                }
                MultiplayerStateLabel(lamp: entry.granted.isEmpty ? (row.isWaiting ? .waiting : .off) : .on,
                                      text: row.access.title, tone: row.access.tone)
                    .shellCell(Self.access)
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-directory-\(row.id)")
            .id(row.target.rowID)
            .modifier(NeedsYouRowReveal(id: returnTo.flatMap {
                $0.id == row.target.rowID ? "network-directory-return-\($0.token)" : nil
            }))
        }
    }

    private func owner(_ row: NetworkDirectoryRow) -> String {
        row.entry.owner.isEmpty ? "a friend" : row.entry.owner.multiplayerDisplay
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
        "\(row.entry.name.multiplayerDisplay), \(owner(row)) on \(row.serverName), \(row.access.title)"
    }
}

/// The Directory list and the exact resource opened in review.
struct NetworkDirectoryPage: View {
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenRow: String?
    @AccessibilityFocusState private var spokenPicker: String?
    let pages: NetworkPages

    /// The fallback aside for a hosted form opened before a Directory row was selected.
    static let asideKey = "network.directory.resource"

    private var asking: NetworkDirectoryTarget? { NetworkDirectoryTarget(accessRoute: pages.content.route) }
    private var target: NetworkDirectoryTarget? { asking ?? pages.selection.directory }

    var body: some View {
        Group {
            if let focus = pages.focus {
                page(focus)
            } else {
                WindowFocusHolder { page($0) }
            }
        }
        .onChange(of: asking, initial: true) { _, asking in
            if let asking, asking != pages.selection.directory {
                var selection = pages.selection
                selection.directory = asking
                pages.actions.select(selection)
            }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in
            let width = geometry.size.width
            let rows = pages.content.directoryRows
            let review = pages.selection.directoryReview
            let legacyForm = target == nil && NetworkDirectoryTarget(composer: pages.selection.composer) != nil
                && NetworkComposerPanel.isShown(pages)
            overview(rows, review: review, focus: focus.offeredResourceRows, legacyForm: legacyForm)
                .disabled(target != nil)
                .accessibilityHidden(target != nil)
                .overlay(alignment: .topLeading) {
                    if let target {
                        let shown = NeedsYouReviewLayout.shown(review.mode(for: target.rowID), width: width)
                        detail(target, rows: rows, shown: shown, width: width, focus: focus.offeredResourcePicker)
                    }
                }
        }
    }

    private func overview(_ rows: [NetworkDirectoryRow], review: NetworkApprovalReviewState, focus: WindowFocusScope,
                          legacyForm: Bool) -> some View {
        NetworkPageScaffold(place: NetworkPlace.directory, pages: pages, showsComposerInline: false) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Offered by friends", count: "\(rows.count)")
                NetworkDirectoryTable(rows: rows, selected: target, returnTo: review.returnTo, focus: focus, spokenRow: $spokenRow, select: open)
                    .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo, listed: rows.map(\.target.rowID),
                                                       isCovered: target != nil || legacyForm, rows: focus, voiceOver: $spokenRow))
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: legacyForm, label: pages.selection.composer?.title ?? "Resource") {
                NetworkComposerPanel(pages: pages)
            }
        }
    }

    private func detail(_ target: NetworkDirectoryTarget, rows: [NetworkDirectoryRow], shown: NeedsYouReviewMode,
                        width: CGFloat, focus: WindowFocusScope) -> some View {
        HStack(spacing: 0) {
            if shown == .aside {
                compactList(target, rows: rows, focus: focus).frame(width: NeedsYouReviewLayout.listWidth)
                ThemeRule(vertical: true)
            }
            VStack(alignment: .leading, spacing: 0) {
                NeedsYouReviewBar(shown: shown, mode: pages.selection.directoryReview.mode(for: target.rowID),
                                 offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: nil,
                                 origin: "Directory", identifier: "network-directory-review", subject: "resource") { action in
                    switch action {
                    case .close: close(target, rows: rows)
                    case .setMode(let mode):
                        var selection = pages.selection
                        selection.directoryReview.setMode(mode, for: target.rowID)
                        pages.actions.select(selection)
                    case .copy, .answer, .choose, .openSource: break
                    }
                }
                .id(asking == target || composer(for: target) != nil)
                ThemeRule()
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        alert
                        inspector(target, row: target.listed(in: rows))
                    }
                    .frame(maxWidth: shown == .full ? NeedsYouReviewLayout.measure : .infinity, alignment: .topLeading)
                    .padding(theme.space.pageInset)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .scrollBounceBehavior(.basedOnSize)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("network-directory-detail")
            .id(target.rowID)
        }
        .frame(width: width)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
    }

    private func compactList(_ target: NetworkDirectoryTarget, rows: [NetworkDirectoryRow], focus: WindowFocusScope) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ShellBandHeading(title: "Offered by friends", count: "\(rows.count)")
                .padding(theme.space.sectionInset)
            ThemeRule()
            ScrollViewReader { scroll in
                ScrollView(.vertical) {
                    NetworkDirectoryTable(rows: rows, selected: target, compact: true, focus: focus, spokenRow: $spokenPicker, select: open)
                        .padding(theme.space.sectionInset)
                }
                .scrollBounceBehavior(.basedOnSize)
                .onChange(of: target.rowID, initial: true) { _, id in scroll.scrollTo(id) }
            }
        }
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .accessibilityIdentifier("network-directory-compact")
    }

    @ViewBuilder private var alert: some View {
        let state = pages.content
        if let working = state.working {
            ShellAlertBand(kind: .progress, text: working)
        } else if let failure = state.failure {
            ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure)
        } else if let notice = state.notice {
            ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice)
        }
    }

    private func composer(for target: NetworkDirectoryTarget) -> NetworkComposer? {
        let composer = pages.selection.composer
        return NetworkDirectoryTarget(composer: composer) == target ? composer : nil
    }

    private func open(_ row: NetworkDirectoryRow) {
        let target = row.target
        if let asking, asking != target { pages.actions.back() }
        var selection = pages.selection
        if let composing = NetworkDirectoryTarget(composer: selection.composer), composing != target {
            selection.composer = nil
        }
        selection.directory = target
        if selection != pages.selection { pages.actions.select(selection) }
    }

    private func close(_ target: NetworkDirectoryTarget, rows: [NetworkDirectoryRow]) {
        if asking == target {
            pages.actions.back()
        } else if composer(for: target) != nil {
            pages.actions.closeComposer()
        } else {
            var selection = pages.selection
            selection.directory = nil
            if let returning = target.listed(in: rows) ?? rows.first {
                selection.directoryReview.close(returning.target.rowID)
            }
            pages.actions.select(selection)
        }
    }

    @ViewBuilder private func inspector(_ target: NetworkDirectoryTarget, row: NetworkDirectoryRow?) -> some View {
        let state = pages.content, actions = pages.actions
        if let row {
            if asking == target {
                NetworkInspector(title: "Request access", serverID: row.server, serverName: row.serverName,
                                 note: pages.drafts.access.wrappedValue.actions.isEmpty ? "Choose at least one action." : nil) {
                    MultiplayerRequestAccessPage(entry: row.entry, draft: pages.drafts.access)
                } footer: {
                    Button("Cancel", action: actions.back).buttonStyle(MultiplayerTrayButtonStyle())
                    Button("Send request", action: actions.sendAccessRequest)
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(state.isBusy || !pages.drafts.access.wrappedValue.canSend)
                }
            } else if let composer = composer(for: target), let host = pages.composerHost {
                NetworkInspector(title: row.entry.name.multiplayerDisplay, serverID: row.server, serverName: row.serverName) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ShellBandHeading(title: composer.title)
                        host(composer)
                    }
                    .padding(theme.space.sectionInset)
                    .id(composer)
                    .accessibilityIdentifier("network-composer")
                }
            } else {
                NetworkInspector(title: row.entry.name.multiplayerDisplay, serverID: row.server, serverName: row.serverName) {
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
                    if row.entry.canWatch, let open = actions.pluginPages {
                        Button("Plugin pages") { open(row.entry, row.server) }.buttonStyle(MultiplayerTrayButtonStyle())
                            .help("See the plugin pages \(row.entry.owner.isEmpty ? "the owner" : row.entry.owner.multiplayerDisplay) shares. Listing them uses your Watch grant once.")
                            .accessibilityIdentifier("network-directory-plugin-pages")
                    }
                }
            }
        } else {
            let loading = !state.hasLoaded
            NetworkInspector(title: "Resource", serverID: target.server, serverName: state.serverName(target.server),
                             state: loading ? (.waiting, "Looking", .neutral) : (.off, "No longer offered", .neutral)) {
                ThemeBand {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ThemeSummaryLine(label: "Resource", value: target.resource.multiplayerDisplay)
                        ThemeSummaryLine(label: "Server", value: target.server.multiplayerDisplay)
                        NetworkInspectorNote(text: loading ? "Looking for this resource in the Directory…"
                                             : "This resource is no longer offered on this server.", lamp: loading ? .waiting : .off)
                    }
                }
            }
            .accessibilityIdentifier("network-directory-unlisted")
        }
    }
}

// MARK: - Approvals

struct NetworkApprovalTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkApprovalRow]
    let selected: String?
    /// The rows' leaves in the window's keyboard focus, and where VoiceOver's focus on a row is
    /// kept, so a closed review can hand both back to its row. Nil draws rows that take neither.
    var focus: (rows: WindowFocusScope, voiceOver: AccessibilityFocusState<String?>.Binding)? = nil
    /// Opens the request in its review, where it is answered.
    let open: (NetworkApprovalRow) -> Void

    private static let who = ShellColumn(title: "from", width: NetworkLayout.personColumn)
    private static let wants = ShellColumn(title: "wants to")
    private static let clock = ShellColumn(title: "time", width: NeedsYouLayout.clockWidth, alignment: .trailing)
    private static let verbs: CGFloat = 96

    var body: some View {
        ShellTable(columns: [Self.who, Self.wants, Self.clock], trailing: Self.verbs, items: rows,
                   empty: "Nothing is waiting for you", emptyLamp: .on) { row in
            ShellTableRow(isSelected: row.id == selected,
                          spoken: "\(row.approval.headline), \(row.resourceName) on \(row.serverName)"
                            + NetworkSpoken.suffix(row.answer.map(row.approval.outcomeTitle)
                                                   ?? NetworkSpoken.clock(waiting: row.waiting, expiresIn: row.expiresIn)),
                          hint: "Shows the request and the grant it runs under", select: { open(row) }, trailing: Self.verbs,
                          focus: focus.map { (scope: $0.rows, voiceOver: $0.voiceOver, key: row.id) }) {
                ShellPersonCell(name: row.who, serverID: row.server, serverName: row.serverName).shellCell(Self.who)
                ShellCellText(title: row.approval.headline,
                              detail: row.result?.rowText
                                ?? (row.approval.request.isEmpty ? row.resourceName : "\(row.resourceName): \(row.approval.request)"),
                              detailTone: row.result?.rowTone ?? .neutral)
                    .shellCell(Self.wants)
                NeedsYouClockLabel(waiting: row.waiting, expiresIn: row.expiresIn).shellCell(Self.clock)
            } verbs: {
                // Review is the queue's one verb: the answers are in the aside, beside the full request.
                // A hand-off's hint names its own summary, so same-headline rows stay distinct.
                let approval = row.approval
                let subject = approval.workspaceHandoff ? approval.spokenSubject : "\(row.who)’s request"
                NetworkRowVerbs(isRunning: row.isRunning, result: row.result, answer: row.answer,
                                answerTitle: row.answer.map(approval.outcomeTitle), verbs: [
                    MultiplayerRowVerb(id: "review", title: "Review", isPrimary: true,
                                       hint: "Review \(subject)", action: { open(row) })
                ])
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-approval-\(row.id)")
            // The link opens this approval here and nothing more: no answer travels with it.
            .contextMenu {
                Button("Copy Link to Approval") { NetworkApprovalLink.copy(approval: row.approval.id, on: row.server) }
            }
        }
    }
}

struct NetworkAccessTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkAccessRow]
    /// The row in the inspector.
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
                ThemeBadge(text: row.isIncoming ? "to you" : "by you", tone: row.isIncoming ? .attention : .neutral)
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

/// Network, Approvals. An approval opens in its review: beside the tables in the page's aside, or
/// as a full view over the page, chosen per approval (NetworkApprovalReview.swift). In a window
/// too narrow for both, it is the full view. An access request and the grant sheet stay in the aside.
struct NetworkApprovalsPage: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages
    /// The approval row VoiceOver is on. The keyboard's row is the window's (`approvalRows`).
    @AccessibilityFocusState private var spokenRow: String?

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus) }
    }

    /// The page with the open approval beside it, or under its full view. The page stays in place
    /// under a full view, so closing it returns to the same row at the same scroll position.
    private func reviewed(width: CGFloat, _ focus: WindowFocus) -> some View {
        let state = pages.content, actions = pages.actions
        let approvals = state.approvalRows, access = state.accessRows
        let opened = openApproval(in: approvals)
        let request = opened == nil ? access.first(where: { $0.id == pages.selection.access }) : nil
        // The approval the route names is the review, unless the grant sheet or an access request has the aside.
        let key = pages.selection.grant == nil && request == nil ? openKey : nil
        let review = pages.selection.approvalReview
        let shown = key.map { NeedsYouReviewLayout.shown(review.mode(for: $0), width: width) }
        let covered = isAsidePresented(opened: opened, request: request)
        return NetworkPageScaffold(place: NetworkPlace.approvals, pages: pages) {
            VStack(alignment: .leading, spacing: Space.l) {
                VStack(alignment: .leading, spacing: Space.s) {
                    // An answered row still shows its outcome, but it no longer waits and isn't counted.
                    ShellBandHeading(title: "Waiting on you", count: "\(approvals.filter { $0.answer == nil }.count)",
                                     note: approvals.isEmpty ? nil : "A grant set to Ask each time stops here until you answer.")
                    NetworkApprovalTable(rows: approvals, selected: opened?.id,
                                         focus: (rows: focus.approvalRows, voiceOver: $spokenRow),
                                         open: {
                                             // One thing in the aside: an open grant sheet or access request gives way.
                                             select(access: nil)
                                             actions.openApproval($0.approval.id, $0.server)
                                         })
                        .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo, listed: approvals.map(\.id),
                                                           isCovered: covered, rows: focus.approvalRows, voiceOver: $spokenRow))
                }
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Access requests", count: "\(access.filter { $0.answer == nil }.count)",
                                     note: "Review shows the request. Sharing it answers the request.")
                    NetworkAccessTable(rows: access, selected: request?.id, now: state.now,
                                       review: { row in
                                           // One thing in the aside: the open approval and grant sheet give way.
                                           actions.close()
                                           select(access: row.id)
                                       })
                }
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: covered && shown != .full,
                       label: pages.selection.grant != nil ? "Share" : request != nil ? "Access request" : "Approval") {
                aside(opened: opened, request: request, width: width)
            }
        }
        .disabled(shown == .full)
        .accessibilityHidden(shown == .full)
        .overlay {
            if shown == .full, let key {
                fullReview(opened, key: key, width: width).id(key).transition(.opacity)
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }

    /// The route's approval as its row's ID, `server/approval`, whether or not a list holds it.
    private var openKey: String? {
        guard let page = pages.content.sharePage, case .approval(let id) = page.page else { return nil }
        return "\(page.server)/\(id)"
    }

    // MARK: The review

    /// The review's first row, the Needs you review's own: the named way back or the title, the
    /// mode, the link and close. It decides nothing.
    private func bar(_ row: NetworkApprovalRow?, key: String, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        NeedsYouReviewBar(shown: shown, mode: pages.selection.approvalReview.mode(for: key),
                          offersAside: NeedsYouReviewLayout.fitsAside(width: width),
                          // A link is offered only for an approval the lists hold.
                          link: row.flatMap { NetworkApprovalLink(server: $0.server, approval: $0.approval.id)?.url?.absoluteString },
                          origin: NetworkPlace.title(NetworkPlace.approvals), identifier: "network-approval-review") { action in
            switch action {
            case .close: close(key)
            case .setMode(let mode):
                var next = pages.selection
                next.approvalReview.setMode(mode, for: key)
                pages.actions.select(next)
            case .copy:
                if let row { NetworkApprovalLink.copy(approval: row.approval.id, on: row.server) }
            case .answer, .choose, .openSource:
                // The bar sends none of these: the answers are the inspector's own buttons.
                break
            }
        }
    }

    /// Close, the named Back and Escape: the review closes and the keyboard goes back to the
    /// approval's own row when the table still lists it.
    private func close(_ key: String) {
        var next = pages.selection
        next.approvalReview.close(key)
        pages.actions.select(next)
        pages.actions.close()
    }

    /// The approval as a full view: the bar, then the same inspector at a reading measure.
    private func fullReview(_ row: NetworkApprovalRow?, key: String, width: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            bar(row, key: key, shown: .full, width: width)
            ThemeRule()
            ScrollView(.vertical) {
                inspector(row)
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                    .padding(theme.space.pageInset)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            .scrollBounceBehavior(.basedOnSize)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Review of \(row?.approval.question ?? "a linked approval")")
        .accessibilityIdentifier("network-approval-review")
    }

    /// The width key of the Approvals aside: the approval, the access request and the grant sheet
    /// it opens share it.
    static let asideKey = "network.approvals.request"

    /// Open while the grant sheet, an approval or an access request is chosen. An approval that was
    /// answered or expired while open stays, to say so.
    private func isAsidePresented(opened: NetworkApprovalRow?, request: NetworkAccessRow?) -> Bool {
        if pages.selection.grant != nil || opened != nil || request != nil { return true }
        if let page = pages.content.sharePage, case .approval = page.page { return true }
        return false
    }

    /// The grant sheet wins: Share on an access request turns the aside into it, and Cancel returns
    /// to the same request because its selection is kept. An approval is its review: the bar, then
    /// its inspector.
    @ViewBuilder private func aside(opened: NetworkApprovalRow?, request: NetworkAccessRow?, width: CGFloat) -> some View {
        if let server = pages.selection.grant {
            NetworkGrantInspector(server: server, pages: pages)
        } else if let request {
            accessInspector(request)
        } else if let key = openKey {
            VStack(alignment: .leading, spacing: Space.s) {
                bar(opened, key: key, shown: .aside, width: width).themePanel()
                inspector(opened)
            }
            .id(key)
        }
    }

    /// Chooses an access request, or none, and closes the grant sheet in one selection: `select`
    /// replaces the whole selection, so two writes would undo each other.
    private func select(access id: String?) {
        var next = pages.selection
        next.access = id
        next.grant = nil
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
            ThemeBand{
                VStack(alignment: .leading, spacing: Space.s) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                        ThemeSummaryLine(label: line.label, value: line.value)
                    }
                    if !note.isEmpty {
                        Text("“\(note)”").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                            .accessibilityLabel("Note: \(note)")
                            .accessibilityIdentifier("network-access-note")
                    }
                    Text(explanation).font(ThemeRole.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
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

    private func openApproval(in rows: [NetworkApprovalRow]) -> NetworkApprovalRow? {
        guard let page = pages.content.sharePage, case .approval(let id) = page.page else { return nil }
        return rows.first { $0.server == page.server && $0.approval.id == id }
    }

    @ViewBuilder private func inspector(_ row: NetworkApprovalRow?) -> some View {
        let state = pages.content, actions = pages.actions
        if let row {
            let approval = row.approval
            let server = state.server(row.server)
            // Its time is up while it is still listed: it reads Expired and takes no answer.
            let expired = row.answer == nil && !row.isRunning && row.expiresIn.map { $0 <= 0 } == true
            // An answer is never refused for being second: it waits its turn (NetworkAnswerQueue).
            let settled = row.isRunning || row.answer != nil || row.result?.isDone == true || expired
            let standing: (lamp: ThemeLamp.Kind, text: String, tone: Tone)? =
                row.isRunning ? (lamp: .waiting, text: "Answering", tone: .neutral)
                : expired ? (lamp: .off, text: "Expired", tone: .attention) : nil
            // The review's bar closes it, so the inspector has no close of its own.
            NetworkInspector(title: approval.question, serverID: row.server, serverName: row.serverName,
                             state: standing,
                             note: row.result?.rowText ?? row.answer.map(approval.outcomeTitle)
                                ?? (expired ? "This request expired. It can’t be answered." : nil)) {
                MultiplayerApprovalPage(approval: approval, serverName: row.serverName,
                                        color: ThemeRole.swatch(for: row.server), resourceName: row.resourceName,
                                        kind: server?.resources.first { $0.id == approval.resource }?.kind ?? "",
                                        grant: server?.grants.first {
                                            $0.resource == approval.resource && $0.capability == approval.action
                                                && (approval.peer.isEmpty || $0.handle == approval.peer)
                                        },
                                        now: state.now)
            } footer: {
                Button("Audit") {
                    actions.go(NetworkPlace.audit)
                    actions.openAudit(approval.resource, row.server)
                }
                .buttonStyle(MultiplayerTrayButtonStyle())
                .help("See earlier uses of this resource")
                // As the row's verbs were: an answer while another runs waits its turn, so only this
                // request's own state disables them.
                Button(approval.denyTitle) { actions.decide(approval, row.server, false) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(settled)
                    .accessibilityIdentifier("network-approval-deny")
                Button(approval.approveTitle) { actions.decide(approval, row.server, true) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(settled)
                    .accessibilityIdentifier("network-approval-approve")
            }
            .id(row.id)
        } else if let page = state.sharePage, case .approval(let id) = page.page {
            // Nothing lists the open approval. One a link named is looked for, then said to be not
            // found, with the link's own IDs and no action. One opened from a list was answered
            // elsewhere or expired while open: that is said until the person closes it.
            let saved = state.server(page.server)
            let unlisted = NetworkUnlistedApproval.make(approval: id, server: page.server, linked: state.linkedApproval,
                                                        serverName: saved?.name, hasRead: state.hasLoaded || state.isUnavailable)
            let lamp: ThemeLamp.Kind = unlisted.phase == .looking ? .waiting : .off
            let label: (lamp: ThemeLamp.Kind, text: String, tone: Tone)? = unlisted.stateText.map { (lamp: lamp, text: $0, tone: Tone.neutral) }
            NetworkInspector(title: unlisted.title, serverID: unlisted.facts.isEmpty ? nil : saved?.id,
                             serverName: unlisted.facts.isEmpty ? nil : saved?.name,
                             state: label) {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellNote(text: unlisted.text, lamp: lamp)
                    if !unlisted.facts.isEmpty {
                        ThemeBand {
                            VStack(alignment: .leading, spacing: Space.s) {
                                ForEach(Array(unlisted.facts.enumerated()), id: \.offset) { _, fact in
                                    ThemeSummaryLine(label: fact.label, value: fact.value, monospaced: true)
                                }
                            }
                        }
                    }
                }
            }
            .accessibilityIdentifier(unlisted.phase == .gone ? "network-approval-gone" : "network-approval-unlisted")
            .id("\(page.server)/\(id)#\(unlisted.phase)")
        }
    }
}

// MARK: - Shared

extension WindowFocus {
    var sharedRows: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "shared-resource-row") }
}

struct NetworkSharedTable: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkSharedRow]
    let selected: String?
    let now: Date
    let focus: WindowFocusScope
    let spokenRow: AccessibilityFocusState<String?>.Binding
    var returnTo: NeedsYouReviewState.Return? = nil
    /// Opens the resource's review, where it is shared and its grants revoked.
    let select: (NetworkSharedRow) -> Void

    private static let name = ShellColumn(title: "resource")
    private static let people = ShellColumn(title: "shared with", width: 176)
    private static let grants = ShellColumn(title: "grants", width: 48, alignment: .trailing)
    private static let lapses = ShellColumn(title: "first lapses", width: 132, alignment: .trailing)

    var body: some View {
        ShellTable(columns: [Self.name, Self.people, Self.grants, Self.lapses], items: rows,
                   empty: "You share nothing yet. Share a worker or a repository from its menu on the wall.") { row in
            ShellTableRow(isSelected: row.id == selected, spoken: spoken(row), hint: "Shows its grants and Share",
                          select: { select(row) }, focus: (scope: focus, voiceOver: spokenRow, key: row.id)) {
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
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("network-shared-\(row.id)")
            .modifier(NeedsYouRowReveal(id: returnTo.flatMap { $0.id == row.id ? "network-shared-return-\(row.id)-\($0.token)" : nil }))
        }
    }

    /// The first three people as avatars, then how many more.
    @ViewBuilder private func people(_ row: NetworkSharedRow) -> some View {
        let people = row.people
        if people.isEmpty {
            Text("no one yet").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
        } else {
            HStack(spacing: Space.xs) {
                ForEach(people.prefix(3), id: \.self) { ThemeAvatar(image: nil, name: $0, size: 18) }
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
    var linkedGrant: MultiplayerGrant? = nil

    var body: some View {
        let state = pages.content, actions = pages.actions
        let grants = linkedGrant.map { [$0] } ?? row.grants
        NetworkInspector(title: row.resource.name.multiplayerDisplay, serverID: row.server, serverName: row.serverName,
                         note: actions.revoke == nil ? "Revoke a grant from the server’s page in the network panel." : nil) {
            if linkedGrant == nil, !row.holders.isEmpty {
                ThemeBand{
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
            ThemeBand{
                VStack(alignment: .leading, spacing: 2) {
                    MultiplayerBandHeading(title: "Grants", count: grants.isEmpty ? nil : "\(grants.count)")
                    if grants.isEmpty {
                        Text("No one can use this yet.").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
                    }
                    ForEach(grants) { grant in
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
                        .contextMenu {
                            if let link = NetworkGrantLink(server: row.server, grant: grant.id) {
                                Button("Copy Link to Grant") { link.copy() }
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
                            .accessibilityIdentifier("network-shared-revoke-confirmation")
                        }
                    }
                }
            }
        } footer: {
            if linkedGrant == nil {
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
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenRow: String?
    let pages: NetworkPages

    /// The width key of the Shared aside: a resource and the grant sheet it opens share it.
    static let asideKey = "network.shared.resource"

    var body: some View {
        if let focus = pages.focus {
            page(focus.sharedRows)
        } else {
            WindowFocusHolder { page($0.sharedRows) }
        }
    }

    private func page(_ focus: WindowFocusScope) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus: focus) }
    }

    static func listed(_ selection: NetworkPagesSelection, in content: NetworkPagesContent) -> NetworkSharedRow? {
        guard !content.isUnavailable, let row = content.sharedRows.first(where: { $0.id == selection.shared }) else { return nil }
        if let viewer = selection.sharedViewer, content.server(row.server)?.sharedViewer != viewer { return nil }
        if let linked = selection.linkedGrant {
            guard selection.sharedViewer != nil, linked.link.server == row.server,
                  row.grants.contains(where: { $0.id == linked.link.grant }) else { return nil }
        }
        return row
    }

    private func reviewed(width: CGFloat, focus: WindowFocusScope) -> some View {
        let selection = pages.selection
        let rows = pages.content.sharedRows
        let row = Self.listed(selection, in: pages.content)
        let grantServer = selection.grant
        let key = selection.linkedGrant?.link.reviewID ?? row?.id
        let shown = grantServer == nil ? key.map { NeedsYouReviewLayout.shown(selection.sharedReview.mode(for: $0), width: width) } : nil
        let returnTo = selection.sharedReview.returnTo
        return NetworkPageScaffold(place: NetworkPlace.shared, pages: pages) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "You share", count: "\(rows.count)")
                NetworkSharedTable(rows: rows, selected: row?.id, now: pages.content.now,
                                   focus: focus, spokenRow: $spokenRow, returnTo: returnTo, select: open)
                    .modifier(NetworkApprovalRowReturn(returnTo: returnTo, listed: rows.map(\.id),
                                                       isCovered: grantServer != nil || shown != nil, rows: focus,
                                                       voiceOver: $spokenRow))
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: grantServer != nil || shown == .aside,
                       label: grantServer != nil ? "Share" : row?.resource.name.multiplayerDisplay ?? "Resource") {
                // Share… turns the same aside into the grant sheet. Closing it resumes the review's mode.
                if let grantServer {
                    NetworkGrantInspector(server: grantServer, pages: pages)
                } else if let key, shown == .aside {
                    VStack(alignment: .leading, spacing: Space.s) {
                        bar(row, key: key, shown: .aside, width: width).themePanel()
                        detail(row)
                    }
                    .id(key)
                }
            }
        }
        .disabled(shown == .full)
        .accessibilityHidden(shown == .full)
        .overlay {
            if let key, shown == .full {
                fullReview(row, key: key, width: width).id(key).transition(.opacity)
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }

    private func bar(_ row: NetworkSharedRow?, key: String, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let link = row == nil ? nil : pages.selection.linkedGrant?.link
        return NeedsYouReviewBar(shown: shown, mode: pages.selection.sharedReview.mode(for: key),
                          offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: link?.url?.absoluteString,
                          origin: NetworkPlace.title(NetworkPlace.shared), identifier: "network-shared-review",
                          subject: pages.selection.linkedGrant == nil ? "resource" : "grant") { action in
            var next = pages.selection
            switch action {
            case .close:
                next.sharedReview.close(row?.id ?? next.shared ?? key)
                next.shared = nil
                next.sharedViewer = nil
                next.linkedGrant = nil
                next.revoking = nil
            case .setMode(let mode):
                next.sharedReview.setMode(mode, for: key)
            case .copy:
                link?.copy()
                return
            case .answer, .choose, .openSource:
                return
            }
            pages.actions.select(next)
        }
    }

    @ViewBuilder private func detail(_ row: NetworkSharedRow?) -> some View {
        let linked = pages.selection.linkedGrant
        if let row {
            let grant = linked.flatMap { exact in row.grants.first { $0.id == exact.link.grant } }
            NetworkSharedInspector(row: row, pages: pages, linkedGrant: grant)
        } else if let linked {
            VStack(alignment: .leading, spacing: Space.s) {
                NetworkInspectorNote(text: linked.isSettled
                    ? "No grant with this ID is listed for you on the server this link names."
                    : "Looking for this grant…")
                NeedsYouFactList(facts: [
                    NeedsYouFact(label: "Grant", value: linked.link.grant, isData: true),
                    NeedsYouFact(label: "Server", value: linked.link.server, isData: true)
                ])
            }
        }
    }

    private func fullReview(_ row: NetworkSharedRow?, key: String, width: CGFloat) -> some View {
        let state = pages.content
        return VStack(alignment: .leading, spacing: 0) {
            bar(row, key: key, shown: .full, width: width)
            ThemeRule()
            if let working = state.working {
                ShellAlertBand(kind: .progress, text: working)
            } else if let failure = state.failure {
                ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure)
            } else if let notice = state.notice {
                ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice)
            }
            WorkspacePage {
                EmptyView()
            } content: {
                detail(row)
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(row.map { "Details of \($0.resource.name.multiplayerDisplay)" } ?? "Linked grant")
        .accessibilityIdentifier("network-shared-review")
    }

    private func open(_ row: NetworkSharedRow) {
        var next = pages.selection
        let viewer = pages.content.server(row.server)?.sharedViewer
        guard next.shared != row.id || next.sharedViewer != viewer || next.grant != nil || next.linkedGrant != nil else { return }
        next.shared = row.id
        next.sharedViewer = viewer
        next.grant = nil
        next.linkedGrant = nil
        next.revoking = nil
        pages.actions.select(next)
    }
}
