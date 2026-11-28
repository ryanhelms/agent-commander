import Testing
@testable import AgentCommander

// The gap row (spec section H, "ACP history gap"). When live provider observations expire, the
// service records one `output` event with its own sentence and a live ACP reference of kind
// `agentacp.gap` (`internal/provider/acp_source.go`, `captureGap` and `showObservationGap`). The
// two sentences below are the service's, verbatim. A gap read back from provider history carries
// the provider's reason and a `provider` reference of the same kind with no cursor
// (`internal/provider/history.go`, `obs.GetGap()`; Go test
// `TestConsoleHistoryPreservesGapWithoutLinkingAnotherRecord`). It names no original record.

private let recoverable = "Some live provider output expired. Pending requests and turn results were preserved."
private let uncertain = "Live provider observations expired. Turn delivery may be uncertain. Inspect the scoped source for the provider's report."

private func message(_ json: String) throws -> AGUIMessage {
    try AGUIMessage(fields: AGUIValue(json: json))
}

private func gap(_ sequence: Int, _ text: String, source: String = "live", kind: String = "agentacp.gap",
                 role: String = "system") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)","metadata":{"acp":{"source":"\#(source)","cursor":"gap-0f\#(sequence)","turnId":"op-7","kind":"\#(kind)"}}}"#)
}

/// A gap read back from provider history, as `projectConsoleHistory` sends it: the provider's
/// reason, a `provider` reference of kind `agentacp.gap`, and no cursor, turn or message ID.
private func historyGap(_ sequence: Int, _ text: String, role: String = "system",
                        source: String = "provider", kind: String = "agentacp.gap") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)","metadata":{"acp":{"source":"\#(source)","kind":"\#(kind)"}}}"#)
}

private let providerReason = "Some provider history is no longer available."

private func prose(_ sequence: Int, _ text: String, role: String = "assistant") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)"}"#)
}

private func usage(_ sequence: Int) throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"system","content":"[ACP usage_update]","metadata":{"acp":{"source":"live","cursor":"c.\#(sequence)","kind":"usage_update","usage":{"used":13600,"size":200000}}}}"#)
}

private func entries(_ messages: [AGUIMessage]) -> [TranscriptEntry] {
    TranscriptEntry.displayed(TranscriptEntry.entries(from: messages), mode: .pretty)
}

private func pretty(_ messages: [AGUIMessage]) -> [PrettyItem] {
    ActivityConversation.items(ConversationActivity.items(entries(messages)))
}

@MainActor @Suite struct PrettyHistoryGapTests {
    @Test func aLiveGapIsItsOwnRowWithTheServicesSentence() throws {
        let entry = try #require(entries([try gap(1, recoverable)]).first)
        #expect(entry.origin?.gap != nil)
        let event = try #require(ActivityEvent(entry: entry))
        #expect(event == ActivityEvent(symbol: "circle", label: "Some history is missing here", detail: recoverable,
                                       tone: .quiet, folds: false))
        #expect(event.accessibilityLabel == "Some history is missing here: " + recoverable)

        let otherEntry = try #require(entries([try gap(1, uncertain)]).first)
        let other = try #require(ActivityEvent(entry: otherEntry))
        #expect(other.detail == uncertain && !other.folds)
    }

    @Test func aGapBreaksTheGroupOfSessionUpdatesBesideIt() throws {
        let items = pretty([
            try prose(1, "Go on.", role: "user"),
            try usage(2),
            try gap(3, recoverable),
            try usage(4),
            try prose(5, "Done.")
        ])
        #expect(items.map(\.id) == ["w:1", "w:2#group", "w:3", "w:4#group", "w:5"])
        // Every entry is shown exactly once, in the order it arrived.
        #expect(items.flatMap(\.entries).map(\.id) == (1...5).map { "w:\($0)" })
    }

    @Test func aGapReadBackFromProviderHistoryIsTheSameRowWithTheProvidersReason() throws {
        let entry = try #require(entries([try historyGap(1, providerReason)]).first)
        #expect(entry.origin?.gap != nil)
        let event = try #require(ActivityEvent(entry: entry))
        #expect(event == ActivityEvent(symbol: "circle", label: "Some history is missing here", detail: providerReason,
                                       tone: .quiet, folds: false))
        // The gap names no original record: the entry is only its own message, with no message
        // ID, chunk or plan cursor that could link it to another record.
        let origin = try #require(entry.origin)
        #expect(origin.sourceIDs == ["w:1"])
        #expect(origin.messageID == nil && origin.chunk == nil && origin.planCursor == nil)
    }

    @Test func aGapFromProviderHistoryBreaksTheGroupBesideIt() throws {
        let items = pretty([
            try prose(1, "Go on.", role: "user"),
            try usage(2),
            try historyGap(3, providerReason),
            try usage(4),
            try prose(5, "Done.")
        ])
        #expect(items.map(\.id) == ["w:1", "w:2#group", "w:3", "w:4#group", "w:5"])
        #expect(items.flatMap(\.entries).map(\.id) == (1...5).map { "w:\($0)" })
    }

    @Test func onlyTheExactLiveOrProviderReferenceMarksAGap() throws {
        // Any other source, kind or role: not a gap.
        #expect(entries([try gap(1, recoverable, source: "Provider")]).first?.origin?.gap == nil)
        #expect(entries([try gap(1, recoverable, source: "replay")]).first?.origin?.gap == nil)
        #expect(entries([try gap(1, recoverable, source: "")]).first?.origin?.gap == nil)
        #expect(entries([try historyGap(1, providerReason, kind: "agentacp.gaps")]).first?.origin?.gap == nil)
        #expect(entries([try historyGap(1, providerReason, role: "assistant")]).first?.origin?.gap == nil)
        #expect(entries([try historyGap(1, providerReason, role: "user")]).first?.origin?.gap == nil)
        #expect(entries([try gap(1, recoverable, kind: "agentacp.gaps")]).first?.origin?.gap == nil)
        #expect(entries([try gap(1, recoverable, kind: "gap")]).first?.origin?.gap == nil)
        #expect(entries([try gap(1, recoverable, role: "assistant")]).first?.origin?.gap == nil)
        // The same sentence with no reference is plain output: no row is guessed from its text.
        let plain = try #require(entries([try prose(1, recoverable, role: "system")]).first)
        #expect(plain.origin?.gap == nil)
        #expect(ActivityEvent(entry: plain)?.label != HistoryGapMark.label)
        let plainReason = try #require(entries([try prose(1, providerReason, role: "system")]).first)
        #expect(plainReason.origin?.gap == nil)
        #expect(ActivityEvent(entry: plainReason)?.label != HistoryGapMark.label)
    }
}
