import Foundation
import Observation
import SwiftUI

// A friend's declarative plugin pages, in the cockpit (plugin platform, item 7.6; DESIGN.md
// "Remote plugin pages"). PROVISIONAL: this mockup waits for approval.
//
// A friend who turned on "Share its pages with people" for a plugin lets anyone who holds a Watch
// grant on one of their shared workers read that plugin's declarative pages. The pages travel as
// a variant of Watch, through the tray verbs `plugin-pages`, `plugin-page` and `plugin-command`.
// A web panel is never offered remotely.
//
//   Values         PluginRemoteSource   whose pages: the server, the shared worker and its owner
//                  PluginRemotePage     one page a friend offers
//                  PluginRemoteFailure  why a read or a press didn't go through, in the reader's words
//   Reading        PluginRemoteReply    reads the request's row the tray verbs answer with
//   Feature model  PluginRemoteAPI      the three tray verbs
//                  PluginRemotePoller   one page's reads: at most one per interval, and none after a final refusal
//                  PluginRemotePagesModel   the open source, its page list and the page that shows
//   Molecule       PluginRemotePageRow  one offered page in the list
//   Page           PluginRemotePagesPage    the list, or the chosen page drawn by DeclarativePage
//
// The rules:
//   1. Every read spends one use of the Watch grant and leaves a receipt on both Macs. So nothing
//      is read until the person asks: the list is read when the page opens, and a page when it is
//      chosen.
//   2. A page is read again every 20 seconds, and only while it is on screen in an active window.
//      The owner's Mac keeps the page open for 30 seconds after a read, so this is the slowest
//      pace that keeps its data flowing.
//   3. A refusal that asking again cannot change (denied, used up, not shared) ends the reads.
//      The page says why and offers Try again, which is the person's own press.
//   4. A press needs the owner to have handed control of the worker. Without it the owner's Mac
//      refuses, and the page says what to ask for.
//   5. The page's text is the friend's plugin's. It is drawn by the same renderer as a local
//      page, as text only.

// MARK: - Values

/// Whose pages are read: one shared worker of a friend, on one server.
struct PluginRemoteSource: Hashable, Sendable {
    var server: String
    var serverName = ""
    /// The shared worker the Watch grant is on.
    var resource: String
    var resourceName = ""
    /// The friend's handle.
    var owner = ""

    var shownOwner: String { owner.isEmpty ? "A friend" : owner.multiplayerDisplay }
    var shownResource: String { resourceName.isEmpty ? "the shared worker" : resourceName.multiplayerDisplay }
}

/// One declarative page a friend offers.
struct PluginRemotePage: Identifiable, Equatable, Sendable {
    var plugin: String
    var pluginName = ""
    var pluginVersion = ""
    var page: String
    var title = ""

    var id: String { "\(plugin)\n\(page)" }
    var shownTitle: String { PluginReleaseText.line(title.isEmpty ? page : title, limit: 80) }
    var shownPlugin: String { PluginReleaseText.line(pluginName.isEmpty ? plugin : pluginName, limit: 80) }
}

/// Why a read or a press didn't go through.
enum PluginRemoteFailure: LocalizedError, Equatable, Sendable {
    /// The owner's Mac hasn't answered yet, or didn't in time. Asking again can help.
    case waiting(String)
    /// The grant doesn't allow it, is used up, or the page isn't shared. Asking again can't help.
    case refused(String)
    /// The helper or the reply failed.
    case unavailable(String)

    var message: String {
        switch self { case .waiting(let text), .refused(let text), .unavailable(let text): text }
    }

    var errorDescription: String? { message }

    /// Reading again without the person's press cannot change it.
    var isFinal: Bool { if case .refused = self { true } else { false } }
}

// MARK: - Reading

