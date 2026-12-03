import SwiftUI

// ATOMIC LEVEL: Organisms (main-window shell, navigation template A).
// The grouped sidebar: every place in one list, under workspace, projects, network and teams.
// Presence and server health are not here; the shell puts them in the toolbar.
//
//   ShellPlaceList       groups of place rows, shared by all three navigation templates
//   ShellSidebarGrouped  heading + ShellPlaceList + footer places

extension Theme {
    /// Space between the navigation surface's edge and its rows.
    var navigationInset: CGFloat { navigationFloats ? ShellLayout.floatingInset : ShellLayout.dockedInset }
}

/// Groups of places: a heading, then the group's rows. The theme rules its groups off with
/// hairlines (`shell.groupRule`) or separates them with space (`shell.groupGap`).
struct ShellPlaceList: View {
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let sections: [CommanderNavigation.Section]
    /// A heading that would repeat the title above the list is left out.
    var omittedTitle: String? = nil
    /// A list sidebar also leaves out the heading of a group whose one row has the group's own
    /// name ("People" over People).
    var omitsRepeatedHeadings = false
    var keys = ShellRowKeys()
    let act: (CommanderNavigationAction) -> Void

    private func showsHeading(_ section: CommanderNavigation.Section) -> Bool {
        if section.group.title == omittedTitle { return false }
        // A folded group keeps its heading: it is the only thing left of it.
        if omitsRepeatedHeadings, !section.group.isCollapsible, section.items.count == 1,
           section.items[0].place.title == section.group.title { return false }
        return true
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(sections.enumerated()), id: \.element.id) { index, section in
                if index > 0 {
                    if theme.shell.groupRule > 0 {
                        ThemeRule().padding(.vertical, ShellLayout.groupRulePad - layout.density.groupTrim)
                    } else {
                        Color.clear.frame(height: theme.shell.groupGap - layout.density.groupTrim)
                    }
                }
                if showsHeading(section) {
                    ShellGroupHeading(title: section.group.title,
                                      count: section.isCollapsed ? section.hotCount : 0,
                                      isCollapsed: section.group.isCollapsible ? section.isCollapsed : nil,
                                      toggle: { act(.toggleGroup(section.group.id)) })
                        .padding(.bottom, Space.xs)
                }
                if !section.isCollapsed {
                    VStack(spacing: layout.density.rowGap) {
                        ForEach(section.items) { item in
                            ShellPlaceRow(item: item, keys: keys, select: { act(.select($0)) }, share: { act(.share($0)) })
                        }
                    }
                }
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: sections.map(\.isCollapsed))
    }
}

/// Navigation template A: one grouped list of every place.
struct ShellSidebarGrouped: View {
    @Environment(\.theme) private var theme
    let navigation: CommanderNavigation
    var keys = ShellRowKeys()
    var brand = ShellBrand()
    let act: (CommanderNavigationAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ShellBrandHeader(brand: brand)
                .padding(.horizontal, Space.s + 1)
                .padding(.bottom, theme.space.sectionGap - Space.xs)
            ScrollView(.vertical) {
                ShellPlaceList(sections: navigation.sections(pinningInbox: false, folding: false),
                               omitsRepeatedHeadings: navigation.listIsComplete, keys: keys, act: act)
            }
            // The complete list can be longer than the window, so it shows where it is scrolled.
            .scrollIndicators(navigation.listIsComplete ? .automatic : .never)
            Spacer(minLength: Space.s)
            ShellSidebarFooter(items: navigation.footerItems, keys: keys, act: act)
        }
        .padding(.top, theme.space.bandTop + Space.xs)
        .padding(.horizontal, theme.navigationInset)
        .padding(.bottom, theme.space.bandBottom)
        .frame(width: ShellLayout.sidebarWidth)
        .frame(maxHeight: .infinity)
        .shellSidebarSurface()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Navigation")
        .accessibilityIdentifier("shell-navigation-\(NavigationTemplate.groupedSidebar.rawValue)")
    }
}

/// The places pinned to the foot of a list sidebar, under a hairline.
struct ShellSidebarFooter: View {
    @Environment(\.navigationLayout) private var layout
    let items: [CommanderNavigation.Item]
    var keys = ShellRowKeys()
    let act: (CommanderNavigationAction) -> Void

    var body: some View {
        if !items.isEmpty {
            VStack(spacing: layout.density.rowGap) {
                ThemeRule().padding(.bottom, Space.s - 2)
                ForEach(items) { item in
                    ShellPlaceRow(item: item, keys: keys) { act(.select($0)) }
                }
            }
        }
    }
}
