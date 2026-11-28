import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The one request block (`PrettyRequestForm`) on every surface that draws Pretty: its limits by
// role, its words, and its laid-out size with long evidence and a long choice. The views are laid
// out off screen. Nothing here opens a window on screen, touches the running app or calls the
// service.

private let longChoice = String(repeating: "Allow this command for the rest of the session. ", count: 7)
    .trimmingCharacters(in: .whitespaces)
private let longEvidence = (1...200).map { "Line \($0): go test ./internal/service/... -run TestLease -count=1" }
    .joined(separator: "\n")

private func request(question: String, choices: [QuestionChoice] = [], disconnected: String? = nil) -> RequestPresentation {
    var request = RequestPresentation(
        id: "q-237", shortID: "q-237", question: question, workerID: "w-1", workerName: "Retry policy review",
        workerIsCoordinator: false, client: .claude, runID: "r-1", runTitle: "Retry policy", project: "Relay",
        host: "build-01", platform: HostPlatform(serviceHost: "local"), inputHolder: "Retry policy",
        contextTail: [], choices: choices)
    request.disconnectReason = disconnected
    return request
}

/// The block as a surface draws it: with a reply context of its own, or linked with a route.
private struct BlockHost: View {
    let request: RequestPresentation
    let density: PrettyDensity
    var linked = false
    @FocusState private var focus: String?
    @State private var drafts: [String: String] = [:]

    var body: some View {
        let reply = ReplyContext(
            draft: { id in Binding(get: { drafts[id] ?? "" }, set: { drafts[id] = $0 }) },
            focus: $focus, sending: [], isOnline: true, send: { _ in })
        PrettyRequestForm(request: request, context: linked ? nil : reply, density: density,
                          open: linked ? {} : nil)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// The block's laid-out height at a width, once its measured regions have settled.
@MainActor private func height(_ request: RequestPresentation, _ density: PrettyDensity, width: CGFloat,
                               linked: Bool = false) async throws -> CGFloat {
    _ = NSApplication.shared
    let host = NSHostingView(rootView: BlockHost(request: request, density: density, linked: linked)
        .frame(width: width).frame(maxHeight: .infinity, alignment: .top))
    let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: 1400),
                          styleMask: [.borderless], backing: .buffered, defer: false)
    window.contentView = host
    for _ in 0..<5 {
        host.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(60))
    }
    return host.fittingSize.height
}

@Test func requestBlockLimitsAreSetByRole() {
    let regular = PrettyRequestLayout(.regular), compact = PrettyRequestLayout(.compact), pip = PrettyRequestLayout(.pip)
    // The focused worker and the PiP keep the lines they showed before the block had a disclosure.
    #expect(regular.closedLines == 10)
    #expect(pip.closedLines == 6)
    #expect(compact.closedLines == 4)
    // A smaller surface never gives a request more room than a larger one.
    #expect(regular.evidenceHeight > compact.evidenceHeight && compact.evidenceHeight > pip.evidenceHeight)
    #expect(regular.choicesHeight > compact.choicesHeight && compact.choicesHeight > pip.choicesHeight)
}

@Test func aBoundedRegionTakesItsContentHeightUpToItsLimit() {
    #expect(PrettyRequestLayout.height(content: 40, limit: 132) == 40)
    #expect(PrettyRequestLayout.height(content: 900, limit: 132) == 132)
    #expect(!PrettyRequestLayout.scrolls(content: 132, limit: 132))
    #expect(PrettyRequestLayout.scrolls(content: 133, limit: 132))
    // The disclosure shows only when the closed text is cut, never for a rounding difference.
    #expect(!PrettyRequestLayout.isCut(full: 57.5, shown: 57))
    #expect(PrettyRequestLayout.isCut(full: 3800, shown: 190))
}

