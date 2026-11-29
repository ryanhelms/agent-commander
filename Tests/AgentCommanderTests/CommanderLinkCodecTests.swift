import Foundation
import Testing
@testable import AgentCommander

// The place-link codec (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 2):
//   1. Every destination writes one canonical address and reads it back as the same request.
//   2. Every form outside the grammar is rejected whole, and opens nothing.
//   3. A link only navigates: no destination declares a key for a credential, a permission, a
//      decision or an answer, and an address that carries one is an unknown key.
//   4. The needs-you, run, project and join addresses keep their own readers, and no reader takes
//      another's address.
//   5. A linked approval reaches its page on a cold start; any other request opens as it did.

@MainActor @Suite struct CommanderLinkCodecTests {
    static let server = "srv-studio"
    static let approval = "agentcommander://network/approvals?server=srv-studio&approval=ap-2"

    /// One request per destination, each with the keys its place declares.
    static let linked: [(address: String, request: CommanderOpenRequest)] = [
        (approval, .init(place: NetworkPlace.approvals, server: server, item: .approval("ap-2"), isLink: true)),
        ("agentcommander://network/handoffs?server=srv-studio&handoff=rq-1",
         .init(place: NetworkPlace.handoffs, server: server, item: .handoff(request: "rq-1"), isLink: true)),
        ("agentcommander://network/fanout?server=srv-studio&fanout=fo-1",
         .init(place: NetworkPlace.fanout, server: server, item: .fanout(request: "fo-1"), isLink: true)),
        ("agentcommander://network/audit?server=srv-studio&resource=res-relay",
         .init(place: NetworkPlace.audit, server: server, item: .audit(resource: "res-relay"), isLink: true)),
        ("agentcommander://teams/groups?server=srv-studio&group=g-1",
         .init(place: TeamsPlace.groups, server: server, item: .group("g-1"), isLink: true)),
        ("agentcommander://teams/workspaces?server=srv-studio&workspace=ws-1",
         .init(place: TeamsPlace.workspaces, server: server, item: .workspace("ws-1"), isLink: true)),
        ("agentcommander://teams/workspaces?server=srv-studio&workspace=ws-1&band=claims",
         .init(place: TeamsPlace.workspaces, server: server, item: .workspace("ws-1", band: .claims), isLink: true)),
        ("agentcommander://teams/workspaces?server=srv-studio&workspace=ws-1&band=board&card=card-1",
         .init(place: TeamsPlace.workspaces, server: server, item: .workspace("ws-1", band: .board, card: "card-1"), isLink: true)),
        ("agentcommander://teams/hosts?server=srv-studio&host=res-host",
         .init(place: TeamsPlace.hosts, server: server, item: .host(resource: "res-host"), isLink: true)),
        ("agentcommander://teams/knowledge?server=srv-studio&item=k-1",
         .init(place: TeamsPlace.knowledge, server: server, item: .knowledge("k-1"), isLink: true)),
        ("agentcommander://teams/knowledge?server=srv-studio&item=k-1&version=2",
         .init(place: TeamsPlace.knowledge, server: server, item: .knowledge("k-1", version: 2), isLink: true)),
        ("agentcommander://people/friends?server=srv-studio&person=mara",
         .init(place: NetworkPlace.people, server: server, item: .person(handle: "mara"), isLink: true)),
        // A thread's title is read when it opens, so its link carries none.
        ("agentcommander://network/threads?server=srv-studio&thread=rq-1",
         .init(place: NetworkPlace.threads, server: server, item: .thread(request: "rq-1", title: ""), isLink: true)),
        ("agentcommander://network/directory?server=srv-studio&resource=res-relay",
         .init(place: NetworkPlace.directory, server: server, item: .offer(resource: "res-relay"), isLink: true)),
        ("agentcommander://network/shared?server=srv-studio&resource=res-relay",
         .init(place: NetworkPlace.shared, server: server, item: .shared(resource: "res-relay"), isLink: true)),
        ("agentcommander://network/shared?server=srv-studio&resource=res-relay&mark=gr-4",
         .init(place: NetworkPlace.shared, server: server, item: .shared(resource: "res-relay", grant: "gr-4"), isLink: true))
    ]

    // MARK: Round trips

