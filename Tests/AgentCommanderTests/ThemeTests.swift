import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// The theme layer's contract:
//   1. Every theme in ThemeTokens.swift holds exactly the values of design/system/tokens.json "themes".
//   2. The console theme's base roles are DESIGN.md section 2; the quiet theme's are its "Quiet theme".
//   3. The console, the terminal and the pretty view never read a Theme, nor a component that does.
//   4. The choice persists under `appearance.theme` and falls back to console.
//   5. Every ink reads at 4.5:1 or better on every surface of its theme (WCAG 2 contrast).
//   6. The shell roles added for quiet hold, in console and black glass, the values the shell drew before.

@Suite struct ThemeTests {
    static let root = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    // MARK: Swift side

    static func number(_ value: Double) -> String { String(format: "%g", value) }

    static func canonical(_ color: ThemeColor) -> String {
        String(format: "#%06X", color.hex) + (color.opacity == 1 ? "" : "@" + number(color.opacity))
    }

    static func canonical(_ fill: ThemeFill) -> String {
        fill.axis == .flat ? canonical(fill.stops[0]) : "\(fill.axis.rawValue): " + fill.stops.map { canonical($0) }.joined(separator: " > ")
    }

    static func canonical(_ font: ThemeFont) -> String {
        "\(font.face.rawValue) \(number(font.size)) \(font.weight.rawValue) tracking \(number(font.tracking))\(font.uppercase ? " upper" : "")"
    }

    /// Every leaf of a token value, keyed by its path.
    static func flatten(_ value: Any, path: String, into result: inout [String: String]) {
        switch value {
        case let color as ThemeColor: result[path] = canonical(color)
        case let fill as ThemeFill: result[path] = canonical(fill)
        case let font as ThemeFont: result[path] = canonical(font)
        case let text as String: result[path] = text
        case let number as CGFloat: result[path] = Self.number(number)
        case let number as Double: result[path] = Self.number(number)
        case let raw as any RawRepresentable: result[path] = "\(raw.rawValue)"
        default:
            for child in Mirror(reflecting: value).children {
                guard let label = child.label else { continue }
                flatten(child.value, path: path.isEmpty ? label : "\(path).\(label)", into: &result)
            }
        }
    }

    static func tokens(of theme: Theme) -> [String: String] {
        var result: [String: String] = [:]
        flatten(theme, path: "", into: &result)
        result["id"] = nil
        return result
    }

    // MARK: tokens.json side

    static func themesJSON() throws -> [String: Any] {
        let data = try Data(contentsOf: root.appendingPathComponent("design/system/tokens.json"))
        let file = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        return try #require(file["themes"] as? [String: Any])
    }

    struct TokenError: Error, CustomStringConvertible { let description: String }

    /// "#RRGGBB", "#RRGGBB@0.5", "role" or "role@0.5", resolved against the theme's colour roles.
    static func color(_ text: String, roles: [String: Any]) throws -> String? {
        let parts = text.split(separator: "@", maxSplits: 1).map(String.init)
        var base = parts[0]
        if !base.hasPrefix("#") {
            guard let role = roles[base] as? String else { return nil }
            guard role.hasPrefix("#"), !role.contains("@") || parts.count == 1 else {
                throw TokenError(description: "\(text): a role with its own opacity cannot take another")
            }
            if parts.count == 1 { return role.uppercased().replacingOccurrences(of: "@1", with: "") }
            base = String(role.split(separator: "@")[0])
        }
        let opacity = parts.count > 1 ? try #require(Double(parts[1])) : 1
        return base.uppercased() + (opacity == 1 ? "" : "@" + number(opacity))
    }

    static func font(_ entry: [String: Any]) throws -> String {
        let face = try #require(entry["face"] as? String)
        let size = try #require(entry["size"] as? Double)
        let weight = try #require(entry["weight"] as? String)
        let tracking = entry["tracking"] as? Double ?? 0
        return "\(face) \(number(size)) \(weight) tracking \(number(tracking))\(entry["case"] as? String == "upper" ? " upper" : "")"
    }

