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

    final class Activity: @unchecked Sendable {
        var pages: [ContributionHost.Page] = []
        var commands = 0
    }

    enum SearchFixture {
        case gallery, live, unavailable
    }

    struct ToolbarState {
        let read: [ContributionHost.Page]
        let toolbarViews: Int
        let commandCount: Int
    }

    /// Shows the live shell in a window and returns the pages its surfaces read and the number
    /// of views in the window's toolbar.
    static func show(_ entries: [ContractContribution], size: CGSize = CGSize(width: 1280, height: 800),
                     search: SearchFixture = .gallery) async throws -> ToolbarState {
        _ = NSApplication.shared
        let activity = Activity()
        let (events, _) = AsyncThrowingStream<PluginPageStream.Snapshot, Error>.makeStream()
        let view = ContractPageView(page: Points.page, plugin: Points.plugin, revision: 1,
                                    sources: [ContractPageSource(dropped: 0, revision: 1, source: source,
                                                                 value: Points.data(title: "Synced"))],
                                    title: "Board", tree: ContractPageTree(nodes: []), version: "1.0.0")
        let host = ContributionHost(api: ContributionHost.API(
            read: { page in
                await MainActor.run { activity.pages.append(page) }
                return view
            },
            events: { _ in events },
            command: { _, _, _ in
                await MainActor.run { activity.commands += 1 }
                return .object([:])
            }),
            pause: { _ in try await Task.sleep(for: .seconds(60)) }, open: { _ in })

        let store = PreviewStore(scenario: .coordinatorWall)
        store.ui.shellPlace = LiveShell.wall
        var actions = DesignFixture.actions(for: store)
        if search != .gallery { actions.searchWorkspace = nil }
        let screen = CockpitScreen(content: DesignFixture.content(for: store), ui: store.ui,
                                   actions: actions,
                                   shell: ShellContext(sessions: .values(network: ShellLiveTests.network,
                                                                         actions: ShellNetworkActions(openNetworkPanel: {})),
                                                       chrome: .hosted, now: ShellLiveTests.now))
            // As the app's scene hands them on (AgentCommander.swift).
            .environment(Points.mirror(entries))
            .environment(search == .unavailable ? nil : host)
            .environment(\.theme, .console)
            .frame(width: size.width, height: size.height)
        let controller = NSHostingController(rootView: screen)
        controller.sceneBridgingOptions = [.toolbars]
        let window = NSWindow(contentRect: NSRect(origin: NSPoint(x: -4000, y: -4000), size: size),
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
        return ToolbarState(read: activity.pages, toolbarViews: items.filter { $0.view != nil }.count,
                            commandCount: activity.commands)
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

    @Test(arguments: [CGSize(width: 1280, height: 800), CGSize(width: 800, height: 540)])
    func theHostedToolbarMountsLiveSearchAlongsideReadoutsWithoutDispatch(size: CGSize) async throws {
        let entries = Self.readoutOnly + Points.jira.filter {
            $0.point == ContributedSearchProvider.point || $0.point == ContributedOpenHandler.point
        }
        try #require(ContributedSearchProvider.list(in: Points.registry(entries)).count == 1)
        let unavailable = try await Self.show(entries, size: size, search: .unavailable)
        let mounted = try await Self.show(entries, size: size, search: .live)
        // AppKit exposes installed toolbar hosting views even for a window that is never ordered in.
        // The actual overflow layout and keyboard behavior are checked in the signed app.
        #expect(unavailable.toolbarViews >= 5 && unavailable.read.isEmpty)
        #expect(mounted.toolbarViews == unavailable.toolbarViews + 1)
        #expect(mounted.read == [Points.board])
        #expect(mounted.commandCount == 0)
    }
}
