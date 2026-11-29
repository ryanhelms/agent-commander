import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The streamed reply's reveal (DESIGN.md, Pretty transcript, "Streaming reply"): its pace, the
// blocks a count shows, the shared store, and the Markdown a growing reply lays out.

private let start = Date(timeIntervalSinceReferenceDate: 1_000)

private let richReply = """
    # Retry policy

    The budget is scoped **per request**. Two paths remain:

    - Pre-header retries are covered.
    - The streaming path needs `--include-partial-messages`.

    ```swift
    let budget = 3
    retry(upTo: budget)
    ```

    | Case | Result |
    |---|---|
    | timeout | retried |
    | partial body | decision needed |

    That is all.
    """

@Suite struct PrettyRevealPaceTests {
    @Test func aReplyFirstSeenShowsWhole() {
        let reveal = PrettyReveal.seen(400, at: start, settling: false)
        #expect(reveal.shown(at: start) == 400)
        #expect(reveal.isComplete(at: start))
    }

    @Test func growthShowsAtAReadingPaceAndNeverFallsBehindTheBound() {
        // A small burst: the base pace.
        let small = PrettyReveal.seen(100, at: start, settling: false).retargeted(160, settling: false, at: start)
        #expect(small.shown(at: start) == 100)
        #expect(small.shown(at: start + 0.25) == 125)
        #expect(small.shown(at: start + 0.5) == 150)
        // Exactly at its deadline the reply is whole: rounding never holds back the last character.
        #expect(small.shown(at: small.completes) == 160)
        let odd = PrettyReveal.seen(0, at: start, settling: false).retargeted(7, settling: true, at: start)
        #expect(odd.shown(at: odd.completes) == 7)
        // A large burst clears within `lag`, never later.
        let large = PrettyReveal.seen(100, at: start, settling: false).retargeted(2_100, settling: false, at: start)
        #expect(large.shown(at: start + PrettyReveal.lag / 2) == 1_100)
        #expect(large.shown(at: start + PrettyReveal.lag) == 2_100)
        #expect(large.completes <= start + PrettyReveal.lag)
    }

    @Test func aFinishedReplySettlesQuickly() {
        let writing = PrettyReveal.seen(0, at: start, settling: false).retargeted(3_000, settling: false, at: start)
        // The turn ends a tenth of a second later with most of the reply still to show.
        let settling = writing.retargeted(3_000, settling: true, at: start + 0.1)
        #expect(settling.shown(at: start + 0.1) == writing.shown(at: start + 0.1))
        #expect(settling.shown(at: start + 0.1 + PrettyReveal.settle) == 3_000)
    }

    @Test func whatShowsStaysPutWhenTheTextChanges() {
        let reveal = PrettyReveal.seen(0, at: start, settling: false).retargeted(600, settling: false, at: start)
        let before = reveal.shown(at: start + 0.2)
        let grown = reveal.retargeted(900, settling: false, at: start + 0.2)
        #expect(grown.shown(at: start + 0.2) == before)
        // A shorter text (a replacement) shows to its own end, never past it.
        let shorter = reveal.retargeted(50, settling: false, at: start + 0.2)
        #expect(shorter.shown(at: start + 0.2) == 50)
        #expect(shorter.isComplete(at: start + 0.2))
    }
}

@Suite struct PrettyRevealPlanTests {
    @Test func theWholeCountShowsEveryBlockAsParsed() {
        let blocks = PrettyMarkdown.parse(richReply)
        let length = PrettyRevealPlan.length(blocks)
        let plan = PrettyRevealPlan.visible(blocks, shown: length)
        #expect(plan.blocks.map(\.id) == blocks.map(\.id))
        #expect(PrettyRevealPlan.plain(plan.blocks) == PrettyRevealPlan.plain(blocks))
    }

    @Test func aTextBlockShowsItsFirstCharactersAndLaterBlocksWait() {
        let blocks = PrettyMarkdown.parse(richReply)
        let plan = PrettyRevealPlan.visible(blocks, shown: 5)
        #expect(plan.blocks.count == 1)
        guard case .text(let heading, let level) = plan.blocks[0].content else { Issue.record("not text"); return }
        #expect(String(heading.characters) == "Retry")
        #expect(level == 1)
        #expect(plan.fading == 5)
    }

