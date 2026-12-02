import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The history gap row in Pretty (DESIGN.md, "Pretty transcript"; spec section H, "ACP history
// gap"). The message has the shape the ACP runner records for a provider observation gap
// (`showObservationGap`): Commander's own sentence as a `system` message, with a live reference
// of kind `agentacp.gap` at a `gap-` cursor.

private let sentence = "Some live provider output expired. Pending requests and turn results were preserved."

private func message(_ json: String) throws -> AGUIMessage {
    try AGUIMessage(fields: AGUIValue(json: json))
}

/// The service's sentence at `sequence`, with the reference fields given, or with no reference.
private func note(_ sequence: Int, acp: String?) throws -> AGUIMessage {
    let metadata = acp.map { #","metadata":{"acp":{\#($0)}}"# } ?? ""
    return try message(#"{"id":"w:\#(sequence)","role":"system","content":"\#(sentence)"\#(metadata)}"#)
}

private func usage(_ sequence: Int) throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"system","content":"[ACP usage_update]","metadata":{"acp":{"source":"live","cursor":"c.\#(sequence)","kind":"usage_update","usage":{"used":13600,"size":200000}}}}"#)
}

@MainActor @Suite struct PrettyHistoryGapTests {
    @Test func aLiveGapStaysOpenBetweenTheGroupsItSplitsAndOnlyItsExactReferenceMarksIt() throws {
        let live = #""source":"live","cursor":"gap-1f","turnId":"op-7","kind":"agentacp.gap""#
        let messages = [
            try message(#"{"id":"w:1","role":"user","content":"QA"}"#),
            try usage(2),
            try note(3, acp: live),
            try usage(4),
            // The same sentence with no reference, and the same kind from provider history.
            try note(5, acp: nil),
            try note(6, acp: live.replacingOccurrences(of: #""live""#, with: #""provider""#))
        ]
        let entries = TranscriptEntry.displayed(TranscriptEntry.entries(from: messages))

        #expect(entries.map { $0.origin?.isHistoryGap ?? false } == [false, false, true, false, false, false])

        let items = ActivityConversation.items(ConversationActivity.items(entries))
        #expect(Array(items.map(\.id).prefix(4)) == ["w:1", "w:2#group", "w:3", "w:4#group"])
        guard items.count > 2, case .entry(let row) = items[2] else {
            Issue.record("expected the gap as its own entry"); return
        }
        #expect(row.origin?.kind == TranscriptOrigin.historyGapKind)
        // A short window keeps the current turn's gap.
        #expect(ActivityConversation.recent(items, fallback: 1).contains { $0.id == "w:3" })
        #expect(PrettyHistoryGapRow.title == "Some history is missing here")
    }

    @Test func aLongGapNoteWrapsAtWallAndPiPWidths() {
        _ = NSApplication.shared
        let note = "Live provider observations expired. Turn delivery may be uncertain. Inspect the scoped source for the provider's report."
        for (density, width) in [(PrettyDensity.compact, 320.0), (.pip, 260.0)] {
            let metrics = PrettyMetrics(density)
            let headline = NSHostingView(rootView: PrettyHistoryGapRow(metrics: metrics).frame(width: width))
            let fullRow = NSHostingView(rootView: PrettyHistoryGapRow(note: note, metrics: metrics).frame(width: width))
            #expect(fullRow.fittingSize.height - headline.fittingSize.height > metrics.bodySize * 2)
        }
    }

    @Test func theRowShowsTheServicesSentenceUnderTheTitleAndSpeaksBothOnce() throws {
        let live = #""source":"live","cursor":"gap-1f","turnId":"op-7","kind":"agentacp.gap""#
        let uncertain = "Live provider observations expired. Turn delivery may be uncertain. Inspect the scoped source for the provider's report."
        let messages = [
            try note(1, acp: live),
            try message(#"{"id":"w:2","role":"system","content":"  \#(uncertain)\n","metadata":{"acp":{\#(live)}}}"#),
            try message(#"{"id":"w:3","role":"system","content":"Expired with API_TOKEN=abcdef0123456789abcdef","metadata":{"acp":{\#(live)}}}"#),
            // Not a gap: the same sentence with no reference has no note.
            try note(4, acp: nil)
        ]
        let entries = TranscriptEntry.entries(from: messages)
        #expect(entries.count == 4)

        #expect(PrettyHistoryGapRow.note(for: entries[0]) == sentence)
        // Plain and trimmed, with the delivery warning kept whole.
        #expect(PrettyHistoryGapRow.note(for: entries[1]) == uncertain)
        #expect(PrettyHistoryGapRow.note(for: entries[3]) == nil)

        // The transcript setting hides a secret-looking value, in the row and for VoiceOver.
        let shown = try #require(PrettyHistoryGapRow.note(for: entries[2]))
        let hidden = try #require(PrettyHistoryGapRow.note(for: entries[2], hidesSecrets: true))
        #expect(shown.contains("abcdef0123456789abcdef"))
        #expect(!hidden.contains("abcdef0123456789abcdef"))

        #expect(PrettyHistoryGapRow.accessibilityLabel(note: nil) == "Some history is missing here")
        #expect(PrettyHistoryGapRow.accessibilityLabel(note: uncertain) == "Some history is missing here. " + uncertain)
    }
}
