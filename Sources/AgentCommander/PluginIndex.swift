import Foundation
import Observation
import SwiftUI

// The plugin index: the list the Browse page reads (plugin platform, items 6.2 and 6.3;
// plugin-api/plugin-index.schema.json).
//
//   Values         PluginIndexLocation  where the person says the index is: an https address or a file
//                  PluginIndexEntry     one plugin the index suggests
//                  PluginIndex          the entries, read strictly
//   Reading        PluginIndexReader    fetches the index, at most 1 MiB of it
//   Feature model  PluginBrowseFeed     the location, the index that was read, and installing an entry
//   For the page   PluginBrowseContext  the feed's state as values, and its intents
//
// The rules:
//   1. The index has no default location. Nothing is read until the person has set one and
//      presses Read index, and nothing is read again until the next press.
//   2. The index is untrusted. It is at most 1 MiB, it is read strictly (an unknown field, a
//      malformed entry or a repeated plugin refuses the whole index), and every text it carries
//      is shown as one plain line.
//   3. An entry grants no trust. Installing one stages the newest release of its repository
//      through the same route as the install field, and the consent sheet then shows the
//      release's own publisher key and capabilities.
//   4. A staged release that is not the entry's is refused before the sheet opens: another
//      plugin ID, another repository, or a publisher key other than the one the entry lists.
//      The staged files are discarded.
//
// The service has no route that reads or validates an index (`plugins.ParseIndex` and
// `plugins.CheckIndexEntry` are Go functions no route calls), so the app does both itself, by
// the same rules.

// MARK: - Values

/// Where the person says the index is.
enum PluginIndexLocation: Equatable, Sendable {
    case web(URL)
    case file(URL)

    enum Problem: Error, Equatable {
        case empty, notSecure, notALocation

        var sentence: String {
            switch self {
            case .empty: "Enter where the index is: an https address, or the path of a file on this Mac."
            case .notSecure: "Use an https address. An index read without TLS could be changed on the way."
            case .notALocation: "That isn’t an https address or the path of a file on this Mac."
            }
        }
    }

    /// Reads what the person typed: "https://…", "file:///…", "/path" or "~/path".
    static func parse(_ text: String) -> Result<PluginIndexLocation, Problem> {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return .failure(.empty) }
        if text.hasPrefix("/") || text.hasPrefix("~") {
            return .success(.file(URL(fileURLWithPath: (text as NSString).expandingTildeInPath).standardizedFileURL))
        }
        guard let url = URL(string: text), let scheme = url.scheme?.lowercased() else { return .failure(.notALocation) }
        switch scheme {
        case "file":
            return url.path.isEmpty ? .failure(.notALocation) : .success(.file(url.standardizedFileURL))
        case "https":
            guard let host = url.host, !host.isEmpty, url.user == nil, url.password == nil else { return .failure(.notALocation) }
            return .success(.web(url))
        case "http":
            return .failure(.notSecure)
        default:
            return .failure(.notALocation)
        }
    }

    /// The location as the page names it: the host of an address, the name of a file.
    var shortName: String {
        switch self {
        case .web(let url): url.host ?? url.absoluteString
        case .file(let url): url.lastPathComponent
        }
    }
}

/// One plugin the index suggests.
struct PluginIndexEntry: Identifiable, Equatable, Sendable {
    /// The plugin ID the release must be signed for.
    let id: String
    /// owner/repo
    let repository: String
    let name: String
    var description = ""
    /// The fingerprint the index expects the release's publisher key to have. It can only refuse.
    var keyFingerprint = ""
    var tags: [String] = []

    var shownName: String { PluginReleaseText.line(name, limit: 60) }
    var shownDescription: String { PluginReleaseText.line(description, limit: 280) }

    /// The release an install stages: the repository's newest.
    var release: PluginReleaseRef { PluginReleaseRef(repository: repository) }

