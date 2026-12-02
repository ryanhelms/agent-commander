import AppKit
import SwiftUI

// ATOMIC LEVEL: Organisms (Agents worker console).
// A worker tile takes presentation values and emits targeted actions.
//
//   WorkerTile          = ConsoleTitleBar + ConsoleHost + TerminalStatusLine + InputOwnership
//                         (+ RequestPrompt in the focused variant of a worker with no provider
//                            session, and PrettyComposer as its follow-up message box)
//                         (+ ProviderAvailabilityNotice row while a bound Claude adapter has exited or
//                            is being checked after a restart)
//                         (+ ClaudeProgressStatus row above the status line of a tracked local Claude worker)
//                         (+ InterruptReceiptStatus row above the status line: always in the
//                            focused variant, on the wall while the outcome is unresolved or unknown)
//                         (+ FollowUpReceiptStatus row directly above the status line in the focused
//                            variant of a managed local Claude worker with follow-up receipts)
//                         (+ ProviderSessionPanel popover from the action list for a bound worker:
//                            status, capabilities, discovery and explicit reattach; the
//                            CoordinatorConsole opens the same panel from its title-bar menu)
//                         (+ FollowUpContextMenu and FollowUpContextChip in the focused follow-up's
//                            PrettyComposer when the session accepts file links or snapshots)
//                         (+ ElicitationPanel popover from the action list for a bound worker: the
//                            agent's form and URL requests with accept, decline and cancel)
//                         (identityOnly: the title bar and the status line alone, for the parent
//                            pinned over an opened group in a short pane)

// MARK: - WorkerTile

struct WorkerTileActions {
    var toggleZoom: (() -> Void)? = nil
    var openRequest: (() -> Void)? = nil
    /// Opens this worker's next pending request after the one its console marks, by request ID,
    /// in Attention. Present only while the worker has more than one pending request.
    var openFurtherRequest: (() -> Void)? = nil
    /// Opens the pending request a queued follow-up waits for, by that request's exact ID, through
    /// the same routing as `openRequest`. Present only while a queued follow-up waits on one.
    var openFollowUpBlocker: (() -> Void)? = nil
    var copyID: () -> Void = {}
    var handBack: (() -> Void)? = nil
    /// Sends a follow-up message to this worker and reports whether it was accepted. Present
    /// only where the service supports it.
    var sendInput: ((String) async -> Bool)? = nil
    /// File context for the focused follow-up. Present only where the session accepts a file
    /// link or snapshot and a follow-up can be sent.
    var followUpContext: FollowUpContextAccess? = nil
    /// Takes back a queued follow-up by its message ID. Present only where the service offers it.
    var removeQueued: ((String) -> Void)? = nil
    /// A control, interrupt or stop request for this worker is in flight. Its controls wait.
    var isBusy = false
    // Worker operations from the action list. Each row appears only when its action exists.
    var viewAssignment: (() -> Void)? = nil
    var followUp: (() -> Void)? = nil
    var takeControl: (() -> Void)? = nil
    var interrupt: (() -> Void)? = nil
    var stop: (() -> Void)? = nil
    /// Opens the network tray's share sheet for this worker. Present where the network is available.
    var share: (() -> Void)? = nil
}

/// One worker. The wall and the focused (zoomed) view are variants of this single type, so identity,
/// status, terminal output, actions and input ownership cannot drift apart between surfaces.
struct WorkerTile: View {
    /// The contribution registry and its host, for the actions plugins offer in this menu.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?
    @Environment(ContributionHost.self) private var contributionHost: ContributionHost?

