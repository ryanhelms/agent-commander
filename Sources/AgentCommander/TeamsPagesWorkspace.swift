import SwiftUI

// ATOMIC LEVEL: Organisms and the page (Teams, a workspace).
// One workspace: what it is for, then one of four bands, chosen by the band tabs.
//   Board           open, claimed and done columns, with an exact card review
//   Combined view   each member's workers, what each holds, its branch and its checks
//   Integration     the merge queue with Run merge, or the open pull requests
//   Claims          issue, path and card claims with their holders
// The card page, the claim form, the queue form and the claim, queue and pull request rows are the
// tray's, used as they are.
//
//   TeamsBoardBand, TeamsCombinedBand, TeamsIntegrationBand, TeamsClaimsBand   the bands (organisms)
//   TeamsWorkspacePage                                                         the page

/// A workspace page's values, worked out once for its bands.
struct TeamsWorkspaceContext {
    let key: String
    let server: TeamsPagesContent.Server
    let workspace: MultiplayerWorkspace
    let pages: TeamsPages

    var handle: String { server.handle }
    var name: String { workspace.name.multiplayerDisplay }
    /// The person owns the workspace: they edit it and run its merge queue.
    var isOwner: Bool { workspace.isOwned(by: server.handle) }
    /// The owner as the pages name them: "you", their handle, or "its owner" when the relay names none.
    var ownerName: String { isOwner ? "you" : workspace.ownerHandle.isEmpty ? "its owner" : workspace.ownerHandle.multiplayerDisplay }
}

// MARK: - Board

/// The full Board, with the New card form in its trailing aside.
struct TeamsBoardBand: View {
    let context: TeamsWorkspaceContext
    let review: NetworkApprovalReviewState
    let focus: WindowFocusScope
    let spokenRow: AccessibilityFocusState<String?>.Binding

    static let asideKey = "teams.board.card"

    var body: some View {
        let pages = context.pages, state = pages.content, key = context.key
        let composing = pages.selection.composer == .card(workspace: key)
        let total = state.cards[key]?.count ?? 0
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Board", count: "\(total)", note: "Claim a card to work on it. Complete it with a result.") {
                Button("New card…") { pages.send(.newCard(workspace: key)) }.buttonStyle(ThemeButtonStyle(compact: true))
                    .accessibilityIdentifier("teams-new-card")
            }
            if let problem = state.cardProblems[key] {
                ShellNote(text: problem, lamp: .error).themePanel()
            } else if total == 0, state.readingCards.contains(key) {
                ShellNote(text: "Reading the board…", lamp: .waiting).themePanel()
            } else {
                TeamsBoardColumns(columns: MultiplayerCard.State.allCases.map { ($0, state.boardCards($0, in: key)) },
                                  selected: TeamsBoardReviewTarget.opened(pages.selection, in: key)?.id,
                                  returnTo: review.returnTo, focus: focus, spokenRow: spokenRow,
                                  open: { pages.send(.openCard($0.id, workspace: key)) },
                                  claim: { pages.send(.claimCard($0, workspace: key)) },
                                  link: { TeamsWorkspaceLink(server: context.server.id, workspace: context.workspace.id, band: .board, card: $0.id) })
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .pageAside(widthKey: Self.asideKey, isPresented: composing, label: "New card") {
            cardForm
        }
    }

    private var cardForm: some View {
        let pages = context.pages, key = context.key
        return NetworkInspector(title: "New card", serverID: context.server.id, serverName: context.name,
                                note: "Anyone in the group can claim it.", close: { pages.send(.closeComposer) }) {
            TeamsFormBand(refusal: pages.content.refusal) {
                ThemeBand{
                    VStack(alignment: .leading, spacing: Space.m) {
                        ThemeLabeledField(label: "Title") {
                            ThemeTextField(label: "Title", placeholder: "What needs doing", text: pages.drafts.card.title)
                        }
                        ThemeLabeledField(label: "Details", hint: "Markdown is shown formatted.") {
                            ThemeTextArea(label: "Details", text: pages.drafts.card.body, lines: 6)
                        }
                    }
                }
            }
        } footer: {
            Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
            Button("Add card") { pages.send(.sendCard) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(!pages.drafts.wrappedValue.card.canSend || pages.isRunning("composer", key))
        }
    }

}

// MARK: - Board review

extension WindowFocus {
    var boardCardRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "board-card") }
    var boardCardPicker: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "board-card-picker") }
}

