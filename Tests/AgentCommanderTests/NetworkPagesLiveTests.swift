import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The live network pages own what they show. Opening a page, reading a thread or the audit log,
// posting, and revoking go through the network model's calls that name their target, and none of
// them moves the tray's route. Run against the network fixture, each test with a state file of its own.
//
//     NETWORK_LIVE_RENDER_DIR=design/demos/main-window-4 swift test --filter NetworkPagesLive
//
// also writes the pages with a hosted composer open, at 1280 x 800.

let networkLiveRenderDirectory = ProcessInfo.processInfo.environment["NETWORK_LIVE_RENDER_DIR"]

@MainActor @Suite(.serialized) struct NetworkPagesLiveTests {
    static let home = MultiplayerFixesTests.home

    static func pages(_ model: MultiplayerModel, _ state: NetworkPagesLiveState) -> (intents: LiveNetworkIntents, actions: NetworkPagesActions) {
        let intents = LiveNetworkIntents(model: model, state: state, go: { _ in })
        return (intents, intents.actions(openPanel: nil))
    }

    /// Waits until a read or an action the page started has ended.
    static func settle(_ model: MultiplayerModel, until done: @MainActor () -> Bool) async {
        for _ in 0..<200 where !done() || model.isBusy { try? await Task.sleep(for: .milliseconds(25)) }
    }

    @Test func openingAndReadingNeverMovesTheTray() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-read")
        defer { model.close() }
        let ui = CockpitPresentationState()
        let state = NetworkPagesLiveState()
        let sessions = Self.window(model, pages: state)
        let (intents, actions) = Self.pages(model, state)
        func open(_ place: String, _ item: CommanderOpenRequest.Item, on server: String) {
            sessions.openWindowRequest(.init(place: place, server: server, item: item), in: ui)
            #expect(ui.shellPlace == place)
        }
        // The tray is on a form the person is filling in.
        model.startAddServer()
        let tray = model.route

        let handoff = try #require(model.share.allHandoffs.first)
        open(NetworkPlace.handoffs, .handoff(request: handoff.item.request), on: handoff.server)
        let route = MultiplayerTrayRoute.share(handoff.server, .handoffDetail(request: handoff.item.request))
        #expect(state.route == route)
        open(NetworkPlace.handoffs, .handoff(request: handoff.item.request), on: "unknown-server")
        #expect(state.route == route)

        open(NetworkPlace.threads, .thread(request: handoff.item.request, title: handoff.item.title), on: handoff.server)
        #expect(state.thread == .loading)
        await Self.settle(model) { state.thread != .loading }
        #expect(state.thread.value != nil)

        open(NetworkPlace.audit, .audit(resource: ""), on: Self.home)
        await Self.settle(model) { state.audit != .loading }
        #expect(state.audit.value != nil)

        intents.openServer(Self.home)
        #expect(state.route == .server(Self.home) && state.nickname == model.server(Self.home)?.name)
        actions.openApproval("ap-3", Self.home)
        actions.close()
        #expect(state.route == .home)

