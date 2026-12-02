import Foundation
import Observation
import SwiftUI

// Plugin releases: installing a plugin from a GitHub release, the consent that install waits for,
// and the way back to the previous version (design/PLUGIN-PLATFORM.md "Trust and install").
//
//   Values         PluginConsentItem      one thing a release asks for: process, env, network, events, ui,
//                                         requires, write, observe, veto
//                  PluginReleaseSource    the repository, tag, file and publisher key a version came from
//                  PluginStagedRelease    a downloaded, verified release that has not run
//                  PluginReleaseRef       owner/repo[@tag], as the person types it
//                  PluginVersionOrder     whether one version comes before another, as the service orders them
//                  PluginConsent          what the sheet sends: the fingerprint and digest it showed
//   Reading        PluginReleaseSnapshot  reads a staged release, the staged list, and writes the bodies
//   Feature model  PluginReleaseFeed      every call to the release routes, and the open consent sheet
//   For the page   PluginReleasesContext  the feed's state as values, and its intents (PluginReleaseActions)
//
// The feed also owns the two models that stage through it: the notices and update checks
// (PluginUpdates.swift) and the plugin index (PluginIndex.swift).
//
// Staging runs nothing from the plugin. Only consent installs it, and consent is only ever sent
// by the person's own press in the sheet, with the fingerprint and digest that sheet showed.
// The views are in PluginInstallViews.swift.

// MARK: - Values

/// One thing a release asks the person to consent to, as the service lists it.
struct PluginConsentItem: Identifiable, Hashable, Sendable {
    /// The service's kind: process, env, network, events, ui, requires (another plugin it may
    /// call), write (one write tool), observe or veto (one hooked operation). A kind this build doesn't know
    /// is kept and shown as it came, so no declared capability is ever left out of the sheet.
    let kind: String
    var value = ""

    var id: String { "\(kind)|\(value)" }

    /// What it lets the plugin do, as the row's first line.
    var title: String {
        switch kind {
        case "process": "Run its own program on this Mac"
        case "env": "Read the environment variable \(shownValue)"
        case "network": "Reach the network host \(shownValue)"
        case "events": "Receive Agent Commander events named \(shownValue)"
        case "ui": value == "page" ? "Show a page in the Plugins mode" : value == "panel" ? "Show a panel" : "Show \(shownValue) in the window"
        case "requires": "Use the plugin \(shownValue)"
        case "write": "Offer the write tool \(shownValue)"
        case "observe": "Be told after \(Self.operation(value).each)"
        case "veto": "Block \(Self.operation(value).any)"
        default: shownValue.isEmpty ? kind : "\(kind): \(shownValue)"
        }
    }

    /// A hooked operation in the sheet's words: after "Be told after", and after "Block". An
    /// operation this build doesn't know is shown as the service named it.
    static func operation(_ value: String) -> (each: String, any: String, subject: String) {
        switch value {
        case "run.start": return ("each run starts", "a run from starting", "the project, the agent and the task")
        case "tool.call": return ("each plugin tool call", "a plugin tool call", "the tool and its arguments")
        case "handoff": return ("each workspace hand-off", "a workspace hand-off", "the hand-off’s title and text")
        case "commit": return ("each commit", "a commit", "the commit message and the changed files’ names")
        default:
            let shown = PluginReleaseText.line(value, limit: 120)
            return ("each “\(shown)” operation", "a “\(shown)” operation", "what the operation acts on")
        }
    }

    /// What that means, in one sentence. The declared network hosts are not enforced yet, and
    /// the sheet says so instead of implying a sandbox.
    var detail: String {
        switch kind {
        case "process": "It runs as you, with your access to files and the network. Agent Commander starts and stops it."
        case "env": "The variable’s value is passed to the plugin’s program. Its other variables are a short fixed list."
        case "network": "The plugin declares this host. Its web panel reaches no other host; for the plugin’s own program, Agent Commander does not block other hosts yet."
        case "events": "The plugin is told when these happen. It gets no Agent Commander token or socket."
        case "ui": value == "panel" ? "The plugin’s own web page, in a sandbox. The page reaches only the network hosts listed here, and no files."
                                    : "Agent Commander draws it from the plugin’s description, with the theme’s own colours and type."
        case "requires": "This plugin may call that plugin and add entries to the places it opens to others. It works only while that plugin is installed and enabled."
        case "write": "An agent may ask to run it in a project you grant it to. Every call still stops in Needs you, where you see exactly what would run before you allow it."
        case "observe": "The plugin receives \(Self.operation(value).subject) when it ends. It cannot stop or change it."
        case "veto": "Agent Commander asks the plugin first and sends it \(Self.operation(value).subject). If the plugin says no, or gives no answer in time, it does not go ahead. You see which plugin blocked it and why, and you can disable the hook."
        default: "This version of Agent Commander doesn’t know this kind. Ask the publisher what it means before you consent."
        }
    }

    var symbol: String {
        switch kind {
        case "process": "gearshape.2"
        case "env": "key"
        case "network": "network"
        case "events": "dot.radiowaves.left.and.right"
        case "ui": "rectangle.on.rectangle"
        case "requires": "puzzlepiece.extension"
        case "write": "square.and.pencil"
        case "observe": "eye"
        case "veto": "hand.raised"
        default: "questionmark.circle"
        }
    }

