import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// A project's run, read in place (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, slice 3, "Agents,
// Runs and Projects"). Where the page is hosted, it is in a window of its own, off screen. Nothing
// here touches the running app, the pasteboard or user defaults.
//
//   1. A run's link is the address `CommanderLink` already reads, and only that.
//   2. The detail's facts are the run's own record, coordinator and ownership.
//   3. Details opens the run on the page; the row still opens the coordinator.
//   4. Closing returns the keyboard to that run's Details button, and Space opens it again.

/// Stands in for the window: the review state it would keep, and what the page asked for.
@Observable @MainActor
final class ProjectPageHarness {
    var review = NeedsYouReviewState()
    var openedRuns: [String] = []
    var openedWorkers: [String] = []
    var copied: [String] = []
}

struct ProjectHarnessPage: View {
    @Bindable var harness: ProjectPageHarness
    let runs: [RunContent]
    let history: [RunContent]

    var body: some View {
        ProjectPage(name: "Relay", path: "/code/relay", runs: runs, history: history,
                    openRun: { harness.openedRuns.append($0.id) },
                    openWorker: { run, worker in harness.openedWorkers.append("\(run.id)/\(worker.id)") },
                    startCoordinator: {},
                    review: $harness.review,
                    copy: { harness.copied.append($0) })
    }
}

@MainActor @Suite(.serialized) struct RunDetailReviewTests {
    static let runID = "r-0123456789abcdef0123456789abcdef"
    static let earlierID = "r-fedcba9876543210fedcba9876543210"

