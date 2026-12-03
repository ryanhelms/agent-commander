import SwiftUI

// ATOMIC LEVEL: Organisms (main-window shell, a declarative navigation template).
// A third party's own template (plugin platform, item 3.6). It draws nothing of its own: it
// places the parts the three host templates are made of, in the order a `NavigationArrangement`
// gives, from the same `CommanderNavigation`, and emits the same `CommanderNavigationAction`s.
//
//   ShellArrangedNavigation  the rail column (ShellModeCells) beside the list column: the parts
//                            above the place list, the place list, then the parts at the foot

/// The navigation of a declarative template.
struct ShellArrangedNavigation: View {
    @Environment(\.theme) private var theme
    let arrangement: NavigationArrangement
    let navigation: CommanderNavigation
    var keys = ShellRowKeys()
    /// The list column is showing. Put away, the rail stays; a template without a rail leaves
    /// the canvas the whole window.
    var showsList = true
    var brand = ShellBrand()
    let act: (CommanderNavigationAction) -> Void

    /// Rows bind no key of their own beside a rail: the rail's cells hold the modes' keys.
    private var rowKeys: ShellRowKeys {
        var rows = keys
        if arrangement.rail != .none { rows.binds = false }
        return rows
    }

    var body: some View {
        if showsList || arrangement.rail != .none {
            HStack(spacing: 0) {
                if arrangement.rail == .leading {
                    rail
                    if showsList, theme.shell.navigationRule > 0 { ThemeRule(vertical: true) }
                }
                if showsList { list }
                if arrangement.rail == .trailing {
                    if showsList, theme.shell.navigationRule > 0 { ThemeRule(vertical: true) }
                    rail
                }
            }
            .frame(maxHeight: .infinity)
            .shellSidebarSurface()
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Navigation")
            .accessibilityIdentifier("shell-navigation-arranged")
        }
    }

    private var rail: some View {
        ShellModeCells(modes: navigation.modeItems, modifiers: keys.modifiers, bindsKeys: keys.binds, act: act)
    }

    /// The person the profile part shows. Nil while nobody is signed in.
    private var profile: CommanderProfile? {
        arrangement.has(.profile) ? ShellNeedsYouSidebar.profile(in: navigation) : nil
    }

    private var list: some View {
        let listsEveryPlace = arrangement.places == .allPlaces
        // The profile row has its own padding, so a column that ends with it sits a step lower.
        let endsWithProfile = arrangement.foot.last == .profile && profile != nil
        return VStack(alignment: .leading, spacing: 0) {
            ForEach(arrangement.head, id: \.self) { part in
                self.part(part).padding(.bottom, part == .modeTitle ? 0 : theme.space.sectionGap - Space.xs)
            }
            ScrollView(.vertical) { places }
                // The complete list can be longer than the window, so it shows where it is scrolled.
                .scrollIndicators(listsEveryPlace && navigation.listIsComplete ? .automatic : .never)
            Spacer(minLength: listsEveryPlace ? Space.s : 0)
            // Settings: the foot of the list of every place, whatever the template's foot holds.
            if listsEveryPlace { ShellSidebarFooter(items: navigation.footerItems, keys: rowKeys, act: act) }
            ForEach(arrangement.foot, id: \.self) { part in
                if part != .profile || profile != nil {
                    ThemeRule().padding(.top, Space.s - 2).padding(.bottom, part == .profile ? 0 : Space.s)
                    self.part(part)
                }
            }
        }
        .padding(.top, theme.space.bandTop + Space.xs)
        .padding(.horizontal, theme.navigationInset)
        .padding(.bottom, theme.space.bandBottom - (endsWithProfile ? Space.xs : 0))
        .frame(width: listsEveryPlace ? ShellLayout.sidebarWidth : ShellLayout.contextWidth)
    }

    @ViewBuilder private var places: some View {
        let pinsInbox = arrangement.has(.inbox)
        if arrangement.places == .allPlaces {
            ShellPlaceList(sections: navigation.sections(pinningInbox: pinsInbox, folding: arrangement.foldsGroups),
                           omitsRepeatedHeadings: navigation.listIsComplete, keys: rowKeys, act: act)
        } else {
            // Under the mode's title its own heading would say the title twice.
            ShellPlaceList(sections: navigation.contextSections(pinningInbox: pinsInbox),
                           omittedTitle: arrangement.has(.modeTitle) ? selectedMode?.mode.title : nil, act: act)
        }
    }

    private var selectedMode: CommanderNavigation.ModeItem? { navigation.modeItems.first(where: \.isSelected) }

    /// One part of the list column other than its place list.
    @ViewBuilder private func part(_ part: NavigationPart) -> some View {
        switch part {
        case .brand:
            ShellBrandHeader(brand: brand).padding(.horizontal, Space.s + 1)
        case .modeTitle:
            ShellModeTitle(item: selectedMode)
        case .inbox:
            if let inbox = navigation.inboxItem {
                ShellInboxCell(item: inbox, summary: navigation.inbox?.summary, keys: rowKeys) { act(.select($0)) }
            }
        case .profile:
            if let profile { ShellProfileRow(profile: profile) { act(.setPresence($0)) } }
        case .modeRail, .modePlaces, .allPlaces:
            EmptyView()
        }
    }
}