private struct TeamsBoardReview: View {
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenCard: String?
    let context: TeamsWorkspaceContext
    let target: TeamsBoardReviewTarget
    let review: NetworkApprovalReviewState
    let rows: [TeamsBoardCard]
    let shown: NeedsYouReviewMode
    let focus: WindowFocusScope
    let width: CGFloat

    private static let cardColumn = ShellColumn(title: "card")
    private static let stateColumn = ShellColumn(title: "state", width: 86)

    var body: some View {
        let pages = context.pages
        let link = pages.content.card(target.id, in: target.workspace) == nil ? nil
            : TeamsWorkspaceLink(server: context.server.id, workspace: context.workspace.id, band: .board, card: target.id)
        return HStack(spacing: 0) {
            if shown == .aside {
                compactBoard.frame(width: NeedsYouReviewLayout.listWidth)
                ThemeRule(vertical: true)
            }
            VStack(alignment: .leading, spacing: 0) {
                NeedsYouReviewBar(shown: shown, mode: review.mode(for: target.key),
                                 offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: link?.url?.absoluteString,
                                 origin: "Board", identifier: "teams-card-review", subject: "card") { action in
                    switch action {
                    case .close: pages.send(.closeCardReview(target))
                    case .setMode(let mode): pages.send(.showCardReview(mode, target: target))
                    case .copy: link?.copy()
                    case .answer, .choose, .openSource: break
                    }
                }
                .id(pages.selection.confirming == .releaseCard(card: target.id, workspace: target.workspace))
                ThemeRule()
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: Space.s) {
                        if let working = pages.content.working {
                            ShellAlertBand(kind: .progress, text: working)
                        } else if let failure = pages.content.failure {
                            ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) })
                        } else if let notice = pages.content.notice {
                            ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) })
                        }
                        inspector
                    }
                    .frame(maxWidth: shown == .full ? NeedsYouReviewLayout.measure : .infinity, alignment: .topLeading)
                    .padding(theme.space.pageInset)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .scrollBounceBehavior(.basedOnSize)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("teams-card-detail")
            .id(target.key)
        }
        .frame(width: width)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
    }

    private var compactBoard: some View {
        let pages = context.pages
        return VStack(alignment: .leading, spacing: 0) {
            ShellBandHeading(title: "Board", count: "\(rows.count)") {
                Button("New card…") { pages.send(.newCard(workspace: context.key)) }
                    .buttonStyle(ThemeButtonStyle(compact: true))
                    .accessibilityIdentifier("teams-new-card-compact")
            }
            .padding(theme.space.sectionInset)
            ThemeRule()
            ScrollViewReader { scroll in
                ScrollView(.vertical) {
                    ShellTable(columns: [Self.cardColumn, Self.stateColumn], items: rows, empty: "The board has no cards.") { row in
                        let card = row.card
                        ShellTableRow(isSelected: row.key == target.key,
                                      spoken: "\(card.title.multiplayerDisplay), \(card.known.title)",
                                      hint: "Shows this card", select: { pages.send(.openCard(card.id, workspace: context.key)) },
                                      focus: (scope: focus, voiceOver: $spokenCard, key: row.key)) {
                            ShellCellText(title: card.title.multiplayerDisplay).shellCell(Self.cardColumn)
                            MultiplayerStateLabel(lamp: card.known.lamp, text: card.known.title, tone: card.known.tone)
                                .shellCell(Self.stateColumn)
                        }
                        .accessibilityIdentifier("teams-card-row-\(card.id)")
                        .contextMenu {
                            if let link = TeamsWorkspaceLink(server: context.server.id, workspace: context.workspace.id, band: .board, card: card.id) {
                                Button("Copy Link to Card") { link.copy() }
                            }
                        }
                        .id(row.key)
                    }
                    .padding(theme.space.sectionInset)
                }
                .scrollBounceBehavior(.basedOnSize)
                .onChange(of: target.key, initial: true) { _, key in scroll.scrollTo(key) }
            }
        }
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .accessibilityIdentifier("teams-board-compact")
    }

    @ViewBuilder private var inspector: some View {
        let pages = context.pages
        let state = pages.content
        if let card = state.card(target.id, in: target.workspace) {
            if let host = pages.host {
                NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name) {
                    host(.card(target.id, workspace: target.workspace))
                }
            } else {
                previewInspector(card)
            }
        } else {
            NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name) {
                if state.readingCards.contains(target.workspace) {
                    ShellNote(text: "Reading the board…", lamp: .waiting).themePanel()
                } else if let problem = state.cardProblems[target.workspace] {
                    ShellNote(text: problem, lamp: .error).themePanel()
                } else {
                    ShellNote(text: "This card is no longer on the board.", lamp: .off).themePanel()
                }
                if let linked = pages.selection.linkedWorkspace, linked.link.key == target.workspace, linked.link.card == target.id {
                    NeedsYouFactList(facts: [
                        .init(label: "Card ID", value: target.id, isData: true),
                        .init(label: "Workspace ID", value: linked.link.workspace, isData: true),
                        .init(label: "Server ID", value: linked.link.server, isData: true)
                    ])
                }
            }
        }
    }

    private func previewInspector(_ card: MultiplayerCard) -> some View {
        let pages = context.pages, key = context.key
        let state = card.known, mine = card.isAssigned(to: context.handle)
        let busy = pages.isRunning("card", TeamsKey.make(card.id, on: key))
        let releasing = pages.selection.confirming == .releaseCard(card: card.id, workspace: key)
        return NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name,
                                state: (state.lamp, state.title, state.tone),
                                note: state == .claimed && mine ? "Completing it releases your claim." : nil) {
            MultiplayerCardPage(card: card, handle: context.handle, result: pages.drafts.cardResult,
                                confirmingRelease: releasing, isBusy: busy,
                                onCancelRelease: { pages.send(.cancelConfirmation) }, onConfirmRelease: { pages.send(.confirm) })
        } footer: {
            if state == .open {
                Button("Claim") { pages.send(.claimCard(card, workspace: key)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary)).disabled(busy)
            } else if state == .claimed, mine {
                Button("Release…") { pages.send(.askReleaseCard(card, workspace: key)) }
                    .buttonStyle(MultiplayerTrayButtonStyle()).disabled(busy || releasing)
                Button("Complete") { pages.send(.completeCard(card, workspace: key)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary)).disabled(busy)
            }
        }
        .id(card.id)
    }
}