/// The request's row, as the tray verbs answer: its status, and the owner's answer under `value`.
enum PluginRemoteReply {
    /// The row's answer, or why there is none.
    static func value(_ row: MultiplayerJSON, press: Bool = false) throws -> MultiplayerJSON {
        let status = (row.firstText("status") ?? "ok").lowercased()
        let said = MultiplayerText.clean(row.firstText("failure", "error") ?? "", limit: 200, redact: true)
        switch status {
        case "ok", "done", "completed", "succeeded", "success":
            guard let value = row.outcome else { throw PluginRemoteFailure.unavailable("The owner’s Mac sent no answer.") }
            return value
        case "pending", "queued", "claimed":
            throw PluginRemoteFailure.waiting("Waiting for the owner’s Mac to answer.")
        case "expired":
            throw PluginRemoteFailure.waiting("The owner’s Mac didn’t answer in time.")
        case "denied":
            throw PluginRemoteFailure.refused(press
                ? "The owner hasn’t handed you control of this worker, so a press isn’t sent. Ask them for Control, then try again."
                : "The owner’s Mac refused. Your Watch grant on this worker may have ended.")
        case "budget_exhausted":
            throw PluginRemoteFailure.refused("Your Watch grant on this worker is used up. Ask the owner for more.")
        default:
            if said.localizedCaseInsensitiveContains("not available") {
                throw PluginRemoteFailure.refused("This page isn’t shared any more. The owner turned sharing off, or the plugin changed.")
            }
            if said.localizedCaseInsensitiveContains("no such command") {
                throw PluginRemoteFailure.refused("The page no longer has that command. It was read again.")
            }
            throw PluginRemoteFailure.unavailable(said.isEmpty ? "The request ended as “\(MultiplayerRequestState.title(status))”." : said.prefix(1).uppercased() + said.dropFirst())
        }
    }

    /// `{"pages": [{plugin, plugin_name, plugin_version, page, title}]}`. A page without its plugin
    /// or its ID is skipped.
    static func pages(_ value: MultiplayerJSON) -> [PluginRemotePage] {
        var seen = Set<String>()
        return (value["pages"]?.items ?? []).compactMap { item -> PluginRemotePage? in
            guard let plugin = item.firstText("plugin"), !plugin.isEmpty, let page = item.firstText("page"), !page.isEmpty else { return nil }
            let entry = PluginRemotePage(plugin: plugin, pluginName: item.firstText("plugin_name") ?? "",
                                         pluginVersion: item.firstText("plugin_version") ?? "", page: page,
                                         title: item.firstText("title") ?? "")
            return seen.insert(entry.id).inserted ? entry : nil
        }
    }

    /// A PageView, as the owner's service rendered it.
    static func view(_ value: MultiplayerJSON) throws -> ContractPageView {
        guard let data = try? JSONEncoder().encode(value), let view = try? JSONDecoder().decode(ContractPageView.self, from: data) else {
            throw PluginRemoteFailure.unavailable("The owner’s Mac sent a page Agent Commander couldn’t read.")
        }
        return view
    }

    /// Any failure as the page says it.
    static func failure(_ error: any Error) -> PluginRemoteFailure {
        if let failure = error as? PluginRemoteFailure { return failure }
        if let failure = error as? MultiplayerFailure { return .unavailable(failure.message) }
        if error is CancellationError { return .unavailable("Stopped before the owner’s Mac answered.") }
        return .unavailable("The network helper sent a reply Commander couldn’t read.")
    }
}

// MARK: - Feature model

/// The three tray verbs, as the model calls them.
struct PluginRemoteAPI: Sendable {
    var pages: @Sendable (_ source: PluginRemoteSource) async throws -> [PluginRemotePage]
    var page: @Sendable (_ source: PluginRemoteSource, _ page: PluginRemotePage) async throws -> ContractPageView
    var command: @Sendable (_ source: PluginRemoteSource, _ page: PluginRemotePage, _ command: String, _ args: ContractJSON?) async throws -> ContractJSON

