import SwiftUI

/// The review and transient inbox outcomes for one window, including links delivered at startup.
@Observable @MainActor
final class NeedsYouWindowSession: WindowSession {
    /// Answered friend requests kept while their outcome shows.
    private var decided: [NeedsYouItem] = []
    /// Why the last answer didn't go through, by request.
    private(set) var failures: [String: String] = [:]
    /// Network requests whose answer is still on its way.
    private var running = Set<String>()
    /// The request open in Needs you, how each request is shown, and what was last seen of it.
    private(set) var review = NeedsYouReviewState()
    @ObservationIgnored private var elicitationStore: NeedsYouStore?
    private var elicitationWorkerID: String?
    @ObservationIgnored private var elicitationLaunch: Task<Void, Never>?
    /// How long a linked request may stay unlisted before it reads as not found: the lists that
    /// would hold it are read after the window opens.
    static let linkGrace: Duration = .seconds(8)

    func bindElicitationStore(_ store: NeedsYouStore) {
        elicitationStore = store
    }

    /// The same command in either worker menu reveals the worker's inline request area.
    func elicitationAccessory(for worker: WorkerPresentation, isOnline: Bool, copy: @escaping (String) -> Void,
                              reveal: @escaping () -> Void) -> WorkerActionAccessory? {
        guard !worker.isCoordinator, let session = worker.session, let store = elicitationStore else { return nil }
        let id = worker.id
        let model = store.elicitations
        let open = {
            reveal()
            self.presentElicitations(of: id)
        }
        let panel = ElicitationAccess.Panel(
            isPresented: Binding(
                get: { self.elicitationWorkerID == id },
                set: { shown in
                    if shown { open() }
                    else if self.elicitationWorkerID == id { self.dismissElicitationPanel() }
                }),
            inspection: model.inspection.flatMap { $0.workerID == id ? $0 : nil },
            refresh: { model.refresh() },
            edit: { requestID, field, value in model.edit(requestID, field: field, value: value) },
            reply: { requestID, action in model.reply(id, elicitationID: requestID, action: action) },
            open: { requestID in model.open(id, elicitationID: requestID) },
            copy: copy)
        let access = ElicitationAccess(
            workerID: id, workerName: worker.name, client: worker.client, session: session,
            open: open, panel: panel,
            unavailable: ElicitationAccess.unavailableReason(
                isOnline: isOnline, isDisconnected: worker.isDisconnected,
                agentAllowsControl: ProviderAvailability.allowsControl(worker.providerAvailability)))
        return WorkerActionAccessory(
            title: "Input requests…",
            symbol: "list.bullet.rectangle",
            accessibilityLabel: "Structured input requests from the agent of \(worker.name)",
            open: open,
            inlineContent: { inset in
                guard let panel = ElicitationRequestArea.shown(access) else { return nil }
                return AnyView(ElicitationRequestArea(access: access, panel: panel, inset: inset))
            })
    }

    /// A panel or pending launch must stop reading when its worker leaves focus.
    func dismissElicitationPanel(unlessFocused workerID: String? = nil) {
        guard let showing = elicitationWorkerID, ElicitationAccess.keptOpen(showing, focused: workerID) == nil else { return }
        elicitationLaunch?.cancel()
        elicitationLaunch = nil
        elicitationWorkerID = nil
        elicitationStore?.elicitations.inspect(nil, scope: nil)
    }

    private func presentElicitations(of workerID: String) {
        guard workerID != elicitationWorkerID else { return }
        dismissElicitationPanel()
        elicitationWorkerID = workerID
        elicitationLaunch = Task { [weak self] in
            // Give either worker menu time to dismiss before beginning the read.
            do { try await Task.sleep(for: .milliseconds(120)) } catch { return }
            guard let self, !Task.isCancelled, let store = self.elicitationStore else { return }
            self.elicitationLaunch = nil
            store.elicitations.inspect(workerID, scope: store.elicitationScope(workerID))
        }
    }