// MARK: - Combined view

/// Each member's workers for the workspace: what each holds, its branch and its checks.
struct TeamsCombinedBand: View {
    @Environment(\.theme) private var theme
    let context: TeamsWorkspaceContext

    private static let member = ShellColumn(title: "member", width: 132)
    private static let worker = ShellColumn(title: "worker")
    private static let claim = ShellColumn(title: "holds")
    private static let branch = ShellColumn(title: "branch")
    private static let checks = ShellColumn(title: "checks", width: 104)
    private static let verbs: CGFloat = 56

    var body: some View {
        let pages = context.pages, key = context.key
        let rows = pages.content.combinedRows(in: key)
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Combined view", count: "\(rows.filter { $0.worker != nil }.count)",
                             note: "Every member’s workers for this workspace, with what each holds.")
            ShellTable(columns: [Self.member, Self.worker, Self.claim, Self.branch, Self.checks], trailing: Self.verbs,
                       items: rows, empty: "Nobody runs a worker for this workspace yet.") { row in
                ShellTableRow(spoken: row.spoken, trailing: Self.verbs) {
                    memberCell(row).shellCell(Self.member)
                    workerCell(row).shellCell(Self.worker)
                    claimCell(row).shellCell(Self.claim)
                    ShellCellText(title: row.worker.map { $0.branch.isEmpty ? "–" : $0.branch.multiplayerDisplay } ?? "–", isData: true)
                        .shellCell(Self.branch)
                    Group {
                        if let checks = row.worker?.checks {
                            MultiplayerStateLabel(lamp: checks.lamp, text: checks.title, tone: checks.tone)
                        } else {
                            ShellCellFigure(text: "–")
                        }
                    }
                    .shellCell(Self.checks)
                } verbs: {
                    if row.worker != nil {
                        MultiplayerVerbStrip(verbs: [
                            MultiplayerRowVerb(id: "open", title: "Open",
                                               hint: row.isMine ? "Opens the worker on the wall" : "Opens the hand-off this worker runs",
                                               action: { pages.send(.openWorker(row, workspace: key)) })
                        ])
                    }
                }
                .padding(.vertical, Space.xs)
            }
        }
    }

    @ViewBuilder private func memberCell(_ row: TeamsCombinedRow) -> some View {
        if row.showsMember {
            HStack(spacing: Space.s) {
                ThemeAvatar(image: nil, name: row.handle.multiplayerDisplay, size: 22)
                VStack(alignment: .leading, spacing: 2) {
                    ShellCellFigure(text: row.isMine ? "\(row.handle.multiplayerDisplay) (you)" : row.handle.multiplayerDisplay)
                    MultiplayerStateLabel(lamp: row.isOnline ? .on : .off, text: row.isOnline ? "Online" : "Offline",
                                          tone: row.isOnline ? .working : .neutral)
                }
            }
        } else {
            Color.clear.frame(height: 1)
        }
    }

    @ViewBuilder private func workerCell(_ row: TeamsCombinedRow) -> some View {
        if let worker = row.worker {
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    Text(worker.name.multiplayerDisplay).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1).layoutPriority(1)
                    Text(worker.state).themeType(theme.type.state).foregroundStyle(.theme(worker.tone.role)).lineLimit(1)
                }
                MultiplayerAgentChip(capabilities: worker.capabilities)
            }
        } else {
            Text("No worker here").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
        }
    }

    @ViewBuilder private func claimCell(_ row: TeamsCombinedRow) -> some View {
        if let claim = row.claim {
            let card = claim.kind == MultiplayerClaim.Kind.card.rawValue
                && context.pages.content.card(claim.key, in: context.key) != nil
            let hint = card ? "Opens this card on the Board" : "Shows this claim in Claims"
            Button { context.pages.send(.openCombinedClaim(claim.id, workspace: context.key)) } label: {
                HStack(spacing: Space.xs + 2) {
                    ThemeBadge(text: claim.kindTitle, symbol: claim.symbol, tone: row.isMine ? .focus : .neutral)
                    Text(title(of: claim)).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1).truncationMode(.middle)
                    if row.moreClaims > 0 {
                        Text("+\(row.moreClaims)").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .help("\(MultiplayerPlural.count(row.moreClaims, "more claim")) held by this worker. See Claims.")
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(hint)
            .accessibilityLabel("\(claim.kindTitle) claim \(title(of: claim))")
            .accessibilityHint(hint)
            .accessibilityIdentifier("teams-combined-claim-\(claim.id)")
        } else {
            ShellCellFigure(text: "–")
        }
    }

    /// A card claim is named by its card.
    private func title(of claim: MultiplayerClaim) -> String {
        let card = claim.kind == MultiplayerClaim.Kind.card.rawValue ? context.pages.content.card(claim.key, in: context.key) : nil
        return (card?.title ?? claim.key).multiplayerDisplay
    }
}

// MARK: - Integration

/// How work lands: the merge queue on the owner's Mac, or the repository's open pull requests.
struct TeamsIntegrationBand: View {
    @Environment(\.theme) private var theme
    let context: TeamsWorkspaceContext

    /// The width key of the Add a branch aside.
    static let asideKey = "teams.integration.branch"

    var body: some View {
        if context.workspace.usesQueue { queue } else { pullRequests }
    }

    // MARK: Merge queue

    /// The heading's figure. It counts the branches still waiting, as the Integration tab and the
    /// "in the queue" readout do. The band also lists the branches that already merged or failed,
    /// so with any of those the heading says both: "2 queued of 4".
    static func queueCount(queued: Int, of listed: Int) -> String {
        queued == listed ? "\(listed)" : "\(queued) queued of \(listed)"
    }

    private var queue: some View {
        let pages = context.pages, state = pages.content, key = context.key
        let entries = state.queue[key] ?? []
        let waiting = entries.filter(\.isQueued)
        let merging = state.merging.contains(key) || pages.isRunning("merge", key)
        let confirming = pages.selection.confirming == .merge(workspace: key)
        // Only the owner's Mac runs the queue, so only the owner adds to it, removes from it and runs it.
        let owner = context.isOwner
        return VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Merge queue", count: Self.queueCount(queued: waiting.count, of: entries.count),
                                 note: owner ? "The queue on this Mac. It tests each branch and merges them in order."
                                             : "The queue on the owner’s Mac. Only \(context.ownerName) adds branches and runs it.") {
                    if owner {
                        Button("Add branch…") { pages.send(.startQueue(workspace: key)) }.buttonStyle(ThemeButtonStyle(compact: true))
                            .disabled(merging)
                    }
                }
                TeamsRowPanel(items: entries.enumerated().map { QueueItem(position: $0.offset + 1, entry: $0.element) },
                              empty: "No branch is queued.") { item in
                    let removing = pages.selection.confirming == .removeQueued(entry: item.entry.id, workspace: key)
                    MultiplayerQueueRow(position: item.position, entry: item.entry, now: state.now,
                                        isBusy: merging || pages.isRunning("queue", TeamsKey.make(item.entry.id, on: key)),
                                        isConfirming: removing,
                                        onRemove: owner ? { pages.send(.askRemoveQueued(item.entry, workspace: key)) } : nil,
                                        onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                }
                do {
                    HStack(spacing: Space.s) {
                        if merging {
                            MultiplayerSpinner()
                            Text("Testing and merging \(MultiplayerPlural.count(waiting.count, "branch", "branches"))…")
                                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        } else {
                            Text(waiting.isEmpty ? "Nothing waits to be merged."
                                                 : "\(MultiplayerPlural.count(waiting.count, "branch", "branches")) wait to be merged into \(context.workspace.base.multiplayerDisplay).")
                                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        }
                        Spacer(minLength: Space.s)
                        if owner {
                            Button("Run merge…") { pages.send(.askMerge(workspace: key)) }
                                .buttonStyle(ThemeButtonStyle(prominent: true, compact: true))
                                .disabled(waiting.isEmpty || merging || confirming)
                                .accessibilityIdentifier("teams-run-merge")
                        }
                    }
                    if confirming, owner {
                        TeamsConfirmWell(question: "Run the merge queue for \(context.name)?",
                                         steps: waiting.map { ($0.branch.multiplayerDisplay, Self.test($0)) },
                                         consequence: "Your Mac runs each branch’s test command in its checkout, then merges it into \(context.workspace.base.multiplayerDisplay), in this order. A branch whose tests fail or that conflicts is not merged; it stays in the queue with its output.",
                                         keepTitle: "Don’t run", confirmTitle: "Run merge",
                                         cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
                    }
                }
            }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .pageAside(widthKey: Self.asideKey, isPresented: pages.selection.composer == .queue(workspace: key),
                   label: "Add a branch") {
            if let host = pages.host {
                NetworkInspector(title: "Add a branch", serverID: context.server.id, serverName: context.name,
                                 close: { pages.send(.closeComposer) }) {
                    host(.queue(workspace: key))
                }
            } else {
                NetworkInspector(title: "Add a branch", serverID: context.server.id, serverName: context.name,
                                 note: "It joins the end of the queue.", close: { pages.send(.closeComposer) }) {
                    TeamsFormBand(refusal: state.refusal) {
                        MultiplayerQueueForm(draft: pages.drafts.queue, workspace: context.workspace,
                                             onChooseCheckout: { pages.send(.chooseCheckout) })
                    }
                } footer: {
                    Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
                    Button("Add to queue") { pages.send(.sendQueue) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(!pages.drafts.wrappedValue.queue.canSend || pages.isRunning("composer", key))
                }
            }
        }
    }

    private struct QueueItem: Identifiable {
        let position: Int
        let entry: MultiplayerQueueEntry
        var id: String { entry.id }
    }

    /// A queued branch's test command, as the confirmation names it.
    static func test(_ entry: MultiplayerQueueEntry) -> String {
        entry.test.isEmpty ? "no test command" : entry.test.joined(separator: " ").multiplayerDisplay
    }

    // MARK: Pull requests

    private var pullRequests: some View {
        let pages = context.pages, key = context.key
        let load = pages.content.pullRequests[key] ?? .loading
        let list = load.value?.pullRequests ?? []
        return VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Pull requests", count: load.value.map { "\($0.pullRequests.count)" },
                             note: "Contributors open pull requests themselves. Read with your own gh.") {
                if let url = context.workspace.pullRequestsURL {
                    Button("Repository") { pages.send(.openLink(url)) }.buttonStyle(ThemeButtonStyle(compact: true))
                        .help(url.absoluteString)
                        .accessibilityHint("Opens the repository’s pull requests in your browser")
                }
            }
            if let failure = load.failure {
                ShellNote(text: failure, lamp: .error).themePanel()
            } else if load.value == nil {
                ShellNote(text: "Reading the open pull requests…", lamp: .waiting).themePanel()
            } else {
                TeamsRowPanel(items: list, empty: "No pull request is open.") { request in
                    MultiplayerPullRequestRow(pullRequest: request, onOpen: { pages.send(.openLink($0)) })
                }
                .frame(maxWidth: TeamsLayout.rowPanel + 200, alignment: .leading)
            }
        }
    }
}

