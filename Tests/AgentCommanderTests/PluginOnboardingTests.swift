import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

@MainActor @Suite(.serialized) struct PluginOnboardingTests {
    typealias Points = PluginSurfacePointsTests

    private static let source = "acme.jira.signed_in"
    private static let boardPlace = "acme.jira.board"
    private static let other = "example.hello"
    private static let otherPage = "example.hello.page"

    private static var entries: [ContractContribution] {
        Points.jira + [
            Points.entry("nav.places", ["id": .string("example.hello.home"), "title": .string("Home"),
                                         "page": .string(otherPage),
                                         "mark": .object(["symbol": .string("hand.wave")])], owner: other),
            Points.entry("pages", ["id": .string(otherPage), "title": .string("Home"), "kind": .string("declarative"),
                                    "sources": .array([.string("example.hello.ready")])], owner: other),
            Points.entry(ContributedOnboardingStep.point, ["id": .string("example.hello.setup"), "title": .string("Set up Hello"),
                                                            "page": .string(otherPage), "source": .string("example.hello.ready"),
                                                            "opens": .string("example.hello.home")], owner: other),
            Points.entry(ContributedOnboardingStep.point, ["id": .string("acme.jira.foreign"), "title": .string("Foreign step"),
                                                            "opens": .string("example.hello.home")]),
        ]
    }

    @MainActor @Observable fileprivate final class Inventory {
        var place = PluginPlace.installed
        var selected: String? = Points.plugin
        var plugins = [
            Plugin(id: Points.plugin, name: "Jira", lifecycle: .enabled),
            Plugin(id: other, name: "Hello", lifecycle: .enabled),
            Plugin(id: "example.empty", name: "Empty", lifecycle: .enabled),
        ]
    }

    @MainActor private struct Page: View {
        @Bindable var inventory: Inventory
        let sessions: WindowSessions

        var body: some View {
            PluginsSystemPlugin.inventoryPage(sessions: sessions, place: inventory.place, crumbs: ["Plugins"],
                                              checkouts: [], shown: $inventory.selected, openPanel: { _ in })
        }
    }

    private static func page(_ inventory: Inventory, mirror: ContributionMirror, host: ContributionHost) -> some View {
        let sessions = WindowSessions()
        sessions.install(PluginsWindowSession(plugins: {
            var context = PluginsContext()
            context.plugins = inventory.plugins
            return context
        }), for: PluginsSystemPlugin.pluginID)
        return Page(inventory: inventory, sessions: sessions)
            .environment(mirror)
            .environment(host)
            .environment(\.theme, .console)
            .frame(width: 1100, height: 760)
    }

    @Test func installedFollowsOnlyTheSelectedPluginsSources() async throws {
        _ = NSApplication.shared
        let mirror = Points.mirror(Self.entries)
        let inventory = Inventory()
        let (events, feed) = AsyncThrowingStream<PluginPageStream.Snapshot, Error>.makeStream()
        let (otherEvents, otherFeed) = AsyncThrowingStream<PluginPageStream.Snapshot, Error>.makeStream()
        defer {
            feed.finish()
            otherFeed.finish()
        }
        let board = Points.board
        let other = ContributionHost.Page(plugin: Self.other, page: Self.otherPage)
        let source = Self.source
        try #require(ContributedOnboardingStep.list(in: mirror.registry).contains { $0.source?.page == other })
        let views = [board: source, other: "example.hello.ready"].mapValues { source in
            ContractPageSource(dropped: 0, revision: 1, source: source, value: Points.data(value: .bool(false)))
        }
        let host = ContributionHost(api: ContributionHost.API(
            read: { page in
                ContractPageView(page: page.page, plugin: page.plugin, revision: 1, sources: views[page].map { [$0] } ?? [],
                                 title: "Setup", tree: ContractPageTree(nodes: []), version: "1.0.0")
            },
            events: { $0 == board ? events : otherEvents },
            command: { _, _, _ in .null }))
        let controller = NSHostingController(rootView: Self.page(inventory, mirror: mirror, host: host))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: 1100, height: 760),
                              styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentViewController = controller
        defer { window.contentViewController = nil }
        controller.view.layoutSubtreeIfNeeded()

        try await Self.wait { host.value(board, source: source)?.value == .bool(false) }
        #expect(Set(host.values.keys) == [board])

        var snapshot = PluginPageStream.Snapshot()
        snapshot.apply(.source(ContractPageSource(dropped: 0, revision: 2, source: source,
                                                  value: Points.data(value: .bool(true)))))
        feed.yield(snapshot)
        try await Self.wait { host.value(board, source: source)?.value == .bool(true) }

        inventory.selected = other.plugin
        try await Self.wait { Set(host.values.keys) == [other] }
        // A disabled inventory row hides Setup even before the registry withdraws its entries.
        inventory.plugins[1].lifecycle = .disabled
        try await Self.wait { host.values.isEmpty }
        inventory.plugins[1].lifecycle = .enabled
        try await Self.wait { Set(host.values.keys) == [other] }
        inventory.selected = "example.empty"
        try await Self.wait { host.values.isEmpty }

        inventory.selected = board.plugin
        try await Self.wait { Set(host.values.keys) == [board] }
        inventory.plugins[0].problem = "Fixture problem"
        inventory.place = PluginPlace.problems
        try await Self.wait { host.values.isEmpty }
        inventory.plugins[0].problem = ""
        inventory.place = PluginPlace.installed
        try await Self.wait { Set(host.values.keys) == [board] }
        mirror.apply(ContractContributionSnapshot(contributions: [], revision: 2))
        try await Self.wait { host.values.isEmpty }
    }

    private static func wait(sourceLocation: SourceLocation = #_sourceLocation,
                             _ condition: @MainActor () -> Bool) async throws {
        for _ in 0..<200 where !condition() { try await Task.sleep(for: .milliseconds(10)) }
        try #require(condition(), sourceLocation: sourceLocation)
    }

    @Test func setupRowOpensItsOwnPlaceAndKeepsItsSourceState() async throws {
        var opened: [String] = []
        let host = ContributionHost(fixture: [Points.board: [Self.source: Points.data(value: .string("true"))]],
                                    answer: { _, _, _ in
            Issue.record("Opening a setup step sent a command")
            return .null
        }, open: { opened.append($0) })
        let inventory = Inventory()
        let mirror = Points.mirror(Self.entries)
        let nodes = try await MultiplayerAX.nodes(of: Self.page(inventory, mirror: mirror, host: host), width: 1100) { nodes in
            let row = nodes.first { $0.label == "Sign in to Jira, to do, from Jira" }
            let button = row?.object
            let press = NSSelectorFromString("accessibilityPerformPress")
            guard let button, button.responds(to: press), let implementation = button.method(for: press) else {
                Issue.record("The setup row does not expose an accessibility press action")
                return
            }
            let perform = unsafeBitCast(implementation, to: (@convention(c) (AnyObject, Selector) -> ObjCBool).self)
            #expect(perform(button, press).boolValue)
        }
        #expect(nodes.contains { $0.label == "Choose a Jira project, to do, from Jira" })
        #expect(!nodes.contains { $0.label.contains("Set up Hello") || $0.label.contains("Foreign step") })
        try await Self.wait { !opened.isEmpty }
        #expect(opened == [Self.boardPlace])
        #expect(host.value(Points.board, source: Self.source)?.value == .string("true"))
    }
}
