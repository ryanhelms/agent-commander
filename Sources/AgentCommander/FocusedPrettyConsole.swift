import SwiftUI

// ATOMIC LEVEL: Organism.
// The console of a worker bound to a provider (ACP) session, on every surface that shows one:
// the focused worker, a wall tile, the coordinator and the PiP. It reads only the structured
// transcript the workspace projection already holds for that worker: there is no new storage, no
// service call and no fallback to the worker's PTY output. CopilotKit has no SwiftUI SDK, so the
// CopilotKit reference console (poc/agui-console) guides the parts and native SwiftUI controls
// draw them: a run status line, the assistant's messages, tool calls as sentences (the live one
// inline, last in the transcript) and a request form.
//
//   Values     PrettyACPScope               whether a console uses this view
//              PrettyRunStatus              what the run is doing, from the worker state and transcript
//              PrettyACPMetrics             inset, type and status height for a density
//   Molecules  PrettyRunStatusBar           harness chip, lamp and word, counts as a sentence, session
//              PrettyEmptyConversation      a console with nothing to show yet, said plainly
//              PrettyRequestLayout          the request form's limits for a density
//              PrettyBoundedScroll          a region that scrolls inside itself past a limit,
//                                           and shrinks to the room its surface has
//              PrettyRequestText            the request's text behind the form's one disclosure
//              PrettyFormFit                the form's height at its floors and at its limits
//              PrettyFitHeight              gives the form its viewport's height, or its floors
//              PrettyFormViewport           the form in the room its console has; shorter than
//                                           its floors, the whole form scrolls inside that room
//              PrettyConsoleStack           shares the console's height between the status line,
//                                           the transcript and the form
//              PrettyRequestForm            the pending request answered by ID, as a bordered block
//              PrettyFormButtonStyle        the form's and the message box's buttons
//   Organism   PrettyACPConsole             = PrettyRunStatusBar + ConsoleHost (the registered view,
//                                             with its inline live line) + PrettyRequestForm
//
// Densities: `.regular` for the focused worker and coordinator, `.compact` for a wall tile,
// `.pip` for the attention stack. Only a surface that owns a request's reply passes `reply`, so a
// request has one form: the focused worker or the PiP. A wall tile and the coordinator link to it.
// Activity lines take their actions from the same parent (`ActivityStoryContext`): Reply or
// Review approval focuses this surface's one form; Open request uses the tile's or coordinator's
// existing route. The PiP anchors its request's story from the whole transcript.
// A console without a session places `ConsoleHost` itself, with the worker's unstructured output.

enum PrettyACPScope {
    /// True for a console whose worker the service has bound to a provider session. Every other
    /// console places `ConsoleHost` itself.
    static func applies(session: NativeSession?) -> Bool {
        guard let session else { return false }
        return !session.sessionID.isEmpty
    }
}

// MARK: - Value

struct PrettyRunStatus: Equatable {
    enum Phase: Equatable {
        /// The worker is active and its last call has no result: the tool is running.
        case runningTool(String)
        /// The worker is active and no call is open: the assistant is responding.
        case responding
        /// A tracked local Claude worker that is active or in an explicit Unknown state, whose
        /// phase is reported in its progress row: the service's own state as recorded, with
        /// nothing inferred from the transcript.
        case active(TaskState)
        case waiting
        case idle
        case disconnected
        /// Finished, failed, stopped or stopping, as `TaskState` names it.
        case ended(TaskState)
    }

    let phase: Phase
    let prompts: Int
    let tools: Int
    let failedTools: Int
    /// How many of the failed calls the provider refused permission for: the tool never ran.
    let blockedTools: Int
    /// How many calls ran and reported an error.
    let ranAndFailedTools: Int
    /// Every tool call in the transcript that has no result yet, oldest first.
    let openToolIDs: [String]
    /// Who a waiting worker waits for when that is not the developer: the coordinator or parent
    /// that answers a delegated worker's request while the developer does not control it. Nil
    /// reads "Waiting for you".
    var waitingOwner: WorkerInputOwner? = nil

    /// The call to show as awaiting approval, only when it is identified without doubt: the
    /// worker is waiting on a request that offers ACP choices, and exactly one call is open. The
    /// request does not name its call, so with several open calls, or a free-form question, every
    /// call keeps its own label.
    func awaitingToolID(choiceRequestPending: Bool) -> String? {
        guard phase == .waiting, choiceRequestPending, openToolIDs.count == 1 else { return nil }
        return openToolIDs.first
    }

    /// The open call a provider permission names: the one transcript entry whose ID is
    /// `<worker ID>:<provider tool ID>`, however many other calls are open. Nil when the worker
    /// is not waiting, when no open call has that ID (a stale ID, or another worker's call with
    /// the same provider ID), and when more than one does.
    func approvalToolID(worker: String, providerToolCallID: String) -> String? {
        let id = worker + ":" + providerToolCallID
        guard phase == .waiting, openToolIDs.filter({ $0 == id }).count == 1 else { return nil }
        return id
    }

    /// `reportsProgress` is set for a worker whose service reports its phase (a tracked local
    /// Claude worker). Its active phase is then the service's state alone: no Responding or
    /// Running tool is inferred from the transcript, so the status never contradicts the reported
    /// phase or claims work without evidence, and an explicit Unknown state is kept, not read as
    /// Idle. A waiting worker and its approvals are unchanged.
    init(state: TaskState, entries: [TranscriptEntry], reportsProgress: Bool = false,
         waitingOwner: WorkerInputOwner? = nil) {
        self.waitingOwner = waitingOwner
        var prompts = 0, tools = 0, failed = 0, blocked = 0, ranAndFailed = 0
        func count(_ result: ToolResult) {
            let status = ToolStatus(result: result)
            switch status {
            case .failed, .declined, .cancelled:
                if status == .failed { failed += 1 }
                if ActivityFailureWords.read(result, status: status).outcome == .blocked { blocked += 1 } else { ranAndFailed += 1 }
            default: break
            }
        }
        var openTool: String?
        var openToolIDs: [String] = []
        for entry in entries {
            switch entry.kind {
            case .prose(_, let fromUser):
                if fromUser { prompts += 1 }
                openTool = nil
            case .tool(let name, _, let result):
                tools += 1
                if let result { count(result) }
                openTool = result == nil ? name : nil
                if result == nil { openToolIDs.append(entry.id) }
            case .output(let result):
                count(result)
            case .other:
                break
            }
        }
        self.prompts = prompts
        self.tools = tools
        self.failedTools = failed
        self.blockedTools = blocked
        self.ranAndFailedTools = ranAndFailed
        self.openToolIDs = openToolIDs
        switch state {
        case .running, .working, .starting:
            phase = reportsProgress ? .active(state) : openTool.map(Phase.runningTool) ?? .responding
        case .needsInput: phase = .waiting
        // A tracked worker keeps an explicit Unknown as recorded rather than reading it as Idle.
        case .unknown: phase = reportsProgress ? .active(state) : .idle
        case .idle: phase = .idle
        case .disconnected: phase = .disconnected
        case .completed, .failed, .stopped, .stopping: phase = .ended(state)
        }
    }

