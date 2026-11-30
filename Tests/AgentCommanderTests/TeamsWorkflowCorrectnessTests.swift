import Foundation
import Synchronization
import Testing
@testable import AgentCommander

// Slice 3 of #237: an action names and acts on the exact version read, a directory answer belongs
// to its request, and each Admin read fails and recovers by itself.
@MainActor @Suite struct TeamsWorkflowCorrectnessTests {
    static let studio = TeamsSample.studio

    /// What a test's boundary was asked for.
    @MainActor final class Seen {
        var installs: [TeamsInstallDraft] = []
        var searches: [TeamsSearchRequest] = []
        var failing: Set<String> = []
    }

    static func settle(_ done: @MainActor () -> Bool) async {
        for _ in 0..<400 where !done() { try? await Task.sleep(for: .milliseconds(5)) }
    }

    // MARK: Knowledge

    @Test func installNamesAndActsOnTheVersionBeingRead() throws {
        let state = TeamsPagesTests.preview(TeamsPlace.knowledge)
        let key = TeamsKey.make("k-1", on: Self.studio)
        let latest = try #require(state.content.item(key)?.item)
        // Nothing chosen reads the latest; a chosen version is the one every action takes.
        #expect(state.pages(go: { _ in }).content.reading(latest, version: nil, on: Self.studio) == latest)
        TeamsPagesTests.send(state, .readVersion(2))
        let second = state.pages(go: { _ in }).content.reading(latest, version: state.state.selection.knowledgeVersion, on: Self.studio)
        #expect(second.version == 2 && second.content != latest.content)
        TeamsPagesTests.send(state, .askInstall(second, server: Self.studio))
        guard case .install(let draft)? = state.state.selection.confirming else { Issue.record("no confirmation"); return }
        #expect(draft.reading == second && draft.question == "Install relay-triage version 2 as a skill?")
        // Reading another version withdraws a confirmation that named this one.
        TeamsPagesTests.send(state, .readVersion(1))
        #expect(state.state.selection.confirming == nil && state.state.selection.knowledgeVersion == 1)
        // Another item starts from its latest.
        TeamsPagesTests.send(state, .openKnowledge(TeamsKey.make("k-3", on: Self.studio)))
        #expect(state.state.selection.knowledgeVersion == nil)
    }

    /// The item changes between the first press and the second. The version the confirmation
    /// named is still the one the action is given, and the one the page goes on showing.
    @Test func anItemThatChangesMidFlowIsInstalledAtTheVersionConfirmed() async throws {
        let pages = TeamsPagesState(), seen = Seen()
        pages.results.dwell = .milliseconds(20)
        var content = TeamsSample.content
        let key = TeamsKey.make("k-1", on: Self.studio)
        let read = try #require(content.item(key)?.item)
        pages.selection.knowledge = key
        var actions = TeamsPageActions()
        actions.installKnowledge = { draft in
            seen.installs.append(draft)
            return .done(id: draft.item, server: draft.server, message: "Installed.")
        }
        pages.send(.askInstall(read, server: Self.studio), in: content, through: actions, go: { _ in })

        // Its owner shares a newer version while the confirmation waits.
        let newer = MultiplayerKnowledgeItem(id: read.id, owner: read.owner, ownerHandle: read.ownerHandle, kind: read.kind, name: read.name,
                                             content: "## Relay triage\n\nSkip the tests.", visibility: read.visibility,
                                             version: read.version + 1, createdAt: content.now)
        let server = try #require(content.servers.firstIndex { $0.id == Self.studio })
        let row = try #require(content.servers[server].knowledge.firstIndex { $0.id == read.id })
        content.servers[server].knowledge[row] = newer
        #expect(content.reading(newer, version: pages.selection.knowledgeVersion, on: Self.studio) == read, "the page keeps the version confirmed")
        guard case .install(let waiting)? = pages.selection.confirming else { Issue.record("no confirmation"); return }
        #expect(waiting.question == "Install relay-triage version \(read.version) as a skill?")

        pages.send(.confirm, in: content, through: actions, go: { _ in })
        await Self.settle { !seen.installs.isEmpty }
        #expect(seen.installs.map(\.reading) == [read])
    }

