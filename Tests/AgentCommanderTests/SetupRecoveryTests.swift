import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let recoveryRenderDirectory = ProcessInfo.processInfo.environment["SETUP_RECOVERY_RENDER_DIR"]

@MainActor @Suite(.serialized) struct SetupRecoveryTests {
    private let output = (1...8).map { "ssh: attempt \($0) ended" }.joined(separator: "\n")

    @Test func hostRecoveryKeepsTheExactOutputAndNamesTheAction() throws {
        let failed = try #require(CommanderHostDetail.recovery(for: host(.failed)))
        #expect(failed == SetupRecovery(problem: "Agent Commander couldn’t connect to build-01.",
                                       next: "Fix what agentctl reports, then choose Try again.", output: output))
        let dropped = try #require(CommanderHostDetail.recovery(for: host(.disconnected)))
        #expect(dropped == SetupRecovery(problem: "The SSH connection to build-01 dropped.",
                                        next: "Wait while agentctl retries, or choose Disconnect to return to This Mac.",
                                        output: output, tone: .attention))
        #expect(CommanderHostDetail.recovery(for: host(.connected)) == nil)
        #expect(CommanderHostDetail.recovery(for: host(.failed, includesOutput: false)) == nil)
    }

    @Test func harnessRecoveryNamesOnlyAnAvailableAction() {
        let signedOut = harness(installed: true)
        let missing = harness(installed: false)
        let signInFailure = "The sign-in terminal closed early. Error: no sessions. Another line."
        #expect(HarnessDetail.recovery(for: signInFailure, harness: signedOut)
                == SetupRecovery(problem: "The sign-in terminal closed early.", next: "Choose Sign in to run it again.",
                                 output: "Error: no sessions. Another line."))
        #expect(HarnessDetail.recovery(for: "Couldn’t start the install. No route.", harness: missing)
                == SetupRecovery(problem: "Couldn’t start the install.", next: "Choose Install to run it again.", output: "No route."))
        #expect(HarnessDetail.recovery(for: "Couldn’t save the setting. Read-only file.", harness: signedOut).next
                == "Change the setting again to retry.")
        #expect(HarnessDetail.recovery(for: "Couldn’t check it.", harness: signedOut)
                == SetupRecovery(problem: "Couldn’t check it.", next: "Choose Refresh to check \(signedOut.name) again."))
        var signedIn = signedOut
        signedIn.auth.state = .signedIn
        #expect(HarnessDetail.recovery(for: signInFailure, harness: signedIn).next
                == "Choose Refresh to check \(signedIn.name) again.")
    }

    @Test func recoveryKeepsTheCommandsMultilineOutputAsSent() {
        let output = "  ssh: remote shell refused the command.\n\n    See the connection log.\n"
        let recovery = HarnessDetail.recovery(for: "Couldn’t start the install. " + output, harness: harness(installed: false))
        #expect(recovery.problem == "Couldn’t start the install.")
        #expect(recovery.output == output)
    }

    @Test func recoveryReadsAsTwoSentencesBeforeOutputWithTheExistingAction() async throws {
        for state in [CommanderHostEntry.State.failed, .disconnected] {
            let entry = host(state)
            let copy = try #require(CommanderHostDetail.recovery(for: entry))
            try await expectRecovery(CommanderHostDetail(entry: entry, use: { _ in }),
                                     spoken: copy.spoken, action: state == .failed ? "Try again" : "Disconnect")
        }
        for installed in [true, false] {
            let harness = harness(installed: installed)
            let failure = self.failure(installed: installed)
            let copy = HarnessDetail.recovery(for: failure, harness: harness)
            try await expectRecovery(HarnessDetail(harness: harness, failure: failure, actions: .init()),
                                     spoken: copy.spoken, action: installed ? "Sign in" : "Install")
        }
    }

    @Test(.enabled(if: recoveryRenderDirectory != nil)) func drawsCompactRecoveryInTheLiveViews() async throws {
        _ = NSApplication.shared
        let folder = URL(fileURLWithPath: try #require(recoveryRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let compact = CGSize(width: 800, height: 540)
        try await ShellRenderTests.write(
            ThemeCanvas { CommanderHostsPage(hosts: CommanderHostsContext(entries: [host(.failed)])) },
            "hosts-recovery", theme: .console, to: folder, size: compact)
        try await ShellRenderTests.write(
            ThemeCanvas {
                ScrollView(.vertical) {
                    HarnessDetail(harness: harness(installed: false), failure: failure(installed: false), actions: .init())
                        .padding()
                }
            },
            "harness-recovery", theme: .console, to: folder, size: compact)
    }

    private func expectRecovery(_ view: some View, spoken: String, action: String) async throws {
        let nodes = try await MultiplayerAX.nodes(of: ThemeCanvas { view }.frame(width: 430, height: 900), width: 430)
        let recovery = try #require(nodes.firstIndex { $0.label == spoken || $0.value == spoken }, "\(nodes)")
        let output = try #require(nodes.firstIndex { $0.label == "Output" }, "\(nodes)")
        #expect(recovery < output)
        let actions = nodes.filter { $0.role == NSAccessibility.Role.button.rawValue && $0.label == action }
        #expect(actions.count == 1)
    }

    private func host(_ state: CommanderHostEntry.State, includesOutput: Bool = true) -> CommanderHostEntry {
        CommanderHostEntry(id: "build-01", destination: "build-01", name: "build-01", kind: "Headless host",
                           typeLabel: "Headless host", symbol: "server.rack", state: state, isInUse: false,
                           detail: includesOutput ? output : nil)
    }

    private func harness(installed: Bool) -> Harness {
        var harness = HarnessFixture.harnesses[0]
        harness.installed = installed
        harness.login.available = true
        harness.install.available = true
        harness.auth.state = .signedOut
        return harness
    }

    private func failure(installed: Bool) -> String {
        let command = installed ? "sign-in" : "install"
        return "Couldn’t start the \(command). \(output)"
    }
}
