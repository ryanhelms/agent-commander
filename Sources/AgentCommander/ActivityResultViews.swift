import AppKit
import SwiftUI

// ACTIVITY RESULT VIEWS
// The body of an opened Pretty line: the call and its result drawn by their properties, with the
// wire name, tool ID and exact text behind one quiet Source action (DESIGN.md, "Typed results";
// spec section E). Values come from `ActivityResult.swift`.
//
//   Value      ActivityResultSource     what one opened call holds: names, texts, state, failure
//   Atoms      IDChip, PathText         a short ID with its full value in help; a middle-cut path
//   Molecules  ResultFieldList          label and typed value rows (the generic renderer)
//              ResultRecordTable        a uniform list as a table
//              ResultQuote              quoted text that keeps its line breaks, clamped
//              ResultWell               file lines, terminal output or a change in the terminal face
//              ResultEmptyState         the sentence an empty result reads as
//              ResultTruncationBanner   a result the service cut short
//              ResultShortenedTag       "Shortened", beside one value the service shortened
//              ResultImageRow           an image result's thumbnails, from `ResultImages`
//              ResultAudioRow           playback controls for retained WAV parts
//              SecretValue              "Hidden, N characters" with Reveal
//              SecretText               prose with its secret-looking values hidden, with Reveal
//              ResultDisclosure         a quiet nested disclosure ("3 more fields, 1 empty")
//              ResultSourceDisclosure   wire name, tool ID, call and result text; Copy is exact
//   Organism   ActivityResultView       selects the renderer, then adds More fields and Source
//
// Hide-secrets is applied here, when a value is drawn. It covers the failure renderer's "Tried"
// and Source, its wire name included, and Copy needs Reveal first. The stored record is never
// changed.

struct ActivityResultSource: Equatable {
    /// The tool's wire name. Empty for a result with no recorded call.
    var name: String
    var toolID: String
    /// What was tried, in plain words, for the failure renderer.
    var tried: String
    /// `tried` with its secret-looking values hidden: what the failure renderer draws under the
    /// hide-secrets setting. The tool's name and its subject are each masked whole before
    /// anything is cut from them.
    var triedHidden: String
    var callText: String?
    var resultText: String?
    var statusWord: String
    var failure: ActivityFailure?
    /// The state now, from the run record by exact ID. Nil when the run record does not hold it.
    var liveState: String?
    /// Where the service cut the call and result texts in hand.
    var callCut = StoredCut.unrecorded
    var resultCut = StoredCut.unrecorded
    /// The stored short values of the call's arguments. They are exact, so they are read before
    /// the call's own text, which is the console's preview.
    var fields: [String: AGUIValue]? = nil
    /// `callText` is the stored record's full input.
    var callIsStored = false
    /// The raster images when the stored record holds an image result.
    var images: ResultImages? = nil
    var audio: ResultAudio? = nil
    /// The typed diff blocks of the stored record's tool content (`ResultChanges.swift`).
    var changes: ResultChanges? = nil
    /// The plugin tool a `commander_call_tool` call named in its `id`. Nil for any other call. A
    /// plugin's declared shape is looked up by it (`ResultRenderers.swift`).
    var extensionTool: String? = nil

    /// One call of a line. `record` is the stored full record, once it has been read; `summary`
    /// is the same record without its large values. `hidesSecrets` is the transcript setting as
    /// the line's own step read it (`ToolDetailStore.hidesSecrets`): a failing call inside a
    /// group reads its own failure here, and its texts are masked as the step's are.
    init(entry: TranscriptEntry, step: ActivityStep, record: ToolDetailRecord?, summary: ToolDetailSummary? = nil,
         hidesSecrets: Bool = false) {
        toolID = entry.detailKey
        fields = summary?.fields
        callIsStored = record?.input.map { !$0.isEmpty } ?? false
        failure = step.entries.count == 1 || step.entries.last?.id == entry.id ? step.failure : nil
        liveState = nil
        switch entry.kind {
        case .tool(let name, let detail, let result):
            self.name = name
            images = record?.resultImages
            audio = record?.resultAudio
            changes = record?.resultChanges
            callText = record?.input.flatMap { $0.isEmpty ? nil : $0 } ?? detail
            resultText = record?.result.flatMap { $0.isEmpty ? nil : $0 } ?? result?.output
            callCut = StoredCut(record: record, field: "input", isStored: callIsStored)
            resultCut = StoredCut(record: record, field: "result", isStored: record?.result.map { !$0.isEmpty } ?? false)
            statusWord = result == nil ? "running" : (result?.error == nil ? "completed" : ToolStatus(result: result).word)
            if failure == nil, let result, result.error != nil {
                failure = ActivityFailureWords.read(result, status: ToolStatus(result: result), hidesSecrets: hidesSecrets)
            }
            if let call = CommanderCall(entry: entry) {
                tried = call.tool.label
                triedHidden = tried
                if call.tool == .callTool { extensionTool = call.argument("id") }
                liveState = call.facts?.liveOperationStatus ?? call.facts?.liveRequestStatus
            } else {
                // What was tried, in plain words: the tool's label and its subject.
                let subject = ActivityWords.fact(name, detail: detail, summary: summary, record: record)
                tried = Self.tried(name: name, subject: subject, hidesSecrets: false)
                triedHidden = Self.tried(name: name, subject: subject, hidesSecrets: true)
            }
        case .output(let result):
            // A record stored under the result's exact tool call ID names the call.
            let stored = entry.toolCallID == nil ? nil : (record?.name ?? summary?.name)
            name = stored ?? ""
            callText = entry.toolCallID == nil ? nil : record?.input.flatMap { $0.isEmpty ? nil : $0 }
            // Only a result that names its call by exact ID takes that call's stored parts.
            audio = entry.toolCallID == nil ? nil : record?.resultAudio
            changes = entry.toolCallID == nil ? nil : record?.resultChanges
            callCut = StoredCut(record: record, field: "input", isStored: callText != nil)
            resultText = result.output
            statusWord = result.error == nil ? "completed" : ToolStatus(result: result).word
            tried = stored.map { CommanderTool(name: $0)?.label ?? Self.tried(name: $0, subject: nil, hidesSecrets: false) }
                ?? "A call that was not recorded"
            triedHidden = stored.map { CommanderTool(name: $0)?.label ?? Self.tried(name: $0, subject: nil, hidesSecrets: true) }
                ?? tried
        default:
            name = ""
            callText = nil
            resultText = nil
            statusWord = ""
            tried = ""
            triedHidden = ""
        }
    }

    /// "Tried" as the failure renderer draws it: as sent, or with secret-looking values hidden.
    func tried(hidesSecrets: Bool) -> String { hidesSecrets ? triedHidden : tried }

    /// The tool's wire name as Source draws it, and how many values are hidden in it. A tool
    /// Commander does not know can carry the provider's title as its name.
    func shownName(hidesSecrets: Bool) -> (text: String, hidden: Int) {
        guard hidesSecrets else { return (name, 0) }
        let masked = SecretValues.masked(prose: name)
        return (masked.text, masked.count)
    }

