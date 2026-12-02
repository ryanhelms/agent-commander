import Foundation

// ATOMIC LEVEL: Values (main-window shell, the app half of the contribution registry).
// The navigation is assembled from what plugins contribute. A system plugin is compiled in and
// contributes from the live state; a third-party plugin's contribution is a value read from its
// manifest. One function merges them into the `CommanderNavigation` the templates draw.
// A system plugin also registers its pages (ShellPages.swift), its commands with their default
// keys (CockpitShortcuts.swift) and its preference sections (ShellPreferences.swift). It supplies
// what it adds to a window's frame (ShellWindowSurfaces.swift), and its launch work and links.
//
//   NavigationContribution   one plugin's nav.modes, nav.groups and nav.places, plus the pinned
//                            inbox and the profile a system plugin may supply
//   PluginContributions      everything one plugin contributes, by plugin ID
//   CommanderSystemPlugin    a compiled-in plugin: its ID, its name, its navigation, its pages,
//                            its commands, its themes, its layouts and its preference sections
//   ShellNavigationState     the live state system plugins read, each the input filed under its
//                            own ID (WindowSessions.swift)
//   ContributionRegistry     the system plugins and the third-party contributions in force. The
//                            third-party half mirrors the service's registry (ContributionMirror.swift)
//   CommanderNavigation.init(contributions:selection:)   the merge and its ordering rule
//
// The ordering rule:
//   1. Only system plugins place modes and groups. Modes run by `order`, then by registration;
//      trailing modes come last. Explicit orders keep each mode's ⌘-number where it is.
//   2. Inside a mode, groups run by `order`, then by registration. Inside a group, places do too.
//      A group without a place is left out.
//   3. A third-party place lands in the mode that hosts plugin places (Plugins), after that
//      mode's own sections, in a section named after its plugin. Plugins run by name, then by ID.
//   4. An ID is taken once. System plugins claim theirs first; a later duplicate is left out, and
//      so is a third-party place whose ID doesn't start with its plugin's ID. A place ID a system
//      page draws, or that names a system action, is reserved whether or not it is listed now
//      (Problems is listed only while a plugin is refused), and no third party takes it.
//   5. While the service can't be reached, a third-party place stays where it is and its figure
//      reads "Offline". System places are compiled in and never carry it.
//   6. A list sidebar draws the same sections in the same order, one group per section of every
//      mode that isn't trailing. Each group but the first can fold. The places of a trailing mode
//      sit at the foot. The list is complete: it shows detail places too, because it has no
//      context list to hold them.

/// One plugin's `nav.modes`, `nav.groups` and `nav.places`.
struct NavigationContribution: Equatable, Sendable {
    /// A cell of the mode rail.
    struct Mode: Equatable, Sendable {
        let id: String
        var title: String
        var symbol: String
        /// Position on the rail. A mode without one follows those that have one.
        var order: Int? = nil
        /// Pinned to the foot of the rail.
        var isTrailing = false
        /// Third-party places land in this mode, one section per plugin.
        var hostsPluginPlaces = false
    }

    /// A titled section of a mode's context list.
    struct Group: Equatable, Sendable {
        let id: String
        var title: String
        /// The mode the group sits in.
        var mode: String
        var order: Int? = nil
        var isCollapsible = false
    }

    /// A place and where it sits.
    struct Place: Equatable, Sendable {
        var place: CommanderPlace
        /// The group the place sits in. A third-party place names none.
        var group: String? = nil
        var order: Int? = nil
        /// The page a third-party place opens, by the ID of one of its plugin's `pages` entries
        /// (PluginPlacePage.swift). A system place's page is registered in ShellPages.swift.
        var page: String? = nil
    }

    var modes: [Mode] = []
    var groups: [Group] = []
    var places: [Place] = []
    /// The combined inbox, from the system plugin that owns it.
    var inbox: CommanderInbox? = nil
    /// The person at this Mac, from the system plugin that owns the profile row.
    var profile: CommanderProfile? = nil
}

