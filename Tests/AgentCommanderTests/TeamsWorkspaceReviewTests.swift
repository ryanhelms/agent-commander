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

/// A workspace page as the live window builds it: the network model's content and its own hosts.
struct TeamsLiveHarnessPage: View {
    let place: String
    let model: MultiplayerModel
    let live: TeamsPagesLiveState
    let store: TeamsWorkspaceReviewStore

    var body: some View {
        let actions = live.actions(model, share: { _, _ in }, requestAccess: { _, _ in })
        TeamsWorkspacePage(place: place,
                           pages: live.pages.pages(live.content(model), place: place, through: actions, go: { _ in },
                                                   host: live.host(model, place: place)),
                           store: store, copy: { _ in })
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

    /// The live window's card is the network model's own host (`MultiplayerCardHost`), not the
    /// preview's inspector. Its Release… is found by accessibility and clicked with the mouse, and
    /// Escape is a key event: the first answers Keep, the second goes back, Space reopens.
    @Test(arguments: [556.0, 1_036.0])
    func escapeAnswersAHostedReleaseBeforeItGoesBack(_ width: Double) async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("teams-hosted-release-\(Int(width))")
        defer { model.close() }
        let home = MultiplayerRemoteTests.home
        let key = TeamsKey.make("ws-relay", on: home), place = TeamsPlace.workspace("ws-relay", on: home)
        let held = TeamsKey.make("card-2", on: key)
        let live = TeamsPagesLiveState(), store = TeamsWorkspaceReviewStore()
        await live.read(place: place, model: model)
        let window = try await NeedsYouReviewFocusTests.host(TeamsLiveHarnessPage(place: place, model: model, live: live, store: store),
                                                             width: CGFloat(width))
        defer { window.close() }
        live.pages.selection.band[key] = .board
        live.pages.selection.card = held
        let shown = try await NeedsYouReviewFocusTests.wait(in: window) { Self.button("Release…", in: window) != nil }
        #expect(shown, "the hosted card offers Release… on a card you hold")

        // The card's aside slides in from the trailing edge: Release… is clicked where it comes to rest.
        #expect(try await Self.clickWhenSettled("Release…", in: window))
        let asked = try await NeedsYouReviewFocusTests.wait(in: window) { Self.button("Keep card", in: window) != nil }
        #expect(asked, "the inline confirmation is drawn")
        #expect(live.pages.selection.confirming == .releaseCard(card: "card-2", workspace: key),
                "the page knows a release waits, so its Escape answers it")
        // A mode chosen meanwhile keeps it waiting. The Board offers Beside at every width
        // (`PageAsideWidth.room`), so both sizes go Beside → Full → Beside. Each bar is waited for:
        // the redrawn card is not in the accessibility tree the moment the mode changes.
        let target = TeamsCardTarget(workspace: key, id: "card-2")
        #expect(store.state.mode(for: target) == .aside, "the card opened beside the board")
        let found = try #require(live.content(model).workspace(key))
        let back = "Back to \(found.workspace.name.multiplayerDisplay)"
        let close = "Close the details (Esc)"
        store.state.setMode(.full, for: target)
        let full = try await NeedsYouReviewFocusTests.wait(in: window) {
            Self.button(back, in: window) != nil && Self.button("Keep card", in: window) != nil
        }
        #expect(full, "Full shows \(back) and the waiting confirmation")
        #expect(live.pages.selection.confirming == .releaseCard(card: "card-2", workspace: key), "Full left the release waiting")
        store.state.setMode(.aside, for: target)
        let beside = try await NeedsYouReviewFocusTests.wait(in: window) {
            Self.button(close, in: window) != nil && Self.button("Keep card", in: window) != nil
        }
        #expect(beside, "Beside shows \(close) and the waiting confirmation")
        #expect(live.pages.selection.confirming == .releaseCard(card: "card-2", workspace: key), "the mode left the release waiting")
        #expect(live.content(model).card("card-2", in: key)?.known == .claimed, "no Release was submitted")

        // First Escape: Keep. The card stays open and held.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let kept = try await NeedsYouReviewFocusTests.wait(in: window) { Self.button("Keep card", in: window) == nil }
        #expect(kept, "Escape put the confirmation away")
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(live.pages.selection.card == held, "the first Escape left the card open")
        #expect(live.pages.selection.confirming == nil)
        #expect(Self.button("Release…", in: window) != nil, "the card is still held")

