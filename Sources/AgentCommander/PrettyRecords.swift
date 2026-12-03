import CryptoKit
import Foundation

// PRETTY RECORDS (DESIGN.md, "Pretty transcript"; spec sections G and H)
// What the older Claude runner keeps beside the console, read through `ToolDetailStore`:
//
//   job        a background command or a child agent, joined to its call by exact tool_use_id
//   turn_end   one per result envelope: duration, stop reason, error flag
//   thought    a thought's times and text; this runner sends no console event for it
//
// And one record the service itself keeps, for a local ACP worker:
//
//   form_outcome   the owner's reply to a form request, under `form-outcome:` and the request
//                  ID: accept, decline or cancel. The runner cannot write that namespace.
//
//   Value          PrettyTurnEnd          the end-of-turn line: words and ink
//                  PrettyFormOutcome      the line after a form reply: "Answered a form"
//                  PrettyToolCard         a call drawn as a card: choices, a plan, a deliverable
//                  PrettyChoiceQuestion   one question of a choice card
//                  PrettyDeliverable      a published artifact or a sent file
//   Feature layer  ProviderJobs.jobs      the background jobs of one console's `job` records
//                  PrettyRecordPlacement  where a record sits, by console sequence
//
// A record is placed by its console sequence against entries whose own sequence is known. When
// the neighbouring entry's sequence is not known, the record is left out. No client-side guess.
// The one record with no sequence that is placed is the older runner's thought from before the
// worker's first console event: it sits before console event 1 (`isBeforeFirstEvent`). A form
// outcome from before the first event has sequence 0 and follows the same rule.

// MARK: - Background jobs from `job` records

enum ProviderJobs {
    /// The jobs the `job` records describe, in the order of the calls that started them. Each is
    /// joined to its console call by the record's exact `tool_use_id`. A record of a kind other
    /// than `command` or `agent`, or with no state, gives no job.
    ///
    /// With `hidesSecrets` (the transcript setting), every text a record gives a line is masked
    /// before anything is derived from it: the description, the child's open call, and the exit
    /// summary a failure's first sentence is cut from. The line, its VoiceOver label and its
    /// announcement are built from the masked text. The exit summary as stored stays in `result`,
    /// which the opened line shows only after Reveal.
    static func jobs(summaries: [ToolDetailSummary], record: (String) -> ToolDetailRecord? = { _ in nil },
                     entries: [TranscriptEntry], worker: String, hidesSecrets: Bool = false) -> [BackgroundJob] {
        func shown(_ text: String?) -> String? {
            guard hidesSecrets, let text else { return text }
            return SecretValues.masked(prose: text).text
        }
        let lastPrompt = entries.lastIndex(where: \.isFromUser) ?? -1
        var calls: [String: Int] = [:]
        for (index, entry) in entries.enumerated() {
            if case .tool = entry.kind { calls[ToolDetailStore.storedKey(worker: worker, key: entry.id)] = index }
        }
        let records = summaries.filter { $0.kind == "job" }.sorted {
            let a = $0.toolUseID.flatMap { calls[$0] } ?? Int.max, b = $1.toolUseID.flatMap { calls[$0] } ?? Int.max
            return a != b ? a < b : ($0.sequence ?? 0, $0.key) < ($1.sequence ?? 0, $1.key)
        }
        var jobs: [BackgroundJob] = []
        var seen = Set<String>()
        for summary in records {
            guard let callID = summary.toolUseID, !callID.isEmpty, let state = summary.state, !state.isEmpty,
                  let kind: BackgroundJob.Kind = summary.jobKind == "agent" ? .providerChild
                      : summary.jobKind == "command" ? .command : nil,
                  seen.insert(callID).inserted else { continue }
            var job = BackgroundJob(kind: kind, recordID: callID, state: state)
            job.detailKey = summary.key
            job.text = shown(summary.title?.trimmingCharacters(in: .whitespacesAndNewlines))
            let word = state.lowercased()
            // The runner's observation time, shown only while the record says running.
            if word == "running" { job.startedAt = summary.started }
            if word == "running", let tool = summary.openToolName, !tool.isEmpty {
                job.liveSentence = ActivityWords.provider(name: tool, detail: shown(summary.openToolArg)).running
            }
            // The exit summary is in the full record, read when the line opens or the job fails.
            let result = record(summary.key)?.result?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !result.isEmpty {
                job.result = result
                // Masked whole, then cut: a secret the sentence's end falls inside stays hidden.
                let masked = hidesSecrets ? SecretValues.masked(prose: result) : (text: result, count: 0)
                if masked.count > 0 { (job.hiddenResult, job.hiddenCount) = (masked.text, masked.count) }
                if word == "failed" { job.error = ActivityFailureWords.firstSentence(masked.text).first }
            }
            // A job whose call this console no longer holds is kept only while it has not ended.
            job.isSinceLastPrompt = calls[callID].map { $0 > lastPrompt } ?? false
            jobs.append(job)
        }
        return jobs
    }

