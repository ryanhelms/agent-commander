import Foundation

extension WorkspaceIntents {
    @MainActor init(agents: AgentsStore, needsYou: NeedsYouStore) {
        self.init(
            selectRun: { id in agents.select(id) },
            // By exact ID. The model checks who answers the request now, at the moment of sending.
            reply: { requestID, answer in await needsYou.reply(requestID: requestID, text: answer) },
            stopRun: { runID in
                guard let run = agents.runs.first(where: { $0.id == runID }) else { return }
                Task { await agents.stop(run) }
            },
            reconnect: { Task { await agents.refresh(allowStart: true) } },
            dismissNotice: { agents.notice = nil },
            createRun: { path, task, title, key in
                try await agents.create(path: path, task: task, title: title, operationID: key)
            },
            // A run in a recorded project names the project. The service supplies its folder.
            createRunInProject: { projectID, task, title, key in
                try await agents.create(projectID: projectID, task: task, title: title, operationID: key)
            },
            // A plugin's harness: the same two routes, with the harness ID as the client.
            createRunWithHarness: { run in
                if let projectID = run.projectID {
                    try await agents.create(projectID: projectID, task: run.task, title: run.title, client: run.harness, operationID: run.operationID)
                } else {
                    try await agents.create(path: run.path, task: run.task, title: run.title, client: run.harness, operationID: run.operationID)
                }
            },
            // Per-worker control. Each call names its worker; the model decides, per worker, which
            // of them apply (see the `can…` queries below).
            handBack: { workerID in Task { await agents.handBack(workerID) } },
            sendFollowUp: { workerID, text in await agents.sendFollowUp(to: workerID, text: text) },
            // Input requests name the worker; the model checks its bound session and owns replies.
            elicitations: needsYou.elicitationIntents,
            takeControl: { workerID in Task { await agents.takeControl(workerID) } },
            interruptWorker: { workerID in Task { await agents.interruptWorker(workerID) } },
            stopWorker: { workerID in Task { await agents.stopWorker(workerID) } },
            cancelFollowUp: { workerID, messageID in Task { await agents.cancelFollowUp(workerID, messageID: messageID) } },
            canControlWorker: { workerID in agents.canControlWorker(workerID) },
            canInterruptWorker: { workerID in agents.canInterruptWorker(workerID) },
            canStopWorker: { workerID in agents.canStopWorker(workerID) },
            // The model's one gate for the owner's text to a recovered coordinator.
            canSendCoordinatorFollowUp: { workerID in agents.canSendCoordinatorFollowUp(workerID) },
            workerIsBusy: { workerID in agents.workerActions.contains(workerID) })
    }
}

/// The Agents console operations furnished by one window presentation session.
struct AgentsConsoleIntents {
    var source: ConsoleSourceIntents? = nil
    var providerSession: ProviderSessionIntents? = nil
    var records: ConsoleRecordAccess? = nil
    /// A follow-up with files carries the exact text, then each file in order.
    var sendFollowUpWithContext: (@MainActor (_ workerID: String, _ text: String,
                                              _ context: [FollowUpContextItem]) async -> Bool)? = nil
    /// The feature reads the chosen file on this Mac for the named worker's scope.
    var prepareFollowUpContext: (@MainActor (_ url: URL, _ kind: FollowUpContextKind,
                                             _ scope: FollowUpContextScope) -> Result<FollowUpContextItem, FollowUpContextError>)? = nil
}

extension AgentsStore {
    var consoleIntents: AgentsConsoleIntents {
        AgentsConsoleIntents(
            source: ConsoleSourceIntents(
                inspection: { [self] in source.inspection },
                inspect: { [self] workerID in source.inspect(workerID) },
                select: { [self] kind in source.select(kind) },
                loadMore: { [self] in source.loadMore() },
                retry: { [self] in source.retry() },
                follow: { [self] in source.follow() }),
            providerSession: providerSessionIntents,
            records: ConsoleRecordAccess(
                detail: { [self] workerID, entryID in recordDetail(workerID: workerID, entryID: entryID) },
                attachments: promptAttachmentIntents,
                toolLocation: toolLocationIntents),
            sendFollowUpWithContext: { [self] workerID, text, context in
                await sendFollowUp(to: workerID, text: text, context: context)
            },
            prepareFollowUpContext: { url, kind, scope in FollowUpContextReader.prepare(url, kind: kind, scope: scope) })
    }
}
