import AppKit
import SwiftUI

// The Plugins mode's page: the tool plugins installed on this Mac, and the chosen one's tools,
// grants per project and log (design/PLUGINS.md, DESIGN.md "Plugins page").
//
//   Molecules  PluginRow           a plugin in a list: mark, name, ID and tool count, version, state
//              PluginEnableSwitch  the switch that enables or disables a plugin, at the row's end
//              PluginSharePagesRow the switch that shares a plugin's declarative pages with people, and who then sees them
//              (a plugin's hooks and the operations they blocked: PluginHookViews.swift)
//              PluginGrantRow      one checkout a tool is granted to, with its settings and verbs
//              PluginToolBlock     a tool: its name, what it does, its grants, and Grant
//              PluginSettingField  one settings field with the control for its kind
//              (install from GitHub, staged releases, consent and rollback: PluginInstallViews.swift)
//   Organisms  PluginList          one place's plugins on a panel; choosing a row shows it
//              PluginDetail        the inspector: problem, plugin, tools and grants, log
//              PluginGrantSheet    a grant: the checkout and the settings form or JSON editor
//   Page       PluginsPage         WorkspacePage: header, the service's notes, NetworkSplit(list | detail).
//                                  It hands Browse and Updates to their own pages (PluginBrowseViews.swift)
//
// The page takes a `PluginsContext` (values and intents) and the place it filters by. The feed
// (Plugins.swift) owns every call. The window presents the grant sheet.

enum PluginLayout {
    /// The least a plugin row can take: mark, name, version and state without cutting the state.
    static let listMinimum: CGFloat = 392
    static let versionColumn: CGFloat = 76
    static let stateColumn: CGFloat = 136
    /// The enable switch at a row's end, and the gap before it.
    static let switchColumn: CGFloat = 40
    static let rowInset: CGFloat = Space.l - 1
    static let rowSpacing: CGFloat = Space.m + 1
    /// The least a list takes once its rows carry the switch.
    static let listMinimumWithSwitch: CGFloat = listMinimum + switchColumn + rowSpacing
    static let sheetWidth: CGFloat = 560
}

// MARK: - Molecules

/// One plugin in a list. The state is a lamp and a word at the trailing edge, in a column of its
/// own so states line up down the list; the version is mono data before it.
struct PluginRow: View {
    let plugin: Plugin
    var isSelected = false
    /// Room kept clear at the trailing edge for the list's enable switch. Zero keeps none.
    var switchColumn: CGFloat = 0
    @Environment(\.theme) private var theme

    var body: some View {
        let state = plugin.state
        HStack(spacing: PluginLayout.rowSpacing) {
            IconTile(symbol: "puzzlepiece.extension", tone: plugin.hasProblem ? .failure : isSelected ? .working : .neutral, size: 31)
            VStack(alignment: .leading, spacing: Space.xs) {
                HStack(spacing: Space.s) {
                    Text(plugin.name).themeType(theme.type.name)
                        .foregroundStyle(.theme(plugin.hasProblem || plugin.isDisabled ? \.surface.softInk : \.color.foreground))
                        .lineLimit(1).truncationMode(.middle)
                    if plugin.grantCount > 0 {
                        MultiplayerBadge(text: Plugin.count(plugin.grantCount, "grant"), tone: plugin.pendingGrantCount > 0 ? .attention : .neutral)
                    }
                }
                Text(plugin.kindLine).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    .truncationMode(.middle)
            }
            .layoutPriority(1)
            Spacer(minLength: Space.s)
            Text(plugin.version)
                .themeType(theme.type.data).foregroundStyle(.theme(\.color.secondary))
                .lineLimit(1).truncationMode(.middle)
                .frame(width: PluginLayout.versionColumn, alignment: .trailing)
            ThemeStatus(text: state.title, tone: state.tone, symbol: state.symbol)
                .frame(width: PluginLayout.stateColumn, alignment: .trailing)
            if switchColumn > 0 { Color.clear.frame(width: switchColumn, height: 1) }
        }
        .padding(.horizontal, PluginLayout.rowInset)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .background {
            if isSelected { Color.clear.selectionCard(true) }
        }
        .contentShape(Rectangle())
    }
}

/// The switch that enables or disables one plugin. While the call runs it shows what was asked for
/// and takes no input; the row's state label changes only when the service answers.
struct PluginEnableSwitch: View {
    let plugin: Plugin
    /// What an enable or disable in flight asked for. Nil when none runs.
    var asked: Bool? = nil
    let set: (Bool) -> Void

