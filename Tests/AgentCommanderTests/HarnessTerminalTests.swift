import Testing
@testable import AgentCommander

@Suite struct HarnessTerminalTests {
    @Test func socketAliasReachesAgentctl() {
        let env = NativeTerminalLaunch.environment(from: ["AC_SOCKET": "/tmp/s.sock", "TMUX": "x"])
        #expect(env.contains("AGENT_COMMANDER_SOCKET=/tmp/s.sock"))
        #expect(!env.contains { $0.hasPrefix("TMUX=") })
    }
}
