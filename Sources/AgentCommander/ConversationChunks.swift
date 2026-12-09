import Foundation

// CONVERSATION CHUNKS
// A live ACP agent streams one reply as many `agent_message_chunk` updates, and the service
// projects each as its own assistant message. `TranscriptEntry.entries(from:)` keeps one entry per
// message. A console reads a run of them as one turn, so a reply is the characters the agent
// streamed instead of one token per row. Pretty also summarises operational notes.
//
//   Values          TranscriptOrigin              what `metadata.acp` says about an entry's record
//   Feature layer   ConversationChunks.key        whether a message is a live chunk, and of which reply
//                   TranscriptEntry.displayed     the entries the console lays out
//                   TranscriptEntry.conversation  Pretty's fold: chunk runs joined, notes summarised
//                   ConversationChunks.turn       the original messages behind a joined turn
//                   ConsoleRecordDetail.messageIDs  the messages an entry's fields reach
//
// Only messages the service marks as live `agent_message_chunk` text are joined, and only while
// they follow one another directly with the same ACP message and turn identity. Live
// `agent_thought_chunk` text the provider emitted is joined the same way into one thought, which
// never joins a reply; it keeps the role the service gave it, and Pretty shows it as Thinking. A message
// without that mark is a whole message and stays its own entry. The joined text is the chunks'
// content end to end, with nothing trimmed or inserted.

/// What a tool call returned: its output and, when it did not succeed, the service's error. Either
/// can be empty without the other.
struct ToolResult: Equatable {
    let output: String
    /// The service's reason the call ended without succeeding, trimmed. Nil on success.
    let error: String?

    init(output: String, error: String? = nil) {
        self.output = output
        let reason = error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        self.error = reason.isEmpty ? nil : reason
    }

    /// True when there is an error or any output to read.
    var hasText: Bool { error != nil || output.contains { !$0.isWhitespace } }
}

/// Where a tool call stands. This is the one mapping from a result to a status; every surface
/// reads it.
enum ToolStatus: Equatable {
    case running, done, failed, declined, cancelled, interrupted
    /// A call with no result whose worker is waiting for the developer's reply to a request. Never
    /// read from a result: only the ACP Pretty console sets it, for the open call it can identify.
    case awaitingApproval

    /// No result yet is running, and a result without an error is done. The service's fixed
    /// reasons name their own status, and any other error is a failure.
    init(result: ToolResult?) {
        guard let result else { self = .running; return }
        guard let error = result.error else { self = .done; return }
        var reason = error.lowercased()
        while reason.hasSuffix(".") { reason.removeLast() }
        switch reason {
        case "tool declined": self = .declined
        case "tool cancelled", "tool canceled": self = .cancelled
        case "tool interrupted": self = .interrupted
        default: self = .failed
        }
    }

    var word: String {
        switch self {
        case .running: "running"
        case .done: "done"
        case .failed: "failed"
        case .declined: "declined"
        case .cancelled: "cancelled"
        case .interrupted: "interrupted"
        // Written as the status it is everywhere it is read, visible row and spoken label alike.
        case .awaitingApproval: "Awaiting approval"
        }
    }
}

/// One entry of a console's structured transcript, built from the service's AG-UI messages. A
/// tool call and its result are one entry, so showing a window of entries never leaves a result
/// without its call. IDs are the service's message and tool-call IDs and stay stable as the
/// transcript grows.
struct TranscriptEntry: Identifiable, Equatable {
    enum Kind: Equatable {
        /// Text written by the agent, or by the developer when `fromUser` is set.
        case prose(String, fromUser: Bool)
        /// A tool call. `detail` is the call's own summary when it has one. `result` is nil while
        /// the call is still running.
        case tool(name: String, detail: String?, result: ToolResult?)
        /// A tool result whose call the service did not send.
        case output(ToolResult)
        /// A message from any other role, named as the service names it. The text can be empty:
        /// the entry then stands for a record whose content is only in its fields.
        case other(role: String, text: String)
    }

    let id: String
    let kind: Kind
    /// The service's reference or typed mark for this record. Pretty uses the reference to read
    /// a run of live chunks as one turn; see `ConversationChunks`.
    var origin: TranscriptOrigin? = nil
    /// For a Commander tool call, the `commander` correlation object its arguments carried and
    /// the live request state the projection matched to it. Nil for every other entry. Pretty
    /// links Commander calls only through it and the calls' own exact IDs; see `CommanderActivity`.
    var commander: CommanderCallFacts? = nil
    /// For a result whose call the service did not send: the tool call ID the result names, when
    /// it names one. Stored details are kept under it.
    var toolCallID: String? = nil
    /// This tool is the only call in the projected message of a live ACP permission.
    var isLivePermission = false

    /// The key the entry's stored details are kept under: the call's ID.
    var detailKey: String { toolCallID ?? id }

    var isFromUser: Bool {
        if case .prose(_, let fromUser) = kind { return fromUser }
        return false
    }
}

/// What the service's `metadata.acp` says about the record behind a transcript entry. Read once,
/// when the entry is built, by member access on the message's retained fields.
struct TranscriptOrigin: Equatable, Sendable {
    /// One piece of a streamed assistant reply.
    struct Chunk: Equatable, Sendable {
        /// The content exactly as sent, with its leading and trailing whitespace.
        var text: String
        /// The message directly before this one is a chunk of the same reply.
        var joinsPrevious: Bool
        /// The reply this chunk belongs to, so a reply can be followed past a quiet note.
        var key: ConversationChunks.Key? = nil
        /// Since the last chunk, a message that is a reply boundary arrived, even one that built
        /// no entry of its own (a tool result shown inside its call). Read from the original
        /// messages, so folding, the recent window and source lookup agree.
        var followsBoundary = false
    }

