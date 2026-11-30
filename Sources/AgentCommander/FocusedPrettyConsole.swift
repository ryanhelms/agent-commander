import SwiftUI

// ATOMIC LEVEL: Organism.
// The Pretty console for a worker bound to a provider (ACP) session, on every surface that shows
// one: the focused worker, a wall tile, the coordinator and the PiP. It reads only the structured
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
//              PrettyEmptyConversation      no ACP events yet, said plainly
//              PrettyRequestLayout          the request block's limits for a density
//   Molecules  PrettyBoundedScroll          a region that scrolls inside itself past a limit
//              PrettyRequestText            the request's text behind the block's one disclosure
//              PrettyRequestForm            the pending request as one bordered block: answered by
//                                           ID with a reply context, read-only with a route without
//              PrettyFormButtonStyle        the form's and the message box's buttons
//   Organism   PrettyACPConsole             = PrettyRunStatusBar + PrettyConsoleView (with its
//                                             inline PrettyLiveLine) + PrettyRequestForm
//
// Densities: `.regular` for the focused worker and coordinator, `.compact` for a wall tile,
// `.pip` for the attention stack. Only a surface that owns a request's reply passes `reply`, so a
// request has one form: the focused worker or the PiP. A wall tile and the coordinator link to it:
// they pass `linkedRequest` and draw the same block, read-only, with their own route. That block
// takes at most `PrettyRequestLayout.linkedShare` of the console's height, so the tile and the
// coordinator keep their size and their transcript.
// Activity lines take their actions from the same parent (`ActivityStoryContext`): Reply or
// Review approval focuses this surface's one form; Open request uses the tile's or coordinator's
// existing route. The PiP anchors its request's story from the whole transcript.
// A console without a provider session draws `ConsoleScrollback`, which is Pretty as well.

enum PrettyACPScope {
    /// True for a console whose worker the service has bound to a provider session. Every
    /// other console draws `ConsoleScrollback`.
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
    var request: RequestPresentation? = nil
    var reply: ReplyContext? = nil
    /// The request a surface that does not answer it draws as the same block, read-only: a wall
    /// tile or the coordinator. Nil draws none. Ignored where `reply` is set.
    var linkedRequest: RequestPresentation? = nil
    /// Opens `linkedRequest` where it is answered. Nil leaves the block without an action.
    var openLinkedRequest: (() -> Void)? = nil
    /// This console's own height while it draws a linked block, in 8 pt steps. The surface sets
    /// that height, never the content, so the block is sized from it without a layout loop.
    @State private var linkedConsoleHeight: CGFloat = 0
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
    /// The call the request's permission names by exact ID (`RequestPresentation.exactApprovalToolID`).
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
    /// The focused worker's input requests, drawn after the request block while the owner has
    /// them open (`ElicitationRequestArea.shown`). Nil on every other surface.
    var inputRequests: ElicitationAccess? = nil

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
        VStack(alignment: .leading, spacing: 0) {
            PrettyRunStatusBar(status: status, session: session, client: client, metrics: metrics)
            conversation(status: status, metrics: metrics)
                .frame(maxWidth: .infinity, maxHeight: conversationHeight == nil ? .infinity : nil)
                .frame(height: conversationHeight)
                .layoutPriority(1)
            // One block per request: the form on the surface that owns the reply, or the same
            // block read-only with its route on a surface that links to it. Its open state is the
            // request's own, so another request starts closed.
            if let request, let reply {
                PrettyRequestForm(request: request, context: reply, density: density)
                    .id(request.id)
                    .padding(.horizontal, metrics.inset).padding(.vertical, density == .regular ? 10 : 7)
                    .fixedSize(horizontal: false, vertical: true)
            } else if let linkedRequest, reply == nil {
                // Sized from the console's height, so the surface keeps its size and its transcript.
                PrettyRequestForm(request: linkedRequest, context: nil, density: density, open: openLinkedRequest,
                                  layout: .linked(density, consoleHeight: linkedConsoleHeight,
                                                  hasChoices: !linkedRequest.choices.isEmpty))
                    .id(linkedRequest.id)
                    .padding(.horizontal, metrics.inset).padding(.vertical, density == .regular ? 10 : 7)
                    .fixedSize(horizontal: false, vertical: true)
            }
            // The worker's structured input requests, in the same request area and outside the
            // transcript's scroll view. Their drafts stay in `ElicitationModel`, never in the stream.
            if let inputRequests, let panel = ElicitationRequestArea.shown(inputRequests) {
                ElicitationRequestArea(access: inputRequests, panel: panel, inset: metrics.inset)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: conversationHeight == nil ? .infinity : nil, alignment: .topLeading)
        // Measured only while a linked block is drawn, so no other console lays out again for it.
        .background {
            if linkedRequest != nil, reply == nil {
                Color.clear
                    .onGeometryChange(for: CGFloat.self) { ($0.size.height / 8).rounded(.down) * 8 } action: { linkedConsoleHeight = $0 }
            }
        }
        .background(Term.background)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Pretty conversation with \(name)")
    }

