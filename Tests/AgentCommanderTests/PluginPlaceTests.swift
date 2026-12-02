import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Third-party places and their pages in the Plugins mode (plugin platform, item 3.3):
//   1. The example plugin's place is listed when a frame brings it and leaves with the next frame
//      that doesn't, with no restart. A window on it goes to Installed.
//   2. The place opens the declarative page its entry names, through the page router.
//   3. A place opens only a page of its own plugin; a web panel and a missing page keep the placeholder.
//   4. No third party takes a system place's ID, listed or not, and none moves a mode's key.
//   5. With the service down the page says so, or keeps what was read, marked as last sent.
//   6. One feed is held, for the page that shows.
//   7. Every navigation template lists the place.
// The pictures are skipped unless PLUGIN_PLACE_RENDER_DIR names a folder for the PNG files:
//   PLUGIN_PLACE_RENDER_DIR="$(mktemp -d)" swift test --filter PluginPlaceTests

let pluginPlaceRenderDirectory = ProcessInfo.processInfo.environment["PLUGIN_PLACE_RENDER_DIR"]

@MainActor @Suite struct PluginPlaceTests {
    static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    /// The example plugin's manifest as the service's registry sends it: one entry per contribution.
    static func example() throws -> (id: String, name: String, entries: [ContractContribution]) {
        let data = try Data(contentsOf: root.appending(path: "examples/plugins/pages/plugin.json"))
        let manifest = try #require(try JSONDecoder().decode(ContractJSON.self, from: data).objectValue)
        let id = try #require(manifest["id"]?.stringValue), name = try #require(manifest["name"]?.stringValue)
        let version = manifest["version"]?.stringValue ?? ""
        var entries: [ContractContribution] = []
        for (point, values) in (manifest["contributes"]?.objectValue ?? [:]).sorted(by: { $0.key < $1.key }) {
            guard case .array(let values) = values else { continue }
            entries += values.map { ContractContribution(owner: id, ownerVersion: version, point: point, system: false, value: $0) }
        }
        return (id, name, entries)
    }

    static func frame(_ entries: [ContractContribution], revision: Int = 1) -> ContractContributionSnapshot {
        ContractContributionSnapshot(contributions: entries, revision: revision)
    }

    static func place(_ id: String, page: String, title: String = "Place") -> ContractJSON {
        .object(["id": .string(id), "title": .string(title), "page": .string(page), "mark": .object(["symbol": .string("ticket")])])
    }

    static func page(_ id: String, kind: String = "declarative", title: String = "Page") -> ContractJSON {
        .object(["id": .string(id), "title": .string(title), "kind": .string(kind)])
    }

    static func entry(_ owner: String, _ point: String, _ value: ContractJSON) -> ContractContribution {
        ContractContribution(owner: owner, ownerVersion: "1.0.0", point: point, system: false, value: value)
    }

    static func registry(_ entries: [ContractContribution], names: [String: String] = [:]) -> ContributionRegistry {
        var registry = ContributionRegistry.system
        registry.replaceThirdParty(PluginContributions.thirdParty(in: frame(entries), names: names))
        return registry
    }

    /// A shell that can draw plugin pages, from sample feeds.
    static func shell(_ registry: ContributionRegistry, feed: @escaping (PluginPlaceTarget) -> PluginPageFeed = { _ in PluginPageFixture.feed() }) -> ShellContext {
        var shell = ShellPagesTests.shell(full: true)
        shell.registry = registry
        shell.pluginPages = PluginPagesContext(feed: feed)
        return shell
    }

    static func pluginSections(_ navigation: CommanderNavigation) -> [CommanderPlaceGroup] {
        navigation.modes.first { $0.id == PluginPlace.mode }?.sections.filter { $0.id.hasPrefix("plugin:") } ?? []
    }

    // MARK: Enable and disable