    static func flattenJSON(_ value: Any, path: String, theme: [String: Any], into result: inout [String: String]) throws {
        let roles = theme["color"] as? [String: Any] ?? [:]
        let type = theme["type"] as? [String: Any] ?? [:]
        if let entry = value as? [String: Any] {
            if entry["face"] != nil {
                result[path] = try font(entry)
            } else if let stops = entry["stops"] as? [String] {
                let axis = try #require(entry["axis"] as? String)
                result[path] = "\(axis): " + (try stops.map { try #require(try color($0, roles: roles)) }).joined(separator: " > ")
            } else {
                for (key, child) in entry {
                    try flattenJSON(child, path: path.isEmpty ? key : "\(path).\(key)", theme: theme, into: &result)
                }
            }
        } else if let text = value as? String {
            if path.hasPrefix("pageType."), let alias = type[text] as? [String: Any] {
                result[path] = try font(alias)
            } else if path != "name", !path.hasPrefix("style."), path != "material.window", path != "motion.curve",
                      let resolved = try color(text, roles: roles) {
                result[path] = resolved
            } else {
                result[path] = text
            }
        } else if let number = value as? Double {
            result[path] = Self.number(number)
        }
    }

    static func tokens(ofJSON theme: [String: Any]) throws -> [String: String] {
        var result: [String: String] = [:]
        try flattenJSON(theme, path: "", theme: theme, into: &result)
        result["source"] = nil
        return result
    }

    // MARK: Tests

    @Test(arguments: ThemeID.allCases) func themeMatchesTokensFile(_ id: ThemeID) throws {
        let expected = try Self.tokens(ofJSON: try #require(try Self.themesJSON()[id.rawValue] as? [String: Any]))
        let actual = Self.tokens(of: .named(id))
        #expect(Set(actual.keys) == Set(expected.keys),
                "roles differ: \(Set(actual.keys).symmetricDifference(expected.keys).sorted())")
        for (key, value) in expected.sorted(by: { $0.key < $1.key }) {
            #expect(actual[key] == value, "\(id.rawValue).\(key)")
        }
        #expect(actual.count > 80)
    }

    @Test func tokensFileNamesTheDefaultAndTheStorageKey() throws {
        let themes = try Self.themesJSON()
        #expect(themes["default"] as? String == ThemeChoice.fallback.rawValue)
        #expect(themes["default"] as? String == "console")
        #expect(themes["storageKey"] as? String == ThemeChoice.key)
        #expect(Set(ThemeID.allCases.map(\.rawValue)).isSubset(of: Set(themes.keys)))
    }

    @Test func everyThemeDefinesTheSameRoles() {
        #expect(ThemeID.allCases == [.blackGlass, .console, .quiet])
        let console = Set(Self.tokens(of: .console).keys)
        for id in ThemeID.allCases {
            #expect(Set(Self.tokens(of: .named(id)).keys) == console, "\(id.rawValue)")
            #expect(Theme.named(id).id == id)
            #expect(!id.detail.isEmpty)
        }
        #expect(console.contains("color.tertiary"))
        #expect(Theme.quiet.name == "Quiet")
    }

    /// DESIGN.md "Quiet theme", spelled out so a change to either file is noticed. `tertiary` is
    /// the measured value, not the proposed one: see `quietTertiaryIsLiftedUntilItReads`.
    @Test func quietThemeIsTheDesignDocument() {
        let tokens = Self.tokens(of: .quiet)
        let expected: [String: String] = [
            "color.window": "#16171B", "color.panel": "#1D1E23", "color.well": "#101114", "color.hair": "#FFFFFF@0.08",
            "color.foreground": "#ECEDF1", "color.secondary": "#A6A9B4", "color.tertiary": "#8C8F9A",
            "color.focus": "#B5D6FF", "color.working": "#A8E0C0", "color.attention": "#F1C587",
            "color.failure": "#EC9B92", "color.live": "#D67B6A",
            // Corners: 12 pt tile and panel, 7 pt control, 5 pt chip, 8 pt mode-rail cell.
            "radius.tile": "12", "radius.control": "7", "radius.chip": "5", "shell.railCellRadius": "8",
            // Type: system face for words, in sentence case; mono 12 for values.
            "pageType.pageTitle": "system 20 semibold tracking 0", "type.body": "system 13 regular tracking 0",
            "pageType.control": "system 13 medium tracking 0", "type.label": "system 12 medium tracking 0",
            "type.heading": "system 12 medium tracking 0", "type.mono": "mono 12 regular tracking 0",
            "type.data": "mono 12 regular tracking 0",
            // Status: a 7 pt dot plus the word in body type.
            "style.statusMark": "dot", "space.statusDot": "7", "type.state": "system 13 regular tracking 0",
            // Mode rail: 28 pt cells, a soft focus wash on the selected one, no borders.
            "shell.railCell": "28", "shell.railSelectedFill": "#B5D6FF@0.16", "shell.rowMarker": "0",
            // Sidebar: no rules between groups, group names in 12 pt tertiary, 28 pt rows, a wash on the selected row.
            "shell.groupRule": "0", "shell.groupType": "system 12 medium tracking 0", "shell.groupInk": "#8C8F9A",
            "space.rowIcon": "28", "shell.rowSelectedFill": "#FFFFFF@0.07", "shell.rowSelectedEdge": "#16171B@0",
            "shell.countType": "mono 12 regular tracking 0", "shell.navigationRule": "0",
            // Page header and tabs: a sentence-case crumb in tertiary, figures in a line, text tabs
            // on one hairline with 2 pt of focus under the selected one.
            "style.crumbCase": "sentence", "shell.crumbInk": "#8C8F9A", "style.readoutForm": "line",
            "style.tabForm": "underline", "line.selectedMarker": "2",
            // Spacing: page gutter 24. Scanned rows keep their height.
            "space.pageInset": "24", "space.rowHeight": "34",
            // The content surface is one step up from the window; durations are console's.
            "material.window": "opaque", "material.windowFill": "#16171B", "material.canvasFill": "#1D1E23",
            "shell.canvasRadius": "12",
            "motion.fast": "0.1", "motion.standard": "0.18", "motion.slow": "0.25", "motion.curve": "easeOut",
        ]
        for (key, value) in expected { #expect(tokens[key] == value, "quiet.\(key)") }
        // No word is set in capitals or tracked out.
        for (key, value) in tokens where key.hasPrefix("type.") || key.hasPrefix("pageType.") || key.hasSuffix("Type") {
            #expect(!value.hasSuffix("upper") && value.contains("tracking 0"), "quiet.\(key)")
        }
    }

    /// What the shell drew in console and black glass before it read `shell` roles. A change here
    /// changes those two themes.
    @Test func shellRolesKeepWhatConsoleAndBlackGlassDrew() {
        let console = Theme.console, glass = Theme.blackGlass
        for theme in [console, glass] {
            // A row and a rail cell were one shape with one selected fill; the cell had no fill of its own.
            #expect(theme.shell.railCell == 32)
            #expect(theme.shell.railCellRadius == theme.radius.control)
            #expect(theme.shell.railCellFill.opacity == 0)
            #expect(theme.shell.railSelectedFill == theme.surface.selectedFill)
            #expect(theme.shell.rowSelectedFill == theme.surface.selectedFill)
            #expect(theme.shell.rowMarker == theme.line.selectedMarker)
            // The rule between the rail and its list.
            #expect(theme.shell.navigationRule == 1)
            // Group names, counts and the crumb.
            #expect(theme.shell.groupType == theme.type.heading)
            #expect(theme.shell.groupInk == theme.color.secondary)
            #expect(theme.shell.countType == theme.type.label)
            #expect(theme.shell.countInk == theme.color.foreground)
            #expect(theme.shell.countFill == theme.color.hair)
            #expect(theme.shell.crumbType == theme.type.label)
            #expect(theme.shell.crumbInk == theme.surface.softInk)
            #expect(theme.space.statusDot == 6)
            #expect(theme.style.readoutForm == .cells)
            #expect(theme.style.tabForm == .cells)
            #expect(theme.style.crumbCase == .asGiven)
        }
        // Console is docked on the well, square, with ruled groups.
        #expect(console.shell.navigationFill == console.color.well)
        #expect(console.shell.canvasRadius == 0)
        #expect(console.shell.groupRule == 1)
        // Black glass floats, rounds the canvas as the cockpit does, outlines the selected row and
        // separates groups with the section gap less one step.
        #expect(glass.shell.canvasRadius == Radius.canvas)
        #expect(glass.shell.rowSelectedEdge == glass.surface.selectedEdge)
        #expect(glass.shell.groupRule == 0)
        #expect(glass.shell.groupGap == glass.space.sectionGap - Space.s)
    }

    // MARK: Contrast

    /// WCAG 2 relative luminance of an opaque sRGB colour.
    static func luminance(_ hex: UInt32) -> Double {
        func linear(_ shift: UInt32) -> Double {
            let channel = Double((hex >> shift) & 0xFF) / 255
            return channel <= 0.04045 ? channel / 12.92 : pow((channel + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * linear(16) + 0.7152 * linear(8) + 0.0722 * linear(0)
    }

    /// A colour with its opacity, laid over an opaque ground.
    static func composite(_ color: ThemeColor, over ground: UInt32) -> UInt32 {
        func mix(_ shift: UInt32) -> UInt32 {
            let top = Double((color.hex >> shift) & 0xFF), under = Double((ground >> shift) & 0xFF)
            return UInt32((top * color.opacity + under * (1 - color.opacity)).rounded()) << shift
        }
        return mix(16) | mix(8) | mix(0)
    }

    /// WCAG 2 contrast ratio of an ink on an opaque ground.
    static func contrast(_ ink: ThemeColor, on ground: UInt32) -> Double {
        let a = luminance(composite(ink, over: ground)), b = luminance(ground)
        return (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    static func inks(_ theme: Theme) -> [(name: String, ink: ThemeColor)] {
        let color = theme.color
        return [("foreground", color.foreground), ("secondary", color.secondary), ("tertiary", color.tertiary),
                ("live", color.live), ("focus", color.focus), ("working", color.working),
                ("attention", color.attention), ("failure", color.failure),
                ("strongSecondary", theme.contrast.strongSecondary)]
    }

    static func grounds(_ theme: Theme) -> [(name: String, hex: UInt32)] {
        [("window", theme.color.window.hex), ("panel", theme.color.panel.hex), ("well", theme.color.well.hex)]
    }

    /// Every ink that sets words reads at AA for normal text (4.5:1) on the window, the content
    /// surface and the well. The measured table is printed for the PR.
    @Test(arguments: ThemeID.allCases) func everyInkReadsOnEverySurface(_ id: ThemeID) {
        let theme = Theme.named(id)
        var table = "contrast \(id.rawValue):"
        for (name, ink) in Self.inks(theme) {
            table += "\n  \(name) \(Self.canonical(ink))"
            for ground in Self.grounds(theme) {
                let ratio = Self.contrast(ink, on: ground.hex)
                table += "  \(ground.name) " + String(format: "%.2f", ratio)
                #expect(ratio >= 4.5, "\(id.rawValue): \(name) on \(ground.name) is \(String(format: "%.2f", ratio)):1")
            }
        }
        print(table)
        // Ink on a filled action or a hot count.
        #expect(Self.contrast(theme.color.onAccent, on: theme.color.focus.hex) >= 4.5)
        #expect(Self.contrast(theme.color.onAccent, on: theme.color.attention.hex) >= 4.5)
        #expect(Self.contrast(theme.surface.highlightInk, on: Self.composite(theme.surface.highlightFill, over: theme.color.well.hex)) >= 4.5)
    }

    /// The proposed quiet tertiary, #7E818C, does not reach 4.5:1 on the content surface, so the
    /// theme holds the nearest step that does, there and on a selected row's wash.
    @Test func quietTertiaryIsLiftedUntilItReads() {
        let quiet = Theme.quiet
        let proposed = ThemeColor(hex: 0x7E818C)
        #expect(Self.contrast(proposed, on: quiet.color.panel.hex) < 4.5)
        #expect(Self.contrast(quiet.color.tertiary, on: quiet.color.panel.hex) >= 4.5)
        // It stays a step below secondary.
        #expect(Self.luminance(quiet.color.tertiary.hex) < Self.luminance(quiet.color.secondary.hex))
        // Console and black glass keep the proposed value, which reads on their darker grounds.
        #expect(Theme.console.color.tertiary == proposed)
        #expect(Theme.blackGlass.color.tertiary == proposed)
    }

    /// The quiet shell's washes: every ink drawn on a selected row, a rail cell or a hovered row.
    @Test func quietShellInksReadOnTheirWashes() {
        let quiet = Theme.quiet, color = quiet.color, shell = quiet.shell
        let navigation = shell.navigationFill.hex
        let row = Self.composite(shell.rowSelectedFill.stops[0], over: navigation)
        let cell = Self.composite(shell.railSelectedFill.stops[0], over: navigation)
        let rest = Self.composite(shell.railCellFill, over: navigation)
        let hover = Self.composite(quiet.surface.hitFill, over: navigation)
        var table = "contrast quiet shell:"
        for (name, ink, ground) in [("selected row title", color.foreground, row), ("selected row count", shell.countInk, row),
                                    ("row title", quiet.surface.softInk, navigation), ("hovered row title", quiet.surface.softInk, hover),
                                    ("row count", shell.countInk, navigation), ("group name", shell.groupInk, navigation),
                                    ("selected mode", color.foreground, cell), ("mode", color.secondary, rest),
                                    ("crumb", shell.crumbInk, color.panel.hex), ("tab", color.secondary, color.panel.hex),
                                    ("tab count", shell.countInk, color.panel.hex)] {
            let ratio = Self.contrast(ink, on: ground)
            table += "\n  \(name) " + String(format: "%.2f", ratio)
            #expect(ratio >= 4.5, "quiet: \(name) is \(String(format: "%.2f", ratio)):1")
        }
        print(table)
    }

    // MARK: Page crumb

    @Test func crumbIsSentenceCaseOnlyWhereTheThemeAsks() {
        #expect(PageCrumb.text("TEAMS / WORKSPACES / STUDIO", as: .asGiven) == "TEAMS / WORKSPACES / STUDIO")
        #expect(PageCrumb.text("TEAMS / WORKSPACES / STUDIO", as: .sentence) == "Teams › Workspaces › Studio")
        #expect(PageCrumb.text("WORKSPACE / NEEDS YOU", as: .sentence) == "Workspace › Needs you")
        #expect(PageCrumb.text("NETWORK / HAND-OFFS", as: .sentence) == "Network › Hand-offs")
        #expect(PageCrumb.text("PEOPLE", as: .sentence) == "People")
        // A part the page wrote with lower-case letters is a name, and is kept.
        #expect(PageCrumb.text("Relay / Project settings", as: .sentence) == "Relay › Project settings")
        #expect(PageCrumb.text("Smart views", as: .sentence) == "Smart views")
        // Short forms stay in capitals.
        #expect(PageCrumb.text("PLUGINS / MQTT", as: .sentence) == "Plugins › MQTT")
        #expect(PageCrumb.text("", as: .sentence) == "")
    }

    /// DESIGN.md section 2, spelled out so a change to either file is noticed.
    @Test func consoleThemeIsTheDesignDocument() {
        let tokens = Self.tokens(of: .console)
        let expected: [String: String] = [
            "color.window": "#090A0D", "color.panel": "#14151A", "color.well": "#0B0C10", "color.hair": "#26282F",
            "color.border": "#383B44", "color.foreground": "#F5F5F9", "color.secondary": "#B7BAC6",
            "color.focus": "#B5D6FF", "color.working": "#A8E0C0", "color.attention": "#F1C587",
            "color.failure": "#EC9B92", "color.selection": "#283344", "color.onAccent": "#101825",
            "color.live": "#D67B6A",
            "radius.tile": "2", "radius.control": "2", "radius.chip": "1",
            "line.hairline": "1", "line.selectedMarker": "2", "line.focusedField": "1.5",
            "type.title": "system 14 semibold tracking 0", "type.name": "system 13 medium tracking 0",
            "type.body": "system 13 regular tracking 0", "type.sub": "system 11 regular tracking 0",
            "type.heading": "mono 11.5 semibold tracking 0", "type.state": "mono 10.5 semibold tracking 0",
            "type.data": "mono 11 medium tracking 0", "type.mono": "mono 11 regular tracking 0",
            "type.label": "mono 9.5 semibold tracking 0", "type.fingerprint": "mono 10.5 regular tracking 0",
            "type.figure": "mono 14 semibold tracking 0",
            "space.sectionInset": "14", "space.bandTop": "10", "space.bandBottom": "12", "space.sectionGap": "18",
            "space.controlHeight": "24", "space.controlHeightLarge": "28", "space.fieldHeight": "30",
            "space.rowIcon": "28", "space.tabHeight": "34", "space.chipHeightMin": "16", "space.chipHeightMax": "18",
            "motion.fast": "0.1", "motion.standard": "0.18", "motion.slow": "0.25", "motion.pulse": "1.4",
            "motion.travel": "6", "motion.curve": "easeOut",
            "material.window": "opaque", "material.windowFill": "#090A0D",
            "surface.panelShadow.opacity": "0",
        ]
        for (key, value) in expected { #expect(tokens[key] == value, "console.\(key)") }
    }

    /// Black glass keeps the base values DesignTokens.swift already holds.
    @Test func blackGlassKeepsTheBasePalette() {
        let theme = Theme.blackGlass
        #expect(theme.color.window.color == Palette.window)
        #expect(theme.color.panel.color == Palette.panel)
        #expect(theme.color.well.color == Palette.well)
        #expect(theme.color.border.color == Palette.border)
        #expect(theme.color.foreground.color == Palette.foreground)
        #expect(theme.color.secondary.color == Palette.secondary)
        #expect(theme.color.focus.color == Palette.focus)
        #expect(theme.contrast.strongSecondary.color == Palette.strongSecondary)
        #expect(theme.contrast.strongBorder.color == Palette.strongBorder)
        #expect(theme.material.windowFill.color == Palette.opaqueChrome)
        #expect(theme.radius.tile == Radius.tile)
        #expect(theme.radius.control == Radius.field)
        #expect(theme.space.pageInset == Metric.sheetInset)
        #expect(theme.space.fieldHeight == Metric.fieldHeight)
        #expect(theme.material.window == .glass)
    }

    @Test func increaseContrastSwapsSecondaryInkAndOutlines() {
        for id in ThemeID.allCases {
            var environment = EnvironmentValues()
            environment.theme = .named(id)
            let theme = environment.theme
            #expect(ThemeInk(role: \.color.secondary).resolve(in: environment) == theme.color.secondary.color)
            #expect(ThemeInk(role: \.color.hair).resolve(in: environment) == theme.color.hair.color)
            environment.increaseContrastOverride = true
            #expect(ThemeInk(role: \.color.secondary).resolve(in: environment) == theme.contrast.strongSecondary.color)
            #expect(ThemeInk(role: \.color.hair).resolve(in: environment) == theme.contrast.strongBorder.color)
            #expect(ThemeInk(role: \.surface.panelEdge).resolve(in: environment) == theme.contrast.strongBorder.color)
            #expect(ThemeInk(role: \.color.foreground).resolve(in: environment) == theme.color.foreground.color)
            // The tertiary ink rises one step, and a shell ink rises as the ink it names does.
            #expect(ThemeInk(role: \.color.tertiary).resolve(in: environment) == theme.color.secondary.color)
            let group = theme.shell.groupInk == theme.color.secondary ? theme.contrast.strongSecondary : theme.color.secondary
            #expect(ThemeInk(role: \.shell.groupInk).resolve(in: environment) == group.color)
            environment.increaseContrastOverride = false
            #expect(ThemeInk(role: \.color.tertiary).resolve(in: environment) == theme.color.tertiary.color)
            #expect(ThemeInk(role: \.shell.groupInk).resolve(in: environment) == theme.shell.groupInk.color)
            #expect(ThemeInk(role: \.shell.countInk).resolve(in: environment) == theme.shell.countInk.color)
            #expect(ThemeInk(role: \.shell.crumbInk).resolve(in: environment) == theme.shell.crumbInk.color)
        }
        // Console's count and crumb are in full ink, which Increase Contrast leaves alone.
        var environment = EnvironmentValues()
        environment.theme = .console
        environment.increaseContrastOverride = true
        #expect(ThemeInk(role: \.shell.countInk).resolve(in: environment) == Theme.console.color.foreground.color)
        #expect(ThemeInk(role: \.shell.crumbInk).resolve(in: environment) == Theme.console.color.foreground.color)
    }

    @Test func themeChoiceDefaultsToConsoleAndPersists() throws {
        let suite = "theme-tests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        #expect(ThemeChoice.key == "appearance.theme")
        // Console is the default until the person chooses.
        #expect(ThemeChoice.fallback == .console)
        #expect(ThemeChoice.stored(in: defaults) == .console)
        // Black glass stays selectable and the choice is kept.
        ThemeChoice.select(.blackGlass, in: defaults)
        #expect(defaults.string(forKey: "appearance.theme") == "blackGlass")
        #expect(ThemeChoice.stored(in: defaults) == .blackGlass)
        ThemeChoice.select(.console, in: defaults)
        #expect(ThemeChoice.stored(in: defaults) == .console)
        // Quiet is opt-in: it is kept once chosen, and never chosen for the person.
        ThemeChoice.select(.quiet, in: defaults)
        #expect(defaults.string(forKey: "appearance.theme") == "quiet")
        #expect(ThemeChoice.stored(in: defaults) == .quiet)
        #expect(ThemeChoice.id(for: "quiet") == .quiet)
        #expect(ThemeChoice.id(for: nil) == .console)
        defaults.set("no-such-theme", forKey: ThemeChoice.key)
        #expect(ThemeChoice.stored(in: defaults) == .console)
        defaults.removeObject(forKey: ThemeChoice.key)
        #expect(ThemeChoice.stored(in: defaults) == .console)
        // A view outside the app's theme root still reads black glass.
        #expect(EnvironmentValues().theme == .blackGlass)
    }

    // MARK: Console exemption

    /// The console, terminal and pretty view, their shell and their controls.
    static func isExempt(_ file: String) -> Bool {
        let prefixes = ["NativeTerminal", "Console", "Conversation", "ActivityStory", "CommanderActivity", "FollowUp"]
        let names = ["FocusedPrettyConsole.swift", "HarnessAccent.swift", "RecordFieldRows.swift",
                     "InterruptReceipt.swift", "ClaudeProgress.swift"]
        return prefixes.contains { file.hasPrefix($0) } || names.contains(file)
    }

    @Test func consoleTerminalAndPrettyViewNeverReadTheTheme() throws {
        let sources = Self.root.appendingPathComponent("Sources/AgentCommander")
        let files = try FileManager.default.contentsOfDirectory(atPath: sources.path).filter { $0.hasSuffix(".swift") }
        let exempt = files.filter(Self.isExempt)
        #expect(exempt.count >= 15, "the exempt file list no longer matches the source tree")
        for required in ["NativeTerminalViewer.swift", "NativeTerminalWell.swift",
                         "ConsoleDisplay.swift", "ConsoleSource.swift", "ConsoleRecordDetail.swift",
                         "ConsolePromptAttachments.swift", "FocusedPrettyConsole.swift", "HarnessAccent.swift",
                         "ConversationChunks.swift"] {
            #expect(exempt.contains(required), "\(required) is missing")
        }
        // The theme layer's own names, then every component that reads `\.theme`.
        let layer = #"(?<![A-Za-z0-9_])Theme[A-Za-z0-9_]*|\\\.theme\b|\.theme\(|\.(themePanel|themeField|themeType|themeSwitch|appTheme|filterChipFrame|selectionCard|inspectorCard)\("#
        let components = ["PageHeader", "SectionHeading", "MetaText", "IconTile", "ValueTag", "FilterChip", "SelectionCard",
                          "SearchField", "Callout", "SettingRow", "FactColumn", "PanelTitle", "MenuField", "InspectorCard",
                          "HighlightedText", "DataTable", "WorkspacePage", "TaskSheet", "CockpitShell", "WindowGlass",
                          "PresentationThumbnail", "PresentationChoiceCard", "ChoiceMark"]
        let pattern = try NSRegularExpression(pattern: layer + "|\\b(" + components.joined(separator: "|") + ")\\b")
        for file in exempt.sorted() {
            let text = try String(contentsOf: sources.appendingPathComponent(file), encoding: .utf8)
            for (index, line) in text.split(separator: "\n", omittingEmptySubsequences: false).enumerated() {
                let code = String(line)
                guard !code.trimmingCharacters(in: .whitespaces).hasPrefix("//") else { continue }
                let range = NSRange(code.startIndex..., in: code)
                if let match = pattern.firstMatch(in: code, range: range), let found = Range(match.range, in: code) {
                    Issue.record("\(file):\(index + 1) reads the theme layer: \(code[found])")
                }
            }
        }
    }

    /// Every file that does read a Theme is outside the exempt set, and the scan can see them.
    @Test func themeReadersAreOutsideTheExemptSet() throws {
        let sources = Self.root.appendingPathComponent("Sources/AgentCommander")
        let files = try FileManager.default.contentsOfDirectory(atPath: sources.path).filter { $0.hasSuffix(".swift") }
        let readers = try files.filter {
            try String(contentsOf: sources.appendingPathComponent($0), encoding: .utf8).contains("\\.theme")
        }
        #expect(readers.contains("WorkspaceMolecules.swift"))
        #expect(readers.contains("ThemeAtoms.swift"))
        #expect(readers.filter(Self.isExempt).isEmpty)
    }
}
