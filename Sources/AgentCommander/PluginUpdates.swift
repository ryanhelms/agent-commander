import Foundation
import Observation
import SwiftUI

// Plugin updates: the notices the service raises about plugin releases, the last update check
// of each plugin, and what a notice's verb does (plugin platform, item 6.3; design/
// PLUGIN-PLATFORM.md "Trust and install").
//
//   Values         PluginNotice          one notice of the service's notice bus, about a plugin
//                  PluginNoticeSet       the whole current set, as each frame of the bus sends it
//                  PluginUpdateCheck     the last check of one plugin installed from a release
//   Reading        PluginNoticeSnapshot  reads a notice frame and the update check list
//                  PluginNoticeStream    one connection to GET /v1/notices/events
//   Feature model  PluginUpdateFeed      the notices, the checks, and each notice's verb
//   For the page   PluginUpdatesContext  the feed's state as values, and its intents
//
// The rules:
//   1. Reading notices never checks anything. An update check runs only when the person presses
//      Check for updates, and it stages and installs nothing.
//   2. A notice's verb never installs. `stage_release` downloads and verifies the release the
//      notice names and opens the consent sheet; `review_staged` opens the sheet for a release
//      that is already staged. Only the sheet's own button consents.
//   3. A release staged from a notice must be the plugin the notice names. Anything else is
//      discarded and said.
//   4. Only plugin notices are shown here. A staged ACP adapter keeps its notice in the toolbar,
//      on its own stream (AdapterUpdates.swift), unchanged.
//
// The views are in PluginBrowseViews.swift.

// MARK: - Values

/// One notice about a plugin release.
struct PluginNotice: Identifiable, Equatable, Sendable {
    enum Kind: String, Sendable {
        /// A newer release signed by the pinned key exists. Nothing is staged.
        case updateAvailable = "plugin.update_available"
        /// The newest release is signed by another key, so it is not offered.
        case updateRefused = "plugin.update_refused"
        /// A release is staged and waits for the person's review.
        case releaseStaged = "plugin.release_staged"
    }

    enum Verb: String, Sendable {
        case stageRelease = "stage_release"
        case reviewStaged = "review_staged"
    }

    let id: String
    let kind: Kind
    var tone: Tone = .neutral
    var title: String
    var text: String
    /// The plugin's ID.
    var plugin = ""
    var repository = ""
    var tag = ""
    var installedVersion = ""
    var availableVersion = ""
    var keyFingerprint = ""
    /// What the notice offers, and the service's label for it.
    var verb: Verb? = nil
    var verbLabel = ""

    /// The notice waits for the person's press.
    var isActionable: Bool { verb != nil }

    var shownTitle: String { PluginReleaseText.line(title, limit: 120) }
    var shownText: String { PluginReleaseText.line(text, limit: 400) }

    /// The verb as the row's button says it, in the page's own words.
    var verbTitle: String {
        switch verb {
        case .stageRelease?: "Stage update…"
        case .reviewStaged?: "Review…"
        case nil: ""
        }
    }

    var symbol: String {
        switch kind {
        case .updateAvailable: "arrow.down.circle.fill"
        case .updateRefused: "key.slash"
        case .releaseStaged: "hand.raised.fill"
        }
    }

    /// "1.2.0 → 1.3.0", or the one version the notice names.
    var versions: String {
        let installed = PluginReleaseText.line(installedVersion, limit: 40), available = PluginReleaseText.line(availableVersion, limit: 40)
        if !installed.isEmpty, !available.isEmpty { return "\(installed) → \(available)" }
        return available.isEmpty ? installed : available
    }

    /// The release the verb stages. Nil when the notice's repository or tag can't name one.
    var release: PluginReleaseRef? {
        guard !repository.isEmpty, case .success(let ref) = PluginReleaseRef.parse(tag.isEmpty ? repository : "\(repository)@\(tag)") else { return nil }
        return ref
    }

    var spoken: String { "\(shownTitle). \(shownText)" }
}

