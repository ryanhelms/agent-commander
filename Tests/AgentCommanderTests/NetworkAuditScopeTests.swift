import Foundation
import Testing
@testable import AgentCommander

/// Records Audit reads at the helper boundary and lets tests answer them in either order.
private actor AuditReadFixture: MultiplayerHelper {
    struct Query: Equatable {
        let server: String?
        let resource: String?
    }

    private(set) var queries: [Query] = []
    private var pending: [Int: CheckedContinuation<MultiplayerHelperOutput, Never>] = [:]

    func run(verb: MultiplayerVerb, input: Data) async throws -> MultiplayerHelperOutput {
        guard verb == .audit else { return MultiplayerFixture.output(#"{"ok":true,"data":{}}"#) }
        let request = try JSONDecoder().decode(MultiplayerJSON.self, from: input)
        let index = queries.count
        queries.append(Query(server: request.firstText("server"), resource: request.firstText("resource")))
        return await withCheckedContinuation { pending[index] = $0 }
    }

    func waitForQueries(_ count: Int) async throws -> [Query] {
        let clock = ContinuousClock()
        let end = clock.now + .seconds(10)
        while queries.count < count && clock.now < end {
            try await clock.sleep(for: .milliseconds(10))
        }
        return queries
    }

    func answer(_ index: Int, _ response: String) {
        pending.removeValue(forKey: index)?.resume(returning: MultiplayerFixture.output(response))
    }

    func finish() {
        for index in Array(pending.keys) {
            answer(index, #"{"ok":true,"data":{"entries":[]}}"#)
        }
    }
}

@MainActor @Suite struct NetworkAuditScopeTests {
    @Test func aLinkedAuditUsesOnlyTheExactVisibleResourceAndViewer() async throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("audit-link-\(UUID())")
        let model = try await MultiplayerRemoteTests.fixtureModel("network-audit-link", in: directory)
        defer {
            model.close()
            try? FileManager.default.removeItem(at: directory)
        }
        let state = NetworkPagesLiveState()
        let (intents, actions) = NetworkPagesLiveTests.pages(model, state)
        let server = MultiplayerRemoteTests.home
        let resource = "res-2"
        let link = try #require(NetworkAuditLink(server: server, resource: resource))
        let elsewhere = try #require(NetworkAuditLink(server: "unknown-relay", resource: resource))
        let viewer = try #require(model.threadViewer(on: server))
        let tray = model.route

        state.open(linkedAudit: elsewhere, viewer: nil, grace: .zero)
        intents.resolveLinkedAudit()
        await NetworkPagesLiveTests.settle(model) { state.linkedAudit?.isSettled == true }
        #expect(state.linkedAudit?.link == elsewhere)
        #expect(state.route == .home && state.audit == .loading)
        actions.reload()
        #expect(state.route == .home && state.audit == .loading)

        let previous = NetworkThreadViewer(session: viewer.session, handle: "previous-account")
        state.open(linkedAudit: link, viewer: previous)
        intents.resolveLinkedAudit()
        #expect(state.route == .home && state.audit == .loading)

        state.open(linkedAudit: link, viewer: nil)
        intents.resolveLinkedAudit()
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
        #expect(state.linkedAudit?.viewer == viewer)
        #expect(state.route == .share(server, .audit(resource: resource)))
        #expect(state.audit.value?.map(\.request) == ["rq-in-9", "rq-in-8", "rq-in-6"])

        intents.openLinkedAudit("res-1", on: server)
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
        #expect(state.route == .share(server, .audit(resource: "res-1")))
        #expect(state.audit.value?.map(\.request) == ["rq-in-7"])
        #expect(model.route == tray)

        let file = directory.appendingPathComponent("state.json")
        var fixture = try #require(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? [String: Any])
        var profiles = fixture["profiles"] as? [String: [String: Any]] ?? [:]
        profiles[server, default: [:]]["handle"] = "next-audit-viewer"
        fixture["profiles"] = profiles
        try JSONSerialization.data(withJSONObject: fixture).write(to: file, options: .atomic)
        await model.session(server)?.refresh()?.value
        try #require(model.threadViewer(on: server)?.handle == "next-audit-viewer")
        let afterChange = NetworkPagesContent(model: model, state: state)
        #expect(afterChange.route == .home && afterChange.audit.value == nil)
        intents.resolveLinkedAudit()
        actions.reload()
        #expect(state.route == .home && state.audit == .loading)
        #expect(state.linkedAudit?.viewer == viewer)
        #expect(model.route == tray)
    }

    @Test func selectingTheSameResourceOnAnotherServerKeepsOnlyThatServersReply() async throws {
        let helper = AuditReadFixture()
        let model = MultiplayerModel(client: MultiplayerClient(helper: helper))
        defer { Task { await helper.finish() } }
        let state = NetworkPagesLiveState()
        let (_, actions) = NetworkPagesLiveTests.pages(model, state)
        model.startAddServer()
        let tray = model.route

        actions.openAudit("shared/resource", "studio")
        let first = try await helper.waitForQueries(1)
        #expect(first == [.init(server: "studio", resource: "shared/resource")])

        actions.openAudit("shared/resource", "lab")
        let both = try await helper.waitForQueries(2)
        #expect(both == [.init(server: "studio", resource: "shared/resource"), .init(server: "lab", resource: "shared/resource")])
        #expect(state.route == .share("lab", .audit(resource: "shared/resource")))
        #expect(state.audit == .loading)
        await helper.answer(1, #"{"ok":true,"data":{"entries":[{"request":"lab-request","resource":"shared/resource"}]}}"#)
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
        #expect(state.audit.value?.map(\.request) == ["lab-request"])

        await helper.answer(0, #"{"ok":true,"data":{"entries":[{"request":"late-studio-request","resource":"shared/resource"}]}}"#)
        try await Task.sleep(for: .milliseconds(60))
        #expect(state.audit.value?.map(\.request) == ["lab-request"])
        #expect(state.route == .share("lab", .audit(resource: "shared/resource")))
        #expect(model.route == tray)
    }

    @Test func anUnavailableResourceStaysTheSelectedScopeAndRetryDoesNotWidenIt() async throws {
        let helper = AuditReadFixture()
        let model = MultiplayerModel(client: MultiplayerClient(helper: helper))
        defer { Task { await helper.finish() } }
        let state = NetworkPagesLiveState()
        let (_, actions) = NetworkPagesLiveTests.pages(model, state)

        actions.openAudit("gone/resource", "studio")
        let first = try await helper.waitForQueries(1)
        #expect(first == [.init(server: "studio", resource: "gone/resource")])
        await helper.answer(0, #"{"ok":false,"error":"That resource is not available."}"#)
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
        #expect(state.route == .share("studio", .audit(resource: "gone/resource")))
        #expect(state.audit.failure != nil && state.audit.value == nil)

        actions.reload()
        let retries = try await helper.waitForQueries(2)
        #expect(retries == [.init(server: "studio", resource: "gone/resource"), .init(server: "studio", resource: "gone/resource")])
        await helper.answer(1, #"{"ok":true,"data":{"entries":[]}}"#)
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
        #expect(state.audit.value?.isEmpty == true)
        #expect(state.route == .share("studio", .audit(resource: "gone/resource")))

        actions.openAudit("", "studio")
        let every = try await helper.waitForQueries(3)
        #expect(every.last == .init(server: "studio", resource: nil))
        #expect(state.route == .share("studio", .audit(resource: "")))
        await helper.answer(2, #"{"ok":true,"data":{"entries":[]}}"#)
        await NetworkPagesLiveTests.settle(model) { state.audit != .loading }
    }
}
