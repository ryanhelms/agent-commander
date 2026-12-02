import AppKit
import SwiftUI

// ATOMIC LEVEL: Foundations, atoms and molecules (main-window shell).
// Everything the three navigation templates and the toolbar share. Each reads `\.theme`, takes
// values and emits one targeted action. Nothing here reads a model, and nothing asks which theme
// is active: the rail, the navigation's rows, groups and counts and a page's crumb read the
// theme's `shell` roles, and a form that differs between themes (readouts, tabs) reads a `style` role.
//
//   ShellLayout         sizes of the shell's regions (foundation)
//   ShellCount          a place's count; a hot count is filled in the attention role (atom)
//   ShellPlaceMark      a place's symbol, or a project's letter on a square mark (atom)
//   shellSelectable     selected fill, the leading focus marker and pointer feedback (atom)
//   ShellLoadNote       a lamp and one sentence in a hairline-topped row (molecule)
//   ShellPlaceRow       mark + title + count, as one button with its ⌘-number (molecule)
//   ShellGroupHeading   a group's name and count, with an optional fold control (molecule)
//   ShellModeCell       one square cell of the mode rail (molecule)
//   ShellReadoutStrip   readouts: label over figure in ruled cells, or figures in a line (molecule)
//   ShellTabBar         a page's tabs with their counts: joined cells, or words on a hairline (molecule)
//   ShellPresenceMenu   the presence readout, which is also the control (molecule)
//   ShellSegments       a few options as joined cells (molecule)
//   ShellProfileRow     avatar, name and presence for a sidebar footer (molecule)
//   shellSidebarSurface the navigation surface: floating glass or a docked well (atom)
//   LayoutDensity sizes, ShellRowKeys and ShellBrand are values the navigation templates share

// MARK: - Foundations

/// Sizes of the shell's regions and marks.
enum ShellLayout {
    /// A list sidebar (templates A and C).
    static let sidebarWidth: CGFloat = 224
    /// The mode rail of template B.
    static let railWidth: CGFloat = 48
    /// One square cell of the mode rail in a theme that names none (`shell.railCell`).
    static let railCell: CGFloat = 32
    /// The most a cell of the mode rail takes at the compact density.
    static let compactRailCell: CGFloat = 28
    /// The canvas corner beside a floating navigation, in a theme that names none.
    static let floatingCanvasRadius = Radius.canvas
    /// Space above and below the rule between two groups of a docked navigation.
    static let groupRulePad = Space.s
    /// A mode's icon inside its cell.
    static let railIcon: CGFloat = 18
    /// The context list beside the mode rail.
    static let contextWidth: CGFloat = 196
    /// The frame of a place's symbol or letter mark.
    static let placeMark: CGFloat = 18
    /// Space between a floating navigation surface's edge and its rows.
    static let floatingInset = Space.m
    /// The same for a docked surface.
    static let dockedInset = Space.s
    /// A breadcrumb this short is never truncated: every place and mode name fits in it.
    static let crumbKeptWhole = 28
    /// The count on the corner of a mode cell.
    static let cornerCount: CGFloat = 14
    /// Room the window's close, minimise and zoom buttons take on a drawn toolbar band.
    static let windowControls: CGFloat = 78
}

extension LayoutDensity {
    /// What a navigation row gives up in height. Comfortable keeps the theme's row.
    var rowTrim: CGFloat { self == .compact ? 4 : 0 }
    /// Space above and below a row's content, and between two rows.
    var rowGap: CGFloat { self == .compact ? 1 : 2 }
    /// One square cell of the mode rail: the theme's cell, which compact holds to 28 pt.
    func railCell(in theme: Theme) -> CGFloat {
        self == .compact ? min(ShellLayout.compactRailCell, theme.shell.railCell) : theme.shell.railCell
    }
    /// Space between two cells of the mode rail.
    var railGap: CGFloat { self == .compact ? Space.xs : Space.s - 2 }
    /// What the space between two groups gives up.
    var groupTrim: CGFloat { self == .compact ? Space.xs : 0 }
}

/// How a list sidebar's rows show and bind their numbers. A window that keeps ⌘-numbers for
/// something else names other modifiers, and binds the keys itself in one place.
struct ShellRowKeys: Equatable, Sendable {
    var modifiers: EventModifiers = .command
    /// The rows bind their own shortcuts. Off where the window binds them.
    var binds = true

    /// The window's own: each mode's key, bound by the window.
    static let window = ShellRowKeys(modifiers: LiveShell.modeModifiers, binds: false)

    func help(_ title: String, _ number: Int?) -> String? {
        number.map { "\(title) (\(modifiers.shellKeyCap)\($0))" }
    }
}

/// What the sidebar's heading says about the service, beside the app's name.
struct ShellBrand: Equatable, Sendable {
    var state = "Local service"
    var tone = Tone.working

    /// The service's state in the words the toolbar uses for it.
    init(connection: CockpitModel.Connection, host: String? = nil) {
        switch connection {
        case .online: (state, tone) = (host.map { "\($0) online" } ?? "Local service", .working)
        case .connecting: (state, tone) = ("Connecting…", .neutral)
        case .offline: (state, tone) = (host.map { "\($0) offline" } ?? "Service offline", .failure)
        }
    }

    init() {}
}

extension Theme {
    /// The navigation floats as a glass sheet over the window. Otherwise it is docked: a well
    /// against the window's leading edge, split from the canvas by a hairline.
    var navigationFloats: Bool { material.window == .glass }

    /// The outline of a row or cell that can be selected.
    var rowShape: RoundedRectangle { RoundedRectangle(cornerRadius: radius.control, style: .continuous) }
}

