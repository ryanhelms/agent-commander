import Foundation
import Observation

// The app's mirror of the service's contribution registry (plugin platform, item 1.9).
//
// The service holds every third-party plugin's contributions and sends its whole registry on
// connection and after each change. The app replaces its third-party half with each frame, keeps
// the last third-party snapshot in an owner-only file, and applies that file at start, before the
// service answers. So the shell and every system page draw with the service stopped, and a
// third-party place stays in the navigation with an offline figure.
//
// ATOMIC LEVEL: Values and a feature model. No component is defined here.
//
//   ContributionStream     one connection to GET /v1/plugins/contributions/events on the owner
//                          socket, over the shared transport (ServiceEventStream.swift)
//   ContributionCache      the last third-party snapshot and the plugins' names, in one file
//   ContributionMirror     feature model: the registry in force, the one subscription with
//                          reconnect backoff, and the cache
//   PluginContributions.thirdParty(in:names:)   a snapshot as the registry's third-party half
//   ContributorListRead    when the window reads the service's plugin list again: the service
//                          changed, or the set of contributing plugins did
//
// The rules:
//   1. Every frame replaces the whole third-party half. A frame is never skipped for its
//      revision: the service counts from zero again each time it starts.
//   2. Only entries with `system: false` reach the app's registry and the cache. A system
//      plugin's Swift half is compiled in.
//   3. `nav.places` entries become places. Every other point is carried on its plugin's
//      `points`. `themes` entries become the theme catalog (ThemeContributions.swift) and
//      `layouts` entries the layout catalog (LayoutContributions.swift), and a place
//      opens its `pages` entry (PluginPlacePage.swift); commands wait for the item that applies them.
//   4. A lost connection keeps the last third-party half and marks it offline. The next frame
//      clears the mark.

enum ContributionStream {
    static let path = "/v1/plugins/contributions/events"
    /// A snapshot holds every plugin's manifest contributions, theme token files among them.
    /// These bounds keep a misbehaving service from growing the buffer without limit.
    static let lineLimit = 8 << 20
    static let eventLimit = 8 << 20

    enum Failure: Error, Equatable {
        /// The service predates the contribution registry (404).
        case unsupported
        /// The feed ended. The mirror reconnects.
        case disconnected
    }

    /// A frame's list may be missing or null, which is an empty registry.
    private struct Envelope: Decodable {
        let revision: Int?
        let contributions: [ContractContribution]?
    }

    /// Reads one frame: the service's whole registry at one revision.
    static func decode(_ frame: some Sequence<UInt8>) throws -> ContractContributionSnapshot {
        let envelope = try JSONDecoder().decode(Envelope.self, from: Data(frame))
        return ContractContributionSnapshot(contributions: envelope.contributions ?? [], revision: envelope.revision ?? 0)
    }

    /// Turns the transport's bytes into snapshots. Heartbeat comments are skipped by the parser.
    struct Reader {
        enum Output: Equatable {
            case snapshot(ContractContributionSnapshot)
            case unsupported
        }

        private var parser = AGUIEventStreamParser(lineLimit: ContributionStream.lineLimit,
                                                   eventLimit: ContributionStream.eventLimit)

        /// A frame that cannot be read is skipped and the last registry stays in place. An
        /// oversized line or event throws, which ends the connection.
        mutating func consume(_ byte: UInt8) throws -> Output? {
            switch try parser.consume(byte) {
            case nil: nil
            case .status(404)?: .unsupported
            case .status?: nil
            case .event(let frame)?: (try? ContributionStream.decode(frame)).map(Output.snapshot)
            }
        }
    }

