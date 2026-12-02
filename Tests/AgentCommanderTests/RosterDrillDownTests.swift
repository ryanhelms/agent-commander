import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// A run roster's worker rows and the card each opens (spec section E, "Run roster": "a row opens
// its worker card"). The roster has the fields `commander_status` sends, from the status
// projection in `internal/mcpbridge/server.go` (`projectStatus`): each worker's `id`, `parent_id`,
// `role`, `name`, `task`, `state`, `host`, `connection`, `worktree`, `result`, `error`, `handoff`
// and `control`. The two workers are the scoped fixture of #72, where activating the Alpha row
// opened nothing although Source held each worker's task and branch.

private let roster = #"""
{"id":"run-7","project":"agent-commander","path":"/p","task":"Ship the release","client":"claude",
 "coordinator_id":"w-lead","status":"running",
 "workers":[
  {"id":"w-lead","role":"coordinator","name":"Lead","task":"Coordinate","state":"working","host":"local","worktree":"/p"},
  {"id":"w-alpha","parent_id":"w-lead","role":"worker","name":"Alpha","task":"Fix the parser","state":"completed",
   "host":"local","connection":"acp","worktree":"/p/alpha","result":"Parser fixed","control":{"held":false}},
  {"id":"w-beta","parent_id":"w-lead","role":"worker","name":"Alpha","task":"Write the docs","state":"failed",
   "host":"studio","worktree":"/p/beta","error":"Tests failed"}
 ],
 "requests":[]}
