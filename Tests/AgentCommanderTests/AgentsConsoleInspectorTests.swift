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
        var inspection: SourceInspection?
        var intents = AgentsConsoleIntents()
        intents.source = ConsoleSourceIntents(inspection: { inspection }, inspect: { _ in },
                                             select: { _ in }, loadMore: {}, retry: {})
        var reattach: (String, Bool)?
        intents.providerSession = ProviderSessionIntents(
            inspect: { _ in }, inspection: { ProviderSessionInspection(workerID: "second") },
            refresh: {}, discover: {}, loadMore: {}, reattach: { reattach = ($0, $1) })

        SystemPlugins.installConsoleIntents(intents, in: window)
        let activeIntents = SystemPlugins.consoleIntents(in: window)
        let otherIntents = SystemPlugins.consoleIntents(in: otherWindow)
        let first = worker("first"), second = worker("second")
        #expect(otherInspectors.sourceAccess(second, intents: otherIntents) == nil)
        #expect(otherInspectors.providerSessionAccess(second, intents: otherIntents) == nil)
        #expect(inspectors.sourceAccess(second, intents: activeIntents)?.panel?.inspection == nil)
        inspection = SourceInspection(workerID: second.id, source: .live)
        let firstSource = try #require(inspectors.sourceAccess(first, intents: activeIntents)?.panel)
        let secondSource = try #require(inspectors.sourceAccess(second, intents: activeIntents)?.panel)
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

        inspection = SourceInspection(workerID: first.id, source: .journal)
        #expect(inspectors.sourceAccess(first, intents: activeIntents)?.panel?.inspection == inspection)
        #expect(inspectors.sourceAccess(second, intents: activeIntents)?.panel?.inspection == nil)
    }
}