// MARK: - Claims

/// Who holds what: issue, path and card claims. A refused claim names its holder and marks the row.
struct TeamsClaimsBand: View {
    @Environment(\.theme) private var theme
    let context: TeamsWorkspaceContext

    /// The width key of the Claim aside.
    static let asideKey = "teams.claims.claim"

    var body: some View {
        let pages = context.pages, state = pages.content, key = context.key
        let claims = context.workspace.claims
        VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Claims", count: "\(claims.count)",
                                 note: "A claim lapses 10 minutes after its holder’s Mac goes away.") {
                    Button("Claim…") { pages.send(.startClaim(workspace: key)) }.buttonStyle(ThemeButtonStyle(compact: true))
                        .accessibilityIdentifier("teams-claim")
                }
                TeamsRowPanel(items: claims, empty: "Nothing is claimed.") { claim in
                    let mine = claim.isHeld(by: context.handle)
                    let opened = pages.selection.combinedClaim == TeamsKey.make(claim.id, on: key)
                    let marked = opened || pages.selection.conflict == claim.id
                    MultiplayerClaimRow(claim: claim,
                                        title: claim.kind == MultiplayerClaim.Kind.card.rawValue ? state.card(claim.key, in: key)?.title : nil,
                                        isMine: mine, now: state.now,
                                        isBusy: pages.isRunning("claim", TeamsKey.make(claim.id, on: key)),
                                        isConfirming: pages.selection.confirming == .releaseClaim(claim: claim.id, workspace: key),
                                        onRelease: { pages.send(.askRelease(claim, workspace: key)) },
                                        onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                        .overlay(alignment: .leading) {
                            if marked {
                                Rectangle().fill(.theme(\.color.attention)).frame(width: theme.line.selectedMarker)
                                    .padding(.leading, -Space.m)
                            }
                        }
                        .modifier(NeedsYouRowReveal(id: marked ? "teams-claim-marked-\(key)-\(claim.id)" : nil))
                        .accessibilityAddTraits(opened ? .isSelected : [])
                        .accessibilityIdentifier("teams-claim-\(claim.id)")
                }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .pageAside(widthKey: Self.asideKey, isPresented: pages.selection.composer == .claim(workspace: key),
                   label: "Claim") {
            if let host = pages.host {
                NetworkInspector(title: "Claim", serverID: context.server.id, serverName: context.name,
                                 close: { pages.send(.closeComposer) }) {
                    host(.claim(workspace: key))
                }
            } else {
                NetworkInspector(title: "Claim", serverID: context.server.id, serverName: context.name,
                                 note: "Others see it at once.", close: { pages.send(.closeComposer) }) {
                    TeamsFormBand(refusal: state.refusal) {
                        MultiplayerClaimForm(draft: pages.drafts.claim, workspace: context.workspace, handle: context.handle)
                    }
                } footer: {
                    Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
                    Button("Claim") { pages.send(.sendClaim) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(!pages.drafts.wrappedValue.claim.canSend || pages.isRunning("composer", key))
                }
            }
        }
    }
}

// MARK: - Editing

/// The owner's edit of a workspace, on the page above its bands: the fields, then a confirmation
/// that names each change before anything is saved. The group can't change.
struct TeamsWorkspaceEditForm: View {
    let context: TeamsWorkspaceContext

