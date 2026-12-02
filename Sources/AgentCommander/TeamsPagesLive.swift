import AppKit
import SwiftUI

// ATOMIC LEVEL: The live page (main-window Teams pages).
// The only file that binds the Teams pages to the network model. It reads the model into
// `TeamsPagesContent` and sends every action to one of the model's calls that name their target
// (MultiplayerTeamsActions.swift). It never reads or moves the tray's route, and it never touches
// a draft of the tray's: opening anything here leaves the tray where it is.
//
// What the window owns:
// - Its place: which band, card, group, host, item, search and form is open (`TeamsPagesState`).
// - Its reads: each board, pull-request list, version list and reputation it asked for, kept by
//   key. The model's actions don't refresh these, so the window reads again after each action.
// - Its second presses: the model's actions ask nothing, so every delete, remove, release, suspend
//   and revoke waits here for a confirmation that names its target.
// Lists the model keeps per server for everyone (groups, workspaces with their claims, the
// library, the merge queue) are read from it each time the page is drawn.
//
//   TeamsLiveMapper       the model's values as the pages' values (pure)
//   TeamsPagesLiveState   the window's reads, its content and its side of the action boundary
//   LiveTeamsPage         a Teams page, read from the model

/// The model's values as the pages' values. Nothing here reads a model.
enum TeamsLiveMapper {
    /// A workspace's combined view from what the relay returns today: its group's members, and
    /// for each the agents that hold a claim. Branches and checks have no read yet.
    static func work(members: [String], claims: [MultiplayerClaim], online: (String) -> Bool) -> [TeamsMemberWork] {
        var handles = members
        for claim in claims where !handles.contains(claim.holderHandle) { handles.append(claim.holderHandle) }
        return handles.filter { !$0.isEmpty }.map { handle in
            var seen = Set<String>()
            let agents = claims.filter { $0.holderHandle == handle }.map(\.holderAgent).filter { !$0.isEmpty && seen.insert($0).inserted }
            return TeamsMemberWork(handle: handle, isOnline: online(handle),
                                   workers: agents.map { TeamsWorker(id: $0, name: $0, state: "Holds a claim", tone: .neutral) })
        }
    }

    /// A host you lend, with the commands enrolled for it on this Mac.
    static func host(_ resource: MultiplayerResource, grants: [MultiplayerGrant]) -> TeamsHost {
        TeamsHost(id: resource.id, name: resource.name, environment: resource.capabilities?.environments.first ?? "",
                  commands: resource.capabilities?.commands ?? [], grants: grants.filter { $0.resource == resource.id }.count)
    }

    /// The relay's combined view as the page's rows. A field the relay has no source for stays
    /// empty: no branch is a dash, and checks that aren't reported are never shown as zero.
    static func work(_ view: MultiplayerCombinedView) -> [TeamsMemberWork] {
        view.members.map { member in
            TeamsMemberWork(handle: member.handle, isOnline: member.online ?? false, workers: member.workers.map { worker in
                let tone: Tone = switch worker.knownState {
                case .working: .working
                case .online: .focus
                case .offline, nil: .neutral
                }
                let checks = worker.checks.map { TeamsChecks(passed: $0.passed, failed: $0.failed, isRunning: $0.running > 0) }
                return TeamsWorker(id: worker.id, name: worker.name,
                                   capabilities: MultiplayerCapabilities(harness: worker.harness, model: worker.model),
                                   state: worker.stateTitle, tone: tone, branch: worker.branch, checks: checks, claims: worker.claims)
            })
        }
    }

    /// The relay's members and devices as the Admin page's rows.
    static func members(_ roster: MultiplayerRelayRoster) -> [TeamsMember] {
        roster.members.map { TeamsMember(handle: $0.handle, isSuspended: $0.suspended, isAdmin: $0.admin, key: $0.id) }
    }

    static func devices(_ roster: MultiplayerRelayRoster) -> [TeamsDevice] {
        roster.devices.map { TeamsDevice(id: $0.id, name: $0.title, owner: $0.owner, lastSeen: $0.lastSeen, isOnline: $0.online) }
    }

    /// What an install confirmation comes to once the item is read again.
    enum ConfirmedInstall: Equatable {
        case install(MultiplayerKnowledgeItem)
        /// Why nothing is installed, as the item's own result.
        case refuse(String)
    }

