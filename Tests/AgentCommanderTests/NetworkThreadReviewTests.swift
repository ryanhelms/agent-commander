import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let threadRenderDirectory = ProcessInfo.processInfo.environment["NETWORK_THREAD_RENDER_DIR"]

@MainActor @Suite(.serialized) struct NetworkThreadReviewTests {
    @Test func modeAndRowReturnUseTheServerAndRequestTogether() throws {
        let target = try #require(NetworkThreadTarget(route: .share("studio", .thread(request: "request", title: "Thread"))))
        let sameRequestElsewhere = NetworkThreadTarget(server: "home", request: target.request)
        var review = NetworkPagesSelection().threadReview

        review.setMode(.full, for: target.rowID)
        #expect(review.mode(for: target.rowID) == .full)
        #expect(review.mode(for: sameRequestElsewhere.rowID) == .aside)
        #expect(NeedsYouReviewLayout.shown(.aside, width: 560) == .full)
        #expect(NeedsYouReviewLayout.shown(.aside, width: 1_100) == .aside)

        review.close(target.rowID)
        #expect(review.returnTo?.id == target.rowID)
        review.close(sameRequestElsewhere.rowID)
        #expect(review.returnTo?.id == sameRequestElsewhere.rowID)
    }

    @Test func refreshAndCommentRequireTheCurrentListedThread() async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("thread-review-\(UUID())")
        let model = try await MultiplayerRemoteTests.fixtureModel("network-thread-review-scope", in: folder)
        defer {
            model.close()
            try? FileManager.default.removeItem(at: folder)
        }
        let state = NetworkPagesLiveState()
        let (_, actions) = NetworkPagesLiveTests.pages(model, state)
        let handoff = try #require(model.share.allHandoffs.first)
        let target = NetworkThreadTarget(server: handoff.server, request: handoff.item.request)
        let wrongServer = NetworkThreadTarget(server: "unknown", request: target.request)
        let unlisted = NetworkThreadTarget(server: target.server, request: "unlisted")

        actions.openThread(wrongServer.request, handoff.item.title, wrongServer.server)
        actions.openThread(unlisted.request, "Unlisted", unlisted.server)
        #expect(state.route == .home)
        #expect(state.thread == .loading)

        actions.openThread(target.request, handoff.item.title, target.server)
        await NetworkPagesLiveTests.settle(model) { state.thread != .loading }
        let before = try #require(state.thread.value).comments.count
        let loaded = state.thread
        state.comment = "Exact thread comment"

        actions.refreshThread(wrongServer)
        actions.postThreadComment(wrongServer)
        #expect(state.thread == loaded)
        #expect(state.comment == "Exact thread comment")

        let originalList = try #require(state.threadLists[target.server])
        state.threadLists[target.server] = NetworkThreadList(viewer: originalList.viewer, rows: [])
        actions.refreshThread(target)
        actions.postThreadComment(target)
        let removed = NetworkPagesContent(model: model, state: state)
        #expect(removed.thread == .loading)
        #expect(!removed.canComment)
        #expect(state.thread == loaded)
        #expect(state.comment == "Exact thread comment")

        state.threadLists[target.server] = originalList
        actions.refreshThread(target)
        #expect(state.thread == .loading)
        await NetworkPagesLiveTests.settle(model) { state.thread != .loading }
        #expect(state.thread.value?.comments.count == before)
        actions.postThreadComment(target)
        await NetworkPagesLiveTests.settle(model) {
            state.comment.isEmpty && state.thread.value?.comments.count == before + 1
        }
        #expect(state.comment.isEmpty)
        #expect(state.thread.value?.comments.count == before + 1)
        #expect(NetworkThreadTarget(route: state.route) == target)

