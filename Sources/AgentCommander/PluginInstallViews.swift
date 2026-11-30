import SwiftUI

// Installing a plugin from a GitHub release: the install field, the releases that wait for
// consent, the consent sheet, and the way back to the previous version (DESIGN.md "Install from
// GitHub and consent"). PROVISIONAL: this mockup waits for approval.
//
//   Molecules  PluginCapabilityRow    one thing a release asks for: mark, what it does, what that means
//              PluginFingerprint      a publisher key's whole fingerprint, in groups of four
//              PluginStagedRow        a staged release in a list: name, source, what it asks for, verbs
//              PluginRollbackLine     the previous version and the verb that returns to it
//   Organisms  PluginInstallPanel     the install field, and the staged releases under it
//              PluginSourceBand       an installed plugin's source, pinned key, consent and rollback
//              PluginConsentSheet     the consent: source, publisher key and every capability
//
// The views take values and emit actions. The release feed (PluginReleases.swift) owns every
// call. Consent is sent only by the sheet's own button, with the release that sheet drew.

enum PluginInstallLayout {
    static let sheetWidth: CGFloat = 620
    /// The most of the sheet's body that shows before it scrolls.
    static let sheetBody: CGFloat = 520
    static let fieldWidth: CGFloat = 380
}

// MARK: - Molecules

/// One thing a release asks for. A capability the installed version was not consented for carries
/// a "New" badge in `attention`; the badge is never the only sign, since VoiceOver says "New" first.
struct PluginCapabilityRow: View {
    let item: PluginConsentItem
    var isNew = false
    @Environment(\.theme) private var theme

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: item.symbol)
                .font(.system(size: theme.type.name.size))
                .foregroundStyle(.theme(isNew ? \.color.attention : \.color.secondary))
                .frame(width: 20, alignment: .center)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    Text(item.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                        .fixedSize(horizontal: false, vertical: true)
                    if isNew { MultiplayerBadge(text: "New", tone: .attention) }
                }
                Text(item.detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel(item.spoken(isNew: isNew))
        .accessibilityIdentifier("plugin-capability-\(item.id)")
    }
}

/// A publisher key's whole fingerprint in the output well: the scheme, then the hex in groups of
/// four, eight groups to a line, so it can be read against the publisher's own copy. Nothing is
/// cut and nothing is hidden behind a hover. Selecting it copies the fingerprint as it is sent.
struct PluginFingerprint: View {
    let fingerprint: String
    @Environment(\.theme) private var theme

