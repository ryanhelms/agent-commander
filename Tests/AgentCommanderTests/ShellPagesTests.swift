import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Pages and commands on the contribution registry:
//   1. Every place of the live navigation resolves to the page the `if`/`else` chain gave it,
//      with and without the contexts a page needs.
//   2. A page that has nothing to draw passes the place on; a place without a page shows the
//      placeholder; a page ID is taken once, inside its plugin's namespace.
//   3. The window's commands and keys are the ones the system plugins register, and a command
//      or a key that is already taken is left out.

@MainActor @Suite struct ShellPagesTests {
    struct Plugin: CommanderSystemPlugin {
        let id: String
        var name = "Test"
        var pages: [PageContribution] = []
        var commands: [CockpitShortcut] = []
    }

    static let empty: @MainActor @Sendable (ShellPageContext) -> AnyView? = { _ in AnyView(EmptyView()) }

    /// A shell with every context a page reads, or with none of them.
    static func shell(full: Bool) -> ShellContext {
        let page: NetworkWindowSession.Page = { _, _ in AnyView(EmptyView()) }
        return ShellContext(sessions: .values(network: ShellLiveTests.network,
                                              networkPage: full ? page : nil, teamsPage: full ? page : nil,
                                              hosts: full ? CommanderHostsContext(entries: []) : nil,
                                              mqtt: full ? MQTTContext() : nil))
    }

    static func context(_ place: String, shell: ShellContext, showsProject: Bool = false) -> ShellPageContext {
        let page = { AnyView(EmptyView()) }
        let preferences = PreferencesContext(projectName: "", retention: "", retentionOptions: [], showsSystemAppearance: false,
                                             presentation: .drawer, choosePresentation: { _ in })
        var cockpit = CockpitPages()
        cockpit.register(AgentsSystemPlugin.wallPage, page)
        cockpit.register(AgentsSystemPlugin.projectPage) { showsProject ? page() : nil }
        cockpit.register(NeedsYouSystemPlugin.inboxPage, page)
        cockpit.register(SettingsSystemPlugin.preferencesPage) { AnyView(PreferencesPage(context: preferences)) }
        cockpit.register(PluginsSystemPlugin.pluginsPage, page)
        return ShellPageContext(place: place, crumbs: [], title: place, shell: shell, show: { _ in }, cockpit: cockpit)
    }

    /// Every place the live window can list: the sign-in and problem places, the MQTT panel,
    /// Hosts, Open folder, the projects, a workspace and the admin tool.
    static var navigation: CommanderNavigation {
        var harnesses = HarnessTally(), plugins = PluginTally(), network = ShellLiveTests.network
        harnesses.needsSignIn = 1
        plugins.problems = 1
        plugins.hasMQTT = true
        network.isAdmin = true
        var inputs = ShellNavigationState()
        inputs[HarnessesSystemPlugin.pluginID, as: HarnessTally.self] = harnesses
        inputs[PluginsSystemPlugin.pluginID, as: PluginTally.self] = plugins
        return LiveShell.navigation(runs: ShellLiveTests.runs, openRunPath: nil, composing: false, place: LiveShell.wall,
                                    needsYou: 2, network: network, showsHosts: true,
                                    canOpenFolder: true, inputs: inputs)
    }

    /// The page the `if`/`else` chain in `CockpitView.shellCanvas` gave a place, in its order.
    static func chain(_ place: String, shell: ShellContext, showsProject: Bool) -> String? {
        if showsProject, LiveShell.projectKey(of: place) != nil { return "commander.agents.project" }
        if LiveShell.showsWall(place) { return "commander.agents.wall" }
        if place == LiveShell.needsYou { return "commander.needs-you.inbox" }
        if place == ChatPlace.inbox { return "commander.inbox.chat" }
        if place == LiveShell.settings { return "commander.settings.preferences" }
        if place == LiveShell.hosts, shell.sessions.hosts != nil { return "commander.hosts.hosts" }
        if HarnessPlace.hasPage(place) { return "commander.harnesses.harnesses" }
        if place == PluginPlace.mqtt, shell.sessions.mqtt != nil { return "commander.plugins.mqtt" }
        if PluginPlace.hasPage(place) { return "commander.plugins.plugins" }
        if NetworkPlace.hasPage(place), shell.sessions.networkSession?.page != nil {
            // One branch drew every network place. People's page is now registered by People.
            return place == NetworkPlace.people ? "commander.people.people" : "commander.network.pages"
        }
        if TeamsPlace.hasPage(place), shell.sessions.session(TeamsWindowSession.self, for: TeamsSystemPlugin.pluginID) != nil {
            return "commander.teams.pages"
        }
        return nil
    }

