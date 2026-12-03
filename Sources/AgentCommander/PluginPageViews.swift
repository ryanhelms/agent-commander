import AppKit
import SwiftUI

// The declarative page renderer: a plugin's page tree drawn with Commander's own components
// (DESIGN.md "Declarative plugin pages"; plugin-api/README.md "Declarative pages").
//
// ATOMIC LEVEL: a layout, molecules, organisms and one page. Every kind of the vocabulary maps to
// a component that already exists; the tree, the live list and the inspector are new.
//
//   kind           drawn by                 on
//   page_header    PageHeader               ThemeButtonStyle actions
//   fact_column    PluginPageFacts          ShellReadoutStrip
//   callout        Callout
//   setting_row    PluginPageSettings       SettingRow, the theme's switch, ThemeMenuField
//   filter_chips   PluginPageChips          FilterChip
//   schema_form    PluginPageForm           PluginSettingsSchema, PluginSettingField
//   data_table     PluginPageTable          ShellTableRow, PluginPageColumns
//   tree           PluginPageTree           PluginPageTreeRow, ShellSelectable          (new)
//   live_list      PluginPageLiveList       PluginPageLiveRow, ShellTableRow            (new)
//   inspector      PluginPageInspector      ThemeSummaryLine, ThemeOutputWell (new)
//   log_tail       PluginPageLog            ThemeOutputWell
//   aside          PluginPageAside          NetworkInspector, beside the column in NetworkSplit
//
//   Values     PluginPageLayout     where each node of a tree goes: header, column, inspector column
//              PluginPageTreeRows   a tree's nodes as the rows on screen
//   Page       DeclarativePage      WorkspacePage: header, notes, column | asides
//
// Everything here is untrusted plugin text. It reaches `Text` as a `String` value, which SwiftUI
// draws verbatim: no Markdown, no link. A symbol name the system doesn't have falls back to the
// component's own. Nothing is sent to the plugin except by a press.

// MARK: - Values

/// Where each node of a page tree is drawn.
///
///   - The first `page_header` is the page's header. A later one heads a section of the column.
///   - Nodes before the first `aside` span the page. The asides form the inspector column, and
///     the nodes after the first one sit beside it. When no node follows, the asides sit beside
///     the whole column.
///   - A `tree` directly before a `live_list` or a `data_table` is that collection's browser: the
///     two sit side by side.
///   - `setting_row`s that follow one another share one panel.
struct PluginPageLayout: Equatable {
    struct Entry: Equatable, Identifiable {
        /// The node's place in the tree: "3", or "5.1" for an aside's second child.
        let key: String
        let node: ContractPageNode

        var id: String { key }
    }

    enum Block: Equatable, Identifiable {
        case one(Entry)
        case browser(tree: Entry, collection: Entry)
        case settings([Entry])

        var id: String {
            switch self {
            case .one(let entry): entry.key
            case .browser(let tree, _): tree.key
            case .settings(let rows): rows.first?.key ?? ""
            }
        }
    }

    var header: Entry?
    /// Blocks that span the page, above the split.
    var lead: [Block] = []
    /// Blocks beside the inspector column. All the blocks when the page has no aside.
    var column: [Block] = []
    var asides: [Entry] = []

    init(_ tree: ContractPageTree) {
        let entries = tree.nodes.prefix(PluginPageLimits.nodes).enumerated().map { Entry(key: "\($0.offset)", node: $0.element) }
        header = entries.first { $0.node.kind == .pageHeader }
        let content = entries.filter { $0.key != header?.key }
        asides = content.filter { $0.node.kind == .aside }
        guard let first = content.firstIndex(where: { $0.node.kind == .aside }) else {
            column = Self.blocks(content)
            return
        }
        let before = content[..<first].filter { $0.node.kind != .aside }
        let after = content[first...].filter { $0.node.kind != .aside }
        if after.isEmpty {
            column = Self.blocks(Array(before))
        } else {
            lead = Self.blocks(Array(before))
            column = Self.blocks(Array(after))
        }
    }

    /// An aside's children. An aside inside an aside is not drawn.
    static func children(of aside: Entry) -> [Entry] {
        (aside.node.children ?? []).prefix(PluginPageLimits.asideChildren).enumerated()
            .map { Entry(key: "\(aside.key).\($0.offset)", node: $0.element) }
            .filter { $0.node.kind != .aside && $0.node.kind != .pageHeader }
    }

    private static func blocks(_ entries: [Entry]) -> [Block] {
        var blocks: [Block] = []
        var index = 0
        while index < entries.count {
            let entry = entries[index]
            let next = index + 1 < entries.count ? entries[index + 1] : nil
            if entry.node.kind == .tree, let next, next.node.kind == .liveList || next.node.kind == .dataTable {
                blocks.append(.browser(tree: entry, collection: next))
                index += 2
            } else if entry.node.kind == .settingRow {
                var rows = [entry]
                while index + rows.count < entries.count, entries[index + rows.count].node.kind == .settingRow {
                    rows.append(entries[index + rows.count])
                }
                blocks.append(.settings(rows))
                index += rows.count
            } else {
                blocks.append(.one(entry))
                index += 1
            }
        }
        return blocks
    }
}

/// A tree's nodes as the rows on screen: each open node, then its children.
enum PluginPageTreeRows {
    struct Row: Identifiable, Equatable {
        /// The node IDs from the root to this node. Unique on screen.
        let id: String
        let node: String
        let title: String
        let detail: String?
        let count: Int?
        let tone: Tone
        let depth: Int
        let hasChildren: Bool
        let isExpanded: Bool
    }

