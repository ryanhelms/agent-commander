import Observation
import SwiftUI

// What third-party plugins contribute to the points beyond navigation, pages, themes and layouts
// (plugin platform, items 6.9 to 6.11 and 6.13), as the shell reads them.
//
// The service checks every entry against its point's schema before it publishes it
// (plugin-api/*.schema.json). The app checks again, because the cache and an older service can
// hold anything: an entry is untrusted data from another process.
//
// ATOMIC LEVEL: Values, one feature model, two molecules and four organisms.
//
//   ContributedLimits        the most of each thing the app reads or draws
//   ContributedText          a plugin's text made safe to draw: one line, no control characters
//   ContributedEntry         one entry of a point, with the plugin that made it
//   ContributionRegistry.entries(of:)   a point's entries, checked and bounded
//   ContributedFigure        a wall tile, a PiP row or a toolbar readout: title, figure, tone, target
//   ContributedAction        a context action: where it is offered and what a press sends
//   ContributedOpenHandler   a request kind and the place it lands on
//   ContributedLink          an agentcommander://plugin/… link, and what it would open
//   ContributedSearchProvider, ContributedSearchResult, ContributedOnboardingStep
//   ContributionHost         feature model: data sources followed while a surface shows, a press
//                            sent to a plugin, a place opened, a link waiting for the person
//   ContributedFigureRow     molecule: symbol, title, detail, figure; a button when it opens a place
//   ContributedActionItems   molecule: a menu's buttons for the actions offered on one subject
//   ContributedToolbarReadouts   organism: `toolbar.readouts` as cells of the toolbar's strip
//   ContributedRows          organism: `pip.rows` under the PiP's request
//   ContributedLinkSheet     organism: what a link would open, with Open and Not now
//   ContributedSearchPanel   organism: providers and results in the workspace toolbar popover
//   ContributedOnboardingList   organism: a plugin's setup steps
//
// The rules:
//   1. Only a third-party plugin's entries are read here, at most `perPlugin` per plugin and
//      `perPoint` in all. An entry's ID starts with its plugin's ID and a dot.
//   2. Every string a plugin sends is drawn as plain text, cut to a bound. Nothing is run, and
//      nothing is fetched.
//   3. A place a press opens is one of the same plugin's own places. A page a press is sent to is
//      one of the same plugin's own pages.
//   4. Nothing is sent to a plugin without the person's press, except reading a page whose data
//      source a figure on screen is bound to.
//   5. A link never opens anything by itself. It waits in a sheet that says what it would open.

enum ContributedLimits {
    static let perPlugin = 8
    static let perPoint = 24
    /// Pages whose sources are followed at once.
    static let pages = 8
    static let title = 64
    static let figure = 16
    static let detail = 128
    static let query = 256
    static let item = 256
    static let results = 20
    /// The text an attachment or a slash command adds to a message, in bytes.
    static let insert = 16 << 10
    /// Figures on one surface.
    static let readouts = 3
    static let rows = 3
    static let tiles = 6
    /// Rows of one list a source's value holds.
    static let listRows = 20
}

enum ContributedText {
    /// One line of plain text: control characters and line breaks become spaces, the ends are
    /// trimmed, and the text is cut to `limit` characters. Nil when nothing is left.
    static func line(_ text: String?, limit: Int) -> String? {
        guard let text else { return nil }
        let scalars = text.unicodeScalars.prefix(limit * 4).map { scalar -> Character in
            CharacterSet.controlCharacters.contains(scalar) || CharacterSet.newlines.contains(scalar) ? " " : Character(scalar)
        }
        let cleaned = String(scalars).trimmingCharacters(in: .whitespaces)
        guard !cleaned.isEmpty else { return nil }
        return cleaned.count > limit ? String(cleaned.prefix(limit - 1)) + "…" : cleaned
    }

    /// Text of several lines, as a message holds it: control characters other than line breaks
    /// and tabs are dropped, and the text is cut to `bytes` of UTF-8 at a character boundary.
    static func block(_ text: String?, bytes: Int = ContributedLimits.insert) -> String? {
        guard let text else { return nil }
        var kept = String.UnicodeScalarView()
        var size = 0
        for scalar in text.unicodeScalars {
            if CharacterSet.controlCharacters.contains(scalar), scalar != "\n", scalar != "\t" { continue }
            let width = String(scalar).utf8.count
            if size + width > bytes { break }
            size += width
            kept.append(scalar)
        }
        let block = String(kept).trimmingCharacters(in: .whitespacesAndNewlines)
        return block.isEmpty ? nil : block
    }

    /// A list a source's value holds, as the host keeps it: `{"rows": [...]}` and nothing else,
    /// the first `ContributedLimits.listRows` rows, each an object of at most eight short strings.
    /// A row of any other shape is left out, and any other value is nil. The surface that draws
    /// the list reads the rows' own fields.
    static func list(_ value: ContractJSON?) -> ContractJSON? {
        guard let fields = value?.objectValue, fields.count == 1, case .array(let rows)? = fields["rows"] else { return nil }
        let kept = rows.prefix(ContributedLimits.listRows).compactMap { row -> ContractJSON? in
            guard let cells = row.objectValue, cells.count <= 8 else { return nil }
            var next: [String: ContractJSON] = [:]
            for (key, cell) in cells {
                guard key.count <= 32, let text = cell.stringValue, text.count <= 256 else { return nil }
                next[key] = .string(text)
            }
            return .object(next)
        }
        return .object(["rows": .array(kept)])
    }

    /// A local ID as the contract writes it.
    static func isID(_ text: String) -> Bool {
        guard let first = text.unicodeScalars.first, text.count <= 128, ("a"..."z").contains(Character(first)) else { return false }
        return text.unicodeScalars.allSatisfy { scalar in
            ("a"..."z").contains(Character(scalar)) || ("0"..."9").contains(Character(scalar)) || "_.:-".unicodeScalars.contains(scalar)
        }
    }
}

/// One entry of a point, with the plugin that made it.
struct ContributedEntry: Identifiable, Equatable, Sendable {
    let plugin: String
    let pluginName: String
    /// What names the entry within its point: its `id`, or the tool it is about.
    let id: String
    let fields: [String: ContractJSON]

    /// A field's text on one line, cut to `limit`.
    func text(_ key: String, limit: Int = ContributedLimits.title) -> String? {
        ContributedText.line(fields[key]?.stringValue, limit: limit)
    }

    /// A field that names something of the same plugin: an ID that starts with the plugin's ID.
    func own(_ key: String) -> String? {
        guard let id = fields[key]?.stringValue, ContributedText.isID(id), id.hasPrefix(plugin + ".") else { return nil }
        return id
    }

    /// A field that is a short name, such as a command.
    func name(_ key: String) -> String? {
        guard let name = fields[key]?.stringValue, name.count <= 64, ContributedText.isID(name) else { return nil }
        return name
    }

    var order: Int {
        if case .number(let order)? = fields["order"], order >= 0, order < 1_000_000 { return Int(order) }
        return Int.max
    }

    var tone: Tone {
        Tone(fields["tone"]?.stringValue.flatMap(ContractTone.init(rawValue:)))
    }
}

