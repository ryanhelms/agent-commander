import AppKit
import SwiftUI

// COMPONENT CONTRACTS and the terminal leaf.
// Components receive these values and emit targeted actions. Feature adapters project them
// from service state. Design fixtures build the same values directly.

// MARK: - Shared vocabulary

enum Tone: Equatable {
    case working, attention, failure, focus, neutral

    var color: Color {
        switch self {
        case .working: Palette.working
        case .attention: Palette.attention
        case .failure: Palette.failure
        case .focus: Palette.focus
        case .neutral: Palette.secondary
        }
    }
}

enum AgentClient: Equatable {
    case claude, codex, mcp, other(String)

    nonisolated var displayName: String {
        switch self {
        case .claude: "Claude Code"
        case .codex: "Codex"
        case .mcp: "MCP client"
        case .other(let id): id.isEmpty ? "Agent" : ClientIdentity.source?.displayName(forCustomID: id) ?? id
        }
    }
}

/// Task progress. Human attention (a pending request) is folded in only for the label; the request
/// itself stays a separate value on the worker. A lost connection is reported ahead of a pending
/// request: the request is still shown beside it, but it cannot be answered until the service has
/// reconciled the worker, so "Needs input" would promise an action that is not available.
enum TaskState: Equatable {
    case running, working, idle, needsInput, starting, stopping, completed, failed, stopped
    case disconnected
    case unknown(String)

    /// A turn is in progress: the worker is starting, running or working.
    var isActiveTurn: Bool {
        switch self {
        case .running, .working, .starting: true
        default: false
        }
    }

    /// The service's worker state for a lost connection. A contract value.
    static let apiDisconnected = "disconnected"

    init(api: String, hasPendingRequest: Bool = false) {
        if api.lowercased() == Self.apiDisconnected { self = .disconnected; return }
        if hasPendingRequest { self = .needsInput; return }
        switch api.lowercased() {
        case "running": self = .running
        case "working": self = .working
        case "idle": self = .idle
        case "waiting": self = .needsInput
        case "starting": self = .starting
        case "stopping": self = .stopping
        case "completed": self = .completed
        case "failed": self = .failed
        case "stopped": self = .stopped
        default: self = .unknown(api)
        }
    }

    var label: String {
        switch self {
        case .running: "Running"
        case .working: "Working"
        case .idle: "Idle"
        case .needsInput: "Needs input"
        case .starting: "Starting"
        case .stopping: "Stopping"
        case .completed: "Completed"
        case .failed: "Failed"
        case .stopped: "Stopped"
        case .disconnected: "Disconnected"
        case .unknown(let raw): raw.isEmpty ? "Unknown" : raw.capitalized
        }
    }

    var tone: Tone {
        switch self {
        case .running, .working, .completed: .working
        case .needsInput, .starting, .stopping, .disconnected: .attention
        case .failed: .failure
        case .idle, .stopped, .unknown: .neutral
        }
    }

    /// One-cell mark shown beside the lowercase label in terminal status lines.
    var glyph: String {
        switch self {
        case .running, .working: "●"
        case .idle: "○"
        case .needsInput: "?"
        case .starting, .stopping: "…"
        case .completed: "✓"
        case .failed: "✗"
        case .stopped: "■"
        case .disconnected: "!"
        case .unknown: "·"
        }
    }

    /// Terminal ink for the state. Always shown with `glyph` and the label.
    var ink: Color {
        switch tone {
        case .working: Term.green
        case .attention: Term.amber
        case .failure: Term.red
        case .focus: Term.cyan
        case .neutral: Term.dim
        }
    }

    /// Distinct symbol used when Differentiate Without Color is on.
    var symbol: String {
        switch self {
        case .running, .working: "circle.fill"
        case .idle: "pause.circle"
        case .needsInput: "questionmark.circle.fill"
        case .starting, .stopping: "clock"
        case .completed: "checkmark.circle.fill"
        case .failed: "exclamationmark.circle.fill"
        case .stopped: "stop.circle"
        case .disconnected: "bolt.slash.fill"
        case .unknown: "questionmark.diamond"
        }
    }
}

/// Terminal input ownership as the interface can truthfully state it today. The API has no lease,
/// so production always reports `.observing`; `.held` exists for the design fixture and the future lease.
enum InputControl: Equatable {
    case observing(holder: String)
    case held
}

