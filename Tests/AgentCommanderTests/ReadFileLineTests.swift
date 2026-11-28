import Foundation
import Testing
@testable import AgentCommander

/// Issue #234: a file a read tool returned is literal text. The Text file renderer draws one
/// line of the well per line of the result, with its characters as written. The only wrapper it
/// takes off is the numbering of Claude Code's `Read`, whose result always carries it. A code
/// fence, JSON, or digits and a tab in any other text are the file's own and stay.
@Suite struct ReadFileLineTests {
    /// A file whose lines look like Markdown, escapes and markup, with hard whitespace.
    static let file = [
        "# Not a heading",
        "",
        "\tindented with a tab",
        "    four spaces, then  two  inside",
        "* not a bullet **not bold** _not slanted_",
        "`not code` and ``` three backticks inside a line",
        "| not | a | table |",
        "<b>not markup</b> &amp; <!-- kept --> <?xml version=\"1.0\"?> <a href='x'/> ]]>",
        #"C:\path\to\file and a literal \n and \t and \\ and \u{41}"#,
        "",
        "",
        "trailing spaces   ",
        "form\u{0C}feed and line\u{2028}separator stay in one line",
        "[link](https://example.com) ![image](x.png)",
        "1. not a list",
        "> not a quote",
    ]

    static var text: String { file.joined(separator: "\n") + "\n" }

    /// The file as Claude Code's `Read` returns it: each line after its number and an arrow.
    static var numbered: String {
        file.enumerated().map { String(format: "%6d", $0.offset + 1) + "→" + $0.element }.joined(separator: "\n")
    }

    static func shape(_ tool: String, _ result: String) -> ResultShape {
        ResultShape.select(tool: tool, payload: .read(result), resultText: result, failed: false).shape
    }

    // MARK: Literal text

    @Test func everyLineOfTheFileIsDrawnAsWritten() {
        for (name, result) in [("line feeds", Self.text), ("no final line feed", Self.file.joined(separator: "\n")),
                               ("CRLF", Self.file.joined(separator: "\r\n") + "\r\n")] {
            for tool in ["Read", "read", "read_file", "view"] {
                let lines = ResultWell.fileLines(result, tool: tool)
                #expect(lines.map(\.text) == Self.file, "\(name) \(tool)")
                #expect(lines.allSatisfy { $0.number == nil }, "\(name) \(tool)")
                #expect(Self.shape(tool, result) == .textFile, "\(name) \(tool)")
            }
        }
    }

    @Test func blankLinesAndTheFinalLineFeedAreCountedAsTheFileHasThem() {
        // The final line feed ends the last line. Every other blank line is a line.
        #expect(ResultWell.fileLines("a\n").map(\.text) == ["a"])
        #expect(ResultWell.fileLines("a").map(\.text) == ["a"])
        #expect(ResultWell.fileLines("a\n\n\n").map(\.text) == ["a", "", ""])
        #expect(ResultWell.fileLines("\n\na\n").map(\.text) == ["", "", "a"])
        #expect(ResultWell.fileLines("  \n\t\n").map(\.text) == ["  ", "\t"])
        #expect(ResultWell.fileLines("").isEmpty)
        // Terminal output keeps its own rows.
        #expect(ResultWell.plain("a\n\nb\n\n").map(\.text) == ["a", "", "b"])
    }

    // MARK: The one wrapper: Read's numbering

