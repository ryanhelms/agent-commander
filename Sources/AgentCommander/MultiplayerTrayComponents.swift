import AppKit
import SwiftUI

// ATOMIC LEVEL: Atoms and molecules for the network tray
// (design/mockups/commander-network-tray.html, increments 1 and 2).
// They draw with the theme's role layer (`ThemeRole`, ThemeRoles.swift) and on the shared
// vocabulary (ThemeVocabulary.swift): the lamp, avatar, badge, switch, field, well and band are
// declared there, because the shell and the page renderer draw with them too. So the tray, the
// hosted composers and the wall's network components follow the theme the person chose. Nothing
// here asks which theme is active. Each component takes values and emits a targeted action; none
// reads the model.

// MARK: - Atoms

extension MultiplayerServerState {
    var lamp: ThemeLamp.Kind {
        switch self {
        case .online: .on
        case .connecting, .keychainPending: .waiting
        case .certChanged, .error: .error
        case .signedOut, .offline: .off
        case .unknown: .unknown
        }
    }
}

extension MultiplayerPersonPresence {
    var lamp: ThemeLamp.Kind {
        switch self {
        case .online: .on
        case .busy: .busy
        case .away: .away
        case .dnd: .doNotDisturb
        case .offline: .off
        case .unknown: .unknown
        }
    }
}

/// A server's colour chip.
struct MultiplayerSwatch: View {
    let color: Color

    var body: some View {
        Rectangle()
            .fill(color)
            .frame(width: 4, height: 12)
            .accessibilityHidden(true)
    }
}

/// The tray's control in the theme's button shape: outlined, the one primary action filled, a
/// destructive one in failure ink.
struct MultiplayerTrayButtonStyle: ButtonStyle {
    enum Role { case standard, primary, danger }

    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.theme) private var theme
    var role: Role = .standard
    var large = false

    func makeBody(configuration: Configuration) -> some View {
        let shape = theme.controlShape
        configuration.label
            .font(theme.trayButtonType(large: large, primary: role == .primary))
            .foregroundStyle(ink)
            .lineLimit(1)
            .padding(.horizontal, large ? 14 : 10)
            .frame(minHeight: large ? theme.space.controlHeightLarge : theme.space.controlHeight)
            .background(role == .primary ? ThemeRole.primaryFill : ThemeRole.controlFill, in: shape)
            .modifier(MultiplayerResponsive(isPressed: configuration.isPressed))
            .clipShape(shape)
            .overlay { shape.strokeBorder(edge) }
            .opacity(isEnabled ? (configuration.isPressed ? 0.8 : 1) : 0.45)
            .contentShape(shape)
    }

    private var ink: Color {
        switch role {
        case .standard: ThemeRole.controlInk
        case .primary: ThemeRole.onAccent
        case .danger: ThemeRole.failure
        }
    }

    private var edge: Color {
        switch role {
        case .standard: ThemeRole.controlEdge
        case .primary: ThemeRole.primaryEdge
        case .danger: ThemeRole.failure
        }
    }
}

/// A health-check step's mark: a round tick, a square cross, or the step's number before it runs.
struct MultiplayerStepMark: View {
    let number: Int
    /// Nil before the step has run.
    let passed: Bool?

    var body: some View {
        Group {
            switch passed {
            case true?:
                Image(systemName: "checkmark")
                    .font(.system(size: 9, weight: .bold))
                    .foregroundStyle(ThemeRole.panel)
                    .frame(width: 16, height: 16)
                    .background(ThemeRole.working, in: Circle())
            case false?:
                Image(systemName: "xmark")
                    .font(.system(size: 9, weight: .bold))
                    .foregroundStyle(ThemeRole.panel)
                    .frame(width: 16, height: 16)
                    .background(ThemeRole.failure, in: RoundedRectangle(cornerRadius: 3))
            case nil:
                Text("\(number)")
                    .font(.system(size: 10, weight: .semibold).monospacedDigit())
                    .foregroundStyle(.inkSecondary)
                    .frame(width: 16, height: 16)
                    .overlay { Circle().strokeBorder(ThemeRole.border) }
            }
        }
        .accessibilityHidden(true)
    }
}

/// A certificate fingerprint in two lines the person can select and compare.
struct MultiplayerFingerprintText: View {
    let fingerprint: String

    var body: some View {
        Text(MultiplayerFingerprint.lines(fingerprint))
            .font(ThemeRole.fingerprint)
            .foregroundStyle(ThemeRole.foreground)
            .lineSpacing(3)
            .textSelection(.enabled)
            .fixedSize(horizontal: false, vertical: true)
            // One static text. Selectable text is otherwise offered twice, once by the selection
            // view and once by the text inside it, and neither carries the label.
            .accessibilityElement(children: .ignore)
            .accessibilityAddTraits(.isStaticText)
            .accessibilityLabel("Fingerprint \(fingerprint.multiplayerDisplay.replacingOccurrences(of: ":", with: " "))")
    }
}

// MARK: - Molecules

