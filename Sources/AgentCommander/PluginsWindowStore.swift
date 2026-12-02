import Foundation

/// The window's plugin inventory, release operations, and contributed surfaces.
@MainActor
final class PluginsWindowStore {
    let plugins: PluginFeed
    let pluginReleases: PluginReleaseFeed
    let contributions: ContributionMirror
    let pluginPages: PluginPageFeeds
    let contributionHost: ContributionHost
    let pluginPanels: WebPanelService

    /// Each plugin's name by ID, which the contribution mirror takes to title its sections.
    var pluginNames: [String: String] { Self.names(of: plugins.plugins) }

    /// A plugin without a name is left out, and the first of two with one ID gives the name.
    nonisolated static func names(of plugins: [Plugin]) -> [String: String] {
        Dictionary(plugins.filter { !$0.name.isEmpty }.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
    }

    init(reader: ServiceClient, projectPath: @escaping @MainActor () -> String?) {
        plugins = PluginFeed(api: PluginAPI(
            list: { try await reader.plugins() },
            grant: { try await reader.grantPluginTool($0, version: $1, project: $2, settings: $3) },
            revoke: { try await reader.revokePluginTool($0, project: $1) },
            log: { try await reader.pluginLog($0) },
            setEnabled: { try await reader.setPluginEnabled($0, $1) },
            setSharing: { try await reader.setPluginSharing($0, $1) },
            hooks: .live(reader)))
        // A consent or a rollback answers with the whole plugin list, which the plugin feed takes.
        pluginReleases = PluginReleaseFeed(api: PluginReleaseAPI(
            staged: { try await reader.stagedPluginReleases() },
            stage: { try await reader.stagePluginRelease($0) },
            consent: { try await reader.consentPluginRelease($0) },
            discard: { try await reader.discardPluginRelease($0) },
            rollback: { try await reader.rollbackPlugin($0) },
            updates: .init(notices: { reader.watchPluginNotices() },
                           checks: { try await reader.pluginUpdateChecks() },
                           check: { try await reader.checkPluginUpdates() })),
            browse: .live(), adopt: { [plugins] list in plugins.apply(list) })
        contributions = ContributionMirror(cache: .live(), connect: { reader.watchContributions() })
        pluginPages = PluginPageFeeds(api: { reader.pluginPageAPI(plugin: $0, page: $1) })
        contributionHost = ContributionHost(api: ContributionHost.API(
            read: { try await reader.pluginPageAPI(plugin: $0.plugin, page: $0.page).read() },
            events: { reader.pluginPageAPI(plugin: $0.plugin, page: $0.page).events() },
            command: { try await reader.pluginPageAPI(plugin: $0.plugin, page: $0.page).command($1, $2) }))
        // A panel reaches only the hosts its plugin declared and the person consented to.
        pluginPanels = reader.webPanelService { [plugins] id in
            plugins.plugin(id)?.consented.filter { $0.kind == "network" }.map(\.value) ?? []
        }
        // A surface whose text reaches an agent offers only the plugins with an active tool grant
        // in the exact project that is showing.
        contributionHost.granted = { [plugins] in
            guard let path = projectPath(), !path.isEmpty else { return [] }
            return Set(plugins.plugins.filter { plugin in
                !plugin.isDisabled && plugin.tools.contains { $0.grants.contains { $0.project == path && $0.active } }
            }.map(\.id))
        }
    }
}
