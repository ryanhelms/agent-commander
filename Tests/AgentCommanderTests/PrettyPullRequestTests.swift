import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

private let replayedPullRequestRecord = ProcessInfo.processInfo.environment["AC72_PR_DELIVERABLE_RECORD"]

@MainActor @Suite(.serialized) struct PrettyPullRequestTests {
    private let worker = "w-fixture"
    private let key = "mcp-codom-pr-fixture"
    private let tool = "mcp.github.create_pull_request"
    private let address = "https://github.com/fixture-org/fixture-repo/pull/42"
    private let input = #"{"server":"github","tool":"create_pull_request","arguments":{"owner":"fixture-org","repo":"fixture-repo","title":"Fixture only","head":"example","base":"develop"}}"#

    // The GitHub MCP mutation result and compatibility text, inside stock ACP's retained result.
    private func output(structuredURL: String? = nil, legacyURL: String? = nil) -> String {
        #"{"result":{"content":[{"type":"text","text":"{\"id\":\"5943508241\",\"url\":\"\#(legacyURL ?? address)\"}"}],"structuredContent":{"pull_request":{"id":"5943508241","html_url":"\#(structuredURL ?? address)"}},"_meta":null},"error":null}"#
    }

    private func entry(id: String? = nil, name: String? = nil, result: ToolResult? = ToolResult(output: "Preview")) -> TranscriptEntry {
        TranscriptEntry(id: id ?? worker + ":" + key, kind: .tool(name: name ?? tool, detail: "other", result: result))
    }

    private func record(result: String? = nil, input: String? = nil) -> ToolDetailRecord {
        ToolDetailRecord(key: key, kind: "tool", name: tool, input: input ?? self.input, result: result ?? output(),
                         endedAt: "2026-12-02T07:41:01.652Z")
    }

    private func read(_ record: ToolDetailRecord?, call: TranscriptEntry? = nil, entries: [TranscriptEntry]? = nil,
                      worker: String? = nil) -> PrettyPullRequest? {
        let call = call ?? entry()
        return PrettyPullRequest.read(entry: call, in: entries ?? [call], worker: worker ?? self.worker, record: record)
    }

    @Test func completedCreateUsesTheURLNumberAndExactOwnerRecord() throws {
        let pr = try #require(read(record()))
        #expect(pr.number == 42)
        #expect(pr.repository == "fixture-org/fixture-repo")
        #expect(pr.url.absoluteString == address)
        #expect(read(nil) == nil)
        #expect(read(record(), worker: "w-other") == nil)
        #expect(read(record(), call: entry(id: key)) == nil)
        #expect(read(record(), call: entry(id: worker + ":different")) == nil)
        #expect(read(record(), entries: [entry(), entry()]) == nil)
        #expect(read(record(), call: entry(result: nil)) == nil)
        #expect(read(record(), call: entry(result: ToolResult(output: "Preview", error: "cancelled"))) == nil)
        for name in ["create_pull_request", "mcp__github__create_pull_request", "mcp.other.create_pull_request", "Bash"] {
            #expect(read(record(), call: entry(name: name, result: ToolResult(output: address))) == nil)
        }
        var unfinished = record()
        unfinished.endedAt = nil
        #expect(read(unfinished) == nil)
        var renamed = record()
        renamed.name = "mcp.github.update_pull_request"
        #expect(read(renamed) == nil)
    }

