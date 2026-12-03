import Foundation

extension WorkspacePresentation {
    @MainActor init(agents: AgentsStore, needsYou: NeedsYouStore) {
        let networkOperations = agents.networkOperations
        let contents = agents.runs.map { RunContent(run: $0, networkOperations: networkOperations) }
        let summaries = agents.runs.map(RunSummary.init(run:))
        var inputs = ShellNavigationState()
        inputs[AgentsSystemPlugin.pluginID, as: AgentsNavigationInput.self] =
            AgentsNavigationInput(projects: ProjectEntry.list(catalog: agents.projects, runs: summaries))
        self.init(connection: agents.connection, notice: agents.notice, isStopping: agents.isStopping,
                  runs: summaries,
                  selected: contents.first { $0.id == agents.selectedID },
                  pending: contents.flatMap(\.awaiting),
                  sending: needsYou.sending,
                  navigationInputs: inputs, allRuns: contents)
    }

    var projects: [ProjectEntry] {
        navigationInputs[AgentsSystemPlugin.pluginID, as: AgentsNavigationInput.self]?.projects ?? []
    }

    /// The project row the selected run belongs to.
    var selectedProject: ProjectEntry? {
        guard let selected else { return nil }
        return projects.first { $0.runIDs.contains(selected.id) }
    }

    func project(_ key: String) -> ProjectEntry? { projects.first { $0.key == key } }

    /// A project's runs for its overview, newest first: the ones still going, then the rest.
    func runs(in entry: ProjectEntry) -> (active: [RunContent], earlier: [RunContent]) {
        let members = Set(entry.runIDs)
        let own = allRuns.filter { members.contains($0.id) }.reversed()
        return (own.filter(\.isActive), own.filter { !$0.isActive })
    }
}

extension RunSummary {
    init(run: Run) {
        self.init(id: run.id, project: run.project, path: run.path, title: run.title,
                  status: TaskState(api: run.status), projectID: run.projectID)
    }
}

