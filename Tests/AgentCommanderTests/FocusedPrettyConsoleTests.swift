import Foundation
import Testing
@testable import AgentCommander

// The focused Pretty review: request choices from the service, the question shown beside them,
// the run status read from the transcript, and which consoles use the view.

private let formatted = "Retry the flaky test?\nReply with one of the IDs in brackets.\nRun once [run-once]\nSkip [skip-test]"
private let offered = [QuestionChoice(id: "run-once", label: "Run once"), QuestionChoice(id: "skip-test", label: "Skip")]

private func request(question: String, choices: [QuestionChoice]) -> RequestPresentation {
    RequestPresentation(
        id: "q-1", shortID: "q-1", question: question, workerID: "w-1", workerName: "Retry policy review",
        workerIsCoordinator: false, client: .claude, runID: "r-1", runTitle: "Retry policy", project: "Relay",
        host: "local", platform: HostPlatform(serviceHost: "local"), inputHolder: "Retry policy",
        contextTail: [], choices: choices)
}

@Test func questionDecodesChoicesFromJSONAndProjection() throws {
    let json = #"{"id":"q-1","worker_id":"w-1","question":"Q","status":"pending","answer":"","choices":[{"id":"run-once","label":"Run once"},{"id":"skip-test","label":"Skip"}]}"#
    let decoded = try JSONDecoder().decode(Question.self, from: Data(json.utf8))
    #expect(decoded.choices == offered)
    let projected = try Question(projection: AGUIValue(json: json))
    #expect(projected == decoded)
}

