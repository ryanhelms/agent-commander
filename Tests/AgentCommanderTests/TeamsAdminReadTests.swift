import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite struct TeamsAdminReadTests {
    private let studio = TeamsAdminScope(server: "studio", viewer: "ryan")
    private let lab = TeamsAdminScope(server: "lab", viewer: "ryan")

    @Test func policyAndRosterFinishIndependentlyAndKeepTheirOwnLastValue() async throws {
        let policies = TeamsAdminReads<String>()
        let rosters = TeamsAdminReads<String>()
        let hold = HeldAdminRead()
        let policy = Task { await policies.read(studio, whileCurrent: { true }, fetch: { await hold.read() }) }
        try #require(await eventually { hold.waits })

        let roster = await rosters.read(studio, whileCurrent: { true }, fetch: { .loaded("Members and devices") })
        #expect(roster == "Members and devices")
        #expect(rosters.snapshot(for: studio).phase == .ready)
        #expect(policies.snapshot(for: studio).phase == .loading)
        hold.finish(.failed("Policy unavailable."))
        #expect(await policy.value == nil)
        #expect(policies.snapshot(for: studio).phase == .failed("Policy unavailable."))
        #expect(rosters.snapshot(for: studio).value == "Members and devices")

        _ = await policies.read(studio, whileCurrent: { true }, fetch: { .loaded("Policy") })
        _ = await rosters.read(studio, whileCurrent: { true }, fetch: { .failed("Roster unavailable.") })
        #expect(policies.snapshot(for: studio).phase == .ready)
        #expect(rosters.snapshot(for: studio).phase == .failed("Roster unavailable."))
        #expect(rosters.snapshot(for: studio).value == "Members and devices")
    }

    @Test func anOldReadCannotOverwriteANewerAnswerOrCrossAnAccountChange() async throws {
        let reads = TeamsAdminReads<String>()
        let hold = HeldAdminRead()
        let first = Task { await reads.read(studio, whileCurrent: { true }, fetch: { await hold.read() }) }
        try #require(await eventually { hold.waits })
        _ = await reads.read(studio, whileCurrent: { true }, fetch: { .loaded("new reply") })
        hold.finish(.loaded("old reply"))
        #expect(await first.value == nil)
        #expect(reads.snapshot(for: studio).value == "new reply")
        #expect(reads.snapshot(for: lab).value == nil)

        let another = TeamsAdminScope(server: studio.server, viewer: "mira")
        let blocked = HeldAdminRead()
        var viewer = studio
        let crossing = Task { await reads.read(studio, whileCurrent: { viewer == studio }, fetch: { await blocked.read() }) }
        try #require(await eventually { blocked.waits })
        viewer = another
        _ = await reads.read(another, whileCurrent: { viewer == another }, fetch: { .loaded("mira's reply") })
        blocked.finish(.loaded("ryan's late reply"))
        #expect(await crossing.value == nil)
        #expect(reads.snapshot(for: another).value == "mira's reply")
        #expect(reads.snapshot(for: studio).value == nil)
    }

    @Test func retryTargetsOnlyTheFailedSectionOfTheSelectedAdministrator() async throws {
        let state = TeamsPagesState()
        var content = TeamsPagesContent(servers: [server(studio), server(lab)])
        content.servers[0].policyRead = .failed("Policy unavailable.")
        content.servers[1].requestsRead = .failed("Requests unavailable.")
        let hold = HeldAdminRead()
        var calls: [TeamsAdminSection] = []
        var scopes: [TeamsAdminScope] = []
        var actions = TeamsPageActions()
        actions.retryAdmin = { section, scope in
            calls.append(section)
            scopes.append(scope)
            _ = await hold.read()
        }
        func send(_ intent: TeamsIntent) { state.send(intent, in: content, through: actions, go: { _ in }) }
        send(.chooseAdminServer(studio.server))
        send(.retryAdmin(.roster, server: studio.server))
        send(.retryAdmin(.requests, server: lab.server))
        send(.retryAdmin(.policy, server: studio.server))
        send(.retryAdmin(.policy, server: studio.server))
        try #require(await eventually { hold.waits })
        #expect(calls == [.policy] && scopes == [studio])
        #expect(state.failure == nil && state.results.running.isEmpty)
        hold.finish(.loaded("Policy"))

        let next = HeldAdminRead()
        actions.retryAdmin = { section, scope in
            calls.append(section)
            scopes.append(scope)
            _ = await next.read()
        }
        send(.chooseAdminServer(lab.server))
        send(.retryAdmin(.requests, server: lab.server))
        try #require(await eventually { next.waits })
        #expect(calls == [.policy, .requests] && scopes == [studio, lab])
        next.finish(.loaded("Requests"))
    }

    @Test func aPolicyRefreshPreservesLocalEditsAndCannotApplyThemToAnotherScope() {
        let state = TeamsPagesState()
        let before = TeamsSample.policy
        let basis = MultiplayerPolicyDraft(before)
        var next = before
        next.directory.toggle()
        next.retentionDays = 60
        state.chooseAdmin(studio, saved: before)
        state.drafts.policy.retentionDays = "90"
        state.selection.confirming = .setPolicy(server: studio.server)
        state.applyAdminPolicy(next, to: studio, over: basis)
        #expect(state.drafts.policy.directory == next.directory)
        #expect(state.drafts.policy.retentionDays == "90")
        #expect(state.selection.confirming == nil)

        state.chooseAdmin(lab, saved: before)
        state.drafts.policy.retentionDays = "120"
        state.applyAdminPolicy(next, to: studio, over: basis)
        #expect(state.drafts.policy.retentionDays == "120" && state.drafts.policy.directory == before.directory)

        let another = TeamsAdminScope(server: lab.server, viewer: "mira")
        state.chooseAdmin(another, saved: next)
        #expect(state.drafts.policy.retentionDays == "60")
        state.applyAdminPolicy(before, to: lab, over: MultiplayerPolicyDraft(next))
        #expect(state.drafts.policy.retentionDays == "60")
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["TEAMS_ADMIN_RENDER_DIR"] != nil))
    func drawsFailureBesideHealthySections() async throws {
        let folder = URL(fileURLWithPath: try #require(ProcessInfo.processInfo.environment["TEAMS_ADMIN_RENDER_DIR"]),
                         isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = TeamsPreviewState(place: TeamsPlace.admin)
        var content = preview.content
        let index = try #require(content.servers.firstIndex { $0.id == TeamsSample.studio })
        content.servers[index].policy = nil
        content.servers[index].policyRead = .failed("The relay timed out.")
        content.servers[index].requests = nil
        content.servers[index].requestsRead = .failed("The relay didn’t return the list.")
        let page = TeamsAdminPage(pages: preview.state.pages(content, through: TeamsPageActions(), go: { _ in }))
        for width in [1_280.0, 800.0] {
            try await ShellRenderTests.write(page, "teams-admin-partial-\(Int(width))", theme: .console, to: folder,
                                             size: CGSize(width: width, height: 800))
        }
    }

    private func server(_ scope: TeamsAdminScope) -> TeamsPagesContent.Server {
        TeamsPagesContent.Server(id: scope.server, name: scope.server, handle: scope.viewer, isAdmin: true)
    }

    private func eventually(_ condition: () -> Bool) async -> Bool {
        let clock = ContinuousClock(), end = clock.now + .seconds(2)
        while !condition(), clock.now < end { await Task.yield() }
        return condition()
    }
}

@MainActor private final class HeldAdminRead {
    enum Reply: Sendable {
        case loaded(String)
        case failed(String)
    }

    private var continuation: CheckedContinuation<Reply, Never>?
    var waits: Bool { continuation != nil }

    func read() async -> MultiplayerLoad<String> {
        let response = await withCheckedContinuation { continuation = $0 }
        switch response {
        case .loaded(let value): return .loaded(value)
        case .failed(let reason): return .failed(reason)
        }
    }

    func finish(_ response: Reply) {
        guard let continuation else {
            Issue.record("The section’s read did not start.")
            return
        }
        self.continuation = nil
        continuation.resume(returning: response)
    }
}