/// The platform a terminal executes on. It comes only from explicit platform metadata for the
/// execution host. It is never derived from a host name, a branch or the transport, so a host
/// without that metadata is `.unknown` and renders neutrally.
enum HostPlatform: Equatable {
    /// This Mac: the terminal runs on the machine Commander runs on.
    case localMac
    /// Another Mac, reached over SSH.
    case remoteMac
    /// A Linux host, reached over SSH.
    case remoteLinux
    /// No platform metadata for this host.
    case unknown

    var isRemote: Bool { self == .remoteMac || self == .remoteLinux }

    /// Spoken and tooltip name of the platform.
    var label: String {
        switch self {
        case .localMac: "macOS, this Mac"
        case .remoteMac: "macOS over SSH"
        case .remoteLinux: "Linux over SSH"
        case .unknown: "platform not reported"
        }
    }
}

// MARK: - Presentation values

/// One choice offered with a request: the ID the reply must carry and the label to show.
struct QuestionChoice: Decodable, Identifiable, Hashable, Sendable {
    enum Kind: String, Hashable, Sendable {
        case allowOnce = "allow_once", allowAlways = "allow_always"
        case rejectOnce = "reject_once", rejectAlways = "reject_always"
    }

    let id: String
    let label: String
    let kind: Kind?

    init(id: String, label: String, kind: Kind? = nil) {
        self.id = id
        self.label = label
        self.kind = kind
    }

    init(from decoder: Decoder) throws { try self.init(projection: AGUIValue(from: decoder)) }
}

/// The exact call a `tool_approval` request approves (Go: `service.ToolCallApproval`). The digest
/// binds the approval to this one call: its run, worker, tool, version, project and arguments.
struct QuestionToolCall: Equatable, Sendable {
    /// The tool's ID, such as `acme.jira.create_issue`.
    let tool: String
    let version: Int
    /// What the tool says it does. The plugin's own text.
    let description: String
    /// The absolute path of the checkout the call would write in.
    let project: String
    /// The arguments, exactly as the call carries them. An object.
    let arguments: AGUIValue
    let digest: String
    /// How the plugin that owns the tool asks for the approval to be shown (Go:
    /// `service.ToolApprovalPresentation`). Nil when the plugin gave none, and when what it gave
    /// can't be read: the approval then shows with the host's own words.
    var presentation: Presentation? = nil

    /// The service's choices with the plugin's labels: `allow` and `deny` take the label given for
    /// them. Every other choice, every ID and the order stay as the service sent them.
    func labelled(_ choices: [QuestionChoice]) -> [QuestionChoice] {
        guard let presentation else { return choices }
        return choices.map { choice in
            switch choice.id {
            case Presentation.allowID: QuestionChoice(id: choice.id, label: presentation.allow ?? choice.label)
            case Presentation.denyID: QuestionChoice(id: choice.id, label: presentation.deny ?? choice.label)
            default: choice
            }
        }
    }

    /// Display metadata only. It never changes which answers exist or what an answer sends.
    struct Presentation: Equatable, Sendable {
        enum Urgency: String, Sendable { case normal, urgent }

        /// The service's two decision IDs for a write approval. A label is matched to its choice
        /// by these and nothing else.
        static let allowID = "allow"
        static let denyID = "deny"

        /// Nil keeps the host's default, which is `normal`.
        var urgency: Urgency? = nil
        /// The plugin's label for the `allow` choice. Nil keeps the service's label.
        var allow: String? = nil
        /// The plugin's label for the `deny` choice. Nil keeps the service's label.
        var deny: String? = nil
    }

    init(tool: String, version: Int, description: String = "", project: String, arguments: AGUIValue, digest: String,
         presentation: Presentation? = nil) {
        self.tool = tool
        self.version = version
        self.description = description
        self.project = project
        self.arguments = arguments
        self.digest = digest
        self.presentation = presentation
    }
}

struct RequestPresentation: Identifiable, Equatable {
    let id: String
    let shortID: String
    let question: String
    let workerID: String
    let workerName: String
    let workerIsCoordinator: Bool
    let client: AgentClient
    let runID: String
    let runTitle: String
    let project: String
    let host: String
    let platform: HostPlatform
    let inputHolder: String
    let contextTail: [String]
    /// Set while the worker that asked is disconnected, with the service's explanation. The
    /// request stays pending and readable. It cannot be answered until the service has reconciled
    /// the worker, so every reply surface is closed and says why.
    var disconnectReason: String? = nil

