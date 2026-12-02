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
        let otherWindow = CockpitPresentationState()
        let otherInspectors = SystemPlugins.consoleInspectors(for: otherWindow)
        var content = WorkspacePresentation(connection: .online, notice: nil, isStopping: false,
                                            runs: [], selected: nil, pending: [], sending: [])
        content.sourceInspection = SourceInspection(workerID: "second", source: .live)
        var intents = AgentsConsoleIntents()
        intents.source = ConsoleSourceIntents(inspect: { _ in }, select: { _ in }, loadMore: {}, retry: {})
        var reattach: (String, Bool)?
        intents.providerSession = ProviderSessionIntents(
            inspect: { _ in }, inspection: { ProviderSessionInspection(workerID: "second") },
            refresh: {}, discover: {}, loadMore: {}, reattach: { reattach = ($0, $1) })

        SystemPlugins.installConsoleIntents(intents, in: window)
        let activeIntents = SystemPlugins.consoleIntents(in: window)
        let otherIntents = SystemPlugins.consoleIntents(in: otherWindow)
        let first = worker("first"), second = worker("second")
        #expect(otherInspectors.sourceAccess(second, content: content, intents: otherIntents) == nil)
        #expect(otherInspectors.providerSessionAccess(second, intents: otherIntents) == nil)
        let firstSource = try #require(inspectors.sourceAccess(first, content: content, intents: activeIntents)?.panel)
        let secondSource = try #require(inspectors.sourceAccess(second, content: content, intents: activeIntents)?.panel)
        let firstProvider = try #require(inspectors.providerSessionAccess(first, intents: activeIntents)?.panel)
        let secondProvider = try #require(inspectors.providerSessionAccess(second, intents: activeIntents)?.panel)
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
        #expect(otherInspectors.sourceWorkerID == nil)
        #expect(otherInspectors.providerSessionWorkerID == nil)

        secondProvider.reattach(true)
        #expect(reattach?.0 == second.id)
        #expect(reattach?.1 == true)
        secondSource.isPresented.wrappedValue = false
        #expect(inspectors.sourceWorkerID == nil)
        #expect(inspectors.providerSessionWorkerID == second.id)
    }
}
