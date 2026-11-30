import AppKit
import SwiftUI

// ATOMIC LEVEL: Values (the main window's keyboard shortcuts).
// Every shortcut the cockpit window binds, in one table, so no two can meet on one key. The
// table comes from the contribution registry: each system plugin names its commands and their
// default keys (at the foot of this file), and the registry leaves out a later command whose
// command or key is already taken. The hidden buttons that carry them only record which command
// was pressed (`CockpitPresentationState.press`). The page then runs the command from its
// current state.
//
// A command is a value, as `CommanderOpenRequest` is: it names what is asked and reads nothing.
// A third-party command joins as one more case that names its plugin and command; the registry's
// rule for a taken key already covers it.
//
// Why a command is recorded and not run in the button: a shortcut's button keeps the action it
// was first given. The mode buttons used to capture the navigation as it stood when the window
// opened, so ⌥⌘1 always saw "already in Agents" and did nothing, and ⌥⌘4 went to the Teams place
// of an empty network, which no longer existed once workspaces had loaded, so the window fell
// back to Runs. A recorded command reads nothing until the page handles it.

/// Something a key can ask the cockpit window to do.
enum CockpitCommand: Hashable, Sendable {
    /// The mode at this place on the rail, counting from zero: Agents, Network, People, Teams,
    /// Harnesses, Plugins, Settings.
    case mode(Int)
    case focusCoordinator, zoomWorker, returnToWall, nextRequest, newRun
}

/// One key of the cockpit window.
struct CockpitShortcut: Identifiable, Hashable, Sendable {
    let command: CockpitCommand
    let title: String
    let key: Character
    /// The modifier keys, as `EventModifiers` raw values so the table is hashable.
    let modifierBits: Int

    var id: CockpitCommand { command }
    var modifiers: EventModifiers { EventModifiers(rawValue: modifierBits) }

    /// What tells two shortcuts apart for the system: the key and its exact modifiers.
    var chord: String { "\(modifiers.shellKeyCap)\(String(key).uppercased())" }

    /// The digit or letter itself on every keyboard layout, so ⌥ is never read as another key.
    var shortcut: KeyboardShortcut {
        KeyboardShortcut(KeyEquivalent(key), modifiers: modifiers, localization: .custom)
    }

    init(_ command: CockpitCommand, _ title: String, _ key: Character, _ modifiers: EventModifiers) {
        self.command = command
        self.title = title
        self.key = key
        modifierBits = modifiers.rawValue
    }

    /// The key of the mode at `slot` on the rail, counting from zero: ⌥⌘ and the cell's number.
    static func mode(_ slot: Int, _ title: String) -> CockpitShortcut {
        CockpitShortcut(.mode(slot), title, Character("\(slot + 1)"), LiveShell.modeModifiers)
    }

    /// The rail slot of a mode's key. Nil for any other command.
    var modeSlot: Int? {
        if case .mode(let slot) = command { slot } else { nil }
    }
}

enum CockpitShortcuts {
    /// Every shortcut the cockpit's hidden buttons bind: the commands the system plugins
    /// register, the modes first.
    static let all: [CockpitShortcut] = ContributionRegistry.system.commands

    /// The modes on the rail, in order. ⌥⌘1 to ⌥⌘7.
    static let modes: [CockpitShortcut] = all.filter { $0.modeSlot != nil }
    static let modeTitles = modes.map(\.title)
    /// The commands that are not a mode's key.
    static let actions: [CockpitShortcut] = all.filter { $0.modeSlot == nil }

    static let focusCoordinator = AgentsSystemPlugin.focusCoordinator
    static let zoomWorker = AgentsSystemPlugin.zoomWorker
    static let returnToWall = AgentsSystemPlugin.returnToWall
    static let nextRequest = NeedsYouSystemPlugin.nextRequest
    static let newRun = AgentsSystemPlugin.newRun
    /// The toolbar's Search workspace. It is the window's own, bound on its toolbar button.
    static let search = (key: Character("k"), modifiers: EventModifiers.command)
    static let searchChord = "\(search.modifiers.shellKeyCap)\(String(search.key).uppercased())"

    /// The key codes of the digit row's 1 to 7, for a layout whose digits need Shift.
    private static let digitKeyCodes: [UInt16: Int] = [18: 0, 19: 1, 20: 2, 21: 3, 23: 4, 22: 5, 26: 6]