    let worker: WorkerPresentation
    var variant: WorkerPaneVariant = .wall
    /// The wall variant without its console: the title bar and the status line alone. An opened
    /// group pins its parent this way where the pane is too short for the parent's tile.
    var identityOnly = false
    var isKeyFocused = false
    /// Present in the focused variant when this worker's request is answered inline.
    var reply: ReplyContext? = nil
    var actions = WorkerTileActions()
    /// When present, the tile's actions open as an anchored list (WorkerActionMenu) whose
    /// presentation the page controls. Without it the tile uses the native menu.
    var menuPresented: Binding<Bool>? = nil
    /// This worker's provider source, when it has one. Both variants offer the same inspector
    /// from the title bar's menu and from the action list.
    var source: ConsoleSourceAccess? = nil
    /// This worker's provider session: status, discovery and reattach. Both variants offer the
    /// same panel from the action list. Nil for a worker without a bound session.
    var providerSession: ProviderSessionAccess? = nil
    /// This worker's structured requests from its agent. Both variants offer the same panel from
    /// the action list. Nil for a worker without a bound session.
    var elicitations: ElicitationAccess? = nil

    /// The provider session when this console shows `PrettyACPConsole`: an ACP-bound worker, in
    /// either variant. Nil otherwise.
    private var prettySession: NativeSession? {
        PrettyACPScope.applies(session: worker.session) ? worker.session : nil
    }

    private var isPending: Bool { worker.request != nil }
    private var isFocusedVariant: Bool { variant == .focused }

