import SwiftUI

// ATOMIC LEVEL: Values (main-window shell, the composition root of the system plugins).
// The one place that names every compiled-in system plugin. Each plugin is declared with its
// feature; the shell reads this list through the contribution registry and names none of them.
// It also files, under each plugin's ID, what a window hands its plugins: the window sessions
// (from fixed values, or the live window's), the navigation inputs and the calls the shell makes
// on a session without naming its plugin (the profile's choice, the network panel), the window's own pages and
// what the window keeps for a plugin's sheets and companions, and the scope each plugin's views
// bind in the window's keyboard focus. The app's scenes are listed in SystemSceneList.swift.

extension SystemPlugins {
    /// The compiled-in plugins, in registration order.
    static let all: [any CommanderSystemPlugin] = [
        AgentsSystemPlugin(), NeedsYouSystemPlugin(), HostsSystemPlugin(), NetworkSystemPlugin(),
        PeopleSystemPlugin(), TeamsSystemPlugin(), HarnessesSystemPlugin(), PluginsSystemPlugin(),
        // The Inbox reads AC Chat history through the owner-local network helper.
        InboxSystemPlugin(source: ChatMailboxSource.live),
        SettingsSystemPlugin(), AppearanceSystemPlugin()
    ]

    static func placeAfterWithdrawal(of selection: String, from old: Set<String>, to new: Set<String>) -> String? {
        PluginPlace.afterWithdrawal(of: selection, from: old, to: new)
    }

    static func showsMQTTPanel(at place: String) -> Bool { place == PluginPlace.mqtt }
}

extension WindowSessions {
    func inboxContributions(at now: Date) -> [NeedsYouItem] {
        let networkItems = networkSession.map { NetworkInbox.items($0.inbox, at: now) } ?? []
        return networkItems + (plugins?.hooks.inboxItems(now: now) ?? [])
    }

    func inboxContributionDetail(for id: String) -> NeedsYouDetail? {
        let detail = networkSession.flatMap { NetworkInbox.detail(for: id, in: $0.inbox) }
        return detail ?? plugins?.hooks.detail(for: id)
    }

    var openNetworkPanel: (@MainActor () -> Void)? { networkSession?.actions.openNetworkPanel }

    func networkInboxDecision(_ id: String, kind: NeedsYouItem.Kind, decision: NeedsYouDecision) -> NetworkInboxDecision? {
        networkSession?.inboxDecision(id, kind: kind, decision: decision)
    }
}

extension ShellNetwork {
    /// The live Network snapshot used by the shell and its window session.
    @MainActor init(model: MultiplayerModel) { self.init(projecting: model) }
}

extension SystemPlugins {
    static var networkPeoplePlace: String { NetworkPlace.people }

    /// Sends the tray's Teams pages through their own window routes.
    static func teamsTrayWindowRequest(for page: MultiplayerSharePage, on server: String?) -> CommanderOpenRequest? {
        CommanderOpenRequest.teamsTrayRequest(for: page, on: server)
    }

    @MainActor static func networkRepositoryShare(path: String, name: String, in sessions: WindowSessions?) -> (() -> Void)? {
        NetworkWindowSession.shareAction(.repo(path: path, name: name), in: sessions?.networkSession)
    }

    @MainActor static func networkWorkerShare(id: String, name: String, in sessions: WindowSessions?) -> (() -> Void)? {
        NetworkWindowSession.shareAction(.agent(id: id, name: name), in: sessions?.networkSession)
    }

    @MainActor private static func networkWall(in sessions: WindowSessions?) -> NetworkWallSurfaces {
        NetworkWallSurfaces(session: sessions?.networkSession, isInShell: sessions != nil)
    }

    @MainActor static func remoteWallWorkerIDs(in sessions: WindowSessions?) -> [String] {
        networkWall(in: sessions).workerIDs
    }

    @MainActor static func remoteWallBand(in sessions: WindowSessions?, theme: Theme, focus: WindowFocusScope,
                                          zoom: @escaping (String) -> Void,
                                          go: @escaping (String) -> Void) -> some View {
        networkWall(in: sessions).band(theme: theme, focus: focus, zoom: zoom, go: go)
    }