/// A lamp with its word.
struct MultiplayerStateLabel: View {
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

/// A band's heading: its name, an optional count in full ink, and its one action.
struct MultiplayerBandHeading<Trailing: View>: View {
    let title: String
    var count: String? = nil
    @Environment(\.theme) private var theme
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(spacing: 6) {
            Text(title)
                .font(ThemeRole.heading)
                .foregroundStyle(.inkSecondary)
                .accessibilityAddTraits(.isHeader)
            if let count {
                Text(count)
                    .font(ThemeRole.heading.monospacedDigit())
                    .foregroundStyle(ThemeRole.foreground)
                    .multiplayerTicking(count)
            }
            Spacer(minLength: Space.s)
            trailing
        }
        .frame(minHeight: theme.space.controlHeight)
    }
}

extension MultiplayerBandHeading where Trailing == EmptyView {
    init(title: String, count: String? = nil) {
        self.init(title: title, count: count) { EmptyView() }
    }
}

/// One saved server: favorite star, colour, name and host, its state in a lamp and a word, and
/// Sign in while it is signed out. The name opens the server's page.
struct MultiplayerServerRow: View {
    let server: MultiplayerServerSummary
    let now: Date
    let isBusy: Bool
    /// This Mac hosts the relay.
    var hostedHere = false
    /// The person's request to join, once the relay turned their sign-in away. While it waits the
    /// row says so; once approved, Sign in is the row's primary action.
    var request: MultiplayerMembershipRequestStatus? = nil
    let onOpen: () -> Void
    let onFavorite: () -> Void
    let onSignIn: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
          HStack(spacing: Space.s) {
            Button(action: onFavorite) {
                Image(systemName: server.favorite ? "star.fill" : "star")
                    .font(.system(size: 11))
                    .foregroundStyle(server.favorite ? ThemeRole.attention : ThemeRole.border)
                    .frame(width: 20, height: 24)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(isBusy)
            .help(server.favorite ? "Remove from favorites" : "Add to favorites")
            .accessibilityLabel(server.favorite ? "Remove \(server.displayName) from favorites" : "Add \(server.displayName) to favorites")

            Button(action: onOpen) {
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        MultiplayerSwatch(color: ThemeRole.swatch(for: server.id))
                        Text(server.displayName)
                            .font(ThemeRole.name)
                            .foregroundStyle(ThemeRole.foreground)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        if hostedHere { ThemeBadge(text: "Hosted here") }
                        if server.unseen > 0 { ThemeBadge(text: "\(server.unseen) new", symbol: "circle.fill") }
                    }
                    Text(server.host)
                        .font(ThemeRole.mono)
                        .foregroundStyle(.inkSecondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Open \(server.displayName)")

            .accessibilityLabel("\(server.displayName), \(server.host)\(hostedHere ? ", hosted on this Mac" : "")\(server.unseen > 0 ? ", \(server.unseen) new in activity" : "")")
            .accessibilityHint("Opens this server’s settings, friends and sharing")

            if server.state == .signedOut, let request, !request.offersSignIn {
                // A request that waits on the admins: signing in again would only be refused again.
                MultiplayerStateLabel(lamp: request.lamp, text: request.phase == .sending ? "Sending…" : "Requested",
                                      tone: request.tone)
            } else if server.state == .signedOut {
                Button("Sign in", action: onSignIn)
                    .buttonStyle(MultiplayerTrayButtonStyle(role: request?.phase == .approved ? .primary : .standard))
                    .disabled(isBusy)
                    .accessibilityLabel("Sign in to \(server.displayName)")
            } else {
                MultiplayerStateLabel(lamp: server.shownState.lamp, text: server.stateTitle(now: now), tone: server.shownState.tone,
                                      pulses: true)
            }
        }
        .frame(minHeight: 34)
          // The key this server is known by, as identity: pinned, changed, or left to macOS.
          HStack(spacing: 6) {
              MultiplayerHashChip(label: "Pin", hash: MultiplayerFingerprint.text(pin: server.pin) ?? "",
                                  trust: server.state == .certChanged ? .changed : server.pin.isEmpty ? .system : .pinned,
                                  onCopy: { MultiplayerHashChip.copy($0) })
              if !server.handle.isEmpty {
                  Text("as \(server.handle.multiplayerDisplay)")
                      .font(ThemeRole.mono)
                      .foregroundStyle(.inkSecondary)
                      .lineLimit(1)
              }
          }
          .padding(.leading, 28)
        }
        .padding(.bottom, 6)
    }
}

/// The blocking notice under a server whose pinned certificate changed.
struct MultiplayerCertificateNotice: View {
    let serverName: String
    let onReview: () -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        let shape = theme.trayControl
        HStack(alignment: .center, spacing: Space.s) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Commander blocked this connection")
                    .font(ThemeRole.heading)
                    .foregroundStyle(ThemeRole.failure)
                Text("\(serverName) presented a certificate that doesn’t match the one you pinned.")
                    .font(ThemeRole.sub)
                    .foregroundStyle(ThemeRole.foreground)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button("Review…", action: onReview)
                .buttonStyle(MultiplayerTrayButtonStyle())
                .accessibilityLabel("Review the certificate for \(serverName)")
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(ThemeRole.failure.opacity(0.10), in: shape)
        .overlay { shape.strokeBorder(ThemeRole.failure) }
        .accessibilityElement(children: .contain)
    }
}