    var body: some View {
        VStack(spacing: 0) {
            header
            if isFocusedVariant { conversation } else if !identityOnly { well }
            // While the service checks the session, the availability strip shows its explanation
            // as the restart reason, so it is not repeated here.
            if !identityOnly, let error = worker.error, !error.isEmpty,
               worker.availabilityStatement?.suppressesConsoleNotice != true {
                ConsoleNotice(text: error, state: worker.state)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, isFocusedVariant ? 21 : Metric.tileInset).padding(.vertical, 6)
                    .background(Term.background)
            }
            if !identityOnly {
                availabilityRow
                progressRow
                interruptRow
                followUpRow
            }
            footer
            // A follow-up cannot reach a disconnected worker, or a Claude adapter that has exited or
            // is being checked, so its compose line waits with it.
            if isFocusedVariant, worker.control == .held, !worker.isDisconnected,
               ProviderAvailability.allowsControl(worker.providerAvailability), let sendInput = actions.sendInput {
                // The message box: it queues while a turn runs, and Stop interrupts the turn.
                PrettyComposer(workerName: worker.name, isWorking: worker.isInTurn,
                               queued: worker.console.queuedMessages, send: sendInput, context: actions.followUpContext,
                               removeQueued: actions.removeQueued, stop: actions.interrupt)
            }
        }
        .harnessConsoleSurface(worker.client, attention: isPending)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(summary)
    }

    /// One console title bar for both variants. The focused worker adds its lineage before the
    /// title and its short ID beside the actions; the wall's group header already shows nesting.
    private var header: some View {
        ConsoleTitleBar(title: worker.name, client: worker.client, host: worker.host, platform: worker.platform,
                        location: worker.location, locationIsBranch: worker.locationIsBranch,
                        lineage: isFocusedVariant ? Array(worker.lineage.dropLast()) : [],
                        density: isFocusedVariant ? .focused : .tile) {
            if isFocusedVariant {
                Text("#\(worker.shortID)").font(Term.font(11)).foregroundStyle(Term.text)
                    .lineLimit(1).fixedSize()
                    .help("Worker \(worker.id)").accessibilityLabel("Worker ID \(worker.id)")
            }
            // The menu belongs to a console, and the strip draws none.
            if !identityOnly {
                ConsoleTitlebarMenu(consoleName: worker.name, client: worker.client, source: source)
            }
            actionMenu
                // The action list's own popover is on the button; the session panel is anchored
                // beside it, so the two never share a presenter.
                .background { Color.clear.modifier(ProviderSessionPresentation(access: providerSession)) }
                // The input-request panel has its own anchor beside the same button.
                .background { Color.clear.modifier(ElicitationPresentation(access: elicitations)) }
        }
    }

    /// Wall density: the conversation fills the tile. On an ACP-bound worker, the compact
    /// structured console; its request is answered in the PiP or the focused worker.
    @ViewBuilder private var well: some View {
        if let session = prettySession {
            // The tile's own Reply to request action routes the worker's request by exact ID.
            PrettyACPConsole(worker: worker, session: session, density: .compact,
                             stories: actions.openRequest.map { open in
                                 ActivityStoryContext.opens(worker.request.map { [$0] } ?? []) { _ in open() }
                             })
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            plainConsole
        }
    }

    /// A worker with no provider session: its transcript, or its output verbatim. Before its
    /// first output the tile shows its task.
    private var plainConsole: some View {
        ConsoleHost(worker: worker, density: .compact,
                    live: PrettyLive(state: worker.state, workerName: worker.name, reportsProgress: worker.console.claudeProgress != nil,
                                     reportedPhase: worker.console.claudeProgress?.evidence?.phase,
                                     turnIsRunning: worker.turnIsRunning),
                    waiting: .waiting(for: worker.name, task: worker.task))
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Term.background)
    }

    /// Focused worker: assignment, then the transcript, then the pending request directly after it.
    /// A short transcript takes only its own height, so the request sits partway down as in the
    /// concept. A long transcript scrolls inside the well and the request stays visible below it.
    private var conversation: some View {
        VStack(alignment: .leading, spacing: 0) {
            // One full-width scrollback: the assignment, the transcript, then the request as an
            // inline prompt directly after it.
            if !worker.task.isEmpty {
                ConsoleAssignment(assignment: worker.task, entries: worker.console.transcript, rawOutput: worker.output) {
                    AssignmentBlock(label: assignmentLabel, time: worker.startedAt, text: worker.task, fontSize: 13)
                        .padding(.horizontal, 21).padding(.top, 12).padding(.bottom, 8)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if let session = prettySession {
                // An ACP-bound worker: the structured transcript only, with the request as a
                // native form inside it.
                PrettyACPConsole(worker: worker, session: session, reply: reply)
            } else {
                ConsoleHost(worker: worker, density: .regular, horizontalInset: 21,
                            live: PrettyLive(state: worker.state, workerName: worker.name, reportsProgress: worker.console.claudeProgress != nil,
                                             reportedPhase: worker.console.claudeProgress?.evidence?.phase,
                                             turnIsRunning: worker.turnIsRunning))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .layoutPriority(1)
                if let request = worker.request, let reply {
                    RequestPrompt(request: request, reply: reply, density: .focused, inset: 21)
                        .padding(.top, 8)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            // Takes only the room left over. It never sets the transcript's or the request's size.
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Term.background)
    }

    private var assignmentLabel: String {
        let parent = worker.lineage.dropLast().last
        return parent.map { "Assignment · \($0)" } ?? "Assignment"
    }

    /// A tracked local Claude worker's last reported phase, its time and advancing age, in its
    /// own row above the status line so the footer keeps its actions and
    /// telemetry. While progress is unknown it offers this worker's read-only source inspector.
    /// Absent, with no strip, while the molecule draws nothing (a known worker with no report).
    /// Whether the bound Claude adapter exited or is being checked after a service restart, in its
    /// own row above the progress row. Offers two passive routes: while checking, copying the
    /// command that watches the terminal read-only, and the read-only source inspector. The task
    /// status line below keeps the worker's own state. Absent for a normal worker.
    @ViewBuilder private var availabilityRow: some View {
        if let statement = worker.availabilityStatement {
            ProviderAvailabilityNotice(statement: statement, size: isFocusedVariant ? 11 : 10,
                                       observeCommand: ProviderAvailabilityNotice.observeCommand(workerID: worker.id),
                                       inspectSource: source?.open)
                .padding(.horizontal, isFocusedVariant ? 21 : Metric.tileInset).padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Term.bar)
                .overlay(alignment: .top) { Rectangle().fill(Term.rule).frame(height: 1) }
        }
    }

    @ViewBuilder private var progressRow: some View {
        if let track = worker.console.claudeProgress,
           ClaudeProgressDisplay(track: track, state: worker.state, now: Date()).isVisible {
            // The availability strip above, or the interrupt row below, already offers the source,
            // so it is offered once.
            ClaudeProgressStatus(track: track, state: worker.state, workerName: worker.name,
                                 size: isFocusedVariant ? 11 : 10,
                                 inspectSource: worker.providerAvailability == nil && !interruptOffersSource
                                     ? source?.open : nil)
                .padding(.horizontal, isFocusedVariant ? 21 : Metric.tileInset).padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Term.bar)
                .overlay(alignment: .top) { Rectangle().fill(Term.rule).frame(height: 1) }
        }
    }

    /// The receipt shown on this surface: always in the focused worker, and on the wall only while
    /// its outcome is unresolved or unknown. Nil from an older service.
    private var shownInterruptReceipt: InterruptReceiptStatement? {
        worker.console.interruptReceipt.flatMap { $0.isShown(focused: isFocusedVariant) ? $0 : nil }
    }

    /// The interrupt row offers the read-only source while its outcome is unresolved or unknown,
    /// unless the availability strip already does.
    private var interruptOffersSource: Bool {
        InterruptReceiptStatement.rowOffersSource(worker.console.interruptReceipt, focused: isFocusedVariant,
                                                  hasSource: source != nil,
                                                  availability: worker.providerAvailability)
    }

    /// What happened to the developer's interrupt of this worker's turn, in its own row directly
    /// above the status line. It replaces the generic `interrupt requested`
    /// cue. Passive: it offers only the read-only source inspector; stopping stays in the actions.
    @ViewBuilder private var interruptRow: some View {
        if let statement = shownInterruptReceipt {
            InterruptReceiptStatus(statement: statement, size: isFocusedVariant ? 11 : 10,
                                   inspectSource: interruptOffersSource ? source?.open : nil)
                .padding(.horizontal, isFocusedVariant ? 21 : Metric.tileInset).padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Term.bar)
                .overlay(alignment: .top) { Rectangle().fill(Term.rule).frame(height: 1) }
        }
    }

    /// The focused worker's follow-up receipts, in their own row directly above the status line:
    /// the receipt still awaiting an outcome first, with what it waits for, then the retained latest
    /// outcome. Passive apart from opening the blocking request by its ID.
    @ViewBuilder private var followUpRow: some View {
        if isFocusedVariant, let receipts = worker.console.followUpReceipts, receipts.isShown {
            FollowUpReceiptStatus(receipts: receipts, size: 11, openBlocker: actions.openFollowUpBlocker)
                .padding(.horizontal, 21).padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Term.bar)
                .overlay(alignment: .top) { Rectangle().fill(Term.rule).frame(height: 1) }
        }
    }

    /// One slim status line for both variants: live status, then `[ view request ]` on a wall tile
    /// whose request is answered elsewhere, then input ownership. In the focused variant the
    /// request is the inline prompt above, so the line shows the send key instead.
    private var footer: some View {
        let size: CGFloat = isFocusedVariant ? 12 : 11
        return TerminalStatusLine(state: worker.state, size: size,
                                  inset: isFocusedVariant ? 21 : Metric.tileInset,
                                  request: worker.request,
                                  openRequest: isFocusedVariant ? nil : actions.openRequest,
                                  reconnectingHost: worker.hostIsReconnecting ? worker.host : nil,
                                  statusLabel: worker.statusLabel) {
            if isFocusedVariant, let request = worker.request, !request.isWorkerDisconnected, reply != nil,
               request.choices.isEmpty {
                TermHint(keys: "↩", action: "send", size: size - 1)
            }
            // Further pending requests from this worker, answered in Attention by their own IDs.
            let further = worker.allRequests.count - 1
            if further > 0, let openFurtherRequest = actions.openFurtherRequest {
                Button(further == 1 ? "+1 request" : "+\(further) requests", action: openFurtherRequest)
                    .buttonStyle(TermButtonStyle(ink: Term.amber, size: size - 1))
                    .fixedSize()
                    .help("\(worker.name) has \(further + 1) pending requests. Show the next one in Attention.")
                    .accessibilityLabel("Show the next of \(further + 1) pending requests from \(worker.name)")
            }
            // An answer the service accepted and could not confirm as delivered.
            if isFocusedVariant, let unconfirmed = worker.console.unconfirmedReply {
                Text("reply \(unconfirmed) delivery unknown").font(Term.font(size - 1)).foregroundStyle(Term.amber)
                    .lineLimit(1).fixedSize()
                    .help("Your reply to request \(unconfirmed) was accepted. Whether \(worker.name) received it is unknown.")
                    .accessibilityLabel("Reply to request \(unconfirmed): delivery unknown")
            }
            // What the service reports about the developer's own requests to this worker. A
            // receipt's row above says more, so the generic cue is only for an older service.
            if isFocusedVariant, worker.console.interruptRequested, worker.console.interruptReceipt == nil {
                Text("interrupt requested").font(Term.font(size - 1)).foregroundStyle(Term.amber)
                    .lineLimit(1).fixedSize()
                    .accessibilityLabel("Interrupt requested for \(worker.name)")
            }
            // The follow-up row above says more for a managed local Claude worker.
            if isFocusedVariant, worker.console.followUpReceipts == nil, worker.console.queuedFollowUps > 0 {
                Text(worker.console.queuedFollowUps == 1 ? "1 follow-up queued" : "\(worker.console.queuedFollowUps) follow-ups queued")
                    .font(Term.font(size - 1)).foregroundStyle(Term.cyan)
                    .lineLimit(1).fixedSize()
            }
            if let telemetry = worker.console.telemetry {
                ProviderUsageStatus(telemetry: telemetry, size: size - 1)
            }
            // A normal worker keeps the ownership cue. While exited or checking there is no usable
            // input path: a held lease while checking reads as reserved; otherwise no owner is named.
            if let availability = worker.availabilityStatement {
                if availability.showsReservedInput(control: worker.control) {
                    ReservedInputCue(workerName: worker.name, isKeyFocused: isKeyFocused, size: size - 0.5)
                } else if isKeyFocused {
                    KeyFocusCue(size: size - 0.5)
                }
            } else {
                InputOwnership(workerName: worker.name, control: worker.control,
                               isKeyFocused: isKeyFocused, handBack: actions.handBack,
                               takeControl: isFocusedVariant ? actions.takeControl : nil,
                               isBusy: actions.isBusy, size: size - 0.5,
                               handBackNote: isFocusedVariant ? worker.console.followUpReceipts?.handBackNote : nil,
                               handBackStatement: isFocusedVariant ? worker.console.followUpReceipts?.handBackStatement : nil)
            }
        }
    }

    @ViewBuilder private var actionMenu: some View {
        if let menuPresented {
            Button { menuPresented.wrappedValue.toggle() } label: {
                Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(.consoleHeaderControlInk(active: menuPresented.wrappedValue ? Palette.focus : nil))
                    .frame(width: 23, height: 23).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(.consoleHeaderControlInk(active: menuPresented.wrappedValue ? Palette.focus : nil))
            .popover(isPresented: menuPresented, arrowEdge: .bottom) {
                WorkerActionMenu(worker: worker, isFocused: isFocusedVariant, actions: actions,
                                 inspectSource: source?.open,
                                 openProviderSession: providerSession?.open,
                                 openElicitations: elicitations?.open,
                                 dismiss: { menuPresented.wrappedValue = false })
            }
            .help("Actions for \(worker.name)")
            .accessibilityLabel("Actions for \(worker.name)")
        } else {
            nativeActionMenu
        }
    }

    private var nativeActionMenu: some View {
        Menu {
            if let toggleZoom = actions.toggleZoom {
                Button(isFocusedVariant ? "Return to wall" : "Zoom worker", action: toggleZoom)
            }
            if let openRequest = actions.openRequest {
                Button(worker.isDisconnected ? "View request" : "Reply to request", action: openRequest)
            }
            if let source { Button("Inspect source…", action: source.open) }
            if let elicitations { Button("Input requests…", action: elicitations.open) }
            if let providerSession { Button("Provider session…", action: providerSession.open) }
            if let share = actions.share { Button("Share…", action: share) }
            Divider()
            Button("Copy worker ID", action: actions.copyID)
            ContributedActionItems(subject: .worker(worker.id), registry: contributions?.registry, host: contributionHost)
        } label: {
            // Coloured inside the label and drawn as a plain button: the borderless menu style on
            // macOS paints the glyph in its own dim control tint and ignores the style set outside.
            Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold))
                .foregroundStyle(.consoleHeaderControlInk())
                .frame(width: 23, height: 23).contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .foregroundStyle(.consoleHeaderControlInk())
        .help("Actions for \(worker.name)")
        .accessibilityLabel("Actions for \(worker.name)")
    }

    private var summary: String {
        var parts = [worker.name, worker.client.displayName, "host \(worker.host), \(worker.platform.label)",
                     worker.statusLabel]
        if worker.hostIsReconnecting { parts.append("host reconnecting") }
        if let availability = worker.availabilityStatement { parts.append(availability.summary) }
        // The phase only: the advancing age and freshness are read from the footer cue itself.
        if let evidence = worker.console.claudeProgress?.evidence {
            parts.append("Claude last reported \(evidence.phase.label.lowercased())")
        }
        if let availability = worker.availabilityStatement {
            // Exited or checking: never a live, usable control claim.
            if let control = availability.controlSummary(control: worker.control) { parts.append(control) }
        } else {
            switch worker.control {
            case .observing(let holder): parts.append("directed by \(holder)")
            case .held: parts.append("you have control")
            }
        }
        if let receipt = shownInterruptReceipt {
            parts.append(receipt.summary)
        } else if worker.console.interruptRequested, worker.console.interruptReceipt == nil {
            parts.append("interrupt requested")
        }
        if let receipts = worker.console.followUpReceipts {
            if isFocusedVariant, receipts.isShown { parts.append(receipts.summary) }
            else if worker.console.queuedFollowUps > 0 { parts.append("\(worker.console.queuedFollowUps) follow-ups queued") }
        } else if worker.console.queuedFollowUps > 0 {
            parts.append("\(worker.console.queuedFollowUps) follow-ups queued")
        }
        if let request = worker.request {
            parts.append(request.isWorkerDisconnected
                ? "request \(request.shortID) waiting, reply unavailable until reconnected"
                : request.hostIsReconnecting
                ? "request \(request.shortID) waiting, a reply is held until the host reconnects"
                : "request \(request.shortID) waiting")
        }
        // A request its owner answers is named, and never as something the developer can do.
        if let owner = worker.console.inputOwner {
            for request in worker.observedRequests {
                parts.append("request \(request.shortID) waiting for \(owner.phrase)")
            }
        }
        if let unconfirmed = worker.console.unconfirmedReply { parts.append("reply to request \(unconfirmed) delivery unknown") }
        return parts.joined(separator: ", ")
    }
}