    static func run(_ id: String = runID, status: String = "running", title: String = "Retry policy") throws -> RunContent {
        let json = #"{"runs":[{"id":"\#(id)","project":"Relay","path":"/code/relay","title":"\#(title)","task":"Plan the retry budget.","client":"claude","coordinator_id":"w","status":"\#(status)"}]}"#
        return RunContent(run: try #require(Run.list(json: Data(json.utf8)).first))
    }

    // MARK: Link

    @Test func aRunsLinkIsTheAddressTheWindowAlreadyReads() throws {
        let link = try #require(RunDetail.link(to: Self.runID))
        #expect(link == "agentcommander://run/\(Self.runID)")
        #expect(CommanderLink(try #require(URL(string: link))) == .run(Self.runID))
        // An ID the reader would refuse gets no link: nothing is offered that opens nothing.
        for id in ["R-042", "", "r-0123", "p-0123456789abcdef0123456789abcdef", "r-0123456789abcdef0123456789abcdef/x",
                   "r-0123456789abcdef0123456789abcdef?answer=yes", "r-0123456789ABCDEF0123456789abcdef"] {
            #expect(RunDetail.link(to: id) == nil, "\(id)")
        }
    }

    // MARK: Facts

    @Test func theRecordIsTheRunsOwn() throws {
        let run = try Self.run()
        let record = RunDetail.record(run, hostPaths: true)
        #expect(record.first { $0.label == "Project" }?.value == "Relay")
        #expect(record.first { $0.label == "Directory" } == NeedsYouFact(label: "Directory", value: "/code/relay", isData: true))
        #expect(record.first { $0.label == "Run ID" } == NeedsYouFact(label: "Run ID", value: Self.runID, isData: true))
        // On this Mac the home folder is shortened; a headless host's path is shown as it is.
        let home = NSHomeDirectory() + "/code"
        #expect(RunDetail.shown(home, hostPaths: false) == "~/code" && RunDetail.shown(home, hostPaths: true) == home)
        #expect(RunDetail.coordinator(run).first == NeedsYouFact(label: "Harness", value: run.client.displayName))
        // Labels are the fact list's keys: each is used once.
        #expect(Set(record.map(\.label)).count == record.count)
        let coordinator = RunDetail.coordinator(run)
        #expect(Set(coordinator.map(\.label)).count == coordinator.count)
    }

    @Test func ownershipIsASentence() {
        #expect(RunDetail.ownership(.held) == "You hold it")
        #expect(RunDetail.ownership(.observing(holder: "mira")) == "Held by mira")
        #expect(RunDetail.ownership(.observing(holder: "")) == "Held elsewhere")
    }

    // MARK: The page, hosted

    @Test(arguments: [800.0, 1_280.0])
    func closingTheDetailGivesTheKeyboardBackToTheRunsDetailsButton(_ width: Double) async throws {
        let harness = ProjectPageHarness()
        let runs = [try Self.run()], history = [try Self.run(Self.earlierID, status: "completed", title: "Earlier work")]
        let window = try await NeedsYouReviewFocusTests.host(ProjectHarnessPage(harness: harness, runs: runs, history: history),
                                                             width: CGFloat(width))
        defer { window.close() }
        #expect(window.firstResponder === window)
        let rows = [Self.runID, Self.earlierID]

        harness.review.open(Self.earlierID)
        try await NeedsYouReviewFocusTests.settle(window)
        // Opening leaves the keyboard where it was, and opens no wall.
        #expect(window.firstResponder === window && harness.openedRuns.isEmpty && harness.openedWorkers.isEmpty)

        harness.review.close(rows: rows)
        #expect(harness.review.returnTo?.id == Self.earlierID)
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        // The control is that run's own Details button: Space opens the same run's detail again.
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        _ = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { harness.review.isOpen }
        #expect(harness.review.selectedID == Self.earlierID)
        // The detail only shows: no run was opened.
        #expect(harness.openedRuns.isEmpty)
    }

    @Test func besideOrFullIsKeptPerRun() {
        var review = NeedsYouReviewState()
        review.open(Self.runID)
        #expect(review.mode == .aside)
        review.setMode(.full)
        review.open(Self.earlierID)
        #expect(review.mode == .aside)
        review.open(Self.runID)
        #expect(review.mode == .full)
    }

    // MARK: Pictures

    /// Draws the project page with a run's detail closed, beside and full, and the New run form
    /// with a kept draft, in each theme. Runs only when RUN_DETAIL_RENDER_DIR names a folder.
    @Test(.enabled(if: ProcessInfo.processInfo.environment["RUN_DETAIL_RENDER_DIR"] != nil))
    func drawsTheProjectPageAndItsRunDetail() async throws {
        let folder = URL(fileURLWithPath: try #require(ProcessInfo.processInfo.environment["RUN_DETAIL_RENDER_DIR"]), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let runs = DesignFixture.runs(for: PreviewStore(scenario: .project))
        let history = [try Self.run(Self.earlierID, status: "completed", title: "Earlier work")]
        let lead = try #require(runs.first)
        func page(_ open: String?, _ mode: NeedsYouReviewMode) -> some View {
            let harness = ProjectPageHarness()
            if let open {
                harness.review.open(open)
                harness.review.setMode(mode)
            }
            return ProjectHarnessPage(harness: harness, runs: runs, history: history)
        }
        let drafts = NewRunDraftStore()
        let opened = NewRunDraft(path: "/code/relay")
        drafts.keep(title: "Retry policy", task: "Plan and implement a retry policy for upstream requests.",
                    path: "/code/relay", opened: opened, typedDirectoryHost: nil)
        for id in ThemeID.allCases {
            let theme = Theme.named(id)
            try await ShellRenderTests.write(page(nil, .aside), "project-closed-1280", theme: theme, to: folder,
                                             size: CGSize(width: 1_280, height: 800))
            try await ShellRenderTests.write(page(lead.id, .aside), "project-run-beside-1280", theme: theme, to: folder,
                                             size: CGSize(width: 1_280, height: 800))
            try await ShellRenderTests.write(page(lead.id, .full), "project-run-full-1280", theme: theme, to: folder,
                                             size: CGSize(width: 1_280, height: 800))
            try await ShellRenderTests.write(page(lead.id, .aside), "project-run-narrow-800", theme: theme, to: folder,
                                             size: CGSize(width: 800, height: 540))
            try await ShellRenderTests.write(NewRunView(connection: .online, draft: opened, projectName: "Relay",
                                                        create: { _, _, _, _ in }, cancel: {}, drafts: drafts),
                                             "new-run-kept-draft-1280", theme: theme, to: folder,
                                             size: CGSize(width: 1_280, height: 800))
        }
    }

    @Test func aRunTheProjectDoesNotListHasNoDetail() async throws {
        let harness = ProjectPageHarness()
        harness.review.open("r-gone")
        let window = try await NeedsYouReviewFocusTests.host(ProjectHarnessPage(harness: harness, runs: [try Self.run()], history: []),
                                                             width: 1_280)
        defer { window.close() }
        try await NeedsYouReviewFocusTests.settle(window)
        // A run the project does not list has no detail: the page shows as it is.
        #expect(harness.openedRuns.isEmpty)
        harness.review.open(Self.runID)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(harness.review.selectedID == Self.runID)
    }
}
