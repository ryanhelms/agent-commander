import SwiftUI

private let networkHostedFormHeight: CGFloat = 360

// ATOMIC LEVEL: Pages (main-window network pages, live).
// The one file that binds the network pages to the network model. It reads the model into
// `NetworkPagesContent` and sends every intent to a public method of the model that names its
// target. The pages themselves see only values.
//
// The window owns what it shows. Which server, approval, hand-off, thread, audit log or fan-out is
// open, the thread and the audit entries it read, a server's certificate check, and every draft
// are kept in `NetworkPagesLiveState`. Nothing here reads or moves the tray's route, so the tray
// stays where the person left it and a form open in the panel keeps what was typed. Composers
// (Consult, Hand off, Watch, Add friend, Invite, Membership, Add server and the grant sheet) are
// the network model's own hosts, shown on the page.
//
//   NetworkPagesContent.init(model:state:)   the model's state and the window's own, as values
//   NetworkPageActions.live(model)           THE ACTION BOUNDARY: each result-bearing action, sent
//                                            to the model's per-request calls (MultiplayerActionResult)
//   NetworkPagesLiveState                    the window's route, reads, drafts and each row's result
//   LiveNetworkPage                          the page for a place, bound to the model

/// The signed-in handle of one relay session. A replacement session cannot adopt its work.
struct NetworkThreadViewer: Equatable, Hashable {
    let session: ObjectIdentifier
    let handle: String
}

struct NetworkThreadOpen: Equatable {
    let target: NetworkThreadTarget
    let viewer: NetworkThreadViewer
}

struct NetworkThreadList {
    let viewer: NetworkThreadViewer
    let rows: [MultiplayerThreadSummary]
}

@MainActor
extension MultiplayerModel {
    func threadViewer(on server: String) -> NetworkThreadViewer? {
        guard self.server(server)?.showsSession == true, let session = session(server),
              session.isOnline, let handle = session.statusDetail else { return nil }
        return NetworkThreadViewer(session: ObjectIdentifier(session), handle: handle)
    }

    func listedGrant(_ link: NetworkGrantLink) -> MultiplayerGrant? {
        guard threadViewer(on: link.server) != nil, let status = session(link.server)?.status,
              let grant = status.grants.first(where: { $0.id == link.grant }),
              status.resources.contains(where: { $0.id == grant.resource }) else { return nil }
        return grant
    }

    func listsAuditResource(_ link: NetworkAuditLink) -> Bool {
        guard threadViewer(on: link.server) != nil, let status = session(link.server)?.status else { return false }
        return status.resources.contains { $0.id == link.resource } || status.directoryEntries.contains { $0.id == link.resource }
    }

    func canReadLinkedAudit(_ linked: NetworkLinkedAudit) -> Bool {
        guard let viewer = linked.viewer, viewer == threadViewer(on: linked.link.server) else { return false }
        return listsAuditResource(linked.link)
    }

    var threadViewers: [String: NetworkThreadViewer] {
        Dictionary(uniqueKeysWithValues: friendServers.compactMap { server in
            threadViewer(on: server.id).map { (server.id, $0) }
        })
    }
}

// MARK: - Reading the model

extension NetworkPagesContent {
    /// Reads the network model and the window's own state. Every property read here is observed
    /// by the view that calls it.
    @MainActor init(model: MultiplayerModel, state: NetworkPagesLiveState, now: Date? = nil) {
        let share = model.share, live = model.share.live
        self.init(now: now ?? model.currentDate())
        route = state.route
        linkedApproval = state.linkedApproval
        linkedHandoff = state.linkedHandoff
        linkedThread = state.linkedThread
        linkedFanout = state.linkedFanout
        linkedAudit = state.linkedAudit
        servers = model.servers.map { summary in
            var server = Server(summary: summary)
            let session = model.session(summary.id)
            // The same rule as the tray: a server's lists show only while its session is online
            // and its certificate is the pinned one.
            if summary.showsSession, let session, session.isOnline, let status = session.status {
                server.isOnline = true
                server.handle = status.handle
                server.displayName = status.displayName
                server.statusMessage = status.statusMessage
                server.friends = status.friends
                server.friendRequests = status.incoming
                server.grants = status.grants
                server.resources = status.resources
                server.sharedViewer = NetworkThreadViewer(session: ObjectIdentifier(session), handle: status.handle)
                server.directory = status.directoryEntries
            }
            server.isAdmin = model.isAdmin(summary.id)
            server.membershipMode = model.me[summary.id]?.mode
            server.approvals = share.approvals[summary.id] ?? []
            server.incomingAccess = share.incomingAccess(summary.id)
            server.outgoingAccess = share.outgoingAccess(summary.id)
            server.handoffs = share.handoffs[summary.id] ?? []
            server.reviews = live.reviews[summary.id] ?? []
            server.fanouts = live.visibleFanouts(on: summary.id)
            server.handovers = live.handovers[summary.id] ?? []
            return server
        }
        reports = share.reports
        winners = live.winners
        posted = live.posted
        confirmingPost = state.confirmingPost
        if case .share(let server, .review(let request)) = state.route {
            postProblem = live.postProblem(request, on: server, link: state.reviewLink)
        }
        if let linkedAudit, !model.canReadLinkedAudit(linkedAudit) {
            route = .home
        } else {
            audit = state.audit
        }
        if case .server(let id) = state.route, let server = model.server(id) {
            probe = state.probe.address == server.url ? state.probe : .idle
            canTrust = !model.isBusy && state.trustablePin(for: server) != nil
            canRename = model.renameProblem(id, to: state.nickname) == nil
        }
        confirmingRemoval = state.confirmingRemoval
        confirmingTrust = state.confirmingTrust
        people = model.friendGroups
        friendsAvailable = model.friendsAvailable
        activity = model.filteredActivity
        hasActivity = !model.activity.isEmpty
        unseen = model.unseen
        activityActors = model.activityActors
        avatars = model.avatars
        if case .profile(let id) = state.route {
            switch state.profile.avatar {
            case .replace(let encoded): profileAvatar = encoded.image
            case .remove: profileAvatar = nil
            case .keep: profileAvatar = model.avatar(server: id, handle: state.profile.savedHandle)
            }
            canSaveProfile = !model.isBusy && state.profile.problem == nil && state.profile.hasChanges
        }
        grantResource = share.grantResource
        grantCompanions = share.grantCompanions
        grantHint = share.grantHint
        canGrant = share.canGrant
        if case .share(let server, let page) = route, page.isFanout,
           let viewer = live.fanoutViewer(on: server), viewer == state.fanoutViewer {
            canSendFanout = page == .fanout && !model.isBusy && state.fanout.canSend
        } else if case .share(_, let page) = route, page.isFanout {
            route = .home
        }
        for server in model.servers {
            for approval in share.approvals[server.id] ?? [] {
                if let answer = share.answer(for: approval, on: server.id) {
                    answered[NetworkActionResult.key(.approval, approval.id, on: server.id)] = answer
                }
            }
            for request in share.incomingAccess(server.id) + share.outgoingAccess(server.id) {
                if let answer = share.answer(for: request, on: server.id) {
                    answered[NetworkActionResult.key(.access, request.id, on: server.id)] = answer
                }
            }
        }
        // The model's work caches are relay-scoped. The Threads list also needs an account.
        let viewers = model.threadViewers
        threads = state.threadLists.filter { viewers[$0.key] == $0.value.viewer }.mapValues(\.rows)
        if let target = NetworkThreadTarget(route: route) {
            if let viewer = viewers[target.server], viewer == state.threadViewer {
                if listedThread(target) != nil {
                    thread = state.thread
                    canComment = !model.isBusy && MultiplayerShareModel.canPost(comment: state.comment)
                }
            } else {
                route = .home
            }
        }
        results = state.results.results
        running = state.results.running
        working = model.working
        failure = model.failure
        notice = model.notice
        isUnavailable = model.unavailable != nil
        hasLoaded = model.hasLoaded
    }
}

