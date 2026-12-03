import AppKit
import Observation
import SwiftUI
import Synchronization
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct TeamsAdminConfirmationTests {
    enum Moderation: CaseIterable, Sendable {
        case suspendMember
        case revokeDevice

        var target: String {
            switch self {
            case .suspendMember: "fixture-bo"
            case .revokeDevice: "d-device/1"
            }
        }

        var resultSubject: String {
            switch self {
            case .suspendMember: "member"
            case .revokeDevice: "device"
            }
        }

        var keep: String {
            switch self {
            case .suspendMember: "Keep member"
            case .revokeDevice: "Keep device"
            }
        }

        var confirm: String {
            switch self {
            case .suspendMember: "Suspend fixture-bo"
            case .revokeDevice: "Revoke Desk iPad"
            }
        }

        var method: String {
            switch self {
            case .suspendMember: "POST"
            case .revokeDevice: "DELETE"
            }
        }

        var path: String {
            switch self {
            case .suspendMember: "/v1/admin/members/fixture-bo/suspend"
            case .revokeDevice: "/v1/admin/devices/d-device%2F1"
            }
        }

        func ask(on server: String) -> TeamsIntent {
            switch self {
            case .suspendMember: .askSuspend(target, server: server)
            case .revokeDevice: .askRevoke(target, server: server)
            }
        }

        func question(relay: String) -> String {
            switch self {
            case .suspendMember: "Suspend fixture-bo on \(relay)?"
            case .revokeDevice: "Revoke Desk iPad, fixture-bo’s device, on \(relay)?"
            }
        }
    }

    private struct Relay {
        var viewer = "fixture-ada"
        var suspended = false
        var revoked = false

        var status: String { #"{"online":true,"signedIn":true,"handle":"\#(viewer)"}"# }

        var roster: String {
            let devices = revoked || suspended ? "[]" : #"[{"id":"d-device/1","name":"Desk iPad","owner":"fixture-bo","online":true}]"#
            return #"{"members":[{"handle":"\#(viewer)","admin":true},{"handle":"fixture-bo","suspended":\#(suspended)}],"devices":\#(devices)}"#
        }
    }

    private final class RelayFixture: Sendable {
        let state = Mutex(Relay())
    }

    @Test(.timeLimit(.minutes(1)), arguments: Moderation.allCases)
    func namedConfirmationKeepsOrActsOnExactlyOneRelayTarget(_ operation: Moderation) async throws {
        let relay = RelayFixture()
        let (model, helper) = await fixture(relay)
        defer { model.close() }
        let server = MultiplayerTeamsFixture.home
        let live = TeamsPagesLiveState()
        let actions = live.actions(model, share: { _, _ in }, requestAccess: { _, _ in })
        func page() -> TeamsPages { adminPage(live, model, actions) }

        await live.read(place: TeamsPlace.admin, model: model)
        let listed = try #require(page().content.server(server))
        try #require(listed.rosterRead == .ready)
        #expect(model.remote.devices.map(\.id) == ["phone-local"])
        #expect(listed.devices.map(\.id) == ["d-device/1"])
        page().send(operation.ask(on: server))
        let confirmation = page()
        try #require(confirmation.selection.confirming != nil)
        let nodes = try await MultiplayerAX.nodes(
            of: ThemeCanvas { TeamsAdminPage(pages: confirmation) }.frame(width: 1280, height: 1200),
            width: 1280
        )
        #expect(nodes.contains { ($0.label + $0.value).contains(operation.question(relay: listed.name)) })
        #expect(nodes.contains { $0.role == NSAccessibility.Role.button.rawValue && $0.label == operation.keep })
        #expect(nodes.contains { $0.role == NSAccessibility.Role.button.rawValue && $0.label == operation.confirm })
        #expect(!nodes.contains { ($0.label + $0.value).contains("Local phone") })
        #expect(writes(helper).isEmpty)

        // Send the same intents as the mounted Keep and Confirm buttons.
        confirmation.send(.cancelConfirmation)
        #expect(live.pages.selection.confirming == nil)
        #expect(writes(helper).isEmpty)
        page().send(operation.ask(on: server))
        let before = helper.all.filter { $0.verb == .adminMembers }.count
        page().send(.confirm)
        let result = try #require(await completion(live, operation, on: server))
        #expect(result.isDone && result.id == operation.target && result.server == server)
        let sent = writes(helper)
        #expect(sent.count == 1)
        #expect(sent.first?.method == operation.method && sent.first?.path == operation.path)
        #expect(sent.first?.input.firstText("server") == server)
        #expect(helper.all.filter { $0.verb == .adminMembers }.count == before + 1)
        #expect(model.remote.devices.map(\.id) == ["phone-local"])
    }

    @Test(.timeLimit(.minutes(1)), arguments: Moderation.allCases)
    func aConfirmationRenderedForAnotherViewerDoesNotSend(_ operation: Moderation) async throws {
        let relay = RelayFixture()
        let (model, helper) = await fixture(relay)
        defer { model.close() }
        let server = MultiplayerTeamsFixture.home
        let live = TeamsPagesLiveState()
        let actions = live.actions(model, share: { _, _ in }, requestAccess: { _, _ in })
        await live.read(place: TeamsPlace.admin, model: model)
        let oldPage = adminPage(live, model, actions)
        try #require(oldPage.content.server(server)?.rosterRead == .ready)
        oldPage.send(operation.ask(on: server))
        let confirmation = adminPage(live, model, actions)
        try #require(confirmation.selection.confirming != nil)

        // Refresh the live account without asking the old view to resynchronize its selection.
        // The saved closure is what a confirmation from that old view would send.
        relay.state.withLock { $0.viewer = "fixture-cy" }
        let session = try #require(model.session(server))
        await session.refresh()?.value
        await model.settle()
        try #require(live.adminScope(server, model) == TeamsAdminScope(server: server, viewer: "fixture-cy"))
        confirmation.send(.confirm)
        let result = try #require(await completion(live, operation, on: server))
        #expect(result.reason?.contains("The administrator for") == true)
        #expect(writes(helper).isEmpty)
    }

    private func fixture(_ relay: RelayFixture) async -> (MultiplayerModel, RoutedMultiplayerHelper) {
        await MultiplayerTeamsFixture.model { call in
            switch call.verb {
            case .status:
                return relay.state.withLock { $0.status }
            case .adminMembers:
                return relay.state.withLock { $0.roster }
            case .remoteDevices:
                return #"{"running":false,"devices":[{"id":"phone-local","name":"Local phone"}]}"#
            case .relay where call.method == "POST" && call.path == Moderation.suspendMember.path:
                relay.state.withLock { $0.suspended = true }
                return "{}"
            case .relay where call.method == "DELETE" && call.path == Moderation.revokeDevice.path:
                relay.state.withLock { $0.revoked = true }
                return "{}"
            default:
                return nil
            }
        }
    }

    private func adminPage(_ live: TeamsPagesLiveState, _ model: MultiplayerModel, _ actions: TeamsPageActions) -> TeamsPages {
        live.pages.pages(live.content(model), place: TeamsPlace.admin, through: actions, go: { _ in })
    }

    private func writes(_ helper: RoutedMultiplayerHelper) -> [RoutedMultiplayerHelper.Call] {
        helper.all.filter { $0.verb == .relay && $0.path.hasPrefix("/v1/admin/") && ["POST", "DELETE"].contains($0.method) }
    }

    private func completion(_ live: TeamsPagesLiveState, _ operation: Moderation, on server: String) async -> NetworkActionResult? {
        let key = TeamsKey.result(operation.resultSubject, TeamsKey.make(operation.target, on: server))
        let results = live.pages.results
        while results.results[key] == nil {
            let (changes, signal) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
            withObservationTracking { _ = results.results[key] } onChange: {
                signal.yield()
                signal.finish()
            }
            var waiting = changes.makeAsyncIterator()
            guard await waiting.next(isolation: MainActor.shared) != nil else { return nil }
        }
        return results.results[key]
    }
}