    @MainActor static func remoteWorkerZoom(_ workerID: String, in sessions: WindowSessions?,
                                             presentation: Binding<AttentionPresentation>,
                                             back: @escaping () -> Void, closeUnavailable: @escaping () -> Void,
                                             go: @escaping (String) -> Void) -> some View {
        networkWall(in: sessions).zoom(workerID, presentation: presentation, back: back,
                                       closeUnavailable: closeUnavailable, go: go)
    }

    @MainActor static func remoteControlDock(for workerID: String, in sessions: WindowSessions?,
                                              go: @escaping (String) -> Void) -> some View {
        networkWall(in: sessions).controlDock(for: workerID, go: go)
    }
}

extension WindowSessions {
    /// Installs page state needed even before live providers are attached to the window.
    static func windowPageSessions() -> WindowSessions {
        let sessions = WindowSessions()
        sessions.install(NeedsYouWindowSession(), for: NeedsYouSystemPlugin.pluginID)
        return sessions
    }

    /// The sessions of a window drawn from fixed values: a preview, a render or a test. The live
    /// window files sessions that read its models instead (CockpitView). A value left out files
    /// no session, so its plugin shows what it shows with nothing to read. People's session reads
    /// the same fixed network: the person the first signed-in server names, signed out unless a
    /// `profile` is given, and an admin where the network says so.
    static func values(network: ShellNetwork = ShellNetwork(), networkInbox: NetworkInboxSnapshot? = nil,
                       actions: ShellNetworkActions = ShellNetworkActions(),
                       profile: CommanderProfile? = nil,
                       networkPage: NetworkWindowSession.Page? = nil, teamsPage: NetworkWindowSession.Page? = nil,
                       wall: WallLiveWork = WallLiveWork(), wallActions: WallLiveWorkActions = WallLiveWorkActions(),
                       hosts: CommanderHostsContext? = nil, harnesses: HarnessesContext? = nil,
                       harnessShown: Binding<String?> = .constant(nil),
                       plugins: PluginsContext? = nil, mqtt: MQTTContext? = nil) -> WindowSessions {
        let inbox = networkInbox ?? NetworkInboxSnapshot()
        var navigation = network
        if networkInbox != nil { navigation.pendingApprovalCount = inbox.waitingApprovals.count }
        let sessions = WindowSessions()
        sessions.install(NetworkWindowSession(network: { navigation }, inbox: { inbox }, actions: actions,
                                              page: networkPage,
                                              wall: { wall }, wallActions: wallActions),
                         for: NetworkSystemPlugin.pluginID)
        let handle = network.servers.lazy.compactMap(\.signedInHandle).first ?? ""
        let person = profile ?? PeoplePresence.profile(name: handle, handle: handle, presence: nil, choice: nil)
        sessions.install(PeopleWindowSession(input: PeopleNavigationInput(profile: person, isAdmin: network.isAdmin)),
                         for: PeopleSystemPlugin.pluginID)
        if let teamsPage { sessions.install(TeamsWindowSession(page: teamsPage), for: TeamsSystemPlugin.pluginID) }
        if let hosts { sessions.install(HostsWindowSession { hosts }, for: HostsSystemPlugin.pluginID) }
        if let harnesses {
            sessions.install(HarnessesWindowSession(harnesses: { harnesses }, shown: harnessShown),
                             for: HarnessesSystemPlugin.pluginID)
        }
        if plugins != nil || mqtt != nil {
            sessions.install(PluginsWindowSession(plugins: { plugins }, mqtt: { mqtt }), for: PluginsSystemPlugin.pluginID)
        }
        return sessions
    }

    /// The Network session registered for this window.
    var networkSession: NetworkWindowSession? { session(NetworkWindowSession.self, for: NetworkSystemPlugin.pluginID) }

    func networkWallAppeared() {
        networkSession?.wallActions.appeared()
    }

    func networkWallDisappeared() {
        networkSession?.wallActions.disappeared()
    }