// MARK: - The action boundary, live

extension NetworkActionResult {
    /// The network model's result, case for case.
    init(_ result: MultiplayerActionResult) {
        switch result {
        case .done(let id, let server, let message): self = .done(id: id, server: server, message: message)
        case .failed(let id, let server, let reason): self = .failed(id: id, server: server, reason: reason)
        }
    }
}

/// Answers wait their turn. The network model runs one action at a time and refuses a second
/// while the first is in flight, so an answer pressed on another row was lost. Each answer sent
/// from the window joins this line instead: it goes when the answers before it have ended and the
/// model is free. One that waits longer than `patience` is sent anyway, and the model's own
/// sentence says why it wasn't taken.
@MainActor
final class NetworkAnswerQueue {
    static let shared = NetworkAnswerQueue()

    var patience: Duration = .seconds(20)
    private var last: Task<Void, Never>?

    func send(on model: MultiplayerModel, _ work: @escaping @MainActor () async -> NetworkActionResult) async -> NetworkActionResult {
        let previous = last, patience = patience
        let task = Task { @MainActor () -> NetworkActionResult in
            await previous?.value
            let clock = ContinuousClock(), deadline = clock.now + patience
            while model.isBusy, clock.now < deadline { try? await Task.sleep(for: .milliseconds(40)) }
            return await work()
        }
        last = Task { @MainActor in _ = await task.value }
        return await task.value
    }
}

extension NetworkPageActions {
    /// Every result-bearing network action, sent to the network model's own per-request calls
    /// (MultiplayerActions.swift). Each comes back for that one request, so a row shows its own
    /// outcome; the model's banner text is unchanged. The answers (accept, decline, approve, deny,
    /// withdraw) go through `NetworkAnswerQueue`, so a second one pressed at once is not lost.
    @MainActor static func live(_ model: MultiplayerModel, queue: NetworkAnswerQueue = .shared) -> NetworkPageActions {
        NetworkPageActions(
            acceptFriend: { request, server in
                await queue.send(on: model) { NetworkActionResult(await model.acceptFriend(request, on: server)) }
            },
            // A declined request leaves its row at once, so the page's band says what happened.
            declineFriend: { request, server in
                await queue.send(on: model) {
                    let result = NetworkActionResult(await model.declineFriend(request, on: server))
                    if result.isDone, model.notice == nil {
                        let who = request.handle.isEmpty ? "They" : request.handle.multiplayerDisplay
                        model.post(notice: result.message ?? "Declined. \(who) can ask again.")
                    }
                    return result
                }
            },
            // Read again at the moment of sending, after the answers before it: an approval the
            // network no longer lists, or whose time is up, is not sent. The model still decides
            // everything else, an approval already answered among it.
            decide: { approval, server, approve in
                await queue.send(on: model) {
                    if let refused = NetworkApprovalSendCheck.refusal(approval, on: server,
                                                                      listed: model.share.approvals[server] ?? [],
                                                                      now: model.currentDate(), approve: approve) {
                        return refused
                    }
                    return NetworkActionResult(await model.decide(approval, on: server, approve: approve))
                }
            },
            removeAccess: { request, server, declining in
                await queue.send(on: model) { NetworkActionResult(await model.remove(request, on: server, declining: declining)) }
            },
            // Fills the sheet's draft without moving the tray. The window then hosts the sheet.
            prepareGrant: { server, handle, resource, actions in
                model.share.prepareGrant(on: server, handle: handle, resourceID: resource, actions: actions)
            },
            // The hosted sheet sends its own grant. This is the same call, for a caller without it.
            sendGrant: { _ in NetworkActionResult(await model.sendGrant()) },
            chooseCheckout: { artifact in MultiplayerFilePanel.chooseCheckout(for: artifact) },
            // The model answers for this one artifact, and names a saved file's final name.
            applyArtifact: { draft, row in
                NetworkActionResult(await model.apply(artifact: draft.index, of: row, on: draft.server, checkout: draft.checkout))
            })
    }
}

// MARK: - Live state and page

/// The window's own part of the network pages: what is open, what it read, what is being typed,
/// and how each row's last action ended. It stands where the tray's route used to.
@Observable @MainActor
final class NetworkPagesLiveState {
    var selection = NetworkPagesSelection()
    let results = NetworkRowResults()
    /// What the window has open. The tray's own route is never read or moved.
    var route = MultiplayerTrayRoute.home
    var thread: MultiplayerLoad<MultiplayerThread> = .loading
    var audit: MultiplayerLoad<[MultiplayerAuditEntry]> = .loading
    /// Only the last list of each relay and the authenticated viewer it was read for.
    var threadLists: [String: NetworkThreadList] = [:]
    private(set) var threadViewer: NetworkThreadViewer?
    /// Changes when the selected thread or viewer changes, including closing and reopening.
    private(set) var threadSelection = 0
    var threadListRead = 0
    /// An exact opening waiting for the Threads list of its own viewer to confirm it.
    var threadToOpen: NetworkThreadOpen?
    /// The certificate check of the open server.
    var probe = MultiplayerProbeState.idle
    var confirmingTrust: String?
    /// The server whose Remove waits for its second press. The window's own, not the tray's.
    var confirmingRemoval: String?
    var confirmingPost = false
    var nickname = ""
    var access = MultiplayerAccessDraft()
    var comment = ""
    var fanout = MultiplayerFanoutDraft()
    private(set) var fanoutViewer: MultiplayerLiveModel.FanoutViewer?
    private(set) var fanoutSelection = 0
    var reviewLink = ""
    var profile = MultiplayerProfileDraft()
    /// A friend's plugin pages, while they show in place of the Directory (PluginRemotePages.swift).
    var pluginPages: PluginRemotePagesModel?
    /// Counts reads, so an answer that arrives after another was asked for is dropped.
    private var reads = 0

