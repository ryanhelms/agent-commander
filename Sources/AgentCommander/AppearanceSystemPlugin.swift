import SwiftUI

// ATOMIC LEVEL: Values (the Appearance system plugin).
// What Appearance contributes, in one place. It has no place of its own: it offers the built-in
// themes, as the tokens in ThemeTokens.swift hold them, and the host's three navigation
// templates as layouts. Preferences lists them first, and they draw with the service stopped.
// It also adds the sections of Preferences that choose them (AppearancePreferences.swift).
// Themes merge by the rules in ThemeContributions.swift and layouts by the rules in
// LayoutContributions.swift.

struct AppearanceSystemPlugin: CommanderSystemPlugin {
    let id = "commander.appearance"
    let name = "Appearance"

    var themes: [ThemeContribution] {
        [ThemeContribution(theme: .blackGlass, detail: "Glass navigation, rounded cards and soft depth."),
         ThemeContribution(theme: .console, detail: "Hairline grids, square corners and monospaced data."),
         ThemeContribution(theme: .quiet, detail: "A lifted reading surface, soft corners and sentence-case type.")]
    }

    /// The mode rail comes first: it is the layout until the person chooses another.
    var layouts: [LayoutContribution] {
        [LayoutContribution(id: .modeRail, title: NavigationTemplate.modeRail.title, layout: NavigationLayout(template: .modeRail),
                            detail: "A rail of modes beside the chosen mode’s places."),
         LayoutContribution(id: .groupedSidebar, title: NavigationTemplate.groupedSidebar.title,
                            layout: NavigationLayout(template: .groupedSidebar),
                            detail: "Every place in one list, grouped as the modes group them."),
         LayoutContribution(id: .needsYouFirst, title: NavigationTemplate.needsYouFirst.title,
                            layout: NavigationLayout(template: .needsYouFirst),
                            detail: "The inbox pinned on top, groups that fold, and your presence at the foot.")]
    }

    // MARK: Preference sections

    /// The system's display settings where the page shows them, then the theme, then the layout
    /// where a window follows the choice. They open the page.
    var preferenceSections: [PreferenceSectionContribution] {
        [PreferenceSectionContribution("\(id).system", title: "System appearance", order: 100) { context in
            context.showsSystemAppearance ? AnyView(PreferenceSystemAppearanceSection()) : nil
        },
         PreferenceSectionContribution("\(id).theme", title: "Theme", order: 200) { AnyView(PreferenceThemeSection(context: $0)) },
         PreferenceSectionContribution("\(id).layout", title: "Layout", order: 300) { context in
             context.chooseLayout.map { AnyView(PreferenceLayoutSection(choose: $0)) }
         }]
    }
}
