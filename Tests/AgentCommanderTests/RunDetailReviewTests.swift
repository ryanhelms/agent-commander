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
//   5. The window keeps each project's open run and each run's "Beside" or "Full", so the
//      detail is as it was after the run's wall; a run that left meanwhile closes quietly.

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
        // A run the project does not list has no detail: the page shows as it is, the run that
        // left is no longer open, and no row is named, so the keyboard stays where it was.
        #expect(harness.openedRuns.isEmpty)
        #expect(!harness.review.isOpen && harness.review.returnTo == nil)
        #expect(window.firstResponder === window)
        harness.review.open(Self.runID)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(harness.review.selectedID == Self.runID)
    }

    // MARK: The window keeps it

    /// The live window's page: the project's run detail is read from the window's state by key.
    struct WindowProjectPage: View {
        let ui: CockpitPresentationState
        let key: String
        let runs: [RunContent]
        let history: [RunContent]

        var body: some View {
            ProjectPage(name: "Relay", path: "/code/relay", runs: runs, history: history,
                        openRun: { _ in }, openWorker: { _, _ in }, startCoordinator: {},
                        review: ui.projectReview(key), copy: { _ in })
        }
    }

    @Test func eachProjectKeepsItsOwnDetail() {
        let ui = CockpitPresentationState()
        let relay = ui.projectReview("relay"), beacon = ui.projectReview("beacon")
        #expect(!relay.wrappedValue.isOpen && !beacon.wrappedValue.isOpen)

        relay.wrappedValue.open(Self.runID)
        relay.wrappedValue.setMode(.full)
        // Another project's page has nothing open, and its runs are shown beside the list.
        #expect(!beacon.wrappedValue.isOpen && beacon.wrappedValue.mode(for: Self.runID) == .aside)

        // A page drawn again reads the same state: the run is open, and full.
        let again = ui.projectReview("relay").wrappedValue
        #expect(again.selectedID == Self.runID && again.mode == .full)

        // Closing leaves the run's choice kept for the next time it opens.
        relay.wrappedValue.close(rows: [Self.runID])
        relay.wrappedValue.open(Self.runID)
        #expect(ui.projectReview("relay").wrappedValue.mode == .full)
        #expect(ui.projectReviews.count == 1)
    }

    /// The same open, close and return as the harness test, through the window's own binding.
    @Test func theWindowsDetailGivesTheKeyboardBackToTheRunsDetailsButton() async throws {
        let ui = CockpitPresentationState()
        let review = ui.projectReview("relay")
        let runs = [try Self.run()], history = [try Self.run(Self.earlierID, status: "completed", title: "Earlier work")]
        let window = try await NeedsYouReviewFocusTests.host(WindowProjectPage(ui: ui, key: "relay", runs: runs, history: history),
                                                             width: 1_280)
        defer { window.close() }
        review.wrappedValue.open(Self.earlierID)
        try await NeedsYouReviewFocusTests.settle(window)
        #expect(window.firstResponder === window)

        review.wrappedValue.close(rows: [Self.runID, Self.earlierID])
        let returned = try await NeedsYouReviewFocusTests.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        try NeedsYouReviewFocusTests.pressSpace(in: window)
        _ = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) { ui.projectReview("relay").wrappedValue.isOpen }
        #expect(ui.projectReview("relay").wrappedValue.selectedID == Self.earlierID)
    }

    @Test func aProjectLinkShowsTheOverviewWithNoRunOpen() {
        let ui = CockpitPresentationState()
        ui.projectReview("relay").wrappedValue.open(Self.runID)
        ui.projectReview("relay").wrappedValue.setMode(.full)
        ui.shellPlace = LiveShell.needsYou

        ui.showProject(linked: "relay")
        let state = ui.projectReview("relay").wrappedValue
        #expect(ui.shellPlace == LiveShell.project("relay"))
        #expect(!state.isOpen && state.returnTo == nil && state.mode(for: Self.runID) == .full)
        // A project with nothing kept gets no entry.
        ui.showProject(linked: "beacon")
        #expect(ui.projectReviews["beacon"] == nil)

        // The project's own row and Back keep the detail.
        ui.projectReview("relay").wrappedValue.open(Self.runID)
        ui.showProject("relay")
        #expect(ui.projectReview("relay").wrappedValue.selectedID == Self.runID)
    }

    // MARK: The run chooser's Details

    static func summary(_ id: String, path: String, projectID: String? = nil) -> RunSummary {
        RunSummary(id: id, project: "Relay", path: path, title: "Run \(id.suffix(4))", status: .running, projectID: projectID)
    }

    @Test func detailsFindTheRunsProjectAsTheNavigationDoes() {
        let recorded = Self.summary(Self.runID, path: "/code/relay", projectID: "p-relay")
        // A run that names no project, on a service without a catalog: its row is its directory.
        let loose = Self.summary(Self.earlierID, path: "/code/beacon")
        let runs = [recorded, loose]
        let projects = ProjectEntry.list(catalog: [Project(id: "p-relay", path: "/code/relay", name: "Relay")], runs: runs)

        #expect(CockpitScreen.detailsProject(of: Self.runID, runs: runs, projects: projects)?.key == "p-relay")
        #expect(CockpitScreen.detailsProject(of: Self.earlierID, runs: runs, projects: projects)?.key == "/code/beacon")
        // Each is the row the navigation selects for that run.
        for run in runs {
            #expect(CockpitScreen.detailsProject(of: run.id, runs: runs, projects: projects) == ProjectEntry.entry(for: run, in: projects))
        }
        // A run that isn't listed, or a window with no Projects group, offers no Details.
        #expect(CockpitScreen.detailsProject(of: "r-gone", runs: runs, projects: projects) == nil)
        #expect(CockpitScreen.detailsProject(of: Self.runID, runs: runs, projects: []) == nil)
    }

    @Test func detailsOpenTheRunOnItsProjectsPageAndNotItsWall() {
        let ui = CockpitPresentationState()
        ui.showingRunChooser = true
        ui.projectReview("p-relay").wrappedValue.open(Self.runID)
        ui.projectReview("p-relay").wrappedValue.setMode(.full)
        ui.projectReview("p-relay").wrappedValue.close(rows: [Self.runID])

        ui.showRunDetails(Self.runID, inProject: "p-relay")
        let state = ui.projectReview("p-relay").wrappedValue
        #expect(ui.shellPlace == LiveShell.project("p-relay") && !ui.showingRunChooser && !ui.composingRun)
        // The run opens as it was last shown.
        #expect(state.selectedID == Self.runID && state.mode == .full)

        // A run never opened shows beside the list.
        ui.showRunDetails(Self.earlierID, inProject: "p-relay")
        #expect(ui.projectReview("p-relay").wrappedValue.mode == .aside)
    }

    /// What the chooser asked for: which rows it asked about Details, a run chosen by its row, and
    /// a run's Details pressed.
    @MainActor final class ChooserRecorder {
        var asked = Set<String>()
        var chosen: [String] = []
        var shown: [String] = []
    }

    @Test func theChooserAsksEachRowForDetailsAndDrawingChoosesNothing() async throws {
        let recorder = ChooserRecorder()
        let runs = [Self.summary(Self.runID, path: "/code/relay"), Self.summary(Self.earlierID, path: "/code/relay")]
        let chooser = RunChooser(runs: runs, selected: Self.runID, choose: { recorder.chosen.append($0) },
                                 details: { id in
                                     recorder.asked.insert(id)
                                     return id == Self.runID ? { recorder.shown.append(id) } : nil
                                 })
        let window = try await NeedsYouReviewFocusTests.host(chooser, width: 400)
        defer { window.close() }
        // Each row asks whether the window can show its run's detail; a nil answer draws no Details.
        let askedAll = try await NeedsYouReviewFocusTests.wait(in: window, upTo: .seconds(10)) {
            recorder.asked == [Self.runID, Self.earlierID]
        }
        #expect(askedAll)
        // Drawing the chooser opens no wall and shows no detail: both wait for a press.
        #expect(recorder.chosen.isEmpty && recorder.shown.isEmpty)
    }

    @Test func theDetailIsAsItWasWhenThePageShowsAgain() async throws {
        let ui = CockpitPresentationState()
        let runs = [try Self.run()], history = [try Self.run(Self.earlierID, status: "completed", title: "Earlier work")]
        ui.projectReview("relay").wrappedValue.open(Self.earlierID)
        ui.projectReview("relay").wrappedValue.setMode(.full)

        // The page is shown, then left for the run's wall: its view goes away.
        let first = try await NeedsYouReviewFocusTests.host(WindowProjectPage(ui: ui, key: "relay", runs: runs, history: history),
                                                            width: 1_280)
        try await NeedsYouReviewFocusTests.settle(first)
        first.close()

        // Back on the project the same run is open, full, and the keyboard was not moved.
        let second = try await NeedsYouReviewFocusTests.host(WindowProjectPage(ui: ui, key: "relay", runs: runs, history: history),
                                                             width: 1_280)
        defer { second.close() }
        try await NeedsYouReviewFocusTests.settle(second)
        let kept = ui.projectReview("relay").wrappedValue
        #expect(kept.selectedID == Self.earlierID && kept.mode == .full && kept.returnTo == nil)
        #expect(second.firstResponder === second)
    }

    @Test func aRunThatLeftWhileThePageWasAwayIsClosedQuietly() async throws {
        let ui = CockpitPresentationState()
        ui.projectReview("relay").wrappedValue.open(Self.earlierID)
        ui.projectReview("relay").wrappedValue.setMode(.full)

        // The earlier run is no longer listed when the page shows again.
        let window = try await NeedsYouReviewFocusTests.host(WindowProjectPage(ui: ui, key: "relay", runs: [try Self.run()], history: []),
                                                             width: 1_280)
        defer { window.close() }
        try await NeedsYouReviewFocusTests.settle(window)
        let state = ui.projectReview("relay").wrappedValue
        #expect(!state.isOpen && state.returnTo == nil)
        #expect(window.firstResponder === window)
        // Its choice stays, should the run be listed again.
        #expect(state.mode(for: Self.earlierID) == .full)
    }
}
