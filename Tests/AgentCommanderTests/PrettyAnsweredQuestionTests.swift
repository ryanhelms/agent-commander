import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

private let capturedChoiceRecord = ProcessInfo.processInfo.environment["AC72_NATIVE_CHOICE_RECORD"]

@MainActor @Suite(.serialized) struct PrettyAnsweredQuestionTests {
    private let worker = "w-fixture"
    private let key = "call_fixture"
    private let tool = "request_user_input"
    private let input = #"{"questions":[{"id":"label","header":"Label","question":"Which label should I select?","options":[{"label":"Cedar"},{"label":"Pine"}]}]}"#
    private let output = #"{"answers":{"label":{"answers":["Pine"]}}}"#

    private func entry(key: String? = nil, name: String? = nil, result: ToolResult? = ToolResult(output: #"{"preview":"Cedar"}"#)) -> TranscriptEntry {
        TranscriptEntry(id: worker + ":" + (key ?? self.key), kind: .tool(name: name ?? tool, detail: "other", result: result))
    }

    private func record(result: String? = nil, input: String? = nil) -> ToolDetailRecord {
        ToolDetailRecord(key: key, kind: "tool", name: tool, input: input ?? self.input, result: result ?? output,
                         endedAt: "2026-12-02T06:30:00.074Z")
    }

    private func read(_ record: ToolDetailRecord?, call: TranscriptEntry? = nil, entries: [TranscriptEntry]? = nil,
                      worker: String? = nil) -> [PrettyAnsweredQuestion]? {
        let call = call ?? entry()
        return PrettyAnsweredQuestion.read(entry: call, in: entries ?? [call], worker: worker ?? self.worker, record: record)
    }

    @Test func readsTheExactOwnerRecordBeyondTheConsolePreview() throws {
        let answers = try #require(read(record()))
        #expect(answers == [.init(id: "label", question: "Which label should I select?", choice: "Pine")])
        #expect(read(nil) == nil)
        #expect(read(record(), worker: "different-worker") == nil)
        #expect(read(record(), call: entry(key: "different-key")) == nil)
        #expect(read(record(), call: entry(name: "AskUserQuestion")) == nil)
        #expect(read(record(), entries: [entry(), entry()]) == nil)
        #expect(read(record(), entries: [entry(key: "different-key")]) == nil)
    }

    @Test func onlyCompleteSuccessfulRecordsNameAnAnswer() {
        for error in ["Tool declined", "Tool cancelled", "Tool interrupted", "Something else failed"] {
            #expect(read(record(), call: entry(result: ToolResult(output: output, error: error))) == nil)
        }
        #expect(read(record(), call: entry(result: nil)) == nil)
        var incomplete = record(result: #"{"answers":{"label":{"answers":["Pine"]}}"#)
        #expect(read(incomplete) == nil)
        incomplete = record()
        incomplete.truncated = ["input"]
        #expect(read(incomplete) == nil)
        incomplete.truncated = nil
        incomplete.shortened = ["result": ["/answers/label/answers/0"]]
        #expect(read(incomplete) == nil)
        incomplete.shortened = nil
        incomplete.endedAt = nil
        #expect(read(incomplete) == nil)
    }

    @Test func anAnswerNamesOneAdvertisedLabelAndOneExactQuestion() {
        let invalidOutputs = [
            #"{"answers":{"label":{"answers":["plain free text"]}}}"#,
            #"{"answers":{"label":{"answers":["pine"]}}}"#,
            #"{"answers":{"label":{"answers":["Pine","Cedar"]}}}"#,
            #"{"answers":{"different":{"answers":["Pine"]}}}"#,
            #"{"answers":{"label":{"answers":["Pine"],"rejected":true}}}"#,
            #"{"answers":{"label":{"answers":["Pine"]},"label":{"answers":["Cedar"]}}}"#,
            #"{"answers":{"label":{"answers":["Pine"]}},"error":"rejected"}"#,
        ]
        for result in invalidOutputs { #expect(read(record(result: result)) == nil) }
        let duplicateOptions = input.replacingOccurrences(of: "Cedar", with: "Pine")
        #expect(read(record(input: duplicateOptions)) == nil)
        let duplicateIDs = #"{"questions":[{"id":"label","question":"First","options":[{"label":"Pine"}]},{"id":"label","question":"Second","options":[{"label":"Pine"}]}]}"#
        let twoAnswers = #"{"answers":{"label":{"answers":["Pine"]},"other":{"answers":["Pine"]}}}"#
        #expect(read(record(result: twoAnswers, input: duplicateIDs)) == nil)
    }

    @Test func openedResultShowsTheExactChoiceAndKeepsSource() async throws {
        let call = entry()
        let record = record()
        let answers = try #require(read(record))
        let step = ActivityStep(id: call.id, entries: [call], state: .done, sentence: ActivitySentence("Asked a question"))
        let source = ActivityResultSource(entry: call, step: step, record: record)
        let result = ActivityResultView(source: source, metrics: PrettyMetrics(.regular), answeredQuestions: answers)
            .frame(width: 720)
        let nodes = try await MultiplayerAX.nodes(of: result, width: 720)
        let text = nodes.map { $0.label + " " + $0.value }.joined(separator: "\n")
        #expect(text.contains("Asked:") && text.contains("You chose: Pine"), "\(text)")
        #expect(!text.contains("Cedar") && nodes.contains { $0.label == "Source" })
    }

    @Test func questionAndChoiceMaskSecretsBeforeDisplay() {
        let fixture = "sk-synthetic-answered-choice-123"
        #expect(PrettyAnsweredQuestion.display(fixture, hidesSecrets: true) == SecretValues.hidden(fixture))
        #expect(!PrettyAnsweredQuestion.display("Choose \(fixture)", hidesSecrets: true).contains(fixture))
        #expect(PrettyAnsweredQuestion.display(fixture, hidesSecrets: false) == fixture)
    }

    @Test(.enabled(if: capturedChoiceRecord != nil))
    func actualOwnerServiceProjectionAndDetailShowPine() async throws {
        let path = URL(fileURLWithPath: try #require(capturedChoiceRecord))
        let record = try JSONDecoder().decode(ToolDetailRecord.self, from: Data(contentsOf: path))
        let frames = try String(contentsOf: path.deletingLastPathComponent().appendingPathComponent("events.sse"), encoding: .utf8)
        var projection = AGUIWorkspaceReducer()
        for line in frames.split(separator: "\n") where line.hasPrefix("data:") {
            try projection.apply(frame: String(line.dropFirst("data:".count)))
        }

        let owner = try #require(projection.runs.flatMap { $0.workers ?? [] }.first { candidate in
            candidate.messages?.contains { message in
                message.toolCalls?.contains { $0.id == candidate.id + ":" + record.key } == true
            } == true
        })
        let entries = TranscriptEntry.entries(from: owner.messages ?? [])
        let call = try #require(entries.first { $0.detailKey == owner.id + ":" + record.key })
        guard case .tool("request_user_input", let preview, let result) = call.kind else {
            Issue.record("The actual worker did not project the native question call.")
            return
        }
        #expect(preview == "other" && ToolStatus(result: result) == .done)
        let answers = try #require(PrettyAnsweredQuestion.read(entry: call, in: entries, worker: owner.id, record: record))
        #expect(answers.map(\.choice) == ["Pine"])

        if let render = ProcessInfo.processInfo.environment["AC72_NATIVE_CHOICE_RENDER_DIR"] {
            let folder = URL(fileURLWithPath: render, isDirectory: true)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            _ = NSApplication.shared
            let step = ActivityStep(id: call.id, entries: [call], state: .done, sentence: ActivitySentence("Asked a question"))
            let source = ActivityResultSource(entry: call, step: step, record: record)
            let result = ActivityResultView(source: source, metrics: PrettyMetrics(.regular), answeredQuestions: answers)
                .padding(20).background(Palette.panel)
            try await ShellRenderTests.write(result, "answered-codex-choice", theme: .console, to: folder,
                                             size: CGSize(width: 720, height: 220))
        }
    }
}