    var isLive: Bool {
        switch phase {
        case .responding, .runningTool: true
        default: false
        }
    }

    var word: String {
        switch phase {
        case .runningTool: "Running tool"
        case .responding: "Responding"
        case .active(let state): state.label
        // The current owner of the answer: the developer, or the worker's coordinator or parent.
        case .waiting: waitingOwner?.waitingLabel ?? "Waiting for you"
        case .idle: "Idle"
        case .disconnected: "Disconnected"
        case .ended(let state): state.label
        }
    }

    var ink: Color {
        switch phase {
        case .runningTool, .responding: Palette.working
        case .active(let state): state.tone.color
        case .waiting, .disconnected: Palette.attention
        case .ended(.failed): Palette.failure
        case .ended(.completed): Palette.working
        default: Palette.secondary
        }
    }

    /// The counts as the status line reads them: `3 prompts, 14 tool calls, 1 blocked`. A call the
    /// provider refused is counted as blocked, apart from one that ran and failed.
    var sentence: String {
        var parts = [prompts == 1 ? "1 prompt" : "\(prompts) prompts"]
        if tools > 0 { parts.append(tools == 1 ? "1 tool call" : "\(tools) tool calls") }
        if blockedTools > 0 { parts.append("\(blockedTools) blocked") }
        if ranAndFailedTools > 0 { parts.append("\(ranAndFailedTools) failed") }
        return parts.joined(separator: ", ")
    }

    /// `3 prompts · 5 tools · 1 failed`, leaving out what is zero apart from prompts.
    var counts: String {
        var parts = [prompts == 1 ? "1 prompt" : "\(prompts) prompts"]
        if tools > 0 { parts.append(tools == 1 ? "1 tool" : "\(tools) tools") }
        if failedTools > 0 { parts.append("\(failedTools) failed") }
        return parts.joined(separator: " · ")
    }
}

// MARK: - Organism

struct PrettyACPMetrics {
    let inset: CGFloat
    let barHeight: CGFloat
    let barSize: CGFloat
    let showsSession: Bool
    let showsCounts: Bool

    init(_ density: PrettyDensity, inset: CGFloat? = nil) {
        switch density {
        case .regular:
            self.inset = inset ?? 21; barHeight = 34; barSize = 12.5; showsSession = true; showsCounts = true
        case .compact:
            self.inset = inset ?? 11; barHeight = 26; barSize = 11.5; showsSession = false; showsCounts = true
        case .pip:
            // The PiP holds one turn and shows part of it, so whole-run counts would mislead.
            self.inset = inset ?? 11; barHeight = 22; barSize = 10.5; showsSession = false; showsCounts = false
        }
    }
}

struct PrettyACPConsole: View {
    @Environment(ToolDetailStore.self) private var details: ToolDetailStore?

    let consoleID: String
    let name: String
    let client: AgentClient
    let state: TaskState
    let entries: [TranscriptEntry]
    let session: NativeSession
    /// The request shown as a form. Pass it only with `reply`, on the surface that answers it.
    /// A surface that only shows a request passes `linkedRequest`.
    var request: RequestPresentation? = nil
    var reply: ReplyContext? = nil
    /// A request this surface shows but does not answer (a wall tile, the coordinator): its call
    /// and choices read-only. Ignored where `reply` is set.
    var linkedRequest: RequestPresentation? = nil
    /// Opens `linkedRequest`, by its exact ID, where it is answered.
    var openLinkedRequest: (() -> Void)? = nil
    var density: PrettyDensity = .regular
    /// Overrides the density's horizontal inset, to line up with a surface's own padding.
    var inset: CGFloat? = nil
    /// A fixed height for the conversation, where the surface is bounded (the PiP). Nil fills.
    var conversationHeight: CGFloat? = nil
    /// The worker's pending request offers ACP choices. Set on every surface, with or without the
    /// form, so the open call reads the same everywhere.
    var choiceRequestPending = false
    /// The service reports this worker's phase, shown in its footer (a tracked local Claude
    /// worker). The status then infers no Responding or Running tool and draws no spinner.
    var reportsProgress = false
    /// The phase that service reports now. Only a reported thinking phase adds a Thinking line.
    var reportedPhase: ClaudeProgress.Phase? = nil
    /// The console is a coordinator's: its report is the run's result.
    var isCoordinator = false
    /// Where the call awaiting approval comes from. A surface holding the whole transcript
    /// derives it; the PiP, which holds a window, takes the one its request resolved.
    var awaitingApproval: AwaitingApproval = .derived
    /// The call the request's permission names by exact ID (`RequestConsolePresentation.exactApprovalToolID`).
    /// Only this call shows its proposed plan before the decision.
    var exactApprovalToolID: String? = nil
    /// The requests this surface can act on for activity story actions: its own form's request,
    /// or the requests it routes to where they are answered. Empty offers no request action.
    var stories = ActivityStoryContext()
    /// The PiP's request workflow linked over the whole transcript, so its Ask stays in the window.
    var anchor: CommanderWorkflow? = nil
    /// The PiP: `entries` is the worker's current turn, shown as `ActivityConversation.recent`.
    var showsRecent = false
    /// The jobs this console's calls started, for the background stack.
    var background: [BackgroundJob] = []
    /// The service says the turn is still running (`WorkerPresentation.turnIsRunning`).
    var turnIsRunning = false
    /// Who the worker waits for when that is not the developer (`WorkerPresentation.waitsOnOwner`).
    var waitingOwner: WorkerInputOwner? = nil
    /// The focused worker's input requests, drawn after the request form while the owner has
    /// them open (`ElicitationRequestArea.shown`). Nil on every other surface.
    var requestAccessory: WorkerActionAccessory? = nil

    /// The form's own height at its floors and at its limits, as the form last reported it.
    @State private var formFit: PrettyFormFit? = nil

    enum AwaitingApproval {
        /// From `entries` and `choiceRequestPending`, through `PrettyRunStatus.awaitingToolID`.
        case derived
        /// Already resolved from the worker's whole transcript. Nil marks no call.
        case resolved(String?)
    }

