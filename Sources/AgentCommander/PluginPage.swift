import Foundation
import Observation

// A third-party plugin's declarative page, as the app holds it (plugin platform, item 3.2;
// plugin-api/README.md "Declarative pages").
//
// The plugin describes its page as a tree of host components; Commander draws it with its own
// atoms and molecules (PluginPageViews.swift). The service keeps the tree and the last value of
// every data source, and the app follows them over three owner routes:
//
//   GET  /v1/plugins/{id}/pages/{page}           the tree and each source's current value
//   GET  /v1/plugins/{id}/pages/{page}/events    `page` frames (the tree changed) and `data` frames
//   POST /v1/plugins/{id}/pages/{page}/commands  one press, sent back to the plugin
//
// ATOMIC LEVEL: Values and a feature model. No component is defined here.
//
//   PluginPageLimits     the most of each thing the renderer draws, whatever a plugin sends
//   PluginPageStream     one connection to the events route, over ServiceEventStream
//   PluginPageAPI        the three routes, bound to one plugin's page
//   PluginPageFeed       feature model: the page in force, the one subscription with reconnect
//                        backoff, and every press
//   PluginPagePress      one press: the node it came from, the command and its args
//   PluginPageContext    what the renderer reads: values and intents
//
// The rules:
//   1. Everything a plugin sends is untrusted text. It is drawn as plain text, bounded by
//      `PluginPageLimits`, and nothing is sent to the plugin without a press.
//   2. Once a source has a value, that value replaces the node's inline `data` whole. A field it
//      leaves out is empty, never the inline one.
//   3. A `page` frame whose revision differs from the tree's means the tree is read again.
//   4. A lost connection keeps the last page on screen and says so. The feed reconnects with the
//      catalog notices' backoff.

/// The most of each thing the renderer draws. The service checks a page against the contract;
/// these bounds hold even when it doesn't.
enum PluginPageLimits {
    static let nodes = 64
    static let asideChildren = 32
    static let actions = 4
    static let columns = 12
    static let rows = 1000
    static let facts = 16
    static let treeNodes = 1000
    static let items = 1000
    static let lines = 2000
    static let fields = 64
    static let chips = 8
    static let options = 32
    static let sources = 64
    /// Characters of one log line or one cell, and of an inspector's text.
    static let line = 4096
    static let text = 65_536
    /// A frame of the event stream holds one source's value, which the service keeps under 64 KiB.
    static let frame = 1 << 20

    /// A data value cut to the bounds above. A page inside them is returned unchanged.
    static func bounded(_ data: ContractPageData) -> ContractPageData {
        var data = data
        if let rows = data.rows, rows.count > Self.rows { data.rows = Array(rows.prefix(Self.rows)) }
        if let facts = data.facts, facts.count > Self.facts { data.facts = Array(facts.prefix(Self.facts)) }
        if let items = data.items, items.count > Self.items { data.items = Array(items.prefix(Self.items)) }
        if let fields = data.fields, fields.count > Self.fields { data.fields = Array(fields.prefix(Self.fields)) }
        // A log's end is what is read, so the newest lines are the ones kept.
        if let lines = data.lines, lines.count > Self.lines { data.lines = Array(lines.suffix(Self.lines)) }
        if let text = data.text, text.count > Self.text { data.text = String(text.prefix(Self.text)) }
        return data
    }

    static func clipped(_ text: String, to limit: Int = PluginPageLimits.line) -> String {
        text.count > limit ? String(text.prefix(limit)) : text
    }
}

extension ContractPageNode {
    /// The data this node draws: its source's value once the source has one, else its inline data.
    func resolved(_ sources: [String: ContractPageSource]) -> ContractPageData {
        if let source, let value = sources[source]?.value { return PluginPageLimits.bounded(value) }
        return PluginPageLimits.bounded(data ?? ContractPageData())
    }
}

extension ContractJSON {
    var stringValue: String? {
        if case .string(let text) = self { return text }
        return nil
    }

    var boolValue: Bool? {
        if case .bool(let flag) = self { return flag }
        return nil
    }

    var objectValue: [String: ContractJSON]? {
        if case .object(let members) = self { return members }
        return nil
    }

    /// The same value in the form the settings schema reads.
    var aguiValue: AGUIValue? {
        guard let data = try? JSONEncoder().encode(self) else { return nil }
        return try? AGUIValue(json: data)
    }

    init?(_ value: AGUIValue) {
        guard let decoded = try? JSONDecoder().decode(ContractJSON.self, from: Data(value.compactText.utf8)) else { return nil }
        self = decoded
    }
}

// MARK: - Event stream

enum PluginPageStream {
    static func path(plugin: String, page: String, rest: String = "") -> String {
        "/v1/plugins/\(encoded(plugin))/pages/\(encoded(page))\(rest)"
    }