    /// What an edit changes, as "label: old → new" lines.
    static func changes(_ edit: MultiplayerWorkspaceEdit, from saved: MultiplayerWorkspace) -> [(label: String, value: String)] {
        let fields = edit.changes(from: saved)
        func line(_ key: String, _ label: String, _ old: String, _ shown: (String) -> String = { $0.multiplayerDisplay }) -> (String, String)? {
            fields[key].map { (label, "\(shown(old)) → \(shown($0))") }
        }
        return [line("name", "Name", saved.name), line("goal", "Goal", saved.goal),
                line("repository", "Repository", saved.repository), line("base", "Base branch", saved.base),
                line("integration", "Lands by", saved.integration) { MultiplayerIntegration.title(for: $0).lowercased() }]
            .compactMap { $0 }
    }

    var body: some View {
        let pages = context.pages, key = context.key, drafts = pages.drafts
        let edit = drafts.wrappedValue.workspace
        let confirming = pages.selection.confirming == .saveWorkspace(workspace: key)
        let running = pages.isRunning("composer", key)
        NetworkInspector(title: "Edit workspace", serverID: context.server.id, serverName: context.name,
                         note: "Its group can’t change.", close: { pages.send(.closeComposer) }) {
            TeamsFormBand(refusal: pages.content.refusal) {
                ThemeBand{
                    VStack(alignment: .leading, spacing: Space.m) {
                        ThemeLabeledField(label: "Name") {
                            ThemeTextField(label: "Name", placeholder: "Relay launch", text: drafts.workspace.name)
                        }
                        ThemeLabeledField(label: "Goal", hint: "What the workspace is for. Every member sees it.") {
                            ThemeTextArea(label: "Goal", text: drafts.workspace.goal, lines: 3)
                        }
                        ThemeLabeledField(label: "Repository") {
                            ThemeTextField(label: "Repository", placeholder: "owner/name", text: drafts.workspace.repository, monospaced: true)
                        }
                        ThemeLabeledField(label: "Base branch") {
                            ThemeTextField(label: "Base branch", placeholder: "main", text: drafts.workspace.base, monospaced: true)
                        }
                        ThemeLabeledField(label: "Work lands by", hint: edit.integration.explanation) {
                            MultiplayerSegments(label: "Work lands by", options: MultiplayerIntegration.allCases, title: \.title,
                                                selection: drafts.workspace.integration)
                        }
                    }
                }
                if confirming {
                    ThemeBand{
                        TeamsConfirmWell(question: "Save these changes to \(context.name)?",
                                         changes: Self.changes(edit, from: context.workspace),
                                         consequence: "Every member sees the change at once. Cards, claims and the queue stay as they are.",
                                         keepTitle: "Keep editing", confirmTitle: "Save changes", isBusy: running,
                                         cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
                    }
                }
            }
        } footer: {
            Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
            Button("Save changes…") { pages.send(.askSaveWorkspace) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(confirming || running)
                .accessibilityIdentifier("teams-save-workspace")
        }
        .frame(maxWidth: NetworkLayout.inspectorWidth + 120, alignment: .leading)
        .accessibilityIdentifier("teams-edit-workspace-form")
    }
}

// MARK: - Page

/// Teams, one workspace.
struct TeamsWorkspacePage: View {
    @Environment(\.windowFocus) private var windowFocus
    @AccessibilityFocusState private var spokenCard: String?
    let place: String
    let pages: TeamsPages

    var body: some View {
        let state = pages.content
        if let linked = pages.selection.linkedWorkspace,
           place == TeamsPlace.workspaceLink || (place == linked.link.place && !pages.selection.canShowWorkspace(linked.link.key, in: state)) {
            WorkspacePage {
                PageHeader(kicker: "TEAMS / WORKSPACES", title: "Workspace link",
                           subtitle: "Open the workspace named by this link.") { EmptyView() }
            } content: {
                VStack(alignment: .leading, spacing: Space.s) {
                    NetworkInspectorNote(text: linked.isSettled
                        ? "No workspace with this ID is listed for you on the server this link names."
                        : "Looking for this workspace…")
                    NeedsYouFactList(facts: [
                        .init(label: "Workspace ID", value: linked.link.workspace, isData: true),
                        .init(label: "Server ID", value: linked.link.server, isData: true)
                    ])
                }
                .accessibilityIdentifier("teams-workspace-link-unlisted")
            }
        } else if let key = TeamsPlace.workspaceKey(of: place), let found = state.workspace(key) {
            let context = TeamsWorkspaceContext(key: key, server: found.server, workspace: found.workspace, pages: pages)
            if let windowFocus {
                reviewed(context, focus: windowFocus)
            } else {
                WindowFocusHolder { reviewed(context, focus: $0) }
            }
        } else {
            TeamsPageScaffold(place: place, pages: pages) {
                newWorkspace
            } content: {
                ShellLoadNote(text: place == TeamsPlace.workspaces
                              ? "You work in no workspace yet. A workspace is a goal, a repository and a group; its owner adds your group to it."
                              : "This workspace is gone, or you are no longer in its group.")
            }
        }
    }

    private func reviewed(_ context: TeamsWorkspaceContext, focus: WindowFocus) -> some View {
        let target = TeamsBoardReviewTarget.opened(pages.selection, in: context.key)
        let rows = TeamsBoardReviewTarget.rows(pages.content, in: context.key)
        let review = pages.selection.cardReviews[context.key] ?? NetworkApprovalReviewState()
        return GeometryReader { geometry in
            let width = geometry.size.width
            overview(context, review: review, focus: focus.boardCardRows)
                .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo, listed: rows.map(\.key),
                                                   isCovered: target != nil || TeamsBoardReviewTarget.isCovered(pages.selection, in: context.key),
                                                   rows: focus.boardCardRows, voiceOver: $spokenCard))
                .disabled(target != nil)
                .accessibilityHidden(target != nil)
                .overlay(alignment: .topLeading) {
                    if let target {
                        TeamsBoardReview(context: context, target: target, review: review, rows: rows,
                                         shown: NeedsYouReviewLayout.shown(review.mode(for: target.key), width: width),
                                         focus: focus.boardCardPicker, width: width)
                    }
                }
        }
    }