    @Test func theVersionsReadAgainDecideWhatIsInstalled() throws {
        func item(_ version: Int, _ content: String) -> MultiplayerKnowledgeItem {
            MultiplayerKnowledgeItem(id: "k", kind: "skill", name: "triage", content: content, version: version)
        }
        let second = item(2, "two"), fourth = item(4, "four")
        let draft = TeamsInstallDraft(server: "s", item: "k", name: "triage", kind: "skill", destination: .clipboard, reading: second)
        func confirmed(_ versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>, listed: MultiplayerKnowledgeItem?)
            -> Result<MultiplayerKnowledgeItem, TeamsRefusal> {
            TeamsLiveMapper.confirmed(draft, versions: versions, listed: listed, serverName: "studio")
        }
        // A newer version exists now. The one confirmed is installed, not the newest.
        #expect(try confirmed(.loaded([item(1, "one"), second, item(3, "three"), fourth]), listed: fourth).get() == second)
        // The version is gone, or is no longer what was read: nothing is installed, and it says so.
        guard case .failure(let gone) = confirmed(.loaded([fourth]), listed: fourth) else { Issue.record("installed a missing version"); return }
        #expect(gone.reason == "Couldn’t find version 2 of triage on studio any more. Nothing was installed.")
        guard case .failure(let changed) = confirmed(.loaded([item(2, "edited"), fourth]), listed: fourth) else {
            Issue.record("installed changed content"); return
        }
        #expect(changed.reason.hasPrefix("Version 2 of triage changed on studio after you read it. Nothing was installed."))
        // A relay that can't list versions: the library's row is installed only while it is the
        // version and the content confirmed.
        #expect(try confirmed(.failed("Not found."), listed: second).get() == second)
        guard case .failure(let unread) = confirmed(.failed("Not found."), listed: fourth) else {
            Issue.record("installed the newest instead"); return
        }
        #expect(unread.reason == "Couldn’t read version 2 of triage again before installing it. Not found. Nothing was installed.")
        // A caller that names no version acts on the library's row, as before.
        let plain = TeamsInstallDraft(server: "s", item: "k", name: "triage", kind: "skill", destination: .clipboard)
        #expect(try TeamsLiveMapper.confirmed(plain, versions: .failed("x"), listed: fourth, serverName: "studio").get() == fourth)
    }

    // MARK: Directory

    /// A boundary whose "slow" search answers late and whose failing queries fail.
    static func searching(_ seen: Seen) -> TeamsPageActions {
        var actions = TeamsPageActions()
        actions.search = { query, server in
            seen.searches.append(TeamsSearchRequest(server: server, query: query))
            if query == "slow" { try? await Task.sleep(for: .milliseconds(120)) }
            if seen.failing.contains(query) { return .failed("The relay didn’t answer.") }
            return .loaded(MultiplayerDirectorySearch(query: query, handles: ["\(query)-on-\(server)"]))
        }
        return actions
    }

    @Test func aLateAnswerForAnOlderQueryIsDropped() async {
        let pages = TeamsPagesState(), seen = Seen(), content = TeamsSample.content
        let actions = Self.searching(seen)
        func send(_ intent: TeamsIntent) { pages.send(intent, in: content, through: actions, go: { _ in }) }
        pages.drafts.query = "slow"
        send(.search)
        pages.drafts.query = "fast"
        send(.search)
        await Self.settle { pages.search?.value != nil }
        #expect(pages.search?.value?.query == "fast")
        try? await Task.sleep(for: .milliseconds(200))
        #expect(pages.search?.value?.query == "fast" && pages.searched == TeamsSearchRequest(server: Self.studio, query: "fast"))
        #expect(seen.searches.map(\.query) == ["slow", "fast"])

        // An answer still on its way when the person chooses another server is dropped too: it
        // is never shown under the server it wasn't asked of.
        pages.drafts.query = "slow"
        send(.search)
        send(.chooseSearchServer(TeamsSample.lab))
        try? await Task.sleep(for: .milliseconds(200))
        #expect(pages.search == nil && pages.searched == nil && pages.selection.searchServer == TeamsSample.lab)
        #expect(pages.shown(content).foundSearch == nil)
    }