    var body: some View {
        let metrics = PrettyACPMetrics(density, inset: inset)
        let status = PrettyRunStatus(state: state, entries: entries, reportsProgress: reportsProgress,
                                     waitingOwner: waitingOwner)
        // A console that fills its surface shares the height it is given (`PrettyConsoleStack`).
        // A console with a fixed conversation height (the PiP) stacks its parts as before.
        let fills = conversationHeight == nil
        PrettyConsoleStack(transcriptFloor: fills ? PrettyRequestLayout(density).transcriptFloor : nil, formFit: formFit) {
            PrettyRunStatusBar(status: status, session: session, client: client, metrics: metrics)
            conversation(status: status, metrics: metrics)
                .frame(maxWidth: .infinity, maxHeight: fills ? .infinity : nil)
                .frame(height: conversationHeight)
                // On a very short surface the transcript can be given less than it can draw in.
                .clipped()
            // The worker's structured input requests, on the one surface that is handed them
            // (the focused worker). Their drafts stay in `ElicitationModel`, never in the stream.
            let inlineContent = fills ? requestAccessory?.inlineContent(metrics.inset) : nil
            let answers = request != nil && reply != nil
            let linked = reply == nil ? linkedRequest : nil
            if answers || linked != nil || inlineContent != nil {
                // The request area is the stack's one last part: the form, then the input
                // requests. It takes its own height when there is room. In less room the form's
                // text and choices and the input requests shrink towards their floors and scroll
                // inside themselves. In less room than that, the whole area scrolls inside what
                // the console has, so the console never asks its surface for more height than the
                // surface offers. One viewport, so the two never keep competing scroll positions.
                let area = VStack(alignment: .leading, spacing: 0) {
                    if let request, let reply {
                        PrettyRequestForm(request: request, context: reply, density: density,
                                          planDecision: planDecision(for: request, reply: reply, status: status))
                            .padding(.horizontal, metrics.inset).padding(.vertical, density == .regular ? 10 : 7)
                    } else if let linked {
                        PrettyRequestForm(request: linked, context: nil, density: density, open: openLinkedRequest)
                            .padding(.horizontal, metrics.inset).padding(.vertical, density == .regular ? 10 : 7)
                    }
                    if let inlineContent {
                        inlineContent
                    }
                }
                if fills {
                    PrettyFormViewport(fit: $formFit) { area }
                } else {
                    area
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: conversationHeight == nil ? .infinity : nil, alignment: .topLeading)
        .background(Term.background)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Pretty conversation with \(name)")
    }

    @ViewBuilder
    private func conversation(status: PrettyRunStatus, metrics: PrettyACPMetrics) -> some View {
        // Structured ACP entries only. `rawOutput` is empty on purpose: PTY text is never
        // shown here as if it were the conversation.
        ConsoleHost(ConsoleViewInput(
            consoleID: consoleID, name: name, entries: entries, density: density, horizontalInset: metrics.inset,
            // The held call by its exact ID, and who approves it when that is not the developer.
            // The PiP also cuts its current turn to the recent view.
            awaitingToolID: awaitingToolID(status), approvalOwner: waitingOwner,
            exactApprovalToolID: exactApprovalToolID, stories: stories, anchor: anchor, showsRecent: showsRecent,
            live: PrettyLive(state: state, workerName: name, reportsProgress: reportsProgress,
                             reportedPhase: reportedPhase, turnIsRunning: turnIsRunning),
            stoppedACP: state == .stopped && !session.sessionID.isEmpty && !session.harnessInstance.isEmpty,
            reportsAsCoordinator: isCoordinator, background: background,
            waiting: ConsoleEmptyStatement(
                title: "No ACP events yet",
                detail: "\(name)'s session has not sent a message or tool call. Status: \(status.word.lowercased()).")))
    }

    private func awaitingToolID(_ status: PrettyRunStatus) -> String? {
        switch awaitingApproval {
        case .derived: status.awaitingToolID(choiceRequestPending: choiceRequestPending)
        case .resolved(let id): id
        }
    }

    private func planDecision(for request: RequestPresentation, reply: ReplyContext,
                              status: PrettyRunStatus) -> PrettyPlanDecision? {
        // A clipped or recent plan is not the full document. Its original choices stay in place.
        guard density == .regular, !showsRecent, conversationHeight == nil, waitingOwner == nil,
              status.phase == .waiting, reply.isOnline, request.console.exactApprovalToolID == exactApprovalToolID else { return nil }
        return PrettyPlanDecision.resolve(request: request, workerID: consoleID, session: session,
                                          displayedToolID: awaitingToolID(status), entries: entries,
                                          summary: { details?.summary(worker: consoleID, key: $0) },
                                          record: { details?.record(worker: consoleID, key: $0) })
    }
}

extension PrettyACPConsole {
    /// A worker's console: the focused worker, a wall tile or the coordinator. With `reply`, its
    /// stories focus the worker's one request form; otherwise `stories` names what the parent
    /// routes (the wall tile's request, the coordinator's waiting requests), or nothing.
    init(worker: WorkerPresentation, session: NativeSession, reply: ReplyContext? = nil,
         linkedRequest: RequestPresentation? = nil, openLinkedRequest: (() -> Void)? = nil,
         density: PrettyDensity = .regular, inset: CGFloat? = nil, stories: ActivityStoryContext? = nil,
         requestAccessory: WorkerActionAccessory? = nil) {
        self.init(consoleID: worker.id, name: worker.name, client: worker.client, state: worker.state,
                  entries: worker.console.transcript, session: session,
                  request: reply == nil ? nil : worker.request, reply: reply,
                  linkedRequest: linkedRequest, openLinkedRequest: openLinkedRequest, density: density, inset: inset,
                  // The open call's approval anchor holds whoever answers: the developer's request,
                  // or the one the worker's owner answers. Only the form and the actions differ.
                  choiceRequestPending: !(worker.anchoringRequest?.choices.isEmpty ?? true),
                  reportsProgress: worker.console.claudeProgress != nil,
                  reportedPhase: worker.console.claudeProgress?.evidence?.phase,
                  isCoordinator: worker.isCoordinator,
                  // The request's own resolution over this same transcript: the call its
                  // permission names, or for a request that names none, the one open call.
                  // Read from the anchoring request, so a call the worker's owner approves is
                  // held the same way as one the developer approves.
                  awaitingApproval: .resolved(worker.anchoringRequest?.awaitingApprovalToolID),
                  exactApprovalToolID: worker.anchoringRequest?.console.exactApprovalToolID,
                  stories: stories ?? .form(for: worker.request, reply: reply),
                  background: worker.console.backgroundJobs, turnIsRunning: worker.turnIsRunning,
                  waitingOwner: worker.waitsOnOwner, requestAccessory: requestAccessory)
    }

    /// The asking worker's console in the PiP: its current turn, grouped as on the focused worker
    /// and then cut to the latest group, the turn's failures, the report and the live line; and
    /// the request it answers. The request's own story is anchored from the whole transcript, so
    /// the Ask is never cut off.
    init(request: RequestPresentation, session: NativeSession, reply: ReplyContext,
         inset: CGFloat? = nil, conversationHeight: CGFloat? = nil) {
        let console = request.console
        self.init(consoleID: request.workerID, name: request.workerName, client: request.client,
                  state: request.workerState, entries: console.prettyEntries, session: session,
                  request: request, reply: reply, density: .pip, inset: inset,
                  conversationHeight: conversationHeight,
                  // The PiP holds one turn, which cannot rule out an older open call, so it
                  // shows the call its request resolved from the whole transcript.
                  awaitingApproval: .resolved(request.awaitingApprovalToolID),
                  exactApprovalToolID: console.exactApprovalToolID,
                  stories: .form(for: request, reply: reply),
                  anchor: console.requestWorkflow, showsRecent: true,
                  background: console.workerBackgroundJobs, turnIsRunning: console.workerTurnIsRunning)
    }
}

// MARK: - Molecules

/// The run status line: one quiet line with a hairline beneath. Harness chip, lamp and word,
/// the counts as a sentence, and the short session ID at the trailing edge.
struct PrettyRunStatusBar: View {
    let status: PrettyRunStatus
    let session: NativeSession
    let client: AgentClient
    var metrics = PrettyACPMetrics(.regular)

    /// The one binding that resumes through Claude's own CLI (`--resume`), not over ACP.
    static let claudeCLIHarness = "local-claude-cli"

    /// The chip's accessibility label. Every other binding, and an unbound session, reads as ACP.
    static func harnessLabel(client: AgentClient, harnessInstance: String) -> String {
        harnessInstance == claudeCLIHarness ? "Harness Claude CLI" : "Harness \(client.displayName), over ACP"
    }

    /// The chip's help sentence, before the session detail.
    static func harnessHelp(harnessInstance: String) -> String {
        harnessInstance == claudeCLIHarness
            ? "Structured transcript from the provider session through Claude CLI."
            : "Structured transcript from the provider session over ACP."
    }

    var body: some View {
        let harness = session.harnessInstance.isEmpty ? client.displayName : session.harnessInstance
        let sessionHelp = "Session \(session.sessionID) · \(harness)"
        HStack(spacing: metrics.showsSession ? 12 : 8) {
            Text(verbatim: session.harnessInstance == Self.claudeCLIHarness ? "claude cli" : client.displayName.lowercased())
                .font(Term.font(metrics.barSize - 1.5)).foregroundStyle(.inkSecondary)
                .lineLimit(1).fixedSize()
                .padding(.horizontal, 6).padding(.vertical, 1)
                .background(Color.white.opacity(0.06), in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                .help(Self.harnessHelp(harnessInstance: session.harnessInstance) + " " + sessionHelp)
                .accessibilityLabel(Self.harnessLabel(client: client, harnessInstance: session.harnessInstance))
            HStack(spacing: 6) {
                Circle().fill(status.ink).frame(width: 7, height: 7)
                Text(status.word).font(.system(size: metrics.barSize)).foregroundStyle(.inkSecondary)
                    .lineLimit(1).fixedSize()
            }
            .accessibilityElement(children: .combine)
            if metrics.showsCounts {
                Text(status.sentence)
                    .font(.system(size: metrics.barSize)).monospacedDigit().foregroundStyle(.inkSecondary)
                    .lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: 6)
            if metrics.showsSession {
                Text(verbatim: String(session.sessionID.prefix(8)))
                    .font(Term.font(metrics.barSize - 1.5)).foregroundStyle(.inkSecondary)
                    .lineLimit(1).fixedSize()
                    .help(sessionHelp)
                    .accessibilityLabel("Session \(session.sessionID)")
            }
        }
        .padding(.horizontal, metrics.inset)
        .frame(height: metrics.barHeight)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.hairline).frame(height: 1) }
        .accessibilityElement(children: .combine)
    }
}

/// A console with nothing to show: one quiet statement, and on a wall tile the worker's task
/// beneath it. Nothing here can be acted on, so it is not a button and takes no focus.
struct PrettyEmptyConversation: View {
    let statement: ConsoleEmptyStatement
    var density: PrettyDensity = .regular
    var inset: CGFloat = 21

