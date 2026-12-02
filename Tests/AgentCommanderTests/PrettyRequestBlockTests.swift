import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The request form (`PrettyRequestForm`) with long content, on the two surfaces that draw it: the
// focused worker and the PiP. Its limits by role, its one disclosure, and its laid-out size with
// 200 lines of text and 300-character choices. The views are laid out off screen. Nothing here
// opens a window on screen, touches the running app or calls the service.

private let longChoice = String(repeating: "Allow this command for the rest of the session. ", count: 7)
    .trimmingCharacters(in: .whitespaces)

private func lines(_ count: Int) -> String {
    (1...count).map { "Line \($0): go test ./internal/service" }.joined(separator: "\n")
}

private func request(id: String = "q-72", question: String, choices: [QuestionChoice] = []) -> RequestPresentation {
    RequestPresentation(
        id: id, shortID: id, question: question, workerID: "w-1", workerName: "Retry policy review",
        workerIsCoordinator: false, client: .claude, runID: "r-1", runTitle: "Retry policy", project: "Relay",
        host: "build-01", platform: HostPlatform(serviceHost: "local"), inputHolder: "Retry policy",
        contextTail: [], choices: choices)
}

/// A surface that owns a reply context, with the window's reply scope, and draws what it is
/// given with it.
private struct ReplyHost<Content: View>: View {
    @ViewBuilder let content: (ReplyContext) -> Content
    @FocusState private var leaf: WindowFocusTarget?
    @State private var drafts: [String: String] = [:]

    var body: some View {
        content(ReplyContext(
            draft: { id in Binding(get: { drafts[id] ?? "" }, set: { drafts[id] = $0 }) },
            focus: WindowFocus($leaf).replies, sending: [], isOnline: true, send: { _ in }))
    }
}

/// The form at its own full height, as a surface with room to spare draws it.
private struct FormHost: View {
    let request: RequestPresentation
    let density: PrettyDensity

    var body: some View {
        ReplyHost { reply in
            PrettyRequestForm(request: request, context: reply, density: density)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// A view's laid-out height at a width, once its measured regions have settled.
@MainActor private func height(of view: some View, width: CGFloat) async throws -> CGFloat {
    _ = NSApplication.shared
    let host = NSHostingView(rootView: view.frame(width: width).frame(maxHeight: .infinity, alignment: .top))
    let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: 1400),
                          styleMask: [.borderless], backing: .buffered, defer: false)
    window.contentView = host
    for _ in 0..<5 {
        host.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(60))
    }
    return host.fittingSize.height
}

@MainActor private func height(_ request: RequestPresentation, _ density: PrettyDensity, width: CGFloat) async throws -> CGFloat {
    try await height(of: FormHost(request: request, density: density), width: width)
}

@Test func requestFormLimitsAreSetByRole() {
    let regular = PrettyRequestLayout(.regular), compact = PrettyRequestLayout(.compact), pip = PrettyRequestLayout(.pip)
    // The focused worker and the PiP keep the lines they showed before the form had a disclosure.
    #expect(regular.closedLines == 10)
    #expect(pip.closedLines == 6)
    #expect(compact.closedLines == 4)
    // A smaller surface never gives a request more room than a larger one.
    #expect(regular.textHeight > compact.textHeight && compact.textHeight > pip.textHeight)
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

@MainActor @Suite struct PrettyRequestFormLayoutTests {
    private static let surfaces: [(PrettyDensity, CGFloat)] = [(.regular, 720), (.pip, 320)]

    /// A 300-character choice wraps onto further lines: it is never cut to the two lines the form
    /// used to give a choice.
    @Test func aLongChoiceWrapsAndIsNeverCut() async throws {
        #expect(longChoice.count >= 300)
        for (density, width) in Self.surfaces {
            let short = try await height(request(question: "Run the lease tests?",
                                                 choices: [QuestionChoice(id: "a", label: "Allow once")]), density, width: width)
            let long = try await height(request(question: "Run the lease tests?",
                                                choices: [QuestionChoice(id: "a", label: longChoice)]), density, width: width)
            // 300 characters need more than two lines at either width.
            #expect(long - short > PrettyMetrics(density).bodySize * 1.2 * 2, "density \(density): \(short) to \(long)")
        }
    }

    /// The disclosure shows only for text that is cut. Text of exactly the closed lines has none;
    /// one line more adds the link and nothing else, however long the text is.
    @Test func onlyCutTextGetsTheDisclosure() async throws {
        for (density, width) in Self.surfaces {
            let closed = PrettyRequestLayout(density).closedLines
            let under = try await height(request(question: lines(closed - 1)), density, width: width)
            let exact = try await height(request(question: lines(closed)), density, width: width)
            let over = try await height(request(question: lines(closed + 1)), density, width: width)
            let far = try await height(request(question: lines(200)), density, width: width)
            let line = exact - under
            #expect(line > 0, "density \(density)")
            // The link is shorter than two lines of text and the cut text gains no line.
            #expect(over > exact && over - exact < line * 2, "density \(density): \(exact) to \(over)")
            #expect(abs(far - over) <= 1, "density \(density): \(over) and \(far)")
        }
    }

    /// 200 lines of text and five 300-character choices stay inside the form's limits: the text
    /// is closed to its first lines and the choices scroll inside.
    @Test func longTextAndChoicesStayInsideTheForm() async throws {
        let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + longChoice) }
        for (density, width) in Self.surfaces {
            let layout = PrettyRequestLayout(density), metrics = PrettyMetrics(density)
            let tall = try await height(request(question: lines(200), choices: choices), density, width: width)
            let closedText = CGFloat(layout.closedLines) * (metrics.bodySize * 1.25 + 3)
            // Header, the disclosure link, spacing and padding: under 120 pt on both surfaces.
            #expect(tall <= closedText + layout.choicesHeight + 120, "density \(density): \(tall)")
            // The limit is in use: the form is taller than the choice region alone.
            #expect(tall > layout.choicesHeight)
        }
    }

    /// The region the opened text and the choices sit in takes its content's height up to its
    /// limit and no more.
    @Test func aBoundedScrollStopsAtItsLimit() async throws {
        let long = try await height(of: PrettyBoundedScroll(maxHeight: 132) {
            Text(verbatim: lines(200)).fixedSize(horizontal: false, vertical: true)
        }, width: 320)
        #expect(abs(long - 132) <= 1, "\(long)")
        let short = try await height(of: PrettyBoundedScroll(maxHeight: 132) { Text(verbatim: "One line") }, width: 320)
        #expect(short > 0 && short < 40, "\(short)")
    }

    /// A short request is not padded out to the limits.
    @Test func aShortRequestKeepsItsOwnHeight() async throws {
        for (density, width) in Self.surfaces {
            let small = try await height(request(question: "Use the fake clock for the lease test?"), density, width: width)
            #expect(small > 0 && small < 150, "density \(density): \(small)")
        }
    }
}

