import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Browse and Updates (plugin platform, item 6.3): the notice bus, the update checks, the plugin
// index and what each verb does. No test reaches a network.

private final class Log: @unchecked Sendable {
    private let lock = NSLock()
    private var lines: [String] = []
    var all: [String] { lock.withLock { lines } }
    func add(_ line: String) { lock.withLock { lines.append(line) } }
}

@MainActor @Suite struct PluginUpdateTests {
    static let frame = """
    {"notices":[
      {"id":"plugins.update:acme.jira","source":"plugins","kind":"plugin.update_available","tone":"focus",
       "title":"Jira lookups 1.3.0 is available","text":"Version 1.2.0 is installed.",
       "subject":{"plugin":"acme.jira","repository":"acme/commander-jira","installed_version":"1.2.0","available_version":"1.3.0","tag":"v1.3.0",
                  "key_fingerprint":"sha256:3b7e9c0d51a84f26e0c97d1b4a5f6382c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7f6"},
       "action":{"kind":"stage_release","label":"Stage update"}},
      {"id":"plugins.staged:acme.plant","source":"plugins","kind":"plugin.release_staged","tone":"focus",
       "title":"Plant Monitor 0.4.0 waits","text":"Staged.","subject":{"plugin":"acme.plant"},
       "action":{"kind":"review_staged","label":"Review"}},
      {"id":"plugins.update_refused:example.hello","source":"plugins","kind":"plugin.update_refused","tone":"failure",
       "title":"Hello 0.4.0 is signed by another key","text":"Not offered.","subject":{"plugin":"example.hello"}},
      {"id":"catalog.adapter:codex","source":"catalog","kind":"adapter.update_staged","tone":"focus","title":"Adapter","text":"Staged.",
       "subject":{"adapter":"codex"}},
      {"id":"plugins.future:x","source":"plugins","kind":"plugin.something_new","tone":"focus","title":"New","text":"Later."},
      {"id":"plugins.update:acme.jira","source":"plugins","kind":"plugin.update_available","tone":"focus","title":"Twice","text":"Twice.",
       "subject":{"plugin":"acme.jira","repository":"acme/commander-jira","tag":"v1.3.0"},"action":{"kind":"stage_release","label":"Stage"}}
    ],"problems":[{"source":"catalog","text":"the catalog pins could not be read"}]}
    """

