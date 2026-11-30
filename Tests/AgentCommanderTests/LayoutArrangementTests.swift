import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Declarative navigation templates (plugin platform, item 3.6):
//   1. An arrangement is built only when it follows the rules the service applies at install,
//      and every arrangement that can be built keeps a way to every mode and one place list.
//   2. A third-party layout with a template file is offered when the service sent its contents.
//      An entry the host can't draw is left out. The example plugin's template is read as written.
//   3. Each host template, written as an arrangement, draws the same elements in the same order
//      and emits the same navigation actions as the compiled template.
//   4. Whatever a template arranges, the window shows every mode, Needs you and Settings.
//   5. The presence leaves the toolbar only while the arrangement's profile part shows the person.

@MainActor @Suite struct LayoutArrangementTests {
    static let deck = LayoutID(rawValue: "example.harbor.deck")

    static func arrangement(_ columns: [[String]], folds: Bool? = nil, format: Int = 1) -> ContractJSON {
        var fields: [String: ContractJSON] = [
            "format": .number(Double(format)),
            "columns": .array(columns.map { .object(["parts": .array($0.map { .string($0) })]) })
        ]
        if let folds { fields["folds_groups"] = .bool(folds) }
        return .object(fields)
    }

    static func layout(_ id: String = "example.harbor.deck", title: String = "Harbor deck", density: String = "comfortable",
                       template: String? = nil, file: String? = "layouts/deck.json", arrangement: ContractJSON?) -> ContractJSON {
        guard case .object(var fields) = LayoutContributionsTests.layout(id, title: title, template: template, density: density, file: file) else {
            return .null
        }
        if let arrangement { fields["arrangement"] = arrangement }
        return .object(fields)
    }

    static let deckColumns = [["mode-rail"], ["inbox", "mode-title", "mode-places", "profile"]]

    // MARK: The rules

    @Test func anArrangementIsBuiltOnlyWhenItFollowsTheRules() throws {
        let rail = try #require(NavigationArrangement(columns: [[.modeRail], [.inbox, .modeTitle, .modePlaces, .profile]]))
        #expect(rail.rail == .leading && rail.places == .modePlaces)
        #expect(rail.head == [.inbox, .modeTitle] && rail.foot == [.profile])
        #expect(rail.columns == [[.modeRail], [.inbox, .modeTitle, .modePlaces, .profile]])
        #expect(NavigationArrangement(columns: [[.modePlaces], [.modeRail]])?.rail == .trailing)
        let list = try #require(NavigationArrangement(columns: [[.brand, .allPlaces]], foldsGroups: true))
        #expect(list.rail == NavigationArrangement.Rail.none && list.places == .allPlaces && list.foldsGroups && list.foot.isEmpty)
        #expect(NavigationArrangement(columns: [[.modeRail], [.allPlaces]]) != nil, "a rail beside every place")

        #expect(NavigationArrangement(columns: []) == nil)
        #expect(NavigationArrangement(columns: [[.modeRail]]) == nil, "a rail alone lists no place")
        #expect(NavigationArrangement(columns: [[.modeRail], [.brand, .profile]]) == nil, "no place list")
        #expect(NavigationArrangement(columns: [[.allPlaces], [.brand]]) == nil, "two list columns")
        #expect(NavigationArrangement(columns: [[.modeRail], [.modePlaces, .allPlaces]]) == nil, "both place lists")
        #expect(NavigationArrangement(columns: [[.modePlaces]]) == nil, "one mode with no rail")
        #expect(NavigationArrangement(columns: [[.modeTitle, .allPlaces]]) == nil, "a mode title with no rail")
        #expect(NavigationArrangement(columns: [[.modeRail, .allPlaces]]) == nil, "the rail shares a column")
        #expect(NavigationArrangement(columns: [[.modeRail], [.modeRail]]) == nil, "a part twice")
        #expect(NavigationArrangement(columns: [[.allPlaces, .brand, .brand]]) == nil)
        #expect(NavigationArrangement(columns: [[.modeRail], [.modePlaces], [.profile]]) == nil, "three columns")
        #expect(NavigationArrangement(columns: [[.modeRail], [.modePlaces]], foldsGroups: true) == nil, "folding one mode")
        // The contract's parts are the host's parts, under the same names.
        #expect(Set(ContractLayoutArrangementColumnsParts.allCases.map(\.rawValue)) == Set(NavigationPart.allCases.map(\.rawValue)))
    }

