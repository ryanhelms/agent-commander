import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let directoryReviewRenderDirectory = ProcessInfo.processInfo.environment["NETWORK_DIRECTORY_REVIEW_RENDER_DIR"]

private struct DirectoryReviewHarness: View {
    let state: NetworkPreviewState
    var onFocus: ((WindowFocusTarget?) -> Void)? = nil
    @FocusState private var focused: WindowFocusTarget?

    var body: some View {
        var pages = state.pages(go: { _ in })
        pages.focus = WindowFocus($focused)
        return NetworkDirectoryPage(pages: pages)
            .onChange(of: focused) { _, focus in onFocus?(focus) }
    }

    static func sameOfferOnTwoRelays() throws -> (NetworkPreviewState, NetworkDirectoryTarget, NetworkDirectoryTarget) {
        let state = NetworkPreviewState(place: NetworkPlace.directory)
        state.selection.directory = nil
        let original = try #require(state.content.directoryRows.first { $0.server == NetworkSample.studio })
        let lab = try #require(state.content.servers.firstIndex { $0.id == NetworkSample.lab })
        state.content.servers[lab].directory.append(original.entry)
        return (state, original.target, NetworkDirectoryTarget(server: NetworkSample.lab, resource: original.entry.id))
    }
}

@MainActor @Suite(.serialized) struct NetworkDirectoryReviewTests {
    @Test func selectionAndModesStayScopedToTheExactRelayAndResource() throws {
        let (state, studio, lab) = try DirectoryReviewHarness.sameOfferOnTwoRelays()
        let rows = state.content.directoryRows
        #expect(studio.resource == lab.resource && studio.rowID != lab.rowID)
        #expect(studio.listed(in: rows)?.server == NetworkSample.studio)
        #expect(lab.listed(in: rows)?.server == NetworkSample.lab)
        #expect(NetworkDirectoryTarget(server: "unknown", resource: studio.resource).listed(in: rows) == nil)

        state.selection.directoryReview.setMode(.full, for: studio.rowID)
        #expect(state.selection.directoryReview.mode(for: lab.rowID) == .aside)
        #expect(NetworkDirectoryTarget(composer: .watch(server: studio.server, resource: studio.resource)) == studio)
        #expect(NetworkDirectoryTarget(composer: .watch(server: studio.server, resource: studio.resource)) != lab)
        #expect(NetworkDirectoryTarget(composer: .addServer) == nil)
        #expect(NetworkDirectoryTarget(accessRoute: .share(lab.server, .requestAccess(resource: lab.resource))) == lab)
    }

    @Test(arguments: [NeedsYouReviewMode.aside, .full])
    func watchReplacesOnlyTheMatchingReviewBodyAndClosingItKeepsTheResource(mode: NeedsYouReviewMode) async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("directory-exact-review")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (_, actions) = NetworkPagesLiveTests.pages(model, state)
        let row = try #require(NetworkPagesContent(model: model, state: state).directoryRows.first {
            $0.id == "s-fixture-home/dir-sam-agent"
        })
        #expect(row.entry.canWatch)
        state.selection.directory = row.target
        state.selection.directoryReview.setMode(mode, for: row.target.rowID)
        func nodes() async throws -> [MultiplayerAXNode] {
            let pages = NetworkPages(content: NetworkPagesContent(model: model, state: state), selection: state.selection,
                                     actions: actions,
                                     composerHost: { composer in
                                         AnyView(Text("Hosted \(composer.title)").accessibilityLabel("Hosted \(composer.title)"))
                                     })
            return try await MultiplayerAX.nodes(of: NetworkDirectoryPage(pages: pages).frame(width: 1_036, height: 620), width: 1_036)
        }

        let before = try await nodes()
        #expect(before.contains { $0.role == "AXButton" && $0.label == "Watch" })
        let watch = try #require(actions.watch)
        watch(row.entry, row.server)
        #expect(state.selection.composer == .watch(server: row.server, resource: row.entry.id))
        let form = try await nodes()
        #expect(form.filter { ($0.label + $0.value) == "Hosted Watch" }.count == 1)
        #expect(!form.contains { $0.role == "AXButton" && $0.label == "Watch" })

        actions.closeComposer()
        #expect(state.selection.directory == row.target)
        #expect(state.selection.directoryReview.mode(for: row.target.rowID) == mode)
        let after = try await nodes()
        #expect(after.contains { $0.role == "AXButton" && $0.label == "Watch" })
        #expect(!after.contains { ($0.label + $0.value) == "Hosted Watch" })
    }

    @Test func aResourceThatLeavesItsRelayShowsNoActionsEvenWhenAnotherRelayOffersIt() async throws {
        let (state, studio, lab) = try DirectoryReviewHarness.sameOfferOnTwoRelays()
        state.selection.directory = studio
        let index = try #require(state.content.servers.firstIndex { $0.id == studio.server })
        state.content.servers[index].directory.removeAll { $0.id == studio.resource }
        #expect(lab.listed(in: state.content.directoryRows) != nil)
        let rows = try await MultiplayerAX.nodes(of: DirectoryReviewHarness(state: state).frame(width: 720, height: 620), width: 720)
        #expect(rows.contains { ($0.label + $0.value).contains("This resource is no longer offered on this server.") })
        #expect(!rows.contains { $0.role == "AXButton" && ["Consult", "Watch", "Request access", "Hand off"].contains($0.label) })
        #expect(state.selection.directory == studio)
    }

    @Test(.enabled(if: directoryReviewRenderDirectory != nil))
    func drawsTheExactDirectoryResourceReview() async throws {
        let folder = URL(fileURLWithPath: try #require(directoryReviewRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let (state, _, lab) = try DirectoryReviewHarness.sameOfferOnTwoRelays()
        state.selection.directory = lab
        for width in [720.0, 1_036.0] {
            try await ShellRenderTests.write(DirectoryReviewHarness(state: state), "network-directory-review-\(Int(width))",
                                             theme: .console, to: folder, size: CGSize(width: width, height: 620))
        }
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_036.0])
    func closingDirectoryReviewReturnsToTheExactRelayOffer(_ width: Double) async throws {
        let (state, _, lab) = try DirectoryReviewHarness.sameOfferOnTwoRelays()
        var focused: WindowFocusTarget?
        let window = try await Self.host(DirectoryReviewHarness(state: state, onFocus: { focused = $0 }), width: CGFloat(width))
        defer { window.close() }
        state.selection.directory = lab
        try await Self.settle(window)
        #expect(window.firstResponder === window)
        try Self.pressEscape(in: window)
        let closed = try await Self.wait(in: window, upTo: .seconds(5)) {
            state.selection.directory == nil && focused?.key == "offered-resource:\(lab.rowID)" && window.firstResponder !== window
        }
        try #require(closed)
        #expect(state.selection.directoryReview.returnTo?.id == lab.rowID)
        try Self.pressSpace(in: window)
        let reopened = try await Self.wait(in: window, upTo: .seconds(5)) { state.selection.directory == lab }
        #expect(reopened)
    }
}