    @Test func aNoticeFrameKeepsThePluginNoticesItCanRead() throws {
        let set = try PluginNoticeSnapshot.decode(Array(Self.frame.utf8))
        #expect(set.notices.map(\.id) == ["plugins.update:acme.jira", "plugins.staged:acme.plant", "plugins.update_refused:example.hello"],
                "the adapter's notice stays with its own stream, a kind this build doesn't know is skipped, and an ID is taken once")
        let update = set.notices[0]
        #expect(update.kind == .updateAvailable && update.verb == .stageRelease && update.tone == .focus)
        #expect(update.release == PluginReleaseRef(repository: "acme/commander-jira", tag: "v1.3.0"))
        #expect(update.versions == "1.2.0 → 1.3.0" && update.verbTitle == "Stage update…")
        #expect(set.notices[1].verb == .reviewStaged && set.notices[2].verb == nil && !set.notices[2].isActionable)
        #expect(set.problems == ["the catalog pins could not be read"])
        #expect(try PluginNoticeSnapshot.decode(Array(#"{"notices":null}"#.utf8)) == PluginNoticeSet())
    }

    @Test func aVerbWithoutItsSubjectIsNotOffered() throws {
        func notice(_ subject: String, action: String) throws -> PluginNotice {
            let text = """
            {"notices":[{"id":"plugins.x:a","source":"plugins","kind":"plugin.update_available","tone":"focus","title":"T","text":"X",
            "subject":\(subject),"action":{"kind":"\(action)","label":"Go"}}]}
            """
            return try #require(try PluginNoticeSnapshot.decode(Array(text.utf8)).notices.first)
        }
        #expect(try notice(#"{"repository":"acme/commander-jira","tag":"v1"}"#, action: "stage_release").verb == nil, "no plugin named")
        #expect(try notice(#"{"plugin":"acme.jira"}"#, action: "stage_release").verb == nil, "no repository to stage from")
        #expect(try notice(#"{"plugin":"acme.jira","repository":"https://evil.test/x","tag":"v1"}"#, action: "stage_release").verb == nil)
        #expect(try notice(#"{"plugin":"acme.jira","repository":"acme/commander-jira","tag":"../v1"}"#, action: "stage_release").verb == nil)
        #expect(try notice(#"{"plugin":"acme.jira"}"#, action: "review_staged").verb == .reviewStaged)
    }

    @Test func theStreamReadsFramesAndAnOldServiceSaysUnsupported() throws {
        var reader = PluginNoticeStream.Reader()
        var outputs: [PluginNoticeStream.Reader.Output] = []
        let compact = Self.frame.replacingOccurrences(of: "\n", with: " ")
        for byte in Array(": heartbeat\n\ndata: \(compact)\n\n".utf8) {
            if let output = try reader.consume(byte) { outputs.append(output) }
        }
        guard case .set(let set)? = outputs.first, outputs.count == 1 else {
            Issue.record("one set, not \(outputs)")
            return
        }
        #expect(set.notices.count == 3)
        var old = PluginNoticeStream.Reader()
        var last: PluginNoticeStream.Reader.Output?
        for byte in Array("\ncommander-http-status: 404\n".utf8) { if let output = try old.consume(byte) { last = output } }
        #expect(last == .unsupported)
        #expect(PluginNoticeStream.path == "/v1/notices/events")
    }

    @Test func anUpdateCheckListIsReadByPlugin() throws {
        let body = """
        {"updates":[
          {"id":"acme.jira","repository":"acme/commander-jira","installed_version":"1.2.0","installed_tag":"v1.2.0","installed_digest":"sha256:aa",
           "status":"available","latest_tag":"v1.3.0","latest_version":"1.3.0","key_fingerprint":"sha256:bb","checked_at":"2026-11-27T19:45:00Z"},
          {"id":"example.hello","repository":"example/commander-hello","installed_version":"0.3.1","status":"key_changed","checked_at":"2026-11-27T19:45:00Z"},
          {"id":"a.failed","status":"failed","error":"gh: not signed in","checked_at":"2026-11-27T19:45:00Z"},
          {"id":"a.later","status":"some_new_status","checked_at":"2026-11-27T19:45:00Z"},
          {"status":"current"}
        ]}
        """
        let checks = try PluginNoticeSnapshot.decodeChecks(Data(body.utf8))
        #expect(checks.map(\.id) == ["a.failed", "a.later", "acme.jira", "example.hello"])
        let jira = try #require(checks.first { $0.id == "acme.jira" })
        #expect(jira.status == .available && jira.state.title == "Update 1.3.0" && jira.note == nil && jira.checkedAt != nil)
        #expect(checks[0].state.title == "Check failed" && checks[0].note == "gh: not signed in")
        #expect(checks[1].status == nil && checks[1].state.title == "Not checked")
        #expect(checks[3].state.title == "Not offered" && checks[3].note?.contains("another key") == true)
        #expect(try PluginNoticeSnapshot.decodeChecks(Data(#"{"updates":null}"#.utf8)).isEmpty)
    }

    /// A release feed over recorded calls, with a notice stream that sends `sets` and then ends.
    fileprivate static func feed(_ log: Log, sets: [PluginNoticeSet] = [], staged: [PluginStagedRelease] = [],
                     stages: PluginStagedRelease = PluginReleaseFixture.jiraUpdate, browse: PluginBrowseFeed? = nil,
                     noticeError: Error = PluginNoticeStream.Failure.disconnected) -> PluginReleaseFeed {
        PluginReleaseFeed(api: PluginReleaseAPI(
            staged: { log.add("staged"); return staged },
            stage: { ref in log.add("stage \(ref.repository) \(ref.tag)"); return stages },
            consent: { consent in log.add("consent \(consent.pluginID)"); return PluginInventory(plugins: PluginFixture.releasePlugins) },
            discard: { id in log.add("discard \(id)"); return staged.filter { $0.id != id } },
            rollback: { id in log.add("rollback \(id)"); return PluginInventory(plugins: PluginFixture.plugins) },
            updates: PluginUpdateAPI(
                notices: {
                    log.add("notices")
                    return AsyncThrowingStream { output in
                        for set in sets { output.yield(set) }
                        output.finish(throwing: noticeError)
                    }
                },
                checks: { log.add("checks"); return PluginUpdateFixture.checks },
                check: { log.add("check"); return [PluginUpdateFixture.checks[0]] })),
            browse: browse, adopt: { _ in })
    }

    private struct Stop: Error {}

    @Test func followingReadsNoticesAndNeverChecksForUpdates() async {
        let log = Log()
        let feed = Self.feed(log, sets: [PluginNoticeSet(notices: PluginUpdateFixture.notices)])
        #expect(feed.updates.link == .unknown && log.all.isEmpty, "nothing is asked before the window follows")
        await feed.updates.follow { _ in throw Stop() }
        #expect(feed.updates.notices.count == 3 && feed.updates.waiting == 2 && feed.updates.link == .reconnecting)
        #expect(feed.updates.checks == PluginUpdateFixture.checks)
        #expect(log.all == ["checks", "notices"], "following reads the service's own state, and never asks GitHub")

        await feed.updates.checkNow()
        #expect(log.all.last == "check" && log.all.filter { $0 == "check" }.count == 1)
        #expect(feed.updates.checks.count == 2, "the checked plugin's entry is replaced, the others stay")

        let old = Self.feed(Log(), noticeError: PluginNoticeStream.Failure.unsupported)
        await old.updates.follow { _ in throw Stop() }
        #expect(old.updates.link == .unsupported && old.updates.notices.isEmpty)
        #expect(!PluginUpdatesContext(feed: old.updates).isAvailable)
    }

    @Test func stagingFromANoticeOpensTheConsentSheetAndInstallsNothing() async {
        let log = Log()
        let feed = Self.feed(log)
        await feed.read()
        await feed.updates.act(on: PluginUpdateFixture.jiraAvailable)
        #expect(log.all.contains("stage acme/commander-jira v1.3.0"), "the release the notice names, by repository and tag")
        #expect(feed.review?.id == "acme.jira" && feed.updates.failures.isEmpty)
        #expect(!log.all.contains { $0.hasPrefix("consent") }, "only the sheet's own button consents")

        // The update can then be approved in the sheet, through the route every install takes.
        await feed.consent(to: PluginReleaseFixture.jiraUpdate)
        #expect(log.all.last == "consent acme.jira" && feed.review == nil)
        #expect(feed.notice == "Updated to Jira lookups 1.3.0. Its publisher key is pinned.")
    }

    @Test func aReleaseThatIsNotTheNoticesPluginIsDiscarded() async {
        let log = Log()
        let feed = Self.feed(log, stages: PluginReleaseFixture.plantFirstInstall)
        await feed.read()
        await feed.updates.act(on: PluginUpdateFixture.jiraAvailable)
        #expect(log.all.suffix(2) == ["stage acme/commander-jira v1.3.0", "discard acme.plant"])
        #expect(feed.review == nil && feed.staged.isEmpty)
        #expect(feed.updates.failures["plugins.update:acme.jira"]
            == "The release is for acme.plant, not acme.jira. Agent Commander discarded it, and nothing was installed.")
    }

    @Test func reviewOpensWhatIsStagedAndSaysWhenItIsGone() async {
        let log = Log()
        let feed = Self.feed(log, staged: [PluginReleaseFixture.plantFirstInstall])
        await feed.updates.act(on: PluginUpdateFixture.plantStaged)
        #expect(log.all == ["staged"] && feed.review?.id == "acme.plant")

        let gone = Self.feed(Log())
        await gone.updates.act(on: PluginUpdateFixture.plantStaged)
        #expect(gone.review == nil)
        #expect(gone.updates.failures["plugins.staged:acme.plant"] == "That release is no longer staged. Stage it again from Installed.")
        // A notice without a verb does nothing.
        await gone.updates.act(on: PluginUpdateFixture.helloRefused)
        #expect(gone.updates.failures.count == 1)
    }

    @Test func rollbackGoesThroughTheReleaseFeedFromTheUpdatesPage() async {
        let log = Log()
        let feed = Self.feed(log)
        await feed.read()
        let context = PluginsContext(feed: PluginFeed(fixture: PluginUpdateFixture.plugins), releases: feed)
        #expect(PluginUpdateList.plugins(context.plugins).map(\.id) == ["example.hello", "acme.jira"])
        #expect(PluginUpdateList.localNote(context.plugins) == "1 plugin was installed from a local folder and has no releases to check.")
        await feed.rollback("acme.jira")
        #expect(log.all.last == "rollback acme.jira")
        // A check made against another version says nothing about the installed one.
        var jira = PluginUpdateFixture.plugins[1]
        #expect(PluginUpdateRow.current(PluginUpdateFixture.checks[0], for: jira)?.status == .available)
        jira.version = "1.3.0"
        #expect(PluginUpdateRow.current(PluginUpdateFixture.checks[0], for: jira) == nil)
    }

    @Test func thePlacesAreListedOnlyWhereTheServiceHasThem() async {
        var tally = PluginTally(PluginFixture.plugins)
        #expect(!PluginPlace.places(tally).map(\.id).contains(PluginPlace.browse))
        #expect(!PluginPlace.places(tally).map(\.id).contains(PluginPlace.updates))
        tally.hasReleases = true
        tally.hasUpdates = true
        tally.updates = 2
        let places = PluginPlace.places(tally)
        #expect(places.map(\.id) == [PluginPlace.problems, PluginPlace.installed, PluginPlace.updates, PluginPlace.browse, PluginPlace.mqtt])
        let updates = places.first { $0.id == PluginPlace.updates }
        #expect(updates?.count == 2 && updates?.isHot == true)
        #expect(PluginPlace.hasPage(PluginPlace.browse) && PluginPlace.hasPage(PluginPlace.updates))
        #expect(PluginPlace.title(PluginPlace.browse) == "Browse" && PluginPlace.title(PluginPlace.updates) == "Updates")

        // The page's context gives the navigation its counts.
        let catalog = PluginsContext(feed: PluginFeed(fixture: PluginUpdateFixture.plugins), releases: PluginReleaseFixture.catalogFeed())
        #expect(catalog.tally.hasReleases && catalog.tally.hasUpdates && catalog.tally.updates == 2)
        let plain = PluginsContext(feed: PluginFeed(fixture: PluginFixture.plugins), releases: PluginReleaseFixture.feed())
        #expect(plain.tally.hasReleases && !plain.tally.hasUpdates && plain.tally.updates == 0)
        #expect(!PluginsContext(feed: PluginFeed(fixture: PluginFixture.plugins)).tally.hasReleases)
    }

    @Test func theUpdatesPageSaysWhenItLastChecked() {
        var context = PluginUpdatesContext()
        #expect(context.checkedLine() == "Not checked yet.")
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        context.lastChecked = PluginFixture.now.addingTimeInterval(-900)
        #expect(context.checkedLine(now: PluginFixture.now, calendar: calendar).hasPrefix("Checked today at "))
        #expect(context.checkedLine(now: PluginFixture.now.addingTimeInterval(3 * 86_400), calendar: calendar).hasPrefix("Checked "))
        #expect(!context.checkedLine(now: PluginFixture.now.addingTimeInterval(3 * 86_400), calendar: calendar).contains("today"))
    }
}

