import SwiftUI

// RESULT RENDERERS FROM PLUGINS (DESIGN.md, "Pretty transcript", "Shapes a plugin declares")
// `transcript.result_renderers` is the Agents plugin's point (plugin platform, item 6.9). A
// third-party plugin maps one of its own tools to a host shape and says where in the result the
// shape's parts are. Pretty then draws that tool's result with its own components. Console and
// Terminal never read it.
//
//   Values     ResultRenderer            one entry: the tool, the shape and its bindings
//              ResultRenderer.Drawing    what a result gives that shape, or nil when it does not fit
//   Molecules  DeclaredLinkList          titled https links, each opened only on a click
//              DeclaredTree              nested rows, indented
//   Organism   DeclaredResultBody        the drawing, with whose declaration it is
//
// The rules:
//   1. A renderer applies to a call of `commander_call_tool` whose `id` is one of the declaring
//      plugin's own tools. No other tool's result is ever drawn by a plugin's declaration.
//   2. A result the bindings do not fit keeps the shape Commander picks itself. A failure always
//      keeps the failure renderer.
//   3. Everything is drawn as plain text and bounded here, whatever the result holds. Nothing in
//      a result is run or fetched. An image is a PNG held in the result itself; a link is an
//      https address that opens in the browser only when the person clicks it.
//   4. The hide-secrets setting masks the same values it masks in Commander's own shapes.

struct ResultRenderer: Equatable, Sendable {
    static let point = "transcript.result_renderers"

    enum Shape: String, Sendable {
        case table
        case keyValue = "key_value"
        case diff
        case image
        case linkList = "link_list"
        case tree
    }

    struct Column: Equatable, Sendable {
        let key: String
        var label: String?
    }

    /// The most a declared shape draws.
    enum Limits {
        static let columns = 12
        static let fields = 32
        static let links = 50
        static let treeRows = 500
        static let treeDepth = 8
        static let pathParts = 4
        static let url = 2_048
        static let sideBytes = 256 << 10
    }

    let plugin: String
    let pluginName: String
    let tool: String
    let shape: Shape
    /// Where the list is, as member names from the result. Empty is the result itself.
    var items: [String] = []
    var columns: [Column] = []
    var fields: [Column] = []
    var before: String?
    var after: String?
    var file: String?
    var data: String?
    var title: String?
    var url: String?
    var detail: String?
    var children: String?

    /// Reads one entry. Nil when the shape is unknown or a binding it needs is missing.
    init?(entry: ContributedEntry) {
        guard let shape = entry.fields["shape"]?.stringValue.flatMap(Shape.init(rawValue:)) else { return nil }
        plugin = entry.plugin
        pluginName = entry.pluginName
        tool = entry.id
        self.shape = shape
        func key(_ name: String) -> String? {
            guard let key = entry.fields[name]?.stringValue, !key.isEmpty, key.count <= 64 else { return nil }
            return key
        }
        func columns(_ name: String, limit: Int) -> [Column] {
            guard case .array(let list)? = entry.fields[name] else { return [] }
            return list.prefix(limit).compactMap { value in
                guard let key = value.objectValue?["key"]?.stringValue, !key.isEmpty, key.count <= 64 else { return nil }
                return Column(key: key, label: ContributedText.line(value.objectValue?["label"]?.stringValue, limit: 64))
            }
        }
        if let path = entry.fields["items"]?.stringValue, !path.isEmpty {
            let parts = path.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
            guard path.count <= 128, parts.count <= Limits.pathParts, !parts.contains(where: \.isEmpty) else { return nil }
            items = parts
        }
        self.columns = columns("columns", limit: Limits.columns)
        fields = columns("fields", limit: Limits.fields)
        before = key("before")
        after = key("after")
        file = key("file")
        data = key("data")
        title = key("title")
        url = key("url")
        detail = key("detail")
        children = key("children")
        switch shape {
        case .diff: guard before != nil, after != nil else { return nil }
        case .image: guard data != nil else { return nil }
        case .linkList: guard title != nil, url != nil else { return nil }
        case .tree: guard title != nil, children != nil else { return nil }
        case .table, .keyValue: break
        }
    }

    /// The renderer a plugin declares for one of its own tools. The first plugin to declare one
    /// for a tool is its owner, so there is never a choice between two.
    static func renderer(for tool: String?, in registry: ContributionRegistry?) -> ResultRenderer? {
        guard let tool, let registry else { return nil }
        guard let entry = registry.entries(of: point, key: "tool").first(where: { $0.id == tool }),
              registry.thirdParty(entry.plugin, hasTool: tool) else { return nil }
        return ResultRenderer(entry: entry)
    }

    // MARK: Drawing

