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
//      one of the same plugin's `pages` entries: a declarative page by the kernel's renderer
//      (PluginPlacePage.swift), a web panel by the kernel's sandboxed host (WebPanelHost.swift).
//      It is asked only when no system page draws the place, so a plugin never draws a system
//      place.
//   5. A place no page draws shows the placeholder. For a third-party place it names the plugin
//      and says why: the service is offline, or the manifest names no such page.
//
// View identity. Each builder returns a different view type, and SwiftUI keeps a page's state
// while the type inside `AnyView` stays the same. So state is kept and dropped exactly where the
// `if`/`else` chain this replaces kept and dropped it: kept between two places of one page
// (Servers and People are both the network page), dropped when another page takes over.
//
// A third-party declarative page joins in `pages(for:)`: the kernel's renderer is its builder,
// and `PageContribution` needs no change for it. A web panel joins the same way.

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
/// window's selections. The window files a builder under the ID of the page a plugin contributes,
/// and the plugin's page asks for it by that ID. Each one moves into its plugin when the feature does.
/// The run's workspace has moved: the window files its values (`run`) and the plugin composes the view.
@MainActor struct CockpitPages {
    private var builders: [String: () -> AnyView?] = [:]
    /// The run the window shows in its workspace, for the page that composes the run's view from
    /// the window's values and actions. Nil while the window shows no run: the page then asks
    /// for the window's own builder.
    var run: WindowRunWorkspace?

    init() {}

    /// Files the window's builder for a page. The first one for an ID stays.
    mutating func register(_ page: String, _ build: @escaping () -> AnyView?) {
        guard builders[page] == nil else { return }
        builders[page] = build
    }

    /// The window's page under this ID. Nil when the window files none, or it has nothing to draw now.
    func page(_ id: String) -> AnyView? { builders[id]?() }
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
        guard system.isEmpty, let target = thirdPartyPage(for: place) else { return system }
        let isOffline = thirdPartyIsOffline
        // A web panel is drawn by the kernel's sandboxed host (WebPanelHost.swift). Its files
        // come from the service, so an offline service keeps the placeholder and its note.
        if target.kind == .panel {
            guard !isOffline else { return system }
            return [PageContribution(target.page, places: [place]) { context in
                guard let pages = context.shell.pluginPages, let panels = pages.panels else { return nil }
                return AnyView(WebPanelPlacePage(target: target, crumbs: context.crumbs, generation: pages.generation, service: panels)
                    .id(target.identity))
            }]
        }
        guard target.kind == .declarative else { return system }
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
        let sessions = context.shell.sessions
        let openPanel = sessions.networkActions.openNetworkPanel
        return (nil, AnyView(ShellPlaceholderPage(crumbs: context.crumbs, title: context.title,
                                                  note: LiveShell.note(for: context.place, network: sessions.network),
                                                  actionTitle: openPanel == nil ? nil : "Open network panel",
                                                  action: { openPanel?() })))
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
            return "\(plugin.name) contributes this place as a web panel. This window has nothing to read the panel’s files with."
        case .native?:
            return "\(plugin.name) contributes this place as a native page, which only a built-in plugin can draw."
        }
    }
}

// MARK: The system plugins' pages

extension NeedsYouSystemPlugin {
    var pages: [PageContribution] {
        [PageContribution(Self.inboxPage, places: [LiveShell.needsYou]) { $0.cockpit.page(Self.inboxPage) }]
    }
}

extension NetworkSystemPlugin {
    /// Every network place but People. Without a network page the places keep the placeholder.
    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { NetworkPlace.hasPage($0) && $0 != NetworkPlace.people }) { context in
            context.shell.sessions.networkSession?.page.map { $0(context.place, context.show) }
        }]
    }
}