    // MARK: Pages

    @Test func everyPlaceOpensThePageTheChainGaveIt() {
        let listed = Self.navigation.places.map(\.id)
        #expect(listed.count > 25, "the fixture lists every mode's places")
        for expected in [HarnessPlace.signIn, PluginPlace.problems, PluginPlace.mqtt, LiveShell.hosts, LiveShell.openFolder,
                         TeamsPlace.admin, LiveShell.people, ChatPlace.inbox] {
            #expect(listed.contains(expected), "\(expected) is listed")
        }
        // Places the window can be on without a row: a workspace that is gone, an unlisted
        // project, a third-party place, and nowhere.
        let places = listed + [LiveShell.newRun, "team:srv-studio/gone", "project:gone", "acme.jira.issues", "nowhere"]
        for full in [true, false] {
            let shell = Self.shell(full: full)
            for showsProject in [true, false] {
                for place in places {
                    let page = ContributionRegistry.system.page(for: Self.context(place, shell: shell, showsProject: showsProject))
                    #expect(page.id == Self.chain(place, shell: shell, showsProject: showsProject),
                            "\(place), full \(full), project \(showsProject), drew \(page.id ?? "the placeholder")")
                }
            }
        }
    }

    @Test func everyNavigationPlaceResolvesToAPage() {
        let shell = Self.shell(full: true)
        // Open folder is an action and never where the window is.
        for place in Self.navigation.places.map(\.id) where place != LiveShell.openFolder {
            #expect(ContributionRegistry.system.page(for: Self.context(place, shell: shell)).id != nil, "\(place) has no page")
            // No two plugins draw one place: the order the plugins register in decides nothing.
            let owners = Set(ContributionRegistry.system.pages(for: place).map { $0.id.split(separator: ".").prefix(2).joined(separator: ".") })
            #expect(owners.count == 1, "\(place) is drawn by \(owners.sorted())")
        }
        #expect(ContributionRegistry.system.pages(for: LiveShell.openFolder).isEmpty)
    }

    @Test func aPageWithNothingToDrawPassesThePlaceOn() {
        let bare = Self.shell(full: false), full = Self.shell(full: true), registry = ContributionRegistry.system
        // A project's row: its overview when the window shows it, else the wall of its run.
        #expect(registry.pages(for: "project:relay").map(\.id) == ["commander.agents.project", "commander.agents.wall"])
        #expect(registry.page(for: Self.context("project:relay", shell: bare, showsProject: true)).id == "commander.agents.project")
        #expect(registry.page(for: Self.context("project:relay", shell: bare)).id == "commander.agents.wall")
        // The MQTT panel without its bridge is the Plugins page.
        #expect(registry.pages(for: PluginPlace.mqtt).map(\.id) == ["commander.plugins.mqtt", "commander.plugins.plugins"])
        #expect(registry.page(for: Self.context(PluginPlace.mqtt, shell: full)).id == "commander.plugins.mqtt")
        #expect(registry.page(for: Self.context(PluginPlace.mqtt, shell: bare)).id == "commander.plugins.plugins")
        // Hosts and the network places without their context keep the placeholder.
        for place in [LiveShell.hosts, LiveShell.servers, LiveShell.people, LiveShell.workspaces] {
            #expect(registry.page(for: Self.context(place, shell: bare)).id == nil, "\(place)")
            #expect(registry.page(for: Self.context(place, shell: full)).id != nil, "\(place)")
        }
    }

    @Test func aPageIDIsTakenOnceInsideItsPluginsNamespace() {
        let ids = ContributionRegistry.system.pages.map(\.id)
        #expect(Set(ids).count == ids.count)
        #expect(ids.count == SystemPlugins.all.flatMap(\.pages).count, "no system page is left out")
        for plugin in SystemPlugins.all {
            #expect(plugin.pages.allSatisfy { $0.id.hasPrefix(plugin.id + ".") }, "\(plugin.id)")
            // Appearance contributes themes and draws no page of its own.
            #expect(!plugin.pages.isEmpty || !plugin.themes.isEmpty, "\(plugin.id) registers its page")
        }

        var registry = ContributionRegistry.system
        registry.register(Plugin(id: "commander.test", pages: [
            PageContribution("commander.agents.wall", places: ["test.taken"], build: Self.empty),
            PageContribution("elsewhere.page", places: ["test.outside"], build: Self.empty),
            PageContribution("commander.test.page", places: ["test.place", LiveShell.needsYou], build: Self.empty),
            PageContribution("commander.test.page", places: ["test.twice"], build: Self.empty)
        ]))
        let shell = Self.shell(full: true)
        #expect(registry.pages.map(\.id) == ids + ["commander.test.page"])
        #expect(registry.page(for: Self.context("test.place", shell: shell)).id == "commander.test.page")
        for place in ["test.taken", "test.outside", "test.twice"] {
            #expect(registry.page(for: Self.context(place, shell: shell)).id == nil, "\(place)")
        }
        // The plugin registered first keeps its place.
        #expect(registry.page(for: Self.context(LiveShell.needsYou, shell: shell)).id == "commander.needs-you.inbox")
    }

    // MARK: Commands

    @Test func theWindowsCommandsComeFromTheRegistry() {
        let registry = ContributionRegistry.system
        #expect(CockpitShortcuts.all == registry.commands)
        #expect(registry.commands.count == registry.contributedCommands.count, "no command is left out")
        #expect(registry.commandCollisions.isEmpty, "\(registry.commandCollisions)")
        #expect(Set(registry.commands.map(\.chord)).count == registry.commands.count)
        #expect(!registry.commands.map(\.chord).contains(CockpitShortcuts.searchChord))
        #expect(CockpitShortcuts.modes + CockpitShortcuts.actions == CockpitShortcuts.all)
        #expect(CockpitShortcuts.actions.map(\.command) == [.focusCoordinator, .zoomWorker, .returnToWall, .newRun, .nextRequest])

        // Each plugin names its own: its mode's key by its name, and its commands.
        func commands(_ id: String) -> [CockpitCommand] { SystemPlugins.all.first { $0.id == id }?.commands.map(\.command) ?? [] }
        #expect(commands("commander.agents") == [.mode(0), .focusCoordinator, .zoomWorker, .returnToWall, .newRun])
        #expect(commands("commander.needs-you") == [.nextRequest])
        #expect(commands("commander.hosts").isEmpty)
        for plugin in SystemPlugins.all {
            for key in plugin.commands where key.modeSlot != nil { #expect(key.title == plugin.name) }
        }

        // Without a plugin its commands are gone, and the others keep their keys.
        let without = ContributionRegistry(system: SystemPlugins.all.filter { !["commander.needs-you", "commander.network"].contains($0.id) })
        #expect(!without.commands.contains { $0.command == .nextRequest || $0.command == .mode(1) })
        #expect(without.commands == registry.commands.filter { $0.command != .nextRequest && $0.command != .mode(1) })
        // The plugins' registration order moves no key.
        #expect(ContributionRegistry(system: SystemPlugins.all.reversed()).commands.filter { $0.modeSlot != nil } == CockpitShortcuts.modes)
    }

    @Test func aTakenCommandOrKeyIsLeftOut() {
        var registry = ContributionRegistry.system
        registry.register(Plugin(id: "commander.test", commands: [
            // ⌘1 is the coordinator's, ⌘K is the window's search, and New run is already named.
            CockpitShortcut(.mode(9), "Taken key", "1", .command),
            CockpitShortcut(.mode(10), "Search", "k", .command),
            CockpitShortcut(.newRun, "New run again", "r", [.command, .control]),
            .mode(8, "Extra")
        ]))
        #expect(registry.commands.count == CockpitShortcuts.all.count + 1)
        #expect(registry.commands.filter { $0.modeSlot != nil } == CockpitShortcuts.modes + [.mode(8, "Extra")])
        #expect(registry.commands.filter { $0.modeSlot == nil } == CockpitShortcuts.actions)
        #expect(registry.commandCollisions == ["⌘1", "⌘K"])
        // The live table is untouched.
        #expect(CockpitShortcuts.collisions.isEmpty)
    }
}
