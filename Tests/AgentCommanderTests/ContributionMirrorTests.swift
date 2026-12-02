import Foundation
import Testing
@testable import AgentCommander

// The app's mirror of the service's contribution registry (plugin platform, item 1.9):
//   1. A frame decodes into the whole registry; heartbeats and unreadable frames are skipped.
//   2. A snapshot's third-party entries become the registry's third-party half: `nav.places`
//      as places, other points carried, system entries and spoofed owners left out.
//   3. Each frame replaces the whole half, whatever its revision; a plugin that is gone leaves.
//   4. The cache keeps third-party entries only, in an owner-only file, and round-trips.
//   5. With the service stopped the cached places are in the navigation, marked offline, and
//      every system place still has its page.

@MainActor @Suite struct ContributionMirrorTests {
    static func place(_ id: String, title: String, order: Int? = nil) -> ContractJSON {
        var fields: [String: ContractJSON] = [
            "id": .string(id), "title": .string(title), "page": .string("\(id).page"),
            "mark": .object(["symbol": .string("ticket")])
        ]
        if let order { fields["order"] = .number(Double(order)) }
        return .object(fields)
    }

    static func entry(_ owner: String, _ point: String, _ value: ContractJSON, system: Bool = false,
                      version: String = "1.2.0") -> ContractContribution {
        ContractContribution(owner: owner, ownerVersion: version, point: point, system: system, value: value)
    }

    static let jira = [
        entry("acme.jira", "nav.places", place("acme.jira.board", title: "Board", order: 2)),
        entry("acme.jira", "nav.places", place("acme.jira.inbox", title: "Inbox", order: 1)),
        entry("acme.jira", "themes", .object(["id": .string("acme.jira.night")])),
        entry("commander.plugins", "routes", .object(["path": .string("/v1/plugins")]), system: true, version: "")
    ]

    static func snapshot(_ entries: [ContractContribution] = jira, revision: Int = 3) -> ContractContributionSnapshot {
        ContractContributionSnapshot(contributions: entries, revision: revision)
    }

    static func scratch() -> ContributionCache {
        ContributionCache(file: FileManager.default.temporaryDirectory
            .appending(path: "agent-commander-scratch/contributions-\(UUID().uuidString)/app/plugin-contributions.json"))
    }

    static func pluginPlaces(_ registry: ContributionRegistry) -> [CommanderPlace] {
        let navigation = ShellContributionsTests.live(registry)
        let sections = navigation.modes.first { $0.id == PluginPlace.mode }?.sections.filter { $0.id.hasPrefix("plugin:") } ?? []
        return sections.flatMap(\.placeIDs).compactMap { navigation.place($0) }
    }

    /// Connections in order: each is the frames it sends before it drops.
    final class Script: @unchecked Sendable {
        private let lock = NSLock()
        private var connections: [[ContractContributionSnapshot]]
        private var failure: Error
        private(set) var opened = 0

        init(_ connections: [[ContractContributionSnapshot]], failure: Error = ContributionStream.Failure.disconnected) {
            self.connections = connections
            self.failure = failure
        }

        func connect() -> AsyncThrowingStream<ContractContributionSnapshot, Error> {
            lock.lock()
            opened += 1
            let frames = connections.isEmpty ? [] : connections.removeFirst()
            let failure = failure
            lock.unlock()
            return AsyncThrowingStream { output in
                for frame in frames { output.yield(frame) }
                output.finish(throwing: failure)
            }
        }
    }

    /// Ends the follow once `limit` connections in a row have failed.
    static func pause(stopAfter limit: Int) -> ContributionMirror.Pause {
        { failures in if failures >= limit { throw CancellationError() } }
    }

    // MARK: Decoding

