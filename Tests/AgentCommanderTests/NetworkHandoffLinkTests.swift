import Foundation
import Testing
@testable import AgentCommander

// A link to one hand-off you sent (#391):
//   1. The address is read exactly: two keys, nothing else, and it is written one way.
//   2. The link keeps its hand-off on a cold start, where a tray request is still checked.
//   3. The window's state opens it unsettled, settles after the grace, and forgets it when the
//      route names anything else. Only the route moves: nothing is checked, applied or sent.
//   4. The review says "Looking", then "Not found", in the same words for a missing hand-off and
//      one that isn't this person's, with no action.
//   5. Closing the review names the exact row the keyboard returns to, and keeps each row's mode.

@MainActor @Suite struct NetworkHandoffLinkTests {
    static let address = "agentcommander://network/handoffs?server=srv-studio&handoff=ho-1"

    static func link(_ text: String) throws -> NetworkHandoffLink? { NetworkHandoffLink(url: try #require(URL(string: text))) }

    // MARK: The address

    @Test func anExactAddressIsALink() throws {
        let link = try #require(try Self.link(Self.address))
        #expect(link.server == "srv-studio" && link.handoff == "ho-1")
        // The keys may come in either order, and the scheme and host in any case.
        #expect(try Self.link("AgentCommander://Network/handoffs?handoff=ho-1&server=srv-studio") == link)
        #expect(link.request == CommanderOpenRequest(place: NetworkPlace.handoffs, server: "srv-studio", item: .handoff(request: "ho-1"), isLink: true))
        #expect(link.request.landingCrumbs == ["Network", "Hand-offs"])
    }

    @Test func anythingElseIsNoLink() throws {
        let others = [
            // An action, an artifact, a checkout or any other key is never carried.
            Self.address + "&apply=0", Self.address + "&result=1", Self.address + "&path=%2Ftmp", Self.address + "&token=t",
            // A repeated, missing or empty key.
            Self.address + "&handoff=ho-2", "agentcommander://network/handoffs?server=srv-studio",
            "agentcommander://network/handoffs?handoff=ho-1", "agentcommander://network/handoffs?server=&handoff=ho-1",
            "agentcommander://network/handoffs?server=srv-studio&handoff=", "agentcommander://network/handoffs",
            // Another place, mode, path or scheme. An approval's key names no hand-off.
            "agentcommander://network/approvals?server=srv-studio&handoff=ho-1",
            "agentcommander://network/handoffs?server=srv-studio&approval=ho-1",
            "agentcommander://teams/handoffs?server=srv-studio&handoff=ho-1",
            "agentcommander://network/handoffs/ho-1?server=srv-studio&handoff=ho-1",
            "agentcommander://network/Handoffs?server=srv-studio&handoff=ho-1",
            "https://network/handoffs?server=srv-studio&handoff=ho-1",
            // User info, a port and a fragment.
            "agentcommander://user@network/handoffs?server=srv-studio&handoff=ho-1",
            "agentcommander://network:80/handoffs?server=srv-studio&handoff=ho-1",
            Self.address + "#apply",
            // An ID with a space at its end, or a control character.
            "agentcommander://network/handoffs?server=srv-studio&handoff=ho-1%20",
            "agentcommander://network/handoffs?server=srv-studio&handoff=ho%0A1"
        ]
        for other in others {
            #expect(NetworkHandoffLink(address: other) == nil, "\(other)")
        }
        // Malformed percent-encoding, read from the address as typed.
        #expect(NetworkHandoffLink(address: "agentcommander://network/handoffs?server=srv-studio&handoff=ho%2") == nil)
        #expect(NetworkHandoffLink(address: "agentcommander://network/handoffs?server=srv-studio&handoff=ho%zz") == nil)
        // The other readers take none of it.
        let url = try #require(URL(string: Self.address))
        #expect(NetworkApprovalLink(url: url) == nil && CommanderExternalLink(url: url) == nil && CommanderLink(url) == nil)
    }

    @Test func aWrittenLinkReadsBackTheSameHandoff() throws {
        for (server, handoff) in [("srv-studio", "ho-1"), ("srv/home lab", "ho&1=x#y"), ("sérveur", "ho%2")] {
            let link = try #require(NetworkHandoffLink(server: server, handoff: handoff))
            let url = try #require(link.url)
            #expect(NetworkHandoffLink(url: url) == link, "\(url)")
        }
        #expect(try #require(NetworkHandoffLink(server: "srv-studio", handoff: "ho-1")).url?.absoluteString == Self.address)
        #expect(NetworkHandoffLink(server: "", handoff: "ho-1") == nil)
        #expect(NetworkHandoffLink(server: "srv-studio", handoff: " ho-1") == nil)
    }

    @Test func thePluginOpensTheLastNetworkLinkInAList() throws {
        let approval = "agentcommander://network/approvals?server=srv-home&approval=ap-9"
        let urls = try [Self.address, "agentcommander://needs-you?request=Q-018", approval, "agentcommander://settings"]
            .map { try #require(URL(string: $0)) }
        let handoff = try #require(try Self.link(Self.address)).request
        // Launch Services may deliver several addresses: the last Network link is the one shown.
        #expect(NetworkSystemPlugin.request(in: urls) == NetworkApprovalLink(server: "srv-home", approval: "ap-9")?.request)
        #expect(NetworkSystemPlugin.request(in: [urls[2], urls[0]]) == handoff)
        #expect(NetworkSystemPlugin.request(in: [urls[0], urls[1], urls[3]]) == handoff)
        // An address neither link names opens nothing.
        #expect(NetworkSystemPlugin.request(in: [urls[1], urls[3]]) == nil)
    }

    // MARK: The router

    @Test func aLinkedHandoffIsKeptOnAColdStart() throws {
        let request = try #require(try Self.link(Self.address)).request
        let places = LiveShell.places(network: CommanderWindowRouterTests.network)
        // Nothing is listed yet. The hand-off is kept and marked as awaited.
        let cold = CommanderOpenCatalog(places: places) { _, _ in false }
        #expect(request.destination(in: cold)
                == CommanderOpenDestination(place: NetworkPlace.handoffs, server: "srv-studio", item: .handoff(request: "ho-1"), isAwaited: true))
        // The catalog is never asked about it, so a hand-off someone else sent opens exactly as a missing one.
        var asked = 0
        let counting = CommanderOpenCatalog(places: places) { _, _ in asked += 1; return true }
        #expect(request.destination(in: counting).isAwaited && asked == 0)
        // A tray request for the same hand-off is still checked, and dropped when unknown.
        let tray = CommanderOpenRequest(place: NetworkPlace.handoffs, server: "srv-studio", item: .handoff(request: "ho-1"))
        #expect(tray.destination(in: cold) == CommanderOpenDestination(place: NetworkPlace.handoffs))
        #expect(tray.destination(in: counting)
                == CommanderOpenDestination(place: NetworkPlace.handoffs, server: "srv-studio", item: .handoff(request: "ho-1")))
        #expect(tray == CommanderOpenRequest(page: .handoffDetail(request: "ho-1"), server: "srv-studio"))
    }

    @Test func aLinkedHandoffWaitsInTheRouterForAColdWindow() throws {
        var presented = 0
        var shown: [CommanderOpenRequest] = []
        let router = CommanderWindowRouter(present: { presented += 1 })
        let request = try #require(try Self.link(Self.address)).request
        router.open(request)
        #expect(presented == 1 && shown.isEmpty && router.waiting == request)
        router.attach { shown.append($0) }
        #expect(shown == [request] && router.waiting == nil)
    }

    // MARK: The window's state

    @Test func aLinkedHandoffOpensUnsettledThenSettles() async {
        let state = NetworkPagesLiveState()
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .milliseconds(30))
        // Only the route moved. No confirmation is open and nothing waits to be applied or posted.
        #expect(state.route == .share("srv-studio", .handoffDetail(request: "ho-1")))
        #expect(state.linkedHandoff == NetworkLinkedHandoff(server: "srv-studio", handoff: "ho-1"))
        #expect(state.selection.apply == nil && !state.confirmingPost && state.linkedApproval == nil)
        #expect(await NetworkPagesTests.eventually { state.linkedHandoff?.isSettled == true })
        #expect(state.route == .share("srv-studio", .handoffDetail(request: "ho-1")))
    }

