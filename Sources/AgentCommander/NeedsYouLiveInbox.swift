import SwiftUI

/// Projects the live request sources into the inbox and its review.
enum NeedsYouLiveInbox {
    /// One inbox from the person's own stopped workers and the network's requests.
    ///   pending   the cockpit's pending requests, oldest first. Each offers Reply alone, because
    ///             the answer is written in the Attention surfaces.
    ///   network   approvals (Deny, Approve), access requests (Decline, Review) and friend
    ///             requests (Decline, Accept).
    ///   decided   requests answered a moment ago. Each replaces its waiting form, so the outcome
    ///             shows even after the source has dropped the request.
    ///   failures  why the last answer to a request didn't go through, by request. The row says so
    ///             and keeps its answers.
    ///   harnessAlerts  harnesses that were signed in and no longer are. Each offers Sign in.
    ///   extra     rows another feature lists as they stand, such as an operation a plugin's hook
    ///             blocked. Each carries its own answers, outcome and failure.
    static func inbox(pending: [RequestPresentation], network: ShellNetwork, now: Date,
                      decided: [NeedsYouItem] = [], failures: [String: String] = [:],
                      harnessAlerts: [HarnessAlert] = [], extra: [NeedsYouItem] = []) -> NeedsYouInbox {
        var items: [NeedsYouItem] = pending.map { request in
            let isApproval = !request.choices.isEmpty && request.awaitingApprovalToolID != nil
            let detail = request.isWorkerDisconnected
                ? "\(request.workerName) is disconnected. It can’t be answered until \(request.host) reconnects."
                : "\(request.runTitle) in \(request.project) is stopped until this is answered."
            // A write tool call that waits for the owner: named by what would run, never by the
            // first line of the text form.
            if let call = request.toolCall {
                return NeedsYouItem(id: request.id, kind: .toolApproval,
                                    origin: .worker(name: request.workerName, host: request.host),
                                    title: call.headline,
                                    detail: request.isWorkerDisconnected ? detail : call.waitingLine(worker: request.workerName),
                                    waiting: nil, answers: [.reply])
            }
            return NeedsYouItem(id: request.id, kind: isApproval ? .workerApproval : .workerQuestion,
                                origin: .worker(name: request.workerName, host: request.host),
                                title: firstLine(request.promptWithoutChoiceList), detail: detail,
                                waiting: nil, answers: [.reply])
        }
        items += harnessAlerts.map { alert in
            NeedsYouItem(id: alert.inboxID, kind: .harnessSignIn, origin: .worker(name: alert.name, host: "This Mac"),
                         title: alert.title,
                         detail: alert.expired ? "Its sign-in ran out. Sign in again to keep using \(alert.name)."
                                               : "It was signed in and no longer is. Sign in again to keep using \(alert.name).",
                         waiting: max(0, now.timeIntervalSince(alert.since)))
        }
        items += network.approvals.map { pending in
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
        items += extra
        let answered = Dictionary(decided.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let live = Set(items.map(\.id))
        let shown = items.map { item -> NeedsYouItem in
            if let done = answered[item.id] { return done }
            var item = item
            item.failure = failures[item.id] ?? item.failure
            return item
        }
        return NeedsYouInbox(items: shown + decided.filter { !live.contains($0.id) })
    }

    /// One inbox request in full, for its review: the whole prompt and its choices, who asks, what
    /// it reaches and what the app already holds about it. Read from the same lists as `inbox`.
    /// Nil when nothing lists the request now.
    static func detail(for id: String, pending: [RequestPresentation], network: ShellNetwork,
                       harnessAlerts: [HarnessAlert] = [],
                       extra: (String) -> NeedsYouDetail? = { _ in nil }) -> NeedsYouDetail? {
        if let request = pending.first(where: { $0.id == id }) {
            var scope = [NeedsYouFact(label: "Project", value: request.project),
                         NeedsYouFact(label: "Run", value: request.runTitle)]
            if !request.inputHolder.isEmpty { scope.append(NeedsYouFact(label: "Input held by", value: request.inputHolder)) }
            if let tool = request.awaitingApprovalToolID {
                scope.append(NeedsYouFact(label: "Tool call", value: tool, isData: true))
            }
            var identity = [NeedsYouFact(label: "Worker", value: request.workerIsCoordinator ? "\(request.workerName), the coordinator" : request.workerName),
                            NeedsYouFact(label: "Agent", value: request.client.displayName),
                            NeedsYouFact(label: "Host", value: request.host),
                            NeedsYouFact(label: "Request ID", value: request.id, isData: true)]
            if let session = request.workerSession?.sessionID, !session.isEmpty {
                identity.append(NeedsYouFact(label: "Session", value: session, isData: true))
            }
            var detail = NeedsYouDetail(reference: request.shortID, prompt: request.promptWithoutChoiceList,
                                        choices: request.answerChoices.map { NeedsYouDetail.Choice(id: $0.id, label: $0.label) },
                                        identity: identity, scope: scope, evidence: request.contextTail,
                                        evidenceTitle: "Recent output from \(request.workerName)", answersHere: true,
                                        unavailable: request.replyUnavailableStatement, held: request.replyHeldStatement,
                                        sourceTitle: "Open worker")
            // A write tool approval shows the exact call in place of its text form.
            detail.toolCall = request.toolCall
            return detail
        }
        if let harness = HarnessAlert.harnessID(inboxID: id), let alert = harnessAlerts.first(where: { $0.harnessID == harness }) {
            return NeedsYouDetail(reference: alert.harnessID,
                                  prompt: alert.expired ? "\(alert.name)’s sign-in ran out. Sign in again to keep using it."
                                                        : "\(alert.name) was signed in and no longer is. Sign in again to keep using it.",
                                  identity: [NeedsYouFact(label: "Harness", value: alert.name),
                                             NeedsYouFact(label: "Host", value: "This Mac")],
                                  scope: [NeedsYouFact(label: "Affects", value: "New runs and workers that use \(alert.name)")],
                                  sourceTitle: "Open in Harnesses",
                                  leavesNote: "Sign in opens \(alert.name)’s own sign-in in a sheet. This request stays selected until the harness is signed in.")
        }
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
        return extra(id)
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

    private static func firstLine(_ text: String) -> String {
        let line = text.split(whereSeparator: \.isNewline).first.map(String.init) ?? text
        return line.trimmingCharacters(in: .whitespaces)
    }
}

/// The live inbox page. While a request counts down, the inbox is built again each second so the
/// time left and the order stay true. With a fixed time it is built once.
struct LiveNeedsYouPage: View {
    let pending: [RequestPresentation]
    let network: ShellNetwork
    let decided: [NeedsYouItem]
    var failures: [String: String] = [:]
    var harnessAlerts: [HarnessAlert] = []
    /// Rows another feature lists, built for the page's own time.
    var extra: (Date) -> [NeedsYouItem] = { _ in [] }
    var now: Date? = nil
    let decide: (NeedsYouInbox, String, NeedsYouDecision) -> Void
    let open: (String) -> Void
    let reply: (String) -> Void
    /// The keyboard focus of the window that draws the page. Required: the live page never keeps
    /// a holder of its own.
    let focus: WindowFocus
    /// Opens a request in place. Its time is set to the page's own each second.
    var review: NeedsYouReviewContext? = nil

    var body: some View {
        if let now {
            page(at: now)
        } else {
            TimelineView(.periodic(from: .now, by: 1)) { context in page(at: context.date) }
        }
    }

    private func page(at date: Date) -> some View {
        let inbox = NeedsYouLiveInbox.inbox(pending: pending, network: network, now: date, decided: decided, failures: failures,
                                    harnessAlerts: harnessAlerts, extra: extra(date))
        var review = review
        review?.now = date
        return NeedsYouPage(inbox: inbox, decide: { id, decision in decide(inbox, id, decision) }, open: open,
                            reply: reply, notice: nil, review: review, focus: focus)
    }
}