    @ViewBuilder
    private func conversation(status: PrettyRunStatus, metrics: PrettyACPMetrics) -> some View {
        // Structured ACP entries only. `rawOutput` is empty on purpose: PTY text is never
        // shown here as if it were the conversation.
        // A form reply from before the worker's first event is a line of its own. The PiP's
        // window is not the worker's whole transcript, so it draws none from an empty one.
        let repliedBeforeFirstEvent = entries.isEmpty && !showsRecent
            && PrettyFormOutcome.hasReplyBeforeFirstEvent(Array((details?.summaries(worker: consoleID) ?? [:]).values))
        if repliedBeforeFirstEvent || PrettyContent.isPresentable(entries: entries, rawOutput: "") {
            PrettyConsoleView(consoleID: consoleID, entries: entries, rawOutput: "",
                              density: density, horizontalInset: metrics.inset,
                              // The held call by its exact ID, and who approves it when that is
                              // not the developer. The PiP also cuts its current turn to the recent view.
                              awaitingToolID: awaitingToolID(status), approvalOwner: waitingOwner,
                              exactApprovalToolID: exactApprovalToolID,
                              stories: stories, anchor: anchor, showsRecent: showsRecent,
                              live: PrettyLive(state: state, workerName: name, reportsProgress: reportsProgress,
                                               reportedPhase: reportedPhase, turnIsRunning: turnIsRunning),
                              reportsAsCoordinator: isCoordinator, background: background)
        } else {
            PrettyEmptyConversation(status: status, workerName: name, hasEntries: !entries.isEmpty,
                                    density: density, inset: metrics.inset)
                // The conversation view reads the stored details; with none drawn, read them here.
                .task(id: consoleID) { await details?.refresh(worker: consoleID) }
        }
    }

    private func awaitingToolID(_ status: PrettyRunStatus) -> String? {
        switch awaitingApproval {
        case .derived: status.awaitingToolID(choiceRequestPending: choiceRequestPending)
        case .resolved(let id): id
        }
    }
}

extension PrettyACPConsole {
    /// A worker's console: the focused worker, a wall tile or the coordinator. With `reply`, its
    /// stories focus the worker's one request form; otherwise `stories` names what the parent
    /// routes (the wall tile's request, the coordinator's waiting requests), or nothing, and
    /// `linkedRequest` is the request the parent routes with `openLinkedRequest`, drawn read-only.
    init(worker: WorkerPresentation, session: NativeSession, reply: ReplyContext? = nil,
         linkedRequest: RequestPresentation? = nil, openLinkedRequest: (() -> Void)? = nil,
         density: PrettyDensity = .regular, inset: CGFloat? = nil, stories: ActivityStoryContext? = nil,
         inputRequests: ElicitationAccess? = nil) {
        self.init(consoleID: worker.id, name: worker.name, client: worker.client, state: worker.state,
                  entries: worker.transcript, session: session,
                  request: reply == nil ? nil : worker.request, reply: reply,
                  linkedRequest: reply == nil ? linkedRequest : nil, openLinkedRequest: openLinkedRequest,
                  density: density, inset: inset,
                  // The open call's approval anchor holds whoever answers: the developer's request,
                  // or the one the worker's owner answers. Only the form and the actions differ.
                  choiceRequestPending: !(worker.anchoringRequest?.choices.isEmpty ?? true),
                  reportsProgress: worker.claudeProgress != nil,
                  reportedPhase: worker.claudeProgress?.evidence?.phase,
                  isCoordinator: worker.isCoordinator,
                  // The request's own resolution over this same transcript: the call its
                  // permission names, or for a request that names none, the one open call.
                  // Read from the anchoring request, so a call the worker's owner approves is
                  // held the same way as one the developer approves.
                  awaitingApproval: .resolved(worker.anchoringRequest?.awaitingApprovalToolID),
                  exactApprovalToolID: worker.anchoringRequest?.exactApprovalToolID,
                  stories: stories ?? .form(for: worker.request, reply: reply),
                  background: worker.backgroundJobs, turnIsRunning: worker.turnIsRunning,
                  waitingOwner: worker.waitsOnOwner, inputRequests: inputRequests)
    }

