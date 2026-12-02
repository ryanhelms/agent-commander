import SwiftUI

// ATOMIC LEVEL: Foundations (theme layer).
// How a Theme reaches views: the `\.theme` environment value, the persisted choice, and the
// shape styles that resolve a colour role in the current theme with Increase Contrast applied.

private struct ThemeKey: EnvironmentKey {
    static let defaultValue = Theme.blackGlass
}

extension EnvironmentValues {
    /// The app-wide theme. Black glass unless a root sets another.
    var theme: Theme {
        get { self[ThemeKey.self] }
        set { self[ThemeKey.self] = newValue }
    }
}

/// The person's theme choice, kept in user defaults under `appearance.theme` as the theme's ID.
/// Console until they choose. The stored ID is never rewritten when its theme is not registered:
/// the catalog draws the built-in default meanwhile, and the theme is back when its plugin is.
enum ThemeChoice {
    static let key = "appearance.theme"
    static let fallback = ThemeID.console

    /// The chosen ID, whether or not a theme is registered under it now.
    static func id(for stored: String?) -> ThemeID {
        stored.flatMap { $0.isEmpty ? nil : ThemeID(rawValue: $0) } ?? fallback
    }

    static func stored(in defaults: UserDefaults = .standard) -> ThemeID {
        id(for: defaults.string(forKey: key))
    }

    /// The theme was named on the command line (`-appearance.theme console`). A launch argument
    /// outranks the stored choice for the whole run, so choosing a theme changes nothing until
    /// the app is opened without it.
    static var isFixedByLaunchArgument: Bool {
        UserDefaults.standard.volatileDomain(forName: UserDefaults.argumentDomain)[key] != nil
    }

    static func select(_ id: ThemeID, in defaults: UserDefaults = .standard) {
        defaults.set(id.rawValue, forKey: key)
    }
}

/// The themes on offer and the person's choice among them, for the view that lets them choose.
struct ThemeOffer: Equatable, Sendable {
    var options: [ThemeContribution] = ThemeCatalog.system.options
    /// The stored choice. It may name a theme that is not registered now.
    var choice = ThemeChoice.fallback

    /// The chosen theme is not registered, so the built-in default is drawn in its place.
    var choiceIsMissing: Bool { !options.contains { $0.id == choice } }
}

private struct ThemeOfferKey: EnvironmentKey {
    static let defaultValue = ThemeOffer()
}

extension EnvironmentValues {
    /// The registered themes and the stored choice. The system themes unless a root sets more.
    var themeOffer: ThemeOffer {
        get { self[ThemeOfferKey.self] }
        set { self[ThemeOfferKey.self] = newValue }
    }
}

/// Puts the chosen theme and navigation layout in the environment and follows both choices and
/// what is registered while the app runs. Without a mirror only the system themes and layouts
/// are on offer.
struct AppThemeRoot: ViewModifier {
    let mirror: ContributionMirror?
    @AppStorage(ThemeChoice.key) private var stored = ThemeChoice.fallback.rawValue
    @AppStorage(LayoutChoice.key) private var storedLayout = LayoutChoice.fallback.rawValue

    func body(content: Content) -> some View {
        let catalog = mirror?.themes ?? .system
        let choice = ThemeChoice.id(for: stored)
        let layouts = mirror?.layouts ?? .system
        let layout = LayoutChoice.id(for: storedLayout)
        content.environment(\.theme, catalog.theme(for: choice))
            .environment(\.themeOffer, ThemeOffer(options: catalog.options, choice: choice))
            .environment(\.navigationLayout, layouts.layout(for: layout))
            .environment(\.layoutOffer, LayoutOffer(options: layouts.options, choice: layout))
    }
}

extension View {
    /// Applies the persisted theme and layout choices to everything below, from what the mirror holds.
    func appTheme(_ mirror: ContributionMirror? = nil) -> some View { modifier(AppThemeRoot(mirror: mirror)) }
}

// MARK: - Inks

/// A colour role of the current theme. Increase Contrast swaps the secondary ink for
/// `strongSecondary` and every rule or outline role for `strongBorder`, as tokens.json
/// "appearanceOverrides" requires. It also raises the tertiary ink one step, to `secondary`, and a
/// group, count or crumb ink of the main window's frame with the quiet ink it holds.
struct ThemeInk: ShapeStyle {
    let role: KeyPath<Theme, ThemeColor> & Sendable

    func resolve(in environment: EnvironmentValues) -> Color {
        let theme = environment.theme
        if environment.usesStrongContrast {
            if role == \Theme.color.secondary { return theme.contrast.strongSecondary.color }
            if role == \Theme.color.tertiary { return theme.color.secondary.color }
            if Self.isOutline(role) { return theme.contrast.strongBorder.color }
            // A shell ink that holds one of the two quiet inks is raised as that ink is.
            if Self.isShellInk(role) {
                let value = theme[keyPath: role]
                if value == theme.color.secondary { return theme.contrast.strongSecondary.color }
                if value == theme.color.tertiary { return theme.color.secondary.color }
            }
        }
        return theme[keyPath: role].color
    }

    static func isShellInk(_ role: KeyPath<Theme, ThemeColor>) -> Bool {
        role == \Theme.shell.groupInk || role == \Theme.shell.countInk || role == \Theme.shell.crumbInk
            // A table's column names are raised the same way.
            || role == \Theme.page.headerInk
    }

    static func isOutline(_ role: KeyPath<Theme, ThemeColor>) -> Bool {
        role == \Theme.color.hair || role == \Theme.color.border || role == \Theme.surface.panelEdge
            || role == \Theme.surface.markEdge || role == \Theme.surface.unselectedEdge
            || role == \Theme.surface.fieldEdge || role == \Theme.surface.controlEdge || role == \Theme.surface.tagEdge
            || role == \Theme.wall.groupEdge || role == \Theme.page.regionEdge
    }
}

extension ShapeStyle where Self == ThemeInk {
    static func theme(_ role: KeyPath<Theme, ThemeColor> & Sendable) -> ThemeInk { ThemeInk(role: role) }
}

extension Tone {
    /// The tone's colour role in a theme.
    var role: KeyPath<Theme, ThemeColor> & Sendable {
        switch self {
        case .working: \Theme.color.working
        case .attention: \Theme.color.attention
        case .failure: \Theme.color.failure
        case .focus: \Theme.color.focus
        case .neutral: \Theme.color.secondary
        }
    }
}

// MARK: - Type

extension View {
    /// Sets a type role: face, size, weight, tracking and case.
    func themeType(_ font: ThemeFont) -> some View {
        self.font(font.font).tracking(font.tracking).textCase(font.uppercase ? .uppercase : nil)
    }
}

extension Theme {
    /// The outline of a button or filter: a capsule or a rectangle with the control radius.
    var controlShape: RoundedRectangle {
        switch style.buttonShape {
        case .capsule: RoundedRectangle(cornerRadius: 999, style: .circular)
        case .rectangle: RoundedRectangle(cornerRadius: radius.control, style: .continuous)
        }
    }
}