    var body: some View {
        if density == .regular {
            ContentUnavailableView {
                Label(statement.title, systemImage: "text.bubble")
            } description: {
                Text(statement.detail)
            }
            .foregroundStyle(.inkSecondary)
        } else {
            // A tile or the PiP has room for one quiet line; the full statement is its help tag.
            VStack(alignment: .leading, spacing: 5) {
                Label(statement.title, systemImage: "text.bubble")
                    .font(.system(size: density == .pip ? 10.5 : 11.5))
                    .foregroundStyle(.inkSecondary)
                    .lineLimit(1)
                if let task = statement.task {
                    Text(verbatim: task)
                        .font(.system(size: density == .pip ? 10.5 : 11.5))
                        .foregroundStyle(.inkTermDim)
                        .lineSpacing(2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(.horizontal, inset).padding(.vertical, 8)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .help(statement.detail)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(statement.title). \(statement.detail)"
                                + (statement.task.map { " Task: \($0)" } ?? ""))
        }
    }
}

/// How tall the request form's text and choices grow on the surface that draws it: the focused
/// worker (`.regular`) and the PiP (`.pip`). `.compact` is a wall tile, which draws no form today.
struct PrettyRequestLayout: Equatable {
    /// Lines of the request's text shown while the text is closed.
    let closedLines: Int
    /// Tallest the opened text grows. Longer text scrolls inside the form.
    let textHeight: CGFloat
    /// Tallest the choice list grows. A longer list scrolls inside the form, so a long choice
    /// wraps onto further lines and is never cut.
    let choicesHeight: CGFloat
    /// The least the opened text and the choice list keep when the surface is short. The limits
    /// above are maxima: in less room a region shrinks towards its floor and scrolls inside.
    /// The two floors are equal on a surface, so neither region is shorted while both fit.
    let textFloor: CGFloat
    let choicesFloor: CGFloat
    /// What a filling transcript keeps above the form while the form is taller than its floors.
    /// It is a preference: once the form is at its floors, the transcript gives this up too.
    let transcriptFloor: CGFloat
    /// How far one Up or Down arrow moves the choice list.
    let keyStep: CGFloat

    init(_ density: PrettyDensity) {
        switch density {
        case .regular:
            closedLines = 10; textHeight = 280; choicesHeight = 300
            textFloor = 88; choicesFloor = 88; transcriptFloor = 120; keyStep = 56
        case .compact:
            closedLines = 4; textHeight = 150; choicesHeight = 160
            textFloor = 60; choicesFloor = 60; transcriptFloor = 60; keyStep = 40
        case .pip:
            closedLines = 6; textHeight = 132; choicesHeight = 150
            textFloor = 56; choicesFloor = 56; transcriptFloor = 60; keyStep = 40
        }
    }

    /// The height the form is given in `room`, the console's height under its status line. Never
    /// more than `room`, so the console fits the height its surface offers. In order: the form
    /// has its limits (`fit.ideal`) while the transcript keeps `transcriptFloor`; then the form
    /// shrinks towards its floors (`fit.floor`); then the transcript gives up its floor; then the
    /// form has all of `room` and scrolls as a whole. `fit` is nil until the form has reported.
    static func formHeight(room: CGFloat, transcriptFloor: CGFloat, fit: PrettyFormFit?) -> CGFloat {
        let room = max(room, 0)
        guard let fit else { return max(room - transcriptFloor, 0) }
        return min(fit.ideal, max(room - transcriptFloor, fit.floor), room)
    }

    /// Where a bounded region rests after a keyboard step: never before its start or past its end.
    static func offset(from current: CGFloat, by delta: CGFloat, content: CGFloat, view: CGFloat) -> CGFloat {
        min(max(current + delta, 0), max(content - view, 0))
    }

    /// The height a bounded region takes: its content's own, up to the limit.
    static func height(content: CGFloat, limit: CGFloat) -> CGFloat { min(max(content, 0), limit) }

    /// Whether a bounded region scrolls: only when its content is taller than the limit.
    static func scrolls(content: CGFloat, limit: CGFloat) -> Bool { content > limit + 0.5 }

    /// Whether the closed text is cut, so the form offers its one disclosure. A rounding
    /// difference is not a cut.
    static func isCut(full: CGFloat, shown: CGFloat) -> Bool { full > shown + 1 }
}

/// One keyboard step for a bounded region: the serial changes on every press.
struct PrettyScrollStep: Equatable {
    var serial = 0
    var delta: CGFloat = 0

    mutating func move(by delta: CGFloat) { self.delta = delta; serial += 1 }
}

/// A region that takes its content's height up to a limit and scrolls inside itself beyond it.
/// The limit is a maximum: offered less room, the region shrinks towards `minHeight` and scrolls
/// what no longer fits, so its last line is always reachable. It is outside the transcript's
/// scroll view, so scrolling it never moves the transcript.
struct PrettyBoundedScroll<Content: View>: View {
    let maxHeight: CGFloat
    /// The least the region keeps when its surface is short. Shorter content keeps its own height.
    var minHeight: CGFloat = 0
    /// A keyboard step from the region's focus owner. The region clamps it to its own ends.
    var step = PrettyScrollStep()
    @ViewBuilder let content: () -> Content
    @State private var contentHeight: CGFloat = 0
    @State private var viewHeight: CGFloat = 0
    @State private var offset: CGFloat = 0
    @State private var position = ScrollPosition(edge: .top)

    var body: some View {
        let ideal = PrettyRequestLayout.height(content: contentHeight, limit: maxHeight)
        let room = viewHeight > 0 ? min(viewHeight, maxHeight) : maxHeight
        let scrolls = PrettyRequestLayout.scrolls(content: contentHeight, limit: room)
        ScrollView(.vertical) {
            content()
                .frame(maxWidth: .infinity, alignment: .leading)
                .onGeometryChange(for: CGFloat.self) { $0.size.height.rounded(.up) } action: { contentHeight = $0 }
        }
        .scrollPosition($position)
        .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y + $0.contentInsets.top } action: { _, new in offset = new }
        .scrollIndicators(scrolls ? .visible : .hidden)
        .scrollDisabled(!scrolls)
        .frame(minHeight: contentHeight > 0 ? min(minHeight, ideal) : nil,
               idealHeight: contentHeight > 0 ? ideal : nil,
               maxHeight: contentHeight > 0 ? ideal : nil)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { viewHeight = $0 }
        .onChange(of: step) { _, step in
            guard scrolls else { return }
            position.scrollTo(y: PrettyRequestLayout.offset(from: offset, by: step.delta, content: contentHeight, view: viewHeight))
        }
    }
}

/// The request form's own height at the width it is drawn at.
struct PrettyFormFit: Equatable {
    /// With its text and choices at their floors. Shorter than this, it cannot shrink.
    var floor: CGFloat
    /// With its text and choices at their limits. It never grows taller.
    var ideal: CGFloat
}

/// Gives its one child the height of the room it has, or the least height the child can take
/// when that is more. Inside a scroll area it keeps the form at its viewport's height until the
/// form can't shrink any further, and only then lets it scroll. It reports the child's floor and
/// ideal heights when it places it. (`NetworkFitWidth` does the same for a page's width.)
struct PrettyFitHeight: Layout {
    /// The height of the viewport. Zero before the first layout.
    var room: CGFloat
    var report: (PrettyFormFit) -> Void