    struct Link: Identifiable, Equatable, Sendable {
        let id: Int
        let title: String
        /// An https address. Nil for anything else: the row is then text.
        let url: URL?
        /// The address's host, shown beside the title so the person sees where a click goes.
        let host: String?
        var detail: String?
    }

    struct TreeRow: Identifiable, Equatable, Sendable {
        let id: Int
        let depth: Int
        let title: String
        var detail: String?
        var hasChildren = false
    }

    enum Drawing: Equatable {
        case table(items: [OrderedJSON], columns: [String]?, labels: [String: String])
        case fields(keys: [String]?, labels: [String: String])
        case diff(ResultChanges)
        case image(ResultImages, caption: String?)
        case links([Link], more: Int)
        case tree([TreeRow], more: Int)
    }

    /// The top-level members the shape places. The rest stay under "More fields".
    var placed: [String] {
        switch shape {
        case .table, .linkList, .tree: Array(items.prefix(1))
        case .keyValue: fields.map(\.key)
        case .diff: [before, after, file].compactMap { $0 }
        case .image: [data, title].compactMap { $0 }
        }
    }

    private func list(in value: OrderedJSON) -> [OrderedJSON]? {
        var at = value
        for part in items {
            guard let next = at[part] else { return nil }
            at = next
        }
        return at.items
    }

    /// What the result gives this shape. Nil when it does not fit (rule 2).
    func drawing(of value: OrderedJSON?) -> Drawing? {
        guard let value else { return nil }
        switch shape {
        case .table:
            guard let rows = list(in: value), !rows.isEmpty, rows.allSatisfy({ $0.members != nil }) else { return nil }
            let keys = columns.map(\.key)
            // A declared column no row holds is not this result's shape.
            guard keys.allSatisfy({ key in rows.contains { $0[key] != nil } }) else { return nil }
            return .table(items: rows, columns: keys.isEmpty ? nil : keys, labels: labels(columns))
        case .keyValue:
            guard let members = value.members, !members.isEmpty else { return nil }
            let keys = fields.map(\.key).filter { value[$0] != nil }
            guard fields.isEmpty || !keys.isEmpty else { return nil }
            return .fields(keys: fields.isEmpty ? nil : keys, labels: labels(fields))
        case .diff:
            guard let before, let after, let old = value[before]?.string, let new = value[after]?.string,
                  old.utf8.count <= Limits.sideBytes, new.utf8.count <= Limits.sideBytes else { return nil }
            let path = file.flatMap { ContributedText.line(value[$0]?.string, limit: 256) }
            let block = ChangeBlock(path: path ?? "Change", isNewFile: old.isEmpty, state: ResultChanges.compare(old: old, new: new))
            return .diff(ResultChanges(blocks: [block], unread: 0, undrawn: 0))
        case .image:
            guard let data, let encoded = value[data]?.string else { return nil }
            let caption = title.flatMap { ContributedText.line(value[$0]?.string, limit: 128) }
            guard let png = ResultImages.png(encoded) else { return .image(ResultImages(images: [], unkept: [.png]), caption: caption) }
            return .image(ResultImages(images: [.init(format: .png, data: png)], unkept: []), caption: caption)
        case .linkList:
            guard let rows = list(in: value), !rows.isEmpty, let title, let url else { return nil }
            var links: [Link] = []
            for row in rows.prefix(Limits.links) {
                guard let name = ContributedText.line(row[title]?.string, limit: 256) else { continue }
                let address = row[url]?.string.flatMap(Self.https)
                links.append(Link(id: links.count, title: name, url: address, host: address?.host(percentEncoded: false),
                                  detail: detail.flatMap { ContributedText.line(row[$0]?.string, limit: 256) }))
            }
            guard !links.isEmpty else { return nil }
            return .links(links, more: max(0, rows.count - Limits.links))
        case .tree:
            guard let roots = list(in: value), !roots.isEmpty, let title, let children else { return nil }
            var rows: [TreeRow] = []
            var more = 0
            func walk(_ nodes: [OrderedJSON], depth: Int) {
                for node in nodes {
                    guard let name = ContributedText.line(node[title]?.string, limit: 256) else { continue }
                    guard rows.count < Limits.treeRows else { more += 1; continue }
                    let under = node[children]?.items ?? []
                    rows.append(TreeRow(id: rows.count, depth: depth, title: name,
                                        detail: detail.flatMap { ContributedText.line(node[$0]?.string, limit: 256) },
                                        hasChildren: !under.isEmpty))
                    if depth + 1 < Limits.treeDepth { walk(under, depth: depth + 1) } else { more += under.count }
                }
            }
            walk(roots, depth: 0)
            guard !rows.isEmpty else { return nil }
            return .tree(rows, more: more)
        }
    }

