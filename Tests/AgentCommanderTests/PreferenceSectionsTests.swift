import SwiftUI
import Testing
@testable import AgentCommander

// The preference sections point (ShellPreferences.swift): the Preferences page draws the
// sections system plugins contribute, in the registry's order, and names none of them.
//
// Nothing here opens a window on screen, touches the running app or writes preferences.

@MainActor @Suite struct PreferenceSectionsTests {

    /// A system plugin that only adds sections: nothing in SetupPages.swift knows it.
    struct TidePlugin: CommanderSystemPlugin {
        let id = "example.tide"
        let name = "Tide"

        var preferenceSections: [PreferenceSectionContribution] {
            [PreferenceSectionContribution("\(id).tides", order: 250) { _ in AnyView(Text("Tide tables")) },
             // No order: after every section that has one.
             PreferenceSectionContribution("\(id).moon") { context in
                 context.showsRecording ? AnyView(Text("Moon phase")) : nil
             },
             // Not under the plugin's ID, and a second claim of an ID: both are left out.
             PreferenceSectionContribution("other.section") { _ in AnyView(Text("Not Tide’s")) },
             PreferenceSectionContribution("\(id).tides") { _ in AnyView(Text("Taken twice")) }]
        }
    }

    static func context(showsRecording: Bool = true, chooseLayout: ((LayoutID) -> Void)? = { _ in }) -> PreferencesContext {
        PreferencesContext(projectName: "Relay", retention: "30 days", retentionOptions: ["7 days", "30 days"],
                           showsSystemAppearance: false, presentation: .drawer, choosePresentation: { _ in },
                           chooseLayout: chooseLayout, showsRecording: showsRecording)
    }

    @Test func theSystemPluginsContributeThePageTheWindowDrew() {
        #expect(ContributionRegistry.system.preferenceSections.map(\.id) == [
            "commander.appearance.system", "commander.appearance.theme", "commander.appearance.layout",
            "commander.settings.attention", "commander.settings.recording"
        ])
        // What each has to draw follows the page's context.
        func drawn(_ context: PreferencesContext) -> [String] {
            ContributionRegistry.system.preferenceSections.filter { $0.build(context) != nil }.map(\.id)
        }
        #expect(drawn(Self.context()) == ["commander.appearance.theme", "commander.appearance.layout",
                                          "commander.settings.attention", "commander.settings.recording"])
        #expect(drawn(Self.context(showsRecording: false, chooseLayout: nil)) == ["commander.appearance.theme",
                                                                                  "commander.settings.attention"])
        var system = Self.context()
        system.showsSystemAppearance = true
        #expect(drawn(system).first == "commander.appearance.system")
    }

    @Test func aSystemPluginAddsASectionThroughTheRegistryAlone() {
        let registry = ContributionRegistry(system: SystemPlugins.all + [TidePlugin()])
        #expect(registry.preferenceSections.map(\.id) == [
            "commander.appearance.system", "commander.appearance.theme", "example.tide.tides", "commander.appearance.layout",
            "commander.settings.attention", "commander.settings.recording", "example.tide.moon"
        ])
    }

    @Test func thePageDrawsAContributedSectionWhereItsOrderPutsIt() async throws {
        let registry = ContributionRegistry(system: SystemPlugins.all + [TidePlugin()])
        func texts(_ context: PreferencesContext) async throws -> [String] {
            let page = PreferencesPage(context: context, sections: registry.preferenceSections)
                .frame(height: 1600).environment(\.theme, .console)
            return try await MultiplayerAX.nodes(of: page, width: 1100).map { $0.label.isEmpty ? $0.value : $0.label }
        }
        let shown = try await texts(Self.context())
        let theme = try #require(shown.firstIndex(of: "Theme"))
        let tides = try #require(shown.firstIndex(of: "Tide tables"))
        let layout = try #require(shown.firstIndex(of: "Layout"))
        let moon = try #require(shown.firstIndex(of: "Moon phase"))
        let recording = try #require(shown.firstIndex(of: "Recording & retention"))
        #expect(theme < tides && tides < layout && layout < recording && recording < moon)
        #expect(!shown.contains("Not Tide’s") && !shown.contains("Taken twice"))
        // A section with nothing to draw is left out.
        #expect(!(try await texts(Self.context(showsRecording: false))).contains("Moon phase"))
    }
}