extension ContributionRegistry {
    /// A point's third-party entries by rule 1: plugins by name, then by ID; inside a plugin by
    /// `order`, then as listed. `key` names the field that identifies an entry. An entry whose ID
    /// is outside its plugin's namespace, or is taken already, is left out.
    func entries(of point: String, key: String = "id") -> [ContributedEntry] {
        var seen = Set<String>()
        var entries: [ContributedEntry] = []
        let plugins = thirdParty.sorted { ($0.name.lowercased(), $0.id) < ($1.name.lowercased(), $1.id) }
        for plugin in plugins {
            var own: [ContributedEntry] = []
            for value in (plugin.points[point] ?? []).prefix(ContributedLimits.perPlugin * 4) {
                guard let fields = value.objectValue, let id = fields[key]?.stringValue, id.count <= 128,
                      id.hasPrefix(plugin.id + "."), seen.insert(id).inserted else { continue }
                own.append(ContributedEntry(plugin: plugin.id, pluginName: ContributedText.line(plugin.name, limit: 64) ?? plugin.id,
                                            id: id, fields: fields))
                if own.count == ContributedLimits.perPlugin { break }
            }
            // A stable sort: entries without an order keep the order they were listed in.
            entries += own.enumerated().sorted { ($0.element.order, $0.offset) < ($1.element.order, $1.offset) }.map(\.element)
            if entries.count >= ContributedLimits.perPoint { break }
        }
        return Array(entries.prefix(ContributedLimits.perPoint))
    }

    /// The third-party plugin with this ID, when it has the page.
    func thirdParty(_ plugin: String, hasPage page: String) -> Bool {
        thirdParty.first { $0.id == plugin }?.page(page) != nil
    }

    /// A place's title, when a third-party plugin contributes it.
    func thirdPartyPlaceTitle(_ place: String) -> String? {
        thirdPartyOwner(of: place)?.navigation.places.first { $0.place.id == place }?.place.title
    }
}

// MARK: - Figures: wall tiles, PiP rows and toolbar readouts

/// A titled figure with a tone, and the place a press opens.
struct ContributedFigure: Identifiable, Equatable, Sendable {
    static let wallTiles = "wall.tiles"
    static let pipRows = "pip.rows"
    static let toolbarReadouts = "toolbar.readouts"

    let id: String
    let plugin: String
    let pluginName: String
    var title: String
    var symbol: String?
    var figure: String?
    var detail: String?
    var tone: Tone = .neutral
    /// The page and data source the figure follows.
    var source: (page: ContributionHost.Page, id: String)?
    /// One of the plugin's own places.
    var opens: String?

    static func == (lhs: ContributedFigure, rhs: ContributedFigure) -> Bool {
        lhs.id == rhs.id && lhs.plugin == rhs.plugin && lhs.pluginName == rhs.pluginName && lhs.title == rhs.title
            && lhs.symbol == rhs.symbol && lhs.figure == rhs.figure && lhs.detail == rhs.detail && lhs.tone == rhs.tone
            && lhs.source?.page == rhs.source?.page && lhs.source?.id == rhs.source?.id && lhs.opens == rhs.opens
    }

    /// The point's figures, at most `limit`. A source is kept only when its page is the plugin's
    /// own, and a target only when it is one of the plugin's own places.
    static func list(_ point: String, in registry: ContributionRegistry, limit: Int) -> [ContributedFigure] {
        registry.entries(of: point).compactMap { entry -> ContributedFigure? in
            guard let title = entry.text("title") else { return nil }
            var figure = ContributedFigure(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title)
            figure.symbol = entry.fields["symbol"]?.stringValue
            figure.figure = entry.text("figure", limit: ContributedLimits.figure)
            figure.detail = entry.text("detail", limit: ContributedLimits.detail)
            figure.tone = entry.tone
            if let page = entry.own("page"), let source = entry.own("source"), registry.thirdParty(entry.plugin, hasPage: page) {
                figure.source = (ContributionHost.Page(plugin: entry.plugin, page: page), source)
            }
            if let place = entry.own("opens"), registry.thirdPartyOwner(of: place)?.id == entry.plugin { figure.opens = place }
            return figure
        }
        .prefix(limit).map { $0 }
    }

    /// The figure with its source's value: the value's title is the figure, its detail the line
    /// and its tone the tone. A field the value leaves out keeps what the entry says.
    func resolved(_ data: ContractPageData?) -> ContributedFigure {
        guard let data else { return self }
        var next = self
        if let figure = ContributedText.line(data.title, limit: ContributedLimits.figure) { next.figure = figure }
        if let detail = ContributedText.line(data.detail, limit: ContributedLimits.detail) { next.detail = detail }
        if let tone = data.tone { next.tone = Tone(tone) }
        return next
    }

    /// What is read out for the whole figure.
    var spoken: String {
        [title, figure, detail].compactMap { $0 }.joined(separator: ", ") + ", from \(pluginName)"
    }
}

// MARK: - Context actions

/// An action a plugin offers in a menu. A press sends the subject's ID, and nothing else.
struct ContributedAction: Identifiable, Equatable, Sendable {
    static let point = "context.actions"

    enum Subject: Equatable, Sendable {
        case run(String)
        case worker(String)
        /// A result of one of the plugin's own tools, in a worker's transcript.
        case toolResult(worker: String, tool: String)
        case place(String)

        var kind: String {
            switch self {
            case .run: "run"
            case .worker: "worker"
            case .toolResult: "tool_result"
            case .place: "place"
            }
        }

        /// What the plugin is sent.
        var args: ContractJSON {
            switch self {
            case .run(let id): .object(["run": .string(id)])
            case .worker(let id): .object(["worker": .string(id)])
            case .toolResult(let worker, let tool): .object(["worker": .string(worker), "tool": .string(tool)])
            case .place(let id): .object(["place": .string(id)])
            }
        }
    }

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    let page: ContributionHost.Page
    let command: String
    var opens: String?

    /// The actions offered on a subject. A place and a tool result are offered only their own
    /// plugin's actions, so no plugin learns of another's place or call.
    static func list(for subject: Subject, in registry: ContributionRegistry) -> [ContributedAction] {
        registry.entries(of: point).compactMap { entry -> ContributedAction? in
            guard entry.fields["on"]?.stringValue == subject.kind, let title = entry.text("title"),
                  let page = entry.own("page"), registry.thirdParty(entry.plugin, hasPage: page),
                  let command = entry.name("command") else { return nil }
            switch subject {
            case .place(let place): guard registry.thirdPartyOwner(of: place)?.id == entry.plugin else { return nil }
            case .toolResult(_, let tool): guard registry.thirdParty(entry.plugin, hasTool: tool) else { return nil }
            case .run, .worker: break
            }
            var action = ContributedAction(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title,
                                           page: ContributionHost.Page(plugin: entry.plugin, page: page), command: command)
            if let place = entry.own("opens"), registry.thirdPartyOwner(of: place)?.id == entry.plugin { action.opens = place }
            return action
        }
    }
}

extension ContributionRegistry {
    static let toolsPoint = "tools"

    /// Whether the plugin lists a tool with this ID in its own `tools` entries.
    func thirdParty(_ plugin: String, hasTool tool: String) -> Bool {
        (thirdParty.first { $0.id == plugin }?.points[Self.toolsPoint] ?? []).contains { $0.objectValue?["id"]?.stringValue == tool }
    }

    /// The third-party plugin whose `tools` entries list this tool: the first, by plugin ID.
    func thirdPartyOwner(ofTool tool: String) -> PluginContributions? {
        thirdParty.sorted { $0.id < $1.id }.first { thirdParty($0.id, hasTool: tool) }
    }
}

// MARK: - Open handlers and links

/// A request kind a plugin names, and where it lands.
struct ContributedOpenHandler: Identifiable, Equatable, Sendable {
    static let point = "open.handlers"

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    /// One of the plugin's own places.
    let place: String
    /// Where the item's ID is sent once the place shows. Nil opens the place alone.
    var target: (page: ContributionHost.Page, command: String)?