    /// A provider tool's "Tried": its label, or "Use name" for a tool Commander does not know,
    /// then its subject cut in the middle.
    private static func tried(name: String, subject: String?, hidesSecrets: Bool) -> String {
        func shown(_ text: String) -> String { ActivityWords.shownName(text, hidesSecrets: hidesSecrets) }
        return [ProviderTool(name: name)?.label ?? "Use " + ActivityWords.bareName(shown(name)),
                subject.map { ActivityWords.middle(shown($0)) }]
            .compactMap { $0 }.joined(separator: ": ")
    }
}

// MARK: - Atoms

struct IDChip: View {
    let id: String
    var size: CGFloat = 11

    var body: some View {
        Text(verbatim: id.count > 12 ? String(id.prefix(8)) + "…" : id)
            .font(Term.font(size)).foregroundStyle(.inkSecondary)
            .lineLimit(1).fixedSize()
            .padding(.horizontal, 5)
            .overlay { RoundedRectangle(cornerRadius: 5, style: .continuous).strokeBorder(Palette.hairline, lineWidth: 1) }
            .help(id)
            .accessibilityLabel("ID \(id)")
    }
}

/// A path in the terminal face, cut in the middle, with its last part bright. Never opened.
struct PathText: View {
    let path: String
    var size: CGFloat = 11.5

    var body: some View {
        let name = (path as NSString).lastPathComponent
        let folder = String(path.dropLast(name.count))
        (Text(verbatim: folder).foregroundColor(Palette.secondary)
         + Text(verbatim: name).fontWeight(.medium).foregroundColor(Palette.foreground))
            .font(Term.font(size))
            .lineLimit(1).truncationMode(.middle)
            .help(path)
            .accessibilityLabel(path)
    }
}

// MARK: - Molecules

struct ResultEmptyState: View {
    let sentence: String
    let metrics: PrettyMetrics

    var body: some View {
        Text(verbatim: sentence).font(.system(size: metrics.detailSize + 0.5)).foregroundStyle(.inkSecondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

struct ResultTruncationBanner: View {
    let text: String
    let metrics: PrettyMetrics

    var body: some View {
        Text(verbatim: text)
            .font(.system(size: metrics.detailSize)).foregroundStyle(Palette.attention)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay {
                RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous)
                    .strokeBorder(Palette.attention.opacity(0.4), lineWidth: 1)
            }
    }
}

/// The mark on one value the service shortened: the existing tag atom in the waiting tone. It
/// sits with the value, so the row reads "Label, value, Shortened".
struct ResultShortenedTag: View {
    let metrics: PrettyMetrics

    var body: some View {
        ActivityTagView(tag: .shortened, metrics: metrics)
            .help("Commander kept only the first part of this value.")
            .textSelection(.disabled)
    }
}

extension ActivityTag {
    static let shortened = ActivityTag(word: "Shortened", tone: .wait)
}

struct ResultQuote: View {
    let text: String
    let metrics: PrettyMetrics
    var lines: Int? = 6

    var body: some View {
        PrettyClamp(lines: lines, lineHeight: (metrics.detailSize + 0.5) * 1.4, metrics: metrics) {
            Text(verbatim: text)
                .font(.system(size: metrics.detailSize + 0.5)).foregroundStyle(Palette.foreground)
                .lineSpacing(2)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.leading, 10)
        .overlay(alignment: .leading) { Rectangle().fill(Palette.border).frame(width: 2) }
    }
}

/// Lines in the terminal face inside a well: a file's numbered lines, a command's output, or a
/// change's added and removed lines.
struct ResultWell: View {
    /// What a line is, in a change. An added or removed line takes its ink and a 9% wash of it
    /// across the well; a note is a quiet line that stands for lines not drawn.
    enum Tone: Equatable {
        case plain, added, removed, note

        var ink: Color? {
            switch self {
            case .plain: nil
            case .added: Palette.working
            case .removed: Palette.failure
            case .note: Palette.secondary.opacity(0.7)
            }
        }

        var wash: Color? {
            switch self {
            case .added: Palette.working.opacity(0.09)
            case .removed: Palette.failure.opacity(0.09)
            case .plain, .note: nil
            }
        }

        /// What VoiceOver says before the line, where the ink and the sign say it to the eye.
        var spoken: String? {
            switch self {
            case .added: "Added"
            case .removed: "Removed"
            case .plain, .note: nil
            }
        }
    }

    struct Line: Equatable {
        /// The gutter: a file's line number, or a change's sign.
        var number: String? = nil
        let text: String
        var isPrompt = false
        var tone = Tone.plain
    }

    let lines: [Line]
    let metrics: PrettyMetrics
    /// How many lines show before "Show all", and whether the end is kept (terminal output).
    var limit = 12
    var keepsEnd = false
    @State private var showsAll = false

    /// The well's inset. A change line's wash reaches the well's edges across it.
    private static let inset: CGFloat = 10
    private static let rowSpacing: CGFloat = 1.5

    var body: some View {
        let hidden = showsAll ? 0 : max(0, lines.count - limit)
        let shown = hidden == 0 ? lines : (keepsEnd ? Array(lines.prefix(1).filter(\.isPrompt)) + lines.suffix(limit) : Array(lines.prefix(limit)))
        VStack(alignment: .leading, spacing: 4) {
            VStack(alignment: .leading, spacing: Self.rowSpacing) {
                ForEach(Array(shown.enumerated()), id: \.offset) { _, line in
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        if let number = line.number {
                            Text(verbatim: number).foregroundStyle(line.tone.ink ?? Palette.secondary.opacity(0.7))
                                .frame(width: 26, alignment: .trailing)
                        }
                        Text(verbatim: line.text.isEmpty ? " " : line.text)
                            .foregroundStyle(line.tone.ink.map { AnyShapeStyle($0) }
                                             ?? (line.isPrompt ? AnyShapeStyle(Palette.foreground) : AnyShapeStyle(.inkSecondary)))
                            .fontWeight(line.isPrompt ? .medium : .regular)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background {
                        // Washes of neighbouring lines meet: each covers half the row spacing.
                        if let wash = line.tone.wash {
                            wash.padding(.horizontal, -Self.inset).padding(.vertical, -Self.rowSpacing / 2)
                        }
                    }
                    .modifier(ResultWellLineVoice(tone: line.tone, text: line.text))
                }
            }
            .font(Term.font(metrics.codeSize))
            .padding(.horizontal, Self.inset).padding(.vertical, 7)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.well, in: RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous).strokeBorder(Palette.border, lineWidth: 1)
            }
            if hidden > 0 {
                Button("Show all \(lines.count) lines") { showsAll = true }
                    .buttonStyle(.plain).font(.system(size: metrics.detailSize)).foregroundStyle(Palette.focus)
            }
        }
    }

