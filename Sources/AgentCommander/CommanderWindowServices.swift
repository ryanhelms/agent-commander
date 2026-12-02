import Foundation

/// Composition root for the services used by the cockpit window. Each feature owns its
/// state and service operations. All service clients share the connection's endpoint.
@MainActor
final class CommanderWindowServices {
    let service: ServiceConnection
    let agents: AgentsStore
    let needsYou: NeedsYouStore
    let pluginStore: PluginsWindowStore
    let harnessStore: HarnessWindowStore
    let hosts: CommanderHostsModel
    let mqtt = MQTTBridgeFeed()

    init(endpoint: ServiceEndpoint = .live, selectionDefaults: UserDefaults = .standard,
         hostsService: CommanderHostsService? = nil) {
        let service = ServiceConnection(endpoint: endpoint)
        let agents = AgentsStore(service: service, selectionDefaults: selectionDefaults)
        let needsYou = NeedsYouStore(agents: agents)
        self.service = service
        self.agents = agents
        self.needsYou = needsYou
        pluginStore = PluginsWindowStore(reader: service.reader, projectPath: { [weak agents] in agents?.selected?.path })
        harnessStore = HarnessWindowStore(reader: service.reader)
        hosts = hostsService.map { CommanderHostsModel(endpoint: endpoint, service: $0) } ?? .live(endpoint: endpoint)
        hosts.serviceChanged = { [weak service] in service?.serviceSwitched() }
        hosts.serviceInterrupted = { [weak service] in service?.serviceInterrupted(host: $0) }
        hosts.serviceResumed = { [weak service] in service?.serviceResumed() }
        service.didChange = { [weak agents, weak needsYou, weak harnessStore] change in
            if case .switched = change { harnessStore?.harnesses.serviceChanged() }
            agents?.serviceDidChange(change)
            needsYou?.serviceDidChange(change)
        }
    }

    func follow() async {
        await agents.follow(sections: { [plugins = pluginStore.plugins] in plugins.takeWorkspaceSections($0) })
    }
}

extension CommanderWindowServices {
    var workspacePresentation: WorkspacePresentation {
        WorkspacePresentation(agents: agents, needsYou: needsYou)
    }

    var workspaceIntents: WorkspaceIntents {
        WorkspaceIntents(agents: agents, needsYou: needsYou)
    }
}

// Bindings used by the existing cockpit and the #381 scene seam. Feature and kernel code can
// use the owning stores directly.
extension CommanderWindowServices {
    var toolDetails: ToolDetailStore { agents.toolDetails }
    var compactions: CompactionSummaryStore { agents.compactions }
    var replyAttachments: ReplyAttachmentStore { agents.replyAttachments }
    var sessionMessages: SessionMessageStore { agents.sessionMessages }
    var promptSuggestions: PromptSuggestionStore { agents.promptSuggestions }
    var contributions: ContributionMirror { pluginStore.contributions }
    var contributionHost: ContributionHost { pluginStore.contributionHost }

    var harnesses: HarnessFeed { harnessStore.harnesses }
    var adapterUpdates: AdapterUpdateFeed { harnessStore.adapterUpdates }
    var plugins: PluginFeed { pluginStore.plugins }
    var pluginNames: [String: String] { pluginStore.pluginNames }
    var pluginReleases: PluginReleaseFeed { pluginStore.pluginReleases }
    var pluginPages: PluginPageFeeds { pluginStore.pluginPages }
    var pluginPanels: WebPanelService { pluginStore.pluginPanels }
    var agentsSession: AgentsWindowSession { agents.agentsSession }
    var selectedID: String? { agents.selectedID }
    var serviceGeneration: Int { service.generation }
    var connection: ServiceConnection.State { service.state }
    /// What the Hosts session reads. Built on each read, so a view that draws it follows the
    /// hosts model and the connection.
    var hostsContext: CommanderHostsContext {
        CommanderHostsContext(entries: hosts.entries(local: .init(connection)),
                              listError: hosts.listError,
                              use: { self.hosts.use($0) },
                              refresh: { await self.hosts.refresh() })
    }
    var notice: String? {
        get { agents.notice }
        set { agents.notice = newValue }
    }

    func select(_ id: String?) { agents.select(id) }
    func refreshProjectsOnActivation() { agents.refreshProjectsOnActivation() }
}
