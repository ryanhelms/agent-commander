import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Installing a plugin from a GitHub release: reading a staged release, what the consent sheet
// says and sends, the release feed's calls, and rollback. `PLUGIN_RENDER_DIR` also draws the
// install panel and the consent sheet:
//
//     PLUGIN_RENDER_DIR=/tmp/plugins swift test --filter PluginRelease

@MainActor @Suite struct PluginReleaseTests {
    static let staged = """
    {"id":"acme.jira","version":"1.3.0","name":"Jira lookups","description":"Look up Jira issues.",
     "source":{"repository":"acme/commander-jira","tag":"v1.3.0","asset":"acme-jira-1.3.0-darwin-arm64.tar.gz",
               "asset_sha256":"5d0e6a7714bb02f3c4a9e1d55f0b6c2a8e73d9146a0c5b219f2c41d07a3be8c1","statement_sha256":"00",
               "publisher_key":{"fingerprint":"sha256:3b7e9c0d51a84f26e0c97d1b4a5f6382c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7f6","pem":"-----BEGIN PUBLIC KEY-----"}},
     "digest":"sha256:7d19c3a2f4e85b60a1c2d3e4f5061728394a5b6c7d8e9f00a1b2c3d4e5f60718","staged_at":"2026-11-27T19:56:00Z",
     "capabilities":[{"kind":"env","value":"JIRA_SITE"},{"kind":"env","value":"JIRA_TOKEN"},{"kind":"network","value":"*.atlassian.net"},
                     {"kind":"process"},{"kind":"ui","value":"page"},{"kind":"files","value":"~/Documents"},{"value":"no kind"}],
     "new_capabilities":[{"kind":"env","value":"JIRA_SITE"}],
     "key_status":"pinned","installed_version":"1.2.0","consent_required":true}
    """

    /// A release feed over recorded calls, with what each route answers.
    final class Calls: @unchecked Sendable {
        private let lock = NSLock()
        private var log: [String] = []
        var all: [String] { lock.withLock { log } }
        func add(_ call: String) { lock.withLock { log.append(call) } }
    }

    static func feed(_ calls: Calls, staged: [PluginStagedRelease] = [], stageError: Error? = nil, consentError: Error? = nil,
                     stagedError: Error? = nil, rollbackError: Error? = nil,
                     adopt: @escaping @MainActor (PluginInventory) -> Void = { _ in }) -> PluginReleaseFeed {
        PluginReleaseFeed(api: PluginReleaseAPI(
            staged: {
                calls.add("staged")
                if let stagedError { throw stagedError }
                return staged
            },
            stage: { ref in
                calls.add("stage \(ref.repository) \(ref.tag)")
                if let stageError { throw stageError }
                return PluginReleaseFixture.plantFirstInstall
            },
            consent: { consent in
                calls.add("consent \(consent.pluginID) \(consent.keyFingerprint) \(consent.digest)")
                if let consentError { throw consentError }
                return PluginInventory(plugins: PluginFixture.releasePlugins)
            },
            discard: { id in
                calls.add("discard \(id)")
                return staged.filter { $0.id != id }
            },
            rollback: { id in
                calls.add("rollback \(id)")
                if let rollbackError { throw rollbackError }
                return PluginInventory(plugins: PluginFixture.plugins)
            }), adopt: adopt)
    }

    // MARK: Reading

    @Test func readsAStagedRelease() throws {
        let release = try PluginReleaseSnapshot.decodeStaged(Data(Self.staged.utf8))
        #expect(release.id == "acme.jira" && release.version == "1.3.0" && release.installedVersion == "1.2.0")
        #expect(release.source.address == "github.com/acme/commander-jira" && release.source.tag == "v1.3.0")
        #expect(release.source.keyFingerprint == "sha256:3b7e9c0d51a84f26e0c97d1b4a5f6382c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7f6")
        #expect(release.keyStatus == .pinned && release.consentRequired)
        // Every declared capability is kept, a kind this build doesn't know among them. Only an
        // entry without a kind is dropped.
        #expect(release.capabilities.map(\.kind) == ["env", "env", "network", "process", "ui", "files"])
        #expect(release.newCapabilities == [PluginConsentItem(kind: "env", value: "JIRA_SITE")])
        #expect(release.isNew(release.capabilities[0]) && !release.isNew(release.capabilities[1]))
        #expect(release.stagedAt != nil)
    }