    /// The version an install confirmation named, found in the versions read again just before
    /// the action. `listed` is the library's own row for the item.
    ///
    /// The action installs the named version or nothing: the latest is never installed in its
    /// place. A version that is gone, or whose content is no longer what was read, is refused.
    /// When the versions can't be read, the library's row is installed only while it still is the
    /// version and the content confirmed.
    static func confirmed(_ draft: TeamsInstallDraft, versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>,
                          listed: MultiplayerKnowledgeItem?, serverName: String) -> ConfirmedInstall {
        func same(_ a: MultiplayerKnowledgeItem, _ b: MultiplayerKnowledgeItem) -> Bool {
            a.version == b.version && a.kind == b.kind && a.name == b.name && a.content == b.content
        }
        let nothing = "Nothing was installed."
        guard let asked = draft.reading else {
            // A caller that named no version acts on the library's row, as before.
            return listed.map { .install($0) } ?? .refuse("Commander can’t find this item any more. It may have changed on the relay.")
        }
        let subject = "version \(asked.version) of \(draft.name)"
        switch versions {
        case .loaded(let all):
            guard let found = all.first(where: { $0.version == asked.version }) else {
                return .refuse("Couldn’t find \(subject) on \(serverName) any more. \(nothing)")
            }
            return same(found, asked) ? .install(found)
                : .refuse("Version \(asked.version) of \(draft.name) changed on \(serverName) after you read it. \(nothing) Read it again, then install it.")
        case .failed(let reason):
            if let listed, same(listed, asked) { return .install(listed) }
            return .refuse("Couldn’t read \(subject) again before installing it. \(reason) \(nothing)")
        case .loading:
            return .refuse("Couldn’t read \(subject) again before installing it. \(nothing)")
        }
    }

    /// How a run of the merge queue ended, as one result: how many merged, and what stopped the rest.
    static func merge(_ load: MultiplayerLoad<[MultiplayerQueueEntry]>, workspace: String, base: String, on server: String) -> NetworkActionResult {
        switch load {
        case .failed(let reason):
            return .failed(id: workspace, server: server, reason: reason)
        case .loading:
            return .failed(id: workspace, server: server, reason: "Couldn’t run the merge queue.")
        case .loaded(let entries):
            let merged = entries.filter { $0.state == "merged" }.count
            let stopped = entries.filter { $0.state != "merged" }
            let first = "Merged \(MultiplayerPlural.count(merged, "branch", "branches")) into \(base.isEmpty ? "the base" : base.multiplayerDisplay)."
            guard !stopped.isEmpty else { return .done(id: workspace, server: server, message: first) }
            let names = stopped.map { "\($0.branch.multiplayerDisplay) (\($0.stateTitle.lowercased()))" }.formatted(.list(type: .and))
            return .done(id: workspace, server: server, message: "\(first) Not merged: \(names). Each keeps its output in the queue.")
        }
    }
}

/// One Admin section's retained reads, keyed by relay and authenticated account. Each read owns
/// its own generation so cancellation and late replies cannot overwrite a newer result.
@Observable @MainActor final class TeamsAdminReads<Value: Equatable> {
    struct Snapshot {
        var value: Value?
        var phase = TeamsAdminReadPhase.loading
    }

    private var settled: [TeamsAdminScope: Snapshot] = [:]
    private var inFlight: [TeamsAdminScope: Int] = [:]
    private var nextGeneration = 0

    func snapshot(for scope: TeamsAdminScope) -> Snapshot {
        let snapshot = settled[scope] ?? Snapshot()
        return inFlight[scope] == nil ? snapshot : Snapshot(value: snapshot.value)
    }

    func read(_ scope: TeamsAdminScope, whileCurrent: @MainActor () -> Bool,
              fetch: @MainActor () async -> MultiplayerLoad<Value>) async -> Value? {
        guard whileCurrent(), !Task.isCancelled else { return nil }
        nextGeneration &+= 1
        let generation = nextGeneration
        inFlight[scope] = generation
        let load = await fetch()
        guard inFlight[scope] == generation else { return nil }
        inFlight[scope] = nil
        guard whileCurrent() else {
            settled[scope] = nil
            return nil
        }
        guard !Task.isCancelled else { return nil }
        settled[scope] = Snapshot(value: load.value ?? settled[scope]?.value, phase: TeamsAdminReadPhase(load))
        return load.value
    }

}

/// What the live window keeps for the Teams pages.
@Observable @MainActor
final class TeamsPagesLiveState: WindowSession {
    let pages = TeamsPagesState()
    /// The window's own reads, by key.
    var cards: [String: MultiplayerLoad<[MultiplayerCard]>] = [:]
    private var cardViewers: [String: NetworkThreadViewer] = [:]
    private var cardReads: [String: Int] = [:]
    var pullRequests: [String: MultiplayerLoad<MultiplayerPullRequestList>] = [:]
    var versions: [String: MultiplayerLoad<[MultiplayerKnowledgeItem]>] = [:]
    var reputation: [String: MultiplayerLoad<MultiplayerReputation>] = [:]
    /// A workspace's combined view, by workspace key. Missing until it is read; the page then
    /// shows the members and claim holders it can work out from the lists it has.
    var combined: [String: MultiplayerCombinedView] = [:]
    /// What each server tells a member: how widely its policy lets knowledge travel.
    var me: [String: MultiplayerMe] = [:]
    /// For a server the person administers: its policy, and its members and devices.
    let adminPolicies = TeamsAdminReads<MultiplayerRelayPolicy>()
    let adminRosters = TeamsAdminReads<MultiplayerRelayRoster>()
    var merging: Set<String> = []
    /// The order of the version reads, by item key: the last one started, and the last one whose
    /// versions were kept. An older read never replaces what a newer one read.
    private var versionReadStarted: [String: Int] = [:]
    private var versionReadKept: [String: Int] = [:]

