import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Layouts as contributions (plugin platform, item 2.4):
//   1. The three host templates are contributions of the Appearance system plugin, the mode rail
//      first, and the mode rail is the layout until the person chooses.
//   2. A third-party layout names a host template and a density. One with a template file,
//      outside its plugin's namespace or under a taken ID is left out. The example plugin's
//      entries are read as they are written.
//   3. A frame adds a layout and the next removes it. The cached layout is there with the service
//      stopped.
//   4. A choice whose layout is gone draws the mode rail and is kept.
//   5. The live navigation is one value for every template: a list sidebar lists every place of
//      the rail, the pinned inbox counts once, and each mode's number sits on its first place.
//   6. Preferences lists whatever is registered, and every template draws the same places.

@MainActor @Suite struct LayoutContributionsTests {
    static let compact = LayoutID(rawValue: "example.harbor.compact")

    static func layout(_ id: String, title: String = "Harbor compact", template: String? = "mode-rail",
                       density: String = "compact", file: String? = nil) -> ContractJSON {
        var fields: [String: ContractJSON] = ["id": .string(id), "title": .string(title), "density": .string(density)]
        if let template { fields["template"] = .string(template) }
        if let file { fields["template_file"] = .string(file) }
        return .object(fields)
    }

    static func snapshot(_ values: [ContractJSON], owner: String = "example.harbor") -> ContractContributionSnapshot {
        ContributionMirrorTests.snapshot(values.map { ContributionMirrorTests.entry(owner, ContributionRegistry.layoutsPoint, $0) })
    }

    static func layouts(_ values: [ContractJSON], owner: String = "example.harbor") -> [LayoutContribution] {
        let mirror = ContributionMirror()
        mirror.apply(snapshot(values, owner: owner))
        return Array(mirror.layouts.options.dropFirst(LayoutCatalog.system.options.count))
    }

    // MARK: System layouts

    @Test func theHostTemplatesAreContributionsOfTheAppearancePlugin() throws {
        let plugin = try #require(SystemPlugins.all.first { $0.id == "commander.appearance" })
        #expect(plugin.layouts.map(\.id) == [.modeRail, .groupedSidebar, .needsYouFirst])
        #expect(plugin.layouts.map(\.layout.template) == [.modeRail, .groupedSidebar, .needsYouFirst])
        #expect(plugin.layouts.allSatisfy { $0.layout.density == .comfortable })
        #expect(plugin.layouts.map(\.title) == ["Mode rail", "Grouped sidebar", "Needs you first"])
        #expect(SystemPlugins.all.filter { !$0.layouts.isEmpty }.map(\.id) == ["commander.appearance"])
        #expect(LayoutCatalog.system.options == plugin.layouts)
        // Every template of the contract has a system layout, under the contract's own name.
        #expect(Set(ContractLayoutTemplate.allCases.map(\.rawValue)) == Set(NavigationTemplate.allCases.map(\.rawValue)))
        #expect(Set(ContractLayoutDensity.allCases.map(\.rawValue)) == Set(LayoutDensity.allCases.map(\.rawValue)))
    }

    @Test func theModeRailIsTheLayoutUntilThePersonChooses() throws {
        let suite = "layout-contribution-tests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        #expect(LayoutChoice.stored(in: defaults) == .modeRail)
        #expect(LayoutChoice.id(for: "") == .modeRail)
        #expect(LayoutCatalog.system.layout(for: LayoutChoice.stored(in: defaults)) == NavigationLayout())
        #expect(NavigationLayout() == NavigationLayout(template: .modeRail, density: .comfortable))
        // The comfortable sizes are the ones the rail was drawn at.
        #expect(LayoutDensity.comfortable.rowTrim == 0 && LayoutDensity.comfortable.rowGap == 2)
        #expect(LayoutDensity.comfortable.railGap == Space.s - 2)
        #expect(LayoutDensity.comfortable.groupTrim == 0)
        // The rail's cell is the theme's. Console and Black glass keep 32 pt, and compact holds
        // any theme's cell to 28 pt. Quiet's cell is 28 pt at both densities.
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(LayoutDensity.comfortable.railCell(in: theme) == ShellLayout.railCell)
            #expect(LayoutDensity.compact.railCell(in: theme) == 28)
        }
        #expect(ShellLayout.railCell == 32)
        #expect(LayoutDensity.comfortable.railCell(in: .quiet) == 28 && LayoutDensity.compact.railCell(in: .quiet) == 28)