    var isWorkerDisconnected: Bool { disconnectReason != nil }

    /// The persistent SSH link to the worker's host is reconnecting. The worker is still running
    /// on that host and the request can be answered: Commander keeps one answer and the worker
    /// reads it when the link comes back. Never set together with `disconnectReason`.
    var hostIsReconnecting = false
    /// The asking worker's provider session, when the service has bound one. A request surface
    /// uses it to point to that worker's source inspector.
    var workerSession: NativeSession? = nil
    /// The explicit choices the service offered. When present, the reply must be the exact ID of
    /// one of them; the service rejects any other answer. Empty for a free-form request.
    var choices: [QuestionChoice] = []
    /// The exact write tool call this request approves, when the service says it is one
    /// (`Question.toolCall`). Needs you shows it in full before the person allows it.
    var toolCall: QuestionToolCall? = nil
    /// The choices as every answering surface labels them: the service's own, with the labels the
    /// tool's plugin gave for a write approval. The IDs and their order are always the service's.
    var answerChoices: [QuestionChoice] { toolCall?.labelled(choices) ?? choices }
    /// The asking worker's one tool call that is awaiting this request's approval, resolved from
    /// its whole transcript before the console cuts it to a recent window. A request whose
    /// permission names its call marks that call alone, or none when the ID matches no single
    /// open call. A request that names none marks a call only when it offers choices and exactly
    /// one call is open; see `PrettyRunStatus.awaitingToolID`.
    var awaitingApprovalToolID: String? = nil
    /// SHA-256 of the plan this pending permission carried, as lowercase hex. Absent on older
    /// services and when the permission supplied no complete, scoped plan.
    var providerPlanDigest: String? = nil
    var details: PresentationDetails? = nil

    /// The question without the choice list the service appends for text surfaces, when that
    /// list is exactly the one `choices` describes. Otherwise the question as sent.
    var promptWithoutChoiceList: String {
        guard !choices.isEmpty else { return question }
        let suffix = "\nReply with one of the IDs in brackets."
            + choices.map { "\n\($0.label) [\($0.id)]" }.joined()
        guard question.hasSuffix(suffix) else { return question }
        return String(question.dropLast(suffix.count))
    }

    /// What happens to a reply sent while the host reconnects, in full. Nil otherwise.
    var replyHeldStatement: String? {
        guard hostIsReconnecting, !isWorkerDisconnected else { return nil }
        return "The SSH link to \(host) is reconnecting. \(workerName) is still running there. "
            + "You can reply to request \(shortID) now: Commander keeps one answer and "
            + "\(workerName) reads it when the link comes back."
    }

    /// Status of the asking worker as a request surface states it.
    var workerState: TaskState { isWorkerDisconnected ? .disconnected : .needsInput }

    /// Why the reply is closed, in full. Nil when the request can be answered.
    var replyUnavailableStatement: String? {
        guard let disconnectReason else { return nil }
        return "\(workerName) is disconnected. Replying to request \(shortID) is unavailable until "
            + "\(host) reconnects and Commander has reconciled this request. \(disconnectReason)"
    }
}

/// A feature-owned value carried alongside shared presentation fields. The shell can compare
/// snapshots without knowing the concrete state; the owning feature reads its typed value.
struct PresentationDetails: Equatable {
    private let payload: any Equatable

    init(_ value: some Equatable) {
        payload = value
    }

    func value<Value>(as type: Value.Type) -> Value? {
        payload as? Value
    }

    static func == (lhs: Self, rhs: Self) -> Bool {
        matches(lhs.payload, rhs.payload)
    }

    private static func matches<Value: Equatable>(_ lhs: Value, _ rhs: any Equatable) -> Bool {
        guard Swift.type(of: rhs) == Value.self, let rhs = rhs as? Value else { return false }
        return lhs == rhs
    }
}

/// A worker console's display while its ordinary input controls are unavailable.
struct WorkerConsoleRestriction: Equatable {
    /// The feature's immutable inputs to both view producers and the summaries below.
    private let displayIdentity: AnyHashable
    let summary: String
    let controlSummary: String?
    let suppressesConsoleNotice: Bool
    let notice: @MainActor (CGFloat, (() -> Void)?) -> AnyView
    let inputCue: (@MainActor (Bool, CGFloat) -> AnyView)?