    /// The key the open server's fresh check shows, when it can be trusted: TLS was reached and
    /// the key is not the pinned one.
    func trustablePin(for server: MultiplayerServerSummary) -> String? {
        guard probe.address == server.url, let pin = probe.probe?.step(.tls)?.pin, !pin.isEmpty, pin != server.pin else { return nil }
        return pin
    }

    /// The approval a link named, while the route still names it (NetworkApprovalLink.swift).
    private(set) var linkedApproval: NetworkLinkedApproval?
    /// Counts the links opened, so the wait of an earlier one never settles a later one: the same
    /// link opened twice names the same approval both times.
    private var linkedOpens = 0

    /// Opens an approval from a link. Nothing is checked or answered here: the page reads the
    /// approval from the live lists, and says it is looking until they have had time to arrive.
    /// As choosing a row does, it leaves one thing in the aside: an open access request or grant
    /// sheet gives way.
    func open(linkedApproval id: String, on server: String, grace: Duration = CockpitPresentationState.needsYouLinkGrace) {
        open(.share(server, .approval(id)))
        selection.access = nil
        selection.grant = nil
        linkedApproval = NetworkLinkedApproval(server: server, approval: id)
        linkedOpens += 1
        let opened = linkedOpens
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            // Only the latest link's own wait settles it. An earlier wait for the same approval
            // would cut the later one short.
            guard let self, self.linkedOpens == opened, self.linkedApproval?.names(id, on: server) == true else { return }
            self.linkedApproval?.isSettled = true
        }
    }

    /// The hand-off a link named, while the route still names it (NetworkHandoffLink.swift).
    private(set) var linkedHandoff: NetworkLinkedHandoff?
    /// Counts the hand-off links opened, as `linkedOpens` counts the approval links.
    private var linkedHandoffOpens = 0

    /// Opens a hand-off from a link. Only the window's route moves. Nothing is checked, read,
    /// applied or sent here: the page reads the hand-off from the person's own sent list, and says
    /// it is looking until that list has had time to arrive.
    func open(linkedHandoff id: String, on server: String, grace: Duration = CockpitPresentationState.needsYouLinkGrace) {
        open(.share(server, .handoffDetail(request: id)))
        linkedHandoff = NetworkLinkedHandoff(server: server, handoff: id)
        linkedHandoffOpens += 1
        let opened = linkedHandoffOpens
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            // Only the latest link's own wait settles it.
            guard let self, self.linkedHandoffOpens == opened, self.linkedHandoff?.names(id, on: server) == true else { return }
            self.linkedHandoff?.isSettled = true
        }
    }

    var linkedThread: NetworkLinkedThread?
    private var threadLinkOpen = 0

    func open(linkedThread target: NetworkThreadTarget, viewer: NetworkThreadViewer?,
              grace: Duration = CommanderOpenRequest.linkGrace) {
        open(.home)
        linkedThread = NetworkLinkedThread(target: target, viewer: viewer)
        threadLinkOpen += 1
        let opened = threadLinkOpen
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.threadLinkOpen == opened, self.linkedThread?.target == target else { return }
            self.linkedThread?.isSettled = true
        }
    }

    var linkedFanout: NetworkLinkedFanout?
    private var fanoutLinkOpen = 0

    func open(linkedFanout target: NetworkFanoutTarget, viewer: MultiplayerLiveModel.FanoutViewer?,
              grace: Duration = CommanderOpenRequest.linkGrace) {
        open(.home)
        linkedFanout = NetworkLinkedFanout(target: target, viewer: viewer)
        fanoutLinkOpen += 1
        let opened = fanoutLinkOpen
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.fanoutLinkOpen == opened, self.linkedFanout?.target == target else { return }
            self.linkedFanout?.isSettled = true
        }
    }

    var linkedAudit: NetworkLinkedAudit?
    private var auditLinkOpen = 0

    func open(linkedAudit link: NetworkAuditLink, viewer: NetworkThreadViewer?,
              grace: Duration = CommanderOpenRequest.linkGrace) {
        open(.home)
        linkedAudit = NetworkLinkedAudit(link: link, viewer: viewer)
        audit = .loading
        auditLinkOpen += 1
        let opened = auditLinkOpen
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.auditLinkOpen == opened, self.linkedAudit?.link == link else { return }
            self.linkedAudit?.isSettled = true
        }
    }

    private var grantLinkOpen = 0

    func open(linkedGrant link: NetworkGrantLink, viewer: NetworkThreadViewer?,
              grace: Duration = CommanderOpenRequest.linkGrace) {
        open(.home)
        selection.shared = nil
        selection.sharedViewer = viewer
        selection.linkedGrant = NetworkLinkedGrant(link: link)
        selection.grant = nil
        selection.composer = nil
        selection.revoking = nil
        grantLinkOpen += 1
        let opened = grantLinkOpen
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.grantLinkOpen == opened, self.selection.linkedGrant?.link == link else { return }
            self.selection.linkedGrant?.isSettled = true
        }
    }

    func closeLinkedGrant() {
        guard selection.linkedGrant != nil else { return }
        selection.shared = nil
        selection.sharedViewer = nil
        selection.linkedGrant = nil
        selection.revoking = nil
    }

    private var friendLinkOpen = 0

    /// The People page resolves the friend against its own visible lists. Opening a link only
    /// changes the window’s selection and gives the existing reads time to reach the page.
    func open(linkedFriend handle: String, on server: String, grace: Duration = CockpitPresentationState.needsYouLinkGrace) {
        let target = NetworkFriendTarget(server: server, handle: handle)
        open(.home)
        selection.friend = nil
        selection.grant = nil
        selection.composer = nil
        selection.person = target
        selection.lookingForPerson = true
        friendLinkOpen += 1
        let opened = friendLinkOpen
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.friendLinkOpen == opened, self.selection.person == target else { return }
            self.selection.lookingForPerson = false
        }
    }

    /// Shows a page of the window. Confirmations of the page left behind are put away, and so is
    /// a link's approval or hand-off once the route names anything else.
    func open(_ next: MultiplayerTrayRoute, threadViewer viewer: NetworkThreadViewer? = nil,
              fanoutViewer nextFanoutViewer: MultiplayerLiveModel.FanoutViewer? = nil) {
        threadToOpen = nil
        if viewer != threadViewer || NetworkThreadTarget(route: next) != NetworkThreadTarget(route: route) {
            threadSelection += 1
            thread = .loading
            comment = ""
        }
        if fanoutViewer != nil || nextFanoutViewer != nil { fanoutSelection += 1 }
        route = next
        threadViewer = viewer
        fanoutViewer = nextFanoutViewer
        linkedApproval = nil
        linkedHandoff = nil
        linkedThread = nil
        linkedFanout = nil
        linkedAudit = nil
        confirmingTrust = nil
        confirmingPost = false
        selection.apply = nil
    }

    /// Starts a read and says whether its answer is still the one wanted when it arrives.
    func beginRead() -> Int {
        reads += 1
        return reads
    }

    func isCurrent(_ read: Int) -> Bool { read == reads }
}

