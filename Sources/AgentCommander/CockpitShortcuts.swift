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
// A command is a value, as `CommanderOpenRequest` is: it names what is asked and reads nothing
// (`CockpitCommand`, CockpitCommandRegistry.swift). The kernel knows only the mode keys. Every
// other command names its plugin and its own ID, and the plugin's file declares it, its default
// key, and what it does in a window (`commandActions(in:)`). The window looks a pressed command
// up in that table, so its key handling names no feature.
//
// Why a command is recorded and not run in the button: a shortcut's button keeps the action it
// was first given. The mode buttons used to capture the navigation as it stood when the window
// opened, so ⌥⌘1 always saw "already in Agents" and did nothing, and ⌥⌘4 went to the Teams place
// of an empty network, which no longer existed once workspaces had loaded, so the window fell
// back to Runs. A recorded command reads nothing until the page handles it.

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

    /// The modes on the rail, in order. ⌥⌘1 to ⌥⌘8.
    static let modes: [CockpitShortcut] = all.filter { $0.modeSlot != nil }
    static let modeTitles = modes.map(\.title)
    /// The commands that are not a mode's key.
    static let actions: [CockpitShortcut] = all.filter { $0.modeSlot == nil }

    /// The shortcut the registry holds for a command a system plugin registers. The plugin that
    /// names the command owns its title and key, and names the shortcut here from its own file.
    static func registered(_ command: CockpitCommand) -> CockpitShortcut {
        guard let shortcut = all.first(where: { $0.command == command }) else {
            preconditionFailure("No system plugin registers \(command)")
        }
        return shortcut
    }

    /// The toolbar's Search workspace. It is the window's own, bound on its toolbar button.
    static let search = (key: Character("k"), modifiers: EventModifiers.command)
    static let searchChord = "\(search.modifiers.shellKeyCap)\(String(search.key).uppercased())"

    /// The key codes of the digit row's 1 to 8, for a layout whose digits need Shift.
    private static let digitKeyCodes: [UInt16: Int] = [18: 0, 19: 1, 20: 2, 21: 3, 23: 4, 22: 5, 26: 6, 28: 7]

    /// The mode a key press asks for: ⌥⌘ and a digit from 1 to 8, and no other modifier.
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
        let kept = admittedCommands.map(\.shortcut)
        return kept.filter { $0.modeSlot != nil }.sorted { ($0.modeSlot ?? 0) < ($1.modeSlot ?? 0) }
            + kept.filter { $0.modeSlot == nil }
    }

    /// The claims that won, in registration order, each with the place of the plugin that made
    /// it. This is the one decision on who holds a command: its key and its action both follow it.
    private var admittedCommands: [(plugin: Int, shortcut: CockpitShortcut)] {
        var commands = Set<CockpitCommand>(), chords = Set(Self.windowChords)
        var admitted: [(plugin: Int, shortcut: CockpitShortcut)] = []
        for (plugin, entry) in systemPlugins.enumerated() {
            for shortcut in entry.commands where !commands.contains(shortcut.command) && !chords.contains(shortcut.chord) {
                commands.insert(shortcut.command)
                chords.insert(shortcut.chord)
                admitted.append((plugin, shortcut))
            }
        }
        return admitted
    }

    /// Chords asked for more than once, counting the window's own. Empty when no command was left
    /// out for its key.
    var commandCollisions: [String] {
        let chords = contributedCommands.map(\.chord) + Self.windowChords
        return Dictionary(grouping: chords, by: { $0 }).filter { $0.value.count > 1 }.keys.sorted()
    }

    /// What each command in force does in `window`, and whether the window binds its key. Built
    /// when it is read, so every closure sees the window as it is then. The action comes from the
    /// plugin whose claim won the command, the same one whose key is bound. A plugin whose claim
    /// was left out supplies nothing for that command, and neither does one that never named it.
    @MainActor func commandActions(in window: CockpitScreen) -> [CockpitCommand: CockpitCommandAction] {
        var supplied: [Int: [CockpitCommand: CockpitCommandAction]] = [:]
        var actions: [CockpitCommand: CockpitCommandAction] = [:]
        for (plugin, shortcut) in admittedCommands where shortcut.modeSlot == nil {
            let own = supplied[plugin] ?? systemPlugins[plugin].commandActions(in: window)
            supplied[plugin] = own
            actions[shortcut.command] = own[shortcut.command]
        }
        return actions
    }
}

// MARK: The system plugins' commands
// A mode's key names its slot on the rail, which the mode's `order` fixes (ShellSystemPlugins.swift).
// A plugin that has moved to its own file holds its commands there, and so does a feature whose
// plugin value is still declared with the shell (NeedsYouCommands.swift).

extension NetworkSystemPlugin {
    var commands: [CockpitShortcut] { [.mode(1, name)] }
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