    /// The `job` records whose full copy the stack reads at once: a failure shows its reason.
    static func recordsToRead(_ summaries: [ToolDetailSummary]) -> [String] {
        summaries.filter { $0.kind == "job" && $0.state?.lowercased() != "running" && ($0.resultBytes ?? 0) > 0 }.map(\.key)
    }
}

// MARK: - The end-of-turn line

struct PrettyTurnEnd: Identifiable, Equatable {
    enum Tone: Equatable { case attention, secondary }

    /// The record's own key.
    let id: String
    let sentence: ActivitySentence
    let tone: Tone
    /// The line states why the turn stopped. A stop reason wins over a duration.
    var isStop = false

    /// What one `turn_end` record says, or nil when it says nothing to draw: `end_turn` with no
    /// duration. The stop-reason words are spec section H's.
    init?(_ summary: ToolDetailSummary, requiresStopReason: Bool = false) {
        guard summary.kind == "turn_end" else { return nil }
        id = summary.key
        switch summary.stopReason?.lowercased() {
        case "max_tokens":
            (sentence, tone, isStop) = (ActivitySentence("Stopped: reached the output limit"), .attention, true)
        case "max_turn_requests":
            (sentence, tone, isStop) = (ActivitySentence("Stopped: reached the request limit for one turn"), .attention, true)
        case "refusal":
            (sentence, tone, isStop) = (ActivitySentence("The model declined to continue"), .attention, true)
        case "cancelled":
            (sentence, tone, isStop) = (ActivitySentence("This turn was cancelled"), .secondary, true)
        default:
            guard !requiresStopReason else { return nil }
            if summary.isError == true {
                // The provider marked the result an error and named none of the reasons above.
                (sentence, tone, isStop) = (ActivitySentence("Stopped"), .secondary, true)
            } else if let duration = summary.durationMS, duration >= 0 {
                sentence = ActivitySentence(.text("Worked for "), .mono(ElapsedTime.text(Double(duration) / 1000)))
                tone = .secondary
            } else {
                return nil
            }
        }
    }

    var spoken: String { sentence.plain }

    /// A stopped ACP console without transcript history can state only its latest retained
    /// typed stop reason. With missing order or competing records at the last position, it
    /// has no exact result to show.
    static func latestRetainedStop(_ summaries: [ToolDetailSummary]) -> PrettyTurnEnd? {
        let ends = summaries.filter { $0.kind == "turn_end" }
        guard ends.allSatisfy({ ($0.sequence ?? 0) > 0 }),
              let sequence = ends.compactMap(\.sequence).max() else { return nil }
        let latest = ends.filter { $0.sequence == sequence }
        guard latest.count == 1, let record = latest.first else { return nil }
        return PrettyTurnEnd(record, requiresStopReason: true)
    }

    /// One line for a turn that holds several result records. A stop reason wins, the latest
    /// one. Otherwise the turn's own result gives the duration: the first record that names a
    /// reason. A later result that only reports a finished background task names none.
    static func line(for records: [ToolDetailSummary]) -> PrettyTurnEnd? {
        let lines = records.compactMap { record in PrettyTurnEnd(record).map { (record, $0) } }
        if let stop = lines.last(where: { $0.1.isStop }) { return stop.1 }
        let own = lines.first { $0.0.stopReason != nil || $0.0.terminalReason != nil }
        return (own ?? lines.last)?.1
    }
}

// MARK: - The form outcome line

/// How the owner answered one ACP form request, from its `form_outcome` record. The record holds
/// the request's ID and the decision only: no field value, address or message.
struct PrettyFormOutcome: Identifiable, Equatable {
    /// The namespace the service keeps these records in. A runner cannot write a key in it
    /// (`formOutcomeKeyPrefix`, internal/service/elicitation.go).
    static let keyPrefix = "form-outcome:"

    /// The request's exact ID (`e-…`): the record's key after the namespace.
    let id: String
    let action: ElicitationAction
    /// The last console event when the owner replied. Zero is before the worker's first event.
    let sequence: Int
    let revision: UInt64

    /// Nil unless the record is a form outcome whose key is the namespace and a request ID
    /// (`form-outcome:e-…`), with a sequence that is not negative and a decision of exactly
    /// `accept`, `decline` or `cancel`. A bare request ID or any other key is not read.
    init?(_ summary: ToolDetailSummary) {
        guard summary.kind == "form_outcome", summary.key.hasPrefix(Self.keyPrefix),
              case let request = String(summary.key.dropFirst(Self.keyPrefix.count)),
              request.hasPrefix("e-"), request.count > 2,
              let action = summary.name.flatMap(ElicitationAction.init(rawValue:)),
              (summary.sequence ?? 0) >= 0 else { return nil }
        id = request
        self.action = action
        sequence = summary.sequence ?? 0
        revision = summary.revision ?? 0
    }

