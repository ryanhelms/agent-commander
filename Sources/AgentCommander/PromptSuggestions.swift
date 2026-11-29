import Foundation
import Observation
import SwiftUI

// PROMPT SUGGESTIONS (spec section H, "ACP prompt_suggestions_update")
// The agent may predict prompts the developer will send next. The provider reports them as
// `prompt_suggestions_update`, which replaces whatever it offered before; an empty list withdraws
// them. The service's console event holds the kind, the count and the live source cursor; the
// prompts stay behind that cursor in the worker's live source.
//
//   Values          PromptSuggestionMark     what the event says: cursor, turn, count
//                   PromptSuggestionPatch    what the source record at that cursor offers
//                   PromptSuggestionDetail   what the store knows about one mark
//                   PromptSuggestions        which mark the message box offers now, and its prompts
//   Feature layer   PromptSuggestionStore    one read per mark, the latest only, shared
//   Boundary        PromptSuggestionReader   the source read, as a closure
//   Molecule        PrettySuggestionChips    one chip per prompt above the message box
//   Organism part   PrettySuggestionComposer the message box with the worker's current chips
//
// Nothing is inferred. A prompt is read only from the original ACP update at the mark's exact
// cursor, in its turn, for the session the worker is bound to. The event's text is never read in
// its place. The update is not drawn in the transcript; it is kept in Console mode as it was.
// Only the latest mark counts, and only while no prompt of the developer follows it: a later
// update replaces the chips, a count of zero clears them, and a read that answers for an older
// mark changes nothing. A successful send retires the mark, so a replay of it never brings its
// chips back. Nothing is read on a timer.

/// What the service's event says about one `prompt_suggestions_update`.
struct PromptSuggestionMark: Hashable, Sendable {
    static let kind = "prompt_suggestions_update"

    /// The cursor of the update's record in the worker's live source.
    let cursor: String
    /// The turn of that record, which narrows the read. Nil outside a turn.
    let turnID: String?
    /// How many suggestions the provider sent, as the service counted them. Nil when not stated.
    let count: Int?

    /// Nil unless it is a live `prompt_suggestions_update` reference with a cursor, on a message
    /// that is neither the developer's prompt nor a tool's.
    init?(message: AGUIMessage, acp: [String: AGUIValue]) {
        guard message.role != "user", message.role != "tool", message.toolCallID == nil,
              acp["kind"]?.stringValue == Self.kind,
              acp["source"]?.stringValue == ConversationChunks.liveSource,
              let cursor = acp["cursor"]?.stringValue, !cursor.isEmpty else { return nil }
        self.cursor = cursor
        turnID = acp["turnId"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
        count = acp["itemCount"]?.intValue.flatMap { $0 >= 0 ? $0 : nil }
    }

    init(cursor: String, turnID: String?, count: Int?) {
        self.cursor = cursor
        self.turnID = turnID
        self.count = count
    }
}

/// The prompts one source record offers.
struct PromptSuggestionPatch: Equatable, Sendable {
    /// The session the record's envelope names.
    let session: NativeSession
    let cursor: String
    /// The record's turn. Empty outside a turn.
    let turnID: String
    /// Each suggestion the message box can fill, in the provider's order, most likely first.
    let prompts: [String]

    /// Reads one source record. Nil unless it names its session and a cursor and carries the
    /// original `prompt_suggestions_update` with a list of suggestions. A suggestion is kept only
    /// when every block of its prompt is text and the joined text is not blank; any other is
    /// skipped and the rest are kept, as ACP asks of a client.
    init?(observation: SourceObservation) {
        guard !observation.cursor.isEmpty, let session = observation.session, !session.sessionID.isEmpty,
              let envelope = try? AGUIValue(json: observation.record) else { return nil }
        // A record that names another record as its original is not this update's.
        if let owner = envelope["sourceCursor"]?.stringValue, !owner.isEmpty, owner != observation.cursor { return nil }
        guard let source = (envelope["sourceRecord"] ?? envelope["extension"])?.objectValue,
              SourceAttachment.baseType(source["mediaType"]?.stringValue ?? "") == "application/json",
              let encoded = source["data"]?.stringValue, !encoded.isEmpty,
              let data = RecordBase64.decode(encoded[...].utf8),
              let original = try? AGUIValue(json: data) else { return nil }
        let update: [String: AGUIValue]
        switch source["type"]?.stringValue {
        case ReplyAttachment.paramsType?:
            // The provider's notification names its session: it must be the envelope's.
            guard original["sessionId"]?.stringValue == session.sessionID,
                  let inner = original["update"]?.objectValue else { return nil }
            update = inner
        case ReplyAttachment.updateType?:
            guard let fields = original.objectValue else { return nil }
            update = fields
        default:
            return nil
        }
        guard update["sessionUpdate"]?.stringValue == PromptSuggestionMark.kind,
              case .array(let suggestions)? = update["suggestions"] else { return nil }
        var prompts: [String] = []
        for suggestion in suggestions {
            guard case .array(let blocks)? = suggestion["prompt"], !blocks.isEmpty else { continue }
            var joined = ""
            var isText = true
            for block in blocks {
                guard block["type"]?.stringValue == "text", let text = block["text"]?.stringValue else {
                    isText = false
                    break
                }
                joined += text
            }
            guard isText, joined.contains(where: { !$0.isWhitespace }),
                  joined.utf8.count <= ReplyAttachment.textLimit else { continue }
            prompts.append(joined)
        }
        self.session = session
        cursor = observation.cursor
        turnID = observation.turnID
        self.prompts = prompts
    }