    /// The rows of the open part of the tree, in order, and whether `limit` cut them short. A
    /// sibling that repeats an ID is left out.
    static func rows(_ nodes: [ContractPageTreeNode], expanded: Set<String>,
                     limit: Int = PluginPageLimits.treeNodes) -> (rows: [Row], isCut: Bool) {
        var rows: [Row] = []
        var seen = Set<String>()
        // Depth first, without recursion: a plugin chooses how deep its tree goes.
        var stack: [(node: ContractPageTreeNode, depth: Int, parent: String)] = nodes.reversed().map { ($0, 0, "") }
        while let (node, depth, parent) = stack.popLast() {
            let id = parent + "\u{1}" + node.id
            guard seen.insert(id).inserted else { continue }
            guard rows.count < limit else { return (rows, true) }
            let children = node.children ?? []
            let isExpanded = !children.isEmpty && expanded.contains(node.id)
            rows.append(Row(id: id, node: node.id, title: node.title, detail: node.detail, count: node.count,
                            tone: Tone(node.tone), depth: depth, hasChildren: !children.isEmpty, isExpanded: isExpanded))
            if isExpanded { stack.append(contentsOf: children.reversed().map { ($0, depth + 1, id) }) }
        }
        return (rows, false)
    }

    /// The nodes open before the person touches the tree: the first level, and the way down to
    /// the selected node.
    static func opened(_ nodes: [ContractPageTreeNode], selection: String?) -> Set<String> {
        var open = Set(nodes.prefix(PluginPageLimits.treeNodes).map(\.id))
        guard let selection else { return open }
        var stack: [(node: ContractPageTreeNode, path: [String])] = nodes.map { ($0, []) }
        var visited = 0
        while let (node, path) = stack.popLast(), visited < PluginPageLimits.treeNodes * 4 {
            visited += 1
            if node.id == selection {
                open.formUnion(path)
                break
            }
            for child in node.children ?? [] { stack.append((child, path + [node.id])) }
        }
        return open
    }
}

extension Tone {
    /// A contract tone. A node without one is neutral.
    init(_ tone: ContractTone?) {
        switch tone {
        case .working: self = .working
        case .attention: self = .attention
        case .failure: self = .failure
        case .focus: self = .focus
        case .neutral, nil: self = .neutral
        }
    }
}

enum PluginPageText {
    /// A symbol name the system has, else the component's own.
    @MainActor static func symbol(_ name: String?, fallback: String) -> String {
        guard let name, !name.isEmpty, name.count <= 128 else { return fallback }
        if let known = symbols[name] { return known ? name : fallback }
        let known = NSImage(systemSymbolName: name, accessibilityDescription: nil) != nil
        if symbols.count < 512 { symbols[name] = known }
        return known ? name : fallback
    }

    @MainActor private static var symbols: [String: Bool] = [:]

    /// The symbol a callout shows when the plugin names none.
    static func calloutSymbol(_ tone: Tone) -> String {
        switch tone {
        case .working: "checkmark.circle"
        case .attention: "exclamationmark.triangle"
        case .failure: "exclamationmark.octagon"
        case .focus, .neutral: "info.circle"
        }
    }

