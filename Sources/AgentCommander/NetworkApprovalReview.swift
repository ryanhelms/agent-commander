import AppKit
import SwiftUI

// ATOMIC LEVEL: Values and an organism (Network, Approvals: one approval reviewed in place).
// An approval opens where it is listed, beside the table or as a full view, in the review Needs
// you draws for a network approval (`NeedsYouReview`). The values here turn the page's own rows
// into what that review reads, and name the approval's link. None of them answers an approval:
// Approve and Deny (Start and Decline for a queued workspace hand-off) go through the page's `decide` action, the one the network's answers already
// take (`NetworkAnswerQueue`).
//
//   NetworkApprovalReview              the approval's key, link, inbox row, full request and answer gate
//   NetworkApprovalCompactList         the approvals as compact rows, beside the open one (organism)

enum NetworkApprovalReview {
    /// The page the review is on, as Back names it.
    static let backTitle = "Approvals"

    // MARK: Identity and link

    /// The key of an approval in the review state: the ID Needs you gives the same approval
    /// (`LiveShell.id`), so `NetworkDeepLink(inboxID:)` reads it back.
    static func id(_ approval: String, on server: String) -> String { "approval:\(server)/\(approval)" }
    static func id(_ row: NetworkApprovalRow) -> String { id(row.approval.id, on: row.server) }

    /// The approval and server a key names. Nil for any other key.
    static func target(of id: String) -> (approval: String, server: String)? {
        guard case .approval(let approval, let server) = NetworkDeepLink(inboxID: id) else { return nil }
        return (approval, server)
    }

    /// The request that opens an approval: the Command the router and the codec share.
    static func request(_ approval: String, on server: String) -> CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.approvals, server: server, item: .approval(approval))
    }

    /// The approval's link, exactly as the codec writes it. Nil when its IDs can't be linked.
    static func link(to id: String) -> String? {
        guard let target = target(of: id) else { return nil }
        return CommanderLinkCodec.url(for: request(target.approval, on: target.server))?.absoluteString
    }

    /// What Copy link says it does, with the window's own words for where the link lands.
    static func linkHelp(for id: String) -> String? {
        guard let target = target(of: id) else { return nil }
        let crumbs = request(target.approval, on: target.server).landingCrumbs.joined(separator: " › ")
        return "Copy a link that opens this approval in \(crumbs) on this Mac"
    }

    /// What a link asked for, shown while nothing lists it. Both values are the link's own.
    static func unlistedFacts(for id: String) -> [NeedsYouFact] {
        guard let target = target(of: id) else { return [NeedsYouFact(label: "Request", value: id, isData: true)] }
        return [NeedsYouFact(label: "Approval", value: target.approval, isData: true),
                NeedsYouFact(label: "Server", value: target.server, isData: true)]
    }

    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    // MARK: The open approval

    /// The approval the window's route names, as a key. The tray's "Open in Agent Commander", the
    /// Needs you "Open in Approvals" button and a suggestion on the wall open an approval this way.
    static func routed(_ page: (server: String, page: MultiplayerSharePage)?) -> String? {
        guard let page, case .approval(let approval) = page.page else { return nil }
        return id(approval, on: page.server)
    }

    /// The review state the page draws: what the window keeps, with an approval the route names
    /// opened in it. While the network has not been read once, an unlisted approval reads as
    /// being looked for, never as missing.
    static func state(_ kept: NeedsYouReviewState, routed: String?, hasLoaded: Bool) -> NeedsYouReviewState {
        var state = kept
        if let routed, state.selectedID != routed { state.open(routed) }
        if !hasLoaded { state.isSettled = false }
        return state
    }

    // MARK: Rows as the review reads them

    /// The network's word on an answered row, as the review's outcome. A workspace hand-off's yes
    /// is a start asked for, and its no settles it as declined (as `LiveShell` reads it).
    static func decision(_ answer: MultiplayerAnswer, handoff: Bool = false) -> NeedsYouDecision {
        switch answer {
        case .approved: handoff ? .startRequested : .approved
        case .denied: handoff ? .declined : .denied
        case .declined, .withdrawn: .declined
        }
    }

    /// The call a pressed answer makes: true approves, false denies. A workspace hand-off takes
    /// Start and Decline; every other approval takes Approve and Deny. Nil for any other verb.
    static func approves(_ decision: NeedsYouDecision, handoff: Bool) -> Bool? {
        switch decision {
        case .startRequested where handoff, .approved where !handoff: true
        case .declined where handoff, .denied where !handoff: false
        default: nil
        }
    }

    /// One row as an inbox item, in Needs you's own words for a network approval. An answered row
    /// keeps its outcome and its clock stops; a refused answer says why.
    ///   pressed   what the person pressed here, for a result that names no outcome of its own
    static func item(_ row: NetworkApprovalRow, pressed: NeedsYouDecision? = nil) -> NeedsYouItem {
        let approval = row.approval
        let name = "\(row.resourceName) on \(row.serverName)"
        let detail = approval.isSuggestion
            ? (approval.request.isEmpty ? "For \(name)." : "For \(name): \(approval.request)")
            : (approval.request.isEmpty ? "\(name). Grant is set to Ask each time." : "\(name): \(approval.request)")
        var item = NeedsYouItem(id: id(row), kind: .networkApproval,
                                origin: .friend(handle: row.who, server: row.serverName, serverID: row.server),
                                title: approval.headline, detail: detail, waiting: row.waiting, expiresIn: row.expiresIn)
        // A queued workspace hand-off is started or declined, one item at a time.
        if approval.workspaceHandoff { item.answers = [.decline, .start] }
        item.decision = row.answer.map { decision($0, handoff: approval.workspaceHandoff) }
            ?? (row.result?.isDone == true ? pressed : nil)
        item.failure = item.decision == nil ? row.result?.reason : nil
        return item
    }

    static func inbox(_ rows: [NetworkApprovalRow], pressed: [String: NeedsYouDecision] = [:]) -> NeedsYouInbox {
        NeedsYouInbox(items: rows.map { item($0, pressed: pressed[id($0)]) })
    }

    /// The whole request: what is asked, who asks, what it reaches and the grant it runs under.
    static func detail(_ row: NetworkApprovalRow, in content: NetworkPagesContent) -> NeedsYouDetail {
        let approval = row.approval
        let grant = content.server(row.server)?.grants.first {
            $0.resource == approval.resource && $0.capability == approval.action && (approval.peer.isEmpty || $0.handle == approval.peer)
        }
        let grantLine = approval.isSuggestion
            ? "A suggestion always waits for you"
            : grant.map { "\(NetworkSharedInspector.caption($0, now: content.now)). Asks each time." } ?? "Ask each time"
        return NeedsYouDetail(reference: approval.id,
                              prompt: approval.request.isEmpty ? "\(approval.headline) on \(row.resourceName)." : approval.request,
                              identity: [NeedsYouFact(label: "From", value: row.who),
                                         NeedsYouFact(label: "Server", value: row.serverName),
                                         NeedsYouFact(label: "Request ID", value: approval.id, isData: true)],
                              scope: [NeedsYouFact(label: "Resource", value: "\(row.resourceName) on \(row.serverName)"),
                                      NeedsYouFact(label: "Action", value: MultiplayerCapability.title(approval.action)),
                                      approval.workspaceHandoff
                                          ? NeedsYouFact(label: "Start", value: "Asks for this hand-off to be scheduled. It runs when its turn comes, not necessarily now.")
                                          : NeedsYouFact(label: "Grant", value: grantLine)],
                              sourceTitle: "Open audit")
    }

    // MARK: The answer gate

    /// Whether an answer may be sent for this row as the list holds it now. An approval that is
    /// no longer listed, is answered, has an answer on its way or has run out of time is not sent;
    /// the review's phase says which. Authority stays with the relay: this only keeps a press
    /// that can't count from leaving the window.
    static func canAnswer(_ row: NetworkApprovalRow?) -> Bool {
        guard let row, row.answer == nil, !row.isRunning, row.result?.isDone != true else { return false }
        return row.expiresIn.map { $0 > 0 } ?? true
    }
}