    /// The rows of a file's text. A row ends only at a line feed, alone or after a carriage
    /// return: any other character, a form feed or a Unicode line separator included, is part of
    /// its line.
    nonisolated static func fileRows(_ text: String) -> [Substring] {
        text.split(omittingEmptySubsequences: false) { $0 == "\n" || $0 == "\r\n" }
    }

    /// A read tool's text as the numbered lines its provider sends (`N⇥text` or `N→text`), or
    /// nil when the text is not that. This is the Text file renderer's one wrapper: every row
    /// must carry a number, and the numbers must count up by one, so text that breaks the
    /// provider's numbering anywhere is drawn whole, as written. Everything after the separator
    /// is the line, exactly. A number too large to count, or cut text, is not numbering.
    nonisolated static func numbered(_ text: String) -> [Line]? {
        var lines: [Line] = []
        var previous: Int?
        for row in fileRows(text) {
            let trimmed = row.drop { $0 == " " }
            let digits = trimmed.prefix { $0.isASCII && $0.isNumber }
            let rest = trimmed.dropFirst(digits.count)
            // Compared by subtraction from the later number, which cannot overflow.
            guard let number = Int(digits), let separator = rest.first, separator == "\t" || separator == "→",
                  previous.map({ number > $0 && number - 1 == $0 }) ?? true else {
                if row.isEmpty, !lines.isEmpty { continue }
                return nil
            }
            previous = number
            lines.append(Line(number: String(digits), text: String(rest.dropFirst())))
        }
        return lines.isEmpty ? nil : lines
    }

    /// The tool whose results are numbered lines: Claude Code's `Read`, by its exact wire name.
    /// Its result always carries the numbering, so taking it off never takes a file's own text.
    /// No other read tool has that contract here, so no other tool's text is read as numbered.
    nonisolated static let numberingTool = "Read"

    /// The lines the Text file renderer draws for a read tool's result. `Read`'s numbering goes
    /// to the gutter. Any other text is the file's own, drawn line for line: a code fence, JSON
    /// or digits and a tab in it are never taken for a wrapper.
    nonisolated static func fileLines(_ text: String, tool: String) -> [Line] {
        (tool == numberingTool ? numbered(text) : nil) ?? fileLines(text)
    }

    /// A file's text with no numbering, one line per row. The final line feed ends the last line
    /// and starts no empty one; every other blank line is a line of the file and is kept.
    nonisolated static func fileLines(_ text: String) -> [Line] {
        var rows = fileRows(text)
        if rows.last?.isEmpty == true { rows.removeLast() }
        return rows.map { Line(text: String($0)) }
    }

    nonisolated static func plain(_ text: String, prompt: String? = nil) -> [Line] {
        var rows = text.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).map { Line(text: String($0)) }
        while let last = rows.last, last.text.isEmpty { rows.removeLast() }
        if let prompt { rows.insert(Line(text: "$ " + prompt, isPrompt: true), at: 0) }
        return rows
    }
}

/// An added or removed line is one VoiceOver element, "Added: …" or "Removed: …". Any other
/// line is left as it is.
private struct ResultWellLineVoice: ViewModifier {
    let tone: ResultWell.Tone
    let text: String

    func body(content: Content) -> some View {
        if let spoken = tone.spoken {
            content.accessibilityElement(children: .ignore)
                .accessibilityLabel(text.isEmpty ? spoken + ": empty line" : spoken + ": " + text)
        } else {
            content
        }
    }
}

/// The images of an image result: one thumbnail per distinct raster over its media type, then
/// the fallback sentence, naming the stated type, for each part whose bytes were not kept. Each
/// thumbnail is decoded on this Mac from the bytes in the record, reduced as it is read; a GIF
/// shows its first frame, still. Nothing is fetched.
struct ResultImageRow: View {
    let images: ResultImages
    let metrics: PrettyMetrics

    /// The approved thumbnail box (spec section H). A smaller image keeps its own size.
    static let box = CGSize(width: 176, height: 108)

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(images.images.enumerated()), id: \.offset) { _, image in
                ResultImageThumbnail(image: image, metrics: metrics)
            }
            // One sentence per stated type, in the order first sent, with its count when several.
            ForEach(Self.unkeptGroups(images.unkept), id: \.format) { group in
                let sentence = ResultImages.unkeptSentence(group.format)
                ResultEmptyState(sentence: sentence, metrics: metrics)
                    .accessibilityLabel(group.count == 1 ? sentence : "\(group.count) images. " + sentence)
            }
        }
        .textSelection(.disabled)
    }

    static func unkeptGroups(_ unkept: [ResultImages.Format]) -> [(format: ResultImages.Format, count: Int)] {
        var groups: [(format: ResultImages.Format, count: Int)] = []
        for format in unkept {
            if let at = groups.firstIndex(where: { $0.format == format }) { groups[at].count += 1 }
            else { groups.append((format, 1)) }
        }
        return groups
    }
}

/// One thumbnail and its media type. Bytes the decoder does not read as that type fall back to
/// the sentence.
private struct ResultImageThumbnail: View {
    let image: ResultImages.Image
    let metrics: PrettyMetrics
    @State private var still: NSImage?
    @State private var decoded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let still {
                let shape = RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous)
                Image(nsImage: still)
                    .resizable().interpolation(.medium)
                    .aspectRatio(contentMode: .fit)
                    .frame(maxWidth: min(still.size.width, ResultImageRow.box.width),
                           maxHeight: min(still.size.height, ResultImageRow.box.height), alignment: .leading)
                    .clipShape(shape)
                    .overlay { shape.strokeBorder(Palette.border, lineWidth: 1) }
                    .accessibilityLabel(image.format == .gif ? "Thumbnail of the returned image, first frame"
                                        : "Thumbnail of the returned image")
                Text(verbatim: image.mediaType)
                    .font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary)
            } else if decoded {
                ResultEmptyState(sentence: ResultImages.unkeptSentence(image.format), metrics: metrics)
            }
        }
        .task(id: image.data) {
            // Twice the box, for a Retina display. The decoder never builds the full image.
            still = ResultImages.preview(image, maxPixel: Int(ResultImageRow.box.width) * 2)
            decoded = true
        }
    }
}

/// A secret-looking value under the hide-secrets setting.
struct SecretValue: View {
    let text: String
    let metrics: PrettyMetrics
    @State private var isRevealed = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(verbatim: isRevealed ? text : SecretValues.hidden(text))
                .font(isRevealed ? Term.font(metrics.detailSize - 0.5) : .system(size: metrics.detailSize + 0.5))
                .foregroundStyle(isRevealed ? AnyShapeStyle(Palette.foreground) : AnyShapeStyle(.inkSecondary))
            Button(isRevealed ? "Hide" : "Reveal") { isRevealed.toggle() }
                .buttonStyle(.plain).font(.system(size: metrics.detailSize)).foregroundStyle(Palette.focus)
                .accessibilityLabel(isRevealed ? "Hide this value" : "Reveal this value")
        }
    }
}