/// A friend on one server: presence lamp, picture, name, the other servers they're on, and Share.
struct MultiplayerFriendRow: View {
    let person: MultiplayerContactEntry
    let avatar: Data?
    let canShare: Bool
    let isBusy: Bool
    let onShare: () -> Void

    var body: some View {
        HStack(spacing: Space.s) {
            ThemeLamp(kind: person.presence.lamp)
                .frame(width: 20)
            ThemeAvatar(image: avatar, name: person.title)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(person.title)
                        .font(ThemeRole.name)
                        .foregroundStyle(ThemeRole.foreground)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .layoutPriority(1)
                    if let badge = person.linkBadge {
                        ThemeBadge(text: badge, symbol: "link")
                    }
                }
                Text([person.handleCaption, person.caption].compactMap { $0 }.joined(separator: ", "))
                    .font(ThemeRole.sub)
                    .foregroundStyle(.inkSecondary)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            Button("Share", action: onShare)
                .buttonStyle(MultiplayerTrayButtonStyle())
                .disabled(isBusy || !canShare)
                .help(canShare ? "Share a resource with \(person.title)" : "Add a resource on this server first")
                .accessibilityLabel("Share with \(person.title)")
        }
        .frame(minHeight: 32)
    }
}

/// One line of the activity feed: when, on which server, and what happened.
struct MultiplayerActivityRow: View {
    let event: MultiplayerActivityEvent
    let serverName: String?
    let color: Color
    let isNew: Bool
    let now: Date

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(Self.time(event.at, now: now))
                .font(ThemeRole.mono)
                .foregroundStyle(.inkSecondary)
                .frame(width: 58, alignment: .leading)
            MultiplayerSwatch(color: color)
            Text(event.line(on: serverName))
                .font(.system(size: 12, weight: isNew ? .semibold : .regular))
                .foregroundStyle(ThemeRole.foreground)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(isNew ? "New. " : "")\(Self.time(event.at, now: now)), \(event.line(on: serverName))")
    }

    /// The clock time today, the day and month before that.
    static func time(_ date: Date?, now: Date) -> String {
        guard let date else { return "" }
        if Calendar.current.isDate(date, inSameDayAs: now) {
            return date.formatted(date: .omitted, time: .shortened)
        }
        return date.formatted(Date.FormatStyle().day().month(.abbreviated))
    }
}

/// Something waiting on the person: who, what, and the answer. A request that can be refused has
/// the refusal first and the answer after it as the primary button.
struct MultiplayerNeedRow: View {
    let color: Color
    let title: String
    let detail: String
    /// The refusing answer, such as Decline. Nil leaves the one answer.
    var declineTitle: String? = nil
    var onDecline: (() -> Void)? = nil
    let actionTitle: String
    let isBusy: Bool
    let action: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Space.s) {
            MultiplayerSwatch(color: color)
                .frame(width: 20)
                .padding(.top, 4)
            VStack(alignment: .leading, spacing: 1) {
                Text(title)
                    .font(ThemeRole.name)
                    .foregroundStyle(ThemeRole.foreground)
                    .fixedSize(horizontal: false, vertical: true)
                Text(detail)
                    .font(ThemeRole.sub)
                    .foregroundStyle(.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            if let declineTitle, let onDecline {
                Button(declineTitle, action: onDecline)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(isBusy)
                    .accessibilityLabel("\(declineTitle): \(title)")
            }
            Button(actionTitle, action: action)
                .buttonStyle(MultiplayerTrayButtonStyle(role: onDecline == nil ? .standard : .primary))
                .disabled(isBusy)
                .accessibilityLabel("\(actionTitle): \(title)")
        }
        .frame(minHeight: 30)
    }
}

/// One step of the health check: its mark, its name and what the helper found.
struct MultiplayerProbeStepRow<Detail: View>: View {
    let number: Int
    let title: String
    /// Nil before the step has run.
    let passed: Bool?
    let detail: String?
    @ViewBuilder var extra: Detail

    var body: some View {
        HStack(alignment: .top, spacing: Space.s) {
            MultiplayerStepMark(number: number, passed: passed)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(ThemeRole.name)
                    .foregroundStyle(passed == false ? ThemeRole.failure
                                     : passed == nil ? ThemeRole.secondary : ThemeRole.foreground)
                if let detail, !detail.isEmpty {
                    Text(detail)
                        .font(ThemeRole.sub)
                        .foregroundStyle(.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
                extra
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 6)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Step \(number), \(title): \(passed == true ? "passed" : passed == false ? "failed" : "not checked yet")")
    }
}

/// A labeled value, the label in secondary ink at a fixed measure.
struct MultiplayerSettingRow<Control: View>: View {
    let label: String
    @ViewBuilder var control: Control

    var body: some View {
        HStack(spacing: Space.m) {
            Text(label)
                .font(.system(size: 12))
                .foregroundStyle(.inkSecondary)
                .frame(width: 128, alignment: .leading)
            control
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(minHeight: 30)
    }
}