    /// The verbs of the network helper.
    static func live(_ client: MultiplayerClient) -> PluginRemoteAPI {
        PluginRemoteAPI(
            pages: { source in
                do {
                    let row = try await client.scoped(to: source.server)
                        .fetch(.pluginPages, ["resource": .string(source.resource)], as: MultiplayerJSON.self)
                    return PluginRemoteReply.pages(try PluginRemoteReply.value(row))
                } catch { throw PluginRemoteReply.failure(error) }
            },
            page: { source, page in
                do {
                    let row = try await client.scoped(to: source.server)
                        .fetch(.pluginPage, ["resource": .string(source.resource), "plugin": .string(page.plugin),
                                             "page": .string(page.page)], as: MultiplayerJSON.self)
                    return try PluginRemoteReply.view(try PluginRemoteReply.value(row))
                } catch { throw PluginRemoteReply.failure(error) }
            },
            command: { source, page, command, args in
                do {
                    var payload: [String: MultiplayerPayloadValue] = ["resource": .string(source.resource), "plugin": .string(page.plugin),
                                                                      "page": .string(page.page), "command": .string(command)]
                    if let args, let data = try? JSONEncoder().encode(args),
                       let json = try? JSONDecoder().decode(MultiplayerJSON.self, from: data) {
                        payload["payload"] = .json(json)
                    }
                    let row = try await client.scoped(to: source.server).fetch(.pluginCommand, payload, as: MultiplayerJSON.self)
                    let value = try PluginRemoteReply.value(row, press: true)
                    guard let data = try? JSONEncoder().encode(value["result"] ?? .null),
                          let result = try? JSONDecoder().decode(ContractJSON.self, from: data) else { return .null }
                    return result
                } catch { throw PluginRemoteReply.failure(error) }
            })
    }
}

/// One remote page's reads. It reads at most once per interval however it is asked, and stops
/// after a refusal that reading again cannot change, until the person asks again.
actor PluginRemotePoller {
    /// How often a page on screen is read again. The owner's Mac keeps a page open for 30
    /// seconds after a read.
    static let interval: Duration = .seconds(20)
    /// A read this recent answers the next one, so a changed page is not read twice.
    static let fresh: Duration = .seconds(2)

    private let fetch: @Sendable () async throws -> ContractPageView
    private let interval: Duration
    private let sleep: @Sendable (Duration) async throws -> Void
    private var last: (view: ContractPageView, at: ContinuousClock.Instant)?
    private var final: PluginRemoteFailure?
    private var nudged = false
    /// How many times the owner's Mac was asked. Each is one use of the Watch grant.
    private(set) var reads = 0

    init(interval: Duration = PluginRemotePoller.interval,
         sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
         fetch: @escaping @Sendable () async throws -> ContractPageView) {
        self.fetch = fetch
        self.interval = interval
        self.sleep = sleep
    }

    /// The page: the one just read when there is one, else a new read.
    func read() async throws -> ContractPageView {
        if let last, ContinuousClock.now - last.at < Self.fresh { return last.view }
        return try await poll()
    }

    private func poll() async throws -> ContractPageView {
        if let final { throw final }
        reads += 1
        do {
            let view = try await fetch()
            last = (view, ContinuousClock.now)
            return view
        } catch {
            let failure = PluginRemoteReply.failure(error)
            if failure.isFinal { final = failure }
            throw failure
        }
    }

    /// The person asked again: a final refusal no longer stands.
    func reset() {
        final = nil
        last = nil
    }

    /// A press went through: the page is read once soon instead of at the next interval.
    func nudge() { nudged = true }

    private func takeNudge() -> Bool {
        defer { nudged = false }
        return nudged
    }

    /// Waits one interval, or about a second after a press.
    private func rest() async throws {
        let slice = Duration.seconds(1)
        var waited = Duration.zero
        while waited < interval {
            try await sleep(min(slice, interval - waited))
            waited += slice
            if takeNudge() { return }
        }
    }

    /// The page read again each interval, as the feed's events: every element is the whole page.
    /// The stream ends by throwing when a read fails.
    nonisolated func events() -> AsyncThrowingStream<PluginPageStream.Snapshot, Error> {
        AsyncThrowingStream(bufferingPolicy: .bufferingNewest(1)) { output in
            let producer = Task {
                do {
                    while true {
                        try await self.rest()
                        try Task.checkCancellation()
                        let view = try await self.poll()
                        var snapshot = PluginPageStream.Snapshot(tree: view.revision)
                        for source in view.sources.prefix(PluginPageLimits.sources) { snapshot.sources[source.source] = source }
                        output.yield(snapshot)
                    }
                } catch {
                    output.finish(throwing: error)
                }
            }
            output.onTermination = { _ in producer.cancel() }
        }
    }
}