// MARK: - The form inside its console, on a short surface

/// The focused worker's console with the request's form, as `PrettyACPConsole` composes it.
@MainActor private func consoleWithForm(_ request: RequestPresentation) -> some View {
    ReplyHost { reply in
        PrettyACPConsole(consoleID: "w-1", name: request.workerName, client: .claude, state: .needsInput,
                         entries: [], session: NativeSession(harnessInstance: "h-1", sessionID: "s-1"),
                         request: request, reply: reply)
    }
}

/// The height a view takes when its surface offers `offered` at `width`, once measured regions
/// have settled. A view that fits answers no more than `offered`; one that overflows answers more.
@MainActor private func heightTaken(by view: some View, width: CGFloat, offered: CGFloat) async throws -> CGFloat {
    _ = NSApplication.shared
    let controller = NSHostingController(rootView: view.frame(width: width))
    controller.sizingOptions = []
    let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: offered),
                          styleMask: [.borderless], backing: .buffered, defer: false)
    window.contentViewController = controller
    window.setContentSize(NSSize(width: width, height: offered))
    for _ in 0..<6 {
        controller.view.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(60))
    }
    return controller.sizeThatFits(in: NSSize(width: width, height: offered)).height
}

@Test func aKeyboardStepStopsAtTheRegionsEnds() {
    #expect(PrettyRequestLayout.offset(from: 0, by: 56, content: 400, view: 150) == 56)
    #expect(PrettyRequestLayout.offset(from: 230, by: 56, content: 400, view: 150) == 250)
    #expect(PrettyRequestLayout.offset(from: 20, by: -56, content: 400, view: 150) == 0)
    // Content that fits does not move.
    #expect(PrettyRequestLayout.offset(from: 0, by: 56, content: 100, view: 150) == 0)
    // The floors are below the limits they give way from.
    for density in [PrettyDensity.regular, .compact, .pip] {
        let layout = PrettyRequestLayout(density)
        #expect(layout.textFloor < layout.textHeight && layout.choicesFloor < layout.choicesHeight)
    }
}

@MainActor @Suite struct PrettyRequestFormInConsoleTests {
    private static let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + longChoice) }
    private static let long = request(question: lines(200), choices: choices)

    /// Issue #72: 200 lines and five long choices in the focused worker of a 1280 × 800 cockpit.
    /// The console is offered less than the form's full height needs. It must take no more than
    /// it is offered, so the choice list ends inside the window and its last choice scrolls into
    /// view there.
    @Test func theConsoleKeepsALongFormInsideAShortSurface() async throws {
        let full = try await height(Self.long, .regular, width: 900)
        for offered in [560, 460] as [CGFloat] {
            #expect(offered < full + 150, "the surface must be short enough to press the form: \(full)")
            let taken = try await heightTaken(by: consoleWithForm(Self.long), width: 900, offered: offered)
            #expect(taken <= offered + 0.5, "offered \(offered), took \(taken)")
        }
    }

    /// With room to spare the form keeps its full height, so a tall surface still shows the
    /// approved limits.
    @Test func aTallSurfaceStillShowsTheFormAtItsLimits() async throws {
        let full = try await height(Self.long, .regular, width: 720)
        let roomy = try await heightTaken(by: ReplyHost { PrettyRequestForm(request: Self.long, context: $0) },
                                          width: 720, offered: full + 300)
        #expect(abs(roomy - full) <= 1, "\(full) and \(roomy)")
    }

    /// The form alone, pressed: it shrinks to what it is offered instead of overflowing.
    @Test func thePressedFormShrinksToItsRoom() async throws {
        for (density, width) in [(PrettyDensity.regular, 720), (.pip, 320)] as [(PrettyDensity, CGFloat)] {
            let full = try await height(Self.long, density, width: width)
            let offered = (full * 0.6).rounded()
            let taken = try await heightTaken(
                by: ReplyHost { PrettyRequestForm(request: Self.long, context: $0, density: density) },
                width: width, offered: offered)
            #expect(taken <= offered + 0.5, "density \(density): offered \(offered) of \(full), took \(taken)")
            #expect(taken > offered - 40, "density \(density): the form uses the room it has, took \(taken)")
        }
    }
}
