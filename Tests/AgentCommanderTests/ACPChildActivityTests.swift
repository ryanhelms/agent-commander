import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// ACP child sessions in Pretty (spec sections G and H): the service's typed `metadata.acp.child`
// reference becomes one background job line per child, by its opaque ID, and a declined child
// permission becomes its own blocked line, by its cursor. The events are the service's
// projection of console `output` events: role `system`, the bracketed text, the reference.

private let alpha = String(repeating: "a1", count: 32)
private let beta = String(repeating: "b2", count: 32)

private func message(_ sequence: Int, role: String, _ text: String, acp: String? = nil) throws -> AGUIMessage {
    let metadata = acp.map { #","metadata":{"acp":\#($0)}"# } ?? ""
    return try JSONDecoder().decode(AGUIMessage.self, from: Data(
        #"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)"\#(metadata)}"#.utf8))
}

/// A child event. `state` is the JSON member's value as written, or nil to leave it out.
private func child(_ sequence: Int, _ id: String, state: String?, kind: String = "subagent_update",
                   source: String = "live", cursor: String? = nil) throws -> AGUIMessage {
    let member = state.map { #","state":\#($0)"# } ?? ""
    let text = kind == "child_permission" ? "Provider child permission declined by Commander policy" : "Provider child session"
    return try message(sequence, role: "system", text,
                       acp: #"{"source":"\#(source)","cursor":"\#(cursor ?? "c.\(sequence)")","kind":"\#(kind)","child":{"id":"\#(id)"\#(member)}}"#)
}

private func jobs(_ messages: [AGUIMessage]) -> [BackgroundJob] {
    ACPChildJobs.jobs(entries: TranscriptEntry.entries(from: messages))
}

@MainActor @Suite struct ACPChildActivityTests {
    @Test func decodesOnlyTheContractsShape() throws {
        func mark(_ kind: String, _ child: String, source: String = "live") -> ChildActivityMark? {
            let data = Data(#"{"source":"\#(source)","cursor":"c.1","kind":"\#(kind)","child":\#(child)}"#.utf8)
            guard case .object(let acp) = try? JSONDecoder().decode(AGUIValue.self, from: data) else { return nil }
            return ChildActivityMark(kind: kind, acp: acp)
        }
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"running"}"#)?.state == .running)
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"needs_action"}"#)?.state == .needsAction)
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"unset"}"#)?.state == .unset)
        let omitted = mark("subagent_update", #"{"id":"\#(alpha)"}"#)
        #expect(omitted != nil && omitted?.state == nil && omitted?.isLive == true && omitted?.cursor == "c.1")
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"running"}"#, source: "provider")?.isLive == false)
        let permission = mark("child_permission", #"{"id":"\#(alpha)","state":"blocked"}"#)
        #expect(permission?.isPermission == true && permission?.state == .blocked)
        // Rejected: a blocked state on an update, any other state on a permission, an unnamed
        // state, an ID that is not 64 lower-case hex digits, and any other kind.
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"blocked"}"#) == nil)
        #expect(mark("child_permission", #"{"id":"\#(alpha)","state":"running"}"#) == nil)
        #expect(mark("child_permission", #"{"id":"\#(alpha)"}"#) == nil)
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":"working"}"#) == nil)
        #expect(mark("subagent_update", #"{"id":"\#(alpha)","state":null}"#) == nil)
        #expect(mark("subagent_update", #"{"id":"\#(alpha.uppercased())","state":"running"}"#) == nil)
        #expect(mark("subagent_update", #"{"id":"\#(alpha.dropLast())","state":"running"}"#) == nil)
        #expect(mark("subagent_update", #"{"id":"private-child-id","state":"running"}"#) == nil)
        #expect(mark("plan_update", #"{"id":"\#(alpha)","state":"running"}"#) == nil)
        // The developer's and the agent's own messages never carry one.
        let prompt = try message(1, role: "user", "Hi", acp: #"{"source":"live","kind":"subagent_update","child":{"id":"\#(alpha)","state":"running"}}"#)
        #expect(TranscriptEntry.entries(from: [prompt]).first?.origin?.child == nil)
    }

    @Test func omittedOrMisaddressedChildEvidenceCreatesNoJob() throws {
        let noChild = try message(1, role: "system", "[ACP subagent_update] Provider child session",
                                  acp: #"{"source":"provider","cursor":"c.1","kind":"subagent_update"}"#)
        let wrongRole = try message(2, role: "tool", "An unrelated tool response",
                                     acp: #"{"source":"live","cursor":"c.2","kind":"subagent_update","child":{"id":"\#(alpha)","state":"running"}}"#)
        let noCursor = try message(3, role: "system", "Provider child permission declined by Commander policy",
                                   acp: #"{"source":"live","kind":"child_permission","child":{"id":"\#(alpha)","state":"blocked"}}"#)
        #expect(jobs([noChild, wrongRole, noCursor]).isEmpty)
        let fallback = try #require(TranscriptEntry.entries(from: [noChild]).first)
        #expect(ActivityEvent(entry: fallback)?.folds == true)
    }

    @Test func thePrettyConsoleShowsTypedChildJobsWithTheSharedBackgroundStack() async throws {
        let feed = [
            try child(1, alpha, state: #""running""#, source: "provider"),
            try child(2, alpha, state: #""blocked""#, kind: "child_permission", cursor: "denied-cursor"),
        ]
        let view = PrettyConsoleView(consoleID: "fixture-child-jobs", entries: TranscriptEntry.entries(from: feed),
                                     rawOutput: "", density: .regular)
            .frame(width: 720, height: 550)
        let nodes = try await MultiplayerAX.nodes(of: view, width: 720)
        #expect(nodes.contains { $0.label.contains("A child agent: last known running") })
        #expect(nodes.contains { $0.label.contains(ACPChildJobs.declinedSentence) })
        #expect(!nodes.contains { $0.label.contains(alpha) || $0.value.contains(alpha) })
    }

    @Test func aChildsStateIsTheLastOneItsUpdatesStated() throws {
        // Announced running, then an update with no state: still running.
        var feed = [try message(1, role: "user", "Go"), try child(2, alpha, state: #""running""#), try child(3, alpha, state: nil)]
        var list = jobs(feed)
        #expect(list.count == 1 && list[0].kind == .acpChild && list[0].state == "running")
        let running = list[0].line(connected: true)
        #expect(running.mark == .spinner && running.sentence.plain == "A child agent is working")
        // A declined permission is its own line and leaves the child running.
        feed.append(try child(4, alpha, state: #""blocked""#, kind: "child_permission"))
        list = jobs(feed)
        #expect(list.map(\.kind) == [.acpChild, .childPermission])
        #expect(list[0].state == "running")
        let declined = list[1].line(connected: true)
        #expect(declined.rank == .failed && declined.tag == .blocked)
        #expect(declined.sentence.plain == "A child session's request was declined by Commander policy")
        // `unset` clears it: no claim at all, never a spinner, never "finished".
        feed.append(try child(5, alpha, state: #""unset""#))
        let cleared = jobs(feed)[0].line(connected: true)
        #expect(cleared.mark == .hollow && cleared.sentence.plain == "A child agent: state not reported")
        // Then completed.
        feed.append(try child(6, alpha, state: #""completed""#))
        #expect(jobs(feed)[0].line(connected: true).sentence.plain == "A child agent finished")
        // A second child is its own line, where it was first named.
        feed.append(try child(7, beta, state: #""failed""#))
        list = jobs(feed)
        #expect(list.map(\.kind) == [.acpChild, .acpChild, .childPermission])
        let failed = list[1].line(connected: true)
        #expect(failed.rank == .failed && failed.tag == .failed && failed.reason == nil)
    }

    @Test func absentUnknownAndIdleStatesClaimNothing() throws {
        for (state, words) in [(nil, "A child agent: state not reported"), (#""unknown""#, "A child agent: state unknown"),
                               (#""idle""#, "A child agent is idle")] {
            let line = jobs([try child(1, alpha, state: state)])[0].line(connected: true)
            #expect(line.mark == .hollow && line.rank == .lostContact && line.sentence.plain == words)
        }
        let waiting = jobs([try child(1, alpha, state: #""needs_action""#)])[0].line(connected: true)
        #expect(waiting.mark == .attention && waiting.rank == .running)
    }

    @Test func aSpinnerNeedsALiveStateAndALiveConnection() throws {
        // Read back from provider history: the last state it sent, never a spinner.
        let history = jobs([try child(1, alpha, state: #""running""#, source: "provider")])[0].line(connected: true)
        #expect(history.mark == .hollow && history.sentence.plain == "A child agent: last known running")
        // A live state, but the service is not connected.
        let offline = jobs([try child(1, alpha, state: #""running""#)])[0].line(connected: false)
        #expect(offline.mark == .hollow && offline.started == nil)
        #expect(offline.sentence.plain == "A child agent: last known running")
        // A later stateless update from history does not take the live state's evidence away,
        // and does not give a historical state live evidence.
        let mixed = jobs([try child(1, alpha, state: #""running""#), try child(2, alpha, state: nil, source: "provider")])
        #expect(mixed[0].line(connected: true).mark == .spinner)
    }

    @Test func aDeclinedPermissionIsOneLinePerCursor() throws {
        let feed = [try child(1, alpha, state: #""blocked""#, kind: "child_permission", cursor: "p-1"),
                    try child(2, alpha, state: #""blocked""#, kind: "child_permission", cursor: "p-1"),
                    try child(3, alpha, state: #""blocked""#, kind: "child_permission", cursor: "p-2")]
        let list = jobs(feed)
        #expect(list.map(\.recordID) == ["p-1", "p-2"])
        // A permission on its own announces no child line.
        #expect(!list.contains { $0.kind == .acpChild })
    }

    @Test func endedAndUnclaimedLinesStayOnlyUntilTheNextPrompt() throws {
        let feed = [try child(1, alpha, state: #""completed""#), try child(2, beta, state: nil),
                    try child(3, beta, state: #""blocked""#, kind: "child_permission"),
                    try child(4, String(repeating: "c3", count: 32), state: #""running""#),
                    try child(5, String(repeating: "d4", count: 32), state: #""failed""#),
                    try message(6, role: "user", "Next")]
        let shown = jobs(feed).filter { $0.isShown(connected: true) }
        // Still running, the failure while its state says failed, and the declined permission:
        // failures stay uncollapsed past the next prompt (spec section G).
        #expect(shown.map(\.kind) == [.acpChild, .acpChild, .childPermission])
        #expect(shown.map { $0.line(connected: true).rank } == [.running, .failed, .failed])
    }

    @Test func aDeclinedPermissionStaysLikeAFailedChild() throws {
        let gamma = String(repeating: "e5", count: 32)
        let feed = [try child(1, alpha, state: #""blocked""#, kind: "child_permission"),
                    try child(2, gamma, state: #""failed""#),
                    try message(3, role: "user", "Next"), try message(4, role: "user", "Again")]
        let list = jobs(feed)
        #expect(list.allSatisfy { !$0.isSinceLastPrompt })
        // Both are failures: both stay shown after later prompts, offline or not.
        for connected in [true, false] {
            #expect(list.filter { $0.isShown(connected: connected) }.map(\.kind) == [.acpChild, .childPermission])
        }
        let layout = BackgroundStackLayout(jobs: list, density: .regular, connected: true)
        #expect(layout.rows.map(\.line.rank) == [.failed, .failed])
    }

    @Test func noLineSaysTheChildsIDOrItsEventText() throws {
        let feed = [try child(1, alpha, state: #""running""#), try child(2, alpha, state: #""blocked""#, kind: "child_permission")]
        let layout = BackgroundStackLayout(jobs: jobs(feed), density: .regular, connected: true)
        for row in layout.rows {
            for words in [row.line.sentence.plain, row.line.spoken, row.line.reason ?? ""] {
                #expect(!words.contains(alpha) && !words.contains("Provider child"))
            }
        }
        #expect(layout.rows.map(\.line.rank) == [.failed, .running])
        #expect(layout.spoken == "Background work, 2 jobs, 1 failed")
    }
}