    /// Why a staged release is not this entry's, by rule 4. Nil when it is.
    func refusal(of staged: PluginStagedRelease) -> String? {
        if staged.id != id || staged.source.repository.lowercased() != repository.lowercased() {
            return "The index lists \(id) from \(repository), but the release is \(PluginReleaseText.line(staged.id, limit: 64)) from \(PluginReleaseText.line(staged.source.repository, limit: 140))."
        }
        if !keyFingerprint.isEmpty, staged.source.keyFingerprint.lowercased() != keyFingerprint {
            return "The index expects the publisher key \(keyFingerprint), but the release is signed by \(PluginReleaseText.line(staged.source.keyFingerprint, limit: 80))."
        }
        return nil
    }

    func matches(_ query: String) -> Bool {
        let query = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !query.isEmpty else { return true }
        return [name, id, repository, description].contains { $0.lowercased().contains(query) } || tags.contains { $0.contains(query) }
    }

    var spoken: String { "\(shownName), \(id), from \(repository)\(shownDescription.isEmpty ? "" : ". \(shownDescription)")" }
}

/// The index, read strictly.
struct PluginIndex: Equatable, Sendable {
    static let byteLimit = 1 << 20
    static let entryLimit = 500

    var entries: [PluginIndexEntry] = []

    /// Every tag any entry carries, by name.
    var tags: [String] { Array(Set(entries.flatMap(\.tags))).sorted() }

    struct Refusal: Error, Equatable {
        let reason: String
    }

    /// Reads index.json by plugin-index.schema.json and the service's own extra checks. Any
    /// departure refuses the whole index: a partly read index would hide what was wrong with it.
    static func parse(_ data: Data) throws -> PluginIndex {
        guard data.count <= byteLimit else { throw Refusal(reason: "The index is larger than 1 MiB.") }
        guard let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw Refusal(reason: "The index isn’t a JSON object.")
        }
        guard Set(root.keys) == ["schema", "plugins"] else {
            throw Refusal(reason: "The index must hold exactly “schema” and “plugins”.")
        }
        guard let schema = root["schema"] as? NSNumber, !isBool(schema), schema.doubleValue == 1 else {
            throw Refusal(reason: "The index isn’t schema 1, the only one this version reads.")
        }
        guard let list = root["plugins"] as? [Any] else { throw Refusal(reason: "“plugins” isn’t a list.") }
        guard list.count <= entryLimit else { throw Refusal(reason: "The index lists more than \(entryLimit) plugins.") }
        var entries: [PluginIndexEntry] = []
        var ids = Set<String>(), repositories = Set<String>()
        for (offset, value) in list.enumerated() {
            let place = "Entry \(offset + 1)"
            guard let object = value as? [String: Any] else { throw Refusal(reason: "\(place) isn’t an object.") }
            let unknown = Set(object.keys).subtracting(["id", "repository", "name", "description", "publisher_key_fingerprint", "tags"])
            guard unknown.isEmpty else {
                throw Refusal(reason: "\(place) has a field this version doesn’t read: \(PluginReleaseText.line(unknown.sorted().first ?? "", limit: 40)).")
            }
            guard let id = object["id"] as? String, isDottedID(id) else { throw Refusal(reason: "\(place) has no valid plugin ID.") }
            guard let repository = object["repository"] as? String, isRepository(repository) else {
                throw Refusal(reason: "\(place) (\(id)) doesn’t name a GitHub repository as owner/repo.")
            }
            guard let name = object["name"] as? String, name.count <= 128, name.contains(where: { !$0.isWhitespace }) else {
                throw Refusal(reason: "\(place) (\(id)) has no name.")
            }
            var entry = PluginIndexEntry(id: id, repository: repository, name: name)
            if let raw = object["description"] {
                guard let description = raw as? String, description.count <= 1024 else { throw Refusal(reason: "\(place) (\(id)) has a description that isn’t text.") }
                entry.description = description
            }
            if let raw = object["publisher_key_fingerprint"] {
                guard let fingerprint = raw as? String, isFingerprint(fingerprint) else {
                    throw Refusal(reason: "\(place) (\(id)) lists a publisher key that isn’t “sha256:” and 64 hex digits.")
                }
                entry.keyFingerprint = fingerprint
            }
            if let raw = object["tags"] {
                guard let tags = raw as? [String], tags.count <= 8, Set(tags).count == tags.count, tags.allSatisfy(isTag) else {
                    throw Refusal(reason: "\(place) (\(id)) has tags that aren’t up to 8 different lowercase words.")
                }
                entry.tags = tags
            }
            guard ids.insert(id).inserted, repositories.insert(repository.lowercased()).inserted else {
                throw Refusal(reason: "The index lists \(id) or \(repository) twice.")
            }
            entries.append(entry)
        }
        return PluginIndex(entries: entries)
    }

    private static func isBool(_ number: NSNumber) -> Bool { CFGetTypeID(number) == CFBooleanGetTypeID() }

    /// `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`, at most 64 characters.
    static func isDottedID(_ id: String) -> Bool { WebPanelPolicy.isPluginID(id) }

    /// The schema's owner/repo, which is also what the install field takes, without a tag.
    static func isRepository(_ text: String) -> Bool {
        guard text.count <= 140, !text.contains("@"), case .success(let ref) = PluginReleaseRef.parse(text) else { return false }
        return ref.repository == text && ref.tag.isEmpty
    }

    /// `^sha256:[0-9a-f]{64}$`
    static func isFingerprint(_ text: String) -> Bool {
        guard text.hasPrefix("sha256:") else { return false }
        let hex = text.dropFirst(7)
        return hex.count == 64 && hex.allSatisfy { $0.isASCII && ($0.isNumber || ("a"..."f").contains($0)) }
    }

    /// `^[a-z][a-z0-9-]*$`, at most 32 characters.
    static func isTag(_ text: String) -> Bool {
        guard let first = text.first, first.isASCII, first.isLowercase, text.count <= 32 else { return false }
        return text.allSatisfy { $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "-") }
    }
}

