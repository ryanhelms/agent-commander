import Foundation
import Testing
@testable import AgentCommander

// Directory and Shared open one resource in place (NetworkSharingReview.swift):
//   1. A target is the row's own `server/resource`, and a grant is named only on Shared.
//   2. A target's link is the codec's address for it, and reads back as the same request.
//   3. One resource is open at a time: opening another on Shared puts a waiting Revoke away, and
//      closing names the row focus returns to.
//   4. A linked resource reads as being looked for, then as not found; the sentence is the same
//      whatever the reason, and nothing is asked, shared or revoked.

@MainActor @Suite struct NetworkSharingReviewTests {
    static let server = "srv-studio"

    // MARK: Targets

    @Test func aTargetIsTheRowsOwnIDAndOnlySharedNamesAGrant() throws {
        let offer = try #require(NetworkSharingTarget(rowID: "srv-studio/res-relay", kind: .offer, grant: "gr-4"))
        #expect(offer.server == Self.server && offer.resource == "res-relay" && offer.grant == nil)
        #expect(offer.rowID == "srv-studio/res-relay" && offer.place == NetworkPlace.directory)

        let shared = try #require(NetworkSharingTarget(rowID: "srv-studio/res-relay", kind: .shared, grant: "gr-4"))
        #expect(shared.grant == "gr-4" && shared.grantKey == "srv-studio/gr-4" && shared.place == NetworkPlace.shared)
        #expect(shared.naming(grant: nil).grant == nil && shared.naming(grant: nil).copyTitle == "Copy Link to Resource")
        #expect(shared.copyTitle == "Copy Link to Grant")

        for text in ["", "res-relay", "/res-relay", "srv-studio/"] {
            #expect(NetworkSharingTarget(rowID: text, kind: .offer) == nil, "\(text)")
        }
    }

    @Test func aTargetsLinkIsTheCodecsAddressAndReadsBack() throws {
        let cases: [(NetworkSharingTarget, String)] = [
            (.init(kind: .offer, server: Self.server, resource: "res-relay"),
             "agentcommander://network/directory?server=srv-studio&resource=res-relay"),
            (.init(kind: .shared, server: Self.server, resource: "res-relay"),
             "agentcommander://network/shared?server=srv-studio&resource=res-relay"),
            (.init(kind: .shared, server: Self.server, resource: "res-relay", grant: "gr-4"),
             "agentcommander://network/shared?server=srv-studio&resource=res-relay&mark=gr-4")
        ]
        for (target, address) in cases {
            #expect(target.link == address)
            var request = try #require(target.request)
            request.isLink = true
            #expect(CommanderLinkCodec.request(from: address) == request)
        }
        // An ID a link may not carry offers no link.
        #expect(NetworkSharingTarget(kind: .offer, server: Self.server, resource: " res").link == nil)
        #expect(NetworkSharingTarget(kind: .offer, server: Self.server, resource: " res").linkHelp == nil)
    }

    @Test func aLinksHelpNamesWhereItLands() throws {
        let offer = try #require(NetworkSharingTarget(kind: .offer, server: Self.server, resource: "res-relay").linkHelp)
        #expect(offer.contains("Network › Directory"), "\(offer)")
        let grant = try #require(NetworkSharingTarget(kind: .shared, server: Self.server, resource: "r", grant: "g").linkHelp)
        #expect(grant.contains("this grant") && grant.contains("Network › Shared"), "\(grant)")
    }

    // MARK: Open, close, return

    @Test func openingAnotherSharedResourcePutsAWaitingRevokeAway() {
        var selection = NetworkPagesSelection()
        selection.openSharing(.init(kind: .shared, server: Self.server, resource: "a", grant: "g-1"))
        #expect(selection.shared == "srv-studio/a" && selection.sharedGrant == "srv-studio/g-1")
        selection.revoking = "srv-studio/g-1"
        // The same resource again keeps the Revoke that waits on it.
        selection.openSharing(.init(kind: .shared, server: Self.server, resource: "a"))
        #expect(selection.revoking == "srv-studio/g-1" && selection.sharedGrant == nil)
        selection.openSharing(.init(kind: .shared, server: Self.server, resource: "b"))
        #expect(selection.shared == "srv-studio/b" && selection.revoking == nil)
        // Directory is its own selection.
        #expect(selection.directory == nil)
    }

    @Test func closingNamesTheRowFocusReturnsToAndSendsNothing() {
        var selection = NetworkPagesSelection()
        selection.openSharing(.init(kind: .shared, server: Self.server, resource: "b", grant: "g-2"))
        selection.revoking = "srv-studio/g-2"
        selection.closeSharing(.shared, rows: ["srv-studio/a", "srv-studio/b"])
        #expect(selection.shared == nil && selection.revoking == nil && selection.sharedGrant == nil)
        #expect(selection.sharedReview.returnTo?.id == "srv-studio/b")

        // A resource no longer listed returns to the first row.
        selection.openSharing(.init(kind: .offer, server: Self.server, resource: "gone"))
        selection.closeSharing(.offer, rows: ["srv-studio/a"])
        #expect(selection.directory == nil && selection.directoryReview.returnTo?.id == "srv-studio/a")
    }

