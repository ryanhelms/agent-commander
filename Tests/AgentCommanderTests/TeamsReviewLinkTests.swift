import Foundation
import Testing
@testable import AgentCommander

@MainActor struct TeamsReviewLinkTests {
    @Test(arguments: TeamsReviewLink.Subject.allCases)
    func exactTeamReviewRoundTripsWithoutActions(_ subject: TeamsReviewLink.Subject) throws {
        let id = "item/a%20b"
        let link = try #require(TeamsReviewLink(subject: subject, server: "relay-1", id: id))
        let address = try #require(link.url)
        #expect(address.absoluteString == "agentcommander://teams/\(subject.rawValue)s?server=relay-1&\(subject.rawValue)=item%2Fa%2520b")
        #expect(TeamsReviewLink(address: address.absoluteString) == link)
        #expect(TeamsSystemPlugin.request(in: [address]) == link.request)
        let empty = CommanderOpenCatalog(places: [subject.place], has: { _, _ in false })
        #expect(link.request.destination(in: empty) == CommanderOpenDestination(
            place: subject.place, server: "relay-1", item: link.request.item, isAwaited: true))
        for suffix in ["&command=run", "&confirm=yes", "&token=x", "#fragment", "&" + subject.rawValue + "=other"] {
            #expect(TeamsReviewLink(address: address.absoluteString + suffix) == nil)
        }
    }

    @Test func pendingLinksBindOnlyToTheNamedRelaysViewerAndDoNotArmActions() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("teams-review-links")
        defer { model.close() }
        let live = TeamsPagesLiveState()
        let state = live.pages
        let server = MultiplayerRemoteTests.home
        let viewer = try #require(model.threadViewer(on: server))

        state.selectReview(.group, id: "grp-relay", on: server, linked: true)
        let group = try #require(state.selection.group)
        let generation = try #require(state.selection.linkedReview?.generation)
        #expect(!state.selection.canShowReview(.group, key: group, in: live.content(model)))
        state.bindReviewViewer(viewer, generation: generation)
        await model.share.teams.readGroupsForReview(on: server)
        #expect(state.selection.canShowReview(.group, key: group, in: live.content(model)))
        #expect(state.selection.confirming == nil)

        state.drafts.hostRun = MultiplayerHostRunDraft(command: "previous command")
        state.selectReview(.host, id: "res-3", on: server, linked: true)
        let host = try #require(state.selection.host)
        #expect(state.selection.group == nil)
        #expect(state.selection.confirming == nil)
        #expect(!state.drafts.hostRun.canSend)
        state.bindReviewViewer(viewer, generation: generation)
        #expect(state.selection.linkedReview?.viewer == nil)
        state.bindReviewViewer(viewer, generation: try #require(state.selection.linkedReview?.generation))
        #expect(state.selection.canShowReview(.host, key: host, in: live.content(model)))

        var changed = live.content(model)
        let relay = try #require(changed.servers.firstIndex { $0.id == server })
        changed.servers[relay].reviewViewer = NetworkThreadViewer(session: viewer.session, handle: "replacement")
        #expect(!state.selection.canShowReview(.host, key: host, in: changed))
        state.left(TeamsPlace.hosts)
        #expect(state.selection.host == nil && state.selection.linkedReview == nil)
    }
}