@Test func questionDecodesPlanDigestAndKeepsExactChoicesAcrossServiceVersions() throws {
    let json = #"""
    {"id":"q-1","worker_id":"w-1","question":"Q","status":"pending","answer":"",
     "provider_tool_call_id":"call","provider_plan_digest":"digest",
     "choices":[{"id":"opaque-a","label":"Yes, please","kind":"allow_once"},
                {"id":"opaque-b","label":"No, thanks","kind":"reject_once"},
                {"id":"opaque-c","label":"Later requests","kind":"allow_always"},
                {"id":"opaque-d","label":"Never","kind":"reject_always"},
                {"id":"opaque-e","label":"Provider label","kind":"vendor_choice"},
                {"id":"opaque-f","label":"Legacy label"}]}
    """#
    let decoded = try JSONDecoder().decode(Question.self, from: Data(json.utf8))
    #expect(decoded == (try Question(projection: AGUIValue(json: json))))
    #expect(decoded.providerPlanDigest == "digest")
    #expect(decoded.choices?.map(\.kind) == [.allowOnce, .rejectOnce, .allowAlways, .rejectAlways, nil, nil])
    #expect(decoded.choices?.first == QuestionChoice(id: "opaque-a", label: "Yes, please", kind: .allowOnce))
}

private struct PendingPlanFixture {
    let session = NativeSession(harnessInstance: "claude-acp", sessionID: "session-1")
    let toolID = "w-1:call"
    let allow = QuestionChoice(id: "option-a", label: "Proceed with the proposed work", kind: .allowOnce)
    let reject = QuestionChoice(id: "option-b", label: "Let me keep planning", kind: .rejectOnce)
    let always = QuestionChoice(id: "option-c", label: "Remember this decision", kind: .allowAlways)
    let text = "  # Plan\n\nCafé\n"

    var permission: RequestPresentation {
        var permission = request(question: "Review plan", choices: [reject, always, allow])
        permission.exactApprovalToolID = toolID
        permission.awaitingApprovalToolID = toolID
        permission.workerSession = session
        permission.providerPlanDigest = "db07a5489b75ffb5b8d7e7bd5aee33481aa67f09846a829cdbf8e2bf5ae757f4"
        return permission
    }

    func entry(source: String = "live", cursor: String = "permission-1", name: String = "ExitPlanMode") throws -> TranscriptEntry {
        let message = try AGUIMessage(fields: [
            "id": "w-1:7", "role": "assistant",
            "metadata": ["acp": ["source": .string(source), "kind": "acp.permission_request", "cursor": .string(cursor)]],
            "toolCalls": [["id": .string(toolID), "type": "function", "function": ["name": .string(name), "arguments": ""]]],
        ])
        return try #require(TranscriptEntry.entries(from: [message]).first)
    }

    func stored(text: String? = nil, truncated: Bool = false) throws -> ToolDetailRecord {
        let input = try String(decoding: JSONEncoder().encode(["plan": text ?? self.text]), as: UTF8.self)
        return ToolDetailRecord(key: "call", kind: "tool", name: "ExitPlanMode",
                                input: input, truncated: truncated ? ["input"] : nil)
    }

    func resolve(permission: RequestPresentation? = nil, call: TranscriptEntry,
                 stored: ToolDetailRecord?, displayedToolID: String? = "w-1:call") -> PrettyPlanDecision? {
        PrettyPlanDecision.resolve(request: permission ?? self.permission, workerID: "w-1", session: session,
                                   displayedToolID: displayedToolID, entries: [call], summary: { _ in nil }, record: { _ in stored })
    }
}

@MainActor @Test func exactLivePlanUsesOnlyItsOnceOptionsThroughTheOriginalChoiceIDs() throws {
    let fixture = PendingPlanFixture()
    let decision = try #require(try fixture.resolve(call: fixture.entry(), stored: fixture.stored()))
    #expect(decision.action(for: fixture.allow.id, requestID: fixture.permission.id) == .approve)
    #expect(decision.action(for: fixture.reject.id, requestID: fixture.permission.id) == .reject)
    #expect(decision.action(for: fixture.always.id, requestID: fixture.permission.id) == nil)
    #expect(decision.action(for: fixture.allow.id, requestID: "q-different") == nil)
    #expect(RequestChoiceButtons.answer(for: fixture.allow) == "option-a")
    #expect(RequestChoiceButtons.answer(for: fixture.reject) == "option-b")
}

@Test func planDecisionRejectsStaleTruncatedReplayAndAmbiguousEvidence() throws {
    let fixture = PendingPlanFixture()
    let call = try fixture.entry()
    let stored = try fixture.stored()
    #expect(try fixture.resolve(call: call, stored: fixture.stored(text: "# Earlier plan")) == nil)
    #expect(try fixture.resolve(call: call, stored: fixture.stored(text: fixture.text.trimmingCharacters(in: .whitespacesAndNewlines))) == nil)
    #expect(try fixture.resolve(call: call, stored: fixture.stored(truncated: true)) == nil)
    #expect(fixture.resolve(call: call, stored: nil) == nil)
    #expect(try fixture.resolve(call: fixture.entry(source: "history"), stored: stored) == nil)
    #expect(try fixture.resolve(call: fixture.entry(cursor: ""), stored: stored) == nil)
    #expect(try fixture.resolve(call: fixture.entry(name: "Approve Plan"), stored: stored) == nil)
    #expect(fixture.resolve(call: call, stored: stored, displayedToolID: "w-1:other") == nil)
    #expect(fixture.resolve(call: call, stored: stored, displayedToolID: nil) == nil)

    var mismatched = fixture.permission
    mismatched.providerPlanDigest = nil
    #expect(fixture.resolve(permission: mismatched, call: call, stored: stored) == nil)
    mismatched = fixture.permission
    mismatched.workerSession = NativeSession(harnessInstance: fixture.session.harnessInstance, sessionID: "other-session")
    #expect(fixture.resolve(permission: mismatched, call: call, stored: stored) == nil)
    mismatched = fixture.permission
    mismatched.choices = [fixture.always, fixture.reject]
    #expect(fixture.resolve(permission: mismatched, call: call, stored: stored) == nil)
    mismatched.choices.append(QuestionChoice(id: fixture.allow.id, label: fixture.allow.label))
    #expect(fixture.resolve(permission: mismatched, call: call, stored: stored) == nil)
    mismatched.choices = fixture.permission.choices + [.init(id: "option-d", label: "Also approve", kind: .allowOnce)]
    #expect(fixture.resolve(permission: mismatched, call: call, stored: stored) == nil)
}

@Test func questionWithoutChoicesStaysFreeForm() throws {
    let json = #"{"id":"q-1","worker_id":"w-1","question":"Q","status":"pending","answer":""}"#
    #expect(try JSONDecoder().decode(Question.self, from: Data(json.utf8)).choices == nil)
    #expect(try Question(projection: AGUIValue(json: json)).choices == nil)
}

@Test func malformedOrLegacyChoicesLeaveTheRequestFreeForm() throws {
    for choices in [#"[{"id":"run-once"}]"#, #"["Run once","Skip"]"#, #"[]"#, #""run-once""#] {
        let json = #"{"id":"q-1","worker_id":"w-1","question":"Q","status":"pending","answer":"","choices":\#(choices)}"#
        let projected = try Question(projection: AGUIValue(json: json))
        let decoded = try JSONDecoder().decode(Question.self, from: Data(json.utf8))
        #expect(projected.choices == nil)
        #expect(decoded == projected)
    }
}

@Test func choiceListIsLeftOutOnlyWhenItMatchesTheChoices() {
    #expect(request(question: formatted, choices: offered).promptWithoutChoiceList == "Retry the flaky test?")
    // A different list is not the service's formatting of these choices: shown as sent.
    #expect(request(question: formatted, choices: [offered[0]]).promptWithoutChoiceList == formatted)
    #expect(request(question: formatted, choices: []).promptWithoutChoiceList == formatted)
}

@Test func requestConsoleSnapshotsPreservePresentationEquality() {
    let initial = request(question: formatted, choices: offered)
    var updated = initial
    updated.details = RequestConsolePresentation().details
    #expect(updated == initial)

    let entries = [TranscriptEntry(id: "backlog", kind: .prose("Preparing the retry.", fromUser: false))]
    let snapshot = RequestConsolePresentation(contextEntries: entries, exactApprovalToolID: "tool-a")
    updated.details = snapshot.details
    #expect(updated.console.prettyEntries == entries)
    #expect(updated != initial)

    var next = updated
    var nextSnapshot = snapshot
    nextSnapshot.exactApprovalToolID = "tool-b"
    next.details = nextSnapshot.details
    #expect(next.id == updated.id)
    #expect(next != updated)
}

@Test func prettyReviewAppliesOnlyWithABoundSession() {
    let session = NativeSession(harnessInstance: "claude-acp", sessionID: "s-1")
    #expect(PrettyACPScope.applies(session: session))
    #expect(!PrettyACPScope.applies(session: nil))
    #expect(!PrettyACPScope.applies(session: NativeSession(harnessInstance: "x", sessionID: "")))
}

@Test func harnessChipNamesClaudeCLIOnlyForItsExactBinding() {
    let cli = PrettyRunStatusBar.claudeCLIHarness
    #expect(cli == "local-claude-cli")
    #expect(PrettyRunStatusBar.harnessLabel(client: .claude, harnessInstance: cli) == "Harness Claude CLI")
    #expect(PrettyRunStatusBar.harnessHelp(harnessInstance: cli)
        == "Structured transcript from the provider session through Claude CLI.")
    // An ACP binding and an unbound session keep the ACP wording.
    for instance in ["claude-acp", ""] {
        #expect(PrettyRunStatusBar.harnessLabel(client: .claude, harnessInstance: instance)
            == "Harness \(AgentClient.claude.displayName), over ACP")
        #expect(PrettyRunStatusBar.harnessHelp(harnessInstance: instance)
            == "Structured transcript from the provider session over ACP.")
    }
}

@Test func runStatusReadsTheOpenToolAndCounts() {
    let failed = ToolResult(output: "", error: "exit 1")
    let entries = [
        TranscriptEntry(id: "1", kind: .prose("Fix it", fromUser: true)),
        TranscriptEntry(id: "2", kind: .tool(name: "Bash", detail: nil, result: failed)),
        TranscriptEntry(id: "3", kind: .tool(name: "Edit", detail: nil, result: nil)),
    ]
    let running = PrettyRunStatus(state: .working, entries: entries)
    #expect(running.phase == .runningTool("Edit"))
    #expect(running.isLive)
    #expect(running.counts == "1 prompt · 2 tools · 1 failed")
    #expect(PrettyRunStatus(state: .working, entries: Array(entries.prefix(1))).phase == .responding)
    #expect(PrettyRunStatus(state: .needsInput, entries: entries).phase == .waiting)
    #expect(PrettyRunStatus(state: .idle, entries: []).counts == "0 prompts")
}

/// A run whose worker `w2` asks a choice question while `openCalls` have no result. Each open call
/// is followed by enough replies that only the last one stays inside the PiP's recent window.
/// `provider` is the tool ID the request's permission names, as the service sends it: the
/// provider's own ID, without the worker prefix.
private func approvalContent(openCalls: [String], provider: String? = nil) throws -> RunContent {
    var messages: [String] = []
    for (index, call) in openCalls.enumerated() {
        messages.append(#"{"id":"c\#(index)","role":"assistant","toolCalls":[{"id":"\#(call)","type":"function","function":{"name":"Bash","arguments":"{}"}}]}"#)
        if index < openCalls.count - 1 {
            for reply in 0..<TranscriptEntry.recentWindow {
                messages.append(#"{"id":"r\#(index)-\#(reply)","role":"assistant","content":"Step \#(reply)"}"#)
            }
        }
    }
    func worker(_ id: String, role: String, messages: [String] = []) -> String {
        #"{"id":"\#(id)","name":"\#(id)","role":"\#(role)","parent_id":"","run_id":"r1","state":"waiting","host":"local","worktree":"/p","task":"t","output":"","messages":[\#(messages.joined(separator: ","))]}"#
    }
    let named = provider.map { #","provider_tool_call_id":"\#($0)""# } ?? ""
    let request = #"{"id":"q1","worker_id":"w2","question":"Run it?","status":"pending","answer":"","choices":[{"id":"run-once","label":"Run once"}]\#(named)}"#
    let json = #"{"runs":[{"id":"r1","project":"p","path":"/p","task":"t","client":"claude","coordinator_id":"w1","status":"running","requests":[\#(request)],"workers":[\#(worker("w1", role: "coordinator")),\#(worker("w2", role: "worker", messages: messages))]}]}"#
    return try RunContent(run: #require(Run.list(json: Data(json.utf8)).first))
}

@Test func pipApprovalCallIsResolvedFromTheWholeTranscript() throws {
    func request(_ content: RunContent) -> RequestPresentation? {
        content.wall.workers.first { $0.id == "w2" }?.request
    }
    // One open call: the PiP marks it, as the focused worker does.
    let single = try #require(request(approvalContent(openCalls: ["call-b"])))
    #expect(single.awaitingApprovalToolID == "call-b")
    // A competing open call has been trimmed out of the PiP's window. The window alone shows one
    // open call, but the whole transcript has two, so no call is marked.
    let trimmed = try #require(request(approvalContent(openCalls: ["call-a", "call-b"])))
    #expect(!trimmed.console.contextEntries.contains { $0.id == "call-a" })
    #expect(trimmed.console.contextEntries.contains { $0.id == "call-b" })
    #expect(trimmed.awaitingApprovalToolID == nil)
    // Pretty reads the worker's current turn alongside the recent context window,
    // which here is the whole transcript: no prompt opens a later one.
    #expect(trimmed.console.contextEntries == TranscriptEntry.recent(trimmed.console.turnEntries))
    #expect(trimmed.console.turnEntries.contains { $0.id == "call-a" })
    #expect(trimmed.console.prettyEntries == trimmed.console.turnEntries)
    #expect(ToolStatus.awaitingApproval.word == "Awaiting approval")
}

/// Issue #112. A permission that names its tool call marks that call or none. The transcript
/// names the call `<worker ID>:<provider tool ID>`.
@Test func aPermissionMarksOnlyTheCallItNames() throws {
    func request(_ calls: [String], provider: String?) throws -> RequestPresentation {
        try #require(approvalContent(openCalls: calls, provider: provider).wall.workers.first { $0.id == "w2" }?.request)
    }
    // Two calls are open. The named one is marked, and it alone may show its plan.
    let exact = try request(["w2:tool-a", "w2:tool-b"], provider: "tool-a")
    #expect(exact.awaitingApprovalToolID == "w2:tool-a" && exact.console.exactApprovalToolID == "w2:tool-a")
    #expect(Question(id: "q1", workerID: "w2", question: "", status: "pending", answer: "").providerToolCallID == nil)
    // The same provider ID under another worker, or with no worker, is not this worker's call.
    for foreign in ["w1:tool-a", "tool-a"] {
        let other = try request([foreign], provider: "tool-a")
        #expect(other.awaitingApprovalToolID == nil && other.console.exactApprovalToolID == nil)
    }
    // A stale ID names no open call. The one open call is not marked in its place.
    let stale = try request(["w2:tool-b"], provider: "tool-gone")
    #expect(stale.awaitingApprovalToolID == nil && stale.console.exactApprovalToolID == nil)
    // Two open calls carry the named ID: neither is marked.
    let twice = try request(["w2:tool-a", "w2:tool-a"], provider: "tool-a")
    #expect(twice.awaitingApprovalToolID == nil && twice.console.exactApprovalToolID == nil)
    // A request that names no call, or an empty ID, keeps the one-open-call rule for the
    // approval line and never an exact call, so no plan is attached.
    for legacy: String? in [nil, ""] {
        let single = try request(["w2:tool-b"], provider: legacy)
        #expect(single.awaitingApprovalToolID == "w2:tool-b" && single.console.exactApprovalToolID == nil)
        let several = try request(["w2:tool-a", "w2:tool-b"], provider: legacy)
        #expect(several.awaitingApprovalToolID == nil && several.console.exactApprovalToolID == nil)
    }
}
