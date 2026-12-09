import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Legacy Claude provider signals in Pretty (DESIGN.md, "Pretty transcript"; spec section H, "API
// error" and "Hook messages"). The messages have the shape the service sends: a `system` row at
// the event's own position, with the type in `metadata.providerSignal`, and the provider's
// bounded text as its content. A live row has no ACP reference; a row read back from history has
// one.

private func message(_ json: String) throws -> AGUIMessage {
    try AGUIMessage(fields: AGUIValue(json: json))
}

/// The service's row for one signal. `signal` is written as given, quotes included, so a test can
/// send a value of any JSON type. `acp` adds a history reference.
private func signal(_ sequence: Int, _ text: String, _ signal: String, role: String = "system",
                    acp: Bool = false) throws -> AGUIMessage {
    var metadata = #""providerSignal":\#(signal)"#
    if acp { metadata += #","acp":{"source":"provider","cursor":"c.\#(sequence)"}"# }
    return try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)","metadata":{\#(metadata)}}"#)
}

private func prose(_ sequence: Int, _ text: String, role: String = "assistant") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)"}"#)
}

private func usage(_ sequence: Int) throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"system","content":"[ACP usage_update]","metadata":{"acp":{"source":"live","cursor":"c.\#(sequence)","kind":"usage_update","usage":{"used":13600,"size":200000}}}}"#)
}

private func entries(_ messages: [AGUIMessage]) -> [TranscriptEntry] {
    TranscriptEntry.displayed(TranscriptEntry.entries(from: messages))
}

private func pretty(_ messages: [AGUIMessage], hidesSecrets: Bool = false) -> [PrettyItem] {
    var facts = ActivityFacts.none
    facts.hidesSecrets = hidesSecrets
    return ActivityConversation.items(ConversationActivity.items(entries(messages)), facts: facts)
}

private func entry(_ messages: [AGUIMessage], id: String) throws -> TranscriptEntry {
    try #require(entries(messages).first { $0.id == id })
}

private let apiError = #""model_api_error""#
private let hookMessage = #""hook_system_message""#
private let hookError = #""hook_non_blocking_error""#
private let hookBlocked = #""hook_blocked""#

@MainActor @Suite struct PrettyProviderSignalTests {
    // MARK: Model request failure

    @Test func aFailedModelRequestIsAFailureLineAtItsOwnPosition() throws {
        let messages = [
            try prose(1, "Check the lease", role: "user"),
            try usage(2),
            try signal(3, "The request expired.", apiError),
            try usage(4),
            try prose(5, "AFTER")
        ]
        let items = pretty(messages)
        #expect(items.map(\.id) == ["w:1", "w:2#group", "w:3", "w:4#group", "w:5"])
        guard case .entry(let failed) = items[2] else { Issue.record("expected the failure entry"); return }
        #expect(failed.providerSignal == .modelAPIError)
        #expect(failed.sourceIDs == ["w:3"] && failed.origin?.kind == "")
        // Not an event: the row draws the failure line.
        #expect(ActivityEvent(entry: failed) == nil)

        let step = try #require(ActivityStep(modelFailure: failed))
        #expect(step.sentence.plain == "The model request failed")
        #expect(step.state == .failed && step.tag == .failed)
        #expect(step.failure?.reason == "The request expired." && step.failure?.outcome == .failed)
        #expect(step.failureLabel == "The model request failed, failed, The request expired.")
    }

    @Test func aFailedModelRequestWithNoTextHasNoReason() throws {
        let failed = try entry([try signal(1, "", apiError)], id: "w:1")
        let step = try #require(ActivityStep(modelFailure: failed))
        #expect(step.sentence.plain == "The model request failed" && step.failure == nil)
        #expect(PrettyContent.isPresentable(entries: [failed], rawOutput: ""))
    }

    @Test func aHistoryRowKeepsItsSignalAndItsText() throws {
        let failed = try entry([try signal(1, "Request failed.", apiError, acp: true)], id: "w:1")
        #expect(failed.origin != nil && failed.providerSignal == .modelAPIError)
        #expect(ActivityStep(modelFailure: failed)?.failure?.reason == "Request failed.")
    }

