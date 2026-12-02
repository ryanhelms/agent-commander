import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Suggested prompts (spec section H, "ACP prompt_suggestions_update"). The events have the shape
// the service sends: `[ACP prompt_suggestions_update] N items`, with the kind, the count and the
// live source cursor. The suggestions stay in the worker's live source at that cursor.

private func message(_ json: String) throws -> AGUIMessage {
    try AGUIMessage(fields: AGUIValue(json: json))
}

private func prose(_ sequence: Int, _ text: String, role: String = "assistant") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)"}"#)
}

private let epoch = "de4f8789c3904bcc08e12bcb16a88d9f"
private let session = NativeSession(harnessInstance: "claude", sessionID: "s-1")

private func cursor(_ sequence: Int) -> String { "\(epoch).\(sequence)" }

/// The service's message for one suggestions update.
private func event(_ sequence: Int, count: Int? = 2, turn: String? = "op-7", source: String = "live",
                   kind: String = "prompt_suggestions_update", role: String = "system") throws -> AGUIMessage {
    var acp = #""source":"\#(source)","kind":"\#(kind)","cursor":"\#(cursor(sequence))""#
    if let turn { acp += #","turnId":"\#(turn)""# }
    if let count { acp += #","itemCount":\#(count)"# }
    let content = "[ACP \(kind)]" + (count.map { " \($0) items" } ?? "")
    return try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(content)","metadata":{"acp":{\#(acp)}}}"#)
}

/// The provider's update with one suggestion per entry of `prompts`, each a list of blocks.
private func update(_ prompts: [String]) -> String {
    #"{"sessionUpdate":"prompt_suggestions_update","suggestions":[\#(prompts.map { #"{"prompt":\#($0)}"# }.joined(separator: ","))]}"#
}

private func text(_ value: String) -> String { #"[{"type":"text","text":"\#(value)"}]"# }

/// One live source record: the SDK observation with the provider's original notification.
private func record(_ sequence: Int, _ update: String, params: String? = "s-1", turn: String = "op-7",
                    session: String? = "s-1", namesSource: Bool = true) -> String {
    let original = params.map { #"{"sessionId":"\#($0)","update":\#(update)}"# } ?? update
    let data = Data(original.utf8).base64EncodedString()
    let type = params == nil ? "acp.session_update" : "acp.session_update_params"
    let member = params == nil ? "extension" : "sourceRecord"
    var fields = #""cursor":"\#(cursor(sequence))","turnId":"\#(turn)","\#(member)":{"type":"\#(type)","mediaType":"application/json","data":"\#(data)"}"#
    if namesSource { fields += #","sourceCursor":"\#(cursor(sequence))""# }
    if let session { fields += #","session":{"harnessInstance":"claude","sessionId":"\#(session)"}"# }
    return "{\(fields)}"
}

private func sourcePage(_ observations: [String]) throws -> SourcePage {
    try SourcePage(envelope: Data(#"{"observations":[\#(observations.joined(separator: ","))],"nextCursor":""}"#.utf8))
}

private func patch(_ record: String) throws -> PromptSuggestionPatch? {
    try sourcePage([record]).observations.first.flatMap(PromptSuggestionPatch.init(observation:))
}

private func entries(_ messages: [AGUIMessage]) -> [TranscriptEntry] {
    TranscriptEntry.entries(from: messages)
}

/// A live source that answers from `records`, counting reads and pauses. Each read may be held
/// until `release` so a test can order the answers.
private actor Source {
    var records: [String]
    var reads = 0
    var pauses = 0
    var held: [CheckedContinuation<Void, Never>] = []
    var holds = false

    init(_ records: [String]) { self.records = records }

    func set(_ records: [String]) { self.records = records }
    func hold(_ value: Bool) { holds = value }
    func paused() { pauses += 1 }

    func page() async throws -> SourcePage {
        reads += 1
        if holds { await withCheckedContinuation { held.append($0) } }
        return try sourcePage(records)
    }

    func release() {
        let waiting = held
        held = []
        for waiter in waiting { waiter.resume() }
    }

    var waiting: Int { held.count }
}

@MainActor
private func store(_ source: Source) -> PromptSuggestionStore {
    PromptSuggestionStore(read: { _, _, _ in try await source.page() }, pause: { await source.paused() })
}

@Suite struct PromptSuggestionTests {
    @Test func onlyALiveTypedUpdateWithACursorIsMarked() throws {
        func mark(_ message: AGUIMessage) -> PromptSuggestionMark? { entries([message]).first?.origin?.promptSuggestions }
        let marked = try #require(mark(try event(3, count: 2)))
        #expect(marked == PromptSuggestionMark(cursor: cursor(3), turnID: "op-7", count: 2))
        #expect(try mark(event(3, source: "provider")) == nil)
        #expect(try mark(event(3, kind: "available_commands_update")) == nil)
        #expect(try mark(event(3, role: "user")) == nil)
        #expect(try mark(event(3, count: nil)) == nil)
        #expect(try mark(event(3, turn: nil))?.turnID == nil)
    }

    @Test func theRecordOffersEachTextPromptAndSkipsTheRest() throws {
        let read = try #require(try patch(record(4, update([
            text("Run the lease tests"),
            #"[{"type":"text","text":"Show the "},{"type":"text","text":"diff again"}]"#,
            #"[{"type":"resource_link","uri":"file:///a","name":"a"}]"#,
            #"[{"type":"text","text":"Open "},{"type":"resource_link","uri":"file:///b","name":"b"}]"#,
            text("   "),
            "[]",
        ]))))
        #expect(read.prompts == ["Run the lease tests", "Show the diff again"])
        #expect(read.session == session)
        #expect(read.answers(PromptSuggestionMark(cursor: cursor(4), turnID: "op-7", count: 6)))
        #expect(!read.answers(PromptSuggestionMark(cursor: cursor(4), turnID: "op-8", count: 6)))
        #expect(!read.answers(PromptSuggestionMark(cursor: cursor(4), turnID: "op-7", count: 1)))
        #expect(try patch(record(4, update([text("Go")]), params: nil)) == nil)
        #expect(try patch(record(4, update([text("Go")]), namesSource: false)) == nil)
    }

    @Test func aRecordOfAnotherKindOrSessionOffersNothing() throws {
        #expect(try patch(record(4, #"{"sessionUpdate":"available_commands_update","availableCommands":[]}"#)) == nil)
        // The notification names another session than its envelope.
        #expect(try patch(record(4, update([text("Go")]), params: "s-2")) == nil)
        #expect(try patch(record(4, update([text("Go")]), session: nil)) == nil)
        #expect(try patch(record(4, #"{"sessionUpdate":"prompt_suggestions_update"}"#)) == nil)
    }

    @Test func theUpdateStaysInTheSourceEntriesAndOutOfPretty() throws {
        let all = entries([try prose(1, "Done."), try event(2)])
        #expect(TranscriptEntry.displayed(all).allSatisfy { !$0.isPromptSuggestions })
        #expect(all.contains { $0.isPromptSuggestions })
    }

    @Test func onlyTheLatestMarkCountsAndAPromptAfterItSpendsIt() throws {
        let transcript = entries([try event(2), try prose(3, "Working."), try event(4, count: 1)])
        #expect(PromptSuggestions.current(transcript)?.cursor == cursor(4))
        let sent = entries([try event(2), try prose(3, "Run the lease tests", role: "user")])
        #expect(PromptSuggestions.current(sent) == nil)
        let unbound = entries([try event(2), try event(4, count: nil)])
        #expect(PromptSuggestions.current(unbound) == nil)
    }

    @Test func theChipsNeedTheMarksOwnRecordForTheBoundSession() throws {
        let mark = PromptSuggestionMark(cursor: cursor(4), turnID: "op-7", count: 1)
        let own = PromptSuggestionPatch(session: session, cursor: cursor(4), turnID: "op-7", prompts: ["Go"])
        #expect(PromptSuggestions.prompts(for: mark, session: session, isRetired: false, detail: .patch(own)) == ["Go"])
        #expect(PromptSuggestions.prompts(for: mark, session: session, isRetired: true, detail: .patch(own)).isEmpty)
        #expect(PromptSuggestions.prompts(for: mark, session: session, isRetired: false, detail: nil).isEmpty)
        #expect(PromptSuggestions.prompts(for: mark, session: session, isRetired: false, detail: .missing).isEmpty)
        let other = NativeSession(harnessInstance: "claude", sessionID: "s-9")
        #expect(PromptSuggestions.prompts(for: mark, session: other, isRetired: false, detail: .patch(own)).isEmpty)
        let older = PromptSuggestionPatch(session: session, cursor: cursor(2), turnID: "op-7", prompts: ["Old"])
        #expect(PromptSuggestions.prompts(for: mark, session: session, isRetired: false, detail: .patch(older)).isEmpty)
    }

    @Test @MainActor func aNewerUpdateReplacesTheChipsAndZeroClearsThemWithoutARead() async throws {
        let source = Source([record(2, update([text("Old")])), record(4, update([text("New")]))])
        let chips = store(source)
        var messages = [try event(2, count: 1)]
        await chips.load(worker: "w", mark: try #require(PromptSuggestions.current(entries(messages))))
        #expect(chips.prompts(worker: "w", entries: entries(messages), session: session) == ["Old"])

        messages.append(try event(4, count: 1))
        await chips.load(worker: "w", mark: try #require(PromptSuggestions.current(entries(messages))))
        #expect(chips.prompts(worker: "w", entries: entries(messages), session: session) == ["New"])

        let reads = await source.reads
        messages.append(try event(6, count: 0))
        await chips.load(worker: "w", mark: try #require(PromptSuggestions.current(entries(messages))))
        #expect(chips.prompts(worker: "w", entries: entries(messages), session: session).isEmpty)
        #expect(await source.reads == reads)
    }

    @Test @MainActor func aReadThatAnswersAfterANewerMarkChangesNothing() async throws {
        let source = Source([record(2, update([text("Old")])), record(4, update([text("New")]))])
        let chips = store(source)
        let old = PromptSuggestionMark(cursor: cursor(2), turnID: "op-7", count: 1)
        let new = PromptSuggestionMark(cursor: cursor(4), turnID: "op-7", count: 1)
        await source.hold(true)
        let late = Task { await chips.load(worker: "w", mark: old) }
        while await source.waiting == 0 { await Task.yield() }
        await source.hold(false)
        await chips.load(worker: "w", mark: new)
        await source.release()
        await late.value
        #expect(chips.detail(worker: "w", mark: old) == nil)
        let transcript = entries([try event(2, count: 1), try event(4, count: 1)])
        #expect(chips.prompts(worker: "w", entries: transcript, session: session) == ["New"])
        // The older mark is spent: a replay that ends on it offers nothing.
        #expect(chips.isRetired(worker: "w", cursor: cursor(2)))
    }

    @Test @MainActor func aSentMarkStaysSpentThroughAReplayAndALaterOneShows() async throws {
        let source = Source([record(2, update([text("Old")])), record(4, update([text("New")]))])
        let chips = store(source)
        let first = entries([try event(2, count: 1)])
        let mark = try #require(PromptSuggestions.current(first))
        await chips.load(worker: "w", mark: mark)
        chips.retire(worker: "w", mark: mark)
        #expect(chips.prompts(worker: "w", entries: first, session: session).isEmpty)
        // The same transcript read again, as after a reconnect.
        await chips.load(worker: "w", mark: mark)
        #expect(chips.prompts(worker: "w", entries: first, session: session).isEmpty)

        let later = entries([try event(2, count: 1), try event(4, count: 1)])
        await chips.load(worker: "w", mark: try #require(PromptSuggestions.current(later)))
        #expect(chips.prompts(worker: "w", entries: later, session: session) == ["New"])
    }

    @Test @MainActor func aRecordThatArrivesLateIsFoundByTheOneFurtherRead() async throws {
        let source = Source([])
        let mark = PromptSuggestionMark(cursor: cursor(4), turnID: "op-7", count: 1)
        let chips = PromptSuggestionStore(read: { _, _, _ in try await source.page() },
                                          pause: { await source.paused(); await source.set([record(4, update([text("Go")]))]) })
        await chips.load(worker: "w", mark: mark)
        #expect(await source.pauses == 1)
        #expect(chips.detail(worker: "w", mark: mark) == .patch(
            PromptSuggestionPatch(session: session, cursor: cursor(4), turnID: "op-7", prompts: ["Go"])))

        let missing = PromptSuggestionMark(cursor: cursor(9), turnID: "op-7", count: 1)
        await chips.load(worker: "w", mark: missing)
        #expect(chips.detail(worker: "w", mark: missing) == .missing)
    }

    @Test @MainActor func theFocusedComposerListsExactPromptsAndProtectsAnExistingDraft() async throws {
        let first = "Show the exact fixture result"
        let second = "Check one more case"
        let entries = entries([try event(4, count: 2)])
        let source = Source([record(4, update([text(first), text(second)]))])
        let chips = store(source)
        let mark = try #require(PromptSuggestions.current(entries))
        await chips.load(worker: "w", mark: mark)
        let worker = WorkerPresentation(id: "w", shortID: "w", name: "Fixture worker", client: .claude,
                                        host: "localhost", platform: .localMac, location: "project",
                                        locationIsBranch: false, task: "", output: "", error: nil,
                                        state: .idle, isCoordinator: false, lineage: [], control: .held,
                                        request: nil, startedAt: nil, session: session,
                                        details: WorkerConsolePresentation(transcript: entries).details)
        func composer(_ preview: ComposerPreview? = nil) -> some View {
            PrettyComposer(workerName: worker.name, isWorking: false, send: { _ in
                Issue.record("Drawing prompt chips must not send a message")
                return false
            }, suggestionWorker: worker, preview: preview)
            .environment(chips)
            .environment(\.theme, .console)
            .frame(width: 340)
        }
        let empty = try await MultiplayerAX.nodes(of: composer(), width: 340)
        #expect(empty.filter { $0.role == "AXButton" && $0.label == first }.count == 1)
        #expect(empty.filter { $0.role == "AXButton" && $0.label == second }.count == 1)
        let draft = try await MultiplayerAX.nodes(of: composer(ComposerPreview(text: "My draft")), width: 340)
        #expect(!draft.contains { $0.label == first || $0.label == second })
        #expect(draft.contains { $0.value == "My draft" })
        if let path = ProcessInfo.processInfo.environment["PRETTY_SUGGESTION_RENDER_DIR"] {
            let folder = URL(fileURLWithPath: path, isDirectory: true)
            try await ShellRenderTests.write(composer(), "pretty-suggestions", theme: .console, to: folder,
                                            size: CGSize(width: 340, height: 170))
            let many = (1...18).map { "Inspect saved fixture result \($0)" }
            let crowded = VStack {
                PrettySuggestionChips(prompts: many, metrics: PrettyMetrics(.regular), choose: { _ in })
                TextField("Follow-up draft", text: .constant(""))
            }
            .padding().background(Term.background)
            try await ShellRenderTests.write(crowded, "pretty-suggestions-many", theme: .console, to: folder,
                                            size: CGSize(width: 340, height: 165))
        }
    }

    @Test @MainActor func aChangeOfServiceDropsWhatTheLastOneHeld() async throws {
        let source = Source([record(4, update([text("Go")]))])
        let chips = store(source)
        let transcript = entries([try event(4, count: 1)])
        let mark = try #require(PromptSuggestions.current(transcript))
        await chips.load(worker: "w", mark: mark)
        chips.retire(worker: "w", mark: mark)
        chips.serviceChanged()
        #expect(!chips.isRetired(worker: "w", cursor: mark.cursor))
        #expect(chips.detail(worker: "w", mark: mark) == nil)
        #expect(chips.prompts(worker: "w", entries: transcript, session: session).isEmpty)
    }
}