// MARK: - Atoms

/// A place's count. A hot count is filled in the attention role with `onAccent` ink.
struct ShellCount: View {
    @Environment(\.theme) private var theme
    let text: String
    var isHot = false
    /// The small form sits on the corner of a mode cell.
    var compact = false
    /// A figure that is a name (the host in use) gives way when the row is narrow: it is cut in
    /// the middle. A count never is.
    var truncates = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.chip, style: .continuous)
        let height = compact ? ShellLayout.cornerCount : theme.space.chipHeightMin
        Text(text)
            // A hot count keeps the label face on its fill; a quiet one is the shell's count.
            .themeType(compact ? theme.type.fingerprint : isHot ? theme.type.label : theme.shell.countType)
            .monospacedDigit()
            .foregroundStyle(.theme(isHot ? \.surface.highlightInk : \.shell.countInk))
            .lineLimit(1)
            .truncationMode(.middle)
            .padding(.horizontal, compact ? 3 : Space.xs + 1)
            .frame(minWidth: height, minHeight: height)
            .background((isHot ? theme.surface.highlightFill : theme.shell.countFill).color, in: shape)
            .fixedSize(horizontal: !truncates, vertical: true)
            .accessibilityHidden(true)
    }
}

/// A place's mark: its symbol, or a project's letter on a square mark. Projects and resources are
/// square; people are round.
struct ShellPlaceMark: View {
    @Environment(\.theme) private var theme
    let mark: CommanderPlace.Mark
    var isSelected = false

    var body: some View {
        Group {
            switch mark {
            case .symbol(let name):
                Image(systemName: name)
                    .font(.system(size: theme.type.body.size, weight: .regular))
                    .foregroundStyle(.theme(isSelected ? \.color.foreground : \.color.secondary))
            case .letter(let letter):
                let shape = RoundedRectangle(cornerRadius: theme.radius.chip, style: .continuous)
                Text(letter)
                    .themeType(theme.type.fingerprint)
                    .foregroundStyle(.theme(\.color.focus))
                    .frame(width: ShellLayout.placeMark, height: ShellLayout.placeMark)
                    .background(theme.surface.markFill.color, in: shape)
                    .overlay { shape.strokeBorder(.theme(\.surface.markEdge)) }
            }
        }
        .frame(width: ShellLayout.placeMark, height: ShellLayout.placeMark)
        .accessibilityHidden(true)
    }
}

/// Selection and pointer feedback for a row or cell. The selected one takes the selected fill and,
/// where the theme has a selection marker, a `focus` leading edge; otherwise the selected outline.
/// A row of the navigation and a cell of the mode rail take the fills, marker and outline of the
/// theme's `shell` roles; a row on a page keeps the surface roles. A navigation part whose
/// outline is clear still gets one under Increase Contrast.
struct ShellSelectable: ViewModifier {
    /// Where the row or cell is.
    enum Place: Sendable {
        /// A row on a page: a table, a tree, a list.
        case page
        /// A place row or the inbox cell of the navigation.
        case navigation
        /// A cell of the mode rail.
        case rail
    }

    @Environment(\.theme) private var theme
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.usesStrongContrast) private var strongContrast
    let isSelected: Bool
    var isPressed = false
    var place = Place.page
    @State private var hovering = false

    private var shape: RoundedRectangle {
        place == .rail ? RoundedRectangle(cornerRadius: theme.shell.railCellRadius, style: .continuous) : theme.rowShape
    }

    private var selectedFill: ThemeFill {
        switch place {
        case .page: theme.surface.selectedFill
        case .navigation: theme.shell.rowSelectedFill
        case .rail: theme.shell.railSelectedFill
        }
    }

    private var marker: CGFloat { place == .page ? theme.line.selectedMarker : theme.shell.rowMarker }

    private var edge: AnyShapeStyle {
        if place == .page { return AnyShapeStyle(ThemeInk(role: \.surface.selectedEdge)) }
        let edge = theme.shell.rowSelectedEdge
        return AnyShapeStyle((edge.opacity == 0 && strongContrast ? theme.contrast.strongBorder : edge).color)
    }

    func body(content: Content) -> some View {
        content
            .background {
                if isSelected {
                    shape.fill(selectedFill.style)
                } else {
                    if place == .rail { shape.fill(theme.shell.railCellFill.color) }
                    if isEnabled, hovering || isPressed { shape.fill(theme.surface.hitFill.color) }
                }
            }
            .overlay(alignment: .leading) {
                if isSelected, marker > 0 {
                    Rectangle().fill(.theme(\.color.focus)).frame(width: marker)
                }
            }
            .clipShape(shape)
            .overlay {
                if isSelected, marker == 0 {
                    shape.strokeBorder(edge, lineWidth: theme.line.hairline)
                }
            }
            .contentShape(shape)
            .onHover { hovering = $0 }
            .animation(theme.motion.animation(theme.motion.fast), value: hovering)
            .animation(theme.motion.animation(theme.motion.fast), value: isSelected)
    }
}

/// A plain button that takes the shell's selection and pointer feedback.
struct ShellRowButtonStyle: ButtonStyle {
    var isSelected = false
    var place = ShellSelectable.Place.page

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .modifier(ShellSelectable(isSelected: isSelected, isPressed: configuration.isPressed, place: place))
    }
}

