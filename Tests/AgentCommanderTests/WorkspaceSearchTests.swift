import Testing
@testable import AgentCommander

@MainActor @Suite struct WorkspaceSearchTests {
    typealias Points = PluginSurfacePointsTests

    private enum Event: Equatable {
        case command(ContributionHost.Page, String, ContractJSON?)
        case dismiss
        case open(String)
    }

    @MainActor private final class Trace {
        var events: [Event] = []
        func record(_ event: Event) { events.append(event) }
    }

    private enum FixtureFailure: Error { case offline }

    private static let answer: ContractJSON = .object(["results": .array([
        .object(["id": .string("RELAY-12"), "title": .string("RELAY-12"),
                 "detail": .string("Retry budget is off by one"), "item": .string("RELAY-12")]),
        .object(["id": .string("RELAY-12"), "title": .string("Duplicate")]),
        .object(["title": .string("Missing ID")]),
    ])])

    private static func jiraProvider() throws -> ContributedSearchProvider {
        try #require(ContributedSearchProvider.list(in: Points.registry()).first)
    }

    @Test func typingAndBlankSubmitSendNothingThenOneSubmitUsesTheSelectedProvidersRoute() async throws {
        let provider = try Self.jiraProvider()
        let other = ContributedSearchProvider(id: "acme.jira.other", plugin: provider.plugin, pluginName: provider.pluginName,
                                              title: "Other issues", page: provider.page, command: "search_other",
                                              handler: provider.handler)
        let trace = Trace()
        let answer = Self.answer
        let host = ContributionHost(fixture: [:], answer: { page, command, args in
            await trace.record(.command(page, command, args))
            return answer
        }, open: { trace.record(.open($0)) })
        let session = WorkspaceSearchSession()
        session.updateProviders([other, provider])
        session.select(provider)
        session.query = " \t\n "
        #expect(!session.canSearch)
        session.search(using: host)
        #expect(session.searchTask == nil)

        session.query = "  " + String(repeating: "x", count: ContributedLimits.query + 1) + "  "
        #expect(session.canSearch && session.results.isEmpty && trace.events.isEmpty)
        session.search(using: host)
        let search = try #require(session.searchTask)
        session.search(using: host)
        await search.value

        let query = String(repeating: "x", count: ContributedLimits.query - 1) + "…"
        #expect(trace.events == [.command(Points.board, "search", .object(["query": .string(query)]))])
        #expect(session.results.map(\.id) == ["RELAY-12"])
        let result = try #require(session.results.first)
        await session.open(result, from: other, using: host) { trace.record(.dismiss) }
        #expect(trace.events.count == 1)
        await session.open(result, from: provider, using: host) { trace.record(.dismiss) }
        #expect(trace.events.dropFirst().elementsEqual([
            .dismiss, .open("acme.jira.board"), .command(Points.board, "open_issue", .object(["item": .string("RELAY-12")]))
        ]))
    }

    @Test func providerRefreshKeepsTheSelectionAndFallsBackInRegistryOrder() throws {
        let provider = try Self.jiraProvider()
        let other = ContributedSearchProvider(id: "acme.jira.other", plugin: provider.plugin, pluginName: provider.pluginName,
                                              title: "Other issues", page: provider.page, command: "search_other",
                                              handler: provider.handler)
        let session = WorkspaceSearchSession(provider: provider, query: "retry",
                                             results: ContributedSearchResult.read(Self.answer))
        session.updateProviders([other, provider])
        #expect(session.provider == provider && session.results.count == 1)
        session.updateProviders([other])
        #expect(session.provider == other && session.results.isEmpty && session.query == "retry")
        session.updateProviders([provider, other])
        #expect(session.provider == other)
        session.updateProviders([])
        #expect(session.provider == nil && !session.canSearch)
        session.updateProviders([provider, other])
        #expect(session.provider == provider && session.canSearch)
    }

    @Test func emptyAndOfflineAnswersHaveDistinctStatesAndTypingClearsThem() async throws {
        let host = ContributionHost(fixture: [:]) { _, _, args in
            if args == .object(["query": .string("offline")]) { throw FixtureFailure.offline }
            return .object(["results": .array([])])
        }
        let session = WorkspaceSearchSession(provider: try Self.jiraProvider(), query: "no match")
        session.search(using: host)
        await session.searchTask?.value
        #expect(session.results.isEmpty && session.notice == .empty)
        session.query = "offline"
        #expect(session.notice == nil && session.canSearch)
        session.search(using: host)
        await session.searchTask?.value
        #expect(session.results.isEmpty && session.notice == .failed(.failed("The plugin didn’t answer. Try again.")))
    }

    @Test func withdrawingAProviderDropsItsInFlightAnswer() async throws {
        let (starts, started) = AsyncStream<Void>.makeStream()
        let reply = Reply()
        let host = ContributionHost(fixture: [:]) { _, _, _ in await reply.wait(then: started) }
        let session = WorkspaceSearchSession(provider: try Self.jiraProvider(), query: "retry")
        session.search(using: host)
        let search = try #require(session.searchTask)
        var start = starts.makeAsyncIterator()
        _ = await start.next()
        session.updateProviders([])
        reply.resume(with: Self.answer)
        await search.value
        #expect(session.provider == nil && session.results.isEmpty && session.notice == nil && session.searchTask == nil)
    }

    @MainActor private final class Reply {
        private var pending: CheckedContinuation<ContractJSON, Never>?

        func wait(then started: AsyncStream<Void>.Continuation) async -> ContractJSON {
            await withCheckedContinuation {
                pending = $0
                started.yield(())
            }
        }

        func resume(with answer: ContractJSON) {
            pending?.resume(returning: answer)
            pending = nil
        }
    }
}
