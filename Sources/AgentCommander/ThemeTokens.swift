import SwiftUI

// ATOMIC LEVEL: Foundations (theme layer).
// A `Theme` is one complete set of the roles that components read: colour, surface, material,
// type, radius, line, spacing and motion. The three built-in themes mirror design/system/tokens.json
// "themes": `blackGlass` holds the earlier main-window values, `console` holds DESIGN.md section 2
// and `quiet` holds the foundations of DESIGN.md "Quiet theme". Console is the default; the other
// two are chosen in Preferences. ThemeTests compares every value here with that file and measures
// each reading ink's contrast. The Appearance system plugin contributes all three, and a
// third-party plugin contributes a theme as a token file (ThemeContributions.swift).
//
// Some roles are newer than the plugin token contract: `color.tertiary`, `space.statusDot`, the
// three `style` forms of the main window's frame, `style.labelCase`, `style.factsForm` and the whole `shell` and
// `page` groups. tokens.json holds them under "themes.stagedRoles", and a third-party theme takes
// the derived values in ThemeContributions.swift, or `Theme.Page.contract(of:)` below for the
// `page` group, until plugin-api/theme-tokens.schema.json carries them.
//
// The console, the terminal and the pretty view never read a Theme. They keep `Palette`, `Term`
// and `TypeRole` from DesignTokens.swift, so a theme switch leaves them as they are.

// MARK: - Token values

/// One sRGB colour with its opacity.
struct ThemeColor: Equatable, Sendable {
    let hex: UInt32
    var opacity: Double = 1

    var color: Color { Color(hex: hex, opacity: opacity) }

    func opacity(_ value: Double) -> ThemeColor { ThemeColor(hex: hex, opacity: value) }
}

/// A flat colour, or a gradient along one axis.
struct ThemeFill: Equatable, Sendable {
    enum Axis: String, Sendable { case flat, vertical, diagonal }

    let axis: Axis
    let stops: [ThemeColor]

    static func flat(_ color: ThemeColor) -> ThemeFill { ThemeFill(axis: .flat, stops: [color]) }

    var style: AnyShapeStyle {
        let colors = stops.map(\.color)
        switch axis {
        case .flat: return AnyShapeStyle(colors.first ?? .clear)
        case .vertical: return AnyShapeStyle(LinearGradient(colors: colors, startPoint: .top, endPoint: .bottom))
        case .diagonal: return AnyShapeStyle(LinearGradient(colors: colors, startPoint: .topLeading, endPoint: .bottomTrailing))
        }
    }
}

/// A type role: face, size, weight, tracking and case.
struct ThemeFont: Equatable, Sendable {
    enum Face: String, Sendable { case system, mono }
    enum Weight: String, Sendable {
        case regular, medium, semibold

        var value: Font.Weight {
            switch self {
            case .regular: .regular
            case .medium: .medium
            case .semibold: .semibold
            }
        }
    }

    let face: Face
    let size: CGFloat
    var weight: Weight = .regular
    var tracking: CGFloat = 0
    var uppercase = false

    var font: Font { .system(size: size, weight: weight.value, design: face == .mono ? .monospaced : .default) }
}

struct ThemeShadow: Equatable, Sendable {
    let opacity: Double
    let radius: CGFloat
    let y: CGFloat
}

/// A theme's ID. The set is open: the built-in themes keep the IDs below, and a third-party
/// theme has the ID its plugin contributes it under, which starts with the plugin's ID.
struct ThemeID: RawRepresentable, Hashable, Identifiable, Sendable {
    let rawValue: String

    init(rawValue: String) { self.rawValue = rawValue }

    var id: String { rawValue }

    static let blackGlass = ThemeID(rawValue: "blackGlass")
    static let console = ThemeID(rawValue: "console")
    static let quiet = ThemeID(rawValue: "quiet")

    /// The themes compiled into the app, which draw without the service.
    static let builtIn: [ThemeID] = [.blackGlass, .console, .quiet]
}

