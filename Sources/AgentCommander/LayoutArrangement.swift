import Foundation

// ATOMIC LEVEL: Values (main-window shell, declarative navigation templates). No component is
// defined here. A third-party layout may bring a template of its own (plugin platform, item
// 3.6): a small description that arranges the host's navigation parts. The service checks it at
// install and sends its contents in the layouts entry's `arrangement`
// (plugin-api/layout-arrangement.schema.json). The format is provisional until it is approved.
//
//   NavigationPart         one host part a template can place
//   NavigationArrangement  a checked arrangement: where the rail sits, and the list column's
//                          parts from the top
//
// The rules, the same ones the service applies at install (internal/plugins/themes.go):
//   1. One or two columns. A part is named once.
//   2. The mode rail has a column of its own. The other column is the list column, and there is
//      exactly one.
//   3. The list column holds one place list: the chosen mode's places or every place.
//   4. The chosen mode's places and the mode's title need the rail.
//   5. Folding applies to the list of every place.
//
// An arrangement that breaks a rule can't be built, so it is never drawn. What a template can't
// do follows from the parts, not from a check: no part lists places or modes of the template's
// choosing, so the rail always holds every mode with Settings at its foot, the list of every
// place always ends with Settings, and Needs you is the pinned inbox or its own row.

/// One navigation part of the host. A template places parts; the host draws them.
enum NavigationPart: String, CaseIterable, Sendable {
    /// Every mode as a cell, Settings at the foot (`ShellModeCells`).
    case modeRail = "mode-rail"
    /// The app's name and the service's state (`ShellBrandHeader`).
    case brand
    /// The chosen mode's title and hot count (`ShellModeTitle`).
    case modeTitle = "mode-title"
    /// The pinned Needs you cell (`ShellInboxCell`). The Needs you row then leaves the place list.
    case inbox
    /// The chosen mode's places (`ShellPlaceList`).
    case modePlaces = "mode-places"
    /// Every place in groups, with Settings at the foot (`ShellPlaceList`, `ShellSidebarFooter`).
    case allPlaces = "all-places"
    /// The person and their presence (`ShellProfileRow`).
    case profile
}

/// A declarative navigation template, checked.
struct NavigationArrangement: Equatable, Sendable {
    /// Where the mode rail sits beside the list column.
    enum Rail: Equatable, Sendable { case none, leading, trailing }

    /// The format this build reads.
    static let format = 1

    let rail: Rail
    /// The list column's parts from the top. It holds exactly one of `.modePlaces` and `.allPlaces`.
    let list: [NavigationPart]
    /// The groups of the list of every place fold.
    let foldsGroups: Bool

    /// Nil when the columns break a rule at the top of this file.
    init?(columns: [[NavigationPart]], foldsGroups: Bool = false) {
        let all = columns.flatMap { $0 }
        guard (1...2).contains(columns.count), Set(all).count == all.count else { return nil }
        let railColumns = columns.indices.filter { columns[$0].contains(.modeRail) }
        let lists = columns.indices.filter { !columns[$0].contains(.modeRail) }
        guard railColumns.allSatisfy({ columns[$0] == [.modeRail] }), lists.count == 1 else { return nil }
        let list = columns[lists[0]]
        let hasRail = !railColumns.isEmpty
        guard list.contains(.modePlaces) != list.contains(.allPlaces),
              hasRail || !(list.contains(.modePlaces) || list.contains(.modeTitle)),
              !foldsGroups || list.contains(.allPlaces) else { return nil }
        self.rail = hasRail ? (railColumns[0] < lists[0] ? .leading : .trailing) : .none
        self.list = list
        self.foldsGroups = foldsGroups
    }

    /// From a layouts entry of the contribution snapshot. Nil for a format this build does not read.
    init?(_ contract: ContractLayoutArrangement) {
        guard contract.format == Self.format else { return nil }
        var columns: [[NavigationPart]] = []
        for column in contract.columns {
            var parts: [NavigationPart] = []
            for part in column.parts {
                guard let part = NavigationPart(rawValue: part.rawValue) else { return nil }
                parts.append(part)
            }
            columns.append(parts)
        }
        self.init(columns: columns, foldsGroups: contract.foldsGroups ?? false)
    }

    func has(_ part: NavigationPart) -> Bool { part == .modeRail ? rail != .none : list.contains(part) }

    /// The place list of the list column.
    var places: NavigationPart { list.contains(.allPlaces) ? .allPlaces : .modePlaces }

    /// The list column's parts above the place list.
    var head: [NavigationPart] { Array(list.prefix { $0 != places }) }

    /// The list column's parts under the place list, at the column's foot.
    var foot: [NavigationPart] { Array(list.drop { $0 != places }.dropFirst()) }

    /// The columns as a template file writes them.
    var columns: [[NavigationPart]] {
        switch rail {
        case .none: [list]
        case .leading: [[.modeRail], list]
        case .trailing: [list, [.modeRail]]
        }
    }

    /// What the arrangement looks like, for the person choosing it. The host writes it; a
    /// template brings no text of its own.
    var summary: String {
        let base = switch (rail != .none, places) {
        case (true, .allPlaces): "A rail of modes beside every place"
        case (true, _): "A rail of modes beside the chosen mode’s places"
        case (false, _): foldsGroups ? "Every place in one list, in groups that fold" : "Every place in one list"
        }
        let extras = [has(.inbox) ? "the inbox pinned" : nil, has(.profile) ? "your presence in the sidebar" : nil].compactMap { $0 }
        return extras.isEmpty ? base : "\(base), with \(extras.joined(separator: " and "))"
    }
}

extension NavigationTemplate {
    /// The host template written as an arrangement: what a template file would hold to draw the
    /// same navigation. The host templates stay compiled in; this is how the two are compared.
    var arrangement: NavigationArrangement {
        let built = switch self {
        case .modeRail: NavigationArrangement(columns: [[.modeRail], [.modeTitle, .modePlaces]])
        case .groupedSidebar: NavigationArrangement(columns: [[.brand, .allPlaces]])
        case .needsYouFirst: NavigationArrangement(columns: [[.brand, .inbox, .allPlaces, .profile]], foldsGroups: true)
        }
        // Each of the three follows the rules; the mode rail's stands in if one is ever edited wrong.
        return built ?? NavigationArrangement(columns: [[.modeRail], [.modePlaces]])!
    }
}

extension CommanderNavigation {
    /// The context list of the selected mode. With the inbox pinned above it, the inbox's own row
    /// is left out, and a section that held nothing else goes with it.
    func contextSections(pinningInbox: Bool) -> [Section] {
        guard pinningInbox, let pinned = inbox?.placeID else { return contextSections }
        return contextSections.compactMap { section in
            let items = section.items.filter { $0.id != pinned }
            guard items.count != section.items.count else { return section }
            return items.isEmpty ? nil : Section(group: section.group, items: items, isCollapsed: section.isCollapsed,
                                                 hotCount: hotCount(of: items.map(\.id)))
        }
    }
}
