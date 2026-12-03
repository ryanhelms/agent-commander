import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// The theme layer's contract:
//   1. The three themes in ThemeTokens.swift hold exactly the values of design/system/tokens.json
//      "themes": each entry, plus the roles staged for it under "stagedRoles".
//   2. The console theme's base roles are DESIGN.md section 2; the quiet theme's are its "Quiet theme".
//   3. The console, the terminal and the pretty view never read a Theme, nor a component that does.
//   4. The choice persists under `appearance.theme`, and a choice that names no registered theme
//      draws Console. ThemeContributionsTests covers themes as contributions.
//   5. Every reading ink reaches 4.5:1 on its theme's grounds (WCAG 2 contrast).
//   6. Adding Quiet and the staged roles leaves what Console and Black glass draw as it was.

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
        result = result.filter { !$0.key.hasPrefix("pageRoles.") }
        flatten(theme.page, path: "page", into: &result)
        result["id"] = nil
        return result
    }

    // MARK: tokens.json side

    static func themesJSON() throws -> [String: Any] {
        let data = try Data(contentsOf: root.appendingPathComponent("design/system/tokens.json"))
        let file = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        return try #require(file["themes"] as? [String: Any])
    }

    /// One theme's entry with the roles staged for it merged in.
    static func themeJSON(_ id: ThemeID) throws -> [String: Any] {
        let themes = try themesJSON()
        var theme = try #require(themes[id.rawValue] as? [String: Any])
        let staged = try #require(themes["stagedRoles"] as? [String: Any])
        for (section, roles) in try #require(staged[id.rawValue] as? [String: Any]) {
            // A staged group the schema has no section for (`shell`) starts empty.
            var held = theme[section] as? [String: Any] ?? [:]
            for (role, value) in try #require(roles as? [String: Any]) {
                #expect(held[role] == nil, "\(id.rawValue).\(section).\(role) is staged and in the entry")
                held[role] = value
            }
            theme[section] = held
        }
        return theme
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

    @Test(arguments: ThemeID.builtIn) func themeMatchesTokensFile(_ id: ThemeID) throws {
        let expected = try Self.tokens(ofJSON: try Self.themeJSON(id))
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
        #expect(Set(ThemeID.builtIn.map(\.rawValue)).isSubset(of: Set(themes.keys)))
        // The staged roles name the built-in themes and nothing else.
        let staged = try #require(themes["stagedRoles"] as? [String: Any])
        #expect(Set(staged.keys).subtracting(["notes"]) == Set(ThemeID.builtIn.map(\.rawValue)))
    }

    @Test func everyThemeDefinesTheSameRoles() {
        #expect(ThemeID.builtIn == [.blackGlass, .console, .quiet])
        let console = Set(Self.tokens(of: .console).keys)
        #expect(Set(Self.tokens(of: .blackGlass).keys) == console)
        #expect(Set(Self.tokens(of: .quiet).keys) == console)
        #expect(console.contains("color.tertiary"))
        #expect(console.contains("space.statusDot"))
        #expect(console.contains("shell.navigationFill") && console.contains("shell.crumbInk"))
        #expect(console.contains("style.readoutForm") && console.contains("style.tabForm") && console.contains("style.crumbCase"))
        #expect(Theme.named(.quiet) == .quiet)
        #expect(Theme.quiet.name == "Quiet")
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

    /// The foundations of DESIGN.md "Quiet theme", spelled out so a change to either file is
    /// noticed. `tertiary` is the measured value, not the proposed one: see
    /// `quietTertiaryIsLiftedUntilItReads`.
    @Test func quietThemeIsTheDesignDocument() {
        let tokens = Self.tokens(of: .quiet)
        let expected: [String: String] = [
            "color.window": "#16171B", "color.panel": "#1D1E23", "color.well": "#101114", "color.hair": "#FFFFFF@0.08",
            "color.foreground": "#ECEDF1", "color.secondary": "#A6A9B4", "color.tertiary": "#8C8F9A",
            // The state inks are the ones Console has.
            "color.focus": "#B5D6FF", "color.working": "#A8E0C0", "color.attention": "#F1C587",
            "color.failure": "#EC9B92", "color.live": "#D67B6A",
            "radius.tile": "12", "radius.control": "7", "radius.chip": "5",
            "type.body": "system 13 regular tracking 0", "type.label": "system 12 medium tracking 0",
            "type.mono": "mono 12 regular tracking 0", "type.data": "mono 12 regular tracking 0",
            "pageType.pageTitle": "system 20 semibold tracking 0", "pageType.control": "system 13 medium tracking 0",
            // A state is a 7 pt dot and its word in body type.
            "style.statusMark": "dot", "space.statusDot": "7", "type.state": "system 13 regular tracking 0",
            "space.pageInset": "24", "space.rowHeight": "34",
            // The content surface is one step up from the window, with no shadow.
            "material.window": "opaque", "material.windowFill": "#16171B", "material.canvasFill": "#1D1E23",
            "surface.panelShadow.opacity": "0",
            "motion.fast": "0.1", "motion.standard": "0.18", "motion.slow": "0.25",
        ]
        for (key, value) in expected { #expect(tokens[key] == value, "quiet.\(key)") }
        // Sentence case: no role is uppercase or tracked.
        for (key, value) in tokens where key.hasPrefix("type.") || key.hasPrefix("pageType.") || key.hasSuffix("Type") {
            #expect(!value.hasSuffix("upper") && value.contains("tracking 0"), "quiet.\(key)")
        }
    }

    /// The main-window frame of DESIGN.md "Quiet theme", rollout step 2, spelled out.
    @Test func quietFrameIsTheDesignDocument() {
        let tokens = Self.tokens(of: .quiet)
        let expected: [String: String] = [
            // The navigation sits on the window, with no rule against the content surface.
            "shell.navigationFill": "#16171B", "shell.navigationRule": "0", "shell.canvasRadius": "12",
            // Mode rail: 28 pt cells, 8 pt corners, a soft focus wash on the selected one, no borders.
            "shell.railCell": "28", "shell.railCellRadius": "8", "shell.railCellFill": "#FFFFFF@0.04",
            "shell.railSelectedFill": "#B5D6FF@0.16",
            // Sidebar: the selected row is a wash with the 7 pt control corner, no marker, no outline.
            "shell.rowSelectedFill": "#FFFFFF@0.07", "shell.rowMarker": "0", "shell.rowSelectedEdge": "#16171B@0",
            "radius.control": "7", "space.rowIcon": "28",
            // No rules between groups; group names in 12 pt tertiary; counts in mono.
            "shell.groupRule": "0", "shell.groupGap": "12",
            "shell.groupType": "system 12 medium tracking 0", "shell.groupInk": "#8C8F9A",
            "shell.countType": "mono 12 regular tracking 0", "shell.countInk": "#8C8F9A", "shell.countFill": "#16171B@0",
            // Page header: a sentence-case crumb in tertiary, a 20 pt title, figures in a line.
            "shell.crumbType": "system 12 regular tracking 0", "shell.crumbInk": "#8C8F9A",
            "style.crumbCase": "sentence", "pageType.pageTitle": "system 20 semibold tracking 0",
            "style.readoutForm": "line", "type.figure": "mono 13 medium tracking 0",
            // Tabs: words on one hairline, 2 pt focus under the selected one.
            "style.tabForm": "underline", "line.selectedMarker": "2", "line.hairline": "1",
        ]
        for (key, value) in expected { #expect(tokens[key] == value, "quiet.\(key)") }
        #expect(Theme.quiet.shell.groupInk == Theme.quiet.color.tertiary)
        #expect(Theme.quiet.shell.railSelectedFill == .flat(Theme.quiet.color.focus.opacity(0.16)))
    }

    /// Every ink the frame draws on a selection, hover or cell wash, measured on that wash
    /// (WCAG 2). Words reach 4.5:1; a mode's symbol, which is not text, reaches 3:1.
    @Test(arguments: ThemeID.builtIn) func frameInksReachContrastOnTheirWashes(_ id: ThemeID) {
        let theme = Theme.named(id), color = theme.color, shell = theme.shell
        // A docked navigation is opaque; a floating one is glass, measured on the window colour.
        let ground = theme.navigationFloats ? color.window.hex : Self.composite(shell.navigationFill, over: color.window.hex)
        func wash(_ fill: ThemeFill) -> [UInt32] { fill.stops.map { Self.composite($0, over: ground) } }
        var table = "contrast \(id.rawValue) frame:"
        func check(_ name: String, _ ink: ThemeColor, on grounds: [UInt32], atLeast floor: Double) {
            let ratio = grounds.map { Self.contrast(ink, on: $0) }.min() ?? 0
            table += " \(name) " + String(format: "%.2f", ratio)
            #expect(ratio >= floor, "\(id.rawValue): \(name) is \(String(format: "%.2f", ratio)):1")
        }
        let row = wash(shell.rowSelectedFill), hover = [Self.composite(theme.surface.hitFill, over: ground)]
        // A selected row: its title, its symbol and its quiet count.
        check("title/selectedRow", color.foreground, on: row, atLeast: 4.5)
        check("count/selectedRow", shell.countInk, on: row, atLeast: 4.5)
        // A row under the pointer: its title in the soft ink, and its count.
        check("title/hoverRow", theme.surface.softInk, on: hover, atLeast: 4.5)
        check("count/hoverRow", shell.countInk, on: hover, atLeast: 4.5)
        // At rest: a row's title, a group's name and a count on the navigation itself.
        check("title/navigation", theme.surface.softInk, on: [ground], atLeast: 4.5)
        check("group/navigation", shell.groupInk, on: [ground], atLeast: 4.5)
        check("count/navigation", shell.countInk, on: [ground], atLeast: 4.5)
        // The mode rail: the selected mode's symbol on its wash, and another's on the cell.
        check("symbol/selectedMode", color.foreground, on: wash(shell.railSelectedFill), atLeast: 3)
        let cell = Self.composite(shell.railCellFill, over: ground)
        check("symbol/modeCell", color.secondary, on: [cell], atLeast: 3)
        check("symbol/hoverModeCell", color.secondary, on: [Self.composite(theme.surface.hitFill, over: cell)], atLeast: 3)
        // The page header on the content surface: crumb, tab words and counts, readout labels.
        let page = theme.material.opaqueCanvasFill.hex
        check("crumb/page", shell.crumbInk, on: [page], atLeast: 4.5)
        check("tab/page", color.secondary, on: [page], atLeast: 4.5)
        check("tabCount/page", shell.countInk, on: [page], atLeast: 4.5)
        print(table)
    }

    /// Increase Contrast raises a frame ink with the quiet ink it holds, and gives the selected
    /// row of a theme with no outline one.
    @Test func increaseContrastRaisesTheFrameInks() {
        for id in ThemeID.builtIn {
            var environment = EnvironmentValues()
            environment.theme = .named(id)
            let theme = environment.theme
            for role in [\Theme.shell.groupInk, \Theme.shell.countInk, \Theme.shell.crumbInk] as [KeyPath<Theme, ThemeColor> & Sendable] {
                environment.increaseContrastOverride = false
                #expect(ThemeInk(role: role).resolve(in: environment) == theme[keyPath: role].color)
                environment.increaseContrastOverride = true
                let value = theme[keyPath: role]
                let raised = value == theme.color.secondary ? theme.contrast.strongSecondary
                    : value == theme.color.tertiary ? theme.color.secondary : value
                #expect(ThemeInk(role: role).resolve(in: environment) == raised.color, "\(id.rawValue)")
            }
        }
        // Quiet's three frame inks are its tertiary, so each rises to secondary.
        #expect(Theme.quiet.shell.groupInk == Theme.quiet.color.tertiary)
        #expect(Theme.quiet.shell.countInk == Theme.quiet.color.tertiary)
        #expect(Theme.quiet.shell.crumbInk == Theme.quiet.color.tertiary)
        // Console's group name is its secondary ink, as `ThemeHeading` drew it.
        #expect(Theme.console.shell.groupInk == Theme.console.color.secondary)
    }

    /// A crumb as given is untouched. In sentence case only a part in capitals is rewritten; a
    /// name with a lower-case letter, and the parts a page hands over apart, stay as written.
    @Test func crumbKeepsWhatThePageWrote() {
        let given = "TEAMS / WORKSPACES / STUDIO"
        #expect(PageCrumb.text(given, as: .asGiven) == given)
        #expect(PageCrumb.text(given, as: .sentence) == "Teams › Workspaces › Studio")
        #expect(PageCrumb.text("WORKSPACE / NEEDS YOU", as: .sentence) == "Workspace › Needs you")
        #expect(PageCrumb.text("Workspace setup / Discovery", as: .sentence) == "Workspace setup › Discovery")
        #expect(PageCrumb.text("relay-API / Project settings", as: .sentence) == "relay-API › Project settings")
        #expect(PageCrumb.text("NETWORK / MCP SERVERS", as: .sentence) == "Network › MCP servers")
        #expect(PageCrumb.text("Workspace", as: .sentence) == "Workspace")
        // Parts handed over apart are a kicker in capitals as given, and themselves in sentence case.
        let parts = ["Plugins", "AC Chat", "ryanhelms"]
        #expect(PageCrumb.kicker(parts) == "PLUGINS / AC CHAT / RYANHELMS")
        #expect(PageCrumb.text(PageCrumb.kicker(parts), parts: parts, as: .asGiven) == "PLUGINS / AC CHAT / RYANHELMS")
        #expect(PageCrumb.text(PageCrumb.kicker(parts), parts: parts, as: .sentence) == "Plugins › AC Chat › ryanhelms")
        #expect(Theme.console.style.crumbCase == .asGiven && Theme.blackGlass.style.crumbCase == .asGiven)
        #expect(Theme.quiet.style.crumbCase == .sentence)
    }

    /// Console and Black glass hold the values they drew with before Quiet and the staged roles.
    /// The status dot was a literal 6 pt in `ThemeStatus`.
    @MainActor @Test func theEarlierThemesDrawAsTheyDid() {
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(theme.space.statusDot == 6)
            #expect(theme.space.statusDot == Theme.contractStatusDot)
        }
        #expect(Theme.console.style.statusMark == .lamp)
        #expect(Theme.console.type.state == ThemeFont(face: .mono, size: 10.5, weight: .semibold))
        #expect(Theme.blackGlass.type.state == ThemeFont(face: .system, size: 12, weight: .semibold))
        #expect(ThemeChoice.fallback == .console)
        #expect(ThemeCatalog.system.options.map(\.id) == [.blackGlass, .console, .quiet])
        // A capture of either keeps its file name, and Quiet's never replaces one.
        #expect(ShellRenderTests.fileName("wall", .console) == "wall-console.png")
        #expect(ShellRenderTests.fileName("wall", .blackGlass) == "wall-black-glass.png")
        #expect(ShellRenderTests.fileName("wall", .quiet) == "wall-quiet.png")
    }

    // MARK: Contrast

    @Test func shippedPageRolesMatchTheContractFallback() {
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(theme.page == Theme.Page.contract(of: theme), "\(theme.id.rawValue)")
        }
    }

    /// DESIGN.md "Names and values": a person's or a worker's name in a table is in the system
    /// face in Quiet, and a value a person would copy stays mono. Console and Black glass draw
    /// the name with `type.data`, as they did before the role existed.
    @Test func tableNamesAreInTheSystemFaceOnlyWhereTheThemeSaysSo() {
        #expect(Theme.quiet.page.nameType == Theme.quiet.type.name)
        #expect(Theme.quiet.page.nameType.face == .system)
        #expect(Theme.quiet.type.data.face == .mono && Theme.quiet.type.mono.face == .mono)
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(theme.page.nameType == theme.type.data, "\(theme.id.rawValue)")
        }
        #expect(Theme.console.page.nameType == ThemeFont(face: .mono, size: 11, weight: .medium))
        #expect(Theme.blackGlass.page.nameType == ThemeFont(face: .system, size: 14, weight: .semibold))
    }

    /// A name cell that was a `ShellCellFigure` keeps fixed-width digits where the theme still draws
    /// it in `type.data`. The worker's name never had them, and Quiet's name type takes none.
    @Test func tableNamesKeepFigureDigitsOnlyWhereTheyHadThem() {
        for theme in [Theme.console, Theme.blackGlass] {
            #expect(ShellCellName.hasFigureDigits(true, in: theme), "\(theme.id.rawValue)")
            #expect(!ShellCellName.hasFigureDigits(false, in: theme), "\(theme.id.rawValue)")
        }
        #expect(!ShellCellName.hasFigureDigits(true, in: .quiet))
        #expect(!ShellCellName.hasFigureDigits(false, in: .quiet))
    }

    @Test func quietPageInksReachContrastOnTheirSurfaces() {
        let theme = Theme.quiet
        let ground = theme.material.opaqueCanvasFill.hex
        let headerGround = Self.composite(theme.surface.headerFill, over: ground)
        #expect(Self.contrast(theme.page.headerInk, on: headerGround) >= 4.5)
        let selectedWashes = theme.page.rowSelectedFill.stops + theme.page.cardSelectedFill.stops
        for wash in selectedWashes {
            #expect(Self.contrast(theme.color.secondary, on: Self.composite(wash, over: ground)) >= 4.5)
        }

        var environment = EnvironmentValues()
        environment.theme = theme
        environment.increaseContrastOverride = true
        #expect(ThemeInk(role: \.page.headerInk).resolve(in: environment) == theme.color.secondary.color)
    }

    /// WCAG 2 relative luminance of an opaque sRGB colour.
    static func luminance(_ hex: UInt32) -> Double {
        func channel(_ shift: UInt32) -> Double {
            let value = Double((hex >> shift) & 0xFF) / 255
            return value <= 0.03928 ? value / 12.92 : pow((value + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * channel(16) + 0.7152 * channel(8) + 0.0722 * channel(0)
    }

    /// A colour with opacity drawn over an opaque ground.
    static func composite(_ color: ThemeColor, over ground: UInt32) -> UInt32 {
        func channel(_ shift: UInt32) -> UInt32 {
            let top = Double((color.hex >> shift) & 0xFF), below = Double((ground >> shift) & 0xFF)
            return UInt32((top * color.opacity + below * (1 - color.opacity)).rounded()) << shift
        }
        return channel(16) | channel(8) | channel(0)
    }

    /// WCAG 2 contrast ratio of an ink on an opaque ground.
    static func contrast(_ ink: ThemeColor, on ground: UInt32) -> Double {
        let a = luminance(composite(ink, over: ground)), b = luminance(ground)
        return (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    /// The inks a person reads, on the opaque grounds the theme's colour roles name.
    @Test(arguments: ThemeID.builtIn) func readingInksReachContrast(_ id: ThemeID) {
        let theme = Theme.named(id), color = theme.color
        let inks = [("foreground", color.foreground), ("secondary", color.secondary), ("tertiary", color.tertiary),
                    ("focus", color.focus), ("working", color.working), ("attention", color.attention),
                    ("failure", color.failure), ("live", color.live), ("strongSecondary", theme.contrast.strongSecondary)]
        var table = "contrast \(id.rawValue):"
        for (groundName, ground) in [("window", color.window), ("panel", color.panel), ("well", color.well)] {
            for (name, ink) in inks {
                let ratio = Self.contrast(ink, on: ground.hex)
                table += " \(name)/\(groundName) " + String(format: "%.2f", ratio)
                #expect(ratio >= 4.5, "\(id.rawValue): \(name) on \(groundName) is \(String(format: "%.2f", ratio)):1")
            }
        }
        print(table)
        #expect(Self.contrast(color.onAccent, on: color.focus.hex) >= 4.5)
        #expect(Self.contrast(color.onAccent, on: color.attention.hex) >= 4.5)
        // The quiet inks stay in order: tertiary below secondary below foreground.
        #expect(Self.luminance(color.tertiary.hex) < Self.luminance(color.secondary.hex))
        #expect(Self.luminance(color.secondary.hex) < Self.luminance(color.foreground.hex))
    }

    /// The proposed quiet tertiary, #7E818C, does not reach 4.5:1 on the content surface, so the
    /// theme holds a lifted value. Console and Black glass keep the proposed value on their darker grounds.
    @Test func quietTertiaryIsLiftedUntilItReads() {
        let quiet = Theme.quiet, proposed = ThemeColor(hex: 0x7E818C)
        #expect(Self.contrast(proposed, on: quiet.color.panel.hex) < 4.5)
        #expect(Self.contrast(quiet.color.tertiary, on: quiet.color.panel.hex) >= 4.5)
        // It still reads on a selected row's wash over the window, where the sidebar draws it.
        let selected = quiet.surface.selectedFill.stops[0]
        let sidebarWash = Self.composite(selected, over: quiet.color.window.hex)
        #expect(Self.contrast(quiet.color.tertiary, on: sidebarWash) >= 4.5)
        // On a wash over the content surface it does not (about 4.2:1), so a selected row there
        // takes `secondary`. DESIGN.md "Quiet theme" records this for the table and board steps.
        let contentWash = Self.composite(selected, over: quiet.color.panel.hex)
        print("contrast quiet washes: tertiary/sidebar " + String(format: "%.2f", Self.contrast(quiet.color.tertiary, on: sidebarWash))
              + " tertiary/content " + String(format: "%.2f", Self.contrast(quiet.color.tertiary, on: contentWash))
              + " secondary/content " + String(format: "%.2f", Self.contrast(quiet.color.secondary, on: contentWash)))
        #expect(Self.contrast(quiet.color.secondary, on: contentWash) >= 4.5)
        #expect(quiet.surface.quietInk == quiet.color.tertiary)
        #expect(Theme.console.color.tertiary == proposed)
        #expect(Theme.blackGlass.color.tertiary == proposed)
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
        for id in ThemeID.builtIn {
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
            // The tertiary ink rises one step.
            #expect(ThemeInk(role: \.color.tertiary).resolve(in: environment) == theme.color.secondary.color)
            environment.increaseContrastOverride = false
            #expect(ThemeInk(role: \.color.tertiary).resolve(in: environment) == theme.color.tertiary.color)
        }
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
        // Quiet is chosen the same way, and draws from the system catalog with no mirror.
        ThemeChoice.select(.quiet, in: defaults)
        #expect(defaults.string(forKey: "appearance.theme") == "quiet")
        #expect(ThemeCatalog.system.theme(for: ThemeChoice.stored(in: defaults)) == .quiet)
        ThemeChoice.select(.console, in: defaults)
        #expect(ThemeChoice.stored(in: defaults) == .console)
        // A choice that names no registered theme is kept as it is and draws Console.
        defaults.set("no-such-theme", forKey: ThemeChoice.key)
        #expect(ThemeChoice.stored(in: defaults) == ThemeID(rawValue: "no-such-theme"))
        #expect(ThemeCatalog.system.theme(for: ThemeChoice.stored(in: defaults)) == .console)
        // A view outside the app's theme root still reads black glass.
        #expect(EnvironmentValues().theme == .blackGlass)
    }

    // MARK: Console exemption

    /// The console, terminal and pretty view, their shell and their controls.
    static func isExempt(_ file: String) -> Bool {
        let prefixes = ["Console", "Conversation", "ActivityStory", "CommanderActivity", "FollowUp"]
        let names = ["FocusedPrettyConsole.swift", "HarnessAccent.swift", "RecordFieldRows.swift",
                     "InterruptReceipt.swift", "ClaudeProgress.swift"]
        return prefixes.contains { file.hasPrefix($0) } || names.contains(file)
    }

    @Test func prettyConsoleNeverReadsTheTheme() throws {
        let sources = Self.root.appendingPathComponent("Sources/AgentCommander")
        let files = try FileManager.default.contentsOfDirectory(atPath: sources.path).filter { $0.hasSuffix(".swift") }
        let exempt = files.filter(Self.isExempt)
        #expect(exempt.count >= 13, "the exempt file list no longer matches the source tree")
        for required in ["ConsoleViews.swift",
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
