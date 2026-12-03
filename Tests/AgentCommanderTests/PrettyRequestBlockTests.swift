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

@MainActor @Test func keyboardChoiceNavigationUsesOfferedIDsAndStopsAtTheEnds() {
    let choices = ["allow", "ask", "deny"].map { QuestionChoice(id: $0, label: longChoice) }
    #expect(PrettyRequestForm.nextChoiceID(in: choices, from: nil, direction: 1) == "allow")
    #expect(PrettyRequestForm.nextChoiceID(in: choices, from: "allow", direction: 1) == "ask")
    #expect(PrettyRequestForm.nextChoiceID(in: choices, from: "deny", direction: 1) == "deny")
    #expect(PrettyRequestForm.nextChoiceID(in: choices, from: "allow", direction: -1) == "allow")
    #expect(PrettyRequestForm.nextChoiceID(in: choices, from: "removed", direction: -1) == "deny")
    #expect(PrettyRequestForm.nextChoiceID(in: [], from: "deny", direction: 1) == nil)
}

@MainActor @Test func typedPermissionChoicesKeepExactIDsInTheirVisibleKeyboardOrder() {
    let allow = QuestionChoice(id: "one", label: "Yes, this time", kind: .allowOnce)
    let later = QuestionChoice(id: "every", label: "Remember", kind: .allowAlways)
    let deny = QuestionChoice(id: "decline", label: "No, this time", kind: .rejectOnce)
    let denyToo = QuestionChoice(id: "partial", label: "Decline this version", kind: .rejectOnce)
    let stop = QuestionChoice(id: "never", label: "Remember my refusal", kind: .rejectAlways)
    let typed = [denyToo, stop, allow, deny, later]
    let ordered = PrettyRequestForm.presentationOrder(typed)
    #expect(ordered == [allow, later, denyToo, deny, stop])
    #expect(PrettyRequestForm.primaryChoice(in: typed) == allow.id)
    #expect(PrettyRequestForm.primaryChoice(in: [stop, later, deny]) == nil)
    #expect(PrettyRequestForm.nextChoiceID(in: ordered, from: later.id, direction: 1) == denyToo.id)

    let raw = QuestionChoice(id: "untyped", label: "Provider option")
    let mixed = [stop, raw, allow]
    #expect(PrettyRequestForm.presentationOrder(mixed) == mixed)
    #expect(PrettyRequestForm.primaryChoice(in: mixed) == stop.id)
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

// MARK: - The focused worker around the form: title bar, console, status line and message box

/// The focused worker as the cockpit draws it: `WorkerTile` with its title bar, the assignment,
/// the console with the request's form, the status line and the message box.
@MainActor private func focusedWorker(_ request: RequestPresentation) -> some View {
    let worker = WorkerPresentation(
        id: "w-1", shortID: "w-1", name: request.workerName, client: .claude, host: "build-01", platform: .localMac,
        location: "issue-72", locationIsBranch: true, task: "Review the retry policy and report what fails.",
        output: "", error: nil, state: .needsInput, isCoordinator: false, lineage: ["Retry policy", request.workerName],
        control: .held, request: request, startedAt: nil,
        session: NativeSession(harnessInstance: "h-1", sessionID: "s-1"))
    return ReplyHost { reply in
        WorkerTile(worker: worker, variant: .focused, reply: reply,
                   actions: WorkerTileActions(sendInput: { _ in true }))
    }
}

/// The height a view takes on a surface of `offered` at `width`, with the request's text closed
/// and then opened through its own disclosure, as assistive apps press it. The disclosure is
/// pressed on a tall surface, where it is in view, and the surface is then made `offered` again.
@MainActor private func heightsTaken(by view: some View, width: CGFloat, offered: CGFloat) async throws -> (closed: CGFloat, open: CGFloat) {
    _ = NSApplication.shared
    let controller = NSHostingController(rootView: view.frame(width: width))
    controller.sizingOptions = []
    let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: offered),
                          styleMask: [.borderless], backing: .buffered, defer: false)
    window.contentViewController = controller
    func settle(height: CGFloat) async throws {
        window.setContentSize(NSSize(width: width, height: height))
        for _ in 0..<8 {
            controller.view.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(60))
        }
    }
    try await settle(height: offered)
    let closed = controller.sizeThatFits(in: NSSize(width: width, height: offered)).height

    try await settle(height: 1400)
    (NSApp as NSObject).perform(NSSelectorFromString("accessibilitySetValue:forAttribute:"), with: true as NSNumber, with: "AXEnhancedUserInterface" as NSString)
    _ = controller.view.accessibilityChildren()
    try await Task.sleep(for: .milliseconds(300))
    var nodes: [MultiplayerAXNode] = []
    MultiplayerAX.tree(controller.view, into: &nodes)
    let link = try #require(nodes.first { $0.label == "Whole request text" }?.object)
    _ = link.perform(NSSelectorFromString("accessibilityPerformPress"))
    try await settle(height: offered)
    let open = controller.sizeThatFits(in: NSSize(width: width, height: offered)).height
    window.contentViewController = nil
    return (closed, open)
}

