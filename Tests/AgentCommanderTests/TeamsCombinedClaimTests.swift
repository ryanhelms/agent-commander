import Testing
@testable import AgentCommander

@MainActor @Suite struct TeamsCombinedClaimTests {
    @Test func combinedClaimsOpenTheirExactListedTargets() throws {
        let workspace = TeamsSample.relayKey
        let place = TeamsSample.relayPlace
        let content = TeamsSample.content
        let rows = content.combinedRows(in: workspace)
        let card = try #require(rows.compactMap(\.claim).first { $0.kind == MultiplayerClaim.Kind.card.rawValue })
        let issue = try #require(rows.compactMap(\.claim).first { $0.kind == MultiplayerClaim.Kind.issue.rawValue })
        let state = TeamsPagesState()
        func send(_ intent: TeamsIntent, content: TeamsPagesContent = TeamsSample.content) {
            state.send(intent, in: content, through: TeamsPageActions(), go: { _ in
                Issue.record("Combined claim opens a band inside its workspace")
            }, from: place)
        }

        send(.showBand(.combined, workspace: workspace))
        send(.openCombinedClaim(card.id, workspace: TeamsSample.infraKey))
        send(.openCombinedClaim("missing", workspace: workspace))
        #expect(state.selection.band(of: workspace) == .combined)
        #expect(state.selection.card == nil && state.selection.combinedClaim == nil)

        send(.openCombinedClaim(card.id, workspace: workspace))
        #expect(state.selection.band(of: workspace) == .board)
        #expect(state.selection.card == TeamsKey.make(card.key, on: workspace))
        #expect(state.selection.combinedClaim == nil)

        send(.showBand(.combined, workspace: workspace))
        send(.openCombinedClaim(issue.id, workspace: workspace))
        #expect(state.selection.band(of: workspace) == .claims)
        #expect(state.selection.combinedClaim == TeamsKey.make(issue.id, on: workspace))
        #expect(state.selection.confirming == nil)

        var removedCard = content
        removedCard.cards[workspace]?.removeAll { $0.id == card.key }
        send(.showBand(.combined, workspace: workspace), content: removedCard)
        send(.openCombinedClaim(card.id, workspace: workspace), content: removedCard)
        #expect(state.selection.band(of: workspace) == .claims)
        #expect(state.selection.combinedClaim == TeamsKey.make(card.id, on: workspace))
    }
}
