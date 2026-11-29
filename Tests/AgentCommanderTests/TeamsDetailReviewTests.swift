import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Teams, Groups and Knowledge: one group or item read in place
// (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 3). The pages run against the preview's
// teams (`TeamsPreviewState`), which sends every intent through the same `TeamsPagesState` the
// live window uses, and against a store of their own. Where a page is hosted, it is in a window of
// its own, off screen. Nothing here touches the running app, the pasteboard or the launch's store.
//
//   1. An object is the selection's key however it is named, and its link is the codec's. A
//      knowledge item's link names the version shown.
//   2. Beside or full is kept per object, never per version; closing names the row the keyboard
//      returns to.
//   3. A form the page draws holds the detail back; pressing the open row changes nothing, so the
//      version being read stays.
//   4. Escape and the named Back close the object and give the keyboard back to its row; Space
//      opens it again. While the install confirmation waits, Escape answers Keep first.

/// Groups or Knowledge over the preview's teams, with a store of its own.
struct TeamsDetailHarnessPage: View {
    let teams: TeamsPreviewState
    let store: TeamsDetailReviewStore
    let place: String

    var body: some View {
        let pages = teams.pages(place: place, go: { _ in })
        if place == TeamsPlace.knowledge {
            TeamsKnowledgePage(pages: pages, store: store, copy: { _ in })
        } else {
            TeamsGroupsPage(pages: pages, store: store, copy: { _ in })
        }
    }
}

@MainActor @Suite(.serialized) struct TeamsDetailReviewTests {
    static let studio = TeamsSample.studio
    static let group = TeamsKey.make("g-relay", on: studio)
    static let item = TeamsKey.make("k-1", on: studio)

    static func preview() -> TeamsPreviewState {
        // No place: nothing is open until a test opens it.
        let teams = TeamsPreviewState()
        teams.latency = .milliseconds(1)
        return teams
    }

    static func host(_ teams: TeamsPreviewState, _ store: TeamsDetailReviewStore, place: String,
                     width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        try await NeedsYouReviewFocusTests.host(TeamsDetailHarnessPage(teams: teams, store: store, place: place), width: width)
    }

    // MARK: Identity and link

    @Test func anObjectIsTheSelectionsKey() throws {
        let target = try #require(TeamsDetailTarget(kind: .group, key: Self.group))
        #expect(target.server == Self.studio && target.id == "g-relay" && target.key == Self.group)
        #expect(target.place == TeamsPlace.groups)
        #expect(TeamsDetailTarget(kind: .knowledge, key: Self.item)?.place == TeamsPlace.knowledge)
        // A key with no server or no ID names nothing.
        for key in ["g-relay", "/g-relay", "\(Self.studio)/"] {
            #expect(TeamsDetailTarget(kind: .group, key: key) == nil)
        }
    }

    @Test func aGroupsLinkIsTheCodecsAndReadsBack() throws {
        let target = TeamsDetailTarget(kind: .group, server: Self.studio, id: "g-relay")
        let link = try #require(target.link())
        let read = try #require(CommanderLinkCodec.request(from: link))
        #expect(read.place == TeamsPlace.groups && read.server == Self.studio)
        guard case .group(let id)? = read.item else { Issue.record("not a group: \(String(describing: read.item))"); return }
        #expect(id == "g-relay")
    }

    @Test(arguments: [1, 2, 3])
    func aKnowledgeLinkNamesItsVersionAndReadsBack(_ version: Int) throws {
        let target = TeamsDetailTarget(kind: .knowledge, server: Self.studio, id: "k-1")
        let link = try #require(target.link(version: version))
        #expect(link.contains("version=\(version)"))
        let read = try #require(CommanderLinkCodec.request(from: link))
        #expect(read.place == TeamsPlace.knowledge && read.server == Self.studio)
        guard case .knowledge(let id, let named)? = read.item else { Issue.record("not an item"); return }
        #expect(id == "k-1" && named == version)
    }