    /// The value as one plain line. A release's text is untrusted.
    private var shownValue: String { PluginReleaseText.line(value, limit: 120) }

    /// What VoiceOver reads for the row.
    func spoken(isNew: Bool) -> String { "\(isNew ? "New. " : "")\(title). \(detail)" }
}

/// A release's own text, made safe to show: one line, no control or format characters.
enum PluginReleaseText {
    static func line(_ raw: String, limit: Int = 200) -> String {
        let scalars = raw.unicodeScalars.map { scalar -> Character in
            switch scalar.properties.generalCategory {
            case .control, .format, .lineSeparator, .paragraphSeparator, .privateUse, .unassigned: " "
            default: Character(scalar)
            }
        }
        let line = String(scalars).split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return line.count > limit ? line.prefix(limit - 1) + "…" : line
    }
}

/// The GitHub release a version came from, and the key that signed it.
struct PluginReleaseSource: Equatable, Sendable {
    /// owner/repo
    var repository: String
    var tag = ""
    /// The archive chosen for this Mac.
    var asset = ""
    var assetSHA256 = ""
    /// "sha256:" and the hex SHA-256 of the publisher key's DER bytes. Shown and sent whole.
    var keyFingerprint = ""

    /// "github.com/acme/commander-jira".
    var address: String { "github.com/\(repository)" }

    /// The fingerprint as the sheet sets it: the scheme, then the hex in groups of four, eight
    /// groups to a line. Every character of the fingerprint is in it; a fingerprint that is not
    /// "sha256:" and hex is returned as one line, unchanged.
    static func groupedFingerprint(_ fingerprint: String) -> (scheme: String, lines: [String]) {
        guard let colon = fingerprint.firstIndex(of: ":") else { return ("", [fingerprint]) }
        let scheme = String(fingerprint[...colon])
        let hex = fingerprint[fingerprint.index(after: colon)...]
        guard !hex.isEmpty, hex.allSatisfy(\.isHexDigit) else { return ("", [fingerprint]) }
        var groups: [String] = []
        var rest = Substring(hex)
        while !rest.isEmpty {
            groups.append(String(rest.prefix(4)))
            rest = rest.dropFirst(4)
        }
        let lines = stride(from: 0, to: groups.count, by: 8).map { groups[$0..<min($0 + 8, groups.count)].joined(separator: " ") }
        return (scheme, lines)
    }

    /// The fingerprint for VoiceOver: read character by character, in its groups.
    static func spokenFingerprint(_ fingerprint: String) -> String {
        let grouped = groupedFingerprint(fingerprint)
        let body = grouped.lines.joined(separator: " ").split(separator: " ").map { $0.map(String.init).joined(separator: " ") }
        return ([grouped.scheme.replacingOccurrences(of: ":", with: "")] + body).filter { !$0.isEmpty }.joined(separator: ", ")
    }
}

/// Whether one version comes before another, by the service's own rule (`olderVersion`): dotted
/// numbers compare as numbers, other parts as text, a pre-release comes before its release, and
/// build metadata is ignored.
enum PluginVersionOrder {
    static func isOlder(_ a: String, than b: String) -> Bool {
        func split(_ version: String) -> (core: [Substring], pre: Substring) {
            let bare = version.split(separator: "+", maxSplits: 1, omittingEmptySubsequences: false).first ?? ""
            let parts = bare.split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
            return (parts[0].split(separator: ".", omittingEmptySubsequences: false), parts.count > 1 ? parts[1] : "")
        }
        func compare(_ x: Substring, _ y: Substring) -> Int {
            if let n = UInt64(x), let m = UInt64(y) { return n < m ? -1 : n > m ? 1 : 0 }
            return x < y ? -1 : x > y ? 1 : 0
        }
        func compare(_ x: [Substring], _ y: [Substring]) -> Int {
            for (left, right) in zip(x, y) {
                let order = compare(left, right)
                if order != 0 { return order }
            }
            return x.count < y.count ? -1 : x.count > y.count ? 1 : 0
        }
        let (coreA, preA) = split(a), (coreB, preB) = split(b)
        let core = compare(coreA, coreB)
        if core != 0 { return core < 0 }
        if preA.isEmpty || preB.isEmpty { return !preA.isEmpty && preB.isEmpty }
        return compare(preA.split(separator: ".", omittingEmptySubsequences: false),
                       preB.split(separator: ".", omittingEmptySubsequences: false)) < 0
    }
}

/// A release that was downloaded, verified and unpacked, and has not run. It waits for the
/// person's consent.
struct PluginStagedRelease: Identifiable, Equatable, Sendable {
    enum KeyStatus: String, Sendable {
        /// No key is pinned for this plugin yet. Consent pins this one.
        case new
        /// The key is the one pinned at the first install.
        case pinned
    }

    /// Why the release waits for the person.
    enum Reason: Equatable, Sendable {
        /// The plugin is not installed: its publisher key is new and everything it asks for is new.
        case firstInstall
        /// Installed from elsewhere before, so no key is pinned yet.
        case newKey
        case newCapabilities(Int)
        /// The staged version comes before the installed one.
        case olderVersion
    }