    @Test func theExamplePlaceAppearsWithItsPluginAndLeavesWithIt() throws {
        let example = try Self.example()
        let mirror = ContributionMirror()
        mirror.use(names: [example.id: example.name])
        #expect(Self.pluginSections(ShellContributionsTests.live(mirror.registry)).isEmpty)

        // Enabled: the service's next frame carries the plugin's contributions.
        let before = mirror.registry.thirdPartyPlaces
        mirror.apply(Self.frame(example.entries))
        let listed = ShellContributionsTests.live(mirror.registry, place: "example.pages.place")
        #expect(Self.pluginSections(listed).map(\.title) == ["Page example"])
        #expect(Self.pluginSections(listed).map(\.placeIDs) == [["example.pages.place"]])
        #expect(listed.selection == "example.pages.place" && listed.selectedModeID == PluginPlace.mode)
        #expect(listed.crumbs == ["Plugins", "Page example", "Feed"])
        #expect(listed.place("example.pages.place")?.mark == .symbol("list.bullet.rectangle"))
        #expect(mirror.registry.thirdPartyPlaces == ["example.pages.place"])
        // A window elsewhere stays where it is.
        #expect(SystemPlugins.placeAfterWithdrawal(of: PluginPlace.installed, from: before, to: mirror.registry.thirdPartyPlaces) == nil)

        let target = try #require(mirror.registry.thirdPartyPage(for: "example.pages.place"))
        #expect(target == PluginPlaceTarget(place: "example.pages.place", plugin: "example.pages", pluginName: "Page example",
                                            page: "example.pages.feed", title: "Feed", kind: .declarative))
        let context = ShellPagesTests.context("example.pages.place", shell: Self.shell(mirror.registry))
        #expect(mirror.registry.page(for: context).id == "example.pages.feed")

        // Disabled: the next frame is without it. The place is gone and a window on it goes to Installed.
        let enabled = mirror.registry.thirdPartyPlaces
        mirror.apply(Self.frame([], revision: 2))
        #expect(Self.pluginSections(ShellContributionsTests.live(mirror.registry)).isEmpty)
        #expect(mirror.registry.thirdPartyPage(for: "example.pages.place") == nil)
        #expect(mirror.registry.pages(for: "example.pages.place").isEmpty)
        #expect(SystemPlugins.placeAfterWithdrawal(of: "example.pages.place", from: enabled, to: mirror.registry.thirdPartyPlaces) == PluginPlace.installed)
        #expect(SystemPlugins.placeAfterWithdrawal(of: LiveShell.wall, from: enabled, to: mirror.registry.thirdPartyPlaces) == nil)

        // Enabled again: it is back in the same place.
        mirror.apply(Self.frame(example.entries, revision: 3))
        #expect(Self.pluginSections(ShellContributionsTests.live(mirror.registry)).map(\.placeIDs) == [["example.pages.place"]])
    }

    // MARK: Which page a place opens

    @Test func aPlaceOpensOnlyADeclarativePageOfItsOwnPlugin() {
        let registry = Self.registry([
            Self.entry("acme.jira", "pages", Self.page("acme.jira.board", title: "Board")),
            Self.entry("acme.jira", "pages", Self.page("acme.jira.web", kind: "panel")),
            Self.entry("acme.jira", "pages", Self.page("other.plugin.page")),
            Self.entry("acme.jira", "pages", .string("not a page")),
            Self.entry("acme.jira", "nav.places", Self.place("acme.jira.board", page: "acme.jira.board")),
            Self.entry("acme.jira", "nav.places", Self.place("acme.jira.web", page: "acme.jira.web")),
            Self.entry("acme.jira", "nav.places", Self.place("acme.jira.none", page: "acme.jira.missing")),
            Self.entry("acme.jira", "nav.places", Self.place("acme.jira.theirs", page: "other.plugin.page")),
            Self.entry("acme.jira", "nav.places", Self.place("acme.jira.stolen", page: "zeta.board.page")),
            Self.entry("zeta.board", "pages", Self.page("zeta.board.page")),
            Self.entry("zeta.board", "nav.places", Self.place("zeta.board.cards", page: "zeta.board.page"))
        ], names: ["acme.jira": "Jira"])
        let shell = Self.shell(registry)
        func drawn(_ place: String) -> String? { registry.page(for: ShellPagesTests.context(place, shell: shell)).id }

        #expect(drawn("acme.jira.board") == "acme.jira.board")
        #expect(registry.thirdPartyPage(for: "acme.jira.board")?.title == "Board")
        #expect(drawn("zeta.board.cards") == "zeta.board.page")
        // A web panel is the panel host's to draw. A shell with nothing to read panel files with
        // keeps the placeholder.
        #expect(registry.thirdPartyPage(for: "acme.jira.web")?.kind == .panel)
        #expect(registry.pages(for: "acme.jira.web").map(\.id) == ["acme.jira.web"])
        #expect(drawn("acme.jira.web") == nil)
        #expect(registry.thirdPartyNote(for: "acme.jira.web") == "Jira contributes this place as a web panel. This window has nothing to read the panel’s files with.")
        var withPanels = shell
        withPanels.pluginPages?.panels = WebPanelService(files: { _, _ in WebPanelFixture.source() }, command: { _, _ in WebPanelFixture.command })
        #expect(registry.page(for: ShellPagesTests.context("acme.jira.web", shell: withPanels)).id == "acme.jira.web")
        // No such page, a page outside the namespace, and another plugin's page.
        for place in ["acme.jira.none", "acme.jira.theirs", "acme.jira.stolen"] {
            #expect(registry.thirdPartyPage(for: place) == nil && drawn(place) == nil, "\(place)")
            #expect(registry.thirdPartyNote(for: place)?.hasPrefix("Jira contributes this place, but its manifest names no page") == true)
        }
        // A window that can't draw plugin pages keeps the placeholder for the page too.
        var bare = shell
        bare.pluginPages = nil
        #expect(registry.page(for: ShellPagesTests.context("acme.jira.board", shell: bare)).id == nil)
        #expect(registry.thirdPartyNote(for: "acme.jira.board")?.hasPrefix("Jira contributes this place.") == true)
    }

    // MARK: System places and keys

    @Test func noThirdPartyTakesASystemPlaceOrAKey() {
        // Plugins whose IDs are the system places' own prefixes, naming places that are not
        // listed now: Problems (no plugin is refused), the MQTT panel (not installed), a project.
        let taken = [PluginPlace.problems, PluginPlace.mqtt, PluginPlace.installed, HarnessPlace.signIn, LiveShell.people,
                     LiveShell.workspaces]
        var entries: [ContractContribution] = []
        for place in taken {
            let owner = String(place.split(separator: ".")[0])
            entries.append(Self.entry(owner, "pages", Self.page("\(owner).page")))
            entries.append(Self.entry(owner, "nav.places", Self.place(place, page: "\(owner).page")))
        }
        entries.append(Self.entry("plugins", "nav.places", Self.place("plugins.own", page: "plugins.page")))
        let registry = Self.registry(entries)
        let baseline = ShellContributionsTests.live(), navigation = ShellContributionsTests.live(registry)
        let shell = Self.shell(registry)

        #expect(registry.thirdPartyPlaces == ["plugins.own"])
        #expect(Self.pluginSections(navigation).map(\.placeIDs) == [["plugins.own"]])
        for place in taken {
            #expect(registry.isSystemPlace(place), "\(place)")
            #expect(registry.thirdPartyOwner(of: place) == nil && registry.thirdPartyPage(for: place) == nil, "\(place)")
            #expect(registry.thirdPartyNote(for: place) == nil, "\(place)")
            #expect(navigation.place(place) == baseline.place(place), "\(place)")
            #expect(registry.pages(for: place).map(\.id) == ContributionRegistry.system.pages(for: place).map(\.id), "\(place)")
            #expect(registry.page(for: ShellPagesTests.context(place, shell: shell)).id?.hasPrefix("commander.") == true, "\(place)")
        }
        for place in [LiveShell.wall, LiveShell.newRun, LiveShell.openFolder, LiveShell.needsYou, LiveShell.settings, LiveShell.hosts,
                      "project:relay", "team:srv-studio/core"] {
            #expect(registry.isSystemPlace(place), "\(place)")
        }
        #expect(!registry.isSystemPlace("plugins.own") && !registry.isSystemPlace("example.pages.place"))

        // The rail, its numbers and the window's commands are the system's own.
        #expect(navigation.modes.map(\.id) == baseline.modes.map(\.id))
        #expect(ShellContributionsTests.shortcuts(navigation) == ShellContributionsTests.shortcuts(baseline))
        #expect(navigation.modeItems.allSatisfy { !$0.id.hasPrefix("plugins.own") })
        #expect(registry.commands == ContributionRegistry.system.commands)
        // A third-party place sits in the Plugins mode and nowhere else.
        for mode in navigation.modes where mode.id != PluginPlace.mode {
            #expect(mode == baseline.modes.first { $0.id == mode.id })
        }
    }

    // MARK: Offline

    @Test func withTheServiceDownThePageSaysSoOrKeepsWhatWasRead() throws {
        let target = PluginPageFixture.target
        // Nothing read: the page says the service isn't running, under the place's own title.
        let unread = PluginPlacePage.context(feed: PluginPageFixture.unread(), target: target, isOffline: true)
        guard case .unavailable(let why) = unread.link else { Issue.record("no offline note"); return }
        #expect(why == "The Agent Commander service isn’t running, so Plant Monitor can’t show this page. Agent Commander keeps trying.")
        #expect(unread.title == "Line 1" && unread.tree == nil)
        // A page that was read stays, marked as what the plugin last sent.
        let read = PluginPlacePage.context(feed: PluginPageFixture.feed(), target: target, isOffline: true)
        #expect(read.link == .stale && read.tree != nil)
        // Online, the context is the feed's own.
        #expect(PluginPlacePage.context(feed: PluginPageFixture.feed(), target: target, isOffline: false).link == .live)
        #expect(PluginPlacePage.context(feed: PluginPageFixture.unread(), target: target, isOffline: false).link == .connecting)
        // The plugin's name follows the registry, also before the feed has it.
        let renamed = PluginPlaceTarget(place: target.place, plugin: target.plugin, pluginName: "Plant", page: target.page,
                                        title: target.title, kind: .declarative)
        #expect(PluginPlacePage.context(feed: PluginPageFixture.feed(), target: renamed, isOffline: false).pluginName == "Plant")

        // The registry, offline: the row keeps its place with the figure, and its page is still the renderer's.
        var registry = Self.registry([
            Self.entry(target.plugin, "pages", Self.page(target.page, title: "Line 1")),
            Self.entry(target.plugin, "nav.places", Self.place(target.place, page: target.page, title: "Line 1"))
        ], names: [target.plugin: target.pluginName])
        registry.thirdPartyIsOffline = true
        let navigation = ShellContributionsTests.live(registry, place: target.place)
        let row = try #require(navigation.place(target.place))
        #expect(row.figure == ContributionRegistry.offlineFigure && row.spoken == "Line 1, Offline" && !row.isDisabled)
        #expect(registry.page(for: ShellPagesTests.context(target.place, shell: Self.shell(registry))).id == target.page)
        #expect(registry.thirdPartyPage(for: target.place) == target)
    }

    // MARK: The feed

    @Test func oneFeedIsHeldForThePageThatShows() {
        var made: [String] = []
        let feeds = PluginPageFeeds { target in
            made.append(target.page)
            return PluginPageFeed(fixture: nil, pluginName: target.pluginName, link: .connecting)
        }
        let line = PluginPageFixture.target
        let renamed = PluginPlaceTarget(place: line.place, plugin: line.plugin, pluginName: "Plant", page: line.page,
                                        title: line.title, kind: .declarative)
        let other = PluginPlaceTarget(place: "acme.jira.board", plugin: "acme.jira", pluginName: "Jira", page: "acme.jira.board",
                                      title: "Board", kind: .declarative)
        let first = feeds.feed(for: line)
        // Drawn again, and under the plugin's new name: the same feed, with what it has read.
        #expect(feeds.feed(for: line) === first && feeds.feed(for: renamed) === first)
        #expect(made == [line.page])
        // Another place replaces it, and coming back reads again.
        #expect(feeds.feed(for: other) !== first)
        #expect(feeds.feed(for: line) !== first)
        #expect(made == [line.page, other.page, line.page])
    }

    @Test func thePageFollowsItsFeedWhileItShows() async throws {
        let reads = Counter()
        let api = PluginPageAPI(read: { reads.add(); return PluginPageFixture.view },
                                events: { AsyncThrowingStream { _ in } },
                                command: { _, _ in .null })
        let feeds = PluginPageFeeds(api: { plugin, page in
            #expect(plugin == PluginPageFixture.plugin && page == PluginPageFixture.page)
            return api
        })
        let feed = feeds.feed(for: PluginPageFixture.target)
        #expect(feed.view == nil && feed.plugin == PluginPageFixture.plugin && feed.pluginName == PluginPageFixture.pluginName)

        // Nothing is read until the page is on screen.
        try await Task.sleep(for: .milliseconds(50))
        #expect(reads.count == 0)
        let view = PluginPlacePage(target: PluginPageFixture.target, crumbs: ["Plugins", "Plant Monitor", "Line 1"], feed: feed)
            .environment(\.theme, .console)
            .frame(height: 900)
        let host = NSHostingView(rootView: view)
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: 1200, height: 900), styleMask: [.borderless],
                              backing: .buffered, defer: false)
        window.contentView = host
        window.orderBack(nil)
        defer { window.orderOut(nil) }
        for _ in 0..<200 where feed.view == nil {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(feed.view == PluginPageFixture.view && feed.link == .live && reads.count == 1)
    }

    final class Counter: @unchecked Sendable {
        private let lock = NSLock()
        private var value = 0
        var count: Int { lock.withLock { value } }
        func add() { lock.withLock { value += 1 } }
    }

    // MARK: Every layout

    static func liveRegistry(offline: Bool = false) -> ContributionRegistry {
        let target = PluginPageFixture.target
        var registry = registry([
            entry(target.plugin, "pages", page(target.page, title: "Line 1")),
            .init(owner: target.plugin, ownerVersion: "0.3.0", point: "nav.places", system: false,
                  value: .object(["id": .string(target.place), "title": .string("Line 1"), "page": .string(target.page),
                                  "mark": .object(["symbol": .string("waveform.path.ecg")])]))
        ], names: [target.plugin: target.pluginName])
        registry.thirdPartyIsOffline = offline
        return registry
    }

    @Test func everyTemplateListsThePlace() async throws {
        for offline in [false, true] {
            let navigation = ShellContributionsTests.live(Self.liveRegistry(offline: offline), place: PluginPageFixture.place)
            let spoken = offline ? "Line 1, Offline" : "Line 1"
            // The list sidebars draw one group per plugin.
            let pluginGroups = navigation.groups.filter { $0.title == "Plant Monitor" }
            #expect(pluginGroups.map(\.placeIDs) == [[PluginPageFixture.place]])
            for template in NavigationTemplate.allCases {
                let nodes = try await LayoutContributionsTests.labels(NavigationLayout(template: template), navigation: navigation)
                #expect(nodes.contains { $0.label == spoken }, "\(template.rawValue), offline \(offline)")
                #expect(nodes.contains { $0.label.contains("Plant Monitor") }, "\(template.rawValue) names the plugin")
            }
        }
    }

    // MARK: Pictures

    @Test(.enabled(if: pluginPlaceRenderDirectory != nil)) func drawsThePlaceInEveryLayout() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginPlaceRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        // The live window's own path: the registry's navigation, the layout's template, the page router.
        func window(_ template: NavigationTemplate, offline: Bool, feed: PluginPageFeed) -> some View {
            let registry = Self.liveRegistry(offline: offline)
            let navigation = ShellContributionsTests.live(registry, place: PluginPageFixture.place)
            var shell = Self.shell(registry) { _ in feed }
            shell.chrome = .drawn
            let page = registry.page(for: ShellPagesTests.context(PluginPageFixture.place, shell: shell)).view
            return ShellTemplate(chrome: .drawn) {
                ShellLayoutNavigation(navigation: navigation, keys: .window, showsList: true,
                                      brand: ShellBrand(connection: offline ? .offline("") : .online), act: { _ in })
            } toolbarLeading: {
                ShellToolbarTitle(crumbs: navigation.crumbs)
            } toolbarTrailing: {
                EmptyView()
            } canvas: {
                page
            }
            .environment(\.navigationLayout, NavigationLayout(template: template))
        }
        func shell(_ scenario: DesignPreviewScenario) -> some View {
            ShellPreviewPage(store: PreviewStore(scenario: scenario), state: ShellPreviewState(scenario: scenario), chrome: .drawn)
        }
        let size = CGSize(width: 1600, height: 1000)
        // A list sidebar lists every place of every mode: tall enough to show the plugin's group at its end.
        let tall = CGSize(width: 1600, height: 1500)
        for id in ThemeID.builtIn {
            let theme = Theme.named(id)
            for template in NavigationTemplate.allCases {
                try await ShellRenderTests.write(window(template, offline: false, feed: PluginPageFixture.feed()),
                                                 "plugin-place-\(template.rawValue)", theme: theme, to: folder,
                                                 size: template == .modeRail ? size : tall)
            }
            try await ShellRenderTests.write(window(.modeRail, offline: true, feed: PluginPageFixture.unread()),
                                             "plugin-place-offline", theme: theme, to: folder, size: size)
            try await ShellRenderTests.write(window(.modeRail, offline: true, feed: PluginPageFixture.feed()),
                                             "plugin-place-offline-last-sent", theme: theme, to: folder, size: size)
            try await ShellRenderTests.write(shell(.pluginsPageOffline), "plugins-page-offline", theme: theme, to: folder, size: size)
            #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent(ShellRenderTests.fileName("plugin-place-offline", theme)).path))
        }
        try await ShellRenderTests.write(window(.groupedSidebar, offline: true, feed: PluginPageFixture.unread()),
                                         "plugin-place-offline-grouped", theme: .console, to: folder, size: tall)
        try await ShellRenderTests.write(window(.modeRail, offline: false, feed: PluginPageFixture.feed()),
                                         "fit-1280-plugin-place", theme: .console, to: folder, size: NetworkFitTests.window)
    }
}