@Test func requestBlockWordsAreTheSameOnEverySurface() {
    let question = request(question: "Use the fake clock?")
    let approval = request(question: "Run go test", choices: [QuestionChoice(id: "allow", label: "Allow once")])
    #expect(PrettyRequestForm.title(for: question) == "Retry policy review asks")
    #expect(PrettyRequestForm.title(for: approval) == "Retry policy review needs your approval")
    // The linked block's action is named as the wall tile's menu names it.
    #expect(PrettyRequestForm.openTitle(for: question) == "Reply to request")
    #expect(PrettyRequestForm.openTitle(for: request(question: "Q", disconnected: "The host is offline.")) == "View request")
}

@MainActor @Suite struct PrettyRequestBlockLayoutTests {
    private static let surfaces: [(PrettyDensity, CGFloat)] = [(.regular, 720), (.compact, 360), (.pip, 320)]

    /// A 300-character choice wraps onto further lines on every surface: it is never cut to the
    /// two lines the form used to give a choice.
    @Test func aLongChoiceWrapsAndIsNeverCut() async throws {
        #expect(longChoice.count >= 300)
        for (density, width) in Self.surfaces {
            let short = try await height(request(question: "Run the lease tests?",
                                                 choices: [QuestionChoice(id: "a", label: "Allow once")]), density, width: width)
            let long = try await height(request(question: "Run the lease tests?",
                                                choices: [QuestionChoice(id: "a", label: longChoice)]), density, width: width)
            let line = PrettyMetrics(density).bodySize * 1.2
            // 300 characters need more than two lines at any of these widths.
            #expect(long - short > line * 2, "density \(density): \(short) to \(long)")
        }
    }

    /// 200 lines of evidence and five 300-character choices stay inside the block's limits on
    /// every surface: the text is closed to its first lines and the choices scroll inside.
    @Test func longEvidenceAndChoicesStayInsideTheBlock() async throws {
        let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + longChoice) }
        for (density, width) in Self.surfaces {
            let layout = PrettyRequestLayout(density), metrics = PrettyMetrics(density)
            let tall = try await height(request(question: longEvidence, choices: choices), density, width: width)
            let closedText = CGFloat(layout.closedLines) * (metrics.bodySize * 1.25 + 3)
            // Header, the disclosure link, spacing and padding: under 120 pt on every surface.
            #expect(tall <= closedText + layout.choicesHeight + 120, "density \(density): \(tall)")
            // The limits are in use: the block is taller than the choice region alone.
            #expect(tall > layout.choicesHeight)
        }
    }

    /// A short request is not padded out to the limits.
    @Test func aShortRequestKeepsItsOwnHeight() async throws {
        for (density, width) in Self.surfaces {
            let small = try await height(request(question: "Use the fake clock for the lease test?"), density, width: width)
            #expect(small > 0 && small < 150, "density \(density): \(small)")
        }
    }

    /// The linked block, on a surface that does not own the reply, draws the same request with
    /// read-only choices in full and stays inside the same limits.
    @Test func theLinkedBlockShowsEveryChoiceInsideItsLimits() async throws {
        let one = [QuestionChoice(id: "a", label: "Allow once")]
        let many = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + longChoice) }
        for (density, width) in Self.surfaces {
            let layout = PrettyRequestLayout(density), metrics = PrettyMetrics(density)
            let short = try await height(request(question: "Run the lease tests?", choices: one), density, width: width, linked: true)
            let long = try await height(request(question: "Run the lease tests?", choices: [QuestionChoice(id: "a", label: longChoice)]),
                                        density, width: width, linked: true)
            #expect(long - short > metrics.bodySize * 1.2 * 2, "density \(density): \(short) to \(long)")
            let tall = try await height(request(question: longEvidence, choices: many), density, width: width, linked: true)
            let closedText = CGFloat(layout.closedLines) * (metrics.bodySize * 1.25 + 3)
            #expect(tall <= closedText + layout.choicesHeight + 150, "density \(density): \(tall)")
        }
    }
}
