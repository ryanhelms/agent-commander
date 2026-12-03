import Foundation

/// The owner-only lifecycle projected by the Network plugin. Receipt contents, including
/// individual outcomes and milestone IDs, are never kept for the background line.
struct NetworkOperationRecord: Equatable, Sendable {
    enum State: String, Equatable, Sendable {
        case queued, processing, completed, failed, cancelled
        case deliveryUnknown = "delivery_unknown"

        var lastKnown: String {
            switch self {
            case .queued: "queued"
            case .processing: "processing"
            case .completed: "finished"
            case .failed: "failed"
            case .cancelled: "cancelled"
            case .deliveryUnknown: "delivery unknown"
            }
        }
    }

    struct Identity: Hashable, Sendable {
        let run: String
        let worker: String
        let operation: String

        init?(_ row: AGUIValue) {
            guard let run = row["run_id"]?.stringValue, NetworkOperationRecord.isID(run),
                  let worker = row["worker_id"]?.stringValue, NetworkOperationRecord.isID(worker),
                  let operation = row["operation_id"]?.stringValue, NetworkOperationRecord.isID(operation) else { return nil }
            self.run = run
            self.worker = worker
            self.operation = operation
        }
    }

    let identity: Identity
    let state: State
    let observedAt: Date

    static let freshFor: TimeInterval = ClaudeProgressDisplay.staleAfter

    static func isID(_ value: String) -> Bool {
        value.wholeMatch(of: /[A-Za-z0-9][A-Za-z0-9._:-]{0,127}/) != nil
    }

    init?(_ row: AGUIValue, identity: Identity) {
        guard let word = row["state"]?.stringValue, let state = State(rawValue: word),
              let submitted = row["submitted_at"]?.stringValue.flatMap(BackgroundJobs.date),
              let observed = row["observed_at"]?.stringValue.flatMap(BackgroundJobs.date),
              observed >= submitted,
              let receipts = row["receipts"]?.arrayValue, (1...32).contains(receipts.count) else { return nil }
        self.identity = identity
        self.state = state
        self.observedAt = observed
    }
}

struct NetworkOperationRecords: Equatable, Sendable {
    private var records: [NetworkOperationRecord.Identity: NetworkOperationRecord] = [:]

    static func section(in plugins: AGUIValue?) -> AGUIValue? { plugins?["commander.network"] }

    init(section: AGUIValue? = nil) {
        // #393 publishes up to 64 scoped operations, or a degraded state when the cache is unavailable.
        guard let section, section["status"] == nil,
              let rows = section["coordinator_operations"]?.arrayValue, rows.count <= 64 else { return }
        var seen: Set<NetworkOperationRecord.Identity> = []
        for row in rows {
            guard let id = NetworkOperationRecord.Identity(row) else { continue }
            // A duplicate scope is ambiguous even when one of its rows fails validation.
            guard seen.insert(id).inserted else {
                records[id] = nil
                continue
            }
            records[id] = NetworkOperationRecord(row, identity: id)
        }
    }

    func owned(by run: Run) -> [String: NetworkOperationRecord] {
        let coordinators = (run.workers ?? []).filter { $0.id == run.coordinatorID }
        guard coordinators.count == 1, let coordinator = coordinators.first,
              coordinator.runID == run.id, coordinator.role == "coordinator",
              coordinator.host.isEmpty || coordinator.host == "localhost" else { return [:] }
        var owned: [String: NetworkOperationRecord] = [:]
        for (id, record) in records where id.run == run.id && id.worker == coordinator.id {
            owned[id.operation] = record
        }
        return owned
    }
}

enum NetworkOperationLine {
    static func row(for call: CommanderCall, console: String?, in records: [String: NetworkOperationRecord]) -> NetworkOperationRecord? {
        guard call.tool == .networkSubmit || call.tool == .networkReceipt,
              let console, call.consoleWorker == console else { return nil }
        let projected = call.facts?.operationID
        let argument = call.arguments?["id"]
        if let argument {
            guard let id = argument.stringValue, projected == nil || projected == id else { return nil }
        }
        // The service correlates the ID or retains the submit/lookup's own argument. An ID
        // seen only by reading a legacy receipt body does not attach live evidence to the call.
        guard let operation = projected ?? argument?.stringValue, let record = records[operation],
              record.identity.worker == console else { return nil }
        return record
    }

    static func job(_ row: NetworkOperationRecord, recent: Bool) -> BackgroundJob {
        var job = BackgroundJob(kind: .networkOperation, recordID: row.identity.operation, state: row.state.rawValue)
        job.observedAt = row.observedAt
        job.isSinceLastPrompt = recent
        return job
    }

    static func subject(_ recordID: String) -> [ActivitySentence.Part] {
        [.text("Network operation "), .mono(Identifier.short(recordID))]
    }

    static func lastKnownWord(_ state: String) -> String {
        NetworkOperationRecord.State(rawValue: state)?.lastKnown ?? "state unknown"
    }

    static func line(_ job: BackgroundJob, now: Date) -> BackgroundJob.Line {
        func sentence(_ suffix: String) -> ActivitySentence {
            ActivitySentence(parts: subject(job.recordID) + [.text(suffix)])
        }
        switch NetworkOperationRecord.State(rawValue: job.state) {
        case .queued:
            return BackgroundJob.Line(rank: .running, mark: .attention, sentence: sentence(" is queued"))
        case .processing:
            let age = job.observedAt.map { now.timeIntervalSince($0) }
            guard let age, (0...NetworkOperationRecord.freshFor).contains(age) else {
                return BackgroundJob.Line(rank: .lostContact, mark: .hollow, sentence: sentence(": last known processing"))
            }
            return BackgroundJob.Line(rank: .running, mark: .spinner, sentence: sentence(" is processing"))
        case .completed:
            return BackgroundJob.Line(rank: .finished, mark: .solid, sentence: sentence(" finished"))
        case .failed:
            return BackgroundJob.Line(rank: .failed, mark: .solid, sentence: sentence(" failed"), tag: .failed)
        case .cancelled:
            return BackgroundJob.Line(rank: .finished, mark: .solid, sentence: sentence(" was cancelled"),
                                      tag: ActivityTag(word: "cancelled"))
        case .deliveryUnknown:
            return BackgroundJob.Line(rank: .lostContact, mark: .hollow, sentence: sentence(": delivery unknown"),
                                      tag: ActivityTag(word: "uncertain", tone: .wait))
        case nil:
            return BackgroundJob.Line(rank: .lostContact, mark: .hollow, sentence: sentence(": state unknown"))
        }
    }

    static func needsClock(_ jobs: [BackgroundJob]) -> Bool {
        jobs.contains { $0.kind == .networkOperation && $0.state == NetworkOperationRecord.State.processing.rawValue }
    }
}
