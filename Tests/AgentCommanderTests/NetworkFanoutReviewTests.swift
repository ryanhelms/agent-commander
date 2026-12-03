import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let fanoutRenderDirectory = ProcessInfo.processInfo.environment["NETWORK_FANOUT_RENDER_DIR"]

@MainActor @Suite(.serialized) struct NetworkFanoutReviewTests {
    @Test func comparisonActionsRequireTheSelectedFanoutAndItsViewer() async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("fanout-review-\(UUID())")
        let model = try await MultiplayerRemoteTests.fixtureModel("network-fanout-review", in: folder)
        defer {
            model.close()
            try? FileManager.default.removeItem(at: folder)
        }
        let state = NetworkPagesLiveState()
        let live = model.share.live
        var destination: String?
        let intents = LiveNetworkIntents(model: model, state: state, go: { destination = $0 })
        let actions = intents.actions(openPanel: nil)
        let server = MultiplayerRemoteTests.home
        let parent = "rq-fanout-1"
        let originalViewer = try #require(live.fanoutViewer(on: server))
        let fanout = try #require(await live.loadFanout(parent, on: server).value)
        let child = try #require(fanout.children.first)
        let target = NetworkFanoutTarget(server: server, request: parent)
        let wrongRelay = NetworkFanoutTarget(server: "unknown-relay", request: parent)

        actions.openFanout(parent, wrongRelay.server)
        actions.openFanout("unlisted", server)
        #expect(state.route == .home)
        actions.openFanout(parent, server)
        #expect(NetworkFanoutTarget(route: state.route) == target)

        actions.chooseWinner(child.id, parent, wrongRelay.server)
        actions.chooseWinner("unlisted-child", parent, server)
        actions.openFanoutChildThread(child.id, wrongRelay)
        actions.openFanoutChildThread("unlisted-child", target)
        #expect(live.winner(of: parent, on: server) == nil)
        #expect(destination == nil)

        actions.chooseWinner(child.id, parent, server)
        #expect(live.winner(of: parent, on: server) == child.id)
        actions.chooseWinner(child.id, parent, server)
        #expect(live.winner(of: parent, on: server) == nil)
        actions.openFanoutChildThread(child.id, target)
        await NetworkPagesLiveTests.settle(model) { state.thread != .loading }
        #expect(destination == NetworkPlace.threads)
        #expect(NetworkThreadTarget(route: state.route) == NetworkThreadTarget(server: server, request: child.id))

        actions.openFanout(parent, server)
        #expect(NetworkFanoutTarget(route: state.route) == target)
        let file = folder.appendingPathComponent("state.json")
        let original = try Data(contentsOf: file)
        var fixture = try #require(JSONSerialization.jsonObject(with: original) as? [String: Any])
        var sent = try #require(fixture["sent"] as? [String: [[String: Any]]])
        sent[server]?.removeAll { $0["request"] as? String == parent }
        var removed = fixture
        removed["sent"] = sent
        try JSONSerialization.data(withJSONObject: removed).write(to: file, options: .atomic)
        _ = await live.loadFanout(parent, on: server)
        #expect(live.fanout(parent, on: server) != nil)
        #expect(NetworkPagesContent(model: model, state: state).listedFanout(target) == nil)
        actions.chooseWinner(child.id, parent, server)
        #expect(live.winner(of: parent, on: server) == nil)

        try original.write(to: file, options: .atomic)
        _ = await live.loadFanout(parent, on: server)
        #expect(NetworkPagesContent(model: model, state: state).listedFanout(target) != nil)
        var profiles = fixture["profiles"] as? [String: [String: Any]] ?? [:]
        profiles[server, default: [:]]["handle"] = "fixture-second-viewer"
        fixture["profiles"] = profiles
        try JSONSerialization.data(withJSONObject: fixture).write(to: file, options: .atomic)
        await model.session(server)?.refresh()?.value
        try #require(live.fanoutViewer(on: server)?.handle == "fixture-second-viewer")
        #expect(live.fanoutViewer(on: server) != originalViewer)
        #expect(live.visibleFanouts(on: server).isEmpty)
        #expect(NetworkPagesContent(model: model, state: state).route == .home)
        #expect(NetworkPagesContent(model: model, state: state).listedFanout(target) == nil)

