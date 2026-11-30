import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Network, Approvals: one approval reviewed in place (design/REMAINING-UI-IMPLEMENTATION-PLAN.md,
// slice 2). The page is run against the preview's network (`NetworkPreviewState`), which sends
// every intent through the same `NetworkPagesActions.bind` and `NetworkRowResults` the live page
// uses. Where it is hosted, it is in a window of its own, off screen. Nothing here touches the
// running app, the pasteboard or user defaults.
//
//   1. A row's key is the one Needs you gives the same approval, and its link is the codec's.
//   2. The review reads waiting, held, expired, answered elsewhere, looking and not found.
//   3. Approve and Deny are the page's `decide` action: sent once, and never for an approval
//      that is answered, in flight, lapsed or no longer listed.
//   4. An approval opened by the route is taken into the review, and the route is put away.
//   5. Beside or full is kept per approval; the default window shows it beside the table and the
//      least window shows it full.
//   6. Closing returns the keyboard to the row, and Space opens the same approval again.

/// The page over the preview's network, as the gallery hosts it.
struct NetworkApprovalHarnessPage: View {
    let state: NetworkPreviewState
    let copied: (String) -> Void

    var body: some View {
        NetworkApprovalsPage(pages: state.pages(go: { _ in }), copy: copied)
    }
}

@MainActor @Suite(.serialized) struct NetworkApprovalReviewTests {
    static let studio = NetworkSample.studio
    static let key = NetworkApprovalReview.id("ap-2", on: studio)
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    static func row(_ id: String = "ap-2", waiting: TimeInterval? = 40, expiresIn: TimeInterval? = 600,
                    result: NetworkActionResult? = nil, isRunning: Bool = false, answer: MultiplayerAnswer? = nil) -> NetworkApprovalRow {
        NetworkApprovalRow(server: studio, serverName: "studio",
                           approval: MultiplayerApproval(id: id, peer: "mira", resource: "res-relay", action: MultiplayerSharePolicy.handoff,
                                                         summary: "Fix the reconnect test"),
                           resourceName: "relay", waiting: waiting, expiresIn: expiresIn, result: result, isRunning: isRunning, answer: answer)
    }

    /// The preview's network with nothing open: the approval is opened by the test.
    static func preview() -> NetworkPreviewState {
        let state = NetworkPreviewState()
        state.latency = .milliseconds(1)
        state.results.dwell = .milliseconds(250)
        return state
    }

    static func approvals(_ state: NetworkPreviewState) -> [NetworkApprovalRow] { state.pages(go: { _ in }).content.approvalRows }

    // MARK: Identity and link

    @Test func aRowsKeyIsTheOneNeedsYouGivesTheSameApproval() {
        let pending = MultiplayerPending(server: Self.studio, item: Self.row().approval)
        #expect(NetworkApprovalReview.id(Self.row()) == LiveShell.id(pending))
        #expect(NetworkDeepLink(inboxID: Self.key) == .approval(id: "ap-2", server: Self.studio))
        #expect(NetworkApprovalReview.target(of: Self.key)?.approval == "ap-2")
        #expect(NetworkApprovalReview.target(of: "access:\(Self.studio)/ac-1") == nil && NetworkApprovalReview.target(of: "Q-018") == nil)
    }

    @Test func copyLinkWritesTheCodecsExactAddressAndSaysWhereItLands() throws {
        let link = try #require(NetworkApprovalReview.link(to: Self.key))
        #expect(link == "agentcommander://network/approvals?server=\(Self.studio)&approval=ap-2")
        // The address opens this approval and carries nothing else.
        #expect(CommanderLinkCodec.request(from: link)
                == CommanderOpenRequest(place: NetworkPlace.approvals, server: Self.studio, item: .approval("ap-2"), isLink: true))
        #expect(NetworkApprovalReview.linkHelp(for: Self.key) == "Copy a link that opens this approval in Network › Approvals on this Mac")
        #expect(NetworkApprovalReview.link(to: "Q-018") == nil)
        // An unlisted link names what it asked for, from the address alone.
        #expect(NetworkApprovalReview.unlistedFacts(for: Self.key).map(\.value) == ["ap-2", Self.studio])
    }

    // MARK: What the review reads

    @Test func aRowReadsAsNeedsYouReadsANetworkApproval() {
        let item = NetworkApprovalReview.item(Self.row())
        #expect(item.id == Self.key && item.kind == .networkApproval && item.verbs == [.deny, .approve])
        #expect(item.origin == .friend(handle: "mira", server: "studio", serverID: Self.studio))
        #expect(item.title == Self.row().approval.headline && item.detail == "relay on studio: Fix the reconnect test")
        #expect(item.waiting == 40 && item.expiresIn == 600 && item.isPending && item.failure == nil)

        // The network's held outcome takes the answers' place, and the clock is the row's own.
        let held = NetworkApprovalReview.item(Self.row(waiting: nil, expiresIn: nil, answer: .denied))
        #expect(held.decision == .denied && held.expiresIn == nil)
        // A refused answer says why and keeps its answers.
        let refused = NetworkApprovalReview.item(Self.row(result: .failed(id: "ap-2", server: Self.studio, reason: "Couldn’t approve the request. Forbidden.")))
        #expect(refused.isPending && refused.failure == "Couldn’t approve the request. Forbidden.")
        // A result that names no outcome reads as what the person pressed, and only once it is done.
        let done = Self.row(result: .done(id: "ap-2", server: Self.studio, message: "Approved. It runs on this Mac now."))
        #expect(NetworkApprovalReview.item(done, pressed: .approved).decision == .approved)
        #expect(NetworkApprovalReview.item(Self.row(isRunning: true), pressed: .approved).decision == nil)
    }

    /// A queued workspace hand-off (#250) reads Decline and Start in the review, its outcome in its
    /// own words, and its answers take the same approve and deny calls as any other approval.
    @Test func aWorkspaceHandoffReadsStartAndDeclineInTheReview() {
        let plain = Self.row()
        let handoff = NetworkApprovalRow(server: Self.studio, serverName: "studio",
                                         approval: MultiplayerApproval(id: "ap-2", peer: "mira", resource: "res-relay",
                                                                       action: MultiplayerSharePolicy.handoff,
                                                                       summary: "Fix the reconnect test", workspaceHandoff: true),
                                         resourceName: "relay", waiting: 40, expiresIn: 600, result: nil, isRunning: false, answer: nil)
        #expect(NetworkApprovalReview.item(plain).verbs == [.deny, .approve])
        #expect(NetworkApprovalReview.item(handoff).verbs == [.decline, .start])

        var started = handoff
        started.answer = .approved
        #expect(NetworkApprovalReview.item(started).decision == .startRequested)
        var declined = handoff
        declined.answer = .denied
        #expect(NetworkApprovalReview.item(declined).decision == .declined)
        #expect(NetworkApprovalReview.decision(.denied) == .denied)

        // Only the row's own answers are sent, and each as the same approve or deny call.
        #expect(NetworkApprovalReview.approves(.startRequested, handoff: true) == true)
        #expect(NetworkApprovalReview.approves(.declined, handoff: true) == false)
        #expect(NetworkApprovalReview.approves(.approved, handoff: true) == nil)
        #expect(NetworkApprovalReview.approves(.approved, handoff: false) == true)
        #expect(NetworkApprovalReview.approves(.denied, handoff: false) == false)
        #expect(NetworkApprovalReview.approves(.startRequested, handoff: false) == nil)

        // The Start fact takes the Grant fact's place.
        let detail = NetworkApprovalReview.detail(handoff, in: NetworkSample.content)
        #expect(detail.scope.map(\.label) == ["Resource", "Action", "Start"])
    }

    @Test func theDetailNamesTheRequestTheResourceAndTheGrantItRunsUnder() throws {
        let content = NetworkSample.content
        let row = try #require(content.approvalRows.first { $0.approval.id == "ap-2" })
        let detail = NetworkApprovalReview.detail(row, in: content)
        #expect(detail.reference == "ap-2" && !detail.prompt.isEmpty && detail.choices.isEmpty && !detail.answersHere)
        #expect(detail.identity.map(\.label) == ["From", "Server", "Request ID"])
        #expect(detail.scope.map(\.label) == ["Resource", "Action", "Grant"])
        #expect(detail.scope[1].value == MultiplayerCapability.title(row.approval.action))
        #expect(detail.sourceTitle == "Open audit")
    }

    @Test func theReviewReadsEveryStateAnApprovalCanBeIn() {
        var review = NeedsYouReviewState()
        review.open(Self.key)
        func phase(_ rows: [NetworkApprovalRow], pressed: NeedsYouDecision? = nil, at now: Date = Self.now) -> NeedsYouReviewPhase? {
            let inbox = NetworkApprovalReview.inbox(rows, pressed: pressed.map { [Self.key: $0] } ?? [:])
            let subject = review.subject(in: inbox, detail: nil, now: now)
            if let item = inbox.items.first(where: { $0.id == Self.key }), let next = review.remembering(item, detail: nil, now: now) {
                review = next
            }
            return subject?.phase
        }
        // Waiting, then the network's own hold, then the row leaves and the outcome stays.
        #expect(phase([Self.row()]) == .waiting)
        #expect(phase([Self.row(waiting: nil, expiresIn: nil, answer: .approved)]) == .answered(.approved))
        #expect(phase([]) == .answered(.approved))

        // Out of time while it is listed, and after it has left at its deadline.
        review.open("other")
        review.open(Self.key)
        #expect(phase([Self.row(expiresIn: 0)]) == .expired)
        review.open("other")
        review.open(Self.key)
        #expect(phase([Self.row(expiresIn: 30)]) == .waiting)
        #expect(phase([], at: Self.now.addingTimeInterval(30)) == .expired)

        // Answered somewhere else, or withdrawn: it left with time to spare.
        review.open("other")
        review.open(Self.key)
        #expect(phase([Self.row(expiresIn: 600)]) == .waiting)
        #expect(phase([], at: Self.now.addingTimeInterval(5)) == .gone)

        // A link to an approval nothing lists: being looked for, then not found.
        review.open("other")
        review.open(Self.key, settled: false)
        #expect(phase([]) == .loading)
        review.isSettled = true
        #expect(phase([]) == .missing)
        // One listed later still opens.
        #expect(phase([Self.row()]) == .waiting)
    }

    // MARK: The answer gate and the one action path

    @Test func anAnswerIsSentOnlyForAnApprovalThatStillWaitsHere() {
        #expect(NetworkApprovalReview.canAnswer(Self.row()))
        #expect(NetworkApprovalReview.canAnswer(Self.row(expiresIn: nil)), "an approval with no end waits")
        // No longer listed: withdrawn, answered elsewhere, or no longer this person's to answer.
        #expect(!NetworkApprovalReview.canAnswer(nil))
        #expect(!NetworkApprovalReview.canAnswer(Self.row(answer: .approved)))
        #expect(!NetworkApprovalReview.canAnswer(Self.row(isRunning: true)))
        #expect(!NetworkApprovalReview.canAnswer(Self.row(expiresIn: 0)))
        #expect(!NetworkApprovalReview.canAnswer(Self.row(result: .done(id: "ap-2", server: Self.studio, message: nil))))
        // A refused answer can be sent again.
        #expect(NetworkApprovalReview.canAnswer(Self.row(result: .failed(id: "ap-2", server: Self.studio, reason: "The relay didn’t answer."))))
    }

    @Test func twoFastPressesSendOneAnswerThroughThePagesOwnAction() async throws {
        var sent: [Bool] = []
        let results = NetworkRowResults()
        results.dwell = .milliseconds(50)
        var actions = NetworkPagesActions()
        let network = NetworkPageActions(decide: { approval, server, approve in
            sent.append(approve)
            try? await Task.sleep(for: .milliseconds(60))
            return .done(id: approval.id, server: server, message: nil)
        })
        actions.bind(network, results: results, openGrant: { _ in }, grantServer: { nil }, grantFinished: { _ in })
        let row = Self.row()
        let key = NetworkActionResult.key(.approval, row.approval.id, on: row.server)
        actions.decide(row.approval, row.server, true)
        actions.decide(row.approval, row.server, false)
        #expect(results.running.contains(key))
        // The gate reads the row as the list holds it: in flight, so a press does not leave the page.
        #expect(!NetworkApprovalReview.canAnswer(Self.row(isRunning: true)))
        for _ in 0..<400 where results.running.contains(key) { try await Task.sleep(for: .milliseconds(5)) }
        #expect(sent == [true], "the second press sent nothing")
    }

    @Test func aRelayErrorStaysOnTheApprovalAndItCanBeAnsweredAgain() async throws {
        var attempts = 0
        let results = NetworkRowResults()
        var actions = NetworkPagesActions()
        let network = NetworkPageActions(decide: { approval, server, _ in
            attempts += 1
            return attempts == 1 ? .failed(id: approval.id, server: server, reason: "Couldn’t approve the request. Forbidden.")
                                 : .done(id: approval.id, server: server, message: nil)
        })
        actions.bind(network, results: results, openGrant: { _ in }, grantServer: { nil }, grantFinished: { _ in })
        let row = Self.row()
        let key = NetworkActionResult.key(.approval, row.approval.id, on: row.server)
        actions.decide(row.approval, row.server, true)
        for _ in 0..<400 where results.results[key] == nil { try await Task.sleep(for: .milliseconds(5)) }
        let refused = Self.row(result: results.results[key])
        #expect(NetworkApprovalReview.item(refused, pressed: .approved).failure == "Couldn’t approve the request. Forbidden.")
        #expect(NetworkApprovalReview.item(refused, pressed: .approved).isPending && NetworkApprovalReview.canAnswer(refused))
    }

    // MARK: Opened by the route

    @Test func anApprovalTheRouteNamesIsOpenedInTheReview() {
        #expect(NetworkApprovalReview.routed((Self.studio, .approval("ap-2"))) == Self.key)
        #expect(NetworkApprovalReview.routed((Self.studio, .handoffs)) == nil && NetworkApprovalReview.routed(nil) == nil)

        let routed = NetworkApprovalReview.state(NeedsYouReviewState(), routed: Self.key, hasLoaded: true)
        #expect(routed.selectedID == Self.key && routed.isSettled && routed.mode == .aside)
        // What the window keeps stands when the route names nothing, or the same approval.
        var kept = NeedsYouReviewState()
        kept.open(Self.key)
        kept.setMode(.full)
        #expect(NetworkApprovalReview.state(kept, routed: nil, hasLoaded: true) == kept)
        #expect(NetworkApprovalReview.state(kept, routed: Self.key, hasLoaded: true) == kept)
        // Another approval the route names takes its place, in its own mode.
        let other = NetworkApprovalReview.id("ap-3", on: Self.studio)
        let moved = NetworkApprovalReview.state(kept, routed: other, hasLoaded: true)
        #expect(moved.selectedID == other && moved.mode == .aside && moved.mode(for: Self.key) == .full)
        // Before the network has been read once, an unlisted approval is being looked for.
        #expect(!NetworkApprovalReview.state(kept, routed: nil, hasLoaded: false).isSettled)
    }

    // MARK: Presentation

    @Test func theModeIsKeptPerApprovalAndTheWindowDecidesWhetherBothFit() {
        var review = NeedsYouReviewState()
        review.open(Self.key)
        review.setMode(.full)
        let other = NetworkApprovalReview.id("ap-3", on: Self.studio)
        review.open(other)
        #expect(review.mode == .aside && review.mode(for: Self.key) == .full)
        review.open(Self.key)
        #expect(review.mode == .full)

        // The canvas beside the 48 pt rail and the 196 pt context column.
        let standard: CGFloat = 1_280 - 48 - 196, least: CGFloat = 800 - 48 - 196
        #expect(NeedsYouReviewLayout.shown(.aside, width: standard) == .aside)
        #expect(NeedsYouReviewLayout.shown(.full, width: standard) == .full)
        #expect(NeedsYouReviewLayout.shown(.aside, width: least) == .full && !NeedsYouReviewLayout.fitsAside(width: least))
    }

    @Test func closingNamesTheRowTheKeyboardReturnsTo() {
        let rows = [Self.row("ap-1"), Self.row("ap-2"), Self.row("ap-3")].map(NetworkApprovalReview.id)
        var review = NeedsYouReviewState()
        review.open(Self.key)
        review.close(rows: rows)
        #expect(!review.isOpen && review.returnTo?.id == Self.key)
        // The row left while its outcome was read: the first row takes the keyboard.
        review.open(Self.key)
        review.close(rows: [rows[0], rows[2]])
        #expect(review.returnTo?.id == rows[0] && review.returnTo?.token == 2)
    }

    // MARK: The page, hosted

    static func host(_ state: NetworkPreviewState, width: CGFloat, copied: @escaping (String) -> Void = { _ in }) async throws -> NeedsYouKeyboardWindow {
        try await NeedsYouReviewFocusTests.host(NetworkApprovalHarnessPage(state: state, copied: copied), width: width)
    }

    @Test func thePageTakesARoutedApprovalIntoItsReviewAndPutsTheRouteAway() async throws {
        // The gallery's Approvals state opens ap-2 by the route, as the tray's link does.
        let state = NetworkPreviewState(place: NetworkPlace.approvals)
        #expect(state.content.route == .share(Self.studio, .approval("ap-2")))
        let window = try await Self.host(state, width: 1_036)
        defer { window.close() }
        let adopted = try await NeedsYouReviewFocusTests.wait(in: window) { state.selection.approvalReview.selectedID == Self.key }
        #expect(adopted && state.content.route == .home)
        // Opening it answered nothing.
        #expect(state.results.running.isEmpty && Self.approvals(state).allSatisfy { $0.result == nil && $0.answer == nil })
    }

    @Test(arguments: [556.0, 1_036.0])
    func closingTheReviewGivesTheKeyboardBackToTheApprovalsRow(_ width: Double) async throws {
        let state = Self.preview()
        let window = try await Self.host(state, width: CGFloat(width))
        defer { window.close() }
        #expect(window.firstResponder === window)
        let rows = Self.approvals(state).map(NetworkApprovalReview.id)
        #expect(rows.contains(Self.key))

        state.selection.approvalReview.open(Self.key)
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was.
        #expect(window.firstResponder === window)

        state.selection.approvalReview.close(rows: rows)
        #expect(state.selection.approvalReview.returnTo?.id == Self.key)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        // The control is that approval's own row: Space opens the same approval again.
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        _ = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { state.selection.approvalReview.isOpen }
        #expect(state.selection.approvalReview.selectedID == Self.key)
        // The row only opens: nothing was answered.
        #expect(state.results.running.isEmpty && Self.approvals(state).count == rows.count)
    }

    @Test func anApprovalThatLeftGivesTheKeyboardToTheFirstRow() async throws {
        let state = Self.preview()
        let window = try await Self.host(state, width: 556)
        defer { window.close() }
        let rows = Self.approvals(state).map(NetworkApprovalReview.id)
        let gone = NetworkApprovalReview.id("gone", on: Self.studio)
        state.selection.approvalReview.open(gone)
        try await NeedsYouReviewFocusTests.settle(window)
        state.selection.approvalReview.close(rows: rows)
        #expect(state.selection.approvalReview.returnTo?.id == rows.first)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        _ = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { state.selection.approvalReview.isOpen }
        #expect(state.selection.approvalReview.selectedID == rows.first)
    }

    @Test func aPassiveUpdateNeverMovesTheKeyboard() async throws {
        let state = Self.preview()
        let window = try await Self.host(state, width: 1_036)
        defer { window.close() }
        // An approval is answered while nothing is open: its row changes and leaves.
        let row = try #require(Self.approvals(state).first)
        state.pages(go: { _ in }).actions.decide(row.approval, row.server, true)
        _ = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { Self.approvals(state).count == 2 || !Self.approvals(state).contains { $0.id == row.id } }
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window)
    }
}