    /// The plugin's ID.
    let id: String
    var version = ""
    var name: String
    var description = ""
    var source: PluginReleaseSource
    /// The staged package's digest. Consent names it, so consent applies only to what was shown.
    var digest = ""
    var stagedAt: Date? = nil
    /// Everything the release asks for.
    var capabilities: [PluginConsentItem] = []
    /// What the installed version was not consented for. Every capability on a first install.
    var newCapabilities: [PluginConsentItem] = []
    var keyStatus: KeyStatus = .new
    /// The version installed now. Empty when the plugin is not installed.
    var installedVersion = ""
    /// The service's own word that this release needs consent: a new key, a new capability or an
    /// older version. The app asks either way; it never installs without the person's press.
    var consentRequired = true

    var isInstalled: Bool { !installedVersion.isEmpty }
    /// The staged version comes before the installed one, by the service's ordering.
    var isOlder: Bool { isInstalled && PluginVersionOrder.isOlder(version, than: installedVersion) }
    var isSameVersion: Bool { isInstalled && version == installedVersion }

    func isNew(_ item: PluginConsentItem) -> Bool { newCapabilities.contains(item) }

    /// Every reason the release waits, in the order the sheet says them.
    var reasons: [Reason] {
        guard isInstalled else { return [.firstInstall] }
        var reasons: [Reason] = []
        if isOlder { reasons.append(.olderVersion) }
        if keyStatus == .new { reasons.append(.newKey) }
        if !newCapabilities.isEmpty { reasons.append(.newCapabilities(newCapabilities.count)) }
        return reasons
    }

    /// "Install", "Update" or "Go back to": what consent does to the installed plugin.
    var verb: String { !isInstalled ? "Install" : isOlder ? "Go back to" : isSameVersion ? "Reinstall" : "Update to" }

    /// The sheet's title: "Install Jira lookups 1.3.0".
    var title: String { "\(verb) \(shownName) \(shownVersion)" }
    /// The consent button: what happens, in the button's own words.
    var consentTitle: String {
        !isInstalled ? "Consent and install" : isOlder ? "Consent and go back" : isSameVersion ? "Consent and reinstall" : "Consent and update"
    }

    var shownName: String {
        let name = PluginReleaseText.line(self.name, limit: 60)
        return name.isEmpty ? id : name
    }
    var shownVersion: String { PluginReleaseText.line(version, limit: 40) }
    var shownDescription: String { PluginReleaseText.line(description, limit: 280) }

    /// The row's one line under the name: "acme/commander-jira · v1.3.0 · asks for 5, 2 new".
    var rowLine: String {
        var parts = [source.repository, source.tag].filter { !$0.isEmpty }
        parts.append(asksLine)
        return parts.joined(separator: " · ")
    }

    /// "asks for 5, 2 new", "asks for nothing".
    var asksLine: String {
        guard !capabilities.isEmpty else { return "asks for nothing" }
        let news = isInstalled && !newCapabilities.isEmpty ? ", \(newCapabilities.count) new" : ""
        return "asks for \(capabilities.count)\(news)"
    }

    /// The row's state word.
    var waiting: (title: String, tone: Tone, symbol: String) {
        isOlder ? ("Older version", .attention, "arrow.uturn.backward.circle.fill") : ("Waiting for you", .focus, "hand.raised.fill")
    }

    /// What VoiceOver says for the row.
    var spoken: String {
        "\(shownName), version \(shownVersion), from \(source.repository), \(asksLine), \(waiting.title.lowercased())"
    }

    /// What the sheet sends when the person consents: exactly the fingerprint and digest it shows.
    var consent: PluginConsent { PluginConsent(pluginID: id, keyFingerprint: source.keyFingerprint, digest: digest) }
}

/// The person's consent to one staged release. It carries the key fingerprint and the package
/// digest exactly as the sheet showed them; the service refuses it when either differs from what
/// is staged.
struct PluginConsent: Equatable, Sendable {
    let pluginID: String
    let keyFingerprint: String
    let digest: String
}

/// A GitHub release as the person names it: owner/repo, or owner/repo@tag. The rules are the
/// service's (`plugins.ParseReleaseRef`), checked here first so a typing mistake never reaches gh.
struct PluginReleaseRef: Equatable, Sendable {
    let repository: String
    /// Empty asks for the latest release.
    var tag = ""

    enum Problem: Error, Equatable {
        case empty, notARepository, badTag

        var sentence: String {
            switch self {
            case .empty: "Name a GitHub repository, such as acme/commander-jira."
            case .notARepository: "Use owner/repo, or owner/repo@tag for one release. A web address or a folder won’t work here."
            case .badTag: "A tag has letters, digits, “.”, “_”, “+” and “-”, and starts with a letter or digit."
            }
        }
    }