/// Prose that may hold secret-looking values, such as a job's exit summary. With `hidden` (the
/// text as `SecretValues.masked(prose:)` gives it) it draws that, then "N values hidden" and
/// Reveal, as Source does. The text as stored is drawn, and read to VoiceOver, only after Reveal.
/// With no `hidden` it is the plain text.
struct SecretText: View {
    let text: String
    var hidden: String? = nil
    var count = 0
    let metrics: PrettyMetrics
    /// What Reveal was pressed on. A changed summary, or a changed masking of it, is not that
    /// text, so it draws hidden from its first frame.
    @State private var revealed: Reveal?

    struct Reveal: Equatable {
        let text: String
        let hidden: String?
    }

    /// The text drawn: the stored text only when Reveal was pressed on exactly this text and
    /// masking, or when nothing in it is hidden.
    static func shown(text: String, hidden: String?, revealed: Reveal?) -> String {
        guard let hidden else { return text }
        return revealed == Reveal(text: text, hidden: hidden) ? text : hidden
    }

    var body: some View {
        let isRevealed = hidden != nil && revealed == Reveal(text: text, hidden: hidden)
        VStack(alignment: .leading, spacing: 6) {
            Text(verbatim: Self.shown(text: text, hidden: hidden, revealed: revealed))
                .font(metrics.body).foregroundStyle(.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
            if hidden != nil {
                HStack(spacing: 12) {
                    Text(count == 1 ? "1 value hidden" : "\(count) values hidden").foregroundStyle(.inkSecondary)
                    Button(isRevealed ? "Hide" : "Reveal") { revealed = isRevealed ? nil : Reveal(text: text, hidden: hidden) }
                        .buttonStyle(.plain).foregroundStyle(Palette.focus)
                        .accessibilityLabel(isRevealed ? "Hide the values" : "Reveal the hidden values")
                }
                .font(.system(size: metrics.detailSize))
                .textSelection(.disabled)
            }
        }
    }
}

/// A quiet nested disclosure, closed by default.
struct ResultDisclosure<Content: View>: View {
    let title: String
    let metrics: PrettyMetrics
    var mono = false
    var startsOpen = false
    @ViewBuilder let content: () -> Content
    @State private var isOpen: Bool?

    var body: some View {
        let open = isOpen ?? startsOpen
        VStack(alignment: .leading, spacing: 6) {
            Button { isOpen = !open } label: {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(verbatim: title)
                        .font(mono ? Term.font(metrics.tagSize + 0.5, weight: .medium) : .system(size: metrics.detailSize))
                        .foregroundStyle(.inkSecondary)
                        .multilineTextAlignment(.leading)
                    ActivityChevron(isExpanded: open, size: metrics.detailSize)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(ActivityRowButtonStyle())
            .textSelection(.disabled)
            .accessibilityLabel(title)
            .accessibilityValue(open ? "Expanded" : "Collapsed")
            if open { content() }
        }
    }
}

/// The generic renderer: one labelled row per property, each value drawn by its kind.
struct ResultFieldList: View {
    let rows: [ResultField]
    let metrics: PrettyMetrics
    var hidesSecrets = false
    var depth = 0
    /// The state now, from the run record, shown beside a top-level `state` or `status`.
    var liveState: String? = nil
    /// Labels a renderer gives its own properties in place of the key's sentence case.
    var labels: [String: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            ForEach(rows) { row in
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(verbatim: labels[row.key] ?? row.label)
                        .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                        .frame(width: metrics.labelWidth, alignment: .leading)
                        .help(row.key)
                    value(row)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }

    /// The value by its kind, with the tag beneath it when the service shortened it.
    @ViewBuilder private func value(_ row: ResultField) -> some View {
        if row.isShortened || (row.kind == .scalarList && !row.shortened.isEmpty) {
            VStack(alignment: .leading, spacing: 4) {
                typed(row)
                ResultShortenedTag(metrics: metrics)
            }
        } else {
            typed(row)
        }
    }

    @ViewBuilder private func typed(_ row: ResultField) -> some View {
        let size = metrics.detailSize + 0.5
        switch row.kind {
        case .status:
            let word = row.value.string ?? ""
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    StatusLamp(word: word, size: size)
                    if depth == 0, let liveState, liveState.lowercased() != word.lowercased() {
                        Text("when this call returned").font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary)
                    }
                }
                if depth == 0, let liveState, liveState.lowercased() != word.lowercased() {
                    HStack(spacing: 6) {
                        StatusLamp(word: liveState, size: size)
                        Text("now, from the run record").font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary)
                    }
                }
            }
        case .yesNo:
            Text(row.value.bool == true ? "Yes" : "No").font(.system(size: size)).foregroundStyle(Palette.foreground)
        case .empty:
            Text(row.value.string != nil || row.value.members != nil ? "empty" : "none")
                .font(.system(size: size)).foregroundStyle(.inkSecondary)
        case .id:
            IDChip(id: row.value.string ?? "", size: metrics.tagSize + 0.5)
        case .path:
            PathText(path: row.value.string ?? "", size: metrics.detailSize - 0.5)
        case .time:
            let exact = row.value.string ?? ""
            (Text(verbatim: ResultField.date(exact)?.formatted(date: .abbreviated, time: .standard) ?? exact)
                .foregroundColor(Palette.foreground)
             + Text(verbatim: "  " + exact).font(Term.font(metrics.tagSize)).foregroundColor(Palette.secondary))
                .font(.system(size: size))
        case .link:
            let text = row.value.string ?? ""
            Text(verbatim: text.replacingOccurrences(of: "https://", with: "").replacingOccurrences(of: "http://", with: ""))
                .font(.system(size: size)).foregroundStyle(Palette.focus).lineLimit(2).truncationMode(.middle)
                .help(text)
        case .number:
            Text(verbatim: row.value.scalarText ?? "").font(Term.font(metrics.detailSize)).foregroundStyle(Palette.foreground)
        case .text:
            Text(verbatim: row.value.scalarText ?? "").font(.system(size: size)).foregroundStyle(Palette.foreground)
                .fixedSize(horizontal: false, vertical: true)
        case .longText:
            let text = row.value.string ?? ""
            // A string that is itself JSON is read and nested. A shortened one is not whole JSON.
            if !row.isShortened, depth < 4, let inner = OrderedJSON.read(text.trimmingCharacters(in: .whitespacesAndNewlines))?.value,
               inner.members != nil {
                ResultFieldList(rows: ResultField.rows(inner), metrics: metrics, hidesSecrets: hidesSecrets, depth: depth + 1)
            } else {
                ResultQuote(text: text, metrics: metrics)
            }
        case .scalarList:
            let items = (row.value.items ?? []).enumerated().compactMap { index, item in
                row.shortened.under(index).isHere ? item.scalarText.map(ShortenedPaths.unmarked) : item.scalarText
            }
            if items.count <= 6 {
                Text(verbatim: items.joined(separator: ", ")).font(.system(size: size)).foregroundStyle(Palette.foreground)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                        Text(verbatim: "• " + item).font(.system(size: size)).foregroundStyle(Palette.foreground)
                    }
                }
            }
        case .table:
            let items = row.value.items ?? []
            if ResultShape.uniform(items), items.count > 1 {
                ResultRecordTable(items: items, metrics: metrics, hidesSecrets: hidesSecrets, shortened: row.shortened)
            } else if depth < 4 {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                        if item.members != nil {
                            ResultFieldList(rows: ResultField.rows(item, shortened: row.shortened.under(index)), metrics: metrics,
                                            hidesSecrets: hidesSecrets, depth: depth + 1)
                        } else if row.shortened.under(index).isHere, let text = item.string {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(verbatim: "\(index + 1). " + ShortenedPaths.unmarked(text)).font(.system(size: size))
                                    .foregroundStyle(Palette.foreground)
                                ResultShortenedTag(metrics: metrics)
                            }
                        } else {
                            Text(verbatim: "\(index + 1). " + (item.scalarText ?? "list")).font(.system(size: size))
                                .foregroundStyle(Palette.foreground)
                        }
                    }
                }
            } else {
                Text("Deeper values are in Source.").font(.system(size: size)).foregroundStyle(.inkSecondary)
            }
        case .object:
            let members = row.value.members ?? []
            if depth >= 4 {
                Text("Deeper values are in Source.").font(.system(size: size)).foregroundStyle(.inkSecondary)
            } else {
                // Open when it has four or fewer scalar fields.
                ResultDisclosure(title: members.count == 1 ? "1 field" : "\(members.count) fields", metrics: metrics,
                                 startsOpen: members.filter { $0.value.isScalar }.count <= 4 && members.count <= 4) {
                    ResultFieldList(rows: ResultField.rows(row.value, shortened: row.shortened), metrics: metrics,
                                    hidesSecrets: hidesSecrets, depth: depth + 1)
                }
            }
        case .secret:
            if hidesSecrets {
                SecretValue(text: row.value.string ?? "", metrics: metrics)
            } else {
                Text(verbatim: row.value.string ?? "").font(Term.font(metrics.detailSize - 0.5))
                    .foregroundStyle(Palette.foreground).lineLimit(3).truncationMode(.middle)
            }
        }
    }
}