/// The whole current notice set.
struct PluginNoticeSet: Equatable, Sendable {
    var notices: [PluginNotice] = []
    /// A notice source the service could not read, as its own sentence.
    var problems: [String] = []
}

/// The last update check of one plugin installed from a release.
struct PluginUpdateCheck: Identifiable, Equatable, Sendable {
    enum Status: String, Sendable {
        case available, current
        case keyChanged = "key_changed"
        case failed
    }

    /// The plugin's ID.
    let id: String
    var repository = ""
    var installedVersion = ""
    /// Nil for a status this build doesn't know. It is shown as not checked.
    var status: Status? = nil
    var latestVersion = ""
    var latestTag = ""
    var keyFingerprint = ""
    var error = ""
    var checkedAt: Date? = nil

    /// The row's state word.
    var state: (title: String, tone: Tone, symbol: String) {
        switch status {
        case .available?: ("Update \(PluginReleaseText.line(latestVersion, limit: 40))", .focus, "arrow.down.circle.fill")
        case .current?: ("Up to date", .working, "checkmark.circle.fill")
        case .keyChanged?: ("Not offered", .failure, "key.slash")
        case .failed?: ("Check failed", .attention, "exclamationmark.triangle.fill")
        case nil: ("Not checked", .neutral, "circle.dashed")
        }
    }

    /// One sentence under the row for a check that needs explaining.
    var note: String? {
        switch status {
        case .keyChanged?:
            "The newest release is signed by another key than the one pinned at install, so Agent Commander doesn’t offer it. To take it, remove the plugin and install it again."
        case .failed?:
            error.isEmpty ? "The check didn’t finish." : PluginReleaseText.line(error, limit: 300)
        default: nil
        }
    }
}

// MARK: - Reading

enum PluginNoticeSnapshot {
    /// An entry this build can't read is left out, and the rest of the set is kept.
    private struct Lossy<Value: Decodable>: Decodable {
        let value: Value?
        init(from decoder: Decoder) throws { value = try? Value(from: decoder) }
    }

    private struct Envelope: Decodable {
        struct Problem: Decodable { let source: String?; let text: String? }
        let notices: [Lossy<ContractNotice>]?
        let problems: [Lossy<Problem>]?
    }

    private struct CheckWire: Decodable {
        let id, repository, installed_version, status, latest_version, latest_tag, key_fingerprint, error, checked_at: String?

        var value: PluginUpdateCheck? {
            guard let id, !id.isEmpty else { return nil }
            var check = PluginUpdateCheck(id: id)
            check.repository = repository ?? ""
            check.installedVersion = installed_version ?? ""
            check.status = status.flatMap(PluginUpdateCheck.Status.init(rawValue:))
            check.latestVersion = latest_version ?? ""
            check.latestTag = latest_tag ?? ""
            check.keyFingerprint = key_fingerprint ?? ""
            check.error = error ?? ""
            check.checkedAt = HarnessSnapshot.date(checked_at)
            return check
        }
    }

    private struct CheckList: Decodable { let updates: [Lossy<CheckWire>]? }

    /// Reads one frame of the notice bus. Only plugin notices are kept, one per ID, in the
    /// service's order. A missing or null list is empty.
    static func decode(_ frame: some Sequence<UInt8>) throws -> PluginNoticeSet {
        let envelope = try JSONDecoder().decode(Envelope.self, from: Data(frame))
        var seen = Set<String>()
        let notices = (envelope.notices ?? []).compactMap { $0.value.flatMap(notice) }.filter { seen.insert($0.id).inserted }
        let problems = (envelope.problems ?? []).compactMap(\.value).compactMap { problem -> String? in
            guard let text = problem.text, !text.isEmpty else { return nil }
            return PluginReleaseText.line(text, limit: 300)
        }
        return PluginNoticeSet(notices: notices, problems: problems)
    }