/// The page for a network place, bound to the network model.
struct LiveNetworkPage: View {
    let place: String
    var model: MultiplayerModel
    @Bindable var state: NetworkPagesLiveState
    /// Goes to another place of the window.
    let go: (String) -> Void
    /// Shows the network panel in its own window.
    let openPanel: (() -> Void)?
    /// The keyboard focus of the window that draws the page, handed down by its shell. Nil where
    /// the page is drawn alone.
    @Environment(\.windowFocus) private var focus

    var body: some View {
        Group {
            if place == NetworkPlace.directory, let remote = state.pluginPages {
                // A friend's plugin pages take the Directory's place until the person goes back.
                PluginRemotePagesPage(crumbs: ["Network", NetworkPlace.title(NetworkPlace.directory)], model: remote,
                                      close: { state.pluginPages = nil })
            } else if place == NetworkPlace.approvals, !model.share.pendingApprovals.isEmpty {
                // A request that counts down is read again each second, so its time left stays true.
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    NetworkPageView(place: place, pages: pages(now: context.date))
                }
            } else {
                NetworkPageView(place: place, pages: pages(now: nil))
            }
        }
        .task(id: place) { enter() }
        .task(id: place == NetworkPlace.threads ? model.threadViewers : nil) {
            if place == NetworkPlace.threads {
                LiveNetworkIntents(model: model, state: state, go: go).readThreads()
            }
        }
        .task(id: place == NetworkPlace.fanout ? model.threadViewers : nil) {
            if place == NetworkPlace.fanout {
                await LiveNetworkIntents(model: model, state: state, go: go).readFanouts()
            }
        }
        .onChange(of: linkedFanoutIsListed) { _, listed in
            if listed { LiveNetworkIntents(model: model, state: state, go: go).resolveLinkedFanout() }
        }
        .onChange(of: auditLinkViewer) {
            LiveNetworkIntents(model: model, state: state, go: go).resolveLinkedAudit()
        }
        .onChange(of: linkedAuditIsListed) {
            LiveNetworkIntents(model: model, state: state, go: go).resolveLinkedAudit()
        }
        .onChange(of: grantLinkViewer) {
            LiveNetworkIntents(model: model, state: state, go: go).resolveLinkedGrant()
        }
        .onChange(of: linkedGrantIsListed) {
            LiveNetworkIntents(model: model, state: state, go: go).resolveLinkedGrant()
        }
        // The band says how the last action on this page ended. It does not follow to another page,
        // and what an action on a Teams page or in the tray said does not arrive with the window.
        .onAppear {
            model.dismissNotice()
            model.dismissFailure()
        }
        .onChange(of: place) { previous, _ in
            if previous == NetworkPlace.fanout { state.linkedFanout = nil }
            if previous == NetworkPlace.shared { state.closeLinkedGrant() }
            if previous == NetworkPlace.audit, state.linkedAudit != nil { state.open(.home) }
            if previous == NetworkPlace.threads {
                state.threadToOpen = nil
                state.linkedThread = nil
            }
            model.dismissNotice()
            model.dismissFailure()
        }
        .onDisappear {
            if place == NetworkPlace.fanout { state.linkedFanout = nil }
            if place == NetworkPlace.shared { state.closeLinkedGrant() }
            if place == NetworkPlace.audit, state.linkedAudit != nil { state.open(.home) }
            if place == NetworkPlace.threads {
                state.threadToOpen = nil
                state.linkedThread = nil
            }
            model.dismissNotice()
            model.dismissFailure()
        }
    }

    private var linkedFanoutIsListed: Bool {
        guard place == NetworkPlace.fanout, let target = state.linkedFanout?.target else { return false }
        return model.share.live.visibleFanouts(on: target.server).contains { $0.request == target.request }
    }

    private var auditLinkViewer: NetworkThreadViewer? {
        guard place == NetworkPlace.audit, let link = state.linkedAudit?.link else { return nil }
        return model.threadViewer(on: link.server)
    }

    private var linkedAuditIsListed: Bool {
        guard place == NetworkPlace.audit, let link = state.linkedAudit?.link else { return false }
        return model.listsAuditResource(link)
    }

    private var grantLinkViewer: NetworkThreadViewer? {
        guard place == NetworkPlace.shared, let link = state.selection.linkedGrant?.link else { return nil }
        return model.threadViewer(on: link.server)
    }

    private var linkedGrantIsListed: Bool {
        guard place == NetworkPlace.shared, let link = state.selection.linkedGrant?.link else { return false }
        return model.listedGrant(link) != nil
    }

    /// Opens what a place shows first: the audit log of the first server you're signed in to.
    /// Servers opens nothing by itself; its aside opens when a row is chosen or a route names a
    /// server, and the table's state column already marks a blocked server.
    private func enter() {
        let live = LiveNetworkIntents(model: model, state: state, go: go)
        switch place {
        case NetworkPlace.audit:
            if state.linkedAudit != nil {
                live.resolveLinkedAudit()
                return
            }
            if case .share(_, .audit) = state.route { return }
            if let first = model.friendServers.first { live.openAudit("", on: first.id) }
        case NetworkPlace.shared:
            live.resolveLinkedGrant()
        default:
            break
        }
    }

    private func pages(now: Date?) -> NetworkPages {
        @Bindable var share = model.share
        @Bindable var model = model
        let drafts = NetworkPagesDrafts(nickname: $state.nickname, access: $state.access, grant: $share.grantDraft,
                                        comment: $state.comment, fanout: $state.fanout, reviewLink: $state.reviewLink,
                                        profile: $state.profile, activityServer: $model.activityServer,
                                        activityFriend: $model.activityFriend)
        let network = self.model, state = state
        let intents = LiveNetworkIntents(model: network, state: state, go: go)
        return NetworkPages(content: NetworkPagesContent(model: network, state: state, now: now),
                            selection: state.selection, drafts: drafts, actions: intents.actions(openPanel: openPanel),
                            grantHost: { _ in
                                // The fields scroll inside the form while its actions stay in reach.
                                AnyView(MultiplayerGrantHost(model: network, onCancel: { state.selection.grant = nil },
                                                             // A refusal stays on the sheet; a grant that went through closes it.
                                                             onFinish: { result in if result.isDone { state.selection.grant = nil } })
                                    .frame(height: networkHostedFormHeight)
                                    .frame(maxWidth: NetworkLayout.inspectorWidth, alignment: .leading))
                            },
                            composerHost: { composer in intents.host(composer) },
                            focus: focus)
    }
}