    /// The ACP session update, such as `agent_message_chunk` or `usage_update`.
    let kind: String
    /// IDs of the service messages this entry stands for, oldest first. One for an entry built
    /// from a message; every chunk for a joined turn.
    var sourceIDs: [String]
    /// Set on a live assistant chunk.
    var chunk: Chunk?
    /// One line for an operational record, such as context usage. Pretty shows it in place of
    /// the record's text. The text and every field stay in the record.
    var summary: String?
    /// Set on a developer's prompt whose reference says it carried media. Pretty uses it to keep
    /// the service's marker out of the prompt's text; see `PromptMediaIndicator`.
    var promptMedia: PromptMediaIndicator? = nil
    /// The provider's own message ID, when the reference carries one. A thought's stored times
    /// are kept under it.
    var messageID: String? = nil
    /// How many items the reference counts, such as a plan's entries.
    var itemCount: Int? = nil
    /// Set on the service's own compaction message: its status and the record behind it. Pretty
    /// draws it as the compaction row; see `PrettyCompaction`.
    var compaction: CompactionMark? = nil
    /// Set on a live reply chunk that is a resource link or a resource: the record behind it.
    /// Pretty draws what that record holds in the reply; see `ReplyAttachment`.
    var replyAttachment: ReplyAttachmentMark? = nil
    /// Set on a live session message update: the record behind each update the message stands
    /// for, in the order they arrived. Pretty draws the message those records hold; see
    /// `SessionMessage`.
    var sessionMessages: [SessionMessageMark] = []
    /// The exact live record whose prompts the focused composer can offer.
    var promptSuggestions: PromptSuggestionMark? = nil
    /// Set on a provider notice: the level its reference states, when it states one. Pretty keeps
    /// a warning, an error and a notice with no level in the open; see `NoticeMark`.
    var notice: NoticeMark? = nil
    /// Set on an ACP `plan_update` or `plan_removed` event the service could tie to one provider
    /// plan: its fingerprint of the provider session and that plan's own ID. Two events are about
    /// the same plan only when these are equal. It is opaque, and is never drawn, spoken or copied.
    var planIdentity: String? = nil
    /// The reference's source is exactly `live`: the event was observed by this console, so its
    /// sequence is the one a stored plan record was kept under. A reopened worker's console is
    /// provider history numbered afresh, while the records kept from its earlier live events
    /// remain under their old sequences; such an event's sequence names no record.
    var planIsLive = false
    /// The cursor and the turn of an identified plan event's own reference, when each is a
    /// non-empty string. A stored plan record is this event's only when it names both, and the
    /// identity, exactly (`PlanEventBinding`). Never drawn, spoken or copied.
    var planCursor: String? = nil
    var planTurnID: String? = nil
    /// Exact, typed evidence for a provider child. Its opaque identity is never presented.
    var child: ChildActivityMark? = nil
    /// Set on the service's own message for a provider observation gap: output this console did
    /// not receive. Pretty draws it as the history gap row; see `historyGapKind`.
    var isHistoryGap = false
    /// The service's typed legacy signal, independent of any ACP source reference.
    var providerSignal: ProviderSignalMark? = nil
}

enum ConversationChunks {
    static let liveSource = "live"
    static let chunkKind = "agent_message_chunk"
    /// A piece of the reasoning the provider emitted, as ACP names it.
    static let thoughtKind = "agent_thought_chunk"

    /// The reply a live chunk belongs to. Two chunks join only when their keys are equal, so a
    /// chunk with an ACP message ID never joins one without, or one with another ID.
    struct Key: Equatable, Sendable {
        let messageID: String?
        let turnID: String?
        /// A thought chunk. A thought and a reply never join.
        var isThought = false

        /// A reply the provider names explicitly, by a non-empty message ID and turn ID. Only
        /// such a reply grows past a quiet note (`bridges`); an unidentified chunk never does.
        var isIdentified: Bool { !isThought && messageID != nil && turnID != nil }
    }

    // MARK: Quiet notes inside a reply

    /// Out-of-band ACP session notes that report state and carry no conversation: a provider can
    /// send one between two chunks of the same reply, such as the new title in the middle of a
    /// word. Every other record, a notice, diagnostic, tool, user, attachment or thought included,
    /// is a reply boundary.
    static let quietNoteKinds: Set<String> = [
        "session_info_update", "usage_update", "available_commands_update",
        "current_mode_update", "config_option_update"
    ]

    /// The single proof of continuity shared by folding (`TranscriptEntry.entries(from:)` and
    /// `conversation`), the recent window (`TranscriptEntry.recent`) and source lookup (`turn`): an open,
    /// explicitly identified reply continues past a note of `kind` that is not a chunk and not the
    /// developer's. The note itself stays its own entry.
    static func bridges(open: Key?, noteKind: String?, role: String, isChunk: Bool) -> Bool {
        guard let open, open.isIdentified, !isChunk, role != "user", role != "assistant",
              let noteKind else { return false }
        return quietNoteKinds.contains(noteKind)
    }

    /// The one ambient line the Claude adapter writes to stderr while a reply streams: its idle
    /// compaction deciding not to run. Only this exact shape is bridged; any other stderr, a
    /// compaction that ran or failed included, stays a boundary. The row keeps its attention tone.
    static let ambientStderrPrefix = "[Provider stderr] [idle-compaction] skip:"