/// A friend's plugin pages, as the cockpit holds them: whose they are, the list, and the page
/// that shows.
@Observable @MainActor
final class PluginRemotePagesModel {
    enum List: Equatable {
        case reading
        case loaded([PluginRemotePage])
        case failed(PluginRemoteFailure)
    }

    let source: PluginRemoteSource
    private(set) var list: List = .reading
    private(set) var chosen: PluginRemotePage?
    /// The feed of the chosen page. It follows only while its page is on screen.
    private(set) var feed: PluginPageFeed?
    /// Why the last read of the chosen page failed. A final refusal takes the page off screen.
    private(set) var readFailure: PluginRemoteFailure?

    @ObservationIgnored private let api: PluginRemoteAPI?
    @ObservationIgnored private let interval: Duration
    @ObservationIgnored private var poller: PluginRemotePoller?
    @ObservationIgnored private var listRead = 0

    init(source: PluginRemoteSource, api: PluginRemoteAPI, interval: Duration = PluginRemotePoller.interval) {
        self.source = source
        self.api = api
        self.interval = interval
    }

    /// A fixed list and page for previews and fixtures. It never reads.
    init(fixture source: PluginRemoteSource, pages: [PluginRemotePage], chosen: PluginRemotePage? = nil,
         feed: PluginPageFeed? = nil, failure: PluginRemoteFailure? = nil) {
        self.source = source
        api = nil
        interval = PluginRemotePoller.interval
        list = failure.map(List.failed) ?? .loaded(pages)
        self.chosen = chosen
        self.feed = feed
    }

    /// Reads the list once. Each call is one use of the Watch grant, so only opening the page and
    /// the person's own Read again call it.
    func readList() async {
        guard let api else { return }
        listRead += 1
        let read = listRead
        list = .reading
        do {
            let pages = try await api.pages(source)
            guard read == listRead else { return }
            list = .loaded(pages)
        } catch {
            guard read == listRead else { return }
            list = .failed(PluginRemoteReply.failure(error))
        }
    }

    /// Shows one page. Its first read happens when the page appears.
    func choose(_ page: PluginRemotePage) {
        guard chosen != page else { return }
        chosen = page
        readFailure = nil
        guard let api else { return }
        let source = source, interval = interval
        let poller = PluginRemotePoller(interval: interval) { try await api.page(source, page) }
        self.poller = poller
        let pageAPI = PluginPageAPI(
            read: { [weak self] in
                do {
                    let view = try await poller.read()
                    await self?.noteRead(nil, of: page)
                    return view
                } catch {
                    await self?.noteRead(PluginRemoteReply.failure(error), of: page)
                    throw error
                }
            },
            events: { poller.events() },
            command: { command, args in
                let result = try await api.command(source, page, command, args)
                await poller.nudge()
                return result
            })
        // After a failed read the feed waits one interval, never less: a retry is a read.
        feed = PluginPageFeed(plugin: page.plugin, page: page.page, pluginName: page.shownPlugin, api: pageAPI,
                              pause: { _ in try await Task.sleep(for: interval) })
    }

    /// Back to the list. The page's reads stop with its view.
    func closePage() {
        chosen = nil
        feed = nil
        poller = nil
        readFailure = nil
    }