    private static func encoded(_ value: String) -> String {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        return value.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }

    /// One frame of the stream.
    enum Event: Equatable {
        /// `event: page`: the tree's revision. A change means the tree is read again.
        case tree(Int)
        /// `event: data`: one source, whole.
        case source(ContractPageSource)
    }

    /// Everything one connection has said so far: the tree's revision and each source's last
    /// frame. Every element of the stream is the whole of it, so a reader that falls behind
    /// misses no source.
    struct Snapshot: Equatable, Sendable {
        var tree: Int?
        var sources: [String: ContractPageSource] = [:]

        mutating func apply(_ event: Event) {
            switch event {
            case .tree(let revision): tree = revision
            case .source(let source):
                guard sources[source.source] != nil || sources.count < PluginPageLimits.sources else { return }
                sources[source.source] = source
            }
        }
    }

    enum Failure: Error, Equatable {
        /// The plugin is gone or disabled, or it has no such page (404).
        case missing
        /// The service refuses the plugin, or the page isn't bound (409).
        case refused
        /// The feed ended. The feed reconnects.
        case disconnected
    }

    private struct TreeFrame: Decodable {
        let revision: Int
    }

    /// Reads one frame. The transport drops the `event:` name, so the frame's own shape says
    /// which it is: a data frame names its source, a page frame has only a revision.
    static func decode(_ frame: some Sequence<UInt8>) -> Event? {
        let data = Data(frame)
        let decoder = JSONDecoder()
        if let source = try? decoder.decode(ContractPageSource.self, from: data) { return .source(source) }
        if let tree = try? decoder.decode(TreeFrame.self, from: data) { return .tree(tree.revision) }
        return nil
    }

    /// Turns the transport's bytes into events. Heartbeat comments are skipped by the parser.
    struct Reader {
        enum Output: Equatable {
            case event(Event)
            case failed(Failure)
        }

        private var parser = AGUIEventStreamParser(lineLimit: PluginPageLimits.frame, eventLimit: PluginPageLimits.frame)

        /// A frame that cannot be read is skipped. An oversized line or event throws, which ends
        /// the connection.
        mutating func consume(_ byte: UInt8) throws -> Output? {
            switch try parser.consume(byte) {
            case nil: nil
            case .status(404)?: .failed(.missing)
            case .status(409)?: .failed(.refused)
            case .status?: nil
            case .event(let frame)?: PluginPageStream.decode(frame).map(Output.event)
            }
        }
    }

    /// One connection. It always ends by throwing: a `Failure`, or a transport or framing error.
    static func connect(socket: String, plugin: String, page: String) -> AsyncThrowingStream<Snapshot, Error> {
        // Each element is the whole state of the connection, so an unread one is replaced.
        AsyncThrowingStream(bufferingPolicy: .bufferingNewest(1)) { output in
            let producer = Task.detached(priority: .utility) {
                do {
                    var reader = Reader()
                    var snapshot = Snapshot()
                    try await ServiceEventStream.read(socket: socket, path: path(plugin: plugin, page: page, rest: "/events")) { byte in
                        guard let event = try reader.consume(byte) else { return }
                        try Task.checkCancellation()
                        switch event {
                        case .failed(let failure): throw failure
                        case .event(let event):
                            snapshot.apply(event)
                            output.yield(snapshot)
                        }
                    }
                    throw Failure.disconnected
                } catch {
                    output.finish(throwing: error)
                }
            }
            output.onTermination = { _ in producer.cancel() }
        }
    }
}

// MARK: - Feature model

/// The service's page routes, bound to one plugin's page.
struct PluginPageAPI: Sendable {
    var read: @Sendable () async throws -> ContractPageView
    var events: @Sendable () -> AsyncThrowingStream<PluginPageStream.Snapshot, Error>
    /// Sends one press. The answer is the plugin's own JSON object.
    var command: @Sendable (_ command: String, _ args: ContractJSON?) async throws -> ContractJSON
}

/// One press on the page.
struct PluginPagePress: Equatable, Sendable {
    /// The node it came from, by its place in the tree ("3", "5.1").
    var node: String
    var command: String
    var args: ContractJSON?
    /// What the node shows while the plugin hasn't answered with new data: the chosen row, the
    /// switch as it was set.
    var shows: PluginPagePending.Value? = nil
}

/// What a node shows between a press and the plugin's next data for it.
struct PluginPagePending: Equatable, Sendable {
    enum Value: Equatable, Sendable {
        case selection(String)
        case value(ContractJSON)
        /// The filter chips' choices, by chip ID.
        case options([String: String])
    }

    var value: Value
    /// The source the node is bound to. Its next value ends the wait.
    var source: String?
}