    /// Every way to give each part to the first column, the second or neither.
    static var everyArrangement: [NavigationArrangement] {
        var found: [NavigationArrangement] = []
        func assign(_ index: Int, _ first: [NavigationPart], _ second: [NavigationPart]) {
            guard index < NavigationPart.allCases.count else {
                if let built = NavigationArrangement(columns: [first, second].filter { !$0.isEmpty }) { found.append(built) }
                return
            }
            let part = NavigationPart.allCases[index]
            assign(index + 1, first, second)
            assign(index + 1, first + [part], second)
            assign(index + 1, first, second + [part])
        }
        assign(0, [], [])
        return found
    }

    @Test func noArrangementCanLeaveOutTheWayToAModeOrAPlace() {
        let all = Self.everyArrangement
        #expect(!all.isEmpty)
        for arrangement in all {
            #expect(arrangement.has(.modeRail) || arrangement.has(.allPlaces), "every mode: \(arrangement.columns)")
            #expect(arrangement.has(.modePlaces) != arrangement.has(.allPlaces), "one place list: \(arrangement.columns)")
            #expect(NavigationArrangement(columns: arrangement.columns, foldsGroups: arrangement.foldsGroups) == arrangement)
        }
    }

    // MARK: The registry

    @Test func aDeclarativeLayoutIsOfferedWhenTheServiceSentItsContents() throws {
        let mirror = ContributionMirror()
        mirror.use(names: ["example.harbor": "Harbor appearance"])
        mirror.apply(LayoutContributionsTests.snapshot([
            Self.layout(arrangement: Self.arrangement(Self.deckColumns)),
            Self.layout("example.harbor.list", title: "Harbor list", density: "compact",
                        arrangement: Self.arrangement([["brand", "all-places"]], folds: true))
        ]))
        let added = Array(mirror.layouts.options.dropFirst(3))
        #expect(added.map(\.id.rawValue) == ["example.harbor.deck", "example.harbor.list"])
        #expect(added.map(\.title) == ["Harbor deck", "Harbor list"])
        let deck = try #require(added.first?.layout.arrangement)
        #expect(deck == NavigationArrangement(columns: [[.modeRail], [.inbox, .modeTitle, .modePlaces, .profile]]))
        #expect(added[1].layout.density == .compact && added[1].layout.arrangement?.foldsGroups == true)
        #expect(added.map(\.detail) == [
            "A rail of modes beside the chosen mode’s places, with the inbox pinned and your presence in the sidebar. From the Harbor appearance plugin.",
            "Every place in one list, in groups that fold. Compact. From the Harbor appearance plugin."
        ])
        #expect(mirror.layouts.layout(for: Self.deck).arrangement == deck)
        // Gone with its plugin, the choice draws the mode rail.
        mirror.apply(ContributionMirrorTests.snapshot([]))
        #expect(mirror.layouts.layout(for: Self.deck) == NavigationLayout())
    }

    @Test func aDeclarativeLayoutTheHostCannotDrawIsLeftOut() {
        func offered(_ value: ContractJSON) -> Int { LayoutContributionsTests.layouts([value]).count }
        #expect(offered(Self.layout(arrangement: Self.arrangement(Self.deckColumns))) == 1)
        #expect(offered(Self.layout(arrangement: nil)) == 0, "a file whose contents the service did not send")
        #expect(offered(Self.layout(file: nil, arrangement: Self.arrangement(Self.deckColumns))) == 0, "contents with no file")
        #expect(offered(Self.layout(template: "mode-rail", arrangement: Self.arrangement(Self.deckColumns))) == 0, "both kinds")
        #expect(offered(Self.layout(template: "mode-rail", file: nil, arrangement: Self.arrangement(Self.deckColumns))) == 0)
        #expect(offered(Self.layout(arrangement: Self.arrangement([["mode-rail"]]))) == 0, "no place list")
        #expect(offered(Self.layout(arrangement: Self.arrangement([["mode-places"]]))) == 0, "one mode with no rail")
        #expect(offered(Self.layout(arrangement: Self.arrangement([["all-places", "ticker"]]))) == 0, "a part the host has not got")
        #expect(offered(Self.layout(arrangement: Self.arrangement([["all-places"]], format: 2))) == 0, "a later format")
        #expect(offered(Self.layout(arrangement: .object(["format": .number(1)]))) == 0)
        #expect(LayoutContributionsTests.layouts([Self.layout(arrangement: Self.arrangement(Self.deckColumns))], owner: "other").isEmpty)
    }

    /// The example's layouts as the service publishes them: a declarative entry carries its
    /// template file's contents.
    static func harborMirror() throws -> ContributionMirror {
        let folder = ThemeTests.root.appendingPathComponent("examples/plugins/harbor")
        let manifest = try JSONDecoder().decode(ContractManifestV2.self, from: Data(contentsOf: folder.appendingPathComponent("plugin.json")))
        var entries: [ContractContribution] = []
        for layout in manifest.contributes?.layouts ?? [] {
            guard case .object(var fields) = try JSONDecoder().decode(ContractJSON.self, from: JSONEncoder().encode(layout)) else { continue }
            if let file = layout.templateFile {
                fields["arrangement"] = try JSONDecoder().decode(ContractJSON.self, from: Data(contentsOf: folder.appendingPathComponent(file)))
            }
            entries.append(ContributionMirrorTests.entry(manifest.id, ContributionRegistry.layoutsPoint, .object(fields)))
        }
        let mirror = ContributionMirror()
        mirror.use(names: [manifest.id: manifest.name])
        mirror.apply(ContributionMirrorTests.snapshot(entries))
        return mirror
    }

    @Test func theExamplePluginsTemplateIsOffered() throws {
        let mirror = try Self.harborMirror()
        let option = try #require(mirror.layouts.options.last)
        #expect(option.id == Self.deck && option.title == "Harbor deck" && option.layout.density == .comfortable)
        #expect(option.layout.arrangement == NavigationArrangement(columns: [[.modeRail], [.inbox, .modeTitle, .modePlaces, .profile]]))
        #expect(mirror.layouts.options.map(\.id.rawValue).suffix(2) == ["example.harbor.compact", "example.harbor.deck"])
    }

    // MARK: What is drawn and what it emits

    /// What assistive apps are given for a layout's navigation, in order, and the actions its
    /// buttons emit when each is pressed in that order.
    static func walk(_ layout: NavigationLayout, navigation: CommanderNavigation, showsList: Bool = true)
        async throws -> (elements: [String], actions: [CommanderNavigationAction]) {
        let box = ActionBox()
        let view = ShellLayoutNavigation(navigation: navigation, keys: .window, showsList: showsList, act: { box.actions.append($0) })
            .frame(height: 1400)
            .environment(\.theme, .console)
            .environment(\.navigationLayout, layout)
        let nodes = try await MultiplayerAX.nodes(of: view, width: 320) { nodes in
            for node in nodes where node.role == NSAccessibility.Role.button.rawValue {
                let press = NSSelectorFromString("accessibilityPerformPress")
                if let object = node.object, object.responds(to: press) { _ = object.perform(press) }
            }
        }
        let elements = nodes.filter { !$0.label.isEmpty }.map { "\($0.role) \($0.label)\($0.selected ? " [selected]" : "")" }
        return (elements, box.actions)
    }

    final class ActionBox { var actions: [CommanderNavigationAction] = [] }

    @Test func aHostTemplateWrittenAsAnArrangementDrawsAndEmitsTheSame() async throws {
        for place in [LiveShell.wall, LiveShell.servers] {
            let navigation = ShellLiveTests.navigation(place: place)
            for template in NavigationTemplate.allCases {
                let host = try await Self.walk(NavigationLayout(template: template), navigation: navigation)
                let arranged = try await Self.walk(NavigationLayout(template: template, arrangement: template.arrangement), navigation: navigation)
                #expect(!host.elements.isEmpty && !host.actions.isEmpty, "\(template.rawValue) was not drawn or pressed")
                #expect(arranged.elements == host.elements, "\(template.rawValue) at \(place)")
                #expect(arranged.actions == host.actions, "\(template.rawValue) at \(place)")
            }
        }
        // Put away, both keep the rail or leave the window to the canvas.
        let navigation = ShellLiveTests.navigation()
        for template in NavigationTemplate.allCases {
            let host = try await Self.walk(NavigationLayout(template: template), navigation: navigation, showsList: false)
            let arranged = try await Self.walk(NavigationLayout(template: template, arrangement: template.arrangement),
                                               navigation: navigation, showsList: false)
            #expect(arranged.elements == host.elements && arranged.actions == host.actions, "\(template.rawValue), put away")
        }
    }

    @Test func theExampleTemplateDrawsTheRailsPlacesAndEmitsItsActions() async throws {
        let layout = try Self.harborMirror().layouts.layout(for: Self.deck)
        for place in [LiveShell.wall, LiveShell.servers] {
            let navigation = ShellLiveTests.navigation(place: place)
            let rail = try await Self.walk(NavigationLayout(), navigation: navigation)
            let deck = try await Self.walk(layout, navigation: navigation)
            // The same places: everything the mode rail shows, with the inbox pinned in every
            // mode and the person at the foot.
            let railLabels = Set(rail.elements), deckLabels = Set(deck.elements)
            #expect(railLabels.subtracting(deckLabels).isEmpty, "the deck leaves out \(railLabels.subtracting(deckLabels))")
            #expect(deckLabels.subtracting(railLabels).allSatisfy { $0.contains("Needs you") || $0.contains("your presence") || $0.contains("waiting for you") },
                    "the deck adds \(deckLabels.subtracting(railLabels))")
            #expect(deck.elements.contains { $0.contains("Needs you") })
            // The same actions: every mode and every place of the chosen mode.
            #expect(Set(rail.actions.map { "\($0)" }).subtracting(deck.actions.map { "\($0)" }).isEmpty)
            #expect(Set(deck.actions.map { "\($0)" }).subtracting(rail.actions.map { "\($0)" }).subtracting(["\(CommanderNavigationAction.select(LiveShell.needsYou))"]).isEmpty)
            #expect(deck.actions.filter { $0 == .select(LiveShell.needsYou) }.count == 1, "Needs you is drawn once")
        }
    }

    @Test func everyArrangementShowsEveryModeNeedsYouAndSettings() async throws {
        let navigation = ShellLiveTests.navigation()
        let trailing = navigation.modes.first { $0.isTrailing }
        let settingsMode = try #require(trailing)
        #expect(settingsMode.placeIDs.first == LiveShell.settings)
        let samples: [[[NavigationPart]]] = [
            [[.modeRail], [.modePlaces]],
            [[.modePlaces, .profile], [.modeRail]],
            [[.modeRail], [.profile, .inbox, .modePlaces, .modeTitle]],
            [[.modeRail], [.allPlaces]],
            [[.modeRail], [.brand, .inbox, .allPlaces]],
            [[.allPlaces]],
            [[.profile, .allPlaces, .inbox, .brand]]
        ]
        for columns in samples {
            let arrangement = try #require(NavigationArrangement(columns: columns), "\(columns)")
            let walked = try await Self.walk(NavigationLayout(arrangement: arrangement), navigation: navigation)
            // A way to every mode: its cell on the rail, or its first place in the list.
            for mode in navigation.modes {
                let first = try #require(mode.placeIDs.first)
                #expect(walked.actions.contains(.selectMode(mode.id)) || walked.actions.contains(.select(first)), "\(mode.id) in \(columns)")
            }
            #expect(walked.actions.contains(.select(LiveShell.needsYou)), "Needs you in \(columns)")
            #expect(walked.actions.contains(.selectMode(settingsMode.id)) || walked.actions.contains(.select(LiveShell.settings)),
                    "Settings in \(columns)")
            #expect(walked.elements.contains { $0.contains("Needs you") })
            #expect(walked.elements.contains { $0.contains("Settings") })
            // Put away, a rail stays and still reaches every mode.
            let away = try await Self.walk(NavigationLayout(arrangement: arrangement), navigation: navigation, showsList: false)
            if arrangement.has(.modeRail) {
                #expect(Set(navigation.modes.map { CommanderNavigationAction.selectMode($0.id) }.map { "\($0)" }) == Set(away.actions.map { "\($0)" }))
            } else {
                #expect(away.elements.isEmpty && away.actions.isEmpty)
            }
        }
    }

    @Test func thePresenceSitsInAnArrangementOnlyWhileItShowsThePerson() throws {
        let signedIn = ShellLiveTests.navigation()
        let withProfile = try #require(NavigationArrangement(columns: [[.modeRail], [.modePlaces, .profile]]))
        let deck = NavigationLayout(arrangement: withProfile)
        #expect(ShellLayoutNavigation.holdsProfile(deck, signedIn))
        #expect(!ShellLayoutNavigation.holdsProfile(deck, signedIn, showsList: false), "the toolbar takes it back")
        #expect(!ShellLayoutNavigation.holdsProfile(deck, ShellLiveTests.navigation(network: ShellNetwork())), "signed out")
        // Without the part the toolbar keeps the presence menu, whatever the nearest host template.
        let withoutProfile = try #require(NavigationArrangement(columns: [[.brand, .inbox, .allPlaces]]))
        let plain = NavigationLayout(template: .needsYouFirst, arrangement: withoutProfile)
        #expect(!ShellLayoutNavigation.holdsProfile(plain, signedIn))
    }

    @Test func aPinnedInboxLeavesTheModesList() {
        let navigation = ShellLiveTests.navigation()
        let plain = navigation.contextSections.flatMap(\.items).map(\.id)
        let pinned = navigation.contextSections(pinningInbox: true).flatMap(\.items).map(\.id)
        #expect(plain.contains(LiveShell.needsYou) && !pinned.contains(LiveShell.needsYou))
        #expect(pinned == plain.filter { $0 != LiveShell.needsYou })
        #expect(navigation.contextSections(pinningInbox: false) == navigation.contextSections)
    }
}