extension NavigationContribution {
    /// A whole mode as one contribution: the mode, its sections as groups, and the listed places
    /// in the order the sections name them.
    init(mode: CommanderMode, order: Int? = nil, places: [CommanderPlace], hostsPluginPlaces: Bool = false) {
        modes = [Mode(id: mode.id, title: mode.title, symbol: mode.symbol, order: order,
                      isTrailing: mode.isTrailing, hostsPluginPlaces: hostsPluginPlaces)]
        groups = mode.sections.map { Group(id: $0.id, title: $0.title, mode: mode.id, isCollapsible: $0.isCollapsible) }
        self.places = mode.sections.flatMap { section in
            section.placeIDs.compactMap { id in
                places.first { $0.id == id }.map { Place(place: $0, group: section.id) }
            }
        }
    }

    /// A manifest's `nav.places`. The count stays at zero until its data source is bound.
    init(contract places: [ContractNavPlace]) {
        self.places = places.map { entry in
            var mark = CommanderPlace.Mark.symbol("puzzlepiece.extension")
            if case .object(let fields) = entry.mark {
                if case .string(let symbol) = fields["symbol"] { mark = .symbol(symbol) }
                if case .string(let letter) = fields["letter"] { mark = .letter(letter) }
            }
            var place = CommanderPlace(id: entry.id, title: entry.title, mark: mark, isDetail: entry.detail ?? false)
            if let noun = entry.count?.noun { place.countNoun = noun }
            return Place(place: place, order: entry.order, page: entry.page)
        }
    }
}

/// Everything one plugin contributes as values. A system plugin's pages and commands are
/// registered on the plugin itself; a third-party plugin's pages, commands and themes join the
/// navigation here as the registry takes them.
struct PluginContributions: Identifiable, Equatable, Sendable {
    enum Source: Equatable, Sendable {
        /// Compiled in and always on.
        case system
        /// Installed, out of process. Its places land in the Plugins mode.
        case thirdParty
    }

    /// The plugin's ID.
    let id: String
    /// The plugin's name, which titles its section.
    var name: String
    var source: Source
    var navigation = NavigationContribution()
    /// The plugin's version, as the service's registry names it. Empty for a system plugin.
    var version = ""
    /// What the plugin contributes to every point but `nav.places`, by point, in the order the
    /// service sent them. Themes and layouts are applied from here (ThemeContributions.swift,
    /// LayoutContributions.swift) and a place's page is found here (PluginPlacePage.swift);
    /// commands and the rest are carried until their items apply them.
    var points: [String: [ContractJSON]] = [:]
}

extension PluginContributions {
    /// What a third-party manifest contributes to the app.
    init(manifest: ContractManifestV2) {
        self.init(id: manifest.id, name: manifest.name, source: .thirdParty,
                  navigation: NavigationContribution(contract: manifest.contributes?.navPlaces ?? []))
    }
}

