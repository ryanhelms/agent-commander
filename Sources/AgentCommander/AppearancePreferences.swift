import SwiftUI

// ATOMIC LEVEL: Organisms (the Appearance plugin's sections of the Preferences page).
//
//   PreferenceSystemAppearanceSection   the macOS display settings the page follows
//   PreferenceThemeSection              one ThemeChoiceCard per registered theme, and its notes
//   PreferenceLayoutSection             one LayoutChoiceCard per registered layout, and its notes
//
// The Appearance plugin lists them (AppearanceSystemPlugin.swift); the page draws them in the
// registry's order (ShellPreferences.swift). Each takes values and emits the choice.

/// The system's reduced-transparency and contrast settings, as the page is drawn with them.
struct PreferenceSystemAppearanceSection: View {
    @Environment(\.theme) private var theme
    @Environment(\.usesOpaqueSurfaces) private var opaqueSurfaces
    @Environment(\.usesStrongContrast) private var strongContrast

    var body: some View {
        HStack(spacing: Space.l) {
            IconTile(symbol: "desktopcomputer", size: 44)
            VStack(alignment: .leading, spacing: Space.xs) {
                Text("System appearance").themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                Text("Follows macOS display settings").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            }
            Spacer(minLength: Space.m)
            systemState("Reduce Transparency", isOn: opaqueSurfaces)
            systemState("Increase Contrast", isOn: strongContrast)
        }
        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, theme.space.bandTop - 4)
        .themePanel()
    }

    private func systemState(_ name: String, isOn: Bool) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(name).themeType(theme.pageType.meta).foregroundStyle(.theme(\.color.secondary))
            Label(isOn ? "On" : "Off", systemImage: isOn ? "checkmark" : "minus")
                .themeType(theme.type.state).foregroundStyle(.theme(\.color.foreground))
        }
        .padding(.horizontal, 18)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(name) is \(isOn ? "on" : "off")")
    }
}

/// Appearance: the theme.
struct PreferenceThemeSection: View {
    let context: PreferencesContext

    @Environment(\.theme) private var theme
    @Environment(\.themeOffer) private var themeOffer

    var body: some View {
        PreferenceSectionHeading("Appearance", "Theme", note: "This Mac", symbol: "desktopcomputer")
        themeChoices
        if context.themes == nil, themeOffer.choiceIsMissing, !ThemeChoice.isFixedByLaunchArgument {
            Label("The theme you chose isn’t installed now, so Commander shows \(theme.name). Your choice returns when its plugin does.",
                  systemImage: "paintbrush")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                .accessibilityIdentifier("theme-missing-note")
        }
        Label("Consoles, terminals and the pretty view look the same in every theme.", systemImage: "terminal")
            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
        if ThemeChoice.isFixedByLaunchArgument {
            Label("This run was launched with a theme argument, so the theme stays as it is until the app is opened without it.",
                  systemImage: "lock")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                .accessibilityIdentifier("theme-fixed-note")
        }
    }

    /// One card per registered theme, two to a row. A last card on its own keeps a column's width.
    private var themeChoices: some View {
        let options = context.themes ?? themeOffer.options
        let rows = stride(from: 0, to: options.count, by: 2).map { Array(options[$0..<min($0 + 2, options.count)]) }
        return VStack(spacing: 14) {
            ForEach(rows, id: \.first?.id) { row in
                HStack(alignment: .top, spacing: 14) {
                    ForEach(row) { option in
                        ThemeChoiceCard(option: option, isSelected: option.id == theme.id) { context.chooseTheme(option.id) }
                    }
                    if row.count == 1, options.count > 1 { Color.clear.frame(maxWidth: .infinity, maxHeight: 0) }
                }
            }
        }
    }
}

/// Navigation: the layout.
struct PreferenceLayoutSection: View {
    let choose: (LayoutID) -> Void

    @Environment(\.theme) private var theme
    @Environment(\.layoutOffer) private var layoutOffer

    var body: some View {
        PreferenceSectionHeading("Navigation", "Layout", note: "This Mac", symbol: "desktopcomputer")
        layoutChoices
        if layoutOffer.choiceIsMissing {
            Label("The layout you chose isn’t installed now, so Commander shows the mode rail. Your choice returns when its plugin does.",
                  systemImage: "sidebar.left")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                .accessibilityIdentifier("layout-missing-note")
        }
        Label("Every layout lists the same places. ⌥⌘1 to ⌥⌘7 open the same modes in each.", systemImage: "keyboard")
            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
    }

    /// One card per registered layout, two to a row, as the themes are.
    private var layoutChoices: some View {
        let options = layoutOffer.options
        let rows = stride(from: 0, to: options.count, by: 2).map { Array(options[$0..<min($0 + 2, options.count)]) }
        return VStack(spacing: 14) {
            ForEach(rows, id: \.first?.id) { row in
                HStack(alignment: .top, spacing: 14) {
                    ForEach(row) { option in
                        LayoutChoiceCard(option: option, isSelected: option.id == layoutOffer.current) { choose(option.id) }
                    }
                    if row.count == 1, options.count > 1 { Color.clear.frame(maxWidth: .infinity, maxHeight: 0) }
                }
            }
        }
    }
}