    @Test func readsNumberingGoesToTheGutterAndTheLinesStayExact() {
        let lines = ResultWell.fileLines(Self.numbered, tool: "Read")
        #expect(lines.map(\.text) == Self.file)
        #expect(lines.map(\.number) == (1...Self.file.count).map { String($0) })
        // Tabs as the separator, starting at a later line.
        let later = ResultWell.fileLines("41\t\tx\n42\t\n43\t  y", tool: "Read")
        #expect(later == [ResultWell.Line(number: "41", text: "\tx"), ResultWell.Line(number: "42", text: ""),
                          ResultWell.Line(number: "43", text: "  y")])
        // Read numbers a file's own leading digits too, so only its own numbering comes off.
        #expect(ResultWell.fileLines("1\t1\ta\n2\t2\tb", tool: "Read").map(\.text) == ["1\ta", "2\tb"])
    }

    @Test func onlyReadsExactNameCarriesTheNumberingContract() {
        // A file of sequential digits and tabs from any other read tool is the file's own text.
        let table = "1\talpha\n2\tbravo\n3\tcharlie\n"
        for tool in ["read", "READ", "read_file", "view", "NotebookRead", "mcp__x__Read", ""] {
            let lines = ResultWell.fileLines(table, tool: tool)
            #expect(lines == [ResultWell.Line(text: "1\talpha"), ResultWell.Line(text: "2\tbravo"), ResultWell.Line(text: "3\tcharlie")],
                    "\(tool)")
        }
        #expect(ResultWell.fileLines(Self.numbered, tool: "view").map(\.text) == Self.numbered.split(separator: "\n").map(String.init))
    }

    @Test func textThatBreaksTheNumberingAnywhereIsDrawnWhole() {
        for text in [
            "10\tten\n20\ttwenty",                    // not counting up by one
            "1\ta\n1\tb",                             // a repeat
            "2\ta\n1\tb",                             // counting down
            "1\ta\nplain\n3\tc",                      // a row with no number
            "1\ta\n2 b",                              // no separator
            "1\ta\n2\tb\n[Output shortened]",         // cut text: the end is not known
            "1\ta\n2\tb\n\n<system-reminder>x</system-reminder>",
            "plain",
            "",
        ] {
            #expect(ResultWell.numbered(text) == nil, "\(text)")
            #expect(ResultWell.fileLines(text, tool: "Read").allSatisfy { $0.number == nil }, "\(text)")
        }
        // Whole: the first column is still there.
        #expect(ResultWell.fileLines("10\tten\n20\ttwenty", tool: "Read").map(\.text) == ["10\tten", "20\ttwenty"])
        // A line separator inside a numbered line does not end it.
        #expect(ResultWell.numbered("1\ta\u{2028}b\n2\tc")?.map(\.text) == ["a\u{2028}b", "c"])
    }

    @Test func theLargestNumberAndLargerOnesNeverTrap() {
        let most = String(Int.max)
        // A row after the largest number cannot count up: the text is not numbering.
        for next in [most, "1", "0", String(Int.max - 1), "9223372036854775808", "99999999999999999999999999"] {
            #expect(ResultWell.numbered(most + "\ta\n" + next + "\tb") == nil, "\(next)")
        }
        // Up to the largest number is still counting.
        #expect(ResultWell.numbered(String(Int.max - 1) + "\ta\n" + most + "\tb")?.map(\.number) == [String(Int.max - 1), most])
        #expect(ResultWell.numbered(most + "\tonly")?.map(\.text) == ["only"])
        // A number too large to hold is not a line number, alone or first.
        #expect(ResultWell.numbered("9223372036854775808\ta") == nil)
        #expect(ResultWell.fileLines("9223372036854775808\ta\n9223372036854775809\tb", tool: "Read").map(\.text)
                == ["9223372036854775808\ta", "9223372036854775809\tb"])
    }

    // MARK: Nothing else is taken for a wrapper

    @Test func aFileThatIsOneCodeFenceKeepsItsFenceLines() {
        for text in ["```\nlet x = 1\n```", "```\nlet x = 1\n```\n", "```swift\nlet x = 1\n```", "````\n```\ninner\n```\n````"] {
            let expected = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init).filter { !$0.isEmpty }
            for tool in ["Read", "read_file"] {
                #expect(ResultWell.fileLines(text, tool: tool).map(\.text) == expected, "\(text) \(tool)")
                #expect(Self.shape(tool, text) == .textFile, "\(text) \(tool)")
            }
        }
        // A fence that holds numbered rows is still the file's text: the fence rows have no number.
        #expect(ResultWell.fileLines("```\n1\ta\n2\tb\n```", tool: "Read").map(\.text) == ["```", "1\ta", "2\tb", "```"])
    }

    /// The shapes Pretty already reads from a result's own form are chosen exactly as before.
    @Test func typedStructuredAndImageResultsKeepTheirRenderers() {
        // A JSON file's text, bare, is read as the data it is, as any JSON result is.
        let object = #"{"name":"demo","private":true,"scripts":{"test":"swift test"},"files":["a","b"]}"#
        #expect(Self.shape("Read", object) == .generic)
        #expect(Self.shape("Read", "{\n  \"name\": \"demo\",\n  \"scripts\": {\"test\": \"x\"},\n  \"files\": [\"a\"]\n}\n") == .generic)
        // MCP text parts are unwrapped by the payload step, and only there.
        #expect(Self.shape("Read", #"[{"type":"text","text":"plain words"}]"#) == .text)
        #expect(Self.shape("Read", #"{"content":[{"type":"text","text":"{\"total\":2,\"next\":null,\"a\":{\"b\":1},\"c\":[1]}"}]}"#) == .generic)
        #expect(Self.shape("mcp__x__unknown", #"[{"type":"text","text":"plain words"}]"#) == .text)
        // An image result is not text: its record still reads as an image.
        let image = #"[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]"#
        #expect(Self.shape("Read", image) != .textFile)
        // Text that only starts like JSON is a file.
        #expect(Self.shape("Read", "[package]\nname = \"demo\"\n") == .textFile)
        #expect(ResultWell.fileLines("[package]\nname = \"demo\"\n", tool: "Read").map(\.text) == ["[package]", "name = \"demo\""])
        // Other tools, an empty file and a failed read are unchanged.
        #expect(Self.shape("Bash", "```\nok\n```") == .terminal)
        #expect(Self.shape("Read", "") == .empty("The file is empty."))
        #expect(ResultShape.select(tool: "Read", payload: .read("Tool failed.\n```\nFile does not exist.\n```"),
                                   resultText: "Tool failed.\n```\nFile does not exist.\n```", failed: true).shape == .failure)
    }

    /// The console's text and the stored record of one Read: Source keeps each exactly as sent.
    @Test func sourceKeepsTheResultExactlyAsSentFromTheConsoleAndTheRecord() throws {
        var wire = Wire()
        wire.call("Read", detail: "/repo/notes.md", result: Self.numbered)
        let entry = wire.entries[0]

        let live = try #require(ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: ActivityFacts(record: { _ in nil })))
        let fromConsole = ActivityResultSource(entry: entry, step: live, record: nil)
        #expect(fromConsole.resultText == Self.numbered)
        #expect(ResultWell.fileLines(fromConsole.resultText ?? "", tool: fromConsole.name).map(\.text) == Self.file)

        // The stored record holds the text as the provider sent it; it is what an opened line reads.
        let stored = Self.numbered + "\n"
        let record = ToolDetailRecord(key: "call-w:1", kind: "tool", name: "Read", input: #"{"file_path":"/repo/notes.md"}"#, result: stored)
        let step = try #require(ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: ActivityFacts(record: { _ in record })))
        let fromRecord = ActivityResultSource(entry: entry, step: step, record: record)
        #expect(fromRecord.resultText == stored)
        #expect(ResultWell.fileLines(fromRecord.resultText ?? "", tool: fromRecord.name).map(\.text) == Self.file)
        // The lines drawn, joined, are the file's own bytes once the numbering is off.
        #expect(ResultWell.fileLines(stored, tool: "Read").map(\.text).joined(separator: "\n") + "\n" == Self.text)
    }
}
