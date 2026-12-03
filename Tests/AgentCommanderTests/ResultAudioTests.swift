import AVFoundation
import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite struct ResultAudioTests {
    private static func wav(sample: UInt8 = 0) -> Data {
        func number(_ value: Int, _ width: Int) -> [UInt8] {
            (0..<width).map { UInt8(truncatingIfNeeded: value >> ($0 * 8)) }
        }
        let count = 1_600
        var bytes = Array("RIFF".utf8) + number(count + 36, 4) + Array("WAVEfmt ".utf8)
        bytes += number(16, 4) + number(1, 2) + number(1, 2)
        bytes += number(8_000, 4) + number(16_000, 4) + number(2, 2) + number(16, 2)
        bytes += Array("data".utf8) + number(count, 4) + Array(repeating: sample, count: count)
        return Data(bytes)
    }

    private static func part(_ data: Data) -> String {
        #"{"type":"audio","mimeType":"audio/wav","data":"\#(data.base64EncodedString())"}"#
    }

    private static func wrapped(_ block: String) -> String {
        #"[{"type":"content","content":\#(block)}]"#
    }

    private static func record(result: String? = nil, content: String? = nil) -> ToolDetailRecord {
        ToolDetailRecord(key: "tool-1", kind: "tool", result: result, content: content)
    }

    @Test func exactACPContentKeepsBytesAndTagsTheSuccess() throws {
        let wav = Self.wav()
        let clip = try #require(ResultAudio.Clip(wav: wav))
        let content = Self.wrapped(Self.part(wav))
        let record = Self.record(result: "A retained note", content: content)
        let entry = TranscriptEntry(id: record.key, kind: .tool(name: "Read", detail: nil, result: ToolResult(output: "done")))
        var facts = ActivityFacts.none
        facts.record = { $0 == record.key ? record : nil }
        let step = try #require(ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: facts))
        #expect(step.tag == .audio)
        let source = ActivityResultSource(entry: entry, step: step, record: record)
        #expect(source.audio?.parts == [.clip(clip)])
        #expect(source.resultText == "A retained note")
        // Construction proves native decoder compatibility without starting device playback.
        let player = try AVAudioPlayer(data: clip.data, fileTypeHint: AVFileType.wav.rawValue)
        #expect(abs(player.duration - 0.1) < 0.001 && !player.isPlaying)
    }

    @Test func exactMCPContentKeepsTextAndStructuredValuesWithoutEmittingAudioBytes() throws {
        let wav = Self.wav()
        let raw = #"{"isError":false,"content":[{"type":"text","text":"Read back"},\#(Self.part(wav))],"structuredContent":{"mileage":7}}"#
        let record = Self.record(result: raw, content: Self.wrapped(Self.part(wav)))
        let audio = try #require(record.resultAudio)
        let clip = try #require(ResultAudio.Clip(wav: wav))
        #expect(audio.parts == [.clip(clip)])
        let shown = try #require(audio.displayedResult)
        #expect(shown.contains("Read back") && shown.contains("mileage") && !shown.contains(wav.base64EncodedString()))
        #expect(record.result == raw)

        let partial = Self.record(result: #"{"isError":true,"content":[\#(Self.part(wav))]}"#)
        #expect(partial.resultAudio?.displayedResult == "")
        #expect(partial.resultAudio?.parts == audio.parts)
    }

    @Test func rewritingAudioKeepsTheShorteningNoticeForOtherResultFields() throws {
        let wave = Self.wav()
        let raw = #"{"isError":false,"content":[\#(Self.part(wave))],"structuredContent":{"note":\#(AGUIValue.string(PrettyJSON.storedMark).compactText)}}"#
        var record = Self.record(result: raw)
        record.truncated = ["result"]
        record.shortened = ["result": ["/structuredContent/note"]]
        let entry = TranscriptEntry(id: record.key, kind: .tool(name: "Read", detail: nil, result: ToolResult(output: "done")))
        let step = try #require(ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: ActivityFacts(record: { _ in record })))
        let source = ActivityResultSource(entry: entry, step: step, record: record)
        let displayed = ActivityResultView.displayedSource(source)
        let payload = ResultPayload.read(displayed.resultText, cut: displayed.resultCut)
        #expect(source.resultText == raw && source.resultCut == .strings([["structuredContent", "note"]]))
        #expect(displayed.resultText?.contains(wave.base64EncodedString()) == false)
        #expect(payload.notice == .valuesShortened)
        #expect(payload.value?["note"]?.string != nil)
    }

    @Test func absentWrongAndShortenedBytesNeverBecomePlayback() throws {
        let wav = Self.wav()
        let block = Self.part(wav)
        let absent = #"{"type":"audio","mimeType":"audio/wav","uri":"https://example.invalid/sound.wav"}"#
        #expect(Self.record(content: Self.wrapped(absent)).resultAudio?.parts == [.unkept])
        #expect(Self.record(content: Self.wrapped(Self.part(Data("RIFFfakeWAVE".utf8)))).resultAudio?.parts == [.unkept])
        #expect(Self.record(content: Self.wrapped(block.replacingOccurrences(of: "audio/wav", with: "audio/mpeg"))).resultAudio == nil)
        #expect(Self.record(content: Self.wrapped(block.replacingOccurrences(of: #""type":"audio""#, with: #""type":"text","type":"audio""#))).resultAudio == nil)
        #expect(Self.record(result: #"{"text":"audio/wav","data":"\#(wav.base64EncodedString())"}"#).resultAudio == nil)

        var shortened = Self.record(content: Self.wrapped(block))
        shortened.truncated = ["content"]
        shortened.shortened = ["content": ["/0/content/data"]]
        #expect(shortened.resultAudio?.parts == [.unkept])
        shortened.shortened = ["content": ["/1/content/text"]]
        let clip = try #require(ResultAudio.Clip(wav: wav))
        #expect(shortened.resultAudio?.parts == [.clip(clip)])
    }

    @Test func wavHeaderAndSampleBoundsAreVerifiedBeforeTheNativeDecoder() {
        let wave = Self.wav()
        #expect(ResultAudio.Clip(wav: wave) != nil)
        #expect(ResultAudio.Clip(wav: wave.dropLast()) == nil)
        #expect(ResultAudio.Clip(wav: wave + Data([0])) == nil)
        #expect(ResultAudio.Clip(wav: Data(repeating: 0, count: (512 << 10) + 1)) == nil)
        var wrongRate = wave
        wrongRate[24] = 0
        #expect(ResultAudio.Clip(wav: wrongRate) == nil)
        var wrongCodec = wave
        wrongCodec[20] = 6
        #expect(ResultAudio.Clip(wav: wrongCodec) == nil)
        var incompleteFrame = wave
        incompleteFrame[40] = 63
        #expect(ResultAudio.Clip(wav: incompleteFrame) == nil)
    }

    @Test func playbackStartsOnlyOnActivationAndStopsOnSwitchOrClose() throws {
        let first = try #require(ResultAudio.Clip(wav: Self.wav()))
        let second = try #require(ResultAudio.Clip(wav: Self.wav(sample: 1)))
        var requested: [Data] = []
        var players: [FixtureAudioPlayer] = []
        let playback = ResultAudioPlayback { data in
            requested.append(data)
            let player = FixtureAudioPlayer()
            players.append(player)
            return player
        }
        #expect(requested.isEmpty && playback.playing == nil)
        playback.toggle(first, at: 0)
        #expect(requested == [first.data] && playback.playing == 0)
        #expect(players[0].isPlaying)
        playback.toggle(second, at: 1)
        #expect(requested == [first.data, second.data] && playback.playing == 1)
        #expect(!players[0].isPlaying && players[1].isPlaying)
        playback.toggle(second, at: 1)
        #expect(requested.count == 2 && playback.playing == nil && !players[1].isPlaying)
        playback.toggle(first, at: 0)
        playback.stop()
        #expect(playback.playing == nil && players.last?.isPlaying == false)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["PRETTY_AUDIO_TOOL_FIXTURE"] != nil))
    func readsTheExactBytesFromTheRegisteredACPFixture() throws {
        let path = try #require(ProcessInfo.processInfo.environment["PRETTY_AUDIO_TOOL_FIXTURE"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        let record = try JSONDecoder().decode(ToolDetailRecord.self,
                                              from: Data(contentsOf: folder.appendingPathComponent("wav-detail.json")))
        let wav = try Data(contentsOf: folder.appendingPathComponent("fixture.wav"))
        let clip = try #require(ResultAudio.Clip(wav: wav))
        #expect(record.key == "wav-read")
        #expect(record.resultAudio?.parts == [.clip(clip)])
        #expect(record.resultAudio?.displayedResult == "")
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["PRETTY_AUDIO_RENDER_DIR"] != nil))
    func drawsPlayableAndUnkeptResultWithoutPlayback() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["PRETTY_AUDIO_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let raw = #"{"isError":false,"content":[{"type":"text","text":"Recorded sample"},\#(Self.part(Self.wav())),{"type":"audio","mimeType":"audio/wav"}]}"#
        let record = Self.record(result: raw)
        let entry = TranscriptEntry(id: record.key, kind: .tool(name: "Read", detail: nil, result: ToolResult(output: "done")))
        let step = try #require(ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: ActivityFacts(record: { _ in record })))
        let view = ActivityResultView(source: ActivityResultSource(entry: entry, step: step, record: record),
                                      metrics: PrettyMetrics(.regular))
        try await ShellRenderTests.write(view, "pretty-result-audio", theme: .console, to: folder,
                                         size: CGSize(width: 640, height: 360))
    }
}

@MainActor
private final class FixtureAudioPlayer: ResultAudioPlaying {
    private(set) var isPlaying = false

    func play() -> Bool {
        isPlaying = true
        return true
    }

    func stop() { isPlaying = false }
}
