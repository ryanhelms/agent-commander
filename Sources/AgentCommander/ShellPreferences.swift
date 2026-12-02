import SwiftUI

// ATOMIC LEVEL: Values (main-window shell, the preference sections point).
// The Preferences page is assembled from the sections system plugins contribute. A plugin adds
// a section by listing it in its `preferenceSections`; the page (SetupPages.swift) names none.
// This is the `preferences.sections` point (design/PLUGIN-PLATFORM.md) for system plugins. A
// third-party section, drawn from a JSON Schema, is not built yet.
//
//   PreferencesContext             what a section reads: the values the window gives the page,
//                                  and the choices the page emits
//   PreferenceSectionContribution  one section: its ID, navigation title, order, and builder
//   ContributionRegistry.preferenceSections   every section, by the ordering rule
//
// The ordering rule:
//   1. Sections run by `order`, then by registration: system plugins in order, then each
//      plugin's sections in its own. A section without an order follows those that have one.
//   2. A section ID is taken once, and it starts with its plugin's ID.
//   3. A builder that returns nil has nothing to draw now (Layout where no window follows the
//      choice, Recording where it can't be set), and the page leaves the section out.
//
// A section's views join the page's own column, one beside the next, so a section spaces its
// heading, controls and notes exactly as the page's other sections do.

/// What a preference section reads.
@MainActor struct PreferencesContext {
    var projectName: String
    /// How long recordings are kept when the page opens.
    var retention: String
    var retentionOptions: [String]
    /// Shown when the page is drawn with the system's reduced-transparency and contrast settings.
    var showsSystemAppearance: Bool
    var presentation: AttentionPresentation
    var choosePresentation: (AttentionPresentation) -> Void
    /// The themes on offer. Nil lists whatever is registered (`\.themeOffer`). The current one
    /// comes from the environment.
    var themes: [ThemeContribution]? = nil
    var chooseTheme: (ThemeID) -> Void = { _ in }
    /// Chooses a navigation layout. Nil leaves the Layout section out: a page drawn where no
    /// window follows the choice.
    var chooseLayout: ((LayoutID) -> Void)? = nil
    /// The presentations on offer. The live window offers the ones the cockpit can show.
    var presentations = AttentionPresentation.allCases
    /// Recording and retention are shown only where they can be set.
    var showsRecording = true
    /// Opens the app's own Settings window (launch settings), where there is one.
    var openAppSettings: (() -> Void)? = nil
}

/// One section of the Preferences page.
struct PreferenceSectionContribution: Identifiable, Sendable {
    /// The section's ID, under its plugin's ID.
    let id: String
    /// The name used to jump to the section when its builder produces a view.
    let title: String
    /// Position in the page. A section without one follows those that have one.
    var order: Int? = nil
    /// The section for the page's context. Nil when the section has nothing to draw now.
    let build: @MainActor @Sendable (PreferencesContext) -> AnyView?

    init(_ id: String, title: String, order: Int? = nil,
         build: @escaping @MainActor @Sendable (PreferencesContext) -> AnyView?) {
        self.id = id
        self.title = title
        self.order = order
        self.build = build
    }
}

extension ContributionRegistry {
    /// Every preference section, by the ordering rule at the top of this file.
    var preferenceSections: [PreferenceSectionContribution] {
        var taken = Set<String>()
        let sections = systemPlugins.flatMap { plugin in
            plugin.preferenceSections.filter { $0.id.hasPrefix(plugin.id + ".") && taken.insert($0.id).inserted }
        }
        return sections.enumerated().sorted {
            let (a, b) = ($0.element.order ?? .max, $1.element.order ?? .max)
            return a != b ? a < b : $0.offset < $1.offset
        }.map(\.element)
    }
}