    private func noteRead(_ failure: PluginRemoteFailure?, of page: PluginRemotePage) {
        guard chosen == page, readFailure != failure else { return }
        readFailure = failure
    }

    /// The person asked again after a refusal.
    func retryPage() {
        guard let poller, let feed else { return }
        readFailure = nil
        Task {
            await poller.reset()
            feed.retry()
        }
    }

    /// What the renderer draws for the chosen page: the feed's state, under the note that says
    /// whose page it is.
    func pageContext(leave: @escaping () -> Void) -> PluginPageContext? {
        guard let feed, let chosen else { return nil }
        var context = PluginPageContext(feed: feed)
        context.pluginName = chosen.shownPlugin
        if context.title.isEmpty { context.title = chosen.shownTitle }
        context.remote = Self.remoteNote(source)
        // A refusal that reading again cannot change takes the last page off screen and says why.
        if let readFailure, readFailure.isFinal, context.link == .stale { context.link = .unavailable(readFailure.message) }
        context.actions.leave = leave
        context.actions.retry = { [weak self] in Task { @MainActor in self?.retryPage() } }
        return context
    }

    /// The note over a remote page.
    static func remoteNote(_ source: PluginRemoteSource) -> PluginPageRemote {
        let owner = source.shownOwner
        return PluginPageRemote(
            title: "\(owner)’s page, read from their Mac",
            detail: "Read under your Watch grant on \(source.shownResource). It is read again every 20 seconds while you look at it, and each read uses the grant once. A press on this page is sent only while \(owner) has handed you control of that worker.",
            staleTitle: "Showing what \(owner)’s Mac last sent",
            staleDetail: "It didn’t answer the last read. Agent Commander asks again in 20 seconds while this page is on screen.",
            leaveTitle: "All pages")
    }
}

// MARK: - Molecule

/// One page a friend offers: the page's title over its plugin and version. The whole row opens it.
struct PluginRemotePageRow: View {
    let page: PluginRemotePage
    let open: () -> Void
    @Environment(\.theme) private var theme

    var body: some View {
        Button(action: open) {
            HStack(spacing: Space.m) {
                IconTile(symbol: "rectangle.on.rectangle", tone: .neutral, size: 31)
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text(page.shownTitle).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                    Text("\(page.shownPlugin) · \(page.plugin)").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: Space.s)
                if !page.pluginVersion.isEmpty {
                    Text(page.pluginVersion).themeType(theme.type.data).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                }
                Image(systemName: "chevron.right").font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary)).accessibilityHidden(true)
            }
            .padding(.horizontal, Space.l - 1)
            .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(ShellRowButtonStyle())
        .help("Read this page from the owner’s Mac. It uses your Watch grant once now, and once every 20 seconds while it shows.")
        .accessibilityLabel("\(page.shownTitle), a page of \(page.shownPlugin)")
        .accessibilityHint("Reads the page from the owner’s Mac, using your Watch grant")
        .accessibilityIdentifier("plugin-remote-page-\(page.plugin)-\(page.page)")
    }
}

// MARK: - Page

/// A friend's plugin pages: the list they offer under one Watch grant, or the page chosen from it.
/// The chosen page is drawn by the same renderer as a local plugin page.
struct PluginRemotePagesPage: View {
    var crumbs: [String] = ["Network", "Directory"]
    let model: PluginRemotePagesModel
    /// Back to the place this page was opened from.
    let close: () -> Void
    @Environment(\.theme) private var theme
    @Environment(\.controlActiveState) private var activeState

    /// What a follow is for: the page, and whether its window is in use.
    private struct Follow: Hashable {
        let page: String
        let isActive: Bool
    }

