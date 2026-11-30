import SwiftUI
import UniformTypeIdentifiers

// The Plugins mode's Browse and Updates pages (plugin platform, item 6.3; DESIGN.md "Browse and
// Updates pages"). PROVISIONAL: the mockup waits for approval.
//
//   Molecules  PluginIndexRow       one plugin the index suggests: name, tags, where it comes from,
//                                   whether it is installed or staged, and Stage release
//              PluginNoticeRow      one notice about a release, with its verb
//              PluginUpdateRow      one plugin installed from a release: version, the last check,
//                                   and the way back to its previous version
//   Organisms  PluginIndexPanel     where the index is, and Read index
//              PluginIndexList      the index's entries, filtered by a word and a tag
//              PluginNoticeList     the notices that wait, then the ones that offer nothing
//              PluginUpdateList     the plugins installed from a release
//   Pages      PluginBrowsePage     WorkspacePage: header, index panel, list
//              PluginUpdatesPage    WorkspacePage: header with Check for updates, notices, list
//
// Both pages take a `PluginsContext` and emit its intents. Neither installs anything: every
// verb here ends at the consent sheet (PluginInstallViews.swift), which the window presents.

// MARK: - Molecules

/// One plugin the index suggests, on the plugin row's measures.
struct PluginIndexRow: View {
    let entry: PluginIndexEntry
    /// The installed plugin with this ID, when there is one.
    var installed: Plugin? = nil
    /// A release of this plugin waits for consent.
    var isStaged = false
    var isBusy = false
    var isEnabled = true
    var failure: String? = nil
    let install: () -> Void
    let review: () -> Void
    @Environment(\.theme) private var theme

    /// The row's state word. Nil for a plugin that is neither installed nor staged.
    static func state(installed: Plugin?, isStaged: Bool) -> (title: String, tone: Tone, symbol: String)? {
        if isStaged { return ("Waiting for you", .focus, "hand.raised.fill") }
        if let installed { return ("Installed \(installed.version)", .working, "checkmark.circle.fill") }
        return nil
    }

    /// "acme.jira · acme/commander-jira · the index lists its publisher key"
    static func line(_ entry: PluginIndexEntry) -> String {
        [entry.id, entry.repository, entry.keyFingerprint.isEmpty ? "no publisher key listed" : "publisher key listed"].joined(separator: " · ")
    }

    private var verbs: [MultiplayerRowVerb] {
        if isStaged {
            return [MultiplayerRowVerb(id: "review", title: "Review…", isEnabled: !isBusy, hint: "Review what \(entry.shownName) asks for", action: review)]
        }
        return [MultiplayerRowVerb(id: "stage", title: isBusy ? "Staging…" : "Stage release…", isEnabled: isEnabled && !isBusy,
                                   hint: "Download and verify the newest release of \(entry.shownName). Nothing is installed yet.", action: install)]
    }

    var body: some View {
        let state = Self.state(installed: installed, isStaged: isStaged)
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .top, spacing: PluginLayout.rowSpacing) {
                IconTile(symbol: "puzzlepiece.extension", tone: state?.tone ?? .neutral, size: 31)
                VStack(alignment: .leading, spacing: Space.xs) {
                    HStack(spacing: Space.s) {
                        Text(entry.shownName).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1).truncationMode(.tail)
                        ForEach(entry.tags, id: \.self) { MultiplayerBadge(text: $0) }
                    }
                    Text(Self.line(entry)).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                    if !entry.shownDescription.isEmpty {
                        Text(entry.shownDescription).themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .layoutPriority(1)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel("\(entry.spoken)\(state.map { ", \($0.title.lowercased())" } ?? "")")
                Spacer(minLength: Space.s)
                if let state {
                    ThemeStatus(text: state.title, tone: state.tone, symbol: state.symbol)
                        .frame(width: PluginLayout.stateColumn, alignment: .trailing)
                        .accessibilityHidden(true)
                }
                if isBusy { MultiplayerSpinner() }
                MultiplayerVerbStrip(verbs: verbs)
            }
            if let failure {
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .padding(.leading, 31 + PluginLayout.rowSpacing)
                    .accessibilityIdentifier("plugin-index-failure-\(entry.id)")
            }
        }
        .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .accessibilityIdentifier("plugin-index-\(entry.id)")
    }
}