/// The order a filling console gives its height up in, as plain values.
@Test func theFormTakesNoMoreThanTheConsoleHas() {
    let fit = PrettyFormFit(floor: 280, ideal: 680)
    func form(_ room: CGFloat) -> CGFloat { PrettyRequestLayout.formHeight(room: room, transcriptFloor: 120, fit: fit) }
    // Room to spare: the form has its limits and the transcript the rest.
    #expect(form(900) == 680)
    // Less room: the transcript keeps 120 pt and the form shrinks towards its floors.
    #expect(form(600) == 480)
    #expect(form(400) == 280)
    // Less than the floors and 120 pt: the form keeps its floors and the transcript gives way.
    #expect(form(340) == 280)
    #expect(form(280) == 280)
    // Less than the floors: the form has all the room, and scrolls as a whole inside it.
    #expect(form(150) == 150)
    #expect(form(0) == 0 && form(-20) == 0)
    // It is never given more than the room, with or without a report from the form.
    for room in stride(from: CGFloat(0), through: 1000, by: 37) {
        #expect(form(room) <= room)
        #expect(PrettyRequestLayout.formHeight(room: room, transcriptFloor: 120, fit: nil) <= room)
    }
}

@MainActor @Suite struct PrettyRequestFormInFocusedWorkerTests {
    private static let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + String(repeating: "x", count: 345)) }
    private static let long = request(question: lines(200), choices: choices)

    /// Issue #72: 200 lines and five 345-character choices in the whole focused worker, with its
    /// title bar, assignment, status line and message box. 583 pt is what a 1280 × 800 cockpit
    /// leaves the worker under its toolbar, run header and section bar; 375 pt is what the
    /// smallest window (800 × 540) leaves it. The worker must take no more than it is offered
    /// with the request's text closed or opened, so its message box ends inside the window.
    @Test func theFocusedWorkerStaysInsideItsSurface() async throws {
        for (width, offered) in [(900, 583), (900, 480), (420, 583), (420, 375)] as [(CGFloat, CGFloat)] {
            let taken = try await heightsTaken(by: focusedWorker(Self.long), width: width, offered: offered)
            #expect(taken.closed <= offered + 0.5, "closed at \(width) × \(offered): took \(taken.closed)")
            #expect(taken.open <= offered + 0.5, "opened at \(width) × \(offered): took \(taken.open)")
        }
    }
}

@MainActor private final class PrettyApprovalProbe {
    var drafts: [String: String] = [:]
    var answers: [(String, String)] = []
}

private struct PrettyApprovalHost: View {
    let approval: RequestPresentation
    let density: PrettyDensity
    let probe: PrettyApprovalProbe
    var showsOwnerDetail = false
    @FocusState private var focus: WindowFocusTarget?
    var body: some View {
        let context = ReplyContext(draft: { id in
            Binding(get: { probe.drafts[id] ?? "" }, set: { probe.drafts[id] = $0 })
        }, focus: WindowFocus($focus).replies, sending: [], isOnline: true, send: { request in
            probe.answers.append((request.id, probe.drafts[request.id] ?? ""))
        })
        PrettyRequestForm(request: approval,
                          context: showsOwnerDetail ? context.showing(detail: NeedsYouToolCallCard.slot) : context,
                          density: density)
            .fixedSize(horizontal: false, vertical: true)
    }
}

