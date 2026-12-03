import SwiftUI

// ATOMIC LEVEL: Values (the Agents system plugin).
// What Agents and Projects contribute to the main window, in one place: the Agents mode with
// Runs, New run, Open folder… and the Projects group; the pages that draw them; and the
// commands with their default keys. The shell reaches all of it through the contribution
// registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).

/// What Agents reads to build its places: the run count, the Projects group and whether a folder
/// can be opened.
struct AgentsNavigationInput: Equatable {
    var runCount = 0
    /// The Projects group, one entry per place.
    var projects: [ProjectEntry] = []
    var canOpenFolder = false

    /// The run's membership takes precedence over the row for its directory.
    func selectedRunProjectPlace(runID: String?, path: String?) -> String? {
        let project = runID.flatMap { id in projects.first { $0.runIDs.contains(id) } }
            ?? path.flatMap { path in projects.first { $0.path == path } }
        return project.map { LiveShell.project($0.key) }
    }
}

/// The window's Agents session is the model's: the selected run, and the run or project link the
/// window is following (AgentsStore.swift).
extension AgentsWindowSession: WindowSession {}

extension WindowSessions {
    var agents: AgentsWindowSession? { session(AgentsWindowSession.self, for: AgentsSystemPlugin.pluginID) }
}

extension EnvironmentValues {
    @Entry var agentsWindowSession: AgentsWindowSession? = nil
    @Entry var projectRunReviewKey: String? = nil
}

struct AgentsSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.agents"
    /// The pages the window draws from its own state (CockpitPages): a project's overview, and
    /// the coordinator wall, the new-run form or the empty state.
    static let projectPage = "\(pluginID).project"
    static let wallPage = "\(pluginID).wall"
    let id = AgentsSystemPlugin.pluginID
    let name = "Agents"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let input = state[id, as: AgentsNavigationInput.self] ?? AgentsNavigationInput()
        let group = SystemPlugins.workspaceGroup
        var places = [
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.wall, title: "Runs", mark: .symbol("rectangle.split.2x1"),
                                                               count: input.runCount, countNoun: "runs"), group: group, order: 20),
            // A run can't start while the local service is offline, so the row is off like ⌘N.
            NavigationContribution.Place(place: CommanderPlace(id: LiveShell.newRun, title: "New run", mark: .symbol("plus"),
                                                               isDisabled: !state.isOnline), group: group, order: 30)
        ]
        if input.canOpenFolder {
            // A folder can't be recorded while the service is offline either.
            places.append(NavigationContribution.Place(
                place: CommanderPlace(id: LiveShell.openFolder, title: "Open folder…", mark: .symbol("folder.badge.plus"),
                                      isDisabled: !state.isOnline), group: group, order: 40))
        }
        places += input.projects.map { entry in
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

    /// Claims the last run or project URL in this batch. Other URLs stay with their own handlers.
    @MainActor @discardableResult
    static func openWindowLinks(_ urls: [URL], in router: CommanderWindowRouter) -> Bool {
        guard let url = urls.last(where: { CommanderLink($0) != nil }) else { return false }
        router.open(windowLink: url)
        return true
    }

    /// Follows a run or project link: shows the run's wall or the project's overview, by exact ID,
    /// on the service the app is using. It only navigates: nothing is started, stopped or sent,
    /// and the service in use is never changed for a link. A target the service doesn't list yet
    /// (a run just started from Terminal, whose stream hasn't arrived) is waited for, bounded;
    /// one that never shows leaves the window where it is and says so. A newer link takes over.
    /// The lookup is the window's Agents session's one task, so it ends when the window leaves the
    /// router and never outlives the window.
    @MainActor static func followWindowLink(_ url: URL, in ui: CockpitPresentationState, model: CommanderWindowServices) {
        guard let link = CommanderLink(url) else { return }
        model.agentsSession.follow(link) { [weak model] result in
            guard let model else { return }
            switch result {
            case .missing(let link, let serviceName):
                model.notice = "Couldn’t open the link. \(link.subject) isn’t on \(serviceName)."
            case .found(.run(let id)):
                ui.showRun(id, current: model.selectedID, selectRun: { model.select($0) })
            case .found(.project(let id)):
                ui.showProject(id)
            }
        }
    }

    // MARK: Pages

    /// A project's row is selected on its overview and on the wall of one of its runs, so the
    /// overview is asked first and the wall draws when the window shows no overview.
    var pages: [PageContribution] {
        [PageContribution(Self.projectPage, draws: { LiveShell.projectKey(of: $0) != nil }) { context in
            guard let key = LiveShell.projectKey(of: context.place), let page = context.cockpit.page(Self.projectPage) else { return nil }
            return AnyView(page.environment(\.agentsWindowSession, context.shell.sessions.agents)
                .environment(\.projectRunReviewKey, key))
        }, PageContribution(Self.wallPage, draws: { LiveShell.showsWall($0) }) { context in
            // The wall of the run the window files, composed here. With no run filed the window
            // still draws the place itself: the new-run form or the empty state.
            if let run = context.cockpit.run { return AnyView(AgentsWall(window: run)) }
            return context.cockpit.page(Self.wallPage)
        }]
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