/// Every intent of the live pages. Each changes the window's own state or calls a model method
/// that names its target; none reads or moves the tray's route.
@MainActor
struct LiveNetworkIntents {
    let model: MultiplayerModel
    let state: NetworkPagesLiveState
    let go: (String) -> Void

    private var share: MultiplayerShareModel { model.share }
    private var live: MultiplayerLiveModel { model.share.live }

    // MARK: Opening and reading

    func openServer(_ id: String) {
        guard let server = model.server(id) else { return }
        state.open(.server(id))
        state.nickname = server.name
        state.probe = .idle
        // A blocked server's page is its certificate review, so the new key is read at once.
        if server.state == .certChanged { checkCertificate(server) }
    }

    func checkCertificate(_ server: MultiplayerServerSummary) {
        guard !state.probe.isRunning else { return }
        state.confirmingTrust = nil
        state.probe = .running(address: server.url)
        Task {
            switch await model.checkCertificate(of: server) {
            case .loaded(let probe): state.probe = .finished(probe, address: server.url)
            case .failed(let message): state.probe = .failed(address: server.url, message: message)
            case .loading: state.probe = .idle
            }
        }
    }

    func openLinkedThread(_ request: String, on server: String) {
        let target = NetworkThreadTarget(server: server, request: request)
        let viewer = model.threadViewer(on: target.server)
        if let viewer, NetworkPagesContent(model: model, state: state).listedThread(target) != nil {
            openThread(NetworkThreadOpen(target: target, viewer: viewer))
        } else {
            state.open(linkedThread: target, viewer: viewer)
            readThreads()
        }
    }

    func openThread(_ request: String, title _: String, on server: String) {
        guard let viewer = model.threadViewer(on: server) else { return }
        let opening = NetworkThreadOpen(target: NetworkThreadTarget(server: server, request: request), viewer: viewer)
        if state.threadLists[server]?.viewer == viewer {
            openThread(opening)
        } else {
            state.threadToOpen = opening
            readThreads()
        }
    }

    private func openThread(_ opening: NetworkThreadOpen) {
        let target = opening.target
        guard model.threadViewer(on: target.server) == opening.viewer,
              let row = NetworkPagesContent(model: model, state: state).listedThread(target) else { return }
        state.open(.share(target.server, .thread(request: target.request, title: row.title)), threadViewer: opening.viewer)
        readThread(target)
    }

    /// Checks again at the time a read or comment is sent or its response is applied.
    private func isCurrentThread(_ target: NetworkThreadTarget, viewer: NetworkThreadViewer, selection: Int) -> Bool {
        state.threadSelection == selection && state.threadViewer == viewer && model.threadViewer(on: target.server) == viewer
            && NetworkThreadTarget(route: state.route) == target
            && NetworkPagesContent(model: model, state: state).listedThread(target) != nil
    }

    private func readThread(_ target: NetworkThreadTarget) {
        let selection = state.threadSelection
        guard let viewer = state.threadViewer, isCurrentThread(target, viewer: viewer, selection: selection) else { return }
        let read = state.beginRead()
        state.thread = .loading
        Task {
            guard state.isCurrent(read), isCurrentThread(target, viewer: viewer, selection: selection) else { return }
            let thread = await share.loadThread(target.request, on: target.server)
            if state.isCurrent(read), isCurrentThread(target, viewer: viewer, selection: selection) { state.thread = thread }
        }
    }

    private func refreshThread(_ target: NetworkThreadTarget) {
        guard let viewer = state.threadViewer,
              isCurrentThread(target, viewer: viewer, selection: state.threadSelection) else { return }
        readThread(target)
        readThreads()
    }

    private func postComment(to target: NetworkThreadTarget) {
        let selection = state.threadSelection
        let text = state.comment
        guard let viewer = state.threadViewer, isCurrentThread(target, viewer: viewer, selection: selection),
              MultiplayerShareModel.canPost(comment: text) else { return }
        let isCurrent: @MainActor () -> Bool = { isCurrentThread(target, viewer: viewer, selection: selection) }
        Task {
            guard isCurrent(), await model.postComment(text, to: target.request, on: target.server,
                                                       whileCurrent: isCurrent).isDone,
                  isCurrent() else { return }
            if state.comment == text { state.comment = "" }
            readThread(target)
            readThreads()
        }
    }

    /// Keeps a previous list on retry only for the same viewer of that relay.
    func readThreads() {
        let viewers = model.threadViewers
        if let linked = state.linkedThread, linked.viewer == nil {
            state.linkedThread?.viewer = viewers[linked.target.server]
        }
        state.threadListRead += 1
        let read = state.threadListRead
        Task {
            var updates: [String: NetworkThreadList] = [:]
            for (server, viewer) in viewers where model.threadViewer(on: server) == viewer {
                if case .loaded(let list) = await share.loadThreads(on: server),
                   model.threadViewer(on: server) == viewer {
                    updates[server] = NetworkThreadList(viewer: viewer, rows: list)
                }
            }
            guard state.threadListRead == read else { return }
            let current = model.threadViewers
            state.threadLists = state.threadLists.filter { server, list in
                model.server(server) != nil && (current[server] == nil || current[server] == list.viewer)
            }
            for (server, list) in updates where current[server] == list.viewer {
                state.threadLists[server] = list
            }
            if let opening = state.threadToOpen {
                state.threadToOpen = nil
                openThread(opening)
            }
            if let linked = state.linkedThread, let viewer = linked.viewer,
               updates[linked.target.server]?.viewer == viewer {
                openThread(NetworkThreadOpen(target: linked.target, viewer: viewer))
            }
        }
    }