// MARK: - Reading

enum PluginIndexReader {
    enum Failure: LocalizedError, Equatable {
        case tooLarge, notAFile, status(Int), notSecure

        var errorDescription: String? {
            switch self {
            case .tooLarge: "The index is larger than 1 MiB, so Agent Commander stopped reading it."
            case .notAFile: "There is no readable file at that path."
            case .status(let code): "The server answered \(code)."
            case .notSecure: "The address sent the request on to one that isn’t https, so Agent Commander stopped."
            }
        }
    }

    /// Reads the index's bytes, at most `PluginIndex.byteLimit` of them. Only the person's press
    /// calls this.
    static let read: @Sendable (PluginIndexLocation) async throws -> Data = { location in
        switch location {
        case .file(let url): try readFile(url)
        case .web(let url): try await readWeb(url)
        }
    }

    static func readFile(_ url: URL, limit: Int = PluginIndex.byteLimit) throws -> Data {
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory), !isDirectory.boolValue,
              let handle = try? FileHandle(forReadingFrom: url) else { throw Failure.notAFile }
        defer { try? handle.close() }
        let data = try handle.read(upToCount: limit + 1) ?? Data()
        guard data.count <= limit else { throw Failure.tooLarge }
        return data
    }

    /// A session with no cookies, no cache and no credentials. The request carries nothing about
    /// this Mac or the person beyond what any https request does.
    static func readWeb(_ url: URL, limit: Int = PluginIndex.byteLimit) async throws -> Data {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.httpCookieStorage = nil
        configuration.httpShouldSetCookies = false
        configuration.urlCredentialStorage = nil
        configuration.urlCache = nil
        configuration.requestCachePolicy = .reloadIgnoringLocalAndRemoteCacheData
        configuration.timeoutIntervalForRequest = 15
        configuration.timeoutIntervalForResource = 30
        let session = URLSession(configuration: configuration, delegate: SecureRedirects(), delegateQueue: nil)
        defer { session.invalidateAndCancel() }
        var request = URLRequest(url: url)
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        let (bytes, response) = try await session.bytes(for: request)
        guard response.url?.scheme?.lowercased() == "https" else { throw Failure.notSecure }
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) { throw Failure.status(http.statusCode) }
        guard response.expectedContentLength <= Int64(limit) else { throw Failure.tooLarge }
        var data = Data()
        data.reserveCapacity(min(limit, max(0, Int(response.expectedContentLength))))
        for try await byte in bytes {
            guard data.count < limit else { throw Failure.tooLarge }
            data.append(byte)
        }
        return data
    }

    /// Follows a redirect only to another https address.
    private final class SecureRedirects: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? {
            request.url?.scheme?.lowercased() == "https" ? request : nil
        }
    }
}

