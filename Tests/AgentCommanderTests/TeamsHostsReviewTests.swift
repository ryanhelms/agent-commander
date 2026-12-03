import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct TeamsHostsReviewTests {
    private let lent = TeamsKey.make("host-studio", on: TeamsSample.studio)
    private let granted = TeamsKey.make("host-build", on: TeamsSample.studio)
    private let offered = TeamsKey.make("host-rack", on: TeamsSample.studio)

    @Test func modeAndCancelBelongToTheExactHost() {
        let preview = TeamsPreviewState(place: TeamsPlace.hosts)
        let pages = preview.pages(place: TeamsPlace.hosts, go: { _ in })

        pages.send(.showHost(.full, host: granted))
        preview.state.drafts.hostRun.argumentText = "--keep-draft"
        pages.send(.openHost(granted))
        pages.send(.showHost(.aside, host: granted))
        #expect(preview.state.drafts.hostRun.argumentText == "--keep-draft")
        pages.send(.showHost(.full, host: granted))

        pages.send(.openHost(lent))
        preview.state.hostCancelled(.hostRun(resource: granted))
        #expect(preview.state.selection.host == lent)
        #expect(preview.state.selection.hostReview.returnTo == nil)
        #expect(preview.state.selection.hostReview.mode(for: lent) == .aside)
        pages.send(.openHost(nil))
        let lentReturn = preview.state.selection.hostReview.returnTo
        #expect(lentReturn?.id == lent)

        pages.send(.openHost(granted))
        #expect(preview.state.selection.hostReview.mode(for: granted) == .full)
        preview.state.hostCancelled(.hostRun(resource: granted))
        #expect(preview.state.selection.host == nil)
        #expect(preview.state.selection.hostReview.returnTo?.id == granted)
        #expect(preview.state.selection.hostReview.returnTo?.token != lentReturn?.token)
    }

    @Test func localSelectionAndExistingVerbsKeepTheirExactAddresses() {
        let preview = TeamsPreviewState(place: TeamsPlace.hosts)
        var shares: [String] = [], requests: [String] = []
        preview.shareHost = { shares.append(TeamsKey.make($0, on: $1)) }
        preview.requestAccess = { requests.append(TeamsKey.make($0, on: $1)) }
        let pages = preview.pages(place: TeamsPlace.hosts, go: { _ in })
        let unlisted = TeamsKey.make("host-build", on: "another-server")
        pages.send(.openHost(unlisted))
        #expect(preview.state.selection.host == granted)

        pages.send(.openHost(offered))
        #expect(preview.state.selection.host == offered)
        #expect(preview.state.drafts.hostRun.command == "run-ios-ui-tests")
        pages.send(.requestHost(resource: "host-rack", server: TeamsSample.studio))
        pages.send(.openHost(lent))
        pages.send(.shareHost(resource: "host-studio", server: TeamsSample.studio))
        #expect(shares == [lent])
        #expect(requests == [offered])
    }

    @Test func movingTheReviewKeepsItsHostedFormMounted() async throws {
        let preview = TeamsPreviewState(place: TeamsPlace.hosts)
        var mounts = 0
        let fixture = TeamsHostsReviewFixture(preview: preview) { hosted in
            AnyView(Text("Hosted run form").onAppear {
                #expect(hosted == .hostRun(resource: granted))
                mounts += 1
            })
        }
        try await PageRevealTests.hosting(fixture) { host in
            #expect(mounts == 1)
            preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.showHost(.full, host: granted))
            try await PageRevealTests.settle(host)
            #expect(mounts == 1)
            preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.showHost(.aside, host: granted))
            try await PageRevealTests.settle(host)
            #expect(mounts == 1)
        }
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["TEAMS_HOSTS_REVIEW_RENDER_DIR"] != nil))
    func drawsLentGrantedAndOfferedReviewsAtTheirActualWidths() async throws {
        let path = try #require(ProcessInfo.processInfo.environment["TEAMS_HOSTS_REVIEW_RENDER_DIR"])
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let preview = TeamsPreviewState(place: TeamsPlace.hosts)
        let fixture = TeamsHostsReviewFixture(preview: preview)
        let wide = CGSize(width: 1_280, height: 800)
        let narrow = CGSize(width: 720, height: 650)

        try await ShellRenderTests.write(fixture, "teams-host-granted-beside", theme: .console, to: folder, size: wide)
        preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(lent))
        try await ShellRenderTests.write(fixture, "teams-host-lent-beside", theme: .console, to: folder, size: wide)
        try await ShellRenderTests.write(fixture, "teams-host-lent-narrow", theme: .console, to: folder, size: narrow)
        preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(offered))
        preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.showHost(.full, host: offered))
        try await ShellRenderTests.write(fixture, "teams-host-offered-full", theme: .console, to: folder, size: wide)
    }
}

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0], [false, true])
    func closingHostsReviewReturnsToTheExactHost(_ width: Double, offered: Bool) async throws {
        let preview = TeamsPreviewState(place: TeamsPlace.hosts)
        let id = offered ? "host-rack" : "host-studio"
        let key = TeamsKey.make(id, on: TeamsSample.studio)
        preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(key))
        let window = try await Self.host(TeamsHostsReviewFixture(preview: preview), width: CGFloat(width))
        defer { window.close() }

        if offered {
            preview.state.hostCancelled(.hostRun(resource: key))
        } else {
            preview.pages(place: TeamsPlace.hosts, go: { _ in }).send(.openHost(nil))
        }
        #expect(preview.state.selection.hostReview.returnTo?.id == key)
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        try #require(returned)
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) { preview.state.selection.host == key })
    }
}

private struct TeamsHostsReviewFixture: View {
    let preview: TeamsPreviewState
    var host: ((TeamsHosted) -> AnyView)? = nil

    var body: some View {
        var pages = preview.pages(place: TeamsPlace.hosts, go: { _ in })
        pages.host = host
        return TeamsHostsPage(pages: pages)
    }
}
