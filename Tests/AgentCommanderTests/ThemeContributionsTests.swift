import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Themes as contributions (plugin platform, item 2.3):
//   1. Black glass, Console and Quiet are contributions of the Appearance system plugin. The
//      first two have the tokens they had as enum cases.
//   2. A token file reads into a Theme: design/system/tokens.json gives the built-in themes, and
//      the plugin-api theme fixture gives black glass under its own ID and title. The roles the
//      token contract does not carry yet (`color.tertiary`, `space.statusDot`, the `shell` group
//      and the frame's three `style` forms) are derived.
//   3. A third-party theme without tokens, missing a role, outside its plugin's namespace or
//      under a taken ID is left out.
//   4. A frame adds a theme and the next removes it. The cached theme is there with the service
//      stopped.
//   5. A choice whose theme is gone draws Console and is kept, so the theme is back with its plugin.
//   6. Preferences lists whatever is registered.

@MainActor @Suite struct ThemeContributionsTests {
    static let paper = ThemeID(rawValue: "acme.paper")

    static func json(_ path: String) throws -> ContractJSON {
        try JSONDecoder().decode(ContractJSON.self, from: Data(contentsOf: ThemeTests.root.appendingPathComponent(path)))
    }

    /// plugin-api/examples/theme/valid/with-tokens.json: the theme `acme.paper`, titled Paper.
    static func fixture(_ name: String = "valid/with-tokens") throws -> ContractJSON {
        try json("plugin-api/examples/theme/\(name).json")
    }

    static func entry(_ value: ContractJSON, owner: String = "acme") -> ContractContribution {
        ContributionMirrorTests.entry(owner, ContributionRegistry.themesPoint, value)
    }

    static func snapshot(_ values: [ContractJSON], owner: String = "acme") -> ContractContributionSnapshot {
        ContributionMirrorTests.snapshot(values.map { entry($0, owner: owner) })
    }

    static func changing(_ value: ContractJSON, _ path: [String], to new: ContractJSON) -> ContractJSON {
        guard case .object(var fields) = value, let key = path.first else { return new }
        fields[key] = changing(fields[key] ?? .object([:]), Array(path.dropFirst()), to: new)
        return .object(fields)
    }

    static func themes(_ values: [ContractJSON], owner: String = "acme") -> [ThemeContribution] {
        let mirror = ContributionMirror()
        mirror.apply(snapshot(values, owner: owner))
        return Array(mirror.themes.options.dropFirst(ThemeCatalog.system.options.count))
    }

    // MARK: System themes

    /// The main-window frame `Theme.init(id:name:tokens:)` derives for a theme with these roles.
    static func contractShell(_ theme: Theme) -> Theme.Shell {
        .contract(floats: theme.material.window == .glass, well: theme.color.well, hair: theme.color.hair,
                  foreground: theme.color.foreground, secondary: theme.color.secondary,
                  clear: theme.color.window.opacity(0), selectedFill: theme.surface.selectedFill,
                  selectedEdge: theme.surface.selectedEdge, softInk: theme.surface.softInk,
                  controlRadius: theme.radius.control, selectedMarker: theme.line.selectedMarker,
                  sectionGap: theme.space.sectionGap, heading: theme.type.heading, label: theme.type.label)
    }

    /// What the token contract cannot say yet, as `Theme.init(id:name:tokens:)` derives it: the
    /// tertiary ink, the status dot, and the main-window frame with its three forms.
    static func throughTheContract(_ theme: Theme) -> [String: String] {
        var tokens = ThemeTests.tokens(of: theme)
        tokens["color.tertiary"] = tokens["color.secondary"]
        tokens["space.statusDot"] = ThemeTests.number(Theme.contractStatusDot)
        var staged: [String: String] = [:]
        ThemeTests.flatten(contractShell(theme), path: "shell", into: &staged)
        ThemeTests.flatten(Theme.Page.contract(of: theme), path: "page", into: &staged)
        ThemeTests.flatten(Theme.Style(buttonShape: theme.style.buttonShape, statusMark: theme.style.statusMark,
                                       switchShape: theme.style.switchShape), path: "style", into: &staged)
        return tokens.merging(staged) { $1 }
    }

