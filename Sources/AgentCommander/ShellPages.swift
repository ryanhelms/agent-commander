import SwiftUI

// ATOMIC LEVEL: Values (main-window shell, the page router).
// A place ID resolves to a page builder. Each system plugin registers the pages it draws; the
// registry asks them in order and the first one that draws the place gives the page. No page
// component is defined here: a builder composes the page that already exists.
//
//   PageContribution     one page: its ID, the places it draws, and its builder
//   ShellPageContext     what a builder reads: the place, its crumbs and title, the shell's
//                        context, and the way to another place
//   CockpitPages         the pages the cockpit window still draws from its own state
//   ContributionRegistry.pages(for:)   the pages that draw a place, in the order to try them
//   ContributionRegistry.page(for:)    the page for a place, or the placeholder
//
// The resolution rule:
//   1. Pages run by registration: system plugins in order, then each plugin's pages in its own.
//   2. A page ID is taken once, and it starts with its plugin's ID.
//   3. A builder that returns nil has nothing to draw now (the Hosts page without a host list,
//      the MQTT panel without its bridge), and the next page that draws the place is asked.
//   4. A third-party place is drawn by the page its `nav.places` entry names, when that page is
//      one of the same plugin's `pages` entries and is declarative: the kernel's renderer
//      (PluginPlacePage.swift). It is asked only when no system page draws the place, so a
//      plugin never draws a system place.
//   5. A place no page draws shows the placeholder. For a third-party place it names the plugin
//      and says why: the service is offline, the page is a web panel, or the manifest names no
//      such page.
//
// View identity. Each builder returns a different view type, and SwiftUI keeps a page's state
// while the type inside `AnyView` stays the same. So state is kept and dropped exactly where the
// `if`/`else` chain this replaces kept and dropped it: kept between two places of one page
// (Servers and People are both the network page), dropped when another page takes over.
//
// A third-party declarative page joins in `pages(for:)`: the kernel's renderer is its builder,
// and `PageContribution` needs no change for it. A web panel is not built yet (plan item 6.8)
// and keeps the placeholder.

/// One page of the main window.
struct PageContribution: Identifiable, Sendable {
    /// The page's ID, under its plugin's ID.
    let id: String
    /// True for a place this page draws.
    let draws: @Sendable (String) -> Bool
    /// The page for the place in `context`. Nil when the page has nothing to draw now.
    let build: @MainActor @Sendable (ShellPageContext) -> AnyView?

    /// A page for every place `draws` accepts: a family of places, such as one per project.
    init(_ id: String, draws: @escaping @Sendable (String) -> Bool,
         build: @escaping @MainActor @Sendable (ShellPageContext) -> AnyView?) {
        self.id = id
        self.draws = draws
        self.build = build
    }

    /// A page for the listed places.
    init(_ id: String, places: [String], build: @escaping @MainActor @Sendable (ShellPageContext) -> AnyView?) {
        self.init(id, draws: { places.contains($0) }, build: build)
    }
}

/// What a page builder reads.
@MainActor struct ShellPageContext {
    /// The selected place.
    let place: String
    let crumbs: [String]
    /// The selected place's title.
    let title: String
    let shell: ShellContext
    /// Takes the window to another place.
    let show: (String) -> Void
    let cockpit: CockpitPages
}

/// The pages the cockpit window still draws from its own state: the run, the requests, the
/// window's selections. Each one moves into its plugin when the feature does.
@MainActor struct CockpitPages {
    /// The coordinator wall, the new-run form or the empty state.
    var wall: () -> AnyView
    /// The overview of the project the window shows. Nil on the wall of one of its runs.
    var project: () -> AnyView?
    var needsYou: () -> AnyView
    var preferences: () -> AnyView
    var harnesses: () -> AnyView
    var plugins: () -> AnyView
}

extension ContributionRegistry {
    /// Every system page, by the resolution rule at the top of this file.
    var pages: [PageContribution] {
        var taken = Set<String>()
        return systemPlugins.flatMap { plugin in
            plugin.pages.filter { $0.id.hasPrefix(plugin.id + ".") && taken.insert($0.id).inserted }
        }
    }

    /// The pages that draw a place, in the order to try them.
    func pages(for place: String) -> [PageContribution] {
        let system = pages.filter { $0.draws(place) }
        guard system.isEmpty, let target = thirdPartyPage(for: place), target.kind == .declarative else { return system }
        let isOffline = thirdPartyIsOffline
        return [PageContribution(target.page, places: [place]) { context in
            context.shell.pluginPages.map { pages in
                AnyView(PluginPlacePage(target: target, crumbs: context.crumbs, isOffline: isOffline,
                                        generation: pages.generation, feed: pages.feed(target))
                    // Another plugin's page starts with its own state.
                    .id(target.identity))
            }
        }]
    }