    static func parse(_ text: String) -> Result<PluginReleaseRef, Problem> {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return .failure(.empty) }
        let halves = text.split(separator: "@", maxSplits: 1, omittingEmptySubsequences: false)
        let names = halves[0].split(separator: "/", omittingEmptySubsequences: false)
        guard names.count == 2, isOwner(names[0]), isRepo(names[1]) else { return .failure(.notARepository) }
        guard halves.count == 2 else { return .success(PluginReleaseRef(repository: String(halves[0]))) }
        guard isTag(halves[1]) else { return .failure(.badTag) }
        return .success(PluginReleaseRef(repository: String(halves[0]), tag: String(halves[1])))
    }

    private static func isWord(_ character: Character) -> Bool { character.isASCII && (character.isLetter || character.isNumber) }

    /// ^[A-Za-z0-9][A-Za-z0-9-]{0,38}$
    private static func isOwner(_ text: Substring) -> Bool {
        guard let first = text.first, isWord(first), text.count <= 39 else { return false }
        return text.allSatisfy { isWord($0) || $0 == "-" }
    }

    /// ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$, and not a name ending in .git
    private static func isRepo(_ text: Substring) -> Bool {
        guard let first = text.first, isWord(first) || first == "_", text.count <= 100, !text.hasSuffix(".git") else { return false }
        return text.allSatisfy { isWord($0) || "_.-".contains($0) }
    }

    /// ^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$
    private static func isTag(_ text: Substring) -> Bool {
        guard let first = text.first, isWord(first), text.count <= 128 else { return false }
        return text.allSatisfy { isWord($0) || "._+-".contains($0) }
    }
}

// MARK: - Reading

enum PluginReleaseSnapshot {
    struct ItemWire: Decodable {
        let kind: String?
        let value: String?

        var item: PluginConsentItem? {
            guard let kind, !kind.isEmpty else { return nil }
            return PluginConsentItem(kind: kind, value: value ?? "")
        }
    }

    struct SourceWire: Decodable {
        struct Key: Decodable {
            let fingerprint: String?
        }
        let repository, tag, asset, asset_sha256: String?
        let publisher_key: Key?

        var source: PluginReleaseSource? {
            guard let repository, !repository.isEmpty else { return nil }
            return PluginReleaseSource(repository: repository, tag: tag ?? "", asset: asset ?? "", assetSHA256: asset_sha256 ?? "",
                                       keyFingerprint: publisher_key?.fingerprint ?? "")
        }
    }

    private struct StagedWire: Decodable {
        let id, version, name, description, digest, staged_at, key_status, installed_version: String?
        let source: SourceWire?
        let capabilities, new_capabilities: [ItemWire]?
        let consent_required: Bool?

        /// A staged release the sheet can't show whole is not shown at all: without its ID, its
        /// source, its key fingerprint or its digest there is nothing to consent to.
        var value: PluginStagedRelease? {
            guard let id, !id.isEmpty, let source = source?.source, !source.keyFingerprint.isEmpty,
                  let digest, !digest.isEmpty else { return nil }
            var staged = PluginStagedRelease(id: id, name: name ?? "", source: source)
            staged.version = version ?? ""
            staged.description = description ?? ""
            staged.digest = digest
            staged.stagedAt = HarnessSnapshot.date(staged_at)
            staged.capabilities = (capabilities ?? []).compactMap(\.item)
            staged.newCapabilities = (new_capabilities ?? []).compactMap(\.item)
            // A status this build doesn't know is read as a new key: the careful reading.
            staged.keyStatus = key_status.flatMap(PluginStagedRelease.KeyStatus.init(rawValue:)) ?? .new
            staged.installedVersion = installed_version ?? ""
            staged.consentRequired = consent_required ?? true
            return staged
        }
    }

    private struct ListWire: Decodable {
        let staged: [StagedWire]?
    }

    /// Reads what `POST /v1/plugins/releases` answers.
    static func decodeStaged(_ data: Data) throws -> PluginStagedRelease {
        guard let staged = try JSONDecoder().decode(StagedWire.self, from: data).value else {
            throw ServiceError.rejected("The service staged a release without its ID, publisher key or digest.")
        }
        return staged
    }

    /// Reads `GET /v1/plugins/staged` and what discard answers, by name.
    static func decodeList(_ data: Data) throws -> [PluginStagedRelease] {
        var seen = Set<String>()
        return (try JSONDecoder().decode(ListWire.self, from: data).staged ?? []).compactMap(\.value)
            .filter { seen.insert($0.id).inserted }
            .sorted { $0.shownName.localizedCaseInsensitiveCompare($1.shownName) == .orderedAscending }
    }

    /// The body of a stage: the repository, and the tag only when one was named.
    static func stageBody(_ ref: PluginReleaseRef) -> Data {
        var body: [String: AGUIValue] = ["repository": .string(ref.repository)]
        if !ref.tag.isEmpty { body["tag"] = .string(ref.tag) }
        return Data(AGUIValue.object(body).compactText.utf8)
    }

    /// The body of a consent: the two values the sheet showed, and nothing else.
    static func consentBody(_ consent: PluginConsent) -> Data {
        Data(AGUIValue.object(["key_fingerprint": .string(consent.keyFingerprint), "digest": .string(consent.digest)]).compactText.utf8)
    }
}

// MARK: - Feature model

/// The service's release routes, as the feed calls them. `staged` throws a `ServiceStatusError`
/// with status 404 or 405 from a service that has no such routes.
struct PluginReleaseAPI: Sendable {
    var staged: @Sendable () async throws -> [PluginStagedRelease]
    var stage: @Sendable (_ ref: PluginReleaseRef) async throws -> PluginStagedRelease
    var consent: @Sendable (_ consent: PluginConsent) async throws -> PluginInventory
    var discard: @Sendable (_ pluginID: String) async throws -> [PluginStagedRelease]
    var rollback: @Sendable (_ pluginID: String) async throws -> PluginInventory
    /// The notice bus and the update checks (PluginUpdates.swift). Nil where nothing reports them.
    var updates: PluginUpdateAPI? = nil
}