    @Test func anotherRouteForgetsTheLinkedHandoff() async throws {
        let state = NetworkPagesLiveState()
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .milliseconds(30))
        // The person chose a row: that hand-off was not linked.
        state.open(.share("srv-studio", .handoffDetail(request: "ho-2")))
        #expect(state.linkedHandoff == nil)
        // A newer link takes over, and the older link's grace never settles it.
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .milliseconds(20))
        state.open(linkedHandoff: "ho-9", on: "srv-home", grace: .seconds(60))
        try await Task.sleep(for: .milliseconds(80))
        #expect(state.linkedHandoff == NetworkLinkedHandoff(server: "srv-home", handoff: "ho-9"))
        // An approval link is another route: each link forgets the other's target.
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .seconds(60))
        #expect(state.linkedHandoff == nil && state.linkedApproval != nil)
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .seconds(60))
        #expect(state.linkedApproval == nil)
        state.open(.home)
        #expect(state.linkedHandoff == nil)
    }

    @Test func reopeningTheSameLinkStartsItsOwnGracePeriod() async throws {
        let state = NetworkPagesLiveState()
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .milliseconds(20))
        state.open(linkedHandoff: "ho-1", on: "srv-studio", grace: .seconds(60))

        try await Task.sleep(for: .milliseconds(80))

        #expect(state.linkedHandoff == NetworkLinkedHandoff(server: "srv-studio", handoff: "ho-1"))
    }

    // MARK: What the review says

    @Test func anUnlistedLinkedHandoffLooksThenIsNotFound() {
        func made(_ linked: NetworkLinkedHandoff?, serverName: String? = "studio", hasRead: Bool = true) -> NetworkUnlistedHandoff {
            .make(handoff: "ho-1", server: "srv-studio", linked: linked, serverName: serverName, hasRead: hasRead)
        }
        let waiting = NetworkLinkedHandoff(server: "srv-studio", handoff: "ho-1")
        var settled = waiting
        settled.isSettled = true

        // Looking while the grace runs, and while the network has not been read once.
        #expect(made(waiting).phase == .looking && made(waiting).stateText == "Looking")
        #expect(made(settled, hasRead: false).phase == .looking)
        #expect(made(waiting, serverName: nil, hasRead: false).text == "Looking for this hand-off…")
        #expect(made(waiting).text == "Looking for this hand-off on studio…")

        // Then not found, with the link's own IDs and nothing else.
        let missing = made(settled)
        #expect(missing.phase == .notFound && missing.stateText == "Not found")
        #expect(missing.facts.map(\.label) == ["Hand-off", "Server"] && missing.facts.map(\.value) == ["ho-1", "srv-studio"])
        #expect(missing.text.contains("studio lists no hand-off with this ID for you"))
        // A server that isn't saved says so and names no other server.
        let unsaved = made(settled, serverName: nil)
        #expect(unsaved.phase == .notFound && unsaved.text.hasPrefix("None of your servers is the one this link names."))

        // A hand-off opened from the table that then left it reads as before, with no IDs.
        let gone = made(nil)
        #expect(gone.phase == .gone && gone.stateText == nil && gone.facts.isEmpty)
        #expect(gone.text == "Commander can’t find this request any more.")
        // A link to the same ID on another server doesn't make this one linked.
        #expect(made(NetworkLinkedHandoff(server: "srv-home", handoff: "ho-1", isSettled: true)).phase == .gone)
    }

    @Test func theSentListIsTheOnlyPlaceALinkedHandoffIsRead() {
        // The fixture lists ho-1 as a hand-off this person sent on the studio server.
        let content = NetworkPreviewState(place: NetworkPlace.handoffs).content
        let rows = content.workRows
        #expect(rows.contains { $0.kind == .handoff && $0.id == "\(NetworkSample.studio)/ho-1" })
        // The same ID on a server that doesn't list it names no row: nothing of it can be shown.
        #expect(!rows.contains { $0.kind == .handoff && $0.server != NetworkSample.studio && $0.request == "ho-1" })
        #expect(content.linkedHandoff == nil)
    }

    // MARK: Beside, Full and the way back

    @Test func closingTheReviewNamesItsOwnRowAndKeepsEachMode() {
        var selection = NetworkPagesSelection()
        let row = "srv-studio/ho-1", other = "srv-studio/ho-2"
        // Never opened: beside the table.
        #expect(selection.handoffReview.mode(for: row) == .aside)
        selection.handoffReview.setMode(.full, for: row)
        #expect(selection.handoffReview.mode(for: row) == .full && selection.handoffReview.mode(for: other) == .aside)
        // The Approvals review keeps its own modes.
        #expect(selection.approvalReview.mode(for: row) == .aside)

        // Close, the named Back and Escape all end here: the exact row, with a new token each time.
        selection.handoffReview.close(row)
        let first = selection.handoffReview.returnTo
        #expect(first?.id == row)
        selection.handoffReview.close(row)
        #expect(selection.handoffReview.returnTo?.id == row && selection.handoffReview.returnTo?.token != first?.token)
        #expect(selection.approvalReview.returnTo == nil)
        // The mode outlives the close, for the next time this row opens.
        #expect(selection.handoffReview.mode(for: row) == .full)

        // In a window too narrow for both, the full view shows whatever was chosen.
        #expect(NeedsYouReviewLayout.shown(.aside, width: 700) == .full && NeedsYouReviewLayout.shown(.aside, width: 1280) == .aside)
    }
}