    /// The asking worker's console in the PiP: its current turn, grouped as on the focused worker
    /// and then cut to the latest group, the turn's failures, the report and the live line; and
    /// the request it answers. The request's own story is anchored from the whole transcript, so
    /// the Ask is never cut off.
    init(request: RequestPresentation, session: NativeSession, reply: ReplyContext,
         inset: CGFloat? = nil, conversationHeight: CGFloat? = nil) {
        self.init(consoleID: request.workerID, name: request.workerName, client: request.client,
                  state: request.workerState, entries: request.prettyEntries, session: session,
                  request: request, reply: reply, density: .pip, inset: inset,
                  conversationHeight: conversationHeight,
                  // The PiP holds one turn, which cannot rule out an older open call, so it
                  // shows the call its request resolved from the whole transcript.
                  awaitingApproval: .resolved(request.awaitingApprovalToolID),
                  exactApprovalToolID: request.exactApprovalToolID,
                  stories: .form(for: request, reply: reply),
                  anchor: request.requestWorkflow, showsRecent: true,
                  background: request.workerBackgroundJobs, turnIsRunning: request.workerTurnIsRunning)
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

struct PrettyEmptyConversation: View {
    let status: PrettyRunStatus
    let workerName: String
    /// The session sent entries, and none of them has readable content.
    let hasEntries: Bool
    var density: PrettyDensity = .regular
    var inset: CGFloat = 21

    private var title: String { hasEntries ? "Nothing readable yet" : "No ACP events yet" }
    private var detail: String {
        hasEntries
            ? "\(workerName)'s session has sent only empty records. Inspect the source to see them."
            : "\(workerName)'s session has not sent a message or tool call. Status: \(status.word.lowercased())."
    }

    var body: some View {
        if density == .regular {
            ContentUnavailableView {
                Label(title, systemImage: "text.bubble")
            } description: {
                Text(detail)
            }
            .foregroundStyle(.inkSecondary)
        } else {
            // A tile or the PiP has room for one quiet line; the full statement is its help tag.
            Label(title, systemImage: "text.bubble")
                .font(.system(size: density == .pip ? 10.5 : 11.5))
                .foregroundStyle(.inkSecondary)
                .lineLimit(1)
                .padding(.horizontal, inset).padding(.vertical, 8)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .help(detail)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(title). \(detail)")
        }
    }
}

/// How the request block is sized for the surface that draws it. One block, sized by role: the
/// focused worker and coordinator (`.regular`), a wall tile (`.compact`) and the PiP (`.pip`).
struct PrettyRequestLayout: Equatable {
    /// Lines of the request's text shown while the block is closed.
    let closedLines: Int
    /// Tallest the opened text grows. Longer text scrolls inside the block.
    let evidenceHeight: CGFloat
    /// Tallest the choice list grows. A longer list scrolls inside the block, so a long choice
    /// wraps onto further lines and is never cut.
    let choicesHeight: CGFloat

    init(_ density: PrettyDensity) {
        switch density {
        case .regular: closedLines = 10; evidenceHeight = 280; choicesHeight = 300
        case .compact: closedLines = 4; evidenceHeight = 150; choicesHeight = 160
        case .pip: closedLines = 6; evidenceHeight = 132; choicesHeight = 150
        }
    }

    /// The height a bounded region takes: its content's own, up to the limit.
    static func height(content: CGFloat, limit: CGFloat) -> CGFloat { min(max(content, 0), limit) }

    /// Whether a bounded region scrolls: only when its content is taller than the limit.
    static func scrolls(content: CGFloat, limit: CGFloat) -> Bool { content > limit + 0.5 }

    /// Whether the closed text is cut, so the block offers its one disclosure.
    static func isCut(full: CGFloat, shown: CGFloat) -> Bool { full > shown + 1 }

    // MARK: A linked block, sized from its console

    /// The most of its console's height a linked block takes. The transcript keeps the rest.
    static let linkedShare: CGFloat = 0.6

    /// The block names the request and its route in one row, with no text or choices: a console
    /// too short to give them a whole line.
    var isSummary: Bool { closedLines == 0 }

    private init(closedLines: Int, evidenceHeight: CGFloat, choicesHeight: CGFloat) {
        self.closedLines = closedLines
        self.evidenceHeight = evidenceHeight
        self.choicesHeight = choicesHeight
    }

    /// The limits of a linked block in a console `consoleHeight` tall: a wall tile or the
    /// coordinator, whose size the block must not change. The text and the choices share what
    /// `linkedShare` of that height leaves after the block's own frame, never more than the
    /// role's limits. Opened text scrolls in the room the closed lines had, so opening it does
    /// not make the block taller. Without room for one whole line of each, the block is its
    /// summary row.
    static func linked(_ density: PrettyDensity, consoleHeight: CGFloat, hasChoices: Bool) -> PrettyRequestLayout {
        let role = PrettyRequestLayout(density)
        let line = lineHeight(density)
        let room = consoleHeight * linkedShare - linkedFrame(density)
        let text = hasChoices ? room / 2 : room
        guard text >= line else { return PrettyRequestLayout(closedLines: 0, evidenceHeight: 0, choicesHeight: 0) }
        return PrettyRequestLayout(closedLines: min(role.closedLines, Int(text / line)),
                                   evidenceHeight: min(role.evidenceHeight, text),
                                   choicesHeight: hasChoices ? min(role.choicesHeight, room - text) : 0)
    }

    /// One line of the request's text with its line spacing, as `PrettyRequestText` sets it.
    static func lineHeight(_ density: PrettyDensity) -> CGFloat {
        PrettyMetrics(density).bodySize * 1.25 + (density == .regular ? 3 : 1.5)
    }

    /// What a linked block draws besides its text and choices: its padding inside and out, the
    /// line that says who asks, the disclosure, a state line, the action and the gaps between.
    static func linkedFrame(_ density: PrettyDensity) -> CGFloat { density == .regular ? 140 : 100 }
}

/// A region that takes its content's height up to a limit and scrolls inside itself beyond it.
/// It is not inside the transcript's scroll view, so scrolling it never moves the transcript.
struct PrettyBoundedScroll<Content: View>: View {
    let maxHeight: CGFloat
    @ViewBuilder let content: () -> Content
    @State private var contentHeight: CGFloat = 0

    var body: some View {
        let scrolls = PrettyRequestLayout.scrolls(content: contentHeight, limit: maxHeight)
        ScrollView(.vertical) {
            content()
                .frame(maxWidth: .infinity, alignment: .leading)
                .onGeometryChange(for: CGFloat.self) { $0.size.height.rounded(.up) } action: { contentHeight = $0 }
        }
        .scrollIndicators(scrolls ? .visible : .hidden)
        .scrollDisabled(!scrolls)
        .frame(height: contentHeight > 0 ? PrettyRequestLayout.height(content: contentHeight, limit: maxHeight) : nil)
    }
}

/// The request's own text: closed, its first lines; open, all of it in a region that scrolls
/// inside the block. The link shows only when the closed text is cut. It is a button that
/// changes this block alone: it sets no keyboard focus, sends nothing and edits no draft.
struct PrettyRequestText: View {
    let text: String
    let metrics: PrettyMetrics
    let layout: PrettyRequestLayout
    @Binding var isOpen: Bool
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
                PrettyBoundedScroll(maxHeight: layout.evidenceHeight) {
                    prose.lineSpacing(spacing).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                prose.lineSpacing(spacing).lineLimit(layout.closedLines).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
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
                    .accessibilityHint("Shows all of the request inside this block")
            }
        }
    }
}