/// One plugin page: its tree, its sources' values and every press. It follows the service only
/// while its page shows.
@Observable @MainActor
final class PluginPageFeed {
    enum Link: Equatable {
        case connecting
        case live
        /// The service stopped answering after a page arrived. The last page is still shown.
        case stale
        /// Nothing can be shown: why, in one or two sentences.
        case unavailable(String)
    }

    typealias Pause = @Sendable (_ failures: Int) async throws -> Void

    let plugin: String
    let page: String
    /// The plugin's name, for the page's sentences. Its ID until the plugin list gives one.
    var pluginName: String

    private(set) var view: ContractPageView?
    private(set) var sources: [String: ContractPageSource] = [:]
    private(set) var link: Link = .connecting
    /// Commands with a press in flight.
    private(set) var busy = Set<String>()
    /// Why the last press didn't go through.
    private(set) var failure: String?
    /// What each pressed node shows until the plugin answers with data, by node.
    private(set) var pending: [String: PluginPagePending] = [:]

    @ObservationIgnored private let api: PluginPageAPI?
    @ObservationIgnored private let pause: Pause
    /// The newest `follow` call. An earlier one stops applying frames once a later one starts.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var waiting: Task<Void, Never>?

    init(plugin: String, page: String, pluginName: String? = nil, api: PluginPageAPI,
         pause: @escaping Pause = EventStreamRetry.sleep(afterFailures:)) {
        self.plugin = plugin
        self.page = page
        self.pluginName = pluginName ?? plugin
        self.api = api
        self.pause = pause
    }

    /// A fixed page for previews and fixtures. It never connects; a press changes what the page
    /// shows in place, as the plugin's next data would.
    init(fixture view: ContractPageView?, pluginName: String, link: Link = .live, failure: String? = nil) {
        plugin = view?.plugin ?? ""
        page = view?.page ?? ""
        self.pluginName = pluginName
        api = nil
        pause = { _ in }
        self.view = view
        sources = Dictionary((view?.sources ?? []).map { ($0.source, $0) }, uniquingKeysWith: { _, last in last })
        self.link = link
        self.failure = failure
    }

    // MARK: Reading

    /// Follows the page until the calling task is cancelled: reads the tree, then holds one
    /// connection to its events, and starts over after a pause when either fails.
    func follow() async {
        guard let api else { return }
        generation += 1
        let call = generation
        var failures = 0
        var rereads = 0
        while !Task.isCancelled, call == generation {
            do {
                let read = try await api.read()
                guard call == generation, !Task.isCancelled else { return }
                apply(read)
                failures = 0
                var changed = false
                for try await snapshot in api.events() {
                    guard call == generation else { return }
                    apply(snapshot)
                    if let tree = snapshot.tree, tree != view?.revision {
                        changed = true
                        break
                    }
                    rereads = 0
                }
                guard call == generation, !Task.isCancelled else { return }
                if changed {
                    // The tree changed: read it again at once. A service whose two routes keep
                    // disagreeing is asked at the backoff's pace, not in a loop.
                    rereads += 1
                    if rereads > 1 { await rest(rereads - 1) }
                    continue
                }
                throw PluginPageStream.Failure.disconnected
            } catch {
                guard call == generation, !Task.isCancelled else { return }
                failures += 1
                link = view == nil || Self.isGone(error) ? .unavailable(Self.sentence(for: error, plugin: pluginName)) : .stale
                if Self.isGone(error) { clear() }
                await rest(failures)
            }
        }
    }

    /// Reads again now, without waiting out the pause.
    func retry() {
        waiting?.cancel()
    }

    private func rest(_ failures: Int) async {
        let pause = pause
        let wait = Task { _ = try? await pause(failures) }
        waiting = wait
        await withTaskCancellationHandler { await wait.value } onCancel: { wait.cancel() }
    }

    private func clear() {
        view = nil
        sources = [:]
        pending = [:]
    }

    /// Takes a tree the service read. Its sources replace every held value: a restarted plugin
    /// starts without data.
    func apply(_ read: ContractPageView) {
        if view != read { view = read }
        let held = Dictionary(read.sources.prefix(PluginPageLimits.sources).map { ($0.source, $0) }, uniquingKeysWith: { _, last in last })
        if sources != held { sources = held }
        if !pending.isEmpty { pending = [:] }
        if link != .live { link = .live }
    }

    /// Takes what the connection has said so far. A source whose frame is unchanged is left alone,
    /// so its components are not drawn again.
    func apply(_ snapshot: PluginPageStream.Snapshot) {
        for (id, source) in snapshot.sources where sources[id] != source {
            sources[id] = source
            // The plugin answered for this source: its nodes show the plugin's data again.
            for (node, wait) in pending where wait.source == id { pending[node] = nil }
        }
        if link != .live { link = .live }
    }

    // MARK: Presses

