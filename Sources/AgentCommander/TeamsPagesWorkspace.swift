import SwiftUI

// ATOMIC LEVEL: Organisms and the page (Teams, a workspace).
// One workspace: what it is for, then one of four bands, chosen by the band tabs.
//   Board           open, claimed and done columns, with the open card beside them
//   Combined view   each member's workers, what each holds, its branch and its checks
//   Integration     the merge queue with Run merge, or the open pull requests
//   Claims          issue, path and card claims with their holders
// The card page, the claim form, the queue form and the claim, queue and pull request rows are the
// tray's, used as they are.
//
// The open card is read in place with the bar Groups and Knowledge use (`ObjectDetailBar`), chosen
// per card: Beside, in the page's trailing aside over the board at its full width (`pageAside`,
// resizable, narrower in a narrow window); or Full, over the page (`ReviewDetailLayout`). Which
// card is open stays the window's selection (`selection.card`); what is kept here is only how
// each card is shown and the row the keyboard returns to. `TeamsBoardCompactTable` is the
// compact list the earlier side-by-side layout drew; the page no longer draws it.
//
//   TeamsCardTarget             one card on one workspace's board, by its IDs, with its link (values)
//   TeamsWorkspaceReviewState   each card's mode and each board's return row (values)
//   TeamsWorkspaceReviewStore   that state for this launch
//   TeamsWorkspaceReview        the card a workspace page shows open (values)
//   TeamsBoardCompactTable      the board's cards in the column beside the open card (organism)
//   TeamsCardDetail             the open card: bar, the card's inspector, its actions (organism)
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

// MARK: - One card read in place

/// One card on one workspace's board. `workspace` is the workspace's key (`TeamsKey`, server and
/// ID); the card's key is the selection's (`selection.card`).
struct TeamsCardTarget: Hashable, Sendable {
    let workspace: String
    let id: String

    /// The card's key, as `selection.card` holds it and its mode is kept under.
    var key: String { TeamsKey.make(id, on: workspace) }

    /// The card a selection names on this workspace's board. Nil for another workspace's card.
    init?(selection card: String?, in workspace: String) {
        guard let card, card.hasPrefix(workspace + "/") else { return nil }
        let id = String(card.dropFirst(workspace.count + 1))
        guard !id.isEmpty else { return nil }
        self.init(workspace: workspace, id: id)
    }

    init(workspace: String, id: String) {
        self.workspace = workspace
        self.id = id
    }

    /// The request that opens it through the window's own router: the workspace by its server and
    /// its own ID, on the Board, with this card open.
    var request: CommanderOpenRequest? {
        guard let parts = TeamsKey.split(workspace) else { return nil }
        return CommanderOpenRequest(place: TeamsPlace.workspaces, server: parts.server,
                                    item: .workspace(parts.id, band: .board, card: id))
    }

    /// Its link, exactly as the codec writes it. Nil when an ID can't be linked.
    func link() -> String? { request.flatMap { CommanderLinkCodec.url(for: $0)?.absoluteString } }

    /// What the detail says it was asked for while the board doesn't list it: the IDs alone.
    var facts: [NeedsYouFact] {
        [NeedsYouFact(label: "Card", value: id, isData: true),
         NeedsYouFact(label: "Workspace", value: TeamsKey.split(workspace)?.id ?? workspace, isData: true),
         NeedsYouFact(label: "Server", value: TeamsKey.split(workspace)?.server ?? "", isData: true)]
    }
}

/// How each board shows its open card. It says nothing about which card is open: that is the
/// window's selection (`TeamsPagesSelection.card`).
struct TeamsWorkspaceReviewState: Equatable, Sendable {
    /// The mode each card was last shown in, by card key.
    private(set) var modes: [String: NeedsYouReviewMode] = [:]
    /// The row the keyboard goes back to, by workspace key: Groups' and Knowledge's own record.
    private(set) var returns = TeamsDetailReviewState()