        // Second Escape: back to the board, with the keyboard on the same card; Space opens it.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { live.pages.selection.card == nil }
        #expect(closed)
        #expect(store.state.returnTo(on: key)?.id == held, "closing named the card's row for the keyboard")
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a card again, not on the window")
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { live.pages.selection.card != nil }
        #expect(reopened && live.pages.selection.card == held, "Space opened the card the keyboard returned to")
        #expect(live.content(model).card("card-2", in: key)?.known == .claimed, "nothing was released")
    }

    /// The first enabled button the window's accessibility tree names `label`.
    /// SwiftUI builds its accessibility tree once an assistive client asks, as Codex's QA does.
    static func button(_ label: String, in window: NSWindow) -> NSObject? {
        guard let host = window.contentView else { return nil }
        (NSApp as NSObject).perform(NSSelectorFromString("accessibilitySetValue:forAttribute:"), with: true as NSNumber,
                                    with: "AXEnhancedUserInterface" as NSString)
        _ = host.accessibilityChildren()
        var nodes: [MultiplayerAXNode] = []
        MultiplayerAX.tree(host, into: &nodes)
        return nodes.first { $0.role == NSAccessibility.Role.button.rawValue && $0.label == label }?.object
    }

    /// Clicks the button named `label` once it has come to rest inside the window: the same frame on
    /// two looks a frame-time apart, and its middle within the window's content. A page aside
    /// slides in from the trailing edge, so a frame read as the button first appears is where it
    /// was mid-slide, not where a person would click it. False when it never settled.
    static func clickWhenSettled(_ label: String, in window: NSWindow, upTo deadline: Duration = .seconds(10)) async throws -> Bool {
        func frame() -> NSRect? {
            (button(label, in: window)?.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue
        }
        // Accessibility may report where the slide ends before the drawing gets there, and a click
        // is hit-tested against the drawing: the slide (`standard`) finishes first.
        try await NeedsYouReviewFocusTests.settle(window)
        func inWindow(_ rect: NSRect) -> Bool {
            guard let content = window.contentView else { return false }
            let point = content.convert(window.convertPoint(fromScreen: NSPoint(x: rect.midX, y: rect.midY)), from: nil)
            return content.bounds.insetBy(dx: 1, dy: 1).contains(point)
        }
        let clock = ContinuousClock()
        let end = clock.now.advanced(by: deadline)
        var last: NSRect?
        var askedToScroll = false
        while clock.now < end {
            window.contentView?.layoutSubtreeIfNeeded()
            let now = frame()
            if let now, !now.isEmpty, now == last {
                if inWindow(now), let element = button(label, in: window) { return try click(element, in: window) }
                // Below the fold of the aside's detail, which scrolls on its own: brought into view
                // as VoiceOver and a person's scroll would, then clicked where it lands.
                let scroll = NSSelectorFromString("accessibilityPerformAction:")
                if !askedToScroll, let element = button(label, in: window), element.responds(to: scroll) {
                    askedToScroll = true
                    _ = element.perform(scroll, with: "AXScrollToVisible" as NSString)
                    try await NeedsYouReviewFocusTests.settle(window)
                    last = nil
                    continue
                }
            }
            last = now
            try await Task.sleep(for: .milliseconds(60))
        }
        // Still out of reach: the button's own accessible press, the same action a click runs.
        print("clickWhenSettled: \(label) never came to rest inside the window; pressed through accessibility instead of clicked")
        guard let element = button(label, in: window) as? NSAccessibilityProtocol else { return false }
        return element.accessibilityPerformPress()
    }

    /// Clicks an element where it is drawn: a mouse down and up at the middle of its frame, sent to
    /// the window as AppKit delivers a person's click.
    static func click(_ element: NSObject, in window: NSWindow) throws -> Bool {
        guard let frame = (element.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue, !frame.isEmpty else { return false }
        let point = window.convertPoint(fromScreen: NSPoint(x: frame.midX, y: frame.midY))
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let event = try #require(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                        windowNumber: window.windowNumber, context: nil, eventNumber: 0,
                                                        clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            window.sendEvent(event)
        }
        return true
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