    @Test func aFrameDecodesIntoTheWholeRegistry() throws {
        let json = """
        {"revision":7,"contributions":[
          {"point":"nav.places","owner":"acme.jira","owner_version":"1.2.0","system":false,
           "value":{"id":"acme.jira.board","title":"Board","page":"acme.jira.board.page","mark":{"symbol":"ticket"}}},
          {"point":"routes","owner":"commander.plugins","owner_version":"","system":true,"value":{"path":"/v1/plugins"}}
        ]}
        """
        let snapshot = try ContributionStream.decode(Array(json.utf8))
        #expect(snapshot.revision == 7)
        #expect(snapshot.contributions.map(\.owner) == ["acme.jira", "commander.plugins"])
        #expect(snapshot.contributions.map(\.system) == [false, true])
        #expect(snapshot.contributions[0].ownerVersion == "1.2.0")
        #expect(try ContributionStream.decode(Array(#"{"revision":0,"contributions":null}"#.utf8)).contributions.isEmpty)
    }

    @Test func theReaderSkipsHeartbeatsAndUnreadableFrames() throws {
        let body = ": heartbeat\n\ndata: {\"revision\":1,\"contributions\":[]}\n\ndata: not json\n\n: heartbeat\n\n"
            + "data: {\"revision\":1,\"contributions\":[]}\n\n\ncommander-http-status: 200\n"
        var reader = ContributionStream.Reader()
        var outputs: [ContributionStream.Reader.Output] = []
        for byte in body.utf8 { if let output = try reader.consume(byte) { outputs.append(output) } }
        // Two frames with the same revision are both delivered.
        #expect(outputs == [.snapshot(Self.snapshot([], revision: 1)), .snapshot(Self.snapshot([], revision: 1))])

        var old = ContributionStream.Reader()
        var unsupported: [ContributionStream.Reader.Output] = []
        for byte in "\ncommander-http-status: 404\n".utf8 { if let output = try old.consume(byte) { unsupported.append(output) } }
        #expect(unsupported == [.unsupported])
    }

    // MARK: Applying

    @Test func aSnapshotBecomesTheThirdPartyHalf() {
        let plugins = PluginContributions.thirdParty(in: Self.snapshot(), names: ["acme.jira": "Acme Jira"])
        #expect(plugins.map(\.id) == ["acme.jira"])
        #expect(plugins[0].name == "Acme Jira")
        #expect(plugins[0].version == "1.2.0")
        #expect(plugins[0].source == .thirdParty)
        #expect(plugins[0].navigation.places.map(\.place.id) == ["acme.jira.board", "acme.jira.inbox"])
        // A point the app doesn't apply yet is carried as it came.
        #expect(plugins[0].points == ["themes": [.object(["id": .string("acme.jira.night")])]])
        // Without a name the plugin is titled by its ID.
        #expect(PluginContributions.thirdParty(in: Self.snapshot())[0].name == "acme.jira")
    }

    @Test func aPlaceThatBreaksTheContractIsLeftOut() {
        let entries = [Self.entry("acme.jira", "nav.places", .object(["id": .string("acme.jira.broken")])),
                       Self.entry("acme.jira", "nav.places", Self.place("acme.jira.board", title: "Board")),
                       Self.entry("", "nav.places", Self.place("x.y", title: "Nobody"))]
        let plugins = PluginContributions.thirdParty(in: Self.snapshot(entries))
        #expect(plugins.map(\.id) == ["acme.jira"])
        #expect(plugins[0].navigation.places.map(\.place.id) == ["acme.jira.board"])
    }

    @Test func thePluginListGivesTheMirrorOneNamePerPlugin() {
        let names = PluginsWindowStore.names(of: [
            Plugin(id: "acme.jira", name: "Acme Jira"),
            Plugin(id: "acme.jira", name: "Second Jira"),
            Plugin(id: "adag.mqtt", name: "")
        ])
        #expect(names == ["acme.jira": "Acme Jira"])
    }