/// The surface the navigation sits on: a floating glass sheet, or a well docked to the window's
/// leading edge with a hairline against the canvas.
struct ShellSidebarSurface: ViewModifier {
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        if theme.navigationFloats {
            content
                .glassSurface(.navigation, radius: Radius.sidebar)
                .padding(.leading, Metric.navigationLeading)
                .padding(.trailing, Metric.navigationTrailing)
                .padding(.bottom, Metric.navigationBottom)
        } else {
            content
                .background(theme.shell.navigationFill.color)
                .overlay(alignment: .trailing) {
                    if theme.shell.navigationRule > 0 { ThemeRule(vertical: true) }
                }
        }
    }
}

extension View {
    func shellSidebarSurface() -> some View { modifier(ShellSidebarSurface()) }
}

// MARK: - Molecules

/// A lamp and one sentence in a hairline-topped row: what is being read, why it couldn't be, or
/// that there is nothing. `working` is the lit lamp of "Nothing is waiting for you".
struct ShellLoadNote: View {
    @Environment(\.theme) private var theme
    let text: String
    var lamp: ThemeLamp.Kind = .off

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ThemeRule()
            HStack(spacing: Space.s) {
                ThemeLamp(kind: lamp)
                Text(text).themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(.vertical, theme.space.bandTop)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel(text)
    }
}

/// One place as a row: its mark, its title and its count. Choosing it emits the place's ID.
struct ShellPlaceRow: View {
    /// The contribution registry and its host, for the actions a plugin offers on its own place.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?
    @Environment(ContributionHost.self) private var contributionHost: ContributionHost?
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let item: CommanderNavigation.Item
    var keys = ShellRowKeys()
    let select: (String) -> Void
    /// Offered in the row's context menu when the place can be shared.
    var share: ((String) -> Void)? = nil

    var body: some View {
        Button { select(item.place.id) } label: {
            HStack(spacing: Space.s + 1) {
                ShellPlaceMark(mark: item.place.mark, isSelected: item.isSelected)
                // A long name takes a second line before it is cut: "Relay reconnect", not "Relay reconne…".
                Text(item.place.title)
                    .themeType(theme.type.body)
                    .foregroundStyle(.theme(item.isSelected ? \.color.foreground : \.surface.softInk))
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    // The title is laid out before the spacer and the figure, so a short title
                    // stays on one line and a named figure is the part that gives way.
                    .layoutPriority(1)
                // The spacer takes only what the figure leaves.
                Spacer(minLength: Space.xs).layoutPriority(-1)
                if let badge = item.place.badge {
                    ShellCount(text: badge, isHot: item.place.isHot, truncates: item.place.figureIsName)
                }
            }
            .padding(.horizontal, Space.s + 1)
            .padding(.vertical, layout.density.rowGap)
            .frame(maxWidth: .infinity, minHeight: theme.space.rowIcon - layout.density.rowTrim, alignment: .leading)
        }
        .buttonStyle(ShellRowButtonStyle(isSelected: item.isSelected, place: .navigation))
        .disabled(item.place.isDisabled)
        .opacity(item.place.isDisabled ? 0.45 : 1)
        .shellShortcut(keys.binds ? item.shortcut : nil, modifiers: keys.modifiers)
        // A named figure can be cut in a narrow column, so the tooltip says it in full.
        .help(keys.help(item.place.title, item.shortcut)
            ?? (item.place.figureIsName ? "\(item.place.title): \(item.place.figure ?? "")" : item.place.title))
        .accessibilityLabel(item.place.spoken)
        .accessibilityValue(item.isSelected ? "Selected" : "")
        .accessibilityAddTraits(item.isSelected ? .isSelected : [])
        .accessibilityIdentifier("shell-place-\(item.place.id)")
        .contextMenu {
            if item.place.canShare, let share { Button("Share…") { share(item.place.id) } }
            // What a plugin offers on its own place. A press sends it that place's ID only.
            ContributedActionItems(subject: .place(item.place.id), registry: contributions?.registry, host: contributionHost)
        }
    }
}

extension View {
    /// ⌘ and the number, when the place or mode has one. A window that keeps ⌘-numbers for
    /// something else passes other modifiers.
    @ViewBuilder func shellShortcut(_ number: Int?, modifiers: EventModifiers = .command) -> some View {
        if let number, let key = "\(number)".first {
            // The digit itself, on every keyboard layout: ⌥ must not be read as another key.
            keyboardShortcut(KeyboardShortcut(KeyEquivalent(key), modifiers: modifiers, localization: .custom))
        } else {
            self
        }
    }
}

extension EventModifiers {
    /// The modifiers as a key cap reads them, in the system's order: "⌥⌘".
    var shellKeyCap: String {
        (contains(.control) ? "⌃" : "") + (contains(.option) ? "⌥" : "")
            + (contains(.shift) ? "⇧" : "") + (contains(.command) ? "⌘" : "")
    }
}

/// A group's heading: its name in secondary ink, a count in full ink, and a fold control when the
/// group can be folded.
struct ShellGroupHeading: View {
    @Environment(\.theme) private var theme
    let title: String
    /// Shown beside the name: the hot counts of a folded group.
    var count = 0
    /// Nil when the group can't be folded.
    var isCollapsed: Bool? = nil
    var toggle: () -> Void = {}

    var body: some View {
        if let isCollapsed {
            Button(action: toggle) { label(chevron: isCollapsed ? "chevron.right" : "chevron.down") }
                .buttonStyle(.plain)
                .accessibilityLabel(title)
                .accessibilityValue(isCollapsed ? "Collapsed" : "Expanded")
                .accessibilityHint(isCollapsed ? "Shows this group's places" : "Hides this group's places")
                .accessibilityAddTraits(.isHeader)
        } else {
            label(chevron: nil).accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
        }
    }