    init(session: NativeSession, cursor: String, turnID: String, prompts: [String]) {
        self.session = session
        self.cursor = cursor
        self.turnID = turnID
        self.prompts = prompts
    }

    /// The record is the one `mark` names: at its cursor and in its turn.
    func answers(_ mark: PromptSuggestionMark) -> Bool {
        cursor == mark.cursor && turnID == (mark.turnID ?? "")
    }
}

/// What is known about the record behind one mark.
enum PromptSuggestionDetail: Equatable, Sendable {
    case patch(PromptSuggestionPatch)
    /// No usable record is kept at the cursor: none after two reads, several, or another update.
    case missing
}

enum PromptSuggestions {
    /// The mark the message box offers now: the latest suggestions update in the transcript, when
    /// no prompt of the developer follows it. Nil otherwise.
    static func current(_ entries: [TranscriptEntry]) -> PromptSuggestionMark? {
        for entry in entries.reversed() {
            if entry.isFromUser { return nil }
            if let mark = entry.origin?.promptSuggestions { return mark }
        }
        return nil
    }

    /// The prompts the chips offer for `mark`. Empty when the count is zero, the mark is retired,
    /// its record is not read yet or not usable, or the record names another session than the
    /// one the worker is bound to.
    static func prompts(for mark: PromptSuggestionMark?, session: NativeSession?, isRetired: Bool,
                        detail: PromptSuggestionDetail?) -> [String] {
        guard let mark, mark.count != 0, !isRetired, let session,
              case .patch(let patch)? = detail, patch.answers(mark), patch.session == session else { return [] }
        return patch.prompts
    }
}

extension TranscriptEntry {
    /// The entry is a suggestions update: the message box offers it, the transcript does not.
    var isPromptSuggestions: Bool { origin?.kind == PromptSuggestionMark.kind }
}

// MARK: - Feature layer

/// One page of a worker's live source, narrowed to `turnID` when it is given. `pageCursor` is
/// the `nextCursor` of the page before it, nil for the first.
typealias PromptSuggestionReader = @Sendable (_ workerID: String, _ turnID: String?,
                                              _ pageCursor: String?) async throws -> SourcePage

/// The record behind each worker's latest suggestions mark. It follows `SessionMessageStore`:
/// every surface shares one read, a record that is not there yet is read for once more after
/// `pause`, and a change of service drops what the last service held.
///
/// Only one mark per worker is kept: the one asked for last. A read that answers after another
/// mark was asked for is dropped, so an older update never replaces a newer one. A mark asked for
/// after a newer one, or sent when the developer sent a message, is retired and offers nothing.
@MainActor @Observable
final class PromptSuggestionStore {
    private struct Kept: Equatable {
        let mark: PromptSuggestionMark
        var detail: PromptSuggestionDetail?
    }

    typealias Pause = @Sendable () async throws -> Void

    /// Retired cursors kept for one worker. The oldest are let go first.
    nonisolated static let retiredLimit = 64

    private var kept: [String: Kept] = [:]
    private var retired: [String: [String]] = [:]
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private let read: PromptSuggestionReader
    @ObservationIgnored private let pause: Pause

    init(read: @escaping PromptSuggestionReader,
         pause: @escaping Pause = { try await Task.sleep(for: ReplyAttachmentStore.rereadDelay) }) {
        self.read = read
        self.pause = pause
    }