    @Test func theDetailsLinkNamesTheVersionAskedForOrTheOneShown() {
        // Reading the latest without naming it: the link still names the version on screen.
        #expect(TeamsKnowledgePage.linkedVersion(selected: nil, shown: 3) == 3)
        #expect(TeamsKnowledgePage.linkedVersion(selected: 2, shown: 2) == 2)
        // A named version not read yet: the link is the one that was asked for, never the latest.
        #expect(TeamsKnowledgePage.linkedVersion(selected: 9, shown: 3) == 9)
    }

    // MARK: Presentation state

    @Test func theModeIsKeptPerObjectAndNotPerVersion() {
        var state = TeamsDetailReviewState()
        let k1 = TeamsDetailTarget(kind: .knowledge, server: Self.studio, id: "k-1")
        let k2 = TeamsDetailTarget(kind: .knowledge, server: Self.studio, id: "k-2")
        let sameID = TeamsDetailTarget(kind: .group, server: Self.studio, id: "k-1")
        #expect(state.mode(for: k1) == .aside, "an object never opened starts beside the list")
        state.setMode(.full, for: k1)
        #expect(state.mode(for: k1) == .full)
        #expect(state.mode(for: k2) == .aside)
        #expect(state.mode(for: sameID) == .aside, "a group and an item with one ID are shown each in its own way")
        // The same item on another server is another object.
        #expect(state.mode(for: TeamsDetailTarget(kind: .knowledge, server: "srv-other", id: "k-1")) == .aside)
    }

    @Test func closingNamesTheRowTheKeyboardReturnsTo() {
        var state = TeamsDetailReviewState()
        let rows = ["a", "b", "c"]
        state.close(row: "b", on: TeamsPlace.groups, rows: rows)
        #expect(state.returnTo(on: TeamsPlace.groups) == NeedsYouReviewState.Return(id: "b", token: 1))
        // A row that has left gives the keyboard to the first row, with a new token.
        state.close(row: "gone", on: TeamsPlace.groups, rows: rows)
        #expect(state.returnTo(on: TeamsPlace.groups) == NeedsYouReviewState.Return(id: "a", token: 2))
        // No row at all: nowhere to return.
        state.close(row: "b", on: TeamsPlace.groups, rows: [])
        #expect(state.returnTo(on: TeamsPlace.groups) == nil)
        // Each page keeps its own.
        #expect(state.returnTo(on: TeamsPlace.knowledge) == nil)
    }

    @Test func aFormThePageDrawsHoldsTheDetailBack() {
        let open = TeamsDetailReview.subject
        #expect(open(Self.group, nil, TeamsPlace.groups) == Self.group)
        #expect(open(Self.group, .group(server: Self.studio), TeamsPlace.groups) == nil)
        #expect(open(Self.item, .knowledge(server: Self.studio), TeamsPlace.knowledge) == nil)
        // New workspace is drawn by every page's scaffold.
        #expect(open(Self.group, .workspace(server: Self.studio), TeamsPlace.groups) == nil)
        #expect(open(Self.item, .workspace(server: Self.studio), TeamsPlace.knowledge) == nil)
        // Another page's form doesn't.
        #expect(open(Self.group, .knowledge(server: Self.studio), TeamsPlace.groups) == Self.group)
        #expect(open(Self.item, .group(server: Self.studio), TeamsPlace.knowledge) == Self.item)
        #expect(open(nil, nil, TeamsPlace.groups) == nil)
    }

    @Test func pressingTheOpenRowChangesNothing() {
        #expect(!TeamsDetailReview.opens(Self.item, shown: Self.item))
        #expect(TeamsDetailReview.opens(Self.item, shown: nil))
        #expect(TeamsDetailReview.opens(TeamsKey.make("k-2", on: Self.studio), shown: Self.item))
    }

