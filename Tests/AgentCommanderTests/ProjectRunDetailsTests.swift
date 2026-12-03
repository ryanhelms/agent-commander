import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct ProjectRunDetailsTests {
    static let activeID = "r-0123456789abcdef0123456789abcdef"
    static let earlierID = "r-fedcba9876543210fedcba9876543210"
    static let path = "/projects/relay"

    @Test func theCopyLinkKeepsTheExistingRunAddress() throws {
        let spelling = try #require(ProjectRunFacts.link(to: Self.activeID))
        #expect(spelling == "agentcommander://run/\(Self.activeID)")
        #expect(CommanderLink(try #require(URL(string: spelling))) == .run(Self.activeID))
        #expect(ProjectRunFacts.link(to: "p-0123456789abcdef0123456789abcdef") == nil)
        #expect(ProjectRunFacts.link(to: Self.activeID + "?action=stop") == nil)
        #expect(ProjectRunFacts.link(to: Self.activeID.uppercased()) == nil)
    }

    @Test func recordsAndOwnershipBelongToTheNamedRun() throws {
        let localPath = NSHomeDirectory() + "/relay"
        let run = try Self.run(id: Self.activeID, path: localPath)
        let facts = ProjectRunFacts.record(run, remote: true)
        #expect(facts.first == NeedsYouFact(label: "Run ID", value: Self.activeID, isData: true))
        #expect(facts.contains(NeedsYouFact(label: "Directory", value: localPath, isData: true)))
        #expect(ProjectRunFacts.record(run, remote: false).contains(NeedsYouFact(label: "Directory", value: "~/relay", isData: true)))
        #expect(ProjectRunFacts.ownership(.held) == "You hold it")
        #expect(ProjectRunFacts.ownership(.observing(holder: "coordinator")) == "Held by coordinator")
        #expect(ProjectRunFacts.ownership(.observing(holder: "")) == "Held elsewhere")
    }

    @Test func theCoordinatorAndWorkerKeepTheirOwnSessionAndSource() throws {
        let run = try Self.run(id: Self.activeID)
        let coordinator = try #require(run.coordinator)
        let worker = try #require(run.wall.workers.first)
        let first = ProjectRunFacts.agent(coordinator)
        let second = ProjectRunFacts.agent(worker)
        #expect(first.contains(NeedsYouFact(label: "Provider session", value: "coordinator-session", isData: true)))
        #expect(second.contains(NeedsYouFact(label: "Provider session", value: "worker-session", isData: true)))
        #expect(second.contains(NeedsYouFact(label: "Source", value: "Unformatted output")))
        #expect(!first.contains { $0.value == "worker-session" })
        #expect(!second.contains { $0.value == "private terminal text from the fixture" })
    }

    @Test func reviewModesArePerRunAndDiscardedOnServiceSwitch() throws {
        let suite = "ProjectRunDetailsTests.\(UUID())"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let service = ServiceConnection(endpoint: ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/project-run-review.sock"]))
        let store = AgentsStore(service: service, selectionDefaults: defaults)
        let window = store.agentsSession
        var state = window.projectRunReview(for: Self.path)
        state.open(Self.activeID)
        state.setMode(.full)
        state.open(Self.earlierID)
        window.setProjectRunReview(state, for: Self.path)

        #expect(window.projectRunReview(for: Self.path).mode == .aside)
        #expect(window.projectRunReview(for: Self.path).mode(for: Self.activeID) == .full)
        #expect(window.projectRunReview(for: "/projects/other").selectedID == nil)
        service.serviceResumed()
        #expect(window.projectRunReview(for: Self.path).selectedID == Self.earlierID)
        service.serviceSwitched()
        #expect(window.projectRunReview(for: Self.path).selectedID == nil)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["PROJECT_RUN_RENDER_DIR"] != nil))
    func drawsBesideFullAndCompactAtTheirActualWidths() async throws {
        let folder = URL(fileURLWithPath: try #require(ProcessInfo.processInfo.environment["PROJECT_RUN_RENDER_DIR"]),
                         isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let suite = "ProjectRunDetailsTests.\(UUID())"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let session = AgentsWindowSession(defaults: defaults)
        let active = try Self.run(id: Self.activeID)
        let earlier = try Self.run(id: Self.earlierID, status: "completed")
        let page = ProjectPage(name: "Relay", path: Self.path, runs: [active], history: [earlier],
                               openRun: { _ in }, openWorker: { _, _ in }, startCoordinator: {})
            .environment(\.agentsWindowSession, session)
        let large = CGSize(width: 1_280, height: 800)
        try await ShellRenderTests.write(page, "project-closed", theme: .console, to: folder, size: large)

        var review = session.projectRunReview(for: Self.path)
        review.open(active.id)
        session.setProjectRunReview(review, for: Self.path)
        try await ShellRenderTests.write(page, "project-run-beside", theme: .console, to: folder, size: large)
        try await ShellRenderTests.write(page, "project-run-compact", theme: .console, to: folder, size: CGSize(width: 720, height: 540))
        review.setMode(.full)
        session.setProjectRunReview(review, for: Self.path)
        try await ShellRenderTests.write(page, "project-run-full", theme: .console, to: folder, size: large)
    }

    fileprivate static func run(id: String, path: String = ProjectRunDetailsTests.path,
                               status: String = "running") throws -> RunContent {
        let coordinator = Worker(id: "worker-coordinator", name: "Coordinator", role: "coordinator", parentID: "",
                                 runID: id, state: "working", host: "mac-studio", worktree: path, task: "Plan the retry budget.",
                                 output: "", nativeSession: NativeSession(harnessInstance: "fixture", sessionID: "coordinator-session"))
        let worker = Worker(id: "worker-retry", name: "Retry worker", role: "worker", parentID: coordinator.id,
                            runID: id, state: "working", host: "mac-studio", worktree: path, task: "Check retries.",
                            output: "private terminal text from the fixture", branch: "retry",
                            nativeSession: NativeSession(harnessInstance: "fixture", sessionID: "worker-session"))
        return RunContent(run: Run(id: id, project: "Relay", path: path, task: "Plan the retry budget.", client: "claude",
                                   coordinatorID: coordinator.id, status: status, workers: [coordinator, worker],
                                   requests: [], givenTitle: id == activeID ? "Retry policy" : "Earlier work"))
    }
}

// The native CI target runs this suite in its own pass because these tests create AppKit windows.
extension NeedsYouReviewFocusTests {
    @Test(arguments: [800.0, 1_280.0])
    func closingReturnsToTheExactDetailsButtonAndSpaceReopensIt(_ width: Double) async throws {
        let suite = "ProjectRunDetailsTests.\(UUID())"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let session = AgentsWindowSession(defaults: defaults)
        let active = try ProjectRunDetailsTests.run(id: ProjectRunDetailsTests.activeID)
        let earlier = try ProjectRunDetailsTests.run(id: ProjectRunDetailsTests.earlierID, status: "completed")
        var opened: [String] = []
        let page = ProjectPage(name: "Relay", path: ProjectRunDetailsTests.path, runs: [active], history: [earlier],
                               openRun: { opened.append($0.id) }, openWorker: { _, _ in }, startCoordinator: {})
            .environment(\.agentsWindowSession, session)
        let window = try await NeedsYouReviewFocusTests.host(page, width: CGFloat(width))
        defer { window.close() }

        var review = session.projectRunReview(for: ProjectRunDetailsTests.path)
        review.open(ProjectRunDetailsTests.earlierID)
        session.setProjectRunReview(review, for: ProjectRunDetailsTests.path)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(opened.isEmpty)

        review.close(rows: [active.id, earlier.id])
        session.setProjectRunReview(review, for: ProjectRunDetailsTests.path)
        #expect(review.returnTo?.id == ProjectRunDetailsTests.earlierID)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        let reopened = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) {
            session.projectRunReview(for: ProjectRunDetailsTests.path).selectedID == ProjectRunDetailsTests.earlierID
        }
        #expect(reopened)
        #expect(opened.isEmpty)
    }
}
