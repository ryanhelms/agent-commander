import Foundation
import Testing
@testable import AgentCommander

// These feeds exercise automatic retries after EOF through the real service client.
// The plugin page case opens the second subscription its view makes after EOF.
extension ServiceEventStreamTests {
    private static func frame(_ value: some Encodable) throws -> String {
        let data = try JSONEncoder().encode(value)
        return "data: \(String(decoding: data, as: UTF8.self))\n\n"
    }

    @MainActor @Test func theAdapterCatalogReconnectsAndReplacesTheStagedVersion() async throws {
        func body(version: String) throws -> String {
            try Self.frame(["updates": [["adapterId": "codex", "currentVersion": "1.0.0", "availableVersion": version]]])
        }
        let server = try Server(.socket, body: body(version: "1.1.0"), secondBody: body(version: "1.2.0"))
        let client = server.client

        weak var observedFeed: AdapterUpdateFeed?
        var versionsAfterEOF: [[String]] = []
        let feed = AdapterUpdateFeed(connect: { client.watchAdapterUpdates() }, pause: { @MainActor _ in
            let model = try #require(observedFeed)
            #expect(model.link == .reconnecting)
            versionsAfterEOF.append(model.updates.map(\.availableVersion))
            if versionsAfterEOF.count == 2 { throw CancellationError() }
        })
        observedFeed = feed
        await feed.follow()

        #expect(versionsAfterEOF == [["1.1.0"], ["1.2.0"]])
        let request = "open /v1/catalog/notices/events"
        #expect(server.events == [request, request])
    }

    @MainActor @Test func theNoticeBusReconnectsAndReplacesThePluginNotice() async throws {
        func body(plugin: String) throws -> String {
            let notice = ContractNotice(action: .init(kind: .reviewStaged, label: "Review"), id: "plugins.staged:\(plugin)",
                                        kind: .pluginReleaseStaged, source: "plugins", subject: .init(plugin: plugin),
                                        text: "Staged.", title: "Update staged", tone: .focus)
            return try Self.frame(["notices": [notice]])
        }
        let server = try Server(.socket, body: body(plugin: "acme.jira"), secondBody: body(plugin: "acme.plant"))
        let client = server.client

        let feed = PluginUpdateFeed(api: PluginUpdateAPI(
            notices: { client.watchPluginNotices() }, checks: { [] }, check: { [] }
        ))
        var noticesAfterEOF: [[String]] = []
        await feed.follow(pause: { @MainActor _ in
            #expect(feed.link == .reconnecting)
            noticesAfterEOF.append(feed.notices.map(\.id))
            if noticesAfterEOF.count == 2 { throw CancellationError() }
        })

        #expect(noticesAfterEOF == [["plugins.staged:acme.jira"], ["plugins.staged:acme.plant"]])
        let request = "open /v1/notices/events"
        #expect(server.events == [request, request])
    }

    @MainActor @Test func theContributionMirrorReconnectsAndAcceptsALowerRevision() async throws {
        let before = ContributionMirrorTests.snapshot()
        let place = ContributionMirrorTests.place("acme.plant.line", title: "Line")
        let entry = ContributionMirrorTests.entry("acme.plant", "nav.places", place)
        let after = ContributionMirrorTests.snapshot([entry], revision: 0)
        let server = try Server(.socket, body: Self.frame(before), secondBody: Self.frame(after))
        let client = server.client

        weak var observedMirror: ContributionMirror?
        var snapshotsAfterEOF: [ContractContributionSnapshot] = []
        let mirror = ContributionMirror(connect: { client.watchContributions() }, pause: { @MainActor _ in
            let model = try #require(observedMirror)
            #expect(model.link == .offline)
            snapshotsAfterEOF.append(model.snapshot)
            if snapshotsAfterEOF.count == 2 { throw CancellationError() }
        })
        observedMirror = mirror
        await mirror.follow()

        #expect(snapshotsAfterEOF == [before, after])
        #expect(mirror.contributors == ["acme.plant 1.2.0"])
        let request = "open /v1/plugins/contributions/events"
        #expect(server.events == [request, request])
    }

    @Test func reopeningTheSamePluginPageReadsItsNewSourceData() async throws {
        let source = "qa.example.items"
        let before = ContractPageSource(dropped: 0, revision: 1, source: source, value: .init(lines: ["first"]))
        let after = ContractPageSource(dropped: 0, revision: 2, source: source, value: .init(lines: ["second"]))
        let server = try Server(.socket, body: "event: data\n" + Self.frame(before),
                                secondBody: "event: data\n" + Self.frame(after))
        let page = server.client.pluginPageAPI(plugin: "qa.example", page: "count/active")

        for expected in [before, after] {
            let (snapshots, error) = await Self.drain(page.events())
            #expect(snapshots.map(\.sources) == [[source: expected]])
            #expect(error as? PluginPageStream.Failure == .disconnected)
        }
        let request = "open /v1/plugins/qa.example/pages/count%2Factive/events"
        #expect(server.events == [request, request])
    }
}
