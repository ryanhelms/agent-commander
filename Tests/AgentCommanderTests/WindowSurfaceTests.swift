import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

/// A window's harnesses for one service at a time, and what its sheets ended.
@MainActor private final class HarnessSheetProbe {
    struct Ended { let service: String; let id: UUID }

    var current: HarnessesContext?
    var ended: [Ended] = []
    var dismissed = 0

    /// A sign-in shown for `service`, whose end action records that service.
    func context(_ service: String) -> HarnessesContext {
        var context = HarnessesContext()
        context.session = HarnessSession(harnessID: "opencode", harnessName: "OpenCode", purpose: .login,
                                         command: "opencode auth login",
                                         attachment: HarnessAttachment(harnessID: "opencode", purpose: "login",
                                                                       socketPath: "", sessionID: service))
        context.actions.endSession = { [self] id, _, _ in ended.append(Ended(service: service, id: id)) }
        return context
    }
}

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

    /// The window builds service A's sign-in sheet, switches to service B and builds B's sheet,
    /// and only then does A's presentation leave. A's own lifecycle action, the one the host
    /// runs on disappearance, ends A's session with A's actions and leaves B's alone. The
    /// binding's nil setter, which names no sheet, ends neither.
    @Test func harnessSheetEndsItsOwnSessionAfterTheNextOneWasBuilt() throws {
        let window = HarnessSheetProbe()
        let a = window.context("A"), b = window.context("B")
        window.current = a
        let sessions = WindowSessions()
        sessions.install(HarnessesWindowSession(harnesses: { window.current }), for: HarnessesSystemPlugin.pluginID)
        let surfaces = ContributionRegistry(system: [HarnessesSystemPlugin()])
            .windowSurfaces(in: WindowSurfaceContext(sessions: sessions, theme: .console))
        let slot = try #require(surfaces.sheets.first)

        let shownA = try #require(slot.item())
        _ = shownA.presentation()
        window.current = b
        let shownB = try #require(slot.item())
        _ = shownB.presentation()
        #expect(shownB.id != shownA.id)

        // The old binding's nil setter arrives after B was built: it ends no session.
        slot.putAway()
        #expect(window.ended.isEmpty)

        shownA.disappeared()
        let aID = try #require(a.session?.id), bID = try #require(b.session?.id)
        #expect(window.ended.map { $0.service } == ["A"])
        #expect(window.ended.map { $0.id } == [aID])

        shownB.disappeared()
        #expect(window.ended.map { $0.service } == ["A", "B"])
        #expect(window.ended.map { $0.id } == [aID, bID])
    }

    /// A sheet that carries no end of its own is put away by its slot, as before, and its
    /// disappearance runs nothing.
    @Test func sheetWithoutItsOwnEndUsesTheSlot() throws {
        let window = HarnessSheetProbe()
        let slot = WindowSheetSlot(id: "slot", item: { WindowSheet(id: "x") { AnyView(EmptyView()) } },
                                   dismiss: { window.dismissed += 1 })
        let shown = try #require(slot.item())
        _ = shown.presentation()
        shown.disappeared()
        #expect(window.dismissed == 0)
        slot.putAway()
        #expect(window.dismissed == 1)
    }

    @Test(arguments: [false, true], [false, true])
    func networkReadoutsKeepTheirSlotsWhenTheSidebarShowsTheProfile(profileInSidebar: Bool, hasRelay: Bool) {
        let network = NetworkSystemPlugin()
        let model = MultiplayerModel(client: nil, relay: hasRelay ? ScriptedRelay([:]) : nil)
        let sessions = WindowSessions()
        sessions.install(NetworkWindowSession.live(model: model, pages: NetworkPagesLiveState(),
                                                    workerIDs: { [] }, showPanel: {}),
                         for: network.id)
        let context = WindowSurfaceContext.window(sessions: sessions, theme: .console, now: nil,
                                                  go: { _ in }, profileInSidebar: profileInSidebar)
        let surfaces = ContributionRegistry(system: [network]).windowSurfaces(in: context)

        #expect(surfaces.titleBarReadouts.map(\.id) == ["\(network.id).servers", "\(network.id).host", "\(network.id).presence"])
        #expect(surfaces.titleBarReadouts.map { $0.isShown() } == [true, hasRelay, !profileInSidebar])
    }

    @Test func pluginCheckoutChoicesKeepTheFirstRunNameAndAppendGrantedProjects() throws {
        let session = PluginsWindowSession(plugins: { PluginsContext(feed: PluginFixture.feed()) })
        let context = try #require(session.context(checkouts: [
            (path: "/Users/me/Developer/zeta", name: "Zeta"),
            (path: "/Users/me/Developer/relay", name: "Relay checkout"),
            (path: "/Users/me/Developer/relay", name: "Another Relay run"),
            (path: "", name: "Missing folder")
        ]))

        #expect(context.projects.map(\.path) == [
            "/Users/me/Developer/zeta", "/Users/me/Developer/relay", "/Users/me/Developer/beacon"
        ])
        #expect(context.projects.map(\.name) == ["Zeta", "Relay checkout", "beacon"])
    }

    @Test func aBlockedOperationOpensItsPluginInInstalled() throws {
        var inventory = PluginsContext()
        inventory.hooks = PluginHookFixture.context()
        let sessions = WindowSessions.values(plugins: inventory)
        let inboxID = PluginHookFeed.inboxID(PluginHookFixture.timedOut.id)

        let destination = try #require(sessions.blockedPluginDestination(inboxID: inboxID))
        #expect(destination.plugin == PluginHookFixture.timedOut.plugin)
        #expect(destination.place == PluginPlace.installed)
        #expect(sessions.blockedPluginDestination(inboxID: "another-request") == nil)
        #expect(sessions.blockedPluginDestination(inboxID: PluginHookFeed.inboxID("missing")) == nil)
    }
}