// MARK: - Organism

/// The approvals as compact rows, in the column beside the open one: the page's title, the
/// waiting count and Needs you's own compact row. A row's one action opens it.
struct NetworkApprovalCompactList: View {
    @Environment(\.theme) private var theme
    let rows: [NetworkApprovalRow]
    var pressed: [String: NeedsYouDecision] = [:]
    let selectedID: String?
    /// Access requests the page lists under the approvals. They show once the review is closed.
    var accessCount = 0
    let open: (String) -> Void
    var copyLink: ((String) -> Void)? = nil
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    var body: some View {
        let waiting = rows.filter { $0.answer == nil }.count
        WorkspacePage {
            PageHeader(kicker: NetworkPlace.kicker(NetworkPlace.approvals), title: NetworkPlace.title(NetworkPlace.approvals)) { EmptyView() }
        } content: {
            VStack(alignment: .leading, spacing: Space.s + 2) {
                ShellBandHeading(title: "Waiting on you", count: "\(waiting)")
                if rows.isEmpty {
                    ShellLoadNote(text: "Nothing is waiting for you", lamp: .on)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                            let id = NetworkApprovalReview.id(row)
                            if index > 0 { ThemeRule() }
                            NeedsYouCompactRow(item: NetworkApprovalReview.item(row, pressed: pressed[id]), isSelected: id == selectedID,
                                               open: { open(id) }, copyLink: copyLink.map { copy in { copy(id) } },
                                               focus: NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow))
                                // The open row is kept in view.
                                .modifier(NeedsYouRowReveal(id: id == selectedID ? "network-approval-open-\(id)" : nil))
                        }
                    }
                    .themePanel()
                }
                if accessCount > 0 {
                    Text("\(MultiplayerPlural.count(accessCount, "access request")) \(accessCount == 1 ? "is" : "are") listed under the approvals. Close the review to answer \(accessCount == 1 ? "it" : "them").")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .accessibilityIdentifier("network-approvals-compact")
    }
}