    /// An RFC 3339 time as the time of day with milliseconds, as the message lists show it. Text
    /// that isn't a time is shown as it came, cut to a column's width.
    static func clock(_ time: String?) -> String {
        guard let time, !time.isEmpty else { return "" }
        let date = (try? Date(time, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
            ?? (try? Date(time, strategy: .iso8601))
        guard let date else { return String(time.prefix(16)) }
        return date.formatted(Date.FormatStyle().hour(.twoDigits(amPM: .omitted)).minute(.twoDigits).second(.twoDigits).secondFraction(.fractional(3)))
    }

    /// Text as an inspector or a log shows it. `json` indents a value that parses, with its
    /// members sorted; anything else is shown as it came.
    static func shown(_ text: String, format: ContractPageNodeFormat?) -> String {
        guard format == .json, let value = try? AGUIValue(json: text) else { return text }
        return value.prettyText
    }

    /// A log's lines as one text. `json` writes each line that parses on one line with its
    /// members sorted, so equal records read alike.
    static func log(_ lines: [String], format: ContractPageNodeFormat?) -> String {
        lines.map { line in
            let line = PluginPageLimits.clipped(line)
            guard format == .json, let value = try? AGUIValue(json: line), value.objectValue != nil else { return line }
            return value.compactText
        }.joined(separator: "\n")
    }

    /// The first line of a detail, for a one-line cell.
    static func firstLine(_ text: String?) -> String {
        guard let text else { return "" }
        return PluginPageLimits.clipped(String(text.prefix { !$0.isNewline }), to: 512)
    }
}

enum PluginPageMeasure {
    static let treeWidth: CGFloat = 248
    /// The least a list or table takes.
    static let collectionMinimum: CGFloat = 420
    /// The most a tree, list or table takes before it scrolls.
    static let collectionHeight: CGFloat = 520
    static let indent: CGFloat = 14
    static let timeColumn: CGFloat = 78
    static let columnMinimum: CGFloat = 56
    static let menuWidth: CGFloat = 220
    static let formWidth: CGFloat = 560
    /// How many levels the tree indents. Deeper nodes stay at this indent.
    static let indentLevels = 12
}

// MARK: - Layout

/// Columns that share a row's width by weight. A table's header and its rows use the same
/// weights, so they line up without measuring content.
struct PluginPageColumns: Layout {
    var weights: [Double]
    var spacing: CGFloat = Space.m

    private func widths(_ total: CGFloat, count: Int) -> [CGFloat] {
        guard count > 0 else { return [] }
        let weights = (0..<count).map { index in CGFloat(index < self.weights.count ? max(self.weights[index], 0.1) : 1) }
        let room = max(total - spacing * CGFloat(count - 1), PluginPageMeasure.columnMinimum * CGFloat(count))
        let sum = weights.reduce(0, +)
        return weights.map { max(PluginPageMeasure.columnMinimum, room * $0 / sum) }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let least = PluginPageMeasure.columnMinimum * CGFloat(subviews.count) + spacing * CGFloat(max(subviews.count - 1, 0))
        let width = max(proposal.width.flatMap { $0.isFinite ? $0 : nil } ?? least, least)
        let widths = widths(width, count: subviews.count)
        let height = zip(subviews, widths).map { $0.sizeThatFits(ProposedViewSize(width: $1, height: nil)).height }.max() ?? 0
        return CGSize(width: width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX
        for (subview, width) in zip(subviews, widths(bounds.width, count: subviews.count)) {
            subview.place(at: CGPoint(x: x, y: bounds.midY), anchor: .leading, proposal: ProposedViewSize(width: width, height: nil))
            x += width + spacing
        }
    }
}

private struct PluginPageInAsideKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    /// True inside an aside: a component draws as a band of the inspector, not as its own panel.
    var pluginPageInAside: Bool {
        get { self[PluginPageInAsideKey.self] }
        set { self[PluginPageInAsideKey.self] = newValue }
    }
}

/// The frame a component stands in: a panel in the column, a ruled band in an aside. Its heading
/// has the node's title, a count, and a note when the service dropped updates for its source.
struct PluginPageFrame<Trailing: View, Content: View>: View {
    var title: String? = nil
    var count: String? = nil
    var dropped = 0
    @ViewBuilder var trailing: Trailing
    @ViewBuilder var content: Content
    @Environment(\.pluginPageInAside) private var inAside
    @Environment(\.theme) private var theme

    private var hasHeading: Bool { title?.isEmpty == false || dropped > 0 || Trailing.self != EmptyView.self }

    var body: some View {
        let frame = VStack(alignment: .leading, spacing: 0) {
            if hasHeading {
                ShellBandHeading(title: title ?? "", count: count) {
                    HStack(spacing: Space.s) {
                        if dropped > 0 {
                            ThemeBadge(text: "\(dropped.formatted()) dropped", tone: .attention)
                                .help("The service dropped \(dropped.formatted()) updates for this data: they came faster or larger than a page may send.")
                        }
                        trailing
                    }
                }
                .padding(.horizontal, inAside ? theme.space.sectionInset : Space.m).padding(.vertical, Space.xs)
                ThemeRule()
            }
            content
            if inAside { ThemeRule() }
        }
        if inAside { frame } else { frame.themePanel() }
    }
}

extension PluginPageFrame where Trailing == EmptyView {
    init(title: String? = nil, count: String? = nil, dropped: Int = 0, @ViewBuilder content: () -> Content) {
        self.init(title: title, count: count, dropped: dropped, trailing: { EmptyView() }, content: content)
    }
}

// MARK: - Molecules

/// One node of a tree. The name selects the node; the chevron only opens and closes it.
struct PluginPageTreeRow: View {
    let row: PluginPageTreeRows.Row
    var isSelected = false
    /// Nil draws the name as text: the tree has no command.
    var select: (() -> Void)? = nil
    let toggle: () -> Void
    @Environment(\.theme) private var theme

    private var spoken: String {
        [row.title, row.count.map { "\($0.formatted())" }, row.detail].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    var body: some View {
        HStack(spacing: 2) {
            Color.clear.frame(width: CGFloat(min(row.depth, PluginPageMeasure.indentLevels)) * PluginPageMeasure.indent, height: 1)
            if row.hasChildren {
                Button(action: toggle) {
                    Image(systemName: "chevron.right")
                        .font(.system(size: 8, weight: .bold))
                        .rotationEffect(.degrees(row.isExpanded ? 90 : 0))
                        .foregroundStyle(.theme(\.color.secondary))
                        .frame(width: 16, height: theme.space.controlHeightLarge)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(row.isExpanded ? "Close \(row.title)" : "Open \(row.title)")
            } else {
                Color.clear.frame(width: 16, height: 1)
            }
            if let select {
                Button(action: select) { label }
                    .buttonStyle(.plain)
                    .accessibilityLabel(spoken)
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
            } else {
                label.accessibilityElement(children: .ignore).accessibilityAddTraits(.isStaticText).accessibilityLabel(spoken)
            }
        }
        .padding(.horizontal, Space.s)
        .modifier(ShellSelectable(isSelected: isSelected))
        .help(row.detail ?? "")
        .animation(theme.motion.animation(theme.motion.fast), value: row.isExpanded)
    }

    private var label: some View {
        HStack(spacing: Space.s) {
            if row.tone != .neutral { ThemeLamp(kind: row.tone.lamp, size: 8) }
            Text(row.title).themeType(theme.type.data)
                .foregroundStyle(.theme(\.color.foreground))
                .lineLimit(1).truncationMode(.middle)
            Spacer(minLength: Space.xs)
            if let count = row.count {
                Text(count.formatted()).themeType(theme.type.label).monospacedDigit()
                    .foregroundStyle(.theme(row.tone == .neutral ? \.color.secondary : row.tone.role))
                    .contentTransition(.numericText())
            }
        }
        .frame(maxWidth: .infinity, minHeight: theme.space.controlHeightLarge, alignment: .leading)
        .contentShape(Rectangle())
    }
}

/// One item of a live list: when, what, and one line about it.
struct PluginPageLiveRow: View {
    let item: ContractPageDataItems
    /// The list has times: the column is kept on every row.
    var showsTime = true
    var isSelected = false
    var select: (() -> Void)? = nil
    @Environment(\.theme) private var theme

    private var spoken: String {
        let clock = PluginPageText.clock(item.time)
        return [item.title, PluginPageText.firstLine(item.detail), clock.isEmpty ? nil : "at \(clock)"]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    var body: some View {
        let tone = Tone(item.tone)
        ShellTableRow(isSelected: isSelected, spoken: spoken, hint: "Shows this item", select: select) {
            if showsTime {
                Text(PluginPageText.clock(item.time)).themeType(theme.type.fingerprint).monospacedDigit()
                    .foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    .frame(width: PluginPageMeasure.timeColumn, alignment: .leading)
            }
            HStack(spacing: Space.xs + 1) {
                if tone != .neutral { ThemeLamp(kind: tone.lamp, size: 8) }
                Text(PluginPageLimits.clipped(item.title, to: 512)).themeType(theme.type.data)
                    .foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.head)
            }
            .frame(minWidth: NetworkLayout.flexibleColumn, maxWidth: .infinity, alignment: .leading)
            Text(PluginPageText.firstLine(item.detail)).themeType(theme.type.mono)
                .foregroundStyle(.theme(\.color.secondary))
                .lineLimit(1).truncationMode(.tail)
                .frame(minWidth: NetworkLayout.flexibleColumn, maxWidth: .infinity, alignment: .leading)
        }
        .help(PluginPageLimits.clipped(item.detail ?? "", to: 1024))
    }
}

// MARK: - Organisms

/// `fact_column`: a strip of label-over-value figures, eight to a row.
struct PluginPageFacts: View {
    let facts: [ContractPageDataFacts]
    var empty: String? = nil

    var body: some View {
        let cells = facts.prefix(PluginPageLimits.facts).enumerated().map { index, fact in
            let tone = Tone(fact.tone)
            return ShellReadout(id: "\(index)", label: fact.label, value: fact.value,
                                lamp: tone == .neutral ? nil : tone.lamp, tone: tone)
        }
        if cells.isEmpty {
            ShellNote(text: empty ?? "No figures yet.").themePanel()
        } else {
            VStack(alignment: .leading, spacing: Space.s) {
                ForEach(Array(stride(from: 0, to: cells.count, by: 8)), id: \.self) { start in
                    ShellReadoutStrip(cells: Array(cells[start..<min(start + 8, cells.count)]), large: true)
                }
            }
        }
    }
}

/// `tree`: the nodes on a panel that scrolls. It keeps which nodes are open.
struct PluginPageTree: View {
    var title: String? = nil
    let nodes: [ContractPageTreeNode]
    var selection: String? = nil
    var empty: String? = nil
    var dropped = 0
    /// The panel fills this height beside a collection. Nil is as tall as its rows, up to the most.
    var height: CGFloat? = nil
    var select: ((String) -> Void)? = nil
    /// Nil until the person opens or closes a node.
    @State private var expanded: Set<String>?
    @Environment(\.theme) private var theme

    var body: some View {
        let open = expanded ?? PluginPageTreeRows.opened(nodes, selection: selection)
        let (rows, isCut) = PluginPageTreeRows.rows(nodes, expanded: open)
        let rowHeight = theme.space.controlHeightLarge + 1
        let content = CGFloat(max(rows.count, 1)) * rowHeight + Space.xs * 2 + (isCut ? theme.space.rowHeight : 0)
        PluginPageFrame(title: title, dropped: dropped) {
            ScrollView(.vertical) {
                LazyVStack(alignment: .leading, spacing: 1) {
                    if rows.isEmpty { ShellNote(text: empty ?? "Nothing here yet.") }
                    ForEach(rows) { row in
                        PluginPageTreeRow(row: row, isSelected: row.node == selection,
                                          select: select.map { select in { select(row.node) } },
                                          toggle: {
                                              var next = open
                                              if !next.insert(row.node).inserted { next.remove(row.node) }
                                              expanded = next
                                          })
                    }
                    if isCut { ShellNote(text: "Showing the first \(PluginPageLimits.treeNodes.formatted()) rows.") }
                }
                .padding(Space.xs)
            }
            .frame(height: height ?? min(PluginPageMeasure.collectionHeight, content))
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "Tree")
    }
}

/// `live_list`: items as they arrive, newest first as the plugin orders them.
struct PluginPageLiveList: View {
    var title: String? = nil
    let items: [ContractPageDataItems]
    var selection: String? = nil
    var empty: String? = nil
    var dropped = 0
    var height: CGFloat? = nil
    var select: ((String) -> Void)? = nil
    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let showsTime = items.contains { $0.time?.isEmpty == false }
        let content = CGFloat(max(items.count, 1)) * (theme.space.rowHeight + theme.line.hairline)
        PluginPageFrame(title: title, count: title == nil ? nil : "\(items.count)", dropped: dropped) {
            ScrollView(.vertical) {
                LazyVStack(spacing: 0) {
                    if items.isEmpty { ShellNote(text: empty ?? "Nothing has arrived yet.") }
                    ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                        PluginPageLiveRow(item: item, showsTime: showsTime, isSelected: item.id == selection,
                                          select: select.map { select in { select(item.id) } })
                            .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: -theme.motion.travel)))
                        ThemeRule()
                    }
                }
                .animation(theme.motion.animation(theme.motion.standard), value: items.first?.id)
            }
            .frame(height: height ?? min(PluginPageMeasure.collectionHeight, content))
        }
        .frame(minWidth: PluginPageMeasure.collectionMinimum, maxWidth: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "List")
    }
}

