import SwiftUI

// ATOMIC LEVEL: Organisms (main-window shell, navigation template B).
// The mode rail with a context list: a narrow rail of icons switches mode, and a second column
// lists every page of that mode. Presence and server health sit in the toolbar.
//
//   ShellModeCells  the rail's column of mode cells, also a part of a declarative template (molecule)
//   ShellModeTitle  the chosen mode's title and hot count, likewise (molecule)
//   ShellModeRail   ShellModeCells + ShellModeTitle + ShellPlaceList (organism)

/// Navigation template B: a rail of modes beside the chosen mode's pages.
struct ShellModeRail: View {
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let navigation: CommanderNavigation
    /// The keys held with a mode's number. The live window keeps ⌘1 for the coordinator, so its
    /// modes take ⌥⌘1 to ⌥⌘8.
    var modeModifiers: EventModifiers = .command
    /// The context list can be put away to give the canvas its width. The rail stays.
    var showsContext = true
    /// The cells bind their own ⌘-numbers. Off where the window binds them in one place.
    var bindsModeKeys = true
    let act: (CommanderNavigationAction) -> Void

    var body: some View {
        let modes = navigation.modeItems
        let selected = modes.first(where: \.isSelected)
        HStack(spacing: 0) {
            rail(modes)
            if showsContext {
                if theme.shell.navigationRule > 0 { ThemeRule(vertical: true) }
                context(selected)
            }
        }
        .frame(maxHeight: .infinity)
        .shellSidebarSurface()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Navigation")
        .accessibilityIdentifier("shell-navigation-\(NavigationTemplate.modeRail.rawValue)")
    }

    private func rail(_ modes: [CommanderNavigation.ModeItem]) -> some View {
        ShellModeCells(modes: modes, modifiers: modeModifiers, bindsKeys: bindsModeKeys, act: act)
    }

    private func context(_ selected: CommanderNavigation.ModeItem?) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ShellModeTitle(item: selected)
            ScrollView(.vertical) {
                ShellPlaceList(sections: navigation.contextSections, omittedTitle: selected?.mode.title, act: act)
            }
            .scrollIndicators(.never)
            Spacer(minLength: 0)
        }
        .padding(.top, theme.space.bandTop + Space.xs)
        .padding(.horizontal, theme.navigationInset)
        .padding(.bottom, theme.space.bandBottom)
        .frame(width: ShellLayout.contextWidth)
    }
}

/// The rail's column: one cell per mode, the trailing modes (Settings) at the foot.
struct ShellModeCells: View {
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let modes: [CommanderNavigation.ModeItem]
    var modifiers: EventModifiers = .command
    var bindsKeys = true
    let act: (CommanderNavigationAction) -> Void

    var body: some View {
        VStack(spacing: layout.density.railGap) {
            ForEach(modes.filter { !$0.mode.isTrailing }) { item in
                ShellModeCell(item: item, modifiers: modifiers, bindsShortcut: bindsKeys) { act(.selectMode($0)) }
            }
            Spacer(minLength: Space.s)
            ForEach(modes.filter(\.mode.isTrailing)) { item in
                ShellModeCell(item: item, modifiers: modifiers, bindsShortcut: bindsKeys) { act(.selectMode($0)) }
            }
        }
        .padding(.top, theme.space.bandTop + Space.xs)
        .padding(.bottom, theme.space.bandBottom)
        .frame(width: ShellLayout.railWidth)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Modes")
    }
}

/// The chosen mode's title over its places, with the mode's hot count.
struct ShellModeTitle: View {
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let item: CommanderNavigation.ModeItem?

    var body: some View {
        HStack(spacing: Space.s) {
            Text(item?.mode.title ?? "")
                .themeType(theme.type.title)
                .foregroundStyle(.theme(\.color.foreground))
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 0)
            if let hot = item?.hotCount, hot > 0 { ShellCount(text: "\(hot)", isHot: true) }
        }
        .padding(.horizontal, Space.s + 1)
        .frame(minHeight: layout.density.railCell(in: theme))
        .padding(.bottom, Space.s)
    }
}