    /// Console and Black glass hold the frame a token file without one is given, so the frame of
    /// a third-party theme, and theirs, is what it was before the `shell` roles existed.
    @Test func theEarlierThemesHoldTheContractFrame() {
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(theme.shell == Self.contractShell(theme), "\(theme.name)")
            #expect(theme.style.readoutForm == .cells && theme.style.tabForm == .cells && theme.style.crumbCase == .asGiven)
        }
        // The values the frame was drawn with: the well and a rule, the selection roles, the
        // heading and label type, and the 32 pt cell.
        let console = Theme.console.shell
        #expect(console.navigationFill == Theme.console.color.well && console.navigationRule == 1 && console.canvasRadius == 0)
        #expect(console.rowSelectedFill == Theme.console.surface.selectedFill && console.rowMarker == Theme.console.line.selectedMarker)
        #expect(console.railCell == ShellLayout.railCell && console.railCellRadius == Theme.console.radius.control)
        #expect(console.groupRule == 1 && console.groupType == Theme.console.type.heading)
        #expect(console.countType == Theme.console.type.label && console.countFill == Theme.console.color.hair)
        #expect(console.crumbType == Theme.console.type.label && console.crumbInk == Theme.console.surface.softInk)
        let glass = Theme.blackGlass.shell
        #expect(glass.canvasRadius == Radius.canvas && glass.groupRule == 0)
        #expect(glass.groupGap == Theme.blackGlass.space.sectionGap - Space.s)
        #expect(glass.rowMarker == 0 && glass.rowSelectedEdge == Theme.blackGlass.surface.selectedEdge)
        // Quiet is the one theme that names its own frame.
        #expect(Theme.quiet.shell != Self.contractShell(.quiet))
    }

    @Test func theBuiltInThemesAreContributionsOfTheAppearancePlugin() throws {
        let plugin = try #require(SystemPlugins.all.first { $0.id == "commander.appearance" })
        #expect(plugin.themes.map(\.theme) == [.blackGlass, .console, .quiet])
        #expect(plugin.themes.map(\.detail) == ["Glass navigation, rounded cards and soft depth.",
                                                "Hairline grids, square corners and monospaced data.",
                                                "A lifted reading surface, soft corners and sentence-case type."])
        #expect(SystemPlugins.all.filter { !$0.themes.isEmpty }.map(\.id) == ["commander.appearance"])
        // The catalog offers them as they are, and the stored IDs are the ones the enum had.
        #expect(ThemeCatalog.system.options == plugin.themes)
        #expect(ThemeID.builtIn.map(\.rawValue) == ["blackGlass", "console", "quiet"])
        #expect(ThemeCatalog.system.theme(for: .blackGlass) == .blackGlass)
        #expect(ThemeCatalog.system.theme(for: .console) == .console)
        // Quiet is opt-in: it draws when chosen, and nothing draws it otherwise.
        #expect(ThemeCatalog.system.theme(for: .quiet) == .quiet)
        #expect(ThemeCatalog.system.theme(for: ThemeChoice.id(for: nil)) == .console)
        #expect(ThemeCatalog.system.theme(for: ThemeID(rawValue: "acme.gone")) == .console)
        // The plugin adds no place: the navigation is what it was without it.
        let without = ContributionRegistry(system: SystemPlugins.all.filter { $0.id != "commander.appearance" })
        #expect(ShellContributionsTests.live(.system) == ShellContributionsTests.live(without))
    }

    // MARK: Token files

    @Test(arguments: ThemeID.builtIn) func theDesignTokenFileReadsAsTheBuiltInTheme(_ id: ThemeID) throws {
        let themes = try Self.json("design/system/tokens.json")
        guard case .object(let file) = themes, case .object(let entries)? = file["themes"], let entry = entries[id.rawValue] else {
            Issue.record("design/system/tokens.json has no theme \(id.rawValue)")
            return
        }
        // A theme entry holds exactly the contract's roles, so it reads as a plugin's file does:
        // every role the built-in theme has, with the staged ones derived.
        let tokens = try JSONDecoder().decode(ContractThemeTokens.self, from: JSONEncoder().encode(entry))
        let theme = try #require(Theme(id: id, name: tokens.name, tokens: tokens))
        #expect(theme.id == id)
        #expect(ThemeTests.tokens(of: theme) == Self.throughTheContract(.named(id)))
    }

    @Test func thePluginFixtureReadsAsBlackGlassUnderItsOwnIDAndTitle() throws {
        let offered = Self.themes([try Self.fixture()])
        #expect(offered.map(\.id) == [Self.paper])
        let theme = try #require(offered.first?.theme)
        #expect(theme.name == "Paper")
        // Without a plugin name the theme is described by its plugin's ID.
        #expect(offered.first?.detail == "From the acme plugin.")
        var expected = Self.throughTheContract(.blackGlass)
        expected["name"] = "Paper"
        #expect(ThemeTests.tokens(of: theme) == expected)
        // The roles its file cannot name: its own secondary ink, and the dot drawn before the role.
        #expect(theme.color.tertiary == theme.color.secondary)
        #expect(theme.space.statusDot == 6)
        // Nor the main-window frame: it is Black glass's own, with cells and the crumb as given.
        #expect(theme.shell == Theme.blackGlass.shell)
        #expect(theme.style.readoutForm == .cells && theme.style.tabForm == .cells && theme.style.crumbCase == .asGiven)
    }

    @Test func aThemeThatCannotBeDrawnIsLeftOut() throws {
        let good = try Self.fixture()
        #expect(Self.themes([try Self.fixture("valid/minimal")]).isEmpty, "no tokens")
        #expect(Self.themes([try Self.fixture("invalid/tokens-missing-role")]).isEmpty, "a missing role")
        #expect(Self.themes([good], owner: "other").isEmpty, "outside its plugin's namespace")
        #expect(Self.themes([Self.changing(good, ["id"], to: .string("console"))]).isEmpty, "a system theme's ID")
        // The same ID twice: the first is kept. A sound theme beside a broken one still shows.
        #expect(Self.themes([good, Self.changing(good, ["title"], to: .string("Again"))]).map(\.theme.name) == ["Paper"])
        let second = Self.changing(good, ["id"], to: .string("acme.ink"))
        #expect(Self.themes([try Self.fixture("valid/minimal"), second]).map(\.id.rawValue) == ["acme.ink"])

        let refused: [(path: [String], value: ContractJSON)] = [
            (["tokens", "color", "focus"], .string("#12345")),
            (["tokens", "color", "focus"], .string("focus")),
            (["tokens", "surface", "panelEdge"], .string("nosuchrole")),
            (["tokens", "surface", "panelEdge"], .string("hair@0.5")),
            (["tokens", "surface", "panelEdge"], .string("#FFFFFF@1.5")),
            (["tokens", "type", "body"], .string("title2")),
            (["tokens", "type", "body"], .object(["face": .string("serif"), "size": .number(13), "weight": .string("regular")])),
            (["tokens", "surface", "panelFill"], .object(["axis": .string("vertical"), "stops": .array([.string("#000000")])])),
            (["tokens", "space", "rowHeight"], .number(-1)),
        ]
        for change in refused {
            #expect(Self.themes([Self.changing(good, change.path, to: change.value)]).isEmpty,
                    "\(change.path.joined(separator: ".")) = \(change.value)")
        }
    }

    @Test func rolesAliasesAndGradientsResolve() throws {
        var value = try Self.fixture()
        value = Self.changing(value, ["tokens", "surface", "panelEdge"], to: .string("focus@0.5"))
        value = Self.changing(value, ["tokens", "pageType", "meta"], to: .string("sub"))
        value = Self.changing(value, ["tokens", "wall", "headingType"], to: .string("heading"))
        let gradient = ContractJSON.object(["axis": .string("vertical"), "stops": .array([.string("#102030"), .string("well")])])
        value = Self.changing(value, ["tokens", "surface", "controlFill"], to: gradient)
        value = Self.changing(value, ["tokens", "surface", "fieldFill"], to: gradient)
        let theme = try #require(Self.themes([value]).first?.theme)
        #expect(theme.surface.panelEdge == Theme.blackGlass.color.focus.opacity(0.5))
        #expect(theme.pageType.meta == Theme.blackGlass.type.sub)
        #expect(theme.wall.headingType == Theme.blackGlass.type.heading)
        #expect(theme.surface.controlFill == ThemeFill(axis: .vertical, stops: [ThemeColor(hex: 0x102030), Theme.blackGlass.color.well]))
        // A role the app draws flat takes a gradient's first stop.
        #expect(theme.surface.fieldFill == ThemeColor(hex: 0x102030))
    }

    // MARK: The mirror

    @Test func aFrameAddsAThemeAfterTheSystemThemesAndTheNextRemovesIt() throws {
        let mirror = ContributionMirror()
        #expect(mirror.themes == .system)
        mirror.use(names: ["acme": "Acme Paper"])
        mirror.apply(Self.snapshot([try Self.fixture()]))
        #expect(mirror.themes.options.map(\.id) == [.blackGlass, .console, .quiet, Self.paper])
        #expect(mirror.themes.options.last?.detail == "From the Acme Paper plugin.")
        #expect(mirror.themes.theme(for: Self.paper).id == Self.paper)
        // The built-in themes are the same values with a third party registered.
        #expect(mirror.themes.theme(for: .blackGlass) == .blackGlass)
        #expect(mirror.themes.theme(for: .console) == .console)
        #expect(mirror.themes.theme(for: .quiet) == .quiet)

        // A new token file under the same ID replaces the theme at once.
        let recoloured = Self.changing(try Self.fixture(), ["tokens", "color", "focus"], to: .string("#FF8800"))
        mirror.apply(Self.snapshot([recoloured]))
        #expect(mirror.themes.theme(for: Self.paper).color.focus == ThemeColor(hex: 0xFF8800))

        mirror.apply(ContributionMirrorTests.snapshot([]))
        #expect(mirror.themes == .system)
    }

    @Test func aChoiceWhoseThemeIsGoneDrawsConsoleAndReturnsWithItsPlugin() throws {
        let suite = "theme-contribution-tests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let mirror = ContributionMirror()
        let frame = Self.snapshot([try Self.fixture()])
        mirror.apply(frame)
        ThemeChoice.select(Self.paper, in: defaults)
        #expect(mirror.themes.theme(for: ThemeChoice.stored(in: defaults)).id == Self.paper)

        // The plugin is disabled or removed: Console is drawn and the choice stays stored.
        mirror.apply(ContributionMirrorTests.snapshot([]))
        let choice = ThemeChoice.stored(in: defaults)
        #expect(mirror.themes.theme(for: choice) == .console)
        #expect(defaults.string(forKey: ThemeChoice.key) == "acme.paper")
        #expect(ThemeOffer(options: mirror.themes.options, choice: choice).choiceIsMissing)

        // The plugin is back: so is the theme, with nothing chosen again.
        mirror.apply(frame)
        #expect(mirror.themes.theme(for: ThemeChoice.stored(in: defaults)).id == Self.paper)
        #expect(!ThemeOffer(options: mirror.themes.options, choice: choice).choiceIsMissing)
    }

    @Test func theCachedThemeDrawsWithTheServiceStopped() throws {
        let cache = ContributionMirrorTests.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        let first = ContributionMirror(cache: cache)
        first.use(names: ["acme": "Acme Paper"])
        first.apply(Self.snapshot([try Self.fixture()]))

        // A new launch that never connects: the theme is there before any frame.
        let second = ContributionMirror(cache: cache)
        #expect(second.link == .connecting)
        #expect(second.themes == first.themes)
        #expect(second.themes.theme(for: Self.paper).id == Self.paper)
        second.markOffline()
        #expect(second.themes.theme(for: Self.paper).id == Self.paper)

        // Without a cache the system themes still draw.
        let bare = ContributionMirror()
        bare.markOffline()
        #expect(bare.themes == .system)
        #expect(bare.themes.theme(for: Self.paper) == .console)
        // Quiet is compiled in, so it is one of them.
        #expect(bare.themes.theme(for: .quiet) == .quiet)
    }

    // MARK: Preferences

    @Test func preferencesListsWhateverIsRegistered() async throws {
        let mirror = ContributionMirror()
        mirror.use(names: ["acme": "Acme Paper"])
        mirror.apply(Self.snapshot([try Self.fixture()]))
        let chosen = Self.paper
        let page = PreferencesPage(projectName: "Relay", retention: "", retentionOptions: [], showsSystemAppearance: false,
                                   presentation: .drawer, choosePresentation: { _ in }, showsRecording: false)
            .frame(height: 700)
            .environment(\.theme, mirror.themes.theme(for: chosen))
            .environment(\.themeOffer, ThemeOffer(options: mirror.themes.options, choice: chosen))
        let nodes = try await MultiplayerAX.nodes(of: page, width: 1100)
        let cards = nodes.filter { $0.label.hasSuffix("plugin.") || $0.label.contains(" theme. ") }
        #expect(cards.map(\.label) == ["Black glass theme. Glass navigation, rounded cards and soft depth.",
                                       "Console theme. Hairline grids, square corners and monospaced data.",
                                       "Quiet theme. A lifted reading surface, soft corners and sentence-case type.",
                                       "Paper theme. From the Acme Paper plugin."])
        #expect(cards.map(\.selected) == [false, false, false, true])
    }
}
