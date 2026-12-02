import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// What third-party plugins contribute to the transcript, the wall, the PiP, the message box and
// the shell (plugin platform, items 6.9 to 6.11 and 6.13):
//   1. A point's entries are bounded, and an entry outside its plugin's namespace is left out.
//   2. A figure follows its page's data source while a surface shows it, and stops after.
//   3. A plugin tool's result draws in its declared shape, only for that plugin's own tool, and a
//      result that does not fit keeps Commander's own shape.
//   4. A tool kind rewords its own tool's call; the subject is masked with the secrets setting.
//   5. An attachment source and a slash command need a grant, and resolve into the message.
//   6. A context action is offered on its subject and sends that subject's ID only.
//   7. A link is parsed strictly and resolved to a handler; nothing is sent before Open.
//   8. The Installed list is read again when the set of contributing plugins changes.
//
// The pictures are skipped unless PLUGIN_SURFACE_RENDER_DIR names a folder for the PNG files:
//   PLUGIN_SURFACE_RENDER_DIR="$(mktemp -d)" swift test --filter PluginSurfacePoints

let pluginSurfaceRenderDirectory = ProcessInfo.processInfo.environment["PLUGIN_SURFACE_RENDER_DIR"]

@MainActor @Suite struct PluginSurfacePointsTests {
    typealias Page = ContributionHost.Page

    static let plugin = "acme.jira"
    static let page = "acme.jira.board.page"
    static let board = Page(plugin: plugin, page: page)

    static func object(_ fields: [String: ContractJSON]) -> ContractJSON { .object(fields) }

    static func entry(_ point: String, _ fields: [String: ContractJSON], owner: String = plugin) -> ContractContribution {
        ContractContribution(owner: owner, ownerVersion: "1.2.0", point: point, system: false, value: .object(fields))
    }

    /// The fixture plugin: a place, a page, three tools and one entry to every point.
    static var jira: [ContractContribution] {
        [
            entry("nav.places", ["id": .string("acme.jira.board"), "title": .string("Board"), "page": .string(page),
                                 "mark": .object(["symbol": .string("ticket")])]),
            entry("pages", ["id": .string(page), "title": .string("Board"), "kind": .string("declarative"),
                            "sources": .array([.string("acme.jira.open_count"), .string("acme.jira.signed_in")])]),
            entry("tools", ["id": .string("acme.jira.search"), "version": .number(1), "action": .string("read"), "mcp_tool": .string("search")]),
            entry("tools", ["id": .string("acme.jira.links"), "version": .number(1), "action": .string("read"), "mcp_tool": .string("links")]),
            entry("tools", ["id": .string("acme.jira.revision"), "version": .number(1), "action": .string("read"), "mcp_tool": .string("revision")]),
            entry("tools", ["id": .string("acme.jira.tree"), "version": .number(1), "action": .string("read"), "mcp_tool": .string("tree")]),
            entry(ResultRenderer.point, ["tool": .string("acme.jira.search"), "shape": .string("table"), "items": .string("issues"),
                                         "columns": .array([.object(["key": .string("key"), "label": .string("Issue")]),
                                                            .object(["key": .string("summary")]), .object(["key": .string("status")])])]),
            entry(ResultRenderer.point, ["tool": .string("acme.jira.links"), "shape": .string("link_list"), "items": .string("links"),
                                         "title": .string("title"), "url": .string("url"), "detail": .string("note")]),
            entry(ResultRenderer.point, ["tool": .string("acme.jira.revision"), "shape": .string("diff"), "before": .string("old"),
                                         "after": .string("new"), "file": .string("field")]),
            entry(ResultRenderer.point, ["tool": .string("acme.jira.tree"), "shape": .string("tree"), "items": .string("epics"),
                                         "title": .string("summary"), "children": .string("children"), "detail": .string("status")]),
            entry(ToolKind.point, ["tool": .string("acme.jira.search"), "kind": .string("search"), "running": .string("Searching Jira for"),
                                   "done": .string("Searched Jira for"), "failed": .string("Couldn’t search Jira for"),
                                   "subject": .string("query")]),
            entry(ContributedFigure.wallTiles, ["id": .string("acme.jira.open"), "title": .string("Open issues"), "symbol": .string("ticket"),
                                                "figure": .string("–"), "page": .string(page), "source": .string("acme.jira.open_count"),
                                                "opens": .string("acme.jira.board"), "order": .number(1)]),
            entry(ContributedFigure.wallTiles, ["id": .string("acme.jira.sprint"), "title": .string("Sprint 41"), "figure": .string("6 days"),
                                                "detail": .string("14 of 22 done"), "tone": .string("working"), "order": .number(2)]),
            entry(ContributedFigure.pipRows, ["id": .string("acme.jira.row"), "title": .string("Open issues"), "page": .string(page),
                                              "source": .string("acme.jira.open_count"), "opens": .string("acme.jira.board")]),
            entry(ContributedFigure.toolbarReadouts, ["id": .string("acme.jira.sync"), "title": .string("jira"), "figure": .string("Synced"),
                                                      "tone": .string("working"), "opens": .string("acme.jira.board")]),
            entry(ComposerAttachmentSource.point, ["id": .string("acme.jira.issue_source"), "title": .string("Jira issue"),
                                                   "symbol": .string("ticket"), "page": .string(page), "command": .string("attach_issue")]),
            entry(ComposerSlashCommand.point, ["id": .string("acme.jira.triage"), "name": .string("triage"), "title": .string("Triage an issue"),
                                               "expands": .string("Triage this Jira issue: read it, find the code it names, and propose a fix.")]),
            entry(ComposerSlashCommand.point, ["id": .string("acme.jira.find"), "name": .string("jira"), "title": .string("Insert an issue"),
                                               "page": .string(page), "command": .string("find_issue")]),
            entry(ContributedAction.point, ["id": .string("acme.jira.link_worker"), "title": .string("Link to a Jira issue"),
                                            "on": .string("worker"), "page": .string(page), "command": .string("link_worker"),
                                            "opens": .string("acme.jira.board")]),
            entry(ContributedAction.point, ["id": .string("acme.jira.pin"), "title": .string("Pin this board"), "on": .string("place"),
                                            "page": .string(page), "command": .string("pin")]),
            entry(ContributedAction.point, ["id": .string("acme.jira.file"), "title": .string("File a follow-up"), "on": .string("tool_result"),
                                            "page": .string(page), "command": .string("file_follow_up")]),
            entry(ContributedOpenHandler.point, ["id": .string("acme.jira.issue"), "title": .string("Jira issue"),
                                                 "place": .string("acme.jira.board"), "page": .string(page), "command": .string("open_issue")]),
            entry(ContributedLink.point, ["id": .string("acme.jira.issue_link"), "name": .string("issue"), "opens": .string("acme.jira.issue")]),
            entry(ContributedSearchProvider.point, ["id": .string("acme.jira.search_provider"), "title": .string("Jira issues"),
                                                    "page": .string(page), "command": .string("search"), "opens": .string("acme.jira.issue")]),
            entry(ContributedOnboardingStep.point, ["id": .string("acme.jira.sign_in"), "title": .string("Sign in to Jira"),
                                                    "detail": .string("Issues are read with your own account."), "page": .string(page),
                                                    "source": .string("acme.jira.signed_in"), "opens": .string("acme.jira.board")]),
            entry(ContributedOnboardingStep.point, ["id": .string("acme.jira.pick_project"), "title": .string("Choose a Jira project"),
                                                    "opens": .string("acme.jira.board")]),
        ]
    }

    static func registry(_ entries: [ContractContribution] = jira, names: [String: String] = [plugin: "Jira"]) -> ContributionRegistry {
        var registry = ContributionRegistry(system: [])
        registry.replaceThirdParty(PluginContributions.thirdParty(in: ContractContributionSnapshot(contributions: entries, revision: 1),
                                                                  names: names))
        return registry
    }

    static func mirror(_ entries: [ContractContribution] = jira) -> ContributionMirror {
        let mirror = ContributionMirror(system: ContributionRegistry(system: []))
        mirror.use(names: [plugin: "Jira"])
        mirror.apply(ContractContributionSnapshot(contributions: entries, revision: 1))
        return mirror
    }

    static func data(title: String? = nil, detail: String? = nil, tone: ContractTone? = nil, value: ContractJSON? = nil) -> ContractPageData {
        var data = ContractPageData()
        data.title = title
        data.detail = detail
        data.tone = tone
        data.value = value
        return data
    }

    // MARK: 1. Entries