    // MARK: Content

    /// The model's teams state as the pages read it. Every property read here is observed by the
    /// view that calls it.
    func content(_ model: MultiplayerModel, now: Date = Date()) -> TeamsPagesContent {
        let teams = model.share.teams
        var content = TeamsPagesContent(now: now)
        content.isUnavailable = model.unavailable != nil
        content.servers = teams.servers.map { summary in
            let id = summary.id
            let status = model.session(id)?.status
            let scope = adminScope(id, model)
            var server = TeamsPagesContent.Server(id: id, name: summary.displayName, handle: teams.handle(on: id), isAdmin: scope != nil)
            server.friends = status?.friends ?? []
            server.groups = teams.groups[id] ?? []
            server.reviewViewer = model.threadViewer(on: id)
            server.scopedGroups = teams.scopedGroups(on: id)
            server.workspaces = teams.workspaces[id] ?? []
            server.scopedWorkspaces = teams.scopedWorkspaces(on: id)
            server.knowledge = teams.knowledge[id] ?? []
            server.hosts = teams.myHosts(on: id).map { TeamsLiveMapper.host($0, grants: status?.grants ?? []) }
            server.offeredHosts = teams.friendHosts(on: id)
            server.knowledgeWidest = me[id]?.knowledgeWidestScope
            if let scope {
                let policy = adminPolicies.snapshot(for: scope)
                let roster = adminRosters.snapshot(for: scope)
                server.policy = policy.value
                server.policyRead = policy.phase
                server.rosterRead = roster.phase
                if let found = roster.value {
                    server.members = TeamsLiveMapper.members(found)
                    server.devices = TeamsLiveMapper.devices(found)
                }
                let requests = model.requests.waitingLoad(on: id) ?? .loading
                server.requests = requests.value
                server.requestsRead = TeamsAdminReadPhase(requests)
            }
            return server
        }
        for server in content.servers {
            for workspace in server.workspaces {
                let key = TeamsKey.make(workspace.id, on: server.id)
                let linked = pages.selection.linkedWorkspace.flatMap { $0.link.key == key ? $0 : nil }
                let board = linked == nil || (linked?.viewer != nil && linked?.viewer == cardViewers[key]) ? cards[key] : nil
                switch board {
                case .loaded(let list)?: content.cards[key] = list
                case .failed(let reason)?: content.cardProblems[key] = reason
                case .loading?, nil: content.readingCards.insert(key)
                }
                if workspace.usesQueue {
                    content.queue[key] = teams.queue(for: workspace.id)
                } else {
                    content.pullRequests[key] = pullRequests[key] ?? .loading
                }
                let members = server.groups.first { $0.id == workspace.group }?.members ?? []
                content.work[key] = combined[key].map(TeamsLiveMapper.work) ?? TeamsLiveMapper.work(members: members, claims: workspace.claims) { handle in
                    handle == server.handle || server.friends.first { $0.handle == handle }?.online == true
                }
            }
        }
        content.merging = merging
        content.versions = versions
        content.reputation = reputation
        return content
    }

    // MARK: Reads

    /// Reads what the open place and the open rows need. Called when either changes.
    func read(place: String, model: MultiplayerModel) async {
        // The lists the model keeps per server, for a window opened before the tray.
        model.share.teams.refresh()
        if let key = TeamsPlace.workspaceKey(of: place) { await readWorkspace(key, model) }
        // Only an item a library lists has its versions read. A link that arrived first waits:
        // when the item is listed, the page reads again.
        if place == TeamsPlace.knowledge, let key = pages.selection.knowledge,
           Self.readsVersions(of: key, listed: { model.share.teams.item($0, on: $1) != nil }) {
            await readVersions(key, model)
        }
        if place == TeamsPlace.directory, let key = pages.selection.hit { await readReputation(key, model) }
        if place == TeamsPlace.knowledge { await readMe(model) }
        if place == TeamsPlace.admin, let server = adminServer(model), let scope = adminScope(server, model) {
            await readAdmin(scope, model)
        }
    }

    /// Whether an open knowledge item's versions are read: only when a saved server's library
    /// lists it. Nothing is read for an ID a link named on its own, or on a server not saved.
    nonisolated static func readsVersions(of key: String, listed: (_ id: String, _ server: String) -> Bool) -> Bool {
        guard let parts = TeamsKey.split(key) else { return false }
        return listed(parts.id, parts.server)
    }