    /// The words of spec section H.
    var sentence: ActivitySentence {
        switch action {
        case .accept: ActivitySentence("Answered a form")
        case .decline: ActivitySentence("Declined a form")
        case .cancel: ActivitySentence("Cancelled a form")
        }
    }

    var spoken: String { sentence.plain }

    /// A reply from before the worker's first console event is among `summaries`: a console
    /// with no entries still has a line to draw.
    static func hasReplyBeforeFirstEvent(_ summaries: [ToolDetailSummary]) -> Bool {
        lines(summaries).contains { $0.sequence == 0 }
    }

    /// One line per request, in the service's order: sequence, then revision. Of several records
    /// under one request ID the latest revision is read; when that one names no known decision
    /// the request has no line.
    static func lines(_ summaries: [ToolDetailSummary]) -> [PrettyFormOutcome] {
        var latest: [String: ToolDetailSummary] = [:]
        for summary in summaries where summary.kind == "form_outcome" {
            if let kept = latest[summary.key], (kept.revision ?? 0) > (summary.revision ?? 0) { continue }
            latest[summary.key] = summary
        }
        return latest.values.compactMap(PrettyFormOutcome.init)
            .sorted { ($0.sequence, $0.revision, $0.id) < ($1.sequence, $1.revision, $1.id) }
    }
}

// MARK: - Placement by console sequence

enum PrettyRecordPlacement {
    typealias Summary = (String) -> ToolDetailSummary?

    /// The console sequence of an entry, when it is known. A message's ID is `<worker>:<sequence>`.
    /// A tool call's ID is its tool ID, so its sequence is read from its stored record. A thought
    /// placed from its record carries that record's key.
    static func sequence(of entry: TranscriptEntry, worker: String, summary: Summary) -> Int? {
        if entry.isThought, let key = entry.origin?.messageID, let record = summary(key), record.kind == "thought" {
            return record.sequence
        }
        switch entry.kind {
        case .tool:
            return summary(entry.detailKey)?.sequence
        case .output:
            if let key = entry.toolCallID, let sequence = summary(key)?.sequence { return sequence }
            return number(entry.id, worker: worker)
        case .prose, .other:
            return number(entry.id, worker: worker)
        }
    }

    private static func number(_ id: String, worker: String) -> Int? {
        let prefix = worker + ":"
        guard id.hasPrefix(prefix) else { return nil }
        let rest = id.dropFirst(prefix.count)
        guard !rest.isEmpty, rest.allSatisfy(\.isASCII), rest.allSatisfy(\.isNumber) else { return nil }
        return Int(rest)
    }

    /// The index of the entry a record with `sequence` comes directly after: the last entry at or
    /// before it. Nil when no entry is, or when the entry after that one has no known sequence,
    /// so it cannot be told which side of it the record belongs.
    static func anchor(_ sequence: Int, in sequences: [Int?]) -> Int? {
        guard sequence > 0, let index = sequences.lastIndex(where: { $0.map { $0 <= sequence } ?? false }) else { return nil }
        if index + 1 < sequences.count, sequences[index + 1] == nil { return nil }
        return index
    }

    /// The key the older Claude runner gives a thought: `thought-` and the lowercase version 4
    /// UUID it makes for each one. An ACP thought is kept under the provider's message ID.
    static func isOlderRunnerThought(_ key: String) -> Bool {
        let prefix = "thought-".utf8
        guard key.utf8.count == prefix.count + 36, key.utf8.starts(with: prefix) else { return false }
        for (index, byte) in key.utf8.dropFirst(prefix.count).enumerated() {
            let isHex = (UInt8(ascii: "0")...UInt8(ascii: "9")).contains(byte) || (UInt8(ascii: "a")...UInt8(ascii: "f")).contains(byte)
            switch index {
            case 8, 13, 18, 23: guard byte == UInt8(ascii: "-") else { return false }
            case 14: guard byte == UInt8(ascii: "4") else { return false }
            case 19: guard "89ab".utf8.contains(byte) else { return false }
            default: guard isHex else { return false }
            }
        }
        return true
    }

    /// A thought the older runner recorded before the worker's first console event. The service
    /// binds it to the event before the first, which is 0, and sends no sequence for it. Any
    /// later thought of that runner has the sequence of the event it follows.
    static func isBeforeFirstEvent(_ thought: ToolDetailSummary) -> Bool {
        thought.kind == "thought" && (thought.sequence ?? 0) == 0 && isOlderRunnerThought(thought.key)
    }