/// `data_table`: a header and rows whose columns share the width by weight.
struct PluginPageTable: View {
    var title: String? = nil
    let columns: [ContractPageNodeColumns]
    let rows: [ContractPageDataRows]
    var selection: String? = nil
    var empty: String? = nil
    var dropped = 0
    var height: CGFloat? = nil
    var select: ((String) -> Void)? = nil
    @Environment(\.theme) private var theme

    var body: some View {
        let columns = Array(columns.prefix(PluginPageLimits.columns))
        let layout = PluginPageColumns(weights: columns.map { $0.weight ?? 1 })
        let content = CGFloat(max(rows.count, 1)) * (theme.space.rowHeight + theme.line.hairline)
        PluginPageFrame(title: title, count: title == nil ? nil : "\(rows.count)", dropped: dropped) {
            layout {
                ForEach(Array(columns.enumerated()), id: \.offset) { _, column in
                    Text(column.title).themeType(theme.type.label).textCase(nil)
                        .foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(.horizontal, Space.m)
            .frame(minHeight: theme.space.controlHeightLarge)
            .background(theme.surface.headerFill.color)
            .accessibilityHidden(true)
            ThemeRule()
            ScrollView(.vertical) {
                LazyVStack(spacing: 0) {
                    if rows.isEmpty { ShellNote(text: empty ?? "No rows yet.") }
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                        self.row(row, columns: columns, layout: layout)
                        ThemeRule()
                    }
                }
            }
            .frame(height: height.map { max($0 - theme.space.controlHeightLarge - theme.line.hairline, 0) }
                   ?? min(PluginPageMeasure.collectionHeight, content))
        }
        .frame(minWidth: PluginPageMeasure.collectionMinimum, maxWidth: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "Table")
    }

    private func row(_ row: ContractPageDataRows, columns: [ContractPageNodeColumns], layout: PluginPageColumns) -> some View {
        let tone = Tone(row.tone)
        let cells = columns.indices.map { $0 < row.cells.count ? PluginPageLimits.clipped(row.cells[$0], to: 512) : "" }
        let spoken = zip(columns, cells).filter { !$0.1.isEmpty }.map { "\($0.0.title) \($0.1)" }.joined(separator: ", ")
        return ShellTableRow(isSelected: row.id == selection, spoken: spoken, hint: "Shows this row",
                             select: select.map { select in { select(row.id) } }) {
            layout {
                ForEach(Array(cells.enumerated()), id: \.offset) { index, cell in
                    HStack(spacing: Space.xs + 1) {
                        if index == 0, tone != .neutral { ThemeLamp(kind: tone.lamp, size: 8) }
                        Text(cell).themeType(theme.type.data).monospacedDigit()
                            .foregroundStyle(.theme(index == 0 ? \.color.foreground : \.color.secondary))
                            .lineLimit(1).truncationMode(.middle)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .help(cell)
                }
            }
        }
    }
}

/// `inspector`: labelled lines, then text read closely in the output well.
struct PluginPageInspector: View {
    var title: String? = nil
    let fields: [ContractPageDataFields]
    var text: String? = nil
    var format: ContractPageNodeFormat? = nil
    var empty: String? = nil
    var dropped = 0
    @Environment(\.theme) private var theme

    var body: some View {
        let shown = text.map { PluginPageText.shown($0, format: format) } ?? ""
        PluginPageFrame(title: title, dropped: dropped) {
            if fields.isEmpty, shown.isEmpty {
                ShellNote(text: empty ?? "Nothing is chosen.")
            }
            if !fields.isEmpty {
                VStack(alignment: .leading, spacing: Space.s) {
                    ForEach(Array(fields.enumerated()), id: \.offset) { _, field in
                        ThemeSummaryLine(label: field.label, value: field.value)
                            .textSelection(.enabled)
                            .help(field.value)
                    }
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.top, theme.space.bandTop).padding(.bottom, theme.space.bandBottom)
                .frame(maxWidth: .infinity, alignment: .leading)
                if !shown.isEmpty { ThemeRule() }
            }
            if !shown.isEmpty {
                VStack(alignment: .leading, spacing: Space.s) {
                    ThemeOutputWell(text: shown, lines: 18)
                        .accessibilityLabel(format == .json ? "Text as JSON" : "Text")
                    HStack {
                        Spacer(minLength: 0)
                        Button {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(shown, forType: .string)
                        } label: {
                            Label("Copy", systemImage: "doc.on.doc")
                        }
                        .buttonStyle(ThemeButtonStyle(compact: true))
                        .help("Copy the text as shown")
                    }
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.top, theme.space.bandTop).padding(.bottom, theme.space.bandBottom)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "Inspector")
    }
}

/// `log_tail`: the end of a log in the output well.
struct PluginPageLog: View {
    var title: String? = nil
    let lines: [String]
    var format: ContractPageNodeFormat? = nil
    var empty: String? = nil
    var dropped = 0
    @Environment(\.theme) private var theme

    var body: some View {
        PluginPageFrame(title: title ?? "Log", count: lines.isEmpty ? nil : "\(lines.count) lines", dropped: dropped) {
            Group {
                if lines.isEmpty {
                    Text(empty ?? "No log yet.").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                } else {
                    ThemeOutputWell(text: PluginPageText.log(lines, format: format), lines: 14)
                }
            }
            .padding(.horizontal, theme.space.sectionInset)
            .padding(.top, theme.space.bandTop).padding(.bottom, theme.space.bandBottom)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "Log")
    }
}

/// `filter_chips`: one filter clause per chip.
struct PluginPageChips: View {
    let chips: [ContractPageNodeChips]
    /// The chosen option by chip ID. A chip without one shows its first option.
    let value: [String: String]
    var isBusy = false
    let choose: (_ chip: String, _ option: String) -> Void

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.s) {
                ForEach(Array(chips.prefix(PluginPageLimits.chips).enumerated()), id: \.offset) { _, chip in
                    let options = Array(chip.options.prefix(PluginPageLimits.options))
                    let chosen = value[chip.id].flatMap { options.contains($0) ? $0 : nil } ?? options.first ?? ""
                    FilterChip(name: chip.name,
                               symbol: PluginPageText.symbol(chip.symbol, fallback: "line.3.horizontal.decrease"),
                               options: options,
                               selection: Binding(get: { chosen }, set: { if $0 != chosen { choose(chip.id, $0) } }))
                }
            }
        }
        .disabled(isBusy)
    }
}