    /// The server the Admin page shows: the one chosen, or the first the person administers.
    func adminServer(_ model: MultiplayerModel) -> String? {
        let admin = model.share.teams.servers.map(\.id).filter { adminScope($0, model) != nil }
        return pages.selection.adminServer.flatMap { admin.contains($0) ? $0 : nil } ?? admin.first
    }

    /// Reads what each server tells its members, so a share can name the widest scope allowed.
    func readMe(_ model: MultiplayerModel) async {
        for server in model.share.teams.servers.map(\.id) {
            if case .loaded(let found) = await model.share.teams.loadMe(on: server) { me[server] = found }
        }
    }

    func adminScope(_ server: String, _ model: MultiplayerModel) -> TeamsAdminScope? {
        guard model.isAdmin(server), let session = model.session(server), session.isOnline,
              let status = session.status, status.signedIn else { return nil }
        return TeamsAdminScope(server: server, viewer: status.handle)
    }

    private func adminChanged(_ id: String, scope: TeamsAdminScope, model: MultiplayerModel) -> NetworkActionResult {
        let name = model.server(scope.server)?.displayName ?? scope.server
        return .failed(id: id, server: scope.server, reason: "The administrator for \(name) changed. Read Members and devices again.")
    }

    /// The three sections start together and each publishes as soon as its own read finishes.
    private func readAdmin(_ scope: TeamsAdminScope, _ model: MultiplayerModel) async {
        let requests = model.requests.readWaiting(on: scope.server)
        async let policy: Void = readAdminPolicy(scope, model)
        async let roster: Void = readAdminRoster(scope, model)
        await requests?.value
        _ = await (policy, roster)
    }

    private func readAdminPolicy(_ scope: TeamsAdminScope, _ model: MultiplayerModel,
                                 replacing submitted: MultiplayerPolicyDraft? = nil) async {
        let before = adminPolicies.snapshot(for: scope).value
        let basis = submitted ?? before.map(MultiplayerPolicyDraft.init) ?? MultiplayerPolicyDraft()
        if adminScope(scope.server, model) == scope, adminServer(model) == scope.server {
            pages.chooseAdmin(scope, saved: before)
        }
        guard let saved = await adminPolicies.read(scope, whileCurrent: { adminScope(scope.server, model) == scope },
                                                   fetch: { await model.share.teams.loadPolicy(on: scope.server) }),
              adminServer(model) == scope.server else { return }
        pages.applyAdminPolicy(saved, to: scope, over: basis)
    }

    private func readAdminRoster(_ scope: TeamsAdminScope, _ model: MultiplayerModel) async {
        _ = await adminRosters.read(scope, whileCurrent: { adminScope(scope.server, model) == scope },
                                    fetch: { await model.share.teams.loadRoster(on: scope.server) })
    }

    func resolveLinkedWorkspace(_ request: TeamsLinkedWorkspace, model: MultiplayerModel) async -> String? {
        let link = request.link
        guard let viewer = model.threadViewer(on: link.server) else { return nil }
        pages.bindWorkspaceViewer(viewer, generation: request.generation)
        guard pages.selection.linkedWorkspace?.viewer == viewer else { return nil }
        await model.share.teams.readWorkspacesForLink(on: link.server)
        guard !Task.isCancelled, let place = pages.resolveWorkspaceLink(in: content(model), generation: request.generation) else { return nil }
        cardReads[link.key, default: 0] += 1
        cards[link.key] = nil
        cardViewers[link.key] = nil
        combined[link.key] = nil
        pullRequests[link.key] = nil
        return place
    }

    func readWorkspace(_ key: String, _ model: MultiplayerModel) async {
        guard let parts = TeamsKey.split(key) else { return }
        let linked = pages.selection.linkedWorkspace.flatMap { $0.link.key == key ? $0 : nil }
        let isCurrent = {
            !Task.isCancelled && (linked.map { selected in
                self.pages.selection.linkedWorkspace?.generation == selected.generation &&
                    self.pages.selection.canShowWorkspace(key, in: self.content(model))
            } ?? true)
        }
        guard isCurrent() else { return }
        await readCards(key, model)
        guard isCurrent() else { return }
        await readCombined(key, model)
        if isCurrent(), model.share.teams.workspace(parts.id, on: parts.server)?.usesQueue == false {
            if pullRequests[key]?.value == nil { pullRequests[key] = .loading }
            let next = await model.share.teams.loadPullRequests(in: parts.id, on: parts.server)
            if isCurrent() { pullRequests[key] = next }
        }
    }

