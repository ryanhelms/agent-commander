import SwiftUI

// A third-party plugin's place and the page it opens (plugin platform, item 3.3).
//
// A plugin's `nav.places` entry names one of the same plugin's `pages` entries. Both arrive
// through the contribution mirror, so the place is listed the moment the plugin is enabled and
// leaves the moment it is disabled, with no restart, and both are known with the service stopped.
// The page's tree and data are read only while its place shows.
//
// ATOMIC LEVEL: Values, a feature model and one page. No new component: the page is
// `DeclarativePage` (PluginPageViews.swift) bound to the feed of the place that shows.
//
//   PluginPlaceTarget    what a third-party place opens: the plugin, its page, the page's kind
//                        and, for a web panel, its entry file
//   ContributionRegistry.thirdPartyPage(for:)   a place resolved to its target
//   PluginPageFeeds      feature model: the feed of the one plugin page that shows
//   PluginPagesContext   what the page router reads: the feed for a target
//   PluginPlacePage      the page: follows the feed while it shows, and says when the service is down
//   PluginPlace.afterWithdrawal(of:from:to:)   where the window goes when its place is withdrawn
//                                              (PluginsSystemPlugin.swift)
//
// The rules:
//   1. A place opens a page of its own plugin only: the page's ID starts with the plugin's ID and
//      is one of the plugin's `pages` entries. Anything else keeps the placeholder.
//   2. Third-party places sit in the Plugins mode only, never take a system place's ID, and get no
//      key: the ordering rule (ShellContributions.swift) and the shortcut registry
//      (CockpitShortcuts.swift) see to both.
//   3. One feed is held, for the page that shows. Opening another place replaces it.
//   4. With the service down and nothing read, the page says the service isn't running and offers
//      Try again. With a page already read, the page stays and is marked as what was last sent.
//   5. When the place that shows is withdrawn (its plugin disabled or removed), the window goes
//      to Installed, where the plugin's switch is.

/// What a third-party place opens.
struct PluginPlaceTarget: Equatable, Hashable, Sendable {
    let place: String
    let plugin: String
    /// The plugin's name, or its ID until the plugin list gives one.
    let pluginName: String
    /// The ID of the plugin's `pages` entry.
    let page: String
    /// The page's title, from its `pages` entry.
    let title: String
    let kind: ContractPageKind
    /// A web panel's entry file, as a path inside the package. Nil for any other kind.
    var entry: String? = nil

    /// Which page this is, whatever its plugin is called now.
    var identity: String { "\(plugin)\n\(page)" }
}

extension PluginContributions {
    /// The point whose entries are pages.
    static let pagesPoint = "pages"

    /// The plugin's `pages` entry with this ID. An entry that doesn't match the contract, or
    /// whose ID is outside the plugin's namespace, is not a page.
    func page(_ id: String) -> ContractPage? {
        guard id.hasPrefix(self.id + ".") else { return nil }
        for value in points[Self.pagesPoint] ?? [] {
            guard value.objectValue?["id"]?.stringValue == id, let data = try? JSONEncoder().encode(value) else { continue }
            return try? JSONDecoder().decode(ContractPage.self, from: data)
        }
        return nil
    }
}

extension ContributionRegistry {
    /// The page a third-party place opens, by rule 1. Nil for a system place, for a place no
    /// plugin contributes, and for a place whose page its plugin doesn't have.
    func thirdPartyPage(for place: String) -> PluginPlaceTarget? {
        guard let plugin = thirdPartyOwner(of: place),
              let id = plugin.navigation.places.first(where: { $0.place.id == place })?.page,
              let page = plugin.page(id) else { return nil }
        return PluginPlaceTarget(place: place, plugin: plugin.id, pluginName: plugin.name, page: page.id,
                                 title: page.title, kind: page.kind, entry: page.kind == .panel ? page.entry : nil)
    }
}

/// The feed of the one plugin page that shows. A feed follows the service only while its page is
/// on screen (`PluginPlacePage`), so holding it costs nothing once the window is elsewhere.
@MainActor final class PluginPageFeeds {
    typealias Make = @MainActor (PluginPlaceTarget) -> PluginPageFeed

    private let make: Make
    private var held: (identity: String, feed: PluginPageFeed)?

    init(make: @escaping Make) {
        self.make = make
    }

    /// Feeds that read the service's page routes.
    convenience init(api: @escaping @Sendable (_ plugin: String, _ page: String) -> PluginPageAPI) {
        self.init { target in
            PluginPageFeed(plugin: target.plugin, page: target.page, pluginName: target.pluginName,
                           api: api(target.plugin, target.page))
        }
    }

    /// The feed for a target: the one held when it is the same page, else a new one in its place.
    func feed(for target: PluginPlaceTarget) -> PluginPageFeed {
        if let held, held.identity == target.identity { return held.feed }
        let feed = make(target)
        held = (target.identity, feed)
        return feed
    }
}

/// What the page router reads to draw a third-party place.
@MainActor struct PluginPagesContext {
    /// Goes up when the service changes or answers again: the page reads again at once.
    var generation = 0
    var feed: (PluginPlaceTarget) -> PluginPageFeed
    /// What draws a web panel (WebPanelHost.swift). Nil where nothing serves panel files: the
    /// place then keeps the placeholder.
    var panels: WebPanelService? = nil

    init(generation: Int = 0, panels: WebPanelService? = nil, feed: @escaping (PluginPlaceTarget) -> PluginPageFeed) {
        self.generation = generation
        self.panels = panels
        self.feed = feed
    }

    init(feeds: PluginPageFeeds, generation: Int = 0, panels: WebPanelService? = nil) {
        self.init(generation: generation, panels: panels) { feeds.feed(for: $0) }
    }
}

/// A third-party place's declarative page. It follows its feed while it shows.
struct PluginPlacePage: View {
    let target: PluginPlaceTarget
    var crumbs: [String] = []
    /// The service that hosts the plugin can't be reached.
    var isOffline = false
    var generation = 0
    let feed: PluginPageFeed
    /// The way back to where the place was opened from. Nil on an ordinary visit.
    var back: PageBack? = nil

    private struct Follow: Hashable {
        let identity: String
        let generation: Int
    }

    var body: some View {
        DeclarativePage(crumbs: crumbs, context: Self.context(feed: feed, target: target, isOffline: isOffline), back: back)
            .task(id: Follow(identity: target.identity, generation: generation)) { await feed.follow() }
            // The plugin list gives the name after the registry gives the place.
            .onChange(of: target.pluginName, initial: true) { _, name in
                if feed.pluginName != name { feed.pluginName = name }
            }
    }

    /// What the renderer draws for the place, by rule 4.
    @MainActor static func context(feed: PluginPageFeed, target: PluginPlaceTarget, isOffline: Bool) -> PluginPageContext {
        var context = PluginPageContext(feed: feed)
        context.pluginName = target.pluginName
        if context.title.isEmpty { context.title = target.title }
        guard isOffline else { return context }
        if context.tree == nil {
            context.link = .unavailable(PluginPageFeed.sentence(for: ServiceError.offline(""), plugin: target.pluginName))
        } else if context.link != .stale {
            context.link = .stale
        }
        return context
    }
}
