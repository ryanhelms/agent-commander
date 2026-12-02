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
