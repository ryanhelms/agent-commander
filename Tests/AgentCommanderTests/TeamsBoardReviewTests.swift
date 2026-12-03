import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private struct TeamsBoardReviewHarness: View {
    let teams: TeamsPreviewState

    var body: some View {
        TeamsWorkspacePage(place: TeamsSample.relayPlace, pages: teams.pages(place: TeamsSample.relayPlace, go: { _ in }))
    }
}

@MainActor @Suite struct TeamsBoardReviewTests {
    private let workspace = TeamsSample.relayKey

    @Test func onlyTheNamedBoardShowsTheExactCard() throws {
        let target = TeamsBoardReviewTarget(workspace: workspace, id: "card/with/slash")
        var selection = TeamsPagesSelection()
        selection.card = target.key
        #expect(TeamsBoardReviewTarget.opened(selection, in: workspace) == target)
        #expect(TeamsBoardReviewTarget.opened(selection, in: TeamsSample.infraKey) == nil)
        #expect(TeamsBoardReviewTarget.opened(selection, in: TeamsKey.make(TeamsSample.relay, on: TeamsSample.lab)) == nil)
        selection.composer = .card(workspace: TeamsSample.infraKey)
        #expect(TeamsBoardReviewTarget.opened(selection, in: workspace) == target)
        selection.composer = .card(workspace: workspace)
        #expect(TeamsBoardReviewTarget.opened(selection, in: workspace) == nil)
        selection.composer = nil
        selection.band[workspace] = .combined
        #expect(TeamsBoardReviewTarget.opened(selection, in: workspace) == nil)
    }

    @Test func modeAndExplicitReturnBelongToTheCardAndBoard() throws {
        let teams = TeamsPreviewState()
        let pages = teams.pages(go: { _ in })
        let card = TeamsBoardReviewTarget(workspace: workspace, id: "card-3")
        let other = TeamsBoardReviewTarget(workspace: workspace, id: "card-2")
        let elsewhere = TeamsBoardReviewTarget(workspace: TeamsSample.infraKey, id: card.id)
        pages.send(.openCard(card.id, workspace: workspace))
        pages.send(.showCardReview(.full, target: card))
        pages.send(.closeCardReview(elsewhere))
        #expect(teams.state.selection.card == card.key)
        #expect(teams.state.selection.cardReviews[workspace]?.mode(for: card.key) == .full)
        #expect(teams.state.selection.cardReviews[workspace]?.mode(for: other.key) == .aside)
        #expect(teams.state.selection.cardReviews[elsewhere.workspace] == nil)
        #expect(teams.state.selection.cardReviews[workspace]?.returnTo == nil)

        pages.send(.closeCardReview(card))
        #expect(teams.state.selection.card == nil)
        #expect(teams.state.selection.cardReviews[workspace]?.returnTo?.id == card.key)

        let missing = TeamsBoardReviewTarget(workspace: workspace, id: "gone")
        pages.send(.openCard(missing.id, workspace: workspace))
        #expect(teams.state.selection.cardReviews[workspace]?.returnTo?.id == card.key)
        pages.send(.closeCardReview(missing))
        #expect(teams.state.selection.cardReviews[workspace]?.returnTo?.id == TeamsKey.make("card-1", on: workspace))
        #expect(teams.state.results.running.isEmpty)
    }

    @Test func cancellingReleaseKeepsTheCardAndDraft() throws {
        let teams = TeamsPreviewState()
        let pages = teams.pages(go: { _ in })
        let target = TeamsBoardReviewTarget(workspace: workspace, id: "card-3")
        let card = try #require(teams.content.card(target.id, in: workspace))
        pages.send(.openCard(target.id, workspace: workspace))
        teams.state.drafts.cardResult = "Local result draft"
        pages.send(.askReleaseCard(card, workspace: workspace))
        pages.send(.openCard(target.id, workspace: workspace))
        pages.send(.showCardReview(.full, target: target))
        #expect(teams.state.selection.confirming == .releaseCard(card: target.id, workspace: workspace))
        pages.send(.closeCardReview(target))
        #expect(teams.state.selection.confirming == nil)
        #expect(teams.state.selection.card == target.key)
        #expect(teams.state.drafts.cardResult == "Local result draft")
        #expect(teams.state.results.running.isEmpty)
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [556.0, 1_036.0])
    func boardEscapeKeepsReleaseThenReturnsToTheExactCard(_ width: Double) async throws {
        let teams = TeamsPreviewState()
        let window = try await Self.host(TeamsBoardReviewHarness(teams: teams), width: CGFloat(width))
        defer { window.close() }
        let workspace = TeamsSample.relayKey
        let card = try #require(teams.content.card("card-3", in: workspace))
        let cardKey = TeamsKey.make(card.id, on: workspace)
        func send(_ intent: TeamsIntent) { teams.pages(go: { _ in }).send(intent) }
        send(.openCard(card.id, workspace: workspace))
        send(.askReleaseCard(card, workspace: workspace))
        try await Self.settle(window)
        #expect(window.firstResponder === window)
        try Self.pressEscape(in: window)
        let kept = try await Self.wait(in: window, upTo: .seconds(5)) { teams.state.selection.confirming == nil }
        #expect(kept)
        #expect(teams.state.selection.card == cardKey)
        #expect(teams.state.results.running.isEmpty)

        try await Self.settle(window)
        try Self.pressEscape(in: window)
        let returned = try await Self.wait(in: window, upTo: .seconds(5)) {
            teams.state.selection.card == nil && window.firstResponder !== window
        }
        #expect(returned)
        #expect(teams.state.selection.cardReviews[workspace]?.returnTo?.id == cardKey)
        try Self.pressSpace(in: window)
        let reopened = try await Self.wait(in: window, upTo: .seconds(5)) { teams.state.selection.card == cardKey }
        #expect(reopened)
        #expect(teams.content.card(card.id, in: workspace)?.known == .claimed)
    }
}

private let boardReviewRenderDirectory = ProcessInfo.processInfo.environment["TEAMS_BOARD_REVIEW_RENDER_DIR"]

extension TeamsBoardReviewTests {
    @Test(.enabled(if: boardReviewRenderDirectory != nil))
    func renderBoardReview() async throws {
        let folder = URL(fileURLWithPath: try #require(boardReviewRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let teams = TeamsPreviewState()
        teams.pages(go: { _ in }).send(.openCard("card-3", workspace: workspace))
        for width in [720.0, 1_036.0] {
            try await ShellRenderTests.write(TeamsBoardReviewHarness(teams: teams), "teams-board-review-\(Int(width))",
                                             theme: .console, to: folder, size: CGSize(width: width, height: 620))
        }
    }
}
