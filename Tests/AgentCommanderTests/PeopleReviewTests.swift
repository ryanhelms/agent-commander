import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// People opens one friend in place (PeoplePage.swift), on the review template:
//   1. The window's selection stays the one selection: a person opens only when no form outranks
//      them, and a person nothing lists is still opened, as Looking then Not found.
//   2. Each person keeps how they are shown, by server and handle, for this launch.
//   3. Closing names the row focus returns to: theirs, or the first friend once they are gone.
//   4. A person's link is the codec's address, reads back as the same request, and the router's
//      selection opens that person in the mode chosen for them.
//   5. The page fits the window beside the list and as a full view, and in a narrow window.

@MainActor @Suite struct PeopleReviewTests {
    static let server = "srv-studio"

    private static func person(_ handle: String = "jonah") throws -> MultiplayerContactEntry {
        try #require(NetworkSample.content.people.flatMap(\.people).first { $0.handle == handle })
    }

    // MARK: Subject

    @Test func onlyAPersonWithNoFormOpenIsOpened() throws {
        let people = NetworkSample.content.people
        let key = PeopleSelection.key(try Self.person())
        var selection = NetworkPagesSelection()
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == nil)

        selection.friend = key
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == .listed(key))
        // The grant sheet and the profile editor are the page's inspector: the page shows.
        #expect(PeopleReview.subject(selection, people: people, hasProfile: true) == nil)
        selection.grant = Self.server
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == nil)
        // Closing the sheet shows the same person again.
        selection.grant = nil
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == .listed(key))

        // A friend request stays the page's inspector.
        let request = try #require(NetworkSample.content.friendRequests.first)
        selection.friend = request.id
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == nil)

        // A person nothing lists is opened, to say so.
        let gone = PeopleSelection.key(handle: "nobody", on: Self.server)
        selection.friend = gone
        #expect(PeopleReview.subject(selection, people: people, hasProfile: false) == .unlisted(gone))
    }

    @Test func theRowsAreEveryFriendInTheOrderShown() {
        let people = NetworkSample.content.people
        let rows = PeopleReview.rows(people)
        #expect(rows == people.flatMap(\.people).map(PeopleSelection.key))
        #expect(Set(rows).count == rows.count, "someone on two servers is two rows")
    }

    // MARK: Modes and return

    @Test func eachPersonKeepsHowTheyAreShown() throws {
        let store = PeopleReviewStore()
        let jonah = PeopleSelection.key(try Self.person())
        let other = PeopleSelection.key(handle: "jonah", on: "srv-other")
        #expect(store.mode(for: jonah) == .aside, "a person never opened is shown beside the list")
        store.setMode(.full, for: jonah)
        #expect(store.mode(for: jonah) == .full && store.mode(for: other) == .aside)
        // Closing and opening again keeps the choice.
        store.close(jonah, rows: [jonah])
        #expect(store.mode(for: jonah) == .full)
        store.setMode(.aside, for: jonah)
        #expect(store.mode(for: jonah) == .aside)
    }

    @Test func closingReturnsToTheSameRowOrTheFirst() {
        let store = PeopleReviewStore()
        let rows = ["person:a", "person:b"]
        #expect(store.returnTo == nil)
        store.close("person:b", rows: rows)
        let first = store.returnTo
        #expect(first?.id == "person:b")
        // Each close is a new return, even to the same row.
        store.close("person:b", rows: rows)
        #expect(store.returnTo?.id == "person:b" && store.returnTo?.token != first?.token)
        // A friend who is gone returns to the first friend; no friends, to none.
        store.close("person:gone", rows: rows)
        #expect(store.returnTo?.id == "person:a")
        store.close("person:a", rows: [])
        #expect(store.returnTo == nil)
    }

    @Test func choosingAPersonKeepsTheRoutesSelection() throws {
        let key = PeopleSelection.key(try Self.person())
        var current = NetworkPagesSelection()
        current.grant = Self.server
        let next = PeoplePage.selection(current, choosing: key)
        #expect(next.friend == key && next.grant == nil)
        #expect(PeopleReview.subject(next, people: NetworkSample.content.people, hasProfile: false) == .listed(key))
        #expect(PeoplePage.selection(next, choosing: nil).friend == nil)
    }

    // MARK: Links

    @Test func aPersonsLinkIsTheCodecsAddressAndReadsBack() throws {
        let address = "agentcommander://people/friends?server=srv-studio&person=mara"
        #expect(PeopleReview.link(handle: "mara", on: Self.server) == address)
        var request = PeopleReview.request(handle: "mara", on: Self.server)
        request.isLink = true
        #expect(CommanderLinkCodec.request(from: address) == request)
    }

    @Test func aLinkedPersonOpensInTheModeChosenForThem() throws {
        let model = MultiplayerModel(client: nil, setupFailure: .launchFailed)
        let ui = CockpitPresentationState()
        let store = PeopleReviewStore()
        let key = PeopleSelection.key(handle: "mara", on: Self.server)
        store.setMode(.full, for: key)
        let request = try #require(CommanderLinkCodec.request(from: "agentcommander://people/friends?server=srv-studio&person=mara"))
        request.destination(in: CommanderWindowRouterTests.catalog { _, _ in false }).show(in: ui, model: model)

        #expect(ui.shellPlace == NetworkPlace.people)
        #expect(ui.networkPages.selection.friend == key)
        // Nothing lists mara here, so the detail opens to say so, in her chosen mode.
        #expect(PeopleReview.subject(ui.networkPages.selection, people: [], hasProfile: false) == .unlisted(key))
        #expect(store.mode(for: key) == .full)
        #expect(ui.networkPages.selection.grant == nil && ui.networkPages.results.running.isEmpty)
    }

    // MARK: Layout

    @Test func besideFitsTheDefaultWindowAndNotANarrowOne() {
        #expect(NeedsYouReviewLayout.fitsAside(width: NetworkFitTests.window.width - 244))
        #expect(!NeedsYouReviewLayout.fitsAside(width: 560))
    }

    @Test func thePageFitsWithAPersonOpenInEitherMode() throws {
        _ = NSApplication.shared
        let key = PeopleSelection.key(try Self.person())
        for mode in NeedsYouReviewMode.allCases {
            let state = NetworkPagesTests.preview()
            state.selection.friend = key
            let store = PeopleReviewStore()
            store.setMode(mode, for: key)
            let width = NetworkFitTests.leastWidth(ThemeCanvas { PeoplePage(pages: state.pages(go: { _ in }), store: store) })
            #expect(width > 0 && width <= NetworkFitTests.window.width, "\(mode) asks for \(width) pt")
        }
    }

    @Test func thePageFitsWithAnUnlistedPersonOpen() {
        _ = NSApplication.shared
        let state = NetworkPagesTests.preview()
        state.selection.friend = PeopleSelection.key(handle: "nobody", on: Self.server)
        let width = NetworkFitTests.leastWidth(ThemeCanvas { PeoplePage(pages: state.pages(go: { _ in }), store: PeopleReviewStore()) })
        #expect(width > 0 && width <= NetworkFitTests.window.width, "People asks for \(width) pt")
    }

    /// Writes the People detail beside the list and full, at 1280 x 800 and in a narrow window:
    ///
    ///     SLICE3_RENDER_DIR=.build/slice3-render swift test --filter PeopleReview
    @Test(.enabled(if: slice3RenderDirectory != nil)) func drawsThePeopleDetailStates() async throws {
        let folder = URL(fileURLWithPath: try #require(slice3RenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let key = PeopleSelection.key(try Self.person())
        for (size, tag) in [(NetworkFitTests.window, "1280"), (CGSize(width: 800, height: 540), "800")] {
            for mode in NeedsYouReviewMode.allCases {
                let state = NetworkPagesTests.preview()
                state.selection.friend = key
                let store = PeopleReviewStore()
                store.setMode(mode, for: key)
                try await ShellRenderTests.write(ThemeCanvas { PeoplePage(pages: state.pages(go: { _ in }), store: store) },
                                                 "people-review-\(mode)-\(tag)", theme: .console, to: folder, size: size)
            }
        }
    }
}