@MainActor @Test func prettyToolEvidenceDisclosesAndKeepsOriginalChoice() async throws {
    for (density, width) in [(PrettyDensity.regular, 780.0), (.compact, 420.0), (.pip, 320.0)] {
        _ = NSApplication.shared
        let probe = PrettyApprovalProbe()
        var exact = request(id: "q-exact-approval", question: "Approve this write?", choices: [
            QuestionChoice(id: "allow-exact", label: "Allow this write"), QuestionChoice(id: "deny-exact", label: "Refuse this write")])
        exact.toolCall = QuestionToolCall(tool: "acme.jira.create_issue", version: 3,
                                         description: "Creates the specified issue.", project: "/tmp/exact-relay",
                                         arguments: .object(["summary": .string("Verify exactly this issue")]), digest: "sha256:exact-fixture")
        let host = NSHostingView(rootView: ThemeCanvas { PrettyApprovalHost(approval: exact, density: density, probe: probe) }
            .frame(width: width, height: 1000, alignment: .top))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: 1000),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        defer { window.contentView = nil }
        (NSApp as NSObject).perform(NSSelectorFromString("accessibilitySetValue:forAttribute:"),
                                    with: true as NSNumber, with: "AXEnhancedUserInterface" as NSString)
        func nodes() async throws -> [MultiplayerAXNode] {
            for _ in 0..<4 {
                host.layoutSubtreeIfNeeded()
                _ = host.accessibilityChildren()
                try await Task.sleep(for: .milliseconds(70))
            }
            var nodes: [MultiplayerAXNode] = []
            MultiplayerAX.tree(host, into: &nodes)
            return nodes
        }
        let press = NSSelectorFromString("accessibilityPerformPress")
        let visible = try await nodes()
        #expect(visible.filter { $0.label == "The call that would run" }.count == 1)
        let disclosure = "The call request q-exact-approval approves"
        let collapse = try #require(visible.first { $0.label == disclosure }?.object)
        _ = collapse.perform(press)
        let closed = try await nodes()
        #expect(!closed.contains { $0.label == "The call that would run" })
        let open = try #require(closed.first { $0.label == disclosure }?.object)
        _ = open.perform(press)
        let opened = try await nodes()
        #expect(opened.filter { $0.label == "The call that would run" }.count == 1)
        #expect(opened.contains { ($0.label + $0.value).contains("acme.jira.create_issue") })
        #expect(opened.contains { ($0.label + $0.value).contains("Verify exactly this issue") })
        #expect(probe.answers.isEmpty)
        let deny = try #require(opened.first { $0.label.contains("Refuse this write") && $0.role == "AXButton" }?.object)
        _ = deny.perform(press)
        #expect(probe.answers.count == 1)
        #expect(probe.answers.first?.0 == "q-exact-approval" && probe.answers.first?.1 == "deny-exact")
    }
}

/// What the wall tile's request routes were asked to open, in order.
@MainActor private final class WallRequestRouteProbe {
    var opened: [RequestPresentation] = []
}

