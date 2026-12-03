import AppKit
import SwiftUI

// ATOMIC LEVEL: Tokens (theme layer).
// `ThemeRole` is the role layer the shared vocabulary draws with (ThemeVocabulary.swift). Each
// token names a role of the app theme (ThemeTokens.swift) and is resolved from
// `@Environment(\.theme)` where it is drawn, so the tray, the hosted composers, the pages and the
// wall follow the theme the person chose. Nothing here asks which theme is active.
//
//   Colour     `ThemeRole.focus` is a `Color` that resolves its role in the environment.
//   Fill       `ThemeRole.panelFill` is a shape style for a surface that may be a gradient.
//   Type       `ThemeRole.sub` is a `ThemeRoleType`; `.font(ThemeRole.sub)` sets the
//              face, size, weight, tracking and case of that role in the current theme.
//   Shape      a view reads `@Environment(\.theme)` and asks it for `trayTile`, `trayControl`,
//              `trayChip` or `controlShape`.
//   Space      a view reads `theme.space`.
//   Layout     `ThemeLayout.fieldHeight` is the standard field's height.

/// A colour role of the app theme, resolved where it is drawn. Increase Contrast swaps the rule
/// and outline roles as `ThemeInk` does.
struct ThemeRoleInk: ShapeStyle, Hashable {
    let role: KeyPath<Theme, ThemeColor> & Sendable

    func resolve(in environment: EnvironmentValues) -> Color.Resolved {
        ThemeInk(role: role).resolve(in: environment).resolve(in: environment)
    }

    static func == (left: ThemeRoleInk, right: ThemeRoleInk) -> Bool { left.role == right.role }
    func hash(into hasher: inout Hasher) { hasher.combine(role) }
}

/// A surface role of the app theme that may be a gradient, resolved where it is drawn.
struct ThemeRoleFill: ShapeStyle {
    let role: KeyPath<Theme, ThemeFill> & Sendable

    func resolve(in environment: EnvironmentValues) -> AnyShapeStyle {
        environment.theme[keyPath: role].style
    }
}

/// A type role of the app theme. `.font(_:)` resolves it where it is drawn.
struct ThemeRoleType: Sendable {
    let role: KeyPath<Theme, ThemeFont> & Sendable
    var digits = false

    /// Figures of equal width, so a ticking value doesn't shift.
    func monospacedDigit() -> ThemeRoleType { ThemeRoleType(role: role, digits: true) }

    /// The role's font in one theme, for a caller that needs a `Font` value.
    func font(in theme: Theme) -> Font {
        let font = theme[keyPath: role].font
        return digits ? font.monospacedDigit() : font
    }
}

private struct ThemeRoleTypeModifier: ViewModifier {
    @Environment(\.theme) private var theme
    let type: ThemeRoleType

    nonisolated init(type: ThemeRoleType) { self.type = type }

    func body(content: Content) -> some View {
        let role = theme[keyPath: type.role]
        // A role with no tracking and no case leaves both as the view inherited them.
        if role.tracking == 0, !role.uppercase {
            content.font(type.font(in: theme))
        } else {
            content.font(type.font(in: theme)).tracking(role.tracking).textCase(role.uppercase ? .uppercase : nil)
        }
    }
}

extension View {
    /// Sets a tray type role in the current theme.
    nonisolated func font(_ type: ThemeRoleType) -> some View { modifier(ThemeRoleTypeModifier(type: type)) }
}

enum ThemeRole {
    private static func ink(_ role: KeyPath<Theme, ThemeColor> & Sendable) -> Color { Color(ThemeRoleInk(role: role)) }
    private static func type(_ role: KeyPath<Theme, ThemeFont> & Sendable) -> ThemeRoleType { ThemeRoleType(role: role) }

    // DESIGN.md section 2 "Colour": roles every theme has.
    static let panel = ink(\.color.panel)
    static let well = ink(\.color.well)
    static let border = ink(\.color.border)
    static let hair = ink(\.color.hair)
    static let foreground = ink(\.color.foreground)
    static let secondary = ink(\.color.secondary)
    /// Crumbs, group names and quiet counts. Increase Contrast draws it as `secondary`.
    static let tertiary = ink(\.color.tertiary)
    static let focus = ink(\.color.focus)
    static let working = ink(\.color.working)
    static let attention = ink(\.color.attention)
    static let failure = ink(\.color.failure)
    static let selection = ink(\.color.selection)
    static let onAccent = ink(\.color.onAccent)