/// Installing from a GitHub release: what is staged, the consent sheet, and rollback. The
/// service has no stream for it, so the staged list is read when the plugin list is, and it is
/// replaced by what each call answers.
@Observable @MainActor
final class PluginReleaseFeed {
    enum Support: Equatable {
        /// Not asked yet. Nothing of the feature is shown.
        case unknown
        case available
        /// The service has no release routes (404). The feature is hidden.
        case unsupported
    }

    private(set) var support: Support = .unknown
    private(set) var staged: [PluginStagedRelease] = []
    /// What the person typed into the install field.
    var source = ""
    /// Why the typed source can't be staged, or why the service refused it.
    private(set) var sourceProblem: String?
    private(set) var isStaging = false
    /// The plugin whose staged release the consent sheet shows.
    private(set) var reviewing: String?
    /// A consent or discard in flight, by plugin ID.
    private(set) var busy = Set<String>()
    /// Why the last consent for a plugin didn't go through. Shown in the sheet.
    private(set) var consentFailure: String?
    /// Why the last discard or rollback for a plugin didn't go through, by plugin ID.
    private(set) var failures: [String: String] = [:]
    /// Rollbacks in flight, by plugin ID.
    private(set) var rollingBack = Set<String>()
    /// The last thing that went through, said once on the page: "Installed Jira lookups 1.3.0."
    private(set) var notice: String?

    @ObservationIgnored private let api: PluginReleaseAPI?
    /// Takes the plugin list a consent or a rollback answered with.
    @ObservationIgnored private let adopt: @MainActor (PluginInventory) -> Void
    /// A fixture's own way to turn a staged release into an installed plugin.
    @ObservationIgnored private var fixtureInstall: (@MainActor (PluginStagedRelease) -> Void)?
    /// The notices about plugin releases and the update checks (PluginUpdates.swift).
    @ObservationIgnored let updates: PluginUpdateFeed
    /// The plugin index the Browse page reads (PluginIndex.swift).
    @ObservationIgnored let browse: PluginBrowseFeed
    /// The plugins each workspace recommends (PluginRecommendations.swift).
    @ObservationIgnored let recommendations = PluginRecommendationFeed()

    init(api: PluginReleaseAPI, browse: PluginBrowseFeed? = nil, adopt: @escaping @MainActor (PluginInventory) -> Void) {
        self.api = api
        self.adopt = adopt
        updates = api.updates.map { PluginUpdateFeed(api: $0) } ?? PluginUpdateFeed(fixture: [], link: .unsupported)
        self.browse = browse ?? PluginBrowseFeed()
        connect()
    }

    /// A fixed list for previews and fixtures. It never calls a service; consent and discard
    /// change its own list.
    init(fixture staged: [PluginStagedRelease], support: Support = .available, reviewing: String? = nil, source: String = "",
         updates: PluginUpdateFeed? = nil, browse: PluginBrowseFeed? = nil,
         install: (@MainActor (PluginStagedRelease) -> Void)? = nil) {
        api = nil
        adopt = { _ in }
        self.staged = staged
        self.support = support
        self.reviewing = reviewing
        self.source = source
        fixtureInstall = install
        self.updates = updates ?? PluginUpdateFeed(fixture: [], link: .unsupported)
        self.browse = browse ?? PluginBrowseFeed()
        connect()
    }

    /// A notice's verb and a Browse install both stage through this feed, so every release
    /// reaches the one consent sheet.
    private func connect() {
        let stage: PluginUpdateFeed.Stage = { [weak self] ref, accept in
            guard let self else { return "This window can’t stage a release." }
            return await self.stage(ref, accept: accept)
        }
        updates.stage = stage
        browse.stage = stage
        recommendations.stage = stage
        updates.review = { [weak self] id in
            guard let self else { return false }
            await self.read()
            self.open(id)
            return self.reviewing == id
        }
    }

    /// The staged release the sheet shows.
    var review: PluginStagedRelease? { reviewing.flatMap { id in staged.first { $0.id == id } } }

    /// The workspaces' recommendations as a workspace page reads them, with what is installed
    /// and staged (PluginRecommendations.swift).
    func recommendationsContext(plugins: PluginFeed) -> PluginRecommendationsContext {
        PluginRecommendationsContext(feed: recommendations, releases: self, plugins: plugins.plugins)
    }

    // MARK: Reading

    /// Reads what is staged. A service without the routes answers 404 or 405: the feature is then
    /// hidden until a later read finds the routes. Any other failure keeps what was read.
    func read() async {
        guard let api else { return }
        do {
            place(try await api.staged())
            support = .available
        } catch let error as ServiceStatusError where error.status == 404 || error.status == 405 {
            support = .unsupported
            staged = []
            reviewing = nil
        } catch {
            // The service didn't answer. The plugin list says so; nothing here changes.
        }
    }