    /// A card never opened is shown beside the list, as on Needs you.
    func mode(for card: TeamsCardTarget) -> NeedsYouReviewMode { modes[card.key] ?? .aside }

    /// Sets the mode of one card only.
    mutating func setMode(_ mode: NeedsYouReviewMode, for card: TeamsCardTarget) { modes[card.key] = mode }

    func returnTo(on workspace: String) -> NeedsYouReviewState.Return? { returns.returnTo(on: workspace) }

    /// Closes a board's open card and names the row focus returns to: its own card while the
    /// board lists it, otherwise the first card, otherwise none.
    mutating func close(_ card: TeamsCardTarget, rows: [String]) {
        returns.close(row: card.key, on: card.workspace, rows: rows)
    }
}

/// That state for this launch, as `TeamsDetailReviewStore` keeps Groups' and Knowledge's: never
/// written to disk and never sent.
@Observable @MainActor
final class TeamsWorkspaceReviewStore {
    static let launch = TeamsWorkspaceReviewStore()

    var state = TeamsWorkspaceReviewState()

    init() {}
}

enum TeamsWorkspaceReview {
    /// The card a workspace page shows open: the selection's, while the Board shows and nothing
    /// the page draws over or beside the board waits (New card, the edit form, Leave, New
    /// workspace). Nil while none is.
    static func card(_ selection: TeamsPagesSelection, in workspace: String) -> TeamsCardTarget? {
        guard selection.band(of: workspace) == .board else { return nil }
        switch selection.composer {
        case .card(let on)? where on == workspace: return nil
        case .editWorkspace(let on)? where on == workspace: return nil
        default: break
        }
        if selection.confirming == .leaveWorkspace(workspace: workspace) { return nil }
        guard let open = TeamsDetailReview.subject(selected: selection.card, composer: selection.composer,
                                                   on: TeamsPlace.workspaces) else { return nil }
        return TeamsCardTarget(selection: open, in: workspace)
    }

    /// The board's cards in the order its columns show them: open, claimed, then done.
    static func rows(_ content: TeamsPagesContent, in workspace: String) -> [TeamsBoardCard] {
        MultiplayerCard.State.allCases.flatMap { content.boardCards($0, in: workspace) }
    }
}

/// The board's cards in the column beside the open card. A row is one button that opens its card;
/// its menu copies the card's link.
struct TeamsBoardCompactTable: View {
    let rows: [TeamsBoardCard]
    /// The open card's key.
    let selected: String?
    var copyLink: ((TeamsBoardCard) -> Void)? = nil
    let open: (TeamsBoardCard) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let card = ShellColumn(title: "card")
    private static let state = ShellColumn(title: "state", width: 92)

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: [Self.card, Self.state], items: rows, empty: "The board has no cards.") { row in
            let isSelected = row.key == selected, known = row.card.known
            TeamsDetailRow(id: row.key, spoken: Self.spoken(row), identifier: "teams-card-row-\(row.card.id)",
                           isSelected: isSelected, help: "Show this card", copyTitle: "Copy Link to Card", focus: focus,
                           open: { open(row) }, copyLink: copyLink.map { copy in { copy(row) } }) {
                ShellCellText(title: row.card.title.multiplayerDisplay, detail: Self.holder(row))
                    .shellCell(Self.card)
                MultiplayerStateLabel(lamp: known.lamp, text: known.title, tone: known.tone)
                    .shellCell(Self.state)
            }
            .padding(.vertical, Space.xs)
            .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-card", row: row.key, isSelected: isSelected,
                                                                     revealsSelected: true, returnTo: nil)))
        }
    }

    /// Who holds it, when someone does.
    private static func holder(_ row: TeamsBoardCard) -> String? {
        guard row.card.known == .claimed else { return nil }
        if row.isMine { return "You hold it" }
        return row.card.assignee.isEmpty ? nil : "Held by \(row.card.assignee.multiplayerDisplay)"
    }

    static func spoken(_ row: TeamsBoardCard) -> String {
        [row.card.title.multiplayerDisplay, row.card.known.title, holder(row)].compactMap { $0 }.joined(separator: ", ")
    }
}