    @Test func codeShowsWholeLinesAndTablesWholeRows() throws {
        let blocks = PrettyMarkdown.parse(richReply)
        let codeIndex = try #require(blocks.firstIndex { if case .code = $0.content { true } else { false } })
        let before = blocks[..<codeIndex].reduce(0) { $0 + PrettyRevealPlan.weight($1) }
        // Part of the first line: the code block waits.
        #expect(PrettyRevealPlan.visible(blocks, shown: before + 4).blocks.count == codeIndex)
        // The first line and a little more: one whole line.
        let one = PrettyRevealPlan.visible(blocks, shown: before + "let budget = 3".count + 3)
        guard case .code(let code, let language)? = one.blocks.last?.content else { Issue.record("no code"); return }
        #expect(code == "let budget = 3")
        #expect(language == "swift")
        #expect(one.fading == 0)

        let tableIndex = try #require(blocks.firstIndex { if case .table = $0.content { true } else { false } })
        let toTable = blocks[..<tableIndex].reduce(0) { $0 + PrettyRevealPlan.weight($1) }
        let header = "Case".count + "Result".count + 1
        let rows = PrettyRevealPlan.visible(blocks, shown: toTable + header + 3)
        guard case .table(let shown, let hasHeader)? = rows.blocks.last?.content else { Issue.record("no table"); return }
        #expect(shown.count == 1)
        #expect(hasHeader)
    }

    /// A longer early line or row never lets a shorter later one show first.
    @Test func codeAndTablesShowAContiguousPrefix() {
        let blocks = PrettyMarkdown.parse("```\nshort\na much longer second line\nz\n```\n\n| a | b |\n|---|---|\n| a long first row cell | x |\n| s | t |")
        let codeWeight = PrettyRevealPlan.weight(blocks[0])
        // Room for "short" and for "z", but not for the long line between them.
        let code = PrettyRevealPlan.visible(blocks, shown: "short".count + 1 + 3)
        guard case .code(let text, _)? = code.blocks.last?.content else { Issue.record("no code"); return }
        #expect(text == "short")
        // Header, then room for the short last row but not the long first one.
        let header = "a".count + "b".count + 1
        let table = PrettyRevealPlan.visible(blocks, shown: codeWeight + header + 5)
        guard case .table(let rows, _)? = table.blocks.last?.content else { Issue.record("no table"); return }
        #expect(rows.count == 1)
    }

    @Test func theFadingEdgeChangesInkOnlyAndKeepsTheText() {
        let text = AttributedString("Hello, streaming world")
        let faded = PrettyRevealPlan.fading(text, count: 6, ink: .white)
        #expect(String(faded.characters) == String(text.characters))
        let runs = faded.runs.map(\.swiftUI.foregroundColor)
        #expect(runs.first! == nil)
        #expect(runs.compactMap { $0 }.count == 6)
    }
}

@Suite struct PrettyScrollFollowTests {
    @Test func followingGoesToTheExactEndAndAReaderMoveUpDetaches() {
        var follow = PrettyScrollFollow()
        #expect(follow.resized(height: 1000, column: 300) == 700)
        #expect(follow.resized(height: 1040, column: 300) == 740)
        // A small move up detaches; growth then keeps the reader's top.
        follow.readerMoved(to: 660, height: 1040, column: 300)
        #expect(!follow.follows)
        #expect(follow.resized(height: 1400, column: 300) == 660)
        #expect(follow.resized(height: 1900, column: 300) == 660)
        // A document that shrinks under the reader keeps them inside it.
        #expect(follow.resized(height: 800, column: 300) == 500)
        // Back at the end by their own move: following again.
        follow.readerMoved(to: 500, height: 800, column: 300)
        #expect(follow.follows)
        #expect(follow.resized(height: 900, column: 300) == 600)
    }

    @Test func aShortConversationHasNothingToScroll() {
        var follow = PrettyScrollFollow()
        #expect(follow.resized(height: 300, column: 300) == 0)
    }
}

