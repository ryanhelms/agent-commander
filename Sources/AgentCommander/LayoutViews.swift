import SwiftUI

// ATOMIC LEVEL: Molecules and an organism (main-window shell, the navigation layout).
//
//   LayoutThumbnail        a small window whose navigation is drawn as one template at one
//                          density, in the current theme (molecule)
//   LayoutChoiceCard       LayoutThumbnail + title + the contribution's describing line, as one
//                          selectable card (molecule)
//   ShellLayoutNavigation  the navigation organism for the layout in force: one of the three
//                          templates, or a third party's arrangement (ShellArrangedNavigation),
//                          from the same CommanderNavigation (organism)
//
// The thumbnail is a diagram, not a miniature: bars stand for rows. It shows what tells the
// templates apart (a rail with a list, one list, a pinned inbox and a person at the foot) and how
// closely the rows sit. A third party's arrangement is drawn part by part in the same marks.

/// A small window with one navigation template at one density.
struct LayoutThumbnail: View {
    @Environment(\.theme) private var theme
    let layout: NavigationLayout

    private var rowGap: CGFloat { layout.density == .compact ? 3 : 5 }
    private var rows: Int { layout.density == .compact ? 4 : 3 }

    var body: some View {
        let frame = RoundedRectangle(cornerRadius: min(6, theme.radius.tile * 2), style: .continuous)
        HStack(spacing: 0) {
            navigation
            Rectangle().fill(theme.color.hair.color).frame(width: 1)
            canvas
        }
        .frame(width: 150, height: 90)
        .background(theme.color.window.color)
        .clipShape(frame)
        .overlay { frame.strokeBorder(theme.color.border.color) }
        .accessibilityHidden(true)
    }

    @ViewBuilder private var navigation: some View {
        if let arrangement = layout.arrangement {
            arranged(arrangement)
        } else {
            hostTemplate
        }
    }

    /// A declarative template: its columns in order, each part in the mark the host templates
    /// use for it.
    private func arranged(_ arrangement: NavigationArrangement) -> some View {
        let listsEveryPlace = arrangement.places == .allPlaces
        return HStack(spacing: 0) {
            if arrangement.rail == .leading {
                railCells
                Rectangle().fill(theme.color.hair.color).frame(width: 1)
            }
            VStack(alignment: .leading, spacing: rowGap) {
                ForEach(arrangement.head, id: \.self) { part($0) }
                if listsEveryPlace { bar(12, theme.color.secondary, opacity: 0.55) }
                ForEach(0..<rows - (arrangement.head.count > 1 ? 1 : 0), id: \.self) { index in row(isSelected: index == 1) }
                Spacer(minLength: 0)
                if listsEveryPlace { row(isSelected: false) }
                ForEach(arrangement.foot, id: \.self) { part($0) }
            }
            .padding(.horizontal, arrangement.rail == .none ? 6 : 5).padding(.vertical, 7)
            .frame(width: arrangement.rail == .none ? 55 : 41, alignment: .leading)
            if arrangement.rail == .trailing {
                Rectangle().fill(theme.color.hair.color).frame(width: 1)
                railCells
            }
        }
        .background(theme.color.well.color)
    }

    @ViewBuilder private func part(_ part: NavigationPart) -> some View {
        switch part {
        case .brand, .modeTitle: bar(18, theme.color.foreground)
        case .inbox: inbox
        case .profile: person
        case .modeRail, .modePlaces, .allPlaces: EmptyView()
        }
    }

    private var railCells: some View {
        VStack(spacing: rowGap) {
            ForEach(0..<rows + 1, id: \.self) { index in cell(isSelected: index == 0) }
            Spacer(minLength: 0)
            cell(isSelected: false)
        }
        .padding(.vertical, 7)
        .frame(width: 14)
    }

    private var person: some View {
        HStack(spacing: 3) {
            Circle().fill(theme.color.secondary.color).frame(width: 6, height: 6)
            bar(16, theme.color.foreground)
        }
    }

    @ViewBuilder private var hostTemplate: some View {
        switch layout.template {
        case .modeRail:
            HStack(spacing: 0) {
                VStack(spacing: rowGap) {
                    ForEach(0..<rows + 1, id: \.self) { index in cell(isSelected: index == 0) }
                    Spacer(minLength: 0)
                    cell(isSelected: false)
                }
                .padding(.vertical, 7)
                .frame(width: 14)
                Rectangle().fill(theme.color.hair.color).frame(width: 1)
                VStack(alignment: .leading, spacing: rowGap) {
                    bar(18, theme.color.foreground)
                    ForEach(0..<rows + 1, id: \.self) { index in row(isSelected: index == 1) }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 5).padding(.vertical, 8)
                .frame(width: 40, alignment: .leading)
            }
            .background(theme.color.well.color)
        case .groupedSidebar:
            VStack(alignment: .leading, spacing: rowGap) {
                ForEach(0..<2, id: \.self) { group in
                    bar(12, theme.color.secondary, opacity: 0.55)
                    ForEach(0..<rows - 1, id: \.self) { index in row(isSelected: group == 0 && index == 1) }
                }
                Spacer(minLength: 0)
                row(isSelected: false)
            }
            .padding(.horizontal, 6).padding(.vertical, 8)
            .frame(width: 55, alignment: .leading)
            .background(theme.color.well.color)
        case .needsYouFirst:
            VStack(alignment: .leading, spacing: rowGap) {
                inbox
                bar(12, theme.color.secondary, opacity: 0.55)
                ForEach(0..<rows, id: \.self) { index in row(isSelected: index == 0) }
                Spacer(minLength: 0)
                HStack(spacing: 3) {
                    Circle().fill(theme.color.secondary.color).frame(width: 6, height: 6)
                    bar(16, theme.color.foreground)
                }
            }
            .padding(.horizontal, 6).padding(.vertical, 7)
            .frame(width: 55, alignment: .leading)
            .background(theme.color.well.color)
        }
    }

