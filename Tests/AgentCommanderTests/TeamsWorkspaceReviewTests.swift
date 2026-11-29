import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Teams, a workspace: one card read in place, and the Combined view's links
// (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 3). The page runs against the preview's teams
// (`TeamsPreviewState`), which sends every intent through the same `TeamsPagesState` the live
// window uses, and against a store of its own. Where the page is hosted, it is in a window of its
// own, off screen. Nothing here touches the running app, the pasteboard or the launch's store.
//
//   1. A card is the selection's key, and its link is the codec's: the workspace by server and
//      ID, the Board, the card.
//   2. Beside or full is kept per card; closing names the row the keyboard returns to.
//   3. A form or confirmation the page draws holds the card back; another band shows none.
//   4. A Combined view claim copies the link of what it opens.
//   5. Escape and the named Back close the card through the page's intent. While a release waits,
//      Escape answers Keep first. A passive update never moves the keyboard.

/// A workspace page over the preview's teams, with a store and a pasteboard of its own.
struct TeamsWorkspaceHarnessPage: View {
    let teams: TeamsPreviewState
    let store: TeamsWorkspaceReviewStore
    var copied: (String) -> Void = { _ in }

    var body: some View {
        TeamsWorkspacePage(place: TeamsSample.relayPlace, pages: teams.pages(place: TeamsSample.relayPlace, go: { _ in }),
                           store: store, copy: copied)
    }
}

@MainActor @Suite(.serialized) struct TeamsWorkspaceReviewTests {
    static let studio = TeamsSample.studio
    static let workspace = TeamsSample.relayKey
    /// A card the sample's person holds: it offers Release… and Complete.
    static let held = TeamsKey.make("card-3", on: workspace)
    static let open = TeamsKey.make("card-2", on: workspace)

    static func preview() -> TeamsPreviewState {
        // No place: nothing is open until a test opens it.
        let teams = TeamsPreviewState()
        teams.latency = .milliseconds(1)
        return teams
    }

    static func host(_ teams: TeamsPreviewState, _ store: TeamsWorkspaceReviewStore, width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        try await NeedsYouReviewFocusTests.host(TeamsWorkspaceHarnessPage(teams: teams, store: store), width: width)
    }

    static func pages(_ teams: TeamsPreviewState) -> TeamsPages { teams.pages(place: TeamsSample.relayPlace, go: { _ in }) }

    // MARK: Identity and link

    @Test func aCardIsTheSelectionsKeyOnItsOwnWorkspace() throws {
        let target = try #require(TeamsCardTarget(selection: Self.held, in: Self.workspace))
        #expect(target.id == "card-3" && target.workspace == Self.workspace && target.key == Self.held)
        // Another workspace's card, an empty ID and no card name nothing here.
        #expect(TeamsCardTarget(selection: TeamsKey.make("card-20", on: TeamsSample.infraKey), in: Self.workspace) == nil)
        #expect(TeamsCardTarget(selection: Self.workspace + "/", in: Self.workspace) == nil)
        #expect(TeamsCardTarget(selection: nil, in: Self.workspace) == nil)
    }

    @Test(arguments: ["card-3", "card 9/with slash"])
    func aCardsLinkIsTheCodecsAndReadsBack(_ id: String) throws {
        let link = try #require(TeamsCardTarget(workspace: Self.workspace, id: id).link())
        let read = try #require(CommanderLinkCodec.request(from: link))
        #expect(read.place == TeamsPlace.workspaces && read.server == Self.studio)
        guard case .workspace(let workspace, let band, let card)? = read.item else {
            Issue.record("not a workspace: \(String(describing: read.item))"); return
        }
        // The workspace's own ID, never the composite key.
        #expect(workspace == TeamsSample.relay && band == .board && card == id)
    }

    @Test func aCardsLinkOpensThatCardThroughTheRouter() throws {
        let target = TeamsCardTarget(workspace: Self.workspace, id: "card-3")
        let request = try #require(target.request)
        // The tray's own Open in Agent Commander for the same card asks for the same thing.
        #expect(request == CommanderOpenRequest(page: .card(workspace: TeamsSample.relay, card: "card-3"), server: Self.studio))
    }

    // MARK: Mode and return

    @Test func theModeIsKeptPerCard() {
        var state = TeamsWorkspaceReviewState()
        let held = TeamsCardTarget(workspace: Self.workspace, id: "card-3")
        let open = TeamsCardTarget(workspace: Self.workspace, id: "card-2")
        let elsewhere = TeamsCardTarget(workspace: TeamsSample.infraKey, id: "card-3")
        #expect(state.mode(for: held) == .aside, "a card never opened starts beside the list")
        state.setMode(.full, for: held)
        #expect(state.mode(for: held) == .full)
        #expect(state.mode(for: open) == .aside)
        #expect(state.mode(for: elsewhere) == .aside, "a card with the same ID on another board is its own")
    }