/// The open card. Its first row is the way back, how it is shown, its link and close; then what
/// Teams is doing, and the card's own inspector with its actions, as the board drew it beside the
/// columns. Beside the list or as a full view it is the same organism; only its measure changes.
struct TeamsCardDetail<Inspector: View>: View {
    @Environment(\.theme) private var theme
    let target: TeamsCardTarget
    let title: String
    let chrome: TeamsDetailChrome
    /// The page the full view returns to, as Back names it.
    let backTitle: String
    let link: String?
    /// A confirmation in the card waits for its answer. The bar's Back, close and Escape answer
    /// Keep first; Keep, then Escape again, goes back. A mode chosen meanwhile keeps it waiting.
    var holding: (() -> Void)? = nil
    let pages: TeamsPages
    @ViewBuilder var inspector: Inspector

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: "card", heading: "Details", shown: chrome.shown, mode: chrome.mode,
                            offersAside: chrome.offersAside, link: link, backTitle: backTitle,
                            close: holding ?? chrome.close, setMode: chrome.setMode, copy: chrome.copy)
                // A key shortcut can keep the action it was first drawn with. The bar is drawn
                // anew when the hold starts and ends, so Escape always runs the current one.
                .id(holding != nil)
            ThemeRule()
            if let alert = alert {
                alert.padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                ThemeRule()
            }
            ScrollView(.vertical) {
                inspector
                    .padding(theme.space.sectionInset)
                    .frame(maxWidth: chrome.shown == .full ? NeedsYouReviewLayout.measure : .infinity, alignment: .topLeading)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.surface.panelFill.style)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Details of \(title)")
        .accessibilityIdentifier("teams-card-detail")
    }

    /// What Teams is doing now, why its last action failed, or what it last confirmed: the page
    /// that says it is under the open card.
    private var alert: ShellAlertBand? {
        let state = pages.content
        if let working = state.working { return ShellAlertBand(kind: .progress, text: working) }
        if let failure = state.failure { return ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) }) }
        if let notice = state.notice { return ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) }) }
        return nil
    }
}

// MARK: - Board

/// The board at the page's full width. A chosen card, or the New card form, opens in the page's
/// trailing aside, over the board, without moving it. The open card the page reads in place
/// (`TeamsWorkspacePage`) is drawn there; this band's own aside holds the New card form, and the
/// open card only while the page holds its review back (the edit form, Leave).
struct TeamsBoardBand: View {
    let context: TeamsWorkspaceContext
    /// The card the keyboard goes back to once the open card closes.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// Puts a link on the pasteboard. Nil offers no card link.
    var copy: ((String) -> Void)? = nil

    /// The width key of the board's aside: the card and the New card form share it.
    static let asideKey = "teams.board.card"

