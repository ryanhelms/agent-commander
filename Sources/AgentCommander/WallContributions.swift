import AppKit
import SwiftUI

// ATOMIC LEVEL: Values and organisms (coordinator wall, what plugins add to it).
// The Agents plugin owns two points on its wall (plugin platform, item 6.10): `wall.work_lists`
// and `wall.tiles`. Agents places both in the wall's own scroll, after the network's remote
// workers and "Reviews and fan-outs": each plugin work list in a group of its own, then the
// "From plugins" tiles last. A plugin sends values, never a view.
//
//   WallContributionFocus   the keys of the wall's contributed keyboard stops
//   ContributedWorkList     one `wall.work_lists` entry: a title and the page source it follows
//   ContributedWorkRow      one row of that source's value, checked again here
//   WallWorkList            one list as a group: heading, count, plugin name, rows (organism)
//   WallContributedBand     the lists, then the tiles (WallTiles.swift), with one hold on their
//                           sources and the wall's keyboard rules for them (organism)
//
// The rules:
//   1. A list follows one source of one page, both the same plugin's own, and the page declares
//      the source. The value is `{"rows": [...]}` and nothing else (plugin-api/
//      wall-work-list-data.schema.json). A row that does not match is left out.
//   2. A row opens only a place its own plugin lists in navigation. Any other target leaves the
//      row as text, with no keyboard stop. A press never sends a command and never follows a link.
//   3. The sources are read only while the wall shows. The lists and the tiles share one hold, so
//      a source they both read is followed once and both draw the same snapshot.
//   4. With the service unreachable the lists are not drawn; the tiles stay and read "Offline".
//   5. Nothing that arrives or changes takes the keyboard. When the control that holds it leaves,
//      the next one in drawn order takes it, then the one before it, then the coordinator.
//   6. Back from the place a press opened (the place's Back button, or ⌘[) returns the keyboard
//      to the pressed control, or to the coordinator when the control is gone.

/// The wall's contributed keyboard stops, in the Agents plugin's own scope. A stop is keyed by
/// its surface and its contribution: a tile by its entry ID, a row by its list's ID and its own.
enum WallContributionFocus {
    static let kind = "contribution"
    /// The band's coordinate space, in which each stop reports its frame.
    static let space = "wallContributions"
    static func tile(_ id: String) -> String { "tile:" + id }
    static func row(_ id: String) -> String { "work:" + id }
    static func isRow(_ key: String) -> Bool { key.hasPrefix("work:") }
}

/// One row of a work list.
struct ContributedWorkRow: Identifiable, Equatable, Sendable {
    /// The list's ID, a slash, then the row's own ID: one row keeps one identity across snapshots.
    let id: String
    let title: String
    var detail: String?
    var state: String?
    var tone: Tone = .neutral
    /// One of the plugin's own places. Nil leaves the row as text.
    var opens: String?

    func spoken(from pluginName: String) -> String {
        [title, detail, state].compactMap { $0 }.joined(separator: ", ") + ", from \(pluginName)"
    }
}

/// One `wall.work_lists` entry.
struct ContributedWorkList: Identifiable, Equatable, Sendable {
    static let point = "wall.work_lists"
    private static let rowFields: Set<String> = ["id", "title", "detail", "state", "tone", "opens"]

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    /// The page and the data source the rows come from.
    let page: ContributionHost.Page
    let source: String

    /// The point's lists by rule 1. An entry without a title, or whose page or source is not its
    /// plugin's own, is left out.
    static func list(in registry: ContributionRegistry) -> [ContributedWorkList] {
        registry.entries(of: point).compactMap { entry -> ContributedWorkList? in
            guard let title = entry.text("title"), let page = entry.own("page"), let source = entry.own("source"),
                  let declared = registry.thirdParty.first(where: { $0.id == entry.plugin })?.page(page),
                  declared.sources?.contains(source) == true else { return nil }
            return ContributedWorkList(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title,
                                       page: ContributionHost.Page(plugin: entry.plugin, page: page), source: source)
        }
    }