    private func label(chevron: String?) -> some View {
        HStack(spacing: Space.xs + 2) {
            Text(title).themeType(theme.shell.groupType).foregroundStyle(.theme(\.shell.groupInk))
            if count > 0 { ShellCount(text: "\(count)", isHot: true) }
            Spacer(minLength: 0)
            if let chevron {
                Image(systemName: chevron)
                    .font(.system(size: theme.type.label.size - 1, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
            }
        }
        .padding(.horizontal, Space.s + 1)
        .frame(minHeight: theme.space.chipHeightMax)
        .contentShape(Rectangle())
    }
}

/// One square cell of the mode rail: the mode's icon, with its hot count on the corner.
struct ShellModeCell: View {
    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var layout
    let item: CommanderNavigation.ModeItem
    /// The keys held with the mode's number.
    var modifiers: EventModifiers = .command
    /// The cell binds the shortcut itself. Off where the window binds every mode's keys in one place.
    var bindsShortcut = true
    let select: (String) -> Void

    var body: some View {
        Button { select(item.mode.id) } label: {
            Image(systemName: item.mode.symbol)
                .font(.system(size: ShellLayout.railIcon - 3, weight: .regular))
                .foregroundStyle(.theme(item.isSelected ? \.color.foreground : \.color.secondary))
                .frame(width: ShellLayout.railIcon, height: ShellLayout.railIcon)
                .frame(width: layout.density.railCell(in: theme), height: layout.density.railCell(in: theme))
        }
        .buttonStyle(ShellRowButtonStyle(isSelected: item.isSelected, place: .rail))
        .overlay(alignment: .topTrailing) {
            if item.hotCount > 0 {
                ShellCount(text: "\(min(item.hotCount, 99))", isHot: true, compact: true)
                    .offset(x: Space.xs + 1, y: -Space.xs)
                    .allowsHitTesting(false)
            }
        }
        .shellShortcut(bindsShortcut ? item.shortcut : nil, modifiers: modifiers)
        .help(item.shortcut.map { "\(item.mode.title) (\(modifiers.shellKeyCap)\($0))" } ?? item.mode.title)
        .accessibilityLabel(item.hotCount > 0 ? "\(item.mode.title), \(item.hotCount) waiting" : item.mode.title)
        .accessibilityValue(item.isSelected ? "Selected" : "")
        .accessibilityAddTraits(item.isSelected ? .isSelected : [])
        .accessibilityIdentifier("shell-mode-\(item.mode.id)")
    }
}

/// One figure of a readout strip: a small label over a value, with an optional lamp.
struct ShellReadout: Identifiable, Equatable {
    let id: String
    let label: String
    let value: String
    var lamp: ThemeLamp.Kind? = nil
    var tone: Tone = .neutral
    /// What VoiceOver says for the whole cell.
    var spoken: String? = nil
}

/// The label-over-figure cell that a readout and the presence menu share.
struct ShellReadoutCell: View {
    @Environment(\.theme) private var theme
    let readout: ShellReadout
    /// The readout opens a menu: a chevron sits beside its label.
    var opensMenu = false
    /// A strip under a page header shows its figures in `figure`; a toolbar shows them in `data`.
    var large = false

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 3) {
                Text(readout.label).themeType(theme.type.label).textCase(nil)
                if opensMenu {
                    Image(systemName: "chevron.down").font(.system(size: theme.type.label.size * 0.7, weight: .bold))
                }
            }
            .foregroundStyle(.theme(\.color.secondary))
            .lineLimit(1)
            HStack(spacing: Space.xs + 1) {
                if let lamp = readout.lamp { ThemeLamp(kind: lamp, size: 8) }
                Text(readout.value)
                    .themeType(large ? theme.type.figure : theme.type.data)
                    .monospacedDigit()
                    .foregroundStyle(.theme(readout.tone == .neutral ? \.color.foreground : readout.tone.role))
                    .lineLimit(1)
                    .contentTransition(.numericText())
                    .animation(theme.motion.animation(theme.motion.standard), value: readout.value)
            }
        }
        .padding(.horizontal, Space.m - 2)
        .padding(.vertical, large ? Space.s - 1 : Space.xs)
        .frame(maxWidth: large ? .infinity : nil, alignment: .leading)
        .contentShape(Rectangle())
    }
}

/// A row of readouts on the well, split by hairlines, in the status-strip style. A readout with an
/// action is a button; `trailing` holds a control that is itself a readout (the presence menu).
/// Under a page header the theme may ask for a line of figures instead (`style.readoutForm`).
struct ShellReadoutStrip<Trailing: View>: View {
    @Environment(\.theme) private var theme
    let cells: [ShellReadout]
    /// The strip under a page header fills the width; the toolbar's hugs its content.
    var large = false
    /// Called with a readout's ID when it is pressed. Nil leaves the readouts as text.
    var open: ((String) -> Void)? = nil
    @ViewBuilder var trailing: Trailing

    /// The strip under a page header is a line of figures where the theme says so. A toolbar's
    /// strip is always cells: each is a control with its own target.
    private var isLine: Bool { large && theme.style.readoutForm == .line }

    var body: some View {
        if isLine { line } else { strip }
    }

    @ViewBuilder private func figure(_ cell: ShellReadout) -> some View {
        if isLine { ShellReadoutFigure(readout: cell) } else { ShellReadoutCell(readout: cell, large: large) }
    }

    @ViewBuilder private func cell(_ cell: ShellReadout) -> some View {
        if let open {
            Button { open(cell.id) } label: { figure(cell) }
                .buttonStyle(.plain)
                .help(cell.spoken ?? "\(cell.label), \(cell.value)")
                .accessibilityLabel(cell.spoken ?? "\(cell.label), \(cell.value)")
                .accessibilityIdentifier("shell-readout-\(cell.id)")
        } else {
            figure(cell)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel(cell.spoken ?? "\(cell.label), \(cell.value)")
        }
    }

