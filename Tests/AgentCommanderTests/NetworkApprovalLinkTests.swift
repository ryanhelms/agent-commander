import Foundation
import Testing
@testable import AgentCommander

// A link to one network approval (#391):
//   1. The address is read exactly: two keys, nothing else, and it is written one way.
//   2. The link keeps its approval on a cold start, where a tray request is still checked.
//   3. The window's state opens it unsettled, settles after the grace, and forgets it when the
//      route names anything else. Nothing is answered anywhere on this path.
//   4. The aside says "Looking", then "Not found", in the same words for a missing approval and
//      one that isn't this person's.

@MainActor @Suite struct NetworkApprovalLinkTests {
    static let address = "agentcommander://network/approvals?server=srv-studio&approval=ap-2"

    static func link(_ text: String) throws -> NetworkApprovalLink? { NetworkApprovalLink(url: try #require(URL(string: text))) }

    // MARK: The address

    @Test func anExactAddressIsALink() throws {
        let link = try #require(try Self.link(Self.address))
        #expect(link.server == "srv-studio" && link.approval == "ap-2")
        // The keys may come in either order, and the scheme and host in any case.
        #expect(try Self.link("AgentCommander://Network/approvals?approval=ap-2&server=srv-studio") == link)
        #expect(link.request == CommanderOpenRequest(place: NetworkPlace.approvals, server: "srv-studio", item: .approval("ap-2"), isLink: true))
        #expect(link.request.landingCrumbs == ["Network", "Approvals"])
    }

    @Test func anythingElseIsNoLink() throws {
        let others = [
            // An answer, a decision or any other key is never carried.
            Self.address + "&answer=approve", Self.address + "&approve=1", Self.address + "&token=t",
            // A repeated, missing or empty key.
            Self.address + "&approval=ap-3", "agentcommander://network/approvals?server=srv-studio",
            "agentcommander://network/approvals?approval=ap-2", "agentcommander://network/approvals?server=&approval=ap-2",
            "agentcommander://network/approvals?server=srv-studio&approval=", "agentcommander://network/approvals",
            // Another place, mode, path or scheme.
            "agentcommander://network/shared?server=srv-studio&approval=ap-2",
            "agentcommander://teams/approvals?server=srv-studio&approval=ap-2",
            "agentcommander://network/approvals/ap-2?server=srv-studio&approval=ap-2",
            "agentcommander://network/Approvals?server=srv-studio&approval=ap-2",
            "https://network/approvals?server=srv-studio&approval=ap-2",
            // User info, a port and a fragment.
            "agentcommander://user@network/approvals?server=srv-studio&approval=ap-2",
            "agentcommander://network:80/approvals?server=srv-studio&approval=ap-2",
            Self.address + "#approve",
            // An ID with a space at its end, or a control character.
            "agentcommander://network/approvals?server=srv-studio&approval=ap-2%20",
            "agentcommander://network/approvals?server=srv-studio&approval=ap%0A2"
        ]
        for other in others {
            #expect(NetworkApprovalLink(address: other) == nil, "\(other)")
        }
        // Malformed percent-encoding, read from the address as typed.
        #expect(NetworkApprovalLink(address: "agentcommander://network/approvals?server=srv-studio&approval=ap%2") == nil)
        #expect(NetworkApprovalLink(address: "agentcommander://network/approvals?server=srv-studio&approval=ap%zz") == nil)
    }

    @Test func aWrittenLinkReadsBackTheSameApproval() throws {
        for (server, approval) in [("srv-studio", "ap-2"), ("srv/home lab", "ap&2=x#y"), ("sérveur", "ap%2")] {
            let link = try #require(NetworkApprovalLink(server: server, approval: approval))
            let url = try #require(link.url)
            #expect(NetworkApprovalLink(url: url) == link, "\(url)")
        }
        #expect(try #require(NetworkApprovalLink(server: "srv-studio", approval: "ap-2")).url?.absoluteString == Self.address)
        #expect(NetworkApprovalLink(server: "", approval: "ap-2") == nil)
        #expect(NetworkApprovalLink(server: "srv-studio", approval: " ap-2") == nil)
    }

    @Test func theLastApprovalLinkInAListOpens() throws {
        let urls = try [Self.address, "agentcommander://needs-you?request=Q-018", "agentcommander://join?server=https%3A%2F%2Flab.example&code=c",
                        "agentcommander://network/approvals?server=srv-home&approval=ap-9", "agentcommander://settings"]
            .map { try #require(URL(string: $0)) }
        #expect(NetworkApprovalLink.last(in: urls) == NetworkApprovalLink(server: "srv-home", approval: "ap-9"))
        #expect(NetworkApprovalLink.last(in: [urls[1], urls[2], urls[4]]) == nil)
        // The other readers still take none of it.
        #expect(CommanderExternalLink(url: urls[0]) == nil && CommanderLink(urls[0]) == nil)
    }

    // MARK: The router

    @Test func aLinkedApprovalIsKeptOnAColdStart() throws {
        let request = try #require(try Self.link(Self.address)).request
        let places = LiveShell.places(network: CommanderWindowRouterTests.network)
        // Nothing is listed yet. The approval is kept and marked as awaited.
        let cold = CommanderOpenCatalog(places: places) { _, _ in false }
        #expect(request.destination(in: cold)
                == CommanderOpenDestination(place: NetworkPlace.approvals, server: "srv-studio", item: .approval("ap-2"), isAwaited: true))
        // The catalog is never asked about it, so a hidden approval opens exactly as a missing one.
        var asked = 0
        let counting = CommanderOpenCatalog(places: places) { _, _ in asked += 1; return true }
        #expect(request.destination(in: counting).isAwaited && asked == 0)
        // A tray request for the same approval is still checked, and dropped when unknown.
        let tray = CommanderOpenRequest(place: NetworkPlace.approvals, server: "srv-studio", item: .approval("ap-2"))
        #expect(tray.destination(in: cold) == CommanderOpenDestination(place: NetworkPlace.approvals))
        #expect(tray.destination(in: counting) == CommanderOpenDestination(place: NetworkPlace.approvals, server: "srv-studio", item: .approval("ap-2")))
    }

    @Test func onlyReviewPagesWithTheirOwnLookupAreAwaited() {
        #expect(CommanderOpenRequest.pageAwaits(.approval("ap-2")))
        // Knowledge looks for a linked item, and its version, itself (TeamsKnowledgeLinkTests).
        #expect(CommanderOpenRequest.pageAwaits(.knowledge("k-1")) && CommanderOpenRequest.pageAwaits(.knowledge("k-1", version: 2)))
        // Hand-offs looks for a linked hand-off itself (NetworkHandoffLinkTests).
        #expect(CommanderOpenRequest.pageAwaits(.handoff(request: "rq-1")))
        #expect(CommanderOpenRequest.pageAwaits(.person(handle: "fixture-sam")))
        #expect(CommanderOpenRequest.pageAwaits(.thread(request: "rq-1", title: "")))
        #expect(CommanderOpenRequest.pageAwaits(.fanout(request: "fo-1")))
        #expect(CommanderOpenRequest.pageAwaits(.audit(resource: "res-1")))
        #expect(CommanderOpenRequest.pageAwaits(.grant("g-1")))
        #expect(CommanderOpenRequest.pageAwaits(.group("g-1")))
        #expect(CommanderOpenRequest.pageAwaits(.host(resource: "res-1")))
        for item: CommanderOpenRequest.Item in [.workspace("ws-1"),
                                                .reputation(resource: "res-1"), .server,
                                                .remoteWorker(resource: "res-1"), .review(request: "rv-1")] {
            #expect(!CommanderOpenRequest.pageAwaits(item), "\(item)")
            // Marked as a link or not, it is checked against the catalog as before.
            let request = CommanderOpenRequest(place: NetworkPlace.handoffs, server: "srv-studio", item: item, isLink: true)
            let nothing = CommanderOpenCatalog(places: LiveShell.places(network: CommanderWindowRouterTests.network)) { _, _ in false }
            #expect(request.destination(in: nothing).item == nil, "\(item)")
        }
    }

    @Test func aLinkedApprovalWaitsInTheRouterForAColdWindow() throws {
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

    @Test func aLinkedApprovalOpensUnsettledThenSettles() async {
        let state = NetworkPagesLiveState()
        state.selection.access = "ax-1"
        state.selection.grant = "srv-home"
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .milliseconds(30))
        #expect(state.route == .share("srv-studio", .approval("ap-2")))
        #expect(state.linkedApproval == NetworkLinkedApproval(server: "srv-studio", approval: "ap-2"))
        // One thing in the aside, as choosing a row leaves it.
        #expect(state.selection.access == nil && state.selection.grant == nil)
        #expect(await NetworkPagesTests.eventually { state.linkedApproval?.isSettled == true })
        #expect(state.route == .share("srv-studio", .approval("ap-2")))
    }

    @Test func anotherRouteForgetsTheLinkedApproval() async throws {
        let state = NetworkPagesLiveState()
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .milliseconds(30))
        // The person chose a row: that approval was not linked.
        state.open(.share("srv-studio", .approval("ap-3")))
        #expect(state.linkedApproval == nil)
        // A newer link takes over, and the older link's grace never settles it.
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .milliseconds(20))
        state.open(linkedApproval: "ap-9", on: "srv-home", grace: .seconds(60))
        try await Task.sleep(for: .milliseconds(80))
        #expect(state.linkedApproval == NetworkLinkedApproval(server: "srv-home", approval: "ap-9"))
        state.open(.home)
        #expect(state.linkedApproval == nil)
    }

