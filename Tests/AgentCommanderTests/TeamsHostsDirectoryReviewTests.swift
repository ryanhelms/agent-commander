import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Teams, Hosts and Directory: one host or one search result read in place
// (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 3), on the template Groups and Knowledge use
// (`TeamsDetailReviewTests`). The pages run against the preview's teams with a store of their own,
// hosted off screen. Nothing here touches the running app, the pasteboard or the launch's store.
//
//   1. A host's link is the codec's `teams/hosts?host=` address; a search result has no address.
//   2. Both host bands are one list for the keyboard; a reputation opens only on a listed result.
//   3. Escape closes, the keyboard goes back to the row, Space opens the same object again. On
//      Hosts the run form's own Cancel returns the keyboard too.

/// Hosts or Directory over the preview's teams, with a store of its own.
struct TeamsHostsDirectoryHarnessPage: View {
    let teams: TeamsPreviewState
    let store: TeamsDetailReviewStore
    let place: String

    var body: some View {
        let pages = teams.pages(place: place, go: { _ in })
        if place == TeamsPlace.directory {
            TeamsDirectoryPage(pages: pages, store: store, copy: { _ in })
        } else {
            TeamsHostsPage(pages: pages, store: store, copy: { _ in })
        }
    }
}

@MainActor @Suite(.serialized) struct TeamsHostsDirectoryReviewTests {
    static let studio = TeamsSample.studio

    /// The preview's teams. Directory opens with the sample search answered and nothing open.
    static func preview(_ place: String? = nil) -> TeamsPreviewState {
        let teams = TeamsPreviewState(place: place)
        teams.latency = .milliseconds(1)
        teams.state.selection.host = nil
        teams.state.selection.hit = nil
        return teams
    }

    static func host(_ teams: TeamsPreviewState, _ store: TeamsDetailReviewStore, place: String,
                     width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        try await NeedsYouReviewFocusTests.host(TeamsHostsDirectoryHarnessPage(teams: teams, store: store, place: place), width: width)
    }

    // MARK: Identity and link

    @Test func aHostsLinkIsTheCodecsAndReadsBack() throws {
        let target = TeamsDetailTarget(kind: .host, server: Self.studio, id: "host-build")
        #expect(target.place == TeamsPlace.hosts && target.noun == "host")
        let link = try #require(target.link())
        let read = try #require(CommanderLinkCodec.request(from: link))
        #expect(read.place == TeamsPlace.hosts && read.server == Self.studio)
        guard case .host(let resource)? = read.item else { Issue.record("not a host: \(String(describing: read.item))"); return }
        #expect(resource == "host-build")
    }

    // MARK: Cold, warm and unavailable host links

    static let hostLink = "agentcommander://teams/hosts?server=\(TeamsSample.studio)&host=host-build"