    @Test func everyDestinationWritesItsAddressAndReadsItBack() throws {
        #expect(Set(Self.linked.map(\.request.place)) == Set(CommanderLinkCodec.destinations.map(\.place)),
                "every destination has a round trip here")
        for (address, request) in Self.linked {
            let url = try #require(CommanderLinkCodec.url(for: request), "\(request) has no address")
            #expect(url.absoluteString == address)
            #expect(CommanderLinkCodec.request(from: url) == request)
            #expect(CommanderLinkCodec.request(from: address) == request)
        }
    }

    @Test func theAddressIsTheSameWhetherOrNotTheRequestCameFromALink() throws {
        var request = CommanderOpenRequest(place: NetworkPlace.approvals, server: Self.server, item: .approval("ap-2"))
        #expect(CommanderLinkCodec.url(for: request)?.absoluteString == Self.approval)
        request.isLink = true
        #expect(CommanderLinkCodec.url(for: request)?.absoluteString == Self.approval)
    }

    @Test(arguments: ["ap 2", "approval:relay/request", "café&more=50%+ok#1", "A%2FB", "a=b", "a?b", "/..//", "ü/日本"])
    func aValueIsEncodedOnceAndDecodedOnce(_ id: String) throws {
        let request = CommanderOpenRequest(place: NetworkPlace.approvals, server: id, item: .approval(id), isLink: true)
        let url = try #require(CommanderLinkCodec.url(for: request))
        // Only unreserved characters and percent triplets are written.
        let query = try #require(url.absoluteString.split(separator: "?", maxSplits: 1).last)
        #expect(query.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || "-._~%=&".contains($0)) }, "\(query)")
        #expect(CommanderLinkCodec.request(from: url) == request)
        #expect(CommanderLinkCodec.request(from: url.absoluteString) == request)
    }

    @Test func theSchemeAndTheModeAreReadInAnyCase() {
        let request = CommanderLinkCodec.request(from: "AgentCommander://NETWORK/approvals?server=srv-studio&approval=ap-2")
        #expect(request == Self.linked[0].request)
    }

    @Test func aRequestWithNoLinkableItemHasNoAddress() {
        let none: [CommanderOpenRequest] = [
            .init(place: NetworkPlace.approvals),
            .init(place: NetworkPlace.approvals, server: Self.server),
            .init(place: NetworkPlace.approvals, item: .approval("ap-2")),
            // The item is not this place's.
            .init(place: NetworkPlace.approvals, server: Self.server, item: .handoff(request: "rq-1")),
            // Items with no destination: no guess is made for them.
            .init(place: TeamsPlace.directory, server: Self.server, item: .reputation(resource: "res-relay")),
            .init(place: TeamsPlace.admin, server: Self.server, item: .server),
            .init(place: LiveShell.wall, server: Self.server, item: .remoteWorker(resource: "res-relay")),
            .init(place: LiveShell.wall, server: Self.server, item: .review(request: "rv-1")),
            .init(place: LiveShell.needsYou, item: .needsYou(request: "Q-018")),
            // The log of every resource has no item.
            .init(place: NetworkPlace.audit, server: Self.server, item: .audit(resource: "")),
            // An ID a link may not carry.
            .init(place: NetworkPlace.approvals, server: Self.server, item: .approval(" ap-2")),
            .init(place: NetworkPlace.approvals, server: "", item: .approval("ap-2"))
        ]
        for request in none { #expect(CommanderLinkCodec.url(for: request) == nil, "\(request)") }
    }

    // MARK: Rejected forms

    nonisolated static let rejected: [String] = [
        // Another scheme, or no authority.
        "https://network/approvals?server=s&approval=a",
        "agentcommander:network/approvals?server=s&approval=a",
        // An unknown mode or place.
        "agentcommander://billing/approvals?server=s&approval=a",
        "agentcommander://network/secrets?server=s&approval=a",
        "agentcommander://network/Approvals?server=s&approval=a",
        "agentcommander://network/appro%76als?server=s&approval=a",
        "agentcommander://teams/approvals?server=s&approval=a",
        "agentcommander://network?server=s&approval=a",
        "agentcommander://network/?server=s&approval=a",
        // An extra path segment.
        "agentcommander://network/approvals/?server=s&approval=a",
        "agentcommander://network/approvals/ap-2?server=s&approval=a",
        "agentcommander://network//approvals?server=s&approval=a",
        // No query, or a missing or empty required value.
        "agentcommander://network/approvals",
        "agentcommander://network/approvals?",
        "agentcommander://network/approvals?server=s",
        "agentcommander://network/approvals?approval=a",
        "agentcommander://network/approvals?server=&approval=a",
        "agentcommander://network/approvals?server=s&approval=",
        "agentcommander://network/approvals?server=s&approval",
        "agentcommander://network/approvals?server=s&approval=a&",
        "agentcommander://network/approvals?&server=s&approval=a",
        "agentcommander://network/approvals?server=s&approval=a=b",
        // A repeated key.
        "agentcommander://network/approvals?server=s&approval=a&approval=b",
        "agentcommander://network/approvals?server=s&server=t&approval=a",
        // A key the place does not declare, or no key at all.
        "agentcommander://network/approvals?server=s&approval=a&band=board",
        "agentcommander://network/approvals?server=s&approval=a&handoff=rq-1",
        "agentcommander://network/approvals?server=s&approval=a&extra=1",
        "agentcommander://network/approvals?Server=s&approval=a",
        "agentcommander://network/approvals?server=s&appro%76al=a",
        "agentcommander://network/handoffs?server=s&approval=a",
        "agentcommander://teams/groups?server=s&group=g&band=board",
        // A declared key with a value the place does not have.
        "agentcommander://teams/workspaces?server=s&workspace=w&band=nope",
        "agentcommander://teams/workspaces?server=s&workspace=w&band=Board",
        "agentcommander://teams/workspaces?server=s&band=board",
        // Malformed percent-encoding, bytes that are not text, and IDs a link may not carry.
        "agentcommander://network/approvals?server=s&approval=a%zz",
        "agentcommander://network/approvals?server=s&approval=a%2",
        "agentcommander://network/approvals?server=s&approval=a%",
        "agentcommander://network/approvals?server=s&approval=%FF",
        "agentcommander://network/approvals?server=s&approval=a%0A",
        "agentcommander://network/approvals?server=s&approval=%20a",
        "agentcommander://network/approvals?server=s&approval=a%00b",
        // User info, a port, a fragment.
        "agentcommander://user@network/approvals?server=s&approval=a",
        "agentcommander://user:password@network/approvals?server=s&approval=a",
        "agentcommander://network:9/approvals?server=s&approval=a",
        "agentcommander://network/approvals?server=s&approval=a#other",
        "agentcommander://network/approvals#other?server=s&approval=a"
    ]

    @Test(arguments: rejected)
    func anAddressOutsideTheGrammarIsRejectedWholeAndOpensNothing(_ address: String) {
        #expect(CommanderLinkCodec.request(from: address) == nil)
        // As a URL that keeps the address as written: one that is no URL never arrives; one that is
        // opens nothing.
        if let url = URL(string: address, encodingInvalidCharacters: false) {
            #expect(CommanderLinkCodec.request(from: url) == nil)
            #expect(CommanderLinkCodec.last(in: [url]) == nil)
        }
    }

    /// Foundation's lenient parser rewrites a "%" that starts no triplet as "%25" before the codec
    /// sees the address. What arrives is then a well-formed address whose ID is the literal text.
    /// It still only navigates: it names an approval nothing lists, and carries no other key.
    @Test func aPercentFoundationAlreadyRewroteIsReadAsLiteralText() throws {
        let url = try #require(URL(string: "agentcommander://network/approvals?server=s&approval=a%zz"))
        guard url.absoluteString.contains("%25") else { return }
        #expect(CommanderLinkCodec.request(from: url)
                == CommanderOpenRequest(place: NetworkPlace.approvals, server: "s", item: .approval("a%zz"), isLink: true))
    }

    @Test func anOverlongIDIsRejected() {
        let long = String(repeating: "a", count: 1_025)
        #expect(CommanderLinkCodec.request(from: "agentcommander://network/approvals?server=s&approval=\(long)") == nil)
        #expect(CommanderLinkCodec.request(from: "agentcommander://network/approvals?server=s&approval=\(long.dropLast())") != nil)
    }

    // MARK: A link only navigates

    nonisolated static let authority = ["token", "credential", "password", "secret", "key", "session", "permission", "grant", "scope",
                            "decision", "answer", "approve", "deny", "action", "account", "user", "service", "host-url"]

    @Test func noDestinationDeclaresAKeyThatCarriesAuthority() {
        let declared = Set(CommanderLinkCodec.destinations.flatMap(\.keys))
        #expect(declared.isDisjoint(with: Self.authority), "\(declared.intersection(Self.authority))")
        // What is declared: the server, each item's own ID, a workspace's band and card, and the
        // grant row a Shared link marks, a knowledge item's version and a person's handle.
        #expect(declared == ["server", "approval", "handoff", "fanout", "resource", "group", "workspace", "band", "card", "host", "item",
                             "thread", "mark", "version", "person"])
    }

    @Test(arguments: authority)
    func anAddressWithACredentialPermissionDecisionOrAnswerKeyIsRejectedAsUnknown(_ key: String) {
        for (address, _) in Self.linked {
            #expect(CommanderLinkCodec.request(from: "\(address)&\(key)=yes") == nil, "\(address)&\(key)")
        }
    }

    @Test func aLinkReadsAsAPlaceAndAnItemAndNothingElse() throws {
        // The request is the same value the tray sends for the same approval, marked as a link.
        var tray = try #require(CommanderOpenRequest(page: .approval("ap-2"), server: Self.server))
        tray.isLink = true
        #expect(CommanderLinkCodec.request(from: Self.approval) == tray)
    }

    // MARK: The other addresses

    static let run = "agentcommander://run/r-0123456789abcdef0123456789abcdef"
    static let project = "agentcommander://project/p-0123456789abcdef0123456789abcdef"
    static let needsYou = "agentcommander://needs-you?request=approval:srv-studio/ap-2"
    static let join = "agentcommander://join?server=wss://relay.example&code=ABCD"

    @Test func theOtherAddressesKeepTheirOwnReaders() throws {
        for address in [Self.run, Self.project, Self.needsYou, Self.join] {
            let url = try #require(URL(string: address))
            #expect(CommanderLinkCodec.request(from: url) == nil, "\(address) is no place link")
        }
        #expect(CommanderLink(try #require(URL(string: Self.run))) == .run("r-0123456789abcdef0123456789abcdef"))
        #expect(CommanderLink(try #require(URL(string: Self.project))) == .project("p-0123456789abcdef0123456789abcdef"))
        #expect(NeedsYouRequestLink(url: try #require(URL(string: Self.needsYou)))?.id == "approval:srv-studio/ap-2")
        let invite = try #require(URL(string: Self.join))
        #expect(CommanderExternalLink(url: invite) == .invite(invite))
    }

    @Test func noOtherReaderTakesAPlaceLink() throws {
        for (address, _) in Self.linked {
            let url = try #require(URL(string: address))
            #expect(CommanderLink(url) == nil)
            #expect(NeedsYouRequestLink(url: url) == nil)
            // Never handed to the join flow, which takes every address it is given.
            #expect(CommanderExternalLink(url: url) == nil)
            let first = CommanderExternalLink.first(in: [url])
            #expect(first.needsYou == nil && first.invite == nil)
        }
    }

    @Test func theLastPlaceLinkInAListIsTheOneOpened() throws {
        let urls = try [Self.approval, Self.run, "agentcommander://network/approvals?server=srv-studio&approval=ap-2&answer=approve",
                        Self.linked[1].address, Self.join].map { try #require(URL(string: $0)) }
        #expect(CommanderLinkCodec.last(in: urls) == Self.linked[1].request)
        #expect(CommanderLinkCodec.last(in: []) == nil)
    }

    // MARK: Where a link lands

    @Test func everyDestinationIsAPlaceTheNavigationListsUnderItsMode() {
        let places = LiveShell.places(network: CommanderWindowRouterTests.network)
        let titles = ["network": "Network", "teams": "Teams", "people": "People"]
        for (address, request) in Self.linked {
            let destination = request.destination(in: CommanderWindowRouterTests.catalog())
            // A known workspace is its own place; every other destination is the link's place.
            if case .workspace = request.item {} else { #expect(places.contains(destination.place), "\(address)") }
            let mode = address.dropFirst("agentcommander://".count).prefix { $0 != "/" }
            #expect(request.landingCrumbs.first == titles[String(mode)], "\(address) lands on \(request.landingCrumbs)")
        }
    }

    // MARK: Cold, warm and unavailable

    @Test func aLinkedApprovalKeepsItsItemBeforeAnyListIsRead() {
        let nothing = CommanderWindowRouterTests.catalog { _, _ in false }
        let linked = Self.linked[0].request
        // Cold: nothing lists it yet, and the page looks for it.
        #expect(linked.destination(in: nothing)
                == .init(place: NetworkPlace.approvals, server: Self.server, item: .approval("ap-2"), isAwaited: true))
        // Warm: the same destination, so a target that exists and one that doesn't open alike.
        #expect(linked.destination(in: CommanderWindowRouterTests.catalog()) == linked.destination(in: nothing))
        // The tray's request for the same approval is checked against the catalog, as before.
        var tray = linked
        tray.isLink = false
        #expect(tray.destination(in: nothing) == .init(place: NetworkPlace.approvals))
        #expect(tray.destination(in: CommanderWindowRouterTests.catalog())
                == .init(place: NetworkPlace.approvals, server: Self.server, item: .approval("ap-2")))
    }

    @Test func everyItemItsPageLooksForIsKeptBeforeAnyListIsRead() throws {
        let nothing = CommanderWindowRouterTests.catalog { _, _ in false }
        let awaited = Self.linked.filter { $0.request.item.map(CommanderOpenRequest.pageAwaits) == true }
        // Approvals, Hand-offs, Fan-out, Audit, Threads, Directory, Shared, People, Knowledge and Hosts each look for their item.
        #expect(Set(awaited.map(\.request.place)) == [NetworkPlace.approvals, NetworkPlace.handoffs, NetworkPlace.fanout,
                                                      NetworkPlace.audit, NetworkPlace.threads, NetworkPlace.directory,
                                                      NetworkPlace.shared, NetworkPlace.people, TeamsPlace.knowledge,
                                                      TeamsPlace.hosts])
        for (address, request) in awaited {
            let item = try #require(request.item)
            #expect(request.destination(in: nothing)
                    == .init(place: request.place, server: Self.server, item: item, isAwaited: true), "\(address)")
            #expect(request.destination(in: CommanderWindowRouterTests.catalog()) == request.destination(in: nothing), "\(address)")
        }
    }

    @Test func everyOtherLinkedItemIsCheckedAgainstTheCatalogAsATrayRequestIs() {
        let nothing = CommanderWindowRouterTests.catalog { _, _ in false }
        for (address, request) in Self.linked where request.item.map(CommanderOpenRequest.pageAwaits) != true {
            var tray = request
            tray.isLink = false
            #expect(request.destination(in: nothing) == tray.destination(in: nothing), "\(address)")
            #expect(request.destination(in: CommanderWindowRouterTests.catalog()) == tray.destination(in: CommanderWindowRouterTests.catalog()), "\(address)")
            #expect(request.destination(in: nothing).item == nil && !request.destination(in: nothing).isAwaited, "\(address)")
        }
    }

    @Test func aLinkWaitsForAClosedWindowAndIsShownOnce() {
        var presented = 0
        var shown: [CommanderOpenRequest] = []
        let router = CommanderWindowRouter(present: { presented += 1 })
        let request = Self.linked[0].request
        // Cold start: the address arrives before the window exists.
        router.open(request)
        #expect(presented == 1 && shown.isEmpty && router.waiting == request)
        let window = router.attach { shown.append($0) }
        #expect(shown == [request] && router.waiting == nil)
        // Warm: the window is there.
        router.open(request)
        #expect(presented == 2 && shown == [request, request])
        router.detach(window)
    }

    @Test func showingALinkedApprovalOpensItsReviewAndMovesNothingElse() async throws {
        let model = MultiplayerModel(client: nil, setupFailure: .launchFailed)
        let tray = model.route
        let ui = CockpitPresentationState()
        ui.networkPages.open(.share("srv-home", .approval("ap-9")))
        let destination = Self.linked[0].request.destination(in: CommanderWindowRouterTests.catalog { _, _ in false })
        destination.show(in: ui, model: model)

        let key = NetworkApprovalReview.id("ap-2", on: Self.server)
        #expect(ui.shellPlace == NetworkPlace.approvals)
        #expect(ui.networkPages.selection.approvalReview.selectedID == key)
        // It is being looked for, and an approval the route held gives way to it.
        #expect(!ui.networkPages.selection.approvalReview.isSettled && ui.networkPages.route == .home)
        // Nothing is answered, no grant sheet is opened, and the tray stays where it was.
        #expect(ui.networkPages.selection.grant == nil && ui.networkPages.results.running.isEmpty && model.route == tray)
    }

    @Test func aLinkedApprovalThatIsNeverListedSettlesAsNotFound() async throws {
        let ui = CockpitPresentationState()
        ui.openApproval(linked: "gone", on: Self.server, grace: .milliseconds(30))
        let key = NetworkApprovalReview.id("gone", on: Self.server)
        var review = ui.networkPages.selection.approvalReview
        #expect(review.subject(in: NeedsYouInbox(items: []), detail: nil, now: Date())?.phase == .loading)
        for _ in 0..<400 where !ui.networkPages.selection.approvalReview.isSettled { try await Task.sleep(for: .milliseconds(10)) }
        review = ui.networkPages.selection.approvalReview
        #expect(review.selectedID == key && review.subject(in: NeedsYouInbox(items: []), detail: nil, now: Date())?.phase == .missing)
    }

    @Test func aNewerLinkIsNotSettledByAnOlderLinksTimer() async throws {
        let ui = CockpitPresentationState()
        ui.openApproval(linked: "first", on: Self.server, grace: .milliseconds(20))
        ui.openApproval(linked: "second", on: Self.server, grace: .seconds(60))
        try await Task.sleep(for: .milliseconds(200))
        let review = ui.networkPages.selection.approvalReview
        #expect(review.selectedID == NetworkApprovalReview.id("second", on: Self.server) && !review.isSettled)
    }
}