/// `setting_row`s that follow one another, ruled apart on one panel. Each has one control: a
/// switch, a button or a menu.
struct PluginPageSettings: View {
    struct Row: Identifiable {
        let id: String
        let title: String
        let detail: String
        let control: ContractPageNodeControl?
        let value: ContractJSON?
        var isBusy = false
    }

    let rows: [Row]
    /// Called with a row's ID and the value its control now has.
    let change: (_ row: String, _ value: ContractJSON) -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        PluginPageFrame {
            ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                if index > 0 { ThemeRule() }
                SettingRow(title: row.title, detail: row.detail) { control(row) }
                    .disabled(row.isBusy)
            }
        }
    }

    @ViewBuilder private func control(_ row: Row) -> some View {
        if let control = row.control {
            switch control.type {
            case .toggle:
                Toggle(row.title, isOn: Binding(get: { row.value?.boolValue ?? false }, set: { change(row.id, .bool($0)) }))
                    .labelsHidden().themeSwitch()
                    .accessibilityLabel(row.title)
            case .button:
                Button(control.label?.isEmpty == false ? control.label ?? "" : row.title) { change(row.id, .bool(true)) }
                    .buttonStyle(ThemeButtonStyle())
            case .menu:
                let options = Array((control.options ?? []).prefix(PluginPageLimits.options))
                ThemeMenuField(label: row.title, placeholder: control.label ?? "Choose",
                                     options: options.map { (value: $0, title: $0) },
                                     selection: Binding(get: { row.value?.stringValue ?? "" },
                                                        set: { if $0 != row.value?.stringValue { change(row.id, .string($0)) } }))
                    .frame(width: PluginPageMeasure.menuWidth)
            }
        }
    }
}

