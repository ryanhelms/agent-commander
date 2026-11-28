import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Native QA defect on #241: a linked Directory entry showed Watch, and pressing it opened
// nothing. The composer host was drawn only by the page under the open entry, which is hidden
// (beside) or covered (full). The open entry's detail now draws the same host in place of its
// card, the page under it leaves that composer out, and Cancel returns to the same entry.

@MainActor @Suite(.serialized) struct NetworkDirectoryComposerTests {
    static let server = "s-fixture-home"
    static let resource = "dir-sam-agent"
    static let rowID = "\(server)/\(resource)"

    // MARK: Which composer belongs to the open entry

    @Test func onlyTheOpenEntrysOwnComposerShowsInItsDetail() {
        var selection = NetworkPagesSelection()
        for composer: NetworkComposer in [.watch(server: Self.server, resource: Self.resource),
                                          .consult(server: Self.server, resource: Self.resource),
                                          .handoff(server: Self.server, resource: Self.resource),
                                          .reviewRequest(server: Self.server, resource: Self.resource)] {
            selection.composer = composer
            #expect(NetworkDirectoryPage.composer(selection, on: Self.rowID) == composer)
            #expect(NetworkDirectoryPage.composer(selection, on: "\(Self.server)/other") == nil)
            #expect(NetworkDirectoryPage.composer(selection, on: "s-other/\(Self.resource)") == nil)
            #expect(NetworkDirectoryPage.composer(selection, on: nil) == nil)
        }
        for composer: NetworkComposer in [.addServer, .addFriend(server: Self.server), .invite(server: Self.server),
                                          .membership(server: Self.server)] {
            selection.composer = composer
            #expect(NetworkDirectoryPage.composer(selection, on: Self.rowID) == nil, "\(composer)")
        }
    }

    @Test func thePageUnderTheOpenEntryLeavesItsComposerOut() {
        var pages = NetworkPages(content: NetworkSample.content)
        pages.selection.composer = .watch(server: Self.server, resource: Self.resource)
        #expect(NetworkDirectoryPage.underneath(pages, open: Self.rowID).selection.composer == nil)
        // With no entry open, or another entry, the page keeps drawing the composer as before.
        #expect(NetworkDirectoryPage.underneath(pages, open: nil).selection.composer == pages.selection.composer)
        #expect(NetworkDirectoryPage.underneath(pages, open: "\(Self.server)/other").selection.composer
                == pages.selection.composer)
    }

    // MARK: The live window, beside and full

    /// The linked entry from the fixture helper, its Watch pressed through the live intents, then
    /// its Cancel. The form shows in the detail and nowhere else, and the selection comes back.
    @Test(arguments: [NeedsYouReviewMode.aside, .full])
    func watchOpensInTheLinkedEntrysDetailAndCancelReturnsToIt(mode: NeedsYouReviewMode) async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("directory-composer-\(mode)")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let intents = LiveNetworkIntents(model: model, state: state, go: { _ in })
        let target = try #require(NetworkSharingTarget(rowID: Self.rowID, kind: .offer))
        state.selection.openSharing(target)
        state.selection.setSharingMode(mode, on: .offer)
        let opened = state.selection
        func pages() -> NetworkPages {
            NetworkPages(content: NetworkPagesContent(model: model, state: state), selection: state.selection,
                         actions: intents.actions(openPanel: nil),
                         composerHost: { composer in
                             AnyView(Text("Hosted \(composer.title)").accessibilityLabel("Hosted \(composer.title)"))
                         })
        }
        let row = try #require(pages().content.directoryRows.first { $0.id == Self.rowID })
        #expect(row.entry.canWatch)
        let width: CGFloat = mode == .aside ? 1600 : 1000

        var nodes = try await MultiplayerAX.nodes(of: NetworkDirectoryPage(pages: pages()).frame(width: width, height: 900),
                                                  width: width)
        #expect(nodes.contains { $0.role == "AXButton" && $0.label == "Watch" }, "\(nodes.map(\.description))")
        #expect(!nodes.contains { ($0.label + $0.value) == "Hosted Watch" })

        let watch = try #require(pages().actions.watch)
        watch(row.entry, row.server)
        #expect(state.selection.composer == .watch(server: Self.server, resource: Self.resource))
        #expect(state.selection.directoryReview == opened.directoryReview, "pressing Watch keeps the entry open")

        nodes = try await MultiplayerAX.nodes(of: NetworkDirectoryPage(pages: pages()).frame(width: width, height: 900),
                                              width: width)
        #expect(nodes.filter { ($0.label + $0.value) == "Hosted Watch" }.count == 1, "\(nodes.map(\.description))")
        #expect(nodes.contains { $0.label.hasPrefix("Details of") })
        #expect(!nodes.contains { $0.role == "AXButton" && $0.label == "Watch" }, "the form replaces the entry's card")

        // The host's Cancel is closeComposer: the same entry, in the same mode, shows its card again.
        pages().actions.closeComposer()
        #expect(state.selection == opened)
        nodes = try await MultiplayerAX.nodes(of: NetworkDirectoryPage(pages: pages()).frame(width: width, height: 900),
                                              width: width)
        #expect(nodes.contains { $0.role == "AXButton" && $0.label == "Watch" })
        #expect(!nodes.contains { ($0.label + $0.value) == "Hosted Watch" })
    }
}
