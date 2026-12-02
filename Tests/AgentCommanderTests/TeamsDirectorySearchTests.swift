import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct TeamsDirectorySearchTests {
    private let studio = "studio", lab = "lab", resource = "shared-id"

    @Test func lateReadsCannotReplaceANewerQueryEvenWithTheSameSpelling() async throws {
        let state = TeamsPagesState()
        let reads = DirectorySearchHarness()
        let content = servers()

        state.drafts.query = "old query"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(1))

        state.drafts.query = "new query"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(2))
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(3))
        #expect(reads.requests[1] == reads.requests[2])

        reads.finish(2, .loaded(result("new query", name: "Latest response")))
        try #require(await eventually { state.search?.value?.resources.first?.name == "Latest response" })
        reads.finish(1, .loaded(result("new query", name: "Earlier response")))
        reads.finish(0, .loaded(result("old query", name: "Old query response")))
        try #require(await eventually { reads.finished.count == 3 })
        #expect(state.search?.value?.resources.first?.name == "Latest response")
        #expect(state.search?.request == TeamsSearchRequest(server: studio, viewer: "ryan", query: "new query"))
    }

    @Test func aServerChangeInvalidatesTheOldReadAndIdenticalResourceIDsStayScoped() async throws {
        let state = TeamsPagesState()
        let reads = DirectorySearchHarness()
        let content = servers()

        state.drafts.query = "agent"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(1))
        // The window router changes selection directly when opening another server.
        state.selection.searchServer = lab
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(2))
        reads.finish(1, .loaded(result("agent", name: "Lab agent")))
        try #require(await eventually { state.search?.value?.resources.first?.name == "Lab agent" })
        reads.finish(0, .loaded(result("agent", name: "Studio agent")))
        try #require(await eventually { reads.finished.count == 2 })
        #expect(state.shown(content).search?.visible?.request.server == lab)
        #expect(state.search?.value?.resources.first?.name == "Lab agent")

        send(.openHit(TeamsKey.make(resource, on: studio)), state, reads, content)
        #expect(state.selection.hit == nil)
        let labKey = TeamsKey.make(resource, on: lab)
        send(.openHit(labKey), state, reads, content)
        #expect(state.selection.hit == labKey)

        send(.requestAccess(resource: resource, server: studio), state, reads, content)
        send(.requestAccess(resource: resource, server: lab), state, reads, content)
        #expect(reads.requestedAccess == [labKey])

        // Leaving and reentering the server never restores another server's search.
        send(.chooseSearchServer(studio), state, reads, content)
        send(.chooseSearchServer(lab), state, reads, content)
        #expect(state.shown(content).search == nil && state.selection.hit == nil)
    }

    @Test func failureKeepsTheLastGoodResultsAndRetryUsesTheFailedRequest() async throws {
        let state = TeamsPagesState()
        let reads = DirectorySearchHarness()
        let content = servers()

        state.drafts.query = "  swift  "
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(1))
        reads.finish(0, .loaded(result("swift", name: "Swift worker")))
        try #require(await eventually { state.search?.value?.query == "swift" })

        state.drafts.query = "  rust  "
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(2))
        reads.finish(1, .failed("The relay timed out."))
        try #require(await eventually { state.search?.load.failure != nil })
        #expect(state.search?.request.query == "rust")
        #expect(state.search?.stale?.request.query == "swift")
        #expect(state.search?.visible?.found.resources.first?.name == "Swift worker")
        let figures = state.shown(content).readouts(for: TeamsPlace.directory)
        #expect(figures.map(\.label) == ["earlier resources", "earlier people", "earlier endorsed"])
        #expect(figures.map(\.value) == ["1", "0", "0"])
        #expect(state.failure == nil && state.notice == nil && state.results.running.isEmpty)

        state.drafts.query = "keep this draft"
        send(.retrySearch, state, reads, content)
        send(.retrySearch, state, reads, content)
        try #require(await reads.waitForRequestCount(3))
        #expect(reads.requests[2] == reads.requests[1])
        #expect(reads.requests.count == 3)
        #expect(state.drafts.query == "keep this draft")
        reads.finish(2, .loaded(result("rust", name: "Rust worker")))
        try #require(await eventually { state.search?.value?.query == "rust" })
        #expect(state.search?.stale == nil)
        #expect(state.search?.visible?.found.resources.first?.name == "Rust worker")
    }

    @Test func changedAccountCannotSeeOrRetryTheOldAccountsSearch() async throws {
        let state = TeamsPagesState()
        let reads = DirectorySearchHarness()
        let content = servers()
        state.drafts.query = "swift"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(1))
        reads.finish(0, .loaded(result("swift", name: "Original account worker")))
        try #require(await eventually { state.search?.value != nil })
        state.drafts.query = "retry"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(2))
        reads.finish(1, .failed("The relay timed out."))
        try #require(await eventually { state.search?.load.failure != nil })

        let changed = servers(viewer: "mira")
        #expect(state.shown(changed).search == nil)
        send(.retrySearch, state, reads, changed)
        #expect(state.search?.load.failure == "The relay timed out.")
        state.drafts.query = "swift"
        send(.search, state, reads, changed)
        try #require(await reads.waitForRequestCount(3))
        #expect(reads.requests[2].viewer == "mira")
        #expect(state.search?.previous == nil)
        reads.finish(2, .failed("Still offline."))
        try #require(await eventually { state.search?.load.failure == "Still offline." })
        #expect(state.shown(changed).search?.stale == nil)
    }

    @Test func aScopedEndorsementDoesNotReplaceTheSearchFailure() async throws {
        let state = TeamsPagesState()
        let reads = DirectorySearchHarness()
        let content = servers()
        state.drafts.query = "swift"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(1))
        reads.finish(0, .loaded(result("swift", name: "Swift worker")))
        try #require(await eventually { state.search?.value != nil })
        state.drafts.query = "rust"
        send(.search, state, reads, content)
        try #require(await reads.waitForRequestCount(2))
        reads.finish(1, .failed("The relay timed out."))
        try #require(await eventually { state.search?.load.failure != nil })

        send(.openHit(TeamsKey.make(resource, on: studio)), state, reads, content)
        state.drafts.skill = "Swift tests"
        send(.endorse(resource: resource, server: studio), state, reads, content)
        try #require(await eventually { state.search?.stale?.found.resources.first?.endorsements.isEmpty == false })
        #expect(state.search?.load.failure == "The relay timed out.")
        #expect(state.search?.stale?.found.resources.first?.endorsements == [
            MultiplayerEndorsement(handle: "ryan", skill: "Swift tests")
        ])
        #expect(state.drafts.skill.isEmpty)
    }

    @Test func reviewModeAndFocusReturnBelongToTheVisibleResource() throws {
        let preview = TeamsPreviewState(place: TeamsPlace.directory)
        let first = try #require(preview.state.selection.hit)
        let found = try #require(preview.state.search?.visible)
        let next = try #require(found.found.resources.first { TeamsKey.make($0.id, on: found.request.server) != first })
        let second = TeamsKey.make(next.id, on: found.request.server)
        func send(_ intent: TeamsIntent) { preview.pages(go: { _ in }).send(intent) }

        send(.showHit(.full, resource: first))
        preview.state.drafts.skill = "A draft skill"
        send(.openHit(first))
        #expect(preview.state.drafts.skill == "A draft skill")
        #expect(preview.state.selection.directoryReview.mode(for: first) == .full)
        send(.openHit(second))
        send(.showHit(.full, resource: first))
        #expect(preview.state.selection.directoryReview.mode(for: second) == .aside)
        send(.openHit(nil))
        let returned = try #require(preview.state.selection.directoryReview.returnTo)
        #expect(returned.id == second)
        #expect(preview.state.selection.hit == nil)

        send(.openHit(first))
        #expect(preview.state.selection.directoryReview.mode(for: first) == .full)
        preview.state.search = TeamsSearchState(request: found.request, load: .loading, previous: found)
        send(.showHit(.aside, resource: first))
        send(.openHit(nil))
        #expect(preview.state.selection.directoryReview.mode(for: first) == .full)
        #expect(preview.state.selection.directoryReview.returnTo == returned)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["TEAMS_DIRECTORY_RENDER_DIR"] != nil))
    func drawsTheRecoverableFailureOverEarlierResults() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["TEAMS_DIRECTORY_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = TeamsPreviewState(place: TeamsPlace.directory)
        let previous = try #require(preview.state.search?.lastGood)
        let failed = TeamsSearchRequest(server: previous.request.server, viewer: previous.request.viewer, query: "rust")
        preview.state.drafts.query = "new draft"
        preview.state.selection.hit = nil
        preview.state.search = TeamsSearchState(request: failed, load: .failed("The relay timed out."), previous: previous)
        let page = TeamsDirectoryPage(pages: preview.pages(go: { _ in }))
        for width in [1_280.0, 800.0] {
            try await ShellRenderTests.write(page, "teams-directory-retry-\(Int(width))", theme: .console, to: folder,
                                             size: CGSize(width: width, height: 800))
        }
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["TEAMS_DIRECTORY_RENDER_DIR"] != nil))
    func drawsDirectoryBesideAndFullAtTheirActualWidths() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["TEAMS_DIRECTORY_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = TeamsPreviewState(place: TeamsPlace.directory)
        let key = try #require(preview.state.selection.hit)
        let wide = CGSize(width: 1_280, height: 800)
        let narrow = CGSize(width: 720, height: 650)
        func page() -> some View { TeamsDirectoryPage(pages: preview.pages(go: { _ in })) }

        try await ShellRenderTests.write(page(), "teams-directory-beside", theme: .console, to: folder, size: wide)
        try await ShellRenderTests.write(page(), "teams-directory-narrow", theme: .console, to: folder, size: narrow)
        preview.pages(go: { _ in }).send(.showHit(.full, resource: key))
        try await ShellRenderTests.write(page(), "teams-directory-full", theme: .console, to: folder, size: wide)

        let previous = try #require(preview.state.search?.lastGood)
        let failed = TeamsSearchRequest(server: previous.request.server, viewer: previous.request.viewer, query: "rust")
        preview.state.search = TeamsSearchState(request: failed, load: .failed("The relay timed out."), previous: previous)
        preview.pages(go: { _ in }).send(.showHit(.aside, resource: key))
        try await ShellRenderTests.write(page(), "teams-directory-beside-earlier", theme: .console, to: folder, size: wide)
    }

    private func send(_ intent: TeamsIntent, _ state: TeamsPagesState, _ reads: DirectorySearchHarness, _ content: TeamsPagesContent) {
        state.pages(content, place: TeamsPlace.directory, through: reads.actions, go: { _ in }).send(intent)
    }

    private func servers(viewer: String = "ryan") -> TeamsPagesContent {
        TeamsPagesContent(servers: [
            .init(id: studio, name: "Studio", handle: viewer),
            .init(id: lab, name: "Lab", handle: "ryan"),
        ])
    }

    private func result(_ query: String, name: String) -> MultiplayerDirectorySearch {
        MultiplayerDirectorySearch(query: query, resources: [
            MultiplayerDirectoryHit(id: resource, handle: "friend", name: name, kind: "agent", actions: [])
        ])
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0])
    func closingDirectoryReviewReturnsToTheExactResource(_ width: Double) async throws {
        let preview = TeamsPreviewState(place: TeamsPlace.directory)
        let found = try #require(preview.state.search?.visible)
        let hit = try #require(found.found.resources.last)
        let key = TeamsKey.make(hit.id, on: found.request.server)
        preview.pages(go: { _ in }).send(.openHit(key))
        let window = try await Self.host(DirectoryReviewFixture(preview: preview), width: CGFloat(width))
        defer { window.close() }

        preview.pages(go: { _ in }).send(.openHit(nil))
        #expect(preview.state.selection.directoryReview.returnTo?.id == key)
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        try #require(returned)
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) { preview.state.selection.hit == key })
    }
}