    @Test func aFrameAddsPlacesUnderPluginsAndTheNextFrameRemovesThem() {
        let mirror = ContributionMirror()
        let before = ShellContributionsTests.live(mirror.registry)
        mirror.use(names: ["acme.jira": "Acme Jira"])
        mirror.apply(Self.snapshot())
        #expect(mirror.link == .live)
        #expect(mirror.snapshot == Self.snapshot())

        let navigation = ShellContributionsTests.live(mirror.registry)
        let section = navigation.modes.first { $0.id == PluginPlace.mode }?.sections.last
        #expect(section?.title == "Acme Jira")
        #expect(section?.placeIDs == ["acme.jira.inbox", "acme.jira.board"])
        #expect(Self.pluginPlaces(mirror.registry).allSatisfy { $0.figure == nil })
        // System modes and their numbers are where they were.
        #expect(navigation.modes.map(\.id) == before.modes.map(\.id))
        #expect(ShellContributionsTests.shortcuts(navigation) == ShellContributionsTests.shortcuts(before))

        // The service started again: its count is back at zero and the plugin is gone.
        mirror.apply(Self.snapshot([Self.jira[3]], revision: 0))
        #expect(mirror.registry.thirdParty.isEmpty)
        #expect(ShellContributionsTests.live(mirror.registry) == before)
    }

    @Test func aFrameIsAppliedWhateverItsRevision() {
        let mirror = ContributionMirror()
        mirror.apply(Self.snapshot(revision: 3))
        let other = [Self.entry("acme.wiki", "nav.places", Self.place("acme.wiki.pages", title: "Pages"))]
        mirror.apply(Self.snapshot(other, revision: 3))
        #expect(mirror.registry.thirdParty.map(\.id) == ["acme.wiki"])
        mirror.apply(Self.snapshot(revision: 1))
        #expect(mirror.registry.thirdParty.map(\.id) == ["acme.jira"])
    }

    @Test func anEqualFrameChangesNothing() {
        let mirror = ContributionMirror()
        mirror.apply(Self.snapshot())
        let revision = mirror.registry.revision
        mirror.apply(Self.snapshot())
        #expect(mirror.registry.revision == revision)
    }

    @Test func aSystemOwnerCannotBeTakenByAThirdPartyEntry() {
        let mirror = ContributionMirror()
        let before = ShellContributionsTests.live(mirror.registry)
        mirror.apply(Self.snapshot([
            Self.entry("commander.plugins", "nav.places", Self.place("commander.plugins.fake", title: "Fake")),
            // A place outside its plugin's own namespace.
            Self.entry("acme.jira", "nav.places", Self.place(LiveShell.settings, title: "Settings"))
        ]))
        #expect(mirror.registry.thirdParty.map(\.id) == ["acme.jira"])
        #expect(ShellContributionsTests.live(mirror.registry) == before)
    }

    @Test func noThirdPartyPluginLeavesTheWindowAndTheDiskAsTheyWere() {
        let cache = Self.scratch()
        let mirror = ContributionMirror(cache: cache)
        mirror.use(names: ["adag.mqtt": "MQTT Bridge"])
        mirror.apply(Self.snapshot([Self.jira[3]]))
        #expect(ShellContributionsTests.live(mirror.registry) == ShellContributionsTests.live(.system))
        #expect(!FileManager.default.fileExists(atPath: cache.file.path(percentEncoded: false)))
    }

    // MARK: The cache