/// The pending request as a bordered block: who asks and the short request ID, the request's
/// text, the provider's choices as full-width buttons with the first one primary, or a reply
/// field. One component for every surface that draws Pretty, sized by `PrettyRequestLayout`.
///
/// It has one disclosure. Closed, it shows the first lines of the text and every choice. Open,
/// the whole text scrolls inside the block. A choice's label wraps and is never cut; a list
/// taller than its limit scrolls inside the block. Opening, closing or scrolling it changes this
/// block alone: no keyboard focus, console mode, draft or transcript position.
///
/// With a reply context it answers exactly one request by ID, with the same draft, focus target
/// and send action as `RequestReply`. A choice's click sends that choice's exact ID through the
/// request's own draft and reply action, because the service accepts only an offered ID. The
/// free-form field is shown only for a request without choices. Offline, held, closed and
/// sending states keep the form visible, disable input and say why in one line.
///
/// Without one (`context` nil) the surface does not own the reply: the choices are read-only
/// rows and `open` goes to where the request is answered.
///
/// The choice list the service appends to the question text is left out when it matches
/// `choices`.
struct PrettyRequestForm: View {
    let request: RequestPresentation
    /// Nil on a surface that links to the request instead of answering it.
    let context: ReplyContext?
    /// `.regular` on the focused worker and coordinator, `.compact` on a wall tile, `.pip` in
    /// the attention stack.
    var density: PrettyDensity = .regular
    /// Opens the request where it is answered. Read only without a reply context.
    var open: (() -> Void)? = nil
    /// The block's limits where they are not the role's own: a linked block sized from its
    /// console (`PrettyRequestLayout.linked`). Nil takes the role's.
    var layout: PrettyRequestLayout? = nil
    @State private var isOpen = false