    func openLinkedGrant(_ grant: String, on server: String) {
        guard let link = NetworkGrantLink(server: server, grant: grant) else { return }
        state.open(linkedGrant: link, viewer: model.threadViewer(on: server))
        resolveLinkedGrant()
    }

    func resolveLinkedGrant() {
        guard let link = state.selection.linkedGrant?.link, let viewer = model.threadViewer(on: link.server) else { return }
        if state.selection.sharedViewer == nil { state.selection.sharedViewer = viewer }
        guard state.selection.shared == nil, state.selection.sharedViewer == viewer,
              let grant = model.listedGrant(link) else { return }
        state.selection.shared = "\(link.server)/\(grant.resource)"
    }

    func openLinkedAudit(_ resource: String, on server: String) {
        guard let link = NetworkAuditLink(server: server, resource: resource) else { return }
        state.open(linkedAudit: link, viewer: model.threadViewer(on: server))
        resolveLinkedAudit()
    }

    func resolveLinkedAudit() {
        guard let pending = state.linkedAudit else { return }
        if pending.viewer == nil { state.linkedAudit?.viewer = model.threadViewer(on: pending.link.server) }
        guard let linked = state.linkedAudit else { return }
        let link = linked.link
        let route = MultiplayerTrayRoute.share(link.server, .audit(resource: link.resource))
        if !model.canReadLinkedAudit(linked) {
            if state.route == route {
                state.open(.home)
                state.linkedAudit = linked
                state.audit = .loading
            }
            return
        }
        guard state.route != route else { return }
        state.open(route)
        state.linkedAudit = linked
        readAudit(link.resource, on: link.server)
    }

    func openAudit(_ resource: String, on server: String) {
        state.open(.share(server, .audit(resource: resource)))
        readAudit(resource, on: server)
    }

    private func readAudit(_ resource: String, on server: String) {
        let linked = state.linkedAudit
        let read = state.beginRead()
        let route = state.route
        let isCurrent = {
            state.isCurrent(read) && state.route == route && (linked.map(model.canReadLinkedAudit) ?? true)
        }
        state.audit = .loading
        Task {
            guard isCurrent() else { return }
            let audit = await share.loadAudit(resource, on: server)
            guard isCurrent() else { return }
            if linked != nil, case .loaded(let entries) = audit {
                state.audit = .loaded(entries.filter { $0.resource == resource })
            } else {
                state.audit = audit
            }
        }
    }

    /// Reads the open thread or audit log again.
    func reload() {
        guard case .share(let server, let page) = state.route else { return }
        switch page {
        case .thread(let request, _): refreshThread(NetworkThreadTarget(server: server, request: request))
        case .audit(let resource):
            if let linked = state.linkedAudit {
                if model.canReadLinkedAudit(linked) { readAudit(resource, on: server) }
            } else {
                openAudit(resource, on: server)
            }
        default: break
        }
    }

    func openLinkedFanout(_ request: String, on server: String) {
        let target = NetworkFanoutTarget(server: server, request: request)
        state.open(linkedFanout: target, viewer: live.fanoutViewer(on: server))
        resolveLinkedFanout()
        if state.linkedFanout != nil { Task { await readFanouts() } }
    }

    func readFanouts() async {
        resolveLinkedFanout()
        await live.loadSentFanoutsIfNeeded()
        if !Task.isCancelled { resolveLinkedFanout() }
    }

    func resolveLinkedFanout() {
        guard let linked = state.linkedFanout,
              let viewer = live.fanoutViewer(on: linked.target.server) else { return }
        if linked.viewer == nil { state.linkedFanout?.viewer = viewer }
        guard linked.viewer == nil || linked.viewer == viewer else { return }
        openWork(.fanout, request: linked.target.request, on: linked.target.server)
    }

    /// Opens a hand-off, a review or a fan-out you sent. It is in the model's lists already.
    func openWork(_ kind: MultiplayerRemoteWork.Kind, request: String, on server: String) {
        switch kind {
        case .handoff:
            state.open(.share(server, .handoffDetail(request: request)))
        case .review:
            state.open(.share(server, .review(request: request)))
            state.reviewLink = live.reviewLink(request)
        case .fanout:
            let target = NetworkFanoutTarget(server: server, request: request)
            guard let viewer = live.fanoutViewer(on: server),
                  NetworkPagesContent(model: model, state: state).listedFanout(target) != nil else { return }
            state.open(.share(server, .compare(request: request)), fanoutViewer: viewer)
        }
    }

    // MARK: Hosted composers