    var body: some View {
        let grouped = PluginReleaseSource.groupedFingerprint(fingerprint)
        MultiplayerWell(edge: MultiplayerTheme.hair) {
            VStack(alignment: .leading, spacing: 3) {
                if !grouped.scheme.isEmpty {
                    Text(grouped.scheme).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                }
                ForEach(Array(grouped.lines.enumerated()), id: \.offset) { _, line in
                    Text(line).themeType(theme.type.mono).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1).minimumScaleFactor(0.8)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .textSelection(.enabled)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("Publisher key fingerprint")
        .accessibilityValue(PluginReleaseSource.spokenFingerprint(fingerprint))
        .accessibilityIdentifier("plugin-fingerprint")
    }
}

/// A staged release in a list, on the plugin row's measures: the puzzle piece, the name with its
/// version, where it came from and how much it asks for, a state label, and the verbs. Discard
/// asks once in place.
struct PluginStagedRow: View {
    let release: PluginStagedRelease
    var isBusy = false
    var failure: String? = nil
    let review: () -> Void
    let discard: () -> Void
    @State private var isConfirming = false
    @Environment(\.theme) private var theme

    private var verbs: [MultiplayerRowVerb] {
        if isConfirming {
            return [MultiplayerRowVerb(id: "keep", title: "Keep", hint: "Keep the staged release of \(release.shownName)") { isConfirming = false },
                    MultiplayerRowVerb(id: "discard", title: "Discard", isPrimary: true, hint: "Discard the staged release of \(release.shownName)") {
                        isConfirming = false
                        discard()
                    }]
        }
        return [MultiplayerRowVerb(id: "review", title: "Review…", isEnabled: !isBusy, hint: "Review what \(release.shownName) \(release.shownVersion) asks for", action: review),
                MultiplayerRowVerb(id: "discard", title: "Discard…", isEnabled: !isBusy, hint: "Discard the staged release of \(release.shownName)") { isConfirming = true }]
    }

    var body: some View {
        let waiting = release.waiting
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(spacing: PluginLayout.rowSpacing) {
                IconTile(symbol: "shippingbox", tone: waiting.tone, size: 31)
                VStack(alignment: .leading, spacing: Space.xs) {
                    HStack(spacing: Space.s) {
                        Text(release.shownName).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1).truncationMode(.middle)
                        MultiplayerBadge(text: release.isInstalled ? "\(release.installedVersion) → \(release.shownVersion)" : release.shownVersion)
                    }
                    Text(release.rowLine).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
                .layoutPriority(1)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel(release.spoken)
                Spacer(minLength: Space.s)
                ThemeStatus(text: waiting.title, tone: waiting.tone, symbol: waiting.symbol)
                    .frame(width: PluginLayout.stateColumn, alignment: .trailing)
                    .accessibilityHidden(true)
                if isBusy { MultiplayerSpinner() }
                MultiplayerVerbStrip(verbs: verbs)
            }
            if isConfirming {
                Text("The staged files are deleted. Nothing from them ran, and \(release.isInstalled ? "version \(release.installedVersion) stays installed" : "nothing is installed").")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                    .fixedSize(horizontal: false, vertical: true)
            } else if let failure {
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
        }
        .padding(.horizontal, PluginLayout.rowInset)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .animation(theme.motion.animation(theme.motion.fast), value: isConfirming)
        .accessibilityIdentifier("plugin-staged-\(release.id)")
    }
}

/// The previous version an installed plugin can return to, and the verb that returns to it. It
/// asks once in place and says what the service keeps.
struct PluginRollbackLine: View {
    let plugin: Plugin
    var isBusy = false
    let rollback: () -> Void
    @State private var isConfirming = false
    @Environment(\.theme) private var theme

    /// What going back changes, for the confirmation.
    static func note(for plugin: Plugin) -> String {
        let current = plugin.version.isEmpty ? "the current version" : plugin.version
        return "The service makes \(plugin.previousVersion) current and keeps \(current), so you can return to it. The next coordinator gets \(plugin.previousVersion)’s tools; a running one keeps what it started with."
    }

    private var verbs: [MultiplayerRowVerb] {
        if isConfirming {
            return [MultiplayerRowVerb(id: "keep", title: "Keep \(plugin.version)", hint: "Keep \(plugin.name) \(plugin.version)") { isConfirming = false },
                    MultiplayerRowVerb(id: "rollback", title: "Go back", isPrimary: true, hint: "Go back to \(plugin.name) \(plugin.previousVersion)") {
                        isConfirming = false
                        rollback()
                    }]
        }
        return [MultiplayerRowVerb(id: "rollback", title: "Go back…", isEnabled: !isBusy,
                                   hint: "Go back to \(plugin.name) \(plugin.previousVersion)") { isConfirming = true }]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .center, spacing: Space.s) {
                MultiplayerSummaryLine(label: "Previous version", value: plugin.previousVersion, monospaced: true)
                if isBusy { MultiplayerSpinner() }
                MultiplayerVerbStrip(verbs: verbs)
            }
            if isConfirming {
                Text(Self.note(for: plugin)).themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .animation(theme.motion.animation(theme.motion.fast), value: isConfirming)
        .accessibilityIdentifier("plugin-rollback")
    }
}

// MARK: - Organisms

/// Install from GitHub: the field that names a release, and under it the releases that wait for
/// consent. Staging downloads and verifies; it runs nothing.
struct PluginInstallPanel: View {
    let releases: PluginReleasesContext
    @Environment(\.theme) private var theme

    static let hint = "Agent Commander downloads the release with gh and checks its publisher signature. Nothing from it runs until you consent."

    private var source: Binding<String> {
        Binding(get: { releases.source }, set: { releases.actions.editSource($0) })
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Install from GitHub")
                .padding(.horizontal, Space.l - 1).padding(.top, Space.xs)
            MultiplayerField(label: "Release", hint: Self.hint, problem: releases.sourceProblem) {
                HStack(spacing: Space.s) {
                    MultiplayerTextField(label: "GitHub release, as owner/repo or owner/repo@tag", placeholder: "owner/repo or owner/repo@tag",
                                         text: source, monospaced: true)
                        .frame(maxWidth: PluginInstallLayout.fieldWidth)
                        .disabled(releases.isStaging)
                        .onSubmit { releases.actions.stage() }
                        .accessibilityIdentifier("plugin-install-source")
                    Button { releases.actions.stage() } label: {
                        Label(releases.isStaging ? "Staging…" : "Stage release", systemImage: "arrow.down.circle")
                    }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(releases.isStaging || releases.source.trimmingCharacters(in: .whitespaces).isEmpty)
                    .help("Download and verify the release. Nothing is installed yet.")
                    .accessibilityIdentifier("plugin-install-stage")
                    if releases.isStaging { MultiplayerSpinner() }
                    Spacer(minLength: 0)
                }
            }
            .padding(.horizontal, Space.l - 1)
            if let notice = releases.notice {
                HStack(spacing: Space.s) {
                    ShellNote(text: notice, lamp: .on)
                    Spacer(minLength: Space.s)
                    Button("Dismiss") { releases.actions.dismissNotice() }
                        .buttonStyle(ThemeButtonStyle(compact: true))
                        .padding(.trailing, Space.l - 1)
                        .accessibilityIdentifier("plugin-install-notice-dismiss")
                }
                .padding(.horizontal, Space.xs)
                .accessibilityIdentifier("plugin-install-notice")
            }
            if !releases.staged.isEmpty {
                ThemeRule().padding(.top, Space.xs)
                ShellBandHeading(title: "Waiting for your consent", count: "\(releases.staged.count)")
                    .padding(.horizontal, Space.l - 1).padding(.top, Space.xs)
                ForEach(releases.staged) { release in
                    PluginStagedRow(release: release, isBusy: releases.busy.contains(release.id), failure: releases.failures[release.id],
                                    review: { releases.actions.open(release.id) }, discard: { releases.actions.discard(release.id) })
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .animation(theme.motion.animation(theme.motion.standard), value: releases.staged.map(\.id))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-install-panel")
    }
}

/// An installed plugin's source in the inspector: the repository and release, the pinned
/// publisher key in full, what the person consented to, and the way back to the previous version.
struct PluginSourceBand: View {
    let plugin: Plugin
    var isRollingBack = false
    var failure: String? = nil
    /// Nil where the service has no rollback route.
    var rollback: (() -> Void)? = nil
    @Environment(\.theme) private var theme

    var body: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.s) {
                ThemeHeading(text: "Source").accessibilityAddTraits(.isHeader)
                if let source = plugin.source {
                    MultiplayerSummaryLine(label: "Repository", value: source.address, monospaced: true).textSelection(.enabled)
                    if !source.tag.isEmpty { MultiplayerSummaryLine(label: "Release", value: source.tag, monospaced: true) }
                    if !source.keyFingerprint.isEmpty {
                        HStack(spacing: Space.s) {
                            Text("Publisher key").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            MultiplayerBadge(text: "Pinned", symbol: "pin.fill")
                        }
                        PluginFingerprint(fingerprint: source.keyFingerprint)
                        sentence("An update signed by another key is refused.")
                    }
                } else {
                    sentence("Installed from a local folder. It has no publisher key.")
                }
                if !plugin.consented.isEmpty {
                    Text("You consented to").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .padding(.top, Space.xs)
                    ForEach(plugin.consented) { item in
                        Label(item.title, systemImage: item.symbol)
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.foreground))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if plugin.canRollBack, let rollback {
                    ThemeRule().padding(.vertical, Space.xs)
                    PluginRollbackLine(plugin: plugin, isBusy: isRollingBack, rollback: rollback)
                }
                if let failure {
                    Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        .accessibilityIdentifier("plugin-rollback-failure")
                }
            }
        }
        .accessibilityIdentifier("plugin-source")
    }

    private func sentence(_ text: String) -> some View {
        Text(text).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// The consent to one staged release. It shows where the release came from, the publisher key's
/// whole fingerprint, and every capability the release declares, before anything from it runs.
///
/// The sheet's one consent button sends the fingerprint and digest of the release it drew. It is
/// never the default button: Return and Escape both put the sheet away and leave the release
/// staged. While the capability list is longer than the sheet, the button stays off until the
/// list has been scrolled to its end.
struct PluginConsentSheet: View {
    let release: PluginStagedRelease
    var isBusy = false
    /// Why the last consent or discard didn't go through.
    var failure: String? = nil
    let actions: PluginReleaseActions
    /// The whole body has been on screen: it fits, or it was scrolled to its end.
    @State private var hasSeenAll: Bool
    @Environment(\.theme) private var theme

    /// `seen` starts the sheet as already read to its end. Only a still picture passes it: a
    /// picture has no scroll position to report.
    init(release: PluginStagedRelease, isBusy: Bool = false, failure: String? = nil, actions: PluginReleaseActions, seen: Bool = false) {
        self.release = release
        self.isBusy = isBusy
        self.failure = failure
        self.actions = actions
        _hasSeenAll = State(initialValue: seen)
    }

    /// Where the body's end is, for the scroll's report.
    private struct Reach: Equatable {
        var remaining: CGFloat
        var height: CGFloat
        var isAtEnd: Bool { height > 0 && remaining <= 8 }
    }

    // MARK: Words

    /// Why the release waits for the person, as callouts. A newer version with the pinned key and
    /// nothing new has none: the sheet then only confirms the update.
    static func callouts(for release: PluginStagedRelease) -> [(symbol: String, title: String, detail: String, tone: Tone)] {
        release.reasons.compactMap { reason in
            switch reason {
            case .firstInstall:
                return nil
            case .olderVersion:
                return ("arrow.uturn.backward.circle", "This is an older version",
                        "\(release.shownVersion) comes before the installed \(release.installedVersion). An older release can bring back a fault that was fixed. Install it only if you mean to go back.",
                        .attention)
            case .newKey:
                return ("key", "No publisher key is pinned for this plugin yet",
                        "The installed version did not come from a signed release. Consent pins the key below.", .attention)
            case .newCapabilities(let count):
                return ("plus.circle", count == 1 ? "This update asks for 1 thing the installed version does not have"
                                                  : "This update asks for \(count) things the installed version does not have",
                        "They are marked New below. You consented to the rest when you installed \(release.installedVersion).", .attention)
            }
        }
    }

    /// The sentence under the fingerprint.
    static func keyNote(for release: PluginStagedRelease) -> String {
        switch release.keyStatus {
        case .new:
            "This key is new to Agent Commander. Check the fingerprint against the publisher’s own copy. Consent pins it, and later updates signed by another key are refused."
        case .pinned:
            "This is the key you pinned when you installed \(release.shownName). The release’s signature was checked against it."
        }
    }

    /// The footer's one line.
    static func footer(for release: PluginStagedRelease, hasSeenAll: Bool, isBusy: Bool) -> String {
        if isBusy { return "Installing. The plugin starts once so Agent Commander can read its tools." }
        if !hasSeenAll { return "Scroll to the end to see everything it asks for." }
        return "Nothing from this release has run. Not now keeps it staged."
    }

    /// The heading over the capabilities: "Asks for".
    static func asksCount(for release: PluginStagedRelease) -> String {
        let new = release.isInstalled && !release.newCapabilities.isEmpty ? " · \(release.newCapabilities.count) new" : ""
        return "\(release.capabilities.count)\(new)"
    }

    // MARK: Body

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            ThemeRule()
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    reasons
                    source
                    key
                    capabilities
                    // The end of the body. Once it has been on screen, the consent turns on.
                    Color.clear.frame(height: 1)
                        .onScrollVisibilityChange(threshold: 0.5) { isVisible in
                            if isVisible { hasSeenAll = true }
                        }
                        .accessibilityHidden(true)
                }
            }
            .frame(maxHeight: PluginInstallLayout.sheetBody)
            // The same from the scroll's own measures, for a body that fits without scrolling.
            .onScrollGeometryChange(for: Reach.self) { geometry in
                Reach(remaining: geometry.contentSize.height - geometry.contentOffset.y - geometry.containerSize.height,
                      height: geometry.containerSize.height)
            } action: { _, reach in
                if reach.isAtEnd { hasSeenAll = true }
            }
            if let failure {
                ThemeRule()
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(theme.color.failure.color.opacity(0.12))
                    .accessibilityIdentifier("plugin-consent-failure")
            }
            footer
        }
        .frame(width: PluginInstallLayout.sheetWidth)
        .themePanel()
        // Escape puts the sheet away, as Not now does.
        .onExitCommand { if !isBusy { actions.close() } }
        // A new release in the same sheet must be read again from the top.
        .onChange(of: release.digest) { _, _ in hasSeenAll = false }
        .accessibilityIdentifier("plugin-consent-sheet")
    }

    private var header: some View {
        HStack(spacing: Space.m) {
            IconTile(symbol: "shippingbox", size: 31)
            VStack(alignment: .leading, spacing: 2) {
                Text(release.title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(2).accessibilityAddTraits(.isHeader)
                Text(release.isInstalled ? "\(release.id) · installed now: \(release.installedVersion)" : "\(release.id) · not installed yet")
                    .themeType(theme.type.mono).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.m)
    }

    @ViewBuilder private var reasons: some View {
        let callouts = Self.callouts(for: release)
        if !callouts.isEmpty {
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.s) {
                    ForEach(Array(callouts.enumerated()), id: \.offset) { _, callout in
                        Callout(symbol: callout.symbol, title: callout.title, detail: callout.detail, tone: callout.tone)
                    }
                }
            }
            .accessibilityIdentifier("plugin-consent-reasons")
        }
    }

    private var source: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.s) {
                ThemeHeading(text: "Source").accessibilityAddTraits(.isHeader)
                if !release.shownDescription.isEmpty {
                    Text(release.shownDescription).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
                line("Repository", release.source.address)
                line("Release", release.source.tag.isEmpty ? "Unknown" : release.source.tag)
                if !release.source.asset.isEmpty { line("File", release.source.asset) }
                wrapped("Package digest", release.digest)
                Text("The publisher signed this release, and the file matches the signed checksum. The plugin’s name and description are the publisher’s own words.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var key: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.s) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    ThemeHeading(text: "Publisher key").accessibilityAddTraits(.isHeader)
                    switch release.keyStatus {
                    case .new: MultiplayerBadge(text: "New key", symbol: "exclamationmark.triangle", tone: .attention)
                    case .pinned: MultiplayerBadge(text: "Pinned key", symbol: "pin.fill", tone: .working)
                    }
                }
                PluginFingerprint(fingerprint: release.source.keyFingerprint)
                Text(Self.keyNote(for: release)).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var capabilities: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.m) {
                ShellBandHeading(title: "Asks for", count: Self.asksCount(for: release))
                if release.capabilities.isEmpty {
                    Text("Nothing. This release runs no program, reads no variable and declares no host, event or page.")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("plugin-capabilities-none")
                }
                // Every declared capability, in the service's order. None is folded away.
                ForEach(Array(release.capabilities.enumerated()), id: \.element.id) { index, item in
                    if index > 0 { ThemeRule() }
                    PluginCapabilityRow(item: item, isNew: release.isInstalled && release.isNew(item))
                }
            }
        }
        .accessibilityIdentifier("plugin-capabilities")
    }

    private var footer: some View {
        HStack(spacing: Space.s) {
            Text(Self.footer(for: release, hasSeenAll: hasSeenAll, isBusy: isBusy))
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                .lineLimit(2)
            Spacer(minLength: Space.s)
            Button("Discard") { actions.discard(release.id) }
                .buttonStyle(ThemeButtonStyle())
                .disabled(isBusy)
                .help("Delete the staged files. Nothing is installed.")
                .accessibilityIdentifier("plugin-consent-discard")
            // The default button: Return never consents.
            Button("Not now") { actions.close() }
                .buttonStyle(ThemeButtonStyle())
                .keyboardShortcut(.defaultAction)
                .disabled(isBusy)
                .help("Close this sheet and keep the release staged")
                .accessibilityIdentifier("plugin-consent-not-now")
            Button { actions.consent(release) } label: {
                Label(isBusy ? "Installing…" : release.consentTitle, systemImage: "checkmark.shield")
            }
            .buttonStyle(ThemeButtonStyle(prominent: true))
            .disabled(isBusy || !hasSeenAll)
            .help(hasSeenAll ? "Consent to what is shown here, pin the publisher key and install" : "Scroll to the end first")
            .accessibilityHint("Consents to the capabilities, publisher key and package shown in this sheet")
            .accessibilityIdentifier("plugin-consent-confirm")
        }
        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s + 2)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.surface.footerFill.color)
    }

    private func line(_ label: String, _ value: String) -> some View {
        MultiplayerSummaryLine(label: label, value: value, monospaced: true).textSelection(.enabled).help(value)
    }

    /// A long value shown whole on its own lines, never cut: the digest consent names.
    private func wrapped(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            Text(value).themeType(theme.type.mono).foregroundStyle(.theme(\.color.foreground))
                .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
        }
        .accessibilityElement(children: .combine)
    }
}
