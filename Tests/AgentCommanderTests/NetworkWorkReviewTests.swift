import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Network, Hand-offs, Threads, Audit and Fan-out: one item read in place
// (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 3). The pages are run against the preview's
// network (`NetworkPreviewState`), which sends every intent through the same
// `NetworkPagesActions` the live page uses, and against a store of their own. Where a page is
// hosted, it is in a window of its own, off screen. Nothing here touches the running app, the
// pasteboard, user defaults or the launch's store.
//
//   1. An item is the same target whether a window request, the route or a row names it, and its
//      link is the codec's.
//   2. Beside or full is kept per item; closing names the row the keyboard returns to.
//   3. A linked item reads as looked for on a cold start, opens when the network lists it, and
//      reads as not found, with the link's own values and nothing else, when it never does.
//   4. The window's route stays the one selection: a link opens through the page's own open, and
//      an unlisted target is never read.
//   5. Closing returns the keyboard to the row, Space opens the same item again, and a passive
//      update never moves the keyboard.

/// One of the four pages over the preview's network, with a store of its own.
struct NetworkWorkHarnessPage: View {
    let state: NetworkPreviewState
    let store: NetworkWorkReviewStore
    let place: String

    var body: some View {
        let pages = state.pages(go: { _ in })
        switch place {
        case NetworkPlace.threads: NetworkThreadsPage(pages: pages, store: store, copy: { _ in })
        case NetworkPlace.audit: NetworkAuditPage(pages: pages, store: store, copy: { _ in })
        case NetworkPlace.fanout: NetworkFanoutPage(pages: pages, store: store, copy: { _ in })
        default: NetworkHandoffsPage(pages: pages, store: store, copy: { _ in })
        }
    }
}

@MainActor @Suite(.serialized) struct NetworkWorkReviewTests {
    static let studio = NetworkSample.studio
    static let handoff = NetworkWorkTarget(kind: .handoff, server: studio, id: "ho-1")

    /// One target of each kind the sample network lists, with the item a window request names it by.
    static let listed: [(target: NetworkWorkTarget, item: CommanderOpenRequest.Item)] = [
        (NetworkWorkTarget(kind: .handoff, server: studio, id: "ho-1"), .handoff(request: "ho-1")),
        (NetworkWorkTarget(kind: .review, server: studio, id: "rv-1"), .review(request: "rv-1")),
        (NetworkWorkTarget(kind: .thread, server: studio, id: "ho-2"), .thread(request: "ho-2", title: "")),
        (NetworkWorkTarget(kind: .fanout, server: studio, id: "fo-1"), .fanout(request: "fo-1")),
        (NetworkWorkTarget(kind: .audit, server: studio, id: "res-relay"), .audit(resource: "res-relay"))
    ]

    static func preview() -> NetworkPreviewState {
        let state = NetworkPreviewState()
        state.latency = .milliseconds(1)
        return state
    }

    static func host(_ state: NetworkPreviewState, _ store: NetworkWorkReviewStore, place: String,
                     width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        try await NeedsYouReviewFocusTests.host(NetworkWorkHarnessPage(state: state, store: store, place: place), width: width)
    }

    // MARK: Identity and link

    @Test func anItemIsOneTargetHoweverItIsNamed() {
        for (target, item) in Self.listed {
            #expect(NetworkWorkTarget(item: item, server: Self.studio) == target)
            #expect(target.request.server == Self.studio && target.request.item != nil)
        }
        // The route names the same targets.
        #expect(NetworkWorkTarget(page: .handoffDetail(request: "ho-1"), server: Self.studio) == Self.handoff)
        #expect(NetworkWorkTarget(page: .review(request: "rv-1"), server: Self.studio)?.kind == .review)
        #expect(NetworkWorkTarget(page: .thread(request: "ho-2", title: "Port the lease tests"), server: Self.studio)?.kind == .thread)
        #expect(NetworkWorkTarget(page: .compare(request: "fo-1"), server: Self.studio)?.kind == .fanout)
        #expect(NetworkWorkTarget(page: .audit(resource: "res-relay"), server: Self.studio)?.kind == .audit)
        // A list, a composer and the log of every resource are no item.
        for page in [MultiplayerSharePage.handoffs, .fanout, .audit(resource: ""), .approval("ap-2")] {
            #expect(NetworkWorkTarget(page: page, server: Self.studio) == nil)
        }
        #expect(NetworkWorkTarget(item: .audit(resource: ""), server: Self.studio) == nil)
        #expect(NetworkWorkTarget(item: .approval("ap-2"), server: Self.studio) == nil)
    }

