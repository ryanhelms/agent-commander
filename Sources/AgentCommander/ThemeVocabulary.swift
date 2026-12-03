import AppKit
import SwiftUI

// ATOMIC LEVEL: Atoms and molecules (theme layer).
// The vocabulary the shell, the page renderer and every mode's pages draw with. It began in the
// network tray and is drawn there unchanged. Every colour, radius, face and pace is a role of the
// app theme, read from `@Environment(\.theme)` directly or through `ThemeRole` (ThemeRoles.swift),
// so no component asks which theme is active. Each takes values and emits a targeted action; none
// reads a model. No stock macOS control is drawn here. Each control is a Button, Menu, Toggle or
// text field underneath, so keyboard focus, the focus ring and accessibility behave natively.
//
//   Atoms:      ThemeLamp, ThemePulse, ThemeSpinner, ThemeSwatch, ThemeSwitchStyle, ThemeAvatar,
//               ThemeBadge, ThemeFieldBox, ThemeTextField, ThemeTextArea, ThemeWell
//   Molecules:  ThemeBand, ThemeLabeledField, ThemeMenuField, ThemeSummaryLine, ThemeOutputWell,
//               ThemeStateLabel
//
// The cockpit's `StatusLamp`, `LabeledField`, `MenuField` and `TextArea` are different components
// with their own look. They stay where they are. `ThemeField` (ThemeAtoms.swift) is the page
// field's box; the labelled field here is `ThemeLabeledField`.

// MARK: - Atoms

/// A status lamp. Each state has its own shape as well as its colour, and a word always sits beside it.
/// A theme whose status mark is a dot draws one round mark in the state's colour instead; the word
/// beside it still carries the state.
struct ThemeLamp: View {
    enum Kind: Equatable { case on, off, waiting, error, unknown, busy, away, doNotDisturb }

    let kind: Kind
    var size: CGFloat = 9
    /// A live lamp beats while it is on. Off by default, so lists of lamps stay still.
    var pulses = false
    @Environment(\.theme) private var theme

    var body: some View {
        Group {
            switch theme.style.statusMark {
            case .lamp: lamp
            case .dot: Circle().fill(dotColor).padding(size / 6)
            }
        }
        .frame(width: size, height: size)
        .modifier(ThemePulse(isLive: pulses && kind == .on, color: ThemeRole.working))
        .accessibilityHidden(true)
    }

    private var dotColor: Color {
        switch kind {
        case .on: ThemeRole.working
        case .off: ThemeRole.secondary
        case .waiting, .unknown: ThemeRole.focus
        case .error, .doNotDisturb: ThemeRole.failure
        case .busy, .away: ThemeRole.attention
        }
    }

    @ViewBuilder private var lamp: some View {
            switch kind {
            case .on:
                Circle().fill(ThemeRole.working)
            case .off:
                Circle().strokeBorder(.inkSecondary, lineWidth: 1.5)
            case .waiting:
                Circle().trim(from: 0.12, to: 0.88)
                    .stroke(ThemeRole.focus, style: StrokeStyle(lineWidth: 1.5, lineCap: .round))
                    .padding(0.75)
            case .error:
                RoundedRectangle(cornerRadius: 1).fill(ThemeRole.failure)
                    .padding(1)
                    .rotationEffect(.degrees(45))
            case .unknown:
                Circle().strokeBorder(ThemeRole.focus, lineWidth: 1.5)
            case .busy:
                RoundedRectangle(cornerRadius: 2).fill(ThemeRole.attention)
            case .away:
                Circle().strokeBorder(ThemeRole.attention, lineWidth: 1.5)
                    .background {
                        Circle().fill(ThemeRole.attention)
                            .mask(alignment: .leading) { Rectangle().frame(width: size / 2) }
                    }
            case .doNotDisturb:
                Circle().strokeBorder(ThemeRole.failure, lineWidth: 1.5)
                    .overlay { Rectangle().fill(ThemeRole.failure).frame(height: 2).padding(.horizontal, 1.5) }
            }
    }
}