    static func isAmbientStderr(_ text: String) -> Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix(ambientStderrPrefix)
    }

    /// `bridges` for a service message: a live quiet note, or the ambient stderr line, with no
    /// tool call or result.
    static func bridges(open: Key?, message: AGUIMessage) -> Bool {
        guard message.toolCallID == nil, message.toolCalls?.isEmpty ?? true, !message.hasStructuredContent,
              message.role != "tool", ProviderSignalMark(message: message) == nil else { return false }
        let acp: [String: AGUIValue]? = if case .object(let fields)? = message.metadata?["acp"] { fields } else { nil }
        if (acp?["kind"]?.stringValue ?? "").isEmpty, isAmbientStderr(message.content ?? "") {
            return bridgesAmbient(open: open, role: message.role, isChunk: key(of: message) != nil)
        }
        guard let acp, acp["source"]?.stringValue == liveSource else { return false }
        return bridges(open: open, noteKind: acp["kind"]?.stringValue, role: message.role,
                       isChunk: key(of: message) != nil)
    }

    /// `bridges` for a built entry: a note entry whose origin names a quiet kind, or the ambient
    /// stderr line with or without an origin.
    static func bridges(open: Key?, entry: TranscriptEntry) -> Bool {
        guard case .other(let role, let text) = entry.kind, !entry.isThought,
              entry.toolCallID == nil, entry.providerSignal == nil else { return false }
        if (entry.origin?.kind ?? "").isEmpty, isAmbientStderr(text) {
            return bridgesAmbient(open: open, role: role, isChunk: entry.origin?.chunk != nil)
        }
        guard let origin = entry.origin else { return false }
        return bridges(open: open, noteKind: origin.kind, role: role, isChunk: origin.chunk != nil)
    }

    private static func bridgesAmbient(open: Key?, role: String, isChunk: Bool) -> Bool {
        guard let open, open.isIdentified, !isChunk else { return false }
        return role != "user" && role != "assistant" && role != "tool"
    }

    /// The key of a live assistant text chunk, or of a live thought chunk from any role but the
    /// developer's. Nil for every other message: a tool call or result, structured content,
    /// provider history, or a message with no ACP mark.
    static func key(of message: AGUIMessage) -> Key? {
        guard message.role != "user", message.toolCallID == nil, message.toolCalls?.isEmpty ?? true,
              ProviderSignalMark(message: message) == nil,
              case .object(let acp)? = message.metadata?["acp"],
              acp["source"]?.stringValue == liveSource,
              acp["contentType"]?.stringValue ?? "text" == "text",
              !message.hasStructuredContent else { return nil }
        let kind = acp["kind"]?.stringValue
        let isThought: Bool
        if kind == chunkKind, message.role == "assistant" {
            isThought = false
        } else if kind == thoughtKind {
            isThought = true
        } else {
            return nil
        }
        return Key(messageID: identity(acp["messageId"]), turnID: identity(acp["turnId"]), isThought: isThought)
    }

    private static func identity(_ value: AGUIValue?) -> String? {
        guard let text = value?.stringValue, !text.isEmpty else { return nil }
        return text
    }

    // MARK: Turn identity

    private static let turnSuffix = "#chunks"

    /// The ID of the Pretty turn that starts at a chunk. It depends only on the first chunk's
    /// message ID, so the turn keeps its place and its open state while more chunks arrive.
    static func turnID(firstChunkID: String) -> String { firstChunkID + turnSuffix }

    /// The first chunk's message ID, when `entryID` names a joined turn.
    static func firstChunkID(ofTurn entryID: String) -> String? {
        entryID.hasSuffix(turnSuffix) ? String(entryID.dropLast(turnSuffix.count)) : nil
    }

    /// The original messages of a joined turn, oldest first: the first chunk and each chunk of
    /// the same reply that follows it, directly or past quiet notes (`bridges`). The notes are
    /// not part of the turn; each keeps its own record. Nil when `entryID` is not a turn.
    static func turn(entryID: String, in messages: [AGUIMessage]) -> [AGUIMessage]? {
        guard let firstID = firstChunkID(ofTurn: entryID),
              let start = messages.firstIndex(where: { $0.id == firstID }),
              let key = key(of: messages[start]) else { return nil }
        var chunks = [messages[start]]
        var index = start + 1
        while index < messages.count {
            if self.key(of: messages[index]) == key {
                chunks.append(messages[index])
            } else if !bridges(open: key, message: messages[index]) {
                break
            }
            index += 1
        }
        return chunks
    }

    /// The text of a turn: each chunk's content end to end.
    static func text(of chunks: some Sequence<AGUIMessage>) -> String {
        chunks.reduce(into: "") { $0 += $1.content ?? "" }
    }
}