@MainActor @Suite struct PrettyRevealStoreTests {
    @Test func aRowFirstDrawnShowsWholeAndLaterGrowthIsPaced() {
        let store = PrettyRevealStore()
        let key = PrettyRevealKey(console: "w", row: "w:3#chunks")
        // Before the row is drawn, nothing is held back.
        #expect(store.shown(key, target: 80, at: start) == 80)
        store.appear(key, target: 80, settling: false, at: start)
        #expect(store.shown(key, target: 80, at: start) == 80)
        // A second surface drawing the same row changes nothing.
        store.appear(key, target: 80, settling: false, at: start + 0.05)
        // Growth before its change handler ran: what shows stays where it was.
        #expect(store.shown(key, target: 200, at: start + 0.1) == 80)
        store.update(key, target: 200, settling: false, at: start + 0.1)
        #expect(store.shown(key, target: 200, at: start + 0.1) == 80)
        // 120 characters behind: the catch-up pace clears them within the lag.
        #expect((139...140).contains(store.shown(key, target: 200, at: start + 0.6)))
        // The same change from a second surface keeps the pace.
        store.update(key, target: 200, settling: false, at: start + 0.3)
        #expect((139...140).contains(store.shown(key, target: 200, at: start + 0.6)))
        #expect(store.shown(key, target: 200, at: start + 1.1) == 200)
    }

    @Test func aLiveReplyAppearingInAWatchedConversationEasesInFromAShortOpening() {
        let store = PrettyRevealStore()
        let old = PrettyRevealKey(console: "w", row: "w:1")
        let new = PrettyRevealKey(console: "w", row: "w:5")
        // Opened: every row there shows whole, the one being written included.
        store.appear(old, target: 900, settling: false, at: start)
        #expect(store.shown(old, target: 900, at: start) == 900)
        // Later, a new reply arrives with a long first burst.
        let later = start + 3
        store.appear(new, target: 1_500, settling: false, at: later)
        #expect(store.shown(new, target: 1_500, at: later) == PrettyReveal.opening)
        #expect(store.shown(new, target: 1_500, at: later + PrettyReveal.lag) == 1_500)
        // A finished reply arriving whole is not replayed.
        let done = PrettyRevealKey(console: "w", row: "w:9")
        store.appear(done, target: 300, settling: true, at: later)
        #expect(store.shown(done, target: 300, at: later) == 300)
    }

    @Test func anOldRowFallsOutAndShowsWhole() {
        let store = PrettyRevealStore(limit: 2)
        let keys = (1...3).map { PrettyRevealKey(console: "w", row: "r\($0)") }
        store.appear(keys[0], target: 10, settling: false, at: start)
        store.update(keys[0], target: 500, settling: false, at: start)
        store.appear(keys[1], target: 10, settling: false, at: start)
        store.appear(keys[2], target: 10, settling: false, at: start)
        #expect(store.reveal(keys[0]) == nil)
        #expect(store.shown(keys[0], target: 500, at: start) == 500)
    }
}

/// The Markdown a reply lays out at every length it can have while it streams: its paragraph
/// breaks, heading, list, code and table, never the whole reply run together on one line.
@Suite struct PrettyStreamingMarkdownTests {
    @Test func everyPrefixOfAStreamedReplyKeepsItsBlocks() {
        let characters = Array(richReply)
        for end in stride(from: 1, through: characters.count, by: 1) {
            let prefix = String(characters[..<end])
            let blocks = PrettyMarkdown.parse(prefix)
            // A completed paragraph gap, with text after it, starts a block of its own.
            let parts = prefix.components(separatedBy: "\n\n")
            if parts.count > 1, parts.last?.contains(where: { !$0.isWhitespace }) == true {
                #expect(blocks.count >= 2, "prefix \(end)")
            }
            for block in blocks {
                if case .text(let string, _) = block.content {
                    #expect(!String(string.characters).contains("Retry policy The budget"), "prefix \(end)")
                }
            }
        }
        let final = PrettyMarkdown.parse(richReply)
        #expect(final.contains { if case .text(_, let level) = $0.content { level == 1 } else { false } })
        #expect(final.contains { $0.marker == "•" })
        #expect(final.contains { if case .code = $0.content { true } else { false } })
        #expect(final.contains { if case .table(let rows, true) = $0.content { rows.count == 3 } else { false } })
    }

    /// A reply streamed through the older runner's addressed text, or ACP chunks: one prose
    /// entry with its lines, which Pretty lays out as Markdown.
    @Test func aStreamedReplyIsOneProseEntryWithItsLines() throws {
        let half = String(richReply.prefix(richReply.count / 2))
        for text in [half, richReply] {
            let message = AGUIMessage(id: "w:2", role: "assistant", content: text)
            let shown = TranscriptEntry.displayed(TranscriptEntry.entries(from: [message]), mode: .pretty)
            #expect(shown.count == 1)
            guard case .prose(let prose, fromUser: false)? = shown.first?.kind else { Issue.record("not prose"); continue }
            #expect(prose == text)
            #expect(PrettyMarkdown.parse(prose).count > 2)
        }
    }
}

