import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

/// A headless picture of both states, for comparing with the user's screenshot. Skipped unless
/// PRETTY_RENDER_DIR names a folder, as `PrettyRenderTests` is:
///
///     PRETTY_RENDER_DIR=/tmp/pretty swift test --filter PrettySourceFidelityRender
@MainActor @Suite struct PrettySourceFidelityRenderTests {
    @Test(.enabled(if: prettyRenderDirectory != nil)) func drawsAMultilineReplyAndAnOpenedFileRead() async throws {
        let folder = URL(fileURLWithPath: try #require(prettyRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        var wire = Wire()
        wire.user("Print the scroll lines, then read notes.md.")
        wire.say((1...12).map { String(format: "SCROLL-QA-%03d", $0) }.joined(separator: "\n")
                 + "\n\nResult:\n    gate 1 = **Ready**\n    gate 2 = `Yes`\n\n- one item\n  on two lines\n- [a link](https://example.com)")
        wire.call("Read", detail: "/repo/notes.md", result: ReadFileLineTests.numbered)
        wire.say("The file has \(ReadFileLineTests.file.count) lines.")
        let entries = wire.entries
        let size = CGSize(width: 800, height: 1100)
        let view = PrettyRenderTests.console(entries, density: .regular, coordinator: false,
                                             open: PrettyRenderTests.kitchenOpenIDs(entries, ToolDetailStore()), size: size)
        try await ShellRenderTests.write(view, "pretty-source-lines", theme: .console, to: folder, size: size)
    }
}

/// Issue #234: Pretty keeps the lines of its source. An agent's reply is Markdown and keeps each
/// source line on a line of its own; a file a tool read is literal text and keeps every
/// character. Neither changes the text Source shows or Copy takes.
@Suite struct PrettyMarkdownLineTests {
    /// The text of each prose block, in order.
    static func texts(_ source: String) -> [String] {
        PrettyMarkdown.parse(source).compactMap {
            if case .text(let text, _) = $0.content { String(text.characters) } else { nil }
        }
    }

    static func intents(_ text: AttributedString, of word: String) -> InlinePresentationIntent? {
        guard let range = text.range(of: word) else { return nil }
        return text[range].runs.first?.inlinePresentationIntent
    }

    // MARK: The reported shape

    /// The user's screenshot: 150 lines an agent printed one under another were drawn as one
    /// paragraph, each line end read as a space.
    @Test func aReplyOfSeparateLinesKeepsOneLinePerSourceLine() {
        let lines = (1...150).map { String(format: "SCROLL-QA-%03d", $0) }
        let blocks = PrettyMarkdown.parse(lines.joined(separator: "\n"))
        #expect(blocks.count == 1)
        let text = Self.texts(lines.joined(separator: "\n"))[0]
        #expect(text == lines.joined(separator: "\n"))
        #expect(text.split(separator: "\n").count == 150)
        #expect(!text.contains("SCROLL-QA-001 SCROLL-QA-002"))
    }

    @Test func aLineEndInsideAParagraphIsALineBreakWhateverEndsTheLine() {
        #expect(Self.texts("one two\nthree\nfour") == ["one two\nthree\nfour"])
        #expect(Self.texts("first\r\nsecond\r\nthird") == ["first\nsecond\nthird"])
        // A blank line still ends the paragraph: two blocks, each with its own lines.
        #expect(Self.texts("a\nb\n\nc\nd") == ["a\nb", "c\nd"])
        // One line is unchanged, and so is a reply with no line end in it.
        #expect(Self.texts("only one line") == ["only one line"])
    }

    // MARK: Hard whitespace

    @Test func spacesAndTabsInsideALineAreKept() {
        #expect(Self.texts("name      value\ntab\there\nend") == ["name      value\ntab\there\nend"])
    }

    @Test func aHardBreakIsStillOneLineBreak() {
        // Two trailing spaces and a trailing backslash are Markdown's own line breaks.
        #expect(Self.texts("hard  \nnext\\\nlast\nsoft") == ["hard\nnext\nlast\nsoft"])
    }