    private var strip: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.control, style: .continuous)
        return HStack(spacing: 0) {
            ForEach(Array(cells.enumerated()), id: \.element.id) { index, readout in
                if index > 0 { ThemeRule(vertical: true) }
                cell(readout)
            }
            if Trailing.self != EmptyView.self {
                if !cells.isEmpty { ThemeRule(vertical: true) }
                trailing
            }
        }
        .fixedSize(horizontal: !large, vertical: true)
        .background(theme.color.well.color, in: shape)
        .clipShape(shape)
        .overlay { shape.strokeBorder(.theme(\.color.hair), lineWidth: theme.line.hairline) }
    }

    /// The same figures and tones, read as a line: no well, no cells, no rules. A page with more
    /// figures than its width holds takes a second line.
    private var line: some View {
        ShellFlow(spacing: Space.l + Space.xs + 2, lineSpacing: Space.xs + 2) {
            ForEach(cells) { readout in cell(readout) }
            if Trailing.self != EmptyView.self { trailing }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One figure of a readout line: the lamp, the figure in mono, then its label as a word.
struct ShellReadoutFigure: View {
    @Environment(\.theme) private var theme
    let readout: ShellReadout

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.xs + 1) {
            if let lamp = readout.lamp {
                ThemeLamp(kind: lamp, size: 8).alignmentGuide(.firstTextBaseline) { $0[.bottom] - 1 }
            }
            Text(readout.value)
                .themeType(theme.type.figure)
                .monospacedDigit()
                .foregroundStyle(.theme(readout.tone == .neutral ? \.color.foreground : readout.tone.role))
                .contentTransition(.numericText())
                .animation(theme.motion.animation(theme.motion.standard), value: readout.value)
            Text(readout.label).themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
        }
        .lineLimit(1)
        .fixedSize()
        .contentShape(Rectangle())
    }
}

/// Lays its parts out in a line and starts another when the width runs out.
struct ShellFlow: Layout {
    var spacing: CGFloat
    var lineSpacing: CGFloat

    /// One line of parts: which ones, how wide and tall they are together, and their baseline.
    private struct Line {
        var parts: Range<Int>
        var width: CGFloat = 0
        var height: CGFloat = 0
        var baseline: CGFloat = 0
    }

    private func lines(of subviews: Subviews, width: CGFloat) -> [Line] {
        var result: [Line] = []
        var line = Line(parts: 0..<0)
        for (index, subview) in subviews.enumerated() {
            let size = subview.dimensions(in: .unspecified)
            if !line.parts.isEmpty, line.width + spacing + size.width > width {
                result.append(line)
                line = Line(parts: index..<index)
            }
            line.width += (line.parts.isEmpty ? 0 : spacing) + size.width
            line.height = max(line.height, size.height)
            line.baseline = max(line.baseline, size[VerticalAlignment.firstTextBaseline])
            line.parts = line.parts.lowerBound..<(index + 1)
        }
        if !line.parts.isEmpty { result.append(line) }
        return result
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let limit = proposal.width ?? .infinity
        let found = lines(of: subviews, width: limit)
        let height = found.reduce(0) { $0 + $1.height } + lineSpacing * CGFloat(max(0, found.count - 1))
        let widest = found.reduce(0) { max($0, $1.width) }
        return CGSize(width: limit.isFinite ? limit : widest, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(of: subviews, width: bounds.width) {
            var x = bounds.minX
            for index in line.parts {
                let size = subviews[index].dimensions(in: .unspecified)
                // The figures and labels of one line share a baseline.
                let drop = line.baseline - size[VerticalAlignment.firstTextBaseline]
                subviews[index].place(at: CGPoint(x: x, y: y + drop), proposal: .unspecified)
                x += size.width + spacing
            }
            y += line.height + lineSpacing
        }
    }
}

/// One tab of a `ShellTabBar`: its words, its count and the count's tone.
struct ShellTab: Identifiable, Equatable {
    let id: String
    let title: String
    var count: Int? = nil
    /// The count takes this tone while it is above zero.
    var tone: Tone = .neutral
}

/// A page's tabs. One shows at a time; each carries its count. The theme draws them as joined
/// cells in a frame, or as words on one hairline with the selection marker under the chosen one
/// (`style.tabForm`).
struct ShellTabBar: View {
    @Environment(\.theme) private var theme
    let tabs: [ShellTab]
    let selection: String
    /// What VoiceOver calls the group.
    var label = "Tabs"
    /// Each tab's identifier is this, a hyphen and the tab's ID.
    var identifierPrefix = "shell-tab"
    let choose: (String) -> Void

    var body: some View {
        Group {
            switch theme.style.tabForm {
            case .cells: cells
            case .underline: underlined
            }
        }
        .animation(theme.motion.animation(theme.motion.fast), value: selection)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(label)
    }

    private func button(_ tab: ShellTab, @ViewBuilder label: () -> some View) -> some View {
        let isOn = tab.id == selection
        return Button { choose(tab.id) } label: { label() }
            .buttonStyle(.plain)
            .accessibilityLabel(tab.count.map { "\(tab.title), \($0)" } ?? tab.title)
            .accessibilityValue(isOn ? "Selected" : "")
            .accessibilityAddTraits(isOn ? .isSelected : [])
            .accessibilityIdentifier("\(identifierPrefix)-\(tab.id)")
    }

    private func marker(_ isOn: Bool) -> some View {
        Rectangle().fill(.theme(\.color.focus)).frame(height: isOn ? theme.line.selectedMarker : 0)
    }