    init(displayIdentity: AnyHashable, summary: String, controlSummary: String?,
         suppressesConsoleNotice: Bool, notice: @escaping @MainActor (CGFloat, (() -> Void)?) -> AnyView,
         inputCue: (@MainActor (Bool, CGFloat) -> AnyView)?) {
        self.displayIdentity = displayIdentity
        self.summary = summary
        self.controlSummary = controlSummary
        self.suppressesConsoleNotice = suppressesConsoleNotice
        self.notice = notice
        self.inputCue = inputCue
    }

    static func == (lhs: Self, rhs: Self) -> Bool { lhs.displayIdentity == rhs.displayIdentity }
}

struct WorkerPresentation: Identifiable, Equatable {
    let id: String
    let shortID: String
    let name: String
    let client: AgentClient
    let host: String
    let platform: HostPlatform
    /// Branch when the service reports one, otherwise the worktree directory name.
    let location: String
    let locationIsBranch: Bool
    let task: String
    let output: String
    let error: String?
    let state: TaskState
    let isCoordinator: Bool
    /// Run title, then each parent worker, then this worker.
    let lineage: [String]
    /// The worker that delegated this one, by its stable ID. Nil for a coordinator, and where the
    /// service names none.
    var parentID: String? = nil
    let control: InputControl
    /// The worker's first pending request in the service's order: the one its inline form answers
    /// and its tile marks. Further requests from the same worker are in `pendingRequests`.
    let request: RequestPresentation?
    /// Local clock time the worker started, when the service recorded it.
    let startedAt: String?
    /// The persistent SSH link to this worker's host is reconnecting. `state` is still the
    /// worker's own turn state, and a pending request can still be answered.
    var hostIsReconnecting = false
    /// The provider session the service has bound this worker to. Nil for a legacy or unbound
    /// worker, which has no source inspector and shows its console as before.
    var session: NativeSession? = nil
    /// A console restriction is independent of the worker's task state.
    var consoleRestriction: WorkerConsoleRestriction? = nil
    /// Every pending request from this worker, in the service's order, each by its own ID. The
    /// first is `request`. Empty where a fixture sets only `request`; see `allRequests`.
    var pendingRequests: [RequestPresentation] = []
    /// The worker's checkout as the service reports it. A file link is offered only inside it.
    var checkout: String = ""
    /// The service's own state says a turn is in progress, whatever `state` reads. A worker that
    /// asked the developer a question and waits for the reply inside its turn reads needs-input,
    /// and its turn is still running: the live line spins and the message box queues.
    var turnIsRunning = false
    /// Pending requests of this delegated worker that its coordinator or parent answers, because
    /// the developer does not control it (`WorkerInputRoute`). They are shown as status only:
    /// never in `request`, `pendingRequests` or Attention, and no surface offers a reply to them.
    /// Taking control moves them to `pendingRequests` by the same IDs; handing back moves them here.
    var observedRequests: [RequestPresentation] = []
    var details: PresentationDetails? = nil

    var isDisconnected: Bool { state == .disconnected }

    /// A turn is in progress: the message box queues and offers Stop. A disconnected or finished
    /// worker is never in a turn.
    var isInTurn: Bool { state.isActiveTurn || (state == .needsInput && turnIsRunning) }

    /// Every pending request from this worker, oldest first. Attention counts and navigates these
    /// by request ID, so a second approval stays reachable while the first is answered inline.
    var allRequests: [RequestPresentation] {
        pendingRequests.isEmpty ? (request.map { [$0] } ?? []) : pendingRequests
    }
}

struct WorkerGroup: Identifiable, Equatable {
    let parent: WorkerPresentation
    let members: [WorkerPresentation]
    var id: String { parent.id }
    var all: [WorkerPresentation] { [parent] + members }
}

struct WallLayout: Equatable {
    var leaves: [WorkerPresentation] = []
    var groups: [WorkerGroup] = []
    var workers: [WorkerPresentation] { leaves + groups.flatMap(\.all) }
}

struct RunSummary: Identifiable, Equatable {
    let id: String
    let project: String
    let path: String
    let title: String
    let status: TaskState
    /// The recorded project the run names. Nil from a service without a project catalog.
    var projectID: String? = nil
}