    static func == (lhs: ContributedOpenHandler, rhs: ContributedOpenHandler) -> Bool {
        lhs.id == rhs.id && lhs.plugin == rhs.plugin && lhs.pluginName == rhs.pluginName && lhs.title == rhs.title
            && lhs.place == rhs.place && lhs.target?.page == rhs.target?.page && lhs.target?.command == rhs.target?.command
    }

    static func list(in registry: ContributionRegistry) -> [ContributedOpenHandler] {
        registry.entries(of: point).compactMap { entry -> ContributedOpenHandler? in
            guard let title = entry.text("title"), let place = entry.own("place"),
                  registry.thirdPartyOwner(of: place)?.id == entry.plugin else { return nil }
            var handler = ContributedOpenHandler(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title, place: place)
            if let page = entry.own("page"), let command = entry.name("command"), registry.thirdParty(entry.plugin, hasPage: page) {
                handler.target = (ContributionHost.Page(plugin: entry.plugin, page: page), command)
            }
            return handler
        }
    }

    static func find(_ id: String, plugin: String, in registry: ContributionRegistry) -> ContributedOpenHandler? {
        list(in: registry).first { $0.id == id && $0.plugin == plugin }
    }
}

/// An `agentcommander://plugin/<plugin ID>/<name>?item=<text>` link. It names a plugin's
/// `url.handlers` entry and carries one item. It holds no action and no authority.
struct ContributedLink: Equatable, Identifiable, Sendable {
    static let point = "url.handlers"
    private static let scheme = "agentcommander"
    private static let host = "plugin"

    let plugin: String
    let name: String
    /// The item the link names, on one line, at most `ContributedLimits.item` characters.
    let item: String?

    var id: String { "\(plugin)/\(name)?\(item ?? "")" }

    /// Nil for any other link, and for one with a user, a port, a fragment, another parameter,
    /// or a plugin ID or name that is not written as the contract writes them.
    init?(url: URL) {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme?.lowercased() == Self.scheme, parts.host?.lowercased() == Self.host,
              parts.user == nil, parts.password == nil, parts.port == nil, parts.fragment == nil,
              url.absoluteString.utf8.count <= 2_048 else { return nil }
        let path = parts.path.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard path.count == 3, path[0].isEmpty, ContributedText.isID(path[1]), path[1].contains("."), !path[1].contains(":"),
              path[2].count <= 32, ContributedText.isID(path[2]), !path[2].contains("."), !path[2].contains(":") else { return nil }
        let parameters = parts.queryItems ?? []
        guard parameters.count <= 1, parameters.allSatisfy({ $0.name == "item" }) else { return nil }
        plugin = path[1]
        name = path[2]
        item = ContributedText.line(parameters.first?.value, limit: ContributedLimits.item)
    }

    /// What the link would open: the plugin's `url.handlers` entry with this name, and the
    /// `open.handlers` entry it names. Nil when the plugin is not enabled or declares neither.
    func handler(in registry: ContributionRegistry) -> ContributedOpenHandler? {
        guard let entry = registry.entries(of: Self.point).first(where: { $0.plugin == plugin && $0.fields["name"]?.stringValue == name }),
              let opens = entry.own("opens") else { return nil }
        return ContributedOpenHandler.find(opens, plugin: plugin, in: registry)
    }
}

// MARK: - Search and onboarding

struct ContributedSearchProvider: Identifiable, Equatable, Sendable {
    static let point = "search.providers"

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    let page: ContributionHost.Page
    let command: String
    /// Where a chosen result lands.
    let handler: ContributedOpenHandler

    static func list(in registry: ContributionRegistry) -> [ContributedSearchProvider] {
        registry.entries(of: point).compactMap { entry -> ContributedSearchProvider? in
            guard let title = entry.text("title"), let page = entry.own("page"), registry.thirdParty(entry.plugin, hasPage: page),
                  let command = entry.name("command"), let opens = entry.own("opens"),
                  let handler = ContributedOpenHandler.find(opens, plugin: entry.plugin, in: registry) else { return nil }
            return ContributedSearchProvider(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title,
                                             page: ContributionHost.Page(plugin: entry.plugin, page: page), command: command, handler: handler)
        }
    }
}

struct ContributedSearchResult: Identifiable, Equatable, Sendable {
    let id: String
    let title: String
    var detail: String?
    /// What the landing handler is sent.
    var item: String?

    /// The results of a plugin's answer, `{"results": [{"id", "title", "detail", "item"}]}`, at
    /// most `ContributedLimits.results`. A result without an ID or a title is left out.
    static func read(_ answer: ContractJSON) -> [ContributedSearchResult] {
        guard case .array(let rows)? = answer.objectValue?["results"] else { return [] }
        var seen = Set<String>()
        var results: [ContributedSearchResult] = []
        for row in rows.prefix(ContributedLimits.results * 4) {
            guard let fields = row.objectValue, let id = ContributedText.line(fields["id"]?.stringValue, limit: 128),
                  let title = ContributedText.line(fields["title"]?.stringValue, limit: ContributedLimits.title * 2),
                  seen.insert(id).inserted else { continue }
            results.append(ContributedSearchResult(id: id, title: title,
                                                   detail: ContributedText.line(fields["detail"]?.stringValue, limit: ContributedLimits.detail),
                                                   item: ContributedText.line(fields["item"]?.stringValue, limit: ContributedLimits.item)))
            if results.count == ContributedLimits.results { break }
        }
        return results
    }
}

struct ContributedOnboardingStep: Identifiable, Equatable, Sendable {
    static let point = "onboarding.steps"

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    var detail: String?
    /// One of the plugin's own places, where the step is carried out.
    let opens: String
    /// The completion check.
    var source: (page: ContributionHost.Page, id: String)?

    static func == (lhs: ContributedOnboardingStep, rhs: ContributedOnboardingStep) -> Bool {
        lhs.id == rhs.id && lhs.plugin == rhs.plugin && lhs.pluginName == rhs.pluginName && lhs.title == rhs.title
            && lhs.detail == rhs.detail && lhs.opens == rhs.opens && lhs.source?.page == rhs.source?.page && lhs.source?.id == rhs.source?.id
    }

    static func list(in registry: ContributionRegistry) -> [ContributedOnboardingStep] {
        registry.entries(of: point).compactMap { entry -> ContributedOnboardingStep? in
            guard let title = entry.text("title"), let place = entry.own("opens"),
                  registry.thirdPartyOwner(of: place)?.id == entry.plugin else { return nil }
            var step = ContributedOnboardingStep(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title,
                                                 detail: entry.text("detail", limit: 256), opens: place)
            if let page = entry.own("page"), let source = entry.own("source"), registry.thirdParty(entry.plugin, hasPage: page) {
                step.source = (ContributionHost.Page(plugin: entry.plugin, page: page), source)
            }
            return step
        }
    }

    /// Done only when the source's value says `true`. A step without a source is never done.
    func isDone(_ data: ContractPageData?) -> Bool { data?.value?.boolValue == true }
}

// MARK: - Feature model

/// What the contributed surfaces share: the data sources they follow while they show, the one
/// way a press reaches a plugin, and the link that waits for the person.
@Observable @MainActor
final class ContributionHost {
    /// One page of one plugin.
    struct Page: Hashable, Sendable {
        let plugin: String
        let page: String
    }

    /// The service's page routes (PluginPage.swift).
    struct API: Sendable {
        var read: @Sendable (Page) async throws -> ContractPageView
        var events: @Sendable (Page) -> AsyncThrowingStream<PluginPageStream.Snapshot, Error>
        var command: @Sendable (Page, _ command: String, _ args: ContractJSON?) async throws -> ContractJSON
    }

