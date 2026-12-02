import Testing
@testable import AgentCommander

@MainActor @Suite struct WindowSessionsTests {
    private final class Session: WindowSession {
        var selection: String?
    }

    @Test func aPluginKeepsItsOwnSessionInEachWindow() {
        let plugin = "commander.test"
        let first = WindowSessions()
        let second = WindowSessions()
        let firstSession = Session()
        let secondSession = Session()

        first.install(firstSession, for: plugin)
        #expect(second.session(Session.self, for: plugin) == nil)

        second.install(secondSession, for: plugin)
        first.install(Session(), for: plugin)
        firstSession.selection = "first"

        #expect(first.session(Session.self, for: plugin) === firstSession)
        #expect(first.session(Session.self, for: plugin)?.selection == "first")
        #expect(second.session(Session.self, for: plugin) === secondSession)
        #expect(second.session(Session.self, for: plugin)?.selection == nil)
    }
}