/// A plugin compiled into the app. It is always on, and its contributions follow the live state.
protocol CommanderSystemPlugin: Sendable {
    /// The plugin's ID, under the `commander.` namespace.
    var id: String { get }
    var name: String { get }
    /// The modes, groups and places the plugin contributes now.
    func navigation(_ state: ShellNavigationState) -> NavigationContribution
    /// Where the window goes when `place`, one of the plugin's own, is no longer listed. Nil
    /// for a place of another plugin, and for a plugin whose places fall back to the wall.
    func fallbackPlace(for place: String) -> String?
    /// The same fallback, with the state that produced the current places.
    func fallbackPlace(for place: String, in state: ShellNavigationState) -> String?
    /// The pages the plugin draws, in the order to try them (ShellPages.swift).
    var pages: [PageContribution] { get }
    /// The commands the plugin names, each with its default key (CockpitShortcuts.swift).
    var commands: [CockpitShortcut] { get }
    /// What the plugin's commands do in `window`, and whether the window binds their keys
    /// (CockpitShortcuts.swift). The window asks when it draws its keys and when one is pressed.
    @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction]
    /// The themes the plugin offers, in the order Preferences lists them (ThemeContributions.swift).
    var themes: [ThemeContribution] { get }
    /// The navigation layouts the plugin offers, in the same order (LayoutContributions.swift).
    var layouts: [LayoutContribution] { get }
    /// The sections the plugin adds to the Preferences page (ShellPreferences.swift).
    var preferenceSections: [PreferenceSectionContribution] { get }
    /// The toolbar items, sheets and environment values the plugin adds to `window`, built from
    /// its own window session (ShellWindowSurfaces.swift). The window asks each time it draws.
    @MainActor func windowSurfaces(in window: WindowSurfaceContext) -> WindowSurfaces
    /// What the plugin draws over the window's workspace now, each in a slot the workspace's
    /// template keeps (ShellWindowOverlays.swift). The window asks each time it draws.
    @MainActor func windowOverlays(in workspace: WindowWorkspace) -> [WindowOverlay]
    /// The windows of its own the plugin keeps beside a live window. Each is started once.
    @MainActor func windowCompanions(in window: WindowCompanionContext) -> [WindowCompanion]
    /// Work the plugin starts once the app has launched, whether or not a window shows.
    @MainActor func applicationDidFinishLaunching()
    /// Opens the plugin's own links among `urls`, on a warm or a cold start. The app asks every
    /// plugin in registration order, after the window's own links (SingleInstanceLaunch.swift).
    @MainActor func open(urls: [URL])
}

extension CommanderSystemPlugin {
    /// A plugin without a place contributes none.
    func navigation(_ state: ShellNavigationState) -> NavigationContribution { NavigationContribution() }
    /// A plugin's vanished place falls back to the wall.
    func fallbackPlace(for place: String) -> String? { nil }
    func fallbackPlace(for place: String, in state: ShellNavigationState) -> String? { fallbackPlace(for: place) }
    /// A plugin without a page draws none.
    var pages: [PageContribution] { [] }
    /// A plugin without a command names none.
    var commands: [CockpitShortcut] { [] }
    /// A plugin whose commands are all mode keys supplies no action: the shell selects a mode.
    @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction] { [:] }
    /// A plugin without a theme offers none.
    var themes: [ThemeContribution] { [] }
    /// A plugin without a layout offers none.
    var layouts: [LayoutContribution] { [] }
    /// A plugin without a preference section adds none.
    var preferenceSections: [PreferenceSectionContribution] { [] }
    /// A plugin without a toolbar item, sheet or environment value adds none.
    @MainActor func windowSurfaces(in window: WindowSurfaceContext) -> WindowSurfaces { WindowSurfaces() }
    /// A plugin without an overlay draws none.
    @MainActor func windowOverlays(in workspace: WindowWorkspace) -> [WindowOverlay] { [] }
    /// A plugin without a window of its own keeps none.
    @MainActor func windowCompanions(in window: WindowCompanionContext) -> [WindowCompanion] { [] }
    /// A plugin with nothing to start at launch starts nothing.
    @MainActor func applicationDidFinishLaunching() {}
    /// A plugin without a link of its own opens none.
    @MainActor func open(urls: [URL]) {}

    func contributions(_ state: ShellNavigationState) -> PluginContributions {
        PluginContributions(id: id, name: name, source: .system, navigation: navigation(state))
    }
}

/// The app's half of the contribution registry: the system plugins compiled in, and the
/// third-party contributions in force. System plugins draw with the service offline.
struct ContributionRegistry: Sendable {
    private(set) var systemPlugins: [any CommanderSystemPlugin] = []
    private(set) var thirdParty: [PluginContributions] = []
    /// Goes up by one each time a contribution is added or removed.
    private(set) var revision = 0
    /// The service that hosts the third-party plugins can't be reached. Their places stay, each
    /// with an offline figure, and their pages say so.
    var thirdPartyIsOffline = false

