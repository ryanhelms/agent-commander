import SwiftUI

// ATOMIC LEVEL: Foundations (main-window shell, layouts as contributions). No component is
// defined here. A navigation layout reaches the app through the contribution registry (plugin
// platform, item 2.4), in the same shape as a theme (ThemeContributions.swift).
//
//   NavigationTemplate            one of the host's three navigation templates
//   LayoutDensity                 how closely the navigation's rows sit
//   NavigationLayout              a template at a density: the value the window draws. A
//                                 third party's own template is its `arrangement`
//                                 (LayoutArrangement.swift)
//   LayoutContribution            one layout on offer: its ID, title and a line that describes it
//   LayoutCatalog                 the layouts registered now, in the order Preferences lists
//                                 them, and the layout in force for a stored choice
//   ContributionRegistry.layouts  the merge of system and third-party layouts
//   LayoutChoice                  the stored choice, kept as the layout's ID
//   LayoutOffer                   the registered layouts and the choice, for the view that lets
//                                 the person choose
//
// The rules:
//   1. System layouts come first, in registration order. They are compiled in, so they draw with
//      the service stopped.
//   2. Third-party layouts follow, by plugin name and then plugin ID, each plugin's in the order
//      the service sent them. They come from the mirror, so the cached ones draw offline.
//   3. An ID is taken once. System layouts claim theirs first; a later duplicate is left out, and
//      so is a third-party layout whose ID is neither its plugin's ID nor starts with it and a dot.
//   4. A third-party layout names one of the host's templates, or brings a template file whose
//      contents the service sends as the entry's arrangement (item 3.6). An entry with both, with
//      a file and no contents, or with contents that break an arrangement rule is left out.
//   5. A stored choice that names no registered layout draws the mode rail. The stored choice is
//      left as it is, so the layout is back when its plugin is.

/// A navigation template the host draws.
enum NavigationTemplate: String, CaseIterable, Sendable {
    /// Every place in one grouped list (`ShellSidebarGrouped`).
    case groupedSidebar = "grouped-sidebar"
    /// A rail of modes beside the chosen mode's places (`ShellModeRail`).
    case modeRail = "mode-rail"
    /// The inbox pinned on top, folding groups, and the person at the foot (`ShellNeedsYouSidebar`).
    case needsYouFirst = "needs-you-first"

    var title: String {
        switch self {
        case .groupedSidebar: "Grouped sidebar"
        case .modeRail: "Mode rail"
        case .needsYouFirst: "Needs you first"
        }
    }
}

/// How closely the navigation's rows sit. Comfortable is the size every template was drawn at.
enum LayoutDensity: String, CaseIterable, Sendable {
    case comfortable, compact
}

/// A template at a density.
struct NavigationLayout: Equatable, Sendable {
    /// The host template drawn while `arrangement` is nil.
    var template = NavigationTemplate.modeRail
    var density = LayoutDensity.comfortable
    /// A third party's own template. When set, the window draws it in place of `template`.
    var arrangement: NavigationArrangement? = nil
}

/// A layout's ID: a system layout's under `commander.`, a third party's under its plugin's ID.
struct LayoutID: RawRepresentable, Hashable, Identifiable, Sendable {
    let rawValue: String

    init(rawValue: String) { self.rawValue = rawValue }

    var id: String { rawValue }

    static let modeRail = LayoutID(rawValue: "commander.mode-rail")
    static let groupedSidebar = LayoutID(rawValue: "commander.grouped-sidebar")
    static let needsYouFirst = LayoutID(rawValue: "commander.needs-you-first")
}

/// One layout on offer.
struct LayoutContribution: Identifiable, Equatable, Sendable {
    let id: LayoutID
    var title: String
    var layout: NavigationLayout
    /// What the layout looks like or where it comes from, for the person choosing it.
    var detail: String
}

/// The layouts registered now.
struct LayoutCatalog: Equatable, Sendable {
    /// In the order Preferences lists them.
    let options: [LayoutContribution]

    init(options: [LayoutContribution]) { self.options = options }

    init(registry: ContributionRegistry) { self.init(options: registry.layouts) }

    /// The system layouts only: what the app offers before the mirror has anything.
    static let system = LayoutCatalog(registry: .system)

    func holds(_ id: LayoutID) -> Bool { options.contains { $0.id == id } }

    /// The layout to draw for a choice: the chosen one while it is registered, the mode rail
    /// otherwise.
    func layout(for choice: LayoutID) -> NavigationLayout {
        options.first { $0.id == choice }?.layout ?? options.first { $0.id == LayoutChoice.fallback }?.layout ?? NavigationLayout()
    }
}

extension ContributionRegistry {
    /// The point whose entries are layouts.
    static let layoutsPoint = "layouts"