    private var isRegular: Bool { density == .regular }

    /// The line that says who asks, the same on every surface.
    static func title(for request: RequestPresentation) -> String {
        request.choices.isEmpty ? "\(request.workerName) asks" : "\(request.workerName) needs your approval"
    }

    /// The linked block's one action, named as the wall tile's own menu names it.
    static func openTitle(for request: RequestPresentation) -> String {
        request.isWorkerDisconnected ? "View request" : "Reply to request"
    }

    var body: some View {
        let metrics = PrettyMetrics(density)
        let layout = layout ?? PrettyRequestLayout(density)
        let isSending = context?.sending.contains(request.id) ?? false
        let unavailable = request.replyUnavailableStatement
        let held = request.replyHeldStatement
        let isOnline = context?.isOnline ?? true
        let blocked = !isOnline || isSending || unavailable != nil
        let isFocused = context?.focus.wrappedValue == request.id && unavailable == nil
        let shape = RoundedRectangle(cornerRadius: metrics.blockRadius, style: .continuous)

        VStack(alignment: .leading, spacing: isRegular ? 8 : 5) {
            if layout.isSummary {
                summary(metrics: metrics)
            } else {
                asker(metrics: metrics)
                PrettyRequestText(text: request.promptWithoutChoiceList, metrics: metrics, layout: layout, isOpen: $isOpen)
                if let reason = stateLine(isOnline: isOnline, isSending: isSending, unavailable: unavailable, held: held) {
                    Text(verbatim: reason.text)
                        .font(.system(size: metrics.detailSize)).foregroundStyle(Palette.attention)
                        .fixedSize(horizontal: false, vertical: true)
                        .help(reason.help).accessibilityValue(reason.help)
                }
                if let context {
                    if request.choices.isEmpty {
                        replyField(context, blocked: blocked, isSending: isSending, isFocused: isFocused,
                                   unavailable: unavailable, held: held, metrics: metrics)
                    } else {
                        choices(context, blocked: blocked, isFocused: isFocused, unavailable: unavailable,
                                metrics: metrics, layout: layout)
                    }
                } else {
                    linked(metrics: metrics, layout: layout)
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

    /// Who asks, and the request's short ID.
    private func asker(metrics: PrettyMetrics) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(verbatim: Self.title(for: request))
                .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
            IDChip(id: request.id, size: metrics.tagSize + 0.5)
                .help("Request \(request.id)")
        }
    }

    /// The linked block in a console too short for the request's text: who asks, the request's
    /// ID and the route, in one row. The text is the row's help tag.
    private func summary(metrics: PrettyMetrics) -> some View {
        HStack(alignment: .center, spacing: 8) {
            Text(verbatim: Self.title(for: request))
                .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                .lineLimit(1)
            IDChip(id: request.id, size: metrics.tagSize + 0.5)
                .help("Request \(request.id)")
            Spacer(minLength: 4)
            if let open { openButton(open, metrics: metrics) }
        }
        .help(request.promptWithoutChoiceList)
    }

    private func openButton(_ open: @escaping () -> Void, metrics: PrettyMetrics) -> some View {
        Button(Self.openTitle(for: request), action: open)
            .buttonStyle(PrettyFormButtonStyle(isPrimary: true, metrics: metrics))
            .fixedSize()
            .help("Opens request \(request.shortID) where it is answered")
            .accessibilityLabel("\(Self.openTitle(for: request)) \(request.shortID) from \(request.workerName)")
    }

    /// Why input is disabled or held, in one line. Nil when the form can take input.
    private func stateLine(isOnline: Bool, isSending: Bool, unavailable: String?, held: String?) -> (text: String, help: String)? {
        if let unavailable { return ("Reply unavailable until \(request.host) reconnects.", unavailable) }
        if !isOnline { return ("The local service is offline. Your draft is kept.", "The local service is offline") }
        if isSending { return ("Sending your reply.", "Sending your reply") }
        if let held { return ("Reply now. It is held until \(request.host) reconnects.", held) }
        return nil
    }

    private func replyField(_ context: ReplyContext, blocked: Bool, isSending: Bool, isFocused: Bool,
                            unavailable: String?, held: String?, metrics: PrettyMetrics) -> some View {
        let draft = context.draft(request.id)
        let isEmpty = draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return HStack(alignment: .bottom, spacing: 8) {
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

    /// A surface that does not own the reply: each choice as a read-only row with the round mark
    /// of a provider's own question (`PrettyChoiceCard`), then the one action that opens the
    /// request where it is answered.
    @ViewBuilder
    private func linked(metrics: PrettyMetrics, layout: PrettyRequestLayout) -> some View {
        if !request.choices.isEmpty {
            PrettyBoundedScroll(maxHeight: layout.choicesHeight) {
                VStack(alignment: .leading, spacing: isRegular ? 5 : 3) {
                    ForEach(request.orderedChoices) { choice in
                        HStack(alignment: .firstTextBaseline, spacing: 9) {
                            Image(systemName: "circle")
                                .font(.system(size: metrics.bodySize - 2)).foregroundStyle(.inkSecondary)
                                .accessibilityHidden(true)
                            Text(verbatim: choice.label).font(metrics.body).foregroundStyle(Palette.foreground)
                                .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("Choices: " + request.orderedChoices.map(\.label).joined(separator: "; "))
        }
        if let open { openButton(open, metrics: metrics) }
    }

    /// The line under the choices when one of them is an always choice (section H).
    static let alwaysChoiceNote = "An always choice also answers later requests of this kind."

    /// One full-width button per choice in `orderedChoices`, each label in full. The primary one
    /// is `primaryChoiceID`: allow once when the choices name kinds, otherwise the first. The
    /// group is the request's focus target; it never selects or sends a choice by itself. The
    /// always line sits below the group, outside its focus ring.
    @ViewBuilder
    private func choices(_ context: ReplyContext, blocked: Bool, isFocused: Bool, unavailable: String?,
                         metrics: PrettyMetrics, layout: PrettyRequestLayout) -> some View {
        let primaryID = request.primaryChoiceID
        PrettyBoundedScroll(maxHeight: layout.choicesHeight) {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(request.orderedChoices) { choice in
                    Button {
                        guard !blocked else { return }
                        context.draft(request.id).wrappedValue = RequestChoiceButtons.answer(for: choice)
                        context.send(request)
                    } label: {
                        Text(verbatim: choice.label).multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(PrettyFormButtonStyle(isPrimary: choice.id == primaryID, metrics: metrics, fillsWidth: true))
                    .disabled(blocked)
                    .help(unavailable ?? "Reply with \(choice.id)")
                    .accessibilityLabel(choice.label)
                    .accessibilityHint("Replies to request \(request.shortID) with \(choice.id)")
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
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Choices for request \(request.shortID)")
        if request.offersAlwaysChoice {
            Text(verbatim: Self.alwaysChoiceNote)
                .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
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
