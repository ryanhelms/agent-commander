import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// A watched friend's worker reads as the Pretty transcript (#237): the three kinds the remote
// stream sends become Pretty entries, oldest first, and the watch view draws them through
// PrettyConsoleView. Its read-only status, badges and suggestion field stay as they were.

@MainActor @Suite(.serialized) struct MultiplayerTraceTests {
    private static let now = NetworkSample.now

    // 1. Each remote kind becomes the one Pretty entry it stands for, in stream order.
    @Test func translatesOnlyTheRemoteKinds() {
        let watch = WallSample.watch(now: Self.now)
        let entries = MultiplayerTrace.entries(watch.events)
        #expect(entries.count == watch.events.count)
        #expect(entries.map(\.id) == watch.events.map { "remote-\($0.id)" })
        #expect(entries[0].kind == .other(role: "status", text: "Run started in relay, branch handoff/retry-budget"))
        #expect(entries[1].kind == .prose("The budget lives on the client today. Moving it to the request so two calls don’t share it.",
                                         fromUser: false))
        #expect(entries[2].kind == .other(role: "tool", text: "edit retry/budget.go"))
        // A tool is never a Pretty call: one without a result would read as running.
        #expect(!entries.contains { if case .tool = $0.kind { true } else { false } })
        // Stable across polls: the same events give the same IDs.
        #expect(MultiplayerTrace.entries(watch.events).map(\.id) == entries.map(\.id))
    }

    // 2. Every entry is something Pretty shows; none is folded away as routine.
    @Test func everyEntryIsShown() {
        let entries = MultiplayerTrace.entries(WallSample.watch(now: Self.now).events)
        let shown = TranscriptEntry.displayed(entries, mode: .pretty)
        #expect(shown.map(\.id) == entries.map(\.id))
        #expect(!entries.contains(where: ConversationActivity.isRoutine))
    }

    // 3. The console is keyed apart from every local worker.
    @Test func theConsoleIDIsRemote() {
        #expect(MultiplayerTrace.consoleID(server: "studio", resource: "d-mira") == "remote:studio/d-mira")
    }

    // 4. The zoom draws the output in Pretty and keeps its read-only frame; with no line yet, no console.
    @Test func theZoomReadsInPretty() async throws {
        let nodes = try await MultiplayerAX.nodes(of: WallSample.zoom("srv-studio/ho-1", now: Self.now)
            .frame(width: 900, height: 720).environment(\.theme, .console), width: 900)
        // A static text says itself in its value; a heading and a group in their label.
        let said = nodes.map { $0.label.isEmpty ? $0.value : $0.label }
        // Named as the header names the worker.
        #expect(said.contains("Output of relay-builder, 6 lines"))
        // A message is the assistant's turn; a tool and a status are role notes, with no status word.
        #expect(said.contains("9 of 14 integration tests pass so far. The rest are still running."))
        #expect(said.contains("tool: edit retry/budget.go"))
        #expect(said.contains("status: Run started in relay, branch handoff/retry-budget"))
        #expect(!said.contains { $0.contains("running") && $0.contains("edit retry") })
        // The read-only frame around it is unchanged.
        #expect(said.contains("Read-only"))
        #expect(said.contains("Signed by the owner’s pinned device"))
        #expect(said.contains("Reading every 2 seconds"))
        #expect(said.contains("6 lines read"))
        // The old trace's gutter lines are gone.
        #expect(!said.contains { $0.hasPrefix("Tool: ") || $0.hasPrefix("Message: ") })

        let empty = MultiplayerWatchView(watch: MultiplayerWatchState(server: "studio", resource: "d-mira"), entry: nil,
                                         serverName: "studio", color: .pink, interval: 2, suggestion: .constant(""),
                                         reply: nil, onRetry: {})
        let quiet = try await MultiplayerAX.nodes(of: VStack(spacing: 0) { empty }.environment(\.theme, .console))
        #expect(!quiet.contains { $0.label.hasPrefix("Output of") })
        #expect(quiet.contains { $0.value.contains("Asking the owner’s Mac") || $0.label.contains("Asking the owner’s Mac") })
    }

    // 5. Pictures of the zoom and the tray's watch page in each theme, for the visual check
    //    (MULTIPLAYER_RENDER_DIR).
    @Test(.enabled(if: multiplayerRenderDirectory != nil)) func drawsTheWatch() async throws {
        let root = URL(fileURLWithPath: try #require(multiplayerRenderDirectory), isDirectory: true)
        _ = NSApplication.shared
        for (theme, subfolder) in MultiplayerRenderTests.themes {
            let folder = subfolder.map { root.appendingPathComponent($0, isDirectory: true) } ?? root
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            let zoom = WallSample.zoom("srv-studio/ho-1", now: Self.now)
                .frame(width: 900, height: 720).padding(17).background(Palette.window)
            try await Self.write(zoom, size: CGSize(width: 934, height: 754), theme: theme,
                                 to: folder.appendingPathComponent("remote-zoom-pretty.png"))
            // The tray's watch page at the tray's width, inside its scroll view.
            let tray = ScrollView { VStack(spacing: 0) {
                MultiplayerWatchView(watch: WallSample.watch(now: Self.now), entry: nil, serverName: "studio", color: .pink,
                                     interval: 2, suggestion: .constant(""), reply: nil, onRetry: {})
            } }
                .frame(width: MultiplayerLayout.width, height: 720).background(MultiplayerTheme.panelFill)
            try await Self.write(tray, size: CGSize(width: MultiplayerLayout.width, height: 720), theme: theme,
                                 to: folder.appendingPathComponent("tray-watch-pretty.png"))
        }
    }

    private static func write(_ view: some View, size: CGSize, theme: Theme, to file: URL) async throws {
        let host = NSHostingView(rootView: view.environment(\.theme, theme).environment(\.multiplayerFixedNow, now)
            .preferredColorScheme(.dark))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: size.width, height: size.height),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: .darkAqua)
        window.contentView = host
        for _ in 0..<6 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(150))
        }
        let image = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: image)
        try #require(image.representation(using: .png, properties: [:])).write(to: file)
        window.contentView = nil
    }
}