@MainActor @Observable final class LiveFlag {
    var isActive = true
    init() {}
}

private struct LiveHost: View {
    let box: PrettyEntriesBox
    let store: PrettyRevealStore
    var turn = LiveFlag()
    var body: some View {
        PrettyConsoleView(consoleID: "live", entries: box.entries, rawOutput: "", density: .regular,
                          live: PrettyLive(isActive: turn.isActive,
                                           trailing: turn.isActive ? .responding("worker") : nil),
                          reveals: store)
    }
}

/// A short reply sits at the column's lower edge, as a terminal's latest line does, and a reply
/// that grows while the reader is at the end keeps the end in view.
@MainActor @Suite struct PrettyStreamingRenderTests {
    /// The reader scrolls up a little (80 pt, well past the 24 pt reach) while the reply is still
    /// being written. More text arrives, the reveal settles and the turn ends: the view stays on
    /// what they read throughout. Back at the end, it follows again.
    @Test(arguments: [CGFloat(80), 100_000])
    func aReaderWhoScrolledUpStaysPutWhileTheReplyGrows(distance: CGFloat) async throws {
        _ = NSApplication.shared
        let store = PrettyRevealStore()
        let box = PrettyEntriesBox()
        let turn = LiveFlag()
        let paragraphs = (1...30).map { "Paragraph \($0): the retry budget is scoped per request, and nothing else changed." }
        func reply(_ extra: Int) -> TranscriptEntry {
            TranscriptEntry(id: "w:2", kind: .prose(
                (paragraphs + (0..<extra).map { "Paragraph \(31 + $0): more text arrives while the reader reads." })
                    .joined(separator: "\n\n"), fromUser: false))
        }
        box.entries = [TranscriptEntry(id: "u", kind: .prose("Go.", fromUser: true)), reply(0)]
        let size = CGSize(width: 432, height: 300)
        let host = NSHostingView(rootView: LiveHost(box: box, store: store, turn: turn)
            .frame(width: size.width, height: size.height).environment(ConsoleModeStore()).environment(ToolDetailStore()))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        func scroll(_ view: NSView) -> NSScrollView? {
            (view as? NSScrollView) ?? view.subviews.lazy.compactMap(scroll).first
        }
        func settle(_ milliseconds: Int = 100) async throws {
            for _ in 0..<3 {
                host.layoutSubtreeIfNeeded()
                try await Task.sleep(for: .milliseconds(milliseconds))
            }
        }
        try await settle()
        let view = try #require(scroll(host))
        let document = try #require(view.documentView)
        func gap() -> CGFloat { document.frame.height - view.documentVisibleRect.maxY }
        #expect(abs(gap()) <= 1, "opens at the end")

        // The reader moves up, a little or to the top, as accessibility Scroll Up or a wheel does.
        // The clip view's bounds move with the document's height unchanged, as a wheel or
        // accessibility Scroll Up moves them (verified on the live app through Computer Use).
        let read = max(0, view.documentVisibleRect.minY - distance)
        view.contentView.scroll(to: NSPoint(x: 0, y: read))
        view.reflectScrolledClipView(view.contentView)
        try await settle()
        #expect(abs(view.documentVisibleRect.minY - read) <= 1, "the move is kept exactly")
        #expect(abs(view.documentVisibleRect.minY - read) <= 1, "the move is kept exactly")

        // More of the reply arrives while the turn runs, and the reveal settles.
        for extra in 1...6 {
            box.entries[1] = reply(extra)
            try await settle(120)
        }
        try await settle(500)
        #expect(abs(view.documentVisibleRect.minY - read) <= 1, "what they read stays in place while it grows")
        #expect(gap() > 200, "not pulled back to the end")

        // The turn ends.
        turn.isActive = false
        try await settle(500)
        #expect(abs(view.documentVisibleRect.minY - read) <= 1, "and stays when the turn ends")
        // Settled: nothing moves it any more, by less than a point.
        let settled = view.documentVisibleRect.minY
        try await settle(500)
        #expect(abs(view.documentVisibleRect.minY - settled) < 1)

        // Back to the end: the view follows the next growth again, exactly.
        turn.isActive = true
        try await settle()
        view.contentView.scroll(to: NSPoint(x: 0, y: document.frame.height - view.documentVisibleRect.height))
        view.reflectScrolledClipView(view.contentView)
        try await settle()
        box.entries[1] = reply(10)
        try await settle(500)
        try await settle(500)
        #expect(abs(gap()) <= 1, "follows the end again: gap \(gap())")
        window.contentView = nil
    }