// MARK: - Theme

struct Theme: Equatable, Sendable {
    /// DESIGN.md section 2 "Colour". The same fifteen roles in every theme.
    struct Colors: Equatable, Sendable {
        let window, panel, well, hair, border: ThemeColor
        let foreground, secondary: ThemeColor
        /// The quietest ink that is still read: crumbs, group names, quiet counts.
        let tertiary: ThemeColor
        let focus, working, attention, failure: ThemeColor
        let selection, onAccent: ThemeColor
        /// The agent is working on its turn: the Pretty live line's mark.
        let live: ThemeColor
    }

    /// The stronger roles that Increase Contrast swaps in.
    struct Contrast: Equatable, Sendable {
        let strongSecondary, strongBorder: ThemeColor
    }

    /// The window material. Reduce Transparency always uses the opaque fills.
    struct Material: Equatable, Sendable {
        enum Window: String, Sendable { case glass, opaque }

        let window: Window
        let windowFill: ThemeColor
        let canvasFill: ThemeFill
        let opaqueCanvasFill: ThemeColor
    }

    /// What each component surface is made of.
    struct Surface: Equatable, Sendable {
        let panelFill: ThemeFill
        let panelEdge: ThemeColor
        let panelShadow: ThemeShadow
        let markFill, markEdge: ThemeColor
        let fieldFill, fieldEdge: ThemeColor
        let controlFill: ThemeFill
        let controlEdge, controlInk: ThemeColor
        let primaryFill: ThemeFill
        let primaryEdge: ThemeColor
        let chipFill, tagFill, tagEdge: ThemeColor
        let selectedFill: ThemeFill
        let selectedEdge: ThemeColor
        let unselectedFill, unselectedEdge: ThemeColor
        let footerFill, headerFill: ThemeColor
        let softInk, quietInk: ThemeColor
        let attentionFill, attentionEdge: ThemeColor
        let highlightFill, highlightInk: ThemeColor
        let hitFill, hitMarker: ThemeColor
        let switchTint: ThemeColor
    }

    /// Choices between two forms of the same control.
    struct Style: Equatable, Sendable {
        enum ButtonShape: String, Sendable { case capsule, rectangle }
        enum StatusMark: String, Sendable { case dot, lamp }
        enum SwitchShape: String, Sendable { case native, square }
        /// Figures under a page header: label over figure in ruled cells, or figure then label in a line.
        enum ReadoutForm: String, Sendable { case cells, line }
        /// Tabs: joined cells in a frame, or words on one hairline with a marker under the chosen one.
        enum TabForm: String, Sendable { case cells, underline }
        /// A page's crumb: as the page wrote it, or in sentence case with "›" between its parts.
        enum CrumbCase: String, Sendable { case asGiven, sentence }
        /// Workspace facts as labelled values or as prose with inline data.
        enum FactsForm: String, Sendable { case labelled, sentence }
        /// A column's or a fact's label: as the page wrote it ("your access"), or with a capital
        /// first letter ("Your access").
        enum LabelCase: String, Sendable {
            case asGiven, sentence

            func text(_ label: String) -> String {
                guard self == .sentence, let first = label.first, first.isLowercase else { return label }
                return first.uppercased() + label.dropFirst()
            }
        }

        let buttonShape: ButtonShape
        let statusMark: StatusMark
        let switchShape: SwitchShape
        /// The three forms of the main window's frame. A theme that names none keeps the cells
        /// and the crumb as written.
        var readoutForm = ReadoutForm.cells
        var tabForm = TabForm.cells
        var crumbCase = CrumbCase.asGiven
        /// A theme that names none keeps a label as the page wrote it.
        var labelCase = LabelCase.asGiven
        var factsForm = FactsForm.labelled
    }

    struct Radius: Equatable, Sendable {
        let tile, control, chip: CGFloat
    }