    func setNetworkVisible(_ visible: Bool) {
        networkSession?.setVisible(visible)
    }

    func openNetworkInboxSource(_ id: String) -> String? {
        NetworkWindowSession.openInboxSource(id, in: networkSession)
    }

    func openWindowRequest(_ request: CommanderOpenRequest, in ui: CockpitPresentationState) {
        // The sessions' own inputs say whether the person is an admin, so Admin is a place.
        let places = LiveShell.places(network: network, inputs: navigationInputs)
        let catalog = CommanderOpenCatalog(places: places) { [self] item, server in
            networkSession?.containsWindowItem(item, on: server) == true
        }
        request.destination(in: catalog).show(in: ui, sessions: self)
    }

    func openNetworkWindowItem(_ item: CommanderOpenRequest.Item, on server: String, in ui: CockpitPresentationState,
                               awaited: Bool = false) {
        networkSession?.openWindowItem(item, on: server, in: ui, awaited: awaited)
    }

    /// True once the live window filed its sessions, so it files them once.
    var holdsLiveSessions: Bool { agents != nil }

    /// Files the live window's sessions, each under its plugin's ID. The window hands over what
    /// reads its models: a session it already holds, or the closures a plugin's session reads.
    func installLive(agents: AgentsWindowSession, ui: CockpitPresentationState,
                     hosts: @escaping @MainActor () -> CommanderHostsContext?,
                     harnesses: @escaping @MainActor () -> HarnessesContext?, harnessShown: Binding<String?>,
                     adapterUpdates: AdapterUpdateFeed? = nil,
                     pluginSource: CommanderWindowServices,
                     mqtt: @escaping @MainActor () -> MQTTContext?) {
        let model = MultiplayerModel.shared
        let network = NetworkWindowSession.live(model: model, workerIDs: {
            pluginSource.workspacePresentation.selected?.wall.workers.map(\.id) ?? []
        }, showPanel: { [weak self] in self?.showNetworkPanel() })
        install(agents, for: AgentsSystemPlugin.pluginID)
        install(network, for: NetworkSystemPlugin.pluginID)
        // People and Teams read the same model that every window and the tray share.
        install(PeopleWindowSession(model: model), for: PeopleSystemPlugin.pluginID)
        install(TeamsWindowSession { place, go in
            AnyView(LiveTeamsPage(place: place, model: model, state: SystemPlugins.teamsWindowState(in: ui), go: go,
                                  share: { resource, server in
                                      if let destination = network.shareTeamsResource(resource, on: server) { go(destination) }
                                  },
                                  recommendations: pluginSource.pluginReleases.recommendationsContext(plugins: pluginSource.plugins)))
        }, for: TeamsSystemPlugin.pluginID)
        install(HostsWindowSession(hosts: hosts), for: HostsSystemPlugin.pluginID)
        install(HarnessesWindowSession(harnesses: harnesses, shown: harnessShown, adapterUpdates: adapterUpdates),
                for: HarnessesSystemPlugin.pluginID)
        install(PluginsWindowSession(store: pluginSource.pluginStore, mqtt: mqtt), for: PluginsSystemPlugin.pluginID)
    }

    /// The profile and installed plugin tally each go under the ID of the plugin that reads them.
    /// The shell passes those inputs through to the registry (`LiveShell.navigation`).
    var navigationInputs: ShellNavigationState {
        var state = ShellNavigationState()
        state[PeopleSystemPlugin.pluginID, as: PeopleNavigationInput.self] = peopleSession?.navigationInput
        state[PluginsSystemPlugin.pluginID, as: PluginTally.self] = plugins?.tally
        return state
    }

    /// A blocked operation opens its plugin in Installed, where its hooks are listed.
    func blockedPluginDestination(inboxID: String) -> (plugin: String, place: String)? {
        guard let plugin = plugins?.hooks.plugin(ofInboxID: inboxID) else { return nil }
        return (plugin, PluginPlace.installed)
    }

    /// Picks the presence with that ID from the profile's choices. Nothing happens in a window
    /// without the session that owns the profile.
    func pickProfileChoice(_ id: String) { peopleSession?.pick(id) }

