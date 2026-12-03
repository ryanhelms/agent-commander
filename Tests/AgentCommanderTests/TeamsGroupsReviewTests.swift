import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct TeamsGroupsReviewTests {
    @Test func layoutAndConfirmationsStayWithTheExactServerGroup() throws {
        let preview = try groupsWithMatchingIDs()
        let studio = TeamsKey.make("g-relay", on: TeamsSample.studio)
        let lab = TeamsKey.make("g-relay", on: TeamsSample.lab)
        let pages = preview.pages(place: TeamsPlace.groups, go: { _ in })
        pages.send(.showGroup(.full, group: studio))
        pages.send(.askRemoveMember("mira", group: studio))
        pages.send(.openGroup(studio))
        #expect(preview.state.selection.confirming == .removeMember(handle: "mira", group: studio))
        pages.send(.showGroup(.aside, group: studio))
        #expect(preview.state.selection.confirming == .removeMember(handle: "mira", group: studio))
        pages.send(.showGroup(.full, group: studio))

        pages.send(.openGroup(lab))
        #expect(preview.state.selection.group == lab)
        #expect(preview.state.selection.confirming == nil)
        #expect(preview.state.selection.groupReview.mode(for: lab) == .aside)
        pages.send(.showGroup(.full, group: studio))
        #expect(preview.state.selection.groupReview.mode(for: lab) == .aside)
        pages.send(.openGroup(nil))
        #expect(preview.state.selection.groupReview.returnTo?.id == lab)
        #expect(preview.state.selection.group == nil)
        #expect(preview.state.selection.groupReview.mode(for: studio) == .full)
    }

    @Test func newGroupStillUsesTheInspectorAndChoosingARowClosesIt() {
        let preview = TeamsPreviewState(place: TeamsPlace.groups)
        let studio = TeamsKey.make("g-relay", on: TeamsSample.studio)
        let pages = preview.pages(place: TeamsPlace.groups, go: { _ in })
        pages.send(.newGroup(server: TeamsSample.lab))
        preview.state.drafts.groupName = "Draft crew"
        #expect(preview.state.selection.composer == .group(server: TeamsSample.lab))
        #expect(preview.state.selection.group == studio)
        pages.send(.openGroup(studio))
        #expect(preview.state.selection.composer == nil)
        #expect(preview.state.selection.group == studio)
        #expect(preview.state.selection.groupReview.returnTo == nil)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["TEAMS_GROUPS_REVIEW_RENDER_DIR"] != nil))
    func drawsGroupReviewsAndTheExistingNewGroupInspector() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["TEAMS_GROUPS_REVIEW_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = try groupsWithMatchingIDs()
        let fixture = TeamsGroupsReviewFixture(preview: preview)
        let studio = TeamsKey.make("g-relay", on: TeamsSample.studio)
        let wide = CGSize(width: 1_280, height: 800)
        let narrow = CGSize(width: 720, height: 650)
        try await ShellRenderTests.write(fixture, "teams-group-beside", theme: .console, to: folder, size: wide)

        preview.pages(go: { _ in }).send(.askRemoveMember("mira", group: studio))
        try await ShellRenderTests.write(fixture, "teams-group-confirm-narrow", theme: .console, to: folder, size: narrow)
        preview.pages(go: { _ in }).send(.cancelConfirmation)
        preview.pages(go: { _ in }).send(.showGroup(.full, group: studio))
        try await ShellRenderTests.write(fixture, "teams-group-full", theme: .console, to: folder, size: wide)

        let index = try #require(preview.content.servers.firstIndex { $0.id == TeamsSample.studio })
        preview.content.servers[index].groups.removeAll { $0.id == "g-relay" }
        try await ShellRenderTests.write(fixture, "teams-group-unlisted", theme: .console, to: folder, size: wide)
        #expect(preview.state.selection.group == studio)
        preview.pages(go: { _ in }).send(.newGroup(server: TeamsSample.lab))
        try await ShellRenderTests.write(fixture, "teams-group-new", theme: .console, to: folder, size: wide)
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0])
    func closingGroupsReviewReturnsToTheExactServerGroup(_ width: Double) async throws {
        let preview = try groupsWithMatchingIDs()
        let key = TeamsKey.make("g-relay", on: TeamsSample.lab)
        preview.pages(place: TeamsPlace.groups, go: { _ in }).send(.openGroup(key))
        let window = try await Self.host(TeamsGroupsReviewFixture(preview: preview), width: CGFloat(width))
        defer { window.close() }

        preview.pages(place: TeamsPlace.groups, go: { _ in }).send(.openGroup(nil))
        #expect(preview.state.selection.groupReview.returnTo?.id == key)
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        try #require(returned)
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) { preview.state.selection.group == key })
    }
}

private struct TeamsGroupsReviewFixture: View {
    let preview: TeamsPreviewState

    var body: some View {
        TeamsGroupsPage(pages: preview.pages(place: TeamsPlace.groups, go: { _ in }))
    }
}

@MainActor private func groupsWithMatchingIDs() throws -> TeamsPreviewState {
    let preview = TeamsPreviewState(place: TeamsPlace.groups)
    let lab = try #require(preview.content.servers.firstIndex { $0.id == TeamsSample.lab })
    let viewer = preview.content.servers[lab].handle
    preview.content.servers[lab].groups.append(MultiplayerGroup(id: "g-relay", name: "Lab crew", owner: "ines",
                                                               members: ["ines", viewer]))
    return preview
}