    /// Console order, then the provider's own start time. The key keeps the order stable.
    private static func inOrder(_ a: ToolDetailSummary, _ b: ToolDetailSummary) -> Bool {
        (a.sequence ?? 0, a.startedAt ?? "", a.key) < (b.sequence ?? 0, b.startedAt ?? "", b.key)
    }

    /// `entries` with the older runner's thought records placed in order. That runner sends no
    /// console event for a thought, so each record becomes an entry the thought line is built
    /// from. A console that carries its own thoughts is returned unchanged.
    ///
    /// A thought from before the first console event sits before the first entry, and only when
    /// that entry is console event 1. A transcript that starts later, or whose first entry has no
    /// known sequence, does not show the worker's start: the record is left out.
    static func withThoughts(_ entries: [TranscriptEntry], summaries: [ToolDetailSummary], worker: String,
                             summary: Summary, record: (String) -> ToolDetailRecord?) -> [TranscriptEntry] {
        let placeable = summaries.filter { $0.kind == "thought" && (($0.sequence ?? 0) > 0 || isBeforeFirstEvent($0)) }
        guard !placeable.isEmpty, !entries.contains(where: \.isThought) else { return entries }
        let sequences = entries.map { sequence(of: $0, worker: worker, summary: summary) }
        let startsAtFirstEvent = (sequences.first ?? nil) == 1
        // Thoughts by the index of the entry each follows. `beforeFirst` is before every entry.
        let beforeFirst = -1
        var after: [Int: [TranscriptEntry]] = [:]
        for thought in placeable.sorted(by: inOrder) {
            // A record with neither a time nor text says nothing.
            let text = record(thought.key)?.result ?? ""
            guard thought.duration != nil || (thought.resultBytes ?? 0) > 0 || !text.isEmpty else { continue }
            let place = thought.sequence ?? 0
            let start: Int? = startsAtFirstEvent ? beforeFirst : nil
            guard let index = place > 0 ? anchor(place, in: sequences) : start else { continue }
            let origin = TranscriptOrigin(kind: ConversationChunks.thoughtKind, sourceIDs: [], messageID: thought.key)
            after[index, default: []].append(TranscriptEntry(id: worker + ":thought:" + thought.key,
                                                             kind: .other(role: "assistant", text: text), origin: origin))
        }
        guard !after.isEmpty else { return entries }
        var out: [TranscriptEntry] = after[beforeFirst] ?? []
        out.reserveCapacity(entries.count + placeable.count)
        for (index, entry) in entries.enumerated() {
            out.append(entry)
            out += after[index] ?? []
        }
        return out
    }

    /// The thought records whose text the console reads: the newest few that hold any. A thought
    /// from before the first console event is the oldest, so it is the first one dropped.
    static func thoughtsToRead(_ summaries: [ToolDetailSummary], limit: Int = 12) -> [String] {
        summaries.filter { $0.kind == "thought" && ($0.resultBytes ?? 0) > 0 && (($0.sequence ?? 0) > 0 || isBeforeFirstEvent($0)) }
            .sorted(by: inOrder).suffix(limit).map(\.key)
    }

    /// The entries `items` draw, in the order drawn, each with its console sequence when known,
    /// the item that draws it and the turn it is in.
    private static func drawn(_ items: [PrettyItem], worker: String,
                              summary: Summary) -> [(sequence: Int?, item: Int, turn: Int)] {
        var placed: [(sequence: Int?, item: Int, turn: Int)] = []
        var turn = 0
        for (index, item) in items.enumerated() {
            for entry in item.entries {
                if entry.isFromUser { turn += 1 }
                placed.append((sequence(of: entry, worker: worker, summary: summary), index, turn))
            }
        }
        return placed
    }

    /// `items` with one line per answered form, after the item that holds the last console event
    /// its record names. Records are drawn in the service's order: sequence, then revision.
    ///
    /// - A record whose event is before the first entry shown (an older request, or one outside
    ///   a recent window) is left out, as is one whose neighbouring entry has no known sequence.
    /// - A reply from before the worker's first console event has sequence 0. Its line sits
    ///   before the first entry, only when that entry is console event 1, or alone when the
    ///   console draws no entry yet.
    ///
    /// Call it after `withTurnEnds`: a line then sits before its turn's end-of-turn line.
    static func withFormOutcomes(_ items: [PrettyItem], summaries: [ToolDetailSummary], worker: String,
                                 summary: Summary) -> [PrettyItem] {
        let outcomes = PrettyFormOutcome.lines(summaries)
        guard !outcomes.isEmpty else { return items }
        let ordered = drawn(items, worker: worker, summary: summary)
        let sequences = ordered.map(\.sequence)
        // With no entry drawn, nothing has happened yet: a reply from before the first event stands alone.
        let startsAtFirstEvent = sequences.isEmpty || (sequences.first ?? nil) == 1
        // Lines by the index of the item each follows. `beforeFirst` is before every item.
        let beforeFirst = -1
        var after: [Int: [PrettyItem]] = [:]
        for outcome in outcomes {
            let index: Int?
            if outcome.sequence > 0 {
                index = anchor(outcome.sequence, in: sequences).map { ordered[$0].item }
            } else {
                index = startsAtFirstEvent ? beforeFirst : nil
            }
            guard let index else { continue }
            after[index, default: []].append(.formOutcome(outcome))
        }
        guard !after.isEmpty else { return items }
        var out: [PrettyItem] = after[beforeFirst] ?? []
        out.reserveCapacity(items.count + outcomes.count)
        for (index, item) in items.enumerated() {
            out.append(item)
            out += after[index] ?? []
        }
        return out
    }