    var body: some View {
        if let chosen = model.chosen, let feed = model.feed, let context = model.pageContext(leave: { model.closePage() }) {
            DeclarativePage(crumbs: crumbs + [model.source.shownOwner, chosen.shownPlugin], context: context)
                // Read only while the page is on screen in a window the person is using.
                .task(id: Follow(page: chosen.id, isActive: activeState != .inactive)) {
                    if activeState != .inactive { await feed.follow() }
                }
        } else {
            list
        }
    }

    static func subtitle(_ source: PluginRemoteSource) -> String {
        "Pages \(source.shownOwner) shares with people who hold a Watch grant. You read them under your grant on \(source.shownResource). Listing them used the grant once."
    }

    private var list: some View {
        WorkspacePage {
            PageHeader(kicker: (crumbs + [model.source.shownOwner]).map { $0.uppercased() }.joined(separator: " / "),
                       title: "Plugin pages", subtitle: Self.subtitle(model.source)) {
                Button { Task { await model.readList() } } label: { Label("Read again", systemImage: "arrow.clockwise") }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(model.list == .reading)
                    .help("Ask the owner’s Mac for its pages again. This uses your Watch grant once.")
                    .accessibilityIdentifier("plugin-remote-pages-read")
                Button("Back to Directory", action: close).buttonStyle(ThemeButtonStyle())
                    .accessibilityIdentifier("plugin-remote-pages-close")
            }
        } content: {
            switch model.list {
            case .reading:
                ShellNote(text: "Asking \(model.source.shownOwner)’s Mac for its pages…", lamp: .waiting).themePanel()
            case .failed(let failure):
                VStack(alignment: .leading, spacing: 0) {
                    ShellNote(text: failure.message, lamp: failure.isFinal ? .error : .busy)
                }
                .frame(maxWidth: 540, alignment: .leading)
                .themePanel()
                .accessibilityIdentifier("plugin-remote-pages-failure")
            case .loaded(let pages):
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Shared pages", count: "\(pages.count)")
                    if pages.isEmpty {
                        ShellNote(text: "\(model.source.shownOwner) shares no plugin page. They turn it on for each plugin, with “Share its pages with people” in the plugin’s inspector.",
                                  lamp: .off)
                            .themePanel()
                    } else {
                        VStack(alignment: .leading, spacing: 0) {
                            ForEach(Array(pages.enumerated()), id: \.element.id) { index, page in
                                if index > 0 { ThemeRule() }
                                PluginRemotePageRow(page: page) { model.choose(page) }
                            }
                        }
                        .themePanel()
                        Text("Opening a page reads it from \(model.source.shownOwner)’s Mac now and every 20 seconds while it shows. Each read uses your Watch grant once and is kept in both audit logs. Web panels are never shared.")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        .accessibilityIdentifier("plugin-remote-pages")
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. A friend's shared pages behind the headless pictures.
enum PluginRemoteFixture {
    static let source = PluginRemoteSource(server: "relay-1", serverName: "Studio relay", resource: "res-ada-coordinator",
                                           resourceName: "Ada’s coordinator", owner: "ada")
    static let pages = [
        PluginRemotePage(plugin: PluginPageFixture.plugin, pluginName: PluginPageFixture.pluginName, pluginVersion: "0.4.0",
                         page: PluginPageFixture.page, title: "Line 1"),
        PluginRemotePage(plugin: "acme.jira", pluginName: "Jira lookups", pluginVersion: "1.2.0", page: "acme.jira.board", title: "Sprint board")
    ]

    @MainActor static func list() -> PluginRemotePagesModel { PluginRemotePagesModel(fixture: source, pages: pages) }

    @MainActor static func page(stale: Bool = false) -> PluginRemotePagesModel {
        PluginRemotePagesModel(fixture: source, pages: pages, chosen: pages[0],
                               feed: stale ? PluginPageFixture.stale() : PluginPageFixture.feed())
    }

    @MainActor static func refused() -> PluginRemotePagesModel {
        PluginRemotePagesModel(fixture: source, pages: [],
                               failure: .refused("Your Watch grant on this worker is used up. Ask the owner for more."))
    }
}
