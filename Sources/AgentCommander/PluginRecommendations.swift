import Foundation
import Observation
import SwiftUI

// Workspace plugin recommendations: the prompt a member sees (plugin platform, item 7.4; DESIGN.md
// "Workspace plugin recommendations"). PROVISIONAL: this mockup waits for approval.
//
// A workspace's owner lists plugins for the workspace (item 7.3). A member's Mac reads that list
// through the tray verb `workspace-plugins`. The list is data only: reading it stages nothing,
// installs nothing and consents to nothing. A recommended plugin reaches this Mac only through
// the person's own press on Stage release and then the same consent sheet every release goes
// through.
//
//   Reading        PluginRecommendationSnapshot   reads `{"workspace", "plugins": [...]}` into index entries
//   Feature model  PluginRecommendationFeed       each workspace's list, and staging one entry
//   For the page   PluginRecommendationsContext   the lists as values, with what is installed and staged
//   Organism       PluginRecommendationBand       a workspace's recommended plugins, one PluginIndexRow each
//
// The rules:
//   1. Reading a list changes nothing on this Mac. No entry is staged or installed by itself.
//   2. Stage release goes through the release feed's one route, and the staged release must be
//      the entry's own: its plugin ID, its repository and, when the entry names one, its
//      publisher key. Any other release is discarded and the sheet stays shut.
//   3. An entry is read by the plugin index's own checks. One that fails them is left out.
//   4. A relay that keeps no recommendations hides the band. So does a service that can't stage.

// MARK: - Reading

enum PluginRecommendationSnapshot {
    /// The most entries a workspace's list holds.
    static let limit = 32
    /// What the device agent answers for a relay that predates recommendations.
    static let unsupported = "this relay does not keep workspace plugin recommendations; it needs an upgrade"

    /// Reads the list in the owner's order. An entry that is not a valid index entry, or repeats
    /// an ID or a repository, is left out.
    static func entries(_ value: MultiplayerJSON) -> [PluginIndexEntry] {
        var ids = Set<String>(), repositories = Set<String>()
        var entries: [PluginIndexEntry] = []
        for item in value["plugins"]?.items ?? [] where entries.count < limit {
            guard let id = item["id"]?.text, PluginIndex.isDottedID(id),
                  let repository = item["repository"]?.text, PluginIndex.isRepository(repository),
                  let name = item["name"]?.text, name.count <= 128, name.contains(where: { !$0.isWhitespace }) else { continue }
            var entry = PluginIndexEntry(id: id, repository: repository, name: name)
            if let description = item["description"]?.text, description.count <= 1024 { entry.description = description }
            if let fingerprint = item["publisher_key_fingerprint"]?.text {
                // A fingerprint that is not one can't be checked, so the entry is not offered.
                guard PluginIndex.isFingerprint(fingerprint) else { continue }
                entry.keyFingerprint = fingerprint
            }
            guard ids.insert(id).inserted, repositories.insert(repository.lowercased()).inserted else { continue }
            entries.append(entry)
        }
        return entries
    }

    /// True for the device agent's answer about a relay without recommendations.
    static func isUnsupported(_ error: any Error) -> Bool {
        guard case .rejected(let message)? = error as? MultiplayerFailure else { return false }
        return message.localizedCaseInsensitiveContains("does not keep workspace plugin recommendations")
    }
}

extension MultiplayerClient {
    /// A workspace's recommended plugins. Read only.
    func workspacePlugins(_ workspace: String) async throws -> [PluginIndexEntry] {
        PluginRecommendationSnapshot.entries(try await fetch(.workspacePlugins, ["workspace": .string(workspace)], as: MultiplayerJSON.self))
    }
}

// MARK: - Feature model

/// Each workspace's recommended plugins, as this Mac last read them.
@Observable @MainActor
final class PluginRecommendationFeed {
    enum List: Equatable {
        case reading
        case loaded([PluginIndexEntry])
        /// The relay keeps no recommendations. The band is hidden.
        case unsupported
        case failed(String)
    }