    private func overview(_ context: TeamsWorkspaceContext, review: NetworkApprovalReviewState,
                          focus: WindowFocusScope) -> some View {
        let key = context.key
        let band = pages.selection.band(of: key)
        return TeamsPageScaffold(place: place, pages: pages) {
            HStack(spacing: Space.s) {
                if let link = TeamsWorkspaceLink(server: context.server.id, workspace: context.workspace.id, band: band) {
                    Button("Copy link") { link.copy() }.buttonStyle(ThemeButtonStyle(compact: true))
                        .accessibilityLabel("Copy link to this workspace band")
                }
                // The owner edits; a member leaves. The relay lets the owner do the first only,
                // and refuses an owner who tries to leave.
                if context.isOwner {
                    Button("Edit…") { pages.send(.startEdit(workspace: key)) }.buttonStyle(ThemeButtonStyle())
                        .disabled(pages.selection.composer == .editWorkspace(key))
                        .accessibilityLabel("Edit \(context.name)")
                        .accessibilityIdentifier("teams-edit-workspace")
                } else {
                    Button("Leave…") { pages.send(.askLeave(workspace: key)) }.buttonStyle(ThemeButtonStyle())
                        .disabled(pages.selection.confirming == .leaveWorkspace(workspace: key) || pages.isRunning("workspace", key))
                        .accessibilityLabel("Leave \(context.name)")
                        .accessibilityIdentifier("teams-leave-workspace")
                }
                newWorkspace
            }
        } content: {
            if pages.selection.composer == .editWorkspace(key) { TeamsWorkspaceEditForm(context: context) }
            if pages.selection.confirming == .leaveWorkspace(workspace: key) {
                TeamsConfirmWell(question: "Leave \(context.name)?",
                                 consequence: "Your live claims in it end, and it leaves your Teams list. You stay in its group and keep the group’s other workspaces. To come back, the group’s owner removes you from the group and adds you again.",
                                 keepTitle: "Stay", confirmTitle: "Leave \(context.name)",
                                 cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
                    .frame(maxWidth: TeamsLayout.rowPanel, alignment: .leading)
            }
            // What the workspace's owner recommends leads the page while this Mac lacks one of
            // them, and closes it once it has them all.
            let recommended = pages.recommendations
            let prompts = recommended.map { !$0.missing(key).isEmpty } ?? false
            if let recommended, prompts { PluginRecommendationBand(key: key, context: recommended) }
            VStack(alignment: .leading, spacing: Space.m) {
                TeamsFacts(facts: facts(context))
                TeamsBandTabs(cells: cells(context), selection: band, choose: { pages.send(.showBand($0, workspace: key)) })
            }
            switch band {
            case .board: TeamsBoardBand(context: context, review: review, focus: focus, spokenRow: $spokenCard)
            case .combined: TeamsCombinedBand(context: context)
            case .integration: TeamsIntegrationBand(context: context)
            case .claims: TeamsClaimsBand(context: context)
            }
            if let recommended, !prompts { PluginRecommendationBand(key: key, context: recommended) }
        }
    }

    /// Starts a workspace. Offered where the network model hosts the form.
    @ViewBuilder private var newWorkspace: some View {
        if pages.host != nil, let server = TeamsPlace.workspaceKey(of: place).flatMap(TeamsKey.split)?.server ?? pages.content.servers.first?.id {
            Button("New workspace…") { pages.send(.newWorkspace(server: server)) }.buttonStyle(ThemeButtonStyle())
                .accessibilityIdentifier("teams-new-workspace")
        }
    }

    private func facts(_ context: TeamsWorkspaceContext) -> [(label: String, value: String)] {
        let workspace = context.workspace
        let group = context.pages.content.groupName(workspace.group, on: context.server.id) ?? workspace.group
        return [("repository", workspace.repository.multiplayerDisplay), ("base", workspace.base.multiplayerDisplay),
                ("lands by", MultiplayerIntegration.title(for: workspace.integration).lowercased()),
                ("group", group.multiplayerDisplay), ("owner", context.ownerName)]
    }

    private func cells(_ context: TeamsWorkspaceContext) -> [TeamsBandTabs.Cell] {
        let state = context.pages.content, key = context.key
        let landing = context.workspace.usesQueue ? (state.queue[key] ?? []).filter(\.isQueued).count
                                                  : state.pullRequests[key]?.value?.pullRequests.count ?? 0
        // Each tab's figure is the figure its band's heading shows.
        return [.init(band: .board, count: (state.cards[key] ?? []).count),
                .init(band: .combined, count: state.combinedRows(in: key).filter { $0.worker != nil }.count),
                .init(band: .integration, count: landing, tone: .focus),
                .init(band: .claims, count: context.workspace.claims.count, tone: .attention)]
    }
}