    enum SendFailure: Error, Equatable {
        /// What was to be sent is over the bound, so nothing was sent.
        case tooLarge
        /// The plugin, or the service, did not answer the press.
        case failed(String)

        var sentence: String {
            switch self {
            case .tooLarge: "That is too long to send to the plugin."
            case .failed(let reason): reason
            }
        }
    }

    typealias Pause = @Sendable (_ failures: Int) async throws -> Void

    /// Each followed page's sources, by source ID.
    private(set) var values: [Page: [String: ContractPageData]] = [:]
    /// A link that arrived and waits for the person's answer.
    var pendingLink: ContributedLink?
    /// The plugins with a tool granted in the project of the run that shows. A surface whose text
    /// reaches an agent offers only these.
    @ObservationIgnored var granted: @MainActor () -> Set<String> = { [] }
    /// Shows a place in the main window.
    @ObservationIgnored var open: @MainActor (_ place: String) -> Void

    @ObservationIgnored private let api: API?
    @ObservationIgnored private let pause: Pause
    @ObservationIgnored private var followers: [Page: (count: Int, task: Task<Void, Never>)] = [:]

    init(api: API, pause: @escaping Pause = ContributionHost.backoff,
         open: @escaping @MainActor (String) -> Void = { CommanderWindowRouter.shared.open(CommanderOpenRequest(place: $0)) }) {
        self.api = api
        self.pause = pause
        self.open = open
    }

    /// Fixed values for a preview, a render or a test. It never connects. `answer` stands in for
    /// the plugin on a press.
    init(fixture values: [Page: [String: ContractPageData]] = [:], granted: Set<String> = [],
         answer: (@Sendable (Page, String, ContractJSON?) async throws -> ContractJSON)? = nil,
         open: @escaping @MainActor (String) -> Void = { _ in }) {
        self.values = values
        self.pause = { _ in }
        self.open = open
        self.granted = { granted }
        api = answer.map { answer in
            API(read: { _ in throw PluginPageStream.Failure.missing },
                events: { _ in AsyncThrowingStream { $0.finish(throwing: PluginPageStream.Failure.missing) } },
                command: answer)
        }
        isFixture = true
    }

    @ObservationIgnored private var isFixture = false

    /// Two, four, eight seconds and so on, to half a minute.
    static let backoff: Pause = { failures in
        try await Task.sleep(for: .seconds(min(30, 1 << min(max(failures, 1), 5))))
    }

    func value(_ page: Page, source: String) -> ContractPageData? { values[page]?[source] }

    func value(_ source: (page: Page, id: String)?) -> ContractPageData? {
        source.flatMap { value($0.page, source: $0.id) }
    }

    // MARK: Following

    /// A surface that shows these pages' figures appeared. Each page is read and followed once,
    /// however many surfaces show it. No more than `ContributedLimits.pages` are followed.
    func retain(_ pages: Set<Page>) {
        guard api != nil, !isFixture else { return }
        for page in pages.sorted(by: { ($0.plugin, $0.page) < ($1.plugin, $1.page) }) {
            if var held = followers[page] {
                held.count += 1
                followers[page] = held
            } else if followers.count < ContributedLimits.pages {
                followers[page] = (1, Task { [weak self] in await self?.follow(page) })
            }
        }
    }

    /// The surface went away. A page nobody shows is no longer followed, and its values are dropped.
    func release(_ pages: Set<Page>) {
        for page in pages {
            guard var held = followers[page] else { continue }
            held.count -= 1
            if held.count > 0 {
                followers[page] = held
            } else {
                held.task.cancel()
                followers[page] = nil
                values[page] = nil
            }
        }
    }

    private func follow(_ page: Page) async {
        guard let api else { return }
        var failures = 0
        while !Task.isCancelled {
            do {
                let view = try await api.read(page)
                guard !Task.isCancelled else { return }
                apply(page, view.sources)
                failures = 0
                for try await snapshot in api.events(page) {
                    guard !Task.isCancelled else { return }
                    apply(page, Array(snapshot.sources.values))
                }
            } catch let failure as PluginPageStream.Failure where failure != .disconnected {
                // The plugin is gone or refused: nothing to show, and a long wait before asking again.
                if values[page] != nil { values[page] = nil }
                failures = max(failures, 4)
            } catch {
                // A lost connection keeps the last values.
            }
            guard !Task.isCancelled else { return }
            failures += 1
            do { try await pause(failures) } catch { return }
        }
    }

    private func apply(_ page: Page, _ sources: [ContractPageSource]) {
        var next = values[page] ?? [:]
        for source in sources.prefix(PluginPageLimits.sources) {
            guard let value = source.value else { continue }
            // Only what a figure or a list reads is kept, so a large table never sits here.
            var kept = ContractPageData()
            kept.title = value.title
            kept.detail = value.detail
            kept.tone = value.tone
            if case .bool? = value.value { kept.value = value.value } else { kept.value = ContributedText.list(value.value) }
            next[source.source] = kept
        }
        if next != values[page] { values[page] = next }
    }

    // MARK: A press

    /// Sends one press to a plugin's page. Nothing is sent when the arguments are over 16 KiB.
    func send(_ page: Page, command: String, args: ContractJSON?) async -> Result<ContractJSON, SendFailure> {
        guard let api else { return .failure(.failed("The plugin can’t be reached from here.")) }
        if let args, let data = try? JSONEncoder().encode(args), data.count > 16 << 10 { return .failure(.tooLarge) }
        do {
            return .success(try await api.command(page, command, args))
        } catch {
            return .failure(.failed("The plugin didn’t answer. Try again."))
        }
    }

    /// Runs a context action: sends the subject's ID, then shows the action's place when it names
    /// one and the plugin accepted the press.
    @discardableResult func perform(_ action: ContributedAction, on subject: ContributedAction.Subject) async -> SendFailure? {
        switch await send(action.page, command: action.command, args: subject.args) {
        case .success:
            if let place = action.opens { open(place) }
            return nil
        case .failure(let failure):
            return failure
        }
    }

    /// Opens a handler: shows its place, then sends the item to the plugin when the handler names
    /// a command. Called only from the person's press.
    @discardableResult func open(_ handler: ContributedOpenHandler, item: String?) async -> SendFailure? {
        open(handler.place)
        guard let target = handler.target, let item = ContributedText.line(item, limit: ContributedLimits.item) else { return nil }
        if case .failure(let failure) = await send(target.page, command: target.command, args: .object(["item": .string(item)])) {
            return failure
        }
        return nil
    }

    /// Asks one provider for results. Called only when the person asks that provider.
    func search(_ provider: ContributedSearchProvider, query: String) async -> Result<[ContributedSearchResult], SendFailure> {
        guard let query = ContributedText.line(query, limit: ContributedLimits.query) else { return .success([]) }
        return await send(provider.page, command: provider.command, args: .object(["query": .string(query)]))
            .map(ContributedSearchResult.read)
    }
}

/// Follows the pages of the figures a surface shows, for as long as it shows.
private struct FollowsContributedPages: ViewModifier {
    let pages: Set<ContributionHost.Page>
    let host: ContributionHost?

    func body(content: Content) -> some View {
        content
            .onAppear { host?.retain(pages) }
            .onDisappear { host?.release(pages) }
            .onChange(of: pages) { old, new in
                host?.retain(new)
                host?.release(old)
            }
    }
}