    struct Line: Equatable, Sendable {
        let hairline, selectedMarker, focusedField: CGFloat
    }

    /// DESIGN.md section 2 "Type".
    struct TypeScale: Equatable, Sendable {
        let title, name, body, sub, heading, state, data, mono, label, fingerprint, figure: ThemeFont
    }

    /// Type roles for a full-size page. Proposed additions to DESIGN.md.
    struct PageType: Equatable, Sendable {
        let pageTitle, detailTitle, sectionTitle, groupTitle, control, meta: ThemeFont
    }

    /// DESIGN.md section 2 "Spacing and size", plus the proposed page inset and table row height.
    struct Space: Equatable, Sendable {
        let sectionInset, bandTop, bandBottom, sectionGap: CGFloat
        let controlHeight, controlHeightLarge, fieldHeight, rowIcon: CGFloat
        let tabHeight, chipHeightMin, chipHeightMax: CGFloat
        let pageInset, rowHeight: CGFloat
        /// The round mark of a status that is drawn as a dot beside its word.
        let statusDot: CGFloat
    }

    /// The main window's frame: the mode rail, the navigation's rows, groups and counts, the
    /// canvas corner and a page's crumb. A size of 0 means the part is not drawn.
    struct Shell: Equatable, Sendable {
        /// A docked navigation surface, and the rule between it, the rail's list and the canvas.
        let navigationFill: ThemeColor
        let navigationRule: CGFloat
        /// The canvas's top-leading corner, where it meets the navigation and the toolbar.
        let canvasRadius: CGFloat
        /// One square cell of the mode rail at the comfortable density, and its corner.
        let railCell, railCellRadius: CGFloat
        let railCellFill: ThemeColor
        let railSelectedFill: ThemeFill
        let rowSelectedFill: ThemeFill
        /// The selected row's outline, drawn where the theme has no leading marker.
        let rowSelectedEdge: ThemeColor
        let rowMarker: CGFloat
        /// Between two groups: a rule, or `groupGap` of space where the rule is 0.
        let groupRule, groupGap: CGFloat
        let groupType: ThemeFont
        let groupInk: ThemeColor
        let countType: ThemeFont
        let countInk, countFill: ThemeColor
        let crumbType: ThemeFont
        let crumbInk: ThemeColor
    }

    /// What a page's regions are drawn with: a table, the board, a panel of rows, and the list and
    /// detail of a setup, Hosts or Harnesses page. Row rules are not here: every theme rules its
    /// rows with `color.hair`. A clear colour or a size of 0 means the part is not drawn.
    struct Page: Equatable, Sendable {
        /// The outline round a region. Clear leaves the region open on the content surface.
        let regionEdge: ThemeColor
        /// The rule that parts a region's heading or foot from its body, and two facts in a line.
        let regionRule: CGFloat
        /// The band at a region's foot that holds its note and its one action.
        let footFill: ThemeColor
        /// A table's column names.
        let headerInk: ThemeColor
        /// The selected row of a table, a tree or a list on a page.
        let rowSelectedFill: ThemeFill
        /// The selected row's outline, drawn where the theme has no leading marker.
        let rowSelectedEdge: ThemeColor
        let rowMarker: CGFloat
        /// A card of the board: its corner, its resting fill and the open card's fill.
        let cardRadius: CGFloat
        let cardFill: ThemeColor
        let cardSelectedFill: ThemeFill
        /// A person's or a worker's name in a table cell. A value a person would copy stays in `type.data`.
        let nameType: ThemeFont

        /// The page roles of a theme whose token file has no `page` group: what the pages drew
        /// from the contract's own roles before the group existed. Console and Black glass hold
        /// exactly these values.
        static func contract(of theme: Theme) -> Page {
            Page(regionEdge: theme.surface.panelEdge, regionRule: theme.line.hairline,
                 footFill: theme.surface.footerFill, headerInk: theme.color.secondary,
                 rowSelectedFill: theme.surface.selectedFill, rowSelectedEdge: theme.surface.selectedEdge,
                 rowMarker: theme.line.selectedMarker, cardRadius: theme.radius.tile,
                 cardFill: theme.color.well, cardSelectedFill: .flat(theme.color.selection),
                 nameType: theme.type.data)
        }
    }

