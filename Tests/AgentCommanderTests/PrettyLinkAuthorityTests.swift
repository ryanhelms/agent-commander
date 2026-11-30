import Foundation
import Testing
@testable import AgentCommander

// A friend's worker watched over the network renders in Pretty (#237), and its links keep the
// remote authority boundary: a web link opens in the browser, and a file or custom-scheme link
// never touches this Mac's files or deep-links Commander. A local console keeps its own links.
// Only decisions are checked: no link is opened and no file is read.

@MainActor struct PrettyLinkAuthorityTests {
    private let web = [URL(string: "https://example.com/pr/241")!, URL(string: "HTTP://example.com")!]
    private let file = URL(fileURLWithPath: "/Users/someone/project/main.go")
    private let deepLink = URL(string: "\(CommanderLinkCodec.scheme)://wall/request?id=r-1")!
    private let other = [URL(string: "x-apple.systempreferences:com.apple.preference.security")!,
                         URL(string: "mailto:someone@example.com")!,
                         URL(string: "ssh://host/path")!]

    @Test func aRemoteConsoleOpensOnlyWebLinks() {
        for url in web { #expect(PrettyContent.linkDecision(for: url, authority: .remote) == .browser) }
        #expect(PrettyContent.linkDecision(for: file, authority: .remote) == .ignore)
        #expect(PrettyContent.linkDecision(for: deepLink, authority: .remote) == .ignore)
        for url in other { #expect(PrettyContent.linkDecision(for: url, authority: .remote) == .ignore) }
    }

    @Test func aLocalConsoleKeepsItsLinks() {
        for url in web { #expect(PrettyContent.linkDecision(for: url, authority: .local) == .browser) }
        #expect(PrettyContent.linkDecision(for: file, authority: .local) == .revealInFinder)
        #expect(PrettyContent.linkDecision(for: deepLink, authority: .local) == .ignore)
        for url in other { #expect(PrettyContent.linkDecision(for: url, authority: .local) == .ignore) }
    }

    @Test func theWatchConsoleIsRemoteAndOthersAreLocal() {
        let watch = WallSample.watch(now: NetworkSample.now)
        #expect(MultiplayerTraceConsole(watch: watch, name: "Mira").console.linkAuthority == .remote)
        let local = PrettyConsoleView(consoleID: "w-1", entries: [], rawOutput: "", density: .compact)
        #expect(local.linkAuthority == .local)
        #expect(ConsoleScrollback(consoleID: "w-1", entries: [], density: .compact).pretty.linkAuthority == .local)
    }
}