extension View {
    func followsContributedPages(_ pages: Set<ContributionHost.Page>, host: ContributionHost?) -> some View {
        modifier(FollowsContributedPages(pages: pages, host: host))
    }
}

extension Array where Element == ContributedFigure {
    var pages: Set<ContributionHost.Page> { Set(compactMap { $0.source?.page }) }
}

// MARK: - Molecules

/// One contributed figure as a row: symbol, title, detail, then the figure in its tone. It is a
/// button when the figure opens a place, and text otherwise.
extension View {
    /// Return presses the contributed button that holds the keyboard. A plain macOS button answers
    /// Space by itself and leaves Return to the window's default button, so Return is answered
    /// here and Space is left to the button: one press, one opening. Only the key going down
    /// counts, without a modifier, so a held key opens once and no chord is taken. Nil answers
    /// nothing, and this never makes a view a keyboard stop.
    func opensOnReturn(_ open: (() -> Void)?) -> some View {
        onKeyPress(keys: [.return], phases: .down) { press in
            guard let open, press.modifiers.isDisjoint(with: [.command, .option, .control, .shift]) else { return .ignored }
            open()
            return .handled
        }
    }
}

struct ContributedFigureRow: View {
    @Environment(\.theme) private var theme
    let figure: ContributedFigure
    /// Nil leaves the row as text.
    var open: (() -> Void)? = nil
    var minHeight: CGFloat = 28

