import SwiftUI

// A plugin's hooks and what they blocked, in the plugin's inspector (DESIGN.md "Hooks and blocked
// operations"). PROVISIONAL: this mockup waits for approval.
//
//   Molecules  PluginHookRow        one hook: what it is asked or told, its own description, its switch
//              PluginHookBlockRow   one blocked operation: what, when, why, and what can be done
//   Organism   PluginHookBand       the inspector's Hooks band: the hooks, then the recent blocks
//
// The views take values and emit actions. The hook feed (PluginHooks.swift) owns every call. The
// same blocks are rows of Needs you (PluginHooksContext.inboxItems), and a blocked tool call
// reads as blocked in the Pretty transcript (PluginToolRefusal).

// MARK: - Molecules

/// One hook of a plugin. The first line says in plain words when the plugin is asked or told;
/// the plugin's own description follows as its text. The switch turns the hook off and on: a
/// veto hook that is off is not asked, so it can block nothing.
struct PluginHookRow: View {
    let hook: PluginHook
    var isBusy = false
    var failure: String? = nil
    let setEnabled: (Bool) -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .center, spacing: Space.s) {
                Image(systemName: hook.mode == .veto ? "hand.raised" : "eye")
                    .font(.system(size: theme.type.name.size))
                    .foregroundStyle(.theme(hook.isDisabled ? \.surface.softInk : \.color.secondary))
                    .frame(width: 20, alignment: .center)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        Text(hook.summary).themeType(theme.type.name)
                            .foregroundStyle(.theme(hook.isDisabled ? \.surface.softInk : \.color.foreground))
                            .fixedSize(horizontal: false, vertical: true)
                        if hook.mode == .veto, !hook.isDisabled { MultiplayerBadge(text: "Can block", tone: .attention) }
                        if hook.isDisabled { MultiplayerBadge(text: "Disabled", tone: .neutral) }
                    }
                    Text(hook.id).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                }
                Spacer(minLength: Space.s)
                Toggle("\(hook.summary), enabled", isOn: Binding(get: { !hook.isDisabled }, set: { setEnabled($0) }))
                    .labelsHidden()
                    .themeSwitch()
                    .controlSize(.small)
                    .disabled(isBusy)
                    .help(hook.switchHint)
                    .accessibilityLabel("\(hook.summary), hook \(hook.id)")
                    .accessibilityValue(hook.isDisabled ? "Disabled" : "Enabled")
                    .accessibilityHint(hook.switchHint)
                    .accessibilityIdentifier("plugin-hook-enabled-\(hook.id)")
            }
            if !hook.description.isEmpty {
                Text("The plugin says: \(PluginReleaseText.line(hook.description, limit: 300))")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 20 + Space.s)
            }
            if let failure {
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 20 + Space.s)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-hook-\(hook.id)")
    }
}

/// One operation a hook blocked: what was blocked and when, then why, in the hook's own words or
/// the service's. A hook that gave no usable answer offers Allow once and Disable hook; a hook's
/// own decision offers nothing here, because its hook's switch is the row above.
struct PluginHookBlockRow: View {
    let block: PluginHookBlock
    let pluginName: String
    var isBusy = false
    var failure: String? = nil
    var outcome: NeedsYouDecision? = nil
    let allowOnce: () -> Void
    let disableHook: () -> Void
    @Environment(\.theme) private var theme

    /// What the row says once it was allowed.
    static let allowedNote = "Allowed once. The same operation passes this hook one time in the next ten minutes; the agent has to try it again."

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(block.headline(pluginName: pluginName)).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Space.s)
                if let at = block.at {
                    Text(at.formatted(date: .omitted, time: .standard))
                        .themeType(theme.type.fingerprint).monospacedDigit().foregroundStyle(.theme(\.color.secondary))
                        .help(at.formatted(date: .abbreviated, time: .standard))
                }
            }
            Text(block.reasonText).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if block.allowedOnce || outcome == .allowedOnce {
                Text(Self.allowedNote).themeType(theme.type.sub).foregroundStyle(.theme(\.color.working))
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let failure {
                Text(failure).themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                    .fixedSize(horizontal: false, vertical: true)
            }
            if block.canAllowOnce || block.canDisableHook {
                HStack(spacing: Space.s) {
                    if block.canDisableHook {
                        Button("Disable hook", action: disableHook).buttonStyle(ThemeButtonStyle(compact: true))
                            .help("Turn this hook off. It is no longer asked, so it can block nothing.")
                            .accessibilityIdentifier("plugin-hook-block-disable-\(block.id)")
                    }
                    if block.canAllowOnce {
                        Button("Allow once", action: allowOnce).buttonStyle(ThemeButtonStyle(compact: true))
                            .help("Let the same operation pass this hook one time in the next ten minutes")
                            .accessibilityIdentifier("plugin-hook-block-allow-\(block.id)")
                    }
                    if isBusy { MultiplayerSpinner() }
                }
                .disabled(isBusy)
                .padding(.top, 2)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-hook-block-\(block.id)")
    }
}

// MARK: - Organism

/// The inspector's Hooks band for one plugin: each consented hook with its switch, then the
/// operations its hooks blocked lately, newest first. The service keeps the last 64 blocks and
/// forgets them when it restarts, and the band says so.
struct PluginHookBand: View {
    let plugin: Plugin
    let hooks: PluginHooksContext
    /// The most blocks listed before "and N earlier".
    var limit = 5
    @Environment(\.theme) private var theme

    var body: some View {
        let own = hooks.hooks(of: plugin.id), blocks = hooks.blocks(of: plugin.id)
        MultiplayerBand {
            VStack(alignment: .leading, spacing: Space.m) {
                ShellBandHeading(title: "Hooks", count: "\(own.count)")
                if own.isEmpty {
                    Text("This plugin has no hook now. The operations below were blocked by a hook it had.")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
                ForEach(Array(own.enumerated()), id: \.element.id) { index, hook in
                    if index > 0 { ThemeRule() }
                    PluginHookRow(hook: hook, isBusy: hooks.busy.contains(hook.id), failure: hooks.failures[hook.id],
                                  setEnabled: { hooks.actions.setEnabled($0, hook.id) })
                }
                if !blocks.isEmpty {
                    ThemeRule()
                    ShellBandHeading(title: "Blocked lately", count: "\(blocks.count)")
                    ForEach(Array(blocks.prefix(limit).enumerated()), id: \.element.id) { index, block in
                        if index > 0 { ThemeRule() }
                        PluginHookBlockRow(block: block, pluginName: hooks.name(of: plugin.id),
                                           isBusy: hooks.busy.contains(block.id), failure: hooks.failures[block.id],
                                           outcome: hooks.outcomes[block.id],
                                           allowOnce: { hooks.actions.allowOnce(block.id) },
                                           disableHook: { hooks.actions.disableHook(block.id) })
                    }
                    Text((blocks.count > limit ? "And \(blocks.count - limit) earlier. " : "")
                         + "Agent Commander keeps the last 64 blocked operations until its service restarts.")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .accessibilityIdentifier("plugin-hooks")
    }
}