    /// `items` apart from the form outcome lines it ends with. What the turn is doing now (an
    /// open call, a thought in progress) is read from the first part: a reply's line after the
    /// open call does not close it.
    static func beforeTrailingOutcomes(_ items: [PrettyItem]) -> (items: [PrettyItem], outcomes: [PrettyItem]) {
        var split = items.endIndex
        while split > items.startIndex, case .formOutcome = items[split - 1] { split -= 1 }
        return (Array(items[..<split]), Array(items[split...]))
    }

    /// `items` with one end-of-turn line per turn, after the item that holds the last console
    /// event its records name. A turn is what lies between two of the developer's prompts.
    static func withTurnEnds(_ items: [PrettyItem], summaries: [ToolDetailSummary], worker: String,
                             summary: Summary) -> [PrettyItem] {
        let ends = summaries.filter { $0.kind == "turn_end" && ($0.sequence ?? 0) > 0 }
            .sorted { ($0.sequence ?? 0, $0.revision ?? 0, $0.key) < ($1.sequence ?? 0, $1.revision ?? 0, $1.key) }
        guard !ends.isEmpty else { return items }
        // A workflow draws a later call in an earlier item; the anchor is still the last drawn
        // entry at or before the record.
        let ordered = drawn(items, worker: worker, summary: summary)
        let sequences = ordered.map(\.sequence)
        var byTurn: [Int: (records: [ToolDetailSummary], item: Int)] = [:]
        for end in ends {
            guard let index = anchor(end.sequence ?? 0, in: sequences) else { continue }
            let at = ordered[index]
            var group = byTurn[at.turn] ?? ([], at.item)
            group.records.append(end)
            group.item = max(group.item, at.item)
            byTurn[at.turn] = group
        }
        var out = items
        for group in byTurn.values.sorted(by: { $0.item > $1.item }) {
            guard let line = PrettyTurnEnd.line(for: group.records) else { continue }
            out.insert(.turnEnd(line), at: group.item + 1)
        }
        return out
    }
}

// MARK: - Calls drawn as cards (section H)

/// A provider call the transcript draws in the open: a pending question's choices, a proposed
/// plan, or something made for the reader. Never folded.
struct PrettyToolCard: Identifiable, Equatable {
    enum Kind: Equatable { case question, plan, deliverable }

    let kind: Kind
    let step: ActivityStep

    var id: String { step.id + "#card" }
    var entry: TranscriptEntry? { step.entries.first }

    /// Which card a call is drawn as, or nil for a line. A question is a card only while it
    /// waits; a plan while it is proposed or accepted; a deliverable once it exists. A failed
    /// call is always the failure line.
    static func kind(name: String, result: ToolResult?, summary: ToolDetailSummary?) -> Kind? {
        let status = ToolStatus(result: result)
        if name == PrettyPullRequest.toolName { return status == .done ? .deliverable : nil }
        switch name.lowercased() {
        case "askuserquestion", "request_user_input": return result == nil ? .question : nil
        case "exitplanmode": return status == .done || result == nil ? .plan : nil
        case "senduserfile": return status == .done ? .deliverable : nil
        case "artifact":
            // Only a publish makes something: the same tool also reads and lists.
            return status == .done && summary?.field("action") == "publish" ? .deliverable : nil
        default: return nil
        }
    }
}

struct PrettyChoiceQuestion: Equatable, Identifiable {
    struct Option: Equatable, Identifiable {
        let id: Int
        let label: String
        var description: String? = nil
    }

    let id: Int
    let question: String
    var header: String? = nil
    var allowsSeveral = false
    var options: [Option] = []