    @Test func aRowNamesTheTargetItsPageOpens() throws {
        let content = NetworkSample.content
        let review = try #require(content.workRows.first { $0.kind == .review })
        let sent = try #require(content.workRows.first { $0.kind == .handoff })
        #expect(NetworkWorkTarget(row: review, on: NetworkPlace.handoffs).kind == .review)
        #expect(NetworkWorkTarget(row: sent, on: NetworkPlace.handoffs).kind == .handoff)
        // Threads lists every kind as a thread, and Fan-out as a fan-out.
        #expect(content.threadRows.allSatisfy { NetworkWorkTarget(row: $0, on: NetworkPlace.threads).kind == .thread })
        #expect(content.fanoutRows.allSatisfy { NetworkWorkTarget(row: $0, on: NetworkPlace.fanout).kind == .fanout })
        // A hand-off and its thread share a request and are kept apart.
        #expect(NetworkWorkTarget(row: sent, on: NetworkPlace.handoffs).key != NetworkWorkTarget(row: sent, on: NetworkPlace.threads).key)
    }

    @Test func aLinkIsTheCodecsAndCarriesOnlyTheServerAndTheItem() throws {
        #expect(Self.handoff.link == "agentcommander://network/handoffs?server=srv-studio&handoff=ho-1")
        #expect(NetworkWorkTarget(kind: .fanout, server: Self.studio, id: "fo-1").link
                == "agentcommander://network/fanout?server=srv-studio&fanout=fo-1")
        #expect(NetworkWorkTarget(kind: .audit, server: Self.studio, id: "res-relay").link
                == "agentcommander://network/audit?server=srv-studio&resource=res-relay")
        // A thread is named by its request alone; the page reads the title from its row.
        #expect(NetworkWorkTarget(kind: .thread, server: Self.studio, id: "ho-2").link
                == "agentcommander://network/threads?server=srv-studio&thread=ho-2")
    }

    @Test func everyLinkThePagesOfferReadsBackAsTheSameTarget() throws {
        let awkward = NetworkWorkTarget(kind: .handoff, server: "srv/one two", id: "ho 1&answer=approve")
        for target in Self.listed.map(\.target) + [awkward] {
            // A kind the codec has no address for offers no link, and so nothing to read back.
            guard let link = target.link else { continue }
            let request = try #require(CommanderLinkCodec.request(from: link))
            #expect(request.isLink && request.place == target.request.place)
            let item = try #require(request.item), server = try #require(request.server)
            #expect(NetworkWorkTarget(item: item, server: server) == target)
        }
        // The four kinds the plan's grammar names always have a link. A review opens on the wall,
        // as the wall's own review row opens it, and has none of its own here.
        for kind in [NetworkWorkTarget.Kind.handoff, .thread, .fanout, .audit] {
            #expect(NetworkWorkTarget(kind: kind, server: Self.studio, id: "x-1").link != nil)
        }
        // An ID a link may not carry offers none.
        #expect(NetworkWorkTarget(kind: .handoff, server: Self.studio, id: " ho-1").link == nil)
    }

    @Test func theNetworkListsWhatTheSignedInPersonCanSee() {
        let content = NetworkSample.content
        for target in Self.listed.map(\.target) { #expect(content.lists(target), "\(target.key)") }
        for kind in [NetworkWorkTarget.Kind.handoff, .review, .thread, .fanout, .audit] {
            #expect(!content.lists(NetworkWorkTarget(kind: kind, server: Self.studio, id: "nope")))
            #expect(!content.lists(NetworkWorkTarget(kind: kind, server: "srv-left", id: "ho-1")))
        }
        // A resource of a server whose session is not online has no log to read.
        #expect(!content.lists(NetworkWorkTarget(kind: .audit, server: NetworkSample.harbor, id: "res-relay")))
        // Another server's hand-off is not this server's.
        #expect(!content.lists(NetworkWorkTarget(kind: .handoff, server: NetworkSample.lab, id: "ho-1")))
    }

    // MARK: Presentation

    @Test func theModeIsKeptPerItem() {
        var review = NetworkWorkReviewState()
        let other = NetworkWorkTarget(kind: .handoff, server: Self.studio, id: "ho-2")
        let thread = NetworkWorkTarget(kind: .thread, server: Self.studio, id: "ho-1")
        #expect(review.mode(for: Self.handoff) == .aside)
        review.setMode(.full, for: Self.handoff)
        #expect(review.mode(for: Self.handoff) == .full && review.mode(for: other) == .aside && review.mode(for: thread) == .aside)
        review.setMode(.aside, for: Self.handoff)
        #expect(review.mode(for: Self.handoff) == .aside)
    }

    @Test func closingNamesTheRowTheKeyboardReturnsTo() {
        let rows = ["srv-studio/ho-2", "srv-studio/ho-1", "srv-studio/rv-1"]
        var review = NetworkWorkReviewState()
        review.close(row: rows[1], on: NetworkPlace.handoffs, rows: rows)
        #expect(review.returnTo(on: NetworkPlace.handoffs) == NeedsYouReviewState.Return(id: rows[1], token: 1))
        // The row left while its item was read: the first row takes the keyboard.
        review.close(row: "srv-studio/gone", on: NetworkPlace.handoffs, rows: rows)
        #expect(review.returnTo(on: NetworkPlace.handoffs) == NeedsYouReviewState.Return(id: rows[0], token: 2))
        // An item nothing lists returns to the first row too, and an empty list to none.
        review.close(row: nil, on: NetworkPlace.handoffs, rows: rows)
        #expect(review.returnTo(on: NetworkPlace.handoffs)?.id == rows[0])
        review.close(row: nil, on: NetworkPlace.handoffs, rows: [])
        #expect(review.returnTo(on: NetworkPlace.handoffs) == nil)
        // Each place returns to its own row.
        #expect(review.returnTo(on: NetworkPlace.threads) == nil)
    }

    // MARK: Cold, warm and unavailable

    @Test(arguments: [NetworkWorkTarget.Kind.handoff, .review, .thread, .fanout, .audit])
    func aLinkedItemIsLookedForThenOpenedOrNotFound(_ kind: NetworkWorkTarget.Kind) {
        let target = NetworkWorkTarget(kind: kind, server: Self.studio, id: "x-9")
        let place = target.place
        var review = NetworkWorkReviewState()
        func subject(listed: Bool, loaded: Bool, routed: NetworkWorkTarget? = nil) -> NetworkWorkSubject? {
            review.subject(on: place, routed: routed, hasLoaded: loaded) { _ in listed }
        }
        #expect(subject(listed: false, loaded: true) == nil)

        // Cold: the link arrives before the network is read.
        review.await(target)
        #expect(subject(listed: false, loaded: false) == .unlisted(target, .loading))
        // The network was read, and its lists may still arrive.
        #expect(subject(listed: false, loaded: true) == .unlisted(target, .loading))
        #expect(review.adoptable(on: place, routed: nil) { _ in false } == nil)
        // Unavailable: nothing lists it once they have had time to.
        review.settle(target)
        #expect(subject(listed: false, loaded: true) == .unlisted(target, .missing))
        // A network not read yet is never "not found".
        #expect(subject(listed: false, loaded: false) == .unlisted(target, .loading))

        // Warm, or listed later: the page can open it, and it is never read as missing meanwhile.
        #expect(review.adoptable(on: place, routed: nil) { _ in true } == target)
        #expect(subject(listed: true, loaded: true) == .unlisted(target, .loading))
        // The route is on it: it is the open item.
        #expect(subject(listed: true, loaded: true, routed: target) == .listed(target))
        #expect(review.adoptable(on: place, routed: target) { _ in true } == nil)
        review.adopt(on: place)
        #expect(review.awaited(on: place) == nil && subject(listed: true, loaded: true) == nil)
    }

    @Test func anUnavailableItemSaysOnlyWhatTheLinkSaid() {
        let target = NetworkWorkTarget(kind: .handoff, server: "srv-left", id: "ho-77")
        #expect(target.facts.map(\.value) == ["ho-77", "srv-left"])
        // One that never existed, one that is gone and one this person may not see read the same.
        let words = target.statement(.missing)
        #expect(!words.contains("ho-77") && !words.contains("srv-left"))
        #expect(target.statement(.loading) != words && target.statement(.gone) != words)
        // The state word is the page's own, not Needs you's word for a request.
        #expect(target.stateTitle(.gone) == "No longer listed")
        #expect(target.stateTitle(.missing) == "Not found" && target.stateTitle(.loading) == "Looking")
    }

    @Test func aLinkFromOutsideIsKeptForThePageToLookFor() {
        // The router keeps a linked work item whatever the catalog lists, and hands it to the store.
        for (target, item) in Self.listed where target.kind != .review {
            #expect(CommanderOpenRequest.pageAwaits(item), "\(target.key)")
        }
        // A review lands on the wall and is checked, and the log of every resource is the place itself.
        #expect(!CommanderOpenRequest.pageAwaits(.review(request: "rv-1")))
        #expect(!CommanderOpenRequest.pageAwaits(.audit(resource: "")))
    }

    @Test func aRoutedItemThatLeftSaysSoAndALinkedOneComesFirst() {
        var review = NetworkWorkReviewState()
        let place = NetworkPlace.handoffs
        #expect(review.subject(on: place, routed: Self.handoff, hasLoaded: true) { _ in false } == .unlisted(Self.handoff, .gone))
        #expect(review.subject(on: place, routed: Self.handoff, hasLoaded: false) { _ in false } == .unlisted(Self.handoff, .loading))
        // A thread opened from a fan-out answer reads itself, whatever the list holds.
        let thread = NetworkWorkTarget(kind: .thread, server: Self.studio, id: "fo-1-a")
        #expect(review.subject(on: NetworkPlace.threads, routed: thread, hasLoaded: true, routedAlwaysShows: true) { _ in false } == .listed(thread))
        // An item of another page is not this page's.
        #expect(review.subject(on: place, routed: thread, hasLoaded: true) { _ in true } == nil)
        // A link asks for another hand-off while one is open: the link's is shown.
        let linked = NetworkWorkTarget(kind: .handoff, server: Self.studio, id: "ho-2")
        review.await(linked)
        #expect(review.subject(on: place, routed: Self.handoff, hasLoaded: true) { _ in true } == .unlisted(linked, .loading))
        #expect(review.adoptable(on: place, routed: Self.handoff) { _ in true } == linked)
        // A newer link replaces one still waiting.
        review.await(Self.handoff)
        #expect(review.awaited(on: place)?.target == Self.handoff)
    }

    @Test func theStoreWaitsForALinkedItemAndTakesNoOtherPagesItem() async throws {
        let store = NetworkWorkReviewStore()
        #expect(!store.open(linked: .approval("ap-2"), on: Self.studio))
        #expect(!store.open(linked: .audit(resource: ""), on: Self.studio))
        #expect(store.state == NetworkWorkReviewState())
        #expect(store.open(linked: .handoff(request: "ho-9"), on: Self.studio, grace: .milliseconds(40)))
        let target = NetworkWorkTarget(kind: .handoff, server: Self.studio, id: "ho-9")
        #expect(store.state.awaited(on: NetworkPlace.handoffs) == .init(target: target, isSettled: false))
        // Wait for the grace to run out rather than for a fixed time, which load can outlast.
        let settled = await NetworkPagesTests.eventually { store.state.awaited(on: NetworkPlace.handoffs)?.isSettled == true }
        #expect(settled)
    }

    // MARK: The pages, hosted

    @Test(arguments: [NetworkPlace.handoffs, NetworkPlace.threads, NetworkPlace.fanout])
    func aLinkedItemTheNetworkListsOpensThroughThePagesOwnRoute(_ place: String) async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: place, width: 1_036)
        defer { window.close() }
        #expect(state.content.route == .home)
        let (item, route): (CommanderOpenRequest.Item, MultiplayerTrayRoute) = switch place {
        case NetworkPlace.threads:
            // The link names the thread by its request alone; the page reads the title from its row.
            (.thread(request: "ho-2", title: ""), .share(Self.studio, .thread(request: "ho-2", title: "Port the lease tests to the fake clock")))
        case NetworkPlace.fanout: (.fanout(request: "fo-2"), .share(Self.studio, .compare(request: "fo-2")))
        default: (.handoff(request: "ho-2"), .share(Self.studio, .handoffDetail(request: "ho-2")))
        }
        #expect(store.open(linked: item, on: Self.studio))
        let opened = try await NeedsYouReviewFocusTests.wait(in: window) { state.content.route == route }
        #expect(opened, "the page put its own route on the linked item")
        let adopted = try await NeedsYouReviewFocusTests.wait(in: window) { store.state.awaited(on: place) == nil }
        #expect(adopted)
        // Opening it sent and applied nothing, and left the keyboard where it was.
        #expect(state.results.running.isEmpty && state.selection.apply == nil)
        #expect(window.firstResponder === window)
    }

    @Test func aLinkedReviewOpensOnHandOffs() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.handoffs, width: 1_036)
        defer { window.close() }
        #expect(store.open(linked: .review(request: "rv-1"), on: Self.studio))
        let opened = try await NeedsYouReviewFocusTests.wait(in: window) { state.content.route == .share(Self.studio, .review(request: "rv-1")) }
        #expect(opened)
    }

    @Test(arguments: [NetworkPlace.handoffs, NetworkPlace.threads, NetworkPlace.fanout, NetworkPlace.audit])
    func aLinkedItemNothingListsOpensNothingAndStaysNamed(_ place: String) async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: place, width: 1_036)
        defer { window.close() }
        let item: CommanderOpenRequest.Item = switch place {
        case NetworkPlace.threads: .thread(request: "gone", title: "")
        case NetworkPlace.fanout: .fanout(request: "gone")
        case NetworkPlace.audit: .audit(resource: "gone")
        default: .handoff(request: "gone")
        }
        #expect(store.open(linked: item, on: Self.studio, grace: .milliseconds(60)))
        let settled = try await NeedsYouReviewFocusTests.wait(in: window) { store.state.awaited(on: place)?.isSettled == true }
        #expect(settled)
        try await NeedsYouReviewFocusTests.settle(window)
        // Nothing was opened or read for it, and the page still says what was asked for.
        #expect(state.content.route == .home)
        let target = try #require(NetworkWorkTarget(item: item, server: Self.studio))
        #expect(store.state.subject(on: place, routed: nil, hasLoaded: true, isListed: state.content.lists) == .unlisted(target, .missing))
        // The same on a server the person has left.
        #expect(store.open(linked: item, on: "srv-left", grace: .milliseconds(60)))
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(state.content.route == .home)
    }

    @Test func aLinkToAnAuditedResourceNarrowsTheLogToIt() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.audit, width: 1_036)
        defer { window.close() }
        #expect(store.open(linked: .audit(resource: "res-relay"), on: Self.studio))
        let opened = try await NeedsYouReviewFocusTests.wait(in: window) { state.content.route == .share(Self.studio, .audit(resource: "res-relay")) }
        #expect(opened)
        let adopted = try await NeedsYouReviewFocusTests.wait(in: window) { store.state.awaited(on: NetworkPlace.audit) == nil }
        #expect(adopted)
    }

    @Test(arguments: [556.0, 1_036.0])
    func closingAnItemGivesTheKeyboardBackToItsRow(_ width: Double) async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.handoffs, width: CGFloat(width))
        defer { window.close() }
        #expect(window.firstResponder === window)
        let rows = state.content.workRows.map(\.id)
        let row = "\(Self.studio)/ho-1", route = MultiplayerTrayRoute.share(Self.studio, .handoffDetail(request: "ho-1"))
        #expect(rows.contains(row))

        state.open(route)
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was.
        #expect(window.firstResponder === window)

        // What the bar's Back, its close and Escape do.
        store.state.close(row: row, on: NetworkPlace.handoffs, rows: rows)
        state.open(.home)
        #expect(store.state.returnTo(on: NetworkPlace.handoffs)?.id == row)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        // The control is that hand-off's own row: Space opens the same hand-off again.
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { state.content.route == route }
        #expect(reopened)
        // The row only opens: nothing was applied or sent.
        #expect(state.results.running.isEmpty && state.selection.apply == nil && state.content.workRows.map(\.id) == rows)
    }

    /// Presses Escape as a key equivalent, as the window does for a `cancelAction` shortcut.
    static func pressEscape(in window: NSWindow) throws {
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                  windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                                  charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
        if !window.performKeyEquivalent(with: event) { window.sendEvent(event) }
    }

    @Test(arguments: [556.0, 1_036.0])
    func escapeClosesTheItemAndGivesTheKeyboardBackToItsRow(_ width: Double) async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.handoffs, width: CGFloat(width))
        defer { window.close() }
        let row = "\(Self.studio)/ho-1", route = MultiplayerTrayRoute.share(Self.studio, .handoffDetail(request: "ho-1"))
        state.open(route)
        try await NeedsYouReviewFocusTests.settle(window)
        try Self.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { state.content.route != route }
        #expect(closed, "Escape closed the hand-off through the page's own close")
        #expect(store.state.returnTo(on: NetworkPlace.handoffs)?.id == row)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { state.content.route == route }
        #expect(reopened)
    }

    @Test func closingALinkedNoteLeavesTheOpenItemAsItWas() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.handoffs, width: 1_036)
        defer { window.close() }
        let route = MultiplayerTrayRoute.share(Self.studio, .handoffDetail(request: "ho-1"))
        state.open(route)
        #expect(store.open(linked: .handoff(request: "gone"), on: Self.studio, grace: .milliseconds(40)))
        try await NeedsYouReviewFocusTests.settle(window)
        try Self.pressEscape(in: window)
        let dismissed = try await NeedsYouReviewFocusTests.wait(in: window) { store.state.awaited(on: NetworkPlace.handoffs) == nil }
        #expect(dismissed)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(state.content.route == route, "the hand-off that was open stays open")
    }

    @Test func anItemThatLeftGivesTheKeyboardToTheFirstRow() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.fanout, width: 556)
        defer { window.close() }
        let rows = state.content.fanoutRows
        let first = try #require(rows.first)
        state.open(.share(Self.studio, .compare(request: "gone")))
        try await NeedsYouReviewFocusTests.settle(window)
        store.state.close(row: nil, on: NetworkPlace.fanout, rows: rows.map(\.id))
        state.open(.home)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let opened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) {
            state.content.route == .share(first.server, .compare(request: first.request))
        }
        #expect(opened)
    }

    @Test func aPassiveUpdateNeverMovesTheKeyboard() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.handoffs, width: 1_036)
        defer { window.close() }
        // A hand-off leaves the list and the clock moves while nothing is open.
        state.content.servers[0].handoffs.removeFirst()
        state.content.now = state.content.now.addingTimeInterval(60)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window)
        // The same while an item is open beside the list.
        state.open(.share(Self.studio, .review(request: "rv-1")))
        try await NeedsYouReviewFocusTests.settle(window)
        state.content.servers[0].handoffs.removeFirst()
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window && state.content.route == .share(Self.studio, .review(request: "rv-1")))
    }

    @Test func theFanOutComposerIsAFormOnThePageAndNoItem() async throws {
        let state = Self.preview(), store = NetworkWorkReviewStore()
        let window = try await Self.host(state, store, place: NetworkPlace.fanout, width: 1_036)
        defer { window.close() }
        state.open(.share(Self.studio, .fanout))
        // A link that arrives while the form is open waits: the draft is not put away.
        #expect(store.open(linked: .fanout(request: "fo-1"), on: Self.studio))
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(state.content.route == .share(Self.studio, .fanout))
        #expect(store.state.awaited(on: NetworkPlace.fanout)?.target.id == "fo-1")
        // Once the form closes the linked fan-out opens.
        state.open(.home)
        let opened = try await NeedsYouReviewFocusTests.wait(in: window) { state.content.route == .share(Self.studio, .compare(request: "fo-1")) }
        #expect(opened)
    }
}