    /// The coordinator wall's own frame: its pane headings, their counts and the worker groups.
    /// The console tiles inside it read none of this.
    struct Wall: Equatable, Sendable {
        let headingType: ThemeFont
        let headingInk: ThemeColor
        let countType: ThemeFont
        let countInk, countFill, countEdge: ThemeColor
        let countRadius: CGFloat
        let groupTitleType, groupNoteType: ThemeFont
        let groupFill, groupEdge: ThemeColor
        let groupRadius: CGFloat
    }

    struct Motion: Equatable, Sendable {
        enum Curve: String, Sendable { case easeOut, easeInOut }

        let fast, standard, slow, pulse: Double
        let travel: CGFloat
        let curve: Curve

        func animation(_ duration: Double) -> Animation {
            curve == .easeOut ? .easeOut(duration: duration) : .easeInOut(duration: duration)
        }
    }

    let id: ThemeID
    let name: String
    let color: Colors
    let contrast: Contrast
    let material: Material
    let surface: Surface
    let style: Style
    let radius: Radius
    let line: Line
    let type: TypeScale
    let pageType: PageType
    let space: Space
    let shell: Shell
    let wall: Wall
    let motion: Motion
    /// The `page` group this theme names. A third-party theme names none; read `page`.
    var pageRoles: Page? = nil

    /// The roles a page's regions are drawn with: the theme's own, or the contract's.
    var page: Page { pageRoles ?? .contract(of: self) }

    /// The built-in theme with this ID. Any other ID gives Console, the built-in default.
    static func named(_ id: ThemeID) -> Theme {
        switch id {
        case .blackGlass: .blackGlass
        case .quiet: .quiet
        default: .console
        }
    }
}

// MARK: - The three built-in themes

private func ink(_ hex: UInt32, _ opacity: Double = 1) -> ThemeColor { ThemeColor(hex: hex, opacity: opacity) }
private func system(_ size: CGFloat, _ weight: ThemeFont.Weight = .regular, tracking: CGFloat = 0, uppercase: Bool = false) -> ThemeFont {
    ThemeFont(face: .system, size: size, weight: weight, tracking: tracking, uppercase: uppercase)
}
private func mono(_ size: CGFloat, _ weight: ThemeFont.Weight = .regular) -> ThemeFont {
    ThemeFont(face: .mono, size: size, weight: weight)
}

extension Theme.Contrast {
    static let shared = Theme.Contrast(strongSecondary: ink(0xE3E5EC), strongBorder: ink(0xA6A8B2))
}

