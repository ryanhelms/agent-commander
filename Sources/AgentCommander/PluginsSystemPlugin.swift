import SwiftUI

// ATOMIC LEVEL: Values (the Plugins system plugin).
// What Plugins contributes to the main window, in one place: its mode and places, which also
// host third-party places; the pages that draw them; the mode's key; and its grant and consent
// sheets. The shell reaches all of it through the contribution registry (ShellContributions.swift,
// ShellPages.swift, CockpitShortcuts.swift, ShellWindowSurfaces.swift).

/// The installed tool plugins as one window reads them, and the MQTT Bridge's panel, each read
/// from its source when asked for.
@MainActor final class PluginsWindowSession: WindowSession {
    private let readPlugins: @MainActor () -> PluginsContext?
    private let readMQTT: @MainActor () -> MQTTContext?

    init(plugins: @escaping @MainActor () -> PluginsContext?, mqtt: @escaping @MainActor () -> MQTTContext? = { nil }) {
        readPlugins = plugins
        readMQTT = mqtt
    }

    var plugins: PluginsContext? { readPlugins() }
    var mqtt: MQTTContext? { readMQTT() }
}

extension WindowSessions {
    private var pluginsSession: PluginsWindowSession? { session(PluginsWindowSession.self, for: PluginsSystemPlugin.pluginID) }
    /// The installed tool plugins, with the grant intents. Nil shows the Plugins mode as unavailable.
    var plugins: PluginsContext? { pluginsSession?.plugins }
    /// The MQTT Bridge plugin's panel. Nil leaves its place without a page.
    var mqtt: MQTTContext? { pluginsSession?.mqtt }
}

struct PluginsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.plugins"
    /// The Plugins page. The window draws it with its own checkouts and selection (CockpitPages).
    static let pluginsPage = "\(pluginID).plugins"
    let id = PluginsSystemPlugin.pluginID
    let name = "Plugins"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let tally = state[id, as: PluginTally.self] ?? PluginTally()
        return NavigationContribution(mode: PluginPlace.mode(tally), order: 600, places: PluginPlace.places(tally),
                                      hostsPluginPlaces: true)
    }

    // MARK: Pages

    /// The MQTT Bridge's panel is asked first. Without its bridge the place shows the Plugins page.
    var pages: [PageContribution] {
        [PageContribution("\(id).mqtt", places: [PluginPlace.mqtt]) { context in
            context.shell.sessions.mqtt.map { AnyView(MQTTPanelPage(crumbs: context.crumbs, context: $0)) }
        },
         PageContribution(Self.pluginsPage, draws: { PluginPlace.hasPage($0) }) { $0.cockpit.page(Self.pluginsPage) }]
    }

    /// Problems leaves the list once every plugin passes, and a panel when its plugin is removed.
    /// The mode stays open.
    func fallbackPlace(for place: String) -> String? {
        PluginPlace.hasPage(place) ? PluginPlace.installed : nil
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(5, name)] }

    // MARK: Window surfaces

    /// A tool's grant (its checkout and settings), then a staged release's consent. The grant
    /// closes when the service accepted it. Escape and Not now put the consent away and leave
    /// the release staged. Both are attached before the harness sheet (order 300), as they were
    /// when the window declared all three.
    @MainActor func windowSurfaces(in window: WindowSurfaceContext) -> WindowSurfaces {
        let sessions = window.sessions, theme = window.theme
        let input = window[id, as: PluginsSurfaceInput.self]
        let grant = WindowSheetSlot(id: "\(id).grant", order: 100, item: {
            sessions.plugins?.draft.map { draft in
                WindowSheet(id: "\(draft.id)") {
                    AnyView(PluginGrantSheet(draft: draft, projects: input?.context().projects ?? [],
                                             actions: sessions.plugins?.actions ?? PluginActions()))
                }
            }
        }, dismiss: { sessions.plugins?.actions.closeGrant() })
        let consent = WindowSheetSlot(id: "\(id).consent", order: 200, item: {
            sessions.plugins?.releases.review.map { release in
                WindowSheet(id: "\(release.id)") {
                    let releases = sessions.plugins?.releases ?? PluginReleasesContext()
                    return AnyView(PluginConsentSheet(release: release, isBusy: releases.busy.contains(release.id),
                                                      failure: releases.consentFailure, actions: releases.actions)
                        .environment(\.theme, theme))
                }
            }
        }, dismiss: { sessions.plugins?.releases.actions.close() })
        return WindowSurfaces(sheets: [grant, consent])
    }
}

/// What the window keeps for the Plugins sheets: the plugins as its page shows them, with the
/// window's own checkouts offered first in the grant form. Read only while the grant shows.
struct PluginsSurfaceInput {
    let context: @MainActor () -> PluginsContext
}

extension PluginPlace {
    /// Where the window goes when third-party places change from `old` to `new`: Installed when
    /// the place it shows was withdrawn, nil when it stays where it is.
    static func afterWithdrawal(of selection: String, from old: Set<String>, to new: Set<String>) -> String? {
        old.contains(selection) && !new.contains(selection) ? installed : nil
    }
}