/// One notice about a plugin release. A notice with a verb shows it; the others only say why.
struct PluginNoticeRow: View {
    let notice: PluginNotice
    var isBusy = false
    var isEnabled = true
    var failure: String? = nil
    let act: () -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .top, spacing: PluginLayout.rowSpacing) {
                IconTile(symbol: notice.symbol, tone: notice.tone, size: 31)
                VStack(alignment: .leading, spacing: Space.xs) {
                    HStack(spacing: Space.s) {
                        Text(notice.shownTitle).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1).truncationMode(.tail)
                        if !notice.versions.isEmpty { MultiplayerBadge(text: notice.versions) }
                    }
                    Text(notice.shownText).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                    if !notice.repository.isEmpty {
                        Text(PluginReleaseText.line(notice.repository, limit: 140)).themeType(theme.type.mono)
                            .foregroundStyle(.theme(\.color.secondary)).lineLimit(1).truncationMode(.middle)
                    }
                }
                .layoutPriority(1)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel(notice.spoken)
                Spacer(minLength: Space.s)
                if isBusy { MultiplayerSpinner() }
                if notice.isActionable {
                    MultiplayerVerbStrip(verbs: [MultiplayerRowVerb(id: "act", title: notice.verbTitle, isPrimary: true,
                                                                    isEnabled: isEnabled && !isBusy,
                                                                    hint: "\(notice.verbTitle.replacingOccurrences(of: "…", with: "")): \(notice.shownTitle)",
                                                                    action: act)])
                }
            }
            if let failure {
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .padding(.leading, 31 + PluginLayout.rowSpacing)
                    .accessibilityIdentifier("plugin-notice-failure-\(notice.id)")
            }
        }
        .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .accessibilityIdentifier("plugin-notice-\(notice.id)")
    }
}

/// One plugin installed from a release: its version, what the last check found, and the way
/// back to its previous version.
struct PluginUpdateRow: View {
    let plugin: Plugin
    var check: PluginUpdateCheck? = nil
    var isRollingBack = false
    var failure: String? = nil
    /// Nil where the service has no rollback route.
    var rollback: (() -> Void)? = nil
    @Environment(\.theme) private var theme

    /// The check, when it was made against the version installed now. A check of an older
    /// version says nothing about this one.
    static func current(_ check: PluginUpdateCheck?, for plugin: Plugin) -> PluginUpdateCheck? {
        guard let check, check.installedVersion.isEmpty || check.installedVersion == plugin.version else { return nil }
        return check
    }

    var body: some View {
        let check = Self.current(check, for: plugin)
        let state = (check ?? PluginUpdateCheck(id: plugin.id)).state
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: PluginLayout.rowSpacing) {
                IconTile(symbol: "puzzlepiece.extension", tone: state.tone, size: 31)
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text(plugin.name).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                    Text(plugin.source?.repository ?? plugin.id).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
                .layoutPriority(1)
                Spacer(minLength: Space.s)
                Text(plugin.version).themeType(theme.type.data).foregroundStyle(.theme(\.color.secondary))
                    .frame(width: PluginLayout.versionColumn, alignment: .trailing)
                ThemeStatus(text: state.title, tone: state.tone, symbol: state.symbol)
                    .frame(width: PluginLayout.stateColumn, alignment: .trailing)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityAddTraits(.isStaticText)
            .accessibilityLabel("\(plugin.name), version \(plugin.version), \(state.title.lowercased())")
            Group {
                if let note = check?.note {
                    Text(note).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if plugin.canRollBack, let rollback {
                    PluginRollbackLine(plugin: plugin, isBusy: isRollingBack, rollback: rollback)
                }
                if let failure {
                    Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        .accessibilityIdentifier("plugin-update-failure-\(plugin.id)")
                }
            }
            .padding(.leading, 31 + PluginLayout.rowSpacing)
        }
        .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .accessibilityIdentifier("plugin-update-\(plugin.id)")
    }
}

// MARK: - Organisms

/// Where the index is, and the one button that reads it.
struct PluginIndexPanel: View {
    let browse: PluginBrowseContext
    @State private var isChoosing = false

    static let hint = "Nothing is fetched until you press Read index. The index only suggests repositories: every install still shows you the release’s publisher key and what it asks for."

    private var location: Binding<String> {
        Binding(get: { browse.location }, set: { browse.actions.editLocation($0) })
    }

    private var problem: String? {
        if case .failed(let reason) = browse.phase { return reason }
        return nil
    }