    /// The rows of the source's value, in its order, at most `ContributedLimits.listRows`. A value
    /// of any other shape gives none. A row with another field, a field of the wrong type or over
    /// its bound, or an ID the list already holds, is left out.
    func rows(_ data: ContractPageData?, in registry: ContributionRegistry) -> [ContributedWorkRow] {
        guard let fields = data?.value?.objectValue, fields.count == 1, case .array(let values)? = fields["rows"] else { return [] }
        var seen = Set<String>()
        var rows: [ContributedWorkRow] = []
        for value in values.prefix(ContributedLimits.listRows) {
            guard let cells = value.objectValue, Set(cells.keys).isSubset(of: Self.rowFields),
                  cells.values.allSatisfy({ $0.stringValue != nil }),
                  let local = cells["id"]?.stringValue, Self.isRowID(local),
                  let raw = cells["title"]?.stringValue, raw.count <= ContributedLimits.title,
                  let title = ContributedText.line(raw, limit: ContributedLimits.title),
                  (cells["detail"]?.stringValue?.count ?? 0) <= ContributedLimits.detail,
                  (cells["state"]?.stringValue?.count ?? 0) <= ContributedLimits.figure,
                  cells["tone"] == nil || cells["tone"]?.stringValue.flatMap(ContractTone.init(rawValue:)) != nil,
                  seen.insert(local).inserted else { continue }
            var row = ContributedWorkRow(id: "\(id)/\(local)", title: title)
            row.detail = ContributedText.line(cells["detail"]?.stringValue, limit: ContributedLimits.detail)
            row.state = ContributedText.line(cells["state"]?.stringValue, limit: ContributedLimits.figure)
            row.tone = Tone(cells["tone"]?.stringValue.flatMap(ContractTone.init(rawValue:)))
            if let place = cells["opens"]?.stringValue, ContributedText.isID(place), place.hasPrefix(plugin + "."),
               registry.thirdPartyOwner(of: place)?.id == plugin {
                row.opens = place
            }
            rows.append(row)
        }
        return rows
    }

    /// A row's own ID as the data contract writes it: a letter or a digit, then letters, digits
    /// and `_.:-`, at most 128 characters.
    static func isRowID(_ text: String) -> Bool {
        let scalars = text.unicodeScalars
        guard let first = scalars.first, text.count <= 128, first.isASCII, CharacterSet.alphanumerics.contains(first) else { return false }
        return scalars.allSatisfy { $0.isASCII && (CharacterSet.alphanumerics.contains($0) || "_.:-".unicodeScalars.contains($0)) }
    }
}

// MARK: - Organisms

/// One plugin work list in a group frame of its own: the list's title in the group title role,
/// the count of its rows, the plugin's name, then a wall work row for each row. Draws nothing
/// without a row.
struct WallWorkList: View {
    @Environment(\.theme) private var theme
    let list: ContributedWorkList
    let rows: [ContributedWorkRow]
    var focus: WindowFocusScope? = nil
    /// Where each row that opens a place reports its frame. Nil reports none.
    var frames: WallContributionFrames? = nil
    /// The person pressed a row that opens one of its plugin's own places.
    var open: (ContributedWorkRow) -> Void = { _ in }

    var body: some View {
        if !rows.isEmpty {
            VStack(spacing: 0) {
                HStack(spacing: 7) {
                    Image(systemName: "list.bullet.rectangle").font(.system(size: 11))
                        .foregroundStyle(.theme(\.color.secondary))
                        .accessibilityHidden(true)
                    Text(verbatim: list.title).themeType(theme.wall.groupTitleType).foregroundStyle(.theme(\.wall.headingInk))
                        .lineLimit(1)
                        .accessibilityAddTraits(.isHeader)
                    Text("\(rows.count)").themeType(theme.wall.groupTitleType).monospacedDigit()
                        .foregroundStyle(.theme(\.color.foreground))
                        .contentTransition(.numericText())
                        .animation(theme.motion.animation(theme.motion.standard), value: rows.count)
                        .accessibilityLabel(rows.count == 1 ? "1 row" : "\(rows.count) rows")
                    Text(verbatim: list.pluginName).themeType(theme.wall.groupNoteType)
                        .foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                        .accessibilityLabel("From \(list.pluginName)")
                    Spacer(minLength: Space.s)
                }
                .frame(minHeight: Metric.groupHeaderHeight)
                ForEach(rows) { row in
                    ThemeRule()
                    WallWorkRow(symbol: "list.bullet", title: row.title, detail: row.detail, state: row.state, tone: row.tone,
                                spoken: row.spoken(from: list.pluginName),
                                tip: "Open \(row.title) in \(list.pluginName)", hint: "Opens it on the plugin’s page",
                                identifier: "wall-work-\(row.id)",
                                open: row.opens.map { _ in { open(row) } })
                        // The row's button is the shared wall work row's; Return is answered around it.
                        .opensOnReturn(row.opens.map { _ in { open(row) } })
                        .focused(row.opens == nil ? nil : focus, key: WallContributionFocus.row(row.id))
                        .locatesWallContribution(WallContributionFocus.row(row.id), in: row.opens == nil ? nil : frames)
                }
            }
            .wallGroupFrame(bottom: 2)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("\(list.title), from \(list.pluginName)")
            .accessibilityIdentifier("wall-work-list-\(list.id)")
        }
    }
}

