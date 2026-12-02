import Testing
@testable import AgentCommander

@Suite @MainActor struct ConsoleViewTests {
    @Test func prettyIsTheOnlyRegisteredView() {
        #expect(ConsoleViews.registered.map(\.id) == ["pretty"])
        #expect(ConsoleViews.current.id == "pretty")
        #expect(ConsoleViews.current.title == "Pretty")
    }

    @Test func blankStructuredRecordsShowAnEmptyStatementEvenWithRawOutput() throws {
        let blank = try AGUIMessage(fields: ["id": "w-1:1", "role": "assistant", "content": " \n "])
        let input = ConsoleViewInput(consoleID: "w-1", name: "Reader",
                                     entries: TranscriptEntry.entries(from: [blank]),
                                     rawOutput: "Earlier terminal output", density: .regular)

        let statement = try #require(ConsoleEmptyStatement.resolve(for: input, repliedBeforeFirstEvent: false))
        #expect(statement.title == "Nothing readable yet")
        #expect(statement.detail == "Reader has sent only empty records. Inspect the source to see them.")
    }

    @Test func unstructuredOutputAndEarlyFormRepliesRemainReadable() {
        var input = ConsoleViewInput(consoleID: "w-1", name: "Reader", entries: [], density: .pip)
        #expect(ConsoleEmptyStatement.resolve(for: input, repliedBeforeFirstEvent: false)?.title == "Waiting for first output")
        #expect(ConsoleEmptyStatement.resolve(for: input, repliedBeforeFirstEvent: true) == nil)

        input.rawOutput = "Terminal output"
        #expect(ConsoleEmptyStatement.resolve(for: input, repliedBeforeFirstEvent: false) == nil)
    }

    @Test func aRetainedStopReasonFillsOnlyAnEmptyStoppedACPConsole() throws {
        let cancelled = ToolDetailSummary(key: "turn-end-original", kind: "turn_end", sequence: 16,
                                          revision: 1, stopReason: "cancelled")
        let summaries = [cancelled]
        var input = ConsoleViewInput(consoleID: "w-1", name: "Reader", entries: [], density: .regular)
        #expect(PrettyConsole.retainedStop(for: input, summaries: summaries) == nil)

        input.stoppedACP = true
        #expect(PrettyConsole.retainedStop(for: input, summaries: summaries)?.spoken == "This turn was cancelled")
        input.showsRecent = true
        #expect(PrettyConsole.retainedStop(for: input, summaries: summaries) == nil)
        input.showsRecent = false
        input.rawOutput = "Retained terminal output"
        #expect(PrettyConsole.retainedStop(for: input, summaries: summaries) == nil)

        let event = try AGUIMessage(fields: ["id": "w-1:16", "role": "assistant", "content": "Before stopping"])
        let restored = ConsoleViewInput(consoleID: "w-1", name: "Reader",
                                        entries: TranscriptEntry.entries(from: [event]), density: .regular,
                                        stoppedACP: true)
        #expect(PrettyConsole.retainedStop(for: restored, summaries: summaries) == nil)
    }
}
