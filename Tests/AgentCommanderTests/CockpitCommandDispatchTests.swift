import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite struct CockpitCommandDispatchTests {
    @MainActor private final class DispatchLog {
        var plugins: [String] = []
    }

    private struct Plugin: CommanderSystemPlugin {
        let id: String
        let name = "Test plugin"
        let commands: [CockpitShortcut]
        let handledCommands: [CockpitCommand]
        let log: DispatchLog

        @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction] {
            Dictionary(uniqueKeysWithValues: handledCommands.map { command in
                (command, CockpitCommandAction(isEnabled: { true }, perform: { log.plugins.append(id) }))
            })
        }
    }

    private static func window() -> CockpitScreen {
        let store = PreviewStore(scenario: .coordinatorWall)
        return CockpitScreen(content: DesignFixture.content(for: store), ui: store.ui,
                             actions: DesignFixture.actions(for: store))
    }

    @Test func dispatchUsesThePluginWhoseShortcutWon() throws {
        let command = CockpitCommand.contribution(plugin: "commander.test-winner", id: "open")
        let rejected = CockpitShortcut(command, "Conflicts with Search", "k", .command)
        let accepted = CockpitShortcut(command, "Open", "r", .command)
        let log = DispatchLog()
        let registry = ContributionRegistry(system: [
            Plugin(id: "commander.test-rejected", commands: [rejected], handledCommands: [command], log: log),
            Plugin(id: "commander.test-winner", commands: [accepted], handledCommands: [command], log: log)
        ])

        #expect(registry.commands == [accepted])
        let action = try #require(registry.commandActions(in: Self.window())[command])
        #expect(action.isEnabled())
        action.perform()
        #expect(log.plugins == ["commander.test-winner"])
    }

    /// The way back from a plugin place a contributed control opened (#341), through the command
    /// the Agents plugin really registers on ⌘[ and the window it acts on.
    @Test func theRegisteredReturnToWallKeyLeavesAContributedPlaceForItsRunsWall() throws {
        let store = PreviewStore(scenario: .coordinatorWall)
        let content = DesignFixture.content(for: store)
        let ui = store.ui
        let window = CockpitScreen(content: content, ui: ui, actions: DesignFixture.actions(for: store))
        let run = try #require(content.selected)
        let place = "acme.jira.board"

        let shortcut = CockpitShortcuts.returnToWall
        #expect(shortcut.key == "[")
        #expect(shortcut.modifiers == .command)
        #expect(CockpitShortcuts.actions.contains(shortcut))
        let action = try #require(ContributionRegistry.system.commandActions(in: window)[.returnToWall])
        #expect(action.isEnabled())

        // An ordinary visit to the place: there is no way back, and the key leaves it where it is.
        let wall = SystemPlugins.wallNavigation(for: ui)
        ui.shellPlace = place
        #expect(SystemPlugins.contributedWayBack(in: ui) == nil)
        action.perform()
        #expect(ui.shellPlace == place)
        #expect(wall.contributionReturn == nil)

        // A wall tile's press: the key shows the wall and sets the one return to that tile.
        let tile = WallContributionFocus.tile("acme.jira.x")
        wall.leavesWall(from: tile, runID: run.id, to: place)
        #expect(SystemPlugins.contributedWayBack(in: ui) == run.id)
        action.perform()
        #expect(ui.shellPlace == LiveShell.wall)
        #expect(SystemPlugins.contributedWayBack(in: ui) == nil)
        #expect(wall.takeContributionReturn(runID: run.id)?.key == tile)
        #expect(ui.contributedRowReturn == nil)

        // A PiP row's press, with a remote worker zoomed: the request and its draft stay, the key
        // shows the wall with the zoom as it was, and the return names that request's row.
        ui.activeRequestID = "Q-018"
        ui.drafts["Q-018"] = "Wait for the merge checks"
        ui.zoomedRemoteWorkerID = "remote-1"
        SystemPlugins.pipRowWay(for: "Q-018", runID: run.id, in: ui).leave("acme.jira.row", place)
        ui.shellPlace = place
        #expect(SystemPlugins.contributedWayBack(in: ui) == run.id)
        #expect(ui.contributedRowReturn == nil)
        action.perform()
        #expect(ui.shellPlace == LiveShell.wall)
        #expect(ui.zoomedRemoteWorkerID == "remote-1")
        #expect(ui.activeRequestID == "Q-018")
        #expect(ui.drafts["Q-018"] == "Wait for the merge checks")
        #expect(ui.contributedRowReturn?.request == "Q-018")
        #expect(ui.contributedRowReturn?.row == "acme.jira.row")
        // The window's own keyboard goes to the coordinator: a return with no control.
        let back = try #require(wall.takeContributionReturn(runID: run.id))
        #expect(back.key == nil)
    }

    @Test func aCommandWithoutAnActionDoesNotBorrowAnotherPluginsHandler() {
        let command = CockpitCommand.contribution(plugin: "commander.test-owner", id: "open")
        let shortcut = CockpitShortcut(command, "Open", "r", .command)
        let log = DispatchLog()
        let registry = ContributionRegistry(system: [
            Plugin(id: "commander.test-other", commands: [], handledCommands: [command], log: log),
            Plugin(id: "commander.test-owner", commands: [shortcut], handledCommands: [], log: log)
        ])

        #expect(registry.commands == [shortcut])
        #expect(registry.commandActions(in: Self.window())[command] == nil)
    }
}
