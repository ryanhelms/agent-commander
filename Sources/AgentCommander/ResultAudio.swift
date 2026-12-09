import AVFoundation
import Foundation
import Observation
import SwiftUI

/// Retained WAV parts of one tool result. Only typed ACP content and the direct MCP result
/// envelope carry audio. Source keeps the original record and the player never follows a URI.
struct ResultAudio: Equatable, Sendable {
    static let mimeType = "audio/wav"
    static let unavailable = "Audio (audio/wav). Commander did not keep it."
    private static let fieldLimit = 512 << 10
    private static let partLimit = 64

    struct Clip: Equatable, Sendable {
        let data: Data

        /// Accepts one complete bounded RIFF/WAVE with playable linear PCM or IEEE float samples.
        init?(wav data: Data) {
            guard data.count >= 44, data.count <= ResultAudio.fieldLimit,
                  Self.isWave(Array(data)) else { return nil }
            self.data = data
        }

        init?(base64 encoded: String?) {
            guard let encoded, !encoded.isEmpty, encoded.utf8.count <= ResultAudio.fieldLimit,
                  let data = Data(base64Encoded: encoded), data.base64EncodedString() == encoded
            else { return nil }
            self.init(wav: data)
        }

        private static func isWave(_ bytes: [UInt8]) -> Bool {
            func bytesAre(_ offset: Int, _ value: String) -> Bool {
                bytes[offset..<(offset + 4)].elementsEqual(value.utf8)
            }

            func integer(_ offset: Int, _ count: Int) -> Int {
                (0..<count).reduce(0) { $0 | (Int(bytes[offset + $1]) << ($1 * 8)) }
            }

            guard bytesAre(0, "RIFF"), bytesAre(8, "WAVE"), integer(4, 4) == bytes.count - 8 else { return false }
            var format: (frameBytes: Int, rate: Int)?
            var sawSamples = false
            var offset = 12
            var chunks = 0

            while offset < bytes.count {
                chunks += 1
                guard chunks <= ResultAudio.partLimit, bytes.count - offset >= 8 else { return false }
                let length = integer(offset + 4, 4)
                let start = offset + 8
                let padded = length + length % 2
                guard padded <= bytes.count - start else { return false }

                if bytesAre(offset, "fmt ") {
                    guard format == nil, length >= 16 else { return false }
                    let codec = integer(start, 2)
                    let channels = integer(start + 2, 2)
                    let rate = integer(start + 4, 4)
                    let bytesPerSecond = integer(start + 8, 4)
                    let frameBytes = integer(start + 12, 2)
                    let bits = integer(start + 14, 2)
                    let supported = codec == 1 ? [8, 16, 24, 32].contains(bits) : codec == 3 && [32, 64].contains(bits)
                    guard supported, (1...8).contains(channels), (8_000...192_000).contains(rate),
                          frameBytes == channels * bits / 8, bytesPerSecond == frameBytes * rate else { return false }
                    format = (frameBytes, rate)
                } else if bytesAre(offset, "data") {
                    guard !sawSamples, let format, length > 0, length.isMultiple(of: format.frameBytes),
                          length / format.frameBytes <= format.rate * 120 else { return false }
                    sawSamples = true
                }
                offset = start + padded
            }
            return sawSamples
        }
    }

    enum Part: Equatable, Sendable {
        case clip(Clip)
        case unkept
    }

    let parts: [Part]
    /// The raw direct MCP result minus its WAV parts. Empty means that no other result body
    /// remains. Nil leaves the generic result renderer's input alone.
    var displayedResult: String? = nil

    private struct Field {
        let value: OrderedJSON
        let cut: StoredCut

        init?(_ record: ToolDetailRecord, name: String, text: String?) {
            guard let text, text.utf8.count <= ResultAudio.fieldLimit,
                  let read = OrderedJSON.read(text) else { return nil }
            let cut = StoredCut(record: record, field: name, isStored: true)
            if read.isCut {
                // Only the service's marked field cut can supply an incomplete envelope. Its
                // preview may identify an unavailable part but can never supply playable bytes.
                guard cut == .end || cut == .unlocated else { return nil }
            } else {
                guard (try? AGUIValue(json: text)) != nil else { return nil }
            }
            value = read.value
            self.cut = cut
        }

        func part(_ value: OrderedJSON, path: [String]) -> Part? {
            guard ResultAudio.members(value, only: ["type", "mimeType", "data", "uri", "annotations", "_meta"]),
                  value["type"]?.string == "audio", value["mimeType"]?.string == ResultAudio.mimeType
            else { return nil }
            guard whole(path + ["data"]),
                  let audio = Clip(base64: value["data"]?.string) else { return .unkept }
            return .clip(audio)
        }

        private func whole(_ dataPath: [String]) -> Bool {
            switch cut {
            case .complete:
                return true
            case .strings(let paths):
                return !paths.contains { dataPath.starts(with: $0) || $0.starts(with: dataPath) }
            case .unrecorded, .unlocated, .end:
                return false
            }
        }
    }

    private static func members(_ value: OrderedJSON, only allowed: Set<String>) -> Bool {
        guard let members = value.members else { return false }
        let keys = Set(members.map(\.key))
        return keys.count == members.count && keys.isSubset(of: allowed)
    }