        LayoutChoice.select(.needsYouFirst, in: defaults)
        #expect(LayoutCatalog.system.layout(for: LayoutChoice.stored(in: defaults)).template == .needsYouFirst)
    }

    // MARK: Third-party layouts

    @Test func aThirdPartyLayoutNamesAHostTemplateAndADensity() {
        let mirror = ContributionMirror()
        mirror.use(names: ["example.harbor": "Harbor appearance"])
        mirror.apply(Self.snapshot([Self.layout("example.harbor.compact"),
                                    Self.layout("example.harbor.inbox", title: "Harbor inbox", template: "needs-you-first",
                                                density: "comfortable")]))
        let added = Array(mirror.layouts.options.dropFirst(3))
        #expect(added.map(\.id.rawValue) == ["example.harbor.compact", "example.harbor.inbox"])
        #expect(added.map(\.layout) == [NavigationLayout(template: .modeRail, density: .compact),
                                        NavigationLayout(template: .needsYouFirst, density: .comfortable)])
        #expect(added.map(\.detail) == ["Mode rail, compact. From the Harbor appearance plugin.",
                                        "Needs you first. From the Harbor appearance plugin."])
        #expect(mirror.layouts.layout(for: Self.compact) == NavigationLayout(template: .modeRail, density: .compact))
    }

    @Test func aLayoutThatCannotBeDrawnIsLeftOut() {
        #expect(Self.layouts([Self.layout("example.harbor.compact")]).count == 1)
        #expect(Self.layouts([Self.layout("example.harbor.own", template: nil, file: "layouts/own.json")]).isEmpty,
                "a declarative template waits for item 3.6")
        #expect(Self.layouts([Self.layout("example.harbor.both", file: "layouts/own.json")]).isEmpty)
        #expect(Self.layouts([Self.layout("example.harbor.x", template: "top-bar")]).isEmpty, "an unknown template")
        #expect(Self.layouts([Self.layout("example.harbor.x", density: "dense")]).isEmpty, "an unknown density")
        #expect(Self.layouts([Self.layout("example.harbor.compact")], owner: "other").isEmpty, "outside its plugin's namespace")
        #expect(Self.layouts([Self.layout("example.harborx.compact")]).isEmpty, "a longer plugin ID is another plugin")
        #expect(Self.layouts([Self.layout("commander.mode-rail")], owner: "commander").isEmpty, "a system layout's ID is taken")
        // The first of two entries under one ID stays.
        let twice = Self.layouts([Self.layout("example.harbor.compact"),
                                  Self.layout("example.harbor.compact", template: "grouped-sidebar")])
        #expect(twice.map(\.layout.template) == [.modeRail])
        // An ID may be the plugin's own, as the service allows at install.
        #expect(Self.layouts([Self.layout("example.harbor")]).map(\.id.rawValue) == ["example.harbor"])
        #expect(ContributionRegistry.owns("example.harbor", "example.harbor"))
        #expect(!ContributionRegistry.owns("example.harbor", "example.harbors"))
    }

    @Test func theExamplePluginsThemeAndLayoutAreBothOffered() throws {
        let folder = ThemeTests.root.appendingPathComponent("examples/plugins/harbor")
        let manifest = try JSONDecoder().decode(ContractManifestV2.self, from: Data(contentsOf: folder.appendingPathComponent("plugin.json")))
        func json(_ value: some Encodable) throws -> ContractJSON {
            try JSONDecoder().decode(ContractJSON.self, from: JSONEncoder().encode(value))
        }
        var entries = try (manifest.contributes?.layouts ?? []).map {
            ContributionMirrorTests.entry(manifest.id, ContributionRegistry.layoutsPoint, try json($0))
        }
        // The service sends a theme with its token file's contents.
        for theme in manifest.contributes?.themes ?? [] {
            guard case .object(var fields) = try json(theme) else { continue }
            fields["tokens"] = try JSONDecoder().decode(ContractJSON.self, from: Data(contentsOf: folder.appendingPathComponent(theme.file)))
            entries.append(ContributionMirrorTests.entry(manifest.id, ContributionRegistry.themesPoint, .object(fields)))
        }
        let mirror = ContributionMirror()
        mirror.use(names: [manifest.id: manifest.name])
        mirror.apply(ContributionMirrorTests.snapshot(entries))
        #expect(mirror.layouts.options.last == LayoutContribution(
            id: Self.compact, title: "Harbor compact", layout: NavigationLayout(template: .modeRail, density: .compact),
            detail: "Mode rail, compact. From the Harbor appearance plugin."))
        // The theme's ID is the plugin's own ID.
        #expect(mirror.themes.options.last?.id.rawValue == "example.harbor")
        #expect(mirror.themes.options.last?.theme.name == "Harbor")
    }

    // MARK: The mirror

    @Test func aFrameAddsALayoutAndTheNextRemovesIt() {
        let mirror = ContributionMirror()
        #expect(mirror.layouts == .system)
        mirror.apply(Self.snapshot([Self.layout("example.harbor.compact")]))
        #expect(mirror.layouts.holds(Self.compact))
        mirror.apply(Self.snapshot([Self.layout("example.harbor.compact", template: "grouped-sidebar")]))
        #expect(mirror.layouts.layout(for: Self.compact).template == .groupedSidebar)
        mirror.apply(ContributionMirrorTests.snapshot([]))
        #expect(mirror.layouts == .system)
    }

    @Test func aChoiceWhoseLayoutIsGoneDrawsTheModeRailAndReturnsWithItsPlugin() throws {
        let suite = "layout-contribution-tests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let mirror = ContributionMirror()
        let frame = Self.snapshot([Self.layout("example.harbor.compact", template: "needs-you-first")])
        mirror.apply(frame)
        LayoutChoice.select(Self.compact, in: defaults)
        #expect(mirror.layouts.layout(for: LayoutChoice.stored(in: defaults)) == NavigationLayout(template: .needsYouFirst, density: .compact))

        mirror.apply(ContributionMirrorTests.snapshot([]))
        let choice = LayoutChoice.stored(in: defaults)
        #expect(mirror.layouts.layout(for: choice) == NavigationLayout())
        #expect(defaults.string(forKey: LayoutChoice.key) == "example.harbor.compact")
        let offer = LayoutOffer(options: mirror.layouts.options, choice: choice)
        #expect(offer.choiceIsMissing && offer.current == .modeRail)

        mirror.apply(frame)
        #expect(mirror.layouts.layout(for: LayoutChoice.stored(in: defaults)).template == .needsYouFirst)
        #expect(!LayoutOffer(options: mirror.layouts.options, choice: choice).choiceIsMissing)
    }

    @Test func theCachedLayoutDrawsWithTheServiceStopped() {
        let cache = ContributionMirrorTests.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        let first = ContributionMirror(cache: cache)
        first.use(names: ["example.harbor": "Harbor appearance"])
        first.apply(Self.snapshot([Self.layout("example.harbor.compact")]))

        let second = ContributionMirror(cache: cache)
        #expect(second.link == .connecting)
        #expect(second.layouts == first.layouts)
        second.markOffline()
        #expect(second.layouts.layout(for: Self.compact).density == .compact)

        // Without a cache every host template still draws.
        let bare = ContributionMirror()
        bare.markOffline()
        #expect(bare.layouts == .system)
        #expect(bare.layouts.layout(for: .groupedSidebar).template == .groupedSidebar)
    }

    // MARK: The live navigation in a list sidebar

    @Test func aListSidebarListsEveryPlaceOfTheRail() {
        let navigation = ShellLiveTests.navigation()
        #expect(navigation.listIsComplete)
        let grouped = navigation.sections(pinningInbox: false, folding: false)
        // One group per section of every mode but Settings, in the rail's order.
        #expect(grouped.map(\.group.id) == navigation.modes.filter { !$0.isTrailing }.flatMap(\.sections).map(\.id))
        #expect(grouped.prefix(4).map(\.group.title) == ["Workspace", "Projects", "Network", "People"])
        #expect(grouped.allSatisfy { !$0.group.isCollapsible && !$0.isCollapsed })
        #expect(navigation.footerItems.map(\.place.id) == [LiveShell.settings])
        let listed = grouped.flatMap(\.items).map(\.id) + navigation.footerItems.map(\.id)
        #expect(listed == navigation.modeItems.flatMap(\.mode.placeIDs), "the same places in the same order as the rail")
        #expect(Set(listed) == Set(navigation.places.map(\.id)))
        // Detail places are rows too: a list sidebar has no context list to hold them.
        #expect(listed.contains("network.audit") && navigation.place("network.audit")?.isDetail == true)
        // The rail itself is as it was.
        #expect(navigation.modes.flatMap(\.sections).allSatisfy { !$0.isCollapsible })
    }

    @Test func eachModesNumberSitsOnItsFirstPlace() {
        let navigation = ShellLiveTests.navigation()
        let numbered = (navigation.sections(pinningInbox: false, folding: false).flatMap(\.items) + navigation.footerItems)
            .filter { $0.shortcut != nil }
        #expect(numbered.map(\.place.id) == [LiveShell.needsYou, LiveShell.servers, LiveShell.people, "team:srv-studio/ws-1",
                                             HarnessPlace.installed, PluginPlace.installed, ChatPlace.inbox, LiveShell.settings])
        #expect(numbered.map(\.shortcut) == [1, 2, 3, 4, 5, 6, 7, 8])
        // The same place the mode's key opens.
        for item in navigation.modeItems {
            var next = navigation
            // From another mode: a mode's key changes nothing in the mode itself.
            next.selection = item.mode.id == "agents" ? LiveShell.settings : LiveShell.wall
            next.apply(.selectMode(item.mode.id))
            #expect(navigation.modeKeys[next.selection] == item.shortcut)
        }
        // The window binds the keys, and the row says which.
        #expect(ShellRowKeys.window.binds == false)
        #expect(ShellRowKeys.window.help("Servers", 2) == "Servers (⌥⌘2)")
        #expect(ShellRowKeys().help("Runs", 2) == "Runs (⌘2)")
        #expect(ShellRowKeys().help("Runs", nil) == nil)
    }

    @Test func thePinnedInboxCountsEachRequestOnce() throws {
        let navigation = ShellLiveTests.navigation(place: LiveShell.approvals)
        let inbox = try #require(navigation.inboxItem)
        #expect(inbox.place.id == LiveShell.needsYou && inbox.place.count == 6 && inbox.shortcut == 1)
        // Approvals has its own row, so that row is the selected one.
        #expect(!inbox.isSelected)
        let pinned = navigation.sections(pinningInbox: true)
        let rows = pinned.flatMap(\.items)
        #expect(!rows.contains { $0.id == LiveShell.needsYou })
        let approvals = try #require(rows.first { $0.id == LiveShell.approvals })
        #expect(approvals.isSelected && approvals.place.count == 2 && !approvals.place.isHot, "counted by the inbox above")
        #expect(navigation.place(LiveShell.approvals)?.isHot == true, "hot on the rail, as before")
        // Without the pinned inbox the row stays hot.
        #expect(navigation.sections(pinningInbox: false).flatMap(\.items).first { $0.id == LiveShell.approvals }?.place.isHot == true)
        // Every place but the inbox's own is still a row.
        #expect(Set(rows.map(\.id) + navigation.footerItems.map(\.id) + [LiveShell.needsYou]) == Set(navigation.places.map(\.id)))
    }

    @Test func everyGroupButTheFirstFolds() throws {
        var navigation = ShellLiveTests.navigation()
        #expect(navigation.groups.map(\.isCollapsible) == [false] + Array(repeating: true, count: navigation.groups.count - 1))
        navigation.apply(.toggleGroup("workspace"))
        #expect(navigation.collapsed.isEmpty)
        navigation.apply(.toggleGroup("network"))
        let network = try #require(navigation.sections(pinningInbox: true).first { $0.id == "network" })
        #expect(network.isCollapsed)
        #expect(network.hotCount == 0, "the folded group's approvals are counted by the inbox")
        #expect(navigation.sections(pinningInbox: false).first { $0.id == "network" }?.hotCount == 2)
        // The grouped sidebar doesn't fold.
        #expect(navigation.sections(pinningInbox: false, folding: false).allSatisfy { !$0.isCollapsed })
        // Choosing a place inside opens the group.
        navigation.apply(.select(LiveShell.servers))
        #expect(navigation.collapsed.isEmpty)
    }

    @Test func theSampleListIsAsItWas() {
        let sample = ShellSample.navigation(inbox: ShellSample.inbox, attention: 2, selection: "network.approvals")
        #expect(!sample.listIsComplete)
        #expect(sample.inboxItem?.isSelected == true && sample.inboxItem?.shortcut == 1)
        let rows = sample.sections(pinningInbox: true).flatMap(\.items)
        #expect(!rows.contains { $0.place.isDetail })
        #expect(rows.prefix(3).map(\.shortcut) == [2, 3, 4])
        #expect(sample.footerItems.allSatisfy { $0.shortcut == nil })
    }

    // MARK: The service's state and the profile

    @Test func theHeadingSaysTheServicesStateInTheToolbarsWords() {
        #expect(ShellBrand() == ShellBrand(connection: .online))
        #expect(ShellBrand(connection: .online).state == "Local service" && ShellBrand(connection: .online).tone == .working)
        #expect(ShellBrand(connection: .online, host: "lab-01").state == "lab-01 online")
        #expect(ShellBrand(connection: .connecting).state == "Connecting…" && ShellBrand(connection: .connecting).tone == .neutral)
        #expect(ShellBrand(connection: .offline("refused")).state == "Service offline")
        #expect(ShellBrand(connection: .offline("refused"), host: "lab-01").state == "lab-01 offline")
        #expect(ShellBrand(connection: .offline("refused")).tone == .failure)
    }

    @Test func thePresenceSitsInTheSidebarOnlyWhileItShowsThePerson() {
        let signedIn = ShellLiveTests.navigation()
        let first = NavigationLayout(template: .needsYouFirst)
        #expect(ShellLayoutNavigation.holdsProfile(first, signedIn))
        #expect(!ShellLayoutNavigation.holdsProfile(first, signedIn, showsList: false), "the toolbar takes it back")
        #expect(!ShellLayoutNavigation.holdsProfile(NavigationLayout(template: .groupedSidebar), signedIn))
        #expect(!ShellLayoutNavigation.holdsProfile(NavigationLayout(), signedIn))
        // Signed out there is no name to show, so the toolbar keeps the presence menu.
        let signedOut = ShellLiveTests.navigation(network: ShellNetwork())
        #expect(signedOut.profile != nil && ShellNeedsYouSidebar.profile(in: signedOut) == nil)
        #expect(!ShellLayoutNavigation.holdsProfile(first, signedOut))
    }

    // MARK: What is drawn

    static func labels(_ layout: NavigationLayout, navigation: CommanderNavigation, showsList: Bool = true) async throws -> [MultiplayerAXNode] {
        let view = ShellLayoutNavigation(navigation: navigation, keys: .window, showsList: showsList, act: { _ in })
            .frame(height: 1400)
            .environment(\.theme, .console)
            .environment(\.navigationLayout, layout)
        return try await MultiplayerAX.nodes(of: view, width: 320)
    }

    @Test func everyTemplateDrawsTheSamePlaces() async throws {
        let navigation = ShellLiveTests.navigation()
        let spoken = Set(navigation.places.map(\.spoken))
        let rail = try await Self.labels(NavigationLayout(), navigation: navigation)
        #expect(rail.contains { $0.label == "Agents, 6 waiting" } && rail.contains { $0.label == "Needs you, 6 waiting" })
        #expect(!rail.contains { $0.label == "Servers, 1 of 2" }, "the rail lists the chosen mode only")

        for template in [NavigationTemplate.groupedSidebar, .needsYouFirst] {
            for density in LayoutDensity.allCases {
                let nodes = try await Self.labels(NavigationLayout(template: template, density: density), navigation: navigation)
                let labels = Set(nodes.map(\.label))
                #expect(spoken.subtracting(labels).isEmpty, "\(template.rawValue) \(density.rawValue) leaves out \(spoken.subtracting(labels))")
                #expect(labels.contains("Commander") || nodes.contains { $0.label.contains("Local service") })
                #expect(nodes.contains { $0.label == "ryan, your presence" } == (template == .needsYouFirst))
            }
        }
        // Put away, a list sidebar draws nothing and the rail keeps its cells.
        let away = try await Self.labels(NavigationLayout(template: .groupedSidebar), navigation: navigation, showsList: false)
        #expect(away.allSatisfy { $0.label.isEmpty && $0.value.isEmpty })
        #expect(try await Self.labels(NavigationLayout(), navigation: navigation, showsList: false).contains { $0.label == "Agents, 6 waiting" })
    }

    @Test func preferencesListsWhateverLayoutIsRegistered() async throws {
        let mirror = ContributionMirror()
        mirror.use(names: ["example.harbor": "Harbor appearance"])
        mirror.apply(Self.snapshot([Self.layout("example.harbor.compact")]))
        func cards(choice: LayoutID, layouts: LayoutCatalog) async throws -> [MultiplayerAXNode] {
            let page = PreferencesPage(projectName: "Relay", retention: "", retentionOptions: [], showsSystemAppearance: false,
                                       presentation: .drawer, choosePresentation: { _ in }, chooseLayout: { _ in }, showsRecording: false)
                .frame(height: 1100)
                .environment(\.theme, .console)
                .environment(\.layoutOffer, LayoutOffer(options: layouts.options, choice: choice))
            return try await MultiplayerAX.nodes(of: page, width: 1100)
        }
        let nodes = try await cards(choice: Self.compact, layouts: mirror.layouts)
        let offered = nodes.filter { $0.label.contains(" layout. ") }
        #expect(offered.map(\.label) == ["Mode rail layout. A rail of modes beside the chosen mode’s places.",
                                         "Grouped sidebar layout. Every place in one list, grouped as the modes group them.",
                                         "Needs you first layout. The inbox pinned on top, groups that fold, and your presence at the foot.",
                                         "Harbor compact layout. Mode rail, compact. From the Harbor appearance plugin."])
        #expect(offered.map(\.selected) == [false, false, false, true])
        #expect(!nodes.contains { $0.value.hasPrefix("The layout you chose isn’t installed") })

        // The plugin is gone: the mode rail is marked, and the page says why.
        let missing = try await cards(choice: Self.compact, layouts: .system)
        #expect(missing.filter { $0.label.contains(" layout. ") }.map(\.selected) == [true, false, false])
        #expect(missing.contains { $0.value.hasPrefix("The layout you chose isn’t installed now, so Commander shows the mode rail.") })

        // A page drawn where no window follows the choice offers none.
        let page = PreferencesPage(projectName: "Relay", retention: "", retentionOptions: [], showsSystemAppearance: false,
                                   presentation: .drawer, choosePresentation: { _ in }, showsRecording: false)
            .frame(height: 900).environment(\.theme, .console)
        #expect(try await MultiplayerAX.nodes(of: page, width: 1100).filter { $0.label.contains(" layout. ") }.isEmpty)
    }
}
