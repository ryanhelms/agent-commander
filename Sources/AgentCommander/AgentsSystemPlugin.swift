import SwiftUI

// ATOMIC LEVEL: Values (the Agents system plugin).
// What Agents and Projects contribute to the main window, in one place: the Agents mode with
// Runs, New run, Open folder… and the Projects group; the pages that draw them; and the
// commands with their default keys. The shell reaches all of it through the contribution
// registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

struct AgentsSystemPlugin: CommanderSystemPlugin {
    let id = "commander.agents"
    let name = "Agents"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let group = SystemPlugins.workspaceGroup
        var places = [
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.wall, title: "Runs", mark: .symbol("rectangle.split.2x1"),
                                                               count: state.runCount, countNoun: "runs"), group: group, order: 20),
            // A run can't start while the local service is offline, so the row is off like ⌘N.
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.newRun, title: "New run", mark: .symbol("plus"),
                                                               isDisabled: !state.isOnline), group: group, order: 30)
        ]
        if state.canOpenFolder {
            // A folder can't be recorded while the service is offline either.
            places.append(NavigationContribution.Place(
                place: CommanderPlace(id: LiveShell.openFolder, title: "Open folder…", mark: .symbol("folder.badge.plus"),
                                      isDisabled: !state.isOnline), group: group, order: 40))
        }
        places += state.projects.map { entry in
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.project(entry.key), title: entry.name,
                                                               mark: .letter(String(entry.name.prefix(1)).uppercased()), canShare: true),
                                         group: "projects")
        }
        return NavigationContribution(
            modes: [.init(id: "agents", title: "Agents", symbol: "terminal", order: 100)],
            groups: [.init(id: group, title: "Workspace", mode: "agents", order: 10),
                     .init(id: "projects", title: "Projects", mode: "agents", order: 20)],
            places: places)
    }

    // MARK: Pages

    /// A project's row is selected on its overview and on the wall of one of its runs, so the
    /// overview is asked first and the wall draws when the window shows no overview.
    var pages: [PageContribution] {
        [PageContribution("\(id).project", draws: { LiveShell.projectKey(of: $0) != nil }) { $0.cockpit.project() },
         PageContribution("\(id).wall", draws: { LiveShell.showsWall($0) }) { $0.cockpit.wall() }]
    }

    // MARK: Commands

    static let focusCoordinator = CockpitShortcut(.focusCoordinator, "Focus coordinator", "1", .command)
    static let zoomWorker = CockpitShortcut(.zoomWorker, "Zoom worker", "]", .command)
    static let returnToWall = CockpitShortcut(.returnToWall, "Return to wall", "[", .command)
    static let newRun = CockpitShortcut(.newRun, "New run", "n", .command)

    var commands: [CockpitShortcut] {
        [.mode(0, name), Self.focusCoordinator, Self.zoomWorker, Self.returnToWall, Self.newRun]
    }

    /// What the Agents commands do in a window. Each handler checks the run, the wall and the
    /// keyboard's place itself, so a key that has nothing to act on does nothing.
    @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction] {
        [.focusCoordinator: CockpitCommandAction(isEnabled: { true }, perform: { window.focusCoordinator() }),
         .zoomWorker: CockpitCommandAction(isEnabled: { true }, perform: { window.zoomFocused() }),
         .returnToWall: CockpitCommandAction(isEnabled: { true }, perform: { window.returnToWall() }),
         // The shell's New run row has no key of its own, so the window binds ⌘N for it. No run
         // can start while the service is offline; `show` leaves the window where it is.
         .newRun: CockpitCommandAction(isEnabled: { window.shell != nil }, perform: { window.show(place: LiveShell.newRun) })]
    }
}

/// The Agents commands, named by the plugin and each command's own ID.
extension CockpitCommand {
    static let focusCoordinator = agents("focus-coordinator")
    static let zoomWorker = agents("zoom-worker")
    static let returnToWall = agents("return-to-wall")
    static let newRun = agents("new-run")

    private static func agents(_ id: String) -> CockpitCommand { .contribution(plugin: "commander.agents", id: id) }
}

/// The Agents keys as the registry holds them.
extension CockpitShortcuts {
    static let focusCoordinator = registered(.focusCoordinator)
    static let zoomWorker = registered(.zoomWorker)
    static let returnToWall = registered(.returnToWall)
    static let newRun = registered(.newRun)
}