    static func read(_ record: ToolDetailRecord) -> ResultAudio? {
        guard record.kind == "tool" else { return nil }
        var parts: [Part] = []
        if let content = Field(record, name: "content", text: record.content),
           let items = content.value.items, items.count <= partLimit {
            parts = items.enumerated().compactMap { index, item in
                guard members(item, only: ["type", "content"]), item["type"]?.string == "content",
                      let block = item["content"] else { return nil }
                return content.part(block, path: [String(index), "content"])
            }
        }

        let result = directResult(record)
        if let result {
            // If ACP tool content and raw MCP output both retained a clip, show the clip once.
            let fromContent = Set(parts.compactMap { part in
                if case .clip(let clip) = part { return clip.data }
                return nil
            })
            let showsUnkeptContent = parts.contains(.unkept)
            for part in result.parts {
                if case .clip(let clip) = part, fromContent.contains(clip.data) { continue }
                if part == .unkept, showsUnkeptContent { continue }
                parts.append(part)
            }
        }
        guard !parts.isEmpty else { return nil }
        let previewIsOnlyAudio = record.result?.trimmingCharacters(in: .whitespacesAndNewlines) == "[ACP audio] " + mimeType
        return ResultAudio(parts: parts, displayedResult: result?.displayedResult ?? (previewIsOnlyAudio ? "" : nil))
    }

    private static func directResult(_ record: ToolDetailRecord) -> ResultAudio? {
        guard let result = Field(record, name: "result", text: record.result),
              members(result.value, only: ["content", "isError", "structuredContent", "_meta"]),
              result.value["isError"]?.bool != nil,
              let items = result.value["content"]?.items, items.count <= partLimit else { return nil }
        var parts: [Part] = []
        var retained: [OrderedJSON] = []
        for (index, item) in items.enumerated() {
            if let part = result.part(item, path: ["content", String(index)]) { parts.append(part) }
            else { retained.append(item) }
        }
        guard !parts.isEmpty else { return nil }

        var displayed = ""
        if !retained.isEmpty || result.value["structuredContent"]?.isEmpty == false {
            let clean = (result.value.members ?? []).map { member in
                member.key == "content" ? OrderedJSON.Member(key: member.key, value: .array(retained)) : member
            }
            PrettyJSON.write(.object(clean), indent: 0, into: &displayed)
        }
        return ResultAudio(parts: parts, displayedResult: displayed)
    }
}

extension ToolDetailRecord {
    var resultAudio: ResultAudio? { ResultAudio.read(self) }
}

extension ActivityTag {
    static let audio = ActivityTag(word: "audio")
}

@MainActor
protocol ResultAudioPlaying: AnyObject {
    var isPlaying: Bool { get }
    func play() -> Bool
    func stop()
}

extension AVAudioPlayer: ResultAudioPlaying {}

/// One player per visible attachment row. It is opened in memory only when Play is pressed.
@MainActor @Observable
final class ResultAudioPlayback {
    private(set) var playing: Int?
    private(set) var failed: Int?

    @ObservationIgnored private let makePlayer: (Data) throws -> any ResultAudioPlaying
    @ObservationIgnored private var player: (any ResultAudioPlaying)?
    @ObservationIgnored private var completion: Task<Void, Never>?

    init(makePlayer: @escaping (Data) throws -> any ResultAudioPlaying = {
        try AVAudioPlayer(data: $0, fileTypeHint: AVFileType.wav.rawValue)
    }) {
        self.makePlayer = makePlayer
    }

    func toggle(_ clip: ResultAudio.Clip, at index: Int) {
        let wasPlaying = playing == index
        stop()
        guard !wasPlaying else { return }
        guard let next = try? makePlayer(clip.data), next.play() else {
            failed = index
            return
        }
        player = next
        playing = index
        completion = Task { [weak self] in
            while !Task.isCancelled, next.isPlaying {
                try? await Task.sleep(for: .milliseconds(150))
            }
            if !Task.isCancelled { self?.stop() }
        }
    }

    func stop() {
        completion?.cancel()
        completion = nil
        player?.stop()
        player = nil
        playing = nil
        failed = nil
    }
}

struct ResultAudioRow: View {
    let audio: ResultAudio
    let metrics: PrettyMetrics
    @State private var playback = ResultAudioPlayback()

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            ForEach(Array(audio.parts.enumerated()), id: \.offset) { index, part in
                switch part {
                case .clip(let clip):
                    HStack(spacing: Space.s) {
                        let playing = playback.playing == index
                        Button {
                            playback.toggle(clip, at: index)
                        } label: {
                            Label(playing ? "Stop" : "Play", systemImage: playing ? "stop.fill" : "play.fill")
                        }
                        .buttonStyle(PrettyFormButtonStyle(metrics: metrics))
                        .accessibilityLabel(playing ? "Stop audio clip \(index + 1)" : "Play audio clip \(index + 1)")
                        Text(verbatim: ResultAudio.mimeType).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                    }
                    if playback.failed == index {
                        ResultEmptyState(sentence: "Commander couldn’t play this audio.", metrics: metrics)
                    }
                case .unkept:
                    ResultEmptyState(sentence: ResultAudio.unavailable, metrics: metrics)
                }
            }
        }
        .onChange(of: audio) { playback.stop() }
        .onDisappear { playback.stop() }
    }
}