// MARK: - Feature model

/// The Browse page's model: where the index is, what was read from it, and installing an entry.
@Observable @MainActor
final class PluginBrowseFeed {
    enum Phase: Equatable {
        /// Nothing was read in this run of the app.
        case unread
        case reading
        case read(Date)
        /// Why the index wasn't read. Whatever was read before is dropped.
        case failed(String)
    }

    typealias Read = @Sendable (PluginIndexLocation) async throws -> Data

    /// What the person typed as the index's location. Kept between runs; nothing is read from it
    /// until Read index is pressed.
    private(set) var location: String
    private(set) var phase: Phase = .unread
    private(set) var index = PluginIndex()
    /// The location the index on screen was read from.
    private(set) var readFrom: PluginIndexLocation?
    /// The entry whose release is being staged.
    private(set) var staging: String?
    /// Why an entry's install didn't open the sheet, by entry ID.
    private(set) var failures: [String: String] = [:]

    @ObservationIgnored private let read: Read
    @ObservationIgnored private let save: (String) -> Void
    @ObservationIgnored private let now: () -> Date
    @ObservationIgnored var stage: PluginUpdateFeed.Stage = { _, _ in "This window can’t stage a release." }

    static let locationKey = "plugins.index.location"

    init(location: String = "", read: @escaping Read = PluginIndexReader.read, save: @escaping (String) -> Void = { _ in },
         now: @escaping () -> Date = { .now }) {
        self.location = location
        self.read = read
        self.save = save
        self.now = now
    }

    /// The feed the app uses: the location is this Mac's own preference.
    static func live(defaults: UserDefaults = .standard) -> PluginBrowseFeed {
        PluginBrowseFeed(location: defaults.string(forKey: locationKey) ?? "", save: { defaults.set($0, forKey: locationKey) })
    }

    /// A fixed index for previews and fixtures. It never reads anything.
    init(fixture index: PluginIndex, location: String, at: Date) {
        self.location = location
        self.index = index
        phase = .read(at)
        readFrom = try? PluginIndexLocation.parse(location).get()
        read = { _ in throw CocoaError(.featureUnsupported) }
        save = { _ in }
        now = { at }
    }

    func editLocation(_ text: String) {
        location = text
        save(text.trimmingCharacters(in: .whitespacesAndNewlines))
        if case .failed = phase { phase = .unread }
    }

    /// Reads the index from the location the person set. Only the person's press calls this.
    func readIndex() async {
        guard phase != .reading else { return }
        let place: PluginIndexLocation
        switch PluginIndexLocation.parse(location) {
        case .success(let parsed): place = parsed
        case .failure(let problem):
            phase = .failed(problem.sentence)
            index = PluginIndex()
            return
        }
        phase = .reading
        failures = [:]
        do {
            let parsed = try PluginIndex.parse(try await read(place))
            index = parsed
            readFrom = place
            phase = .read(now())
        } catch let refusal as PluginIndex.Refusal {
            index = PluginIndex()
            phase = .failed("Agent Commander refused the index. \(refusal.reason)")
        } catch {
            index = PluginIndex()
            phase = .failed(HarnessFeed.sentence("The index wasn’t read.", error))
        }
    }