    var body: some View {
        let isReading = browse.phase == .reading
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Plugin index")
                .padding(.horizontal, Space.l - 1).padding(.top, Space.xs)
            MultiplayerField(label: "Location", hint: Self.hint, problem: problem) {
                HStack(spacing: Space.s) {
                    MultiplayerTextField(label: "Where the plugin index is: an https address or a file on this Mac",
                                         placeholder: "https://… or a file on this Mac", text: location, monospaced: true)
                        .frame(maxWidth: PluginInstallLayout.fieldWidth + 120)
                        .disabled(isReading)
                        .onSubmit { browse.actions.readIndex() }
                        .accessibilityIdentifier("plugin-index-location")
                    Button { browse.actions.readIndex() } label: {
                        Label(isReading ? "Reading…" : "Read index", systemImage: "arrow.down.doc")
                    }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(isReading || browse.location.trimmingCharacters(in: .whitespaces).isEmpty)
                    .help("Read the index from this location now")
                    .accessibilityIdentifier("plugin-index-read")
                    Button("Choose file…") { isChoosing = true }
                        .buttonStyle(ThemeButtonStyle())
                        .disabled(isReading)
                        .help("Choose an index file on this Mac")
                        .accessibilityIdentifier("plugin-index-choose")
                    if isReading { MultiplayerSpinner() }
                    Spacer(minLength: 0)
                }
            }
            .padding(.horizontal, Space.l - 1)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .fileImporter(isPresented: $isChoosing, allowedContentTypes: [.json]) { result in
            if case .success(let url) = result { browse.actions.editLocation(url.path) }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-index-panel")
    }
}

/// The index's entries, narrowed by a word and a tag.
struct PluginIndexList: View {
    let context: PluginsContext
    @State private var query = ""
    @State private var tag = PluginIndexList.everyTag
    @Environment(\.theme) private var theme

    static let everyTag = "Every tag"

    /// The entries a word and a tag leave, in the index's order.
    static func entries(_ all: [PluginIndexEntry], query: String, tag: String) -> [PluginIndexEntry] {
        all.filter { (tag == everyTag || $0.tags.contains(tag)) && $0.matches(query) }
    }

    var body: some View {
        let browse = context.releases.browse
        let listed = Self.entries(browse.entries, query: query, tag: browse.tags.contains(tag) ? tag : Self.everyTag)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Space.s) {
                ShellBandHeading(title: "Plugins", count: "\(listed.count)")
                Spacer(minLength: Space.s)
                MultiplayerTextField(label: "Find a plugin in the index", placeholder: "Find a plugin", text: $query)
                    .frame(width: 200)
                    .accessibilityIdentifier("plugin-index-find")
                if !browse.tags.isEmpty {
                    FilterChip(name: "Tag", symbol: "tag", options: [Self.everyTag] + browse.tags, selection: $tag)
                        .accessibilityIdentifier("plugin-index-tag")
                }
            }
            .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
            ThemeRule()
            if listed.isEmpty {
                ShellNote(text: browse.entries.isEmpty ? "The index lists no plugins." : "No plugin in the index matches.", lamp: .off)
            }
            ForEach(Array(listed.enumerated()), id: \.element.id) { offset, entry in
                if offset > 0 { ThemeRule() }
                PluginIndexRow(entry: entry, installed: context.plugins.first { $0.id == entry.id },
                               isStaged: context.releases.staged.contains { $0.id == entry.id },
                               isBusy: browse.staging == entry.id,
                               isEnabled: browse.staging == nil && !context.releases.isStaging,
                               failure: browse.failures[entry.id],
                               install: { browse.actions.install(entry) },
                               review: { context.releases.actions.open(entry.id) })
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-index-list")
    }
}

/// The notices that wait for the person, then the ones that offer nothing.
struct PluginNoticeList: View {
    let updates: PluginUpdatesContext
    var isStaging = false

