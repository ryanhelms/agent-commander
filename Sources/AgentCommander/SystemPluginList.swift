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

    @MainActor static func projectOverview(_ project: ProjectEntry?, content: WorkspacePresentation,
                                          serviceHost: String?, openRun: @escaping (String, String?) -> Void,
                                          startCoordinator: @escaping (ProjectEntry) -> Void) -> AnyView? {
        project.map {
            AnyView(AgentsSystemPlugin.projectOverview($0, content: content, serviceHost: serviceHost,
                                                      openRun: openRun, startCoordinator: startCoordinator))
        }
    }

    /// The live and fixture cockpits keep the draft alongside their window presentation state.
    @MainActor static func newRunSession(for ui: CockpitPresentationState) -> AgentsNewRunSession {
        let sessions = ui.presentationSessions
        if let state = sessions.session(AgentsNewRunSession.self, for: AgentsSystemPlugin.pluginID) { return state }
        let state = AgentsNewRunSession()
        sessions.install(state, for: AgentsSystemPlugin.pluginID)
        return state
    }
}

extension CockpitScreen {
    /// The prompt is attached at window level and the command is shared by both entry points.
    var projectFolderPrompt: some ViewModifier { projectFolder }
    var projectFolderCommand: CockpitCommandAction { projectFolder.command }

    private var projectFolder: AgentsProjectFolder {
        AgentsProjectFolder(ui: ui, serviceHost: shell?.sessions.hosts?.serviceName,
                            isOnline: content.connection == .online, isOpeningProject: content.isOpeningProject,
                            openProject: actions.openProject, openLegacyRun: { newRun.openLegacyFolder($0) })
    }
}

extension CockpitScreen {
    var runForm: AnyView { AnyView(newRun.view) }
    var runFormCrumbs: [String] { newRun.crumbs }

    func openNewRun(in project: ProjectEntry?) { newRun.open(in: project) }
    func startComposing(in project: ProjectEntry? = nil) { newRun.compose(in: project) }

    private var newRun: AgentsNewRun {
        AgentsNewRun(state: SystemPlugins.newRunSession(for: ui), ui: ui,
                     content: content, actions: actions, sessions: shell?.sessions)
    }
}