        destination = nil
        actions.chooseWinner(child.id, parent, server)
        actions.openFanoutChildThread(child.id, target)
        #expect(live.winner(of: parent, on: server) == nil)
        #expect(destination == nil)
    }

    @Test func aLinkedComparisonUsesOnlyTheNamedViewerAndSentList() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("network-fanout-link-review")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (intents, actions) = NetworkPagesLiveTests.pages(model, state)
        let live = model.share.live
        let server = MultiplayerRemoteTests.home
        let target = NetworkFanoutTarget(server: server, request: "rq-fanout-1")
        let elsewhere = NetworkFanoutTarget(server: "unknown-relay", request: target.request)
        let viewer = try #require(live.fanoutViewer(on: server))

        state.open(linkedFanout: elsewhere, viewer: nil, grace: .zero)
        await intents.readFanouts()
        #expect(state.route == .home)
        #expect(state.linkedFanout?.target == elsewhere)
        #expect(NetworkPagesContent(model: model, state: state).listedFanout(elsewhere) == nil)

        // An existing link tied to the old account cannot adopt its successor's matching ID.
        let old = MultiplayerLiveModel.FanoutViewer(session: viewer.session, handle: "previous-account")
        state.open(linkedFanout: target, viewer: old, grace: .zero)
        await intents.readFanouts()
        let listed = try #require(live.visibleFanouts(on: server).first { $0.request == target.request })
        let child = try #require(listed.children.first)
        #expect(state.route == .home)
        #expect(state.linkedFanout?.viewer == old)
        actions.chooseWinner(child.id, target.request, server)
        #expect(live.winner(of: target.request, on: server) == nil)

        // A cold link can wait before the viewer is available, then bind to the actual list.
        state.open(linkedFanout: target, viewer: nil)
        await intents.readFanouts()
        #expect(state.linkedFanout == nil)
        #expect(NetworkFanoutTarget(route: state.route) == target)

        state.open(.home)
        intents.openLinkedFanout(target.request, on: target.server)
        #expect(NetworkFanoutTarget(route: state.route) == target)
        #expect(live.winner(of: target.request, on: server) == nil)
    }

    @Test(.enabled(if: fanoutRenderDirectory != nil)) func drawsBesideAndCompactFanoutReview() async throws {
        let folder = URL(fileURLWithPath: try #require(fanoutRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let state = ShellPreviewState(selection: NetworkPlace.fanout)
        state.network.pages(go: { _ in }).actions.openFanout("fo-2", NetworkSample.studio)
        let shell = NetworkRenderTests.shell(.networkFanout, state: state)
        try await ShellRenderTests.write(shell, "fanout-beside", theme: .console, to: folder,
                                        size: CGSize(width: 1_440, height: 900))
        try await ShellRenderTests.write(shell, "fanout-compact", theme: .console, to: folder,
                                        size: CGSize(width: 800, height: 650))
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("fanout-compact-console.png").path))
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0])
    func closingFanoutReviewReturnsToTheExactRow(_ width: Double) async throws {
        let preview = NetworkPreviewState()
        let actions = preview.pages(go: { _ in }).actions
        let target = NetworkFanoutTarget(server: NetworkSample.studio, request: "fo-2")
        actions.openFanout(target.request, target.server)
        let window = try await Self.host(NetworkFanoutFocusFixture(preview: preview), width: CGFloat(width))
        defer { window.close() }

        for type in [NSEvent.EventType.keyDown, .keyUp] {
            let event = try #require(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [],
                                                      timestamp: ProcessInfo.processInfo.systemUptime,
                                                      windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                                      charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
            window.sendEvent(event)
        }
        let closed = try await Self.wait(in: window, upTo: .seconds(10)) {
            preview.content.route == .home && preview.selection.fanoutReview.returnTo?.id == target.rowID
                && window.firstResponder !== window
        }
        try #require(closed)
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) { NetworkFanoutTarget(route: preview.content.route) == target })
    }
}

private struct NetworkFanoutFocusFixture: View {
    let preview: NetworkPreviewState

    var body: some View {
        NetworkFanoutPage(pages: preview.pages(go: { _ in }))
    }
}