    /// Stages the entry's newest release and opens the consent sheet, by rules 3 and 4.
    func install(_ entry: PluginIndexEntry) async {
        guard staging == nil, index.entries.contains(entry) else { return }
        staging = entry.id
        failures[entry.id] = nil
        defer { staging = nil }
        failures[entry.id] = await stage(entry.release) { staged in
            entry.refusal(of: staged).map { "\($0) Agent Commander discarded the release, and nothing was installed." }
        }
    }
}

// MARK: - For the page

struct PluginBrowseActions {
    var editLocation: @MainActor (String) -> Void = { _ in }
    var readIndex: @MainActor () -> Void = {}
    var install: @MainActor (PluginIndexEntry) -> Void = { _ in }
}

/// The browse feed's state as the page shows it, and its intents.
struct PluginBrowseContext {
    var location = ""
    var phase: PluginBrowseFeed.Phase = .unread
    var entries: [PluginIndexEntry] = []
    var tags: [String] = []
    var source = ""
    var staging: String? = nil
    var failures: [String: String] = [:]
    var actions = PluginBrowseActions()

    init() {}

    @MainActor init(feed: PluginBrowseFeed) {
        location = feed.location
        phase = feed.phase
        entries = feed.index.entries
        tags = feed.index.tags
        source = feed.readFrom?.shortName ?? ""
        staging = feed.staging
        failures = feed.failures
        actions = PluginBrowseActions(editLocation: { feed.editLocation($0) }, readIndex: { Task { await feed.readIndex() } },
                                      install: { entry in Task { await feed.install(entry) } })
    }

    /// "12 plugins from index.json, read at 20:00."
    var summary: String {
        switch phase {
        case .unread: return "Set where the plugin index is, then read it. Nothing is fetched before you ask."
        case .reading: return "Reading the index…"
        case .failed: return "The index wasn’t read."
        case .read(let date):
            return "\(Plugin.count(entries.count, "plugin")) from \(source.isEmpty ? "the index" : source), read at \(date.formatted(.dateTime.hour().minute()))."
        }
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. The index behind the design preview and the headless pictures. Every repository
/// and key is made up.
enum PluginIndexFixture {
    static let location = "https://plugins.example.com/index.json"

    static var index: PluginIndex {
        var jira = PluginIndexEntry(id: "acme.jira", repository: "acme/commander-jira", name: "Jira lookups")
        jira.description = "Look up Jira issues by key or search, and list a board’s sprints."
        jira.keyFingerprint = PluginReleaseFixture.jiraKey
        jira.tags = ["issues", "tools"]
        var plant = PluginIndexEntry(id: "acme.plant", repository: "acme-robotics/commander-plant", name: "Plant Monitor")
        plant.description = "Line status from the plant floor, and an agent that reads it."
        plant.keyFingerprint = PluginReleaseFixture.plantKey
        plant.tags = ["harness", "panel"]
        var tide = PluginIndexEntry(id: "northwind.tide", repository: "northwind/commander-tide", name: "Tide")
        tide.description = "A low-contrast evening theme and a compact navigation template."
        tide.tags = ["theme"]
        var ledger = PluginIndexEntry(id: "example.ledger", repository: "example/commander-ledger", name: "Ledger")
        ledger.description = "Read a run’s token and time totals as a table."
        ledger.keyFingerprint = "sha256:0f1e2d3c4b5a69788796a5b4c3d2e1f00112233445566778899aabbccddeeff0"
        ledger.tags = ["tools"]
        return PluginIndex(entries: [jira, plant, tide, ledger])
    }

    @MainActor static func feed() -> PluginBrowseFeed {
        PluginBrowseFeed(fixture: index, location: location, at: PluginFixture.now.addingTimeInterval(-300))
    }
}