    /// The questions of an `AskUserQuestion` input, exactly as sent. Empty when the stored input
    /// is not held or was cut short.
    static func questions(input: String?) -> [PrettyChoiceQuestion] {
        guard let object = PrettyToolInput.object(input), let list = object["questions"] as? [[String: Any]] else { return [] }
        return list.enumerated().compactMap { index, item in
            guard let question = (item["question"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !question.isEmpty else { return nil }
            let options = ((item["options"] as? [[String: Any]]) ?? []).enumerated().compactMap { at, option -> Option? in
                guard let label = option["label"] as? String, !label.isEmpty else { return nil }
                let description = (option["description"] as? String).flatMap { $0.isEmpty ? nil : $0 }
                return Option(id: at, label: label, description: description)
            }
            return PrettyChoiceQuestion(id: index, question: question, header: item["header"] as? String,
                                        allowsSeveral: item["multiSelect"] as? Bool ?? false, options: options)
        }
    }
}

/// A completed stock Codex choice, shown only by the tool that recorded it.
struct PrettyAnsweredQuestion: Equatable, Identifiable {
    let id: String
    let question: String
    let choice: String

    static func read(entry: TranscriptEntry, in entries: [TranscriptEntry], worker: String,
                     record: ToolDetailRecord?) -> [Self]? {
        guard !worker.isEmpty, case .tool("request_user_input", _, let result) = entry.kind,
              ToolStatus(result: result) == .done,
              let record, record.kind == "tool", record.name == "request_user_input", !record.key.isEmpty,
              entry.detailKey == worker + ":" + record.key,
              entries.lazy.filter({ $0.detailKey == entry.detailKey }).prefix(2).count == 1,
              record.endedAt.flatMap(ToolDetailSummary.date) != nil,
              let input = completeObject(record.input, field: "input", record: record),
              let output = completeObject(record.result, field: "result", record: record),
              output.count == 1, let answers = object(output["answers"]),
              let questions = input["questions"]?.items, !questions.isEmpty, questions.count == answers.count else {
            return nil
        }

        var seen: Set<String> = []
        var resultRows: [Self] = []
        for question in questions {
            guard let item = object(question), let id = item["id"]?.string, !id.isEmpty, seen.insert(id).inserted,
                  let prompt = item["question"]?.string, !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  let options = item["options"]?.items, !options.isEmpty,
                  let answer = answers.first(where: { $0.key.utf8.elementsEqual(id.utf8) }),
                  let response = object(answer.value), response.count == 1,
                  let labels = response["answers"]?.items, labels.count == 1, let choice = labels.first?.string else { return nil }

            var offered: Set<String> = []
            var matches = false
            for option in options {
                guard let label = object(option)?["label"]?.string, !label.isEmpty, offered.insert(label).inserted else { return nil }
                if label.utf8.elementsEqual(choice.utf8) { matches = true }
            }
            guard matches else { return nil }
            resultRows.append(Self(id: id, question: prompt, choice: choice))
        }
        return resultRows
    }

    static func display(_ text: String, hidesSecrets: Bool) -> String {
        guard hidesSecrets else { return text }
        if SecretValues.valueLooksSecret(text) { return SecretValues.hidden(text) }
        return SecretValues.masked(prose: text).text
    }

    private static func completeObject(_ text: String?, field: String, record: ToolDetailRecord) -> [String: OrderedJSON]? {
        guard let text, record.truncated?.contains(field) != true, record.shortened?[field] == nil,
              let reading = OrderedJSON.read(text), !reading.isCut else { return nil }
        return object(reading.value)
    }

    private static func object(_ value: OrderedJSON?) -> [String: OrderedJSON]? {
        guard let members = value?.members, Set(members.map(\.key)).count == members.count else { return nil }
        return Dictionary(uniqueKeysWithValues: members.map { ($0.key, $0.value) })
    }
}

/// An exact creation receipt from the GitHub MCP server, as retained by the ACP tool reporter.
struct PrettyPullRequest: Equatable {
    static let toolName = "mcp.github.create_pull_request"

    let repository: String
    let number: Int
    let url: URL

    static func callKey(for entry: TranscriptEntry, in entries: [TranscriptEntry], worker: String) -> String? {
        guard !worker.isEmpty, case .tool(let name, _, let result) = entry.kind, name == toolName,
              ToolStatus(result: result) == .done, entry.detailKey.hasPrefix(worker + ":"),
              entries.lazy.filter({ $0.detailKey == entry.detailKey }).prefix(2).count == 1 else { return nil }
        let key = String(entry.detailKey.dropFirst(worker.count + 1))
        return key.isEmpty ? nil : key
    }

    static func read(entry: TranscriptEntry, in entries: [TranscriptEntry], worker: String,
                     record: ToolDetailRecord?) -> Self? {
        guard let key = callKey(for: entry, in: entries, worker: worker),
              let record, record.kind == "tool", record.name == toolName, record.key == key,
              record.endedAt.flatMap(ToolDetailSummary.date) != nil,
              let input = completeObject(record.input, field: "input", record: record),
              input["server"]?.string == "github", input["tool"]?.string == "create_pull_request",
              let arguments = object(input["arguments"]),
              let owner = arguments["owner"]?.string, let repo = arguments["repo"]?.string,
              let output = completeObject(record.result, field: "result", record: record), output.count == 2,
              output["error"] == .null,
              let result = object(output["result"]), result["isError"] == nil || result["isError"] == .bool(false),
              let structured = object(result["structuredContent"]), structured.count == 1,
              let reference = object(structured["pull_request"]), reference.count == 2,
              let id = reference["id"]?.string, id.wholeMatch(of: /[1-9][0-9]*/) != nil,
              let address = reference["html_url"]?.string,
              confirms(id: id, address: address, content: result["content"]) else { return nil }

        guard let url = ResultRenderer.https(address),
              let path = address.wholeMatch(of: /https:\/\/github\.com\/([A-Za-z0-9][A-Za-z0-9-]{0,38})\/([A-Za-z0-9._-]+)\/pull\/([1-9][0-9]*)/),
              path.1.lowercased() == owner.lowercased(), path.2.lowercased() == repo.lowercased(),
              path.2 != ".", path.2 != "..", let number = Int(path.3) else { return nil }
        return Self(repository: "\(path.1)/\(path.2)", number: number, url: url)
    }

    private static func confirms(id: String, address: String, content: OrderedJSON?) -> Bool {
        guard let content = content?.items, content.count == 1,
              let line = object(content.first), line["type"]?.string == "text",
              let text = line["text"]?.string, let reading = OrderedJSON.read(text), !reading.isCut,
              let confirmation = object(reading.value), confirmation.count == 2 else { return false }
        return confirmation["id"]?.string == id && confirmation["url"]?.string == address
    }

    private static func completeObject(_ text: String?, field: String, record: ToolDetailRecord) -> [String: OrderedJSON]? {
        guard let text, record.truncated?.contains(field) != true, record.shortened?[field] == nil,
              let reading = OrderedJSON.read(text), !reading.isCut else { return nil }
        return object(reading.value)
    }

    private static func object(_ value: OrderedJSON?) -> [String: OrderedJSON]? {
        guard let members = value?.members, Set(members.map(\.key)).count == members.count else { return nil }
        return Dictionary(uniqueKeysWithValues: members.map { ($0.key, $0.value) })
    }
}

struct PrettyDeliverable: Equatable {
    struct File: Equatable, Identifiable {
        let name: String
        /// "Artifact", or the file's extension in capitals.
        let kind: String
        /// Where Open goes. Nil offers no Open.
        var url: URL? = nil
        var id: String { name + (url?.absoluteString ?? "") }
    }

    var files: [File] = []
    var caption: String? = nil

    init(pullRequest: PrettyPullRequest, hidesSecrets: Bool) {
        let repository = hidesSecrets ? SecretValues.masked(prose: pullRequest.repository).text : pullRequest.repository
        files = [File(name: "\(repository) #\(pullRequest.number)", kind: "Pull request", url: pullRequest.url)]
    }

    /// What a finished `Artifact` or `SendUserFile` call made, from its stored input. An
    /// artifact's link is the one address in that call's own result; with none, or more than
    /// one, there is no Open.
    init(name: String, input: String?, summary: ToolDetailSummary?, result: ToolResult?) {
        let object = PrettyToolInput.object(input)
        func text(_ key: String) -> String? {
            ((object?[key] as? String) ?? summary?.field(key)).flatMap { $0.isEmpty ? nil : $0 }
        }
        switch name.lowercased() {
        case "senduserfile":
            let paths = (object?["files"] as? [String])
                ?? (summary?.fields?["files"]?.arrayValue ?? []).compactMap { CommanderCall.text($0) }
            files = paths.map { path in
                let url = URL(fileURLWithPath: path)
                let type = url.pathExtension.uppercased()
                return File(name: url.lastPathComponent, kind: type.isEmpty ? "File" : type + " file",
                            url: path.hasPrefix("/") ? url : nil)
            }
            caption = text("caption")
        default:
            let title = text("title") ?? text("file_path").map { URL(fileURLWithPath: $0).lastPathComponent }
            let links = Self.links(in: result?.output ?? "")
            files = [File(name: title ?? "Artifact", kind: "Artifact", url: links.count == 1 ? links[0] : nil)]
        }
    }

    /// The https addresses in a known tool's own result text.
    static func links(in text: String) -> [URL] {
        var found: [URL] = []
        for word in text.split(whereSeparator: { $0.isWhitespace || $0 == "\"" || $0 == "<" || $0 == ">" || $0 == ")" || $0 == "(" }) {
            guard word.hasPrefix("https://") else { continue }
            var address = String(word)
            while let last = address.last, ".,;:".contains(last) { address.removeLast() }
            if let url = URL(string: address), url.host != nil, !found.contains(url) { found.append(url) }
        }
        return found
    }
}

enum PrettyToolInput {
    /// A stored input as an object. Nil when it is not whole JSON: a value cut short is not read.
    static func object(_ input: String?) -> [String: Any]? {
        guard let input, let data = input.data(using: .utf8) else { return nil }
        return (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
    }

    /// The plan an `ExitPlanMode` call proposed, as Markdown.
    static func plan(input: String?, summary: ToolDetailSummary?) -> String? {
        let text = (object(input)?["plan"] as? String) ?? summary?.field("plan")
        return text.flatMap { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : $0 }
    }

    /// The plan a held `ExitPlanMode` call proposes, drawn before its decision. `exactToolID` is
    /// the call the pending permission names (`RequestConsolePresentation.exactApprovalToolID`), and the
    /// held call must be that one: a call marked only because it is the one open call shows no
    /// plan. `summary` and `record` read one console's stored details, so the plan is the one
    /// kept by this worker under this call's own ID: never another worker's call with the same
    /// ID, another call, or the latest plan. Nil for any other call, and when no usable plan is
    /// stored: the approval line and the request form then stand alone.
    static func pendingPlan(for step: ActivityStep, exactToolID: String?, summary: (String) -> ToolDetailSummary?,
                            record: (String) -> ToolDetailRecord?) -> String? {
        guard let exactToolID, step.state == .awaitingApproval, step.entries.count == 1,
              let entry = step.entries.first, entry.id == exactToolID else { return nil }
        return openPlan(for: entry, summary: summary(entry.detailKey), record: record(entry.detailKey))
    }

    static func openPlan(for entry: TranscriptEntry, summary: ToolDetailSummary?, record: ToolDetailRecord?,
                         requiresStoredInput: Bool = false) -> String? {
        guard case .tool(let name, _, nil) = entry.kind, CommanderTool(name: name) == nil,
              PrettyToolCard.kind(name: name, result: nil, summary: nil) == .plan else { return nil }
        // A record kept under this ID for a different tool is not this call's plan.
        for kept in [record?.name, summary?.name] {
            if let kept, kept.caseInsensitiveCompare(name) != .orderedSame { return nil }
        }
        return plan(input: record?.input, summary: requiresStoredInput ? nil : summary)
    }
}

/// The two once-only options of an exact plan. This only describes the existing request form's
/// choices. The buttons and keyboard both send through that form's existing reply action.
struct PrettyPlanDecision: Equatable {
    enum Action {
        case approve, reject

        var title: String {
            switch self {
            case .approve: "Approve plan once"
            case .reject: "Reject plan once"
            }
        }
    }

    let requestID: String
    private let approveID: String
    private let rejectID: String

    func action(for choiceID: String, requestID: String) -> Action? {
        guard self.requestID == requestID else { return nil }
        if choiceID == approveID { return .approve }
        if choiceID == rejectID { return .reject }
        return nil
    }

    static func resolve(request: RequestPresentation, workerID: String, session: NativeSession,
                        displayedToolID: String?, entries: [TranscriptEntry],
                        summary: (String) -> ToolDetailSummary?, record: (String) -> ToolDetailRecord?) -> Self? {
        guard !request.id.isEmpty, request.workerID == workerID, request.workerSession == session, request.toolCall == nil,
              !request.isWorkerDisconnected, let id = request.exactApprovalToolID, id == displayedToolID,
              request.awaitingApprovalToolID == id, id.hasPrefix(workerID + ":"),
              let digest = request.providerPlanDigest else { return nil }
        let choices = request.choices
        let allow = choices.filter { $0.kind == .allowOnce }
        let reject = choices.filter { $0.kind == .rejectOnce }
        guard Set(choices.map(\.id)).count == choices.count,
              allow.count == 1, reject.count == 1, let approveID = allow.first?.id, let rejectID = reject.first?.id,
              !approveID.isEmpty, !rejectID.isEmpty else { return nil }

        let calls = entries.filter { $0.id == id }
        guard calls.count == 1, let entry = calls.first, entry.isLivePermission,
              let stored = record(entry.detailKey), stored.kind == "tool",
              stored.key == ToolDetailStore.storedKey(worker: workerID, key: entry.detailKey),
              stored.truncated?.contains("input") != true,
              let plan = PrettyToolInput.openPlan(for: entry, summary: summary(entry.detailKey),
                                                 record: stored, requiresStoredInput: true),
              SHA256.hash(data: Data(plan.utf8)).map({ String(format: "%02x", $0) }).joined() == digest else { return nil }
        return Self(requestID: request.id, approveID: approveID, rejectID: rejectID)
    }
}