    /// What an offline third-party place shows in place of a count.
    static let offlineFigure = "Offline"

    init(system plugins: [any CommanderSystemPlugin] = []) {
        for plugin in plugins { register(plugin) }
        revision = 0
    }

    /// Adds a system plugin. A plugin whose ID is already registered is left out.
    mutating func register(_ plugin: any CommanderSystemPlugin) {
        guard !systemPlugins.contains(where: { $0.id == plugin.id }) else { return }
        systemPlugins.append(plugin)
        revision += 1
    }

    /// Adds a third-party plugin's contributions, or replaces the ones it had. A system plugin's
    /// ID can't be taken, and nothing installed this way is treated as a system plugin.
    mutating func install(_ contributions: PluginContributions) {
        guard !systemPlugins.contains(where: { $0.id == contributions.id }) else { return }
        var contributions = contributions
        contributions.source = .thirdParty
        if let index = thirdParty.firstIndex(where: { $0.id == contributions.id }) {
            guard thirdParty[index] != contributions else { return }
            thirdParty[index] = contributions
        } else {
            thirdParty.append(contributions)
        }
        revision += 1
    }

    /// Withdraws a third-party plugin's contributions. System plugins have no off switch.
    mutating func remove(_ pluginID: String) {
        guard let index = thirdParty.firstIndex(where: { $0.id == pluginID }) else { return }
        thirdParty.remove(at: index)
        revision += 1
    }

    /// Makes the third-party half exactly `contributions`: plugins that are gone are withdrawn,
    /// the rest installed or replaced. The service sends its whole registry on every change, so
    /// this is how each snapshot is applied. An unchanged set changes nothing.
    mutating func replaceThirdParty(_ contributions: [PluginContributions]) {
        let kept = Set(contributions.map(\.id))
        for plugin in thirdParty where !kept.contains(plugin.id) { remove(plugin.id) }
        for plugin in contributions { install(plugin) }
    }

    /// True for a place ID no third party may take: one a system page draws, or a system action.
    /// It holds while the place isn't listed, so a plugin can't sit where Problems will return.
    func isSystemPlace(_ place: String) -> Bool {
        place == LiveShell.openFolder || place == LiveShell.newRun
            || systemPlugins.contains { plugin in plugin.pages.contains { $0.draws(place) } }
    }

    /// Where the window goes from a place that is no longer listed: the first system plugin that
    /// claims the place says. Nil leaves the choice to the window.
    func fallbackPlace(for place: String, in state: ShellNavigationState) -> String? {
        systemPlugins.lazy.compactMap { $0.fallbackPlace(for: place, in: state) }.first
    }

    /// Every place the third-party half lists now. A place that leaves this set was withdrawn.
    var thirdPartyPlaces: Set<String> {
        Set(thirdParty.flatMap { plugin in
            plugin.navigation.places.map(\.place.id).filter { $0.hasPrefix(plugin.id + ".") && !isSystemPlace($0) }
        })
    }

    /// The third-party plugin that contributes a place, by rule 4 of the ordering rule.
    func thirdPartyOwner(of place: String) -> PluginContributions? {
        guard !isSystemPlace(place) else { return nil }
        return thirdParty.first { plugin in
            place.hasPrefix(plugin.id + ".") && plugin.navigation.places.contains { $0.place.id == place }
        }
    }

    /// Every plugin's contributions now: system plugins in registration order, then third parties.
    func contributions(_ state: ShellNavigationState) -> [PluginContributions] {
        systemPlugins.map { $0.contributions(state) } + thirdParty.map { plugin in
            var plugin = plugin
            plugin.navigation.places.removeAll { isSystemPlace($0.place.id) }
            guard thirdPartyIsOffline else { return plugin }
            for index in plugin.navigation.places.indices {
                plugin.navigation.places[index].place.figure = Self.offlineFigure
                plugin.navigation.places[index].place.isHot = false
            }
            return plugin
        }
    }

