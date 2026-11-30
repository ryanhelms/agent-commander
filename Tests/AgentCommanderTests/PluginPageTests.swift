import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The declarative page renderer (plugin platform, item 3.2):
//   1. The fixture page has one node of every kind, and each node has a place in the layout.
//   2. A source's value replaces the node's inline data whole; until its first value the inline
//      data draws; anything past the renderer's bounds is cut.
//   3. A tree's rows are its open nodes in order, bounded, with a repeated sibling left out.
//   4. A stream frame is a page frame or a data frame by its shape; a snapshot holds every source.
//   5. The feed reads the tree, follows the events, reads again when the tree's revision moves,
//      keeps the last page when the service stops, and drops it when the plugin is gone.
//   6. A press sends its command and args once, shows what was chosen until the plugin's next
//      data, and a refusal becomes one sentence.
//
// `PLUGIN_PAGE_RENDER_DIR` names a folder for headless pictures of the page in both themes:
//
//     PLUGIN_PAGE_RENDER_DIR=/tmp/plugin-page swift test --filter PluginPage

let pluginPageRenderDirectory = ProcessInfo.processInfo.environment["PLUGIN_PAGE_RENDER_DIR"]

@MainActor @Suite struct PluginPageTests {
    static func settle(_ condition: @MainActor () -> Bool) async {
        for _ in 0..<400 where !condition() { try? await Task.sleep(for: .milliseconds(5)) }
    }

    static func node(_ kind: ContractPageNodeKind, source: String? = nil, data: ContractPageData? = nil,
                     children: [ContractPageNode]? = nil) -> ContractPageNode {
        ContractPageNode(actions: nil, children: children, chips: nil, columns: nil, command: nil, control: nil, data: data,
                         detail: nil, empty: nil, format: nil, id: nil, kicker: nil, kind: kind, schema: nil, source: source,
                         submit: nil, subtitle: nil, symbol: nil, title: nil, tone: nil)
    }

    static func kinds(_ blocks: [PluginPageLayout.Block]) -> [String] {
        blocks.map { block in
            switch block {
            case .one(let entry): entry.node.kind.rawValue
            case .browser(let tree, let collection): "\(tree.node.kind.rawValue)+\(collection.node.kind.rawValue)"
            case .settings(let rows): "settings×\(rows.count)"
            }
        }
    }

    // MARK: Layout

    @Test func theFixtureHasEveryKindAndEachHasAPlace() {
        let tree = PluginPageFixture.tree
        let all = tree.nodes + tree.nodes.flatMap { $0.children ?? [] }
        #expect(Set(all.map(\.kind)) == Set(ContractPageNodeKind.allCases))

        let layout = PluginPageLayout(tree)
        #expect(layout.header?.key == "0")
        #expect(Self.kinds(layout.lead) == ["fact_column", "callout", "filter_chips"])
        #expect(Self.kinds(layout.column) == ["tree+live_list", "data_table", "settings×3", "schema_form"])
        #expect(layout.asides.map(\.key) == ["4"])
        #expect(PluginPageLayout.children(of: layout.asides[0]).map(\.key) == ["4.0", "4.1"])
    }

    @Test func anAsideSitsBesideWhatFollowsItOrTheWholeColumn() {
        let last = PluginPageLayout(ContractPageTree(nodes: [Self.node(.callout), Self.node(.liveList), Self.node(.aside, children: [Self.node(.inspector)])], title: nil))
        #expect(last.lead.isEmpty && Self.kinds(last.column) == ["callout", "live_list"] && last.asides.count == 1)
        #expect(last.header == nil)

        let none = PluginPageLayout(ContractPageTree(nodes: [Self.node(.tree), Self.node(.callout), Self.node(.tree), Self.node(.dataTable)], title: nil))
        #expect(Self.kinds(none.column) == ["tree", "callout", "tree+data_table"] && none.asides.isEmpty)

        // A second header heads a section; an aside inside an aside is not drawn.
        let nested = Self.node(.aside, children: [Self.node(.aside, children: [Self.node(.callout)]), Self.node(.logTail)])
        let second = PluginPageLayout(ContractPageTree(nodes: [Self.node(.pageHeader), Self.node(.pageHeader), nested], title: nil))
        #expect(second.header?.key == "0" && Self.kinds(second.column) == ["page_header"])
        #expect(PluginPageLayout.children(of: second.asides[0]).map(\.node.kind) == [.logTail])

        // More nodes than a page may hold are not drawn.
        let many = PluginPageLayout(ContractPageTree(nodes: Array(repeating: Self.node(.callout), count: 200), title: nil))
        #expect(many.column.count == PluginPageLimits.nodes)
    }