    @Test func choosingAModeKeepsTheVersionBeingRead() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.knowledge, width: 1_036)
        defer { window.close() }
        teams.state.selection = teams.state.selection.opening(knowledge: Self.item, version: 2)
        try await NeedsYouReviewFocusTests.settle(window)
        let target = try #require(TeamsDetailTarget(kind: .knowledge, key: Self.item))
        store.state.setMode(.full, for: target)
        try await NeedsYouReviewFocusTests.settle(window)
        store.state.setMode(.aside, for: target)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(teams.state.selection.knowledge == Self.item && teams.state.selection.knowledgeVersion == 2)
    }

    // MARK: Keyboard

    @Test(arguments: [TeamsPlace.groups, TeamsPlace.knowledge], [556.0, 1_036.0])
    func escapeClosesAndSpaceOpensTheSameObjectAgain(_ place: String, _ width: Double) async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: place, width: CGFloat(width))
        defer { window.close() }
        let key = place == TeamsPlace.groups ? Self.group : Self.item
        func selected() -> String? { place == TeamsPlace.groups ? teams.state.selection.group : teams.state.selection.knowledge }
        teams.pages(place: place, go: { _ in }).send(place == TeamsPlace.groups ? .openGroup(key) : .openKnowledge(key))
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was.
        #expect(window.firstResponder === window)

        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { selected() == nil }
        #expect(closed, "Escape closed the object through the page's own intent")
        #expect(store.state.returnTo(on: place)?.id == key)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")

        // The control is that object's own row: Space opens the same one again.
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { selected() == key }
        #expect(reopened)
        // The row only opens: nothing was installed, deleted or sent.
        #expect(teams.state.selection.confirming == nil && teams.state.results.running.isEmpty)
    }

    @Test func escapeAnswersAWaitingInstallBeforeItGoesBack() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.knowledge, width: 1_036)
        defer { window.close() }
        let pages = teams.pages(place: TeamsPlace.knowledge, go: { _ in })
        pages.send(.openKnowledge(Self.item))
        let item = try #require(teams.content.item(Self.item)?.item)
        teams.pages(place: TeamsPlace.knowledge, go: { _ in }).send(.askInstall(item, server: Self.studio))
        try await NeedsYouReviewFocusTests.settle(window)
        guard case .install? = teams.state.selection.confirming else { Issue.record("no install confirmation"); return }

        // First Escape: Keep. The item stays open on the same version.
        try NetworkWorkReviewTests.pressEscape(in: window)
        let kept = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.confirming == nil }
        #expect(kept)
        #expect(teams.state.selection.knowledge == Self.item && teams.state.selection.knowledgeVersion == item.version)
        #expect(teams.state.results.running.isEmpty, "nothing was installed")

        // Second Escape: back to the library.
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.knowledge == nil }
        #expect(closed)
    }

    @Test func aGroupThatLeftGivesTheKeyboardToTheFirstRow() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.groups, width: 556)
        defer { window.close() }
        let rows = teams.content.groupRows.map(\.id)
        let first = try #require(rows.first)
        let gone = TeamsKey.make("g-gone", on: Self.studio)
        teams.state.selection.group = gone
        try await NeedsYouReviewFocusTests.settle(window)
        try NetworkWorkReviewTests.pressEscape(in: window)
        let closed = try await NeedsYouReviewFocusTests.wait(in: window) { teams.state.selection.group == nil }
        #expect(closed)
        #expect(store.state.returnTo(on: TeamsPlace.groups)?.id == first)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let opened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { teams.state.selection.group == first }
        #expect(opened)
    }

    @Test func aPassiveUpdateNeverMovesTheKeyboard() async throws {
        let teams = Self.preview(), store = TeamsDetailReviewStore()
        let window = try await Self.host(teams, store, place: TeamsPlace.groups, width: 1_036)
        defer { window.close() }
        teams.pages(place: TeamsPlace.groups, go: { _ in }).send(.openGroup(Self.group))
        try await NeedsYouReviewFocusTests.settle(window)
        teams.content.now = teams.content.now.addingTimeInterval(60)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window && teams.state.selection.group == Self.group)
    }
}