extension Tone {
    /// The tone lamp (DESIGN.md): the lamp for a state the view knows only by its tone.
    var lamp: ThemeLamp.Kind {
        switch self {
        case .working: .on
        case .attention: .busy
        case .failure: .error
        case .focus: .unknown
        case .neutral: .off
        }
    }
}

/// A live lamp's beat: a ring that swells and fades around it. Still with Reduce Motion.
struct ThemePulse: ViewModifier {
    let isLive: Bool
    let color: Color
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var beat = false
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        content
            .background {
                if isLive, !reduceMotion {
                    Circle()
                        .stroke(color, lineWidth: 1)
                        .scaleEffect(beat ? 2.1 : 1)
                        .opacity(beat ? 0 : 0.7)
                        .onAppear {
                            withAnimation(.easeOut(duration: theme.motion.pulse).repeatForever(autoreverses: false)) { beat = true }
                        }
                }
            }
    }
}

/// Work in progress: an arc that turns, or stands still when motion is reduced.
struct ThemeSpinner: View {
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

/// A colour chip beside a name: the colour that marks one server wherever it is shown.
struct ThemeSwatch: View {
    let color: Color

    var body: some View {
        Rectangle()
            .fill(color)
            .frame(width: 4, height: 12)
            .accessibilityHidden(true)
    }
}

/// The tray's switch. The track is green when on and an outline when off, in a key window or not,
/// so the two states never look alike. It draws no label; the label is still spoken. A theme whose
/// switch is native gets the system switch in the theme's tint, also without its label.
struct ThemeSwitchStyle: ToggleStyle {
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.theme) private var theme

    @ViewBuilder func makeBody(configuration: Configuration) -> some View {
        switch theme.style.switchShape {
        case .native:
            Toggle(isOn: configuration.$isOn) { configuration.label }
                .toggleStyle(.switch)
                .controlSize(.small)
                .labelsHidden()
                .tint(theme.surface.switchTint.color)
        case .square:
            square(configuration)
        }
    }

    private func square(_ configuration: Configuration) -> some View {
        Button {
            configuration.isOn.toggle()
        } label: {
            let track = theme.trayControl
            track
                .fill(configuration.isOn ? ThemeRole.working : Color.clear)
                .overlay { track.strokeBorder(configuration.isOn ? ThemeRole.working : ThemeRole.secondary, lineWidth: 1.5) }
                .overlay(alignment: configuration.isOn ? .trailing : .leading) {
                    Rectangle()
                        .fill(configuration.isOn ? ThemeRole.panel : ThemeRole.secondary)
                        .frame(width: 10)
                        .padding(3.5)
                }
                .frame(width: 30, height: 18)
                .contentShape(Rectangle())
                .animation(theme.motion.animation(theme.motion.fast), value: configuration.isOn)
        }
        .buttonStyle(.plain)
        .opacity(isEnabled ? 1 : 0.45)
        .accessibilityRepresentation {
            Toggle(isOn: configuration.$isOn) { configuration.label }
        }
    }
}

/// A person's picture in a circle, or their initial when they have none. People are round; agents
/// and resources are square (MultiplayerMark).
struct ThemeAvatar: View {
    /// PNG or JPEG bytes.
    let image: Data?
    let name: String
    var size: CGFloat = 22

    var body: some View {
        let shape = Circle()
        Group {
            if let picture = image.flatMap(NSImage.init(data:)) {
                Image(nsImage: picture)
                    .resizable()
                    .interpolation(.high)
                    .aspectRatio(contentMode: .fill)
            } else {
                Text(name.sanitizedForDisplay.prefix(1).uppercased())
                    .font(.system(size: size * 0.46, weight: .semibold))
                    .foregroundStyle(.inkSecondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(ThemeRole.markFill)
            }
        }
        .frame(width: size, height: size)
        .clipShape(shape)
        .overlay { shape.strokeBorder(ThemeRole.markEdge) }
        .accessibilityHidden(true)
    }
}

/// A small outlined note beside a name.
struct ThemeBadge: View {
    let text: String
    var symbol: String? = nil
    var tone: Tone = .neutral
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayChip
        HStack(spacing: 3) {
            // The word carries the meaning. A tick symbol would otherwise be spoken as "Selected".
            if let symbol { Image(systemName: symbol).font(.system(size: 7.5, weight: .semibold)).accessibilityHidden(true) }
            Text(text).font(ThemeRole.label)
        }
            .foregroundStyle(tone == .neutral ? AnyShapeStyle(.inkSecondary) : AnyShapeStyle(tone.color))
            .lineLimit(1)
            .padding(.horizontal, 5)
            .frame(minHeight: 15)
            .background(tone == .neutral ? Color.clear : tone.color.opacity(0.12), in: shape)
            .overlay { shape.strokeBorder(tone == .neutral ? ThemeRole.tagEdge : tone.color.opacity(0.45)) }
    }
}