    @Test func aHostLinkIsKeptOnAColdStart() throws {
        let request = try #require(CommanderLinkCodec.request(from: Self.hostLink))
        #expect(CommanderOpenRequest.pageAwaits(.host(resource: "host-build")))
        // Cold: nothing lists the host yet. The link keeps it for the page to look for.
        let cold = CommanderOpenCatalog(places: [TeamsPlace.hosts]) { _, _ in false }
        #expect(request.destination(in: cold) == CommanderOpenDestination(place: TeamsPlace.hosts, server: Self.studio,
                                                                           item: .host(resource: "host-build"), isAwaited: true))
        // Where the navigation has no Hosts, nothing is kept.
        let elsewhere = CommanderOpenCatalog(places: [NetworkPlace.people]) { _, _ in false }
        #expect(request.destination(in: elsewhere).item == nil && !request.destination(in: elsewhere).isAwaited)
    }

    @Test func aTrayHostRequestIsStillCheckedAgainstTheCatalog() {
        let tray = CommanderOpenRequest(place: TeamsPlace.hosts, server: Self.studio, item: .host(resource: "host-build"))
        let cold = CommanderOpenCatalog(places: [TeamsPlace.hosts]) { _, _ in false }
        #expect(tray.destination(in: cold) == CommanderOpenDestination(place: TeamsPlace.hosts))
        let warm = CommanderOpenCatalog(places: [TeamsPlace.hosts]) { _, _ in true }
        #expect(tray.destination(in: warm) == CommanderOpenDestination(place: TeamsPlace.hosts, server: Self.studio,
                                                                        item: .host(resource: "host-build")))
    }

    @Test func showingAHostLinkSelectsItsRowAndMovesNothingElse() throws {
        let model = MultiplayerModel(client: nil, setupFailure: .launchFailed)
        let tray = model.route
        let ui = CockpitPresentationState()
        let drafts = ui.teamsPages.pages.drafts
        let request = try #require(CommanderLinkCodec.request(from: Self.hostLink))
        request.destination(in: CommanderWindowRouterTests.catalog { _, _ in false }).show(in: ui, model: model)
        #expect(ui.shellPlace == TeamsPlace.hosts)
        #expect(ui.teamsPages.pages.selection.host == TeamsKey.make("host-build", on: Self.studio))
        // A link only navigates: nothing ran, no draft changed and the tray stayed where it was.
        #expect(ui.teamsPages.pages.results.running.isEmpty && ui.teamsPages.pages.drafts == drafts && model.route == tray)
    }

    @Test func anUnlistedHostIsLookedForThenSaidToBeMissingInTheSameWords() {
        #expect(TeamsUnlistedHost.text(serverName: "Studio", isSettled: false) == "Looking for this host on Studio…")
        // While the saved servers may still arrive, an unknown server is not called missing.
        #expect(TeamsUnlistedHost.text(serverName: nil, isSettled: false) == "Looking for this host…")
        #expect(TeamsUnlistedHost.text(serverName: nil, isSettled: true).contains("Add the server under Servers"))
        let missing = TeamsUnlistedHost.text(serverName: "Studio", isSettled: true)
        #expect(missing.hasPrefix("Studio doesn’t list this host for you."))
        // The words name no owner, command or grant: only what the link held.
        let facts = TeamsDetailTarget(kind: .host, server: Self.studio, id: "host-gone").facts
        #expect(facts.map(\.value) == ["host-gone", Self.studio])
    }

    @Test func aColdHostLinkOpensTheHostOnceItsListArrives() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let row = try #require(teams.content.offeredHostRows.first)
        let listed = teams.content
        // Cold: the saved server's host list hasn't arrived.
        if let index = teams.content.servers.firstIndex(where: { $0.id == row.server }) {
            teams.content.servers[index].offeredHosts.removeAll { $0.id == row.entry.id }
        }
        let window = try await Self.host(teams, store, place: TeamsPlace.hosts, width: 1_036)
        defer { window.close() }
        teams.state.selection.host = row.id
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(teams.content.offeredHost(row.id) == nil && teams.content.host(row.id) == nil, "nothing lists it yet")
        #expect(teams.state.results.running.isEmpty, "nothing is read or run for an unlisted host")

        // The list arrives: the selection is kept, and the same key is now the listed host.
        teams.content = listed
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(teams.state.selection.host == row.id && teams.content.offeredHost(row.id) != nil)
        // The open detail's Escape closes it and returns the keyboard to that host's row.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.host == nil }
        #expect(closed && store.state.returnTo(on: TeamsPlace.hosts)?.id == row.id)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
    }

    @Test func anUnavailableHostLinkIsShownInADetailWithNoAction() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.hosts, width: 1_036)
        defer { window.close() }
        let first = try #require(TeamsHostTables.rows(lent: teams.content.hostRows, offered: teams.content.offeredHostRows).first)
        teams.state.selection.host = TeamsKey.make("host-hidden", on: Self.studio)
        try await NeedsYouReviewFocusTests.settle(window)
        // Return opens nothing and Space runs nothing: the unlisted detail has no action.
        #expect(teams.state.results.running.isEmpty)
        // Escape is the detail bar's: a detail is open for the link's key.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.host == nil }
        #expect(closed)
        // Its row never existed: the keyboard goes to the first row.
        #expect(store.state.returnTo(on: TeamsPlace.hosts)?.id == first)
    }

    @Test func aSearchResultOffersNoLink() {
        let target = TeamsDetailTarget(kind: .hit, server: Self.studio, id: "res-mira-claude")
        #expect(target.place == TeamsPlace.directory)
        #expect(target.link() == nil, "the codec declares no address for a search result")
    }

    @Test func bothHostBandsAreOneListLentFirst() {
        let content = Self.preview().content
        let rows = TeamsHostTables.rows(lent: content.hostRows, offered: content.offeredHostRows)
        #expect(rows == content.hostRows.map(\.id) + content.offeredHostRows.map(\.id))
        #expect(Set(rows).count == rows.count, "a row's ID names one host")
    }

    @Test func aReputationOpensOnlyOnAListedResult() throws {
        let found = TeamsSample.search("swift")
        let hit = try #require(found.resources.first)
        let key = TeamsKey.make(hit.id, on: Self.studio)
        #expect(TeamsDirectoryPage.subject(hit: key, found: found, on: Self.studio) == key)
        // A result of another server's search, nothing selected, or no results listed: nothing opens.
        #expect(TeamsDirectoryPage.subject(hit: TeamsKey.make(hit.id, on: "srv-other"), found: found, on: Self.studio) == nil)
        #expect(TeamsDirectoryPage.subject(hit: nil, found: found, on: Self.studio) == nil)
        #expect(TeamsDirectoryPage.subject(hit: key, found: nil, on: Self.studio) == nil)
        #expect(TeamsDirectoryPage.staleText("swift").contains("earlier search for “swift”"))
    }

    // MARK: Keyboard

    /// A host you lend, and a friend's, each in either measure.
    @Test(arguments: [true, false], [556.0, 1_036.0])
    func escapeClosesAHostAndSpaceOpensItAgain(_ lent: Bool, _ width: Double) async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.hosts, width: CGFloat(width))
        defer { window.close() }
        let key = try #require(lent ? teams.content.hostRows.first?.id : teams.content.offeredHostRows.first?.id)
        teams.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(key))
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was.
        #expect(window.firstResponder === window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.host == nil }
        #expect(closed)
        #expect(store.state.returnTo(on: TeamsPlace.hosts)?.id == key)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on the host's row again")
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { teams.state.selection.host == key }
        #expect(reopened)
        // Nothing ran, was shared or was requested.
        #expect(teams.state.results.running.isEmpty)
    }

    @Test func theRunFormsOwnCancelGivesTheKeyboardBack() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.hosts, width: 1_036)
        defer { window.close() }
        let key = try #require(teams.content.offeredHostRows.first?.id)
        teams.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(key))
        try await NeedsYouReviewFocusTests.settle(window)
        // What the live window's run form does when its Cancel is pressed.
        teams.state.hostCancelled(.hostRun(resource: key))
        let recorded = try await NeedsYouReviewFocusTests.wait(in: window) { store.state.returnTo(on: TeamsPlace.hosts)?.id == key }
        #expect(recorded)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
    }

    @Test(arguments: [556.0, 1_036.0])
    func escapeClosesAReputationAndSpaceOpensItAgain(_ width: Double) async throws {
        let teams = Self.preview(TeamsPlace.directory), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.directory, width: CGFloat(width))
        defer { window.close() }
        let hit = try #require(teams.state.search?.value?.resources.first)
        let key = TeamsKey.make(hit.id, on: Self.studio)
        teams.pages(place: TeamsPlace.directory, go: { _ in }).send(.openHit(key))
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.hit == nil }
        #expect(closed)
        #expect(store.state.returnTo(on: TeamsPlace.directory)?.id == key)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { teams.state.selection.hit == key }
        #expect(reopened)
        // The search is the one that was answered: nothing was searched, endorsed or requested.
        #expect(teams.state.search?.value?.resources.first?.id == hit.id && teams.state.results.running.isEmpty)
    }

    @Test func eachResultKeepsItsOwnMode() async throws {
        let teams = Self.preview(TeamsPlace.directory), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.directory, width: 1_036)
        defer { window.close() }
        let hits = try #require(teams.state.search?.value?.resources)
        try #require(hits.count >= 2)
        let first = TeamsDetailTarget(kind: .hit, server: Self.studio, id: hits[0].id)
        let second = TeamsDetailTarget(kind: .hit, server: Self.studio, id: hits[1].id)
        teams.pages(place: TeamsPlace.directory, go: { _ in }).send(.openHit(first.key))
        store.state.setMode(.full, for: first)
        teams.pages(place: TeamsPlace.directory, go: { _ in }).send(.openHit(second.key))
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(store.state.mode(for: first) == .full && store.state.mode(for: second) == .aside)
        #expect(teams.state.selection.hit == second.key)
    }
}