extension Theme {
    /// The earlier main-window look.
    static let blackGlass: Theme = {
        let color = Colors(window: ink(0x090A0D), panel: ink(0x14151A), well: ink(0x0B0C10), hair: ink(0xFFFFFF, 0.11),
                           border: ink(0x383B44), foreground: ink(0xF5F5F9), secondary: ink(0xB7BAC6),
                           tertiary: ink(0x7E818C), focus: ink(0xB5D6FF),
                           working: ink(0xA8E0C0), attention: ink(0xF1C587), failure: ink(0xEC9B92),
                           selection: ink(0x283344), onAccent: ink(0x101825), live: ink(0xD67B6A))
        let selectedFill = ThemeFill(axis: .diagonal, stops: [ink(0x293344), ink(0x19212C)])
        let heading = system(10, .semibold, tracking: 1.1, uppercase: true)
        return Theme(
            id: .blackGlass, name: "Black glass", color: color, contrast: .shared,
            material: Material(window: .glass, windowFill: ink(0x15161A),
                               canvasFill: ThemeFill(axis: .diagonal, stops: [ink(0x030408, 0.46), ink(0x040508, 0.66), ink(0x0B0B12, 0.44)]),
                               opaqueCanvasFill: color.window),
            surface: Surface(
                panelFill: ThemeFill(axis: .diagonal, stops: [ink(0x1A1B22), ink(0x0C0D12)]),
                panelEdge: ink(0xFFFFFF, 0.16),
                panelShadow: ThemeShadow(opacity: 0.22, radius: 6, y: 3),
                markFill: ink(0x1C1D24), markEdge: ink(0xFFFFFF, 0.11),
                fieldFill: ink(0x111218), fieldEdge: ink(0x464957),
                controlFill: ThemeFill(axis: .vertical, stops: [ink(0x464750, 0.66), ink(0x24262E, 0.55)]),
                controlEdge: ink(0xFFFFFF, 0.22), controlInk: ink(0xEBECF4),
                primaryFill: ThemeFill(axis: .vertical, stops: [ink(0xE4EFFF), ink(0xB5D5FB), ink(0x96B8EA)]),
                primaryEdge: ink(0xD9EAFF),
                chipFill: ink(0x1A1B22), tagFill: ink(0x16171E), tagEdge: ink(0x3C404E),
                selectedFill: selectedFill,
                selectedEdge: ink(0x8BA3C4),
                unselectedFill: ink(0x111218, 0.55), unselectedEdge: ink(0xFFFFFF, 0.11),
                footerFill: ink(0x17181F, 0.6), headerFill: ink(0xFFFFFF, 0.03),
                softInk: ink(0xD3D6E0), quietInk: ink(0x6F7483),
                attentionFill: ink(0x28251D), attentionEdge: ink(0x665236),
                highlightFill: ink(0x4A4630), highlightInk: ink(0xF4E7B2),
                hitFill: ink(0xFFFFFF, 0.06), hitMarker: ink(0x8E93A6),
                switchTint: ink(0x96B8EA)),
            style: Style(buttonShape: .capsule, statusMark: .dot, switchShape: .native),
            radius: Radius(tile: 13, control: 9, chip: 5),
            line: Line(hairline: 1, selectedMarker: 0, focusedField: 1.5),
            type: TypeScale(title: system(14, .semibold), name: system(15, .semibold), body: system(14), sub: system(12.5),
                            heading: heading, state: system(12, .semibold),
                            data: system(14, .semibold), mono: mono(12), label: system(12, .semibold),
                            fingerprint: mono(10), figure: system(22, .semibold)),
            pageType: PageType(pageTitle: system(33, .semibold, tracking: -1.1), detailTitle: system(30, .semibold, tracking: -0.9),
                               sectionTitle: system(22, .semibold, tracking: -0.7), groupTitle: system(19, .semibold, tracking: -0.4),
                               control: system(13, .semibold), meta: system(12)),
            space: Space(sectionInset: 25, bandTop: 22, bandBottom: 22, sectionGap: 24,
                         controlHeight: 31, controlHeightLarge: 35, fieldHeight: 40, rowIcon: 37,
                         tabHeight: 44, chipHeightMin: 24, chipHeightMax: 24, pageInset: 36, rowHeight: 54,
                         statusDot: 6),
            // What the frame drew with before the roles existed. The navigation floats in this
            // theme, so its docked fill is never drawn.
            shell: Shell(navigationFill: color.well, navigationRule: 1, canvasRadius: 17,
                         railCell: 32, railCellRadius: 9, railCellFill: color.window.opacity(0),
                         railSelectedFill: selectedFill, rowSelectedFill: selectedFill,
                         rowSelectedEdge: ink(0x8BA3C4), rowMarker: 0, groupRule: 0, groupGap: 16,
                         groupType: heading, groupInk: color.secondary,
                         countType: system(12, .semibold), countInk: color.foreground, countFill: color.hair,
                         crumbType: system(12, .semibold), crumbInk: ink(0xD3D6E0)),
            wall: Wall(headingType: system(14, .semibold), headingInk: color.foreground,
                       countType: mono(10), countInk: ink(0xC4CFD0), countFill: ink(0xFFFFFF, 0.07),
                       countEdge: ink(0xFFFFFF, 0.12), countRadius: 4,
                       groupTitleType: system(12, .semibold), groupNoteType: system(10.5),
                       groupFill: ink(0x101117, 0.73), groupEdge: ink(0xFFFFFF, 0.22), groupRadius: 15),
            motion: Motion(fast: 0.15, standard: 0.25, slow: 0.35, pulse: 1.7, travel: 0, curve: .easeInOut),
            // What the pages drew with before the roles existed.
            pageRoles: Page(regionEdge: ink(0xFFFFFF, 0.16), regionRule: 1, footFill: ink(0x17181F, 0.6),
                            headerInk: color.secondary, rowSelectedFill: selectedFill, rowSelectedEdge: ink(0x8BA3C4),
                            rowMarker: 0, cardRadius: 13, cardFill: color.well, cardSelectedFill: .flat(color.selection),
                            nameType: system(14, .semibold)))
    }()