    var body: some View {
        let pages = context.pages, state = pages.content, key = context.key
        // The card drawn open: the selection's. While it is read in place it is drawn there once,
        // and never in this band's aside as well.
        let openID = TeamsCardTarget(selection: pages.selection.card, in: key)?.id
        let shownHere = TeamsWorkspaceReview.card(pages.selection, in: key) == nil ? openID : nil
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
                                  selected: openID,
                                  returnTo: returnTo,
                                  copyLink: copy.map { copy in { row in
                                      if let link = TeamsCardTarget(workspace: key, id: row.card.id).link() { copy(link) }
                                  } },
                                  // The open card's own Complete… changes nothing: its result draft stays.
                                  open: { card in if card.id != openID { pages.send(.openCard(card.id, workspace: key)) } },
                                  claim: { pages.send(.claimCard($0, workspace: key)) })
            }
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .pageAside(widthKey: Self.asideKey, isPresented: composing || shownHere != nil,
                   label: composing ? "New card" : "Card") {
            if composing {
                cardForm
            } else if let shownHere {
                cardInspector(shownHere)
            }
        }
    }

    /// The open card's inspector, as the board draws it in its aside and the detail draws it in
    /// place. In the detail it has no close mark: the detail's bar closes it.
    @ViewBuilder func cardInspector(_ openID: String, inDetail: Bool = false) -> some View {
        let pages = context.pages, key = context.key
        let close: (() -> Void)? = inDetail ? nil : { pages.send(.openCard(nil, workspace: key)) }
        if let host = pages.host {
            // The network model's own card host: it reads the card and changes it itself.
            NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name, close: close) {
                host(.card(openID, workspace: key))
            }
            .id(openID)
        } else if let card = pages.content.card(openID, in: key) {
            cardInspector(card, close: close)
        } else {
            // The card left the board while it was open.
            NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name, close: close) {
                ShellNote(text: "This card is no longer on the board.", lamp: .off)
            }
        }
    }

    private var cardForm: some View {
        let pages = context.pages, key = context.key
        return NetworkInspector(title: "New card", serverID: context.server.id, serverName: context.name,
                                note: "Anyone in the group can claim it.", close: { pages.send(.closeComposer) }) {
            TeamsFormBand(refusal: pages.content.refusal) {
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.m) {
                        MultiplayerField(label: "Title") {
                            MultiplayerTextField(label: "Title", placeholder: "What needs doing", text: pages.drafts.card.title)
                        }
                        MultiplayerField(label: "Details", hint: "Markdown is shown formatted.") {
                            MultiplayerTextArea(label: "Details", text: pages.drafts.card.body, lines: 6)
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

    private func cardInspector(_ card: MultiplayerCard, close: (() -> Void)?) -> some View {
        let pages = context.pages, key = context.key
        let state = card.known, mine = card.isAssigned(to: context.handle)
        let busy = pages.isRunning("card", TeamsKey.make(card.id, on: key))
        let releasing = pages.selection.confirming == .releaseCard(card: card.id, workspace: key)
        return NetworkInspector(title: "Card", serverID: context.server.id, serverName: context.name,
                                state: (state.lamp, state.title, state.tone),
                                note: state == .claimed && mine ? "Completing it releases your claim." : nil,
                                close: close) {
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
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = TeamsDetailReview.copy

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
                MultiplayerAvatar(image: nil, name: row.handle.multiplayerDisplay, size: 22)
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
            // The claim opens its own target in this workspace: its card on the Board, or its row
            // in Claims.
            let isCard = claim.kind == MultiplayerClaim.Kind.card.rawValue && context.pages.content.card(claim.key, in: context.key) != nil
            Button { context.pages.send(.openClaim(claim, workspace: context.key)) } label: {
                HStack(spacing: Space.xs + 2) {
                    MultiplayerBadge(text: claim.kindTitle, symbol: claim.symbol, tone: row.isMine ? .focus : .neutral)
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
            // The link names what the claim opens, by the codec's own IDs: its card, or this
            // workspace's Claims. The codec names no single claim.
            .contextMenu {
                if let link = Self.link(claim, isCard: isCard, in: context.key) {
                    Button(isCard ? "Copy Link to Card" : "Copy Link to Claims") { copy(link) }
                }
            }
            .help(isCard ? "Opens this card on the Board" : "Shows this claim in Claims")
            .accessibilityLabel("\(claim.kindTitle) claim \(title(of: claim))")
            .accessibilityHint(isCard ? "Opens this card on the Board" : "Shows this claim in Claims")
            .accessibilityIdentifier("teams-combined-claim-\(claim.id)")
        } else {
            ShellCellFigure(text: "–")
        }
    }

    /// The link a claim cell copies: its card on the Board when the board lists the card, else
    /// this workspace on Claims. Both are the router's own requests, so the link opens what a
    /// press opens (`TeamsIntent.openClaim`).
    static func link(_ claim: MultiplayerClaim, isCard: Bool, in workspace: String) -> String? {
        if isCard { return TeamsCardTarget(workspace: workspace, id: claim.key).link() }
        guard let parts = TeamsKey.split(workspace) else { return nil }
        let request = CommanderOpenRequest(place: TeamsPlace.workspaces, server: parts.server,
                                           item: .workspace(parts.id, band: .claims))
        return CommanderLinkCodec.url(for: request)?.absoluteString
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
                    MultiplayerClaimRow(claim: claim,
                                        title: claim.kind == MultiplayerClaim.Kind.card.rawValue ? state.card(claim.key, in: key)?.title : nil,
                                        isMine: mine, now: state.now,
                                        isBusy: pages.isRunning("claim", TeamsKey.make(claim.id, on: key)),
                                        isConfirming: pages.selection.confirming == .releaseClaim(claim: claim.id, workspace: key),
                                        onRelease: { pages.send(.askRelease(claim, workspace: key)) },
                                        onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                        // The claim that stopped the last attempt is marked.
                        .overlay(alignment: .leading) {
                            if pages.selection.conflict == claim.id {
                                Rectangle().fill(.theme(\.color.attention)).frame(width: theme.line.selectedMarker)
                                    .padding(.leading, -Space.m)
                            }
                        }
                        // The marked claim, which a Combined view link or a refusal names, is
                        // brought into view.
                        .modifier(NeedsYouRowReveal(id: pages.selection.conflict == claim.id ? "teams-claim-marked-\(claim.id)" : nil))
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
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.m) {
                        MultiplayerField(label: "Name") {
                            MultiplayerTextField(label: "Name", placeholder: "Relay launch", text: drafts.workspace.name)
                        }
                        MultiplayerField(label: "Goal", hint: "What the workspace is for. Every member sees it.") {
                            MultiplayerTextArea(label: "Goal", text: drafts.workspace.goal, lines: 3)
                        }
                        MultiplayerField(label: "Repository") {
                            MultiplayerTextField(label: "Repository", placeholder: "owner/name", text: drafts.workspace.repository, monospaced: true)
                        }
                        MultiplayerField(label: "Base branch") {
                            MultiplayerTextField(label: "Base branch", placeholder: "main", text: drafts.workspace.base, monospaced: true)
                        }
                        MultiplayerField(label: "Work lands by", hint: edit.integration.explanation) {
                            MultiplayerSegments(label: "Work lands by", options: MultiplayerIntegration.allCases, title: \.title,
                                                selection: drafts.workspace.integration)
                        }
                    }
                }
                if confirming {
                    MultiplayerBand {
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
///
/// On the Board a card's one action opens it here, chosen per card: Beside, in the page's
/// trailing aside over the board at its full width; or Full, over the page (`ReviewDetailLayout`).
/// The card shows the card's own inspector, with its claim, release and complete, each naming the
/// card it was pressed on. Back, the close mark and Escape close it, and the keyboard returns to
/// the card's own button on the board. New card is a form in the same aside.
struct TeamsWorkspacePage: View {
    let place: String
    let pages: TeamsPages
    /// How each card is shown and where focus returns: the window's, for this launch.
    var store: TeamsWorkspaceReviewStore = .launch
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = TeamsDetailReview.copy

    var body: some View {
        if let key = TeamsPlace.workspaceKey(of: place), let found = pages.content.workspace(key) {
            let context = TeamsWorkspaceContext(key: key, server: found.server, workspace: found.workspace, pages: pages)
            let target = TeamsWorkspaceReview.card(pages.selection, in: key)
            let rows = TeamsWorkspaceReview.rows(pages.content, in: key)
            let mode = target.map { store.state.mode(for: $0) }
            // Only the full view is drawn over the page; Beside is the page's own aside.
            ReviewDetailLayout(mode: mode == .full ? .full : nil) {
                page(context, beside: mode == .aside ? target : nil, rows: rows)
            } list: {
                EmptyView()
            } detail: { _, _ in
                if let target {
                    detail(target, context: context, rows: rows, chrome: chrome(target, shown: .full, rows: rows))
                        .id(target.key)
                }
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

    /// The open card's bar. The aside fits every window (`PageAsideWidth.room`), so Beside is
    /// always offered.
    private func chrome(_ target: TeamsCardTarget, shown: NeedsYouReviewMode, rows: [TeamsBoardCard]) -> TeamsDetailChrome {
        TeamsDetailChrome(shown: shown, mode: store.state.mode(for: target), offersAside: true,
                          close: { close(target, rows: rows) },
                          setMode: { store.state.setMode($0, for: target) }, copy: copy)
    }

    /// Back, the close mark and Escape: the card's row is named for the keyboard, or the first
    /// card when the board no longer lists it. Closing puts any confirmation away with it.
    private func close(_ target: TeamsCardTarget, rows: [TeamsBoardCard]) {
        store.state.close(target, rows: rows.map(\.key))
        pages.send(.openCard(nil, workspace: target.workspace))
    }

    /// The open card: the card's inspector, or what is said while the board doesn't list it.
    private func detail(_ target: TeamsCardTarget, context: TeamsWorkspaceContext, rows: [TeamsBoardCard],
                        chrome: TeamsDetailChrome) -> some View {
        let state = pages.content, key = context.key
        let card = state.card(target.id, in: key)
        let releasing = pages.selection.confirming == .releaseCard(card: target.id, workspace: key)
        return TeamsCardDetail(target: target, title: card?.title.multiplayerDisplay ?? "Card", chrome: chrome,
                               backTitle: context.name, link: target.link(),
                               holding: releasing ? { pages.send(.cancelConfirmation) } : nil, pages: pages) {
            if card != nil || pages.host != nil {
                TeamsBoardBand(context: context).cardInspector(target.id, inDetail: true)
            } else if let problem = state.cardProblems[key] {
                TeamsDetailUnlisted(text: problem, lamp: .error, facts: target.facts)
            } else if state.readingCards.contains(key) || state.cards[key] == nil {
                // A link can arrive before the board is read.
                TeamsDetailUnlisted(text: "Reading the board…", lamp: .waiting, facts: target.facts)
            } else {
                TeamsDetailUnlisted(text: "\(context.name) no longer lists this card. It may have been deleted.", facts: target.facts)
            }
        }
    }

    /// The workspace at the page's full width. `beside` is the card shown in the Board's aside,
    /// nil while none is (none is open, or it is shown full).
    private func page(_ context: TeamsWorkspaceContext, beside: TeamsCardTarget?, rows: [TeamsBoardCard]) -> some View {
        let key = context.key
        let band = pages.selection.band(of: key)
        return TeamsPageScaffold(place: place, pages: pages) {
            HStack(spacing: Space.s) {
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
            VStack(alignment: .leading, spacing: Space.m) {
                TeamsFacts(facts: facts(context))
                TeamsBandTabs(cells: cells(context), selection: band, choose: { pages.send(.showBand($0, workspace: key)) })
            }
            switch band {
            case .board:
                TeamsBoardBand(context: context, returnTo: store.state.returnTo(on: key), copy: copy)
                    // The band's own aside holds New card under the same key; the two are never
                    // shown together (`TeamsWorkspaceReview.card`).
                    .pageAside(widthKey: TeamsBoardBand.asideKey, isPresented: beside != nil, label: "Card") {
                        if let beside {
                            detail(beside, context: context, rows: rows, chrome: chrome(beside, shown: .aside, rows: rows))
                                .teamsFillsPageAside()
                                .id(beside.key)
                        }
                    }
            case .combined: TeamsCombinedBand(context: context, copy: copy)
            case .integration: TeamsIntegrationBand(context: context)
            case .claims: TeamsClaimsBand(context: context)
            }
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
