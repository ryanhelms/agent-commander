import Foundation

/// Shared local state and fixture isolation for the app and its helpers.
enum ShellStateLocation {
    static let homeVariable = "AGENT_COMMANDER_HOME"
    /// The existing debug review-panel switch also isolates the app's state.
    static let reviewPanelVariable = "AGENT_COMMANDER_NETWORK_PANEL"

    /// Release builds use live state even when review flags are set.
    static var buildAllowsFixture: Bool {
        #if DEBUG
        return true
        #else
        return false
        #endif
    }

    static var liveHome: URL {
        FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Application Support/Agent Commander")
    }

    /// An isolated home is absolute and lies outside the live directory, without containing it.
    static func hasOwnHome(environment: [String: String], liveHome: URL = liveHome) -> Bool {
        guard let raw = environment[homeVariable], raw.hasPrefix("/") else { return false }
        let home = URL(filePath: raw, directoryHint: .isDirectory).standardizedFileURL.resolvingSymlinksInPath().pathComponents
        let live = liveHome.standardizedFileURL.resolvingSymlinksInPath().pathComponents
        return !home.starts(with: live) && !live.starts(with: home)
    }

    static func isFixtureMode(environment: [String: String], debugBuild: Bool = buildAllowsFixture,
                              liveHome: URL = liveHome) -> Bool {
        debugBuild && (environment[reviewPanelVariable] == "1" || hasOwnHome(environment: environment, liveHome: liveHome))
    }
}