    /// The operations-console look of DESIGN.md.
    static let console: Theme = {
        let color = Colors(window: ink(0x090A0D), panel: ink(0x14151A), well: ink(0x0B0C10), hair: ink(0x26282F),
                           border: ink(0x383B44), foreground: ink(0xF5F5F9), secondary: ink(0xB7BAC6),
                           tertiary: ink(0x7E818C), focus: ink(0xB5D6FF),
                           working: ink(0xA8E0C0), attention: ink(0xF1C587), failure: ink(0xEC9B92),
                           selection: ink(0x283344), onAccent: ink(0x101825), live: ink(0xD67B6A))
        let type = TypeScale(title: system(14, .semibold), name: system(13, .medium), body: system(13), sub: system(11),
                             heading: mono(11.5, .semibold), state: mono(10.5, .semibold), data: mono(11, .medium),
                             mono: mono(11), label: mono(9.5, .semibold), fingerprint: mono(10.5), figure: mono(14, .semibold))
        return Theme(
            id: .console, name: "Console", color: color, contrast: .shared,
            material: Material(window: .opaque, windowFill: color.window, canvasFill: .flat(color.window),
                               opaqueCanvasFill: color.window),
            surface: Surface(
                panelFill: .flat(color.panel), panelEdge: color.hair,
                panelShadow: ThemeShadow(opacity: 0, radius: 0, y: 0),
                markFill: color.well, markEdge: color.border,
                fieldFill: color.well, fieldEdge: color.border,
                controlFill: .flat(color.window.opacity(0)), controlEdge: color.border, controlInk: color.foreground,
                primaryFill: .flat(color.focus), primaryEdge: color.focus,
                chipFill: color.well, tagFill: color.well, tagEdge: color.border,
                selectedFill: .flat(color.selection), selectedEdge: color.border,
                unselectedFill: color.well, unselectedEdge: color.hair,
                footerFill: color.well, headerFill: color.well,
                softInk: color.foreground, quietInk: color.secondary,
                attentionFill: color.attention.opacity(0.12), attentionEdge: color.attention.opacity(0.45),
                highlightFill: color.attention, highlightInk: color.onAccent,
                hitFill: color.foreground.opacity(0.06), hitMarker: color.focus,
                switchTint: color.working),
            style: Style(buttonShape: .rectangle, statusMark: .lamp, switchShape: .square),
            radius: Radius(tile: 2, control: 2, chip: 1),
            line: Line(hairline: 1, selectedMarker: 2, focusedField: 1.5),
            type: type,
            pageType: PageType(pageTitle: system(20, .semibold), detailTitle: type.title, sectionTitle: type.title,
                               groupTitle: type.title, control: mono(12, .medium), meta: type.sub),
            space: Space(sectionInset: 14, bandTop: 10, bandBottom: 12, sectionGap: 18,
                         controlHeight: 24, controlHeightLarge: 28, fieldHeight: 30, rowIcon: 28,
                         tabHeight: 34, chipHeightMin: 16, chipHeightMax: 18, pageInset: 24, rowHeight: 34,
                         statusDot: 6),
            // What the frame drew with before the roles existed.
            shell: Shell(navigationFill: color.well, navigationRule: 1, canvasRadius: 0,
                         railCell: 32, railCellRadius: 2, railCellFill: color.window.opacity(0),
                         railSelectedFill: .flat(color.selection), rowSelectedFill: .flat(color.selection),
                         rowSelectedEdge: color.border, rowMarker: 2, groupRule: 1, groupGap: 17,
                         groupType: type.heading, groupInk: color.secondary,
                         countType: type.label, countInk: color.foreground, countFill: color.hair,
                         crumbType: type.label, crumbInk: color.foreground),
            wall: Wall(headingType: type.heading, headingInk: color.secondary,
                       countType: type.heading, countInk: color.foreground, countFill: color.window.opacity(0),
                       countEdge: color.window.opacity(0), countRadius: 1,
                       groupTitleType: type.heading, groupNoteType: type.sub,
                       groupFill: color.panel, groupEdge: color.hair, groupRadius: 2),
            motion: Motion(fast: 0.10, standard: 0.18, slow: 0.25, pulse: 1.4, travel: 6, curve: .easeOut),
            // What the pages drew with before the roles existed.
            pageRoles: Page(regionEdge: color.hair, regionRule: 1, footFill: color.well,
                            headerInk: color.secondary, rowSelectedFill: .flat(color.selection), rowSelectedEdge: color.border,
                            rowMarker: 2, cardRadius: 2, cardFill: color.well, cardSelectedFill: .flat(color.selection),
                            nameType: type.data))
    }()