    /// Reads a board again. A failed read after a change keeps the board already shown.
    func readCards(_ key: String, _ model: MultiplayerModel) async {
        guard let parts = TeamsKey.split(key) else { return }
        let viewer = model.threadViewer(on: parts.server)
        let read = cardReads[key, default: 0] + 1
        cardReads[key] = read
        let next = await model.share.teams.loadCards(in: parts.id, on: parts.server)
        guard !Task.isCancelled, cardReads[key] == read, viewer == model.threadViewer(on: parts.server) else { return }
        if next.value != nil || cards[key]?.value == nil || cardViewers[key] != viewer {
            cards[key] = next
            cardViewers[key] = viewer
        }
    }

    /// Reads a workspace's combined view. A failed read keeps what was shown.
    func readCombined(_ key: String, _ model: MultiplayerModel) async {
        guard let parts = TeamsKey.split(key) else { return }
        let viewer = model.threadViewer(on: parts.server)
        if case .loaded(let view) = await model.share.teams.loadCombinedView(of: parts.id, on: parts.server),
           !Task.isCancelled, model.threadViewer(on: parts.server) == viewer {
            combined[key] = view
        }
    }

    /// Reads an item's versions and returns what was read. A failed read keeps the versions shown.
    @discardableResult
    func readVersions(_ key: String, _ model: MultiplayerModel) async -> MultiplayerLoad<[MultiplayerKnowledgeItem]> {
        guard let parts = TeamsKey.split(key) else { return .failed("Commander can’t find this item any more.") }
        let order = (versionReadStarted[key] ?? 0) + 1
        versionReadStarted[key] = order
        if versions[key]?.value == nil { versions[key] = .loading }
        let next = await model.share.teams.loadVersions(of: parts.id, on: parts.server)
        if next.value != nil {
            // Versions a later read already brought stay.
            if order > versionReadKept[key] ?? 0 {
                versionReadKept[key] = order
                versions[key] = next
            }
        } else if versions[key]?.value == nil, order == versionReadStarted[key] {
            // A failure shows only when nothing was read and no later read is still running.
            versions[key] = next
        }
        return next
    }

    func readReputation(_ key: String, _ model: MultiplayerModel) async {
        guard let parts = TeamsKey.split(key) else { return }
        if reputation[key]?.value == nil { reputation[key] = .loading }
        reputation[key] = await model.share.teams.loadReputation(of: parts.id, on: parts.server)
    }

    // MARK: The boundary