/// A uniform list of records as a table: up to five columns in first-seen order, the
/// identifying one first. Other properties stay in Source.
struct ResultRecordTable: View {
    let items: [OrderedJSON]
    let metrics: PrettyMetrics
    var hidesSecrets = false
    /// Columns a renderer names. Nil picks them from the records.
    var columns: [String]? = nil
    /// Headings a renderer gives its columns in place of the key's sentence case.
    var labels: [String: String] = [:]
    var limit = 12
    /// The strings the service shortened in `items`, as paths from the list.
    var shortened = ShortenedPaths.none
    /// Only rosters supply an exact ID for the rows that can open a card.
    var rowIDs: [String?]? = nil
    var opened: String? = nil
    var toggle: ((String) -> Void)? = nil
    @State private var showsAll = false

    static func columns(of items: [OrderedJSON]) -> [String] { ResultShape.columns(of: items) }

    var body: some View {
        let keys = columns ?? Self.columns(of: items)
        let shown = showsAll ? items : Array(items.prefix(limit))
        VStack(alignment: .leading, spacing: 4) {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 12, verticalSpacing: 5) {
                GridRow {
                    ForEach(keys, id: \.self) { key in
                        Text(verbatim: labels[key] ?? ResultField.label(key)).font(.system(size: metrics.detailSize - 1, weight: .medium))
                            .foregroundStyle(.inkSecondary).lineLimit(1)
                    }
                }
                ForEach(Array(shown.enumerated()), id: \.offset) { index, item in
                    Rectangle().fill(Palette.hairline).frame(height: 1).gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(keys, id: \.self) { key in
                            if key == keys.first, let toggle, let rowIDs, rowIDs.indices.contains(index),
                               let id = rowIDs[index] {
                                rowButton(id, item: item, key: key, index: index, toggle: toggle)
                            } else {
                                markedCell(key, item: item, index: index)
                            }
                        }
                    }
                }
            }
            if items.count > shown.count {
                Button("Show all \(items.count)") { showsAll = true }
                    .buttonStyle(.plain).font(.system(size: metrics.detailSize)).foregroundStyle(Palette.focus)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func rowButton(_ id: String, item: OrderedJSON, key: String, index: Int,
                           toggle: @escaping (String) -> Void) -> some View {
        let isOpen = opened == id
        let name = RosterDrillDown.displayName(item, hidesSecrets: hidesSecrets)
        return Button { toggle(id) } label: {
            HStack(alignment: .firstTextBaseline, spacing: 4) {
                ActivityChevron(isExpanded: isOpen, size: metrics.detailSize)
                markedCell(key, item: item, index: index)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(ActivityRowButtonStyle())
        .textSelection(.disabled)
        .help(isOpen ? "Close the worker card for \(name)" : "Open the worker card for \(name)")
        .accessibilityLabel("Worker \(name)")
        .accessibilityValue(isOpen ? "Card open" : "Card closed")
        .accessibilityHint("Shows this worker’s card under the table")
    }

    @ViewBuilder private func markedCell(_ key: String, item: OrderedJSON, index: Int) -> some View {
        let value = item[key]
        if shortened.under(index).under(key).isHere, value?.string != nil {
            VStack(alignment: .leading, spacing: 4) {
                cell(key, value, isShortened: true)
                ResultShortenedTag(metrics: metrics)
            }
            .accessibilityElement(children: .combine)
        } else {
            cell(key, value)
        }
    }

    @ViewBuilder private func cell(_ key: String, _ value: OrderedJSON?, isShortened: Bool = false) -> some View {
        let size = metrics.detailSize
        if let value, !value.isEmpty, let raw = value.scalarText {
            let text = isShortened ? ShortenedPaths.unmarked(raw) : raw
            if hidesSecrets, SecretValues.looksSecret(key: key, value: value) {
                Text(verbatim: SecretValues.hidden(text)).font(.system(size: size)).foregroundStyle(.inkSecondary)
            } else if ResultField.statusKeys.contains(key.lowercased()) {
                StatusLamp(word: text, size: size)
            } else {
                Text(verbatim: CommanderCall.firstLine(text)).font(.system(size: size)).foregroundStyle(Palette.foreground)
                    .lineLimit(2).truncationMode(.tail)
                    .help(text)
            }
        } else {
            Text(value == nil || value?.isEmpty == true ? "none" : "…").font(.system(size: size)).foregroundStyle(.inkSecondary)
        }
    }
}

/// One read-only worker card beneath the roster that supplied its data.
struct ResultRosterWorkers: View {
    let workers: [OrderedJSON]
    let metrics: PrettyMetrics
    var hidesSecrets = false
    var shortened = ShortenedPaths.none
    @State private var opened: String?

    var body: some View {
        let ids = RosterDrillDown.rowIDs(workers, shortened: shortened)
        VStack(alignment: .leading, spacing: 8) {
            ResultRecordTable(items: workers, metrics: metrics, hidesSecrets: hidesSecrets,
                              columns: RosterDrillDown.columns(workers), shortened: shortened,
                              rowIDs: ids, opened: opened, toggle: { id in opened = opened == id ? nil : id })
            if let opened, let index = RosterDrillDown.row(opened, in: workers, shortened: shortened) {
                ResultFieldList(rows: RosterDrillDown.card(index, in: workers, shortened: shortened), metrics: metrics,
                                hidesSecrets: hidesSecrets, labels: RosterDrillDown.labels)
                    .padding(.leading, 10)
                    .overlay(alignment: .leading) { Rectangle().fill(Palette.hairline).frame(width: 1) }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel("Worker card for \(RosterDrillDown.displayName(workers[index], hidesSecrets: hidesSecrets))")
            }
        }
        .onChange(of: ids) { _, ids in
            if let opened, !ids.contains(opened) { self.opened = nil }
        }
    }
}

/// The quiet Source action that ends every opened view: wire name, tool ID, the call and the
/// result text. JSON is pretty-printed; Copy keeps the exact original text.
struct ResultSourceDisclosure: View {
    let source: ActivityResultSource
    let metrics: PrettyMetrics
    var hidesSecrets = false
    let copy: (String) -> Void
    @State private var isRevealed = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Rectangle().fill(Palette.hairline).frame(height: 1).padding(.bottom, 8)
            ResultDisclosure(title: "Source", metrics: metrics, mono: true) {
                let call = part(source.callText, cut: source.callCut)
                let result = part(source.resultText, cut: source.resultCut)
                // The name is hidden and revealed with the texts: one count, one Reveal.
                let name = source.shownName(hidesSecrets: hidesSecrets)
                let hidden = name.hidden + call.hidden + result.hidden
                VStack(alignment: .leading, spacing: 6) {
                    VStack(alignment: .leading, spacing: 3) {
                        (Text(verbatim: source.name.isEmpty ? "result" : (isRevealed ? source.name : name.text))
                            .foregroundColor(Palette.foreground)
                         + Text(verbatim: "  " + source.toolID + "  " + source.statusWord))
                            .fixedSize(horizontal: false, vertical: true)
                        if let text = call.text {
                            Text("call").foregroundStyle(Palette.foreground)
                            Text(verbatim: text).fixedSize(horizontal: false, vertical: true)
                        }
                        if let text = result.text {
                            Text(source.failure == nil ? "result" : "error").foregroundStyle(Palette.foreground)
                            Text(verbatim: text).fixedSize(horizontal: false, vertical: true)
                        }
                        if let note = Self.note(call: call.cut, result: result.cut) {
                            Text(verbatim: note).foregroundStyle(Palette.attention)
                        }
                    }
                    .font(Term.font(metrics.codeSize - 0.5))
                    .foregroundStyle(.inkSecondary)
                    .lineSpacing(2)
                    .textSelection(.enabled)
                    .padding(.horizontal, 10).padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Palette.well, in: RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: metrics.chipRadius, style: .continuous).strokeBorder(Palette.border, lineWidth: 1)
                    }
                    HStack(spacing: 12) {
                        if hidden > 0 {
                            Text(hidden == 1 ? "1 value hidden" : "\(hidden) values hidden").foregroundStyle(.inkSecondary)
                            Button(isRevealed ? "Hide" : "Reveal") { isRevealed.toggle() }
                                .buttonStyle(.plain).foregroundStyle(Palette.focus)
                        }
                        let locked = hidden > 0 && !isRevealed
                        if let text = source.callText, !text.isEmpty {
                            Button("Copy call") { copy(text) }.buttonStyle(.plain).foregroundStyle(locked ? Palette.secondary.opacity(0.5) : Palette.focus)
                                .disabled(locked)
                                .help(locked ? "Reveal the hidden values before copying" : "Copy the call text exactly as sent")
                        }
                        if let text = source.resultText, !text.isEmpty {
                            Button("Copy result") { copy(text) }.buttonStyle(.plain).foregroundStyle(locked ? Palette.secondary.opacity(0.5) : Palette.focus)
                                .disabled(locked)
                                .help(locked ? "Reveal the hidden values before copying" : "Copy the result text exactly as sent")
                        }
                    }
                    .font(.system(size: metrics.detailSize))
                }
            }
        }
    }

    /// How one text of Source was cut, from the service's record and the text's own end.
    enum Cut: Equatable { case none, end, values }

    static func cut(_ formatted: PrettyJSON.Formatted, stored: StoredCut) -> Cut {
        switch stored {
        case .complete: .none
        case .unrecorded: formatted.isCut ? .end : .none
        case .end: .end
        // Listed with no path. Whole JSON was shortened inside; any other text lost its end.
        case .unlocated: formatted.isJSON && !formatted.isCut ? .values : .end
        case .strings: .values
        }
    }

    /// The line that ends Source's text when the service shortened the call or the result.
    static func note(call: Cut, result: Cut) -> String? {
        if call == .end || result == .end { return "The text ends here: it was cut short before it was stored." }
        if call == .values || result == .values { return "One or more values were shortened before this text was stored." }
        return nil
    }

    /// One text as Source shows it: JSON indented, secrets hidden unless revealed.
    private func part(_ text: String?, cut: StoredCut) -> (text: String?, hidden: Int, cut: Cut) {
        guard let text, text.contains(where: { !$0.isWhitespace }) else { return (nil, 0, .none) }
        let formatted = PrettyJSON.format(text, cut: cut)
        let how = Self.cut(formatted, stored: cut)
        guard hidesSecrets else { return (formatted.text, 0, how) }
        let masked = SecretValues.masked(text: formatted.text)
        return (isRevealed ? formatted.text : masked.text, masked.count, how)
    }
}