    /// What the switch does next, for its tooltip.
    static func hint(for plugin: Plugin) -> String {
        plugin.isDisabled
            ? "Enable \(plugin.name). The next coordinator gets its granted tools."
            : "Disable \(plugin.name). The next coordinator starts without its tools; its grants are kept."
    }

    var body: some View {
        Toggle("\(plugin.name) enabled", isOn: Binding(get: { asked ?? !plugin.isDisabled }, set: { set($0) }))
            .labelsHidden()
            .themeSwitch()
            .controlSize(.small)
            .disabled(asked != nil)
            .help(Self.hint(for: plugin))
            .accessibilityLabel("\(plugin.name) enabled")
            .accessibilityHint(Self.hint(for: plugin))
            .accessibilityIdentifier("plugin-enabled-\(plugin.id)")
    }
}

/// The switch that shares one plugin's declarative pages with people, off until the owner turns it
/// on. The sentence beside it says who then sees the pages, before the switch is touched: the
/// reach is wider than one worker, and the row says so in plain words. While the call runs the
/// switch shows what was asked for and takes no input; the state word changes only when the
/// service answers.
struct PluginSharePagesRow: View {
    let plugin: Plugin
    /// The titles of the plugin's declarative pages. Empty when the registry lists none now.
    var pages: [String] = []
    /// What a change in flight asked for. Nil when none runs.
    var asked: Bool? = nil
    let set: (Bool) -> Void
    @Environment(\.theme) private var theme

    static let title = "Share its pages with people"

    /// Who sees the pages once the switch is on. Shown whether it is on or off.
    static let reach = "Anyone with a Watch grant on any one of your shared workers can then see this plugin’s pages. It does not matter which worker the grant is for."

    /// What the switch's state means now.
    static func standing(isOn: Bool) -> String {
        isOn ? "Shared. Turning it off ends what people are reading at once."
             : "Not shared. Only you see this plugin’s pages."
    }

    /// What ends the sharing without the owner's press.
    static let lapses = "An update that asks for more consent or is signed by another key turns this off. So does removing the plugin."

    /// "Broker" or "Broker, Topics and 2 more".
    static func pageList(_ pages: [String]) -> String {
        let shown = pages.prefix(3).map { PluginReleaseText.line($0, limit: 60) }.joined(separator: ", ")
        return pages.count > 3 ? "\(shown) and \(pages.count - 3) more" : shown
    }

    var body: some View {
        let isOn = asked ?? plugin.sharesPages
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .center, spacing: Space.m) {
                Text(Self.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Space.s)
                ThemeStatus(text: plugin.sharesPages ? "Shared" : "Not shared", tone: plugin.sharesPages ? .attention : .neutral)
                    .accessibilityHidden(true)
                Toggle(Self.title, isOn: Binding(get: { isOn }, set: { set($0) }))
                    .labelsHidden()
                    .themeSwitch()
                    .controlSize(.small)
                    .disabled(asked != nil)
                    .help(Self.reach)
                    .accessibilityLabel("\(Self.title): \(plugin.name)")
                    .accessibilityValue(plugin.sharesPages ? "Shared" : "Not shared")
                    .accessibilityHint(Self.reach)
                    .accessibilityIdentifier("plugin-share-pages-\(plugin.id)")
            }
            Text(Self.reach).themeType(theme.type.sub).foregroundStyle(.theme(\.color.foreground))
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("plugin-share-pages-reach")
            if !pages.isEmpty {
                MultiplayerSummaryLine(label: pages.count == 1 ? "Page" : "Pages", value: Self.pageList(pages))
                    .help(pages.joined(separator: ", "))
            }
            Text(Self.standing(isOn: plugin.sharesPages) + " " + Self.lapses)
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// One checkout a tool is granted to: its name over its path, the settings it carries, and the
/// verbs. Revoke asks once more in place before it is sent.
struct PluginGrantRow: View {
    let grant: PluginGrant
    /// When a change to the grant reaches agents: at once, once its plugin is enabled, or at a
    /// restart of an older service.
    var applies: PluginApplies = .live
    /// The plugin's grants carry settings, so the grant can be edited.
    var canEdit = true
    var isBusy = false
    let edit: () -> Void
    let revoke: () -> Void
    @State private var isConfirming = false
    @Environment(\.theme) private var theme