    /// Every teams action, sent to the model's call that names its target. Each result is the
    /// model's own, case for case. The model's actions don't refresh the window's reads, so each
    /// one that changes a board reads it again before it returns.
    func actions(_ model: MultiplayerModel, share: @escaping @MainActor (_ resource: String, _ server: String) -> Void,
                 requestAccess: @escaping @MainActor (_ resource: String, _ server: String) -> Void) -> TeamsPageActions {
        let teams = model.share.teams
        func gone(_ id: String, _ server: String, _ what: String) -> NetworkActionResult {
            .failed(id: id, server: server, reason: "Commander can’t find this \(what) any more. It may have changed on the relay.")
        }
        var actions = TeamsPageActions()

        // Workspace
        actions.editWorkspace = { edit, workspace, server in NetworkActionResult(await model.editWorkspace(workspace, to: edit, on: server)) }
        actions.leaveWorkspace = { [self] workspace, server in
            let name = teams.workspace(workspace, on: server)?.name.multiplayerDisplay ?? "the workspace"
            let result = NetworkActionResult(await model.leaveWorkspace(workspace, on: server))
            guard result.isDone else { return result }
            let key = TeamsKey.make(workspace, on: server)
            (cards[key], combined[key], pullRequests[key]) = (nil, nil, nil)
            return .done(id: workspace, server: server, message: result.message ?? "Left \(name). Your claims in it have ended.")
        }
        // The answer names who stopped a refused claim, so the page can mark that claim's row.
        actions.claim = { [self] draft, workspace, server in
            let answer = await model.claimAnswer(draft, in: workspace, on: server)
            await readCombined(TeamsKey.make(workspace, on: server), model)
            return TeamsClaimOutcome(result: NetworkActionResult(answer.result), refusal: answer.refusal)
        }
        actions.release = { [self] id, workspace, server in
            guard let claim = teams.workspace(workspace, on: server)?.claims.first(where: { $0.id == id }) else { return gone(id, server, "claim") }
            let result = NetworkActionResult(await model.release(claim, in: workspace, on: server))
            // Releasing a card's claim reopens the card.
            if claim.kind == MultiplayerClaim.Kind.card.rawValue { await readCards(TeamsKey.make(workspace, on: server), model) }
            await readCombined(TeamsKey.make(workspace, on: server), model)
            return result
        }
        actions.createCard = { [self] draft, workspace, server in
            let result = NetworkActionResult(await model.addCard(draft, to: workspace, on: server))
            await readCards(TeamsKey.make(workspace, on: server), model)
            return result
        }
        func move(_ id: String, _ workspace: String, _ server: String, to state: MultiplayerCard.State, result text: String = "") async -> TeamsClaimOutcome {
            let key = TeamsKey.make(workspace, on: server)
            guard let card = self.cards[key]?.value?.first(where: { $0.id == id }) else { return TeamsClaimOutcome(result: gone(id, server, "card")) }
            let answer = state == .done ? await model.completeCardAnswer(card, in: workspace, on: server, result: text)
                                        : await model.updateCardAnswer(card, in: workspace, on: server, to: state, result: text)
            // A refused claim says who holds the card; the board read again shows it in their name.
            await self.readCards(key, model)
            await self.readCombined(key, model)
            return TeamsClaimOutcome(result: NetworkActionResult(answer.result), refusal: answer.refusal)
        }
        actions.claimCard = { id, workspace, server in await move(id, workspace, server, to: .claimed) }
        actions.releaseCard = { id, workspace, server in await move(id, workspace, server, to: .open).result }
        actions.completeCard = { id, text, workspace, server in await move(id, workspace, server, to: .done, result: text) }
        actions.queueAdd = { draft, workspace, server in NetworkActionResult(await model.addToQueue(draft, for: workspace, on: server)) }
        actions.removeQueued = { id, workspace, server in
            guard let entry = teams.queue(for: workspace).first(where: { $0.id == id }) else { return gone(id, server, "queued branch") }
            return NetworkActionResult(await model.removeFromQueue(entry, on: server))
        }
        actions.runMerge = { [self] workspace, server in
            let key = TeamsKey.make(workspace, on: server)
            merging.insert(key)
            defer { merging.remove(key) }
            let base = teams.workspace(workspace, on: server)?.base ?? ""
            return TeamsLiveMapper.merge(await model.runQueue(workspace, on: server), workspace: workspace, base: base, on: server)
        }
        actions.chooseCheckout = { MultiplayerFilePanel.chooseCheckout(for: "the branch") }

        // Groups
        actions.createGroup = { [self] name, server in
            let result = NetworkActionResult(await model.createGroup(named: name, on: server))
            if result.isDone, !result.id.isEmpty { pages.selection.group = TeamsKey.make(result.id, on: server) }
            return result
        }
        actions.setMember = { handle, id, server, isMember in
            let key = TeamsKey.make(id, on: server)
            guard self.pages.selection.canShowReview(.group, key: key, in: self.content(model)),
                  let group = teams.group(id, on: server) else { return gone(id, server, "group") }
            return NetworkActionResult(isMember ? await model.addMember(handle, to: group, on: server)
                                                : await model.removeMember(handle, from: group, on: server))
        }
        actions.deleteGroup = { id, server in
            let key = TeamsKey.make(id, on: server)
            guard self.pages.selection.canShowReview(.group, key: key, in: self.content(model)),
                  let group = teams.group(id, on: server) else { return gone(id, server, "group") }
            return NetworkActionResult(await model.deleteGroup(group, on: server))
        }

        // Hosts
        actions.runHost = { draft, resource, server in
            let answer = await model.runOnHost(draft, resource: resource, on: server)
            return (NetworkActionResult(answer.result(id: resource, server: server)), answer.value)
        }
        actions.shareHost = share
        actions.requestAccess = requestAccess

        // Knowledge
        actions.shareKnowledge = { [self] draft, server in
            let result = NetworkActionResult(await model.shareKnowledge(draft, on: server))
            if result.isDone, !result.id.isEmpty {
                // The new item opens on its latest version, as choosing its row does.
                pages.selection.knowledge = TeamsKey.make(result.id, on: server)
                pages.selection.knowledgeVersion = nil
                pages.selection.knowledgeLinked = nil
            }
            return result
        }
        // The item may have changed since the confirmation was drawn. Its versions are read again
        // first, and the version the confirmation named is the one installed, or nothing is.
        actions.installKnowledge = { [self] draft in
            let fresh = await readVersions(TeamsKey.make(draft.item, on: draft.server), model)
            let item: MultiplayerKnowledgeItem
            switch TeamsLiveMapper.confirmed(draft, versions: fresh, listed: teams.item(draft.item, on: draft.server),
                                             serverName: model.server(draft.server)?.displayName ?? draft.server) {
            case .install(let found): item = found
            case .refuse(let reason): return .failed(id: draft.item, server: draft.server, reason: reason)
            }
            var destination = ""
            if case .file(let path) = draft.destination { destination = path }
            return NetworkActionResult(await model.installKnowledge(item, on: draft.server, destination: destination))
        }
        // Retry after a failed versions read: the same scoped read, for the item still open and
        // still listed. Anything else is left alone.
        actions.readVersionsAgain = { [self] key in
            guard pages.selection.knowledge == key,
                  Self.readsVersions(of: key, listed: { teams.item($0, on: $1) != nil }) else { return }
            await readVersions(key, model)
        }
        actions.chooseInstallFile = { name in MultiplayerFilePanel.chooseDestination(named: name) }

        // Directory and reputation
        actions.search = { request in
            @MainActor func canRead() -> Bool {
                teams.servers.contains { $0.id == request.server } && teams.handle(on: request.server) == request.viewer
            }
            let unavailable = "The selected server or account is no longer available."
            guard canRead() else { return .failed(unavailable) }
            let answer = await teams.searchDirectory(request.query, on: request.server)
            return canRead() ? answer : .failed(unavailable)
        }
        actions.endorse = { [self] resource, skill, server in
            let result = NetworkActionResult(await model.endorse(resource, for: skill, on: server))
            await readReputation(TeamsKey.make(resource, on: server), model)
            return result
        }

        // Each moderation change rereads only the section it changes.
        actions.retryAdmin = { [self] section, scope in
            guard adminScope(scope.server, model) == scope, adminServer(model) == scope.server else { return }
            switch section {
            case .policy: await readAdminPolicy(scope, model)
            case .roster: await readAdminRoster(scope, model)
            case .requests: await model.requests.readWaiting(on: scope.server)?.value
            }
        }
        actions.setPolicy = { [self] draft, saved, server in
            let name = model.server(server)?.displayName ?? server
            guard let scope = adminScope(server, model), pages.adminDraftScope == scope else {
                return .failed(id: server, server: server, reason: "The administrator for \(name) changed. Read the policy again.")
            }
            let result = NetworkActionResult(await model.savePolicy(draft, from: saved, on: server)
                .result(id: server, server: server, message: "Policy set on \(name)."))
            if result.isDone { await readAdminPolicy(scope, model, replacing: draft) }
            return result
        }
        actions.setSuspended = { [self] handle, scope, suspended in
            guard adminScope(scope.server, model) == scope else {
                return adminChanged(handle, scope: scope, model: model)
            }
            let result = NetworkActionResult(await model.setSuspended(suspended, member: handle, on: scope.server))
            await readAdminRoster(scope, model)
            return result
        }
        actions.revokeDevice = { [self] device, scope in
            guard adminScope(scope.server, model) == scope else {
                return adminChanged(device, scope: scope, model: model)
            }
            let result = NetworkActionResult(await model.revokeDevice(device, on: scope.server))
            await readAdminRoster(scope, model)
            return result
        }
        actions.decideRequest = { request, server, approve in
            let result = NetworkActionResult(await model.decideMembershipRequest(request, on: server, approve: approve))
            await model.requests.readWaiting(on: server)?.value
            return result
        }
        return actions
    }