/// `schema_form`: the schema as fields, checked before anything is sent. A schema the form has
/// no control for is edited as JSON.
struct PluginPageForm: View {
    var title: String? = nil
    var detail: String? = nil
    let schema: PluginSettingsSchema
    /// The values the plugin holds. A change replaces what was typed.
    let value: AGUIValue?
    let submit: ContractPageAction
    var isBusy = false
    /// Called with the form's values once they pass the schema.
    let send: (AGUIValue) -> Void
    @State private var input = PluginSettingsInput()
    @State private var json = ""
    @State private var problems = PluginSettingsProblems()
    @Environment(\.theme) private var theme

    private func load() {
        problems = PluginSettingsProblems()
        if schema.isFormable {
            input = value.flatMap { schema.input(from: $0) } ?? PluginSettingsInput()
        } else {
            json = value?.objectValue?.isEmpty == false ? value?.prettyText ?? "" : ""
        }
    }

    private func save() {
        switch schema.isFormable ? schema.value(from: input) : schema.value(fromJSON: json) {
        case .success(let value):
            problems = PluginSettingsProblems()
            send(value)
        case .failure(let found):
            problems = found
        }
    }

    var body: some View {
        PluginPageFrame(title: title) {
            VStack(alignment: .leading, spacing: Space.l) {
                if let detail, !detail.isEmpty {
                    Text(detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                }
                if schema.isFormable {
                    ForEach(schema.fields) { field in
                        PluginSettingField(field: field, input: $input, problem: problems.byField[field.name])
                    }
                } else {
                    ThemeLabeledField(label: "Values as JSON", hint: schema.rawReason,
                                     problem: problems.byField[PluginSettingsSchema.general]) {
                        ThemeTextArea(label: "Values as JSON", text: $json, lines: 8)
                    }
                }
                HStack(spacing: Space.m) {
                    Button(action: save) {
                        if let symbol = submit.symbol {
                            Label(submit.label, systemImage: PluginPageText.symbol(symbol, fallback: "checkmark"))
                        } else {
                            Text(submit.label)
                        }
                    }
                    .buttonStyle(ThemeButtonStyle(prominent: true))
                    .disabled(isBusy)
                    if !problems.isEmpty {
                        Text(problems.byField[PluginSettingsSchema.general] ?? "Fix what is marked, then send again.")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.failure))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(.horizontal, theme.space.sectionInset)
            .padding(.top, theme.space.bandTop).padding(.bottom, theme.space.bandBottom)
            .frame(maxWidth: PluginPageMeasure.formWidth, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .onAppear(perform: load)
        .onChange(of: value) { _, _ in load() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title ?? "Form")
    }
}

// MARK: - Node

/// One node of the tree, drawn by the component for its kind. It reads the node's data from the
/// context and turns the component's action into a press.
struct PluginPageNode: View {
    let entry: PluginPageLayout.Entry
    let context: PluginPageContext
    /// A tree or a collection in a browser pair fills this height.
    var height: CGFloat? = nil
    @Environment(\.theme) private var theme

    private var node: ContractPageNode { entry.node }
    private var data: ContractPageData { node.resolved(context.sources) }
    private var waiting: PluginPagePending.Value? { context.pending[entry.key]?.value }

    private var selection: String? {
        if case .selection(let id)? = waiting { return id }
        return data.selection
    }

    private func press(_ command: String, _ args: ContractJSON?, shows: PluginPagePending.Value? = nil) {
        context.actions.press(PluginPagePress(node: entry.key, command: command, args: args, shows: shows))
    }

    /// Selecting a row, an item or a node. Nil when the node names no command.
    private var select: ((String) -> Void)? {
        guard let command = node.command else { return nil }
        return { id in press(command, .object(["id": .string(id)]), shows: .selection(id)) }
    }

    var body: some View {
        component
            .accessibilityIdentifier("plugin-page-node-\(node.id ?? entry.key)")
    }

    @ViewBuilder private var component: some View {
        let data = data
        let dropped = context.dropped(node)
        switch node.kind {
        case .pageHeader:
            // A header after the first heads a section of the column.
            VStack(alignment: .leading, spacing: Space.xs) {
                SectionHeading(title: data.title ?? node.title ?? "") { EmptyView() }
                if let line = data.detail ?? node.subtitle, !line.isEmpty { MetaText(text: line) }
            }
        case .factColumn:
            PluginPageFacts(facts: data.facts ?? [], empty: node.empty)
        case .callout:
            let tone = Tone(data.tone ?? node.tone)
            Callout(symbol: PluginPageText.symbol(node.symbol, fallback: PluginPageText.calloutSymbol(tone)),
                    title: data.title ?? node.title ?? "", detail: data.detail ?? node.detail ?? "", tone: tone)
        case .settingRow:
            PluginPageSettings(rows: [settingRow], change: changeSetting)
        case .filterChips:
            PluginPageChips(chips: node.chips ?? [], value: chipValue(data), isBusy: node.command.map(context.busy.contains) ?? false) { chip, option in
                guard let command = node.command else { return }
                press(command, .object(["chip": .string(chip), "option": .string(option)]),
                      shows: .options([chip: option]))
            }
        case .schemaForm:
            if let schema = node.schema?.aguiValue, let submit = node.submit {
                PluginPageForm(title: node.title, detail: node.detail, schema: PluginSettingsSchema(schema),
                               value: data.value?.aguiValue, submit: submit, isBusy: context.busy.contains(submit.command)) { value in
                    guard let sent = ContractJSON(value) else { return }
                    press(submit.command, .object(["value": sent]))
                }
            }
        case .dataTable:
            PluginPageTable(title: node.title, columns: node.columns ?? [], rows: data.rows ?? [], selection: selection,
                            empty: node.empty, dropped: dropped, height: height, select: select)
        case .tree:
            PluginPageTree(title: node.title, nodes: data.nodes ?? [], selection: selection, empty: node.empty,
                           dropped: dropped, height: height, select: select)
        case .liveList:
            PluginPageLiveList(title: node.title, items: data.items ?? [], selection: selection, empty: node.empty,
                               dropped: dropped, height: height, select: select)
        case .inspector:
            PluginPageInspector(title: node.title, fields: data.fields ?? [], text: data.text, format: node.format,
                                empty: node.empty, dropped: dropped)
        case .logTail:
            PluginPageLog(title: node.title, lines: data.lines ?? [], format: node.format, empty: node.empty, dropped: dropped)
        case .aside:
            PluginPageAside(entry: entry, context: context)
        }
    }

    /// This node as a setting row, with what its control shows now.
    var settingRow: PluginPageSettings.Row {
        var value = data.value
        if case .value(let set)? = waiting { value = set }
        return PluginPageSettings.Row(id: entry.key, title: node.title ?? "", detail: node.detail ?? "", control: node.control,
                                      value: value, isBusy: node.control.map { context.busy.contains($0.command) } ?? false)
    }

    func changeSetting(_: String, _ value: ContractJSON) {
        guard let control = node.control else { return }
        press(control.command, .object(["value": value]), shows: control.type == .button ? nil : .value(value))
    }

    private func chipValue(_ data: ContractPageData) -> [String: String] {
        var value = (data.value?.objectValue ?? [:]).compactMapValues(\.stringValue)
        if case .options(let chosen)? = waiting { value.merge(chosen) { _, new in new } }
        return value
    }
}

/// `aside`: the inspector column's panel. Its children are bands of one inspector.
struct PluginPageAside: View {
    let entry: PluginPageLayout.Entry
    let context: PluginPageContext

    var body: some View {
        NetworkInspector(title: entry.node.title ?? "Details") {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(PluginPageLayout.children(of: entry)) { child in
                    if child.node.kind == .callout || child.node.kind == .factColumn || child.node.kind == .filterChips {
                        ThemeBand { PluginPageNode(entry: child, context: context) }
                    } else {
                        PluginPageNode(entry: child, context: context)
                    }
                }
            }
            .environment(\.pluginPageInAside, true)
        }
    }
}

// MARK: - Page

/// A plugin's declarative page: its header, what the service says about it, then its nodes, with
/// the asides as the inspector column.
struct DeclarativePage: View {
    var crumbs: [String] = []
    let context: PluginPageContext
    /// The way back to where the page was opened from, drawn above the header. Nil draws none.
    var back: PageBack? = nil
    @Environment(\.theme) private var theme

    private var kicker: String { crumbs.map { $0.uppercased() }.joined(separator: " / ") }

    var body: some View {
        let layout = context.tree.map(PluginPageLayout.init)
        WorkspacePage {
            header(layout?.header).pageBack(back)
        } content: {
            if let remote = context.remote { remoteNote(remote) }
            if let layout {
                if context.link == .stale {
                    Callout(symbol: "bolt.horizontal.circle",
                            title: context.remote?.staleTitle ?? "Showing what \(context.pluginName) last sent",
                            detail: context.remote?.staleDetail
                                ?? "The Agent Commander service stopped answering. This page updates when it answers again.",
                            tone: .attention)
                        .accessibilityIdentifier("plugin-page-stale")
                }
                if let failure = context.failure {
                    Callout(symbol: "exclamationmark.octagon", title: "That didn’t go through", detail: failure, tone: .failure)
                        .accessibilityIdentifier("plugin-page-failure")
                }
                blocks(layout.lead)
                if layout.asides.isEmpty {
                    blocks(layout.column)
                } else {
                    NetworkSplit {
                        VStack(alignment: .leading, spacing: theme.space.sectionGap) { blocks(layout.column) }
                    } inspector: {
                        VStack(alignment: .leading, spacing: Space.l) {
                            ForEach(layout.asides) { PluginPageNode(entry: $0, context: context) }
                        }
                    }
                }
            } else if case .unavailable(let why) = context.link {
                unavailable(why)
            } else {
                ShellNote(text: "Reading \(context.title.isEmpty ? "the page" : context.title) from \(context.pluginName)…", lamp: .waiting)
                    .themePanel()
            }
        }
        .accessibilityIdentifier("plugin-page")
    }

    @ViewBuilder private func header(_ entry: PluginPageLayout.Entry?) -> some View {
        let node = entry?.node
        let data = node?.resolved(context.sources)
        let title = data?.title ?? node?.title ?? context.tree?.title ?? context.title
        // A kicker the plugin wrote is its own wording. Without one the crumb is the places above.
        PageHeader(kicker: node?.kicker?.isEmpty == false ? node?.kicker ?? "" : kicker,
                   crumbs: node?.kicker?.isEmpty == false ? nil : crumbs,
                   title: title.isEmpty ? context.pluginName : title,
                   subtitle: data?.detail ?? node?.subtitle) {
            if let entry {
                ForEach(Array((entry.node.actions ?? []).prefix(PluginPageLimits.actions).enumerated()), id: \.offset) { _, action in
                    Button {
                        context.actions.press(PluginPagePress(node: entry.key, command: action.command,
                                                              args: action.args?.objectValue == nil ? nil : action.args))
                    } label: {
                        if let symbol = action.symbol {
                            Label(action.label, systemImage: PluginPageText.symbol(symbol, fallback: "circle"))
                        } else {
                            Text(action.label)
                        }
                    }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(context.busy.contains(action.command))
                    .accessibilityIdentifier("plugin-page-action-\(action.command)")
                }
            }
        }
    }

    @ViewBuilder private func blocks(_ blocks: [PluginPageLayout.Block]) -> some View {
        ForEach(blocks) { block in
            switch block {
            case .one(let entry):
                PluginPageNode(entry: entry, context: context)
            case .browser(let tree, let collection):
                // A tree beside the collection it filters, both at one height.
                HStack(alignment: .top, spacing: Space.l) {
                    PluginPageNode(entry: tree, context: context, height: browserHeight(tree.node))
                        .frame(width: PluginPageMeasure.treeWidth)
                    PluginPageNode(entry: collection, context: context, height: browserHeight(collection.node))
                }
            case .settings(let rows):
                let nodes = rows.map { PluginPageNode(entry: $0, context: context) }
                PluginPageSettings(rows: nodes.map(\.settingRow)) { id, value in
                    nodes.first { $0.entry.key == id }?.changeSetting(id, value)
                }
            }
        }
    }

    /// The note over a page read from another person's Mac: whose it is, what reading it costs,
    /// and the way back.
    private func remoteNote(_ remote: PluginPageRemote) -> some View {
        HStack(alignment: .center, spacing: Space.m) {
            Callout(symbol: "person.2", title: remote.title, detail: remote.detail, tone: .focus)
            if let leave = context.actions.leave {
                Button(remote.leaveTitle, action: leave)
                    .buttonStyle(ThemeButtonStyle())
                    .accessibilityIdentifier("plugin-page-leave")
            }
        }
        .accessibilityIdentifier("plugin-page-remote")
    }

    /// A browser pair's scrolling height: both panels end level, with or without a heading.
    private func browserHeight(_ node: ContractPageNode) -> CGFloat {
        let heading = theme.space.controlHeight + Space.xs * 2 + theme.line.hairline
        return PluginPageMeasure.collectionHeight - (node.title?.isEmpty == false || context.dropped(node) > 0 ? heading : 0)
    }

    /// Nothing can be shown: why, and one way on.
    private func unavailable(_ why: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ShellNote(text: why, lamp: .error)
            Button("Try again") { context.actions.retry() }
                .buttonStyle(ThemeButtonStyle())
                .padding(.horizontal, Space.m).padding(.bottom, theme.space.bandBottom)
                .accessibilityIdentifier("plugin-page-retry")
        }
        .frame(maxWidth: 540, alignment: .leading)
        .themePanel()
        .accessibilityIdentifier("plugin-page-unavailable")
    }
}

// MARK: - Settings form fields

/// One settings field: its name, the control for its kind, and its description and bounds, or
/// the problem the last Save found in their place.
struct PluginSettingField: View {
    let field: PluginSettingsSchema.Field
    @Binding var input: PluginSettingsInput
    var problem: String? = nil
    @Environment(\.theme) private var theme

    private var text: Binding<String> {
        Binding(get: { input.text[field.name] ?? "" }, set: { input.text[field.name] = $0.isEmpty ? nil : $0 })
    }

    private var hint: String? {
        let parts = [field.detail, field.hint.map { $0 + "." }].compactMap { $0 }.filter { !$0.isEmpty }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    var body: some View {
        ThemeLabeledField(label: field.isRequired ? "\(field.title) · required" : field.title, hint: hint, problem: problem) {
            switch field.kind {
            case .text:
                ThemeTextField(label: field.title, placeholder: field.isRequired ? "" : "Not set", text: text)
            case .number(let integer):
                ThemeTextField(label: field.title, placeholder: integer ? "42" : "2.5", text: text, monospaced: true)
                    .frame(maxWidth: 180, alignment: .leading)
            case .boolean:
                HStack(spacing: Space.s) {
                    Toggle(field.title, isOn: Binding(get: { input.flags[field.name] ?? false }, set: { input.flags[field.name] = $0 }))
                        .labelsHidden().themeSwitch()
                        .accessibilityLabel(field.title)
                    Text(input.flags[field.name].map { $0 ? "On" : "Off" } ?? (field.isRequired ? "Off" : "Not set"))
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                }
            case .choice(let options):
                ThemeMenuField(label: field.title, placeholder: "Not set",
                               options: (field.isRequired ? [] : [(value: "", title: "Not set")]) + options.map { (value: $0, title: $0) },
                               selection: text)
            case .list:
                PluginBufferedTextArea(label: field.title, text: text, lines: 4)
            }
        }
        .accessibilityIdentifier("plugin-setting-\(field.name)")
    }
}

/// A `ThemeTextArea` whose text the view itself holds while the person types. The sheet's
/// draft round-trips through the plugin feed, and a text view fed that echo can overwrite
/// keystrokes typed before it arrives. The draft still receives every change. The grant sheet
/// (PluginsPage.swift) uses it for settings edited as JSON.
struct PluginBufferedTextArea: View {
    let label: String
    @Binding var text: String
    var lines = 3
    @State private var typed: String? = nil

    var body: some View {
        ThemeTextArea(label: label, text: Binding(get: { typed ?? text }, set: { typed = $0; text = $0 }), lines: lines)
    }
}
