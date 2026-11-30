import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Every agent console is Pretty. A worker without a provider session draws `ConsoleScrollback`,
// which has no other renderer behind it: its three presentations are all Pretty. The source
// checks hold the app to that: no display selector, no terminal window and no alternate
// renderer is reachable from a production surface.

@MainActor @Suite struct PrettyOnlyConsoleTests {
    private static let sources = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("Sources/AgentCommander")

    private static func source(_ file: String) throws -> String {
        try String(contentsOf: sources.appendingPathComponent(file), encoding: .utf8)
    }

    /// An assistant record of only whitespace: an entry with nothing to read.
    private static let blank = TranscriptEntry(id: "blank", kind: .prose("  \n", fromUser: false))

    // MARK: What a console without a provider session draws

    @Test func readableEntriesAreTheConversation() {
        var wire = Wire()
        wire.user("Check the lease.")
        wire.say("The lease holds.")
        let console = ConsoleScrollback(consoleID: "w", entries: wire.entries, rawOutput: "pty text", density: .regular)
        #expect(console.presentation == .conversation)
        #expect(console.pretty.entries.count == wire.entries.count)
    }

    @Test func outputWithoutEntriesIsTheUnformattedBlock() {
        let console = ConsoleScrollback(consoleID: "w", entries: [], rawOutput: "line 1\nline 2", density: .compact)
        #expect(console.presentation == .unformatted)
        #expect(console.pretty.entries.isEmpty && console.pretty.rawOutput == "line 1\nline 2")
    }

    /// Entries that hold nothing to read used to fall through to the Console transcript. The
    /// output beside them is now Pretty's unformatted block.
    @Test func outputBesideEmptyEntriesIsTheUnformattedBlock() {
        let console = ConsoleScrollback(consoleID: "w", entries: [Self.blank], rawOutput: "line 1", density: .regular)
        #expect(console.presentation == .unformatted)
        #expect(console.pretty.entries.isEmpty)
    }