    /// "Two speeds": the foundations and the main-window frame of DESIGN.md "Quiet theme". The
    /// window is the frame and the content surface is one step up from it. Words are in the system face and sentence case;
    /// mono is for values. `tertiary` is lifted from the proposed #7E818C, which does not reach
    /// 4.5:1 on the content surface (ThemeTests measures both).
    static let quiet: Theme = {
        let white = ink(0xFFFFFF)
        let color = Colors(window: ink(0x16171B), panel: ink(0x1D1E23), well: ink(0x101114), hair: white.opacity(0.08),
                           border: ink(0x3D3F48), foreground: ink(0xECEDF1), secondary: ink(0xA6A9B4),
                           tertiary: ink(0x8C8F9A), focus: ink(0xB5D6FF),
                           working: ink(0xA8E0C0), attention: ink(0xF1C587), failure: ink(0xEC9B92),
                           selection: ink(0x283344), onAccent: ink(0x101825), live: ink(0xD67B6A))
        let clear = color.window.opacity(0)
        let type = TypeScale(title: system(14, .semibold), name: system(13, .medium), body: system(13), sub: system(12),
                             heading: system(12, .medium), state: system(13), data: mono(12),
                             mono: mono(12), label: system(12, .medium), fingerprint: mono(11), figure: mono(13, .medium))
        return Theme(
            id: .quiet, name: "Quiet", color: color, contrast: .shared,
            material: Material(window: .opaque, windowFill: color.window, canvasFill: .flat(color.panel),
                               opaqueCanvasFill: color.panel),
            surface: Surface(
                panelFill: .flat(color.panel), panelEdge: color.hair,
                panelShadow: ThemeShadow(opacity: 0, radius: 0, y: 0),
                markFill: white.opacity(0.06), markEdge: color.hair,
                fieldFill: color.well, fieldEdge: color.border,
                controlFill: .flat(clear), controlEdge: color.border, controlInk: color.foreground,
                primaryFill: .flat(color.focus), primaryEdge: color.focus,
                chipFill: white.opacity(0.06), tagFill: white.opacity(0.06), tagEdge: clear,
                selectedFill: .flat(white.opacity(0.07)), selectedEdge: color.border,
                unselectedFill: clear, unselectedEdge: color.hair,
                footerFill: color.window, headerFill: clear,
                softInk: color.secondary, quietInk: color.tertiary,
                attentionFill: color.attention.opacity(0.12), attentionEdge: color.attention.opacity(0.45),
                highlightFill: color.attention, highlightInk: color.onAccent,
                hitFill: white.opacity(0.04), hitMarker: color.focus,
                switchTint: color.working),
            // A state is a 7 pt dot and its word in body type; colour is kept for the state.
            // The page header's figures read in a line, its tabs sit on one hairline, and its crumb
            // and every column and fact label are in sentence case.
            style: Style(buttonShape: .rectangle, statusMark: .dot, switchShape: .native,
                         readoutForm: .line, tabForm: .underline, crumbCase: .sentence, labelCase: .sentence,
                         factsForm: .sentence),
            radius: Radius(tile: 12, control: 7, chip: 5),
            line: Line(hairline: 1, selectedMarker: 2, focusedField: 1.5),
            type: type,
            pageType: PageType(pageTitle: system(20, .semibold), detailTitle: type.title, sectionTitle: type.title,
                               groupTitle: type.title, control: system(13, .medium), meta: type.sub),
            space: Space(sectionInset: 16, bandTop: 12, bandBottom: 12, sectionGap: 24,
                         controlHeight: 26, controlHeightLarge: 30, fieldHeight: 32, rowIcon: 28,
                         tabHeight: 34, chipHeightMin: 18, chipHeightMax: 20, pageInset: 24, rowHeight: 34,
                         statusDot: 7),
            // The navigation sits on the window with no rule against the canvas, which is the
            // content surface with a rounded corner. A selected row is a wash and a selected mode
            // a soft `focus` wash; neither has a marker or an outline.
            shell: Shell(navigationFill: color.window, navigationRule: 0, canvasRadius: 12,
                         railCell: 28, railCellRadius: 8, railCellFill: white.opacity(0.04),
                         railSelectedFill: .flat(color.focus.opacity(0.16)), rowSelectedFill: .flat(white.opacity(0.07)),
                         rowSelectedEdge: clear, rowMarker: 0, groupRule: 0, groupGap: 12,
                         groupType: system(12, .medium), groupInk: color.tertiary,
                         countType: mono(12), countInk: color.tertiary, countFill: clear,
                         crumbType: system(12), crumbInk: color.tertiary),
            wall: Wall(headingType: system(13, .medium), headingInk: color.secondary,
                       countType: mono(12), countInk: color.tertiary, countFill: clear,
                       countEdge: clear, countRadius: 5,
                       groupTitleType: system(12, .medium), groupNoteType: type.sub,
                       groupFill: white.opacity(0.03), groupEdge: color.hair, groupRadius: 12),
            motion: Motion(fast: 0.10, standard: 0.18, slow: 0.25, pulse: 1.4, travel: 6, curve: .easeOut),
            // A region is open on the content surface: no outline, no rule under its heading or
            // over its foot, and no band at the foot. Rows keep their hairlines. A selected row
            // is the wash with the 2 pt `focus` marker, which carries the selection where the
            // wash alone is too faint to. Column names are in `tertiary`. A board card is one
            // faint step up from the surface, with 8 pt corners. A member's or a worker's name
            // is in the system face, as every other name in a table is.
            pageRoles: Page(regionEdge: clear, regionRule: 0, footFill: clear,
                            headerInk: color.tertiary, rowSelectedFill: .flat(white.opacity(0.07)), rowSelectedEdge: clear,
                            rowMarker: 2, cardRadius: 8, cardFill: white.opacity(0.04),
                            cardSelectedFill: .flat(white.opacity(0.09)), nameType: type.name))
    }()
}