    /// The prompts the message box offers for `worker` now, given its transcript.
    func prompts(worker: String, entries: [TranscriptEntry], session: NativeSession?) -> [String] {
        let mark = PromptSuggestions.current(entries)
        return PromptSuggestions.prompts(for: mark, session: session,
                                         isRetired: mark.map { isRetired(worker: worker, cursor: $0.cursor) } ?? false,
                                         detail: mark.flatMap { detail(worker: worker, mark: $0) })
    }

    /// What is known about the record behind `mark`. Nil while it is not read, or when another
    /// mark was asked for since.
    func detail(worker: String, mark: PromptSuggestionMark) -> PromptSuggestionDetail? {
        guard let kept = kept[worker], kept.mark == mark else { return nil }
        return kept.detail
    }

    func isRetired(worker: String, cursor: String) -> Bool {
        retired[worker]?.contains(cursor) ?? false
    }

    /// The developer sent a message: the chips of `mark` are spent, now and in any replay.
    func retire(worker: String, mark: PromptSuggestionMark) {
        var cursors = retired[worker] ?? []
        guard !cursors.contains(mark.cursor) else { return }
        cursors.append(mark.cursor)
        if cursors.count > Self.retiredLimit { cursors.removeFirst(cursors.count - Self.retiredLimit) }
        retired[worker] = cursors
    }

    /// Reads the record behind `mark`, the worker's latest. The mark asked for before it, when
    /// another, is retired. A count of zero needs no read. Returns when the record is read or
    /// counted as missing, or the read failed or was overtaken; a failed read is not counted, so
    /// the mark asks again when it is next drawn.
    func load(worker: String, mark: PromptSuggestionMark) async {
        guard !worker.isEmpty, !isRetired(worker: worker, cursor: mark.cursor) else { return }
        if let previous = kept[worker], previous.mark != mark {
            retire(worker: worker, mark: previous.mark)
            kept[worker] = nil
        }
        if kept[worker]?.detail != nil { return }
        kept[worker] = Kept(mark: mark)
        guard mark.count != 0 else { return }
        let generation = generation
        var tries = 0
        while true {
            let found: PromptSuggestionDetail?
            do {
                found = try await Self.find(mark, worker: worker, read: read)
            } catch {
                return
            }
            // Overtaken by another mark, or by another service: what this read found is not wanted.
            guard generation == self.generation, kept[worker]?.mark == mark else { return }
            if let found {
                kept[worker]?.detail = found
                return
            }
            tries += 1
            guard tries < 2 else {
                kept[worker]?.detail = .missing
                return
            }
            // The runner sends an event and its source record on separate requests.
            do { try await pause() } catch { return }
            guard generation == self.generation, kept[worker]?.mark == mark else { return }
        }
    }

    /// The selected service changed: what the last one held is dropped.
    func serviceChanged() {
        generation += 1
        kept = [:]
        retired = [:]
    }

    /// Walks the turn's pages for the mark's cursor, at most `CompactionSummaryStore.pageLimit` of
    /// them. Nil when no record is at the cursor yet; missing when the record there is not a
    /// suggestions update, or two different ones are.
    private nonisolated static func find(_ mark: PromptSuggestionMark, worker: String,
                                         read: PromptSuggestionReader) async throws -> PromptSuggestionDetail? {
        var resume: String?
        var found: PromptSuggestionPatch?
        var seen = false
        for _ in 0..<CompactionSummaryStore.pageLimit {
            let page = try await read(worker, mark.turnID, resume)
            try Task.checkCancellation()
            for observation in page.observations where observation.cursor == mark.cursor {
                guard let patch = PromptSuggestionPatch(observation: observation), patch.answers(mark) else { return .missing }
                if seen, found != patch { return .missing }
                seen = true
                found = patch
            }
            guard let next = page.nextCursor, !next.isEmpty, next != resume else { break }
            resume = next
        }
        return found.map(PromptSuggestionDetail.patch)
    }
}

extension PromptSuggestionStore {
    /// The reader the live cockpit uses: the worker's live source on the owner's local service,
    /// narrowed to the turn.
    static func live(reader: ServiceClient) -> PromptSuggestionStore {
        PromptSuggestionStore { workerID, turnID, pageCursor in
            try await reader.workerHistory(workerID, source: .live, cursor: pageCursor, limit: 128, turnID: turnID)
        }
    }
}

// MARK: - Molecule

/// The agent's suggested prompts, one chip each, above the message box. A chip fills the box with
/// its prompt and moves the keyboard there; it never sends. Chips wrap onto further rows; a long
/// prompt is cut to one line and shown whole in the chip's help tag.
struct PrettySuggestionChips: View {
    let prompts: [String]
    let metrics: PrettyMetrics
    let choose: (String) -> Void