    /// Sends one press to the plugin. A command already in flight is not sent twice.
    func press(_ press: PluginPagePress) async {
        guard !busy.contains(press.command) else { return }
        if var shows = press.shows {
            // A second chip's choice joins the first: both wait for the same data.
            if case .options(let new) = shows, case .options(let held)? = pending[press.node]?.value {
                shows = .options(held.merging(new) { _, new in new })
            }
            pending[press.node] = PluginPagePending(value: shows, source: source(of: press.node))
        }
        guard let api else { return }
        busy.insert(press.command)
        defer { busy.remove(press.command) }
        do {
            _ = try await api.command(press.command, press.args)
            failure = nil
        } catch {
            pending[press.node] = nil
            guard !Task.isCancelled else { return }
            failure = Self.sentence(for: error, plugin: pluginName)
        }
    }

    /// The source a node is bound to, by the node's place in the tree.
    private func source(of node: String) -> String? {
        var nodes = view?.tree.nodes ?? []
        var found: ContractPageNode?
        for part in node.split(separator: ".") {
            guard let index = Int(part), nodes.indices.contains(index) else { return nil }
            found = nodes[index]
            nodes = nodes[index].children ?? []
        }
        return found?.source
    }

    // MARK: Sentences

    /// The plugin or its page is gone, so the last page must not stay on screen.
    nonisolated static func isGone(_ error: Error) -> Bool {
        if let failure = error as? PluginPageStream.Failure { return failure != .disconnected }
        if let status = error as? ServiceStatusError { return status.status == 404 || status.status == 409 }
        return false
    }

    /// What the page says for a failed read or press. The service's own sentence is kept where
    /// it says more than the status.
    nonisolated static func sentence(for error: Error, plugin: String) -> String {
        if let failure = error as? PluginPageStream.Failure {
            switch failure {
            case .missing: return "\(plugin) is disabled or no longer has this page. Enable it on the Installed page."
            case .refused: return "The service refuses \(plugin). See Problems on the Plugins page."
            case .disconnected: return "The Agent Commander service stopped answering. Agent Commander keeps trying."
            }
        }
        if let status = error as? ServiceStatusError {
            let said = PluginPageLimits.clipped(status.message, to: 300)
            switch status.status {
            case 400: return "This page changed while you were using it. Try again."
            case 404: return "\(plugin) is disabled or no longer has this page. Enable it on the Installed page."
            case 409: return "The service refuses \(plugin). \(said)"
            case 502: return "\(plugin) couldn’t do that. \(said)"
            case 504: return "\(plugin) didn’t answer in time. Try again."
            default: return said
            }
        }
        if case ServiceError.offline = error {
            return "The Agent Commander service isn’t running, so \(plugin) can’t show this page. Agent Commander keeps trying."
        }
        return PluginPageLimits.clipped(error.localizedDescription, to: 300)
    }
}

// MARK: - Context

/// What a press can do on a plugin page. Each closure is one intent.
struct PluginPageActions {
    var press: (PluginPagePress) -> Void = { _ in }
    var retry: () -> Void = {}
    /// Leaves a page that is read from another Mac. Nil for a page of this Mac.
    var leave: (() -> Void)? = nil
}

/// A page that is read from another person's Mac, as the renderer says it: the page's nodes are
/// drawn the same way, under one note that says whose page it is and what reading it costs.
struct PluginPageRemote: Equatable {
    /// "Ada’s page, read from her Mac".
    var title: String
    /// Whose grant reads it, what a read spends and what a press needs.
    var detail: String
    /// What the page says while the other Mac doesn't answer and the last page stays.
    var staleTitle: String
    var staleDetail: String
    /// The label of the control that leaves the page.
    var leaveTitle: String
}

/// What the renderer reads: the page as values, and its intents.
struct PluginPageContext {
    var pluginName = ""
    /// The page's title, from the plugin's `pages` entry.
    var title = ""
    var tree: ContractPageTree?
    var sources: [String: ContractPageSource] = [:]
    var link: PluginPageFeed.Link = .connecting
    var busy = Set<String>()
    var failure: String?
    var pending: [String: PluginPagePending] = [:]
    /// Set for a page read from another person's Mac. Nil for a page of this Mac.
    var remote: PluginPageRemote? = nil
    var actions = PluginPageActions()

    init() {}

    @MainActor init(feed: PluginPageFeed) {
        pluginName = feed.pluginName
        title = feed.view?.title ?? ""
        tree = feed.view?.tree
        sources = feed.sources
        link = feed.link
        busy = feed.busy
        failure = feed.failure
        pending = feed.pending
        actions = PluginPageActions(press: { press in Task { await feed.press(press) } }, retry: { feed.retry() })
    }

    /// How many updates the service dropped for a node's source.
    func dropped(_ node: ContractPageNode) -> Int {
        node.source.flatMap { sources[$0]?.dropped } ?? 0
    }
}
