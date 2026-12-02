import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct NetworkBoundedFormsTests {
    @Test func inviteAndShareKeepTheirActionsInTheCompactWindow() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("network-bounded-forms")
        defer { model.close() }
        let home = NetworkPagesLiveTests.home
        let size = CGSize(width: 800, height: 540)
        func page(_ place: String, _ state: NetworkPagesLiveState) -> some View {
            ThemeCanvas {
                LiveNetworkPage(place: place, model: model, state: state, go: { _ in }, openPanel: nil)
            }
            .frame(width: size.width, height: size.height)
        }

        let invite = NetworkPagesLiveState()
        invite.selection.composer = .invite(server: home)
        let invitePage = page(NetworkPlace.people, invite)
        let inviteNodes = try await MultiplayerAX.nodes(of: invitePage, width: size.width)
        #expect(inviteNodes.contains { $0.role == "AXButton" && $0.label == "Create invite link" })
        #expect(inviteNodes.contains { $0.role == "AXButton" && $0.label == "Cancel" })

        let share = NetworkPagesLiveState()
        let friend = try #require(model.session(home)?.status?.friends.first)
        #expect(model.share.prepareGrant(on: home, handle: friend.handle, resourceID: nil, actions: []))
        share.selection.grant = home
        let sharePage = page(NetworkPlace.shared, share)
        let shareNodes = try await MultiplayerAX.nodes(of: sharePage, width: size.width)
        #expect(shareNodes.contains { $0.role == "AXButton" && $0.label == "Share" })
        #expect(shareNodes.contains { $0.role == "AXButton" && $0.label == "Cancel" })

        if let path = ProcessInfo.processInfo.environment["NETWORK_BOUNDED_FORM_RENDER_DIR"] {
            let folder = URL(fileURLWithPath: path, isDirectory: true)
            try await ShellRenderTests.write(invitePage, "people-invite", theme: .console, to: folder, size: size)
            try await ShellRenderTests.write(sharePage, "network-share", theme: .console, to: folder, size: size)
        }
    }
}
