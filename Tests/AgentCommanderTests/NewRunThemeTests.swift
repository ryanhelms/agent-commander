import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let newRunRenderDirectory = ProcessInfo.processInfo.environment["NEW_RUN_RENDER_DIR"]

@MainActor @Suite struct NewRunThemeTests {
    private static let layouts = [
        (name: "wide", size: CGSize(width: 1120, height: 900)),
        (name: "compact", size: CGSize(width: 700, height: 900)),
    ]

    private func form() -> NewRunView {
        var capabilities = RunSetupCapabilities()
        capabilities.typedDirectoryHost = "Studio"
        return NewRunView(connection: .online,
                          draft: NewRunDraft(title: "Retry budget", path: "/code/relay", task: "Review failures."),
                          projectName: "Relay", capabilities: capabilities, create: { _, _, _, _ in }, cancel: {})
    }

    @Test func quietFormKeepsFieldsPreviewAndActions() async throws {
        for layout in Self.layouts {
            let nodes = try await MultiplayerAX.nodes(
                of: ThemeCanvas { form() }
                    .environment(\.theme, Theme.quiet)
                    .frame(width: layout.size.width, height: layout.size.height),
                width: layout.size.width)
            let names = Set(nodes.flatMap { [$0.label, $0.value] })
            for name in ["Start a coordinator run", "Run setup", "Run name, optional",
                         "Project directory on Studio", "Coordinator task", "Run preview", "Host availability"] {
                #expect(names.contains(name), "Missing \(name) at \(layout.name) width")
            }
            for label in ["Cancel", "Start run"] {
                #expect(nodes.contains { $0.role == "AXButton" && $0.label == label },
                        "Missing \(label) button at \(layout.name) width")
            }
        }
    }

    @Test(.enabled(if: newRunRenderDirectory != nil)) func drawsTheNewRunFormInEveryTheme() async throws {
        let folder = URL(fileURLWithPath: try #require(newRunRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        for id in ThemeID.builtIn {
            for layout in Self.layouts {
                try await ShellRenderTests.write(ThemeCanvas { form() }, "new-run-\(layout.name)",
                                                 theme: Theme.named(id), to: folder, size: layout.size)
            }
        }
    }
}