    @Test func closingNamesTheRowTheKeyboardReturnsTo() {
        var state = TeamsWorkspaceReviewState()
        let held = TeamsCardTarget(workspace: Self.workspace, id: "card-3")
        state.close(held, rows: [Self.open, Self.held])
        #expect(state.returnTo(on: Self.workspace) == NeedsYouReviewState.Return(id: Self.held, token: 1))
        // A card the board no longer lists gives the keyboard to the first card.
        state.close(held, rows: [Self.open])
        #expect(state.returnTo(on: Self.workspace) == NeedsYouReviewState.Return(id: Self.open, token: 2))
        state.close(held, rows: [])
        #expect(state.returnTo(on: Self.workspace) == nil)
        #expect(state.returnTo(on: TeamsSample.infraKey) == nil)
    }

    // MARK: What holds the card back

    @Test func onlyTheBoardShowsTheOpenCardAndAFormHoldsItBack() {
        var selection = TeamsPagesSelection()
        selection.card = Self.held
        #expect(TeamsWorkspaceReview.card(selection, in: Self.workspace)?.key == Self.held)
        #expect(TeamsWorkspaceReview.card(selection, in: TeamsSample.infraKey) == nil)
        for band in [TeamsBand.combined, .integration, .claims] {
            var other = selection
            other.band[Self.workspace] = band
            #expect(TeamsWorkspaceReview.card(other, in: Self.workspace) == nil, "\(band) shows no card")
        }
        let held: [(TeamsComposer?, TeamsConfirmation?)] = [
            (.card(workspace: Self.workspace), nil), (.editWorkspace(Self.workspace), nil),
            (.workspace(server: Self.studio), nil), (nil, .leaveWorkspace(workspace: Self.workspace)),
        ]
        for (composer, confirming) in held {
            var waiting = selection
            waiting.composer = composer
            waiting.confirming = confirming
            #expect(TeamsWorkspaceReview.card(waiting, in: Self.workspace) == nil,
                    "\(String(describing: composer)) \(String(describing: confirming)) holds the card back")
        }
        // Another board's form, and the card's own release, leave the card open.
        var elsewhere = selection
        elsewhere.composer = .card(workspace: TeamsSample.infraKey)
        #expect(TeamsWorkspaceReview.card(elsewhere, in: Self.workspace)?.key == Self.held)
        var releasing = selection
        releasing.confirming = .releaseCard(card: "card-3", workspace: Self.workspace)
        #expect(TeamsWorkspaceReview.card(releasing, in: Self.workspace)?.key == Self.held)
    }

    @Test func theCompactListKeepsTheColumnsOrder() {
        let teams = Self.preview()
        let rows = TeamsWorkspaceReview.rows(teams.content, in: Self.workspace)
        let states = rows.map(\.card.known)
        #expect(states == states.sorted { MultiplayerCard.State.allCases.firstIndex(of: $0)! < MultiplayerCard.State.allCases.firstIndex(of: $1)! })
        #expect(Set(rows.map(\.key)).count == teams.content.cards[Self.workspace]?.count)
        #expect(rows.allSatisfy { $0.key == TeamsKey.make($0.card.id, on: Self.workspace) })
    }

    // MARK: Combined view links

    @Test func aCardClaimCopiesItsCardsLink() throws {
        let claim = MultiplayerClaim(id: "cl-3", kind: "card", key: "card-3", holder: "ryan/relay-worker", expiresAt: nil)
        let link = try #require(TeamsCombinedBand.link(claim, isCard: true, in: Self.workspace))
        #expect(link == TeamsCardTarget(workspace: Self.workspace, id: "card-3").link())
        let read = try #require(CommanderLinkCodec.request(from: link))
        guard case .workspace(let workspace, let band, let card)? = read.item else { Issue.record("not a workspace"); return }
        #expect(read.server == Self.studio && workspace == TeamsSample.relay && band == .board && card == "card-3")
    }

    @Test func anyOtherClaimCopiesItsWorkspacesClaims() throws {
        let claim = MultiplayerClaim(id: "cl-1", kind: "issue", key: "#212", holder: "mira/mira-claude", expiresAt: nil)
        let link = try #require(TeamsCombinedBand.link(claim, isCard: false, in: Self.workspace))
        let read = try #require(CommanderLinkCodec.request(from: link))
        guard case .workspace(let workspace, let band, let card)? = read.item else { Issue.record("not a workspace"); return }
        #expect(read.server == Self.studio && workspace == TeamsSample.relay && band == .claims && card == nil)
        // The link opens what a press opens: Claims, by the workspace's own IDs.
        var tray = try #require(CommanderOpenRequest(page: .claim(workspace: TeamsSample.relay), server: Self.studio))
        tray.isLink = true
        #expect(read == tray)
    }

    // MARK: Keyboard

    @Test(arguments: [556.0, 1_036.0])
    func escapeClosesTheCardAndSpaceOpensTheSameCardAgain(_ width: Double) async throws {
        let teams = Self.preview(), store = TeamsWorkspaceReviewStore()
        let window = try await Self.host(teams, store, width: CGFloat(width))
        defer { window.close() }
        Self.pages(teams).send(.openCard("card-2", workspace: Self.workspace))
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was.
        #expect(window.firstResponder === window)

        try await Self.closesAndReopens(Self.open, teams: teams, store: store, window: window)
        // The card only opened and closed: nothing was claimed, released or completed.
        #expect(teams.state.selection.confirming == nil && teams.state.results.running.isEmpty)
    }

    /// Escape closes the open card; the keyboard lands on that card's own row on the board; Space
    /// there opens that card and no other.
    static func closesAndReopens(_ card: String, teams: TeamsPreviewState, store: TeamsWorkspaceReviewStore,
                                 window: NeedsYouKeyboardWindow) async throws {
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.card == nil }
        #expect(closed, "Escape closed the card through the page's own intent")
        #expect(store.state.returnTo(on: Self.workspace)?.id == card)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a card again, not on the window")

        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { teams.state.selection.card != nil }
        #expect(reopened)
        #expect(teams.state.selection.card == card, "Space opened the card the keyboard returned to")
    }

    @Test func escapeAnswersAWaitingReleaseBeforeItGoesBack() async throws {
        let teams = Self.preview(), store = TeamsWorkspaceReviewStore()
        let window = try await Self.host(teams, store, width: 1_036)
        defer { window.close() }
        let pages = Self.pages(teams)
        pages.send(.openCard("card-3", workspace: Self.workspace))
        let card = try #require(teams.content.card("card-3", in: Self.workspace))
        Self.pages(teams).send(.askReleaseCard(card, workspace: Self.workspace))
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(teams.state.selection.confirming == .releaseCard(card: "card-3", workspace: Self.workspace))

        // First Escape: Keep. The card stays open and held.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let kept = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.confirming == nil }
        #expect(kept)
        #expect(teams.state.selection.card == Self.held)
        #expect(teams.state.results.running.isEmpty, "nothing was released")

        // Second Escape: back to the board, with the keyboard on the same card; Space opens it.
        try await Self.closesAndReopens(Self.held, teams: teams, store: store, window: window)
        #expect(teams.state.selection.confirming == nil, "Escape never answers the release")
        #expect(teams.state.results.running.isEmpty, "nothing was released")
        #expect(teams.content.card("card-3", in: Self.workspace)?.known == .claimed)
    }

    @Test func theFullViewsBackClosesTheCard() async throws {
        let teams = Self.preview(), store = TeamsWorkspaceReviewStore()
        let window = try await Self.host(teams, store, width: 1_036)
        defer { window.close() }
        store.state.setMode(.full, for: TeamsCardTarget(workspace: Self.workspace, id: "card-2"))
        Self.pages(teams).send(.openCard("card-2", workspace: Self.workspace))
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.card == nil }
        #expect(closed)
        #expect(store.state.mode(for: TeamsCardTarget(workspace: Self.workspace, id: "card-2")) == .full,
                "closing keeps the card's mode for the next time it opens")
    }

    @Test func aCardTheBoardNoLongerListsStillCloses() async throws {
        let teams = Self.preview(), store = TeamsWorkspaceReviewStore()
        let window = try await Self.host(teams, store, width: 556)
        defer { window.close() }
        let first = try #require(TeamsWorkspaceReview.rows(teams.content, in: Self.workspace).first?.key)
        teams.state.selection.card = TeamsKey.make("card-gone", on: Self.workspace)
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.card == nil }
        #expect(closed)
        #expect(store.state.returnTo(on: Self.workspace)?.id == first)
    }

    @Test func aPassiveUpdateNeverMovesTheKeyboard() async throws {
        let teams = Self.preview(), store = TeamsWorkspaceReviewStore()
        let window = try await Self.host(teams, store, width: 1_036)
        defer { window.close() }
        Self.pages(teams).send(.openCard("card-3", workspace: Self.workspace))
        try await NeedsYouReviewFocusTests.settle(window)
        teams.content.now = teams.content.now.addingTimeInterval(60)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window && teams.state.selection.card == Self.held)
    }
}