    /// The page for the context's place, with the ID of the page that drew it. A place without a
    /// page shows the placeholder, and the ID is nil.
    @MainActor func page(for context: ShellPageContext) -> (id: String?, view: AnyView) {
        for page in pages(for: context.place) {
            if let view = page.build(context) { return (page.id, view) }
        }
        // A third-party place without a page the app can draw says whose it is, and why.
        if let note = thirdPartyNote(for: context.place) {
            return (nil, AnyView(ShellPlaceholderPage(crumbs: context.crumbs, title: context.title, note: note)))
        }
        let shell = context.shell
        return (nil, AnyView(ShellPlaceholderPage(crumbs: context.crumbs, title: context.title,
                                                  note: LiveShell.note(for: context.place, network: shell.network),
                                                  actionTitle: shell.actions.openNetworkPanel == nil ? nil : "Open network panel",
                                                  action: { shell.actions.openNetworkPanel?() })))
    }
}

extension ContributionRegistry {
    /// What the placeholder says for a third-party place. Nil for any other place.
    func thirdPartyNote(for place: String) -> String? {
        guard let plugin = thirdPartyOwner(of: place) else { return nil }
        if thirdPartyIsOffline {
            return "The Agent Commander service isn’t running, so \(plugin.name) can’t show this page. It comes back when the service does."
        }
        switch thirdPartyPage(for: place)?.kind {
        case nil:
            return "\(plugin.name) contributes this place, but its manifest names no page for it. Reinstall or update the plugin."
        case .declarative?:
            return "\(plugin.name) contributes this place. Its page can’t be shown in this window."
        case .panel?:
            return "\(plugin.name) contributes this place as a web panel. Web panels can’t be shown in this version of Agent Commander yet."
        case .native?:
            return "\(plugin.name) contributes this place as a native page, which only a built-in plugin can draw."
        }
    }
}

// MARK: The system plugins' pages

extension AgentsSystemPlugin {
    /// A project's row is selected on its overview and on the wall of one of its runs, so the
    /// overview is asked first and the wall draws when the window shows no overview.
    var pages: [PageContribution] {
        [PageContribution("\(id).project", draws: { LiveShell.projectKey(of: $0) != nil }) { $0.cockpit.project() },
         PageContribution("\(id).wall", draws: { LiveShell.showsWall($0) }) { $0.cockpit.wall() }]
    }
}

extension NeedsYouSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution("\(id).inbox", places: [LiveShell.needsYou]) { $0.cockpit.needsYou() }]
    }
}

extension HostsSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution("\(id).hosts", places: [LiveShell.hosts]) { context in
            context.shell.hosts.map { AnyView(CommanderHostsPage(hosts: $0)) }
        }]
    }
}

extension NetworkSystemPlugin {
    /// Every network place but People. Without a network page the places keep the placeholder.
    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { NetworkPlace.hasPage($0) && $0 != NetworkPlace.people }) { context in
            context.shell.networkPage.map { $0(context.place, context.show) }
        }]
    }
}

extension PeopleSystemPlugin {
    /// People is drawn by the network page, so its state stays when the window comes from Network.
    var pages: [PageContribution] {
        [PageContribution("\(id).people", places: [NetworkPlace.people]) { context in
            context.shell.networkPage.map { $0(context.place, context.show) }
        }]
    }
}

extension TeamsSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { TeamsPlace.hasPage($0) }) { context in
            context.shell.teamsPage.map { $0(context.place, context.show) }
        }]
    }
}

extension HarnessesSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution("\(id).harnesses", draws: { HarnessPlace.hasPage($0) }) { $0.cockpit.harnesses() }]
    }
}

extension PluginsSystemPlugin {
    /// The MQTT Bridge's panel is asked first. Without its bridge the place shows the Plugins page.
    var pages: [PageContribution] {
        [PageContribution("\(id).mqtt", places: [PluginPlace.mqtt]) { context in
            context.shell.mqtt.map { AnyView(MQTTPanelPage(crumbs: context.crumbs, context: $0)) }
        },
         PageContribution("\(id).plugins", draws: { PluginPlace.hasPage($0) }) { $0.cockpit.plugins() }]
    }
}

extension SettingsSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution("\(id).preferences", places: [LiveShell.settings]) { $0.cockpit.preferences() }]
    }
}