    @Test func entriesAreBoundedAndStayInTheirPluginsNamespace() {
        var entries = Self.jira
        // Another plugin's ID, a duplicate, a non-object and too many entries.
        entries.append(Self.entry(ContributedFigure.wallTiles, ["id": .string("other.plugin.tile"), "title": .string("Spoofed")]))
        entries.append(Self.entry(ContributedFigure.wallTiles, ["id": .string("acme.jira.open"), "title": .string("Again")]))
        entries.append(ContractContribution(owner: Self.plugin, ownerVersion: "1", point: ContributedFigure.wallTiles, system: false,
                                            value: .string("not an object")))
        for index in 0..<40 {
            entries.append(Self.entry(ContributedFigure.wallTiles, ["id": .string("acme.jira.extra\(index)"), "title": .string("Extra \(index)")]))
        }
        let registry = Self.registry(entries)
        let listed = registry.entries(of: ContributedFigure.wallTiles)
        #expect(listed.count == ContributedLimits.perPlugin)
        #expect(listed.allSatisfy { $0.id.hasPrefix("acme.jira.") && $0.pluginName == "Jira" })
        #expect(listed.map(\.id).prefix(2) == ["acme.jira.open", "acme.jira.sprint"])
        #expect(Set(listed.map(\.id)).count == listed.count)
        #expect(ContributedFigure.list(ContributedFigure.wallTiles, in: registry, limit: ContributedLimits.tiles).count == ContributedLimits.tiles)
    }

    @Test func textIsOneBoundedPlainLine() {
        #expect(ContributedText.line("  Open\nissues\u{07}\t now ", limit: 64) == "Open issues   now")
        #expect(ContributedText.line(String(repeating: "x", count: 200), limit: 16)?.count == 16)
        #expect(ContributedText.line(" \n ", limit: 16) == nil)
        let block = ContributedText.block("line one\nline two\u{1B}[31m", bytes: 64)
        #expect(block == "line one\nline two[31m")
        #expect(ContributedText.block(String(repeating: "é", count: 20_000))!.utf8.count <= ContributedLimits.insert)
    }

    @Test func aFigureKeepsOnlyItsOwnPageAndPlace() {
        var entries = Self.jira
        entries.append(Self.entry(ContributedFigure.wallTiles, ["id": .string("acme.jira.foreign"), "title": .string("Foreign"),
                                                                "page": .string("other.plugin.page"), "source": .string("other.plugin.count"),
                                                                "opens": .string("needs-you")]))
        let figures = ContributedFigure.list(ContributedFigure.wallTiles, in: Self.registry(entries), limit: 6)
        let open = figures[0], foreign = figures.first { $0.id == "acme.jira.foreign" }
        #expect(open.source?.page == Self.board && open.source?.id == "acme.jira.open_count" && open.opens == "acme.jira.board")
        #expect(foreign != nil && foreign?.source == nil && foreign?.opens == nil)
        // The source's value replaces the figure, the line and the tone; a field it leaves out stays.
        let resolved = open.resolved(Self.data(title: "12", tone: .attention))
        #expect(resolved.figure == "12" && resolved.tone == .attention && resolved.detail == nil)
        #expect(open.resolved(Self.data(title: String(repeating: "9", count: 80))).figure?.count == ContributedLimits.figure)
        let cells = ContributedToolbarReadouts.cells([resolved], offline: true)
        #expect(cells[0].value == "Offline" && cells[0].tone == .neutral)
    }

    @Test func theToolbarReadoutSlotIsOmittedWhenEmptyAndShowsAtMostThree() {
        let point = ContributedFigure.toolbarReadouts
        let withoutReadouts = Self.registry(Self.jira.filter { $0.point != point })
        #expect(!ContributedToolbarReadouts.shows(in: withoutReadouts))

        let extraReadouts = (1...3).map { index in
            Self.entry(point, ["id": .string("acme.jira.readout\(index)"), "title": .string("Readout \(index)")])
        }
        let registry = Self.registry(Self.jira + extraReadouts)
        #expect(ContributedToolbarReadouts.shows(in: registry))
        let figures = ContributedToolbarReadouts.figures(in: registry)
        #expect(figures.map(\.id) == ["acme.jira.sync", "acme.jira.readout1", "acme.jira.readout2"])
        #expect(figures.map(\.opens) == ["acme.jira.board", nil, nil])
    }

    // MARK: 2. Following a source

    @Test func aFigureFollowsItsSourceWhileShownAndStopsAfter() async throws {
        let (stream, feed) = AsyncThrowingStream<PluginPageStream.Snapshot, Error>.makeStream()
        final class Count: @unchecked Sendable { var reads = 0, commands: [(String, ContractJSON?)] = [] }
        let count = Count()
        let view = ContractPageView(page: Self.page, plugin: Self.plugin, revision: 1,
                                    sources: [ContractPageSource(dropped: 0, revision: 1, source: "acme.jira.open_count",
                                                                 value: Self.data(title: "12", tone: .attention))],
                                    title: "Board", tree: ContractPageTree(nodes: []), version: "1.2.0")
        let host = ContributionHost(api: ContributionHost.API(
            read: { _ in count.reads += 1; return view },
            events: { _ in stream },
            command: { _, command, args in count.commands.append((command, args)); return .object(["ok": .bool(true)]) }),
            pause: { _ in try await Task.sleep(for: .seconds(60)) }, open: { _ in })
        #expect(host.value(Self.board, source: "acme.jira.open_count") == nil)
        host.retain([Self.board])
        host.retain([Self.board])
        try await Self.wait { host.value(Self.board, source: "acme.jira.open_count")?.title == "12" }
        #expect(count.reads == 1)
        // The plugin updates the source: the figure follows.
        var snapshot = PluginPageStream.Snapshot()
        snapshot.apply(.source(ContractPageSource(dropped: 0, revision: 2, source: "acme.jira.open_count",
                                                  value: Self.data(title: "9", detail: "3 closed today", tone: .working))))
        feed.yield(snapshot)
        try await Self.wait { host.value(Self.board, source: "acme.jira.open_count")?.title == "9" }
        #expect(host.value(Self.board, source: "acme.jira.open_count")?.detail == "3 closed today")
        // One surface left: still followed. The last one left: the values go.
        host.release([Self.board])
        #expect(host.value(Self.board, source: "acme.jira.open_count") != nil)
        host.release([Self.board])
        #expect(host.value(Self.board, source: "acme.jira.open_count") == nil)

        // A press over the bound is not sent.
        let large = ContractJSON.object(["text": .string(String(repeating: "x", count: 20 << 10))])
        #expect(await host.send(Self.board, command: "attach", args: large) == .failure(.tooLarge))
        #expect(count.commands.isEmpty)
    }

    static func wait(_ condition: @MainActor () -> Bool) async throws {
        for _ in 0..<200 where !condition() { try await Task.sleep(for: .milliseconds(10)) }
        #expect(condition())
    }

    // MARK: 2b. Work lists on the wall

    /// A work list bound to a source the board page declares, and a tile bound to the same source.
    static var checks: [ContractContribution] {
        [
            entry("pages", ["id": .string("acme.jira.checks.page"), "title": .string("Checks"), "kind": .string("declarative"),
                            "sources": .array([.string("acme.jira.checks")])]),
            entry(ContributedWorkList.point, ["id": .string("acme.jira.checks_list"), "title": .string("Checks to review"),
                                              "page": .string("acme.jira.checks.page"), "source": .string("acme.jira.checks"),
                                              "order": .number(1)]),
        ]
    }

    static let checksPage = Page(plugin: plugin, page: "acme.jira.checks.page")

    static func row(_ id: String = "merge_candidate", title: String = "Merge candidate", state: String? = "Running",
                    tone: String? = "attention", opens: String? = "acme.jira.board", extra: [String: ContractJSON] = [:]) -> ContractJSON {
        var fields: [String: ContractJSON] = ["id": .string(id), "title": .string(title), "detail": .string("Retry policy")]
        if let state { fields["state"] = .string(state) }
        if let tone { fields["tone"] = .string(tone) }
        if let opens { fields["opens"] = .string(opens) }
        return .object(fields.merging(extra) { _, new in new })
    }

    static func rows(_ rows: [ContractJSON]) -> ContractJSON { .object(["rows": .array(rows)]) }