    @Test func incompleteAndConflictingMutationReferencesHaveNoCard() {
        let unsubmitted = #"{"result":{"content":[{"type":"text","text":"Waiting for submission"}],"structuredContent":{"status":"awaiting_user_submission","reason":"auth"}},"error":null}"#
        #expect(read(record(result: unsubmitted)) == nil)
        #expect(read(record(result: "Opened \(address)")) == nil)
        #expect(read(record(result: output(legacyURL: address.replacingOccurrences(of: "42", with: "7")))) == nil)
        let differentID = output().replacingOccurrences(of: #"id\":\"5943508241"#, with: #"id\":\"1"#)
        #expect(read(record(result: differentID)) == nil)
        let duplicate = output().replacingOccurrences(of: #""html_url":"#, with: #""id":"5943508241","html_url":"#)
        #expect(read(record(result: duplicate)) == nil)
        let mcpError = output().replacingOccurrences(of: #""_meta":null"#, with: #""isError":true"#)
        #expect(read(record(result: mcpError)) == nil)
        let acpError = output().replacingOccurrences(of: #""error":null"#, with: #""error":"cancelled""#)
        #expect(read(record(result: acpError)) == nil)
        #expect(read(record(input: input.replacingOccurrences(of: "fixture-repo", with: "other-repo"))) == nil)
        var truncated = record()
        truncated.truncated = ["result"]
        #expect(read(truncated) == nil)
        truncated.truncated = nil
        truncated.shortened = ["input": ["/arguments/title"]]
        #expect(read(truncated) == nil)
    }

    @Test func canonicalGitHubPullRequestURLIsRequired() {
        for candidate in [
            address + "?open=1", address + "#view", address + "/", address + ".",
            "https://github.com.evil.test/fixture-org/fixture-repo/pull/42",
            "https://github.com@evil.test/fixture-org/fixture-repo/pull/42",
            "https://github.com:443/fixture-org/fixture-repo/pull/42",
            "http://github.com/fixture-org/fixture-repo/pull/42",
            "https://github.com/%66ixture-org/fixture-repo/pull/42",
            "https://github.com/fixture-org/fixture-repo/issues/42",
            "https://github.com/fixture-org/fixture-repo/pull/042",
        ] {
            #expect(read(record(result: output(structuredURL: candidate, legacyURL: candidate))) == nil, "\(candidate)")
        }
    }

    private func console(_ entries: [TranscriptEntry], worker: String, record: ToolDetailRecord?,
                         disclosures: ConsoleDisclosureStore = ConsoleDisclosureStore()) -> some View {
        let store = ToolDetailStore(summaries: [:], records: [worker: record.map { [$0] } ?? []])
        return PrettyConsoleView(consoleID: worker, entries: entries, rawOutput: "", density: .regular)
            .environment(store).environment(disclosures)
            .frame(width: 720, height: 360)
    }

    @Test func finishSentenceAndCardExposeTheNativeActionsWithoutOpeningTheURL() async throws {
        let call = entry()
        let disclosures = ConsoleDisclosureStore()
        let view = console([call], worker: worker, record: record(), disclosures: disclosures)
        let nodes = try await MultiplayerAX.nodes(of: view, width: 720)
        #expect(nodes.contains { $0.role == "AXButton" && $0.label.hasPrefix("Opened pull request #42") && $0.value == "Collapsed" })
        #expect(nodes.contains { $0.role == "AXButton" && $0.label == "Open fixture-org/fixture-repo #42" })
        #expect(nodes.contains { $0.label == "Pull request" || $0.value == "Pull request" })
        #expect(!nodes.contains { $0.label.contains("5943508241") || $0.value.contains("5943508241") })

        disclosures.toggleTool(console: worker, entry: call.id)
        let expanded = try await MultiplayerAX.nodes(of: view, width: 720)
        #expect(expanded.contains { $0.label == "Source" }, "\(expanded)")
        #expect(expanded.contains { $0.label == "Open fixture-org/fixture-repo #42" })

        let unavailable = try await MultiplayerAX.nodes(of: console([call], worker: worker, record: nil), width: 720)
        #expect(unavailable.contains { $0.label.contains(tool) }, "\(unavailable)")
        #expect(!unavailable.contains { $0.label.contains("Opened pull request") || $0.label == "Open fixture-org/fixture-repo #42" })
    }

    @Test(.enabled(if: replayedPullRequestRecord != nil))
    func replayReadsTheRetainedWorkerToolAndRendersItsExactDeliverable() async throws {
        let path = URL(fileURLWithPath: try #require(replayedPullRequestRecord))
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
        let pr = try #require(read(record, call: call, entries: entries, worker: owner.id))
        #expect(pr.number == 42 && pr.url.absoluteString == address)
        let view = console(entries, worker: owner.id, record: record)
        let nodes = try await MultiplayerAX.nodes(of: view, width: 720)
        #expect(nodes.contains { $0.role == "AXButton" && $0.label == "Open fixture-org/fixture-repo #42" })

        if let render = ProcessInfo.processInfo.environment["AC72_PR_DELIVERABLE_RENDER_DIR"] {
            let folder = URL(fileURLWithPath: render, isDirectory: true)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try await ShellRenderTests.write(view.background(Palette.panel), "pretty-created-pull-request", theme: .console,
                                             to: folder, size: CGSize(width: 720, height: 360))
        }
    }
}
