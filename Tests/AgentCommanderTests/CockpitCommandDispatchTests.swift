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
