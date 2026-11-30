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

private func request(id: String = "q-237", question: String, choices: [QuestionChoice] = [],
                     disconnected: String? = nil) -> RequestPresentation {
    var request = RequestPresentation(
        id: id, shortID: id, question: question, workerID: "w-1", workerName: "Retry policy review",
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
    /// The linked block's limits in a console of some height. Nil takes the role's.
    var layout: PrettyRequestLayout? = nil
    @FocusState private var focus: String?
    @State private var drafts: [String: String] = [:]

    var body: some View {
        let reply = ReplyContext(
            draft: { id in Binding(get: { drafts[id] ?? "" }, set: { drafts[id] = $0 }) },
            focus: $focus, sending: [], isOnline: true, send: { _ in })
        PrettyRequestForm(request: request, context: linked ? nil : reply, density: density,
                          open: linked ? {} : nil, layout: layout)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// The block's laid-out height at a width, once its measured regions have settled.
@MainActor private func height(_ request: RequestPresentation, _ density: PrettyDensity, width: CGFloat,
                               linked: Bool = false, layout: PrettyRequestLayout? = nil) async throws -> CGFloat {
    _ = NSApplication.shared
    let host = NSHostingView(rootView: BlockHost(request: request, density: density, linked: linked, layout: layout)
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

// MARK: The linked block on a wall tile and the coordinator

@Test func aLinkedBlockIsSizedFromItsConsole() {
    let line = PrettyRequestLayout.lineHeight(.compact)
    // A console too short for one whole line names the request and its route in one row.
    #expect(PrettyRequestLayout.linked(.compact, consoleHeight: 0, hasChoices: false).isSummary)
    #expect(PrettyRequestLayout.linked(.compact, consoleHeight: 160, hasChoices: false).isSummary)
    // The shortest wall tile (a 250 pt row leaves its console about 200 pt) shows the text.
    let shortest = PrettyRequestLayout.linked(.compact, consoleHeight: 200, hasChoices: false)
    #expect(shortest.closedLines == 1 && !shortest.isSummary)
    // Choices take half the room, so they need a taller console than the text alone.
    #expect(PrettyRequestLayout.linked(.compact, consoleHeight: 200, hasChoices: true).isSummary)
    let tile = PrettyRequestLayout.linked(.compact, consoleHeight: 320, hasChoices: true)
    #expect(tile.closedLines >= 2 && tile.choicesHeight >= line)
    // Opened text scrolls in the room its closed lines had: opening never grows the block past it.
    for height in stride(from: CGFloat(160), through: 1200, by: 40) {
        for density in [PrettyDensity.regular, .compact] {
            for hasChoices in [false, true] {
                let layout = PrettyRequestLayout.linked(density, consoleHeight: height, hasChoices: hasChoices)
                let role = PrettyRequestLayout(density)
                let room = height * PrettyRequestLayout.linkedShare - PrettyRequestLayout.linkedFrame(density)
                #expect(layout.closedLines <= role.closedLines && layout.evidenceHeight <= role.evidenceHeight
                        && layout.choicesHeight <= role.choicesHeight)
                #expect(layout.isSummary || layout.evidenceHeight + layout.choicesHeight <= room + 0.5)
                #expect(layout.isSummary
                        || CGFloat(layout.closedLines) * PrettyRequestLayout.lineHeight(density) <= layout.evidenceHeight + 0.5
                        || layout.closedLines == role.closedLines)
            }
        }
    }
    // A tall coordinator gives the block the role's own limits and no more.
    let tall = PrettyRequestLayout.linked(.regular, consoleHeight: 2000, hasChoices: true)
    #expect(tall == PrettyRequestLayout(.regular))
}

@Test func aWallTileLinksItsOwnRequestOnlyWithARoute() {
    let pending = request(question: "Use the fake clock?")
    #expect(WorkerTile.linkedRequest(pending, hasRoute: true)?.id == pending.id)
    #expect(WorkerTile.linkedRequest(pending, hasRoute: false) == nil)
    #expect(WorkerTile.linkedRequest(nil, hasRoute: true) == nil)
}

@MainActor @Test func theCoordinatorLinksItsOwnRequestByExactIDAndKeepsTheOtherNotices() {
    let own = request(id: "q-coordinator", question: "Merge the retry branch?")
    let other = request(id: "q-worker", question: "Run the lease tests?")
    // Its own request, among those it routes: the block draws it and its notice goes.
    let linked = CoordinatorConsole.linkedRequest(own: own, awaiting: [other, own])
    #expect(linked?.id == "q-coordinator")
    #expect(CoordinatorConsole.notices(awaiting: [other, own], linked: linked).map(\.id) == ["q-worker"])
    // A request the console has no route for is not linked, and every notice stays.
    #expect(CoordinatorConsole.linkedRequest(own: own, awaiting: [other]) == nil)
    #expect(CoordinatorConsole.notices(awaiting: [other], linked: nil).map(\.id) == ["q-worker"])
    // A coordinator that asks nothing keeps a notice for each waiting worker.
    #expect(CoordinatorConsole.linkedRequest(own: nil, awaiting: [other, own]) == nil)
    #expect(CoordinatorConsole.notices(awaiting: [other, own], linked: nil).count == 2)
}

@MainActor @Suite struct PrettyRequestBlockLayoutTests {
    /// The linked block stays inside its share of the console at every height a wall tile or the
    /// coordinator has, with 200 lines of text and five long choices, so the surface keeps its
    /// size and its transcript keeps the rest.
    @Test func theLinkedBlockStaysInsideItsShareOfTheConsole() async throws {
        let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + longChoice) }
        let cases: [(PrettyDensity, CGFloat, CGFloat)] = [(.compact, 300, 200), (.compact, 360, 320), (.compact, 440, 520),
                                                          (.regular, 420, 400), (.regular, 560, 760)]
        for (density, width, console) in cases {
            for offered in [[], choices] {
                let layout = PrettyRequestLayout.linked(density, consoleHeight: console, hasChoices: !offered.isEmpty)
                let tall = try await height(request(question: longEvidence, choices: offered), density, width: width,
                                            linked: true, layout: layout)
                // The console adds 7 or 10 pt above and below the block.
                let padding: CGFloat = density == .regular ? 20 : 14
                #expect(tall + padding <= console * PrettyRequestLayout.linkedShare + 0.5,
                        "density \(density), console \(console), choices \(offered.count): \(tall)")
                #expect(tall > 0)
            }
        }
    }

    /// The summary row is one line high: who asks, the ID and the route.
    @Test func theSummaryRowIsOneLine() async throws {
        let layout = PrettyRequestLayout.linked(.compact, consoleHeight: 120, hasChoices: true)
        #expect(layout.isSummary)
        let row = try await height(request(question: longEvidence, choices: [QuestionChoice(id: "a", label: longChoice)]),
                                   .compact, width: 300, linked: true, layout: layout)
        #expect(row > 0 && row <= 48, "\(row)")
    }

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