    /// A third-party contribution's ID belongs to its plugin: the plugin's own ID, or one that
    /// starts with it and a dot. The service checks the same at install.
    static func owns(_ plugin: String, _ id: String) -> Bool { id == plugin || id.hasPrefix(plugin + ".") }

    /// Every registered layout, by the rules at the top of this file.
    var layouts: [LayoutContribution] {
        var taken = Set<LayoutID>()
        var result = systemPlugins.flatMap(\.layouts).filter { taken.insert($0.id).inserted }
        let plugins = thirdParty.sorted {
            let byName = $0.name.localizedCaseInsensitiveCompare($1.name)
            return byName == .orderedSame ? $0.id < $1.id : byName == .orderedAscending
        }
        for plugin in plugins {
            for value in plugin.points[Self.layoutsPoint] ?? [] {
                guard let entry = Self.layoutEntry(value), Self.owns(plugin.id, entry.id),
                      let density = LayoutDensity(rawValue: entry.density.rawValue),
                      let (layout, look) = Self.layout(entry, density),
                      taken.insert(LayoutID(rawValue: entry.id)).inserted else { continue }
                result.append(LayoutContribution(id: LayoutID(rawValue: entry.id), title: entry.title, layout: layout,
                                                 detail: "\(look) From the \(plugin.name) plugin."))
            }
        }
        return result
    }

    /// The layout an entry asks for and the sentence that describes it. Nil when the entry names
    /// no host template and brings no arrangement the host can draw, or has both.
    private static func layout(_ entry: ContractLayout, _ density: LayoutDensity) -> (NavigationLayout, String)? {
        let compact = density == .compact
        switch (entry.template, entry.templateFile, entry.arrangement) {
        case (let template?, nil, nil):
            guard let template = NavigationTemplate(rawValue: template.rawValue) else { return nil }
            return (NavigationLayout(template: template, density: density), compact ? "\(template.title), compact." : "\(template.title).")
        case (nil, _?, let contract?):
            guard let arrangement = NavigationArrangement(contract) else { return nil }
            // The nearest host template, for anything that asks which one: it is never drawn.
            let nearest: NavigationTemplate = arrangement.has(.modeRail) ? .modeRail : (arrangement.has(.inbox) ? .needsYouFirst : .groupedSidebar)
            return (NavigationLayout(template: nearest, density: density, arrangement: arrangement),
                    compact ? "\(arrangement.summary). Compact." : "\(arrangement.summary).")
        default:
            return nil
        }
    }

    private static func layoutEntry(_ value: ContractJSON) -> ContractLayout? {
        guard let data = try? JSONEncoder().encode(value) else { return nil }
        return try? JSONDecoder().decode(ContractLayout.self, from: data)
    }
}

// MARK: - The choice

/// The person's layout choice, kept in user defaults under `appearance.layout` as the layout's
/// ID. The mode rail until they choose. The stored ID is never rewritten when its layout is not
/// registered: the catalog draws the mode rail meanwhile, and the layout is back when its plugin is.
enum LayoutChoice {
    static let key = "appearance.layout"
    static let fallback = LayoutID.modeRail

    /// The chosen ID, whether or not a layout is registered under it now.
    static func id(for stored: String?) -> LayoutID {
        stored.flatMap { $0.isEmpty ? nil : LayoutID(rawValue: $0) } ?? fallback
    }

    static func stored(in defaults: UserDefaults = .standard) -> LayoutID {
        id(for: defaults.string(forKey: key))
    }

    static func select(_ id: LayoutID, in defaults: UserDefaults = .standard) {
        defaults.set(id.rawValue, forKey: key)
    }
}

/// The layouts on offer and the person's choice among them, for the view that lets them choose.
struct LayoutOffer: Equatable, Sendable {
    var options: [LayoutContribution] = LayoutCatalog.system.options
    /// The stored choice. It may name a layout that is not registered now.
    var choice = LayoutChoice.fallback

    /// The chosen layout is not registered, so the mode rail is drawn in its place.
    var choiceIsMissing: Bool { !options.contains { $0.id == choice } }

    /// The option in force: the chosen one, or the mode rail while the choice is missing.
    var current: LayoutID { choiceIsMissing ? LayoutChoice.fallback : choice }
}

private struct NavigationLayoutKey: EnvironmentKey {
    static let defaultValue = NavigationLayout()
}

private struct LayoutOfferKey: EnvironmentKey {
    static let defaultValue = LayoutOffer()
}

extension EnvironmentValues {
    /// The navigation layout in force. The comfortable mode rail unless a root sets another.
    var navigationLayout: NavigationLayout {
        get { self[NavigationLayoutKey.self] }
        set { self[NavigationLayoutKey.self] = newValue }
    }

    /// The registered layouts and the stored choice. The system layouts unless a root sets more.
    var layoutOffer: LayoutOffer {
        get { self[LayoutOfferKey.self] }
        set { self[LayoutOfferKey.self] = newValue }
    }
}
