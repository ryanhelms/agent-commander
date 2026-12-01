import Foundation
import Testing
@testable import AgentCommander

// The navigation assembled from contributions:
//   1. The ordering rule: modes, groups and places by `order`, then by registration; trailing
//      modes last; an empty group left out; an ID taken once.
//   2. ⌘-numbers stay with their modes whatever order the plugins register in.
//   3. A third-party place lands in the Plugins mode, in a section named after its plugin, and
//      moves no system number.
//   4. The registry adds and withdraws third-party contributions and counts each change.

@MainActor @Suite struct ShellContributionsTests {
    static func live(_ registry: ContributionRegistry = .system, place: String = LiveShell.wall) -> CommanderNavigation {
        LiveShell.navigation(runs: ShellLiveTests.runs, openRunPath: nil, composing: false, place: place, needsYou: 2,
                             network: ShellLiveTests.network, showsHosts: true, canOpenFolder: true, registry: registry)
    }

    static func place(_ id: String, order: Int? = nil) -> ContractNavPlace {
        ContractNavPlace(id: id, mark: .object(["symbol": .string("ticket")]), order: order, page: "\(id).page", title: id)
    }

    static func thirdParty(_ id: String, name: String, places: [ContractNavPlace]) -> PluginContributions {
        PluginContributions(id: id, name: name, source: .thirdParty, navigation: NavigationContribution(contract: places))
    }

    static func system(_ id: String, _ navigation: NavigationContribution) -> PluginContributions {
        PluginContributions(id: id, name: id, source: .system, navigation: navigation)
    }

    static func row(_ id: String) -> CommanderPlace { CommanderPlace(id: id, title: id, mark: .symbol("circle")) }

    static var shortcuts: (CommanderNavigation) -> [String: Int] {
        { navigation in
            Dictionary(uniqueKeysWithValues: navigation.modeItems.compactMap { item in item.shortcut.map { (item.id, $0) } })
        }
    }

    // MARK: The ordering rule

    @Test func modesGroupsAndPlacesRunByOrderThenRegistration() throws {
        let navigation = CommanderNavigation(contributions: [
            Self.system("one", NavigationContribution(
                modes: [.init(id: "foot", title: "Foot", symbol: "gearshape", order: 1, isTrailing: true),
                        .init(id: "late", title: "Late", symbol: "circle"),
                        .init(id: "second", title: "Second", symbol: "circle", order: 20)],
                groups: [.init(id: "second.b", title: "B", mode: "second", order: 2),
                         .init(id: "second.empty", title: "Empty", mode: "second", order: 0),
                         .init(id: "foot.a", title: "Foot", mode: "foot"),
                         .init(id: "late.a", title: "Late", mode: "late")],
                places: [.init(place: Self.row("b.unordered"), group: "second.b"),
                         .init(place: Self.row("b.two"), group: "second.b", order: 2),
                         .init(place: Self.row("foot.place"), group: "foot.a"),
                         .init(place: Self.row("late.place"), group: "late.a"),
                         .init(place: Self.row("nowhere"), group: "missing")])),
            Self.system("two", NavigationContribution(
                modes: [.init(id: "first", title: "First", symbol: "circle", order: 10),
                        .init(id: "second", title: "Taken", symbol: "circle", order: 0)],
                groups: [.init(id: "second.a", title: "A", mode: "second", order: 1),
                         .init(id: "first.a", title: "First", mode: "first")],
                places: [.init(place: Self.row("b.one"), group: "second.b", order: 1),
                         .init(place: Self.row("b.two"), group: "second.a"),
                         .init(place: Self.row("a.place"), group: "second.a"),
                         .init(place: Self.row("first.place"), group: "first.a")]))
        ], selection: "first.place")

        // Ordered modes, then the one without an order, then the trailing one.
        #expect(navigation.modes.map(\.id) == ["first", "second", "late", "foot"])
        #expect(navigation.modeItems.map(\.shortcut) == [1, 2, 3, 4])
        // The mode ID was taken by the first plugin to register it.
        let second = try #require(navigation.modes.first { $0.id == "second" })
        #expect(second.title == "Second")
        // Groups by order; the group without a place is left out.
        #expect(second.sections.map(\.id) == ["second.a", "second.b"])
        // Places by order, the one without an order last. "b.two" stays where it was first placed.
        #expect(second.sections.map(\.placeIDs) == [["a.place"], ["b.one", "b.two", "b.unordered"]])
        // Every place once, in rail order; a place naming an unknown group is left out.
        #expect(navigation.places.map(\.id) == ["first.place", "a.place", "b.one", "b.two", "b.unordered", "late.place", "foot.place"])
    }