    @Test func theCacheKeepsThirdPartyEntriesInAnOwnerOnlyFile() throws {
        let cache = Self.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        #expect(cache.load() == nil)

        cache.save(ContributionCache.Stored(names: ["acme.jira": "Acme Jira"], snapshot: Self.snapshot()))
        let stored = try #require(cache.load())
        #expect(stored.names == ["acme.jira": "Acme Jira"])
        #expect(stored.snapshot.contributions == Array(Self.jira.prefix(3)))

        let files = FileManager.default
        let file = try files.attributesOfItem(atPath: cache.file.path(percentEncoded: false))
        let folder = try files.attributesOfItem(atPath: cache.file.deletingLastPathComponent().path(percentEncoded: false))
        #expect((file[.posixPermissions] as? NSNumber)?.intValue == 0o600)
        #expect((folder[.posixPermissions] as? NSNumber)?.intValue == 0o700)
        // Nothing staged is left beside it.
        #expect(try files.contentsOfDirectory(atPath: cache.file.deletingLastPathComponent().path(percentEncoded: false))
            == [cache.file.lastPathComponent])
    }

    @Test func aSystemEntryIsNeverTakenFromTheFile() throws {
        let cache = Self.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        try FileManager.default.createDirectory(at: cache.file.deletingLastPathComponent(), withIntermediateDirectories: true)
        let written = ContributionCache.Stored(names: [:], snapshot: Self.snapshot())
        try JSONEncoder().encode(written).write(to: cache.file)
        #expect(try #require(cache.load()).snapshot.contributions.allSatisfy { !$0.system })

        try Data("not json".utf8).write(to: cache.file)
        #expect(cache.load() == nil)
    }

    @Test func theMirrorWritesEachChangeAndANewMirrorStartsFromIt() throws {
        let cache = Self.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        let first = ContributionMirror(cache: cache)
        first.use(names: ["acme.jira": "Acme Jira", "adag.mqtt": "MQTT Bridge"])
        first.apply(Self.snapshot())

        let stored = try #require(cache.load())
        #expect(stored.names == ["acme.jira": "Acme Jira"])
        #expect(stored.snapshot.contributions == Array(Self.jira.prefix(3)))

        // A new launch: nothing has connected, and the places are already there.
        let second = ContributionMirror(cache: cache)
        #expect(second.link == .connecting)
        #expect(second.registry.thirdParty == first.registry.thirdParty)
        #expect(Self.pluginPlaces(second.registry).map(\.title) == ["Inbox", "Board"])
        #expect(second.registry.thirdParty[0].points["themes"]?.count == 1)

        // The plugin is removed while the service runs: the file follows.
        second.apply(Self.snapshot([Self.jira[3]], revision: 9))
        #expect(try #require(cache.load()).snapshot.contributions.isEmpty)
        #expect(ContributionMirror(cache: cache).registry.thirdParty.isEmpty)
    }

    @Test func theLiveCacheStaysOutOfTheLiveFolderInAFixtureRun() {
        let support = URL(filePath: "/Users/me/Library/Application Support/Agent Commander", directoryHint: .isDirectory)
        let temporary = URL(filePath: "/tmp/t", directoryHint: .isDirectory)
        #expect(ContributionCache.location(isFixture: false, environment: [:], support: support, temporary: temporary).path
            == "/Users/me/Library/Application Support/Agent Commander/app/plugin-contributions.json")
        #expect(ContributionCache.location(isFixture: true, environment: [:], support: support, temporary: temporary).path
            == "/tmp/t/agent-commander-fixture/app/plugin-contributions.json")
        #expect(ContributionCache.location(isFixture: true, environment: ["AGENT_COMMANDER_HOME": "/tmp/own"], support: support,
                                           temporary: temporary).path == "/tmp/own/app/plugin-contributions.json")
    }

    @Test func aFixtureCacheRejectsAnOverrideThatLinksIntoLiveState() throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString, directoryHint: .isDirectory)
        let support = folder.appending(path: "live", directoryHint: .isDirectory)
        let linkedOverride = folder.appending(path: "linked")
        try FileManager.default.createDirectory(at: support, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createSymbolicLink(at: linkedOverride, withDestinationURL: support)
        let environment = ["AGENT_COMMANDER_HOME": linkedOverride.path]

        #expect(ContributionCache.location(isFixture: true, environment: environment, support: support, temporary: folder).path
            == folder.appending(path: "agent-commander-fixture/app/plugin-contributions.json").path)
        #expect(ContributionCache.location(isFixture: false, environment: environment, support: support, temporary: folder).path
            == linkedOverride.appending(path: "app/plugin-contributions.json").path)
    }

    // MARK: The service stopped

    @Test func withTheServiceStoppedTheCachedPlacesStayMarkedOfflineAndSystemPagesDraw() async throws {
        let cache = Self.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        cache.save(ContributionCache.Stored(names: ["acme.jira": "Acme Jira"], snapshot: Self.snapshot()))

        // Every connection fails at once, as it does with no service on the socket.
        let script = Script([], failure: CocoaError(.fileNoSuchFile))
        let mirror = ContributionMirror(cache: cache, connect: { script.connect() }, pause: Self.pause(stopAfter: 2))
        #expect(Self.pluginPlaces(mirror.registry).allSatisfy { $0.figure == nil })
        await mirror.follow()

        #expect(script.opened == 2)
        #expect(mirror.link == .offline)
        let places = Self.pluginPlaces(mirror.registry)
        #expect(places.map(\.id) == ["acme.jira.inbox", "acme.jira.board"])
        #expect(places.allSatisfy { $0.figure == ContributionRegistry.offlineFigure && !$0.isDisabled })
        #expect(places[0].spoken == "Inbox, Offline")
        #expect(mirror.registry.thirdPartyNote(for: "acme.jira.inbox")?.contains("isn’t running") == true)
        #expect(mirror.registry.thirdPartyNote(for: LiveShell.settings) == nil)

        // The shell: every system mode and place is where it is without the mirror, and no
        // system place carries the offline figure.
        let offline = ShellContributionsTests.live(mirror.registry)
        let system = ShellContributionsTests.live(.system)
        #expect(offline.modes.map(\.id) == system.modes.map(\.id))
        for place in system.places {
            #expect(offline.place(place.id) == place)
            // Open folder is an action and has no page; every other system place has one.
            if place.id != LiveShell.openFolder { #expect(!mirror.registry.pages(for: place.id).isEmpty, "\(place.id)") }
        }
        // The cache is untouched by the failed connections.
        #expect(try #require(cache.load()).snapshot.contributions.count == 3)
    }

    @Test func theNextFrameClearsTheOfflineMark() async {
        // The first connection fails; the second sends the registry and then drops.
        let script = Script([[], [Self.snapshot()]])
        let mirror = ContributionMirror(connect: { script.connect() }, pause: Self.pause(stopAfter: 2))
        mirror.markOffline()
        #expect(mirror.registry.thirdPartyIsOffline)
        mirror.apply(Self.snapshot())
        #expect(mirror.link == .live)
        #expect(Self.pluginPlaces(mirror.registry).allSatisfy { $0.figure == nil })
        #expect(mirror.registry.thirdPartyNote(for: "acme.jira.inbox")?.contains("acme.jira contributes") == true)

        // Followed: the frame arrives on the second connection, and its drop marks it offline again.
        await mirror.follow()
        #expect(script.opened == 3)
        #expect(mirror.registry.thirdParty.map(\.id) == ["acme.jira"])
        #expect(mirror.link == .offline)
        #expect(Self.pluginPlaces(mirror.registry).allSatisfy { $0.figure == ContributionRegistry.offlineFigure })
    }

    @Test func aServiceWithoutTheRegistryShowsNoThirdPartyHalfAndKeepsTheCache() async throws {
        let cache = Self.scratch()
        defer { try? FileManager.default.removeItem(at: cache.file.deletingLastPathComponent().deletingLastPathComponent()) }
        cache.save(ContributionCache.Stored(names: [:], snapshot: Self.snapshot()))
        let script = Script([], failure: ContributionStream.Failure.unsupported)
        let mirror = ContributionMirror(cache: cache, connect: { script.connect() }, pause: { _ in throw CancellationError() })
        await mirror.follow()
        #expect(mirror.link == .unsupported)
        #expect(mirror.registry.thirdParty.isEmpty)
        #expect(try #require(cache.load()).snapshot.contributions.count == 3)
    }

    @Test func aCancelledFollowStopsWithoutMarkingOffline() async {
        let mirror = ContributionMirror(connect: { AsyncThrowingStream { _ in } }, pause: { _ in throw CancellationError() })
        let first = Task { await mirror.follow() }
        await Task.yield()
        first.cancel()
        await first.value
        #expect(mirror.link == .connecting)
    }
}