/// The tray's field: a sunken box with a hard edge that takes the focus colour.
struct ThemeFieldBox: ViewModifier {
    var focused = false
    /// The least height. The standard field takes the theme's field height.
    var height: CGFloat? = ThemeLayout.fieldHeight
    @Environment(\.theme) private var theme

    func body(content: Content) -> some View {
        let shape = theme.trayControl
        content
            .padding(.horizontal, 9)
            .frame(maxWidth: .infinity, minHeight: height == ThemeLayout.fieldHeight ? theme.space.fieldHeight : height,
                   alignment: .leading)
            .background(ThemeRole.fieldFill, in: shape)
            .overlay {
                shape.strokeBorder(focused ? ThemeRole.focus : ThemeRole.fieldEdge,
                                   lineWidth: focused ? theme.line.focusedField : theme.line.hairline)
            }
    }
}

extension View {
    func themeFieldBox(focused: Bool = false, height: CGFloat? = ThemeLayout.fieldHeight) -> some View {
        modifier(ThemeFieldBox(focused: focused, height: height))
    }
}

/// Native single-line text field in the cockpit's field box.
struct ThemeTextField: View {
    let label: String
    let placeholder: String
    @Binding var text: String
    var monospaced = false
    var isFocused = false

    @Environment(\.theme) private var theme
    var body: some View {
        TextField(placeholder, text: $text)
            .textFieldStyle(.plain)
            .font(monospaced ? .system(size: 13, design: .monospaced) : ThemeRole.name.font(in: theme))
            .foregroundStyle(ThemeRole.foreground)
            .autocorrectionDisabled()
            .themeFieldBox(focused: isFocused)
            .accessibilityLabel(label)
    }
}

/// Several lines of plain text in the tray's well, for a list the person edits.
struct ThemeTextArea: View {
    let label: String
    @Binding var text: String
    var lines = 3
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayControl
        TextEditor(text: $text)
            .font(ThemeRole.mono)
            .foregroundStyle(ThemeRole.foreground)
            .scrollContentBackground(.hidden)
            .autocorrectionDisabled()
            .padding(.horizontal, 5)
            .padding(.vertical, 6)
            .frame(height: CGFloat(lines) * 16 + 14)
            .background(ThemeRole.fieldFill, in: shape)
            .overlay { shape.strokeBorder(ThemeRole.fieldEdge) }
            .accessibilityLabel(label)
    }
}

/// A sunken block for a value the person reads closely.
struct ThemeWell<Content: View>: View {
    var edge: Color? = nil
    @Environment(\.theme) private var theme
    @ViewBuilder var content: Content

    var body: some View {
        let shape = theme.trayControl
        content
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ThemeRole.fieldFill, in: shape)
            .overlay { if let edge { shape.strokeBorder(edge) } }
    }
}

// MARK: - Molecules

/// One band of the tray: a padded region with a hairline under it. Inside a page's region
/// (`themeRegion`) the rule under it is the page's region rule, so a theme whose regions are open
/// parts its bands with space. In the tray every theme keeps the hairline.
struct ThemeBand<Content: View>: View {
    @Environment(\.theme) private var theme
    @Environment(\.isInPageRegion) private var inPageRegion
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            content
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.top, theme.space.bandTop)
                .padding(.bottom, theme.space.bandBottom)
                .frame(maxWidth: .infinity, alignment: .leading)
            Rectangle().fill(ThemeRole.hair).frame(height: inPageRegion ? theme.page.regionRule : theme.line.hairline)
        }
    }
}

