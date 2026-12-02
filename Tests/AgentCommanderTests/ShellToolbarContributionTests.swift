import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The live window's native toolbar, as the app composes it: the cockpit's own page with the
// shell's `.hosted` chrome, in a window whose toolbar SwiftUI fills. The pictures elsewhere draw
// the `.drawn` band, which is a different composition, so they cannot show what the window's
// toolbar holds.
//
// A plugin's readout follows its page's data source for as long as it shows. The registry here
// gives that page to a toolbar readout alone, so the page is read only if the readout is in the
// window's toolbar with the registry and its host in reach.
//
// The window sits off screen and is never ordered in. Nothing here touches the running app.

@MainActor @Suite(.serialized) struct ShellToolbarContributionTests {
    typealias Points = PluginSurfacePointsTests

    static let source = "acme.jira.sync_state"

    /// A plugin with one place, one page and one toolbar readout that reads the page's source.
    static var readoutOnly: [ContractContribution] {
        [
            Points.entry("nav.places", ["id": .string("acme.jira.board"), "title": .string("Board"), "page": .string(Points.page),
                                        "mark": .object(["symbol": .string("ticket")])]),
            Points.entry("pages", ["id": .string(Points.page), "title": .string("Board"), "kind": .string("declarative"),
                                   "sources": .array([.string(source)])]),
            Points.entry(ContributedFigure.toolbarReadouts, ["id": .string("acme.jira.sync"), "title": .string("jira"), "figure": .string("…"),
                                                             "page": .string(Points.page), "source": .string(source),
                                                             "opens": .string("acme.jira.board")]),
        ]
    }

    final class Reads: @unchecked Sendable { var pages: [ContributionHost.Page] = [] }

    /// Shows the live shell in a window and returns the pages its surfaces read and the number
    /// of views in the window's toolbar.
    static func show(_ entries: [ContractContribution]) async throws -> (read: [ContributionHost.Page], toolbarViews: Int) {
        _ = NSApplication.shared
        let reads = Reads()
        let (events, _) = AsyncThrowingStream<PluginPageStream.Snapshot, Error>.makeStream()
        let view = ContractPageView(page: Points.page, plugin: Points.plugin, revision: 1,
                                    sources: [ContractPageSource(dropped: 0, revision: 1, source: source,
                                                                 value: Points.data(title: "Synced"))],
                                    title: "Board", tree: ContractPageTree(nodes: []), version: "1.0.0")
        let host = ContributionHost(api: ContributionHost.API(
            read: { page in
                await MainActor.run { reads.pages.append(page) }
                return view
            },
            events: { _ in events },
            command: { _, _, _ in .object([:]) }),
            pause: { _ in try await Task.sleep(for: .seconds(60)) }, open: { _ in })

        let store = PreviewStore(scenario: .coordinatorWall)
        store.ui.shellPlace = LiveShell.wall
        let screen = CockpitScreen(content: DesignFixture.content(for: store), ui: store.ui,
                                   actions: DesignFixture.actions(for: store),
                                   shell: ShellContext(sessions: .values(network: ShellLiveTests.network,
                                                                         actions: ShellNetworkActions(openNetworkPanel: {})),
                                                       chrome: .hosted, now: ShellLiveTests.now))
            // As the app's scene hands them on (AgentCommander.swift).
            .environment(Points.mirror(entries))
            .environment(host)
            .environment(\.theme, .console)
            .frame(width: 1280, height: 800)
        let controller = NSHostingController(rootView: screen)
        controller.sceneBridgingOptions = [.toolbars]
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: 1280, height: 800),
                              styleMask: [.titled, .resizable, .unifiedTitleAndToolbar], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.appearance = NSAppearance(named: .darkAqua)
        window.contentViewController = controller
        defer { window.contentViewController = nil }
        for _ in 0..<8 {
            controller.view.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(120))
        }
        let items = try #require(window.toolbar?.items, "SwiftUI installed no toolbar in the window")
        return (reads.pages, items.filter { $0.view != nil }.count)
    }

    @Test func theWindowsToolbarShowsAPluginsReadouts() async throws {
        let without = try await Self.show([])
        let with = try await Self.show(Self.readoutOnly)
        // The window's own items are there, which shows the toolbar was composed.
        #expect(without.toolbarViews >= 5 && without.read.isEmpty)
        // The readout is one more item, and it follows its source.
        #expect(with.toolbarViews == without.toolbarViews + 1)
        #expect(with.read == [Points.board])
    }
}