struct RunContent: Identifiable, Equatable {
    let id: String
    let shortID: String
    let project: String
    let path: String
    let title: String
    let task: String
    let client: AgentClient
    let branch: String?
    let startedAt: String?
    let status: TaskState
    let canStop: Bool
    let coordinator: WorkerPresentation?
    let wall: WallLayout
    /// The run's pending requests the developer answers. A delegated worker's request its
    /// coordinator or parent answers is on that worker's `observedRequests`, never here.
    let awaiting: [RequestPresentation]
}

struct WorkspacePresentation {
    var connection: ServiceConnection.State
    var notice: String?
    var isStopping: Bool
    var runs: [RunSummary]
    var selected: RunContent?
    /// Pending requests across every run, oldest first.
    var pending: [RequestPresentation]
    var sending: Set<String>
    /// Navigation inputs filed by the features that supply them.
    var navigationInputs = ShellNavigationState()
    /// Every run as a project overview draws it, oldest first. Empty where no overview is shown.
    var allRuns: [RunContent] = []
}

/// A run to start with a named harness: in a recorded project, or else in a directory.
struct RunHarnessStart: Equatable, Sendable {
    /// The harness ID, sent as the run's `client`.
    let harness: String
    /// The directory. Used when `projectID` is nil.
    let path: String
    var projectID: String? = nil
    let task: String
    var title: String? = nil
    let operationID: String
}

/// Targeted intents emitted by the cockpit. Each names its run or request by stable ID.
struct WorkspaceIntents {
    var selectRun: @MainActor (String) -> Void
    var reply: @MainActor (_ requestID: String, _ answer: String) async -> Bool
    var stopRun: @MainActor (_ runID: String) -> Void
    var reconnect: @MainActor () -> Void
    var dismissNotice: @MainActor () -> Void
    var createRun: @MainActor (_ path: String, _ task: String, _ title: String?, _ operationID: String) async throws -> Void
    /// Starts a run in a recorded project, by its ID. The service uses the folder it recorded.
    /// Nil where no service records projects; the form then sends the directory.
    var createRunInProject: (@MainActor (_ projectID: String, _ task: String, _ title: String?,
                                         _ operationID: String) async throws -> Void)? = nil
    /// Starts a run with a harness other than Claude Code: a plugin's harness, named by its ID.
    /// It names a recorded project by ID, or else a directory. Nil where no service starts one;
    /// the form then offers Claude Code alone.
    var createRunWithHarness: (@MainActor (_ run: RunHarnessStart) async throws -> Void)? = nil
    /// Hands a worker the developer controls back to its owner.
    var handBack: (@MainActor (_ workerID: String) -> Void)? = nil
    /// Sends a follow-up message to one worker the developer controls. The text is passed exactly
    /// as written. Returns true once the service accepts it; false leaves the draft in place.
    var sendFollowUp: (@MainActor (_ workerID: String, _ text: String) async -> Bool)? = nil
    /// Binds a live worker accessory to the window's existing feature sessions.
    var elicitations: (@MainActor (WindowSessions) -> Void)? = nil
    // Feature capabilities drawn in the concepts. Each control appears only when its action exists,
    // so the live app offers none of them until the service supports the operation.
    var messageCoordinator: (@MainActor (_ runID: String, _ text: String) -> Void)? = nil
    var searchWorkspace: (@MainActor () -> Void)? = nil
    var chooseWallGrouping: (@MainActor () -> Void)? = nil
    /// Worker-level operations from the tile's action list. Nil until the service exposes each one.
    var takeControl: (@MainActor (_ workerID: String) -> Void)? = nil
    var interruptWorker: (@MainActor (_ workerID: String) -> Void)? = nil
    var stopWorker: (@MainActor (_ workerID: String) -> Void)? = nil
    /// Takes back a follow-up that is still queued, by its exact message ID.
    var cancelFollowUp: (@MainActor (_ workerID: String, _ messageID: String) -> Void)? = nil
    /// Whether each operation applies to a given worker right now. Nil means it applies wherever
    /// the action exists, which is what the design fixtures use.
    var canControlWorker: (@MainActor (_ workerID: String) -> Bool)? = nil
    var canInterruptWorker: (@MainActor (_ workerID: String) -> Bool)? = nil
    var canStopWorker: (@MainActor (_ workerID: String) -> Bool)? = nil
    /// Whether the owner's text may go to this coordinator through `sendFollowUp` right now. The
    /// feature model owns every condition. Unlike the queries above, nil means no: the fixtures
    /// leave it out and keep `messageCoordinator`.
    var canSendCoordinatorFollowUp: (@MainActor (_ workerID: String) -> Bool)? = nil
    /// True while a control, interrupt or stop request for the worker is still in flight.
    var workerIsBusy: (@MainActor (_ workerID: String) -> Bool)? = nil
    /// True when a worker's action list carries more than zoom, reply and copy.
    var offersWorkerOperations: Bool { takeControl != nil || interruptWorker != nil || stopWorker != nil }
}