    private func labels(_ columns: [Column]) -> [String: String] {
        Dictionary(columns.compactMap { column in column.label.map { (column.key, $0) } }, uniquingKeysWith: { first, _ in first })
    }

    /// An https address with a host and no user or password, at most 2,048 characters.
    static func https(_ text: String) -> URL? {
        guard text.utf8.count <= Limits.url, let parts = URLComponents(string: text), parts.scheme?.lowercased() == "https",
              let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil else { return nil }
        return parts.url
    }
}

// MARK: - Molecules

/// Titled links. A title with an https address is a link that opens in the browser on a click;
/// its host is shown beside it. Any other row is text.
struct DeclaredLinkList: View {
    @Environment(\.openURL) private var openURL
    let links: [ResultRenderer.Link]
    let more: Int
    let metrics: PrettyMetrics
    var hidesSecrets = false

    private func shown(_ text: String) -> String { hidesSecrets ? SecretValues.masked(prose: text).text : text }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(links) { link in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Image(systemName: "link").font(.system(size: metrics.detailSize - 1.5, weight: .medium))
                        .foregroundStyle(.inkSecondary).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            if let url = link.url {
                                PrettyLinkButton(title: shown(link.title), size: metrics.bodySize, wraps: true) { openURL(url) }
                                    .accessibilityLabel(shown(link.title))
                                    .accessibilityHint("Opens \(link.host ?? "the link") in the browser")
                                    .help(url.absoluteString)
                            } else {
                                Text(verbatim: shown(link.title)).font(metrics.body).foregroundStyle(Palette.foreground)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            if let host = link.host {
                                Text(verbatim: host).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary).lineLimit(1)
                            }
                        }
                        if let detail = link.detail {
                            Text(verbatim: shown(detail)).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if more > 0 {
                Text(more == 1 ? "1 more link is in Source." : "\(more) more links are in Source.")
                    .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Links")
    }
}

/// Nested rows, each indented under its parent.
struct DeclaredTree: View {
    let rows: [ResultRenderer.TreeRow]
    let more: Int
    let metrics: PrettyMetrics
    var hidesSecrets = false

    private func shown(_ text: String) -> String { hidesSecrets ? SecretValues.masked(prose: text).text : text }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(rows) { row in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: row.hasChildren ? "chevron.down" : "circle.fill")
                        .font(.system(size: row.hasChildren ? 8 : 4, weight: .semibold))
                        .foregroundStyle(.inkSecondary).frame(width: 10).accessibilityHidden(true)
                    Text(verbatim: shown(row.title)).font(.system(size: metrics.detailSize + 0.5))
                        .foregroundStyle(Palette.foreground).lineLimit(2)
                    if let detail = row.detail {
                        Text(verbatim: shown(detail)).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary).lineLimit(1)
                    }
                }
                .padding(.leading, CGFloat(row.depth) * 14)
                .accessibilityElement(children: .combine)
                .accessibilityLabel("Level \(row.depth + 1): \(shown(row.title))" + (row.detail.map { ", \(shown($0))" } ?? ""))
            }
            if more > 0 {
                Text(more == 1 ? "1 more row is in Source." : "\(more) more rows are in Source.")
                    .font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Tree")
    }
}

// MARK: - Organism

/// A result drawn in the shape its tool's plugin declared, then one quiet line naming the plugin.
struct DeclaredResultBody: View {
    let drawing: ResultRenderer.Drawing
    let renderer: ResultRenderer
    let payload: ResultPayload
    let metrics: PrettyMetrics
    var hidesSecrets = false
    var hidesChangeText = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            switch drawing {
            case .table(let items, let columns, let labels):
                ResultRecordTable(items: items, metrics: metrics, hidesSecrets: hidesSecrets, columns: columns, labels: labels)
            case .fields(let keys, let labels):
                ResultFieldList(rows: ResultField.rows(payload.value ?? .null, keys: keys, shortened: payload.shortened),
                                metrics: metrics, hidesSecrets: hidesSecrets, labels: labels)
            case .diff(let changes):
                ResultChangeList(changes: changes, metrics: metrics, hidesSecrets: hidesChangeText)
            case .image(let images, let caption):
                ResultImageRow(images: images, metrics: metrics)
                if let caption {
                    Text(verbatim: caption).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary)
                }
            case .links(let links, let more):
                DeclaredLinkList(links: links, more: more, metrics: metrics, hidesSecrets: hidesSecrets)
            case .tree(let rows, let more):
                DeclaredTree(rows: rows, more: more, metrics: metrics, hidesSecrets: hidesSecrets)
            }
            Text(verbatim: "Shape from the plugin \(renderer.pluginName)")
                .font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary)
                .accessibilityLabel("Drawn in the shape the plugin \(renderer.pluginName) declares")
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
