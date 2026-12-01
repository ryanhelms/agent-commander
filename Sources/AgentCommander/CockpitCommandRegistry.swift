import Foundation

/// Identifies a command to resolve when the current window handles a recorded key press.
enum CockpitCommand: Hashable, Sendable {
    /// The zero-based slot on the mode rail.
    case mode(Int)
    case contribution(plugin: String, id: String)
}

/// The current window supplies these closures when it dispatches the command.
@MainActor
struct CockpitCommandAction {
    let isEnabled: () -> Bool
    let perform: () -> Void
}