extension TranscriptOrigin {
    /// The origin of an entry with a service ACP reference or a typed legacy signal.
    /// - Parameter previous: the key of the message directly before this one.
    init?(message: AGUIMessage, key: ConversationChunks.Key?, previous: ConversationChunks.Key?) {
        let reference = message.metadata?["acp"]?.objectValue
        let signal = ProviderSignalMark(message: message)
        guard reference != nil || signal != nil else { return nil }
        let acp = reference ?? [:]
        providerSignal = signal
        kind = acp["kind"]?.stringValue ?? ""
        sourceIDs = [message.id]
        chunk = key.map { Chunk(text: message.content ?? "", joinsPrevious: $0 == previous, key: $0) }
        summary = message.role == "user" || message.role == "assistant" ? nil : Self.operationalSummary(kind: kind, acp: acp)
        promptMedia = message.role == "user" ? PromptMediaIndicator(acp: acp) : nil
        messageID = acp["messageId"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
        itemCount = acp["itemCount"]?.intValue
        compaction = CompactionMark(message: message, acp: acp)
        replyAttachment = ReplyAttachmentMark(message: message, acp: acp)
        sessionMessages = SessionMessageMark.marks(message: message, acp: acp)
        promptSuggestions = PromptSuggestionMark(message: message, acp: acp)
        notice = NoticeMark(message: message, acp: acp)
        planIdentity = Self.planIdentity(kind: kind, acp: acp)
        planIsLive = planIdentity != nil && acp["source"]?.stringValue == ConversationChunks.liveSource
        if planIdentity != nil {
            planCursor = acp["cursor"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
            planTurnID = acp["turnId"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
        }
        child = message.role == "system" ? ChildActivityMark(kind: kind, acp: acp) : nil
        isHistoryGap = Self.marksHistoryGap(message: message, acp: acp)
    }

    /// The kind the service gives the message it writes for a gap in a provider's observations:
    /// a live provider reporting one (`showObservationGap` in the ACP runner), or the native
    /// history reader finding one while a stopped worker is replayed (`projectConsoleHistory`).
    static let historyGapKind = "agentacp.gap"

    /// The source the service names on a reference it writes while replaying native history.
    static let historyReplaySource = "provider"

    /// What a replayed gap's reference never names. A gap is the place where records are missing,
    /// so it has no record, page or turn to open, and it is no one's message or tool call.
    static let replayGapAddressFields = ["cursor", "pageCursor", "turnId", "messageId", "toolCallId"]

    /// True only for that message: a kind of exactly `agentacp.gap`, from a role that is not the
    /// developer, the agent or a tool, with no tool call or result, on one of two references.
    ///
    /// - Live: the source is `live`. The text is Commander's own sentence, which the row shows
    ///   under its title; the provider's reason stays in the gap's source record, which Pretty
    ///   does not read.
    /// - Replayed: the source is `provider` and the reference names none of
    ///   `replayGapAddressFields`. The text is the provider's reason, when it gave one, and the row
    ///   shows it the same way, masked the same way. The entry reaches no Source but its own
    ///   message. A `provider` reference that names an address is a record of provider history,
    ///   never a gap, whatever kind it claims.
    ///
    /// The text is never read to decide this, so prose alone cannot mark a gap.
    static func marksHistoryGap(message: AGUIMessage, acp: [String: AGUIValue]) -> Bool {
        guard message.role != "user", message.role != "assistant", message.role != "tool",
              message.toolCallID == nil, message.toolCalls?.isEmpty ?? true,
              acp["kind"]?.stringValue == historyGapKind else { return false }
        switch acp["source"]?.stringValue {
        case ConversationChunks.liveSource:
            return true
        case historyReplaySource:
            // Absent, or an empty string, names nothing. Any other value is a claim.
            return replayGapAddressFields.allSatisfy { acp[$0] == nil || acp[$0]?.stringValue == "" }
        default:
            return false
        }
    }

    /// The ACP session update that states a plan as it now is, and the one that removes a plan.
    static let planUpdateKind = "plan_update"
    static let planRemovedKind = "plan_removed"

    /// The plan an event is about: `planIdentity` on a `plan_update` or `plan_removed` reference,
    /// when it is exactly 64 lower-case hexadecimal digits. Nil for any other kind or value; the
    /// event is then the folded session update it has always been.
    static func planIdentity(kind: String, acp: [String: AGUIValue]) -> String? {
        guard kind == planUpdateKind || kind == planRemovedKind,
              let text = acp["planIdentity"]?.stringValue, text.utf8.count == 64 else { return nil }
        let digits = UInt8(ascii: "0")...UInt8(ascii: "9"), letters = UInt8(ascii: "a")...UInt8(ascii: "f")
        return text.utf8.allSatisfy { digits.contains($0) || letters.contains($0) } ? text : nil
    }

    /// One line for a session update that reports state: usage, mode, commands, configuration.
    /// Nil for message and tool records, whose text is the content.
    static func operationalSummary(kind: String, acp: [String: AGUIValue]) -> String? {
        guard kind.hasSuffix("_update"), kind != "tool_call_update" else { return nil }
        if case .object(let usage)? = acp["usage"], let used = usage["used"]?.numberValue?.int64Value {
            var line = "Context " + compact(used)
            if let size = usage["size"]?.numberValue?.int64Value, size > 0 { line += " of " + compact(size) }
            line += " tokens"
            if case .object(let cost)? = usage["cost"], let amount = cost["amount"]?.numberValue {
                line += " · " + amount.literal + (cost["currency"]?.stringValue.map { " " + $0 } ?? "")
            }
            return line
        }
        var name = kind.dropLast("_update".count).replacingOccurrences(of: "_", with: " ")
        name = name.prefix(1).uppercased() + name.dropFirst()
        if let mode = acp["modeId"]?.stringValue, !mode.isEmpty { return name + " · " + mode }
        if let count = acp["itemCount"]?.intValue { return name + " · " + String(count) }
        return name
    }

    /// A token count to three figures: 950, 45.2k, 200k, 1.2M, 3.4B. The same in every locale.
    /// Any Int64 is formatted without overflow; a negative count is written in full.
    static func compact(_ count: Int64) -> String {
        func scaled(_ unit: Int64, _ suffix: String) -> String {
            // Divide first, so the largest counts cannot overflow; round half up to tenths.
            let step = unit / 10
            let (quotient, remainder) = count.quotientAndRemainder(dividingBy: step)
            let tenths = quotient + (remainder >= step - remainder ? 1 : 0)
            return String(tenths / 10) + (tenths % 10 == 0 || tenths >= 1000 ? "" : "." + String(tenths % 10)) + suffix
        }
        if count < 1000 { return String(count) }
        // A count that would round up to 1000 of a unit is written in the next unit.
        if count < 999_950 { return scaled(1000, "k") }
        if count < 999_950_000 { return scaled(1_000_000, "M") }
        return scaled(1_000_000_000, "B")
    }
}

extension TranscriptEntry {
    /// How many recent entries a request surface (the PiP) shows as context.
    static let recentWindow = 4

    /// Builds transcript entries from AG-UI messages. Each tool call is paired with the `tool`
    /// message that answers it by tool-call ID. When several answer one call, the row shows the
    /// last and the call's fields list every one. `user` and `assistant` text is prose. Text from any
    /// other role keeps its role, and a message with no text and no tool call still has an entry,
    /// so its fields stay reachable.
    static func entries(from messages: [AGUIMessage]) -> [TranscriptEntry] {
        var results: [String: ToolResult] = [:]
        var callIDs = Set<String>()
        for message in messages {
            if message.role == "tool", let callID = message.toolCallID {
                results[callID] = ToolResult(output: message.content ?? "", error: message.error)
            }
            for call in message.toolCalls ?? [] { callIDs.insert(call.id) }
        }
        var entries: [TranscriptEntry] = []
        // The live-chunk key of the message before this one, so a chunk knows whether it
        // continues a reply. Any other message, a tool result included, ends the reply.
        var previousChunk: ConversationChunks.Key?
        // The reply open before this message, past quiet notes, and whether a boundary message
        // came since its last chunk. An absorbed tool result builds no entry but still ends it.
        var openReply: ConversationChunks.Key?
        var boundary = false
        for message in messages {
            let chunk = ConversationChunks.key(of: message)
            defer { previousChunk = chunk }
            let followsBoundary = chunk != nil && boundary
            if chunk != nil {
                openReply = chunk
                boundary = false
            } else if !ConversationChunks.bridges(open: openReply, message: message) {
                boundary = true
            }
            if message.role == "tool" {
                // A result with a known call is shown inside that call's entry.
                if let callID = message.toolCallID, callIDs.contains(callID) { continue }
                // A result without its call stays readable, including a failure with no output.
                // Each one is its own entry under its message ID, so several for one missing
                // call all stay, in the order they arrived.
                let result = ToolResult(output: message.content ?? "", error: message.error)
                let origin = TranscriptOrigin(message: message, key: nil, previous: nil)
                // With nothing to read it is still a record: its metadata and every other field
                // are reached from the entry, which says that it has no text.
                entries.append(TranscriptEntry(
                    id: message.id, kind: result.hasText ? .output(result) : .other(role: message.role, text: ""),
                    origin: origin, toolCallID: message.toolCallID))
                continue
            }
            let text = (message.content ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let calls = message.toolCalls ?? []
            var origin = TranscriptOrigin(message: message, key: chunk, previous: previousChunk)
            origin?.chunk?.followsBoundary = followsBoundary
            if message.role == "user" || message.role == "assistant" || message.role.isEmpty {
                if !text.isEmpty {
                    entries.append(TranscriptEntry(id: message.id, kind: .prose(text, fromUser: message.role == "user"), origin: origin))
                } else if calls.isEmpty {
                    entries.append(TranscriptEntry(id: message.id, kind: .other(role: message.role, text: ""), origin: origin))
                }
            } else if !text.isEmpty || calls.isEmpty {
                entries.append(TranscriptEntry(id: message.id, kind: .other(role: message.role, text: text), origin: origin))
            }
            let acp = message.metadata?["acp"]
            let livePermission = calls.count == 1 && acp?["kind"]?.stringValue == "acp.permission_request"
                && acp?["source"]?.stringValue == ConversationChunks.liveSource
                && acp?["cursor"]?.stringValue?.isEmpty == false
            for call in calls {
                entries.append(TranscriptEntry(
                    id: call.id,
                    kind: .tool(name: call.function.name, detail: detail(of: call.function.arguments),
                                result: results[call.id]),
                    commander: CommanderCallFacts(arguments: call.function.arguments),
                    isLivePermission: livePermission))
            }
        }
        return entries
    }

    /// The `detail` string of a tool call's JSON arguments, when the object carries one.
    private static func detail(of arguments: String) -> String? {
        guard let object = try? JSONSerialization.jsonObject(with: Data(arguments.utf8)) as? [String: Any],
              let detail = object["detail"] as? String, !detail.isEmpty else { return nil }
        return detail
    }
}

extension TranscriptEntry {
    var providerSignal: ProviderSignalMark? { origin?.providerSignal }

    /// The service messages this entry stands for, oldest first. Empty for an entry that is not
    /// built from a marked message, whose own `id` names its record.
    var sourceIDs: [String] { origin?.sourceIDs ?? [] }

    /// True when the message directly before this entry's is a chunk of the same reply.
    var continuesTurn: Bool { origin?.chunk?.joinsPrevious ?? false }

    /// How each entry stands to the reply open before it, from one forward pass that applies
    /// `ConversationChunks.bridges`. Both `conversation` and `recent` read it.
    enum Continuity: Equatable { case opens, joins, bridgedNote }

    static func continuity(_ entries: [TranscriptEntry]) -> [Continuity] {
        var open: ConversationChunks.Key?
        var pastNote = false
        return entries.map { entry in
            if let chunk = entry.origin?.chunk {
                let key = chunk.key
                // Directly after a chunk, the entries' own adjacency decides; past a note, only an
                // explicitly identified reply continues.
                let joins = open != nil && key == open && !chunk.followsBoundary
                    && (pastNote ? key?.isIdentified == true : chunk.joinsPrevious)
                open = key
                pastNote = false
                return joins ? .joins : .opens
            }
            if ConversationChunks.bridges(open: open, entry: entry) {
                pastNote = true
                return .bridgedNote
            }
            open = nil
            pastNote = false
            return .opens
        }
    }

    /// Reasoning the provider emitted as live ACP thought chunks, joined like a reply.
    var isThought: Bool { origin?.kind == ConversationChunks.thoughtKind }

    /// The entries a console lays out, from the entries built from its messages: each run of
    /// live chunks of one reply as one turn, operational notes summarised and blank prose left
    /// out. The view then groups routine entries into activities, which hold every entry they
    /// stand for.
    static func displayed(_ entries: [TranscriptEntry]) -> [TranscriptEntry] {
        conversation(entries).filter(PrettyContent.isSubstantive)
    }

    /// Joins live chunks into turns. Each run of live chunks of one reply is one assistant turn
    /// whose text is the chunks' content end to end, whitespace included. The turn's ID comes
    /// from its first chunk and its origin lists every chunk's message ID. A turn of only
    /// whitespace keeps the assistant's exact text for inspection. An operational note reads
    /// as its one-line summary. Every other entry keeps its original content and place.
    static func conversation(_ entries: [TranscriptEntry]) -> [TranscriptEntry] {
        guard entries.contains(where: {
            $0.origin?.chunk != nil || $0.origin?.summary != nil
        }) else { return entries }
        var shown: [TranscriptEntry] = []
        shown.reserveCapacity(entries.count)
        // The open turn. It is held apart so its text grows in place. `thoughtRole` is the role
        // of a thought's first chunk, nil for a reply.
        var turn: (id: String, origin: TranscriptOrigin, text: String, thoughtRole: String?)?
        // Quiet notes that arrived inside the open reply. They follow it, in their own order.
        var notes: [TranscriptEntry] = []
        let standings = continuity(entries)

        func note(_ entry: TranscriptEntry) -> TranscriptEntry {
            if entry.providerSignal == nil, let origin = entry.origin, let summary = origin.summary,
               case .other(let role, _) = entry.kind {
                return TranscriptEntry(id: entry.id, kind: .other(role: role, text: summary), origin: origin)
            }
            return entry
        }

        func close() {
            defer { shown += notes; notes = [] }
            guard let open = turn else { return }
            // A thought stays the service's record of its role, text exactly as joined.
            if let role = open.thoughtRole {
                shown.append(TranscriptEntry(id: open.id, kind: .other(role: role, text: open.text), origin: open.origin))
                turn = nil
                return
            }
            // A reply that is only whitespace has nothing to read as prose. It stays as the
            // assistant's record so its fields stay reachable from the turn. Whitespace is kept
            // exactly, including beside the other chunks of a reply.
            let kind: Kind = open.text.contains(where: { !$0.isWhitespace })
                ? .prose(open.text, fromUser: false)
                : .other(role: "assistant", text: open.text)
            shown.append(TranscriptEntry(id: open.id, kind: kind, origin: open.origin))
            turn = nil
        }

        for (entry, standing) in zip(entries, standings) {
            if standing == .bridgedNote, turn != nil {
                notes.append(note(entry))
                continue
            }
            guard let origin = entry.origin else { close(); shown.append(entry); continue }
            if let chunk = origin.chunk {
                if standing == .joins, turn != nil {
                    turn?.text += chunk.text
                    turn?.origin.sourceIDs += origin.sourceIDs
                } else {
                    // The first chunk, or the first one inside a window that starts mid-reply.
                    close()
                    var opened = origin
                    opened.chunk?.joinsPrevious = false
                    var thoughtRole: String?
                    if opened.kind == ConversationChunks.thoughtKind {
                        if case .other(let role, _) = entry.kind { thoughtRole = role } else { thoughtRole = "assistant" }
                    }
                    turn = (ConversationChunks.turnID(firstChunkID: entry.id), opened, chunk.text, thoughtRole)
                }
                continue
            }
            close()
            shown.append(note(entry))
        }
        close()
        return shown
    }

    /// The most recent entries for a request surface: the last `count` of them, where a
    /// streamed reply counts once however many chunks it has, so the window never opens inside
    /// a reply.
    static func recent(_ entries: [TranscriptEntry], count: Int = recentWindow) -> [TranscriptEntry] {
        var start = entries.count, units = 0
        // A quiet note inside a reply belongs to that reply's unit, so it never opens a window.
        let standings = continuity(entries)
        // Walking back, a unit is counted at the entry that opens it, so the walk stops on one.
        while start > 0, units < count {
            start -= 1
            if standings[start] == .opens { units += 1 }
        }
        return Array(entries[start...])
    }

    /// The current conversation turn: the developer's latest prompt and everything after it, or
    /// every entry when there is no prompt. A prompt is never a chunk of a streamed reply, so the
    /// turn never opens inside one. Pretty in the PiP reads its items from this
    /// (`ActivityConversation.recent`).
    static func currentTurn(_ entries: [TranscriptEntry]) -> [TranscriptEntry] {
        guard let prompt = entries.lastIndex(where: \.isFromUser), prompt > 0 else { return entries }
        return Array(entries[prompt...])
    }
}

extension ConsoleRecordDetail {
    /// The IDs of the service messages that the fields of entry `entryID` show, oldest first.
    /// It follows the lookup `resolve` makes: a joined turn reaches every chunk's message; a
    /// message entry reaches that message; a tool call reaches the message that made the call,
    /// then every result that answers it. Empty when the ID names nothing in `messages`.
    ///
    /// Taken over every entry of `TranscriptEntry.conversation(_:)`, the IDs cover every
    /// message: nothing the service sent is out of reach of a disclosure.
    static func messageIDs(entryID: String, in messages: [AGUIMessage]) -> [String] {
        if let chunks = ConversationChunks.turn(entryID: entryID, in: messages) { return chunks.map(\.id) }
        if messages.contains(where: { $0.id == entryID }) { return [entryID] }
        if let calling = messages.first(where: { ($0.toolCalls ?? []).contains { $0.id == entryID } }) {
            return [calling.id] + messages.filter { $0.role == "tool" && $0.toolCallID == entryID }.map(\.id)
        }
        return []
    }

    /// The fields behind a joined turn: the turn as the console reads it, then every chunk's message
    /// exactly as the service sent it, metadata included, in the order they arrived.
    static func turnSections(_ chunks: [AGUIMessage]) -> [Section] {
        let originals: [AGUIValue] = chunks.map { message in
            let fields: AGUIValue = message.allFields
            return fields
        }
        let isThought = chunks.first.flatMap { ConversationChunks.key(of: $0) }?.isThought ?? false
        var turn: [String: AGUIValue] = [
            "role": .string(chunks.first?.role ?? "assistant"),
            "content": .string(ConversationChunks.text(of: chunks)),
            "chunkCount": .number(AGUINumber(chunks.count)),
            "messageIds": .array(chunks.map { .string($0.id) })
        ]
        if let first = chunks.first, let key = ConversationChunks.key(of: first) {
            turn["id"] = .string(ConversationChunks.turnID(firstChunkID: first.id))
            if let messageID = key.messageID { turn["acpMessageId"] = .string(messageID) }
            if let turnID = key.turnID { turn["acpTurnId"] = .string(turnID) }
        }
        let count = chunks.count
        return [
            Section(
                id: "turn", title: "Turn",
                provenance: (isThought ? "The provider's emitted thinking" : "One assistant reply")
                    + " as this view reads it: the content of \(count) live ACP "
                    + "\(count == 1 ? "chunk" : "chunks") end to end, with nothing trimmed or added. "
                    + "The service sent each chunk as its own message.",
                json: AGUIValue.object(turn).prettyText),
            Section(
                id: "chunks", title: "Chunks",
                provenance: "Commander's AG-UI message for each chunk, in the order they arrived, with its own ID "
                    + "and ACP source reference.",
                json: AGUIValue.array(originals).prettyText)
        ]
    }
}

// MARK: - Activity events

/// What Pretty shows for an activity line: a symbol, a short label and the event's readable text.
/// It is built from the routing the transcript already did: the entry's role and text, and its
/// ACP kind and one-line summary. Nothing is inferred beyond them, and nothing here answers or
/// acts on anything; the entry's fields and source stay where its row's action reaches them.
///
/// Recognised: `usage_update` Context, `current_mode_update` Mode, `available_commands_update`
/// Commands, `session_info_update` Session, `config_option_update` Config, `plan` Plan, and the
/// service's relayed `[Provider stderr]`, `[Provider stdout]`, `[Provider event: …]` and
/// `[Service …]` text. A provider `notice` is read by its reference's level alone (`NoticeMark`):
/// Warning, Error or Notice, with its title as sent. Any other record with an ACP kind is named
/// by that kind and shows its own text. A record with no text has an empty detail: its content is
/// only in its fields.
struct ActivityEvent: Equatable, Sendable {
    enum Tone: Equatable, Sendable {
        case quiet
        /// May need the developer: harness stderr, a provider event about a permission, or a
        /// notice the provider sent as a warning or an error.
        case attention
    }

    let symbol: String
    let label: String
    let detail: String
    let tone: Tone
    /// The event joins the group of finished lines beside it. False for an event that stays in
    /// the open at its own position: every attention event, and a notice with no stated level.
    /// Pretty still folds a known line of routine startup stderr, which it decides from the
    /// entry and the one before it (`RoutineStartupStderr`), never from this value.
    let folds: Bool

    var accessibilityLabel: String {
        label + ": " + (detail.isEmpty ? "no text, content in its fields" : detail)
    }

    /// Nil for an entry that is not activity: a prompt, reply, tool, result or thought, and a
    /// note with neither an ACP kind nor a relayed marker, which keeps its role note.
    /// - Parameter hidesSecrets: the transcript setting (`ToolDetailStore.hidesSecrets`). It
    ///   masks a provider notice's title and a legacy hook's preview.
    init?(entry: TranscriptEntry, hidesSecrets: Bool = false) {
        guard case .other(let role, let text) = entry.kind, !entry.isThought,
              role != "user", role != "assistant" else { return nil }
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let kind = entry.origin?.kind ?? ""

        if let signal = entry.providerSignal {
            // A model failure uses its own failure line. Hook labels come from the typed signal.
            guard let event = ActivityEvent(hook: signal, body: body, hidesSecrets: hidesSecrets) else { return nil }
            self = event
        } else if SessionMessageMark.Kind(rawValue: kind) != nil {
            // An update of a message from another session that is not drawn as that message: its
            // record is not read, is still being read, or says the message is not incoming. The
            // line names the update and nothing else. The service's text for one update may hold
            // a piece of a value that only the whole message's text shows to be a secret.
            self.init(symbol: "circle.dashed", label: Self.sessionMessageLabel, detail: "", tone: .quiet)
        } else if let notice = entry.origin?.notice {
            // Judged by its reference alone, before any text is read.
            self.init(notice: notice, body: body, hidesSecrets: hidesSecrets)
        } else if let rest = Self.after("[Provider stderr]", in: body) {
            self.init(symbol: "exclamationmark.bubble", label: "stderr", detail: rest, tone: .attention)
        } else if let rest = Self.after("[Provider stdout]", in: body) {
            self.init(symbol: "text.alignleft", label: "stdout", detail: rest, tone: .quiet)
        } else if body.hasPrefix("[Provider event:"), let close = body.firstIndex(of: "]") {
            let name = body[body.index(body.startIndex, offsetBy: "[Provider event:".count)..<close]
                .trimmingCharacters(in: .whitespaces)
            let rest = body[body.index(after: close)...].trimmingCharacters(in: .whitespacesAndNewlines)
            if name == Self.permissionRequested {
                // The live approval request. Its question is the one the request form answers;
                // the choice list Commander appended for text surfaces is left out here, since the
                // form draws the choices. The record and its fields keep the text as sent.
                let question = Self.withoutChoiceInstructions(rest)
                self.init(symbol: "hand.raised", label: "Approval",
                          detail: question.isEmpty ? "requested" : question, tone: .attention)
                return
            }
            let detail = [name, rest].filter { !$0.isEmpty }.joined(separator: " · ")
            let permission = detail.range(of: "permission", options: .caseInsensitive) != nil
            self.init(symbol: permission ? "hand.raised" : "bolt.horizontal", label: "Provider",
                      detail: detail, tone: permission ? .attention : .quiet)
        } else if body.hasPrefix("[Service "), let close = body.firstIndex(of: "]") {
            let name = body[body.index(body.startIndex, offsetBy: "[Service ".count)..<close]
            let rest = body[body.index(after: close)...].trimmingCharacters(in: .whitespacesAndNewlines)
            self.init(symbol: "gearshape", label: "Service",
                      detail: [String(name), rest].filter { !$0.isEmpty }.joined(separator: " · "), tone: .quiet)
        } else if !kind.isEmpty {
            let known: (symbol: String, label: String)? = switch kind {
            case "usage_update": ("gauge.with.dots.needle.33percent", "Context")
            case "current_mode_update": ("slider.horizontal.3", "Mode")
            case "available_commands_update": ("command", "Commands")
            case "session_info_update": ("info.circle", "Session")
            case "config_option_update": ("switch.2", "Config")
            case "plan": ("list.bullet", "Plan")
            default: nil
            }
            let label = known?.label ?? Self.humanized(kind)
            self.init(symbol: known?.symbol ?? "circle.dashed", label: label,
                      detail: Self.detail(body, kind: kind, label: label), tone: .quiet)
        } else {
            return nil
        }
    }

    /// - Parameter folds: nil folds a quiet event and keeps an attention event in the open.
    init(symbol: String, label: String, detail: String, tone: Tone, folds: Bool? = nil) {
        self.symbol = symbol
        self.label = label
        self.detail = detail
        self.tone = tone
        self.folds = folds ?? (tone == .quiet)
    }

    /// The line for a session message update that is not drawn as its message. It holds no text
    /// of the update and names no sender.
    static let sessionMessageLabel = "Session message"
    /// The provider event name the ACP runner gives a live input request.
    static let permissionRequested = "Permission requested"
    /// The line Commander appends to a question that offers choices, before one `Label [id]` line
    /// per choice. The same text `RequestPresentation.promptWithoutChoiceList` removes.
    static let choiceInstructions = "\nReply with one of the IDs in brackets."

    /// `question` without Commander's appended choice instructions, only when they are exactly
    /// there: the instruction line, then one or more `Label [id]` lines to the end and nothing
    /// else. Any other text, a provider's own brackets included, is returned unchanged.
    static func withoutChoiceInstructions(_ question: String) -> String {
        guard let range = question.range(of: choiceInstructions, options: .backwards) else { return question }
        let tail = question[range.upperBound...]
        guard tail.hasPrefix("\n") else { return question }
        let lines = tail.dropFirst().split(separator: "\n", omittingEmptySubsequences: false)
        let isChoice: (Substring) -> Bool = { line in
            guard line.hasSuffix("]"), let open = line.range(of: " [", options: .backwards) else { return false }
            let label = line[..<open.lowerBound]
            let id = line[open.upperBound..<line.index(before: line.endIndex)]
            return !label.trimmingCharacters(in: .whitespaces).isEmpty && !id.isEmpty && !id.contains("]")
        }
        guard !lines.isEmpty, lines.allSatisfy(isChoice) else { return question }
        return question[..<range.lowerBound].trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The text after `marker`, trimmed. Nil when `body` does not start with it.
    private static func after(_ marker: String, in body: String) -> String? {
        guard body.hasPrefix(marker) else { return nil }
        return body.dropFirst(marker.count).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The readable part of a record's text: without a leading `[ACP kind]` marker, and without
    /// the label the summary already starts with (`Context 13.6k …` reads `13.6k …`).
    private static func detail(_ body: String, kind: String, label: String) -> String {
        var text = Substring(body)
        let marker = "[ACP " + kind + "]"
        if text.hasPrefix(marker) { text = text.dropFirst(marker.count) }
        text = Substring(text.trimmingCharacters(in: .whitespaces))
        if text.hasPrefix(label) {
            let rest = text.dropFirst(label.count)
            if rest.isEmpty || rest.first == " " {
                text = Substring(rest.trimmingCharacters(in: .whitespaces))
                if text.hasPrefix("·") { text = Substring(text.dropFirst().trimmingCharacters(in: .whitespaces)) }
            }
        }
        return String(text)
    }

    /// `tool_call_update` reads `Tool call update`; `acp.prompt_result` reads `Prompt result`.
    private static func humanized(_ kind: String) -> String {
        let last = kind.split(separator: ".").last.map(String.init) ?? kind
        let words = last.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }
}

// MARK: - Routine startup stderr

/// The stderr lines the Claude ACP adapter writes on every session start, which Pretty folds with
/// the session updates beside them instead of drawing each in the open. Pretty alone reads this
/// (`ActivityConversation.items`): the entry and record keep their text, and `ActivityEvent` still
/// names the line harness stderr.
///
/// Only these whole lines match, each anchored at both ends; a line that merely starts like one
/// stays in the open, as every other stderr does:
///
/// - `[session/create] sessionId=<uuid> phase=<phase> durationMs=<n> totalMs=<n>`, for the nine
///   phases the adapter names and nothing after the total;
/// - `[session/query] sessionId=<uuid> resume=none apiType=native baseUrl=native`;
/// - Node's `(node:<pid>) [CLAUDE_SDK_CAN_USE_TOOL_SHADOWED] Warning:` advisory about bare
///   `allowedTools` entries, with its list of tool names;
/// - Node's `--trace-warnings` hint, which names no warning of its own. It is routine only as the
///   line directly after that advisory (`folds(after:)`), because Node prints it once, after the
///   first warning of the process: alone, or after any other warning, it belongs to something
///   this list does not know and stays in the open.
enum RoutineStartupStderr: Equatable, Sendable {
    /// A `session/create` phase timing or the `session/query` line.
    case session
    /// The SDK's advisory that `canUseTool` is shadowed by bare `allowedTools` entries.
    case shadowedToolsAdvisory
    /// Node's hint about `--trace-warnings`. Routine only where `folds(after:)` says so.
    case traceWarningsHint

    private static let prefix = "[Provider stderr] "
    private static let uuid = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
    /// The text after `prefix`, whole: each pattern is matched from its first character to its last.
    private static let shapes: [(kind: RoutineStartupStderr, pattern: NSRegularExpression)] = [
        (.session, #"\[session/create\] sessionId="# + uuid
            + " phase=(?:validate-cwd|settings|prepare-query|sdk-initialize|models|modes|agents|ultracode|register)"
            + " durationMs=[0-9]+ totalMs=[0-9]+"),
        (.session, #"\[session/query\] sessionId="# + uuid + " resume=none apiType=native baseUrl=native"),
        // The SDK's whole message, as the installed SDK emits it: nothing may follow it.
        (.shadowedToolsAdvisory, #"\(node:[0-9]+\) \[CLAUDE_SDK_CAN_USE_TOOL_SHADOWED\] Warning: "#
            + "canUseTool will not be invoked for: [A-Za-z0-9_-]+(?:, [A-Za-z0-9_-]+)*"
            + NSRegularExpression.escapedPattern(for: ". Bare allowedTools entries auto-approve the whole tool before the "
                + "callback is consulted. To gate every tool call, use a PreToolUse hook; or remove the bare names from "
                + "allowedTools so they fall through to canUseTool. Allow rules from settings files can also shadow the "
                + "callback but are not visible here.")),
        (.traceWarningsHint, #"\(Use `node --trace-warnings \.\.\.` to show where the warning was created\)"#)
    ].map { (kind: RoutineStartupStderr, pattern: String) in
        (kind, try! NSRegularExpression(pattern: "^" + pattern + #"\z"#))
    }

    /// Nil for every entry that is not one of the known lines: a prompt, reply, tool or thought;
    /// a record with an ACP kind or a notice reference; a role other than `system`, which is the
    /// role the service gives relayed harness output; text of more than one line; any other text.
    init?(entry: TranscriptEntry) {
        guard case .other("system", let text) = entry.kind, !entry.isThought, entry.toolCallID == nil,
              entry.providerSignal == nil, (entry.origin?.kind ?? "").isEmpty, entry.origin?.notice == nil else { return nil }
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard body.hasPrefix(Self.prefix), !body.contains(where: \.isNewline) else { return nil }
        let rest = String(body.dropFirst(Self.prefix.count))
        let whole = NSRange(rest.startIndex..., in: rest)
        guard let shape = Self.shapes.first(where: { $0.pattern.firstMatch(in: rest, range: whole)?.range == whole })
        else { return nil }
        self = shape.kind
    }

    /// Whether the line folds, given the routine line directly before it in the conversation.
    /// The hint folds only straight after the advisory; the other lines fold wherever they are.
    func folds(after previous: RoutineStartupStderr?) -> Bool {
        self != .traceWarningsHint || previous == .shadowedToolsAdvisory
    }
}