    /// What revoking changes. A live service withdraws the tool from the next coordinator, and a
    /// running coordinator keeps the tools it started with. An older service keeps a loaded grant
    /// until it restarts.
    static func revokeNote(for grant: PluginGrant, applies: PluginApplies = .live) -> String {
        switch PluginGrantStanding(grant, applies: applies) {
        case .applied where applies == .atRestart:
            "Agents in \(grant.projectName) keep this tool until the service restarts, then lose it."
        case .applied:
            "The next coordinator in \(grant.projectName) starts without this tool. A running coordinator keeps it."
        case .atRestart:
            "Agents in \(grant.projectName) won’t have this tool after the next restart."
        case .disabled:
            "\(grant.projectName) loses this grant. Enabling the plugin won’t bring it back."
        case .notApplied:
            "\(grant.projectName) loses this grant. The service is not using it now."
        }
    }

    private var standing: PluginGrantStanding { PluginGrantStanding(grant, applies: applies) }

    private var verbs: [MultiplayerRowVerb] {
        if isConfirming {
            return [MultiplayerRowVerb(id: "keep", title: "Keep", hint: "Keep the grant for \(grant.projectName)") { isConfirming = false },
                    MultiplayerRowVerb(id: "revoke", title: "Revoke", isPrimary: true, hint: "Revoke the grant for \(grant.projectName)") {
                        isConfirming = false
                        revoke()
                    }]
        }
        var verbs: [MultiplayerRowVerb] = []
        if canEdit {
            verbs.append(MultiplayerRowVerb(id: "edit", title: "Edit", isEnabled: !isBusy, hint: "Edit the settings for \(grant.projectName)", action: edit))
        }
        verbs.append(MultiplayerRowVerb(id: "revoke", title: "Revoke…", isEnabled: !isBusy, hint: "Revoke the grant for \(grant.projectName)") { isConfirming = true })
        return verbs
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .center, spacing: Space.s) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: Space.s) {
                        Text(grant.projectName).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1).truncationMode(.middle)
                        if let badge = standing.badge { MultiplayerBadge(text: badge.text, symbol: badge.symbol, tone: .attention) }
                    }
                    Text(grant.project).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.head).help(grant.project)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel("\(grant.projectName), \(grant.project)\(standing.spoken)")
                Spacer(minLength: Space.s)
                if isBusy { MultiplayerSpinner() }
                MultiplayerVerbStrip(verbs: verbs)
            }
            if isConfirming {
                Text(Self.revokeNote(for: grant, applies: applies))
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                    .fixedSize(horizontal: false, vertical: true)
            } else if let settings = grant.settings {
                Text(settings.compactText).themeType(theme.type.mono).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(2).truncationMode(.tail).textSelection(.enabled).help(settings.prettyText)
                    .accessibilityLabel("Settings \(settings.compactText)")
            }
        }
        .animation(theme.motion.animation(theme.motion.fast), value: isConfirming)
        .accessibilityIdentifier("plugin-grant-\(grant.project)")
    }
}