    @Test func theFixedSentenceIsNeverReadFromText() throws {
        let messages = [
            try prose(1, "The model request failed"),
            try prose(2, "The model request failed", role: "system"),
            try signal(3, "x", #""model_api_error ""#),
            try signal(4, "x", #""MODEL_API_ERROR""#),
            try signal(5, "x", #"true"#),
            try signal(6, "x", #"{"type":"model_api_error"}"#),
            try signal(7, "x", apiError, role: "assistant"),
            try signal(8, "x", apiError, role: "user")
        ]
        for entry in entries(messages) {
            #expect(entry.providerSignal == nil, "\(entry.id)")
            #expect(ActivityStep(modelFailure: entry) == nil, "\(entry.id)")
        }
        let tool = try message(#"{"id":"w:9","role":"system","toolCallId":"t-1","content":"x","metadata":{"providerSignal":"model_api_error"}}"#)
        #expect(ProviderSignalMark(message: tool) == nil)
        let call = try message(#"{"id":"w:10","role":"system","toolCalls":[{"id":"x","function":{"name":"Read","arguments":"{}"}}],"metadata":{"providerSignal":"hook_blocked"}}"#)
        #expect(ProviderSignalMark(message: call) == nil)
        let structured = try message(#"{"id":"w:11","role":"system","content":[{"type":"text","text":"Anything"}],"metadata":{"providerSignal":"hook_blocked"}}"#)
        #expect(ProviderSignalMark(message: structured) == nil)
    }

    // MARK: Hooks

    @Test func aHookMessageFoldsAndAHookErrorOrBlockStaysOpen() throws {
        let messages = [
            try prose(1, "Run it", role: "user"),
            try usage(2),
            try signal(3, "Check the first line.", hookMessage),
            try signal(4, "A quiet warning.", hookError),
            try signal(5, "Edits to main are blocked.", hookBlocked),
            try prose(6, "AFTER")
        ]
        let items = pretty(messages)
        #expect(items.map(\.id) == ["w:1", "w:2#group", "w:4", "w:5", "w:6"])
        guard case .group(let quiet) = items[1], case .entry(let error) = items[2],
              case .entry(let blocked) = items[3] else { Issue.record("expected group, error, block"); return }
        #expect(quiet.lines.map(\.id) == ["w:2", "w:3"] && quiet.failures.isEmpty)

        let shown = try #require(ActivityEvent(entry: try entry(messages, id: "w:3")))
        #expect(shown == ActivityEvent(symbol: "arrow.turn.down.right", label: "Hook", detail: "Check the first line.", tone: .quiet))
        #expect(shown.folds)

        let errorEvent = try #require(ActivityEvent(entry: error))
        #expect(errorEvent.label == "Hook error" && errorEvent.detail == "A quiet warning.")
        #expect(errorEvent.tone == .attention && !errorEvent.folds)

        let blockedEvent = try #require(ActivityEvent(entry: blocked))
        #expect(blockedEvent.label == "Hook blocked" && blockedEvent.detail == "Edits to main are blocked.")
        #expect(blockedEvent.tone == .attention && !blockedEvent.folds)
        #expect(blockedEvent.accessibilityLabel == "Hook blocked: Edits to main are blocked.")
    }

    @Test func theSignalWinsOverTheTextAndTheReference() throws {
        // Text the service would otherwise read as relayed stderr, on a history row.
        let hook = try entry([try signal(1, "[Provider stderr] hook said hi", hookMessage, acp: true)], id: "w:1")
        let event = try #require(ActivityEvent(entry: hook))
        #expect(event.label == "Hook" && event.tone == .quiet && event.detail == "[Provider stderr] hook said hi")
    }

    @Test func aTypedHookBlockDoesNotFoldAsRoutineStartupStderr() throws {
        let body = "[Provider stderr] [session/create] sessionId=11111111-1111-1111-1111-111111111111 phase=validate-cwd durationMs=1 totalMs=1"
        let hook = try signal(1, body, hookBlocked)
        let items = pretty([hook])
        guard case .entry(let entry)? = items.first else { Issue.record("expected a visible hook"); return }
        #expect(ActivityEvent(entry: entry)?.label == "Hook blocked")
        #expect(ActivityEvent(entry: entry)?.detail == body)
    }

    @Test func aRowWithNoSignalKeepsItsRoleNote() throws {
        // Hook-like prose with no stated type: no event, so Pretty draws the role note as before.
        let plain = try entry([try prose(1, "Hook blocked: edits to main", role: "system")], id: "w:1")
        #expect(plain.providerSignal == nil && ActivityEvent(entry: plain) == nil)
    }

    @Test func aTypedSignalKeepsItsPositionBetweenIdentifiedReplyChunks() throws {
        func chunk(_ id: String, text: String) throws -> AGUIMessage {
            try message(#"{"id":"\#(id)","role":"assistant","content":"\#(text)","metadata":{"acp":{"source":"live","kind":"agent_message_chunk","messageId":"reply","turnId":"turn"}}}"#)
        }
        let hook = try signal(2, "[Provider stderr] [idle-compaction] skip: hook notice", hookBlocked)
        let shown = entries([try chunk("a", text: "Before"), hook, try chunk("b", text: "After")])
        #expect(shown.map(\.id) == ["a#chunks", "w:2", "b#chunks"])
        #expect(shown.map(\.kind) == [.prose("Before", fromUser: false),
                                      .other(role: "system", text: "[Provider stderr] [idle-compaction] skip: hook notice"),
                                      .prose("After", fromUser: false)])
    }

    // MARK: Secrets, recent window and source text

    @Test func hiddenSecretsAreMaskedInBothTexts() throws {
        let key = "sk-" + String(repeating: "a", count: 40)
        let failed = try entry([try signal(1, "Bad key \(key).", apiError)], id: "w:1")
        let masked = try #require(ActivityStep(modelFailure: failed, hidesSecrets: true)?.failure?.reason)
        #expect(!masked.contains(key))
        #expect(ActivityStep(modelFailure: failed)?.failure?.reason == "Bad key \(key).")

        let hook = try entry([try signal(2, "Token \(key) used.", hookBlocked)], id: "w:2")
        #expect(!(try #require(ActivityEvent(entry: hook, hidesSecrets: true)).detail.contains(key)))
        #expect(try #require(ActivityEvent(entry: hook)).detail.contains(key))
    }

    @Test func theRecentWindowKeepsAnEarlierFailureAndBlock() throws {
        let call = try message(#"{"id":"w:6","role":"assistant","toolCalls":[{"id":"t-1","type":"function","function":{"name":"Read","arguments":"{\"file_path\":\"/a.txt\"}"}}]}"#)
        let result = try message(#"{"id":"w:7","role":"tool","toolCallId":"t-1","content":"ok"}"#)
        let messages = [
            try prose(1, "Run it", role: "user"),
            try signal(2, "The request expired.", apiError),
            try signal(3, "Blocked.", hookBlocked),
            try signal(4, "Quiet.", hookMessage),
            try prose(5, "Trying again"),
            call, result
        ]
        let recent = ActivityConversation.recent(pretty(messages))
        let ids = recent.flatMap { $0.entries.map(\.id) }
        #expect(ids.contains("w:2") && ids.contains("w:3"))
        #expect(!ids.contains("w:4"))
    }

    @Test func theProjectedRowsKeepTheProviderText() throws {
        let messages = [try signal(1, "The request expired.", apiError), try signal(2, "Check it.", hookMessage)]
        let shown = TranscriptEntry.entries(from: messages)
        #expect(shown.map(\.kind) == [.other(role: "system", text: "The request expired."),
                                      .other(role: "system", text: "Check it.")])
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["PRETTY_SIGNAL_RENDER_DIR"] != nil))
    func drawsModelFailureAndHookAttentionRows() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["PRETTY_SIGNAL_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let rows = entries([
            try prose(1, "Check the lease and report back.", role: "user"),
            try signal(2, "Check the first line.", hookMessage),
            try signal(3, "The request expired.", apiError),
            try signal(4, "The formatter returned a warning.", hookError),
            try signal(5, "Edits to main are blocked.", hookBlocked)
        ])
        let console = PrettyConsoleView(consoleID: "legacy-signal", entries: rows, rawOutput: "", density: .regular)
        try await ShellRenderTests.write(console, "pretty-provider-signals", theme: .console, to: folder,
                                         size: CGSize(width: 720, height: 420))
    }
}