    typealias Read = @Sendable (_ server: String, _ workspace: String) async throws -> [PluginIndexEntry]

    /// By `server/workspace`.
    private(set) var lists: [String: List] = [:]
    /// The entry whose release is being staged, as `key|plugin`.
    private(set) var staging: String?
    /// Why an entry's Stage release didn't open the sheet, by `key|plugin`.
    private(set) var failures: [String: String] = [:]

    @ObservationIgnored var stage: PluginUpdateFeed.Stage = { _, _ in "This window can’t stage a release." }
    @ObservationIgnored private var reads: [String: Int] = [:]

    init() {}

    /// Fixed lists for previews and fixtures.
    init(fixture lists: [String: List]) { self.lists = lists }

    nonisolated static func key(server: String, workspace: String) -> String { "\(server)/\(workspace)" }
    nonisolated static func entryKey(_ key: String, _ plugin: String) -> String { "\(key)|\(plugin)" }

    /// Reads one workspace's list. It only reads: nothing is staged or installed.
    func read(server: String, workspace: String, through read: Read) async {
        let key = Self.key(server: server, workspace: workspace)
        let count = (reads[key] ?? 0) + 1
        reads[key] = count
        if lists[key] == nil { lists[key] = .reading }
        do {
            let entries = try await read(server, workspace)
            guard reads[key] == count else { return }
            lists[key] = .loaded(entries)
        } catch {
            guard reads[key] == count else { return }
            if PluginRecommendationSnapshot.isUnsupported(error) {
                lists[key] = .unsupported
            } else if case .loaded = lists[key] {
                // The last list stays; a later read replaces it.
            } else {
                lists[key] = .failed(((error as? MultiplayerFailure)?.message) ?? "The list wasn’t read.")
            }
        }
    }

    /// Stages the entry's newest release and opens the consent sheet. Only the person's press
    /// calls this, and only for an entry the list holds.
    func install(_ entry: PluginIndexEntry, in key: String) async {
        guard staging == nil, case .loaded(let entries)? = lists[key], entries.contains(entry) else { return }
        let id = Self.entryKey(key, entry.id)
        staging = id
        failures[id] = nil
        defer { staging = nil }
        failures[id] = await stage(entry.release) { staged in
            entry.refusal(of: staged).map {
                $0.replacingOccurrences(of: "The index lists", with: "The workspace recommends")
                    .replacingOccurrences(of: "The index expects", with: "The workspace expects")
                    + " Agent Commander discarded the release, and nothing was installed."
            }
        }
    }
}

// MARK: - For the page

/// The recommendations as a workspace page reads them.
struct PluginRecommendationsContext {
    var lists: [String: PluginRecommendationFeed.List] = [:]
    var staging: String? = nil
    var failures: [String: String] = [:]
    /// The installed plugins, by ID.
    var installed: [String: Plugin] = [:]
    /// The plugins with a release that waits for consent.
    var staged = Set<String>()
    /// The service can stage a release. False hides the band: a list nobody can act on is noise.
    var canStage = false
    var isStagingElsewhere = false
    /// Reads a workspace's list with the network helper.
    var read: @MainActor (_ client: MultiplayerClient?, _ server: String, _ workspace: String) async -> Void = { _, _, _ in }
    var install: @MainActor (_ entry: PluginIndexEntry, _ key: String) -> Void = { _, _ in }
    var review: @MainActor (_ plugin: String) -> Void = { _ in }

    init() {}