// MARK: - Organism

/// The opened line's body. In order: the typed body its shape selects, then every property the
/// renderer did not place behind "N more fields", then Source.
struct ActivityResultView: View {
    let source: ActivityResultSource
    let metrics: PrettyMetrics
    var hidesSecrets = false
    /// Whether a change's lines hide their secret-looking values, when the caller knows better
    /// than `hidesSecrets`: the store's answer, which hides until the saved setting is read.
    var hidesChangeText: Bool? = nil
    var copy: (String) -> Void = { _ in }
    /// Verified from the open Pretty console's own completed native tool record.
    var answeredQuestions: [PrettyAnsweredQuestion]? = nil
    /// The contribution registry, for the shape a plugin declares for its own tool's result.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?

    /// The declared shape of this result, when its tool's plugin declares one and the result fits.
    static func declared(_ source: ActivityResultSource, payload: ResultPayload, failed: Bool,
                         registry: ContributionRegistry?) -> (renderer: ResultRenderer, drawing: ResultRenderer.Drawing)? {
        guard !failed, payload.wrapperError == nil, source.extensionTool != nil,
              PluginToolRefusal(resultText: source.resultText) == nil,
              let renderer = ResultRenderer.renderer(for: source.extensionTool, in: registry),
              let drawing = renderer.drawing(of: payload.value) else { return nil }
        return (renderer, drawing)
    }