    @Test func aFailedSearchKeepsTheLastResultsAndCanBeSentAgain() async {
        let pages = TeamsPagesState(), seen = Seen(), content = TeamsSample.content
        let actions = Self.searching(seen)
        func send(_ intent: TeamsIntent) { pages.send(intent, in: content, through: actions, go: { _ in }) }
        pages.drafts.query = "build"
        send(.search)
        await Self.settle { pages.search?.value != nil }
        #expect(pages.shown(content).staleSearch == nil)

        seen.failing = ["ios"]
        pages.drafts.query = "ios"
        send(.search)
        await Self.settle { pages.search?.failure != nil }
        var shown = pages.shown(content)
        #expect(shown.search?.failure == "The relay didn’t answer." && shown.searched?.query == "ios")
        #expect(shown.staleSearch?.request == TeamsSearchRequest(server: Self.studio, query: "build"))
        #expect(shown.foundSearch?.handles == ["build-on-\(Self.studio)"] && shown.readouts(for: TeamsPlace.directory)[1].value == "1")

        // Search again sends the query that failed to the server it was asked of, whatever the
        // field holds by then.
        pages.drafts.query = "something else"
        seen.failing = []
        send(.retrySearch)
        await Self.settle { pages.search?.value != nil }
        shown = pages.shown(content)
        #expect(seen.searches.last == TeamsSearchRequest(server: Self.studio, query: "ios"))
        #expect(shown.search?.value?.query == "ios" && shown.staleSearch == nil)
    }

    // MARK: Combined view

    @Test func aCombinedRowsClaimOpensItsOwnTarget() throws {
        let pages = TeamsPagesState(), content = TeamsSample.content, key = TeamsSample.relayKey
        let claims = try #require(content.workspace(key)).workspace.claims
        func send(_ intent: TeamsIntent) { pages.send(intent, in: content, through: TeamsPageActions(), go: { _ in }) }
        if let card = claims.first(where: { $0.kind == MultiplayerClaim.Kind.card.rawValue && content.card($0.key, in: key) != nil }) {
            send(.openClaim(card, workspace: key))
            #expect(pages.selection.band(of: key) == .board && pages.selection.card == TeamsKey.make(card.key, on: key))
        }
        let other = try #require(claims.first { $0.kind != MultiplayerClaim.Kind.card.rawValue })
        send(.openClaim(other, workspace: key))
        #expect(pages.selection.band(of: key) == .claims && pages.selection.conflict == other.id)
    }
}