    /// The mode a key press asks for: ⌥⌘ and a digit from 1 to 7, and no other modifier.
    /// `characters` is the key without its modifiers; the key code decides where that isn't a digit.
    static func modeCommand(characters: String?, keyCode: UInt16, modifiers: NSEvent.ModifierFlags) -> CockpitCommand? {
        guard modifiers.intersection([.command, .option, .control, .shift]) == [.command, .option] else { return nil }
        if let digit = characters.flatMap({ Int($0) }), (1...modes.count).contains(digit) { return .mode(digit - 1) }
        return digitKeyCodes[keyCode].map { .mode($0) }
    }

    /// Chords the system plugins ask for more than once, or that the window holds itself. Empty
    /// when the table is sound.
    static var collisions: [String] { ContributionRegistry.system.commandCollisions }
}

extension ContributionRegistry {
    /// The chords the window binds itself. No command can take one.
    static let windowChords = [CockpitShortcuts.searchChord]

    /// Every command a system plugin asks for, in registration order, before any is left out.
    var contributedCommands: [CockpitShortcut] { systemPlugins.flatMap(\.commands) }

    /// The commands in force: the modes by rail slot, then the rest in registration order. A
    /// command or a chord is taken once; a later claim on either is left out.
    var commands: [CockpitShortcut] {
        var commands = Set<CockpitCommand>(), chords = Set(Self.windowChords)
        let kept = contributedCommands.filter { entry in
            guard !commands.contains(entry.command), !chords.contains(entry.chord) else { return false }
            commands.insert(entry.command)
            chords.insert(entry.chord)
            return true
        }
        return kept.filter { $0.modeSlot != nil }.sorted { ($0.modeSlot ?? 0) < ($1.modeSlot ?? 0) }
            + kept.filter { $0.modeSlot == nil }
    }

    /// Chords asked for more than once, counting the window's own. Empty when no command was left
    /// out for its key.
    var commandCollisions: [String] {
        let chords = contributedCommands.map(\.chord) + Self.windowChords
        return Dictionary(grouping: chords, by: { $0 }).filter { $0.value.count > 1 }.keys.sorted()
    }
}

// MARK: The system plugins' commands
// A mode's key names its slot on the rail, which the mode's `order` fixes (ShellSystemPlugins.swift).

extension AgentsSystemPlugin {
    static let focusCoordinator = CockpitShortcut(.focusCoordinator, "Focus coordinator", "1", .command)
    static let zoomWorker = CockpitShortcut(.zoomWorker, "Zoom worker", "]", .command)
    static let returnToWall = CockpitShortcut(.returnToWall, "Return to wall", "[", .command)
    static let newRun = CockpitShortcut(.newRun, "New run", "n", .command)

    var commands: [CockpitShortcut] {
        [.mode(0, name), Self.focusCoordinator, Self.zoomWorker, Self.returnToWall, Self.newRun]
    }
}

extension NeedsYouSystemPlugin {
    static let nextRequest = CockpitShortcut(.nextRequest, "Next request", "a", [.command, .shift])

    var commands: [CockpitShortcut] { [Self.nextRequest] }
}

extension NetworkSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(1, name)] }
}

extension PeopleSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(2, name)] }
}

extension TeamsSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(3, name)] }
}

extension HarnessesSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(4, name)] }
}

extension PluginsSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(5, name)] }
}

extension SettingsSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(6, name)] }
}

/// Hears the mode keys for the window it sits in, before the window looks for a key equivalent.
/// The hidden buttons bind the same keys, but ⌥⌘3 stopped reaching its button in a running window
/// while the others still did (design/demos/main-window-4/verify/REPORT.md). The monitor takes
/// the press first, so each mode key acts the same way whatever else in the window wants the chord.
struct CockpitModeKeys: NSViewRepresentable {
    let press: (CockpitCommand) -> Void

    final class Listener: NSView {
        var press: (CockpitCommand) -> Void = { _ in }
        private var monitor: Any?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if window == nil {
                remove()
            } else if monitor == nil {
                monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown]) { [weak self] event in
                    guard let self else { return event }
                    // Local monitors run on the main thread. Only a Bool crosses the isolation boundary.
                    nonisolated(unsafe) let key = event
                    return MainActor.assumeIsolated { self.take(key) } ? nil : event
                }
            }
        }

        /// True when the press was a mode key for this window, and was taken.
        private func take(_ event: NSEvent) -> Bool {
            guard let window, event.window === window,
                  let command = CockpitShortcuts.modeCommand(characters: event.charactersIgnoringModifiers, keyCode: event.keyCode,
                                                             modifiers: event.modifierFlags) else { return false }
            press(command)
            return true
        }

        private func remove() {
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
        }
    }

    func makeNSView(context: Context) -> Listener {
        let view = Listener()
        view.press = press
        return view
    }

    func updateNSView(_ view: Listener, context: Context) { view.press = press }
}