        // The fixture keeps the same relay and request, but authenticates a different handle.
        let file = folder.appendingPathComponent("state.json")
        var fixture = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? [String: Any])
        var profiles = fixture["profiles"] as? [String: [String: Any]] ?? [:]
        profiles[target.server, default: [:]]["handle"] = "fixture-other-viewer"
        fixture["profiles"] = profiles
        try JSONSerialization.data(withJSONObject: fixture).write(to: file, options: .atomic)
        model.session(target.server)?.refresh()
        await model.settle()
        let currentViewer = try #require(model.threadViewer(on: target.server))
        try #require(currentViewer.handle == "fixture-other-viewer")
        #expect(currentViewer != originalList.viewer)

        state.comment = "Do not send this from the new account"
        let switched = NetworkPagesContent(model: model, state: state)
        #expect(switched.route == .home)
        #expect(switched.listedThread(target) == nil)
        #expect(switched.thread == .loading)
        #expect(!switched.canComment)
        let oldDetail = state.thread
        actions.refreshThread(target)
        actions.postThreadComment(target)
        #expect(state.thread == oldDetail)
        #expect(!model.isBusy)
        let deferred = await model.postComment(state.comment, to: target.request, on: target.server, whileCurrent: {
            model.threadViewer(on: target.server) == originalList.viewer
        })
        #expect(!deferred.isDone)
        let afterSwitch = await model.share.loadThread(target.request, on: target.server)
        #expect(afterSwitch.value?.comments.count == before + 1)
    }

    @Test func aLinkedThreadWaitsForItsOwnRelayListAndOffersNoReplyWhenAbsent() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("network-thread-link-review")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (intents, actions) = NetworkPagesLiveTests.pages(model, state)
        let handoff = try #require(model.share.allHandoffs.first)
        let target = NetworkThreadTarget(server: handoff.server, request: handoff.item.request)
        let wrongRelay = NetworkThreadTarget(server: "unknown-relay", request: target.request)

        state.open(linkedThread: wrongRelay, viewer: nil, grace: .zero)
        intents.readThreads()
        await NetworkPagesLiveTests.settle(model) { state.linkedThread?.isSettled == true }
        let missing = NetworkPagesContent(model: model, state: state)
        #expect(missing.linkedThread?.target == wrongRelay)
        #expect(missing.route == .home)
        #expect(missing.thread == .loading)
        #expect(!missing.canComment)
        state.comment = "Unavailable link cannot send"
        actions.postThreadComment(wrongRelay)
        #expect(!model.isBusy)

        let viewer = try #require(model.threadViewer(on: target.server))
        let previousViewer = NetworkThreadViewer(session: viewer.session, handle: "previous account")
        state.threadLists = [:]
        state.open(linkedThread: target, viewer: previousViewer, grace: .zero)
        intents.readThreads()
        await NetworkPagesLiveTests.settle(model) { state.threadLists[target.server]?.viewer == viewer }
        #expect(state.linkedThread?.viewer == previousViewer)
        #expect(state.route == .home)
        #expect(!NetworkPagesContent(model: model, state: state).canComment)

        // A cold launch has not populated this window's thread list yet.
        state.threadLists = [:]
        intents.openLinkedThread(target.request, on: target.server)
        #expect(state.linkedThread?.target == target)
        #expect(state.thread == .loading)
        await NetworkPagesLiveTests.settle(model) { state.linkedThread == nil && state.thread.value != nil }
        #expect(NetworkThreadTarget(route: state.route) == target)
        #expect(state.thread.value != nil)
        #expect(state.comment.isEmpty)

        // The warm open keeps the draft when it resolves to the same row and viewer.
        state.comment = "Old draft"
        intents.openLinkedThread(target.request, on: target.server)
        await NetworkPagesLiveTests.settle(model) { state.linkedThread == nil && state.thread.value != nil }
        #expect(NetworkThreadTarget(route: state.route) == target)
        #expect(state.comment == "Old draft")
    }

    @Test func aConsultReceiptOpensOnlyAfterItsRowIsListed() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("network-thread-consult-receipt")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (intents, _) = NetworkPagesLiveTests.pages(model, state)
        let handoff = try #require(model.share.allHandoffs.first)
        let listed = NetworkThreadTarget(server: handoff.server, request: handoff.item.request)
        let unlisted = NetworkThreadTarget(server: handoff.server, request: "unlisted")

        let viewer = try #require(model.threadViewer(on: listed.server))
        state.threadToOpen = NetworkThreadOpen(target: unlisted, viewer: viewer)
        intents.readThreads()
        await NetworkPagesLiveTests.settle(model) { state.threadToOpen == nil }
        #expect(state.route == .home)
        #expect(state.thread == .loading)

        state.threadLists = [:]
        state.threadToOpen = NetworkThreadOpen(target: listed, viewer: viewer)
        intents.readThreads()
        #expect(state.route == .home)
        await NetworkPagesLiveTests.settle(model) { state.threadToOpen == nil && state.thread != .loading }
        #expect(NetworkThreadTarget(route: state.route) == listed)
        #expect(state.thread.value != nil)
    }

    @Test(.enabled(if: threadRenderDirectory != nil)) func drawsBesideAndCompactThreadReview() async throws {
        let folder = URL(fileURLWithPath: try #require(threadRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let state = ShellPreviewState(selection: NetworkPlace.threads)
        let pages = state.network.pages(go: { _ in })
        let row = try #require(pages.content.threadRows.first)
        pages.actions.openThread(row.request, row.title, row.server)

        let shell = NetworkRenderTests.shell(.networkThreads, state: state)
        try await ShellRenderTests.write(shell, "threads-beside", theme: .console, to: folder,
                                        size: CGSize(width: 1_440, height: 900))
        try await ShellRenderTests.write(shell, "threads-compact", theme: .console, to: folder,
                                        size: CGSize(width: 800, height: 650))
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("threads-compact-console.png").path))
    }
}
