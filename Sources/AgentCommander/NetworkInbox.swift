import Foundation

/// Network keeps request data, decision routing and grant presentation with the window's Network session.
enum NetworkInboxDecision {
    case open(String)
    case submit(hold: Duration?, work: @MainActor () async -> NetworkActionResult)
}

/// The network model's intents the shell can ask for. Answers go through `answers`, the same
/// boundary the network pages use, and each comes back for its own request.
struct ShellNetworkActions {
    var answers = NetworkPageActions()
    /// Shows the network panel in its own window. Nil where there is no network helper.
    var openNetworkPanel: (@MainActor () -> Void)? = nil
    /// Fills the grant sheet from a friend's access request. False when the server can't take it.
    var reviewAccess: @MainActor (MultiplayerPending<MultiplayerAccessRequest>) -> Bool = { _ in false }
}

extension LiveShell {
    static func id(_ approval: MultiplayerPending<MultiplayerApproval>) -> String { "approval:\(approval.id)" }
    static func id(_ access: MultiplayerPending<MultiplayerAccessRequest>) -> String { "access:\(access.id)" }
    static func id(_ friend: NetworkInboxSnapshot.FriendRequest) -> String { "friend:\(friend.id)" }
}

/// The Network requests a single window reads for its inbox, including retained answers.
struct NetworkInboxSnapshot {
    struct FriendRequest: Identifiable {
        let server: String
        let request: MultiplayerIncoming

        var id: String { "\(server)/\(request.id)" }
    }

    var serverNames: [String: String] = [:]
    var approvals: [MultiplayerPending<MultiplayerApproval>] = []
    var access: [MultiplayerPending<MultiplayerAccessRequest>] = []
    var answers: [String: MultiplayerAnswer] = [:]
    var friendRequests: [FriendRequest] = []
    var resourceNames: [String: String] = [:]

    init() {}

    @MainActor init(model: MultiplayerModel) {
        self.init()
        for server in model.servers where serverNames[server.id] == nil {
            serverNames[server.id] = server.displayName
        }
        // Every listed row, with the network's own word on the answered ones. The network holds an
        // answered row for a moment so its outcome can be read; the window filters nothing out.
        approvals = model.share.pendingApprovals
        access = model.share.pendingAccess
        for pending in approvals {
            if let answer = model.share.answer(for: pending.item, on: pending.server) { answers[LiveShell.id(pending)] = answer }
        }
        for pending in access {
            if let answer = model.share.answer(for: pending.item, on: pending.server) { answers[LiveShell.id(pending)] = answer }
        }
        // The same rule as the tray's friend groups: a server's requests show only while its
        // session is online and its certificate is the pinned one.
        friendRequests = model.servers.flatMap { server -> [FriendRequest] in
            guard server.state != .certChanged, let session = model.session(server.id), session.isOnline else { return [] }
            return (session.status?.incoming ?? []).map { FriendRequest(server: server.id, request: $0) }
        }
        for pending in approvals {
            resourceNames["\(pending.server)/\(pending.item.resource)"] = model.share.resourceName(pending.item.resource, on: pending.server)
        }
        for pending in access {
            resourceNames["\(pending.server)/\(pending.item.resource)"] = model.share.resourceName(pending.item.resource, on: pending.server)
        }
    }

    func serverName(_ id: String) -> String { serverNames[id] ?? id }

    /// The listed requests that still wait, without a retained outcome.
    var waitingApprovals: [MultiplayerPending<MultiplayerApproval>] { approvals.filter { answers[LiveShell.id($0)] == nil } }
    var waitingAccess: [MultiplayerPending<MultiplayerAccessRequest>] { access.filter { answers[LiveShell.id($0)] == nil } }

    func resourceName(_ resource: String, on server: String) -> String {
        (resourceNames["\(server)/\(resource)"] ?? resource).sanitizedForDisplay
    }
}

/// Projects Network requests for the inbox and its review. The window owns sorting and transient feedback.
enum NetworkInbox {
    @MainActor static func items(_ network: NetworkInboxSnapshot, at now: Date) -> [NeedsYouItem] {
        var items = network.approvals.map { pending in
            let approval = pending.item
            let server = network.serverName(pending.server)
            let name = "\(network.resourceName(approval.resource, on: pending.server)) on \(server)"
            let detail = approval.isSuggestion
                ? (approval.request.isEmpty ? "For \(name)." : "For \(name): \(approval.request)")
                : (approval.request.isEmpty ? "\(name). Grant is set to Ask each time." : "\(name): \(approval.request)")
            // An answered row keeps its place with its outcome, and its countdown stops.
            let answer = network.answers[LiveShell.id(pending)]
            var item = NeedsYouItem(id: LiveShell.id(pending), kind: .networkApproval,
                                    origin: .friend(handle: handle(approval.peer), server: server, serverID: pending.server),
                                    title: approval.headline, detail: detail,
                                    waiting: answer == nil ? approval.arrived.map { max(0, now.timeIntervalSince($0)) } : nil,
                                    expiresIn: answer == nil ? approval.expires.map { max(0, $0.timeIntervalSince(now)) } : nil)
            // A queued workspace hand-off is started or declined, one item at a time.
            if approval.workspaceHandoff { item.answers = [.decline, .start] }
            item.decision = answer.map { Self.decision($0, handoff: approval.workspaceHandoff) }
            return item
        }
        items += network.access.map { pending in
            let request = pending.item
            let server = network.serverName(pending.server)
            let answer = network.answers[LiveShell.id(pending)]
            var item = NeedsYouItem(id: LiveShell.id(pending), kind: .accessRequest,
                                    origin: .friend(handle: handle(request.requester), server: server, serverID: pending.server),
                                    title: "\(handle(request.requester)) asks for access",
                                    detail: "\(network.resourceName(request.resource, on: pending.server)) on \(server). \(MultiplayerAccessRequestsPage.detail(request))",
                                    waiting: answer == nil ? request.createdAt.map { max(0, now.timeIntervalSince($0)) } : nil)
            item.decision = answer.map { Self.decision($0) }
            return item
        }
        items += network.friendRequests.map { friend in
            let server = network.serverName(friend.server)
            return NeedsYouItem(id: LiveShell.id(friend), kind: .friendRequest,
                                origin: .friend(handle: handle(friend.request.handle), server: server, serverID: friend.server),
                                title: "\(handle(friend.request.handle)) sent a friend request",
                                detail: "On \(server). Friends can see presence and ask for access.",
                                waiting: friend.request.requestedAt.map { max(0, now.timeIntervalSince($0)) })
        }
        return items
    }