@MainActor @Suite struct PluginIndexTests {
    static let index = """
    {"schema":1,"plugins":[
      {"id":"acme.jira","repository":"acme/commander-jira","name":"Jira lookups","description":"Look up issues.",
       "publisher_key_fingerprint":"sha256:3b7e9c0d51a84f26e0c97d1b4a5f6382c1d0e9f8a7b6c5d4e3f2a1b0c9d8e7f6","tags":["issues","tools"]},
      {"id":"acme.plant","repository":"acme-robotics/commander-plant","name":"Plant Monitor"}
    ]}
    """

    @Test func theLocationIsAnHTTPSAddressOrAFile() {
        #expect(PluginIndexLocation.parse("") == .failure(.empty) && PluginIndexLocation.parse("   ") == .failure(.empty))
        #expect(PluginIndexLocation.parse("https://plugins.example.com/index.json") == .success(.web(URL(string: "https://plugins.example.com/index.json")!)))
        #expect(PluginIndexLocation.parse("http://plugins.example.com/index.json") == .failure(.notSecure))
        #expect(PluginIndexLocation.parse("https://user:pw@plugins.example.com/index.json") == .failure(.notALocation))
        #expect(PluginIndexLocation.parse("ftp://plugins.example.com/index.json") == .failure(.notALocation))
        #expect(PluginIndexLocation.parse("plugins.example.com/index.json") == .failure(.notALocation))
        #expect(PluginIndexLocation.parse("/tmp/index.json") == .success(.file(URL(fileURLWithPath: "/tmp/index.json"))))
        #expect(PluginIndexLocation.parse("file:///tmp/index.json") == .success(.file(URL(fileURLWithPath: "/tmp/index.json"))))
        if case .success(.file(let home)) = PluginIndexLocation.parse("~/index.json") {
            #expect(home.path.hasSuffix("/index.json") && !home.path.contains("~"))
        } else {
            Issue.record("a path under the home folder is a file")
        }
        #expect((try? PluginIndexLocation.parse("https://plugins.example.com/index.json").get())?.shortName == "plugins.example.com")
    }

