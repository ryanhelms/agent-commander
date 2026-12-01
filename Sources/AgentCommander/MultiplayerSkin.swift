import AppKit
import SwiftUI

// ATOMIC LEVEL: Atoms and molecules of the tray's own skin.
// Direction: an operations console for an agent network. Hard lines, hairline grids, corners of
// two points or less, monospace for anything that is data, a lamp and a word for every state.
// Identity is shown as it is verified: pins and fingerprints as hash chips with copy. Agents are
// square, people are round. Every colour, radius, face and pace is a role of the app theme, read
// from `@Environment(\.theme)` directly or through `ThemeRole`, so a theme restyles the
// skin and no atom asks which theme is active.
// No stock macOS control is drawn here. Each control is a Button, Menu, Toggle or text field
// underneath, so keyboard focus, the focus ring, VoiceOver and the menu bar panel behave natively.
//   Atoms:      MultiplayerSpinner, MultiplayerMark, MultiplayerMeter
//   Molecules:  MultiplayerSegments, MultiplayerHashChip, MultiplayerAgentChip,
//               MultiplayerStatusStrip, MultiplayerTabBar, MultiplayerReadout
// The field box, the menu field and the lamp's pulse are in ThemeVocabulary.swift.

// MARK: - Atoms

/// Work in progress: an arc that turns, or stands still when motion is reduced.
struct MultiplayerSpinner: View {
    var size: CGFloat = 12
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        TimelineView(.animation(minimumInterval: 1.0 / 30, paused: reduceMotion)) { context in
            let turn = reduceMotion ? 0 : context.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.1) / 1.1
            Circle()
                .trim(from: 0.08, to: 0.7)
                .stroke(ThemeRole.focus, style: StrokeStyle(lineWidth: 1.5, lineCap: .butt))
                .rotationEffect(.degrees(turn * 360))
        }
        .frame(width: size, height: size)
        .accessibilityElement()
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("In progress")
    }
}

/// The square mark of a thing that isn't a person: an agent, a repository, a state.
struct MultiplayerMark: View {
    let symbol: String
    var tone: Tone = .neutral
    var size: CGFloat = MultiplayerLayout.rowIcon
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayChip
        Image(systemName: symbol)
            .font(.system(size: size * 0.42, weight: .medium))
            .foregroundStyle(tone == .neutral ? AnyShapeStyle(.inkSecondary) : AnyShapeStyle(tone.color))
            .frame(width: size, height: size)
            .background(ThemeRole.markFill, in: shape)
            .overlay { shape.strokeBorder(tone == .neutral ? ThemeRole.markEdge : tone.color.opacity(0.55)) }
            .accessibilityHidden(true)
    }
}

/// How much of a limit is used: a segmented bar, with the figures beside it said in words.
struct MultiplayerMeter: View {
    let used: Int
    let limit: Int
    var cells = 16
    /// The bar counts something wanted, such as accepted results: it stays `working` when full.
    var isGood = false

    private var fraction: Double { limit > 0 ? min(Double(used) / Double(limit), 1) : 0 }
    @Environment(\.theme) private var theme

    var body: some View {
        let lit = Int((fraction * Double(cells)).rounded(.up))
        let color = isGood ? ThemeRole.working : fraction >= 1 ? ThemeRole.failure : fraction >= 0.8 ? ThemeRole.attention : ThemeRole.working
        HStack(spacing: 2) {
            ForEach(0..<cells, id: \.self) { index in
                Rectangle()
                    .fill(index < lit ? color : ThemeRole.hair)
                    .frame(width: 5, height: 9)
            }
        }
        .animation(theme.motion.animation(theme.motion.slow), value: lit)
        .accessibilityElement()
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("\(Int((fraction * 100).rounded())) percent\(isGood ? "" : " used")")
    }
}

// MARK: - Molecules

/// A few named options, one chosen: joined cells on one hairline frame.
struct MultiplayerSegments<Option: Hashable>: View {
    let label: String
    let options: [Option]
    let title: (Option) -> String
    @Binding var selection: Option
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayControl
        HStack(spacing: 0) {
            ForEach(Array(options.enumerated()), id: \.element) { index, option in
                let isOn = option == selection
                if index > 0 { Rectangle().fill(ThemeRole.controlEdge).frame(width: 1) }
                Button { selection = option } label: {
                    Text(title(option))
                        .font(ThemeRole.data)
                        .foregroundStyle(isOn ? ThemeRole.onAccent : ThemeRole.controlInk)
                        .lineLimit(1)
                        .padding(.horizontal, 6)
                        .frame(maxWidth: .infinity, minHeight: theme.space.controlHeight)
                        .background { if isOn { Rectangle().fill(ThemeRole.primaryFill) } }
                        .contentShape(Rectangle())
                }
                .buttonStyle(MultiplayerRowButtonStyle())
                .accessibilityLabel(title(option))
                .accessibilityValue(isOn ? "Selected" : "")
                .accessibilityAddTraits(isOn ? .isSelected : [])
            }
        }
        .clipShape(shape)
        .overlay { shape.strokeBorder(ThemeRole.controlEdge) }
        .animation(theme.motion.animation(theme.motion.fast), value: selection)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(label)
    }
}