    // MARK: Hosts

    /// The model's own teams hosts. Each keeps its draft and its refusal, names its target and
    /// never moves the tray. None scrolls: the page does.
    /// `place` is the page the hosts are shown on: what a host confirms is said there alone.
    func host(_ model: MultiplayerModel, place: String? = nil) -> (TeamsHosted) -> AnyView {
        { [self] hosted in
            // Form hosts close themselves. The Board review owns the card's Back and Escape.
            let cancel = { [self] in pages.hostCancelled(hosted) }
            let finish: (MultiplayerActionResult) -> Void = { [self] result in
                pages.hostFinished(hosted, NetworkActionResult(result), from: place)
                // A card's change is read again here, because the board is this window's own read.
                switch hosted {
                case .card(_, let workspace): Task { await readCards(workspace, model); await readCombined(workspace, model) }
                case .claim(let workspace): Task { await readCombined(workspace, model) }
                default: break
                }
            }
            switch hosted {
            case .workspace(let server):
                return AnyView(MultiplayerWorkspaceHost(model: model, server: server, scrolls: false, onCancel: cancel, onFinish: finish))
            case .claim(let key):
                let parts = TeamsKey.split(key) ?? ("", "")
                return AnyView(MultiplayerClaimHost(model: model, server: parts.server, workspace: parts.id, scrolls: false,
                                                    onCancel: cancel, onFinish: finish))
            case .card(let card, let key):
                let parts = TeamsKey.split(key) ?? ("", "")
                let target = TeamsBoardReviewTarget(workspace: key, id: card)
                let confirmation = TeamsConfirmation.releaseCard(card: card, workspace: key)
                let release = Binding(
                    get: { self.pages.selection.confirming == confirmation },
                    set: { waiting in
                        if waiting, self.pages.selection.card == target.key {
                            self.pages.selection.confirming = confirmation
                        } else if !waiting, self.pages.selection.confirming == confirmation {
                            self.pages.selection.confirming = nil
                        }
                    })
                return AnyView(MultiplayerCardHost(model: model, server: parts.server, workspace: parts.id, card: card, scrolls: false,
                                                   releaseConfirmation: release, onFinish: finish))
            case .queue(let key):
                let parts = TeamsKey.split(key) ?? ("", "")
                return AnyView(MultiplayerQueueHost(model: model, server: parts.server, workspace: parts.id, scrolls: false,
                                                    onCancel: cancel, onFinish: finish))
            case .knowledge(let server):
                return AnyView(MultiplayerKnowledgeHost(model: model, server: server, scrolls: false, onCancel: cancel, onFinish: finish))
            case .hostRun(let key):
                let parts = TeamsKey.split(key) ?? ("", "")
                let linked = pages.selection.linkedReview.flatMap { $0.link.subject == .host && $0.link.key == key ? $0 : nil }
                return AnyView(MultiplayerHostRunHost(model: model, server: parts.server, resource: parts.id, scrolls: false,
                                                      onCancel: cancel, onFinish: { _ in }, linkGeneration: linked?.generation,
                                                      whileCurrent: linked.map { review in
                    { [self] in
                        pages.selection.linkedReview?.generation == review.generation &&
                            pages.selection.canShowReview(.host, key: key, in: content(model))
                    }
                }))
            case .policy(let server):
                return AnyView(MultiplayerPolicyHost(model: model, server: server, scrolls: false, onCancel: cancel, onFinish: { _ in }))
            }
        }
    }
}

