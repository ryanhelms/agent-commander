import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The history gap row in Pretty (DESIGN.md, "Pretty transcript"; spec section H, "ACP history
// gap"). Two messages mark one, each by its reference alone:
//   live      the ACP runner's record of a provider observation gap (`showObservationGap`):
//             Commander's own sentence as a `system` message, with a live reference of kind
//             `agentacp.gap` at a `gap-` cursor.
//   replayed  native history's gap (`projectConsoleHistory`): the provider's reason, when it gave
//             one, as a `system` message with a `provider` reference of kind `agentacp.gap` and
//             no cursor, page cursor or turn.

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

/// The reference `projectConsoleHistory` writes for a replayed gap: the source and the kind.
private let replayed = #""source":"provider","kind":"agentacp.gap""#

private func marks(_ message: AGUIMessage) -> Bool {
    TranscriptOrigin.marksHistoryGap(message: message, acp: message.metadata?["acp"]?.objectValue ?? [:])
}

@MainActor @Suite struct PrettyHistoryGapTests {
    @Test func aLiveGapStaysOpenBetweenTheGroupsItSplitsAndOnlyItsExactReferenceMarksIt() throws {
        let live = #""source":"live","cursor":"gap-1f","turnId":"op-7","kind":"agentacp.gap""#
        let messages = [
            try message(#"{"id":"w:1","role":"user","content":"QA"}"#),
            try usage(2),
            try note(3, acp: live),
            try usage(4),
            // The same sentence with no reference, and the same kind from provider history at an
            // address: a record of that history, never a gap.
            try note(5, acp: nil),
            try note(6, acp: live.replacingOccurrences(of: #""live""#, with: #""provider""#)),
            // The replayed gap as the service writes it: no cursor, page cursor or turn.
            try note(7, acp: replayed)
        ]
        let entries = TranscriptEntry.displayed(TranscriptEntry.entries(from: messages))

        #expect(entries.map { $0.origin?.isHistoryGap ?? false } == [false, false, true, false, false, false, true])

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

    @Test func aReplayedGapStaysOpenInItsPlaceAndReachesNoSourceButItsOwnMessage() throws {
        let messages = [
            try message(#"{"id":"w:1","role":"user","content":"QA"}"#),
            try usage(2),
            try note(3, acp: replayed),
            try usage(4),
            // Provider history that claims the kind at an address, and prose with no reference.
            try note(5, acp: replayed + #","cursor":"c.5""#),
            try note(6, acp: replayed + #","pageCursor":"p.1""#),
            try note(7, acp: replayed + #","turnId":"op-7""#),
            try note(8, acp: nil)
        ]
        let entries = TranscriptEntry.displayed(TranscriptEntry.entries(from: messages))

        #expect(entries.map { $0.origin?.isHistoryGap ?? false }
            == [false, false, true, false, false, false, false, false])

        let items = ActivityConversation.items(ConversationActivity.items(entries))
        #expect(Array(items.map(\.id).prefix(4)) == ["w:1", "w:2#group", "w:3", "w:4#group"])
        guard items.count > 2, case .entry(let row) = items[2] else {
            Issue.record("expected the replayed gap as its own entry"); return
        }
        #expect(row.origin?.kind == TranscriptOrigin.historyGapKind)
        // Its reference names no record, and its fields are its own message's, not a neighbour's.
        #expect(row.sourceIDs == ["w:3"])
        #expect(ConsoleRecordDetail.messageIDs(entryID: "w:3", in: messages) == ["w:3"])
    }

    @Test func onlyAnUnaddressedNoteThatIsNoOnesMessageMarksAReplayedGap() throws {
        func replay(role: String = "system", content: String = "", extra: String = "") throws -> AGUIMessage {
            try message(#"{"id":"w:1","role":"\#(role)","content":"\#(content)","metadata":{"acp":{\#(replayed)\#(extra)}}}"#)
        }
        // The reason is optional, and an empty address names nothing.
        try #expect(marks(replay()))
        try #expect(marks(replay(content: "history file truncated")))
        try #expect(marks(replay(extra: #","cursor":"""#)))
        // A marker that claims an address or an identity, as a string or as anything else.
        for field in TranscriptOrigin.replayGapAddressFields {
            try #expect(!marks(replay(extra: #","\#(field)":"x-1""#)), "\(field)")
            try #expect(!marks(replay(extra: #","\#(field)":7"#)), "\(field)")
        }
        for role in ["user", "assistant", "tool"] {
            try #expect(!marks(replay(role: role, content: "history file truncated")), "\(role)")
        }
        // Another source, another kind, no kind, and prose with no reference at all.
        try #expect(!marks(note(1, acp: #""source":"history","kind":"agentacp.gap""#)))
        try #expect(!marks(note(1, acp: #""source":"provider","kind":"notice""#)))
        try #expect(!marks(note(1, acp: #""source":"provider""#)))
        try #expect(!marks(message(#"{"id":"w:1","role":"system","content":"agentacp.gap: some history is missing here"}"#)))
    }

    @Test func aReplayedGapShowsTheProvidersReasonAsItsNoteAndMasksIt() throws {
        let entries = TranscriptEntry.entries(from: [
            try message(#"{"id":"w:1","role":"system","content":"  history file truncated\n","metadata":{"acp":{\#(replayed)}}}"#),
            try message(#"{"id":"w:2","role":"system","content":"Expired with API_TOKEN=abcdef0123456789abcdef","metadata":{"acp":{\#(replayed)}}}"#),
            // Addressed: a record of provider history, so its text is no gap's note.
            try note(3, acp: replayed + #","cursor":"c.3""#)
        ])
        #expect(entries.count == 3)
        #expect(PrettyHistoryGapRow.note(for: entries[0]) == "history file truncated")
        #expect(PrettyHistoryGapRow.note(for: entries[2]) == nil)

        let shown = try #require(PrettyHistoryGapRow.note(for: entries[1]))
        let hidden = try #require(PrettyHistoryGapRow.note(for: entries[1], hidesSecrets: true))
        #expect(shown.contains("abcdef0123456789abcdef"))
        #expect(!hidden.contains("abcdef0123456789abcdef"))
    }
}
