import Testing
@testable import AgentCommander

@MainActor @Suite struct AgentsConsoleInspectorTests {
    private func worker(_ id: String) -> WorkerPresentation {
        WorkerPresentation(id: id, shortID: id, name: id, client: .claude, host: "",
                           platform: .localMac, location: "main", locationIsBranch: true,
                           task: "", output: "", error: nil, state: .stopped, isCoordinator: false,
                           lineage: ["run"], control: .observing(holder: "run"), request: nil, startedAt: nil,
                           session: NativeSession(harnessInstance: "local-claude", sessionID: "session-\(id)"))
    }

    @Test func oldConsoleCannotDismissAnotherWorkersPanel() throws {
        let window = CockpitPresentationState()
        let inspectors = SystemPlugins.consoleInspectors(for: window)
        let otherWindow = SystemPlugins.consoleInspectors(for: CockpitPresentationState())
        var content = WorkspacePresentation(connection: .online, notice: nil, isStopping: false,
                                            runs: [], selected: nil, pending: [], sending: [])
        content.sourceInspection = SourceInspection(workerID: "second", source: .live)
        var actions = WorkspaceIntents(selectRun: { _ in }, reply: { _, _ in false }, stopRun: { _ in },
                                      reconnect: {}, dismissNotice: {}, createRun: { _, _, _, _ in })
        actions.source = ConsoleSourceIntents(inspect: { _ in }, select: { _ in }, loadMore: {}, retry: {})
        var reattach: (String, Bool)?
        actions.providerSession = ProviderSessionIntents(
            inspect: { _ in }, inspection: { ProviderSessionInspection(workerID: "second") },
            refresh: {}, discover: {}, loadMore: {}, reattach: { reattach = ($0, $1) })

        let first = worker("first"), second = worker("second")
        let firstSource = try #require(inspectors.sourceAccess(first, content: content, actions: actions)?.panel)
        let secondSource = try #require(inspectors.sourceAccess(second, content: content, actions: actions)?.panel)
        let firstProvider = try #require(inspectors.providerSessionAccess(first, actions: actions)?.panel)
        let secondProvider = try #require(inspectors.providerSessionAccess(second, actions: actions)?.panel)
        #expect(firstSource.inspection == nil)
        #expect(secondSource.inspection?.workerID == second.id)
        #expect(firstProvider.inspection == nil)
        #expect(secondProvider.inspection?.workerID == second.id)

        firstSource.isPresented.wrappedValue = true
        firstProvider.isPresented.wrappedValue = true
        secondSource.isPresented.wrappedValue = true
        secondProvider.isPresented.wrappedValue = true
        firstSource.isPresented.wrappedValue = false
        firstProvider.isPresented.wrappedValue = false
        #expect(secondSource.isPresented.wrappedValue)
        #expect(secondProvider.isPresented.wrappedValue)
        #expect(otherWindow.sourceWorkerID == nil)
        #expect(otherWindow.providerSessionWorkerID == nil)

        secondProvider.reattach(true)
        #expect(reattach?.0 == second.id)
        #expect(reattach?.1 == true)
        secondSource.isPresented.wrappedValue = false
        #expect(inspectors.sourceWorkerID == nil)
        #expect(inspectors.providerSessionWorkerID == second.id)
    }
}