    @Test func aLaterLineKeepsItsIndentationBeyondTheFirstLine() {
        #expect(Self.texts("Result:\n    a = 1\n    b = 2\ndone") == ["Result:\n    a = 1\n    b = 2\ndone"])
        // Measured from the paragraph's first line, so an evenly indented paragraph gains none.
        #expect(Self.texts("  even\n  even\n    more") == ["even\neven\n  more"])
        #expect(Self.texts("top\n\tunder a tab") == ["top\n\tunder a tab"])
        // In the second paragraph the lines are read from that paragraph's own source lines.
        #expect(Self.texts("a\n\nKey:\n  x\n  y") == ["a", "Key:\n  x\n  y"])
    }

    // MARK: Markdown is still Markdown

    @Test func emphasisCodeAndLinksReadAsBeforeAcrossLines() throws {
        let source = "a **bold\nacross** and *slanted*\nwith `code  x` and [a link](https://example.com/p)\nlast \\*literal\\* &amp; done"
        let blocks = PrettyMarkdown.parse(source)
        guard blocks.count == 1, case .text(let text, let heading) = blocks[0].content else {
            Issue.record("expected one paragraph")
            return
        }
        #expect(heading == nil)
        #expect(String(text.characters) == "a bold\nacross and slanted\nwith code  x and a link\nlast *literal* & done")
        // Emphasis runs over the line break: both halves are strong.
        #expect(Self.intents(text, of: "bold") == .stronglyEmphasized)
        #expect(Self.intents(text, of: "across") == .stronglyEmphasized)
        #expect(Self.intents(text, of: "slanted") == .emphasized)
        #expect(Self.intents(text, of: "code  x") == .code)
        #expect(Self.intents(text, of: "last") == nil)
        let link = try #require(text.range(of: "a link"))
        #expect(text[link].runs.first?.link == URL(string: "https://example.com/p"))
        // The break itself carries no soft-break mark and no stray emphasis outside the strong run.
        for run in text.runs where String(text[run.range].characters).contains("\n") {
            #expect(run.inlinePresentationIntent?.contains(.softBreak) != true)
        }
    }

    @Test func headingsListsQuotesRulesTablesAndFencesKeepTheirBlocks() {
        let source = """
        # Title
        intro one
        intro two

        - first item
          continues here
        - second item

        1. step one
        2. step two

        > quoted one
        > quoted two

        ---

        | Name | State |
        |------|-------|
        | a    | ok    |

        ```swift
        let x  =  1

        \tlet y = "# not a heading"
        **not bold** | `not code`
        ```
        closing line
        """
        let blocks = PrettyMarkdown.parse(source)
        var seen: [String] = []
        for block in blocks {
            switch block.content {
            case .text(let text, let level):
                let prefix = level.map { "h\($0)" } ?? (block.quoted ? "quote" : (block.listDepth > 0 ? "item \(block.marker ?? "")" : "p"))
                seen.append(prefix + ": " + String(text.characters))
            case .code(let code, let language):
                seen.append("code \(language ?? ""): " + code)
            case .table(let rows, let hasHeader):
                seen.append("table \(hasHeader): " + rows.map { $0.map { String($0.characters) }.joined(separator: "|") }.joined(separator: "/"))
            case .rule:
                seen.append("rule")
            }
        }
        #expect(seen == [
            "h1: Title",
            "p: intro one\nintro two",
            "item •: first item\ncontinues here",
            "item •: second item",
            "item 1.: step one",
            "item 2.: step two",
            "quote: quoted one\nquoted two",
            "rule",
            "table true: Name|State/a|ok",
            // A fence is literal: spaces, the blank line, the tab and the Markdown-like marks.
            "code swift: let x  =  1\n\n\tlet y = \"# not a heading\"\n**not bold** | `not code`",
            "p: closing line",
        ])
    }

    @Test func parsingNeverChangesTheSourceTheCopyActionTakes() {
        // The parser is given a value and returns blocks; the entry's own text is what Copy takes.
        let source = "line one\nline two  \n\n    indented\n"
        let entry = TranscriptEntry(id: "w:1", kind: .prose(source, fromUser: false))
        _ = PrettyMarkdown.parse(source)
        guard case .prose(let kept, _) = entry.kind else { return }
        #expect(kept == source)
    }
}

