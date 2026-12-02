import Foundation

extension WorkerPresentation {
    /// The request this worker's open approval call is anchored to: the developer's when there is
    /// one, otherwise the first its owner answers. The call reads the same whoever answers.
    var anchoringRequest: RequestPresentation? { request ?? observedRequests.first }

    /// What the worker's surfaces say about its availability. Nil while it is normal.
    var availabilityStatement: ProviderAvailabilityStatement? {
        providerAvailability.map { ProviderAvailabilityStatement(availability: $0, serviceError: error, workerName: name) }
    }

    /// The scope a follow-up's file context is prepared in. Nil when the session accepts neither a
    /// file link nor a snapshot.
    var followUpContextScope: FollowUpContextScope? {
        guard let promptCapabilities = console.promptCapabilities, promptCapabilities.acceptsFileContext else { return nil }
        return FollowUpContextScope(workerID: id, host: host, checkout: checkout, capabilities: promptCapabilities)
    }

    /// An interrupt of this worker's current turn is waiting: the legacy flag, or an unresolved
    /// receipt for the turn the worker is in now. The action list shows it as requested.
    var interruptPending: Bool {
        if console.interruptRequested { return true }
        guard let receipt = console.interruptReceipt, receipt.receipt.isUnresolved else { return false }
        return receipt.activeTurnID == receipt.receipt.turnID
    }
}

extension WorkerTileActions {
    /// Binds the live operations to this worker. The host still supplies navigation, confirmation,
    /// reply and Share actions so the same console can be drawn in other windows.
    @MainActor init(agentsWorker worker: WorkerPresentation, variant: WorkerPaneVariant,
                    intents: WorkspaceIntents, console: AgentsConsoleIntents, allowsControl: Bool,
                    openWorker: @escaping () -> Void, focusWorker: @escaping () -> Void,
                    confirmStop: @escaping () -> Void, openBlockingRequest: ((RequestPresentation) -> Void)? = nil) {
        self.init()
        let id = worker.id
        let held = worker.control == .held
        let canControl = allowsControl && (intents.canControlWorker?(id) ?? true)
        let canInterrupt = allowsControl && (intents.canInterruptWorker?(id) ?? true)
        let canStop = intents.canStopWorker?(id) ?? true
        handBack = held && canControl ? intents.handBack.map { handBack in { handBack(id) } } : nil
        takeControl = !held && canControl ? intents.takeControl.map { take in { take(id) } } : nil
        interrupt = canInterrupt ? intents.interruptWorker.map { interrupt in { interrupt(id) } } : nil
        stop = canStop && intents.stopWorker != nil ? confirmStop : nil
        if allowsControl {
            sendInput = intents.sendFollowUp.map { send in { text in await send(id, text) } }
            removeQueued = intents.cancelFollowUp.map { cancel in { message in cancel(id, message) } }
            if sendInput != nil, let scope = worker.followUpContextScope, let prepare = console.prepareFollowUpContext,
               let send = console.sendFollowUpWithContext {
                followUpContext = FollowUpContextAccess(
                    linkUnavailable: scope.linkUnavailableReason,
                    snapshotUnavailable: scope.snapshotUnavailableReason,
                    prepare: { url, kind in prepare(url, kind, scope) },
                    send: { text, context in await send(id, text, context) })
            }
        }
        isBusy = intents.workerIsBusy?(id) ?? false
        // The queued follow-up opens its own pending request through the window's existing route.
        if let request = worker.console.followUpReceipts?.blockingRequest, let openBlockingRequest {
            openFollowUpBlocker = { openBlockingRequest(request) }
        }
        let rich = intents.offersWorkerOperations
        viewAssignment = rich && variant == .wall ? openWorker : nil
        if rich && sendInput != nil && (held || takeControl != nil) {
            let take = takeControl
            followUp = {
                if !held { take?() }
                focusWorker()
            }
        }
    }
}