    /// Reads the feeds. Every property read here is observed by the view that calls it.
    @MainActor init(feed: PluginRecommendationFeed, releases: PluginReleaseFeed, plugins: [Plugin]) {
        lists = feed.lists
        staging = feed.staging
        failures = feed.failures
        installed = Dictionary(plugins.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        staged = Set(releases.staged.map(\.id))
        canStage = releases.support == .available
        isStagingElsewhere = releases.isStaging
        read = { client, server, workspace in
            guard let client else { return }
            await feed.read(server: server, workspace: workspace) { server, workspace in
                try await client.scoped(to: server).workspacePlugins(workspace)
            }
        }
        install = { entry, key in Task { await feed.install(entry, in: key) } }
        review = { releases.open($0) }
    }

    /// A workspace's entries, when there is something to show.
    func entries(_ key: String) -> [PluginIndexEntry] {
        guard canStage, case .loaded(let entries)? = lists[key] else { return [] }
        return entries
    }

    /// The entries the person has neither installed nor staged.
    func missing(_ key: String) -> [PluginIndexEntry] {
        entries(key).filter { installed[$0.id] == nil }
    }

    /// "The workspace’s owner recommends 3 plugins. 2 are not installed on this Mac."
    static func summary(count: Int, missing: Int) -> String {
        let plugins = count == 1 ? "1 plugin" : "\(count) plugins"
        let rest = missing == 0 ? (count == 1 ? "It is installed on this Mac." : "All are installed on this Mac.")
                                : missing == 1 ? "1 is not installed on this Mac." : "\(missing) are not installed on this Mac."
        return "The workspace’s owner recommends \(plugins). \(rest)"
    }

    /// What the band says under its heading, always: what a press does and what it never does.
    static let rule = "Nothing is installed for you. Stage release downloads and checks a plugin’s newest release; then you see everything it asks for and decide."
}

// MARK: - Organism

/// A workspace's recommended plugins: what the owner recommends and what this Mac has, then one
/// row per plugin, each the Browse page's own row. Stage release is the only way on, and it leads
/// to the consent sheet.
struct PluginRecommendationBand: View {
    /// `server/workspace`.
    let key: String
    let context: PluginRecommendationsContext
    @Environment(\.theme) private var theme

    var body: some View {
        let entries = context.entries(key)
        if !entries.isEmpty {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Recommended plugins", count: "\(entries.count)",
                                 note: PluginRecommendationsContext.summary(count: entries.count, missing: context.missing(key).count))
                Text(PluginRecommendationsContext.rule).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(entries.enumerated()), id: \.element.id) { index, entry in
                        if index > 0 { ThemeRule() }
                        let id = PluginRecommendationFeed.entryKey(key, entry.id)
                        PluginIndexRow(entry: entry, installed: context.installed[entry.id], isStaged: context.staged.contains(entry.id),
                                       isBusy: context.staging == id,
                                       isEnabled: context.staging == nil && !context.isStagingElsewhere,
                                       failure: context.failures[id],
                                       install: { context.install(entry, key) },
                                       review: { context.review(entry.id) })
                    }
                }
                .themePanel()
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("plugin-recommendations")
        }
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. A workspace's recommendations behind the headless pictures.
enum PluginRecommendationFixture {
    static let key = PluginRecommendationFeed.key(server: "relay-1", workspace: "ws-relay")

    static var entries: [PluginIndexEntry] {
        var jira = PluginIndexEntry(id: "acme.jira", repository: "acme/commander-jira", name: "Jira lookups")
        jira.description = "Look up Jira issues by key or search."
        jira.keyFingerprint = PluginReleaseFixture.jiraKey
        var plant = PluginIndexEntry(id: "acme.plant", repository: "acme-robotics/commander-plant", name: "Plant Monitor")
        plant.description = "Line status and alarms from the plant’s broker, as a page."
        var lint = PluginIndexEntry(id: "acme.lint", repository: "acme/commander-lint", name: "Lint gate")
        lint.description = "Checks a commit’s changed files before it is made."
        return [jira, plant, lint]
    }

    /// The band's values: Jira is installed, Plant Monitor waits for consent, Lint gate is neither.
    @MainActor static var context: PluginRecommendationsContext {
        var context = PluginRecommendationsContext()
        context.lists = [key: .loaded(entries)]
        context.installed = ["acme.jira": PluginFixture.releasePlugins[1]]
        context.staged = ["acme.plant"]
        context.canStage = true
        return context
    }
}