/// How pending decisions are presented. The live cockpit defaults to the side panel and offers
/// the PiP stack as the alternative; the other modes are presentation preferences in the plan.
enum AttentionPresentation: String, CaseIterable, Identifiable {
    case pip, queue, drawer, switchRun

    var id: String { rawValue }

    var title: String {
        switch self {
        case .pip: "Picture-in-picture"
        case .queue: "Global queue"
        case .drawer: "Side panel"
        case .switchRun: "Switch to run"
        }
    }

    var detail: String {
        switch self {
        case .pip: "Float live prompts in a window that stays above other apps."
        case .queue: "Collect requests from every run in one list."
        case .drawer: "Open pending decisions beside the current run."
        case .switchRun: "Focus the run that owns the blocked worker."
        }
    }
}

/// Where the developer was before following a request into another run.
struct ReturnTarget: Equatable {
    let runID: String
    let runTitle: String
    let workerID: String?
    let workerName: String?
    /// The request that caused the switch, e.g. "Field ownership · Q-021".
    let requestLabel: String

    var title: String { workerName.map { "\(runTitle) / \($0)" } ?? runTitle }
}

// MARK: - Formatting helpers

enum Identifier {
    /// Compact form for display. The full value stays available to accessibility and copy actions.
    static func short(_ id: String) -> String {
        id.count > 10 ? String(id.prefix(8)) : id
    }

    /// Compact form for a locally assigned turn ID. `initial-<worker>` keeps its worker suffix
    /// ("initial · w-abc123"); other turns use `short`.
    static func turn(_ id: String) -> String {
        let prefix = "initial-"
        guard id.hasPrefix(prefix), id.count > prefix.count else { return short(id) }
        return "initial · \(short(String(id.dropFirst(prefix.count))))"
    }
}

enum Timestamp {
    /// Local wall-clock time from an RFC 3339 value. Returns nil when the value is absent or unreadable.
    static func clock(_ value: String?, seconds: Bool = false) -> String? {
        guard let value, !value.isEmpty else { return nil }
        let plain = try? Date(value, strategy: .iso8601)
        let fractional = try? Date(value, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true))
        guard let date = plain ?? fractional else { return nil }
        let parts = Calendar.current.dateComponents([.hour, .minute, .second], from: date)
        let hour = parts.hour ?? 0, minute = parts.minute ?? 0, second = parts.second ?? 0
        return seconds ? String(format: "%02d:%02d:%02d", hour, minute, second)
                       : String(format: "%02d:%02d", hour, minute)
    }
}

enum PathDisplay {
    static func abbreviated(_ path: String) -> String {
        let home = NSHomeDirectory()
        if path == home { return "~" }
        if path.hasPrefix(home + "/") { return "~" + String(path.dropFirst(home.count)) }
        return path
    }
}

extension NSColor {
    convenience init(hex: UInt32) {
        self.init(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
                  green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255,
                  alpha: 1)
    }
}

// MARK: - Mapping from the service model (feature layer)

extension HostPlatform {
    /// The marker the local service writes on every worker its local provider launches
    /// (`newWorker` in internal/service/store.go). It is a contract value, compared exactly.
    static let serviceLocalMarker = "localhost"

    /// Platform of a live worker. The service reaches this app over its local socket and marks
    /// workers it launched on this machine with `serviceLocalMarker`; this app runs on macOS, so
    /// that exact marker means this Mac. The API carries no platform field for any other host, so
    /// every other value is `.unknown`. No name matching, DNS lookup or transport check is done.
    init(serviceHost: String) {
        self = serviceHost == Self.serviceLocalMarker ? .localMac : .unknown
    }
}