    /// The network model's own host for a composer, at its full height because the page scrolls.
    func host(_ composer: NetworkComposer) -> AnyView {
        let model = model, state = state
        let close = { state.selection.composer = nil }
        /// A composer that sent what it was for closes; a refusal stays on it.
        let finish: (MultiplayerActionResult) -> Void = { result in if result.isDone { close() } }
        // A resource's result may arrive after the paired list opens a different resource.
        let isCurrentDirectoryComposer = { state.selection.composer == composer }
        let closeDirectory = { if isCurrentDirectoryComposer() { close() } }
        switch composer {
        case .consult(let server, let resource):
            let viewer = model.threadViewer(on: server)
            // Reset the hosted reply when the relay changes accounts.
            return AnyView(MultiplayerConsultHost(model: model, server: server, resource: resource, scrolls: false,
                                                  onCancel: closeDirectory, onFinish: { _ in },
                                                  onThread: { sent in
                                                      guard isCurrentDirectoryComposer(), let viewer, model.threadViewer(on: server) == viewer else { return }
                                                      closeDirectory()
                                                      let target = NetworkThreadTarget(server: server, request: sent.request)
                                                      state.threadToOpen = NetworkThreadOpen(target: target, viewer: viewer)
                                                      go(NetworkPlace.threads)
                                                      readThreads()
                                                  }).id(viewer))
        case .handoff(let server, let resource):
            return AnyView(MultiplayerHandoffHost(model: model, server: server, resource: resource, scrolls: false,
                                                  onCancel: closeDirectory, onFinish: { result in
                                                      guard result.isDone, isCurrentDirectoryComposer() else { return }
                                                      closeDirectory()
                                                      go(NetworkPlace.handoffs)
                                                      openWork(.handoff, request: result.id, on: server)
                                                  }))
        case .reviewRequest(let server, let resource):
            return AnyView(MultiplayerReviewRequestHost(model: model, server: server, resource: resource, scrolls: false,
                                                        onCancel: closeDirectory, onFinish: { result in
                                                            guard result.isDone, isCurrentDirectoryComposer() else { return }
                                                            closeDirectory()
                                                            go(NetworkPlace.handoffs)
                                                            openWork(.review, request: result.id, on: server)
                                                        }))
        case .watch(let server, let resource):
            // A watch stays open while it is read; a suggestion's reply shows on it.
            return AnyView(MultiplayerWatchHost(model: model, server: server, resource: resource, scrolls: false,
                                                onCancel: closeDirectory, onFinish: { _ in }))
        case .addFriend(let server):
            return AnyView(MultiplayerAddFriendHost(model: model, server: server, scrolls: false, onCancel: close, onFinish: finish))
        case .invite(let server):
            // The link shows on the form to be copied, so it stays open.
            return AnyView(MultiplayerInviteHost(model: model, server: server, onCancel: close, onFinish: { _ in })
                .frame(height: networkHostedFormHeight)
                .frame(maxWidth: NetworkLayout.inspectorWidth, alignment: .leading))
        case .membership(let server):
            return AnyView(MultiplayerMembershipHost(model: model, server: server, scrolls: false, onCancel: close, onFinish: finish))
        case .addServer:
            return AnyView(MultiplayerAddServerHost(model: model, scrolls: false, onCancel: close,
                                                    onFinish: { result in
                                                        guard result.isDone else { return }
                                                        close()
                                                        openServer(result.server)
                                                    },
                                                    onOpenExisting: { server in
                                                        close()
                                                        openServer(server.id)
                                                    }))
        }
    }

    // MARK: Actions

