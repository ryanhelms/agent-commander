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
            openProject: { path in
                if let project = await agents.openProject(path: path) { return .opened(project) }
                return agents.projectCatalog == .unsupported ? .noCatalog : .refused
            },
            // Per-worker control. Each call names its worker; the model decides, per worker, which
            // of them apply (see the `can…` queries below).
            handBack: { workerID in Task { await agents.handBack(workerID) } },
            sendFollowUp: { workerID, text in await agents.sendFollowUp(to: workerID, text: text) },
            sendFollowUpWithContext: { workerID, text, context in
                await agents.sendFollowUp(to: workerID, text: text, context: context)
            },
            // The chosen file is read on this Mac, for the named worker's scope only.
            prepareFollowUpContext: { url, kind, scope in FollowUpContextReader.prepare(url, kind: kind, scope: scope) },
            // Status, discovery and reattach name the worker only. The model owns every request.
            providerSession: agents.providerSessionIntents,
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
            workerIsBusy: { workerID in agents.workerActions.contains(workerID) },
            // Source reads name only the worker. The service resolves its bound session.
            source: ConsoleSourceIntents(
                inspect: { workerID in agents.source.inspect(workerID) },
                select: { source in agents.source.select(source) },
                loadMore: { agents.source.loadMore() },
                retry: { agents.source.retry() },
                follow: { agents.source.follow() }),
            // Entry fields come from the state the app already holds, for the named worker only.
            recordDetail: { workerID, entryID in agents.recordDetail(workerID: workerID, entryID: entryID) },
            // A prompt's media is read by its own worker and turn. The model owns the read.
            promptAttachments: agents.promptAttachmentIntents,
            // A reported file is opened for the named worker only, and only on this Mac.
            toolLocation: agents.toolLocationIntents)
    }
}