// MARK: - WorkerActionMenu

/// The action list for one identified worker. Its heading names the worker and assignment the
/// actions apply to; interrupt and stop are set apart and say which worker they affect.
struct WorkerActionMenu: View {
    /// The contribution registry and its host, for the actions plugins offer in this menu.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?
    @Environment(ContributionHost.self) private var contributionHost: ContributionHost?
    let worker: WorkerPresentation
    let isFocused: Bool
    let actions: WorkerTileActions
    /// Opens this worker's source inspector. Present only for a worker with a provider source.
    var inspectSource: (() -> Void)? = nil
    /// Opens this worker's provider-session panel. Present only for a worker with a bound session.
    var openProviderSession: (() -> Void)? = nil
    /// Opens this worker's input-request panel. Present only for a worker with a bound session.
    var openElicitations: (() -> Void)? = nil
    let dismiss: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 8) {
                Text(worker.name).font(.system(size: 12, weight: .semibold)).foregroundStyle(Palette.foreground)
                Spacer(minLength: 12)
                Text(worker.shortID).font(TypeRole.monoMeta).foregroundStyle(.inkSecondary)
            }
            .padding(.horizontal, 10).padding(.top, 4).padding(.bottom, 7)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            if let view = actions.viewAssignment { row("doc.text", "View assignment", action: view) }
            if let followUp = actions.followUp { row("bubble.left", "Send follow-up…", action: followUp) }
            if let zoom = actions.toggleZoom {
                row("arrow.up.left.and.arrow.down.right", isFocused ? "Return to wall" : "Zoom worker",
                    key: isFocused ? "⌘[" : "⌘]", action: zoom)
            }
            if let reply = actions.openRequest {
                row("bell", worker.isDisconnected ? "View request" : "Reply to request", action: reply)
            }
            if let inspectSource {
                row("doc.text.magnifyingglass", "Inspect source…", label: "Inspect the source of \(worker.name)",
                    action: inspectSource)
            }
            if let openElicitations {
                row("list.bullet.rectangle", "Input requests…",
                    label: "Structured input requests from the agent of \(worker.name)",
                    action: openElicitations)
            }
            if let openProviderSession {
                row("arrow.triangle.2.circlepath", "Provider session…",
                    label: "Provider session, discovery and reattach for \(worker.name)",
                    action: openProviderSession)
            }
            if worker.control != .held, let take = actions.takeControl {
                row("hand.raised", "Take control", label: "Take control of \(worker.name)",
                    isEnabled: !actions.isBusy, action: take)
            }
            if worker.control == .held, let handBack = actions.handBack {
                row("arrow.uturn.backward", "Hand back control", label: "Hand back control of \(worker.name)",
                    isEnabled: !actions.isBusy, action: handBack)
            }
            if let share = actions.share {
                row("square.and.arrow.up", "Share…", label: "Share \(worker.name) with a friend on the network", action: share)
            }
            row("doc.on.doc", "Copy worker ID", action: actions.copyID)
            // What plugins offer on a worker. A press sends the plugin this worker's ID only.
            ForEach(ContributedActionItems.actions(.worker(worker.id), contributions?.registry, contributionHost)) { action in
                row("puzzlepiece.extension", "\(action.title) (\(action.pluginName))") {
                    Task { await contributionHost?.perform(action, on: .worker(worker.id)) }
                }
            }
            if actions.interrupt != nil || actions.stop != nil {
                Hairline().padding(.vertical, 5)
                if let interrupt = actions.interrupt {
                    row("waveform.path.ecg", worker.interruptPending ? "Interrupt requested" : "Interrupt turn",
                        label: "Interrupt the current turn of \(worker.name)",
                        isEnabled: !actions.isBusy && !worker.interruptPending, action: interrupt)
                }
                if let stop = actions.stop {
                    row("stop.circle", "Stop worker…", tone: .failure, label: "Stop \(worker.name)",
                        isEnabled: !actions.isBusy, action: stop)
                }
            }
        }
        .padding(8)
        .frame(width: 232, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Actions for \(worker.name)")
    }

    private func row(_ symbol: String, _ title: String, key: String? = nil, tone: Tone? = nil,
                     label: String? = nil, isEnabled: Bool = true, action: @escaping () -> Void) -> some View {
        Button {
            dismiss()
            action()
        } label: {
            HStack(spacing: 9) {
                Image(systemName: symbol).font(.system(size: 12)).frame(width: 16)
                Text(title).font(.system(size: 13))
                Spacer(minLength: 10)
                if let key { KeyCap(keys: key) }
            }
            .foregroundStyle(tone?.color ?? Color(hex: 0xE3E5EE))
            .padding(.horizontal, 10)
            .frame(minHeight: 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!isEnabled)
        .opacity(isEnabled ? 1 : 0.45)
        .accessibilityLabel(label ?? title)
    }
}