    @Test func systemPluginsKeepTheirModesAndNumbersInAnyRegistrationOrder() {
        let expected = ["agents": 1, "network": 2, "people": 3, "teams": 4, "harnesses": 5, "plugins": 6, "inbox": 7, "settings": 8]
        let baseline = Self.live()
        #expect(Self.shortcuts(baseline) == expected)
        #expect(baseline.modeItems.map(\.mode.title) == CockpitShortcuts.modeTitles)

        let reversed = Self.live(ContributionRegistry(system: SystemPlugins.all.reversed()))
        #expect(Self.shortcuts(reversed) == expected)
        #expect(reversed.modes.map(\.id) == baseline.modes.map(\.id))
        // Needs you and Hosts sit in the Agents plugin's group by their own order.
        #expect(reversed.modes.first?.sections.first?.placeIDs
                == [LiveShell.needsYou, LiveShell.wall, LiveShell.newRun, LiveShell.openFolder, LiveShell.hosts])
        #expect(reversed == baseline)
    }

    @Test func everySystemPluginHasItsOwnID() {
        let ids = SystemPlugins.all.map(\.id)
        #expect(Set(ids).count == ids.count)
        #expect(ids.allSatisfy { $0.hasPrefix("commander.") })
        // The same plugin registered again is left out.
        var registry = ContributionRegistry.system
        registry.register(AgentsSystemPlugin())
        #expect(registry.systemPlugins.count == ids.count && registry.revision == 0)
    }

    // MARK: Third-party places

    @Test func thirdPartyPlaceLandsInThePluginsModeAndMovesNoSystemNumber() throws {
        let baseline = Self.live()
        var registry = ContributionRegistry.system
        registry.install(Self.thirdParty("zeta.board", name: "Zeta board", places: [Self.place("zeta.board.cards")]))
        registry.install(Self.thirdParty("acme.jira", name: "Jira", places: [
            Self.place("acme.jira.sprints", order: 2), Self.place("acme.jira.issues", order: 1)
        ]))
        let navigation = Self.live(registry)

        // The rail is the same: no mode added, none moved, Settings last.
        #expect(Self.shortcuts(navigation) == Self.shortcuts(baseline))
        #expect(navigation.modes.map(\.id) == baseline.modes.map(\.id))
        #expect(navigation.modeItems.last?.id == LiveShell.settings)
        // Every other mode is untouched.
        #expect(navigation.modes.filter { $0.id != PluginPlace.mode } == baseline.modes.filter { $0.id != PluginPlace.mode })

        // The Plugins mode keeps its own section first, then one section per plugin, by name.
        let plugins = try #require(navigation.modes.first { $0.id == PluginPlace.mode })
        let before = try #require(baseline.modes.first { $0.id == PluginPlace.mode })
        #expect(Array(plugins.sections.prefix(before.sections.count)) == before.sections)
        let added = Array(plugins.sections.dropFirst(before.sections.count))
        #expect(added.map(\.title) == ["Jira", "Zeta board"])
        #expect(added.map(\.placeIDs) == [["acme.jira.issues", "acme.jira.sprints"], ["zeta.board.cards"]])

        // The place opens like any other and names its plugin in the breadcrumb.
        let opened = Self.live(registry, place: "acme.jira.issues")
        #expect(opened.selection == "acme.jira.issues")
        #expect(opened.selectedModeID == PluginPlace.mode)
        #expect(opened.crumbs == ["Plugins", "Jira", "acme.jira.issues"])
        #expect(opened.place("acme.jira.issues")?.mark == .symbol("ticket"))

        // Once the plugin is gone, so is its place, and the window returns to the wall.
        registry.remove("acme.jira")
        let after = Self.live(registry, place: "acme.jira.issues")
        #expect(after.place("acme.jira.issues") == nil)
        #expect(after.selection == LiveShell.wall)
    }

    @Test func thirdPartyCannotAddAModeTakeASystemPlaceOrLeaveItsNamespace() {
        var contribution = Self.thirdParty("acme.jira", name: "Jira", places: [
            Self.place(LiveShell.needsYou), Self.place("other.plugin.place"), Self.place("acme.jira.issues")
        ])
        contribution.navigation.modes = [.init(id: "acme.jira.mode", title: "Jira", symbol: "ticket", order: 0)]
        contribution.navigation.groups = [.init(id: "acme.jira.group", title: "Jira", mode: "agents", order: 0)]
        contribution.navigation.places.append(.init(place: Self.row("acme.jira.first"), group: SystemPlugins.workspaceGroup, order: 0))
        contribution.navigation.inbox = CommanderInbox(placeID: "acme.jira.issues")
        // Marked as a system plugin by its sender: the registry installs it as a third party.
        contribution.source = .system
        var registry = ContributionRegistry.system
        registry.install(contribution)
        let baseline = Self.live(), navigation = Self.live(registry)

        #expect(navigation.modes.map(\.id) == baseline.modes.map(\.id))
        #expect(navigation.modes.first == baseline.modes.first, "the Agents mode takes no third-party group or place")
        #expect(navigation.inbox == baseline.inbox)
        #expect(navigation.place(LiveShell.needsYou) == baseline.place(LiveShell.needsYou))
        #expect(navigation.modes.first { $0.id == PluginPlace.mode }?.sections.last?.placeIDs == ["acme.jira.first", "acme.jira.issues"])
        #expect(navigation.place("other.plugin.place") == nil)

        // A system plugin's ID can't be installed over.
        let revision = registry.revision
        registry.install(Self.thirdParty("commander.agents", name: "Agents", places: [Self.place("commander.agents.x")]))
        #expect(registry.revision == revision && registry.thirdParty.map(\.id) == ["acme.jira"])
    }

    @Test func thirdPartyPlacesNeedAModeThatHostsThem() {
        let navigation = CommanderNavigation(contributions: [
            Self.system("one", NavigationContribution(
                mode: CommanderMode(id: "only", title: "Only", symbol: "circle",
                                    sections: [CommanderPlaceGroup(id: "only", title: "Only", placeIDs: ["only.place"])]),
                places: [Self.row("only.place")])),
            Self.thirdParty("acme.jira", name: "Jira", places: [Self.place("acme.jira.issues")])
        ], selection: "only.place")
        #expect(navigation.places.map(\.id) == ["only.place"])
    }

    // MARK: The registry and the contract

    @Test func registryCountsEachChange() {
        var registry = ContributionRegistry.system
        let jira = Self.thirdParty("acme.jira", name: "Jira", places: [Self.place("acme.jira.issues")])
        registry.install(jira)
        #expect(registry.revision == 1)
        registry.install(jira)
        #expect(registry.revision == 1, "the same contribution again is no change")
        registry.install(Self.thirdParty("acme.jira", name: "Jira", places: [Self.place("acme.jira.boards")]))
        #expect(registry.revision == 2 && registry.thirdParty.count == 1)
        registry.remove("unknown")
        #expect(registry.revision == 2)
        registry.remove("acme.jira")
        #expect(registry.revision == 3 && registry.thirdParty.isEmpty)
        #expect(Self.live(registry) == Self.live())
    }

    @Test func manifestPlacesBecomeContributions() throws {
        let json = """
        {"schema": 2, "id": "acme.jira", "version": "1.0.0", "api": "1", "name": "Jira",
         "contributes": {"nav.places": [
            {"id": "acme.jira.issues", "title": "Issues", "mark": {"letter": "J"}, "page": "acme.jira.issues",
             "order": 3, "detail": true, "count": {"source": "acme.jira.open", "noun": "open"}}
         ]}}
        """
        let manifest = try JSONDecoder().decode(ContractManifestV2.self, from: Data(json.utf8))
        let contribution = PluginContributions(manifest: manifest)
        #expect(contribution.id == "acme.jira" && contribution.name == "Jira" && contribution.source == .thirdParty)
        let entry = try #require(contribution.navigation.places.first)
        #expect(entry.order == 3 && entry.group == nil)
        #expect(entry.place == CommanderPlace(id: "acme.jira.issues", title: "Issues", mark: .letter("J"), isDetail: true, countNoun: "open"))
    }
}