    @Test func eachResourceKeepsHowItIsShown() {
        var selection = NetworkPagesSelection()
        selection.openSharing(.init(kind: .offer, server: Self.server, resource: "a"))
        selection.setSharingMode(.full, on: .offer)
        selection.openSharing(.init(kind: .offer, server: Self.server, resource: "b"))
        #expect(selection.directoryReview.mode == .aside)
        selection.openSharing(.init(kind: .offer, server: Self.server, resource: "a"))
        #expect(selection.directoryReview.mode == .full && selection.sharedReview.mode == .aside)
    }

    // MARK: Looking, not found

    @Test func anUnlistedResourceIsLookedForThenNotFound() {
        var review = NeedsYouReviewState()
        #expect(NetworkSharingReview.subject(review, rows: [], hasLoaded: true) == nil)
        review.open("srv-studio/a")
        #expect(NetworkSharingReview.subject(review, rows: ["srv-studio/a"], hasLoaded: false) == .listed("srv-studio/a"))
        #expect(NetworkSharingReview.subject(review, rows: [], hasLoaded: false) == .unlisted("srv-studio/a", .loading))
        #expect(NetworkSharingReview.subject(review, rows: [], hasLoaded: true) == .unlisted("srv-studio/a", .missing))
        // A link that arrived before the lists stays "Looking" until its grace ends.
        review.open("srv-studio/a", settled: false)
        #expect(NetworkSharingReview.subject(review, rows: [], hasLoaded: true) == .unlisted("srv-studio/a", .loading))
    }

    @Test func theSentenceIsTheSameWhateverTheReason() {
        let target = NetworkSharingTarget(kind: .shared, server: Self.server, resource: "res", grant: "gr")
        #expect(target.statement(.missing) == target.naming(grant: nil).statement(.missing))
        #expect(target.statement(.loading).hasPrefix("Looking"))
        #expect(target.facts.map(\.value) == ["res", "gr", Self.server])
        let allData = target.facts.allSatisfy { $0.isData }
        #expect(allData)
    }

    @Test func aLinkedOfferOpensItsDetailAndMovesNothingElse() async throws {
        let model = MultiplayerModel(client: nil, setupFailure: .launchFailed)
        let tray = model.route
        let ui = CockpitPresentationState()
        // A request-access form open on another entry gives way.
        ui.networkPages.open(.share("srv-home", .requestAccess(resource: "other")))
        let request = try #require(CommanderLinkCodec.request(from: "agentcommander://network/directory?server=srv-studio&resource=res-relay"))
        request.destination(in: CommanderWindowRouterTests.catalog { _, _ in false }).show(in: ui, model: model)

        #expect(ui.shellPlace == NetworkPlace.directory)
        #expect(ui.networkPages.selection.directory == "srv-studio/res-relay")
        #expect(!ui.networkPages.selection.directoryReview.isSettled && ui.networkPages.route == .home)
        #expect(ui.networkPages.selection.grant == nil && ui.networkPages.results.running.isEmpty && model.route == tray)
    }

    @Test func aLinkedGrantIsMarkedAndNeverOpensItsRevoke() async throws {
        let model = MultiplayerModel(client: nil, setupFailure: .launchFailed)
        let ui = CockpitPresentationState()
        let request = try #require(CommanderLinkCodec.request(
            from: "agentcommander://network/shared?server=srv-studio&resource=res-relay&mark=gr-4"))
        request.destination(in: CommanderWindowRouterTests.catalog { _, _ in false }).show(in: ui, model: model)

        #expect(ui.shellPlace == NetworkPlace.shared)
        #expect(ui.networkPages.selection.shared == "srv-studio/res-relay")
        #expect(ui.networkPages.selection.sharedGrant == "srv-studio/gr-4")
        #expect(ui.networkPages.selection.revoking == nil && ui.networkPages.results.running.isEmpty)
    }

    @Test func aLinkedResourceThatIsNeverListedSettles() async throws {
        let live = NetworkPagesLiveState()
        live.open(linked: .init(kind: .shared, server: Self.server, resource: "gone"), grace: .milliseconds(30))
        #expect(!live.selection.sharedReview.isSettled)
        for _ in 0..<400 where !live.selection.sharedReview.isSettled { try await Task.sleep(for: .milliseconds(10)) }
        #expect(NetworkSharingReview.subject(live.selection.sharedReview, rows: [], hasLoaded: true)
                == .unlisted("srv-studio/gone", .missing))
    }

    @Test func aNewerLinkIsNotSettledByAnOlderLinksTimer() async throws {
        let live = NetworkPagesLiveState()
        live.open(linked: .init(kind: .offer, server: Self.server, resource: "first"), grace: .milliseconds(20))
        live.open(linked: .init(kind: .offer, server: Self.server, resource: "second"), grace: .seconds(60))
        try await Task.sleep(for: .milliseconds(200))
        #expect(live.selection.directory == "srv-studio/second" && !live.selection.directoryReview.isSettled)
    }
}