/// A key as identity: what it is, the hash cut short, whether it is pinned, and a way to copy it.
struct MultiplayerHashChip: View {
    enum Trust: Equatable {
        case pinned, system, changed, plain

        var title: String? {
            switch self {
            case .pinned: "Pinned"
            case .system: "System trust"
            case .changed: "Changed"
            case .plain: nil
            }
        }

        var symbol: String {
            switch self {
            case .pinned: "pin.fill"
            case .system: "checkmark.shield"
            case .changed: "exclamationmark.triangle.fill"
            case .plain: "number"
            }
        }

        var color: Color {
            switch self {
            case .pinned, .system: ThemeRole.working
            case .changed: ThemeRole.failure
            case .plain: ThemeRole.secondary
            }
        }
    }

    let label: String
    /// The full value: a colon-separated fingerprint or any other hash. Empty shows the trust alone.
    let hash: String
    var trust: Trust = .plain
    var onCopy: ((String) -> Void)? = nil
    @State private var copied = false
    @Environment(\.theme) private var theme

    /// "9E:D9:9C…C6:55:BF": the head and the tail, which is what people compare first.
    static func short(_ hash: String) -> String {
        let parts = hash.split(separator: ":")
        if parts.count > 6 { return parts.prefix(3).joined(separator: ":") + "…" + parts.suffix(3).joined(separator: ":") }
        return hash.count > 18 ? "\(hash.prefix(8))…\(hash.suffix(6))" : hash
    }

