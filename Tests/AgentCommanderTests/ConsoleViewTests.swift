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
}