/// The wall tile as the cockpit window composes it (`CockpitScreen.tile`), around an approval that
/// names its tool call. The Agents actions come from the window's intents. Open request is bound
/// to the worker's own request. The tile gets no reply context, and `SystemPlugins.workerConsole`
/// draws the `WorkerTile`. A second pending request from the same worker is the decoy: the tile
/// offers a route to it, and Open request must not take it.
@MainActor @Test func aWallTileShowsItsApprovalReadOnlyAndOpensThatRequestOnce() async throws {
    var exact = request(id: "q-wall-exact", question: "Approve this write?", choices: [
        QuestionChoice(id: "allow-write", label: "Allow this write"), QuestionChoice(id: "deny-write", label: "Refuse this write")])
    exact.toolCall = QuestionToolCall(tool: "acme.jira.create_issue", version: 3,
                                     project: "/tmp/exact-relay", arguments: .object(["summary": .string("Only this issue")]),
                                     digest: "sha256:wall-exact-fixture")
    var decoy = request(id: "q-wall-decoy", question: "Approve the other write?", choices: [
        QuestionChoice(id: "allow-other", label: "Allow the other write"), QuestionChoice(id: "deny-other", label: "Refuse the other write")])
    decoy.toolCall = QuestionToolCall(tool: "acme.jira.delete_issue", version: 1,
                                     project: "/tmp/decoy-relay", arguments: .object(["summary": .string("Never this issue")]),
                                     digest: "sha256:wall-decoy-fixture")
    var worker = WorkerPresentation(
        id: "w-1", shortID: "w-1", name: exact.workerName, client: .claude, host: "build-01", platform: .localMac,
        location: "issue-391", locationIsBranch: true, task: "Review the retry policy and report what fails.",
        output: "", error: nil, state: .needsInput, isCoordinator: false, lineage: ["Retry policy", exact.workerName],
        control: .held, request: exact, startedAt: nil,
        session: NativeSession(harnessInstance: "h-1", sessionID: "s-1"))
    worker.pendingRequests = [exact, decoy]

    // The window's intents, from the fixture store: an answer or a follow-up would be recorded there.
    let store = PreviewStore(scenario: .coordinatorWall)
    let answersBefore = store.answers, resolvedBefore = store.resolvedLog, typedBefore = store.typed
    let probe = WallRequestRouteProbe()
    var tileActions = SystemPlugins.workerConsoleActions(
        for: worker, variant: .wall, in: DesignFixture.actions(for: store), ui: store.ui,
        allowsControl: SystemPlugins.providerAllowsControl(for: worker),
        openWorker: {}, focusWorker: {}, confirmStop: {},
        openBlockingRequest: { request in probe.opened.append(request) })
    // As the window binds them: the worker's first request, and its next one in the status line.
    tileActions.openRequest = worker.request.map { request in { probe.opened.append(request) } }
    tileActions.openFurtherRequest = worker.allRequests.dropFirst().first.map { request in { probe.opened.append(request) } }

    let view = ThemeCanvas {
        SystemPlugins.workerConsole(for: worker, variant: .wall, identityOnly: false, isKeyFocused: false,
                                    reply: nil, actions: tileActions, menuPresented: .constant(false),
                                    source: nil, providerSession: nil, actionAccessory: nil)
            .frame(width: 420, height: 840)
    }
    let tree = try await MultiplayerAX.nodes(of: view, width: 420) { nodes in
        let link = nodes.first { $0.label == "Open request" && $0.role == "AXButton" }
        _ = link?.object?.perform(NSSelectorFromString("accessibilityPerformPress"))
    }
    func text(_ node: MultiplayerAXNode) -> String { node.label + node.value }

    // This is the tile, with its status line, and its linked block is the worker's first request.
    #expect(tree.contains { $0.role == "AXButton" && $0.label == "View request q-wall-exact from \(worker.name)" })
    #expect(tree.contains { $0.label == "Request q-wall-exact" })
    #expect(tree.filter { $0.label == "Open request" && $0.role == "AXButton" }.count == 1)

    // The call, read-only: its tool and its arguments, once.
    #expect(tree.filter { $0.label == "The call that would run" }.count == 1)
    #expect(tree.contains { text($0).contains("acme.jira.create_issue") })
    #expect(tree.contains { text($0).contains("Only this issue") })

    // The original choices are text. The wall offers no answer: no choice button, no reply field.
    for choice in ["Allow this write", "Refuse this write"] {
        #expect(tree.contains { $0.role != "AXButton" && text($0).contains(choice) }, "\(choice) is not shown as text")
        #expect(!tree.contains { $0.role == "AXButton" && text($0).contains(choice) }, "\(choice) is a button")
    }
    #expect(!tree.contains { $0.role == "AXButton" && $0.label.contains("Send reply") })
    #expect(!tree.contains { ["AXTextField", "AXTextArea"].contains($0.role) && $0.label.contains("Reply") })

    // The decoy is reachable only by its own status-line action, and none of it is drawn.
    #expect(tree.contains { $0.role == "AXButton" && $0.label == "Show the next of 2 pending requests from \(worker.name)" })
    #expect(!tree.contains { text($0).contains("q-wall-decoy") || text($0).contains("Never this issue")
        || text($0).contains("the other write") })

    // One press of Open request routes the exact request once, and sends nothing.
    #expect(probe.opened.map(\.id) == ["q-wall-exact"])
    #expect(probe.opened == [exact])
    #expect(store.answers == answersBefore && store.resolvedLog == resolvedBefore && store.typed == typedBefore)
}

