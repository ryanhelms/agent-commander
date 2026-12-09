import SwiftUI

// CONSOLE VIEWS — the one place a console's view is chosen.
//
// Every surface that shows a worker's or the coordinator's conversation draws it through
// `ConsoleHost`: the wall tile, the focused worker, the coordinator, the PiP, the queue inspector
// and the structured console of a provider session (`PrettyACPConsole`). The host asks
// `ConsoleViews` for the view and hands it a `ConsoleViewInput`. Pretty is the only registered
// view, so there is no menu, setting or stored choice.
//
//   Values     ConsoleViewInput     what a surface gives a view to draw
//              ConsoleEmptyStatement what a console says while it has nothing to show
//              ConsoleViewEntry     one registered view: an ID, a name, a symbol and its builder
//   Registry   ConsoleViews         the registered views, and the one every console draws
//   Organism   ConsoleHost          draws `ConsoleViews.current` for an input
//
// To add a view: write it to draw from a `ConsoleViewInput`, add its entry to
// `ConsoleViews.registered`, and decide in `ConsoleViews.current` how one is chosen. No surface
// changes.

/// What a console says while it has nothing to show.
struct ConsoleEmptyStatement: Equatable {
    var title: String
    var detail: String
    /// The worker's assignment, shown under the title where the surface has no other place for
    /// it (a wall tile). Nil elsewhere.
    var task: String? = nil

    static func resolve(for input: ConsoleViewInput, repliedBeforeFirstEvent: Bool) -> ConsoleEmptyStatement? {
        guard !repliedBeforeFirstEvent,
              !PrettyContent.isPresentable(entries: input.entries, rawOutput: input.rawOutput) else { return nil }
        return input.entries.isEmpty ? input.waiting ?? .waiting(for: input.name) : .unreadable(for: input.name)
    }

    /// A console whose worker has sent nothing yet.
    static func waiting(for name: String, task: String? = nil) -> ConsoleEmptyStatement {
        ConsoleEmptyStatement(title: "Waiting for first output",
                              detail: "\(name) has not sent any output yet.",
                              task: task.flatMap { $0.contains { !$0.isWhitespace } ? $0 : nil })
    }

    /// A console whose worker sent entries, none of which has anything to read.
    static func unreadable(for name: String) -> ConsoleEmptyStatement {
        ConsoleEmptyStatement(title: "Nothing readable yet",
                              detail: "\(name) has sent only empty records. Inspect the source to see them.")
    }
}

/// Everything a surface knows about one console. A view draws from this and from the shared
/// stores in the environment; it asks the surface for nothing else.
struct ConsoleViewInput {
    /// The stable worker or coordinator ID.
    let consoleID: String
    /// Who the console belongs to, for the words of an empty console.
    let name: String
    let entries: [TranscriptEntry]
    /// Output of a worker with no structured transcript. Drawn verbatim when `entries` is empty.
    var rawOutput: String = ""
    let density: PrettyDensity
    var horizontalInset: CGFloat = 12
    /// The open tool call of a worker waiting for the developer's reply, which reads as awaiting
    /// approval. Nil everywhere else, so every call keeps the status its result gives it.
    var awaitingToolID: String? = nil
    /// Who approves that call when it is not the developer. Nil reads "Needs your approval".
    var approvalOwner: WorkerInputOwner? = nil
    /// The call the pending permission names by exact ID.
    var exactApprovalToolID: String? = nil
    /// The requests the parent surface can act on and how, for a line's targeted actions.
    var stories = ActivityStoryContext()
    /// A request's workflow linked over the whole transcript, on a surface showing a recent window.
    var anchor: CommanderWorkflow? = nil
    /// The surface is bounded (the PiP): `entries` is the current turn, cut to its recent part.
    var showsRecent = false
    /// What the surface knows about the turn in progress. Nil draws no spinner and no last line.
    var live: PrettyLive? = nil
    /// True only for a stopped, bound ACP worker. Its complete console may recover one retained
    /// stop reason when no transcript is available.
    var stoppedACP = false
    /// The console is a coordinator's: its report is the run's result.
    var reportsAsCoordinator = false
    /// The jobs this console's calls started.
    var background: [BackgroundJob] = []
    /// What the console says before its worker's first entry. Nil says it is waiting for `name`.
    var waiting: ConsoleEmptyStatement? = nil
}

/// One way to draw a console.
struct ConsoleViewEntry: Identifiable {
    let id: String
    let title: String
    let symbol: String
    let body: @MainActor (ConsoleViewInput) -> AnyView
}

extension ConsoleViewEntry {
    /// The conversation view: prompts, replies, tool calls as sentences, and a worker's
    /// unstructured output verbatim.
    static let pretty = ConsoleViewEntry(id: "pretty", title: "Pretty", symbol: "text.bubble") { input in
        AnyView(PrettyConsole(input: input))
    }
}

/// The registered console views. Every console draws `current`.
@MainActor
enum ConsoleViews {
    static let registered: [ConsoleViewEntry] = [.pretty]

    /// The view every console draws: the first registered one.
    static var current: ConsoleViewEntry { registered[0] }
}

/// Draws one console in the registered view. Surfaces place it and size it; they never name a view.
struct ConsoleHost: View {
    let input: ConsoleViewInput

    init(_ input: ConsoleViewInput) {
        self.input = input
    }

    var body: some View {
        ConsoleViews.current.body(input)
    }
}

extension ConsoleHost {
    /// A worker's or coordinator's console: its transcript, its unstructured output and the jobs
    /// its calls started. `waiting` replaces the words of a console with nothing to show yet.
    init(worker: WorkerPresentation, density: PrettyDensity, horizontalInset: CGFloat = 12,
         live: PrettyLive? = nil, reportsAsCoordinator: Bool = false, waiting: ConsoleEmptyStatement? = nil) {
        self.init(ConsoleViewInput(consoleID: worker.id, name: worker.name, entries: worker.console.transcript,
                                   rawOutput: worker.output, density: density, horizontalInset: horizontalInset,
                                   live: live, reportsAsCoordinator: reportsAsCoordinator,
                                   background: worker.console.backgroundJobs, waiting: waiting))
    }

    /// The asking worker's console in the PiP: its current turn, cut to the recent part, with its
    /// jobs. A worker with no structured transcript shows the tail of its output.
    init(request: RequestPresentation, density: PrettyDensity, horizontalInset: CGFloat = 12,
         live: PrettyLive? = nil) {
        let console = request.console
        let hasEntries = !console.contextEntries.isEmpty
        self.init(ConsoleViewInput(consoleID: request.workerID, name: request.workerName,
                                   entries: hasEntries ? console.prettyEntries : [],
                                   rawOutput: request.contextTail.joined(separator: "\n"), density: density,
                                   horizontalInset: horizontalInset, showsRecent: hasEntries, live: live,
                                   background: console.workerBackgroundJobs))
    }
}
