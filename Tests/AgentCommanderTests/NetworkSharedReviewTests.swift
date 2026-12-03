import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct NetworkSharedReviewTests {
    @Test func theReviewRequiresItsExactResourceAndAccount() throws {
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.sharedRows.first { $0.id == preview.selection.shared })
        let index = try #require(preview.content.servers.firstIndex { $0.id == row.server })
        let viewer = NetworkThreadViewer(session: ObjectIdentifier(preview), handle: "owner")
        preview.content.servers[index].sharedViewer = viewer
        preview.selection.sharedViewer = viewer
        #expect(NetworkSharedPage.listed(preview.selection, in: preview.content)?.id == row.id)

        preview.content.servers[index].sharedViewer = NetworkThreadViewer(session: viewer.session, handle: "different-owner")
        #expect(NetworkSharedPage.listed(preview.selection, in: preview.content) == nil)
        preview.content.servers[index].sharedViewer = NetworkThreadViewer(session: ObjectIdentifier(NSApplication.shared), handle: "owner")
        #expect(NetworkSharedPage.listed(preview.selection, in: preview.content) == nil)
        preview.content.servers[index].sharedViewer = viewer
        preview.content.servers[index].resources.removeAll { $0.id == row.resource.id }
        #expect(NetworkSharedPage.listed(preview.selection, in: preview.content) == nil)
    }

    @Test func keepGrantCancelsTheNamedConfirmationInCompactFullReview() async throws {
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.sharedRows.first { $0.id == preview.selection.shared })
        let grant = try #require(row.grants.last)
        preview.selection.revoking = "\(row.server)/\(grant.id)"
        var revoked = [String]()
        let page = NetworkSharedReviewFixture(preview: preview) { revoked.append($0.id) }
            .frame(width: 720, height: 720)
            .environment(\.theme, .console)
        var pressed = false
        _ = try await MultiplayerAX.nodes(of: page, width: 720) { nodes in
            #expect(nodes.contains { $0.label == "Back to Shared" })
            #expect(nodes.contains { $0.label.contains("Revoke \(MultiplayerCapability.title(grant.capability)) from \(grant.handle)") })
            let press = NSSelectorFromString("accessibilityPerformPress")
            if let keep = nodes.first(where: { $0.label == "Keep grant" })?.object, keep.responds(to: press) {
                _ = keep.perform(press)
                pressed = true
            }
        }
        #expect(pressed)
        #expect(preview.selection.revoking == nil)
        #expect(preview.selection.shared == row.id)
        #expect(revoked.isEmpty)
    }

    @Test func compactLinkedGrantShowsOnlyItsOwnActions() async throws {
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.sharedRows.first { $0.grants.count > 1 })
        let index = try #require(preview.content.servers.firstIndex { $0.id == row.server })
        let grant = try #require(row.grants.first)
        let viewer = NetworkThreadViewer(session: ObjectIdentifier(preview), handle: "owner")
        let link = try #require(NetworkGrantLink(server: row.server, grant: grant.id))
        preview.content.servers[index].sharedViewer = viewer
        preview.selection.sharedViewer = viewer
        preview.selection.shared = row.id
        preview.selection.linkedGrant = NetworkLinkedGrant(link: link, isSettled: true)

        let page = NetworkSharedReviewFixture(preview: preview) { _ in }
            .frame(width: 720, height: 720)
            .environment(\.theme, .console)
        _ = try await MultiplayerAX.nodes(of: page, width: 720) { nodes in
            #expect(nodes.contains { $0.label == "Back to Shared" })
            #expect(nodes.contains { $0.label == "Copy link to this grant" })
            let revokes = nodes.filter { $0.role == "AXButton" && $0.label.hasPrefix("Revoke ") }
            #expect(revokes.count == 1)
            #expect(revokes.first?.label == "Revoke \(MultiplayerCapability.title(grant.capability)) from \(grant.handle)")
        }

        preview.content.servers[index].grants.removeAll { $0.id == grant.id }
        _ = try await MultiplayerAX.nodes(of: page, width: 720) { nodes in
            #expect(nodes.contains { ($0.label + $0.value).contains("No grant with this ID") })
            #expect(!nodes.contains { $0.label == "Copy link to this grant" || $0.label.hasPrefix("Revoke ") })
        }
    }

    @Test func aLinkedGrantResolvesByRelayAndViewerWithoutArmingRevoke() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("network-linked-grant")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (intents, actions) = NetworkPagesLiveTests.pages(model, state)
        let server = MultiplayerRemoteTests.home
        let link = try #require(NetworkGrantLink(server: server, grant: "g-1"))
        let elsewhere = try #require(NetworkGrantLink(server: "unknown-relay", grant: link.grant))
        let viewer = try #require(model.threadViewer(on: server))
        let tray = model.route

        state.open(linkedGrant: elsewhere, viewer: nil, grace: .zero)
        intents.resolveLinkedGrant()
        await NetworkPagesLiveTests.settle(model) { state.selection.linkedGrant?.isSettled == true }
        #expect(state.selection.linkedGrant?.link == elsewhere)
        #expect(NetworkSharedPage.listed(state.selection, in: NetworkPagesContent(model: model, state: state)) == nil)

        state.open(linkedGrant: link, viewer: NetworkThreadViewer(session: viewer.session, handle: "previous-account"))
        intents.resolveLinkedGrant()
        #expect(state.selection.shared == nil)
        state.open(linkedGrant: link, viewer: nil)
        intents.resolveLinkedGrant()
        let row = try #require(NetworkSharedPage.listed(state.selection, in: NetworkPagesContent(model: model, state: state)))
        #expect(row.server == server && row.resource.id == "res-2")
        #expect(state.selection.sharedViewer == viewer)
        #expect(state.selection.linkedGrant?.link == link)
        #expect(state.selection.revoking == nil && state.selection.grant == nil)
        #expect(model.route == tray)

        let other = try #require(row.grants.first(where: { $0.id != link.grant }))
        let revoke = try #require(actions.revoke)
        revoke(other, server)
        let result = NetworkActionResult.key(.grant, other.id, on: server)
        await NetworkPagesLiveTests.settle(model) { state.results.results[result] != nil }
        #expect(state.results.results[result]?.reason == "This is no longer the selected grant.")
        #expect(model.session(server)?.status?.grants.contains(other) == true)

        intents.openLinkedGrant(other.id, on: server)
        #expect(state.selection.linkedGrant?.link.grant == other.id)
        #expect(state.selection.shared == row.id)
        #expect(state.selection.revoking == nil)
    }

    @Test func aGrantFromAnObsoleteRelaySessionCannotBeRevoked() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-revoke-obsolete")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let server = NetworkPagesLiveTests.home
        let viewer = try #require(model.threadViewer(on: server))
        let grant = try #require(model.session(server)?.status?.grants.first)
        state.selection.sharedViewer = NetworkThreadViewer(session: ObjectIdentifier(state), handle: viewer.handle)
        let revoke = try #require(LiveNetworkIntents(model: model, state: state, go: { _ in }).actions(openPanel: nil).revoke)
        revoke(grant, server)
        let key = NetworkActionResult.key(.grant, grant.id, on: server)
        await NetworkPagesLiveTests.settle(model) { state.results.results[key] != nil }
        #expect(state.results.results[key]?.isDone == false)
        #expect(model.session(server)?.status?.grants.contains(grant) == true)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["NETWORK_SHARED_REVIEW_RENDER_DIR"] != nil))
    func drawsReviewModesNamedRevokeAndTheExistingShareForm() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["NETWORK_SHARED_REVIEW_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.sharedRows.first { $0.id == preview.selection.shared })
        let grant = try #require(row.grants.last)
        let page = NetworkSharedReviewFixture(preview: preview)
        let wide = CGSize(width: 1_280, height: 800)
        let narrow = CGSize(width: 720, height: 700)

        try await ShellRenderTests.write(page, "network-shared-beside", theme: .console, to: folder, size: wide)
        preview.selection.revoking = "\(row.server)/\(grant.id)"
        try await ShellRenderTests.write(page, "network-shared-narrow-revoke", theme: .console, to: folder, size: narrow)
        preview.selection.revoking = nil
        preview.selection.sharedReview.setMode(.full, for: row.id)
        try await ShellRenderTests.write(page, "network-shared-full", theme: .console, to: folder, size: wide)
        preview.pages(go: { _ in }).actions.share(row.server, nil, row.resource.id)
        #expect(preview.selection.grant == row.server)
        try await ShellRenderTests.write(page, "network-shared-grant-sheet", theme: .console, to: folder, size: wide)
        preview.pages(go: { _ in }).actions.closeGrant()
        #expect(preview.selection.shared == row.id)
        #expect(preview.selection.sharedReview.mode(for: row.id) == .full)
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0])
    func closingSharedReviewReturnsToTheExactResource(_ width: Double) async throws {
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.sharedRows.first { $0.resource.id == "res-docs" && $0.server == NetworkSample.lab })
        preview.selection.shared = row.id
        var focused: WindowFocusTarget?
        // When the beside review leaves, AppKit can passively choose the first visible row.
        // Repeat that transition even on hosts that keep the first responder on the window.
        let passiveFallback = width == 1_280 ? preview.content.sharedRows.first?.id : nil
        let fixture = NetworkSharedReviewFixture(preview: preview, passiveFallback: passiveFallback,
                                                onFocus: { focused = $0 })
        let window = try await Self.host(fixture, width: CGFloat(width))
        defer { window.close() }

        try Self.pressEscape(in: window)
        let closed = try await Self.wait(in: window, upTo: .seconds(10)) { preview.selection.shared == nil }
        try #require(closed)
        #expect(preview.selection.sharedReview.returnTo?.id == row.id)
        let returned = try await Self.wait(in: window, upTo: .seconds(10)) {
            focused?.key == "shared-resource-row:\(row.id)" && window.firstResponder !== window
        }
        let responder = window.firstResponder.map { String(describing: type(of: $0)) } ?? "nil"
        try #require(returned, Comment(rawValue: "Expected \(row.id). Focus leaf: \(focused?.key ?? "nil"). "
            + "First responder: \(responder). Window is key: \(window.isKeyWindow)."))
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) { preview.selection.shared == row.id })
    }
}

private struct NetworkSharedReviewFixture: View {
    let preview: NetworkPreviewState
    var revoke: ((MultiplayerGrant) -> Void)? = nil
    var passiveFallback: String? = nil
    var onFocus: ((WindowFocusTarget?) -> Void)? = nil
    @FocusState private var focused: WindowFocusTarget?

    var body: some View {
        var pages = preview.pages(go: { _ in })
        if let revoke { pages.actions.revoke = { grant, _ in revoke(grant) } }
        pages.focus = WindowFocus($focused)
        return NetworkSharedPage(pages: pages)
            .onChange(of: preview.selection.shared) { _, shared in
                if shared == nil, let passiveFallback {
                    focused = WindowFocusTarget(plugin: NetworkSystemPlugin.pluginID,
                                                key: "shared-resource-row:\(passiveFallback)")
                }
            }
            .onChange(of: focused) { _, focus in onFocus?(focus) }
    }
}