/// One tool of a plugin: its MCP name and version, what it does, the checkouts it is granted
/// to, and the action that grants it to another.
struct PluginToolBlock: View {
    let tool: PluginTool
    var applies: PluginApplies = .live
    var canEdit = true
    /// The plugin is refused, so a new grant would do nothing until it is reinstalled.
    var isRefused = false
    var busy = Set<String>()
    let grant: () -> Void
    let edit: (_ project: String) -> Void
    let revoke: (_ project: String) -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(tool.mcpTool.isEmpty ? tool.id : tool.mcpTool).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.middle)
                MultiplayerBadge(text: "v\(tool.version)")
                Spacer(minLength: Space.s)
                Button(action: grant) { Label("Grant…", systemImage: "plus") }
                    .buttonStyle(ThemeButtonStyle(compact: true))
                    .disabled(isRefused)
                    .help(isRefused ? "Reinstall the plugin before granting its tools" : "Grant \(tool.id) to a project")
                    .accessibilityLabel("Grant \(tool.id) to a project")
                    .accessibilityIdentifier("plugin-grant-add-\(tool.id)")
            }
            Text(tool.id).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            if !tool.description.isEmpty {
                Text(tool.description).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            if tool.grants.isEmpty {
                Text("Not granted to any project.").themeType(theme.type.sub).foregroundStyle(.theme(\.surface.softInk))
            } else {
                VStack(alignment: .leading, spacing: Space.s) {
                    ForEach(tool.grants) { item in
                        MultiplayerWell(edge: MultiplayerTheme.hair) {
                            PluginGrantRow(grant: item, applies: applies, canEdit: canEdit,
                                           isBusy: busy.contains(PluginFeed.key(tool: tool.id, project: item.project)),
                                           edit: { edit(item.project) }, revoke: { revoke(item.project) })
                        }
                    }
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Tool \(tool.id)")
    }
}

/// One settings field: its name, the control for its kind, and its description and bounds, or
/// the problem the last Save found in their place.
struct PluginSettingField: View {
    let field: PluginSettingsSchema.Field
    @Binding var input: PluginSettingsInput
    var problem: String? = nil
    @Environment(\.theme) private var theme

    private var text: Binding<String> {
        Binding(get: { input.text[field.name] ?? "" }, set: { input.text[field.name] = $0.isEmpty ? nil : $0 })
    }

    private var hint: String? {
        let parts = [field.detail, field.hint.map { $0 + "." }].compactMap { $0 }.filter { !$0.isEmpty }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    var body: some View {
        MultiplayerField(label: field.isRequired ? "\(field.title) · required" : field.title, hint: hint, problem: problem) {
            switch field.kind {
            case .text:
                MultiplayerTextField(label: field.title, placeholder: field.isRequired ? "" : "Not set", text: text)
            case .number(let integer):
                MultiplayerTextField(label: field.title, placeholder: integer ? "42" : "2.5", text: text, monospaced: true)
                    .frame(maxWidth: 180, alignment: .leading)
            case .boolean:
                HStack(spacing: Space.s) {
                    Toggle(field.title, isOn: Binding(get: { input.flags[field.name] ?? false }, set: { input.flags[field.name] = $0 }))
                        .labelsHidden().themeSwitch()
                        .accessibilityLabel(field.title)
                    Text(input.flags[field.name].map { $0 ? "On" : "Off" } ?? (field.isRequired ? "Off" : "Not set"))
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                }
            case .choice(let options):
                MultiplayerMenuField(label: field.title, placeholder: "Not set",
                                     options: (field.isRequired ? [] : [(value: "", title: "Not set")]) + options.map { (value: $0, title: $0) },
                                     selection: text)
            case .list:
                PluginBufferedTextArea(label: field.title, text: text, lines: 4)
            }
        }
        .accessibilityIdentifier("plugin-setting-\(field.name)")
    }
}

/// A `MultiplayerTextArea` whose text the view itself holds while the person types. The sheet's
/// draft round-trips through the plugin feed, and a text view fed that echo can overwrite
/// keystrokes typed before it arrives. The draft still receives every change.
private struct PluginBufferedTextArea: View {
    let label: String
    @Binding var text: String
    var lines = 3
    @State private var typed: String? = nil

    var body: some View {
        MultiplayerTextArea(label: label, text: Binding(get: { typed ?? text }, set: { typed = $0; text = $0 }), lines: lines)
    }
}

// MARK: - Organisms

/// One place's plugins: a heading with the count, then a row per plugin.
struct PluginList: View {
    let title: String
    let plugins: [Plugin]
    let empty: (text: String, lamp: MultiplayerLamp.Kind)
    let shown: String?
    /// Plugins with an enable or disable in flight, each with what was asked for.
    var switching: [String: Bool] = [:]
    let show: (String) -> Void
    var setEnabled: (_ enabled: Bool, _ pluginID: String) -> Void = { _, _ in }
    @Environment(\.theme) private var theme

    /// Rows carry the switch when the service can enable and disable. Every row then keeps the
    /// column, so versions and states stay in line.
    private var hasSwitches: Bool { plugins.contains(where: \.canSetEnabled) }

    var body: some View {
        let switchColumn = hasSwitches ? PluginLayout.switchColumn : 0
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: title, count: "\(plugins.count)")
                .padding(.horizontal, Space.l - 1).padding(.top, Space.xs)
            if plugins.isEmpty {
                ShellNote(text: empty.text, lamp: empty.lamp).padding(.horizontal, Space.xs)
            }
            ForEach(plugins) { plugin in
                Button { show(plugin.id) } label: {
                    PluginRow(plugin: plugin, isSelected: plugin.id == shown, switchColumn: switchColumn)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(plugin.spoken)
                .accessibilityHint("Shows this plugin in the inspector")
                .accessibilityAddTraits(plugin.id == shown ? .isSelected : [])
                .accessibilityIdentifier("plugin-row-\(plugin.id)")
                // The switch sits over the row's end, beside the row's button and not inside it,
                // so each is its own control. Using it also shows the plugin, where the
                // consequence and any refusal are said.
                .overlay(alignment: .trailing) {
                    if plugin.canSetEnabled {
                        PluginEnableSwitch(plugin: plugin, asked: switching[plugin.id]) { enabled in
                            show(plugin.id)
                            setEnabled(enabled, plugin.id)
                        }
                        .frame(width: PluginLayout.switchColumn, alignment: .trailing)
                        .padding(.trailing, PluginLayout.rowInset)
                    }
                }
            }
        }
        .padding(10)
        .frame(minWidth: hasSwitches ? PluginLayout.listMinimumWithSwitch : PluginLayout.listMinimum, alignment: .leading)
        .themePanel()
        .animation(theme.motion.animation(theme.motion.standard), value: plugins.map(\.id))
    }
}

/// One plugin: why the service refuses it when it does, what it is, its tools with their grants
/// per project, and the end of its log.
struct PluginDetail: View {
    let plugin: Plugin
    var busy = Set<String>()
    var failure: String? = nil
    var log = PluginLogState()
    var restartRequired = false
    /// Installing from a release. Where it is unavailable the inspector shows no source band.
    var releases = PluginReleasesContext()
    /// The titles of the plugin's declarative pages. Empty for a plugin without one, which gets
    /// no sharing switch.
    var declarativePages: [String] = []
    /// What a change to page sharing in flight asked for.
    var sharingAsked: Bool? = nil
    /// The plugin's hooks and the operations they blocked.
    var hooks = PluginHooksContext()
    let actions: PluginActions
    /// Opens the plugin's own panel. Nil for a plugin without one.
    var openPanel: (() -> Void)? = nil
    @Environment(\.theme) private var theme

    /// The footer's one line.
    static func note(for plugin: Plugin, restartRequired: Bool) -> String {
        if plugin.isDisabled { return "Enable it to give its granted tools to the next coordinator." }
        if plugin.hasProblem { return "Reinstall it with agentctl plugin install. Its grants are kept." }
        switch plugin.applies(restartRequired: restartRequired) {
        case .atRestart: return "Changes apply when the service restarts."
        case .live, .whenEnabled: return "Changes apply to the next coordinator. A running one keeps its tools."
        }
    }

    /// What the Plugin band says about a plugin the service has withdrawn or not applied. Nil
    /// when there is nothing to add.
    static func standingNote(for plugin: Plugin) -> String? {
        if plugin.isDisabled {
            return "Disabled. The next coordinator starts without its tools, and a running coordinator keeps the tools it started with. Its grants, data and log are kept."
        }
        guard !plugin.loaded, !plugin.hasProblem else { return nil }
        return plugin.lifecycle == nil
            ? "Installed or changed since the service started. It loads at the next restart."
            : "The service has not applied this version. It keeps what it bound before."
    }

    var body: some View {
        let state = plugin.state
        let applies = plugin.applies(restartRequired: restartRequired)
        NetworkInspector(title: plugin.name, serverName: plugin.id,
                         state: (lamp: state.lamp, text: state.title, tone: state.tone),
                         note: Self.note(for: plugin, restartRequired: restartRequired)) {
            VStack(alignment: .leading, spacing: 0) {
                if let failure {
                    Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(theme.color.failure.color.opacity(0.12))
                        .accessibilityLabel(failure)
                    ThemeRule()
                }
                if plugin.hasProblem {
                    Callout(symbol: "exclamationmark.octagon", title: "The service refuses \(plugin.name)",
                            detail: plugin.problem, tone: .failure)
                        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, theme.space.bandTop)
                        .accessibilityIdentifier("plugin-problem")
                    ThemeRule()
                }
                band("Plugin") {
                    if !plugin.description.isEmpty { sentence(plugin.description) }
                    line("Version", plugin.version.isEmpty ? "Unknown" : plugin.version, mono: true)
                    if let installed = plugin.installedAt {
                        line("Installed", installed.formatted(date: .abbreviated, time: .shortened), time: true)
                    }
                    if !plugin.digest.isEmpty { line("Digest", plugin.shortDigest, mono: true, help: plugin.digest) }
                    line("Settings", plugin.settingsSchema == nil ? "None" : "Per project")
                    if let standing = Self.standingNote(for: plugin) { sentence(standing) }
                    if let openPanel {
                        Button(action: openPanel) { Label("Open MQTT panel", systemImage: "dot.radiowaves.left.and.right") }
                            .buttonStyle(ThemeButtonStyle())
                            .accessibilityIdentifier("plugin-open-panel")
                    }
                }
                // Where the version came from, its pinned key, and the way back. Only a service
                // with the release routes reports them.
                if releases.isAvailable, plugin.source != nil || plugin.canRollBack {
                    PluginSourceBand(plugin: plugin, isRollingBack: releases.rollingBack.contains(plugin.id),
                                     failure: releases.failures[plugin.id],
                                     rollback: { releases.actions.rollback(plugin.id) })
                }
                // Sharing is offered only for a plugin with a declarative page. One that is still
                // shared keeps the switch, so it can always be turned off.
                if !declarativePages.isEmpty || plugin.sharesPages {
                    band("Sharing") {
                        PluginSharePagesRow(plugin: plugin, pages: declarativePages, asked: sharingAsked,
                                            set: { actions.setSharing($0, plugin.id) })
                    }
                    .accessibilityIdentifier("plugin-sharing")
                }
                // The plugin's hooks, each with its switch, and what they blocked lately.
                if !hooks.hooks(of: plugin.id).isEmpty || !hooks.blocks(of: plugin.id).isEmpty {
                    PluginHookBand(plugin: plugin, hooks: hooks)
                }
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.m) {
                        ShellBandHeading(title: "Tools", count: "\(plugin.tools.count)")
                        if plugin.tools.isEmpty { sentence("This plugin contributes no tools.") }
                        if plugin.isDisabled, plugin.grantCount > 0 { sentence("These grants are kept and not in use while the plugin is disabled.") }
                        ForEach(Array(plugin.tools.enumerated()), id: \.element.id) { index, tool in
                            if index > 0 { ThemeRule() }
                            PluginToolBlock(tool: tool, applies: applies, canEdit: plugin.settingsSchema != nil,
                                            isRefused: plugin.hasProblem, busy: busy,
                                            grant: { actions.openGrant(plugin.id, tool.id, nil) },
                                            edit: { actions.openGrant(plugin.id, tool.id, $0) },
                                            revoke: { actions.revoke(plugin.id, tool.id, $0) })
                        }
                    }
                }
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ShellBandHeading(title: "Log", note: log.log.flatMap { $0.isEmpty ? nil : $0.sizeLine }) {
                            Button { Task { await actions.readLog(plugin.id) } } label: {
                                Label(log.isLoading ? "Reading…" : "Refresh", systemImage: "arrow.clockwise")
                            }
                            .buttonStyle(ThemeButtonStyle(compact: true))
                            .disabled(log.isLoading)
                            .help("Read the end of plugin.log again")
                            .accessibilityIdentifier("plugin-log-refresh")
                        }
                        if let failure = log.failure {
                            Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        if let read = log.log, !read.isEmpty {
                            MultiplayerOutputWell(text: read.text, lines: 14)
                                .accessibilityIdentifier("plugin-log")
                            Text(read.path).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                                .lineLimit(1).truncationMode(.head).textSelection(.enabled).help(read.path)
                        } else if log.log != nil {
                            sentence("No log yet. The plugin writes here when it starts and when a call fails.")
                        } else if log.failure == nil {
                            sentence("Reading the log…")
                        }
                    }
                }
            }
        }
        .accessibilityIdentifier("plugin-detail")
    }

    private func band(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.s) {
                ThemeHeading(text: title).accessibilityAddTraits(.isHeader)
                content()
            }
        }
    }

    private func line(_ label: String, _ value: String, mono: Bool = false, time: Bool = false, help: String? = nil) -> some View {
        MultiplayerSummaryLine(label: label, value: value, monospaced: mono, isTime: time)
            .textSelection(.enabled)
            .help(help ?? (mono ? value : ""))
    }

    private func sentence(_ text: String) -> some View {
        Text(text).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// A grant: the tool, the checkout it is granted to, and its settings as a form made from the
/// plugin's schema or as JSON. Save checks the settings here first and shows each problem beside
/// its field; the service checks again and its refusal is shown above the buttons.
struct PluginGrantSheet: View {
    let draft: PluginGrantDraft
    let projects: [PluginProject]
    let actions: PluginActions
    @Environment(\.theme) private var theme

    private func edit(_ change: (inout PluginGrantDraft) -> Void) {
        var next = draft
        change(&next)
        actions.editDraft(next)
    }

    private var input: Binding<PluginSettingsInput> {
        Binding(get: { draft.values }, set: { values in edit { $0.values = values } })
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Space.m) {
                IconTile(symbol: "puzzlepiece.extension", size: 31)
                VStack(alignment: .leading, spacing: 2) {
                    Text("\(draft.title) · \(draft.pluginName)").themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1).accessibilityAddTraits(.isHeader)
                    Text("\(draft.toolID)@\(draft.toolVersion)").themeType(theme.type.mono).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.m)
            ThemeRule()
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    project
                    settings
                }
            }
            .frame(maxHeight: 460)
            if let error = draft.serverError {
                ThemeRule()
                Text(error).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(theme.color.failure.color.opacity(0.12))
                    .accessibilityIdentifier("plugin-grant-server-error")
            }
            HStack(spacing: Space.s) {
                Text(draft.hasProblems ? "Fix what is marked, then save again." : draft.applies.sentence)
                    .themeType(theme.type.sub).foregroundStyle(.theme(draft.hasProblems ? \.color.failure : \.color.secondary))
                    .lineLimit(2)
                Spacer(minLength: Space.s)
                Button("Cancel") { actions.closeGrant() }
                    .buttonStyle(ThemeButtonStyle())
                    .keyboardShortcut(.cancelAction)
                    .disabled(draft.isSaving)
                Button { actions.saveGrant() } label: {
                    Label(draft.isSaving ? "Saving…" : draft.isEdit ? "Save" : "Grant", systemImage: "checkmark")
                }
                .buttonStyle(ThemeButtonStyle(prominent: true))
                .keyboardShortcut(.defaultAction)
                .disabled(draft.isSaving)
                .accessibilityIdentifier("plugin-grant-save")
            }
            .padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s + 2)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(theme.surface.footerFill.color)
        }
        .frame(width: PluginLayout.sheetWidth)
        .themePanel()
        .accessibilityIdentifier("plugin-grant-sheet")
    }

    @ViewBuilder private var project: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.s) {
                ThemeHeading(text: "Project").accessibilityAddTraits(.isHeader)
                if draft.isEdit {
                    MultiplayerSummaryLine(label: "Name", value: PluginProject.name(of: draft.project))
                    MultiplayerSummaryLine(label: "Path", value: draft.project, monospaced: true).help(draft.project)
                } else {
                    MultiplayerField(label: "Checkout", hint: "The absolute path of an existing directory. Agents working in it can call the tool.",
                                     problem: draft.projectProblem) {
                        VStack(alignment: .leading, spacing: Space.s) {
                            if !projects.isEmpty {
                                MultiplayerMenuField(label: "Known projects", placeholder: "Choose a project",
                                                     options: projects.map { (value: $0.path, title: $0.name) },
                                                     selection: Binding(get: { draft.project }, set: { path in edit { $0.project = path; $0.projectProblem = nil } }))
                                    .accessibilityIdentifier("plugin-grant-project-menu")
                            }
                            HStack(spacing: Space.s) {
                                MultiplayerTextField(label: "Project path", placeholder: "/Users/me/repo",
                                                     text: Binding(get: { draft.project }, set: { path in edit { $0.project = path; $0.projectProblem = nil } }),
                                                     monospaced: true)
                                    .accessibilityIdentifier("plugin-grant-project-path")
                                Button("Choose folder…") { chooseFolder() }
                                    .buttonStyle(ThemeButtonStyle())
                                    .accessibilityIdentifier("plugin-grant-choose-folder")
                            }
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private var settings: some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.m) {
                HStack(spacing: Space.s) {
                    ThemeHeading(text: "Settings").accessibilityAddTraits(.isHeader)
                    Spacer(minLength: Space.s)
                    if let schema = draft.schema, schema.isFormable {
                        MultiplayerSegments(label: "Settings editor", options: [PluginGrantDraft.Editor.form, .json],
                                            title: { $0 == .form ? "Form" : "JSON" },
                                            selection: Binding(get: { draft.editor }, set: { editor in edit { $0.choose(editor) } }))
                            .frame(width: 132)
                    }
                }
                if let schema = draft.schema {
                    if let general = draft.problems[PluginSettingsSchema.general] {
                        Label(general, systemImage: "exclamationmark.circle")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("plugin-grant-problem")
                    }
                    switch draft.editor {
                    case .form:
                        ForEach(schema.fields) { field in
                            PluginSettingField(field: field, input: input, problem: draft.problems[field.name])
                        }
                    case .json:
                        if let reason = schema.rawReason {
                            Text(reason).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        PluginBufferedTextArea(label: "Settings as JSON",
                                            text: Binding(get: { draft.json }, set: { text in edit { $0.json = text } }), lines: 10)
                            .accessibilityIdentifier("plugin-grant-json")
                    }
                } else {
                    Text("\(draft.pluginName) takes no settings. The grant only names the project.")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Use project"
        if draft.project.hasPrefix("/") { panel.directoryURL = URL(filePath: draft.project, directoryHint: .isDirectory) }
        if panel.runModal() == .OK, let url = panel.url {
            edit { $0.project = url.standardizedFileURL.path; $0.projectProblem = nil }
        }
    }
}

// MARK: - Page

struct PluginsPage: View {
    /// The place whose plugins are listed (`PluginPlace`).
    let place: String
    var crumbs: [String] = ["Plugins"]
    let context: PluginsContext
    /// The plugin in the inspector. Nil shows the place's first.
    @Binding var shown: String?
    /// Opens a plugin's own panel by its place.
    var openPanel: ((String) -> Void)? = nil
    @Environment(\.theme) private var theme

    private var listed: [Plugin] { PluginPlace.plugins(context.plugins, in: place) }
    private var plugin: Plugin? { listed.first { $0.id == shown } ?? listed.first }

    private var summary: String {
        if context.isUnavailable { return "The tool plugins installed on this Mac, and the projects each tool is granted to." }
        if context.isLoading { return "Reading the plugins on this Mac…" }
        let tally = context.tally.summary
        return context.link == .stale ? "\(tally). The service didn’t answer; this is the last list it sent." : "\(tally)."
    }

    /// Browse and Updates are pages of their own (PluginBrowseViews.swift); every other place
    /// lists plugins.
    @ViewBuilder var body: some View {
        switch place {
        case PluginPlace.browse: PluginBrowsePage(crumbs: crumbs, context: context)
        case PluginPlace.updates: PluginUpdatesPage(crumbs: crumbs, context: context)
        default: list
        }
    }

    private var list: some View {
        WorkspacePage {
            PageHeader(kicker: crumbs.map { $0.uppercased() }.joined(separator: " / "), title: "Plugins", subtitle: summary) {
                Button { Task { await context.actions.refresh(plugin?.id) } } label: {
                    Label(context.isRefreshing ? "Reading…" : "Refresh", systemImage: "arrow.clockwise")
                }
                .buttonStyle(ThemeButtonStyle())
                .disabled(context.isRefreshing || context.isUnavailable || context.isLoading)
                .help("Read the plugins and their grants again")
                .accessibilityIdentifier("plugins-refresh")
            }
        } content: {
            if context.isUnavailable {
                unavailable
            } else if context.isLoading {
                ShellNote(text: "Reading the plugins on this Mac…", lamp: .waiting).themePanel()
            } else {
                // Only a service without live binding asks for a restart. A live one never does.
                if context.restartRequired {
                    Callout(symbol: "arrow.clockwise.circle", title: "Restart the service to apply",
                            detail: "This service loads plugins only when it starts. Plugin changes are saved, and rows marked “Loads at restart” or “At restart” take effect then.",
                            tone: .attention)
                        .accessibilityIdentifier("plugins-restart-note")
                }
                if !context.loadError.isEmpty {
                    Callout(symbol: "exclamationmark.triangle", title: "The service couldn’t apply the plugin files",
                            detail: PluginInventory.loadErrorDetail(context.loadError),
                            tone: .failure)
                        .accessibilityIdentifier("plugins-load-error")
                }
                // Install from a GitHub release, and the releases that wait for consent. Hidden
                // against a service without the release routes.
                if context.releases.isAvailable, place == PluginPlace.installed {
                    PluginInstallPanel(releases: context.releases)
                }
                NetworkSplit {
                    PluginList(title: PluginPlace.title(place), plugins: listed, empty: PluginPlace.emptyNote(place),
                               shown: plugin?.id, switching: context.switching, show: { shown = $0 },
                               setEnabled: context.actions.setEnabled)
                } inspector: {
                    if let plugin {
                        PluginDetail(plugin: plugin, busy: context.busy, failure: context.failures[plugin.id],
                                     log: context.logs[plugin.id] ?? PluginLogState(), restartRequired: context.restartRequired,
                                     releases: context.releases,
                                     declarativePages: context.declarativePages[plugin.id] ?? [],
                                     sharingAsked: context.sharing[plugin.id], hooks: context.hooks,
                                     actions: context.actions,
                                     openPanel: plugin.id == MQTTBridge.pluginID && openPanel != nil ? { openPanel?(PluginPlace.mqtt) } : nil)
                            // The log is read for the plugin on screen, once each time it is chosen.
                            .task(id: plugin.id) { await context.actions.readLog(plugin.id) }
                    } else {
                        NetworkInspectorNote(text: "Choose a plugin to see its tools, grants and log.")
                    }
                }
            }
        }
        .accessibilityIdentifier("plugins-page")
    }

    /// The service has no plugin routes yet, or can't be reached: say so calmly, and offer one way on.
    private var unavailable: some View {
        VStack(alignment: .leading, spacing: 0) {
            ShellNote(text: "Plugins are unavailable. The service on this Mac didn’t answer, or doesn’t report plugins yet. Agent Commander keeps trying.",
                      lamp: .error)
            Button("Try again") { context.actions.retry() }
                .buttonStyle(ThemeButtonStyle())
                .padding(.horizontal, Space.m).padding(.bottom, theme.space.bandBottom)
                .accessibilityIdentifier("plugins-retry")
        }
        .frame(maxWidth: 540, alignment: .leading)
        .themePanel()
    }
}