    /// What is placed and what stays under More fields. A declared shape places its own members.
    static func selection(_ source: ActivityResultSource, payload: ResultPayload, failed: Bool,
                          declared: ResultRenderer?) -> ResultShape.Selection {
        guard let declared, let members = payload.value?.members else {
            return ResultShape.select(tool: source.name, payload: payload, resultText: source.resultText, failed: failed)
        }
        // A key-value shape that names no field shows every member, so none is left over.
        if declared.shape == .keyValue, declared.fields.isEmpty { return ResultShape.Selection(shape: .generic) }
        let placed = declared.placed
        return ResultShape.Selection(shape: .generic, placed: placed, remaining: members.map(\.key).filter { !placed.contains($0) })
    }

    static func displayedSource(_ source: ActivityResultSource) -> ActivityResultSource {
        var preview = source
        if let displayed = source.audio?.displayedResult {
            preview.resultText = displayed
            // Audio removal changes list positions. Preserve the general notice when the
            // original field had string cuts, and keep the exact pointers in Source.
            if case .strings = source.resultCut { preview.resultCut = .unlocated }
        }
        return preview
    }

    var body: some View {
        let displayedSource = Self.displayedSource(source)
        let payload = ResultPayload.read(displayedSource.resultText, cut: displayedSource.resultCut)
        let failed = source.failure != nil
        let declared = Self.declared(displayedSource, payload: payload, failed: failed, registry: contributions?.registry)
        let selection = Self.selection(displayedSource, payload: payload, failed: failed, declared: declared?.renderer)
        let showsAudioOnly = source.audio != nil
            && (displayedSource.resultText ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        // An image result is its thumbnails. A failure keeps the failure renderer.
        let images = selection.shape == .failure ? nil : source.images
        // The call's typed diff blocks come from its tool content, so they are drawn whatever the
        // result holds. They stand in only for the Change renderer's own body: an edit's result
        // text, which stays in Source. Images and a structured result's fields are drawn as before.
        let changes = selection.shape == .failure ? nil : source.changes
        let replaced = Self.replacesBody(selection, changes: changes)
        VStack(alignment: .leading, spacing: 10) {
            if let answeredQuestions, !failed {
                PrettyAnsweredQuestionCard(questions: answeredQuestions, metrics: metrics, hidesSecrets: hidesSecrets)
            } else {
                // The end of the result is gone, or values were shortened that no tag below marks.
                if !failed, images == nil, !replaced, let sentence = ResultShape.notice(selection, payload: payload).sentence {
                    ResultTruncationBanner(text: sentence, metrics: metrics)
                }
                if let changes {
                    ResultChangeList(changes: changes, metrics: metrics, hidesSecrets: hidesChangeText ?? hidesSecrets)
                }
                if let audio = source.audio {
                    ResultAudioRow(audio: audio, metrics: metrics)
                }
                if let images {
                    ResultImageRow(images: images, metrics: metrics)
                } else if let declared {
                    DeclaredResultBody(drawing: declared.drawing, renderer: declared.renderer, payload: payload, metrics: metrics,
                                       hidesSecrets: hidesSecrets, hidesChangeText: hidesChangeText ?? hidesSecrets)
                } else if !replaced, !Self.isAbsentDiff(selection, changes: changes), !showsAudioOnly || selection.shape == .failure {
                    typed(selection, payload: payload, resultText: displayedSource.resultText)
                }
                if images == nil, let value = payload.value, !selection.remaining.isEmpty {
                    let rows = ResultField.rows(value, keys: selection.remaining, shortened: payload.shortened)
                    let empty = rows.filter { $0.kind == .empty }.count
                    ResultDisclosure(title: (rows.count == 1 ? "1 more field" : "\(rows.count) more fields")
                                     + (empty > 0 ? ", \(empty) empty" : ""), metrics: metrics) {
                        ResultFieldList(rows: rows, metrics: metrics, hidesSecrets: hidesSecrets)
                    }
                }
            }
            ResultSourceDisclosure(source: source, metrics: metrics, hidesSecrets: hidesSecrets, copy: copy)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .textSelection(.enabled)
    }

    @ViewBuilder private func typed(_ selection: ResultShape.Selection, payload: ResultPayload, resultText: String?) -> some View {
        let value = payload.value ?? .null
        switch selection.shape {
        case .failure:
            failure(payload)
        case .empty(let sentence):
            ResultEmptyState(sentence: sentence, metrics: metrics)
        case .text:
            ResultQuote(text: value.string ?? (resultText ?? "").trimmingCharacters(in: .whitespacesAndNewlines), metrics: metrics)
        case .textFile:
            textFile(resultText ?? "")
        case .terminal:
            ResultWell(lines: ResultWell.plain(resultText ?? "", prompt: subject(["command", "cmd", "script"])),
                       metrics: metrics, keepsEnd: true)
        case .change, .searchResults, .webResults:
            if let subject = subject(["file_path", "path", "pattern", "query", "url"]) {
                ResultFieldList(rows: [ResultField(key: selection.shape == .change ? "file" : "looked_for", value: .string(subject))],
                                metrics: metrics)
            }
            ResultWell(lines: ResultWell.plain(resultText ?? ""), metrics: metrics)
        case .checklist(let key):
            PrettyPlanCard(items: PlanItem.items(key.flatMap { value[$0] } ?? value) ?? [], metrics: metrics)
        case .recordTable(let key):
            ResultRecordTable(items: (key.flatMap { value[$0] } ?? value).items ?? [], metrics: metrics, hidesSecrets: hidesSecrets,
                              shortened: key.map { payload.shortened.under($0) } ?? payload.shortened)
        case .messageList(let key):
            messages((key.flatMap { value[$0] } ?? value).items ?? [], truncated: value["truncated"]?.bool == true)
        case .runRoster:
            roster(value, shortened: payload.shortened)
        case .report:
            ResultFieldList(rows: ResultField.rows(value, keys: ["id"]), metrics: metrics, labels: ["id": "Reported by"])
        case .workerCard, .questionCard, .acknowledgement, .operationReceipt, .followUp, .controlState:
            ResultFieldList(rows: ResultField.rows(value, keys: selection.placed, shortened: payload.shortened), metrics: metrics,
                            hidesSecrets: hidesSecrets, liveState: source.liveState, labels: Self.labels(selection.shape))
        case .generic:
            if value.members != nil {
                ResultFieldList(rows: ResultField.rows(value, shortened: payload.shortened), metrics: metrics, hidesSecrets: hidesSecrets)
            } else if let items = value.items {
                ResultFieldList(rows: [ResultField(key: "items", value: .array(items), shortened: payload.shortened)], metrics: metrics,
                                hidesSecrets: hidesSecrets)
            } else {
                ResultEmptyState(sentence: "This result could not be read as data. Its text is in Source.", metrics: metrics)
            }
        }
    }

    /// The "no diff" sentence of an edit with no result text is left out when the record does
    /// hold diff parts: what is said of them stands in its place.
    static func isAbsentDiff(_ selection: ResultShape.Selection, changes: ResultChanges?) -> Bool {
        changes != nil && selection.shape == .empty(ResultChanges.absentSentence)
    }

    /// Whether the diff blocks stand in for the typed body: only for an edit's own result text
    /// (the Change renderer), and only when a block has lines or a sentence to draw. Any other
    /// result keeps its body and its More fields beside the change.
    static func replacesBody(_ selection: ResultShape.Selection, changes: ResultChanges?) -> Bool {
        changes?.hasDrawableBlock == true && selection.shape == .change
    }

    static func labels(_ shape: ResultShape) -> [String: String] {
        switch shape {
        case .workerCard: RosterDrillDown.workerLabels
        case .questionCard: ["worker_id": "Asked by"]
        case .operationReceipt: ["id": "Operation"]
        case .controlState: ["held": "Developer holds input", "messages": "Queued follow-ups"]
        default: [:]
        }
    }

    /// A value of the call's arguments, from JSON or the call's plain text.
    private func subject(_ keys: [String]) -> String? {
        // The stored short values first, unless the full stored input is already in hand.
        if !source.callIsStored, let fields = source.fields {
            for key in keys { if let found = CommanderCall.text(fields[key]) { return found } }
        }
        guard let text = source.callText?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else { return nil }
        if let value = OrderedJSON.read(text)?.value, value.members != nil {
            for key in keys { if let found = value[key]?.scalarText { return found } }
            return nil
        }
        return ToolDetailText.subject(text)
    }

    private func failure(_ payload: ResultPayload) -> some View {
        // The wrapper's error is as hidden as the line above it, which follows the store's answer.
        let failure = source.failure
            ?? ActivityFailureWords.wrapper(payload.wrapperError, hidesSecrets: hidesChangeText ?? hidesSecrets)
        return VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 5) {
                // As hidden as the line above it, which follows the store's answer.
                row("Tried") {
                    Text(verbatim: source.tried(hidesSecrets: hidesChangeText ?? hidesSecrets)).foregroundStyle(Palette.foreground)
                }
                row("Outcome") {
                    HStack(spacing: 6) {
                        StatusLamp(word: failure.tag.word, size: metrics.detailSize + 0.5)
                        Text(verbatim: failure.meaning).font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary)
                    }
                }
                row("Reason") { Text(verbatim: failure.reason).foregroundStyle(Palette.foreground) }
                if failure.exact != failure.reason {
                    row("Exact text") { Text(verbatim: failure.exact).foregroundStyle(Palette.foreground) }
                }
            }
            if let rest = failure.rest {
                // Shown as text only; nothing in it is acted on.
                ResultDisclosure(title: "Rest of the provider's message, written for the agent", metrics: metrics) {
                    ResultQuote(text: rest, metrics: metrics, lines: nil)
                }
            }
        }
    }

    private func row<Value: View>(_ label: String, @ViewBuilder value: () -> Value) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(verbatim: label).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                .frame(width: metrics.labelWidth, alignment: .leading)
            value().font(.system(size: metrics.detailSize + 0.5)).fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private func textFile(_ text: String) -> some View {
        let lines = ResultWell.fileLines(text, tool: source.name)
        let numbered = lines.first?.number == nil ? nil : lines
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 5) {
                if let path = subject(["file_path", "path", "filePath", "notebook_path", "target_file", "file"]) {
                    row("File") { PathText(path: path, size: metrics.detailSize - 0.5) }
                }
                row("Read") {
                    Text(verbatim: numbered != nil
                         ? ActivityWords.count(lines.count, "numbered line")
                            + (lines.last?.text.isEmpty == true && lines.count > 1 ? ", the last one empty" : "")
                         : ActivityWords.count(lines.count, "line"))
                        .foregroundStyle(Palette.foreground)
                }
            }
            ResultWell(lines: lines, metrics: metrics)
        }
    }

    private func roster(_ value: OrderedJSON, shortened: ShortenedPaths) -> some View {
        let workers = value["workers"]?.items ?? []
        let requests = value["requests"]?.items ?? []
        return VStack(alignment: .leading, spacing: 10) {
            if source.name.isEmpty {
                ResultEmptyState(sentence: "It reads as a run status.", metrics: metrics)
            }
            ResultFieldList(rows: ResultField.rows(value, keys: ["project", "status", "path", "task"].filter { value[$0] != nil }),
                            metrics: metrics, hidesSecrets: hidesSecrets, labels: ["project": "Run", "path": "Folder"])
            if workers.isEmpty {
                ResultEmptyState(sentence: "No workers.", metrics: metrics)
            } else {
                ResultRosterWorkers(workers: workers, metrics: metrics, hidesSecrets: hidesSecrets,
                                    shortened: shortened.under("workers"))
            }
            if value["requests"] != nil {
                if requests.isEmpty {
                    ResultEmptyState(sentence: "No open requests.", metrics: metrics)
                } else {
                    ResultRecordTable(items: requests, metrics: metrics, hidesSecrets: hidesSecrets, columns: ["question", "status", "answer"])
                }
            }
            if let integrations = value["integrations"]?.items, !integrations.isEmpty {
                ResultFieldList(rows: [ResultField(key: "integrations", value: .array(integrations))], metrics: metrics, hidesSecrets: hidesSecrets)
            }
        }
    }

    private func messages(_ items: [OrderedJSON], truncated: Bool) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if items.isEmpty { ResultEmptyState(sentence: "No messages.", metrics: metrics) }
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                VStack(alignment: .leading, spacing: 3) {
                    let sender = ["peer", "sender", "from", "author"].compactMap { item[$0]?.scalarText }.first
                    let time = ["receivedAt", "received_at", "time", "at"].compactMap { item[$0]?.string }.first
                    Text(verbatim: [sender, item["resource"]?.scalarText.map { "via " + $0 },
                                    time.map { ResultField.date($0)?.formatted(date: .abbreviated, time: .shortened) ?? $0 }]
                        .compactMap { $0 }.joined(separator: ", "))
                        .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                    ResultQuote(text: item["text"]?.string ?? "", metrics: metrics)
                }
            }
            if truncated { ResultEmptyState(sentence: "Older messages were left out.", metrics: metrics) }
        }
    }
}