    private var cells: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.control, style: .continuous)
        return HStack(spacing: 0) {
            ForEach(Array(tabs.enumerated()), id: \.element.id) { index, tab in
                let isOn = tab.id == selection
                if index > 0 { ThemeRule(vertical: true) }
                button(tab) {
                    HStack(spacing: Space.s) {
                        Text(tab.title).themeType(theme.type.heading).textCase(nil)
                            .foregroundStyle(.theme(isOn ? \.color.foreground : \.color.secondary))
                        if let count = tab.count {
                            Text("\(count)").themeType(theme.type.heading).monospacedDigit()
                                .foregroundStyle(.theme(count > 0 && tab.tone != .neutral ? tab.tone.role : \.color.foreground))
                                .contentTransition(.numericText())
                        }
                    }
                    .lineLimit(1)
                    .padding(.horizontal, theme.space.sectionInset)
                    .frame(minHeight: theme.space.tabHeight)
                    .background(isOn ? theme.color.panel.color : Color.clear)
                    .overlay(alignment: .bottom) { marker(isOn) }
                    .contentShape(Rectangle())
                }
            }
            Spacer(minLength: 0)
        }
        .background(theme.color.well.color)
        .clipShape(shape)
        .overlay { shape.strokeBorder(.theme(\.color.hair), lineWidth: theme.line.hairline) }
    }

    private var underlined: some View {
        HStack(spacing: Space.l + Space.xs) {
            ForEach(tabs) { tab in
                let isOn = tab.id == selection
                button(tab) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                        Text(tab.title).themeType(theme.type.body)
                            .foregroundStyle(.theme(isOn ? \.color.foreground : \.color.secondary))
                        if let count = tab.count {
                            Text("\(count)").themeType(theme.shell.countType).monospacedDigit()
                                .foregroundStyle(.theme(count > 0 && tab.tone != .neutral ? tab.tone.role : \.shell.countInk))
                                .contentTransition(.numericText())
                        }
                    }
                    .lineLimit(1)
                    .frame(minHeight: theme.space.tabHeight)
                    .overlay(alignment: .bottom) { marker(isOn) }
                    .contentShape(Rectangle())
                }
            }
            Spacer(minLength: 0)
        }
        // The one hairline the tabs sit on. The chosen tab's marker is drawn over it.
        .background(alignment: .bottom) { ThemeRule() }
    }
}

extension ShellReadoutStrip where Trailing == EmptyView {
    init(cells: [ShellReadout], large: Bool = false, open: ((String) -> Void)? = nil) {
        self.init(cells: cells, large: large, open: open) { EmptyView() }
    }
}

/// The presence readout, which is also the control: the presence the servers show now, and the
/// five choices in a native menu.
struct ShellPresenceMenu: View {
    let profile: CommanderProfile
    let pick: (MultiplayerPresenceChoice) -> Void

    var body: some View {
        // The readout is the picture. The control over it is AppKit's own pull-down button, which
        // a window's toolbar exposes as a menu button; a SwiftUI menu there was drawn and worked by
        // mouse but had no element of its own.
        ShellReadoutCell(readout: ShellReadout(id: "presence", label: "presence", value: profile.spokenPresence,
                                               lamp: profile.presence?.lamp ?? .off),
                         opensMenu: true)
            .accessibilityHidden(true)
            .overlay { ShellPresencePullDown(profile: profile, pick: pick) }
            .fixedSize()
            .help("Choose the presence your friends see")
    }
}

/// The presence choices as a native pull-down button with nothing drawn: one element named
/// "Your presence" whose value is the presence in force ("Auto: Busy"), with a check beside the
/// choice in force.
struct ShellPresencePullDown: NSViewRepresentable {
    static let label = "Your presence"

    let profile: CommanderProfile
    let pick: (MultiplayerPresenceChoice) -> Void

    final class Coordinator: NSObject {
        var pick: (MultiplayerPresenceChoice) -> Void = { _ in }

        @MainActor @objc func choose(_ item: NSMenuItem) {
            guard let raw = item.representedObject as? String, let choice = MultiplayerPresenceChoice(rawValue: raw) else { return }
            pick(choice)
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSPopUpButton {
        let button = NSPopUpButton(frame: .zero, pullsDown: true)
        button.isBordered = false
        button.isTransparent = true
        // The readout under it draws the one chevron. A pull-down in a toolbar draws its own arrow
        // even while transparent, so the cell is told to draw none.
        (button.cell as? NSPopUpButtonCell)?.arrowPosition = .noArrow
        button.autoenablesItems = false
        button.identifier = NSUserInterfaceItemIdentifier("shell-presence")
        button.setAccessibilityIdentifier("shell-presence")
        // An AppKit control's accessibility element is its cell, so the name goes on the cell.
        button.cell?.setAccessibilityIdentifier("shell-presence")
        button.cell?.setAccessibilityLabel(Self.label)
        button.cell?.setAccessibilityHelp("Opens a list to choose from")
        fill(button, context.coordinator)
        return button
    }

    func updateNSView(_ button: NSPopUpButton, context: Context) { fill(button, context.coordinator) }

    /// The button takes the readout's size, whatever its own title would ask for.
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: NSPopUpButton, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions()
    }