    /// The reply grows in place under one row: the new text eases in over the bounded lag, and
    /// the view keeps the growing end in view throughout.
    @Test func aGrowingReplyEasesInAndTheEndStaysInView() async throws {
        _ = NSApplication.shared
        let store = PrettyRevealStore()
        let box = PrettyEntriesBox()
        let opening = "Checking the streaming path."
        let rest = (1...14).map { "\n\nParagraph \($0): the retry budget is scoped per request, and nothing else changed." }
            .joined()
        box.entries = [TranscriptEntry(id: "u", kind: .prose("Go.", fromUser: true)),
                       TranscriptEntry(id: "w:2", kind: .prose(opening, fromUser: false))]
        let size = CGSize(width: 432, height: 300)
        let host = NSHostingView(rootView: LiveHost(box: box, store: store)
            .frame(width: size.width, height: size.height).environment(ConsoleModeStore()).environment(ToolDetailStore()))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        func scroll(_ view: NSView) -> NSScrollView? {
            (view as? NSScrollView) ?? view.subviews.lazy.compactMap(scroll).first
        }
        func settle(_ milliseconds: Int = 80) async throws -> (visible: CGRect, height: CGFloat) {
            for _ in 0..<3 {
                host.layoutSubtreeIfNeeded()
                try await Task.sleep(for: .milliseconds(milliseconds))
            }
            let view = try #require(scroll(host))
            return (view.documentVisibleRect, try #require(view.documentView).frame.height)
        }
        let before = try await settle()
        let key = PrettyRevealKey(console: "live", row: "w:2")
        // First drawn: the opening shows whole.
        let first = try #require(store.reveal(key))
        #expect(first.isComplete(at: first.time))

        box.entries[1] = TranscriptEntry(id: "w:2", kind: .prose(opening + rest, fromUser: false))
        _ = try await settle(20)
        // The new text was not dropped in: it eases in from where the opening ended, over the lag.
        let anchor = try #require(store.reveal(key))
        #expect(anchor.target > first.target)
        #expect(Int(anchor.shown) <= first.target + 1)
        #expect(anchor.completes.timeIntervalSince(anchor.time) > PrettyReveal.lag * 0.9)

        // Once it has all shown, the row is as tall as the reply and its end is in view.
        var late = try await settle(200)
        for _ in 0..<15 where store.reveal(key)?.isComplete(at: Date()) != true || late.height <= before.height + 40 {
            late = try await settle(200)
        }
        #expect(store.reveal(key)?.isComplete(at: Date()) == true)
        #expect(late.height > before.height + 40, "the row grew as its text showed: \(before.height) → \(late.height)")
        #expect(abs(late.visible.maxY - late.height) <= 1, "the end stays in view")
        window.contentView = nil
    }

    @Test func aShortReplySitsAtTheBottomOfTheColumn() async throws {
        _ = NSApplication.shared
        let box = PrettyEntriesBox()
        var wire = Wire()
        wire.user("Say ready.")
        wire.say("Ready.")
        box.entries = wire.entries
        let size = CGSize(width: 432, height: 400)
        // Pretty is the only agent transcript (#241): the scrollback takes no terminal view.
        let host = NSHostingView(rootView: ConsoleScrollback(consoleID: "short", entries: box.entries, rawOutput: "",
                                                             density: .regular)
            .frame(width: size.width, height: size.height)
            .background(Color.black)
            .environment(ConsoleModeStore()).environment(ToolDetailStore()))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: .darkAqua)
        window.contentView = host
        for _ in 0..<4 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(80))
        }
        let image = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: image)
        // The first row of the picture, from the top, that holds anything but the black ground.
        func inked(_ y: Int) -> Bool {
            (0..<image.pixelsWide).contains { x in
                guard let color = image.colorAt(x: x, y: y) else { return false }
                return color.brightnessComponent > 0.2
            }
        }
        let top = try #require((0..<image.pixelsHigh).first(where: inked))
        // Nothing is drawn in the upper half: the prompt and reply sit at the column's lower edge.
        #expect(top > image.pixelsHigh / 2, "first ink at row \(top) of \(image.pixelsHigh)")
        window.contentView = nil
    }
}