extension RunContent {
    init(run: Run, networkOperations: NetworkOperationRecords = NetworkOperationRecords()) {
        let workers = run.workers ?? []
        let byID = Dictionary(workers.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let pending = (run.requests ?? []).filter { $0.status == "pending" }
        // Every pending request per worker, in the service's stable order. The first is the one the
        // worker's inline form answers; all of them are projected by ID into Attention.
        let requestsByWorker = Dictionary(grouping: pending, by: \.workerID)
        // Answers the service accepted and could not confirm as delivered: the latest one per worker.
        let unconfirmed = (run.requests ?? []).filter { $0.status != "pending" && $0.deliveryIsUnknown }
        let unconfirmedByWorker = Dictionary(unconfirmed.map { ($0.workerID, $0) }, uniquingKeysWith: { _, last in last })
        let runClient = run.client
        let runTitle = run.title
        let coordinatorID = run.coordinatorID
        let live = CommanderLiveState(run: run)
        let operations = networkOperations.owned(by: run)

        func parents(of worker: Worker) -> [String] {
            var names: [String] = []
            var seen: Set<String> = [worker.id]
            var current = worker
            while let parent = byID[current.parentID], parent.id != coordinatorID, seen.insert(parent.id).inserted {
                names.insert(parent.name, at: 0)
                current = parent
            }
            return names
        }

        // Each worker's entries are built once: for its own console, and for the background
        // line of the console that delegated it.
        var transcripts: [String: [TranscriptEntry]] = [:]
        func transcript(of worker: Worker) -> [TranscriptEntry] {
            if let built = transcripts[worker.id] { return built }
            let built = CommanderActivity.annotate(TranscriptEntry.entries(from: worker.messages ?? []), live: live,
                                                   console: worker.id, networkOperations: operations)
            transcripts[worker.id] = built
            return built
        }
        // Who answers each worker's pending input, by the one rule `NeedsYouStore.pending` reads.
        let routes = Dictionary(workers.map { ($0.id, run.inputRoute(of: $0)) }, uniquingKeysWith: { first, _ in first })
        let records = BackgroundJobs.Records(workers: byID, requests: run.requests ?? [], integrations: live.integrations,
                                             networkOperations: operations,
                                             transcript: { transcript(of: $0) },
                                             questionOwner: { worker in
                                                 routes[worker.id]?.isDeveloper == false ? run.inputOwner(of: worker) : nil
                                             })

        func present(_ worker: Worker) -> WorkerPresentation {
            let isCoordinator = worker.id == coordinatorID
            let ancestors = parents(of: worker)
            let holder = ancestors.last ?? runTitle
            let client = AgentClient(worker.client, fallback: runClient)
            let branch = worker.branch?.trimmingCharacters(in: .whitespaces) ?? ""
            let platform = HostPlatform(serviceHost: worker.host)
            // Commander calls carry the current state of their request, follow-up or integration
            // from this run, by exact ID, so Pretty never shows a pending request as done or a
            // finished follow-up as queued. No polling: the workspace projection holds it all.
            let transcript = transcript(of: worker)
            let background = BackgroundJobs.jobs(entries: transcript, records: records, console: worker.id)
            let questions = requestsByWorker[worker.id] ?? []
            let state = TaskState(api: worker.state, hasPendingRequest: !questions.isEmpty)
            // The service's own explanation, or a plain statement when it sent none.
            let explanation = worker.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let disconnectReason: String? = state == .disconnected
                ? (explanation.isEmpty ? "The connection to \(worker.host) was lost." : explanation) : nil
            // A persistent link that is reconnecting. A disconnected worker is reported as that alone.
            let reconnecting = state != .disconnected
                && worker.connection?.lowercased() == Worker.connectionReconnecting
            let telemetry = worker.boundSession.map { _ in
                ProviderTelemetry.reported(fields: worker.allFields, messages: worker.messages ?? [])
            }
            let asked = questions.map { question in
                // From the full transcript: the PiP's window could hide a competing open call.
                let status = PrettyRunStatus(state: state, entries: transcript)
                let offersChoices = !(question.choices ?? []).isEmpty
                // A permission that names its call marks that call or none: the one-open-call
                // rule is only for a request that names none.
                let exactToolID = offersChoices ? question.providerToolCallID.flatMap {
                    status.approvalToolID(worker: worker.id, providerToolCallID: $0)
                } : nil
                let awaitingToolID = question.providerToolCallID == nil
                    ? status.awaitingToolID(choiceRequestPending: offersChoices) : exactToolID
                let console = RequestConsolePresentation(
                    contextEntries: TranscriptEntry.recent(transcript),
                    turnEntries: TranscriptEntry.currentTurn(transcript),
                    workerBackgroundJobs: background,
                    workerTelemetry: telemetry,
                    workerTurnIsRunning: TaskState(api: worker.state).isActiveTurn,
                    exactApprovalToolID: exactToolID,
                    // Also from the full transcript: the window could cut off the request's Ask.
                    requestWorkflow: CommanderActivity.workflow(request: question.id, in: transcript,
                                                                awaitingToolID: awaitingToolID))
                return RequestPresentation(
                    id: question.id, shortID: Identifier.short(question.id), question: question.question,
                    workerID: worker.id, workerName: worker.name, workerIsCoordinator: isCoordinator,
                    client: client, runID: run.id, runTitle: runTitle, project: run.project, host: worker.host,
                    platform: platform, inputHolder: isCoordinator ? worker.name : holder,
                    contextTail: Self.tail(of: worker.output),
                    disconnectReason: disconnectReason,
                    hostIsReconnecting: reconnecting,
                    workerSession: worker.boundSession,
                    choices: question.choices ?? [],
                    toolCall: question.toolCall,
                    awaitingApprovalToolID: awaitingToolID,
                    providerPlanDigest: question.providerPlanDigest,
                    details: console.details)
            }
            // The developer's requests are the worker's actionable ones. The rest stay with the
            // worker as observed status, by the same IDs, until the developer takes control.
            let developerAnswers = routes[worker.id]?.isDeveloper ?? true
            let observed = developerAnswers ? [] : asked
            let requests = developerAnswers ? asked : []
            let request = requests.first
            let claudeProgress = ClaudeProgressTrack.eligible(worker, isCoordinator: isCoordinator)
            let console = WorkerConsolePresentation(
                transcript: transcript,
                queuedFollowUps: (worker.control?.messages ?? []).filter { $0.status == "queued" }.count,
                queuedMessages: isCoordinator ? [] : QueuedFollowUp.queued(worker.control),
                // Only a managed local Claude worker, the same scope as its progress track.
                followUpReceipts: claudeProgress == nil ? nil
                    : FollowUpReceipts(control: worker.control, workerID: worker.id, workerName: worker.name,
                                       requests: requests),
                interruptRequested: worker.control?.interruptRequested == true,
                interruptReceipt: isCoordinator ? nil : worker.control.flatMap { control in
                    control.interrupt.map {
                        InterruptReceiptStatement(receipt: $0, workerName: worker.name,
                                                  activeTurnID: control.activeTurnID)
                    }
                },
                unconfirmedReply: unconfirmedByWorker[worker.id].map { Identifier.short($0.id) },
                telemetry: telemetry,
                claudeProgress: claudeProgress,
                promptCapabilities: isCoordinator ? nil : worker.control?.promptCapabilities,
                backgroundJobs: background,
                inputOwner: developerAnswers || isCoordinator ? nil : run.inputOwner(of: worker))
            // The service's control record is the authority on who directs a worker. The
            // coordinator is never taken over.
            let control: InputControl = !isCoordinator && worker.control?.held == true
                ? .held : .observing(holder: isCoordinator ? worker.name : holder)
            return WorkerPresentation(
                id: worker.id, shortID: Identifier.short(worker.id), name: worker.name, client: client,
                host: worker.host, platform: platform,
                location: branch.isEmpty ? URL(filePath: worker.worktree).lastPathComponent : branch,
                locationIsBranch: !branch.isEmpty,
                task: worker.task, output: worker.output, error: worker.error,
                state: state,
                isCoordinator: isCoordinator,
                lineage: isCoordinator ? [runTitle] : [runTitle] + ancestors + [worker.name],
                parentID: isCoordinator || worker.parentID.isEmpty ? nil : worker.parentID,
                control: control,
                request: request,
                startedAt: Timestamp.clock(worker.createdAt, seconds: true),
                hostIsReconnecting: reconnecting,
                session: worker.boundSession,
                consoleRestriction: isCoordinator ? nil
                    : ProviderAvailability.consoleRestriction(for: worker, control: control),
                pendingRequests: requests,
                checkout: worker.worktree,
                turnIsRunning: TaskState(api: worker.state).isActiveTurn,
                observedRequests: observed,
                details: console.details)
        }

        // Wall: root workers without children fill the top rows; a root with nested workers becomes a group.
        let delegates = run.delegates
        let delegateIDs = Set(delegates.map(\.id))
        let children = Dictionary(grouping: delegates, by: \.parentID)
        var layout = WallLayout()
        var visited = Set<String>()
        func descendants(of worker: Worker) -> [Worker] {
            var found: [Worker] = []
            for child in children[worker.id] ?? [] where visited.insert(child.id).inserted {
                found.append(child)
                found += descendants(of: child)
            }
            return found
        }
        for root in delegates where !delegateIDs.contains(root.parentID) {
            guard visited.insert(root.id).inserted else { continue }
            let nested = descendants(of: root)
            if nested.isEmpty {
                layout.leaves.append(present(root))
            } else {
                layout.groups.append(WorkerGroup(parent: present(root), members: nested.map(present)))
            }
        }
        // A parent cycle would leave workers unvisited; show them as leaves so nothing disappears.
        for worker in delegates where visited.insert(worker.id).inserted {
            layout.leaves.append(present(worker))
        }

        let coordinator = run.coordinator.map(present)
        let everyone = (coordinator.map { [$0] } ?? []) + layout.workers
        self.init(
            id: run.id, shortID: Identifier.short(run.id), project: run.project, path: run.path,
            title: runTitle, task: run.task, client: AgentClient(runClient),
            branch: run.branch.flatMap { $0.isEmpty ? nil : $0 },
            startedAt: Timestamp.clock(run.createdAt),
            status: TaskState(api: run.status), canStop: run.canStop,
            coordinator: coordinator, wall: layout,
            awaiting: everyone.flatMap(\.allRequests))
    }

    /// Last two non-empty lines of terminal output, used as context beside a pending question.
    static func tail(of output: String) -> [String] {
        let lines = output.split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        return lines.suffix(2).map { $0.count > 90 ? String($0.prefix(90)) + "…" : $0 }
    }
}