    private func measure(_ child: LayoutSubview, width: CGFloat) -> PrettyFormFit {
        PrettyFormFit(floor: child.sizeThatFits(ProposedViewSize(width: width, height: 0)).height,
                      ideal: child.sizeThatFits(ProposedViewSize(width: width, height: nil)).height)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        let width = proposal.width ?? child.sizeThatFits(.unspecified).width
        let height = max(room, measure(child, width: width).floor)
        return CGSize(width: width, height: child.sizeThatFits(ProposedViewSize(width: width, height: height)).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        let measured = measure(child, width: bounds.width)
        // Reported here and not while measuring: a measuring pass can ask at another width.
        report(measured)
        child.place(at: bounds.origin, anchor: .topLeading,
                    proposal: ProposedViewSize(width: bounds.width, height: max(room, measured.floor)))
    }
}

/// The request form in the room its console gives it. With room for its floors the form fills
/// the viewport and nothing here scrolls. In less room the whole form scrolls inside the
/// viewport, which starts at its end: the choices or the reply field stay in view, and the text
/// above them is reached by scrolling. It reports the form's floor and ideal heights to `fit`,
/// which `PrettyConsoleStack` reads on the next layout.
struct PrettyFormViewport<Content: View>: View {
    @Binding var fit: PrettyFormFit?
    @ViewBuilder let content: () -> Content
    @State private var room: CGFloat = 0

    var body: some View {
        let overflows = fit.map { $0.floor > room + 0.5 } ?? false
        ScrollView(.vertical) {
            PrettyFitHeight(room: room, report: { report($0) }) { content() }
        }
        .defaultScrollAnchor(.bottom)
        .scrollIndicators(overflows ? .visible : .hidden)
        .scrollDisabled(!overflows)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room = $0 }
    }

    /// Stores a changed measurement after the layout pass that made it.
    private func report(_ measured: PrettyFormFit) {
        let next = PrettyFormFit(floor: measured.floor.rounded(.up), ideal: measured.ideal.rounded(.up))
        guard next != fit else { return }
        let stored = $fit
        DispatchQueue.main.async {
            if stored.wrappedValue != next { stored.wrappedValue = next }
        }
    }
}

/// The console's parts, top to bottom: the status line, the transcript and, when the console
/// answers a request, its form.
///
/// With `transcriptFloor` the console fills its surface: it takes exactly the height it is
/// offered and never asks for more, and `PrettyRequestLayout.formHeight` shares that height
/// between the transcript and the form. Without it (the PiP, whose transcript has a fixed
/// height) the parts stack at their own heights, the form first and the transcript after it.
struct PrettyConsoleStack: Layout {
    var transcriptFloor: CGFloat? = nil
    /// The form's last reported heights, for a console that fills its surface.
    var formFit: PrettyFormFit? = nil

