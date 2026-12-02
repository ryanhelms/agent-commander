import Foundation
import Testing
@testable import AgentCommander

@MainActor @Suite struct AgentsConsoleControlsTests {
    private func worker(_ control: InputControl) -> WorkerPresentation {
        WorkerPresentation(id: "target", shortID: "target", name: "Reviewer", client: .claude, host: "",
                           platform: .localMac, location: "main", locationIsBranch: true, task: "",
                           output: "", error: nil, state: .idle, isCoordinator: false,
                           lineage: ["run"], control: control, request: nil, startedAt: nil,
                           checkout: "/workspace/target",
                           details: WorkerConsolePresentation(promptCapabilities: .init(resourceLink: true)).details)
    }

    @Test func workerSnapshotsCompareTheirConsoleStateByValue() {
        let original = worker(.held)
        var updated = worker(.held)
        #expect(original == updated)

        var console = updated.console
        console.queuedFollowUps = 1
        updated.details = console.details
        #expect(original != updated)
        #expect(updated.console == console)
        #expect(original.console.queuedFollowUps == 0)

        updated.details = WorkerConsolePresentation().details
        #expect(updated.details == nil)
        #expect(updated.console == WorkerConsolePresentation())
        #expect(PresentationDetails(1) != PresentationDetails("1"))
    }

    @Test func aWorkerConsoleRoutesControlAndFollowUpToItsExactWorker() async throws {
        let target = worker(.observing(holder: "Coordinator"))
        var calls: [String] = []
        var intents = WorkspaceIntents(selectRun: { _ in }, reply: { _, _ in false }, stopRun: { _ in },
                                       reconnect: {}, dismissNotice: {}, createRun: { _, _, _, _ in })
        intents.takeControl = { calls.append("take " + $0) }
        intents.sendFollowUp = { calls.append("send " + $0 + " " + $1); return true }
        intents.interruptWorker = { calls.append("interrupt " + $0) }
        intents.stopWorker = { _ in Issue.record("Stop must ask before sending an intent") }
        intents.canInterruptWorker = { $0 == target.id }
        intents.workerIsBusy = { $0 == target.id }
        intents.cancelFollowUp = { calls.append("cancel " + $0 + " " + $1) }
        let ui = CockpitPresentationState()
        var console = AgentsConsoleIntents()
        console.prepareFollowUpContext = { _, _, scope in
            #expect(scope.workerID == target.id)
            #expect(scope.checkout == "/workspace/target")
            return .failure(.unavailable("fixture"))
        }
        console.sendFollowUpWithContext = { id, text, _ in
            calls.append("context " + id + " " + text)
            return true
        }

        SystemPlugins.installConsoleIntents(console, in: ui)
        let tile = SystemPlugins.workerConsoleActions(
            for: target, variant: .wall, in: intents, ui: ui, allowsControl: true,
            openWorker: { calls.append("assignment") }, focusWorker: { calls.append("focus") },
            confirmStop: { calls.append("confirm") })

        #expect(tile.isBusy)
        #expect(tile.handBack == nil)
        tile.viewAssignment?()
        tile.followUp?()
        tile.interrupt?()
        tile.removeQueued?("queued-message")
        tile.stop?()
        #expect(await tile.sendInput?("keep spacing ") == true)
        let context = try #require(tile.followUpContext)
        let separateWindow = SystemPlugins.workerConsoleActions(
            for: target, variant: .wall, in: intents, ui: CockpitPresentationState(), allowsControl: true,
            openWorker: {}, focusWorker: {}, confirmStop: {})
        #expect(separateWindow.followUpContext == nil)
        #expect(context.linkUnavailable == nil)
        #expect(context.snapshotUnavailable != nil)
        #expect(context.prepare(URL(filePath: "/workspace/target/readme"), .link) == .failure(.unavailable("fixture")))
        #expect(await context.send("with context", []) == true)
        #expect(calls == ["assignment", "take target", "focus", "interrupt target", "cancel target queued-message",
                          "confirm", "send target keep spacing ", "context target with context"])
    }

    @Test func aRestrictedWorkerStillOffersStopThroughConfirmation() {
        let target = worker(.held)
        var intents = WorkspaceIntents(selectRun: { _ in }, reply: { _, _ in false }, stopRun: { _ in },
                                       reconnect: {}, dismissNotice: {}, createRun: { _, _, _, _ in })
        intents.handBack = { _ in Issue.record("The restricted worker cannot hand back") }
        intents.takeControl = { _ in Issue.record("The restricted worker cannot be controlled") }
        intents.interruptWorker = { _ in Issue.record("The restricted worker cannot be interrupted") }
        intents.sendFollowUp = { _, _ in Issue.record("The restricted worker cannot send"); return true }
        intents.cancelFollowUp = { _, _ in Issue.record("The restricted worker cannot cancel a queued follow-up") }
        intents.stopWorker = { _ in Issue.record("Stop must ask before sending an intent") }

        var confirms = 0
        let tile = SystemPlugins.workerConsoleActions(
            for: target, variant: .focused, in: intents, ui: CockpitPresentationState(), allowsControl: false,
            openWorker: {}, focusWorker: {}, confirmStop: { confirms += 1 })

        #expect(tile.takeControl == nil)
        #expect(tile.handBack == nil)
        #expect(tile.interrupt == nil)
        #expect(tile.followUp == nil)
        #expect(tile.sendInput == nil)
        #expect(tile.followUpContext == nil)
        #expect(tile.removeQueued == nil)
        #expect(tile.viewAssignment == nil)
        tile.stop?()
        #expect(confirms == 1)
    }
}