    @Test func aWorkListFollowsItsOwnDeclaredSourceAndReadsAClosedValue() throws {
        var entries = Self.jira + Self.checks
        // A page of another plugin, a source the page does not declare, and no title.
        entries.append(Self.entry(ContributedWorkList.point, ["id": .string("acme.jira.foreign_list"), "title": .string("Foreign"),
                                                              "page": .string("other.plugin.page"), "source": .string("other.plugin.rows")]))
        entries.append(Self.entry(ContributedWorkList.point, ["id": .string("acme.jira.undeclared"), "title": .string("Undeclared"),
                                                              "page": .string("acme.jira.checks.page"), "source": .string("acme.jira.open_count")]))
        entries.append(Self.entry(ContributedWorkList.point, ["id": .string("acme.jira.untitled"), "page": .string("acme.jira.checks.page"),
                                                              "source": .string("acme.jira.checks")]))
        let registry = Self.registry(entries)
        let lists = ContributedWorkList.list(in: registry)
        #expect(lists.map(\.id) == ["acme.jira.checks_list"])
        let list = try #require(lists.first)
        #expect(list.page == Self.checksPage && list.source == "acme.jira.checks" && list.pluginName == "Jira")

        let value = Self.rows([
            Self.row(),
            Self.row("merge_candidate", title: "Same ID again"),
            Self.row("B-2", title: "Text only", state: nil, tone: nil, opens: nil),
            Self.row("foreign", opens: "needs-you"),
            Self.row("unlisted", opens: "acme.jira.nowhere"),
            Self.row("extra", extra: ["command": .string("run")]),
            Self.row("typed", extra: ["state": .number(3)]),
            Self.row("toned", tone: "purple"),
            Self.row("long", state: String(repeating: "x", count: 17)),
            Self.row("-bad"),
            Self.row("blank", title: "  "),
        ])
        let rows = list.rows(Self.data(value: value), in: registry)
        #expect(rows.map(\.id) == ["acme.jira.checks_list/merge_candidate", "acme.jira.checks_list/B-2",
                                   "acme.jira.checks_list/foreign", "acme.jira.checks_list/unlisted"])
        #expect(rows[0].opens == "acme.jira.board" && rows[0].state == "Running" && rows[0].tone == .attention)
        #expect(rows[0].spoken(from: "Jira") == "Merge candidate, Retry policy, Running, from Jira")
        // No state, no tone and no target: a neutral text row. A target that is not the plugin's
        // own listed place leaves a text row too.
        #expect(rows[1].opens == nil && rows[1].state == nil && rows[1].tone == .neutral)
        #expect(rows[2].opens == nil && rows[3].opens == nil)
        // The value is `{"rows": [...]}` and nothing else, at most twenty rows.
        #expect(list.rows(Self.data(value: .object(["rows": .array([Self.row()]), "more": .bool(true)])), in: registry).isEmpty)
        #expect(list.rows(Self.data(value: .array([Self.row()])), in: registry).isEmpty)
        #expect(list.rows(Self.data(title: "2 / 3"), in: registry).isEmpty)
        let many = Self.rows((0..<40).map { Self.row("r\($0)") })
        #expect(list.rows(Self.data(value: many), in: registry).count == ContributedLimits.listRows)
        // What the host keeps of a followed value is the same closed list, bounded.
        #expect(ContributedText.list(many) == Self.rows((0..<ContributedLimits.listRows).map { Self.row("r\($0)") }))
        #expect(ContributedText.list(.object(["rows": .array([]), "more": .bool(true)])) == nil)
        #expect(ContributedText.list(.string("rows")) == nil)
        let kept = ContributedText.list(Self.rows([Self.row(), .string("not a row"), Self.row("big", title: String(repeating: "x", count: 300))]))
        #expect(kept == Self.rows([Self.row()]))
    }

    @Test func onlyBackFromThePlaceAPressOpenedReturnsToItsControl() {
        let left = WallContributionDeparture(runID: "R-1", key: WallContributionFocus.tile("acme.jira.x"), place: "acme.jira.board")
        #expect(left.isWayBack(from: "acme.jira.board", composing: false))
        // Another place, the wall itself and the new-run form are not the way back.
        #expect(!left.isWayBack(from: "acme.jira.other", composing: false))
        #expect(!left.isWayBack(from: LiveShell.wall, composing: false))
        #expect(!left.isWayBack(from: "acme.jira.board", composing: true))

        // Nothing is returned to without Back: a press alone, the wall showing again, or another run.
        let wall = AgentsWallNavigation()
        wall.leavesWall(from: left.key, runID: left.runID, to: left.place)
        #expect(wall.contributionReturn == nil)
        #expect(wall.takeContributionReturn(runID: left.runID) == nil)
        wall.wallShown()
        #expect(wall.contributionReturn == nil)
    }

    @Test func backFromAContributedPlaceReturnsToItsControlOnce() {
        let ui = CockpitPresentationState()
        let wall = AgentsWallNavigation()
        let tile = WallContributionFocus.tile("acme.jira.x")
        let place = "acme.jira.board"

        // An ordinary visit: no way back, and Back is not taken.
        ui.shellPlace = place
        #expect(wall.wayBack(from: place, composing: false) == nil)
        #expect(!wall.backFromContributedPlace(runID: "R-1", ui: ui))
        #expect(ui.shellPlace == place)

        // After a press: the way back holds only on the exact place.
        wall.leavesWall(from: tile, runID: "R-1", to: place)
        #expect(wall.wayBack(from: place, composing: false) == "R-1")
        #expect(wall.wayBack(from: "acme.jira.other", composing: false) == nil)
        #expect(wall.wayBack(from: place, composing: true) == nil)
        #expect(wall.backFromContributedPlace(runID: "R-1", ui: ui))
        #expect(ui.shellPlace == LiveShell.wall)
        #expect(wall.wayBack(from: place, composing: false) == nil)
        // The wall takes the return once.
        #expect(wall.takeContributionReturn(runID: "R-1")?.key == tile)
        #expect(wall.takeContributionReturn(runID: "R-1") == nil)

        // Back from another place ends the press, and the place it opened is then an ordinary visit.
        wall.leavesWall(from: tile, runID: "R-1", to: place)
        ui.shellPlace = "acme.jira.other"
        #expect(!wall.backFromContributedPlace(runID: "R-1", ui: ui))
        #expect(ui.shellPlace == "acme.jira.other")
        ui.shellPlace = place
        #expect(!wall.backFromContributedPlace(runID: "R-1", ui: ui))

        // Another run's wall comes back with nothing to return to.
        wall.leavesWall(from: tile, runID: "R-1", to: place)
        #expect(wall.backFromContributedPlace(runID: "R-2", ui: ui))
        #expect(ui.shellPlace == LiveShell.wall)
        #expect(wall.contributionReturn == nil)

        // A return the wall did not take within a second moves nothing later.
        ui.shellPlace = place
        wall.leavesWall(from: tile, runID: "R-1", to: place)
        #expect(wall.backFromContributedPlace(runID: "R-1", ui: ui))
        #expect(wall.takeContributionReturn(runID: "R-1", now: Date().addingTimeInterval(2)) == nil)
    }

    @Test func backFromAPlaceAPiPRowOpenedReturnsOnlyToThatRequestsRow() throws {
        let ui = CockpitPresentationState()
        let wall = SystemPlugins.wallNavigation(for: ui)
        let place = "acme.jira.board"
        ui.activeRequestID = "Q-018"
        ui.drafts["Q-018"] = "Wait for the merge checks"

        // The press keeps the row, its request and the run, and changes nothing of the request.
        SystemPlugins.pipRowWay(for: "Q-018", runID: "R-1", in: ui).leave("acme.jira.row", place)
        ui.shellPlace = place
        #expect(SystemPlugins.contributedWayBack(in: ui) == "R-1")
        #expect(ui.contributedRowReturn == nil)
        #expect(ui.activeRequestID == "Q-018")
        #expect(ui.drafts["Q-018"] == "Wait for the merge checks")

        // Back: the wall, a return for that request's row, and the coordinator for the window.
        #expect(wall.backFromContributedPlace(runID: "R-1", ui: ui))
        #expect(ui.shellPlace == LiveShell.wall)
        #expect(SystemPlugins.pipRowWay(for: "Q-018", runID: "R-1", in: ui).returning?.row == "acme.jira.row")
        // The PiP of a request that came after gets none.
        #expect(SystemPlugins.pipRowWay(for: "Q-019", runID: "R-1", in: ui).returning == nil)
        let back = try #require(wall.takeContributionReturn(runID: "R-1"))
        #expect(back.key == nil)
        #expect(ui.drafts["Q-018"] == "Wait for the merge checks")

        // Taken once.
        SystemPlugins.pipRowWay(for: "Q-018", runID: "R-1", in: ui).taken()
        #expect(ui.contributedRowReturn == nil)

        // With no run in the window there is no wall to return to, so the press keeps nothing.
        SystemPlugins.pipRowWay(for: "Q-018", runID: nil, in: ui).leave("acme.jira.row", place)
        ui.shellPlace = place
        #expect(SystemPlugins.contributedWayBack(in: ui) == nil)

        // A return older than a second is not acted on.
        #expect(ContributedRowReturn(request: "Q-018", row: "acme.jira.row").isFresh())
        #expect(!ContributedRowReturn(request: "Q-018", row: "acme.jira.row", at: Date().addingTimeInterval(-2)).isFresh())
    }

    @Test func theKeyboardGoesToTheNextContributedControlThenThePreviousOne() {
        let old = ["work:a", "work:b", "tile:c"]
        #expect(WindowFocusSuccessor.key(after: "work:a", in: old, surviving: ["work:b", "tile:c"]) == "work:b")
        #expect(WindowFocusSuccessor.key(after: "work:a", in: old, surviving: ["tile:c"]) == "tile:c")
        #expect(WindowFocusSuccessor.key(after: "tile:c", in: old, surviving: ["work:a", "work:b"]) == "work:b")
        #expect(WindowFocusSuccessor.key(after: "work:b", in: old, surviving: []) == nil)
        // A control that is still drawn, or was never there, moves nothing.
        #expect(WindowFocusSuccessor.key(after: "work:a", in: old, surviving: old) == nil)
        #expect(WindowFocusSuccessor.key(after: "tile:z", in: old, surviving: old) == nil)
        // A row and a tile of one contribution ID are two stops.
        #expect(WallContributionFocus.row("acme.jira.x") != WallContributionFocus.tile("acme.jira.x"))
    }

    /// One window's leaf and what a return did to it, for `WindowFocusReturn.run`.
    @MainActor final class FocusLeaf {
        var leaf: WindowFocusTarget?
        var sets: [WindowFocusTarget] = []
        var pressed = false
        var typing = false
        /// What the window does by itself before each attempt reads the leaf.
        var before: [@MainActor () -> Void] = []

        static let tile = WindowFocusTarget(plugin: "agents", key: "wall-contribution:tile:qa.build_checks")
        static let reviewer = WindowFocusTarget(plugin: "agents", key: "pane:reviewer")
        static let coordinator = WindowFocusTarget(plugin: "agents", key: "pane:coordinator")
        static let reply = WindowFocusTarget(plugin: "needs-you", key: "reply:Q-018")

        /// Runs one return to the tile with the wall's rule: a pane lands by itself, a reply does not.
        func comeBack(else fallback: WindowFocusTarget? = FocusLeaf.coordinator) async {
            await WindowFocusReturn.run(
                to: Self.tile, else: fallback,
                leaf: {
                    if !self.before.isEmpty { self.before.removeFirst()() }
                    return self.leaf
                },
                set: { self.leaf = $0; self.sets.append($0) },
                automatic: { $0.key.hasPrefix("pane:") },
                personActed: { self.pressed }, blocked: { self.typing }, delays: [1, 1, 1])
        }
    }

    /// The defect of the native run on 30171f4e: Back returned to the wall, the window gave the
    /// keyboard to the reviewer's pane by itself, and the tile the person came back to never got it.
    @Test func backsControlTakesTheKeyboardFromThePaneTheWallFocusedByItself() async {
        let tile = FocusLeaf.tile, reviewer = FocusLeaf.reviewer
        let pane: @MainActor (WindowFocusTarget) -> Bool = { $0.key.hasPrefix("pane:") }
        #expect(WindowFocusReturn.claim(tile, over: reviewer, automatic: pane, personActed: false, blocked: false) == .take)
        #expect(WindowFocusReturn.claim(tile, over: nil, automatic: pane, personActed: false, blocked: false) == .take)
        #expect(WindowFocusReturn.claim(tile, over: tile, automatic: pane, personActed: false, blocked: false) == .holds)

        // The pane had the keyboard before the first attempt.
        let early = FocusLeaf()
        early.leaf = reviewer
        await early.comeBack()
        #expect(early.leaf == tile && early.sets == [tile])

        // The pane took the keyboard after the tile had it: the tile is asked for again.
        let late = FocusLeaf()
        late.before = [{}, { late.leaf = reviewer }]
        await late.comeBack()
        #expect(late.leaf == tile && late.sets == [tile, tile])

        // A tile that never holds the keyboard leaves it to the coordinator, and only then.
        let refused = FocusLeaf()
        refused.before = [{}, { refused.leaf = nil }, { refused.leaf = nil }, { refused.leaf = nil }]
        await refused.comeBack()
        #expect(refused.leaf == FocusLeaf.coordinator)
        #expect(early.sets.contains(FocusLeaf.coordinator) == false)
    }

    @Test func backsControlNeverTakesTheKeyboardFromThePerson() async {
        let tile = FocusLeaf.tile, reviewer = FocusLeaf.reviewer
        let pane: @MainActor (WindowFocusTarget) -> Bool = { $0.key.hasPrefix("pane:") }
        // A press since Back, a text field and a reply keep the keyboard, whatever leaf has it.
        for leaf in [nil, reviewer, tile] {
            #expect(WindowFocusReturn.claim(tile, over: leaf, automatic: pane, personActed: true, blocked: false) == .yield)
            #expect(WindowFocusReturn.claim(tile, over: leaf, automatic: pane, personActed: false, blocked: true) == .yield)
        }
        #expect(WindowFocusReturn.claim(tile, over: FocusLeaf.reply, automatic: pane, personActed: false, blocked: false) == .yield)

        // The person moved to the reviewer's pane after Back: nothing is set, then or later.
        let moved = FocusLeaf()
        moved.before = [{ moved.leaf = reviewer; moved.pressed = true }]
        await moved.comeBack()
        #expect(moved.leaf == reviewer && moved.sets.isEmpty)

        // The tile had the keyboard and the person then tabbed on: it is not taken back.
        let tabbed = FocusLeaf()
        tabbed.before = [{}, { tabbed.leaf = reviewer; tabbed.pressed = true }]
        await tabbed.comeBack()
        #expect(tabbed.leaf == reviewer && tabbed.sets == [tile])

        // A request's reply got the keyboard with no press (an agent opened it): it keeps it.
        let reply = FocusLeaf()
        reply.leaf = FocusLeaf.reply
        await reply.comeBack()
        #expect(reply.leaf == FocusLeaf.reply && reply.sets.isEmpty)

        // A draft is being typed: the keyboard stays, and the coordinator is not given it either.
        let typing = FocusLeaf()
        typing.typing = true
        await typing.comeBack()
        #expect(typing.leaf == nil && typing.sets.isEmpty)

        // The run changed: the wall cancels the return, and a cancelled return sets nothing.
        let other = FocusLeaf()
        let task = Task { @MainActor in
            await WindowFocusReturn.run(to: tile, else: FocusLeaf.coordinator, leaf: { other.leaf }, set: { other.sets.append($0) },
                                        automatic: pane, personActed: { false }, blocked: { false }, delays: [200])
        }
        task.cancel()
        await task.value
        #expect(other.sets.isEmpty)
    }

    /// A return to a PiP row belongs to that row of that request. The stack can stay drawn while
    /// the request in front changes, the plugins go offline or the row leaves: the return ends,
    /// and a row with the same ID under the next request gets nothing from it.
    @Test func aRowsReturnEndsWhenItsRequestOrRowNoLongerStands() async {
        let back = ContributedRowReturn(request: "Q-018", row: "acme.jira.row")
        let scope = WindowFocusTarget(plugin: "needs-you", key: "row:")
        let drawn = ContributedRowStanding(subject: "Q-018", scope: scope, rows: ["acme.jira.row", "acme.jira.other"])
        #expect(drawn.holds(back))
        // The same row ID under another request, no rows (offline), the row gone, no focus scope.
        #expect(!ContributedRowStanding(subject: "Q-019", scope: scope, rows: ["acme.jira.row"]).holds(back))
        #expect(!ContributedRowStanding(subject: nil, scope: scope, rows: ["acme.jira.row"]).holds(back))
        #expect(!ContributedRowStanding(subject: "Q-018", scope: scope, rows: []).holds(back))
        #expect(!ContributedRowStanding(subject: "Q-018", scope: scope, rows: ["acme.jira.other"]).holds(back))
        #expect(!ContributedRowStanding(subject: "Q-018", scope: nil, rows: ["acme.jira.row"]).holds(back))
        // Another row that arrives, or leaves, is a passive update: the return's row still stands.
        #expect(ContributedRowStanding(subject: "Q-018", scope: scope, rows: ["acme.jira.row"]).holds(back))
        #expect(ContributedRows.opening(ContributedFigure.pipRows, limit: ContributedLimits.rows, in: nil).isEmpty)

        // The way asks which request the PiP shows when it is asked, not when it was built.
        let ui = CockpitPresentationState()
        var shown: String? = "Q-018"
        let way = SystemPlugins.pipRowWay(for: "Q-018", runID: "R-1", in: ui, shown: { shown })
        #expect(way.subject == "Q-018" && way.isCurrent())
        shown = "Q-019"
        #expect(!way.isCurrent())
        shown = nil
        #expect(!way.isCurrent())

        // The request changed between two attempts: the row had the keyboard once and is not
        // asked for again, though the window gave the keyboard to another leaf since.
        let stale = FocusLeaf()
        var stands = true
        stale.before = [{}, { stands = false; stale.leaf = FocusLeaf.reviewer }]
        await WindowFocusReturn.run(
            to: FocusLeaf.tile, leaf: { if !stale.before.isEmpty { stale.before.removeFirst()() }; return stale.leaf },
            set: { stale.leaf = $0; stale.sets.append($0) }, automatic: { $0.key.hasPrefix("pane:") },
            personActed: { false }, blocked: { !stands }, delays: [1, 1, 1])
        #expect(stale.leaf == FocusLeaf.reviewer && stale.sets == [FocusLeaf.tile])

        // It changed before the first attempt: nothing is set at all.
        let early = FocusLeaf()
        await WindowFocusReturn.run(to: FocusLeaf.tile, leaf: { early.leaf }, set: { early.sets.append($0) },
                                    automatic: { _ in true }, personActed: { false }, blocked: { true }, delays: [1, 1, 1])
        #expect(early.sets.isEmpty)
    }

    /// The wall scrolls to Back's control only when the control may take the keyboard: the same
    /// claim decides both. A return that yields moves neither the keyboard nor the wall.
    @Test func theWallScrollsToBacksControlOnlyWhenItMayTakeTheKeyboard() {
        let tile = FocusLeaf.tile
        let pane: @MainActor (WindowFocusTarget) -> Bool = { $0.key.hasPrefix("pane:") }
        func goesOn(over leaf: WindowFocusTarget?, personActed: Bool = false, blocked: Bool = false) -> Bool {
            WindowFocusReturn.claim(tile, over: leaf, automatic: pane, personActed: personActed, blocked: blocked).goesOn
        }
        // No leaf, a pane the wall focused by itself, and the control itself: the wall may scroll.
        #expect(goesOn(over: nil) && goesOn(over: FocusLeaf.reviewer) && goesOn(over: tile))
        // A reply, a draft being typed and a press or a move away since Back: it does not.
        #expect(!goesOn(over: FocusLeaf.reply))
        #expect(!goesOn(over: FocusLeaf.reviewer, blocked: true))
        #expect(!goesOn(over: nil, personActed: true))
    }

    /// Leaving the app after Back ends the return. An app that never was active has nothing to
    /// leave, so a return that runs in the background is not stopped.
    @Test func leavingTheAppAfterBackEndsTheReturn() {
        let watch = WindowFocusPressWatch()
        defer { watch.stop() }
        #expect(!watch.personActed)
        NotificationCenter.default.post(name: NSApplication.didResignActiveNotification, object: nil)
        #expect(watch.personActed)

        let stopped = WindowFocusPressWatch()
        stopped.stop()
        NotificationCenter.default.post(name: NSApplication.didResignActiveNotification, object: nil)
        #expect(!stopped.personActed)
    }

    // MARK: 3. Result renderers

    static func source(tool: String?, result: String, failed: Bool = false) -> ActivityResultSource {
        var wire = Wire()
        let arguments = tool.map { #"{"id":"\#($0)","version":1,"arguments":{"query":"login bug"}}"# }
        wire.call(tool == nil ? "Bash" : "commander_call_tool", detail: arguments, result: failed ? nil : result, error: failed ? result : nil)
        let entries = CommanderActivity.annotate(wire.entries, live: CommanderLiveState())
        let entry = entries.first { if case .tool = $0.kind { true } else { false } }!
        let step = ActivityStep(id: entry.id, entries: [entry], state: failed ? .failed : .done, sentence: ActivitySentence("call"))
        return ActivityResultSource(entry: entry, step: step, record: nil)
    }

    static func declared(_ tool: String?, _ result: String, registry: ContributionRegistry = registry(), failed: Bool = false)
        -> (renderer: ResultRenderer, drawing: ResultRenderer.Drawing)? {
        let source = source(tool: tool, result: result, failed: failed)
        return ActivityResultView.declared(source, payload: ResultPayload.read(source.resultText, cut: source.resultCut),
                                           failed: source.failure != nil, registry: registry)
    }

    static let issues = #"{"issues":[{"key":"RELAY-12","summary":"Retry budget is off by one","status":"open"},{"key":"RELAY-9","summary":"Login fails after sleep","status":"in progress"}],"total":2}"#

    @Test func aPluginToolsResultDrawsInItsDeclaredShape() throws {
        let table = try #require(Self.declared("acme.jira.search", Self.issues))
        guard case .table(let items, let columns, let labels) = table.drawing else { Issue.record("not a table"); return }
        #expect(items.count == 2 && columns == ["key", "summary", "status"] && labels == ["key": "Issue"])
        #expect(table.renderer.pluginName == "Jira" && table.renderer.placed == ["issues"])
        let source = Self.source(tool: "acme.jira.search", result: Self.issues)
        #expect(source.extensionTool == "acme.jira.search")
        let selection = ActivityResultView.selection(source, payload: ResultPayload.read(source.resultText), failed: false, declared: table.renderer)
        #expect(selection.remaining == ["total"])

        let links = try #require(Self.declared("acme.jira.links", #"{"links":[{"title":"RELAY-12","url":"https://issues.example.com/RELAY-12","note":"Open"},{"title":"Runbook","url":"file:///etc/passwd"},{"title":"Script","url":"javascript:alert(1)"}]}"#))
        guard case .links(let rows, _) = links.drawing else { Issue.record("not links"); return }
        #expect(rows.count == 3 && rows[0].url?.host() == "issues.example.com" && rows[0].detail == "Open")
        // Only an https address is a link. Anything else is drawn as text.
        #expect(rows[1].url == nil && rows[2].url == nil)

        let diff = try #require(Self.declared("acme.jira.revision", #"{"field":"description","old":"one\ntwo\n","new":"one\nthree\n"}"#))
        guard case .diff(let changes) = diff.drawing else { Issue.record("not a diff"); return }
        #expect(changes.blocks.count == 1 && changes.blocks[0].path == "description")
        #expect(changes.blocks[0].counts.map { $0.added == 1 && $0.removed == 1 } == true)

        let tree = try #require(Self.declared("acme.jira.tree", #"{"epics":[{"summary":"Relay","status":"open","children":[{"summary":"Retry budget","children":[]},{"summary":"Backoff"}]}]}"#))
        guard case .tree(let nodes, let more) = tree.drawing else { Issue.record("not a tree"); return }
        #expect(nodes.map(\.depth) == [0, 1, 1] && nodes[0].hasChildren && nodes[0].detail == "open" && more == 0)
    }

    @Test func aResultThatDoesNotFitKeepsCommandersOwnShape() {
        // The list is missing, a column no row holds, a failure, a refusal, and another tool.
        #expect(Self.declared("acme.jira.search", #"{"error":"nothing"}"#) == nil)
        #expect(Self.declared("acme.jira.search", #"{"issues":[{"id":1}]}"#) == nil)
        #expect(Self.declared("acme.jira.search", "boom", failed: true) == nil)
        #expect(Self.declared("acme.jira.search", #"{"refused":{"by":"hook","reason":"no"}}"#) == nil)
        #expect(Self.declared(nil, Self.issues) == nil)
        #expect(Self.declared("other.tool.search", Self.issues) == nil)
        // A renderer for a tool the plugin does not list is never used.
        var entries = Self.jira
        entries.append(Self.entry(ResultRenderer.point, ["tool": .string("acme.jira.ghost"), "shape": .string("key_value")]))
        entries.append(Self.entry(ResultRenderer.point, ["tool": .string("commander.result"), "shape": .string("key_value")]))
        #expect(Self.declared("acme.jira.ghost", #"{"a":1}"#, registry: Self.registry(entries)) == nil)
        #expect(ResultRenderer.renderer(for: "commander.result", in: Self.registry(entries)) == nil)
        // A shape without the bindings it needs is no renderer.
        let bad = ContributedEntry(plugin: Self.plugin, pluginName: "Jira", id: "acme.jira.search",
                                   fields: ["tool": .string("acme.jira.search"), "shape": .string("diff")])
        #expect(ResultRenderer(entry: bad) == nil)
        #expect(ResultRenderer.https("http://example.com") == nil && ResultRenderer.https("https://user:pw@example.com") == nil)
    }

    @Test func aDeclaredTreeAndLinkListAreBounded() throws {
        func nest(_ depth: Int) -> String { depth == 0 ? "[]" : #"[{"summary":"n\#(depth)","children":\#(nest(depth - 1))}]"# }
        let deep = try #require(Self.declared("acme.jira.tree", #"{"epics":\#(nest(12))}"#))
        guard case .tree(let rows, let more) = deep.drawing else { Issue.record("not a tree"); return }
        #expect(rows.count == ResultRenderer.Limits.treeDepth && more == 1)
        let many = (0..<80).map { #"{"title":"L\#($0)","url":"https://example.com/\#($0)"}"# }.joined(separator: ",")
        let links = try #require(Self.declared("acme.jira.links", #"{"links":[\#(many)]}"#))
        guard case .links(let shown, let hidden) = links.drawing else { Issue.record("not links"); return }
        #expect(shown.count == ResultRenderer.Limits.links && hidden == 30)
    }

    // MARK: 4. Tool kinds

    static func call(_ tool: String, query: String) -> CommanderCall {
        var wire = Wire()
        wire.call("commander_call_tool", detail: #"{"id":"\#(tool)","version":1,"arguments":{"query":"\#(query)"}}"#, result: "{}")
        let entries = CommanderActivity.annotate(wire.entries, live: CommanderLiveState())
        return entries.compactMap { CommanderCall(entry: $0) }.first!
    }

    @Test func aToolKindRewordsItsOwnToolsCall() {
        let kinds = ToolKindCatalog(registry: Self.registry())
        let words = ActivityWords.commander(Self.call("acme.jira.search", query: "login bug"), kinds: kinds)
        #expect(words.done.plain == "Searched Jira for login bug" && words.running.plain == "Searching Jira for login bug")
        #expect(words.failed.plain == "Couldn’t search Jira for login bug" && words.phrase?.key == "search")
        // Without the catalog, and for a tool no plugin gives a kind, the line is as before.
        #expect(ActivityWords.commander(Self.call("acme.jira.search", query: "x")).done.plain == "Called extension acme.jira.search")
        #expect(ActivityWords.commander(Self.call("acme.jira.links", query: "x"), kinds: kinds).done.plain == "Called extension acme.jira.links")
        // A kind for a tool the plugin does not list is dropped.
        var entries = Self.jira
        entries.append(Self.entry(ToolKind.point, ["tool": .string("acme.jira.ghost"), "kind": .string("read"), "running": .string("a"),
                                                   "done": .string("b"), "failed": .string("c")]))
        entries.append(Self.entry(ToolKind.point, ["tool": .string("acme.jira.links"), "kind": .string("dance"), "running": .string("a"),
                                                   "done": .string("b"), "failed": .string("c")]))
        let catalog = ToolKindCatalog(registry: Self.registry(entries))
        #expect(catalog.kind(for: "acme.jira.ghost") == nil && catalog.kind(for: "acme.jira.links") == nil)
        // The subject is masked when the transcript hides secrets.
        let call = Self.call("acme.jira.search", query: "token sk-abcdefghijklmnopqrstuvwxyz0123456789")
        #expect(ActivityWords.commander(call, kinds: kinds).done.plain.contains("sk-abcdefghijklmnopqrstuvwxyz0123456789"))
        #expect(!ActivityWords.commander(call, kinds: kinds, hidesSecrets: true).done.plain.contains("sk-abcdefghijklmnopqrstuvwxyz0123456789"))
    }

    // MARK: 5. The message box

    @Test func anAttachmentSourceNeedsAGrantAndResolvesIntoTheMessage() async {
        let registry = Self.registry()
        #expect(ComposerAttachmentSource.list(in: registry, granted: []).isEmpty)
        #expect(ComposerSlashCommand.list(in: registry, granted: ["other.plugin"]).isEmpty)
        let sources = ComposerAttachmentSource.list(in: registry, granted: [Self.plugin])
        #expect(sources.map(\.title) == ["Jira issue"] && sources[0].page == Self.board && sources[0].command == "attach_issue")
        var offline = registry
        offline.thirdPartyIsOffline = true
        #expect(ComposerAttachmentSource.list(in: offline, granted: [Self.plugin]).isEmpty)

        // The fixture plugin: a picker for a query, an attachment for a choice.
        let host = ContributionHost(fixture: [:], granted: [Self.plugin]) { _, command, args in
            guard command == "attach_issue" else { return .object([:]) }
            if case .string(let choice)? = args?.objectValue?["choice"] {
                return .object(["attachment": .object(["title": .string("Jira \(choice)"),
                                                       "text": .string("\(choice): Retry budget is off by one\nStatus: open")])])
            }
            return .object(["choices": .array([.object(["id": .string("RELAY-12"), "title": .string("RELAY-12"),
                                                        "detail": .string("Retry budget is off by one")])])])
        }
        let first = await host.send(sources[0].page, command: sources[0].command, args: .object(["query": .string("retry")]))
        guard case .success(let picker) = first, case .choices(let choices) = ComposerSourceAnswer.read(picker, fallbackTitle: "Jira issue") else {
            Issue.record("no picker"); return
        }
        #expect(choices == [ComposerChoice(id: "RELAY-12", title: "RELAY-12", detail: "Retry budget is off by one")])
        let second = await host.send(sources[0].page, command: sources[0].command, args: .object(["choice": .string(choices[0].id)]))
        guard case .success(let resolved) = second,
              case .attachment(let title, let text) = ComposerSourceAnswer.read(resolved, fallbackTitle: "Jira issue") else {
            Issue.record("no attachment"); return
        }
        let attachment = ComposerAttachment(title: title, text: text, pluginName: "Jira")
        // The prompt the worker is sent: the person's text, then the attachment under its own line.
        #expect(ComposerDraft.message(text: "Fix this one first.", attachments: [attachment])
                == "Fix this one first.\n\n[Jira RELAY-12, added from the plugin Jira]\nRELAY-12: Retry budget is off by one\nStatus: open")
        #expect(ComposerDraft.message(text: "  ", attachments: [attachment]).hasPrefix("[Jira RELAY-12"))
        #expect(ComposerDraft.message(text: "as written ", attachments: []) == "as written ")
        // An answer is cut to its bounds, and one with neither part adds nothing.
        let huge = ContractJSON.object(["attachment": .object(["text": .string(String(repeating: "a", count: 64 << 10))])])
        guard case .attachment(let fallback, let cut) = ComposerSourceAnswer.read(huge, fallbackTitle: "Jira issue") else { Issue.record("cut"); return }
        #expect(fallback == "Jira issue" && cut.utf8.count == ContributedLimits.insert)
        #expect(ComposerSourceAnswer.read(.object(["html": .string("<b>x</b>")]), fallbackTitle: "x") == .nothing)
    }

    @Test func aSlashCommandMatchesWhatWasTypedAndBecomesText() {
        let commands = ComposerSlashCommand.list(in: Self.registry(), granted: [Self.plugin])
        #expect(commands.map(\.name) == ["triage", "jira"])
        #expect(ComposerSlashCommand.matching("/", in: commands).count == 2)
        #expect(ComposerSlashCommand.matching("/tr", in: commands).map(\.name) == ["triage"])
        #expect(ComposerSlashCommand.matching("/jira RELAY-12", in: commands).map(\.name) == ["jira"])
        #expect(ComposerSlashCommand.matching("/jir RELAY-12", in: commands).isEmpty)
        #expect(ComposerSlashCommand.matching("see /triage", in: commands).isEmpty)
        #expect(ComposerSlashCommand.matching("/usr/bin/env", in: commands).isEmpty)
        #expect(ComposerSlashCommand.matching("/tr\nmore", in: commands).isEmpty)
        #expect(ComposerSlashCommand.typed("/jira  RELAY-12 now")?.rest == "RELAY-12 now")
        guard case .expands(let text) = commands[0].effect else { Issue.record("expands"); return }
        #expect(text.hasPrefix("Triage this Jira issue"))
        #expect(commands[1].effect == .asks(page: Self.board, command: "find_issue"))
        #expect(ComposerSlashCommand.insert(from: .object(["insert": .string("RELAY-12: Retry budget")])) == "RELAY-12: Retry budget")
        #expect(ComposerSlashCommand.insert(from: .object(["insert": .number(4)])) == nil)
    }

    // MARK: 6. Context actions

    @Test func aContextActionIsOfferedOnItsSubjectAndSendsItsIDOnly() async {
        let registry = Self.registry()
        #expect(ContributedAction.list(for: .worker("w-1"), in: registry).map(\.title) == ["Link to a Jira issue"])
        #expect(ContributedAction.list(for: .run("r-1"), in: registry).isEmpty)
        // A place and a tool result get only their own plugin's actions.
        #expect(ContributedAction.list(for: .place("acme.jira.board"), in: registry).map(\.title) == ["Pin this board"])
        #expect(ContributedAction.list(for: .place("needs-you"), in: registry).isEmpty)
        #expect(ContributedAction.list(for: .toolResult(worker: "w-1", tool: "acme.jira.search"), in: registry).count == 1)
        #expect(ContributedAction.list(for: .toolResult(worker: "w-1", tool: "other.tool"), in: registry).isEmpty)

        final class Sent: @unchecked Sendable { var args: [ContractJSON?] = []; var opened: [String] = [] }
        let sent = Sent()
        let host = ContributionHost(fixture: [:], answer: { _, _, args in
            sent.args.append(args)
            return .object([:])
        }, open: { sent.opened.append($0) })
        let action = ContributedAction.list(for: .worker("w-1"), in: registry)[0]
        #expect(await host.perform(action, on: .worker("w-1")) == nil)
        #expect(sent.args == [.object(["worker": .string("w-1")])] && sent.opened == ["acme.jira.board"])
        #expect(ContributedAction.Subject.toolResult(worker: "w-1", tool: "acme.jira.search").args
                == .object(["worker": .string("w-1"), "tool": .string("acme.jira.search")]))
        // With the service offline no action is offered.
        var offline = registry
        offline.thirdPartyIsOffline = true
        #expect(ContributedActionItems.actions(.worker("w-1"), offline, host).isEmpty)
    }

    // MARK: 7. Links, open handlers, search and onboarding

    @Test func aLinkIsParsedStrictlyAndOpensNothingByItself() async throws {
        let registry = Self.registry()
        let link = try #require(ContributedLink(url: URL(string: "agentcommander://plugin/acme.jira/issue?item=RELAY-12")!))
        #expect(link.plugin == "acme.jira" && link.name == "issue" && link.item == "RELAY-12")
        for refused in ["agentcommander://plugin/acme.jira/issue?item=1&then=run", "agentcommander://plugin/acme.jira/issue/more",
                        "agentcommander://plugin/acme.jira/Issue", "agentcommander://plugin/jira/issue", "agentcommander://plugin/acme.jira",
                        "agentcommander://user@plugin/acme.jira/issue", "agentcommander://plugin/acme.jira/issue#frag",
                        "agentcommander://needs-you?request=1", "https://plugin/acme.jira/issue",
                        "agentcommander://plugin/acme.jira/../issue", "agentcommander://plugin/acme.jira/issue?item=" + String(repeating: "x", count: 4000)] {
            #expect(ContributedLink(url: URL(string: refused)!) == nil, "\(refused)")
        }
        let long = try #require(ContributedLink(url: URL(string: "agentcommander://plugin/acme.jira/issue?item=" + String(repeating: "x", count: 600))!))
        #expect(long.item?.count == ContributedLimits.item)

        let handler = try #require(link.handler(in: registry))
        #expect(handler.id == "acme.jira.issue" && handler.plugin == Self.plugin && handler.place == "acme.jira.board")
        #expect(handler.target?.page == Self.board && handler.target?.command == "open_issue")
        // A link to a handler the plugin did not offer to links, or to a plugin that is gone, opens nothing.
        #expect(ContributedLink(url: URL(string: "agentcommander://plugin/acme.jira/board")!)?.handler(in: registry) == nil)
        #expect(link.handler(in: Self.registry([])) == nil)

        // The router only carries the link to the window. Nothing is opened or sent.
        enum Event: Equatable {
            case open(String)
            case command(Page, String, ContractJSON?)
        }
        final class Seen: @unchecked Sendable { var events: [Event] = []; var asked: [ContributedLink] = [] }
        let seen = Seen()
        let host = ContributionHost(fixture: [:], answer: { page, command, args in
            seen.events.append(.command(page, command, args))
            return .object([:])
        }, open: { seen.events.append(.open($0)) })
        let router = CommanderWindowRouter(present: {})
        router.open(link)
        #expect(router.waitingPluginLink == link)
        router.attach({ seen.events.append(.open($0.place)) }, ask: {
            seen.asked.append($0)
            host.pendingLink = $0
        })
        #expect(seen.asked == [link] && router.waitingPluginLink == nil)
        #expect(host.pendingLink == link && seen.events.isEmpty)

        host.pendingLink = nil
        router.open(link)
        #expect(seen.asked == [link, link] && router.waitingPluginLink == nil)
        #expect(host.pendingLink == link && seen.events.isEmpty)
        host.pendingLink = nil
        #expect(seen.events.isEmpty)

        // Only Open does: the place shows, then the item is sent.
        router.open(link)
        let itemToOpen = try #require(host.pendingLink).item
        host.pendingLink = nil
        #expect(await host.open(handler, item: itemToOpen) == nil)
        #expect(seen.events == [.open("acme.jira.board"),
                                .command(Self.board, "open_issue", .object(["item": .string("RELAY-12")]))])
    }

    @Test func anOpenHandlerNavigatesWithoutSendingWhenTheItemOrCommandIsMissing() async throws {
        let navigateOnly = Self.entry(ContributedOpenHandler.point, ["id": .string("acme.jira.navigate"), "title": .string("Jira board"),
                                                                    "place": .string("acme.jira.board"), "page": .string(Self.page)])
        let registry = Self.registry(Self.jira + [navigateOnly])
        let link = try #require(ContributedLink(url: URL(string: "agentcommander://plugin/acme.jira/issue")!))
        let handler = try #require(link.handler(in: registry))
        let board = try #require(ContributedOpenHandler.find("acme.jira.navigate", plugin: Self.plugin, in: registry))
        #expect(link.item == nil && handler.target?.command == "open_issue" && board.target == nil)

        final class Seen: @unchecked Sendable { var sent = 0; var opened: [String] = [] }
        let seen = Seen()
        let host = ContributionHost(fixture: [:], answer: { _, _, _ in
            seen.sent += 1
            return .object([:])
        }, open: { seen.opened.append($0) })
        #expect(await host.open(handler, item: link.item) == nil)
        #expect(await host.open(board, item: "RELAY-12") == nil)
        #expect(seen.opened == ["acme.jira.board", "acme.jira.board"] && seen.sent == 0)
    }

    @Test func aSearchProviderAndAnOnboardingStepAreRead() async {
        let registry = Self.registry()
        let providers = ContributedSearchProvider.list(in: registry)
        #expect(providers.map(\.title) == ["Jira issues"] && providers[0].handler.id == "acme.jira.issue")
        final class Asked: @unchecked Sendable { var queries: [ContractJSON?] = [] }
        let asked = Asked()
        let host = ContributionHost(fixture: [Self.board: ["acme.jira.signed_in": Self.data(value: .bool(true))]]) { _, _, args in
            asked.queries.append(args)
            let rows = (0..<40).map { ContractJSON.object(["id": .string("RELAY-\($0)"), "title": .string("Issue \($0)"),
                                                           "item": .string("RELAY-\($0)")]) }
            return .object(["results": .array(rows + [.object(["title": .string("no id")])])])
        }
        #expect(await host.search(providers[0], query: "   ") == .success([]))
        #expect(asked.queries.isEmpty)
        guard case .success(let results) = await host.search(providers[0], query: String(repeating: "q", count: 900)) else { Issue.record("search"); return }
        #expect(results.count == ContributedLimits.results && results[0].item == "RELAY-0")
        #expect(asked.queries.first??.objectValue?["query"]?.stringValue?.count == ContributedLimits.query)

        let steps = ContributedOnboardingStep.list(in: registry)
        #expect(steps.map(\.title) == ["Sign in to Jira", "Choose a Jira project"])
        #expect(steps[0].isDone(host.value(steps[0].source)) && !steps[1].isDone(host.value(steps[1].source)))
        #expect(!steps[0].isDone(Self.data(value: .string("true"))))
    }

    // MARK: 8. The Installed list

    @Test func theInstalledListIsReadAgainWhenTheContributingPluginsChange() async {
        let mirror = ContributionMirror(system: ContributionRegistry(system: []))
        let system = ContractContribution(owner: "commander.plugins", ownerVersion: "", point: "routes", system: true,
                                          value: .object(["path": .string("/v1/plugins")]))
        mirror.apply(ContractContributionSnapshot(contributions: [system], revision: 1))
        let before = ContributorListRead(generation: 4, contributors: mirror.contributors)
        #expect(mirror.contributors.isEmpty)
        // `agentctl plugin install` ran outside the app: the registry's stream shows the plugin.
        mirror.apply(ContractContributionSnapshot(contributions: [system] + Self.jira, revision: 2))
        let installed = ContributorListRead(generation: 4, contributors: mirror.contributors)
        #expect(mirror.contributors == ["acme.jira 1.2.0"] && installed != before)
        // Another frame with the same plugins is not a reason to read again.
        mirror.apply(ContractContributionSnapshot(contributions: [system] + Self.jira.reversed(), revision: 3))
        #expect(ContributorListRead(generation: 4, contributors: mirror.contributors) == installed)
        // An update and a removal each are.
        var updated = Self.jira
        for index in updated.indices { updated[index].ownerVersion = "1.3.0" }
        mirror.apply(ContractContributionSnapshot(contributions: updated, revision: 4))
        #expect(mirror.contributors == ["acme.jira 1.3.0"])
        mirror.apply(ContractContributionSnapshot(contributions: [system], revision: 5))
        #expect(mirror.contributors.isEmpty)

        // The window's task runs `follow()` again for each new value: the list then holds the plugin.
        final class Lists: @unchecked Sendable { var next = [Plugin]() ; var reads = 0 }
        let lists = Lists()
        let feed = PluginFeed(api: PluginAPI(
            list: { lists.reads += 1; return PluginInventory(plugins: lists.next) },
            grant: { _, _, _, _ in PluginInventory() }, revoke: { _, _ in PluginInventory() }, log: { _ in PluginLog() },
            setEnabled: { _, _ in PluginInventory() }))
        await feed.follow()
        #expect(feed.plugins.isEmpty && lists.reads == 1)
        lists.next = [Plugin(id: Self.plugin, name: "Jira")]
        await feed.follow()
        #expect(feed.plugins.map(\.id) == [Self.plugin] && lists.reads == 2)
    }

    // MARK: Pictures

    @Test(.enabled(if: pluginSurfaceRenderDirectory != nil)) func drawsTheContributedSurfaces() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginSurfaceRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let mirror = Self.mirror()
        let values: [Page: [String: ContractPageData]] = [Self.board: [
            "acme.jira.open_count": Self.data(title: "12", detail: "3 opened today", tone: .attention),
            "acme.jira.signed_in": Self.data(value: .bool(true)),
        ]]
        let host = ContributionHost(fixture: values, granted: [Self.plugin])
        let updated = ContributionHost(fixture: [Self.board: ["acme.jira.open_count": Self.data(title: "9", detail: "3 closed today", tone: .working)]],
                                       granted: [Self.plugin])
        let offline = Self.mirror()
        offline.markOffline()

        for id in ThemeID.builtIn {
            let theme = Theme.named(id)
            func write(_ view: some View, _ name: String, _ size: CGSize, mirror: ContributionMirror = mirror,
                       host: ContributionHost = host) async throws {
                try await ShellRenderTests.write(ThemeCanvas { view }.environment(mirror).environment(host), name, theme: theme, to: folder, size: size)
            }
            // 6.10 The wall's band: plugin tiles alone, after an update, with remote work, offline.
            // The wall's footer as Agents orders it: the network's band, the work lists, the tiles.
            func band(_ wall: WallLiveWork = WallLiveWork()) -> some View {
                VStack(spacing: 0) {
                    WallRemoteBand(workers: wall.remoteWorkers, work: wall.work, now: wall.now, zoom: { _ in }, openHandoffs: {}, openWork: { _ in })
                    WallContributedBand()
                }
                .padding(24).frame(maxHeight: .infinity, alignment: .top)
            }
            try await write(band(), "wall-tiles", CGSize(width: 900, height: 180))
            try await write(band(), "wall-tiles-updated", CGSize(width: 900, height: 180), host: updated)
            try await write(band(WallSample.work()), "wall-tiles-with-remote-work", CGSize(width: 900, height: 520))
            try await write(band(), "wall-tiles-offline", CGSize(width: 900, height: 180), mirror: offline)
            // 6.10 A work list between the reviews and the tiles: running, passed, and offline.
            let checks = Self.mirror(Self.jira + Self.checks)
            let checksOffline = Self.mirror(Self.jira + Self.checks)
            checksOffline.markOffline()
            func list(_ state: String, _ tone: String) -> ContributionHost {
                var pages = values
                pages[Self.checksPage] = ["acme.jira.checks": Self.data(title: state == "Passed" ? "3 / 3" : "2 / 3",
                                                                        tone: ContractTone(rawValue: tone),
                                                                        value: Self.rows([Self.row(state: state, tone: tone)]))]
                return ContributionHost(fixture: pages, granted: [Self.plugin])
            }
            try await write(band(WallSample.work()), "wall-work-list", CGSize(width: 900, height: 620), mirror: checks, host: list("Running", "attention"))
            try await write(band(WallSample.work()), "wall-work-list-updated", CGSize(width: 900, height: 620), mirror: checks, host: list("Passed", "working"))
            try await write(band(WallSample.work()), "wall-work-list-offline", CGSize(width: 900, height: 620), mirror: checksOffline,
                            host: list("Running", "attention"))
            // 6.10 The PiP's rows, as they sit under a request.
            try await write(ContributedRows().padding(16).frame(maxHeight: .infinity, alignment: .top), "pip-rows", CGSize(width: 420, height: 90))
            // 6.13 Toolbar readouts, the link sheet, and the two provisional lists.
            try await write(HStack { Spacer(); ContributedToolbarReadouts() }.padding(12), "toolbar-readouts", CGSize(width: 520, height: 64))
            let link = try #require(ContributedLink(url: URL(string: "agentcommander://plugin/acme.jira/issue?item=RELAY-12")!))
            let handler = link.handler(in: mirror.registry)
            try await write(ContributedLinkSheet(link: link, handler: handler, placeTitle: "Board", open: {}, close: {}),
                            "link-sheet", CGSize(width: 440, height: 300))
            try await write(ContributedLinkSheet(link: link, handler: nil, placeTitle: nil, open: {}, close: {}),
                            "link-sheet-unhandled", CGSize(width: 440, height: 200))
            let found = [ContributedSearchResult(id: "RELAY-12", title: "RELAY-12", detail: "Retry budget is off by one", item: "RELAY-12"),
                         ContributedSearchResult(id: "RELAY-9", title: "RELAY-9", detail: "Login fails after sleep", item: "RELAY-9")]
            try await write(ContributedSearchPanel(providers: ContributedSearchProvider.list(in: mirror.registry), host: host,
                                                   query: "retry", results: found)
                                .padding(20).frame(maxHeight: .infinity, alignment: .top),
                            "search-provisional", CGSize(width: 640, height: 220))
            try await write(ContributedOnboardingList(steps: ContributedOnboardingStep.list(in: mirror.registry), host: host)
                                .padding(20).frame(maxHeight: .infinity, alignment: .top),
                            "onboarding-provisional", CGSize(width: 640, height: 160))

            // 6.11 The Pretty message box: the plugin menu, slash commands, a picker, an attachment.
            func box(_ preview: ComposerPreview? = nil) -> some View {
                PrettyComposer(workerName: "reader", isWorking: false, send: { _ in true }, preview: preview)
                    .frame(maxHeight: .infinity, alignment: .bottom).background(Term.background)
            }
            let sources = ComposerAttachmentSource.list(in: mirror.registry, granted: [Self.plugin])
            let attachment = ComposerAttachment(title: "Jira RELAY-12", text: "RELAY-12: Retry budget is off by one\nStatus: open", pluginName: "Jira")
            try await write(box(), "composer-plugin-menu", CGSize(width: 720, height: 130))
            try await write(box(ComposerPreview(text: "/")), "composer-slash-commands", CGSize(width: 720, height: 200))
            try await write(box(ComposerPreview(text: "retry", picker: (sources[0], [
                ComposerChoice(id: "RELAY-12", title: "RELAY-12", detail: "Retry budget is off by one"),
                ComposerChoice(id: "RELAY-9", title: "RELAY-9", detail: "Login fails after sleep")]))),
                            "composer-source-picker", CGSize(width: 720, height: 260))
            try await write(box(ComposerPreview(text: "Fix this one first.", attachments: [attachment])), "composer-attachment",
                            CGSize(width: 720, height: 170))

            // 6.9 Pretty: each declared shape, and the reworded call line. Pretty only.
            func transcript(_ tool: String, _ query: String, _ result: String, _ name: String, height: CGFloat = 420) async throws {
                var wire = Wire()
                wire.user("Check Jira.")
                wire.call("commander_call_tool", detail: #"{"id":"\#(tool)","version":1,"arguments":{"query":"\#(query)"}}"#, result: result)
                wire.say("Done.")
                let entries = CommanderActivity.annotate(wire.entries, live: CommanderLiveState())
                var open: [String] = []
                for item in ActivityConversation.items(ConversationActivity.items(TranscriptEntry.displayed(entries))) {
                    if case .group(let group) = item { open += [group.id] + group.lines.map(\.id) }
                }
                let size = CGSize(width: 820, height: height)
                try await ShellRenderTests.write(PrettyRenderTests.console(entries, density: .regular, open: open, size: size)
                                                    .environment(mirror).environment(host),
                                                 name, theme: theme, to: folder, size: size)
            }
            try await transcript("acme.jira.search", "retry budget", Self.issues, "result-table")
            try await transcript("acme.jira.links", "retry", #"{"links":[{"title":"RELAY-12 Retry budget is off by one","url":"https://issues.example.com/RELAY-12","note":"Open, assigned to you"},{"title":"Runbook: retries","url":"https://docs.example.com/retries"},{"title":"Local note (not a web link)","url":"file:///tmp/note.txt"}]}"#, "result-link-list")
            try await transcript("acme.jira.revision", "RELAY-12", #"{"field":"description","old":"Retry budget is 3.\nBackoff doubles each time.\n","new":"Retry budget is 4.\nBackoff doubles each time.\nJitter is added.\n"}"#, "result-diff", height: 460)
            try await transcript("acme.jira.tree", "epics", #"{"epics":[{"summary":"Relay hardening","status":"open","children":[{"summary":"Retry budget","status":"in review","children":[{"summary":"Off-by-one in the counter","status":"open"}]},{"summary":"Backoff jitter","status":"done"}]},{"summary":"Sign-in","status":"open","children":[]}]}"#, "result-tree", height: 460)
        }
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("wall-tiles-console.png").path))
    }
}