    var body: some View {
        if let open, figure.opens != nil {
            Button(action: open) { label(opens: true) }
                .buttonStyle(ShellRowButtonStyle())
                .opensOnReturn(open)
                .help("Open \(figure.title) in \(figure.pluginName)")
                .accessibilityLabel(figure.spoken)
                .accessibilityHint("Opens it on the plugin’s page")
                .accessibilityIdentifier("contributed-figure-\(figure.id)")
        } else {
            label(opens: false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(figure.spoken)
                .accessibilityIdentifier("contributed-figure-\(figure.id)")
        }
    }

    private func label(opens: Bool) -> some View {
        HStack(spacing: Space.s) {
            Image(systemName: PluginPageText.symbol(figure.symbol, fallback: "puzzlepiece.extension"))
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(.theme(\.color.secondary))
                .frame(width: 20)
                .accessibilityHidden(true)
            Text(verbatim: figure.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
            if let detail = figure.detail {
                Text(verbatim: detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: Space.s)
            if let value = figure.figure {
                Text(verbatim: value).themeType(theme.type.state).monospacedDigit().lineLimit(1)
                    .foregroundStyle(.theme(figure.tone == .neutral ? \.color.foreground : figure.tone.role))
                    .contentTransition(.numericText())
                    .animation(theme.motion.animation(theme.motion.standard), value: value)
            }
            if opens {
                Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
                    .accessibilityHidden(true)
            }
        }
        .frame(minHeight: minHeight)
        .contentShape(Rectangle())
    }
}

/// A menu's buttons for the actions plugins offer on one subject, each named with its plugin.
/// The caller reads the registry and the host, so the buttons work inside any menu.
struct ContributedActionItems: View {
    let subject: ContributedAction.Subject
    let registry: ContributionRegistry?
    let host: ContributionHost?
    /// A divider above the buttons, when there are any.
    var divides = false

    static func actions(_ subject: ContributedAction.Subject, _ registry: ContributionRegistry?, _ host: ContributionHost?) -> [ContributedAction] {
        guard let registry, host != nil, !registry.thirdPartyIsOffline else { return [] }
        return ContributedAction.list(for: subject, in: registry)
    }

    var body: some View {
        let actions = Self.actions(subject, registry, host)
        if !actions.isEmpty {
            if divides { Divider() }
            ForEach(actions) { action in
                Button("\(action.title) (\(action.pluginName))") {
                    Task { await host?.perform(action, on: subject) }
                }
                .accessibilityIdentifier("contributed-action-\(action.id)")
            }
        }
    }
}

// MARK: - Organisms

/// `toolbar.readouts` as cells of the toolbar's readout strip, at most three. A cell with a
/// target opens that place.
struct ContributedToolbarReadouts: View {
    @Environment(ContributionMirror.self) private var mirror: ContributionMirror?
    @Environment(ContributionHost.self) private var host: ContributionHost?

    static func cells(_ figures: [ContributedFigure], offline: Bool) -> [ShellReadout] {
        figures.map { figure in
            let value = offline ? ContributionRegistry.offlineFigure : (figure.figure ?? "–")
            return ShellReadout(id: figure.id, label: figure.title, value: value, tone: offline ? .neutral : figure.tone,
                                spoken: "\(figure.title), \(value), from \(figure.pluginName)",
                                isActionable: figure.opens != nil)
        }
    }

    static func figures(in registry: ContributionRegistry) -> [ContributedFigure] {
        ContributedFigure.list(ContributedFigure.toolbarReadouts, in: registry, limit: ContributedLimits.readouts)
    }

    /// Whether the strip draws anything. A host that gives the strip its own toolbar item asks
    /// first, so the toolbar holds no empty item.
    static func shows(in registry: ContributionRegistry) -> Bool { !figures(in: registry).isEmpty }

    var body: some View {
        let registry = mirror?.registry
        let figures = registry.map(Self.figures) ?? []
        if !figures.isEmpty {
            let shown = figures.map { $0.resolved(host?.value($0.source)) }
            ShellReadoutStrip(cells: Self.cells(shown, offline: registry?.thirdPartyIsOffline == true), open: { id in
                if let place = figures.first(where: { $0.id == id })?.opens { host?.open(place) }
            })
            .followsContributedPages(figures.pages, host: host)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Plugin readouts")
        }
    }
}

/// `pip.rows`: up to three figures under a request in the PiP. A row with a target opens that
/// place in the main window.
struct ContributedRows: View {
    @Environment(ContributionMirror.self) private var mirror: ContributionMirror?
    @Environment(ContributionHost.self) private var host: ContributionHost?
    @Environment(\.theme) private var theme
    var point = ContributedFigure.pipRows
    var limit = ContributedLimits.rows
    /// Room above the rows, taken only while a row is drawn.
    var topGap: CGFloat = 0
    /// The keyboard focus of the rows that open a place, by entry ID, in the window that draws
    /// them. A row that is text takes no focus.
    var focus: WindowFocusScope? = nil
    /// The row that held the keyboard left and no other row is there to take it.
    var lostFocus: () -> Void = {}
    /// The way back to a row after it opened a place. The default keeps none.
    var way = ContributedRowWay()
    /// True for a leaf of the surface, other than a row, that its window gives the keyboard to by
    /// itself. A row that Back returns to takes the keyboard from it, and from no other leaf.
    var landsByItself: @MainActor (WindowFocusTarget) -> Bool = { _ in false }
    /// The return to a row that is still asking for the keyboard.
    @State private var comingBack: Task<Void, Never>?
    /// The row and request that return is for.
    @State private var returningTo: ContributedRowReturn?

    /// The rows that open a place and are drawn now, in drawn order. None while third-party
    /// plugins are offline. Read from the registry as it is now, so a return can ask again later.
    static func opening(_ point: String, limit: Int, in registry: ContributionRegistry?) -> [String] {
        guard let registry, !registry.thirdPartyIsOffline else { return [] }
        return ContributedFigure.list(point, in: registry, limit: limit).filter { $0.opens != nil }.map(\.id)
    }

    var body: some View {
        let registry = mirror?.registry
        let figures = registry.map { ContributedFigure.list(point, in: $0, limit: limit) } ?? []
        let shows = !figures.isEmpty && registry?.thirdPartyIsOffline != true
        let standing = ContributedRowStanding(subject: way.subject, scope: focus?.target(""),
                                              rows: Self.opening(point, limit: limit, in: registry))
        // A stack of its own that stays while the rows come and go, so it can tell when the row
        // that held the keyboard left. Empty, it takes no room.
        VStack(spacing: 0) {
            if shows {
                VStack(spacing: 0) {
                    ForEach(Array(figures.enumerated()), id: \.element.id) { index, figure in
                        if index > 0 { ThemeRule() }
                        ContributedFigureRow(figure: figure.resolved(host?.value(figure.source)),
                                             open: figure.opens.map { place in { open(place, from: figure.id) } }, minHeight: 24)
                            .focused(figure.opens == nil ? nil : focus, key: figure.id)
                    }
                }
                .padding(.horizontal, Space.s)
                .padding(.top, topGap)
                .followsContributedPages(figures.pages, host: host)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("From plugins")
            }
        }
        // The next row takes the keyboard, then the one before it, then what the surface names.
        // A row that arrives, or whose figure changes, never takes it.
        .focusSuccession(shows ? figures.filter { $0.opens != nil }.map(\.id) : [], in: focus) { successor in
            if let successor, let focus { focus.settle(on: [focus.target(successor)]) } else { lostFocus() }
        }
        // Back from the place a row opened. The return is taken once, drawn or not. The row takes
        // the keyboard only when it is still drawn and the surface says its window may have it.
        // The person asked for it, so it comes before a leaf the window gave the keyboard to by
        // itself: another row, or one the surface names (`WindowFocusReturn`). The request's
        // reply keeps the keyboard, and so does anything the person presses or moves to after
        // Back. A row that is gone gets nothing here.
        //
        // The return belongs to that row of that request. Each attempt asks again whether the
        // surface still shows the request and the row still opens a place, so a row with the same
        // ID under another request never gets the keyboard from it.
        .onChange(of: way.returning, initial: true) { _, back in
            guard let back else { return }
            way.taken()
            guard back.isFresh(), let focus, standing.holds(back), way.isCurrent() else { return }
            let target = focus.target(back.row)
            // Read when asked: the mirror's registry and the surface's request as they are then.
            let isCurrent = way.isCurrent, live = mirror, rowsPoint = point, rowsLimit = limit
            let stands: @MainActor () -> Bool = {
                isCurrent() && Self.opening(rowsPoint, limit: rowsLimit, in: live?.registry).contains(back.row)
            }
            let automatic: @MainActor (WindowFocusTarget) -> Bool = { focus.key(of: $0) != nil || landsByItself($0) }
            // Read before the window is made key, so a window that would keep its keyboard is left
            // alone: a text responder the person is typing in keeps its key window.
            guard WindowFocusReturn.claim(target, over: focus.leaf, automatic: automatic, personActed: false,
                                          blocked: WindowFocusReturn.textHasKeyboard) != .yield,
                  way.claimKeyboard() else { return }
            comingBack?.cancel()
            returningTo = back
            // Made after the window is key: from here on, what the person presses is theirs.
            let watch = WindowFocusPressWatch()
            comingBack = Task { @MainActor in
                defer { watch.stop() }
                await focus.comeBack(to: target, watch: watch, automatic: automatic, unless: { !stands() })
            }
        }
        // The request, the focus scope or the rows changed under a return: it is over, unless the
        // same row of the same request still opens a place. A figure that changes on a row that
        // stays ends nothing, and a row that has the keyboard already keeps it.
        .onChange(of: standing) { was, now in
            if let returningTo, was.scope != now.scope || !now.holds(returningTo) { endReturn() }
        }
        .onDisappear { endReturn() }
    }

    private func endReturn() {
        comingBack?.cancel()
        comingBack = nil
        returningTo = nil
    }

    /// Opens a place of the row's own plugin in the main window. The surface hears of the press
    /// first, to keep the way back. Without a host nothing opens and nothing is kept.
    private func open(_ place: String, from row: String) {
        guard let host else { return }
        way.leave(row, place)
        host.open(place)
    }
}

/// The row of one request's PiP that Back returns the keyboard to, after the row opened a place
/// and Back left that place. It is taken within a second of Back or not at all, so a PiP that
/// shows later, or shows another request, moves nothing.
struct ContributedRowReturn: Equatable, Sendable {
    let request: String
    /// The row's entry ID.
    let row: String
    var at = Date()

    func isFresh(at now: Date = Date()) -> Bool { now.timeIntervalSince(at) < 1 }
}

/// What a return to a row depends on, as the rows are drawn: the request they are under, their
/// focus scope, and the rows that open a place. A return ends when its own row no longer stands.
struct ContributedRowStanding: Equatable {
    /// The request the rows are drawn under (`ContributedRowWay.subject`).
    var subject: String?
    /// The rows' focus scope, as the leaf of its empty key. Nil when the rows take no focus.
    var scope: WindowFocusTarget?
    /// The rows that open a place and are drawn. None while third-party plugins are offline.
    var rows: [String]

    /// True while `back`'s row is drawn under `back`'s own request and still opens a place.
    func holds(_ back: ContributedRowReturn) -> Bool {
        subject == back.request && scope != nil && rows.contains(back.row)
    }
}

/// A surface's way back to one of its rows. The surface that draws the rows supplies it; the rows
/// only report a press and take a return.
struct ContributedRowWay {
    /// The request the rows are drawn under. A return is taken only by the rows of its request.
    var subject: String? = nil
    /// True while the surface shows `subject`, read when asked and not when the rows were drawn.
    var isCurrent: @MainActor () -> Bool = { true }
    /// The row to return the keyboard to. Nil when Back asked for none on this surface.
    var returning: ContributedRowReturn? = nil
    /// A row is about to open a place.
    var leave: @MainActor (_ row: String, _ place: String) -> Void = { _, _ in }
    /// The rows have read `returning`. The surface forgets it.
    var taken: @MainActor () -> Void = {}
    /// Makes the rows' window ready for the keyboard. False leaves the keyboard where it is.
    var claimKeyboard: @MainActor () -> Bool = { true }
}

/// What a link would open. Nothing is opened and nothing is sent until the person chooses Open.
struct ContributedLinkSheet: View {
    @Environment(\.theme) private var theme
    let link: ContributedLink
    /// Nil when no enabled plugin handles the link.
    let handler: ContributedOpenHandler?
    let placeTitle: String?
    let open: () -> Void
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            Text(handler == nil ? "This link can’t be opened" : "Open this link?")
                .themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                .accessibilityAddTraits(.isHeader)
            if let handler {
                Text("A link from outside Agent Commander asks to open \(handler.title) in the plugin \(handler.pluginName).")
                    .themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Space.xs) {
                    fact("Plugin", "\(handler.pluginName) (\(handler.plugin))")
                    fact("Shows", placeTitle ?? handler.place)
                    if let item = link.item, handler.target != nil { fact("Sends the plugin", item) }
                }
                Text(link.item != nil && handler.target != nil
                     ? "Nothing has been opened or sent. Open shows the page and sends that text to the plugin."
                     : "Nothing has been opened or sent. Open shows the page.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text("No enabled plugin handles “\(link.plugin)/\(link.name)”. Nothing was opened or sent.")
                    .themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: Space.s) {
                Spacer(minLength: 0)
                if handler != nil {
                    Button("Not now", action: close).keyboardShortcut(.cancelAction)
                    Button("Open", action: open).keyboardShortcut(.defaultAction)
                        .accessibilityIdentifier("contributed-link-open")
                } else {
                    Button("Close", action: close).keyboardShortcut(.defaultAction)
                }
            }
        }
        .padding(Space.l)
        .frame(width: 440, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("A link asks to open a plugin’s page")
    }

    private func fact(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(label).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).frame(width: 120, alignment: .leading)
            Text(verbatim: value).themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                .lineLimit(3).textSelection(.enabled)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Searches one enabled provider at a time, on Search or Return.
struct ContributedSearchPanel: View {
    @Environment(\.theme) private var theme
    @FocusState private var queryFocused: Bool
    /// Moves the keyboard between the query and the result rows.
    @State private var keys = SearchResultKeys()
    /// The row that has the keyboard, as its target reports it.
    @State private var focusedResult: String?
    @State private var pressedResult: String?
    let providers: [ContributedSearchProvider]
    let host: ContributionHost?
    let session: WorkspaceSearchSession
    var focusRequest = 0
    /// Closes the panel and returns the keyboard to what opened it. Nil where nothing opened the
    /// panel (the component render), so Escape is left alone there.
    var dismiss: (() -> Void)?
    var openResult: () -> Void = {}

    init(providers: [ContributedSearchProvider], host: ContributionHost?, session: WorkspaceSearchSession,
         focusRequest: Int, dismiss: @escaping () -> Void, openResult: @escaping () -> Void) {
        self.providers = providers
        self.host = host
        self.session = session
        self.focusRequest = focusRequest
        self.dismiss = dismiss
        self.openResult = openResult
    }

    /// Fixed content for the standalone component render.
    init(providers: [ContributedSearchProvider], host: ContributionHost?, query: String = "",
         results: [ContributedSearchResult] = []) {
        self.providers = providers
        self.host = host
        session = WorkspaceSearchSession(provider: providers.first, query: query, results: results)
    }

    var body: some View {
        @Bindable var session = session
        VStack(alignment: .leading, spacing: Space.s) {
            Text("Search workspace")
                .themeType(theme.type.title)
                .foregroundStyle(.theme(\.color.foreground))
                .accessibilityAddTraits(.isHeader)
            HStack(spacing: Space.s) {
                Picker("Search in", selection: Binding(get: { session.provider?.id ?? "" }, set: { id in
                    session.select(providers.first { $0.id == id })
                })) {
                    if providers.isEmpty { Text("No providers").tag("") }
                    ForEach(providers) {
                        Text(verbatim: "\($0.title) (\($0.pluginName))").tag($0.id)
                    }
                }
                .pickerStyle(.menu)
                .labelsHidden()
                .accessibilityLabel("Search in")
                .controlSize(.small)
                .frame(maxWidth: 154)
                .disabled(providers.isEmpty)
                TextField("Search query", text: $session.query, prompt: Text(session.provider.map { "Search \($0.title)" } ?? "Search"))
                    .textFieldStyle(.plain)
                    .themeType(theme.type.body)
                    .focused($queryFocused)
                    .themeFieldBox(focused: queryFocused && focusedResult == nil, height: 30)
                    .disabled(session.provider == nil)
                    .onSubmit { session.search(using: host) }
                    .background {
                        SearchPanelKeys(down: { field in
                            guard let first = session.results.first, keys.focus(first.id) else { return false }
                            keys.query = field
                            return true
                        }, escape: { cancel(from: "key monitor") })
                    }
                Button("Search") { session.search(using: host) }
                    .buttonStyle(ThemeButtonStyle(compact: true))
                    .disabled(!session.canSearch || host == nil)
            }
            if let provider = session.provider {
                Text("Your search is sent to the plugin \(provider.pluginName) when you press Search.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                switch session.notice {
                case .empty:
                    note("\(provider.title) found nothing for that.")
                case .failed(let failure):
                    note(failure.sentence, tone: \.color.failure)
                case nil:
                    if !session.results.isEmpty {
                        ThemeRule()
                        if session.results.count > 9 {
                            ScrollView { resultRows(provider) }.frame(height: 305)
                        } else {
                            resultRows(provider)
                        }
                    }
                }
            } else {
                note("No enabled plugins provide search.")
            }
        }
        .defaultFocus($queryFocused, true)
        .onChange(of: focusRequest) { _, _ in focusQuery() }
        .onChange(of: session.provider == nil, initial: true) { _, _ in focusQuery() }
        // A new search removes the rows. If one of them had the keyboard, the query takes it back.
        .onChange(of: session.results.map(\.id)) { _, ids in
            guard let focusedResult, !ids.contains(focusedResult) else { return }
            self.focusedResult = nil
            returnToQuery()
        }
        .onExitCommand { cancel(from: "exit command") }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Search workspace")
    }

    private func focusQuery() {
        queryFocused = session.provider != nil
    }

    /// Escape closes the panel through `dismiss`, whichever control has the keyboard. False when
    /// nothing opened the panel.
    @discardableResult private func cancel(from source: String) -> Bool {
        guard let dismiss else { return false }
        WorkspaceSearchKeyboard.log.debug("escape: \(source, privacy: .public)")
        dismiss()
        return true
    }

    /// Hands the keyboard from a result row back to the query. The row is a native view, so the
    /// field Down left is asked directly. The focus state covers a field Down never left.
    private func returnToQuery() {
        guard session.provider != nil else { return }
        if !keys.focusQuery() { queryFocused = true }
    }

    private func handle(_ event: SearchResultTarget.Event, at index: Int, from provider: ContributedSearchProvider) {
        let result = session.results[index]
        switch event {
        case .focus(let has):
            if has { focusedResult = result.id } else if focusedResult == result.id { focusedResult = nil }
        case .press(let down):
            if down { pressedResult = result.id } else if pressedResult == result.id { pressedResult = nil }
        case .open:
            open(result, from: provider)
        case .move(let step):
            let next = index + step
            if session.results.indices.contains(next) {
                _ = keys.focus(session.results[next].id)
            } else if next < 0 {
                returnToQuery()
            }
        case .cancel:
            cancel(from: "result row")
        }
    }

    private func note(_ text: String, tone: KeyPath<Theme, ThemeColor> & Sendable = \.color.secondary) -> some View {
        Text(verbatim: text).themeType(theme.type.sub).foregroundStyle(.theme(tone))
    }

    private func resultRows(_ provider: ContributedSearchProvider) -> some View {
        VStack(spacing: 0) {
            ForEach(Array(session.results.enumerated()), id: \.element.id) { index, result in
                if index > 0 { ThemeRule() }
                HStack(spacing: Space.s) {
                    Text(verbatim: result.title).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                    if let detail = result.detail {
                        Text(verbatim: detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    }
                    Spacer(minLength: Space.s)
                    Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.theme(\.color.secondary))
                }
                .padding(.horizontal, 6)
                .frame(minHeight: 34)
                // The target below is the row's one button, and it speaks for these words.
                .accessibilityHidden(true)
                // A plain button takes the keyboard only while the system's keyboard navigation is
                // on, and focus state does not leave the field's text editor for it. The native
                // target takes the keyboard, the click and the accessibility press itself.
                .overlay {
                    SearchResultTarget(id: result.id,
                                       label: [result.title, result.detail].compactMap { $0 }.joined(separator: ", "),
                                       hint: "Opens it on the plugin’s page", keys: keys) { event in
                        guard session.results.indices.contains(index), session.results[index].id == result.id else { return }
                        handle(event, at: index, from: provider)
                    }
                }
                .modifier(ShellSelectable(isSelected: focusedResult == result.id, isPressed: pressedResult == result.id))
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Search results")
    }

    private func open(_ result: ContributedSearchResult, from provider: ContributedSearchProvider) {
        Task { await session.open(result, from: provider, using: host, dismiss: openResult) }
    }
}

/// Hears the search panel's two keys before the control that has the keyboard does. The monitor
/// follows `CockpitModeKeys`. It takes a press only while its own window has the keyboard, with no
/// modifier, and while no input method is composing. Every other key reaches the control as before.
///
/// - Down, while the query is being edited. The field's text editor takes the arrows as caret
///   moves, so a SwiftUI key handler on the field never hears the press. The query is the panel's
///   one text field.
/// - Escape, from any control in the panel. A control or the popover that took Escape first could
///   close the panel without the request to return the keyboard to what opened it. A click outside
///   is not a key press, so it closes the panel as before and moves no keyboard.
private struct SearchPanelKeys: NSViewRepresentable {
    /// Receives the field being edited. True when the press moved the keyboard. False leaves the
    /// press to the field.
    let down: (NSView?) -> Bool
    /// True when the panel closed. False leaves the press to the control that has the keyboard.
    let escape: () -> Bool

    final class Listener: NSView {
        var down: (NSView?) -> Bool = { _ in false }
        var escape: () -> Bool = { false }
        private var monitor: Any?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if window == nil {
                remove()
            } else if monitor == nil {
                monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown]) { [weak self] event in
                    guard let self else { return event }
                    // Local monitors run on the main thread. Only a Bool crosses the isolation boundary.
                    nonisolated(unsafe) let key = event
                    return MainActor.assumeIsolated { self.take(key) } ? nil : event
                }
            }
        }

        private func take(_ event: NSEvent) -> Bool {
            let chord: NSEvent.ModifierFlags = [.shift, .control, .option, .command]
            // AppKit sends a key press to the key window whatever window the event names, and a
            // press posted straight to the process names none. So ask which window has the keyboard.
            guard let window, window.isKeyWindow, event.modifierFlags.intersection(chord).isEmpty else { return false }
            let text = window.firstResponder as? NSTextView
            // Both keys belong to the input method while it is composing.
            if text?.hasMarkedText() == true { return false }
            switch event.keyCode {
            case 125:
                guard let text, text.isFieldEditor else { return false }
                return down(text.delegate as? NSView)
            case 53:
                return escape()
            default:
                return false
            }
        }

        private func remove() {
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
        }
    }

    func makeNSView(context: Context) -> Listener {
        let view = Listener()
        updateNSView(view, context: context)
        return view
    }

    func updateNSView(_ view: Listener, context: Context) {
        view.down = down
        view.escape = escape
    }
}

/// Finds the search panel's native focus targets: each result row, and the field that Down left.
@MainActor private final class SearchResultKeys {
    private let rows = NSMapTable<NSString, NSView>.strongToWeakObjects()
    weak var query: NSView?

    func register(_ row: NSView, for id: String) { rows.setObject(row, forKey: id as NSString) }

    /// True when the row took the keyboard.
    func focus(_ id: String) -> Bool { take(rows.object(forKey: id as NSString)) }

    /// True when the field that Down left took the keyboard back.
    func focusQuery() -> Bool { take(query) }

    private func take(_ view: NSView?) -> Bool {
        guard let view, let window = view.window else { return false }
        return window.makeFirstResponder(view)
    }
}

/// One search result's button, as a native view laid over the row. It takes the keyboard when
/// asked, whether or not the system's keyboard navigation is on, and reports what the row should
/// show and do. Tab reaches it only when keyboard navigation is on, as for any button.
private struct SearchResultTarget: NSViewRepresentable {
    enum Event {
        case focus(Bool)
        case press(Bool)
        case open
        /// Up is -1 and Down is 1.
        case move(Int)
        case cancel
    }

    let id: String
    let label: String
    let hint: String
    let keys: SearchResultKeys
    let send: (Event) -> Void

    final class Target: NSView {
        var send: (Event) -> Void = { _ in }
        var label = ""
        var hint = ""

        override var acceptsFirstResponder: Bool { true }
        override var canBecomeKeyView: Bool { super.canBecomeKeyView && NSApp.isFullKeyboardAccessEnabled }

        override func becomeFirstResponder() -> Bool {
            scrollToVisible(bounds)
            send(.focus(true))
            return true
        }

        override func resignFirstResponder() -> Bool {
            send(.focus(false))
            return true
        }

        override func keyDown(with event: NSEvent) {
            let chord: NSEvent.ModifierFlags = [.shift, .control, .option, .command]
            guard event.modifierFlags.intersection(chord).isEmpty else { return super.keyDown(with: event) }
            switch event.keyCode {
            case 36, 76, 49:
                // Return, Enter and Space open once: a held key does not open again.
                if !event.isARepeat { send(.open) }
            case 126: send(.move(-1))
            case 125: send(.move(1))
            case 53: send(.cancel)
            default: super.keyDown(with: event)
            }
        }

        override func mouseDown(with event: NSEvent) { send(.press(true)) }

        override func mouseDragged(with event: NSEvent) { send(.press(holds(event))) }

        override func mouseUp(with event: NSEvent) {
            send(.press(false))
            if holds(event) { send(.open) }
        }

        private func holds(_ event: NSEvent) -> Bool {
            bounds.contains(convert(event.locationInWindow, from: nil))
        }

        override func isAccessibilityElement() -> Bool { true }
        override func accessibilityRole() -> NSAccessibility.Role? { .button }
        override func accessibilityLabel() -> String? { label }
        override func accessibilityHelp() -> String? { hint }
        override func isAccessibilityFocused() -> Bool { window?.firstResponder === self }

        override func setAccessibilityFocused(_ focused: Bool) {
            if focused { window?.makeFirstResponder(self) }
        }

        override func accessibilityPerformPress() -> Bool {
            send(.open)
            return true
        }
    }

    func makeNSView(context: Context) -> Target {
        let view = Target()
        updateNSView(view, context: context)
        return view
    }

    func updateNSView(_ view: Target, context: Context) {
        view.send = send
        view.label = label
        view.hint = hint
        keys.register(view, for: id)
    }
}

/// The plugins' setup steps, each with whether it is done. Provisional: no place in the window
/// shows it yet.
struct ContributedOnboardingList: View {
    @Environment(\.theme) private var theme
    let steps: [ContributedOnboardingStep]
    let host: ContributionHost?

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(steps.enumerated()), id: \.element.id) { index, step in
                let done = step.isDone(host?.value(step.source))
                if index > 0 { ThemeRule() }
                Button { host?.open(step.opens) } label: {
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        Image(systemName: done ? "checkmark.circle.fill" : "circle")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(.theme(done ? \.color.working : \.color.secondary))
                            .frame(width: 20).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: step.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                            if let detail = step.detail {
                                Text(verbatim: detail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                                    .lineLimit(2).multilineTextAlignment(.leading)
                            }
                        }
                        Spacer(minLength: Space.s)
                        Text(done ? "Done" : "To do").themeType(theme.type.state)
                            .foregroundStyle(.theme(done ? \.color.working : \.color.secondary))
                        Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                            .foregroundStyle(.theme(\.color.secondary)).accessibilityHidden(true)
                    }
                    .padding(.vertical, Space.xs)
                    .frame(minHeight: 28).contentShape(Rectangle())
                }
                .buttonStyle(ShellRowButtonStyle())
                .accessibilityLabel("\(step.title), \(done ? "done" : "to do"), from \(step.pluginName)")
                .accessibilityHint("Opens the plugin’s page for this step")
            }
        }
        .followsContributedPages(Set(steps.compactMap { $0.source?.page }), host: host)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Plugin setup steps")
    }
}