    /// A contract notice as the page shows it. Nil for a notice that is not about a plugin.
    static func notice(_ wire: ContractNotice) -> PluginNotice? {
        guard let kind = PluginNotice.Kind(rawValue: wire.kind.rawValue) else { return nil }
        var notice = PluginNotice(id: wire.id, kind: kind, title: wire.title, text: wire.text)
        notice.tone = Tone(wire.tone)
        notice.plugin = wire.subject?.plugin ?? ""
        notice.repository = wire.subject?.repository ?? ""
        notice.tag = wire.subject?.tag ?? ""
        notice.installedVersion = wire.subject?.installedVersion ?? ""
        notice.availableVersion = wire.subject?.availableVersion ?? ""
        notice.keyFingerprint = wire.subject?.keyFingerprint ?? ""
        if let action = wire.action, let verb = PluginNotice.Verb(rawValue: action.kind.rawValue) {
            notice.verb = verb
            notice.verbLabel = action.label
        }
        // A verb needs its subject: without the plugin there is nothing to review or to check.
        if notice.plugin.isEmpty || (notice.verb == .stageRelease && notice.release == nil) { notice.verb = nil }
        return notice
    }

    /// Reads `GET /v1/plugins/updates` and what a check answers: one entry per plugin, by ID.
    static func decodeChecks(_ data: Data) throws -> [PluginUpdateCheck] {
        var seen = Set<String>()
        return (try JSONDecoder().decode(CheckList.self, from: data).updates ?? []).compactMap { $0.value?.value }
            .filter { seen.insert($0.id).inserted }
            .sorted { $0.id < $1.id }
    }
}

enum PluginNoticeStream {
    private static let route = ServiceRoutes.getNoticesEvents
    static var path: String { route.path }
    static let lineLimit = 1 << 20
    static let eventLimit = 1 << 20

    enum Failure: Error, Equatable {
        /// The service has no notice bus (404).
        case unsupported
        case disconnected
    }

    /// Turns the transport's bytes into notice sets. Heartbeat comments are skipped by the parser.
    struct Reader {
        enum Output: Equatable {
            case set(PluginNoticeSet)
            case unsupported
        }

        private var parser = AGUIEventStreamParser(lineLimit: PluginNoticeStream.lineLimit, eventLimit: PluginNoticeStream.eventLimit)

        /// A frame that cannot be read is skipped and the last set stays. An oversized line or
        /// event throws, which ends the connection.
        mutating func consume(_ byte: UInt8) throws -> Output? {
            switch try parser.consume(byte) {
            case nil: nil
            case .status(404)?, .status(405)?: .unsupported
            case .status?: nil
            case .event(let frame)?: (try? PluginNoticeSnapshot.decode(frame)).map(Output.set)
            }
        }
    }