        // The page's content is the window's own route, and the tray never moved.
        let content = NetworkPagesContent(model: model, state: state)
        #expect(content.route == .home && content.audit == state.audit)
        #expect(model.route == tray)
    }

    private static func window(_ model: MultiplayerModel, pages: NetworkPagesLiveState = NetworkPagesLiveState()) -> WindowSessions {
        let sessions = WindowSessions()
        sessions.install(NetworkWindowSession.live(model: model, pages: pages, workerIDs: { [] }, showPanel: {}),
                         for: NetworkSystemPlugin.pluginID)
        return sessions
    }

    @Test func eachNetworkWindowOwnsOneViewerAndLeavesOtherViewersOpen() {
        let model = MultiplayerModel(client: nil)
        let first = Self.window(model)
        let second = Self.window(model)

        model.open()
        first.setNetworkVisible(true)
        first.setNetworkVisible(true)
        second.setNetworkVisible(true)
        #expect(model.viewers == 3)

        first.setNetworkVisible(false)
        first.setNetworkVisible(false)
        #expect(model.viewers == 2)
        first.setNetworkVisible(true)
        #expect(model.viewers == 3)

        second.setNetworkVisible(false)
        first.setNetworkVisible(false)
        #expect(model.viewers == 1)
        model.close()
        #expect(model.viewers == 0)
    }

    @Test func shareMenusUseTheWindowNetworkModelAndRequireAnExactTarget() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-share-menu")
        defer { model.close() }
        let available = Self.window(model)
        let unavailable = Self.window(MultiplayerModel(client: nil))
        #expect(SystemPlugins.networkRepositoryShare(path: "/fixture/repo", name: "Repo", in: available) != nil)
        #expect(SystemPlugins.networkWorkerShare(id: "worker-1", name: "Worker", in: available) != nil)
        #expect(SystemPlugins.networkRepositoryShare(path: "", name: "Repo", in: available) == nil)
        #expect(SystemPlugins.networkWorkerShare(id: "", name: "Worker", in: available) == nil)
        #expect(SystemPlugins.networkRepositoryShare(path: "/fixture/repo", name: "Repo", in: unavailable) == nil)
        #expect(SystemPlugins.networkWorkerShare(id: "worker-1", name: "Worker", in: unavailable) == nil)
    }

    @Test func teamsGrantOpensSharedOnlyInItsOwningWindow() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-teams-grant")
        defer { model.close() }
        let own = NetworkPagesLiveState()
        let other = NetworkPagesLiveState()
        let session = try #require(Self.window(model, pages: own).networkSession)
        let otherSession = try #require(Self.window(model, pages: other).networkSession)
        let resource = try #require(model.session(Self.home)?.status?.resources.first?.id)

        model.startAddServer()
        let tray = model.route
        let original = model.share.grantDraft
        #expect(otherSession.shareTeamsResource(resource, on: "unknown-server") == nil)
        #expect(model.share.grantDraft == original)
        #expect(other.selection.grant == nil)

        #expect(session.shareTeamsResource(resource, on: Self.home) == NetworkPlace.shared)
        #expect(model.share.grantDraft.server == Self.home)
        #expect(model.share.grantDraft.resourceID == resource)
        #expect(model.share.grantDraft.approval == .ask)
        #expect(own.selection.grant == Self.home)
        #expect(other.selection.grant == nil)
        #expect(model.route == tray)
    }

    @Test func remoteWallFocusKeysFollowTheWindowsOwnNetworkState() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-remote-wall")
        defer { model.close() }

        let live = Self.window(model)
        let workers = model.share.remoteWorkers
        try #require(workers.count > 1)
        #expect(SystemPlugins.remoteWallWorkerIDs(in: live) == workers.map(\.id))

        var fixedWall = WallLiveWork()
        fixedWall.remoteWorkers = Array(workers.reversed())
        let fixed = WindowSessions.values(wall: fixedWall)
        #expect(SystemPlugins.remoteWallWorkerIDs(in: fixed) == fixedWall.remoteWorkers.map(\.id))
        #expect(SystemPlugins.remoteWallWorkerIDs(in: WindowSessions()).isEmpty)
    }

    @Test func inboxAndWallApprovalLinksOpenTheWindowsExactReview() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-inbox")
        defer { model.close() }
        let pages = NetworkPagesLiveState()
        let sessions = Self.window(model, pages: pages)

        model.startAddServer()
        let tray = model.route
        let waiting = model.share.waitingApprovals
        let pending = try #require(waiting.first)
        #expect(sessions.openNetworkInboxSource(LiveShell.id(pending)) == NetworkPlace.approvals)
        #expect(pages.route == .share(pending.server, .approval(pending.item.id)))

        // The same approval ID can occur on a different server. The wall supplies its own server.
        let other = "other-server"
        #expect(NetworkWindowSession.openApproval(pending.item.id, on: other, in: sessions.networkSession) == NetworkPlace.approvals)
        let review = MultiplayerTrayRoute.share(other, .approval(pending.item.id))
        #expect(pages.route == review)

        #expect(sessions.openNetworkInboxSource("access:\(pending.server)/request") == NetworkPlace.approvals)
        #expect(sessions.openNetworkInboxSource("friend:\(pending.server)/request") == NetworkPlace.people)
        #expect(sessions.openNetworkInboxSource("approval:\(pending.server)/") == nil)
        #expect(sessions.openNetworkInboxSource("Q-021") == nil)
        #expect(pages.route == review)
        #expect(model.share.waitingApprovals == waiting)
        #expect(model.route == tray)

        // The shell can still navigate to the source place without a live Network session.
        #expect(WindowSessions().openNetworkInboxSource(LiveShell.id(pending)) == NetworkPlace.approvals)
    }

    @Test func inboxAnswersResolveTheExactServerAndRetainOnlyFriendOutcomes() async throws {
        var snapshot = ShellLiveTests.inboxNetwork
        let approval = try #require(snapshot.approvals.first)
        let otherServer = "srv-lab"
        let duplicate = MultiplayerPending(server: otherServer, item: approval.item)
        snapshot.approvals.append(duplicate)
        let access = try #require(snapshot.access.first)
        let friend = try #require(snapshot.friendRequests.first)
        var approvalCalls: [String] = []
        var reviewCalls: [String] = []
        var friendCalls: [String] = []
        let sessions = WindowSessions.values(networkInbox: snapshot, actions: ShellNetworkActions(
            answers: NetworkPageActions(
                acceptFriend: { request, server in
                    friendCalls.append("\(server)/\(request.id)")
                    return .done(id: request.id, server: server, message: nil)
                },
                decide: { approval, server, approve in
                    approvalCalls.append("\(server)/\(approval.id)/\(approve)")
                    return .failed(id: approval.id, server: server, reason: "Approval refused.")
                }),
            reviewAccess: { pending in
                reviewCalls.append(pending.id)
                return true
            }))

        let otherWindow = WindowSessions.values(networkInbox: ShellLiveTests.inboxNetwork)
        let now = ShellLiveTests.now
        let duplicateID = LiveShell.id(duplicate)
        #expect(sessions.inboxContributions(at: now).first { $0.id == duplicateID }?.expiresIn == 700)
        #expect(sessions.inboxContributions(at: now.addingTimeInterval(4)).first { $0.id == duplicateID }?.expiresIn == 696)
        #expect(sessions.inboxContributionDetail(for: duplicateID)?.identity.contains { $0.value == "lab" } == true)
        #expect(otherWindow.inboxContributions(at: now).contains { $0.id == duplicateID } == false)
        #expect(otherWindow.inboxContributionDetail(for: duplicateID) == nil)
        #expect(sessions.network.pendingApprovalCount == 3 && otherWindow.network.pendingApprovalCount == 2)

        guard case let .submit(approvalHold, submitApproval) = sessions.networkInboxDecision(
            LiveShell.id(duplicate), kind: .networkApproval, decision: .startRequested
        ) else { Issue.record("Expected an approval submission"); return }
        #expect(approvalHold == nil)
        #expect(approvalCalls.isEmpty)
        #expect(await submitApproval() == .failed(id: approval.item.id, server: otherServer, reason: "Approval refused."))
        #expect(approvalCalls == ["\(duplicate.id)/true"])

        guard case let .open(place) = sessions.networkInboxDecision(
            LiveShell.id(access), kind: .accessRequest, decision: .inReview
        ) else { Issue.record("Expected the grant review"); return }
        #expect(place == NetworkPlace.approvals)
        #expect(reviewCalls == [access.id])

        guard case let .submit(friendHold, submitFriend) = sessions.networkInboxDecision(
            LiveShell.id(friend), kind: .friendRequest, decision: .accepted
        ) else { Issue.record("Expected a friend answer"); return }
        #expect(friendHold == MultiplayerShareModel.answeredHold)
        #expect(await submitFriend() == .done(id: friend.request.id, server: friend.server, message: nil))
        #expect(friendCalls == [friend.id])

        if case .some = sessions.networkInboxDecision(LiveShell.id(friend), kind: .friendRequest, decision: .declined) {
            Issue.record("A fixture without a decline action must not submit")
        }
        if case .some = sessions.networkInboxDecision(LiveShell.id(duplicate), kind: .accessRequest, decision: .inReview) {
            Issue.record("A different request kind must not open a grant")
        }
        #expect(reviewCalls == [access.id])
    }

    @Test func aCommentIsPostedToTheThreadTheWindowHasOpen() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-comment")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (_, actions) = Self.pages(model, state)
        let tray = model.route
        let handoff = try #require(model.share.allHandoffs.first)
        actions.openThread(handoff.item.request, handoff.item.title, handoff.server)
        await Self.settle(model) { state.thread != .loading }
        let before = try #require(state.thread.value).comments.count

        state.comment = "Checked from the main window."
        #expect(NetworkPagesContent(model: model, state: state).canComment)
        actions.postComment()
        await Self.settle(model) { state.comment.isEmpty && (state.thread.value?.comments.count ?? 0) > before }
        #expect(state.comment.isEmpty)
        #expect(state.thread.value?.comments.count == before + 1)
        #expect(model.route == tray)
    }

    @Test func threadsListsWhatTheNetworkSaysYouTakePartIn() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-threads")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (intents, _) = Self.pages(model, state)
        // Only the viewer's authoritative Threads list supplies rows.
        #expect(NetworkPagesContent(model: model, state: state).threadRows.isEmpty)
        intents.readThreads()
        await Self.settle(model) { state.threadLists[Self.home] != nil }
        let listed = try #require(state.threadLists[Self.home]?.rows)
        let rows = NetworkPagesContent(model: model, state: state).threadRows
        #expect(!listed.isEmpty && !rows.isEmpty)
        // Received requests and consults are there, which the model's own lists never held.
        #expect(rows.contains { $0.kind == .received } == listed.contains { $0.direction == .received })
        #expect(rows.allSatisfy { !$0.request.isEmpty && !$0.title.isEmpty })
    }

    /// A row that was answered stays for a moment with its outcome, and is no longer counted.
    @Test func anAnsweredApprovalShowsItsOutcomeAndLeavesTheCount() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-answer")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let waiting = model.share.waitingApprovals.count
        let pending = try #require(model.share.waitingApprovals.first)
        #expect(ShellNetwork(model: model).pendingApprovalCount == waiting)
        _ = await model.decide(pending.item, on: pending.server, approve: false)
        let content = NetworkPagesContent(model: model, state: state)
        let key = NetworkActionResult.key(.approval, pending.item.id, on: pending.server)
        if let row = content.approvalRows.first(where: { $0.approval.id == pending.item.id }) {
            // Held: the row says how it came out.
            #expect(row.answer == .denied && content.answered[key] == .denied)
        }
        #expect(ShellNetwork(model: model).pendingApprovalCount == waiting - 1)
        #expect(content.readouts(for: NetworkPlace.approvals).first { $0.id == "approvals" }?.value == "\(waiting - 1)")
    }

    /// The model takes one action at a time. Two answers pressed together both go through: the
    /// second waits its turn instead of being refused.
    @Test func aSecondAnswerWaitsItsTurn() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-queue")
        defer { model.close() }
        let approval = try #require(model.share.waitingApprovals.first)
        let friend = try #require(NetworkInboxSnapshot(model: model).friendRequests.first)

        // Sent straight to the model, the second is refused while the first runs.
        let actions = NetworkPageActions.live(model, queue: NetworkAnswerQueue())
        let first = Task { @MainActor in await actions.decide(approval.item, approval.server, true) }
        let second = Task { @MainActor in await actions.acceptFriend(friend.request, friend.server) }
        let results = [await first.value, await second.value]
        let refused = results.compactMap { $0.reason }
        #expect(refused.isEmpty, "\(refused)")
        #expect(results.count == 2 && model.share.waitingApprovals.contains { $0.id == approval.id } == false)
    }

    /// An answer that can't get its turn is sent anyway, and the model's own sentence says why.
    @Test func anAnswerThatCannotWaitSaysWhy() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-queue-busy")
        defer { model.close() }
        let queue = NetworkAnswerQueue()
        queue.patience = .milliseconds(1)
        var sent = 0
        let result = await queue.send(on: model) {
            sent += 1
            return .failed(id: "ap", server: Self.home, reason: model.notSent("Couldn’t deny the request."))
        }
        #expect(sent == 1 && result.reason?.hasPrefix("Couldn’t deny the request.") == true)
    }

    @Test func aGrantIsRevokedByValueAndTheRowSaysHowItEnded() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-revoke")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (_, actions) = Self.pages(model, state)
        let tray = model.route
        let grants = try #require(model.session(Self.home)?.status?.grants)
        let grant = try #require(grants.first)
        let revoke = try #require(actions.revoke)
        revoke(grant, Self.home)
        let key = NetworkActionResult.key(.grant, grant.id, on: Self.home)
        await Self.settle(model) { !state.results.running.contains(key) }
        #expect(state.results.results[key]?.isDone == true)
        await Self.settle(model) { model.session(Self.home)?.status?.grants.contains { $0.id == grant.id } == false }
        #expect(model.session(Self.home)?.status?.grants.contains { $0.id == grant.id } == false)
        #expect(model.route == tray)
    }

    @Test func composersOpenOnThePageAndTheFanoutDraftIsTheWindowsOwn() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-compose")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let (_, actions) = Self.pages(model, state)
        let tray = model.route
        let entry = try #require(model.session(Self.home)?.status?.directoryEntries.first { $0.canConsult })

        let consult = try #require(actions.consult), addServer = try #require(actions.addServer), addFriend = try #require(actions.addFriend)
        consult(entry, Self.home)
        #expect(state.selection.composer == .consult(server: Self.home, resource: entry.id))
        addServer()
        #expect(state.selection.composer == .addServer)
        addFriend(Self.home)
        #expect(state.selection.composer == .addFriend(server: Self.home) && state.selection.composer?.server == Self.home)
        actions.closeComposer()
        #expect(state.selection.composer == nil)

        actions.startFanout(Self.home)
        #expect(state.route == .share(Self.home, .fanout))
        let first = try #require(model.share.live.fanoutTargets(on: Self.home).first)
        let had = state.fanout.targets.contains(first.id)
        actions.toggleFanoutTarget(first.id)
        #expect(state.fanout.targets.contains(first.id) != had)
        // Nothing of the tray's own drafts or route was touched.
        #expect(model.share.live.fanoutDraft == MultiplayerFanoutDraft())
        #expect(model.route == tray)
    }

    @Test(.enabled(if: networkLiveRenderDirectory != nil)) func drawsHostedComposersAtTheDefaultWindowSize() async throws {
        let folder = URL(fileURLWithPath: try #require(networkLiveRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-render")
        defer { model.close() }
        func page(_ place: String, _ state: NetworkPagesLiveState) -> some View {
            ThemeCanvas { LiveNetworkPage(place: place, model: model, state: state, go: { _ in }, openPanel: nil) }
        }
        let size = NetworkFitTests.window

        let consult = NetworkPagesLiveState()
        if let entry = model.session(Self.home)?.status?.directoryEntries.first(where: \.canConsult) {
            consult.selection.composer = .consult(server: Self.home, resource: entry.id)
        }
        try await ShellRenderTests.write(page(NetworkPlace.directory, consult), "live-directory-consult", theme: .console, to: folder, size: size)

        let add = NetworkPagesLiveState()
        add.selection.composer = .addServer
        try await ShellRenderTests.write(page(NetworkPlace.servers, add), "live-servers-add-server", theme: .console, to: folder, size: size)

        let shared = NetworkPagesLiveState()
        if let resource = model.session(Self.home)?.status?.resources.first(where: { resource in
            model.session(Self.home)?.status?.grants.contains { $0.resource == resource.id } == true
        }), let grant = model.session(Self.home)?.status?.grants.first(where: { $0.resource == resource.id }) {
            shared.selection.shared = "\(Self.home)/\(resource.id)"
            shared.selection.revoking = "\(Self.home)/\(grant.id)"
        }
        try await ShellRenderTests.write(page(NetworkPlace.shared, shared), "live-shared-revoke", theme: .console, to: folder, size: size)

        let grant = NetworkPagesLiveState()
        if let friend = model.session(Self.home)?.status?.friends.first,
           model.share.prepareGrant(on: Self.home, handle: friend.handle, resourceID: nil, actions: []) {
            grant.selection.grant = Self.home
        }
        try await ShellRenderTests.write(page(NetworkPlace.shared, grant), "live-shared-grant", theme: .console, to: folder, size: size)
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("live-directory-consult-console.png").path))
    }

    @Test func theServerProjectionPreservesNamesHealthAndTheFixtureProfile() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-server-projection")
        defer { model.close() }
        let network = ShellNetwork(model: model)
        let servers = model.servers

        #expect(!servers.isEmpty)
        #expect(network.servers.map(\.id) == servers.map(\.id))
        #expect(network.servers.map(\.displayName) == servers.map(\.displayName))
        #expect(network.health == CommanderServerHealth(online: servers.filter { $0.state == .online }.count,
                                                        total: servers.count))
        #expect(NetworkInboxSnapshot(model: model).serverName("missing-server") == "missing-server")
        #expect(WindowSessions.values(network: network).peopleSession?.profile
                == PeoplePresence.profile(servers: servers, presence: nil, choice: nil))
    }

    @Test func theNavigationCountsWhatTheHandOffsPageHeads() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("pages-live-sent")
        defer { model.close() }
        let content = NetworkPagesContent(model: model, state: NetworkPagesLiveState())
        let sent = content.sent
        // The fixture sent two hand-offs and one review. The page lists three rows and heads them so.
        #expect(sent == NetworkSentTally(handoffs: 2, reviews: 1))
        #expect(sent.total == content.workRows.count && sent.figure == "3: 2 hand-offs, 1 review")
        // The navigation's place reads the same lists, so it says the same number.
        let network = ShellNetwork(model: model)
        #expect(network.sent == sent.total)
        let navigation = LiveShell.navigation(runs: [], openRunPath: nil, composing: false, place: NetworkPlace.handoffs,
                                              needsYou: 0, network: network)
        #expect(navigation.selectedPlace?.spoken == "Hand-offs, 3 sent")
    }
}