/// The coordinator console around three waiting requests: one that names no call, then two write
/// approvals. The first approval is the linked block; the other two keep their notices. Open
/// request routes that exact approval once, and the coordinator offers no answer to it.
@MainActor @Test func theCoordinatorShowsItsFirstApprovalReadOnlyAndOpensThatRequestOnce() async throws {
    let plain = request(id: "q-coord-plain", question: "Which branch should the fix target?")
    var exact = request(id: "q-coord-exact", question: "Approve this write?", choices: [
        QuestionChoice(id: "allow-write", label: "Allow this write"), QuestionChoice(id: "deny-write", label: "Refuse this write")])
    exact.toolCall = QuestionToolCall(tool: "acme.jira.create_issue", version: 3,
                                     project: "/tmp/exact-relay", arguments: .object(["summary": .string("Only this issue")]),
                                     digest: "sha256:coord-exact-fixture")
    var decoy = request(id: "q-coord-decoy", question: "Approve the other write?", choices: [
        QuestionChoice(id: "allow-other", label: "Allow the other write"), QuestionChoice(id: "deny-other", label: "Refuse the other write")])
    decoy.toolCall = QuestionToolCall(tool: "acme.jira.delete_issue", version: 1,
                                     project: "/tmp/decoy-relay", arguments: .object(["summary": .string("Never this issue")]),
                                     digest: "sha256:coord-decoy-fixture")
    let coordinator = WorkerPresentation(
        id: "w-0", shortID: "w-0", name: "Coordinator", client: .claude, host: "build-01", platform: .localMac,
        location: "issue-391", locationIsBranch: true, task: "Coordinate the retry policy review.",
        output: "", error: nil, state: .running, isCoordinator: true, lineage: ["Retry policy"],
        control: .held, request: nil, startedAt: nil,
        session: NativeSession(harnessInstance: "h-0", sessionID: "s-0"))
    let probe = WallRequestRouteProbe()

    let view = ThemeCanvas {
        CoordinatorConsole(coordinator: coordinator, assignment: "", startedAt: nil,
                           awaiting: [plain, exact, decoy],
                           openRequest: { request in probe.opened.append(request) })
            .frame(width: 520, height: 900)
    }
    let tree = try await MultiplayerAX.nodes(of: view, width: 520) { nodes in
        let link = nodes.first { $0.label == "Open request" && $0.role == "AXButton" }
        _ = link?.object?.perform(NSSelectorFromString("accessibilityPerformPress"))
    }
    func text(_ node: MultiplayerAXNode) -> String { node.label + node.value }

    // One linked block, for the first approval, with its call once.
    #expect(tree.contains { $0.label == "Request q-coord-exact" })
    #expect(tree.filter { $0.label == "Open request" && $0.role == "AXButton" }.count == 1)
    #expect(tree.filter { $0.label == "The call that would run" }.count == 1)
    #expect(tree.contains { text($0).contains("acme.jira.create_issue") })
    #expect(tree.contains { text($0).contains("Only this issue") })

    // Its choices are text, and the coordinator holds no answer to it.
    for choice in ["Allow this write", "Refuse this write"] {
        #expect(tree.contains { $0.role != "AXButton" && text($0).contains(choice) }, "\(choice) is not shown as text")
        #expect(!tree.contains { $0.role == "AXButton" && text($0).contains(choice) }, "\(choice) is a button")
    }
    #expect(!tree.contains { $0.role == "AXButton" && $0.label.contains("Send reply") })
    #expect(!tree.contains { ["AXTextField", "AXTextArea"].contains($0.role) && $0.label.contains("Reply") })

    // The linked request has no second notice. The other two keep theirs, and none of the
    // decoy's call or choices is drawn.
    func notice(_ id: String) -> Bool {
        tree.contains { $0.role == "AXButton" && $0.label == "\(exact.workerName) needs input. Show request \(id)." }
    }
    #expect(!notice("q-coord-exact"))
    #expect(notice("q-coord-plain") && notice("q-coord-decoy"))
    #expect(!tree.contains { text($0).contains("Never this issue") || text($0).contains("the other write") })

    // One press of Open request routes the exact request once.
    #expect(probe.opened == [exact])
}

@MainActor @Test func contributedApprovalDetailKeepsTheOfferedDecisionID() async throws {
    let probe = PrettyApprovalProbe()
    var exact = request(id: "q-contributed", question: "Approve this write?", choices: [
        QuestionChoice(id: "deny", label: "Refuse", kind: .rejectOnce),
        QuestionChoice(id: "allow", label: "Approve", kind: .allowOnce),
    ])
    exact.toolCall = QuestionToolCall(tool: "acme.jira.create_issue", version: 3,
                                     project: "/tmp/exact-relay",
                                     arguments: .object(["summary": .string("The exact owner-supplied argument")]),
                                     digest: "sha256:contributed-fixture",
                                     presentation: .init(urgency: .urgent, allow: "Write QA note",
                                                         deny: "Keep notes unchanged"))
    let view = ThemeCanvas {
        PrettyApprovalHost(approval: exact, density: .regular, probe: probe, showsOwnerDetail: true)
            .frame(width: 780)
    }
    let nodes = try await MultiplayerAX.nodes(of: view, width: 780) { nodes in
        let refusal = nodes.first { $0.role == "AXButton" && $0.label.contains("Keep notes unchanged") }
        _ = refusal?.object?.perform(NSSelectorFromString("accessibilityPerformPress"))
    }
    #expect(nodes.filter { $0.label == "The call that would run" }.count == 1)
    #expect(nodes.contains { ($0.label + $0.value).contains("The exact owner-supplied argument") })
    #expect(nodes.contains { $0.role == "AXButton" && $0.label.contains("Write QA note") })
    #expect(probe.answers.count == 1)
    #expect(probe.answers.first?.0 == "q-contributed" && probe.answers.first?.1 == "deny")
}