/// A labeled control with its hint, or its validation problem in place of the hint.
struct ThemeLabeledField<Control: View>: View {
    let label: String
    var hint: String? = nil
    var problem: String? = nil
    @ViewBuilder var control: Control

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label)
                .font(ThemeRole.sub)
                .foregroundStyle(.inkSecondary)
                .accessibilityHidden(true)
            control
            if let problem {
                Label(problem, systemImage: "exclamationmark.circle")
                    .font(ThemeRole.sub)
                    .foregroundStyle(ThemeRole.failure)
                    .fixedSize(horizontal: false, vertical: true)
            } else if let hint {
                Text(hint)
                    .font(ThemeRole.sub)
                    .foregroundStyle(.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One value chosen from a list: a field that opens a menu.
struct ThemeMenuField<Option: Hashable>: View {
    let label: String
    let placeholder: String
    let options: [(value: Option, title: String)]
    @Binding var selection: Option
    var isEnabled = true

    var body: some View {
        let current = options.first { $0.value == selection }?.title
        Menu {
            ForEach(Array(options.enumerated()), id: \.offset) { _, option in
                Button { selection = option.value } label: {
                    if option.value == selection { Label(option.title, systemImage: "checkmark") } else { Text(option.title) }
                }
            }
        } label: {
            HStack(spacing: Space.s) {
                Text(current ?? placeholder)
                    .font(ThemeRole.name)
                    .foregroundStyle(current == nil ? AnyShapeStyle(.inkSecondary) : AnyShapeStyle(ThemeRole.foreground))
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: Space.s)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.inkSecondary)
            }
            .themeFieldBox()
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .disabled(!isEnabled || options.isEmpty)
        .opacity(isEnabled && !options.isEmpty ? 1 : 0.5)
        // The menu and its drawn label would otherwise each be offered as a menu button.
        .accessibilityElement(children: .combine)
        .accessibilityLabel(label)
        .accessibilityValue(current ?? placeholder)
        .accessibilityHint("Opens a list to choose from")
    }
}

/// A labeled value in a confirmation summary.
struct ThemeSummaryLine: View {
    let label: String
    let value: String
    var monospaced = false
    /// The value is a time: drawn in the `fingerprint` face, as every time is.
    var isTime = false

    @Environment(\.theme) private var theme
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.m) {
            Text(label)
                .font(ThemeRole.sub)
                .foregroundStyle(.inkSecondary)
                .frame(width: 72, alignment: .leading)
            Text(value.sanitizedForDisplay)
                .font(isTime ? ThemeRole.fingerprint.monospacedDigit().font(in: theme)
                      : monospaced ? .system(size: 13, weight: .medium, design: .monospaced) : ThemeRole.name.font(in: theme))
                .foregroundStyle(ThemeRole.foreground)
                .lineLimit(2)
                .truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .combine)
    }
}

/// The end of a command's or a test run's output, read closely.
struct ThemeOutputWell: View {
    let text: String
    var tone: Tone = .neutral
    var lines = 12

    var body: some View {
        ThemeWell(edge: tone == .neutral ? ThemeRole.hair : tone.color.opacity(0.45)) {
            ScrollView(.vertical) {
                Text(text.isEmpty ? "No output." : text)
                    .font(ThemeRole.mono)
                    .foregroundStyle(text.isEmpty ? AnyShapeStyle(.inkSecondary) : AnyShapeStyle(ThemeRole.foreground))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            .frame(maxHeight: CGFloat(lines) * 15)
            .defaultScrollAnchor(.bottom)
        }
        .accessibilityLabel("Output")
    }
}

/// A lamp with its word. The word is what is spoken; the lamp is not.
struct ThemeStateLabel: View {
    let lamp: ThemeLamp.Kind
    let text: String
    var tone: Tone = .neutral
    var pulses = false

    var body: some View {
        HStack(spacing: 5) {
            ThemeLamp(kind: lamp, pulses: pulses)
            Text(text)
                .font(ThemeRole.state)
                .foregroundStyle(tone == .neutral ? AnyShapeStyle(.inkSecondary) : AnyShapeStyle(tone.color))
                .lineLimit(1)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel(text)
    }
}