    // MARK: Data

    @Test func aSourceValueReplacesInlineDataWhole() {
        let inline = ContractPageData(items: [ContractPageDataItems(detail: nil, id: "a", time: nil, title: "Inline", tone: nil)], selection: "a")
        let bound = Self.node(.liveList, source: "p.items", data: inline)
        // Until the source's first value, the inline data draws.
        #expect(bound.resolved([:]).items?.map(\.title) == ["Inline"])
        #expect(bound.resolved(["p.items": ContractPageSource(dropped: 0, revision: 0, source: "p.items", value: nil)]).selection == "a")
        // Then the value replaces it whole: a field it leaves out is empty, never the inline one.
        let live = ContractPageSource(dropped: 2, revision: 1, source: "p.items", value: ContractPageData(selection: "b"))
        let resolved = bound.resolved(["p.items": live])
        #expect(resolved.items == nil && resolved.selection == "b")
        #expect(Self.node(.liveList).resolved([:]) == ContractPageData())
    }

    @Test func dataPastTheBoundsIsCut() {
        let lines = (0..<2500).map { "line \($0)" }
        let rows = (0..<1200).map { ContractPageDataRows(cells: ["\($0)"], id: "\($0)", tone: nil) }
        let bounded = PluginPageLimits.bounded(ContractPageData(lines: lines, rows: rows, text: String(repeating: "x", count: 70_000)))
        #expect(bounded.lines?.count == 2000 && bounded.lines?.last == "line 2499")
        #expect(bounded.rows?.count == 1000 && bounded.rows?.first?.id == "0")
        #expect(bounded.text?.count == 65_536)
        let small = ContractPageData(lines: ["a"])
        #expect(PluginPageLimits.bounded(small) == small)
    }