    private var inbox: some View {
        let shape = RoundedRectangle(cornerRadius: min(2, theme.radius.control), style: .continuous)
        return HStack(spacing: 3) {
            bar(20, theme.color.foreground)
            Spacer(minLength: 0)
            Rectangle().fill(theme.color.attention.color).frame(width: 4, height: 5)
        }
        .padding(.horizontal, 4)
        .frame(height: layout.density == .compact ? 11 : 14)
        .background(theme.surface.attentionFill.color, in: shape)
        .overlay { shape.strokeBorder(theme.surface.attentionEdge.color) }
    }

    private var canvas: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.tile / 3, style: .continuous)
        return VStack(alignment: .leading, spacing: 5) {
            bar(30, theme.color.foreground, height: 3)
            shape.fill(theme.surface.panelFill.style)
                .overlay { shape.strokeBorder(theme.surface.panelEdge.color) }
        }
        .padding(7)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func bar(_ width: CGFloat, _ color: ThemeColor, opacity: Double = 1, height: CGFloat = 2) -> some View {
        Capsule().fill(color.color.opacity(opacity)).frame(width: width, height: height)
    }

    /// One place: a mark and a name. The selected one has the focus marker.
    private func row(isSelected: Bool) -> some View {
        HStack(spacing: 3) {
            Rectangle().fill((isSelected ? theme.color.focus : theme.color.secondary).color.opacity(isSelected ? 1 : 0.6))
                .frame(width: 3, height: 3)
            bar(isSelected ? 22 : 18, isSelected ? theme.color.foreground : theme.color.secondary, opacity: isSelected ? 1 : 0.6)
        }
    }

    /// One mode of the rail.
    private func cell(isSelected: Bool) -> some View {
        RoundedRectangle(cornerRadius: min(1.5, theme.radius.control), style: .continuous)
            .fill((isSelected ? theme.color.focus : theme.color.secondary).color.opacity(isSelected ? 1 : 0.5))
            .frame(width: 6, height: 6)
    }
}

/// One layout as a selectable card: a diagram of its navigation, its title, and the line its
/// contribution describes it with.
struct LayoutChoiceCard: View {
    @Environment(\.theme) private var theme
    let option: LayoutContribution
    let isSelected: Bool
    let choose: () -> Void

    var body: some View {
        Button(action: choose) {
            HStack(alignment: .center, spacing: Space.l) {
                LayoutThumbnail(layout: option.layout)
                VStack(alignment: .leading, spacing: Space.s) {
                    HStack(spacing: 9) {
                        ChoiceMark(isSelected: isSelected)
                        Text(option.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                        Spacer(minLength: Space.xs)
                        if isSelected {
                            Text("Selected").themeType(theme.type.state).foregroundStyle(.theme(\.color.working))
                        }
                    }
                    Text(option.detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(Space.l)
            .frame(maxWidth: .infinity, alignment: .leading)
            .selectionCard(isSelected, radius: 11)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(option.title) layout. \(option.detail)")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
        .accessibilityIdentifier("layout-choice-\(option.id.rawValue)")
    }
}

/// The navigation for the layout in force (`\.navigationLayout`): a host template, or a third
/// party's arrangement of the host's parts. Every template reads the same
/// navigation and emits the same actions, so the page beside it never knows which one is showing.
struct ShellLayoutNavigation: View {
    @Environment(\.navigationLayout) private var layout
    let navigation: CommanderNavigation
    /// The keys held with a mode's number, and whether the navigation binds them itself.
    var keys = ShellRowKeys()
    /// The list is showing. Put away, the mode rail keeps its rail and a list sidebar leaves the
    /// canvas the whole window; the modes' keys still go to every mode.
    var showsList = true
    var brand = ShellBrand()
    let act: (CommanderNavigationAction) -> Void

    /// The sidebar's footer holds the person and their presence, so the toolbar leaves them out.
    static func holdsProfile(_ layout: NavigationLayout, _ navigation: CommanderNavigation, showsList: Bool = true) -> Bool {
        let placesProfile = layout.arrangement.map { $0.has(.profile) } ?? (layout.template == .needsYouFirst)
        return placesProfile && showsList && ShellNeedsYouSidebar.profile(in: navigation) != nil
    }

    var body: some View {
        if let arrangement = layout.arrangement {
            ShellArrangedNavigation(arrangement: arrangement, navigation: navigation, keys: keys, showsList: showsList,
                                    brand: brand, act: act)
        } else {
            hostTemplate
        }
    }

    @ViewBuilder private var hostTemplate: some View {
        switch layout.template {
        case .modeRail:
            ShellModeRail(navigation: navigation, modeModifiers: keys.modifiers, showsContext: showsList,
                          bindsModeKeys: keys.binds, act: act)
        case .groupedSidebar:
            if showsList { ShellSidebarGrouped(navigation: navigation, keys: keys, brand: brand, act: act) }
        case .needsYouFirst:
            if showsList { ShellNeedsYouSidebar(navigation: navigation, keys: keys, brand: brand, act: act) }
        }
    }
}
