import Foundation
import Testing
@testable import AgentCommander

// A link to one knowledge item, and the versioned review it opens (#391):
//   1. The address is read exactly: a server, an item and an optional version, nothing else.
//   2. The link keeps its item and version on a cold start, where a tray request is still checked.
//   3. The window's selection holds the version, so Beside and Full read the same one, and a
//      close hands the keyboard back to the item's own row.
//   4. A named version that can't be read is said and never installed in place of the latest.
//   5. An unlisted item reads the same whether it is missing or hidden, with no action.

@MainActor @Suite struct TeamsKnowledgeLinkTests {
    static let server = TeamsSample.studio
    static let key = TeamsKey.make("k-1", on: TeamsSample.studio)
    static var plain: String { "agentcommander://teams/knowledge?server=\(server)&item=k-1" }
    static var versioned: String { plain + "&version=2" }

    // MARK: The address

    @Test func anExactAddressIsALink() throws {
        let link = try #require(TeamsKnowledgeLink(address: Self.versioned))
        #expect(link.server == Self.server && link.item == "k-1" && link.version == 2)
        #expect(try #require(TeamsKnowledgeLink(address: Self.plain)).version == nil)
        // The keys may come in any order, and the scheme and host in any case.
        #expect(TeamsKnowledgeLink(address: "AgentCommander://Teams/knowledge?version=2&item=k-1&server=\(Self.server)") == link)
        #expect(link.request == CommanderOpenRequest(place: TeamsPlace.knowledge, server: Self.server,
                                                     item: .knowledge("k-1", version: 2), isLink: true))
        // It is written one way and reads back the same.
        #expect(link.url?.absoluteString == Self.versioned)
        let odd = try #require(TeamsKnowledgeLink(server: "srv/home lab", item: "k&1=x#y", version: 12))
        #expect(TeamsKnowledgeLink(url: try #require(odd.url)) == odd)
        let largest = try #require(TeamsKnowledgeLink(server: Self.server, item: "k-1", version: .max))
        #expect(TeamsKnowledgeLink(url: try #require(largest.url)) == largest)
    }

    @Test func anythingElseIsNoLink() {
        let others = [
            // An install, a destination or any other key is never carried.
            Self.versioned + "&install=1", Self.plain + "&destination=~/x", Self.plain + "&token=t",
            // A repeated, missing or empty key.
            Self.versioned + "&version=3", "agentcommander://teams/knowledge?server=\(Self.server)",
            "agentcommander://teams/knowledge?item=k-1", "agentcommander://teams/knowledge?server=&item=k-1",
            "agentcommander://teams/knowledge",
            // A version that is not a positive whole number in plain digits is never read as "the latest".
            Self.plain + "&version=", Self.plain + "&version=0", Self.plain + "&version=-1", Self.plain + "&version=+2",
            Self.plain + "&version=02", Self.plain + "&version=2.0", Self.plain + "&version=latest",
            Self.plain + "&version=%20%32", Self.plain + "&version=\(Int.max)0",
            // Another place, mode, path or scheme, user info, a port and a fragment.
            "agentcommander://teams/groups?server=\(Self.server)&item=k-1",
            "agentcommander://network/knowledge?server=\(Self.server)&item=k-1",
            "agentcommander://teams/knowledge/k-1?server=\(Self.server)&item=k-1",
            "https://teams/knowledge?server=\(Self.server)&item=k-1",
            "agentcommander://user@teams/knowledge?server=\(Self.server)&item=k-1",
            "agentcommander://teams:80/knowledge?server=\(Self.server)&item=k-1",
            Self.plain + "#install",
            // Malformed percent-encoding, and an ID with a space at its end.
            "agentcommander://teams/knowledge?server=\(Self.server)&item=k%2",
            "agentcommander://teams/knowledge?server=\(Self.server)&item=k-1%20"
        ]
        for other in others {
            #expect(TeamsKnowledgeLink(address: other) == nil, "\(other)")
        }
        #expect(TeamsKnowledgeLink(server: Self.server, item: "k-1", version: 0) == nil)
        // The approval link's reader takes none of it, and this reader takes no approval link.
        #expect(NetworkApprovalLink(address: Self.versioned) == nil)
        #expect(TeamsKnowledgeLink(address: NetworkApprovalLinkTests.address) == nil)
    }

    // MARK: The router

    @Test func aLinkedItemAndVersionAreKeptOnAColdStart() throws {
        let request = try #require(TeamsKnowledgeLink(address: Self.versioned)).request
        // Nothing is listed yet. The item and its version are kept and marked as awaited.
        var asked = 0
        let cold = CommanderOpenCatalog(places: [TeamsPlace.knowledge]) { _, _ in asked += 1; return false }
        #expect(request.destination(in: cold) == CommanderOpenDestination(place: TeamsPlace.knowledge, server: Self.server,
                                                                           item: .knowledge("k-1", version: 2), isAwaited: true))
        // The catalog is never asked, so a hidden item opens exactly as a missing one.
        #expect(asked == 0)
        // A tray request is still checked, and dropped when unknown.
        let tray = CommanderOpenRequest(place: TeamsPlace.knowledge, server: Self.server, item: .knowledge("k-1"))
        #expect(tray.destination(in: cold) == CommanderOpenDestination(place: TeamsPlace.knowledge))
        // Where the navigation has no Knowledge place, the link's item is not kept.
        let elsewhere = CommanderOpenCatalog(places: [NetworkPlace.approvals]) { _, _ in false }
        #expect(request.destination(in: elsewhere).item == nil)
    }

    // MARK: The window's selection

    @Test func aLinkOpensTheNamedVersionAndInstallsNothing() async {
        let state = TeamsPagesState()
        state.selection.composer = .knowledge(server: Self.server)
        state.open(linkedKnowledge: Self.key, version: 2, grace: .milliseconds(30))
        #expect(state.selection.knowledge == Self.key && state.selection.knowledgeVersion == 2)
        #expect(state.selection.knowledgeLinked == TeamsLinkedKnowledge(key: Self.key))
        // One thing in the aside, and no confirmation: a link asks for nothing.
        #expect(state.selection.composer == nil && state.selection.confirming == nil)
        #expect(await NetworkPagesTests.eventually { state.selection.knowledgeLinked?.isSettled == true })
        #expect(state.selection.knowledgeVersion == 2)
    }

    @Test func anEarlierLinksWaitNeverSettlesALaterOne() async throws {
        let state = TeamsPagesState()
        state.open(linkedKnowledge: Self.key, version: 2, grace: .milliseconds(20))
        state.open(linkedKnowledge: Self.key, version: 2, grace: .seconds(60))
        try await Task.sleep(for: .milliseconds(80))
        #expect(state.selection.knowledgeLinked == TeamsLinkedKnowledge(key: Self.key))
    }

    @Test func theVersionStaysThroughBesideAndFullAndCloseReturnsToTheRow() {
        let state = TeamsPagesTests.preview(TeamsPlace.knowledge)
        TeamsPagesTests.send(state, .readVersion(2))
        #expect(state.state.selection.knowledgeReview.mode(for: Self.key) == .aside)
        // Changing how the item is shown changes nothing else.
        TeamsPagesTests.send(state, .showKnowledge(.full, item: Self.key))
        #expect(state.state.selection.knowledgeReview.mode(for: Self.key) == .full)
        #expect(state.state.selection.knowledge == Self.key && state.state.selection.knowledgeVersion == 2)
        TeamsPagesTests.send(state, .showKnowledge(.aside, item: Self.key))
        #expect(state.state.selection.knowledgeVersion == 2)
        // Another item's mode is its own.
        #expect(state.state.selection.knowledgeReview.mode(for: TeamsKey.make("k-2", on: Self.server)) == .aside)

        // Close, the named Back and Escape send the same intent: the row to return to is this item's.
        #expect(state.state.selection.knowledgeReview.returnTo == nil)
        TeamsPagesTests.send(state, .openKnowledge(nil))
        #expect(state.state.selection.knowledge == nil && state.state.selection.knowledgeVersion == nil)
        #expect(state.state.selection.knowledgeReview.returnTo?.id == Self.key)
        let first = state.state.selection.knowledgeReview.returnTo?.token

        // Opening another row asks for no return; closing it names that row, with a new token.
        let other = TeamsKey.make("k-2", on: Self.server)
        TeamsPagesTests.send(state, .openKnowledge(other))
        #expect(state.state.selection.knowledgeReview.returnTo?.id == Self.key)
        TeamsPagesTests.send(state, .openKnowledge(nil))
        #expect(state.state.selection.knowledgeReview.returnTo?.id == other)
        #expect(state.state.selection.knowledgeReview.returnTo?.token != first)

        // The Share form takes the aside without asking for a return.
        TeamsPagesTests.send(state, .openKnowledge(Self.key), .startShare(server: Self.server))
        #expect(state.state.selection.knowledge == nil && state.state.selection.knowledgeReview.returnTo?.id == other)
    }

    // MARK: The named version

    @Test func aNamedVersionThatCantBeReadIsNeverTheLatest() throws {
        var content = TeamsSample.content
        let item = try #require(content.item(Self.key)?.item)
        #expect(item.version == 3)
        // Read and held: it is the one shown, and the one an action takes.
        #expect(content.named(item, version: 2, on: Self.server) == .shown)
        #expect(content.reading(item, version: 2, on: Self.server).version == 2)
        #expect(content.named(item, version: nil, on: Self.server) == .shown && content.named(item, version: 3, on: Self.server) == .shown)
        // Missing: the latest is shown and said, and Install is off (`named != .shown`).
        #expect(content.named(item, version: 9, on: Self.server) == .missing(9))
        #expect(content.reading(item, version: 9, on: Self.server).version == 3)
        let missing = try #require(TeamsKnowledgePage.namedNote(.missing(9), versions: content.versions[Self.key] ?? .loading, latest: 3))
        #expect(missing.hasPrefix("This item has no version 9."))
        // Not read yet, or the read failed: looked for, and still never the latest.
        content.versions[Self.key] = nil
        #expect(content.named(item, version: 2, on: Self.server) == .looking(2))
        #expect(TeamsKnowledgePage.namedLamp(.looking(2), versions: .loading) == .waiting)
        #expect(TeamsKnowledgePage.namedLamp(.looking(2), versions: .failed("Offline.")) == .error)
        #expect(TeamsKnowledgePage.namedNote(.looking(2), versions: .failed("Offline."), latest: 3)?.contains("can’t be shown or installed") == true)
        #expect(TeamsKnowledgePage.namedNote(.shown, versions: .loading, latest: 3) == nil)
    }

    @Test func retryReadsOnlyTheOpenListedItemAndKeepsItsVersion() async {
        let window = TeamsPagesTests.preview(TeamsPlace.knowledge)
        let state = window.state
        let content = window.content
        var reads: [String] = []
        var actions = TeamsPageActions()
        actions.readVersionsAgain = { reads.append($0) }

        state.open(linkedKnowledge: Self.key, version: 2)
        state.send(.readVersionsAgain("\(Self.server)/missing"), in: content, through: actions, go: { _ in })
        state.send(.readVersionsAgain(Self.key), in: content, through: actions, go: { _ in })
        state.send(.readVersionsAgain(Self.key), in: content, through: actions, go: { _ in })
        #expect(await NetworkPagesTests.eventually { reads.count == 1 })
        #expect(reads == [Self.key])
        #expect(state.selection.knowledgeVersion == 2)

        state.send(.openKnowledge(nil), in: content, through: actions, go: { _ in })
        state.send(.readVersionsAgain(Self.key), in: content, through: actions, go: { _ in })
        await Task.yield()
        #expect(reads == [Self.key])
    }

    @Test func installTakesTheVersionBeingReadOrNothing() throws {
        let state = TeamsPagesTests.preview(TeamsPlace.knowledge)
        let content = state.content
        let latest = try #require(content.item(Self.key)?.item)
        let second = content.reading(latest, version: 2, on: Self.server)
        TeamsPagesTests.send(state, .readVersion(2), .askInstall(second, server: Self.server))
        guard case .install(let draft)? = state.state.selection.confirming else { Issue.record("no confirmation"); return }
        #expect(draft.reading == second && state.state.selection.knowledgeVersion == 2)
        #expect(TeamsKnowledgePage.versionChange(draft, latest: 3).map(\.value) == ["2. The latest is 3."])
        // Reading another version puts the confirmation away: it named the version it was asked for.
        TeamsPagesTests.send(state, .readVersion(nil))
        #expect(state.state.selection.confirming == nil)

        // At the moment of installing, the versions read again decide. The named version or nothing.
        let all = try #require(content.versions[Self.key]?.value)
        #expect(TeamsLiveMapper.confirmed(draft, versions: .loaded(all), listed: latest, serverName: "studio") == .install(second))
        let gone = TeamsLiveMapper.confirmed(draft, versions: .loaded(all.filter { $0.version != 2 }), listed: latest, serverName: "studio")
        #expect(gone == .refuse("Couldn’t find version 2 of relay-triage on studio any more. Nothing was installed."))
        // The versions can't be read: the library's latest is not installed in its place.
        guard case .refuse(let reason) = TeamsLiveMapper.confirmed(draft, versions: .failed("Offline."), listed: latest, serverName: "studio") else {
            Issue.record("the latest was installed in place of version 2"); return
        }
        #expect(reason.hasSuffix("Nothing was installed."))
        // The latest itself still installs from the library's row when the versions can't be read.
        TeamsPagesTests.send(state, .askInstall(latest, server: Self.server))
        guard case .install(let current)? = state.state.selection.confirming else { Issue.record("no confirmation"); return }
        #expect(TeamsLiveMapper.confirmed(current, versions: .failed("Offline."), listed: latest, serverName: "studio") == .install(latest))
        #expect(TeamsKnowledgePage.versionChange(current, latest: 3).isEmpty)
    }

    @Test func versionsAreReadOnlyForAnItemALibraryLists() {
        let listed: (String, String) -> Bool = { id, server in id == "k-1" && server == Self.server }
        #expect(TeamsPagesLiveState.readsVersions(of: Self.key, listed: listed))
        #expect(!TeamsPagesLiveState.readsVersions(of: TeamsKey.make("k-9", on: Self.server), listed: listed))
        #expect(!TeamsPagesLiveState.readsVersions(of: TeamsKey.make("k-1", on: "srv-other"), listed: listed))
        #expect(!TeamsPagesLiveState.readsVersions(of: "k-1", listed: listed))
    }

    // MARK: What the review says

    @Test func anUnlistedLinkedItemLooksThenIsNotFound() {
        func made(_ linked: TeamsLinkedKnowledge?, version: Int? = 2, serverName: String? = "studio") -> TeamsUnlistedKnowledge {
            .make(key: Self.key, version: version, linked: linked, serverName: serverName)
        }
        let waiting = TeamsLinkedKnowledge(key: Self.key)
        let settled = TeamsLinkedKnowledge(key: Self.key, isSettled: true)

        #expect(made(waiting).phase == .looking && made(waiting).stateText == "Looking")
        #expect(made(waiting).text == "Looking for version 2 of this item in the library on studio…")
        #expect(made(waiting, version: nil).text == "Looking for this item in the library on studio…")

        // Then not found: one sentence for gone, never existed or not shared, whatever the version.
        let missing = made(settled)
        #expect(missing.phase == .notFound && missing.stateText == "Not found")
        #expect(missing.text == made(settled, version: nil).text && missing.text.hasPrefix("studio lists no item with this ID for you."))
        // Only the link's own IDs are shown.
        #expect(missing.facts.map(\.value) == ["k-1", "2", Self.server])
        #expect(made(settled, version: nil).facts.map(\.label) == ["Item", "Server"])
        // A server that isn't saved says so, looking or not, and names no other server.
        for linked in [waiting, settled] {
            #expect(made(linked, serverName: nil).text.hasPrefix("None of your servers is the one this link names."))
        }

        // An item opened from the library that then left it reads as before, with no IDs.
        let gone = made(nil)
        #expect(gone.phase == .gone && gone.stateText == nil && gone.facts.isEmpty)
        #expect(gone.text == "This item is no longer shared with you.")
        // A link to another item doesn't make this one linked.
        #expect(made(TeamsLinkedKnowledge(key: TeamsKey.make("k-2", on: Self.server), isSettled: true)).phase == .gone)
    }
}
