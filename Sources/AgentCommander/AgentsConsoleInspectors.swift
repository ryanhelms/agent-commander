import SwiftUI

/// The Agents presentation session owns the source inspector and provider-session panel
/// for one window. Each selects a worker independently of the console currently drawn.
@Observable @MainActor
final class AgentsConsoleInspectors {
    var sourceWorkerID: String?
    var providerSessionWorkerID: String?

    /// Wait for the menu or list to close and, after a reveal, the console to mount.
    func presentSource(of workerID: String, after delay: Duration = .milliseconds(120)) {
        Task {
            try? await Task.sleep(for: delay)
            sourceWorkerID = workerID
        }
    }

    /// Wait for the menu that asked for the panel to close.
    func presentProviderSession(of workerID: String) {
        Task {
            try? await Task.sleep(for: .milliseconds(120))
            providerSessionWorkerID = workerID
        }
    }

    /// Source access for a console that hosts the inspector: a wall tile, the focused worker or
    /// the coordinator. Nil for a worker without a provider session, and where no source can be
    /// read, so those consoles are unchanged. The inspection is handed over only when it is this
    /// worker's, so another worker's records are never drawn here.
    func sourceAccess(_ worker: WorkerPresentation, content: WorkspacePresentation,
                      intents: AgentsConsoleIntents) -> ConsoleSourceAccess? {
        guard let session = worker.session, let intents = intents.source else { return nil }
        let id = worker.id
        let isPresented = Binding(
            get: { self.sourceWorkerID == id },
            set: { shown in
                if shown { self.sourceWorkerID = id }
                else if self.sourceWorkerID == id { self.sourceWorkerID = nil }
            })
        let panel = ConsoleSourceAccess.Panel(
            isPresented: isPresented,
            inspection: content.sourceInspection.flatMap { $0.workerID == id ? $0 : nil },
            select: { source in intents.select(source) },
            loadMore: { intents.loadMore() },
            retry: { intents.retry() },
            copy: RecordPasteboard.copy,
            follow: { intents.follow?() },
            // Changes when the worker gains an entry or changes state, not as text streams into
            // an entry, so the open source is checked for new records at that pace.
            revision: "\(worker.transcript.count) \(worker.state)")
        return ConsoleSourceAccess(workerName: worker.name, client: worker.client, session: session,
                                   open: { self.presentSource(of: id) }, panel: panel)
    }

    /// Provider-session access for a console: a wall tile, the focused worker or the coordinator.
    /// Nil where `ProviderSessionAccess.isOffered` says the worker has no action and where the
    /// service offers none. The reading is handed over only when it is this worker's, and reattach
    /// always names this worker.
    func providerSessionAccess(_ worker: WorkerPresentation, intents: AgentsConsoleIntents) -> ProviderSessionAccess? {
        guard ProviderSessionAccess.isOffered(to: worker), let intents = intents.providerSession else { return nil }
        let session = worker.session
        let id = worker.id
        let isPresented = Binding(
            get: { self.providerSessionWorkerID == id },
            set: { shown in
                if shown { self.providerSessionWorkerID = id }
                else if self.providerSessionWorkerID == id { self.providerSessionWorkerID = nil }
            })
        let panel = ProviderSessionAccess.Panel(
            isPresented: isPresented,
            inspection: intents.inspection().flatMap { $0.workerID == id ? $0 : nil },
            refresh: { intents.refresh() },
            discover: { intents.discover() },
            loadMore: { intents.loadMore() },
            reattach: { acknowledge in intents.reattach(id, acknowledge) },
            copy: RecordPasteboard.copy,
            isCoordinator: worker.isCoordinator)
        return ProviderSessionAccess(workerID: id, workerName: worker.name, client: worker.client, session: session,
                                     open: { self.presentProviderSession(of: id) }, panel: panel)
    }
}

extension CockpitPresentationState {
    /// Source access for a compact request surface (the PiP, in the window or floating). Its
    /// action shows the asking worker's console and opens the inspector there.
    func sourcePointer(for request: RequestPresentation, reveal: @escaping () -> Void) -> ConsoleSourceAccess? {
        guard let session = request.workerSession, SystemPlugins.consoleIntents(in: self).source != nil else { return nil }
        let inspectors = SystemPlugins.consoleInspectors(for: self)
        return ConsoleSourceAccess(workerName: request.workerName, client: request.client, session: session,
                                   open: { [weak inspectors] in
                                       reveal()
                                       inspectors?.presentSource(of: request.workerID, after: .milliseconds(400))
                                   })
    }
}

extension AgentsPresentationSession {
    /// The stack projects jobs from its run. A worker link zooms within that run. Request
    /// links resolve only exact pending IDs and hand off to the window's existing reply route.
    func backgroundWorkAccess(content: WorkspacePresentation, ui: CockpitPresentationState,
                              openRequest: @escaping @MainActor (RequestPresentation) -> Void) -> BackgroundWorkAccess {
        let openWorker: @MainActor (String) -> Void = { workerID in
            ui.zoomedRemoteWorkerID = nil
            ui.zoomedWorkerID = workerID
            ui.returnFocusWorkerID = workerID
        }
        let openPendingRequest: @MainActor (String) -> Void = { requestID in
            if let request = content.pending.first(where: { $0.id == requestID }) { openRequest(request) }
        }
        return BackgroundWorkAccess(isConnected: content.connection == .online,
                                    openWorker: openWorker, openRequest: openPendingRequest)
    }
}

/// Keep record actions, inspector subscriptions and background navigation scoped to the window.
struct AgentsConsoleAccess: ViewModifier {
    let inspectors: AgentsConsoleInspectors
    let intents: AgentsConsoleIntents
    let backgroundWork: BackgroundWorkAccess

    func body(content: Content) -> some View {
        let presentSource: @MainActor (String) -> Void = { workerID in inspectors.presentSource(of: workerID) }
        let openSource = intents.source == nil ? nil : presentSource
        content
            .consoleRecordAccess(intents.records, openSource: openSource)
            .environment(\.backgroundWork, backgroundWork)
            .onChange(of: inspectors.sourceWorkerID) { _, workerID in intents.source?.inspect(workerID) }
            .onChange(of: inspectors.providerSessionWorkerID) { _, workerID in intents.providerSession?.inspect(workerID) }
    }
}
