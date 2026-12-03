/// One system plugin's state for the lifetime of a cockpit window.
@MainActor
protocol WindowSession: AnyObject {}

@MainActor
final class WindowSessions {
    private var entries: [String: any WindowSession] = [:]

    func install(_ session: any WindowSession, for plugin: String) {
        guard entries[plugin] == nil else { return }
        entries[plugin] = session
    }

    func session<Value: WindowSession>(_ type: Value.Type, for plugin: String) -> Value? {
        entries[plugin] as? Value
    }
}

/// Values contributed to navigation for the current window.
struct ShellNavigationState {
    var isOnline: Bool
    var requestedPlace: String?
    private var inputs: [String: Any] = [:]

    init(isOnline: Bool = true) {
        self.isOnline = isOnline
    }

    subscript<Value>(_ plugin: String, as type: Value.Type) -> Value? {
        get { inputs[plugin] as? Value }
        set { inputs[plugin] = newValue }
    }
}