    /// One connection. Each element is the complete registry. It always ends by throwing:
    /// `unsupported`, `disconnected`, or a transport or framing error.
    static func connect(socket: String) -> AsyncThrowingStream<ContractContributionSnapshot, Error> {
        // Each frame replaces the whole state, so an unread one is replaced by the next.
        AsyncThrowingStream(bufferingPolicy: .bufferingNewest(1)) { output in
            let producer = Task.detached(priority: .utility) {
                do {
                    var reader = Reader()
                    try await ServiceEventStream.read(socket: socket, path: path) { byte in
                        guard let event = try reader.consume(byte) else { return }
                        try Task.checkCancellation()
                        switch event {
                        case .unsupported: throw Failure.unsupported
                        case .snapshot(let snapshot): output.yield(snapshot)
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

extension PluginContributions {
    /// The point whose entries are navigation places.
    static let navPlacesPoint = "nav.places"

    /// A snapshot's third-party entries, one value per plugin, in the order the service lists the
    /// plugins. A place that doesn't match the contract is left out. `names` gives each plugin's
    /// name by ID; a plugin without one is titled by its ID.
    static func thirdParty(in snapshot: ContractContributionSnapshot, names: [String: String] = [:]) -> [PluginContributions] {
        var order: [String] = []
        var plugins: [String: PluginContributions] = [:]
        var places: [String: [ContractNavPlace]] = [:]
        for entry in snapshot.contributions where !entry.system && !entry.owner.isEmpty {
            if plugins[entry.owner] == nil {
                order.append(entry.owner)
                plugins[entry.owner] = PluginContributions(id: entry.owner, name: names[entry.owner] ?? entry.owner,
                                                           source: .thirdParty, version: entry.ownerVersion)
            }
            if entry.point == navPlacesPoint {
                if let place = navPlace(entry.value) { places[entry.owner, default: []].append(place) }
            } else {
                plugins[entry.owner]?.points[entry.point, default: []].append(entry.value)
            }
        }
        return order.compactMap { id in
            guard var plugin = plugins[id] else { return nil }
            plugin.navigation = NavigationContribution(contract: places[id] ?? [])
            return plugin
        }
    }

    private static func navPlace(_ value: ContractJSON) -> ContractNavPlace? {
        guard let data = try? JSONEncoder().encode(value) else { return nil }
        return try? JSONDecoder().decode(ContractNavPlace.self, from: data)
    }
}

/// When the window reads the service's plugin list again. The list has no stream of its own; the
/// registry's stream says when the set of plugins changed, so the list is read then and never on
/// a timer.
struct ContributorListRead: Hashable, Sendable {
    /// The service in use, or its restart.
    var generation: Int
    /// `ContributionMirror.contributors`.
    var contributors: [String]
}

/// The last third-party snapshot, kept on this Mac for a start without the service. One JSON
/// file that only its owner can read, written whole and swapped into place.
struct ContributionCache: Sendable {
    struct Stored: Codable, Equatable, Sendable {
        var version = Stored.currentVersion
        /// Each plugin's name by ID. The snapshot carries IDs only, and a section is titled by name.
        var names: [String: String] = [:]
        /// Third-party entries only.
        var snapshot = ContractContributionSnapshot(contributions: [], revision: 0)

        static let currentVersion = 1
    }

    /// A larger file is not this cache.
    static let sizeLimit = ContributionStream.eventLimit + (1 << 20)

    let file: URL

    /// Where the live app keeps it: under AGENT_COMMANDER_HOME, or Application Support. A fixture
    /// run keeps it in a home of its own, or in the temporary folder: never in the live app's
    /// folder. The same rule as the app's other files (`MultiplayerWinnerStore.location`).
    static func location(isFixture: Bool, environment: [String: String] = ProcessInfo.processInfo.environment,
                         support: URL = MultiplayerHelperLocator.liveHome,
                         temporary: URL = FileManager.default.temporaryDirectory) -> URL {
        let own = MultiplayerHelperLocator.hasOwnHome(environment: environment, liveHome: support)
        if let home = environment[MultiplayerHelperLocator.homeVariable], !home.isEmpty, own || !isFixture {
            return URL(filePath: home, directoryHint: .isDirectory).appending(path: "app/plugin-contributions.json")
        }
        return (isFixture ? temporary.appending(path: "agent-commander-fixture") : support)
            .appending(path: "app/plugin-contributions.json")
    }

    /// The running app's cache.
    static func live(environment: [String: String] = ProcessInfo.processInfo.environment) -> ContributionCache {
        let isFixture = MultiplayerHelperLocator.isFixtureMode(environment: environment,
                                                               debugBuild: MultiplayerHelperLocator.buildAllowsFixture)
        return ContributionCache(file: location(isFixture: isFixture, environment: environment))
    }

    /// What was last saved. Nil without a file, or with one that can't be read as this version.
    /// A system entry is never taken from the file.
    func load() -> Stored? {
        let size = (try? file.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0
        guard size > 0, size <= Self.sizeLimit, let data = try? Data(contentsOf: file),
              var stored = try? JSONDecoder().decode(Stored.self, from: data),
              stored.version == Stored.currentVersion else { return nil }
        stored.snapshot.contributions.removeAll(where: \.system)
        return stored
    }

    /// Replaces the file. Its folder and the file are the owner's alone (0700 and 0600).
    func save(_ stored: Stored) {
        var stored = stored
        stored.snapshot.contributions.removeAll(where: \.system)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(stored) else { return }
        let files = FileManager.default
        let folder = file.deletingLastPathComponent()
        try? files.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        try? files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: folder.path(percentEncoded: false))
        let staged = folder.appending(path: ".\(file.lastPathComponent).\(UUID().uuidString)")
        guard files.createFile(atPath: staged.path(percentEncoded: false), contents: data,
                               attributes: [.posixPermissions: 0o600]) else { return }
        if rename(staged.path(percentEncoded: false), file.path(percentEncoded: false)) != 0 {
            try? files.removeItem(at: staged)
        }
    }
}

/// The contribution registry the window draws from: the system plugins compiled in, and the
/// third-party half as the service last sent it. One subscription follows the service; a
/// disconnect keeps the last half and marks it offline.
@Observable @MainActor
final class ContributionMirror {
    enum Link: Equatable {
        /// No answer yet. A cached third-party half is shown as it was.
        case connecting
        case live
        /// The service can't be reached. The last third-party half is shown, marked offline.
        case offline
        /// The service answers and has no contribution registry. No third-party half is shown.
        case unsupported
    }

    typealias Connect = @Sendable () -> AsyncThrowingStream<ContractContributionSnapshot, Error>
    typealias Pause = @Sendable (_ failures: Int) async throws -> Void

    /// The contributions in force. The navigation and the pages are built from this value.
    private(set) var registry: ContributionRegistry
    /// The themes registered now: the system themes, then the third-party half's. Written only
    /// when a theme is added, removed or changed. A cached third-party theme is here from the
    /// start, and stays while the service is offline.
    private(set) var themes: ThemeCatalog
    /// The navigation layouts registered now, kept the same way as the themes.
    private(set) var layouts: LayoutCatalog
    /// The service's whole registry as last sent, system entries included, for the items that
    /// read other points. From the cache it holds third-party entries only.
    private(set) var snapshot = ContractContributionSnapshot(contributions: [], revision: 0)
    private(set) var link: Link = .connecting

    @ObservationIgnored private let cache: ContributionCache?
    @ObservationIgnored private let connect: Connect?
    @ObservationIgnored private let pause: Pause
    @ObservationIgnored private var names: [String: String] = [:]
    @ObservationIgnored private var saved: ContributionCache.Stored?
    /// The newest `follow` call. An earlier one stops applying frames once a later one starts.
    @ObservationIgnored private var generation = 0

    /// Applies the cached third-party half at once, so the first frame the window draws has it.
    /// Without `connect` the mirror never follows the service (a preview or a test).
    init(system: ContributionRegistry = .system, cache: ContributionCache? = nil, connect: Connect? = nil,
         pause: @escaping Pause = EventStreamRetry.sleep(afterFailures:)) {
        registry = system
        themes = ThemeCatalog(registry: system)
        layouts = LayoutCatalog(registry: system)
        self.cache = cache
        self.connect = connect
        self.pause = pause
        if let stored = cache?.load() {
            saved = stored
            names = stored.names
            snapshot = stored.snapshot
            registry.replaceThirdParty(PluginContributions.thirdParty(in: stored.snapshot, names: stored.names))
            themes = ThemeCatalog(registry: registry)
            layouts = LayoutCatalog(registry: registry)
        }
    }

    /// The third-party plugins that contribute now, each as its ID and version, sorted. It changes
    /// when a plugin is installed, updated, enabled, disabled or removed, also from outside the
    /// app (`agentctl plugin`), and stays the same for any other frame.
    var contributors: [String] {
        Set(snapshot.contributions.lazy.filter { !$0.system && !$0.owner.isEmpty }.map { "\($0.owner) \($0.ownerVersion)" }).sorted()
    }

    /// Each plugin's name by ID, from the plugin list.
    nonisolated static func names(of plugins: [Plugin]) -> [String: String] {
        Dictionary(plugins.filter { !$0.name.isEmpty }.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
    }

    /// Takes the plugins' names, which title their sections. A name already known is kept while
    /// the list doesn't give it, so the sections keep their titles with the service offline.
    func use(names update: [String: String]) {
        let merged = names.merging(update) { _, new in new }
        guard merged != names else { return }
        names = merged
        rebuild()
        persist()
    }

    /// Replaces the whole state with one frame from the service, and keeps its third-party part.
    func apply(_ frame: ContractContributionSnapshot) {
        if snapshot != frame { snapshot = frame }
        if link != .live { link = .live }
        rebuild(offline: false)
        persist()
    }

    /// The service can't be reached: the last third-party half stays, marked offline.
    func markOffline() {
        if link != .offline { link = .offline }
        rebuild(offline: true)
    }

    /// The service answers without a contribution registry, so nothing third-party is in force.
    /// The cache is left as it is.
    func markUnsupported() {
        let empty = ContractContributionSnapshot(contributions: [], revision: 0)
        if snapshot != empty { snapshot = empty }
        if link != .unsupported { link = .unsupported }
        rebuild(offline: false)
    }

    /// Follows the service's registry until the calling task is cancelled. A later call takes
    /// over from an earlier one, so a change of service never leaves two subscriptions applying.
    func follow() async {
        guard let connect else { return }
        generation += 1
        let call = generation
        var failures = 0
        while !Task.isCancelled, call == generation {
            var unsupported = false
            do {
                for try await frame in connect() {
                    guard call == generation, !Task.isCancelled else { return }
                    failures = 0
                    apply(frame)
                }
            } catch ContributionStream.Failure.unsupported {
                unsupported = true
            } catch {
                // Any other end is a lost connection. The next frame replaces the state.
            }
            guard call == generation, !Task.isCancelled else { return }
            if unsupported {
                markUnsupported()
                failures = max(failures, EventStreamRetry.maximumDelayFailureCount - 1)
            } else {
                markOffline()
            }
            failures += 1
            do { try await pause(failures) } catch { return }
        }
    }

    /// Builds the third-party half from the snapshot. The registry is written only when it
    /// changes, so an equal frame invalidates no view.
    private func rebuild(offline: Bool? = nil) {
        var next = registry
        next.replaceThirdParty(PluginContributions.thirdParty(in: snapshot, names: names))
        if let offline { next.thirdPartyIsOffline = offline }
        let changed = next.revision != registry.revision
        if changed || next.thirdPartyIsOffline != registry.thirdPartyIsOffline { registry = next }
        guard changed else { return }
        let catalog = ThemeCatalog(registry: next)
        if catalog != themes { themes = catalog }
        let offered = LayoutCatalog(registry: next)
        if offered != layouts { layouts = offered }
    }

    /// Writes the third-party part when it differs from what the file holds.
    private func persist() {
        guard let cache else { return }
        var stored = ContributionCache.Stored()
        stored.snapshot = snapshot
        stored.snapshot.contributions.removeAll(where: \.system)
        // The revision is the service's own count and starts again with it, so it isn't kept.
        stored.snapshot.revision = 0
        let owners = Set(stored.snapshot.contributions.map(\.owner))
        stored.names = names.filter { owners.contains($0.key) }
        guard stored != saved else { return }
        // Without a third-party plugin, now or before, there is nothing to keep and no file.
        if saved == nil, stored.snapshot.contributions.isEmpty { return }
        saved = stored
        cache.save(stored)
    }
}