    private func place(_ list: [PluginStagedRelease]) {
        staged = list
        let known = Set(list.map(\.id))
        failures = failures.filter { known.contains($0.key) || rollingBack.contains($0.key) }
        // A release that is no longer staged has nothing to consent to: the sheet closes.
        if let reviewing, !known.contains(reviewing) { self.reviewing = nil }
    }

    // MARK: Staging

    func editSource(_ text: String) {
        source = text
        sourceProblem = nil
    }

    /// Downloads and verifies the named release, then opens it for review. Nothing from the
    /// plugin runs, and nothing is installed.
    func stage() async {
        guard !isStaging else { return }
        notice = nil
        let ref: PluginReleaseRef
        switch PluginReleaseRef.parse(source) {
        case .success(let parsed): ref = parsed
        case .failure(let problem):
            sourceProblem = problem.sentence
            return
        }
        sourceProblem = nil
        guard let api else { return }
        isStaging = true
        defer { isStaging = false }
        do {
            let release = try await api.stage(ref)
            place(staged.filter { $0.id != release.id } + [release])
            staged.sort { $0.shownName.localizedCaseInsensitiveCompare($1.shownName) == .orderedAscending }
            source = ""
            consentFailure = nil
            reviewing = release.id
        } catch {
            sourceProblem = HarnessFeed.sentence("The release wasn’t staged.", error)
        }
    }

    /// Stages a release for a caller that checks it before anyone is asked: a notice's verb or a
    /// Browse install. When `accept` gives a reason, the staged files are discarded and the sheet
    /// stays shut. It returns why the sheet didn't open, or nil when it did.
    func stage(_ ref: PluginReleaseRef, accept: (PluginStagedRelease) -> String?) async -> String? {
        guard let api else {
            // A fixture stages nothing. It opens what it already holds for that repository.
            guard let held = staged.first(where: { $0.source.repository.lowercased() == ref.repository.lowercased() }) else {
                return "The sample service holds no release for \(ref.repository)."
            }
            if let refusal = accept(held) { return refusal }
            open(held.id)
            return nil
        }
        guard !isStaging else { return "Another release is being staged. Try again when it is done." }
        isStaging = true
        defer { isStaging = false }
        let release: PluginStagedRelease
        do {
            release = try await api.stage(ref)
        } catch {
            return HarnessFeed.sentence("The release wasn’t staged.", error)
        }
        if let refusal = accept(release) {
            // Not the release that was asked for: it must not wait for a consent.
            do {
                place(try await api.discard(release.id))
            } catch let error as ServiceStatusError where error.status == 404 {
                place(staged.filter { $0.id != release.id })
            } catch {
                place(staged.filter { $0.id != release.id } + [release])
                return "\(refusal) The staged files couldn’t be deleted: discard \(release.shownName) on Installed."
            }
            return refusal
        }
        place(staged.filter { $0.id != release.id } + [release])
        staged.sort { $0.shownName.localizedCaseInsensitiveCompare($1.shownName) == .orderedAscending }
        consentFailure = nil
        notice = nil
        reviewing = release.id
        return nil
    }

    // MARK: Consent

    func open(_ pluginID: String) {
        guard staged.contains(where: { $0.id == pluginID }) else { return }
        consentFailure = nil
        reviewing = pluginID
    }

    /// Puts the sheet away. The release stays staged.
    func close() {
        guard let reviewing, !busy.contains(reviewing) else { return }
        self.reviewing = nil
        consentFailure = nil
    }

    /// Sends the person's consent to the release on screen. It carries the fingerprint and digest
    /// of the value the sheet drew, never ones read again in between, so the service installs
    /// only what was shown. A release that changed since is refused by the service.
    func consent(to shown: PluginStagedRelease) async {
        let consent = shown.consent
        guard reviewing == shown.id, !busy.contains(shown.id) else { return }
        guard let api else {
            fixtureInstall?(shown)
            staged.removeAll { $0.id == shown.id }
            reviewing = nil
            notice = Self.installedNotice(shown)
            return
        }
        busy.insert(shown.id)
        consentFailure = nil
        defer { busy.remove(shown.id) }
        do {
            adopt(try await api.consent(consent))
            staged.removeAll { $0.id == shown.id }
            failures[shown.id] = nil
            if reviewing == shown.id { reviewing = nil }
            notice = Self.installedNotice(shown)
        } catch {
            consentFailure = HarnessFeed.sentence("The service refused the consent, and nothing was installed.", error)
            // What is staged may have changed. The sheet then shows the new release, or closes.
            if let list = try? await api.staged() { place(list) }
        }
    }

    static func installedNotice(_ release: PluginStagedRelease) -> String {
        let done = !release.isInstalled ? "Installed" : release.isOlder ? "Went back to" : release.isSameVersion ? "Reinstalled" : "Updated to"
        return "\(done) \(release.shownName) \(release.shownVersion). Its publisher key is pinned."
    }

    /// Deletes a staged release. Nothing was installed from it.
    func discard(_ pluginID: String) async {
        guard !busy.contains(pluginID) else { return }
        guard let api else {
            staged.removeAll { $0.id == pluginID }
            if reviewing == pluginID { reviewing = nil }
            return
        }
        busy.insert(pluginID)
        failures[pluginID] = nil
        defer { busy.remove(pluginID) }
        do {
            let list = try await api.discard(pluginID)
            if reviewing == pluginID { reviewing = nil }
            place(list)
        } catch let error as ServiceStatusError where error.status == 404 {
            // It was already gone.
            if reviewing == pluginID { reviewing = nil }
            place(staged.filter { $0.id != pluginID })
        } catch {
            let sentence = HarnessFeed.sentence("Couldn’t discard the staged release.", error)
            if reviewing == pluginID { consentFailure = sentence } else { failures[pluginID] = sentence }
        }
    }