    /// The parts' heights in order. `height` nil asks for their ideal heights.
    private func heights(width: CGFloat, height: CGFloat?, subviews: Subviews) -> [CGFloat] {
        guard subviews.count >= 2 else { return [] }
        let unbounded = ProposedViewSize(width: width, height: nil)
        let bar = subviews[0].sizeThatFits(unbounded).height
        let transcript = subviews[1]
        let form = subviews.count > 2 ? subviews[2] : nil
        guard let height else {
            let reported = transcriptFloor == nil ? nil : formFit?.ideal
            return [bar, transcript.sizeThatFits(unbounded).height,
                    form.map { reported ?? $0.sizeThatFits(unbounded).height } ?? 0]
        }
        let room = max(height - bar, 0)
        if let transcriptFloor {
            let taken = form == nil ? 0 : PrettyRequestLayout.formHeight(room: room, transcriptFloor: transcriptFloor, fit: formFit)
            return [bar, room - taken, taken]
        }
        let least = transcript.sizeThatFits(ProposedViewSize(width: width, height: 0)).height
        let taken = form?.sizeThatFits(ProposedViewSize(width: width, height: max(room - least, 0))).height ?? 0
        return [bar, transcript.sizeThatFits(ProposedViewSize(width: width, height: max(room - taken, 0))).height, taken]
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let offered = proposal.width.flatMap { $0.isFinite ? $0 : nil }
        let width = offered ?? subviews.map { $0.sizeThatFits(.unspecified).width }.max() ?? 0
        let height = proposal.height.flatMap { $0.isFinite ? $0 : nil }
        return CGSize(width: width, height: heights(width: width, height: height, subviews: subviews).reduce(0, +))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for (index, height) in heights(width: bounds.width, height: bounds.height, subviews: subviews).enumerated()
        where index < subviews.count {
            subviews[index].place(at: CGPoint(x: bounds.minX, y: y), anchor: .topLeading,
                                  proposal: ProposedViewSize(width: bounds.width, height: height))
            y += height
        }
    }
}

/// The request's own text. Closed, its first lines; open, all of it, wrapped, in a region that
/// scrolls inside the form. The link shows only when the closed text is cut, so a short request
/// has none. It is a button that changes this text alone: it sets no reply focus, sends nothing
/// and edits no draft. Give it the request's ID as its identity, so a new request starts closed.
struct PrettyRequestText: View {
    let text: String
    let metrics: PrettyMetrics
    let layout: PrettyRequestLayout
    @State private var isOpen = false
    @State private var fullHeight: CGFloat = 0
    @State private var shownHeight: CGFloat = 0

    static let showTitle = "Show all"
    static let hideTitle = "Show less"

    private var prose: Text {
        Text(verbatim: text).font(metrics.body).foregroundStyle(Palette.foreground)
    }
    private var spacing: CGFloat { metrics.density == .regular ? 3 : 1.5 }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if isOpen {
                PrettyBoundedScroll(maxHeight: layout.textHeight, minHeight: layout.textFloor) {
                    prose.lineSpacing(spacing).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                // No fixed height: on a short surface the closed text gives up whole lines, and
                // the link below then offers the rest.
                prose.lineSpacing(spacing).lineLimit(layout.closedLines).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { shownHeight = $0 }
                    // The whole text at this width, measured and never drawn.
                    .background(alignment: .topLeading) {
                        prose.lineSpacing(spacing).fixedSize(horizontal: false, vertical: true)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { fullHeight = $0 }
                            .hidden().accessibilityHidden(true)
                    }
            }
            if isOpen || PrettyRequestLayout.isCut(full: fullHeight, shown: shownHeight) {
                PrettyLinkButton(title: isOpen ? Self.hideTitle : Self.showTitle, size: metrics.detailSize) { isOpen.toggle() }
                    .prettyDisclosureKeys(isExpanded: isOpen, radius: metrics.chipRadius) { isOpen.toggle() }
                    .accessibilityLabel("Whole request text")
                    .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
                    .accessibilityHint("Shows all of the request inside this form")
            }
        }
    }
}

/// The exact write tool call a `tool_approval` request approves, as evidence inside that request's
/// form. It draws the existing `NeedsYouToolCallCard` with the call the request itself carries and
/// nothing from the transcript. Open at first, so the call is read before an answer; the link
/// folds it. The card scrolls inside the form past the text's limit. It changes this region
/// alone: it sets no reply focus, sends nothing and edits no draft. Give it the request's ID as
/// its identity, so a new request starts open.
///
/// The card is a value: the form's own `NeedsYouToolCallCard`, or the one the request's owning
/// feature supplies in the reply context's detail slot. A supplied card for a request that is
/// not a write approval is other request evidence: its link reuses `PrettyRequestText`'s wording.
struct PrettyRequestEvidence: View {
    let card: AnyView
    /// The card is the exact call of a write approval. False for another feature's detail.
    var namesCall = true
    let text: String
    let shortID: String
    let metrics: PrettyMetrics
    let layout: PrettyRequestLayout
    @State private var isOpen = true

    static let showTitle = "Show the call"
    static let hideTitle = "Hide the call"

    private var title: String {
        namesCall ? (isOpen ? Self.hideTitle : Self.showTitle)
                  : (isOpen ? PrettyRequestText.hideTitle : PrettyRequestText.showTitle)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            PrettyLinkButton(title: title, size: metrics.detailSize) { isOpen.toggle() }
                .prettyDisclosureKeys(isExpanded: isOpen, radius: metrics.chipRadius) { isOpen.toggle() }
                .accessibilityLabel(namesCall ? "The call request \(shortID) approves" : "Whole request text")
                .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
                .accessibilityHint(namesCall ? "Shows the exact tool call inside this form" : "Shows all of the request inside this form")
            if isOpen {
                PrettyBoundedScroll(maxHeight: layout.textHeight, minHeight: layout.textFloor) {
                    VStack(alignment: .leading, spacing: 8) {
                        if !text.isEmpty {
                            Text(verbatim: text).font(metrics.body)
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                        }
                        card
                    }
                }
            } else if !text.isEmpty {
                Text(verbatim: text).font(metrics.body).lineLimit(layout.closedLines)
            }
        }
    }
}

/// The pending request as a bordered block: who asks and the short request ID, the question as
/// prose, the provider's choices as full-width buttons with the first one primary, or a reply
/// field. It answers exactly one request by ID with the same reply context as `RequestReply`: the
/// same draft, focus target and send action. Offline, held, closed and sending states keep the
/// form visible, disable input and say why in one line.
///
/// Long content stays inside the form (`PrettyRequestLayout`). The text shows its first lines
/// with "Show all" when it is cut, and opened it wraps and scrolls inside the form. A choice's
/// label wraps and is never cut; a list taller than its limit scrolls inside the form. The limits
/// are maxima. Its parent lays the form out without a fixed height, so on a short surface the
/// regions shrink towards their floors and the last choice is still reached by scrolling the list,
/// with the pointer or with Up and Down on the focused choice group. A console that fills its
/// surface places the form in `PrettyFormViewport`, for a surface too short even for the floors.
///
/// A choice's click sends that choice's exact ID through the request's own draft and reply
/// action, because the service accepts only an offered ID. The free-form field is shown only for
/// a request without choices. The choice list the service appends to the question text is left
/// out when it matches `choices`.
struct PrettyRequestForm: View {
    let request: RequestPresentation
    /// Nil on a surface that shows the request without answering it: the linked block.
    let context: ReplyContext?
    /// `.regular` on the focused worker; `.pip` in the attention stack.
    var density: PrettyDensity = .regular
    var planDecision: PrettyPlanDecision? = nil
    /// The linked block's Open request action: the exact request, where it is answered.
    var open: (() -> Void)? = nil