    static let groupLabel = "Suggested prompts"
    static let hint = "Fills the message box. It does not send."

    var body: some View {
        PrettyChipFlow(spacing: 6) {
            ForEach(Array(prompts.enumerated()), id: \.offset) { _, prompt in
                Button { choose(prompt) } label: {
                    Text(verbatim: CommanderCall.firstLine(prompt))
                        .lineLimit(1).truncationMode(.tail)
                }
                .buttonStyle(PrettySuggestionChipStyle(metrics: metrics))
                .help(prompt)
                .accessibilityLabel(prompt)
                .accessibilityHint(Self.hint)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Self.groupLabel)
    }
}

/// A suggestion chip: secondary ink on no fill, a hairline outline at the list corner.
private struct PrettySuggestionChipStyle: ButtonStyle {
    let metrics: PrettyMetrics
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        let shape = RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
        configuration.label
            .font(.system(size: metrics.detailSize))
            .foregroundStyle(configuration.isPressed ? AnyShapeStyle(Palette.foreground) : AnyShapeStyle(.inkSecondary))
            .padding(.horizontal, 10).padding(.vertical, 4)
            .overlay { shape.strokeBorder(Palette.hairline, lineWidth: 1) }
            .opacity(isEnabled ? 1 : 0.45)
            .contentShape(shape)
    }
}

/// Rows of chips, left-aligned, each as wide as its content and never wider than the row.
private struct PrettyChipFlow: Layout {
    let spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = rows(width: proposal.width ?? .infinity, subviews: subviews)
        let width = rows.map(\.width).max() ?? 0
        let height = rows.map(\.height).reduce(0, +) + spacing * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: proposal.width.map { min($0, width) } ?? width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in rows(width: bounds.width, subviews: subviews) {
            var x = bounds.minX
            for (index, size) in zip(row.indices, row.sizes) {
                subviews[index].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += row.height + spacing
        }
    }

    private struct Row {
        var indices: [Int] = []
        var sizes: [CGSize] = []
        var width: CGFloat = 0
        var height: CGFloat = 0
    }

    private func rows(width: CGFloat, subviews: Subviews) -> [Row] {
        var rows: [Row] = []
        var row = Row()
        for index in subviews.indices {
            let natural = subviews[index].sizeThatFits(.unspecified)
            let size = natural.width > width
                ? subviews[index].sizeThatFits(ProposedViewSize(width: width, height: nil)) : natural
            let next = row.indices.isEmpty ? size.width : row.width + spacing + size.width
            if !row.indices.isEmpty, next > width {
                rows.append(row)
                row = Row()
            }
            row.width = row.indices.isEmpty ? size.width : row.width + spacing + size.width
            row.height = max(row.height, size.height)
            row.indices.append(index)
            row.sizes.append(size)
        }
        if !row.indices.isEmpty { rows.append(row) }
        return rows
    }
}

// MARK: - Organism part

/// The focused worker's message box with the agent's current suggestions. It reads the record
/// behind the latest suggestions mark of the worker's transcript and passes the prompts to the
/// box as values. A send the service accepts retires that mark. The chips are hidden while a
/// follow-up waits for the next turn: that message is the next prompt.
struct PrettySuggestionComposer: View {
    @Environment(PromptSuggestionStore.self) private var store: PromptSuggestionStore?
    let worker: WorkerPresentation
    let send: (String) async -> Bool
    var context: FollowUpContextAccess? = nil
    var removeQueued: ((String) -> Void)? = nil
    var stop: (() -> Void)? = nil

    var body: some View {
        let mark = PromptSuggestions.current(worker.transcript)
        let prompts = worker.queuedMessages.isEmpty
            ? (store?.prompts(worker: worker.id, entries: worker.transcript, session: worker.session) ?? []) : []
        PrettyComposer(workerName: worker.name, isWorking: worker.isInTurn, queued: worker.queuedMessages,
                       send: send, context: context, removeQueued: removeQueued, stop: stop,
                       suggestions: prompts,
                       accepted: { [store, id = worker.id] in if let mark { store?.retire(worker: id, mark: mark) } })
            .task(id: LoadKey(worker: worker.id, mark: mark)) {
                guard let store, let mark else { return }
                await store.load(worker: worker.id, mark: mark)
            }
    }

    private struct LoadKey: Hashable {
        let worker: String
        let mark: PromptSuggestionMark?
    }
}