    @Test func aValidIndexIsReadWhole() throws {
        let index = try PluginIndex.parse(Data(Self.index.utf8))
        #expect(index.entries.map(\.id) == ["acme.jira", "acme.plant"] && index.tags == ["issues", "tools"])
        #expect(index.entries[0].keyFingerprint == PluginReleaseFixture.jiraKey && index.entries[1].keyFingerprint.isEmpty)
        #expect(index.entries[0].release == PluginReleaseRef(repository: "acme/commander-jira"))
        #expect(try PluginIndex.parse(Data(#"{"schema":1,"plugins":[]}"#.utf8)).entries.isEmpty)
        #expect(index.entries[0].matches("JIRA") && index.entries[0].matches("tools") && !index.entries[1].matches("jira"))
    }

    @Test func anythingOutsideTheSchemaRefusesTheWholeIndex() {
        func entry(_ fields: String) -> String { #"{"schema":1,"plugins":[{"id":"acme.jira","repository":"acme/commander-jira","name":"Jira"},\#(fields)]}"# }
        let key = String(repeating: "a", count: 64)
        let bad: [(String, String)] = [
            ("[]", "JSON object"), ("{}", "exactly"), (#"{"schema":2,"plugins":[]}"#, "schema 1"), (#"{"schema":true,"plugins":[]}"#, "schema 1"),
            (#"{"schema":1,"plugins":{}}"#, "list"), (#"{"schema":1,"plugins":[],"trusted":true}"#, "exactly"),
            (#"{"schema":1,"plugins":["acme.jira"]}"#, "object"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","verified":true}"#), "verified"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","url":"https://evil.test"}"#), "url"),
            (entry(#"{"id":"Acme Two","repository":"acme/two","name":"Two"}"#), "plugin ID"),
            (entry(#"{"id":"two","repository":"acme/two","name":"Two"}"#), "plugin ID"),
            (entry(#"{"id":"acme.two","repository":"https://github.com/acme/two","name":"Two"}"#), "owner/repo"),
            (entry(#"{"id":"acme.two","repository":"acme/two@v1","name":"Two"}"#), "owner/repo"),
            (entry(#"{"id":"acme.two","repository":"acme/two.git","name":"Two"}"#), "owner/repo"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"   "}"#), "name"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","description":7}"#), "description"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","publisher_key_fingerprint":"sha256:ABC"}"#), "publisher key"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","publisher_key_fingerprint":"md5:\#(key)"}"#), "publisher key"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","tags":["Tools"]}"#), "tags"),
            (entry(#"{"id":"acme.two","repository":"acme/two","name":"Two","tags":["a","a"]}"#), "tags"),
            (entry(#"{"id":"acme.jira","repository":"acme/other","name":"Again"}"#), "twice"),
            (entry(#"{"id":"acme.two","repository":"ACME/Commander-Jira","name":"Same repository"}"#), "twice")
        ]
        for (text, word) in bad {
            do {
                _ = try PluginIndex.parse(Data(text.utf8))
                Issue.record("accepted: \(text)")
            } catch let refusal as PluginIndex.Refusal {
                #expect(refusal.reason.contains(word), "\(refusal.reason) for \(text)")
            } catch {
                Issue.record("unexpected error for \(text)")
            }
        }
        // The size cap and the entry cap.
        let padding = String(repeating: " ", count: PluginIndex.byteLimit)
        #expect(throws: PluginIndex.Refusal(reason: "The index is larger than 1 MiB.")) { try PluginIndex.parse(Data((Self.index + padding).utf8)) }
        let many = (0...PluginIndex.entryLimit).map { #"{"id":"a.p\#($0)","repository":"a/p\#($0)","name":"P"}"# }.joined(separator: ",")
        #expect(throws: PluginIndex.Refusal.self) { try PluginIndex.parse(Data(#"{"schema":1,"plugins":[\#(many)]}"#.utf8)) }
    }

    @Test func aFileIsReadUpToTheCap() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("plugin-index-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let file = folder.appendingPathComponent("index.json")
        try Data(Self.index.utf8).write(to: file)
        #expect(try PluginIndexReader.readFile(file) == Data(Self.index.utf8))
        #expect(throws: PluginIndexReader.Failure.tooLarge) { try PluginIndexReader.readFile(file, limit: 16) }
        let large = folder.appendingPathComponent("large.json")
        try Data(count: PluginIndex.byteLimit + 1).write(to: large)
        #expect(throws: PluginIndexReader.Failure.tooLarge) { try PluginIndexReader.readFile(large) }
        #expect(throws: PluginIndexReader.Failure.notAFile) { try PluginIndexReader.readFile(folder) }
        #expect(throws: PluginIndexReader.Failure.notAFile) { try PluginIndexReader.readFile(folder.appendingPathComponent("missing.json")) }
    }

    /// A browse feed over recorded reads.
    fileprivate static func browse(_ log: Log, location: String = "", body: String = PluginIndexTests.index, error: Error? = nil,
                       saved: Log = Log()) -> PluginBrowseFeed {
        PluginBrowseFeed(location: location, read: { place in
            log.add("read \(place.shortName)")
            if let error { throw error }
            return Data(body.utf8)
        }, save: { saved.add($0) }, now: { PluginFixture.now })
    }

    @Test func nothingIsReadUntilThePersonSetsALocationAndAsks() async {
        let log = Log(), saved = Log()
        let feed = Self.browse(log, saved: saved)
        #expect(feed.location.isEmpty && feed.phase == .unread && log.all.isEmpty, "no default location, and no request")
        await feed.readIndex()
        #expect(feed.phase == .failed(PluginIndexLocation.Problem.empty.sentence) && log.all.isEmpty)

        feed.editLocation("http://plugins.example.com/index.json")
        #expect(feed.phase == .unread && log.all.isEmpty, "typing reads nothing")
        await feed.readIndex()
        #expect(feed.phase == .failed(PluginIndexLocation.Problem.notSecure.sentence) && log.all.isEmpty)

        feed.editLocation(" https://plugins.example.com/index.json ")
        #expect(saved.all.last == "https://plugins.example.com/index.json", "the location is this Mac's own preference")
        await feed.readIndex()
        #expect(log.all == ["read plugins.example.com"] && feed.phase == .read(PluginFixture.now))
        #expect(feed.index.entries.count == 2)
        #expect(PluginBrowseContext(feed: feed).summary.hasPrefix("2 plugins from plugins.example.com, read at "))

        // A location kept from an earlier run is still not read at start.
        let kept = Self.browse(log, location: "https://plugins.example.com/index.json")
        #expect(kept.phase == .unread && log.all.count == 1)
        #expect(PluginBrowseFeed().location.isEmpty, "a new feed has no location")
    }

    @Test func aRefusedIndexShowsNothingOfIt() async {
        let log = Log()
        let feed = Self.browse(log, location: "/tmp/index.json")
        await feed.readIndex()
        #expect(feed.index.entries.count == 2)
        let bad = Self.browse(log, location: "/tmp/index.json", body: #"{"schema":1,"plugins":[{"id":"acme.jira","repository":"acme/commander-jira","name":"Jira","trusted":true}]}"#)
        await bad.readIndex()
        #expect(bad.index.entries.isEmpty)
        #expect(bad.phase == .failed("Agent Commander refused the index. Entry 1 has a field this version doesn’t read: trusted."))
        let large = Self.browse(log, location: "/tmp/index.json", error: PluginIndexReader.Failure.tooLarge)
        await large.readIndex()
        #expect(large.phase == .failed("The index wasn’t read. The index is larger than 1 MiB, so Agent Commander stopped reading it."))
    }

    @Test func installingAnEntryStagesItsRepositoryAndOpensTheConsentSheet() async throws {
        let log = Log()
        let browse = Self.browse(Log(), location: "/tmp/index.json")
        let feed = PluginUpdateTests.feed(log, stages: PluginReleaseFixture.jiraUpdate, browse: browse)
        await feed.read()
        await browse.readIndex()
        let jira = try #require(browse.index.entries.first)
        await browse.install(jira)
        #expect(log.all.contains("stage acme/commander-jira "), "the repository's newest release, through the install field's route")
        #expect(feed.review?.id == "acme.jira" && browse.failures.isEmpty && browse.staging == nil)
        #expect(!log.all.contains { $0.hasPrefix("consent") }, "the index never consents")
        // The sheet shows the release's own key, and consent names it.
        #expect(feed.review?.consent.keyFingerprint == PluginReleaseFixture.jiraKey)
        await feed.consent(to: PluginReleaseFixture.jiraUpdate)
        #expect(log.all.last == "consent acme.jira")
    }

    @Test func aReleaseThatDiffersFromItsEntryIsRefusedBeforeTheSheet() async throws {
        let jira = try #require(try PluginIndex.parse(Data(Self.index.utf8)).entries.first)
        // Another plugin ID, another repository, and another publisher key.
        var otherRepository = PluginReleaseFixture.jiraUpdate
        otherRepository.source.repository = "mallory/commander-jira"
        var otherKey = PluginReleaseFixture.jiraUpdate
        otherKey.source.keyFingerprint = PluginReleaseFixture.plantKey
        var sameInAnotherCase = PluginReleaseFixture.jiraUpdate
        sameInAnotherCase.source.repository = "Acme/Commander-Jira"
        #expect(jira.refusal(of: PluginReleaseFixture.jiraUpdate) == nil && jira.refusal(of: sameInAnotherCase) == nil)
        #expect(jira.refusal(of: PluginReleaseFixture.plantFirstInstall)?.hasPrefix("The index lists acme.jira from acme/commander-jira, but the release is acme.plant") == true)
        #expect(jira.refusal(of: otherRepository)?.contains("mallory/commander-jira") == true)
        #expect(jira.refusal(of: otherKey)?.hasPrefix("The index expects the publisher key sha256:3b7e") == true)
        // An entry that lists no key leaves the key to the consent sheet.
        var unlisted = jira
        unlisted.keyFingerprint = ""
        #expect(unlisted.refusal(of: otherKey) == nil)

        for staged in [PluginReleaseFixture.plantFirstInstall, otherRepository, otherKey] {
            let log = Log()
            let browse = Self.browse(Log(), location: "/tmp/index.json")
            let feed = PluginUpdateTests.feed(log, stages: staged, browse: browse)
            await feed.read()
            await browse.readIndex()
            await browse.install(jira)
            #expect(log.all.suffix(2) == ["stage acme/commander-jira ", "discard \(staged.id)"], "the staged files are discarded")
            #expect(feed.review == nil && feed.staged.isEmpty, "nothing waits for a consent")
            #expect(browse.failures["acme.jira"]?.hasSuffix("Agent Commander discarded the release, and nothing was installed.") == true)
            #expect(!log.all.contains { $0.hasPrefix("consent") })
        }
    }

    @Test func theListNarrowsByAWordAndATag() {
        let entries = PluginIndexFixture.index.entries
        #expect(PluginIndexList.entries(entries, query: "", tag: PluginIndexList.everyTag).count == 4)
        #expect(PluginIndexList.entries(entries, query: "", tag: "tools").map(\.id) == ["acme.jira", "example.ledger"])
        #expect(PluginIndexList.entries(entries, query: "plant", tag: PluginIndexList.everyTag).map(\.id) == ["acme.plant"])
        #expect(PluginIndexList.entries(entries, query: "plant", tag: "tools").isEmpty)
        #expect(PluginIndexRow.state(installed: nil, isStaged: false) == nil)
        #expect(PluginIndexRow.state(installed: PluginFixture.plugins[1], isStaged: false)?.title == "Installed 1.2.0")
        #expect(PluginIndexRow.state(installed: PluginFixture.plugins[1], isStaged: true)?.title == "Waiting for you")
        #expect(PluginIndexRow.line(entries[0]) == "acme.jira · acme/commander-jira · publisher key listed")
        #expect(PluginIndexRow.line(entries[2]).hasSuffix("no publisher key listed"))
    }

    @Test func theScenariosOpenOnBrowseAndUpdates() {
        #expect(DesignPreviewScenario.pluginsBrowse.pluginPlace == PluginPlace.browse)
        #expect(DesignPreviewScenario.pluginsUpdates.pluginPlace == PluginPlace.updates)
        let state = ShellPreviewState(scenario: .pluginsUpdates)
        #expect(state.pluginReleases.updates.notices.count == 3 && state.pluginReleases.browse.index.entries.count == 4)
    }

    @Test(.enabled(if: pluginRenderDirectory != nil)) func drawsBrowseAndUpdates() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        func shell(_ scenario: DesignPreviewScenario) -> some View {
            ShellPreviewPage(store: PreviewStore(scenario: scenario), state: ShellPreviewState(scenario: scenario), chrome: .drawn)
        }
        for (scenario, name) in [(DesignPreviewScenario.pluginsBrowse, "plugins-browse"), (.pluginsUpdates, "plugins-updates")] {
            try await ShellRenderTests.write(shell(scenario), name, theme: .console, to: folder)
            try await ShellRenderTests.write(shell(scenario), name, theme: .blackGlass, to: folder)
            try await ShellRenderTests.write(shell(scenario), "fit-1280-\(name)", theme: .console, to: folder, size: NetworkFitTests.window)
        }
        // The states a fixture feed doesn't reach, drawn as pages on their own.
        var unread = PluginsContext(feed: PluginFeed(fixture: PluginFixture.releasePlugins), releases: PluginReleaseFixture.feed())
        unread.releases.browse = PluginBrowseContext()
        try await ShellRenderTests.write(ThemeCanvas { PluginBrowsePage(context: unread) }, "plugins-browse-unread", theme: .console,
                                         to: folder, size: CGSize(width: 1100, height: 420))
        var refused = unread
        refused.releases.browse.location = "https://plugins.example.com/index.json"
        refused.releases.browse.phase = .failed("Agent Commander refused the index. Entry 3 has a field this version doesn’t read: trusted.")
        try await ShellRenderTests.write(ThemeCanvas { PluginBrowsePage(context: refused) }, "plugins-browse-refused", theme: .console,
                                         to: folder, size: CGSize(width: 1100, height: 420))
        var mismatch = PluginsContext(feed: PluginFeed(fixture: PluginUpdateFixture.plugins), releases: PluginReleaseFixture.catalogFeed())
        mismatch.releases.browse.failures["northwind.tide"] = "The index lists northwind.tide from northwind/commander-tide, but the release is acme.plant from northwind/commander-tide. Agent Commander discarded the release, and nothing was installed."
        try await ShellRenderTests.write(ThemeCanvas { PluginBrowsePage(context: mismatch) }, "plugins-browse-mismatch", theme: .console,
                                         to: folder, size: CGSize(width: 1100, height: 760))
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("plugins-browse-console.png").path))
    }
}