    // MARK: Rollback

    /// Makes the kept previous version current. The service keeps the replaced one, so a second
    /// rollback undoes the first.
    func rollback(_ pluginID: String) async {
        guard let api, !rollingBack.contains(pluginID) else { return }
        rollingBack.insert(pluginID)
        failures[pluginID] = nil
        notice = nil
        defer { rollingBack.remove(pluginID) }
        do {
            adopt(try await api.rollback(pluginID))
        } catch let error as ServiceStatusError where error.status == 409 {
            failures[pluginID] = "No previous version is kept for this plugin, so there is nothing to go back to."
        } catch {
            failures[pluginID] = HarnessFeed.sentence("Couldn’t go back to the previous version.", error)
        }
    }

    func dismissNotice() { notice = nil }
}

// MARK: - For the page

/// What the Plugins page can ask of the release feed.
struct PluginReleaseActions {
    var editSource: @MainActor (String) -> Void = { _ in }
    var stage: @MainActor () -> Void = {}
    var open: @MainActor (_ pluginID: String) -> Void = { _ in }
    var close: @MainActor () -> Void = {}
    /// Consent to exactly the release passed in: the one the sheet drew.
    var consent: @MainActor (PluginStagedRelease) -> Void = { _ in }
    var discard: @MainActor (_ pluginID: String) -> Void = { _ in }
    var rollback: @MainActor (_ pluginID: String) -> Void = { _ in }
    var dismissNotice: @MainActor () -> Void = {}
}

/// The release feed's state as the page shows it, and its intents.
struct PluginReleasesContext {
    /// The service has the release routes. False hides the install field, the staged list and
    /// rollback.
    var isAvailable = false
    var staged: [PluginStagedRelease] = []
    var source = ""
    var sourceProblem: String? = nil
    var isStaging = false
    /// The staged release in the consent sheet.
    var review: PluginStagedRelease? = nil
    var busy = Set<String>()
    var consentFailure: String? = nil
    var failures: [String: String] = [:]
    var rollingBack = Set<String>()
    var notice: String? = nil
    /// The notices about plugin releases and the update checks: the Updates page.
    var updates = PluginUpdatesContext()
    /// The plugin index: the Browse page.
    var browse = PluginBrowseContext()
    var actions = PluginReleaseActions()

    init() {}

