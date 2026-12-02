import Testing
@testable import AgentCommander

@MainActor struct WindowSurfaceTests {
    @Test func floatingSheetPrecedenceDoesNotDependOnSystemPluginOrder() {
        let harness = HarnessesSystemPlugin()
        let plugins = PluginsSystemPlugin()
        let sessions = WindowSessions.values(harnesses: HarnessesContext())
        let context = WindowSurfaceContext(sessions: sessions, theme: .console)
        let surfaces = ContributionRegistry(system: [harness, plugins]).windowSurfaces(in: context)

        #expect(surfaces.sheets.map(\.id) == ["\(harness.id).session", "\(plugins.id).grant", "\(plugins.id).consent"])
        #expect(surfaces.sheetsInAttachOrder.map(\.id) == ["\(plugins.id).grant", "\(plugins.id).consent", "\(harness.id).session"])
    }

    @Test(arguments: [false, true])
    func networkReadoutsKeepTheirSlotsWhenTheSidebarShowsTheProfile(profileInSidebar: Bool) {
        let network = NetworkSystemPlugin()
        let context = WindowSurfaceContext.window(sessions: WindowSessions.values(), theme: .console, now: nil,
                                                  go: { _ in }, profileInSidebar: profileInSidebar,
                                                  plugins: { PluginsContext() })
        let surfaces = ContributionRegistry(system: [network]).windowSurfaces(in: context)

        #expect(surfaces.titleBarReadouts.map(\.id) == ["\(network.id).servers", "\(network.id).host", "\(network.id).presence"])
        #expect(surfaces.titleBarReadouts.map { $0.isShown() } == [true, false, !profileInSidebar])
    }
}
