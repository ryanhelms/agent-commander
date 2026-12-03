import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let quietConsoleRenderDirectory = ProcessInfo.processInfo.environment["QUIET_CONSOLE_RENDER_DIR"]

/// The production hosts, with the same nested wall and request across independently created views.
/// Run on each revision with QUIET_CONSOLE_RENDER_DIR pointing to a separate folder.
@MainActor @Suite struct QuietConsoleParityTests {
    private static let group = "W-046"
    private static let worker = "W-047"
    private static let request = "Q-021"
    private static let requestingWorker = "W-052"

    private static func cockpit(groups: [String], zoom: String? = nil) throws -> some View {
        let store = PreviewStore(scenario: .coordinatorWall)
        store.wallStage = .nested
        store.ui.shellPlace = LiveShell.wall
        SystemPlugins.wallNavigation(for: store.ui).setPreviewGroups(groups)
        store.ui.zoomedWorkerID = zoom
        store.ui.floatsPiP = false

        let content = DesignFixture.content(for: store)
        let run = try #require(content.selected)
        let timeout = try #require(run.wall.workers.first { $0.id == worker && $0.parentID == group })
        if ConversationFixture.isRequested {
            #expect(!timeout.console.transcript.isEmpty)
        }
        return CockpitScreen(
            content: content, ui: store.ui, actions: DesignFixture.actions(for: store),
            shell: ShellContext(sessions: .values(network: ShellLiveTests.network),
                                chrome: .drawn, now: ShellLiveTests.now)
        )
    }

    private static func floatingPiP() throws -> some View {
        let store = PreviewStore(scenario: .attentionPip)
        store.wallStage = .nested
        store.ui.floatsPiP = true
        store.ui.initialReplyFocus = nil

        var content = DesignFixture.content(for: store)
        let pending = try #require(content.pending.firstIndex { $0.id == request && $0.workerID == requestingWorker })
        if ConversationFixture.isRequested {
            let transcript = ConversationFixture.transcript(workerID: requestingWorker)
            try #require(!transcript.isEmpty)
            var console = content.pending[pending].console
            console.contextEntries = TranscriptEntry.recent(transcript)
            console.turnEntries = TranscriptEntry.currentTurn(transcript)
            content.pending[pending].details = console.details
        }
        #expect(store.ui.activeRequestID == request)
        #expect(content.attentionQueue(store.ui).contains { $0.id == request && $0.workerID == requestingWorker })
        return FloatingAttentionRoot(
            content: { content }, ui: store.ui, actions: DesignFixture.actions(for: store),
            reveal: { _ in }, dragEnded: {},
            resize: WindowResizeIntents(began: {}, changed: { _, _ in }, ended: {})
        )
    }

    private static func capture(_ view: some View, _ name: String, theme: Theme, folder: URL,
                                size: CGSize = ShellRenderTests.size) async throws {
        // The working marks use independent timeline views. Set the fixture's accessibility
        // environment without changing the system preference.
        let fixed = view.environment(\._accessibilityReduceMotion, true)
            .transaction { transaction in
                transaction.animation = nil
                transaction.disablesAnimations = true
            }
        try await ShellRenderTests.write(fixed, name, theme: theme, to: folder, size: size)
    }

    private static func png(_ name: String, theme: Theme, in folder: URL) throws -> Data {
        try Data(contentsOf: folder.appendingPathComponent(ShellRenderTests.fileName(name, theme)))
    }

    @Test(.enabled(if: quietConsoleRenderDirectory != nil)) func capturesFourConsoleSurfaces() async throws {
        let folder = URL(fileURLWithPath: try #require(quietConsoleRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared

        let panelSize = FloatingPiPGeometry.panelSize(stack: FloatingPiPGeometry.compactStack)
        let captures = ThemeID.builtIn.map { (Theme.named($0), "") } + [(Theme.console, "-repeat")]
        for (theme, suffix) in captures {
            try await Self.capture(Self.cockpit(groups: []), "wall" + suffix, theme: theme, folder: folder)
            try await Self.capture(Self.cockpit(groups: [Self.group]), "group-zoom" + suffix, theme: theme, folder: folder)
            try await Self.capture(Self.cockpit(groups: [Self.group], zoom: Self.worker), "focused-worker" + suffix,
                                   theme: theme, folder: folder)
            try await Self.capture(Self.floatingPiP(), "floating-pip" + suffix,
                                   theme: theme, folder: folder, size: panelSize)
        }

        for surface in ["wall", "group-zoom", "focused-worker", "floating-pip"] {
            let console = try Self.png(surface, theme: .console, in: folder)
            let repeated = try Self.png(surface + "-repeat", theme: .console, in: folder)
            #expect(console == repeated, "\(surface) Console render must be deterministic")
        }
        let consolePiP = try Self.png("floating-pip", theme: .console, in: folder)
        for id in ThemeID.builtIn where id != .console {
            let themedPiP = try Self.png("floating-pip", theme: Theme.named(id), in: folder)
            #expect(consolePiP == themedPiP, "Detached PiP must match Console in \(id.rawValue)")
        }
    }
}