    @Test func nothingToReadIsPending() {
        #expect(ConsoleScrollback(consoleID: "w", entries: [], rawOutput: " \n", density: .regular).presentation
                == .pending(hasEntries: false))
        #expect(ConsoleScrollback(consoleID: "w", entries: [Self.blank], density: .regular).presentation
                == .pending(hasEntries: true))
    }

    /// The PiP reads the worker's current turn in place of its recent window.
    @Test func theRecentTurnDecidesThePresentationWhereItIsGiven() {
        var wire = Wire()
        wire.say("Done.")
        let console = ConsoleScrollback(consoleID: "w", entries: [], rawOutput: "", density: .pip, recentTurn: wire.entries)
        #expect(console.presentation == .conversation)
        #expect(console.pretty.showsRecent)
    }

    // MARK: The statement before there is anything to read

    @Test func thePendingStatementFollowsTheWorkersState() {
        let states: [TaskState] = [.starting, .working, .needsInput, .idle, .stopping, .completed, .failed, .stopped,
                                   .disconnected, .unknown("paused")]
        let titles = states.map {
            PrettyPendingConversation.words(subject: .init(name: "Reader", state: $0), hasEntries: false).title
        }
        // Each state reads differently, and names the worker or says there is no output.
        #expect(Set(titles).count == states.count)
        #expect(titles.allSatisfy { $0.contains("Reader") || $0 == "No output yet" })
        #expect(PrettyPendingConversation.words(subject: .init(name: "Reader", state: .running), hasEntries: false).title
                == "Reader is working")
        #expect(PrettyPendingConversation.words(subject: .init(name: "Reader", state: .unknown("paused")), hasEntries: false)
                    .detail.contains("paused"))
    }

    @Test func emptyRecordsAreSaidAsSuchInEveryState() {
        for state in [TaskState.working, .completed, .disconnected] {
            let words = PrettyPendingConversation.words(subject: .init(name: "Reader", state: state), hasEntries: true)
            #expect(words.title == "Nothing readable yet")
            #expect(words.detail.contains("Inspect the source"))
        }
        #expect(PrettyPendingConversation.words(subject: nil, hasEntries: false).title == "No output yet")
    }

    // MARK: The options menu

    @Test func theOptionsMenuNamesOnlyWhatItOffers() {
        let claude = AgentClient("Claude")
        #expect(ConsoleOptionsControl.offers(client: claude, hasSource: false, hasProviderSession: false)
                == "change the \(claude.displayName) accent")
        #expect(ConsoleOptionsControl.offers(client: claude, hasSource: true, hasProviderSession: true)
                == "inspect its source, open its provider session or change the \(claude.displayName) accent")
    }

    // MARK: Nothing else is reachable

    /// The selectors, the terminal window, its viewer model and well, and its detach and reconnect
    /// actions are gone from every source file, not only hidden.
    @Test func noSourceOffersADisplayChoiceOrATerminalWindow() throws {
        let files = try FileManager.default.contentsOfDirectory(atPath: Self.sources.path).filter { $0.hasSuffix(".swift") }
        for removed in ["NativeTerminalComponents.swift", "NativeTerminalViewer.swift", "NativeTerminalWell.swift"] {
            #expect(!files.contains(removed), "\(removed) is back")
        }
        // Every worker-terminal type is gone; the harness well has its own launch and feed values.
        let retired = ["ConsoleModeTitlebarControl", "ConsoleModeGlobalMenu", "ConsoleModeMenuItems",
                       "NativeTerminal",
                       "Watch Terminal in Window", "Detach Terminal", "Reconnect Terminal",
                       "Display — This Console", "for All\"", "applyGlobal(", "globalMode"]
        for file in files {
            let text = try Self.source(file)
            for name in retired {
                #expect(!text.contains(name), "\(file) still has \(name)")
            }
        }
    }

    /// The production surfaces hold no Console transcript and no terminal well: a console is
    /// `PrettyACPConsole` or `ConsoleScrollback`.
    @Test func theSurfacesDrawNoOtherRenderer() throws {
        for file in ["Organisms.swift", "WorkspaceOrganisms.swift"] {
            let text = try Self.source(file)
            for renderer in ["TranscriptView(", "TerminalWell(", "TerminalComposer(workerName: worker.name"] {
                #expect(!text.contains(renderer), "\(file) still draws \(renderer)")
            }
            #expect(text.contains("ConsoleScrollback("))
        }
        let app = try Self.source("AgentCommander.swift")
        #expect(!app.contains("NativeTerminal"))
    }

    // MARK: Renders

    /// Draws what a console without a provider session shows at each density, for review.
    @Test(.enabled(if: prettyRenderDirectory != nil)) func drawsTheConsoleWithoutASession() async throws {
        let folder = URL(fileURLWithPath: try #require(prettyRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        func console(_ state: TaskState, _ density: PrettyDensity, output: String = "", task: String = "") -> some View {
            ConsoleScrollback(consoleID: "w", entries: [], rawOutput: output, density: density,
                              subject: .init(name: "Reader", state: state, task: task))
                .background(Term.background)
                .environment(ConsoleModeStore()).environment(ToolDetailStore())
        }
        let regular = CGSize(width: 800, height: 420), tile = CGSize(width: 440, height: 200), pip = CGSize(width: 350, height: 92)
        func write(_ view: some View, _ name: String, _ size: CGSize) async throws {
            try await ShellRenderTests.write(view, name, theme: .console, to: folder, size: size)
        }
        try await write(console(.starting, .regular), "pretty-only-pending-regular-starting", regular)
        try await write(console(.disconnected, .regular), "pretty-only-pending-regular-disconnected", regular)
        try await write(console(.working, .compact, task: "Trace the lease renewal path and report where the retry budget is spent."),
                        "pretty-only-pending-tile-working", tile)
        try await write(console(.completed, .compact), "pretty-only-pending-tile-completed", tile)
        try await write(console(.needsInput, .pip), "pretty-only-pending-pip", pip)
        let output = (1...9).map { "$ step \($0): checked the lease table, 0 rows changed" }.joined(separator: "\n")
        try await write(console(.working, .compact, output: output), "pretty-only-unformatted-tile", tile)
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent(ShellRenderTests.fileName("pretty-only-pending-pip", .console)).path))
    }

    /// The store keeps what is open and holds no display mode, whatever an old preview value says.
    @Test func theSharedStoreKeepsDisclosureOnly() {
        let store = ConsoleModeStore()
        store.toggleTool(console: "w", entry: "e")
        store.setDetailExpanded(true, console: "w", entry: "e")
        #expect(store.isToolExpanded(console: "w", entry: "e") && store.isDetailExpanded(console: "w", entry: "e"))
        #expect(PrettyACPScope.applies(session: nil) == false)
    }
}