/// A Teams page in the live window, read from the network model.
struct LiveTeamsPage: View {
    let place: String
    let model: MultiplayerModel
    let state: TeamsPagesLiveState
    let go: (String) -> Void
    /// Opens the network pages' share sheet for a resource. The grant sheet is theirs.
    var share: @MainActor (_ resource: String, _ server: String) -> Void = { _, _ in }
    /// The plugins each workspace recommends. Nil where nothing stages a release.
    var recommendations: PluginRecommendationsContext? = nil
    /// The keyboard focus of the window that draws the page, handed down by its shell. Nil where
    /// the page is drawn alone.
    @Environment(\.windowFocus) private var focus

    var body: some View {
        let actions = state.actions(model, share: share, requestAccess: { _, _ in go(NetworkPlace.directory) })
        var pages = state.pages.pages(state.content(model), place: place, through: actions, go: go, host: state.host(model, place: place))
        let _ = pages.recommendations = recommendations
        let _ = pages.focus = focus
        // Whether a library lists the open knowledge item: its versions are read once it does.
        let listed = state.pages.selection.knowledge.map { key in
            TeamsPagesLiveState.readsVersions(of: key, listed: { model.share.teams.item($0, on: $1) != nil })
        } ?? false
        let review = state.pages.selection.linkedReview.flatMap { $0.link.subject.place == place ? $0 : nil }
        let viewer = review.flatMap { model.threadViewer(on: $0.link.server) }
        let lookup = [review.map { String($0.generation) } ?? "", viewer?.handle ?? "", viewer.map { String(describing: $0.session) } ?? ""]
        let workspaceLink = place == TeamsPlace.workspaceLink ? state.pages.selection.linkedWorkspace : nil
        let workspaceViewer = workspaceLink.flatMap { model.threadViewer(on: $0.link.server) }
        let workspaceListed = workspaceLink.map { pending in
            model.share.teams.scopedWorkspaces(on: pending.link.server).contains { $0.id == pending.link.workspace }
        } ?? false
        let workspaceLookup = [workspaceLink.map { String($0.generation) } ?? "", workspaceViewer?.handle ?? "",
                               workspaceViewer.map { String(describing: $0.session) } ?? "", String(workspaceListed)]
        let admin = place == TeamsPlace.admin ? state.adminServer(model).flatMap { state.adminScope($0, model) } : nil
        TeamsPageView(place: place, pages: pages)
            .task(id: workspaceLookup) {
                guard let workspaceLink,
                      let place = await state.resolveLinkedWorkspace(workspaceLink, model: model) else { return }
                go(place)
            }
            .task(id: lookup) {
                guard let review, let viewer else { return }
                state.pages.bindReviewViewer(viewer, generation: review.generation)
                if review.link.subject == .group, state.pages.selection.linkedReview?.viewer == viewer {
                    await model.share.teams.readGroupsForReview(on: review.link.server)
                }
            }
            // A workspace's recommended plugins are read when its page opens. Reading installs nothing.
            .task(id: place) {
                guard let recommendations, recommendations.canStage, let key = TeamsPlace.workspaceKey(of: place),
                      let parts = TeamsKey.split(key), state.pages.selection.canShowWorkspace(key, in: state.content(model)) else { return }
                await recommendations.read(model.client, parts.server, parts.id)
            }
            // Reads again when the place or the open row changes.
            .task(id: [place, state.pages.selection.knowledge ?? "", listed ? "listed" : "", state.pages.selection.hit ?? "",
                       admin?.server ?? "", admin?.viewer ?? ""]) {
                await state.read(place: place, model: model)
            }
            // What a page said stays on that page: it is cleared when the window leaves it, for
            // another Teams page or for any other place.
            .onChange(of: place) { old, _ in state.pages.left(old) }
            .onDisappear { state.pages.left(place) }
    }
}