    var body: some View {
        let waiting = updates.notices.filter(\.isActionable), others = updates.notices.filter { !$0.isActionable }
        VStack(alignment: .leading, spacing: 0) {
            ShellBandHeading(title: "Waiting for you", count: "\(waiting.count)")
                .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
            ThemeRule()
            if waiting.isEmpty {
                ShellNote(text: updates.lastChecked == nil ? "No update is waiting. Check for updates to ask GitHub for newer releases."
                                                           : "No update is waiting.", lamp: .on)
            }
            ForEach(Array(waiting.enumerated()), id: \.element.id) { offset, notice in
                if offset > 0 { ThemeRule() }
                row(notice)
            }
            if !others.isEmpty {
                ThemeRule()
                ShellBandHeading(title: "Not offered", count: "\(others.count)")
                    .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
                ForEach(others) { notice in
                    ThemeRule()
                    row(notice)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-notice-list")
    }

    private func row(_ notice: PluginNotice) -> some View {
        PluginNoticeRow(notice: notice, isBusy: updates.busy.contains(notice.id), isEnabled: !isStaging,
                        failure: updates.failures[notice.id], act: { updates.actions.act(notice) })
    }
}

/// The plugins installed from a release, each with its last check and its way back.
struct PluginUpdateList: View {
    let context: PluginsContext

    /// The plugins that have releases to check, by name.
    static func plugins(_ all: [Plugin]) -> [Plugin] {
        all.filter { $0.source != nil }.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    /// "2 plugins were installed from a local folder and have no releases to check."
    static func localNote(_ all: [Plugin]) -> String? {
        let local = all.filter { $0.source == nil }.count
        guard local > 0 else { return nil }
        return local == 1 ? "1 plugin was installed from a local folder and has no releases to check."
                          : "\(local) plugins were installed from a local folder and have no releases to check."
    }

    var body: some View {
        let listed = Self.plugins(context.plugins)
        let releases = context.releases
        VStack(alignment: .leading, spacing: 0) {
            ShellBandHeading(title: "Installed from a release", count: "\(listed.count)")
                .padding(.horizontal, PluginLayout.rowInset).padding(.vertical, Space.s)
            ThemeRule()
            if listed.isEmpty {
                ShellNote(text: "No plugin was installed from a GitHub release yet. Install one from Browse or from Installed.", lamp: .off)
            }
            ForEach(Array(listed.enumerated()), id: \.element.id) { offset, plugin in
                if offset > 0 { ThemeRule() }
                PluginUpdateRow(plugin: plugin, check: releases.updates.check(for: plugin.id),
                                isRollingBack: releases.rollingBack.contains(plugin.id), failure: releases.failures[plugin.id],
                                rollback: { releases.actions.rollback(plugin.id) })
            }
            if let note = Self.localNote(context.plugins) {
                ThemeRule()
                ShellNote(text: note, lamp: .off)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-update-list")
    }
}

// MARK: - Pages

/// Browse: the plugin index, and installing from it through the consent sheet.
struct PluginBrowsePage: View {
    var crumbs: [String] = ["Plugins", "Browse"]
    let context: PluginsContext

    var body: some View {
        let browse = context.releases.browse
        WorkspacePage {
            PageHeader(kicker: crumbs.map { $0.uppercased() }.joined(separator: " / "), title: "Browse", subtitle: browse.summary) {}
        } content: {
            PluginIndexPanel(browse: browse)
            if let notice = context.releases.notice {
                ShellNote(text: notice, lamp: .on).themePanel().accessibilityIdentifier("plugin-browse-notice")
            }
            if case .read = browse.phase {
                PluginIndexList(context: context)
            }
        }
        .accessibilityIdentifier("plugins-browse-page")
    }
}

/// Updates: what waits for the person, what the last check found, and the way back.
struct PluginUpdatesPage: View {
    var crumbs: [String] = ["Plugins", "Updates"]
    let context: PluginsContext
    var now: Date = .now

    static let rule = "Agent Commander checks only when you ask."

    var body: some View {
        let updates = context.releases.updates
        WorkspacePage {
            PageHeader(kicker: crumbs.map { $0.uppercased() }.joined(separator: " / "), title: "Updates",
                       subtitle: "\(updates.checkedLine(now: now)) \(Self.rule)") {
                Button { updates.actions.check() } label: {
                    Label(updates.isChecking ? "Checking…" : "Check for updates", systemImage: "arrow.triangle.2.circlepath")
                }
                .buttonStyle(ThemeButtonStyle())
                .disabled(updates.isChecking || !updates.isAvailable)
                .help("Ask GitHub for the newest release of each plugin. Nothing is downloaded or installed.")
                .accessibilityIdentifier("plugin-updates-check")
            }
        } content: {
            if updates.isStale {
                ShellNote(text: "The service didn’t answer. These are the last notices it sent.", lamp: .waiting).themePanel()
            }
            if let failure = updates.checkFailure {
                Callout(symbol: "exclamationmark.triangle", title: "The check didn’t run", detail: failure, tone: .attention)
                    .accessibilityIdentifier("plugin-updates-check-failure")
            }
            ForEach(updates.problems, id: \.self) { problem in
                Callout(symbol: "exclamationmark.triangle", title: "The service couldn’t read some notices", detail: problem, tone: .attention)
            }
            if let notice = context.releases.notice {
                ShellNote(text: notice, lamp: .on).themePanel().accessibilityIdentifier("plugin-updates-notice")
            }
            PluginNoticeList(updates: updates, isStaging: context.releases.isStaging)
            PluginUpdateList(context: context)
        }
        .accessibilityIdentifier("plugins-updates-page")
    }
}