    static func detail(for id: String, in network: NetworkInboxSnapshot) -> NeedsYouDetail? {
        if let pending = network.approvals.first(where: { LiveShell.id($0) == id }) {
            let approval = pending.item, server = network.serverName(pending.server)
            let resource = network.resourceName(approval.resource, on: pending.server)
            return NeedsYouDetail(reference: approval.id,
                                  prompt: approval.request.isEmpty ? "\(approval.headline) on \(resource)." : approval.request,
                                  identity: [NeedsYouFact(label: "From", value: handle(approval.peer)),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: approval.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Resource", value: "\(resource) on \(server)"),
                                          NeedsYouFact(label: "Action", value: MultiplayerCapability.title(approval.action)),
                                          approval.workspaceHandoff
                                              ? NeedsYouFact(label: "Start", value: "Asks for this hand-off to be scheduled. It runs when its turn comes, not necessarily now.")
                                              : NeedsYouFact(label: "Grant", value: approval.isSuggestion ? "A suggestion always waits for you"
                                                                                                          : "Ask each time")],
                                  sourceTitle: "Open in Approvals")
        }
        if let pending = network.access.first(where: { LiveShell.id($0) == id }) {
            let request = pending.item, server = network.serverName(pending.server)
            let resource = network.resourceName(request.resource, on: pending.server)
            let note = MultiplayerText.clean(request.note, limit: 2_000, redact: true)
            return NeedsYouDetail(reference: request.id,
                                  prompt: note.isEmpty ? "\(handle(request.requester)) asks for access to \(resource) and left no note." : note,
                                  identity: [NeedsYouFact(label: "From", value: handle(request.requester)),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: request.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Resource", value: "\(resource) on \(server)"),
                                          NeedsYouFact(label: "Asks for", value: request.actionsTitle)],
                                  sourceTitle: "Open in Approvals",
                                  leavesNote: "Review opens the grant sheet in Network › Approvals, where you choose what to share. Decline answers here. This request stays selected.")
        }
        if let friend = network.friendRequests.first(where: { LiveShell.id($0) == id }) {
            let server = network.serverName(friend.server), who = handle(friend.request.handle)
            return NeedsYouDetail(reference: friend.request.id,
                                  prompt: "\(who) wants to be friends on \(server).",
                                  identity: [NeedsYouFact(label: "From", value: who),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: friend.request.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Accepting gives", value: "Each other’s presence, and the right to ask for access. No access is given by itself.")],
                                  sourceTitle: "Open in People")
        }
        return nil
    }

    /// The network's word on an answered request, as the inbox's outcome.
    /// A workspace hand-off's yes is a start asked for, and its no settles it as declined.
    private static func decision(_ answer: MultiplayerAnswer, handoff: Bool = false) -> NeedsYouDecision {
        switch answer {
        case .approved: handoff ? .startRequested : .approved
        case .denied: handoff ? .declined : .denied
        case .declined, .withdrawn: .declined
        }
    }

    private static func handle(_ raw: String) -> String { raw.isEmpty ? "A friend" : raw.multiplayerDisplay }
}

extension NetworkWindowSession {
    /// Resolves the exact inbox ID to its request and the server that owns it.
    func inboxDecision(_ id: String, kind: NeedsYouItem.Kind,
                       decision: NeedsYouDecision) -> NetworkInboxDecision? {
        let network = inbox, answers = actions.answers
        switch (kind, decision) {
        case (.networkApproval, .approved), (.networkApproval, .denied),
             (.networkApproval, .startRequested), (.networkApproval, .declined):
            // A workspace hand-off's Start and Decline use the approval's own approve or deny action.
            guard let approval = network.approvals.first(where: { LiveShell.id($0) == id }) else { return nil }
            let approve = decision == .approved || decision == .startRequested
            return .submit(hold: nil) { await answers.decide(approval.item, approval.server, approve) }
        case (.accessRequest, .declined):
            guard let request = network.access.first(where: { LiveShell.id($0) == id }) else { return nil }
            return .submit(hold: nil) { await answers.removeAccess(request.item, request.server, true) }
        case (.accessRequest, .inReview):
            // The grant sheet opens beside the request in Approvals.
            guard let request = network.access.first(where: { LiveShell.id($0) == id }),
                  actions.reviewAccess(request) else { return nil }
            return .open(NetworkPlace.approvals)
        case (.friendRequest, .accepted), (.friendRequest, .declined):
            guard let friend = network.friendRequests.first(where: { LiveShell.id($0) == id }) else { return nil }
            // A friend request leaves immediately; retain its outcome for the same hold as Network.
            let action = decision == .accepted ? answers.acceptFriend : answers.declineFriend
            guard let action else { return nil }
            return .submit(hold: MultiplayerShareModel.answeredHold) { await action(friend.request, friend.server) }
        default:
            return nil
        }
    }
}