    /// Opens a request in Needs you from a link. Nothing is checked here: the page reads the
    /// request from the live lists, and says it is looking until they have had time to arrive.
    func open(linked id: String, grace: Duration = NeedsYouWindowSession.linkGrace) {
        review.open(id, settled: false)
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.review.selectedID == id, !self.review.isSettled else { return }
            self.review.isSettled = true
        }
    }

    func readout(pending: [RequestPresentation], shell: ShellContext) -> (pendingCount: Int, summary: String?) {
        let inbox = NeedsYouLiveInbox.inbox(pending: pending, network: shell.sessions.network, now: shell.now ?? Date(),
                                           decided: decided, harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
                                           extra: shell.sessions.plugins?.hooks.inboxItems(now: shell.now ?? Date()) ?? [])
        return (inbox.pendingCount, inbox.summary)
    }

    private func detail(for id: String, pending: [RequestPresentation], shell: ShellContext) -> NeedsYouDetail? {
        NeedsYouLiveInbox.detail(for: id, pending: pending, network: shell.sessions.network,
                                 harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
                                 extra: { shell.sessions.plugins?.hooks.detail(for: $0) })
    }

    func page(in workspace: WindowWorkspace, shell: ShellContext,
              openSource: @escaping (String) -> Void, show: @escaping (String) -> Void,
              copy: @escaping (String) -> Void) -> LiveNeedsYouPage {
        LiveNeedsYouPage(
            pending: workspace.content.pending, network: shell.sessions.network, decided: decided,
            failures: failures, harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
            extra: { shell.sessions.plugins?.hooks.inboxItems(now: $0) ?? [] }, now: shell.now,
            decide: { inbox, id, decision in self.decide(id, decision, in: inbox, shell: shell, show: show) },
            open: openSource,
            reply: { id in
                // A signed-out harness's one answer opens its own sign-in.
                if let harness = HarnessAlert.harnessID(inboxID: id) {
                    shell.sessions.harnesses?.actions.signIn(harness)
                } else {
                    openSource(id)
                }
            },
            focus: workspace.focus,
            review: reviewContext(content: workspace.content, shell: shell, draft: workspace.reply.draft,
                                  clearDraft: { workspace.ui.drafts[$0] = nil }, reply: workspace.actions.reply,
                                  openSource: openSource, copy: copy))
    }

    /// What Needs you needs to open a request in place. The state is the window's own; every
    /// intent goes to the action that already owns it. While the service is still connecting, a
    /// linked request that isn't listed reads as being looked for, never as missing.
    func reviewContext(content: WorkspacePresentation, shell: ShellContext,
                       draft: (String) -> Binding<String>, clearDraft: @escaping (String) -> Void,
                       reply: @escaping @MainActor (String, String) async -> Bool,
                       openSource: @escaping (String) -> Void, copy: @escaping (String) -> Void) -> NeedsYouReviewContext {
        var state = review
        if content.connection == .connecting { state.isSettled = false }
        let id = state.selectedID
        return NeedsYouReviewContext(
            state: state,
            detail: id.flatMap { detail(for: $0, pending: content.pending, shell: shell) },
            now: shell.now ?? Date(),
            // The request's one draft, by its ID: the same text the Attention surfaces hold.
            draft: id.map(draft) ?? .constant(""),
            // A worker's reply in flight, or a network answer on its way through the network's actions.
            isSending: id.map { content.sending.contains($0) || running.contains($0) } ?? false,
            isOnline: content.connection == .online,
            open: { self.review.open($0) },
            close: { rows in self.review.close(rows: rows) },
            setMode: { self.review.setMode($0) },
            copy: copy,
            answer: { id, text in self.answer(id, text, content: content, clearDraft: clearDraft, reply: reply) },
            openSource: openSource,
            remember: { self.review = $0 })
    }

    /// A worker's answer from the review: the text as written, or a choice's exact ID, through the
    /// cockpit's one reply action. The model checks who answers the request at the moment of
    /// sending. An accepted answer stays readable in the review; a refused one keeps the draft and
    /// says so on the request.
    private func answer(_ id: String, _ text: String, content: WorkspacePresentation,
                        clearDraft: @escaping (String) -> Void,
                        reply: @escaping @MainActor (String, String) async -> Bool) {
        guard let request = content.pending.first(where: { $0.id == id }), !request.isWorkerDisconnected,
              !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, !content.sending.contains(id) else { return }
        failures[id] = nil
        Task {
            if await reply(id, text) {
                clearDraft(id)
                review.recordAnswer(id, .replied(text))
            } else {
                failures[id] = "The reply wasn’t accepted, so \(request.workerName) still waits. Your answer is kept here. Send it again."
            }
        }
    }

    /// One answer to a network request. The network model does the work and says how it ended
    /// for this request alone: the row shows the outcome for a moment and then leaves, or says
    /// why the answer didn't go through and keeps its answers.
    private func decide(_ id: String, _ decision: NeedsYouDecision, in inbox: NeedsYouInbox, shell: ShellContext,
                        show: (String) -> Void) {
        guard var item = inbox.items.first(where: { $0.id == id }), item.isPending, !running.contains(id) else { return }
        // A blocked operation's answers belong to the plugins' own model, which shows how each ended.
        if shell.sessions.plugins?.hooks.decide(id, decision) == true { return }
        let network = shell.sessions.network, answers = shell.sessions.networkActions.answers
        let work: @MainActor () async -> NetworkActionResult
        switch (item.kind, decision) {
        case (.networkApproval, .approved), (.networkApproval, .denied),
             (.networkApproval, .startRequested), (.networkApproval, .declined):
            // A workspace hand-off's Start and Decline take the same approve and deny calls, for this row alone.
            guard let approval = network.approvals.first(where: { LiveShell.id($0) == id }) else { return }
            let approve = decision == .approved || decision == .startRequested
            work = { await answers.decide(approval.item, approval.server, approve) }
        case (.accessRequest, .declined):
            guard let request = network.access.first(where: { LiveShell.id($0) == id }) else { return }
            work = { await answers.removeAccess(request.item, request.server, true) }
        case (.accessRequest, .inReview):
            // The grant sheet is the review. It opens beside the request in Approvals.
            guard let request = network.access.first(where: { LiveShell.id($0) == id }) else { return }
            if shell.sessions.networkActions.reviewAccess(request) { show(NetworkPlace.approvals) }
            return
        case (.friendRequest, .accepted), (.friendRequest, .declined):
            guard let friend = network.friendRequests.first(where: { LiveShell.id($0) == id }) else { return }
            if decision == .accepted {
                work = { await answers.acceptFriend(friend.request, friend.server) }
            } else {
                guard let decline = answers.declineFriend else { return }
                work = { await decline(friend.request, friend.server) }
            }
        default:
            return
        }
        running.insert(id)
        failures[id] = nil
        Task {
            let result = await work()
            running.remove(id)
            guard result.isDone else {
                failures[id] = result.reason
                return
            }
            // The network holds an answered approval or access request itself, with its outcome
            // (`ShellNetwork.answers`), so the window keeps no copy and adds no time of its own.
            guard item.kind == .friendRequest else { return }
            // A friend request leaves the network's list at once. The window shows its outcome
            // for as long as the network holds an answered row.
            item.decision = decision
            item.failure = nil
            decided.append(item)
            try? await Task.sleep(for: MultiplayerShareModel.answeredHold)
            decided.removeAll { $0.id == id }
        }
    }
}

extension WindowSessions {
    var needsYouSession: NeedsYouWindowSession? {
        session(NeedsYouWindowSession.self, for: NeedsYouSystemPlugin.pluginID)
    }
}

extension NeedsYouStore {
    /// Supplies the live binding used by the workspace composition call site.
    var elicitationIntents: @MainActor (WindowSessions) -> Void {
        { sessions in sessions.needsYouSession?.bindElicitationStore(self) }
    }
}