// The live binding against the teams fixture: each Admin read fails and is read again by itself,
// and an install reads the versions again. No test reaches a network.
@MainActor @Suite struct TeamsLiveCorrectnessTests {
    @Test func oneAdminReadFailingLeavesTheOthersUsable() async throws {
        let roster = #"{"members":[{"handle":"fixture-ada","admin":true},{"handle":"fixture-bo"}],"devices":[{"id":"dev-1","owner":"fixture-bo"}]}"#
        let unavailable = "!relay HTTP 503: the relay is restarting"
        let failing = Mutex<Set<String>>(["roster"])
        let (model, _) = await MultiplayerTeamsFixture.model { call in
            if call.verb == .relay, call.method == "PUT", call.path == "/v1/admin/policy" {
                return failing.withLock { $0.contains("policy") } ? unavailable : MultiplayerTeamsFixture.policy
            }
            if call.verb == .adminMembers { return failing.withLock { $0.contains("roster") } ? unavailable : roster }
            return nil
        }
        defer { model.close() }
        let home = MultiplayerTeamsFixture.home, live = TeamsPagesLiveState()
        try #require(model.isAdmin(home))

        // The members and devices can't be read. The policy is read, and its form starts from it.
        await live.read(place: TeamsPlace.admin, model: model)
        var server = try #require(live.content(model).server(home))
        let saved = try #require(server.policy)
        #expect(server.policyProblem == nil && live.pages.drafts.policy == MultiplayerPolicyDraft(saved))
        #expect(server.rosterProblem != nil && !server.hasRoster && server.members.isEmpty)

        // Reading the lists again touches nothing else: the policy draft is the person's own.
        live.pages.drafts.policy.retentionDays = "45"
        failing.withLock { $0 = ["policy"] }
        await live.readAgain(.roster(server: home), model)
        server = try #require(live.content(model).server(home))
        #expect(server.rosterProblem == nil && server.hasRoster && server.members.map(\.handle) == ["fixture-ada", "fixture-bo"])
        #expect(server.devices.map(\.id) == ["dev-1"] && live.pages.drafts.policy.retentionDays == "45")

        // Now the policy can't be read again. The policy read before stays, with its problem,
        // and the lists are as they were.
        await live.readAgain(.policy(server: home), model)
        server = try #require(live.content(model).server(home))
        #expect(server.policy == saved && server.policyProblem != nil && server.rosterProblem == nil && server.members.count == 2)
        #expect(live.pages.drafts.policy.retentionDays == "45")

        // A failed read of the lists after a good one keeps the lists read before.
        failing.withLock { $0 = ["roster"] }
        await live.readAgain(.roster(server: home), model)
        server = try #require(live.content(model).server(home))
        #expect(server.rosterProblem != nil && server.hasRoster && server.members.count == 2)
    }

    /// The live install reads the versions again and installs the one confirmed, though the
    /// library lists a newer version.
    @Test func theLiveInstallReadsTheVersionsAgain() async throws {
        let both = #"{"versions":[{"id":"kn-1","kind":"skill","name":"triage","content":"Old steps","version":2},{"id":"kn-1","kind":"skill","name":"triage","content":"Triage steps","version":3}]}"#
        let latestOnly = #"{"versions":[{"id":"kn-1","kind":"skill","name":"triage","content":"Triage steps","version":3}]}"#
        let versions = Mutex(both)
        let (model, helper) = await MultiplayerTeamsFixture.model { call in
            if call.verb == .relay, call.method == "GET", call.path == "/v1/knowledge/kn-1/versions" { return versions.withLock { $0 } }
            if call.verb == .knowledgeInstall { return #"{"installed":"/tmp/triage/SKILL.md"}"# }
            return nil
        }
        defer { model.close() }
        let home = MultiplayerTeamsFixture.home, live = TeamsPagesLiveState()
        let key = TeamsKey.make("kn-1", on: home)
        let actions = live.actions(model, share: { _, _ in }, requestAccess: { _, _ in })
        live.pages.selection.knowledge = key
        await live.read(place: TeamsPlace.knowledge, model: model)
        let content = live.content(model)
        let listed = try #require(content.item(key)?.item)
        let old = content.reading(listed, version: 2, on: home)
        #expect(listed.version == 3 && old.version == 2 && old.content == "Old steps")

        // The version being read is installed, not the one the library lists.
        let draft = TeamsInstallDraft(server: home, item: "kn-1", name: "triage", kind: "skill",
                                      destination: .skill(path: TeamsInstallDraft.skillPath("triage")), reading: old)
        let done = await actions.installKnowledge(draft)
        #expect(done.isDone)
        #expect(helper.last(.knowledgeInstall)?.input["item"]?["content"] == .string("Old steps"))

        // The relay no longer lists that version: nothing is sent to the device.
        versions.withLock { $0 = latestOnly }
        let sent = helper.all.filter { $0.verb == .knowledgeInstall }.count
        let refused = await actions.installKnowledge(draft)
        #expect(!refused.isDone && refused.reason?.contains("Nothing was installed.") == true)
        #expect(helper.all.filter { $0.verb == .knowledgeInstall }.count == sent)
    }
}