    /// One connection. Each element is the whole current set. It always ends by throwing.
    static func connect(socket: String) -> AsyncThrowingStream<PluginNoticeSet, Error> {
        AsyncThrowingStream(bufferingPolicy: .bufferingNewest(1)) { output in
            let producer = Task.detached(priority: .utility) {
                do {
                    var reader = Reader()
                    try await ServiceEventStream.read(socket: socket, route: route) { byte in
                        guard let next = try reader.consume(byte) else { return }
                        try Task.checkCancellation()
                        switch next {
                        case .unsupported: throw Failure.unsupported
                        case .set(let set): output.yield(set)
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

/// The service's notice and update routes, and the two things a notice's verb needs from the
/// release feed.
struct PluginUpdateAPI: Sendable {
    var notices: @Sendable () -> AsyncThrowingStream<PluginNoticeSet, Error>
    var checks: @Sendable () async throws -> [PluginUpdateCheck]
    /// Asks GitHub for each plugin's newest release. Only the person's press calls it.
    var check: @Sendable () async throws -> [PluginUpdateCheck]
}

@Observable @MainActor
final class PluginUpdateFeed {
    enum Link: Equatable {
        /// Not connected yet. Nothing is shown.
        case unknown
        case live
        /// The connection dropped after a set. The last set is still shown.
        case reconnecting
        /// The service has no notice bus. The place is not listed.
        case unsupported
    }

    /// Stages a release and opens it for review when `accept` returns nil. It returns why the
    /// release was not opened, or nil when the sheet is open.
    typealias Stage = @MainActor (_ ref: PluginReleaseRef, _ accept: @escaping (PluginStagedRelease) -> String?) async -> String?
    /// Reads what is staged and opens the plugin's release for review. False when none is staged.
    typealias Review = @MainActor (_ pluginID: String) async -> Bool

    private(set) var notices: [PluginNotice] = []
    private(set) var problems: [String] = []
    private(set) var link: Link = .unknown
    private(set) var checks: [PluginUpdateCheck] = []
    private(set) var isChecking = false
    /// Why the last check didn't run.
    private(set) var checkFailure: String?
    /// The notices whose verb is in flight, by notice ID.
    private(set) var busy = Set<String>()
    /// Why a notice's verb didn't go through, by notice ID.
    private(set) var failures: [String: String] = [:]

    @ObservationIgnored private let api: PluginUpdateAPI?
    @ObservationIgnored var stage: Stage = { _, _ in "This window can’t stage a release." }
    @ObservationIgnored var review: Review = { _ in false }
    @ObservationIgnored private var following = 0

    init(api: PluginUpdateAPI) {
        self.api = api
    }

    /// A fixed set for previews and fixtures. It never connects.
    init(fixture notices: [PluginNotice], checks: [PluginUpdateCheck] = [], link: Link = .live) {
        api = nil
        self.notices = notices
        self.checks = checks
        self.link = link
    }

    /// The notices that wait for the person's press.
    var waiting: Int { notices.filter(\.isActionable).count }

    func check(for pluginID: String) -> PluginUpdateCheck? { checks.first { $0.id == pluginID } }

    /// The newest time any plugin was checked.
    var lastChecked: Date? { checks.compactMap(\.checkedAt).max() }

    // MARK: Following

    func apply(_ set: PluginNoticeSet) {
        if notices != set.notices { notices = set.notices }
        if problems != set.problems { problems = set.problems }
        let known = Set(set.notices.map(\.id))
        failures = failures.filter { known.contains($0.key) }
    }

    /// Follows the notice bus until the calling task is cancelled. A newer call takes over from
    /// an older one. Connecting reads local state only: it never checks for updates.
    func follow(pause: @Sendable (_ failures: Int) async throws -> Void = AdapterUpdateFeed.sleep) async {
        guard let api else { return }
        following += 1
        let call = following
        var attempts = 0
        while !Task.isCancelled, call == following {
            await readChecks()
            do {
                for try await set in api.notices() {
                    guard call == following else { return }
                    attempts = 0
                    link = .live
                    apply(set)
                }
            } catch PluginNoticeStream.Failure.unsupported {
                apply(PluginNoticeSet())
                link = .unsupported
                attempts = max(attempts, AdapterUpdateFeed.unsupportedFailures - 1)
            } catch {
                // A lost connection. The next set reconciles.
            }
            guard !Task.isCancelled, call == following else { return }
            if link == .live { link = .reconnecting }
            attempts += 1
            do { try await pause(attempts) } catch { return }
        }
    }

    /// Reads the last check of each plugin. It asks the service's own file, never GitHub.
    func readChecks() async {
        guard let api, let list = try? await api.checks() else { return }
        if checks != list { checks = list }
    }

    // MARK: Checking

    /// Asks for each plugin's newest release. Only the person's press calls this.
    func checkNow() async {
        guard let api, !isChecking else { return }
        isChecking = true
        checkFailure = nil
        defer { isChecking = false }
        do {
            let checked = try await api.check()
            // A check of one plugin answers with that plugin; a check of all answers with all.
            var byID = Dictionary(uniqueKeysWithValues: checks.map { ($0.id, $0) })
            for check in checked { byID[check.id] = check }
            checks = byID.values.sorted { $0.id < $1.id }
        } catch {
            checkFailure = HarnessFeed.sentence("The check didn’t run.", error)
        }
    }

    // MARK: A notice's verb

    /// Does what the notice offers, by rules 2 and 3.
    func act(on notice: PluginNotice) async {
        guard let verb = notice.verb, !busy.contains(notice.id) else { return }
        busy.insert(notice.id)
        failures[notice.id] = nil
        defer { busy.remove(notice.id) }
        switch verb {
        case .reviewStaged:
            if !(await review(notice.plugin)) {
                failures[notice.id] = "That release is no longer staged. Stage it again from Installed."
            }
        case .stageRelease:
            guard let ref = notice.release else {
                failures[notice.id] = "The notice names no release Agent Commander can stage."
                return
            }
            let plugin = notice.plugin
            failures[notice.id] = await stage(ref) { staged in Self.refusal(of: staged, for: plugin) }
        }
    }

    /// Why a release staged for a notice is not the notice's plugin. Nil when it is.
    nonisolated static func refusal(of staged: PluginStagedRelease, for plugin: String) -> String? {
        staged.id == plugin ? nil
            : "The release is for \(PluginReleaseText.line(staged.id, limit: 64)), not \(plugin). Agent Commander discarded it, and nothing was installed."
    }

    func dismissFailure(_ noticeID: String) { failures[noticeID] = nil }
}

// MARK: - For the page

struct PluginUpdateActions {
    var check: @MainActor () -> Void = {}
    var act: @MainActor (PluginNotice) -> Void = { _ in }
}

/// The update feed's state as the page shows it, and its intents.
struct PluginUpdatesContext {
    /// The service has a notice bus. False keeps the Updates place out of the navigation.
    var isAvailable = false
    var isStale = false
    var notices: [PluginNotice] = []
    var problems: [String] = []
    var checks: [PluginUpdateCheck] = []
    var isChecking = false
    var checkFailure: String? = nil
    var lastChecked: Date? = nil
    var busy = Set<String>()
    var failures: [String: String] = [:]
    var actions = PluginUpdateActions()

    init() {}

    @MainActor init(feed: PluginUpdateFeed) {
        isAvailable = feed.link == .live || feed.link == .reconnecting
        isStale = feed.link == .reconnecting
        notices = feed.notices
        problems = feed.problems
        checks = feed.checks
        isChecking = feed.isChecking
        checkFailure = feed.checkFailure
        lastChecked = feed.lastChecked
        busy = feed.busy
        failures = feed.failures
        actions = PluginUpdateActions(check: { Task { await feed.checkNow() } }, act: { notice in Task { await feed.act(on: notice) } })
    }

    var waiting: Int { notices.filter(\.isActionable).count }

    func check(for pluginID: String) -> PluginUpdateCheck? { checks.first { $0.id == pluginID } }

    /// "Checked today at 20:00." or what the page says before any check.
    func checkedLine(now: Date = .now, calendar: Calendar = .current) -> String {
        guard let lastChecked else { return "Not checked yet." }
        let time = lastChecked.formatted(.dateTime.hour().minute())
        if calendar.isDate(lastChecked, inSameDayAs: now) { return "Checked today at \(time)." }
        return "Checked \(lastChecked.formatted(.dateTime.day().month(.abbreviated))) at \(time)."
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. The notices and checks behind the design preview and the headless pictures.
enum PluginUpdateFixture {
    static var jiraAvailable: PluginNotice {
        var notice = PluginNotice(id: "plugins.update:acme.jira", kind: .updateAvailable, title: "Jira lookups 1.3.0 is available",
                                  text: "Version 1.2.0 is installed. The release is signed by the pinned key.")
        notice.tone = .focus
        notice.plugin = "acme.jira"
        notice.repository = "acme/commander-jira"
        notice.tag = "v1.3.0"
        notice.installedVersion = "1.2.0"
        notice.availableVersion = "1.3.0"
        notice.keyFingerprint = PluginReleaseFixture.jiraKey
        notice.verb = .stageRelease
        notice.verbLabel = "Stage update"
        return notice
    }

    static var plantStaged: PluginNotice {
        var notice = PluginNotice(id: "plugins.staged:acme.plant", kind: .releaseStaged, title: "Plant Monitor 0.4.0 waits for your consent",
                                  text: "The release is staged from acme-robotics/commander-plant. Nothing from it has run.")
        notice.tone = .focus
        notice.plugin = "acme.plant"
        notice.repository = "acme-robotics/commander-plant"
        notice.tag = "v0.4.0"
        notice.availableVersion = "0.4.0"
        notice.verb = .reviewStaged
        notice.verbLabel = "Review"
        return notice
    }

    static var helloRefused: PluginNotice {
        var notice = PluginNotice(id: "plugins.update_refused:example.hello", kind: .updateRefused, title: "Hello 0.4.0 is signed by another key",
                                  text: "The newest release is not signed by the key pinned at install, so it is not offered.")
        notice.tone = .failure
        notice.plugin = "example.hello"
        notice.repository = "example/commander-hello"
        notice.installedVersion = "0.3.1"
        notice.availableVersion = "0.4.0"
        return notice
    }

    static var notices: [PluginNotice] { [jiraAvailable, plantStaged, helloRefused] }

    static var checks: [PluginUpdateCheck] {
        let at = PluginFixture.now.addingTimeInterval(-900)
        func check(_ id: String, _ repository: String, _ installed: String, _ status: PluginUpdateCheck.Status, latest: String = "") -> PluginUpdateCheck {
            var check = PluginUpdateCheck(id: id)
            check.repository = repository
            check.installedVersion = installed
            check.status = status
            check.latestVersion = latest
            check.latestTag = latest.isEmpty ? "" : "v\(latest)"
            check.checkedAt = at
            return check
        }
        return [check("acme.jira", "acme/commander-jira", "1.2.0", .available, latest: "1.3.0"),
                check("example.hello", "example/commander-hello", "0.3.1", .keyChanged, latest: "0.4.0")]
    }

    /// The sample plugins with two of them installed from a release: Jira, which keeps its
    /// previous version, and Hello, healthy here, whose newest release changed its key.
    static var plugins: [Plugin] {
        var plugins = PluginFixture.releasePlugins
        plugins[2].problem = ""
        plugins[2].lifecycle = .enabled
        plugins[2].source = PluginReleaseSource(repository: "example/commander-hello", tag: "v0.3.1", asset: "hello-0.3.1.tar.gz",
                                                assetSHA256: "2c41d07a3be8c15d0e6a7714bb02f3c4a9e1d55f0b6c2a8e73d9146a0c5b219f",
                                                keyFingerprint: "sha256:5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d")
        return plugins
    }

    @MainActor static func feed() -> PluginUpdateFeed { PluginUpdateFeed(fixture: notices, checks: checks) }
}

// MARK: - The notice and update routes of the service client. Owner socket only.

extension ServiceClient {
    /// One connection to the notice bus. It reads the service's own state and never runs gh.
    nonisolated func watchPluginNotices() -> AsyncThrowingStream<PluginNoticeSet, Error> {
        PluginNoticeStream.connect(socket: socket)
    }

    /// The last update check of each plugin installed from a release.
    nonisolated func pluginUpdateChecks() async throws -> [PluginUpdateCheck] {
        try PluginNoticeSnapshot.decodeChecks(try await pluginCall(ServiceRoutes.getPluginsUpdates, timeout: 10, reportsStatus: true))
    }

    /// Asks GitHub, through the service's gh, for each plugin's newest release. It stages and
    /// installs nothing. A whole run is bounded at two minutes by the service.
    nonisolated func checkPluginUpdates() async throws -> [PluginUpdateCheck] {
        try PluginNoticeSnapshot.decodeChecks(try await pluginCall(ServiceRoutes.postPluginsUpdatesCheck, timeout: 150,
                                                                   reportsStatus: true))
    }
}