"""#

private func workers(_ json: String = roster) throws -> [OrderedJSON] {
    let value = try #require(OrderedJSON.read(json)?.value)
    return try #require(value["workers"]?.items)
}

@Suite struct RosterDrillDownTests {
    @Test func theStatusResultDrawsAsARoster() throws {
        let payload = ResultPayload.read(roster, cut: .complete)
        let selection = ResultShape.select(tool: "commander_status", payload: payload, resultText: roster, failed: false)
        #expect(selection.shape == .runRoster)
    }

    @Test func eachRowOpensItsWorkerByExactID() throws {
        let list = try workers()
        #expect(RosterDrillDown.rowIDs(list) == ["w-lead", "w-alpha", "w-beta"])
        // Two workers share the name Alpha. Each row still opens its own worker.
        #expect(RosterDrillDown.row("w-alpha", in: list) == 1)
        #expect(RosterDrillDown.row("w-beta", in: list) == 2)
        #expect(RosterDrillDown.row("Alpha", in: list) == nil)
        #expect(RosterDrillDown.row("w-alph", in: list) == nil)
    }

    @Test func theCardHoldsOnlyThatWorkersFields() throws {
        let list = try workers()
        let alpha = RosterDrillDown.card(1, in: list)
        #expect(alpha.map(\.key) == ["name", "role", "parent", "parent_id", "state", "task", "host", "connection",
                                     "worktree", "result", "id", "control"])
        #expect(alpha.first { $0.key == "task" }?.value == .string("Fix the parser"))
        #expect(alpha.first { $0.key == "id" }?.value == .string("w-alpha"))
        // The parent is named from the one row with exactly the parent's ID.
        #expect(alpha.first { $0.key == "parent" }?.value == .string("Lead"))
        // No field another worker holds, and none the record does not hold.
        #expect(!alpha.contains { $0.value == .string("Write the docs") })
        #expect(!alpha.contains { ["branch", "client", "created_at", "error"].contains($0.key) })

        let beta = RosterDrillDown.card(2, in: list)
        #expect(beta.first { $0.key == "task" }?.value == .string("Write the docs"))
        #expect(beta.first { $0.key == "error" }?.value == .string("Tests failed"))
        #expect(!beta.contains { $0.key == "result" })

        // The coordinator has no parent, so its card names none.
        #expect(!RosterDrillDown.card(0, in: list).contains { $0.key == "parent" || $0.key == "parent_id" })
        #expect(RosterDrillDown.labels["name"] == "Worker" && RosterDrillDown.labels["id"] == "Worker ID")
    }

    @Test func aRowWithoutAnExactIDOpensNothing() throws {
        let list = try workers(#"""
            {"status":"running","workers":[
              {"name":"none","state":"working"},
              {"id":"","name":"empty","state":"working"},
              {"id":"w-1","name":"first","state":"working"},
              {"id":"w-1","name":"second","state":"working"},
              {"id":7,"name":"number","state":"working"},
              {"id":"w-2","name":"only","state":"working","parent_id":"w-1"}
            ]}
            """#)
        #expect(RosterDrillDown.rowIDs(list) == [nil, nil, nil, nil, nil, "w-2"])
        #expect(RosterDrillDown.card(0, in: list).isEmpty && RosterDrillDown.card(2, in: list).isEmpty)
        #expect(RosterDrillDown.row("w-1", in: list) == nil)
        // A parent ID two rows share names no parent.
        #expect(!RosterDrillDown.card(5, in: list).contains { $0.key == "parent" })
        #expect(RosterDrillDown.card(5, in: list).first { $0.key == "parent_id" }?.value == .string("w-1"))
        #expect(RosterDrillDown.card(9, in: list).isEmpty)
    }

    @Test func aShortenedValueKeepsItsTagInTheCard() throws {
        let mark = PrettyJSON.storedMark
        let json = #"{"status":"running","workers":[{"id":"w-a","name":"a","state":"working","result":"kept"# + mark + #""}]}"#
        let list = try workers(json)
        let shortened = ShortenedPaths(paths: [["0", "result"]])
        let card = RosterDrillDown.card(0, in: list, shortened: shortened)
        let result = try #require(card.first { $0.key == "result" })
        #expect(result.isShortened)
        #expect(!(card.first { $0.key == "name" }?.isShortened ?? true))
    }

    @Test func aShortenedIdentifierOrDuplicatedIDFieldCannotOpenACard() throws {
        let mark = PrettyJSON.storedMark
        let list = try workers("""
            {"workers":[{"id":"w-partial\(mark)","name":"partial"},
                        {"id":"w-one","id":"w-two","name":"ambiguous"},
                        {"id":"w-three","name":"exact"}]}
            """)
        let shortened = ShortenedPaths(paths: [["0", "id"]])
        #expect(RosterDrillDown.rowIDs(list, shortened: shortened) == [nil, nil, "w-three"])
        #expect(RosterDrillDown.card(0, in: list, shortened: shortened).isEmpty)
        #expect(RosterDrillDown.row("w-one", in: list) == nil)
    }

    @Test func aWorkerNameAndTheAnonymousIDFallbackUseMaskingForHelpAndAccessibility() throws {
        let fixtureName = "Bearer synthetic-worker-name"
        let fixtureID = "sk-synthetic-worker-id-12345"
        let list = try workers("""
            {"workers":[{"id":"w-name","name":"\(fixtureName)"},{"id":"\(fixtureID)"}]}
            """)
        #expect(RosterDrillDown.displayName(list[0], hidesSecrets: false) == fixtureName)
        #expect(RosterDrillDown.displayName(list[1], hidesSecrets: false) == fixtureID)
        #expect(RosterDrillDown.displayName(list[0], hidesSecrets: true) == SecretValues.hidden(fixtureName))
        #expect(RosterDrillDown.displayName(list[1], hidesSecrets: true) == SecretValues.hidden(fixtureID))
        #expect(RosterDrillDown.card(1, in: list).first { $0.key == "id" }?.value == .string(fixtureID))
    }

    @Test @MainActor func theRosterTableIsOptInSoOtherTablesHaveNoRowAction() {
        let table = ResultRecordTable(items: [], metrics: PrettyMetrics(.regular))
        #expect(table.rowIDs == nil && table.toggle == nil)
        #expect(RosterDrillDown.columns([.object([.init(key: "name", value: .string("a"))])]) == ["name", "role", "state", "host"])
    }
}

extension NeedsYouReviewFocusTests {
    @Test func activatingTwoRosterRowsWithTheSameNameOpensEachExactWorker() async throws {
        let list = try workers()
        let view = ResultRosterWorkers(workers: list, metrics: PrettyMetrics(.regular), hidesSecrets: true)
        let window = try await Self.host(view, width: 760)
        defer { window.close() }
        let host = try #require(window.contentView)
        (NSApp as NSObject).perform(NSSelectorFromString("accessibilitySetValue:forAttribute:"), with: true as NSNumber,
                                   with: "AXEnhancedUserInterface" as NSString)
        _ = host.accessibilityChildren()
        _ = window.accessibilityChildren()
        try await Self.settle(window)

        func tree() -> [MultiplayerAXNode] {
            var nodes: [MultiplayerAXNode] = []
            MultiplayerAX.tree(host, into: &nodes)
            return nodes
        }
        func press(_ index: Int) throws {
            let rows = tree().filter { $0.role == "AXButton" && $0.label == "Worker Alpha" }
            try #require(rows.count == 2)
            let button = try #require(rows[index].object)
            let selector = NSSelectorFromString("accessibilityPerformPress")
            try #require(button.responds(to: selector))
            _ = button.perform(selector)
        }
        func shows(_ text: String) -> Bool {
            tree().contains { ($0.label + $0.value).contains(text) }
        }

        try press(0)
        let alpha = try await Self.wait(in: window, upTo: .seconds(5)) { shows("Fix the parser") }
        #expect(alpha)
        #expect(!shows("Write the docs"))

        try press(1)
        let beta = try await Self.wait(in: window, upTo: .seconds(5)) { shows("Write the docs") }
        #expect(beta)
        #expect(!shows("Fix the parser"))

        try press(1)
        #expect(try await Self.wait(in: window, upTo: .seconds(5)) { !shows("Write the docs") })
    }
}