    /// The navigation assembled from every contribution.
    func navigation(_ state: ShellNavigationState, selection: String) -> CommanderNavigation {
        var presented = state
        presented.requestedPlace = selection
        return CommanderNavigation(contributions: contributions(presented), selection: selection)
    }
}

extension CommanderNavigation {
    /// Merges contributions into one navigation, by the ordering rule at the top of this file.
    init(contributions: [PluginContributions], selection: String) {
        let system = contributions.filter { $0.source == .system }

        var modeIDs = Set<String>()
        let ranked = Self.ordered(system.flatMap(\.navigation.modes).filter { modeIDs.insert($0.id).inserted }, by: \.order)
        let rail = ranked.filter { !$0.isTrailing } + ranked.filter(\.isTrailing)

        var groupIDs = Set<String>()
        let groups = Self.ordered(system.flatMap(\.navigation.groups).filter {
            modeIDs.contains($0.mode) && groupIDs.insert($0.id).inserted
        }, by: \.order)

        var placeIDs = Set<String>()
        let placed = Self.ordered(system.flatMap(\.navigation.places).filter { entry in
            guard let group = entry.group, groupIDs.contains(group) else { return false }
            return placeIDs.insert(entry.place.id).inserted
        }, by: \.order)

        // One section per third-party plugin, for the mode that hosts them.
        let host = rail.first(where: \.hostsPluginPlaces)?.id
        var pluginSections: [(group: CommanderPlaceGroup, places: [CommanderPlace])] = []
        if host != nil {
            let plugins = contributions.filter { $0.source == .thirdParty }.sorted {
                let byName = $0.name.localizedCaseInsensitiveCompare($1.name)
                return byName == .orderedSame ? $0.id < $1.id : byName == .orderedAscending
            }
            for plugin in plugins {
                let own = Self.ordered(plugin.navigation.places.filter {
                    $0.place.id.hasPrefix(plugin.id + ".") && placeIDs.insert($0.place.id).inserted
                }, by: \.order).map(\.place)
                guard !own.isEmpty else { continue }
                pluginSections.append((CommanderPlaceGroup(id: "plugin:\(plugin.id)", title: plugin.name, placeIDs: own.map(\.id)), own))
            }
        }

        var places: [CommanderPlace] = []
        let modes = rail.map { mode -> CommanderMode in
            var sections = groups.filter { $0.mode == mode.id }.compactMap { group -> CommanderPlaceGroup? in
                let members = placed.filter { $0.group == group.id }.map(\.place)
                guard !members.isEmpty else { return nil }
                places += members
                return CommanderPlaceGroup(id: group.id, title: group.title, placeIDs: members.map(\.id),
                                           isCollapsible: group.isCollapsible)
            }
            if mode.id == host {
                sections += pluginSections.map(\.group)
                places += pluginSections.flatMap(\.places)
            }
            return CommanderMode(id: mode.id, title: mode.title, symbol: mode.symbol, sections: sections,
                                 isTrailing: mode.isTrailing)
        }

        // The same places as a list sidebar draws them (rule 6).
        var list = modes.filter { !$0.isTrailing }.flatMap(\.sections)
        for index in list.indices { list[index].isCollapsible = index > 0 }
        self.init(places: places, inbox: system.lazy.compactMap(\.navigation.inbox).first, groups: list, modes: modes,
                  footer: modes.filter(\.isTrailing).flatMap(\.placeIDs),
                  profile: system.lazy.compactMap(\.navigation.profile).first, selection: selection, listIsComplete: true)
    }

    /// The entries by `order`, those without one last. Entries that tie keep the order they came in.
    private static func ordered<Entry>(_ entries: [Entry], by order: (Entry) -> Int?) -> [Entry] {
        entries.enumerated().sorted {
            let (a, b) = (order($0.element) ?? .max, order($1.element) ?? .max)
            return a != b ? a < b : $0.offset < $1.offset
        }.map(\.element)
    }
}