    // What each tray surface is made of. In console these are the roles above; another theme
    // gives them its own values.
    /// A raised region: the tray itself, a hosted composer, the zoom.
    static let panelFill = ThemeRoleFill(role: \.surface.panelFill)
    static let panelEdge = ink(\.surface.panelEdge)
    /// The square mark and the avatar.
    static let markFill = ink(\.surface.markFill)
    static let markEdge = ink(\.surface.markEdge)
    /// A field, a text area and a sunken block.
    static let fieldFill = ink(\.surface.fieldFill)
    static let fieldEdge = ink(\.surface.fieldEdge)
    /// A standard control and the one primary action.
    static let controlFill = ThemeRoleFill(role: \.surface.controlFill)
    static let controlEdge = ink(\.surface.controlEdge)
    static let controlInk = ink(\.surface.controlInk)
    static let primaryFill = ThemeRoleFill(role: \.surface.primaryFill)
    static let primaryEdge = ink(\.surface.primaryEdge)
    /// A chip or a badge outline.
    static let tagEdge = ink(\.surface.tagEdge)
    /// An unselected tab.
    static let unselectedFill = ink(\.surface.unselectedFill)
    /// The footer, the status strip and a table header.
    static let footerFill = ink(\.surface.footerFill)
    static let headerFill = ink(\.surface.headerFill)
    /// A hot count.
    static let highlightFill = ink(\.surface.highlightFill)
    static let highlightInk = ink(\.surface.highlightInk)
    /// The wall's group of remote workers.
    static let groupFill = ink(\.wall.groupFill)
    static let groupEdge = ink(\.wall.groupEdge)

    /// The console theme's section inset, for a caller that can't read the environment. A view
    /// reads `theme.space.sectionInset`.
    static let sectionInset = Theme.console.space.sectionInset

    // Prose is set in the system face; anything that is data, a state or a count is monospaced.
    static let title = type(\.type.title)
    static let body = type(\.type.body)
    static let name = type(\.type.name)
    static let heading = type(\.type.heading)
    static let state = type(\.type.state)
    static let sub = type(\.type.sub)
    static let mono = type(\.type.mono)
    static let data = type(\.type.data)
    static let label = type(\.type.label)
    static let fingerprint = type(\.type.fingerprint)
    static let figure = type(\.type.figure)
    /// The wall group's title and the note beside it.
    static let groupTitle = type(\.wall.groupTitleType)
    static let groupNote = type(\.wall.groupNoteType)

    /// tokens.json color.harness.swatch: mint, sky, pink, lime.
    static let swatches = [Color(hex: 0x4ADE80), Color(hex: 0x38BDF8), Color(hex: 0xF472B6), Color(hex: 0xA3E635)]

    /// A server's colour. The contract carries none in increment 1, so it follows from the ID and
    /// stays the same across launches.
    static func swatch(for serverID: String) -> Color {
        var hash: UInt32 = 2_166_136_261
        for byte in serverID.utf8 { hash = (hash ^ UInt32(byte)) &* 16_777_619 }
        return swatches[Int(hash % UInt32(swatches.count))]
    }
}

extension Theme {
    /// The outline of a whole region: the zoom, a group, the panel on its stage.
    var trayTile: RoundedRectangle { RoundedRectangle(cornerRadius: radius.tile, style: .continuous) }
    /// The outline of a field, a notice, a sunken block or joined cells.
    var trayControl: RoundedRectangle { RoundedRectangle(cornerRadius: radius.control, style: .continuous) }
    /// The outline of a chip, a badge or a mark.
    var trayChip: RoundedRectangle { RoundedRectangle(cornerRadius: radius.chip, style: .continuous) }

    /// The tray button's type: the theme's control face, one point smaller unless the button is large.
    func trayButtonType(large: Bool, primary: Bool) -> Font {
        let control = pageType.control
        return ThemeFont(face: control.face, size: control.size - (large ? 0 : 1),
                         weight: primary ? .semibold : control.weight).font
    }
}

/// Sizes the vocabulary's components share.
enum ThemeLayout {
    /// The standard field's height. A theme's own field height replaces it where it is drawn.
    static let fieldHeight: CGFloat = 30
}
