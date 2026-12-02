import Foundation

extension WorkerTileActions {
    /// Binds the live operations to this worker. The host still supplies navigation, confirmation,
    /// reply and Share actions so the same console can be drawn in other windows.
    @MainActor init(agentsWorker worker: WorkerPresentation, variant: WorkerPaneVariant,
                    intents: WorkspaceIntents, console: AgentsConsoleIntents, allowsControl: Bool,
                    openWorker: @escaping () -> Void, focusWorker: @escaping () -> Void,
                    confirmStop: @escaping () -> Void) {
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