    func actions(openPanel: (() -> Void)?) -> NetworkPagesActions {
        let model = model, share = model.share, live = model.share.live, state = state
        func compose(_ composer: NetworkComposer) { state.selection.composer = composer }

        var actions = NetworkPagesActions()
        actions.go = go
        actions.select = { state.selection = $0 }
        actions.openPanel = openPanel
        actions.dismissNotice = { model.dismissNotice() }
        actions.dismissFailure = { model.dismissFailure() }
        actions.refresh = { model.refreshAll() }
        actions.close = { state.open(.home) }
        actions.back = { state.open(.home) }
        actions.closeGrant = { state.selection.grant = nil }
        actions.closeComposer = { state.selection.composer = nil }
        actions.bind(.live(model), results: state.results,
                     openGrant: { state.selection.grant = $0 },
                     grantServer: { state.selection.grant },
                     grantFinished: { result in if result.isDone { state.selection.grant = nil } })
        actions.bindApply(.live(model), results: state.results,
                          draft: { state.selection.apply },
                          setDraft: { state.selection.apply = $0 },
                          row: { share.handoff($0.request, on: $0.server) })
        actions.setGrantServer = { share.setGrantServer($0) }
        actions.reconcileGrant = { share.reconcileGrantActions() }
        actions.toggleGrantAction = { share.toggleGrantAction($0) }

        // Servers
        actions.openServer = { openServer($0) }
        actions.addServer = { compose(.addServer) }
        actions.signIn = { model.signIn($0) }
        actions.signOut = { model.signOut($0) }
        actions.rename = {
            guard case .server(let id) = state.route, let server = model.server(id) else { return }
            let name = state.nickname
            Task {
                let result = await model.rename(server, to: name)
                if result.isDone, let renamed = model.server(id) { state.nickname = renamed.name }
            }
        }
        actions.setAutoConnect = { model.setAutoConnect($0, $1) }
        actions.toggleFavorite = { model.toggleFavorite($0) }
        // The second press is the window's own, and the removal names its server: a tray on any
        // other page stays there.
        actions.askRemove = { server in
            state.confirmingTrust = nil
            state.confirmingRemoval = server.id
        }
        actions.cancelRemove = { state.confirmingRemoval = nil }
        actions.confirmRemove = {
            guard let id = state.confirmingRemoval, let server = model.server(id) else { return }
            state.confirmingRemoval = nil
            Task {
                if await model.remove(server).isDone, state.route == .server(id) { state.open(.home) }
            }
        }
        actions.checkCertificate = { checkCertificate($0) }
        actions.askTrust = { server in
            guard !model.isBusy, state.trustablePin(for: server) != nil else { return }
            state.confirmingRemoval = nil
            state.confirmingTrust = server.id
        }
        actions.cancelTrust = { state.confirmingTrust = nil }
        actions.confirmTrust = {
            guard let id = state.confirmingTrust, let server = model.server(id), let pin = state.trustablePin(for: server) else { return }
            state.confirmingTrust = nil
            Task {
                // The model checks the server once more itself and pins only the key confirmed here.
                if await model.trust(server, confirming: pin).isDone { state.probe = .idle }
            }
        }

        // A friend's shared plugin pages open in the Directory's place. The list is read once, now.
        if let client = model.client {
            actions.pluginPages = { entry, server in
                let source = PluginRemoteSource(server: server, serverName: model.server(server)?.name ?? "", resource: entry.id,
                                                resourceName: entry.name, owner: entry.owner)
                let pages = PluginRemotePagesModel(source: source, api: .live(client))
                state.pluginPages = pages
                Task { await pages.readList() }
            }
        }

        // Directory. Each composer is the network model's own host, shown on the page.
        actions.requestAccess = { entry, server in
            state.access = MultiplayerAccessDraft(actions: entry.requestable.count == 1 ? Set(entry.requestable) : [])
            state.open(.share(server, .requestAccess(resource: entry.id)))
        }
        actions.sendAccessRequest = {
            guard case .share(let server, .requestAccess(let resource)) = state.route else { return }
            let draft = state.access
            Task {
                if await model.sendAccessRequest(draft, for: resource, on: server).isDone,
                   state.route == .share(server, .requestAccess(resource: resource)) { state.open(.home) }
            }
        }
        actions.consult = { entry, server in compose(.consult(server: server, resource: entry.id)) }
        actions.handOff = { entry, server in compose(.handoff(server: server, resource: entry.id)) }
        actions.watch = { entry, server in compose(.watch(server: server, resource: entry.id)) }
        actions.requestReview = { entry, server in compose(.reviewRequest(server: server, resource: entry.id)) }

        // Approvals
        actions.openApproval = { id, server in state.open(.share(server, .approval(id))) }

        // Hand-offs and reviews. Apply is bound above: choose a checkout, confirm, then the result.
        actions.openHandoff = { request, server in openWork(.handoff, request: request, on: server) }
        actions.check = { row, server, result in Task { _ = await model.checkHandoff(row, on: server, result: result) } }
        actions.openReview = { request, server in openWork(.review, request: request, on: server) }
        actions.askPost = { state.confirmingPost = true }
        actions.cancelPost = { state.confirmingPost = false }
        actions.confirmPost = {
            guard case .share(let server, .review(let request)) = state.route else { return }
            let link = state.reviewLink
            state.confirmingPost = false
            Task { _ = await model.postReview(request, on: server, to: link) }
        }

        // Threads and audit
        actions.openThread = { request, title, server in openThread(request, title: title, on: server) }
        actions.postComment = {
            if let target = NetworkThreadTarget(route: state.route) { postComment(to: target) }
        }
        actions.refreshThread = { refreshThread($0) }
        actions.postThreadComment = { postComment(to: $0) }
        actions.openAudit = { resource, server in openAudit(resource, on: server) }
        actions.reload = { reload() }

        // Fan-out
        actions.openFanout = { request, server in openWork(.fanout, request: request, on: server) }
        actions.chooseWinner = { child, request, server in
            let target = NetworkFanoutTarget(server: server, request: request)
            let content = NetworkPagesContent(model: model, state: state)
            guard content.currentFanoutChild(child, in: target)?.succeeded == true else { return }
            live.chooseWinner(child, of: request, on: server)
        }
        actions.openFanoutChildThread = { child, target in
            let content = NetworkPagesContent(model: model, state: state)
            guard let answer = content.currentFanoutChild(child, in: target) else { return }
            let thread = NetworkThreadTarget(server: target.server, request: answer.id)
            if let viewer = model.threadViewer(on: target.server), state.threadLists[target.server]?.viewer == viewer,
               content.listedThread(thread) == nil { return }
            go(NetworkPlace.threads)
            openThread(thread.request, title: "", on: thread.server)
        }
        actions.startFanout = { server in
            guard let viewer = live.fanoutViewer(on: server) else { return }
            let targets = live.fanoutTargets(on: server)
            state.fanout = MultiplayerFanoutDraft(targets: targets.count == 2 ? Set(targets.map(\.id)) : [])
            state.open(.share(server, .fanout), fanoutViewer: viewer)
        }
        actions.toggleFanoutTarget = { resource in
            guard case .share(let server, .fanout) = state.route,
                  let viewer = live.fanoutViewer(on: server), state.fanoutViewer == viewer else { return }
            if state.fanout.targets.contains(resource) { state.fanout.targets.remove(resource) } else { state.fanout.targets.insert(resource) }
        }
        actions.sendFanout = {
            guard case .share(let server, .fanout) = state.route,
                  let viewer = live.fanoutViewer(on: server), state.fanoutViewer == viewer else { return }
            let draft = state.fanout
            let selection = state.fanoutSelection
            Task {
                guard state.fanoutSelection == selection, live.fanoutViewer(on: server) == viewer else { return }
                let result = await model.sendFanout(draft, on: server)
                guard result.isDone, state.fanoutSelection == selection, live.fanoutViewer(on: server) == viewer else { return }
                state.fanout = MultiplayerFanoutDraft()
                openWork(.fanout, request: result.id, on: server)
            }
        }

        // Shared
        actions.takeBack = { handover, server in live.takeBack(handover, on: server) }
        actions.revoke = { grant, server in
            let viewer = model.threadViewer(on: server)
            let selectedViewer = state.selection.sharedViewer
            let linked = state.selection.linkedGrant?.link
            state.results.run(NetworkActionResult.key(.grant, grant.id, on: server)) {
                guard let viewer, model.threadViewer(on: server) == viewer,
                      selectedViewer == nil || selectedViewer == viewer,
                      let status = model.session(server)?.status,
                      status.resources.contains(where: { $0.id == grant.resource }), status.grants.contains(grant) else {
                    return .failed(id: grant.id, server: server, reason: "This grant is no longer listed for you on this server.")
                }
                if let linked {
                    guard state.selection.linkedGrant?.link == linked,
                          linked.server == server, linked.grant == grant.id,
                          state.selection.shared == "\(server)/\(grant.resource)" else {
                        return .failed(id: grant.id, server: server, reason: "This is no longer the selected grant.")
                    }
                }
                return NetworkActionResult(await model.revoke(grant, on: server))
            }
        }

        // People. Adding a friend, inviting and membership are hosted on the page.
        actions.addFriend = { server in compose(.addFriend(server: server)) }
        actions.invite = { server in compose(.invite(server: server)) }
        actions.membership = { server in compose(.membership(server: server)) }
        actions.editProfile = { server in
            guard let draft = model.profileDraft(on: server) else { return }
            state.profile = draft
            state.open(.profile(server))
            if let handle = model.session(server)?.status?.handle { model.loadAvatar(server: server, handle: handle) }
        }
        actions.choosePicture = { if let picture = MultiplayerPictureFile.choose() { pick(picture) } }
        actions.dropPicture = { pick($0) }
        actions.removePicture = {
            guard case .profile(let id) = state.route else { return }
            state.profile.avatar = model.avatar(server: id, handle: state.profile.savedHandle) == nil ? .keep : .remove
        }
        actions.saveProfile = {
            guard case .profile(let id) = state.route else { return }
            let draft = state.profile
            Task {
                if await model.saveProfile(draft, on: id).isDone, state.route == .profile(id) { state.open(.home) }
            }
        }
        actions.markActivitySeen = { model.markActivitySeen() }
        actions.loadAvatar = { handle, server in model.loadAvatar(server: server, handle: handle) }
        return actions
    }

    /// Readies a picked image as the new picture, in the window's own draft.
    private func pick(_ file: Data) {
        guard let encoded = MultiplayerAvatarEncoder.encode(file) else {
            model.post(failure: "Commander can’t use that file as a picture. Choose a PNG or JPEG image.")
            return
        }
        model.post(failure: nil)
        state.profile.avatar = .replace(encoded)
    }
}