    private func fill(_ button: NSPopUpButton, _ coordinator: Coordinator) {
        coordinator.pick = pick
        button.removeAllItems()
        // A pull-down's first item is its title. It is what the button reports as its value.
        button.addItem(withTitle: profile.spokenPresence)
        for choice in MultiplayerPresenceChoice.allCases {
            let item = NSMenuItem(title: choice.title, action: #selector(Coordinator.choose(_:)), keyEquivalent: "")
            item.target = coordinator
            item.representedObject = choice.rawValue
            item.state = choice == profile.choice ? .on : .off
            button.menu?.addItem(item)
        }
        button.cell?.setAccessibilityValue(profile.spokenPresence)
    }
}

/// One entry in a toolbar pull-down: a command, or a separator.
struct ShellMenuCommand: Identifiable {
    let id: String
    var title = ""
    var isEnabled = true
    var isSeparator = false
    var run: @MainActor () -> Void = {}

    static func separator(_ id: String) -> ShellMenuCommand { ShellMenuCommand(id: id, isSeparator: true) }
}

/// A readout that is also a menu of commands: the readout is the picture, and AppKit's own
/// pull-down button with nothing drawn lies over it, as the presence menu does. One element named
/// `label` whose value is the readout's figure.
struct ShellCommandMenu: View {
    let readout: ShellReadout
    let label: String
    let help: String
    let commands: [ShellMenuCommand]

    var body: some View {
        ShellReadoutCell(readout: readout, opensMenu: true)
            .accessibilityHidden(true)
            .overlay { ShellCommandPullDown(label: label, value: readout.spoken ?? readout.value, identifier: "shell-\(readout.id)",
                                            commands: commands) }
            .fixedSize()
            .help(help)
    }
}

/// The pull-down under `ShellCommandMenu`: a transparent `NSPopUpButton` whose items run commands.
struct ShellCommandPullDown: NSViewRepresentable {
    let label: String
    let value: String
    let identifier: String
    let commands: [ShellMenuCommand]

    final class Coordinator: NSObject {
        var commands: [String: @MainActor () -> Void] = [:]

        @MainActor @objc func choose(_ item: NSMenuItem) {
            guard let id = item.representedObject as? String else { return }
            commands[id]?()
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSPopUpButton {
        let button = NSPopUpButton(frame: .zero, pullsDown: true)
        button.isBordered = false
        button.isTransparent = true
        (button.cell as? NSPopUpButtonCell)?.arrowPosition = .noArrow
        button.autoenablesItems = false
        button.identifier = NSUserInterfaceItemIdentifier(identifier)
        button.setAccessibilityIdentifier(identifier)
        button.cell?.setAccessibilityIdentifier(identifier)
        button.cell?.setAccessibilityLabel(label)
        button.cell?.setAccessibilityHelp("Opens a list to choose from")
        fill(button, context.coordinator)
        return button
    }

    func updateNSView(_ button: NSPopUpButton, context: Context) { fill(button, context.coordinator) }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: NSPopUpButton, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions()
    }

    private func fill(_ button: NSPopUpButton, _ coordinator: Coordinator) {
        coordinator.commands = Dictionary(uniqueKeysWithValues: commands.filter { !$0.isSeparator }.map { ($0.id, $0.run) })
        button.removeAllItems()
        // A pull-down's first item is its title, and what the button reports as its value.
        button.addItem(withTitle: value)
        for command in commands {
            if command.isSeparator {
                button.menu?.addItem(.separator())
                continue
            }
            let item = NSMenuItem(title: command.title, action: #selector(Coordinator.choose(_:)), keyEquivalent: "")
            item.target = coordinator
            item.representedObject = command.id
            item.isEnabled = command.isEnabled
            button.menu?.addItem(item)
        }
        button.cell?.setAccessibilityValue(value)
    }
}

/// The network intents the toolbar's host menu offers: run this Mac's relay, and reach others.
struct ShellHostingActions {
    var start: @MainActor () -> Void = {}
    var stop: @MainActor () -> Void = {}
    /// Opens Add server with this relay's address filled in.
    var addHosted: @MainActor () -> Void = {}
    /// Opens Add server empty: connect to someone else's relay, or paste an invite link.
    var addServer: @MainActor () -> Void = {}
    /// Opens the Hosting page.
    var openHosting: @MainActor () -> Void = {}
}

/// The toolbar's host menu: whether this Mac is hosting a relay, and the quick ways to start or
/// stop it, share its address, or connect to another relay.
struct ShellHostMenu: View {
    let host: MultiplayerHostSummary
    /// The relay is already in the server list.
    let isSaved: Bool
    let actions: ShellHostingActions

    var body: some View {
        ShellCommandMenu(readout: ShellReadout(id: "host", label: "host", value: host.figure, lamp: host.lamp,
                                               tone: host.phase == .unavailable ? .failure : .neutral, spoken: host.spoken),
                         label: "Hosting", help: "Start or stop the relay on this Mac, or add a server",
                         commands: commands)
    }

    private var commands: [ShellMenuCommand] {
        var list: [ShellMenuCommand] = []
        if host.canStop || host.phase == .stopping {
            list.append(ShellMenuCommand(id: "stop", title: "Stop hosting", isEnabled: host.canStop, run: actions.stop))
        } else {
            list.append(ShellMenuCommand(id: "start", title: host.phase == .unconfigured ? "Set up hosting…" : "Start hosting",
                                         isEnabled: host.canStart || host.phase == .unconfigured,
                                         run: host.phase == .unconfigured ? actions.openHosting : actions.start))
        }
        if host.phase == .running, !host.url.isEmpty {
            let url = host.url
            list.append(ShellMenuCommand(id: "copy", title: "Copy relay address") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(url, forType: .string)
            })
            if !isSaved {
                list.append(ShellMenuCommand(id: "add-hosted", title: "Add this relay as a server…", run: actions.addHosted))
            }
        }
        list.append(.separator("connect"))
        list.append(ShellMenuCommand(id: "add-server", title: "Connect to a server…", run: actions.addServer))
        list.append(ShellMenuCommand(id: "hosting", title: "Hosting on this Mac…", run: actions.openHosting))
        return list
    }
}

/// The toolbar's readouts: server health, this Mac's relay, then presence when the sidebar doesn't
/// hold it. A window's toolbar exposes each of its items as one element, so in a window they are
/// separate items (`part`): a "servers" button, a "Hosting" menu button and a "Your presence" menu
/// button, side by side. Drawn without a window they are one strip.
struct ShellToolbarReadouts: View {
    enum Part { case both, servers, host, presence }