private struct DirectoryReviewFixture: View {
    let preview: TeamsPreviewState

    var body: some View {
        TeamsDirectoryPage(pages: preview.pages(go: { _ in }))
    }
}

@MainActor
private final class DirectorySearchHarness {
    enum Reply: Sendable {
        case loaded(MultiplayerDirectorySearch)
        case failed(String)

        var value: MultiplayerLoad<MultiplayerDirectorySearch> {
            switch self {
            case .loaded(let found): .loaded(found)
            case .failed(let reason): .failed(reason)
            }
        }
    }

    var requests: [TeamsSearchRequest] = []
    var requestedAccess: [String] = []
    var finished: Set<Int> = []
    private var pending: [Int: CheckedContinuation<Reply, Never>] = [:]

    var actions: TeamsPageActions {
        var actions = TeamsPageActions()
        actions.search = { [self] request in
            let index = requests.count
            requests.append(request)
            let reply = await withCheckedContinuation { pending[index] = $0 }
            finished.insert(index)
            return reply.value
        }
        actions.requestAccess = { [self] resource, server in
            requestedAccess.append(TeamsKey.make(resource, on: server))
        }
        actions.endorse = { resource, _, server in .done(id: resource, server: server, message: "Endorsed.") }
        return actions
    }

    func waitForRequestCount(_ count: Int) async -> Bool { await eventually { self.requests.count == count } }

    func finish(_ index: Int, _ response: Reply) {
        guard let continuation = pending.removeValue(forKey: index) else {
            Issue.record("No outstanding search at \(index)")
            return
        }
        continuation.resume(returning: response)
    }
}

@MainActor private func eventually(_ condition: () -> Bool) async -> Bool {
    let clock = ContinuousClock()
    let deadline = clock.now + .seconds(2)
    while !condition(), !Task.isCancelled, clock.now < deadline {
        // Give the main-actor reply a turn even while other tests are ready to run.
        try? await clock.sleep(for: .milliseconds(10))
    }
    return condition()
}