    /// Shows the network panel in its own window.
    func showNetworkPanel() { peopleSession?.showNetworkPanel() }
}

extension WindowSurfaceContext {
    /// What a window hands the plugins that add to its frame (ShellWindowSurfaces.swift), with
    /// the values it keeps for one plugin filed under that plugin's ID. The Plugins grant sheet
    /// reads the window's own checkouts while it shows.
    /// `go` takes the window to a place, and `profileInSidebar` is true while the window's
    /// sidebar holds the profile: the network's readouts read both.
    static func window(sessions: WindowSessions, theme: Theme, now: Date?,
                       go: @escaping @MainActor (String) -> Void, profileInSidebar: Bool,
                       pluginCheckouts: @escaping @MainActor () -> [(path: String, name: String)] = { [] }) -> WindowSurfaceContext {
        var context = WindowSurfaceContext(sessions: sessions, theme: theme, now: now)
        context[NetworkSystemPlugin.pluginID, as: NetworkSurfaceInput.self] =
            NetworkSurfaceInput(go: go, profileInSidebar: profileInSidebar)
        context[PluginsSystemPlugin.pluginID, as: PluginsSurfaceInput.self] = PluginsSurfaceInput(checkouts: pluginCheckouts)
        return context
    }
}

extension WindowFocus {
    /// The keyboard leaves of a window, each scope under the ID of the plugin whose views bind
    /// it (ShellWindowFocus.swift). The workspace's panes: the coordinator and each worker, by
    /// worker ID.
    var panes: WindowFocusScope { scope(plugin: AgentsSystemPlugin.pluginID, kind: "pane") }
    /// A request's reply field or choices, by request ID, wherever the request is answered.
    var replies: WindowFocusScope { scope(plugin: NeedsYouSystemPlugin.pluginID, kind: "reply") }
    /// The wall's remote tiles, by remote worker ID. Each is a native button and a leaf of its own.
    var remoteTiles: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "remote-worker") }
}

extension WindowCompanionContext {
    /// What a live window hands the plugins that keep a window beside it (ShellWindowOverlays.swift),
    /// with the values it keeps for one plugin filed under that plugin's ID. `disclosures` is the
    /// window's console store: the floating request panel draws its conversation with it.
    static func window(model: CommanderWindowServices, ui: CockpitPresentationState, actions: WorkspaceIntents,
                       disclosures: ConsoleDisclosureStore) -> WindowCompanionContext {
        var context = WindowCompanionContext(model: model, ui: ui, actions: actions)
        context[NeedsYouSystemPlugin.pluginID, as: ConsoleDisclosureStore.self] = disclosures
        return context
    }
}

extension ShellNavigationState {
    /// The navigation inputs of a window, each filed under the ID of the plugin that reads it.
    /// People and Teams read the network's. `inputs` is what the window's sessions filed
    /// themselves (`WindowSessions.navigationInputs`). People's admin fact goes into the network's
    /// input, where Teams reads it.
    static func system(isOnline: Bool, runCount: Int, projects: [ProjectEntry], canOpenFolder: Bool, needsYou: Int,
                       network: ShellNetwork, showsHosts: Bool, serviceHost: String?,
                       harnesses: HarnessTally,
                       inputs: ShellNavigationState = ShellNavigationState()) -> ShellNavigationState {
        var state = inputs
        state.isOnline = isOnline
        var network = network
        if let people = state[PeopleSystemPlugin.pluginID, as: PeopleNavigationInput.self] { network.isAdmin = people.isAdmin }
        state[AgentsSystemPlugin.pluginID, as: AgentsNavigationInput.self] =
            AgentsNavigationInput(runCount: runCount, projects: projects, canOpenFolder: canOpenFolder)
        state[NeedsYouSystemPlugin.pluginID, as: NeedsYouNavigationInput.self] = NeedsYouNavigationInput(waiting: needsYou)
        state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] = network
        state[HostsSystemPlugin.pluginID, as: HostsNavigationInput.self] =
            HostsNavigationInput(showsHosts: showsHosts, serviceHost: serviceHost)
        state[HarnessesSystemPlugin.pluginID, as: HarnessTally.self] = harnesses
        return state
    }
}