    var part = Part.both
    let servers: CommanderServerHealth
    /// Nil where the profile and presence sit in the sidebar footer.
    let profile: CommanderProfile?
    let openServers: () -> Void
    let pickPresence: (MultiplayerPresenceChoice) -> Void
    /// This Mac's relay. Nil leaves the host menu out.
    var host: MultiplayerHostSummary? = nil
    var hostIsSaved = false
    var hosting = ShellHostingActions()

    private var lamp: ThemeLamp.Kind {
        switch servers.tone {
        case .working: .on
        case .attention: .busy
        case .failure: .error
        default: .off
        }
    }

    var body: some View {
        let cell = ShellReadout(id: "servers", label: "servers", value: servers.figure, lamp: lamp,
                                tone: servers.tone == .working ? .neutral : servers.tone,
                                spoken: "servers, \(servers.spoken)")
        switch part {
        case .both:
            ShellReadoutStrip(cells: [cell], open: { _ in openServers() }) {
                if let host {
                    ShellHostMenu(host: host, isSaved: hostIsSaved, actions: hosting)
                    if profile != nil { ThemeRule(vertical: true) }
                }
                if let profile { ShellPresenceMenu(profile: profile, pick: pickPresence) }
            }
        case .servers:
            ShellReadoutStrip(cells: [cell], open: { _ in openServers() })
        case .host:
            if let host {
                ShellReadoutStrip(cells: []) { ShellHostMenu(host: host, isSaved: hostIsSaved, actions: hosting) }
            }
        case .presence:
            if let profile {
                ShellReadoutStrip(cells: []) { ShellPresenceMenu(profile: profile, pick: pickPresence) }
            }
        }
    }
}

/// A few options as joined cells on one hairline frame. The chosen cell is filled `focus`.
struct ShellSegments<Option: Hashable>: View {
    @Environment(\.theme) private var theme
    let options: [(value: Option, title: String, help: String)]
    let selection: Option
    let choose: (Option) -> Void

    var body: some View {
        let shape = theme.controlShape
        HStack(spacing: 0) {
            ForEach(Array(options.enumerated()), id: \.offset) { index, option in
                let isOn = option.value == selection
                if index > 0 { ThemeRule(vertical: true) }
                Button { choose(option.value) } label: {
                    Text(option.title)
                        .themeType(theme.pageType.control)
                        .foregroundStyle(.theme(isOn ? \.color.onAccent : \.surface.controlInk))
                        .lineLimit(1)
                        .padding(.horizontal, Space.m - 2)
                        .frame(minHeight: theme.space.controlHeight)
                        .background {
                            if isOn { Rectangle().fill(theme.surface.primaryFill.style) }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(option.help)
                .accessibilityLabel(option.help)
                .accessibilityValue(isOn ? "Selected" : "")
                .accessibilityAddTraits(isOn ? .isSelected : [])
            }
        }
        .fixedSize()
        .clipShape(shape)
        .overlay { shape.strokeBorder(.theme(\.surface.controlEdge), lineWidth: theme.line.hairline) }
        .animation(theme.motion.animation(theme.motion.fast), value: selection)
    }
}

/// The person at this Mac, for a sidebar footer: a round avatar, the name, and the presence as a
/// lamp and a word that opens the presence choices.
struct ShellProfileRow: View {
    @Environment(\.theme) private var theme
    let profile: CommanderProfile
    let pick: (MultiplayerPresenceChoice) -> Void

    var body: some View {
        Menu {
            ForEach(MultiplayerPresenceChoice.allCases) { option in
                Button { pick(option) } label: {
                    if option == profile.choice {
                        Label(option.title, systemImage: "checkmark")
                    } else {
                        Text(option.title)
                    }
                }
            }
        } label: {
            HStack(spacing: Space.s + 1) {
                ThemeAvatar(image: nil, name: profile.name, size: theme.space.rowIcon)
                VStack(alignment: .leading, spacing: 2) {
                    Text(profile.name).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                    HStack(spacing: Space.xs + 1) {
                        ThemeLamp(kind: profile.presence?.lamp ?? .off, size: 8)
                        Text(profile.presenceTitle).themeType(theme.type.state).foregroundStyle(.theme(\.color.secondary))
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: Space.xs)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: theme.type.label.size - 1, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
            }
            .padding(.horizontal, Space.s + 1)
            .padding(.vertical, Space.s)
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .help("Choose the presence your friends see")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(profile.name), your presence")
        .accessibilityValue(profile.presenceTitle)
        .accessibilityHint("Opens a list to choose from")
        .accessibilityIdentifier("shell-profile")
    }
}

/// The sidebar's own heading: the app, and where its service runs.
struct ShellBrandHeader: View {
    @Environment(\.theme) private var theme
    var title = "Commander"
    var brand = ShellBrand()

    var body: some View {
        HStack(spacing: Space.m - 1) {
            if theme.navigationFloats { BrandMark() }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                ThemeStatus(text: brand.state, tone: brand.tone)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
    }
}