    var body: some View {
        let shape = theme.trayChip
        HStack(spacing: 0) {
            HStack(spacing: 4) {
                Image(systemName: trust.symbol).font(.system(size: 8.5, weight: .semibold))
                Text(trust.title ?? label).font(ThemeRole.label)
            }
            .foregroundStyle(trust.color)
            .padding(.horizontal, 5)
            .frame(maxHeight: .infinity)
            .background(trust.color.opacity(0.12))
            if !hash.isEmpty {
                Rectangle().fill(trust.color.opacity(0.45)).frame(width: 1)
                Text(Self.short(hash))
                    .font(ThemeRole.fingerprint)
                    .foregroundStyle(ThemeRole.foreground)
                    .lineLimit(1)
                    .padding(.horizontal, 6)
                if let onCopy {
                    Rectangle().fill(ThemeRole.tagEdge).frame(width: 1)
                    Button {
                        onCopy(hash)
                        copied = true
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(.system(size: 9, weight: .medium))
                            .foregroundStyle(copied ? ThemeRole.working : ThemeRole.secondary)
                            .frame(width: 20)
                            .frame(maxHeight: .infinity)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("Copy the full \(label.lowercased())")
                    .accessibilityLabel("Copy the full \(label.lowercased())")
                }
            }
        }
        .frame(height: theme.space.chipHeightMax)
        .fixedSize()
        .clipShape(shape)
        .overlay { shape.strokeBorder(trust.color.opacity(0.45)) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(hash.isEmpty ? (trust.title ?? label) : "\(label), \(trust.title ?? "not pinned"), \(Self.short(hash))")
    }

    @MainActor static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

/// What runs an agent: its harness and model, and how many it can run at once.
struct MultiplayerAgentChip: View {
    let capabilities: MultiplayerCapabilities
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayChip
        let parts = [capabilities.harness.isEmpty ? nil : MultiplayerCapabilities.harnessTitle(capabilities.harness),
                     capabilities.model.isEmpty ? nil : capabilities.model.multiplayerDisplay].compactMap { $0 }
        HStack(spacing: 0) {
            ForEach(Array(parts.enumerated()), id: \.offset) { index, part in
                if index > 0 { Rectangle().fill(ThemeRole.tagEdge).frame(width: 1) }
                Text(part)
                    .font(ThemeRole.label)
                    .foregroundStyle(index == 0 ? ThemeRole.focus : ThemeRole.foreground)
                    .padding(.horizontal, 5)
                    .frame(maxHeight: .infinity)
                    .background(index == 0 ? ThemeRole.selection : Color.clear)
            }
            if let slots = capabilities.slots {
                Rectangle().fill(ThemeRole.tagEdge).frame(width: 1)
                Text("×\(slots)")
                    .font(ThemeRole.label)
                    .foregroundStyle(.inkSecondary)
                    .padding(.horizontal, 5)
            }
        }
        .frame(height: theme.space.chipHeightMin)
        .fixedSize()
        .clipShape(shape)
        .overlay { shape.strokeBorder(ThemeRole.tagEdge) }
        .accessibilityElement()
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel(capabilities.headline ?? "Agent")
    }
}

/// One figure of the status strip or of a readout: a small label over a value.
struct MultiplayerReadout: Identifiable {
    let id: String
    let label: String
    let value: String
    var lamp: ThemeLamp.Kind? = nil
    var tone: Tone = .neutral
    /// What VoiceOver says for the whole cell.
    var spoken: String? = nil
}

/// The tray's telemetry line: a hairline grid of readouts that stays above the tabs.
struct MultiplayerStatusStrip<Trailing: View>: View {
    let cells: [MultiplayerReadout]
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(cells.enumerated()), id: \.element.id) { index, cell in
                if index > 0 { Rectangle().fill(ThemeRole.hair).frame(width: 1) }
                VStack(alignment: .leading, spacing: 2) {
                    Text(cell.label)
                        .font(ThemeRole.label)
                        .foregroundStyle(.inkSecondary)
                        .lineLimit(1)
                    HStack(spacing: 5) {
                        if let lamp = cell.lamp { ThemeLamp(kind: lamp, size: 8, pulses: true) }
                        Text(cell.value)
                            .font(ThemeRole.figure)
                            .foregroundStyle(cell.tone == .neutral ? ThemeRole.foreground : cell.tone.color)
                            .lineLimit(1)
                            .minimumScaleFactor(0.8)
                            .multiplayerTicking(cell.value)
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel(cell.spoken ?? "\(cell.label), \(cell.value)")
            }
            trailing
        }
        .background(ThemeRole.footerFill)
        .overlay(alignment: .bottom) { Rectangle().fill(ThemeRole.hair).frame(height: 1) }
    }
}

extension MultiplayerStatusStrip where Trailing == EmptyView {
    init(cells: [MultiplayerReadout]) {
        self.init(cells: cells) { EmptyView() }
    }
}

/// The tray's three places. The chosen tab carries the focus colour on its lower edge.
struct MultiplayerTabBar: View {
    struct Tab: Identifiable {
        let id: MultiplayerTrayTab
        var count = 0
        var isHot = false
    }

    let tabs: [Tab]
    @Binding var selection: MultiplayerTrayTab
    @Environment(\.theme) private var theme

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(tabs.enumerated()), id: \.element.id) { index, tab in
                let isOn = tab.id == selection
                if index > 0 { Rectangle().fill(ThemeRole.hair).frame(width: 1) }
                Button { selection = tab.id } label: {
                    HStack(spacing: 6) {
                        Image(systemName: tab.id.symbol).font(.system(size: 11, weight: .medium))
                        Text(tab.id.title).font(ThemeRole.heading)
                        if tab.count > 0 {
                            Text("\(tab.count)")
                                .multiplayerTicking(tab.count)
                                .font(ThemeRole.label)
                                .foregroundStyle(tab.isHot ? ThemeRole.highlightInk : ThemeRole.foreground)
                                .padding(.horizontal, 4)
                                .frame(minWidth: 16, minHeight: 14)
                                .background(tab.isHot ? ThemeRole.highlightFill : ThemeRole.hair, in: theme.trayChip)
                        }
                    }
                    .foregroundStyle(isOn ? ThemeRole.foreground : ThemeRole.secondary)
                    .frame(maxWidth: .infinity, minHeight: theme.space.tabHeight)
                    .background { if isOn { Rectangle().fill(ThemeRole.panelFill) } else { ThemeRole.unselectedFill } }
                    .overlay(alignment: .bottom) {
                        // The chosen tab's marker is as thick as the theme's selection marker; a theme
                        // without one keeps the hairline and tells the tabs apart by their fills.
                        let marked = isOn && theme.line.selectedMarker > 0
                        Rectangle().fill(marked ? ThemeRole.focus : ThemeRole.hair)
                            .frame(height: marked ? theme.line.selectedMarker : theme.line.hairline)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(MultiplayerRowButtonStyle())
                .keyboardShortcut(tab.id.shortcut, modifiers: .command)
                .help("\(tab.id.title) (⌘\(String(tab.id.shortcut.character)))")
                .accessibilityLabel(tab.count > 0 ? "\(tab.id.title), \(tab.count) \(tab.id.countNoun)" : tab.id.title)
                .accessibilityValue(isOn ? "Selected" : "")
                .accessibilityAddTraits(isOn ? [.isSelected] : [])
                .accessibilityHint("Tab \(index + 1) of \(tabs.count)")
            }
        }
        .animation(theme.motion.animation(theme.motion.fast), value: selection)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sections")
        .accessibilityAddTraits(.isTabBar)
    }
}

