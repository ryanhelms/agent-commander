import Foundation
import Observation

/// Pending decisions and structured requests for this window's Agents workspace.
@Observable @MainActor
final class NeedsYouStore {
    private let agents: AgentsStore
    let elicitations: ElicitationModel
    private(set) var sending: Set<String> = []
    private var replyAttempts: [String: (text: String, generation: Int?, id: String)] = [:]

    init(agents: AgentsStore) {
        self.agents = agents
        elicitations = .live(reader: agents.service.reader)
        // An accepted form reply may have a stored record without a console event.
        elicitations.formReplied = { [weak agents] workerID, _ in
            guard let agents else { return }
            let selection = agents.service.selection
            let endpoint = agents.service.endpoint.selection
            Task {
                guard selection == agents.service.selection, endpoint == agents.service.endpoint.selection else { return }
                await agents.toolDetails.refresh(worker: workerID, afterInFlight: true)
            }
        }
    }

    func serviceDidChange(_ change: ServiceConnection.Change) {
        guard change == .switched else { return }
        sending = []
        replyAttempts = [:]
        elicitations.serviceChanged()
    }

    /// Structured requests are scoped to a delegated worker and its bound provider session.
    func elicitationScope(_ workerID: String) -> ElicitationScope? {
        guard let (_, worker) = agents.workerTarget(workerID), let session = worker.boundSession else { return nil }
        return ElicitationScope(workerID: workerID, session: session)
    }

    /// The pending requests the developer answers, by the shared rule (`WorkerInputRoute`): a
    /// coordinator's own, and a delegated worker's only while the developer controls that worker.
    var pending: [PendingDecision] {
        agents.runs.flatMap { run in
            (run.requests ?? []).compactMap { request in
                guard request.status == "pending",
                      let worker = run.workers?.first(where: { $0.id == request.workerID }),
                      run.inputRoute(of: worker).isDeveloper
                else { return nil }
                return PendingDecision(run: run, worker: worker, request: request)
            }
        }
    }

    /// What a reply to a request would do right now, read from the current runs.
    enum ReplyTarget: Equatable {
        /// Send it, under this worker-control generation. Nil for a coordinator's own request
        /// and a worker with no control record.
        case send(generation: Int?)
        /// The request is its owner's again: the developer handed the worker back, or never held it.
        case owner(worker: String, owner: WorkerInputOwner)
        /// No pending request with this ID is in the current runs.
        case gone
    }

    /// Checks a request against the authoritative state at the moment of sending, so a reply
    /// control drawn before a hand-back cannot answer for the developer.
    func replyTarget(requestID: String) -> ReplyTarget {
        for run in agents.runs {
            guard let request = run.requests?.first(where: { $0.id == requestID }) else { continue }
            guard request.status == "pending",
                  let worker = run.workers?.first(where: { $0.id == request.workerID }) else { return .gone }
            switch run.inputRoute(of: worker) {
            case .developer(let generation): return .send(generation: generation)
            case .owner: return .owner(worker: worker.name, owner: run.inputOwner(of: worker))
            }
        }
        return .gone
    }

    /// Answers a request by its exact ID from a reply surface. A request that is no longer the
    /// developer's is not sent, and the notice says who answers it.
    func reply(requestID: String, text: String) async -> Bool {
        if let item = pending.first(where: { $0.id == requestID }) { return await reply(to: item, text: text) }
        if case .owner(let worker, let owner) = replyTarget(requestID: requestID) {
            agents.notice = Self.returnedToOwner(worker: worker, owner: owner, request: requestID)
        }
        return false
    }

    static func returnedToOwner(worker: String, owner: WorkerInputOwner, request: String) -> String {
        "Reply to \(worker): request \(Identifier.short(request)) is with \(owner.phrase) again. "
            + "Take control of \(worker) to answer it."
    }

    func reply(to item: PendingDecision, text: String) async -> Bool {
        guard !sending.contains(item.id) else { return false }
        // Read from the current runs, so a worker that dropped after the surface was drawn is caught.
        let worker = agents.runs.lazy.compactMap { $0.workers?.first { $0.id == item.worker.id } }.first ?? item.worker
        guard worker.state.lowercased() != TaskState.apiDisconnected else {
            agents.notice = "Reply to \(worker.name): the worker is disconnected. The request stays pending until it is reconciled."
            return false
        }
        // The route as it is now, not as it was when the surface was drawn. A request the current
        // runs do not hold keeps the item's own route, as before.
        let generation: Int?
        switch replyTarget(requestID: item.id) {
        case .send(let current): generation = current
        case .owner(let name, let owner):
            agents.notice = Self.returnedToOwner(worker: name, owner: owner, request: item.id)
            return false
        case .gone:
            guard case .developer(let own) = item.run.inputRoute(of: item.worker) else { return false }
            generation = own
        }
        // The same answer retried under the same generation keeps its idempotency key.
        let prior = replyAttempts[item.id]
        let key = prior.flatMap { $0.text == text && $0.generation == generation ? $0.id : nil } ?? UUID().uuidString
        replyAttempts[item.id] = (text, generation, key)
        sending.insert(item.id)
        let selection = agents.service.selection
        defer { if selection == agents.service.selection { sending.remove(item.id) } }
        let endpoint = agents.service.endpoint.selection
        do {
            try await agents.service.writer.reply(to: item.id, answer: text, operationID: key,
                                                 generation: generation, expecting: endpoint)
            guard selection == agents.service.selection, endpoint == agents.service.endpoint.selection else { return false }
            replyAttempts.removeValue(forKey: item.id)
            await agents.refreshLegacy()
            return selection == agents.service.selection && endpoint == agents.service.endpoint.selection
        } catch is CancellationError {
            return false
        } catch {
            guard selection == agents.service.selection, endpoint == agents.service.endpoint.selection else { return false }
            agents.notice = "Reply to \(item.worker.name): \(error.localizedDescription)"
            await agents.refreshLegacy()
            return false
        }
    }
}
