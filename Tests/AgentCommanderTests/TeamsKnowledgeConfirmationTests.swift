import AppKit
import Observation
import SwiftUI
import Synchronization
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct TeamsKnowledgeConfirmationTests {
    enum RelayChange: CaseIterable, Sendable {
        case latestAdvanced
        case namedVersionChanged
        case namedVersionDisappeared

        fileprivate var versions: String {
            switch self {
            case .latestAdvanced:
                Self.list(Self.version(4, "Newest steps"), Self.third, Self.second)
            case .namedVersionChanged:
                Self.list(Self.third, Self.version(2, "Replacement text"))
            case .namedVersionDisappeared:
                Self.list(Self.third)
            }
        }

        fileprivate static let second = version(2, "Exact version two")
        fileprivate static let third = version(3, "Triage steps")

        fileprivate static func list(_ rows: String...) -> String {
            #"{"versions":[\#(rows.joined(separator: ","))]}"#
        }

        private static func version(_ number: Int, _ content: String) -> String {
            #"{"id":"kn-1","kind":"skill","name":"triage","content":"\#(content)","visibility":"server","version":\#(number)}"#
        }
    }

    @Test(.timeLimit(.minutes(1)), arguments: RelayChange.allCases)
    func aPresentedConfirmationInstallsOnlyTheVersionItNamed(_ change: RelayChange) async throws {
        let versionsPath = "/v1/knowledge/kn-1/versions"
        let response = Mutex(RelayChange.list(RelayChange.third, RelayChange.second))
        let (model, helper) = await MultiplayerTeamsFixture.model { call in
            if call.verb == .relay, call.method == "GET", call.path == versionsPath {
                return response.withLock { $0 }
            }
            if call.verb == .knowledgeInstall {
                return #"{"installed":"/fixture/.claude/skills/triage/SKILL.md"}"#
            }
            return nil
        }
        defer { model.close() }

        let server = MultiplayerTeamsFixture.home
        let key = TeamsKey.make("kn-1", on: server)
        let place = TeamsPlace.knowledge
        let live = TeamsPagesLiveState()
        let actions = live.actions(model, share: { _, _ in }, requestAccess: { _, _ in })
        func page() -> TeamsPages {
            live.pages.pages(live.content(model), place: place, through: actions, go: { _ in })
        }

        page().send(.openKnowledge(key))
        await live.read(place: place, model: model)
        let listed = try #require(live.content(model).item(key)?.item)
        let chosen = live.content(model).reading(listed, version: 2, on: server)
        try #require(chosen.version == 2 && chosen.content == "Exact version two")
        page().send(.readVersion(2))
        page().send(.askInstall(chosen, server: server))
        guard case .install(let draft)? = live.pages.selection.confirming else {
            Issue.record("Missing confirmation for version 2")
            return
        }
        #expect(draft.reading == chosen)
        #expect(helper.relays("GET").filter { $0.path == versionsPath }.count == 1)
        #expect(helper.last(.knowledgeInstall) == nil)

        // Read the mounted confirmation before changing the relay. Then dispatch the same
        // intent as its Install skill button to exercise the live fresh-read boundary.
        let nodes = try await MultiplayerAX.nodes(
            of: ThemeCanvas { TeamsKnowledgePage(pages: page()) }.frame(width: 1200, height: 900),
            width: 1200
        )
        #expect(nodes.contains { $0.label.contains("2. The latest is 3.") || $0.value.contains("2. The latest is 3.") })
        try #require(nodes.contains { $0.role == NSAccessibility.Role.button.rawValue && $0.label == "Install skill" })
        response.withLock { $0 = change.versions }
        page().send(.confirm)
        try #require(live.pages.selection.confirming == nil)

        let resultKey = TeamsKey.result("install", key)
        let result = try #require(await waitForResult(in: live.pages.results, key: resultKey))
        let calls = helper.all.filter { $0.path == versionsPath || $0.verb == .knowledgeInstall }
        #expect(calls.prefix(2).map(\.path) == [versionsPath, versionsPath])
        #expect(calls.prefix(2).map { $0.input.firstText("server") } == [server, server])
        #expect(result.id == "kn-1" && result.server == server)
        switch change {
        case .latestAdvanced:
            #expect(result.isDone)
            #expect(live.versions[key]?.value?.first?.version == 4)
            #expect(calls.map(\.verb) == [.relay, .relay, .knowledgeInstall])
            #expect(calls.last?.input.firstText("server") == server)
            // The helper takes the chosen record's bytes. It does not take a version number.
            #expect(calls.last?.input["item"] == chosen.installItem)
        case .namedVersionChanged:
            #expect(result.reason?.contains("Version 2 of triage changed") == true)
            #expect(calls.map(\.verb) == [.relay, .relay])
        case .namedVersionDisappeared:
            #expect(result.reason?.contains("Couldn’t find version 2 of triage") == true)
            #expect(calls.map(\.verb) == [.relay, .relay])
        }
    }

    private func waitForResult(in results: NetworkRowResults, key: String) async -> NetworkActionResult? {
        while results.results[key] == nil {
            let (changes, continuation) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
            withObservationTracking { _ = results.results[key] } onChange: {
                continuation.yield()
                continuation.finish()
            }
            var waiting = changes.makeAsyncIterator()
            guard await waiting.next(isolation: MainActor.shared) != nil else { return nil }
        }
        return results.results[key]
    }
}