    /// Reads the feed. Every property read here is observed by the view that calls it.
    @MainActor init(feed: PluginReleaseFeed) {
        isAvailable = feed.support == .available
        staged = feed.staged
        source = feed.source
        sourceProblem = feed.sourceProblem
        isStaging = feed.isStaging
        review = feed.review
        busy = feed.busy
        consentFailure = feed.consentFailure
        failures = feed.failures
        rollingBack = feed.rollingBack
        notice = feed.notice
        updates = PluginUpdatesContext(feed: feed.updates)
        browse = PluginBrowseContext(feed: feed.browse)
        actions = PluginReleaseActions(
            editSource: { feed.editSource($0) },
            stage: { Task { await feed.stage() } },
            open: { feed.open($0) },
            close: { feed.close() },
            consent: { release in Task { await feed.consent(to: release) } },
            discard: { id in Task { await feed.discard(id) } },
            rollback: { id in Task { await feed.rollback(id) } },
            dismissNotice: { feed.dismissNotice() })
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. Staged releases behind the design preview and the headless pictures. Every
/// repository, key and digest is made up.
enum PluginReleaseFixture {
    static let jiraKey = "sha256:3b7e9c0d51a84f26e0c97d1b4a5f6382c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7f6"
    static let plantKey = "sha256:a41f6c2e9d0b7385f1e2d3c4b5a69788796a5b4c3d2e1f00112233445566778a"

    /// An update to the installed Jira plugin that asks for two things the installed version
    /// did not: a new variable and a new host. Its key is the pinned one.
    static var jiraUpdate: PluginStagedRelease {
        var release = PluginStagedRelease(id: "acme.jira", name: "Jira lookups",
                                          source: PluginReleaseSource(repository: "acme/commander-jira", tag: "v1.3.0",
                                                                      asset: "acme-jira-1.3.0-darwin-arm64.tar.gz",
                                                                      assetSHA256: "5d0e6a7714bb02f3c4a9e1d55f0b6c2a8e73d9146a0c5b219f2c41d07a3be8c1",
                                                                      keyFingerprint: jiraKey))
        release.version = "1.3.0"
        release.description = "Look up Jira issues by key or search, and list a board’s sprints."
        release.digest = "sha256:7d19c3a2f4e85b60a1c2d3e4f5061728394a5b6c7d8e9f00a1b2c3d4e5f60718"
        release.stagedAt = PluginFixture.now.addingTimeInterval(-240)
        release.capabilities = [
            PluginConsentItem(kind: "env", value: "JIRA_SITE"),
            PluginConsentItem(kind: "env", value: "JIRA_TOKEN"),
            PluginConsentItem(kind: "network", value: "*.atlassian.net"),
            PluginConsentItem(kind: "network", value: "api.atlassian.com"),
            PluginConsentItem(kind: "process"),
            PluginConsentItem(kind: "ui", value: "page")
        ]
        release.newCapabilities = [PluginConsentItem(kind: "env", value: "JIRA_SITE"), PluginConsentItem(kind: "network", value: "api.atlassian.com")]
        release.keyStatus = .pinned
        release.installedVersion = "1.2.0"
        return release
    }

    /// A first install: nothing is pinned, and everything it asks for is new.
    static var plantFirstInstall: PluginStagedRelease {
        var release = PluginStagedRelease(id: "acme.plant", name: "Plant Monitor",
                                          source: PluginReleaseSource(repository: "acme-robotics/commander-plant", tag: "v0.4.0",
                                                                      asset: "acme-plant-0.4.0.tar.gz",
                                                                      assetSHA256: "0c5b219f2c41d07a3be8c15d0e6a7714bb02f3c4a9e1d55f0b6c2a8e73d9146a",
                                                                      keyFingerprint: plantKey))
        release.version = "0.4.0"
        release.description = "Line status from the plant floor, and an agent that reads it."
        release.digest = "sha256:1f2e3d4c5b6a79880716253443526170f9e8d7c6b5a4938271605f4e3d2c1b0a"
        release.stagedAt = PluginFixture.now.addingTimeInterval(-3600)
        release.capabilities = [
            PluginConsentItem(kind: "events", value: "run.*"),
            PluginConsentItem(kind: "network", value: "plant.example.com"),
            PluginConsentItem(kind: "process"),
            PluginConsentItem(kind: "ui", value: "page"),
            PluginConsentItem(kind: "ui", value: "panel")
        ]
        release.newCapabilities = release.capabilities
        release.keyStatus = .new
        return release
    }

    /// The Jira plugin's older release, staged over a newer installed one: the key is pinned and
    /// nothing is new, and it still waits because the version goes backwards.
    static var jiraOlder: PluginStagedRelease {
        var release = jiraUpdate
        release.version = "1.1.0"
        release.source.tag = "v1.1.0"
        release.source.asset = "acme-jira-1.1.0-darwin-arm64.tar.gz"
        release.capabilities = release.capabilities.filter { !release.newCapabilities.contains($0) }
        release.newCapabilities = []
        return release
    }

    static var staged: [PluginStagedRelease] { [jiraUpdate, plantFirstInstall] }

    @MainActor static func feed(reviewing: String? = nil) -> PluginReleaseFeed {
        PluginReleaseFeed(fixture: staged, reviewing: reviewing)
    }

    /// The sample notices, update checks and index, with the one release the notices say is
    /// staged: the Browse and Updates pages.
    @MainActor static func catalogFeed() -> PluginReleaseFeed {
        PluginReleaseFeed(fixture: [plantFirstInstall], updates: PluginUpdateFixture.feed(), browse: PluginIndexFixture.feed())
    }
}

// MARK: - The plugin release routes of the service client. Owner socket only.

extension ServiceClient {
    /// The releases staged for consent. A service without the route refuses with its HTTP status
    /// (`ServiceStatusError`), which the release feed reads as "no such feature".
    nonisolated func stagedPluginReleases() async throws -> [PluginStagedRelease] {
        try PluginReleaseSnapshot.decodeList(try await pluginCall(ServiceRoutes.getPluginsStaged, timeout: 10, reportsStatus: true))
    }

    /// Downloads, verifies and stages a GitHub release through the service's gh. Nothing from the
    /// plugin runs. The download can take a while, so the call waits up to five minutes.
    nonisolated func stagePluginRelease(_ ref: PluginReleaseRef) async throws -> PluginStagedRelease {
        try PluginReleaseSnapshot.decodeStaged(try await pluginCall(ServiceRoutes.postPluginsReleases,
                                                                    body: PluginReleaseSnapshot.stageBody(ref), timeout: 300))
    }

    /// Records the person's consent and installs the staged release. The body carries the key
    /// fingerprint and digest the sheet showed. The install starts the plugin once to read its
    /// tools, so the call waits a little longer.
    nonisolated func consentPluginRelease(_ consent: PluginConsent) async throws -> PluginInventory {
        try PluginSnapshot.decode(try await pluginCall(ServiceRoutes.postPluginsStagedIDConsent(id: consent.pluginID),
                                                       body: PluginReleaseSnapshot.consentBody(consent), timeout: 60))
    }

    nonisolated func discardPluginRelease(_ id: String) async throws -> [PluginStagedRelease] {
        try PluginReleaseSnapshot.decodeList(try await pluginCall(ServiceRoutes.postPluginsStagedIDDiscard(id: id), timeout: 10,
                                                                  reportsStatus: true))
    }

    /// Returns a plugin to its kept previous version. 409 says none is kept.
    nonisolated func rollbackPlugin(_ id: String) async throws -> PluginInventory {
        try PluginSnapshot.decode(try await pluginCall(ServiceRoutes.postPluginsIDRollback(id: id), timeout: 30, reportsStatus: true))
    }
}