    @Test func theServicesPageDecodesWithEmptyFieldsLeftOut() throws {
        let json = #"""
        {"plugin":"example.plant","version":"0.3.0","page":"example.plant.line","title":"Line 1","revision":2,
         "tree":{"nodes":[{"kind":"page_header","title":"Line 1"},{"kind":"live_list","source":"example.plant.messages","command":"example.plant.show"}]},
         "sources":[{"source":"example.plant.messages","revision":0,"dropped":0},
                    {"source":"example.plant.figures","revision":3,"dropped":1,"value":{"selection":"x"}}]}
        """#
        let view = try JSONDecoder().decode(ContractPageView.self, from: Data(json.utf8))
        #expect(view.tree.nodes.map(\.kind) == [.pageHeader, .liveList] && view.sources[0].value == nil)
        // A missing `items` is no items.
        let feed = PluginPageFeed(fixture: view, pluginName: "Plant Monitor")
        #expect(view.tree.nodes[1].resolved(feed.sources).items == nil)
        #expect(PluginPageContext(feed: feed).dropped(Self.node(.factColumn, source: "example.plant.figures")) == 1)
    }

    // MARK: Tree

    @Test func aTreesRowsAreItsOpenNodesInOrder() {
        let nodes = PluginPageFixture.topics
        let closed = PluginPageTreeRows.rows(nodes, expanded: [])
        #expect(closed.rows.map(\.title) == ["plant", "office"] && closed.rows.allSatisfy { $0.hasChildren && !$0.isExpanded })

        let open = PluginPageTreeRows.opened(nodes, selection: "plant/line1/oven/temperature")
        #expect(open == ["plant", "office", "plant/line1", "plant/line1/oven"])
        let rows = PluginPageTreeRows.rows(nodes, expanded: open).rows
        #expect(rows.map(\.title) == ["plant", "line1", "oven", "temperature", "setpoint", "conveyor", "alarms", "line2", "office", "hvac/state"])
        #expect(rows.map(\.depth) == [0, 1, 2, 3, 3, 2, 2, 1, 0, 1])
        #expect(rows[3].tone == .attention && rows[3].count == 6_140 && !rows[3].hasChildren)
        // With nothing chosen, the first level is open.
        #expect(PluginPageTreeRows.opened(nodes, selection: nil) == ["plant", "office"])
    }

    @Test func aTreeIsBoundedAndLeavesOutARepeatedSibling() {
        func leaf(_ id: String) -> ContractPageTreeNode { ContractPageTreeNode(children: nil, count: nil, detail: nil, id: id, title: id, tone: nil) }
        let repeated = PluginPageTreeRows.rows([leaf("a"), leaf("a"), leaf("b")], expanded: [])
        #expect(repeated.rows.map(\.node) == ["a", "b"] && !repeated.isCut)

        let wide = PluginPageTreeRows.rows((0..<1500).map { leaf("n\($0)") }, expanded: [])
        #expect(wide.rows.count == PluginPageLimits.treeNodes && wide.isCut)

        // A chain far deeper than any real tree is walked without recursion.
        var deep = leaf("leaf")
        for level in 0..<3000 { deep = ContractPageTreeNode(children: [deep], count: nil, detail: nil, id: "d\(level)", title: "d", tone: nil) }
        let all = Set((0..<3000).map { "d\($0)" })
        let chain = PluginPageTreeRows.rows([deep], expanded: all)
        #expect(chain.rows.count == PluginPageLimits.treeNodes && chain.isCut && chain.rows.last?.depth == 999)
    }

    // MARK: Text

    @Test func textIsShownAsItCameUnlessItParses() {
        #expect(PluginPageText.shown(#"{"b":1,"a":[true]}"#, format: .json).contains("\n"))
        #expect(PluginPageText.shown("not json", format: .json) == "not json")
        #expect(PluginPageText.shown(#"{"b":1}"#, format: .plain) == #"{"b":1}"#)
        #expect(PluginPageText.log([#"{"b":1,"a":2}"#, "plain line"], format: .json) == "{\"a\":2,\"b\":1}\nplain line")
        #expect(PluginPageText.clock("2026-11-27T19:59:59.412Z").hasSuffix(".412"))
        #expect(PluginPageText.clock("2026-11-27T19:59:59Z").hasSuffix(".000"))
        #expect(PluginPageText.clock("a while ago, more or less") == "a while ago, mor" && PluginPageText.clock(nil) == "")
        #expect(PluginPageText.firstLine("one\ntwo") == "one")
        // A symbol the system doesn't have falls back to the component's own.
        #expect(PluginPageText.symbol("thermometer.high", fallback: "info.circle") == "thermometer.high")
        #expect(PluginPageText.symbol("not.a.real.symbol.name", fallback: "info.circle") == "info.circle")
        #expect(PluginPageText.symbol(nil, fallback: "info.circle") == "info.circle")
        #expect(Tone(ContractTone.failure) == .failure && Tone(nil) == .neutral)
    }

    @Test func columnsShareTheWidthByWeight() {
        let layout = PluginPageColumns(weights: [2, 1, 1], spacing: 12)
        let host = NSHostingView(rootView: layout {
            Color.red.frame(maxWidth: .infinity).frame(height: 10)
            Color.green.frame(maxWidth: .infinity).frame(height: 10)
            Color.blue.frame(maxWidth: .infinity).frame(height: 10)
        }.frame(width: 424))
        #expect(host.fittingSize.width == 424)
        // Too little room: every column keeps its least width.
        let narrow = NSHostingView(rootView: layout { Color.red; Color.green; Color.blue }.frame(height: 10))
        #expect(narrow.fittingSize.width >= PluginPageMeasure.columnMinimum * 3 + 24)
    }

    // MARK: Stream

    @Test func aFrameIsAPageFrameOrADataFrameByItsShape() throws {
        #expect(PluginPageStream.decode(Array(#"{"revision":4}"#.utf8)) == .tree(4))
        let data = PluginPageStream.decode(Array(#"{"source":"p.items","revision":2,"dropped":1,"value":{"lines":["a"]}}"#.utf8))
        #expect(data == .source(ContractPageSource(dropped: 1, revision: 2, source: "p.items", value: ContractPageData(lines: ["a"]))))
        #expect(PluginPageStream.decode(Array("[]".utf8)) == nil)

        var reader = PluginPageStream.Reader()
        var outputs: [PluginPageStream.Reader.Output] = []
        let body = "event: page\ndata: {\"revision\":4}\n\n: heartbeat\n\nevent: data\ndata: {\"source\":\"p.items\",\"revision\":0,\"dropped\":0}\n\ndata: nonsense\n\n"
        for byte in body.utf8 { if let output = try reader.consume(byte) { outputs.append(output) } }
        #expect(outputs == [.event(.tree(4)), .event(.source(ContractPageSource(dropped: 0, revision: 0, source: "p.items", value: nil)))])
        for byte in "commander-http-status: 404\n".utf8 { if let output = try reader.consume(byte) { outputs.append(output) } }
        #expect(outputs.last == .failed(.missing))

        var snapshot = PluginPageStream.Snapshot()
        for case .event(let event) in outputs { snapshot.apply(event) }
        #expect(snapshot.tree == 4 && snapshot.sources.keys.sorted() == ["p.items"])
        #expect(PluginPageStream.path(plugin: "example.plant", page: "example.plant/line", rest: "/events")
                    == "/v1/plugins/example.plant/pages/example.plant%2Fline/events")
    }

    // MARK: Feed

    /// A service the test drives: what a read answers, the open connection, and every press.
    final class Service: @unchecked Sendable {
        private let lock = NSLock()
        private var answer: Result<ContractPageView, Error>
        private var connection: AsyncThrowingStream<PluginPageStream.Snapshot, Error>.Continuation?
        private var commandError: Error?
        private var readCount = 0
        private var sent: [PluginPagePress] = []

        init(_ view: ContractPageView) { answer = .success(view) }

        var reads: Int { lock.withLock { readCount } }
        var presses: [PluginPagePress] { lock.withLock { sent } }
        var isConnected: Bool { lock.withLock { connection != nil } }

        func answer(_ result: Result<ContractPageView, Error>) { lock.withLock { answer = result } }
        func refuse(_ error: Error?) { lock.withLock { commandError = error } }
        func send(_ snapshot: PluginPageStream.Snapshot) { _ = lock.withLock { connection }?.yield(snapshot) }
        func drop(_ error: Error = PluginPageStream.Failure.disconnected) {
            let open = lock.withLock { () -> AsyncThrowingStream<PluginPageStream.Snapshot, Error>.Continuation? in
                defer { connection = nil }
                return connection
            }
            open?.finish(throwing: error)
        }

        var api: PluginPageAPI {
            PluginPageAPI(
                read: { [self] in
                    try lock.withLock {
                        readCount += 1
                        return try answer.get()
                    }
                },
                events: { [self] in
                    AsyncThrowingStream { continuation in lock.withLock { connection = continuation } }
                },
                command: { [self] command, args in
                    try lock.withLock {
                        sent.append(PluginPagePress(node: "", command: command, args: args))
                        if let commandError { throw commandError }
                        return .object([:])
                    }
                })
        }
    }

    static func source(_ name: String, revision: Int, _ value: ContractPageData?, dropped: Int = 0) -> ContractPageSource {
        ContractPageSource(dropped: dropped, revision: revision, source: "example.plant.\(name)", value: value)
    }

    @Test func theFeedFollowsThePageAndReadsAgainWhenTheTreeMoves() async {
        let service = Service(PluginPageFixture.view)
        let feed = PluginPageFeed(plugin: PluginPageFixture.plugin, page: PluginPageFixture.page, pluginName: "Plant Monitor",
                                  api: service.api, pause: { _ in try await Task.sleep(for: .milliseconds(5)) })
        #expect(feed.link == .connecting && feed.view == nil)
        let following = Task { await feed.follow() }
        await Self.settle { service.isConnected }
        #expect(feed.link == .live && feed.view?.revision == 3 && feed.sources.count == 5 && service.reads == 1)

        // A data frame replaces its source and leaves the tree alone.
        let log = Self.source("log", revision: 4, ContractPageData(lines: ["restarted"]))
        service.send(PluginPageStream.Snapshot(tree: 3, sources: [log.source: log]))
        await Self.settle { feed.sources[log.source]?.revision == 4 }
        #expect(feed.sources[log.source]?.value?.lines == ["restarted"] && service.reads == 1)

        // A page frame with another revision: the tree is read again, and its sources replace
        // every held value.
        var next = PluginPageFixture.view
        next.revision = 4
        next.sources = [Self.source("log", revision: 0, nil)]
        service.answer(.success(next))
        service.send(PluginPageStream.Snapshot(tree: 4, sources: [:]))
        await Self.settle { feed.view?.revision == 4 }
        #expect(service.reads == 2 && feed.sources.count == 1 && feed.sources[log.source]?.value == nil)

        // The service stops: the last page stays, marked stale. It comes back: live again.
        await Self.settle { service.isConnected }
        service.answer(.failure(ServiceError.offline("unreachable")))
        service.drop()
        await Self.settle { feed.link == .stale }
        #expect(feed.link == .stale && feed.view?.revision == 4)
        service.answer(.success(next))
        await Self.settle { feed.link == .live }
        #expect(feed.link == .live)

        // The plugin is disabled: nothing of it stays on screen.
        await Self.settle { service.isConnected }
        service.answer(.failure(ServiceStatusError(status: 404, message: "plugin not found")))
        service.drop()
        await Self.settle { feed.view == nil }
        #expect(feed.view == nil && feed.sources.isEmpty)
        #expect(feed.link == .unavailable("Plant Monitor is disabled or no longer has this page. Enable it on the Installed page."))
        following.cancel()
        await following.value
    }

    @Test func aPressIsSentOnceAndShowsWhatWasChosenUntilThePluginAnswers() async {
        let service = Service(PluginPageFixture.view)
        let feed = PluginPageFeed(plugin: PluginPageFixture.plugin, page: PluginPageFixture.page, pluginName: "Plant Monitor",
                                  api: service.api, pause: { _ in try await Task.sleep(for: .milliseconds(5)) })
        let following = Task { await feed.follow() }
        await Self.settle { service.isConnected }

        // Node 6 is the live list, bound to the messages source.
        let show = PluginPagePress(node: "6", command: "example.plant.show-message", args: .object(["id": .string("18420")]),
                                   shows: .selection("18420"))
        await feed.press(show)
        #expect(service.presses.map(\.command) == ["example.plant.show-message"])
        #expect(service.presses[0].args == .object(["id": .string("18420")]))
        #expect(feed.pending["6"] == PluginPagePending(value: .selection("18420"), source: "example.plant.messages") && feed.failure == nil)
        // The plugin's next data for that source ends the wait; another source's doesn't.
        let log = Self.source("log", revision: 9, ContractPageData(lines: []))
        service.send(PluginPageStream.Snapshot(tree: 3, sources: [log.source: log]))
        await Self.settle { feed.sources[log.source]?.revision == 9 }
        #expect(feed.pending["6"] != nil)
        let messages = Self.source("messages", revision: 311, ContractPageData(selection: "18420"))
        service.send(PluginPageStream.Snapshot(tree: 3, sources: [log.source: log, messages.source: messages]))
        await Self.settle { feed.pending.isEmpty }
        #expect(feed.pending.isEmpty)

        // Two chips' choices wait together.
        await feed.press(PluginPagePress(node: "3", command: "example.plant.filter", args: nil, shows: .options(["line": "Line 2"])))
        await feed.press(PluginPagePress(node: "3", command: "example.plant.filter", args: nil, shows: .options(["kind": "Alarms"])))
        #expect(feed.pending["3"]?.value == .options(["line": "Line 2", "kind": "Alarms"]))

        // A refusal takes back what was shown and becomes one sentence.
        service.refuse(ServiceStatusError(status: 502, message: "broker unreachable"))
        await feed.press(PluginPagePress(node: "8", command: "example.plant.set-record", args: .object(["value": .bool(false)]),
                                         shows: .value(.bool(false))))
        #expect(feed.pending["8"] == nil && feed.failure == "Plant Monitor couldn’t do that. broker unreachable")
        service.refuse(nil)
        await feed.press(show)
        #expect(feed.failure == nil && feed.busy.isEmpty)
        following.cancel()
        await following.value
    }

    @Test func aRefusalIsOneSentenceByItsStatus() {
        func said(_ status: Int, _ message: String = "detail") -> String {
            PluginPageFeed.sentence(for: ServiceStatusError(status: status, message: message), plugin: "Plant Monitor")
        }
        #expect(said(400) == "This page changed while you were using it. Try again.")
        #expect(said(404).hasPrefix("Plant Monitor is disabled or no longer has this page."))
        #expect(said(409, "its files changed") == "The service refuses Plant Monitor. its files changed")
        #expect(said(504) == "Plant Monitor didn’t answer in time. Try again.")
        #expect(said(502, String(repeating: "x", count: 5000)).count < 400)
        #expect(PluginPageFeed.sentence(for: ServiceError.offline("x"), plugin: "Plant Monitor").hasPrefix("The Agent Commander service isn’t running"))
        #expect(PluginPageFeed.isGone(ServiceStatusError(status: 409, message: "")) && PluginPageFeed.isGone(PluginPageStream.Failure.missing))
        #expect(!PluginPageFeed.isGone(PluginPageStream.Failure.disconnected) && !PluginPageFeed.isGone(ServiceStatusError(status: 502, message: "")))
    }

    @Test func aFixturePageKeepsWhatAPressChose() async {
        let feed = PluginPageFixture.feed()
        await feed.press(PluginPagePress(node: "5", command: "example.plant.choose-topic", args: nil, shows: .selection("office")))
        #expect(PluginPageContext(feed: feed).pending["5"]?.value == .selection("office"))
        #expect(PluginPageFixture.stale().link == .stale && PluginPageFixture.unavailable().view == nil)
    }

    // MARK: Preview

    @Test func theScenariosOpenOnThePage() {
        #expect(DesignPreviewScenario.pluginsPage.isShell && ShellConcept(scenario: .pluginsPage) == .modeRail)
        let state = ShellPreviewState(scenario: .pluginsPage)
        #expect(state.selection == PluginPageFixture.place)
        let navigation = state.navigation(attention: 0, answered: [])
        #expect(navigation.places.contains { $0.id == PluginPageFixture.place })
        #expect(navigation.crumbs.last == "Line 1")
        #expect(ShellPreviewState(scenario: .pluginsPageStale).pluginPage.link == .stale)
        // No other scenario lists the sample page.
        #expect(!ShellPreviewState(scenario: .plugins).navigation(attention: 0, answered: []).places.contains { $0.id == PluginPageFixture.place })
    }

    @Test(.enabled(if: pluginPageRenderDirectory != nil)) func drawsThePageInBothThemes() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginPageRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        func shell(_ scenario: DesignPreviewScenario) -> some View {
            ShellPreviewPage(store: PreviewStore(scenario: scenario), state: ShellPreviewState(scenario: scenario), chrome: .drawn)
        }
        func page(_ feed: PluginPageFeed, width: CGFloat) -> some View {
            ThemeCanvas {
                DeclarativePage(crumbs: ["Plugins", "Plant Monitor", "Line 1"], context: PluginPageContext(feed: feed))
                    .frame(width: width)
            }
        }
        for id in ThemeID.builtIn {
            let theme = Theme.named(id)
            // The window as the preview opens it, then the whole page so every kind is in one picture.
            try await ShellRenderTests.write(shell(.pluginsPage), "plugins-page", theme: theme, to: folder,
                                             size: CGSize(width: 1600, height: 1000))
            try await ShellRenderTests.write(page(PluginPageFixture.feed(), width: 1320), "plugins-page-every-kind", theme: theme,
                                             to: folder, size: CGSize(width: 1320, height: 2100))
            try await ShellRenderTests.write(shell(.pluginsPageStale), "plugins-page-stale", theme: theme, to: folder,
                                             size: CGSize(width: 1600, height: 1000))
            #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent(ShellRenderTests.fileName("plugins-page-every-kind", theme)).path))
        }
        // A window too narrow for the column beside its inspector: the inspector goes under it.
        try await ShellRenderTests.write(page(PluginPageFixture.feed(), width: 900), "plugins-page-narrow", theme: .console,
                                         to: folder, size: CGSize(width: 900, height: 2700))
        try await ShellRenderTests.write(shell(.pluginsPage), "fit-1280-plugins-page", theme: .console, to: folder,
                                         size: NetworkFitTests.window)
        try await ShellRenderTests.write(page(PluginPageFixture.unavailable(), width: 1100), "plugins-page-unavailable", theme: .console,
                                         to: folder, size: CGSize(width: 1100, height: 420))
        try await ShellRenderTests.write(page(PluginPageFeed(fixture: nil, pluginName: "Plant Monitor", link: .connecting), width: 1100),
                                         "plugins-page-reading", theme: .console, to: folder, size: CGSize(width: 1100, height: 420))
    }
}