/// What plugins add to the wall, after the network's band: the work lists that have a row, then
/// the tiles. It takes no room when it has nothing to draw. It reads the contribution registry
/// and the host from the environment, and without them draws nothing.
struct WallContributedBand: View {
    @Environment(ContributionMirror.self) private var mirror: ContributionMirror?
    @Environment(ContributionHost.self) private var host: ContributionHost?
    /// The wall's window, for the keyboard. Nil where the band is drawn alone.
    var focus: WindowFocus? = nil
    /// The pane that takes the keyboard when no contributed control is left to take it.
    var coordinatorID: String? = nil
    /// Where the wall keeps the control a press left from, to return to it. Nil keeps none.
    var navigation: AgentsWallNavigation? = nil
    /// The run the wall shows, so a control is returned to only on the wall it was pressed on.
    var runID: String? = nil

    /// Where the contributed stops are, for bringing that control into view.
    @State private var frames = WallContributionFrames()
    /// The return in progress: the wall settles, the control comes into view, then it takes the keyboard.
    @State private var comingBack: Task<Void, Never>?

    var body: some View {
        let registry = mirror?.registry
        let offline = registry?.thirdPartyIsOffline == true
        let tiles = registry.map { ContributedFigure.list(ContributedFigure.wallTiles, in: $0, limit: ContributedLimits.tiles) } ?? []
        let lists = registry.map(ContributedWorkList.list) ?? []
        // One read of the host for this draw: a tile and a list bound to one source show one snapshot.
        let shown = offline ? [] : lists.compactMap { list -> (list: ContributedWorkList, rows: [ContributedWorkRow])? in
            guard let registry else { return nil }
            let rows = list.rows(host?.value(list.page, source: list.source), in: registry)
            return rows.isEmpty ? nil : (list, rows)
        }
        let scope = focus?.scope(plugin: AgentsSystemPlugin.pluginID, kind: WallContributionFocus.kind)
        // The stops in drawn order: each list's rows that open a place, then the tiles that do.
        let rowKeys = shown.flatMap(\.rows).filter { $0.opens != nil }.map { WallContributionFocus.row($0.id) }
        let tileKeys = tiles.filter { $0.opens != nil }.map { WallContributionFocus.tile($0.id) }
        let keys = rowKeys + tileKeys
        // The stack stays while its groups come and go, so it keeps its hold on the sources and
        // can tell when the control that held the keyboard left. Empty, it takes no room.
        VStack(spacing: Metric.wallRowGap) {
            ForEach(shown, id: \.list.id) { item in
                WallWorkList(list: item.list, rows: item.rows, focus: scope, frames: frames) { row in
                    guard let place = row.opens else { return }
                    leave(from: WallContributionFocus.row(row.id), to: place)
                }
            }
            WallPluginTiles(figures: tiles, isOffline: offline, value: { host?.value($0.source) }, focus: scope,
                            frames: frames) { figure in
                guard let place = figure.opens else { return }
                leave(from: WallContributionFocus.tile(figure.id), to: place)
            }
        }
        .padding(.top, shown.isEmpty && tiles.isEmpty ? 0 : Metric.wallRowGap)
        // Each stop reports its frame in the band, which does not change as the wall scrolls. The
        // band reports where it is in the wall's viewport.
        .coordinateSpace(.named(WallContributionFocus.space))
        .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named(ConsoleVisibility.viewport)).minY } action: { frames.top = $0 }
        .followsContributedPages(tiles.pages.union(lists.map(\.page)), host: host)
        .focusSuccession(keys, in: scope) { successor in
            guard let focus, let scope else { return }
            let next = successor.map { scope.target($0) } ?? coordinatorID.map { focus.panes.target($0) }
            if let next { scope.settle(on: [next], unless: { WindowFocusReturn.textHasKeyboard }) }
        }
        // The wall is on screen: a press kept from before did not come back by Back, so it is over.
        .onAppear { navigation?.wallShown(); comeBack() }
        // Back from the place a press opened, when the wall stayed mounted under it.
        .onChange(of: navigation?.contributionReturn) { _, _ in comeBack() }
        // A return belongs to one showing of one run's wall.
        .onChange(of: runID) { _, _ in endReturn() }
        .onDisappear { endReturn() }
    }

    /// Opens a place of the control's own plugin in the main window. The wall's navigation keeps
    /// the control, so Back from that place returns the keyboard to it. Without a host nothing
    /// opens and nothing is kept.
    private func leave(from key: String, to place: String) {
        guard let host else { return }
        if let runID { navigation?.leavesWall(from: key, runID: runID, to: place) }
        host.open(place)
    }

    /// Back returned to this run's wall from the place a press opened. Only that sets a return:
    /// arrival, a data update, a control that leaves and any other way to the wall set none.
    ///
    /// After the wall is back at the offset it kept, the wall scrolls by the least that shows the
    /// control, or not at all, and the control takes the keyboard. A tile has 0.4 seconds to be
    /// drawn and a row, whose data is read again, has two. A control that is gone, and a press
    /// that was on a PiP row, leave the keyboard to the coordinator.
    ///
    /// The person asked for this, so it comes before the pane the returning wall gives the
    /// keyboard to by itself (`WindowFocusReturn`): a pane, a remote tile or another contributed
    /// control gives the keyboard up. It never comes before the person. A key or mouse press
    /// since Back, a text field with the keyboard, a reply, another window with the keyboard,
    /// another app and another run all end the return. Then the keyboard stays where it is and
    /// the wall does not scroll.
    private func comeBack() {
        guard let back = navigation?.takeContributionReturn(runID: runID), let focus else { return }
        let scope = focus.scope(plugin: AgentsSystemPlugin.pluginID, kind: WallContributionFocus.kind)
        let coordinator = coordinatorID.map { focus.panes.target($0) }
        let located = frames, wall = navigation
        // The leaves the wall's own focus lands on. A reply, and another plugin's leaf, is kept.
        let automatic: @MainActor (WindowFocusTarget) -> Bool = { leaf in
            focus.panes.key(of: leaf) != nil || focus.remoteTiles.key(of: leaf) != nil || scope.key(of: leaf) != nil
        }
        comingBack?.cancel()
        // From here on, what the person presses is theirs.
        let watch = WindowFocusPressWatch()
        comingBack = Task { @MainActor in
            defer { watch.stop() }
            // As long as a worker's tile waits after a zoom (`revealAfterReturn`).
            try? await Task.sleep(for: .milliseconds(160))
            if let key = back.key {
                let deadline = Date().addingTimeInterval(WallContributionFocus.isRow(key) ? 2 : 0.4)
                while !Task.isCancelled, !watch.personActed {
                    if let frame = located.viewportFrame(of: key) {
                        // The scroll is part of the return: asked for only when the control may
                        // take the keyboard now, by the rule the attempts use.
                        let target = scope.target(key)
                        guard scope.claim(target, watch: watch, automatic: automatic).goesOn else { return }
                        wall?.revealFooter(frame)
                        await scope.comeBack(to: target, else: coordinator, watch: watch, automatic: automatic)
                        return
                    }
                    guard Date() < deadline else { break }
                    try? await Task.sleep(for: .milliseconds(120))
                }
            } else {
                // The PiP's own row asks first, where the PiP is drawn in this window.
                try? await Task.sleep(for: .milliseconds(160))
            }
            guard !Task.isCancelled, let coordinator else { return }
            await scope.comeBack(to: coordinator, watch: watch, automatic: automatic)
        }
    }

    private func endReturn() {
        comingBack?.cancel()
        comingBack = nil
    }
}

/// Where the wall's contributed stops are: each stop's frame in the band, and the band's top in
/// the wall's viewport. Held outside view state, so a scroll or a layout never invalidates the wall.
@MainActor final class WallContributionFrames {
    var top: CGFloat = 0
    private var frames: [String: CGRect] = [:]

    func set(_ frame: CGRect, for key: String) { frames[key] = frame }
    func remove(_ key: String) { frames[key] = nil }

    /// A stop's frame in the wall's viewport now. Nil when the stop is not drawn.
    func viewportFrame(of key: String) -> CGRect? {
        frames[key].map { $0.offsetBy(dx: 0, dy: top) }
    }
}

extension View {
    /// Reports where a contributed stop is in the band, while it is drawn.
    func locatesWallContribution(_ key: String, in frames: WallContributionFrames?) -> some View {
        onGeometryChange(for: CGRect.self) { $0.frame(in: .named(WallContributionFocus.space)) } action: { frames?.set($0, for: key) }
            .onDisappear { frames?.remove(key) }
    }
}