/// The tray's three primary places.
enum MultiplayerTrayTab: String, CaseIterable, Identifiable, Sendable {
    case agents, network, people

    var id: String { rawValue }

    var title: String {
        switch self {
        case .agents: "Agents"
        case .network: "Network"
        case .people: "People"
        }
    }

    var symbol: String {
        switch self {
        case .agents: "terminal"
        case .network: "point.3.connected.trianglepath.dotted"
        case .people: "person.2"
        }
    }

    var shortcut: KeyEquivalent {
        switch self {
        case .agents: "1"
        case .network: "2"
        case .people: "3"
        }
    }

    /// What the tab's count counts, for VoiceOver.
    var countNoun: String {
        switch self {
        case .agents: "waiting on you"
        case .network: "need attention"
        case .people: "new"
        }
    }
}

// MARK: - Motion

/// The tray's motion tokens: short, eased out, never a bounce. With Reduce Motion on, movement
/// becomes a fade or nothing. The motion modifiers below read the pace of the current theme
/// (`theme.motion`). These constants are the console theme's, for code that animates outside a
/// view, such as a model's `withAnimation`.
extension ThemeRole {
    enum Motion {
        private static let motion = Theme.console.motion

        /// Hover and press feedback.
        static let fast = motion.fast
        /// A row arriving or leaving, a tab changing, a count ticking.
        static let standard = motion.standard
        /// A meter filling.
        static let slow = motion.slow
        /// One beat of a live lamp.
        static let pulse = motion.pulse
        /// How far an arriving row travels.
        static let travel = motion.travel

        static func ease(_ duration: Double = standard) -> Animation { motion.animation(duration) }
    }
}

/// A row that arrives by sliding in under a fade and leaves by fading: an approval answered, a
/// trace line streaming in. With Reduce Motion it only fades.
struct MultiplayerArriving: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        content.transition(reduceMotion
            ? .opacity
            : .asymmetric(insertion: .opacity.combined(with: .offset(y: -theme.motion.travel)),
                          removal: .opacity.combined(with: .offset(x: theme.motion.travel))))
    }
}

/// Animates a list as its rows come and go, at the tray's standard pace.
struct MultiplayerStreaming<Value: Equatable>: ViewModifier {
    let value: Value
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        content.animation(theme.motion.animation(theme.motion.standard), value: value)
    }
}

/// A figure that ticks to its new value instead of jumping.
struct MultiplayerTicking<Value: Equatable>: ViewModifier {
    let value: Value
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        content
            .contentTransition(reduceMotion ? .opacity : .numericText())
            .animation(theme.motion.animation(theme.motion.standard), value: value)
    }
}

/// Hover and press feedback for a custom control: a tint under the pointer, a dip when pressed.
struct MultiplayerResponsive: ViewModifier {
    var isPressed = false
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        content
            .background(ThemeRole.foreground.opacity(!isEnabled ? 0 : isPressed ? 0.10 : hovering ? 0.06 : 0))
            .onHover { hovering = $0 }
            .animation(theme.motion.animation(theme.motion.fast), value: hovering)
            .animation(theme.motion.animation(theme.motion.fast), value: isPressed)
    }
}

/// A plain button that still answers the pointer: for rows, tabs and cells that are buttons.
struct MultiplayerRowButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.modifier(MultiplayerResponsive(isPressed: configuration.isPressed))
    }
}

extension View {
    func multiplayerArriving() -> some View { modifier(MultiplayerArriving()) }
    func multiplayerStreaming<Value: Equatable>(_ value: Value) -> some View { modifier(MultiplayerStreaming(value: value)) }
    func multiplayerTicking<Value: Equatable>(_ value: Value) -> some View { modifier(MultiplayerTicking(value: value)) }
}