extension WindowSessions {
    /// The sessions of a window drawn from fixed values: a preview, a render or a test. The live
    /// window files sessions that read its models instead (CockpitView). A value left out files
    /// no session, so its plugin shows what it shows with nothing to read. People's session reads
    /// the same fixed network: the person the first signed-in server names, signed out unless a
    /// `profile` is given, and an admin where the network says so.
    static func values(network: ShellNetwork = ShellNetwork(), actions: ShellNetworkActions = ShellNetworkActions(),
                       profile: CommanderProfile? = nil,
                       networkPage: NetworkWindowSession.Page? = nil, teamsPage: NetworkWindowSession.Page? = nil,
                       wall: WallLiveWork = WallLiveWork(), wallActions: WallLiveWorkActions = WallLiveWorkActions(),
                       hosts: CommanderHostsContext? = nil, harnesses: HarnessesContext? = nil,
                       harnessShown: Binding<String?> = .constant(nil),
                       plugins: PluginsContext? = nil, mqtt: MQTTContext? = nil) -> WindowSessions {
        let sessions = WindowSessions()
        sessions.install(NetworkWindowSession(network: { network }, actions: actions, page: networkPage,
                                              wall: { wall }, wallActions: wallActions),
                         for: NetworkSystemPlugin.pluginID)
        let person = profile ?? PeoplePresence.profile(servers: network.servers, presence: nil, choice: nil)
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

    /// True once the live window filed its sessions, so it files them once.
    var holdsLiveSessions: Bool { agents != nil }

    /// Files the live window's sessions, each under its plugin's ID. The window hands over what
    /// reads its models: a session it already holds, or the closures a plugin's session reads.
    func installLive(agents: AgentsWindowSession, network: NetworkWindowSession,
                     teamsPage: @escaping NetworkWindowSession.Page,
                     hosts: @escaping @MainActor () -> CommanderHostsContext?,
                     harnesses: @escaping @MainActor () -> HarnessesContext?, harnessShown: Binding<String?>,
                     adapterUpdates: AdapterUpdateFeed? = nil,
                     plugins: @escaping @MainActor () -> PluginsContext?,
                     mqtt: @escaping @MainActor () -> MQTTContext?) {
        install(agents, for: AgentsSystemPlugin.pluginID)
        install(network, for: NetworkSystemPlugin.pluginID)
        // People reads the network tray's model: the one model every window and the tray share.
        install(PeopleWindowSession(model: .shared), for: PeopleSystemPlugin.pluginID)
        install(TeamsWindowSession(page: teamsPage), for: TeamsSystemPlugin.pluginID)
        install(HostsWindowSession(hosts: hosts), for: HostsSystemPlugin.pluginID)
        install(HarnessesWindowSession(harnesses: harnesses, shown: harnessShown, adapterUpdates: adapterUpdates),
                for: HarnessesSystemPlugin.pluginID)
        install(PluginsWindowSession(plugins: plugins, mqtt: mqtt), for: PluginsSystemPlugin.pluginID)
    }

    /// What the window's sessions give its navigation themselves, each filed under the ID of the
    /// plugin that reads it: the person's profile and whether they administer a server. The shell
    /// passes it on unread (`LiveShell.navigation`).
    var navigationInputs: ShellNavigationState {
        var state = ShellNavigationState()
        state[PeopleSystemPlugin.pluginID, as: PeopleNavigationInput.self] = peopleSession?.navigationInput
        return state
    }

    /// Picks the presence with that ID from the profile's choices. Nothing happens in a window
    /// without the session that owns the profile.
    func pickProfileChoice(_ id: String) { peopleSession?.pick(id) }

    /// Shows the network panel in its own window.
    func showNetworkPanel() { peopleSession?.showNetworkPanel() }
}

extension WindowSurfaceContext {
    /// What a window hands the plugins that add to its frame (ShellWindowSurfaces.swift), with
    /// the values it keeps for one plugin filed under that plugin's ID. `plugins` is the Plugins
    /// page's context, with the window's own checkouts; it is read only while a grant shows.
    /// `go` takes the window to a place, and `profileInSidebar` is true while the window's
    /// sidebar holds the profile: the network's readouts read both.
    static func window(sessions: WindowSessions, theme: Theme, now: Date?,
                       go: @escaping @MainActor (String) -> Void, profileInSidebar: Bool,
                       plugins: @escaping @MainActor () -> PluginsContext) -> WindowSurfaceContext {
        var context = WindowSurfaceContext(sessions: sessions, theme: theme, now: now)
        context[NetworkSystemPlugin.pluginID, as: NetworkSurfaceInput.self] =
            NetworkSurfaceInput(go: go, profileInSidebar: profileInSidebar)
        context[PluginsSystemPlugin.pluginID, as: PluginsSurfaceInput.self] = PluginsSurfaceInput(context: plugins)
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
    /// themselves (`WindowSessions.navigationInputs`): People's profile stays under People's ID,
    /// and its admin fact goes into the network's input, where Teams reads it.
    static func system(isOnline: Bool, runCount: Int, projects: [ProjectEntry], canOpenFolder: Bool, needsYou: Int,
                       network: ShellNetwork, showsHosts: Bool, serviceHost: String?,
                       harnesses: HarnessTally, plugins: PluginTally,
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
        state[PluginsSystemPlugin.pluginID, as: PluginTally.self] = plugins
        return state
    }
}

extension CockpitPages {
    /// The pages the window draws from its own state, each filed under the ID of the page its
    /// plugin contributes. The window's views stay the window's: it hands over the builders, and
    /// each is called only when its page draws.
    static func window(wall: @escaping () -> AnyView, project: @escaping () -> AnyView?,
                       needsYou: @escaping () -> AnyView, preferences: @escaping () -> PreferencesContext,
                       plugins: @escaping () -> AnyView) -> CockpitPages {
        var pages = CockpitPages()
        // The new-run form or the empty state. A run's wall is the page's own, from `run`.
        pages.register(AgentsSystemPlugin.wallPage) { wall() }
        // The overview of the project the window shows. Nil on the wall of one of its runs.
        pages.register(AgentsSystemPlugin.projectPage, project)
        // The inbox, with the drafts, outcomes and review the window keeps for it.
        pages.register(NeedsYouSystemPlugin.inboxPage) { needsYou() }
        // What the Preferences page reads: the window's choices, and the way to change them.
        pages.register(SettingsSystemPlugin.preferencesPage) { AnyView(PreferencesPage(context: preferences())) }
        pages.register(PluginsSystemPlugin.pluginsPage) { plugins() }
        return pages
    }
}