extension CockpitPages {
    static func pluginInventory(sessions: WindowSessions, place: String, crumbs: [String],
                                checkouts: [(path: String, name: String)], shown: Binding<String?>,
                                openPanel: @escaping (String) -> Void) -> AnyView {
        PluginsSystemPlugin.inventoryPage(sessions: sessions, place: place, crumbs: crumbs,
                                          checkouts: checkouts, shown: shown, openPanel: openPanel)
    }

    /// The pages the window draws from its own state, each filed under the ID of the page its
    /// plugin contributes. The window's views stay the window's: it hands over the builders, and
    /// each is called only when its page draws.
    static func window(wall: @escaping () -> AnyView, project: @escaping () -> AnyView?,
                       workspace: WindowWorkspace, shell: ShellContext,
                       openRequestSource: @escaping (String) -> Void, show: @escaping (String) -> Void,
                       copy: @escaping (String) -> Void, preferences: @escaping () -> PreferencesContext,
                       plugins: @escaping () -> AnyView) -> CockpitPages {
        var pages = CockpitPages()
        // The coordinator wall, the new-run form or the empty state.
        pages.register(AgentsSystemPlugin.wallPage) { wall() }
        // The overview of the project the window shows. Nil on the wall of one of its runs.
        pages.register(AgentsSystemPlugin.projectPage, project)
        pages.register(NeedsYouSystemPlugin.inboxPage) {
            guard let session = workspace.ui.pageSessions.needsYouSession else { return nil }
            return AnyView(session.page(in: workspace, shell: shell, openSource: openRequestSource, show: show, copy: copy))
        }
        // What the Preferences page reads: the window's choices, and the way to change them.
        pages.register(SettingsSystemPlugin.preferencesPage) { AnyView(PreferencesPage(context: preferences())) }
        pages.register(PluginsSystemPlugin.pluginsPage) { plugins() }
        return pages
    }
}

extension SystemPlugins {
    /// The window owns this state before it installs page builders or follows its first route.
    @MainActor static func makeTeamsWindowState() -> any WindowSession { TeamsPagesLiveState() }

    @MainActor fileprivate static func teamsWindowState(in ui: CockpitPresentationState) -> TeamsPagesLiveState {
        // The presentation slot is immutable and only makeTeamsWindowState supplies it.
        ui.teamsPages as! TeamsPagesLiveState
    }

    /// The window router keeps the catalog checks. Teams owns the place and selection identities.
    static func workspacePlace(for item: CommanderOpenRequest.Item, on server: String) -> String? {
        item.workspaceLandingPlace(on: server)
    }

    @MainActor static func selectWindowRoute(_ item: CommanderOpenRequest.Item, in ui: CockpitPresentationState,
                                            on server: String, awaited: Bool = false) {
        teamsWindowState(in: ui).pages.selectRouteItem(item, on: server, awaited: awaited)
    }
}

@MainActor
extension SystemPlugins {
    /// The inbox figures the window places in navigation.
    static func inboxReadout(pending: [RequestPresentation], shell: ShellContext,
                             pages: WindowSessions) -> (pendingCount: Int, summary: String?) {
        pages.needsYouSession?.readout(pending: pending, shell: shell) ?? (0, nil)
    }
}

extension CockpitPresentationState {
    /// The destination can arrive before the window installs its live providers.
    func openNeedsYou(linked id: String) {
        pageSessions.needsYouSession?.open(linked: id)
    }

    func bindWorkerActionAccessory(using actions: WorkspaceIntents) {
        actions.elicitations?(pageSessions)
    }

    func workerActionAccessory(for worker: WorkerPresentation, copy: @escaping (String) -> Void) -> WorkerActionAccessory? {
        pageSessions.needsYouSession?.elicitationAccessory(for: worker, copy: copy)
    }

    func dismissWorkerActionAccessory() {
        pageSessions.needsYouSession?.dismissElicitationPanel()
    }
}