    @Test func reopeningTheSameLinkStartsItsOwnGracePeriod() async throws {
        let state = NetworkPagesLiveState()
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .milliseconds(20))
        state.open(linkedApproval: "ap-2", on: "srv-studio", grace: .seconds(60))

        try await Task.sleep(for: .milliseconds(80))

        #expect(state.linkedApproval == NetworkLinkedApproval(server: "srv-studio", approval: "ap-2"))
    }

    @Test func aDecisionChecksTheCurrentApprovalAtSendTime() {
        let now = Date(timeIntervalSince1970: 1_000)
        let server = "srv-studio"
        let shown = MultiplayerApproval(id: "ap-2", peer: "sam", resource: "worker", action: "agent.ask",
                                        expires: now.addingTimeInterval(60))
        let expired = MultiplayerApproval(id: shown.id, peer: shown.peer, resource: shown.resource,
                                           action: shown.action, expires: now)
        let other = MultiplayerApproval(id: "ap-3", peer: shown.peer, resource: shown.resource, action: shown.action)

        #expect(NetworkApprovalSendCheck.refusal(shown, on: server, listed: [other, shown], now: now, approve: true) == nil)

        let expiredResult = NetworkApprovalSendCheck.refusal(shown, on: server, listed: [expired], now: now, approve: true)
        #expect(expiredResult?.id == shown.id && expiredResult?.server == server)
        #expect(expiredResult?.reason?.contains("It expired.") == true)

        let missingResult = NetworkApprovalSendCheck.refusal(shown, on: server, listed: [other], now: now, approve: false)
        #expect(missingResult?.id == shown.id && missingResult?.server == server)
        #expect(missingResult?.reason?.contains("it is no longer yours to answer") == true)
    }

    // MARK: What the aside says

    @Test func anUnlistedLinkedApprovalLooksThenIsNotFound() {
        func made(_ linked: NetworkLinkedApproval?, serverName: String? = "studio", hasRead: Bool = true) -> NetworkUnlistedApproval {
            .make(approval: "ap-2", server: "srv-studio", linked: linked, serverName: serverName, hasRead: hasRead)
        }
        let waiting = NetworkLinkedApproval(server: "srv-studio", approval: "ap-2")
        var settled = waiting
        settled.isSettled = true

        // Looking while the grace runs, and while the network has not been read once.
        #expect(made(waiting).phase == .looking && made(waiting).stateText == "Looking")
        #expect(made(settled, hasRead: false).phase == .looking)
        #expect(made(waiting, serverName: nil, hasRead: false).text == "Looking for this approval…")
        #expect(made(waiting).text == "Looking for this approval on studio…")

        // Then not found, with the link's own IDs and nothing else.
        let missing = made(settled)
        #expect(missing.phase == .notFound && missing.stateText == "Not found" && missing.title == "Approval")
        #expect(missing.facts.map(\.value) == ["ap-2", "srv-studio"])
        #expect(missing.text.contains("studio lists no approval with this ID for you"))
        // A server that isn't saved says so and names no other server.
        let unsaved = made(settled, serverName: nil)
        #expect(unsaved.phase == .notFound && unsaved.text.hasPrefix("None of your servers is the one this link names."))

        // An approval opened from a list that then left it reads as before, with no IDs.
        let gone = made(nil)
        #expect(gone.phase == .gone && gone.stateText == nil && gone.facts.isEmpty)
        #expect(gone.text == "This request was answered or expired." && gone.title == "Request")
        // A link to another approval doesn't make this one linked.
        #expect(made(NetworkLinkedApproval(server: "srv-home", approval: "ap-2", isSettled: true)).phase == .gone)
    }
}