    @Test func aStagedReleaseWithoutItsKeyOrDigestIsNotShown() throws {
        let noKey = #"{"staged":[{"id":"a.b","source":{"repository":"a/b","publisher_key":{"fingerprint":""}},"digest":"sha256:00"}]}"#
        let noDigest = #"{"staged":[{"id":"a.b","source":{"repository":"a/b","publisher_key":{"fingerprint":"sha256:aa"}}}]}"#
        #expect(try PluginReleaseSnapshot.decodeList(Data(noKey.utf8)).isEmpty)
        #expect(try PluginReleaseSnapshot.decodeList(Data(noDigest.utf8)).isEmpty)
        #expect(throws: (any Error).self) { try PluginReleaseSnapshot.decodeStaged(Data(#"{"id":"a.b"}"#.utf8)) }
        #expect(try PluginReleaseSnapshot.decodeList(Data(#"{"staged":null}"#.utf8)).isEmpty)
        let list = try PluginReleaseSnapshot.decodeList(Data("{\"staged\":[\(Self.staged),\(Self.staged)]}".utf8))
        #expect(list.map(\.id) == ["acme.jira"], "one release per plugin")
        // An unknown key status is read as a new key.
        let unknown = Self.staged.replacingOccurrences(of: #""key_status":"pinned""#, with: #""key_status":"rotated""#)
        #expect(try PluginReleaseSnapshot.decodeStaged(Data(unknown.utf8)).keyStatus == .new)
    }

    @Test func aPluginCarriesItsSourceConsentAndPreviousVersion() throws {
        let body = """
        {"plugins":[{"id":"acme.jira","version":"1.3.0","name":"Jira lookups","loaded":true,"state":"enabled",
          "source":{"repository":"acme/commander-jira","tag":"v1.3.0","asset":"a.tar.gz","asset_sha256":"00",
                    "publisher_key":{"fingerprint":"sha256:3b7e","pem":"x"}},
          "consented_capabilities":[{"kind":"process"},{"kind":"network","value":"*.atlassian.net"}],
          "previous_version":"1.2.0"},
         {"id":"example.hello","version":"0.3.1","loaded":true,"state":"enabled"}]}
        """
        let plugins = try PluginSnapshot.decode(Data(body.utf8)).plugins
        #expect(plugins[0].source?.repository == "acme/commander-jira" && plugins[0].source?.keyFingerprint == "sha256:3b7e")
        #expect(plugins[0].consented.map(\.kind) == ["process", "network"])
        #expect(plugins[0].canRollBack && plugins[0].previousVersion == "1.2.0")
        #expect(plugins[1].source == nil && plugins[1].consented.isEmpty && !plugins[1].canRollBack)
    }

    @Test func theBodiesCarryExactlyWhatWasShown() throws {
        let release = try PluginReleaseSnapshot.decodeStaged(Data(Self.staged.utf8))
        let consent = try AGUIValue(json: String(decoding: PluginReleaseSnapshot.consentBody(release.consent), as: UTF8.self))
        #expect(consent == ["key_fingerprint": .string(release.source.keyFingerprint), "digest": .string(release.digest)])
        #expect(release.consent.pluginID == "acme.jira")
        let latest = try AGUIValue(json: String(decoding: PluginReleaseSnapshot.stageBody(PluginReleaseRef(repository: "acme/commander-jira")), as: UTF8.self))
        #expect(latest == ["repository": "acme/commander-jira"], "no tag asks for the latest release")
        let tagged = try AGUIValue(json: String(decoding: PluginReleaseSnapshot.stageBody(PluginReleaseRef(repository: "a/b", tag: "v1.2.0")), as: UTF8.self))
        #expect(tagged == ["repository": "a/b", "tag": "v1.2.0"])
    }

    // MARK: The typed source

    @Test func theSourceIsOwnerRepoWithAnOptionalTag() {
        #expect(PluginReleaseRef.parse(" acme/commander-jira ") == .success(PluginReleaseRef(repository: "acme/commander-jira")))
        #expect(PluginReleaseRef.parse("acme/commander-jira@v1.2.0") == .success(PluginReleaseRef(repository: "acme/commander-jira", tag: "v1.2.0")))
        #expect(PluginReleaseRef.parse("_x/_repo.name@1.0+build-2") == .failure(.notARepository), "an owner starts with a letter or digit")
        #expect(PluginReleaseRef.parse("x/_repo.name@1.0+build-2") == .success(PluginReleaseRef(repository: "x/_repo.name", tag: "1.0+build-2")))
        #expect(PluginReleaseRef.parse("") == .failure(.empty))
        for bad in ["commander-jira", "https://github.com/acme/commander-jira", "acme/commander-jira.git", "./my-plugin", "acme/",
                    "a/b/c", "acme/.hidden", "-acme/repo", "acme/re po", "ácme/repo"] {
            #expect(PluginReleaseRef.parse(bad) == .failure(.notARepository), "\(bad)")
        }
        for bad in ["acme/repo@", "acme/repo@release/1.0", "acme/repo@-rc", "acme/repo@v1 0", "acme/repo@a@b"] {
            #expect(PluginReleaseRef.parse(bad) == .failure(.badTag), "\(bad)")
        }
    }

    // MARK: What the sheet says

    @Test func versionsOrderAsTheServiceOrdersThem() {
        #expect(PluginVersionOrder.isOlder("1.1.0", than: "1.2.0"))
        #expect(PluginVersionOrder.isOlder("1.9.0", than: "1.10.0"), "dotted numbers compare as numbers")
        #expect(PluginVersionOrder.isOlder("1.2.0-rc1", than: "1.2.0"), "a pre-release comes before its release")
        #expect(!PluginVersionOrder.isOlder("1.2.0", than: "1.2.0-rc1"))
        #expect(PluginVersionOrder.isOlder("1.2.0-rc.2", than: "1.2.0-rc.10"))
        #expect(!PluginVersionOrder.isOlder("1.2.0+a", than: "1.2.0+b"), "build metadata is ignored")
        #expect(PluginVersionOrder.isOlder("1.2", than: "1.2.0"))
        #expect(!PluginVersionOrder.isOlder("2.0.0", than: "1.9.9") && !PluginVersionOrder.isOlder("1.2.0", than: "1.2.0"))
    }

    @Test func theSheetSaysWhyEachReleaseWaits() {
        let first = PluginReleaseFixture.plantFirstInstall
        #expect(first.reasons == [.firstInstall] && first.title == "Install Plant Monitor 0.4.0")
        #expect(first.consentTitle == "Consent and install" && PluginConsentSheet.callouts(for: first).isEmpty)
        #expect(PluginConsentSheet.keyNote(for: first).hasPrefix("This key is new to Agent Commander."))
        #expect(PluginConsentSheet.asksCount(for: first) == "5", "a first install marks nothing New: everything is")

        let update = PluginReleaseFixture.jiraUpdate
        #expect(update.reasons == [.newCapabilities(2)] && update.title == "Update to Jira lookups 1.3.0")
        #expect(update.consentTitle == "Consent and update" && PluginConsentSheet.asksCount(for: update) == "6 · 2 new")
        #expect(PluginConsentSheet.callouts(for: update).map(\.title) == ["This update asks for 2 things the installed version does not have"])
        #expect(PluginConsentSheet.keyNote(for: update).hasPrefix("This is the key you pinned"))

        // Consent can be required only because the version goes backwards: the key is pinned
        // and nothing is new.
        let older = PluginReleaseFixture.jiraOlder
        #expect(older.isOlder && older.newCapabilities.isEmpty && older.keyStatus == .pinned)
        #expect(older.reasons == [.olderVersion] && older.title == "Go back to Jira lookups 1.1.0")
        #expect(older.consentTitle == "Consent and go back" && older.waiting.title == "Older version")
        let callout = PluginConsentSheet.callouts(for: older)[0]
        #expect(callout.title == "This is an older version" && callout.detail.hasPrefix("1.1.0 comes before the installed 1.2.0."))

        // A plugin installed from a folder has no pinned key yet.
        var unpinned = update
        unpinned.keyStatus = .new
        #expect(unpinned.reasons == [.newKey, .newCapabilities(2)])

        // A newer version with the pinned key and nothing new: no callout, and the app still asks.
        var quiet = update
        quiet.newCapabilities = []
        quiet.consentRequired = false
        #expect(quiet.reasons.isEmpty && PluginConsentSheet.callouts(for: quiet).isEmpty && quiet.consentTitle == "Consent and update")

        #expect(PluginConsentSheet.footer(for: update, hasSeenAll: false, isBusy: false) == "Scroll to the end to see everything it asks for.")
        #expect(PluginConsentSheet.footer(for: update, hasSeenAll: true, isBusy: false) == "Nothing from this release has run. Not now keeps it staged.")
    }

    @Test func everyKindOfCapabilityHasItsOwnWords() {
        let items = [PluginConsentItem(kind: "process"), PluginConsentItem(kind: "env", value: "JIRA_TOKEN"),
                     PluginConsentItem(kind: "network", value: "*.atlassian.net"), PluginConsentItem(kind: "events", value: "run.*"),
                     PluginConsentItem(kind: "ui", value: "page"), PluginConsentItem(kind: "ui", value: "panel"),
                     PluginConsentItem(kind: "files", value: "~/Documents")]
        #expect(items.map(\.title) == [
            "Run its own program on this Mac", "Read the environment variable JIRA_TOKEN", "Reach the network host *.atlassian.net",
            "Receive Agent Commander events named run.*", "Show a page in the Plugins mode", "Show a panel", "files: ~/Documents"])
        #expect(Set(items.map(\.id)).count == items.count)
        #expect(items[2].detail.contains("does not block other hosts yet"), "a declared host is not a sandbox, and the sheet says so")
        #expect(items[6].detail.hasPrefix("This version of Agent Commander doesn’t know this kind."))
        #expect(items[1].spoken(isNew: true).hasPrefix("New. Read the environment variable JIRA_TOKEN."))
        // A release's text is shown as one plain line.
        #expect(PluginConsentItem(kind: "network", value: "a.example\u{202E}\n evil").title == "Reach the network host a.example evil")
    }

    @Test func theFingerprintIsShownWhole() {
        let fingerprint = PluginReleaseFixture.jiraKey
        let grouped = PluginReleaseSource.groupedFingerprint(fingerprint)
        #expect(grouped.scheme == "sha256:" && grouped.lines.count == 2)
        #expect(grouped.lines[0] == "3b7e 9c0d 51a8 4f26 e0c9 7d1b 4a5f 6382")
        #expect(grouped.scheme + grouped.lines.joined().replacingOccurrences(of: " ", with: "") == fingerprint, "no character is left out")
        #expect(PluginReleaseSource.groupedFingerprint("not a fingerprint").lines == ["not a fingerprint"])
        #expect(PluginReleaseSource.spokenFingerprint("sha256:3b7e9c0d") == "sha256, 3 b 7 e, 9 c 0 d")
    }

    // MARK: The feed

    @Test func aServiceWithoutTheRoutesHidesTheFeature() async {
        let calls = Calls()
        let old = Self.feed(calls, stagedError: ServiceStatusError(status: 404, message: "not found"))
        #expect(old.support == .unknown && !PluginReleasesContext(feed: old).isAvailable, "nothing is shown before the first read")
        await old.read()
        #expect(old.support == .unsupported && !PluginReleasesContext(feed: old).isAvailable)

        // A service that didn't answer says nothing about the routes.
        let down = Self.feed(calls, stagedError: ServiceError.offline("offline"))
        await down.read()
        #expect(down.support == .unknown)

        let current = Self.feed(calls, staged: PluginReleaseFixture.staged)
        await current.read()
        let context = PluginReleasesContext(feed: current)
        #expect(context.isAvailable && context.staged.map(\.id) == ["acme.jira", "acme.plant"] && context.review == nil)
        #expect(PluginsContext().releases.isAvailable == false, "a page without a release feed shows no install field")
    }

    @Test func stagingChecksTheSourceFirstAndThenOpensTheSheet() async {
        let calls = Calls()
        let feed = Self.feed(calls)
        feed.editSource("https://github.com/acme/commander-plant")
        await feed.stage()
        #expect(calls.all.isEmpty && feed.sourceProblem == PluginReleaseRef.Problem.notARepository.sentence)
        feed.editSource("acme-robotics/commander-plant@v0.4.0")
        #expect(feed.sourceProblem == nil)
        await feed.stage()
        #expect(calls.all == ["stage acme-robotics/commander-plant v0.4.0"])
        #expect(feed.review?.id == "acme.plant" && feed.source.isEmpty && feed.staged.count == 1)
        // Staging sends no consent: only the sheet's button does.
        #expect(!calls.all.contains { $0.hasPrefix("consent") })

        let refused = Self.feed(calls, stageError: ServiceError.rejected("the publisher key of acme.plant changed"))
        refused.editSource("acme-robotics/commander-plant")
        await refused.stage()
        #expect(refused.review == nil && refused.staged.isEmpty)
        #expect(refused.sourceProblem == "The release wasn’t staged. The publisher key of acme.plant changed.")
        #expect(refused.source == "acme-robotics/commander-plant", "what was typed stays")
    }

    @Test func consentSendsTheFingerprintAndDigestOfTheReleaseOnScreen() async {
        let calls = Calls()
        var adopted: [PluginInventory] = []
        let feed = Self.feed(calls, staged: PluginReleaseFixture.staged) { adopted.append($0) }
        await feed.read()
        let shown = PluginReleaseFixture.jiraUpdate

        // Consent is refused unless that release is the one in the sheet.
        await feed.consent(to: shown)
        #expect(!calls.all.contains { $0.hasPrefix("consent") } && adopted.isEmpty)

        feed.open("acme.jira")
        #expect(feed.review == shown)
        await feed.consent(to: shown)
        #expect(calls.all.last == "consent acme.jira \(PluginReleaseFixture.jiraKey) \(shown.digest)")
        #expect(adopted.count == 1 && feed.review == nil && feed.staged.map(\.id) == ["acme.plant"])
        #expect(feed.notice == "Updated to Jira lookups 1.3.0. Its publisher key is pinned.")
        feed.dismissNotice()
        #expect(feed.notice == nil)
    }

    @Test func aRefusedConsentInstallsNothingAndStaysInTheSheet() async {
        let calls = Calls()
        var adopted = 0
        let feed = Self.feed(calls, staged: PluginReleaseFixture.staged,
                             consentError: ServiceError.rejected("consent names package sha256:aa, but the staged package of acme.jira is sha256:bb; review it again")) { _ in adopted += 1 }
        await feed.read()
        feed.open("acme.jira")
        await feed.consent(to: PluginReleaseFixture.jiraUpdate)
        #expect(adopted == 0 && feed.review?.id == "acme.jira", "the sheet stays open on what is staged now")
        #expect(feed.consentFailure?.hasPrefix("The service refused the consent, and nothing was installed.") == true)
        #expect(calls.all.suffix(2) == ["consent acme.jira \(PluginReleaseFixture.jiraKey) \(PluginReleaseFixture.jiraUpdate.digest)", "staged"])
        // Not now puts the sheet away and keeps the release staged.
        feed.close()
        #expect(feed.review == nil && feed.staged.count == 2 && feed.consentFailure == nil)
    }

    @Test func discardAndRollback() async {
        let calls = Calls()
        var adopted: [PluginInventory] = []
        let feed = Self.feed(calls, staged: PluginReleaseFixture.staged) { adopted.append($0) }
        await feed.read()
        feed.open("acme.plant")
        await feed.discard("acme.plant")
        #expect(calls.all.last == "discard acme.plant" && feed.review == nil && feed.staged.map(\.id) == ["acme.jira"])

        await feed.rollback("acme.jira")
        #expect(calls.all.last == "rollback acme.jira" && adopted.count == 1 && feed.failures["acme.jira"] == nil)

        let none = Self.feed(calls, rollbackError: ServiceStatusError(status: 409, message: "no previous version"))
        await none.rollback("acme.jira")
        #expect(none.failures["acme.jira"] == "No previous version is kept for this plugin, so there is nothing to go back to.")
        #expect(PluginRollbackLine.note(for: PluginFixture.releasePlugins[1]).hasPrefix("The service makes 1.1.0 current and keeps 1.2.0"))
    }

    @Test func aFixtureFeedChangesItsOwnList() async {
        var installed: [String] = []
        let feed = PluginReleaseFeed(fixture: PluginReleaseFixture.staged, reviewing: "acme.plant") { installed.append($0.id) }
        await feed.consent(to: PluginReleaseFixture.plantFirstInstall)
        #expect(installed == ["acme.plant"] && feed.review == nil && feed.staged.map(\.id) == ["acme.jira"])
        #expect(feed.notice == "Installed Plant Monitor 0.4.0. Its publisher key is pinned.")
        await feed.discard("acme.jira")
        #expect(feed.staged.isEmpty)
    }

    @Test func theScenariosOpenOnTheInstallPanelAndTheSheet() {
        #expect(DesignPreviewScenario.pluginsInstall.pluginPlace == PluginPlace.installed)
        let install = ShellPreviewState(scenario: .pluginsInstall)
        #expect(install.pluginReleases.support == .available && install.pluginReleases.review == nil && install.pluginReleases.staged.count == 2)
        #expect(install.plugins.plugin("acme.jira")?.canRollBack == true)
        #expect(ShellPreviewState(scenario: .pluginsConsent).pluginReleases.review?.id == "acme.jira")
        #expect(ShellPreviewState(scenario: .plugins).pluginReleases.support == .unknown, "the other Plugins scenarios are unchanged")
    }

    @Test(.enabled(if: pluginRenderDirectory != nil)) func drawsTheInstallPanelAndTheConsentSheet() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        func shell(_ scenario: DesignPreviewScenario) -> some View {
            ShellPreviewPage(store: PreviewStore(scenario: scenario), state: ShellPreviewState(scenario: scenario), chrome: .drawn)
        }
        try await ShellRenderTests.write(shell(.pluginsInstall), "plugins-install", theme: .console, to: folder)
        try await ShellRenderTests.write(shell(.pluginsInstall), "plugins-install", theme: .blackGlass, to: folder)
        try await ShellRenderTests.write(shell(.pluginsInstall), "fit-1280-plugins-install", theme: .console, to: folder,
                                         size: NetworkFitTests.window)
        // The sheet is drawn on its own: a sheet has no window in a headless picture. `seen`
        // stands for a sheet read to its end, since a picture has no scroll position.
        func sheet(_ release: PluginStagedRelease, failure: String? = nil, seen: Bool = true) -> some View {
            ThemeCanvas { PluginConsentSheet(release: release, failure: failure, actions: PluginReleaseActions(), seen: seen).padding(20) }
        }
        let tall = CGSize(width: 660, height: 1040)
        try await ShellRenderTests.write(sheet(PluginReleaseFixture.jiraUpdate), "plugins-consent-update", theme: .console, to: folder, size: tall)
        try await ShellRenderTests.write(sheet(PluginReleaseFixture.jiraUpdate), "plugins-consent-update", theme: .blackGlass, to: folder, size: tall)
        try await ShellRenderTests.write(sheet(PluginReleaseFixture.plantFirstInstall), "plugins-consent-first-install", theme: .console,
                                         to: folder, size: tall)
        try await ShellRenderTests.write(sheet(PluginReleaseFixture.jiraOlder), "plugins-consent-older", theme: .console, to: folder, size: tall)
        try await ShellRenderTests.write(
            sheet(PluginReleaseFixture.jiraUpdate,
                  failure: "The service refused the consent, and nothing was installed. Consent names package sha256:7d19c3a2, but the staged package of acme.jira is sha256:91ab04ce; review it again.",
                  seen: false),
            "plugins-consent-refused", theme: .console, to: folder, size: tall)
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("plugins-consent-update-console.png").path))
    }
}