    @State private var keyboardChoiceID: String?
    /// Page Up and Page Down can read a single choice taller than the list.
    @State private var choiceStep = PrettyScrollStep()

    private var isRegular: Bool { density == .regular }

    var body: some View {
        if let context {
            answering(context)
        } else {
            linkedBlock
        }
    }

    private func answering(_ context: ReplyContext) -> some View {
        let metrics = PrettyMetrics(density)
        let draft = context.draft(request.id)
        let isSending = context.sending.contains(request.id)
        let unavailable = request.replyUnavailableStatement
        let held = request.replyHeldStatement
        let blocked = !context.isOnline || isSending || unavailable != nil
        let isEmpty = draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let isFocused = context.focus.wrappedValue == request.id && unavailable == nil
        let shape = RoundedRectangle(cornerRadius: metrics.blockRadius, style: .continuous)
        let approval = !request.choices.isEmpty
        let layout = PrettyRequestLayout(density)

        return VStack(alignment: .leading, spacing: isRegular ? 8 : 5) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: approval ? "\(request.workerName) needs your approval" : "\(request.workerName) asks")
                    .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                IDChip(id: request.id, size: metrics.tagSize + 0.5)
                    .help("Request \(request.id)")
            }
            requestEvidence(supplied: context.detail?(request, isRegular ? .regular : .compact), metrics: metrics, layout: layout)
            if let reason = stateLine(context: context, isSending: isSending, unavailable: unavailable, held: held) {
                Text(verbatim: reason.text)
                    .font(.system(size: metrics.detailSize)).foregroundStyle(Palette.attention)
                    .fixedSize(horizontal: false, vertical: true)
                    .help(reason.help).accessibilityValue(reason.help)
            }
            if approval {
                choices(context: context, blocked: blocked, isFocused: isFocused, unavailable: unavailable,
                        metrics: metrics, layout: layout)
            } else {
                HStack(alignment: .bottom, spacing: 8) {
                    TextField("Reply to \(request.workerName)", text: draft, axis: .vertical)
                        .textFieldStyle(.plain)
                        .font(metrics.body)
                        .lineLimit(1...5)
                        .padding(.horizontal, 10).padding(.vertical, isRegular ? 7 : 5)
                        .background(Palette.panel, in: RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous))
                        .overlay {
                            RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
                                .strokeBorder(isFocused ? Palette.focus : Palette.hairline, lineWidth: 1)
                        }
                        .focused(context.focus, equals: request.id)
                        .disabled(blocked)
                        .onSubmit { if !blocked && !isEmpty { context.send(request) } }
                        .accessibilityLabel("Reply to request \(request.shortID) from \(request.workerName)")
                        .accessibilityHint(unavailable ?? held ?? "")
                    if isSending {
                        ProgressView().controlSize(.small).frame(width: 52)
                            .accessibilityLabel("Sending reply")
                    } else {
                        Button("Reply") { context.send(request) }
                            .buttonStyle(PrettyFormButtonStyle(isPrimary: true, metrics: metrics))
                            .keyboardShortcut(isFocused ? KeyboardShortcut(.return, modifiers: [.command]) : nil)
                            .disabled(blocked || isEmpty)
                            .help(unavailable ?? (context.isOnline ? "Send reply to \(request.workerName) (↩ or ⌘↩)"
                                                                   : "The local service is offline"))
                            .accessibilityLabel("Send reply to \(request.workerName)")
                    }
                }
            }
        }
        .padding(.horizontal, isRegular ? 16 : 10).padding(.vertical, isRegular ? 14 : 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.well, in: shape)
        .overlay { shape.strokeBorder(Palette.attention.opacity(isFocused ? 0.8 : 0.45), lineWidth: 1) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Request \(request.shortID) from \(request.workerName)")
    }

    /// What the request is about, above the answers. A card its owning feature supplies in the
    /// reply context's detail slot takes the place of the text, in the same bounded region. With
    /// no supplied card a write approval draws its own call, and any other request its text.
    @ViewBuilder private func requestEvidence(supplied: AnyView? = nil, metrics: PrettyMetrics,
                                              layout: PrettyRequestLayout) -> some View {
        if let supplied {
            PrettyRequestEvidence(card: supplied, namesCall: request.toolCall != nil, text: "",
                                  shortID: request.shortID, metrics: metrics, layout: layout)
                .id(request.id)
        } else if let call = request.toolCall {
            PrettyRequestEvidence(card: AnyView(NeedsYouToolCallCard(call: call, lines: metrics.density == .regular ? 10 : 6)),
                                  text: request.promptWithoutChoiceList, shortID: request.shortID,
                                  metrics: metrics, layout: layout)
                .id(request.id)
        } else {
            PrettyRequestText(text: request.promptWithoutChoiceList, metrics: metrics, layout: layout)
                .id(request.id)
        }
    }

    /// The request on a surface that does not answer it: who asks and the request ID, the call or
    /// the text, the offered choices as plain text in the service's order, and Open request. It
    /// holds no draft, focus target or send action.
    private var linkedBlock: some View {
        let metrics = PrettyMetrics(density)
        let layout = PrettyRequestLayout(density)
        let shape = RoundedRectangle(cornerRadius: metrics.blockRadius, style: .continuous)
        return VStack(alignment: .leading, spacing: isRegular ? 8 : 5) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(verbatim: request.choices.isEmpty ? "\(request.workerName) asks"
                                                       : "\(request.workerName) needs your approval")
                    .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                IDChip(id: request.id, size: metrics.tagSize + 0.5)
                    .help("Request \(request.id)")
            }
            requestEvidence(metrics: metrics, layout: layout)
            if !request.choices.isEmpty {
                PrettyBoundedScroll(maxHeight: layout.choicesHeight, minHeight: layout.choicesFloor) {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(request.choices) { choice in
                            Text(verbatim: Self.answerLabel(for: choice, in: request)).font(metrics.body)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            if let open {
                Button("Open request", action: open)
                    .buttonStyle(PrettyFormButtonStyle(metrics: metrics))
                    .help("Open request \(request.shortID) where it is answered")
            }
        }
        .padding(.horizontal, isRegular ? 12 : 8).padding(.vertical, isRegular ? 10 : 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.well, in: shape)
        .overlay { shape.strokeBorder(Palette.attention.opacity(0.45), lineWidth: 1) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Request \(request.shortID)")
    }

    /// Why input is disabled or held, in one line. Nil when the form can take input.
    private func stateLine(context: ReplyContext, isSending: Bool, unavailable: String?, held: String?) -> (text: String, help: String)? {
        if let unavailable { return ("Reply unavailable until \(request.host) reconnects.", unavailable) }
        if !context.isOnline { return ("The local service is offline. Your draft is kept.", "The local service is offline") }
        if isSending { return ("Sending your reply.", "Sending your reply") }
        if let held { return ("Reply now. It is held until \(request.host) reconnects.", held) }
        return nil
    }

    /// The group is the request's focus target. Only an explicit arrow movement sets a choice
    /// for keyboard activation, so focusing the request never gives it a default answer.
    ///
    /// The order, the primary button and the ID sent come from the service's own choices. Only
    /// the label shown is the mapped one (`RequestPresentation.answerChoices`).
    @ViewBuilder
    private func choices(context: ReplyContext, blocked: Bool, isFocused: Bool, unavailable: String?, metrics: PrettyMetrics,
                         layout: PrettyRequestLayout) -> some View {
        let offered = Self.presentationOrder(request.choices)
        let primary = Self.primaryChoice(in: request.choices)
        ScrollViewReader { scroll in
            PrettyBoundedScroll(maxHeight: layout.choicesHeight, minHeight: layout.choicesFloor, step: choiceStep) {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(offered) { choice in
                        let current = isFocused && keyboardChoiceID == choice.id
                        let decision = planDecision?.action(for: choice.id, requestID: request.id)
                        let label = Self.answerLabel(for: choice, in: request)
                        Button {
                            sendChoice(choice, blocked: blocked)
                        } label: {
                            Group {
                                if let decision {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(decision.title).font(.system(size: metrics.detailSize, weight: .semibold))
                                            .foregroundStyle(.inkSecondary)
                                        Text(verbatim: label)
                                    }
                                } else {
                                    Text(verbatim: label)
                                }
                            }
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .buttonStyle(PrettyFormButtonStyle(isPrimary: planDecision?.requestID == request.id
                                                            ? decision == .approve : choice.id == primary,
                                                          metrics: metrics, fillsWidth: true))
                        .overlay {
                            RoundedRectangle(cornerRadius: metrics.listRadius)
                                .strokeBorder(Palette.focus, lineWidth: current ? 2 : 0)
                                .allowsHitTesting(false)
                        }
                        .disabled(blocked)
                        .help(unavailable ?? "Reply with \(choice.id)")
                        .accessibilityLabel(decision.map { "\($0.title). \(label)" } ?? label)
                        .accessibilityValue(current ? "Keyboard focus" : "")
                        .accessibilityHint("Replies to request \(request.shortID) with \(choice.id)")
                        .id(choice.id)
                    }
                }
            }
            .padding(3)
            .overlay {
                RoundedRectangle(cornerRadius: metrics.listRadius + 3)
                    .strokeBorder(Palette.focus, lineWidth: 1.5)
                    .opacity(isFocused ? 1 : 0)
                    .allowsHitTesting(false)
            }
            .focusable()
            .focusEffectDisabled()
            .focused(context.focus, equals: request.id)
            .onKeyPress(keys: [.upArrow, .downArrow], phases: [.down, .repeat]) { press in
                guard isFocused, Self.isChoiceKey(press) else { return .ignored }
                let direction = press.key == .downArrow ? 1 : -1
                guard let id = Self.nextChoiceID(in: offered, from: keyboardChoiceID, direction: direction) else {
                    return .ignored
                }
                keyboardChoiceID = id
                scroll.scrollTo(id, anchor: .top)
                return .handled
            }
            .onKeyPress(keys: [.pageUp, .pageDown], phases: [.down, .repeat]) { press in
                guard isFocused, Self.isChoiceKey(press) else { return .ignored }
                choiceStep.move(by: press.key == .pageDown ? layout.keyStep : -layout.keyStep)
                return .handled
            }
            .onKeyPress(keys: [.space, .return], phases: .down) { press in
                guard isFocused, Self.isChoiceKey(press),
                      let choice = offered.first(where: { $0.id == keyboardChoiceID }) else { return .ignored }
                sendChoice(choice, blocked: blocked)
                return .handled
            }
            .onChange(of: isFocused) { _, focused in
                if !focused { keyboardChoiceID = nil }
            }
            .onChange(of: request.id) { _, _ in keyboardChoiceID = nil }
            .onChange(of: request.choices) { _, _ in keyboardChoiceID = nil }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Choices for request \(request.shortID)")
            .accessibilityHint("Use Up and Down to focus a choice, then Space or Return to reply")
        }
        if request.choices.contains(where: { $0.kind == .allowAlways || $0.kind == .rejectAlways }) {
            Text("An always choice also answers later requests of this kind.")
                .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // Apply the ACP order only when every choice has a known kind. Repeated kinds keep their
    // relative order, and keyboard movement uses the same sequence as the visible buttons.
    static func presentationOrder(_ choices: [QuestionChoice]) -> [QuestionChoice] {
        guard choices.allSatisfy({ $0.kind != nil }) else { return choices }
        let kinds: [QuestionChoice.Kind] = [.allowOnce, .allowAlways, .rejectOnce, .rejectAlways]
        return kinds.flatMap { kind in choices.filter { $0.kind == kind } }
    }

    static func primaryChoice(in choices: [QuestionChoice]) -> String? {
        guard choices.allSatisfy({ $0.kind != nil }) else { return choices.first?.id }
        return choices.first(where: { $0.kind == .allowOnce })?.id
    }

    /// The label a choice is shown with: the mapped one for the same ID, such as a plugin's label
    /// for a write approval's answer. The choice itself, its kind and the ID it sends are unchanged.
    static func answerLabel(for choice: QuestionChoice, in request: RequestPresentation) -> String {
        request.answerChoices.first(where: { $0.id == choice.id })?.label ?? choice.label
    }

    static func nextChoiceID(in choices: [QuestionChoice], from current: String?, direction: Int) -> String? {
        guard let first = choices.first, let last = choices.last else { return nil }
        guard let index = choices.firstIndex(where: { $0.id == current }) else {
            return direction > 0 ? first.id : last.id
        }
        return choices[min(max(index + direction, 0), choices.count - 1)].id
    }

    private static func isChoiceKey(_ press: KeyPress) -> Bool {
        // macOS marks navigation keys as numeric-pad events, including the standalone arrows.
        press.modifiers.intersection([.command, .control, .option, .shift]).isEmpty
    }

    private func sendChoice(_ choice: QuestionChoice, blocked: Bool) {
        guard !blocked, let context else { return }
        context.draft(request.id).wrappedValue = RequestChoiceButtons.answer(for: choice)
        context.send(request)
    }
}

/// A button of the request form and the message box: a 9 pt outline, the first one primary.
struct PrettyFormButtonStyle: ButtonStyle {
    var isPrimary = false
    let metrics: PrettyMetrics
    var fillsWidth = false
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        let shape = RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
        configuration.label
            .font(.system(size: metrics.bodySize, weight: fillsWidth ? .regular : .medium))
            .foregroundStyle(isPrimary && !fillsWidth ? Palette.onAccent : Palette.foreground)
            .padding(.horizontal, 12).padding(.vertical, metrics.density == .regular ? 6 : 4)
            .frame(maxWidth: fillsWidth ? .infinity : nil, alignment: .leading)
            .background(isPrimary && !fillsWidth ? AnyShapeStyle(Palette.focus) : AnyShapeStyle(Color.clear), in: shape)
            .overlay { shape.strokeBorder(isPrimary ? Palette.focus : Palette.hairline, lineWidth: 1) }
            .opacity(isEnabled ? (configuration.isPressed ? 0.75 : 1) : 0.45)
            .contentShape(shape)
    }
}
