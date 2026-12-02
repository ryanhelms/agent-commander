import Foundation

// ATOMIC LEVEL: Values (main-window shell, the system plugins' navigation).
// Each system feature registers its modes, groups and places. The values are the ones the live
// window drew before the registry: the same IDs, titles, marks, counts and order.
//
//   SystemPlugins        the shared values: the Workspace group and a context-list row. The
//                        compiled-in list, `SystemPlugins.all`, is in SystemPluginList.swift
//
// The other plugins hold their navigation, pages and commands in their own files:
// AgentsSystemPlugin.swift, CommanderHostsSystemPlugin.swift, NetworkSystemPlugin.swift,
// PeopleSystemPlugin.swift, TeamsSystemPlugin.swift, HarnessSystemPlugin.swift,
// PluginsSystemPlugin.swift, InboxSystemPlugin.swift, SettingsSystemPlugin.swift and
// AppearanceSystemPlugin.swift, and NeedsYouSystemPlugin.swift.
//
// A mode's `order` fixes its cell on the rail, so its ⌘-number never moves.
// A plugin still declared here has its pages in ShellPages.swift and its commands, with their
// default keys, in CockpitShortcuts.swift.

enum SystemPlugins {
    /// The Agents mode's first section. Needs you and Hosts place a row in it.
    static let workspaceGroup = "workspace"

    /// A row of a mode's context list.
    static func row(_ id: String, _ title: String, _ symbol: String, count: Int = 0, figure: String? = nil,
                                hot: Bool = false, noun: String = "waiting") -> CommanderPlace {
        CommanderPlace(id: id, title: title, mark: .symbol(symbol), count: count, figure: figure,
                       isHot: hot && count > 0, isDetail: true, countNoun: noun)
    }
}

extension ContributionRegistry {
    /// The registry of the live window: every system plugin, and no third party yet.
    static let system = ContributionRegistry(system: SystemPlugins.all)
}
