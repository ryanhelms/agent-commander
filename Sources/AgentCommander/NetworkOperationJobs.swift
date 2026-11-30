import Foundation

// NETWORK SUBMIT BACKGROUND LINE (DESIGN.md, "Pretty transcript"; spec section G)
// A `commander_network_submit` gets a background line only from the run's own
// `network_operations` record, read by the exact operation ID and the exact worker whose
// console made the call. The receipt inside a call's result is a snapshot: it never starts,
// advances or ends the line.
//
//   Value          NetworkOperationRecord      one row: operation ID, worker ID, state, observed time
//                  NetworkOperationRecords     worker ID → operation ID → row, for one run
//   Line           NetworkOperationLine        the words and mark of a `.networkOperation` job
//
// Only the six states the service names are read. A row with any other state, or without
// its IDs, is not a record: no line, no tag, and its words are never shown.

struct NetworkOperationRecord: Equatable, Sendable {
    enum State: String, Equatable, Sendable, CaseIterable {
        case queued, processing, completed, failed, cancelled
        case deliveryUnknown = "delivery_unknown"
    }

    let operationID: String
    let workerID: String
    let state: State
    /// When the service last observed this state. Nil when the row holds no readable time.
    let observedAt: Date?

    /// A `processing` row is fresh for this long after the service observed it. Past that, the
    /// line stops spinning and reads "last known processing". The same window as reported
    /// Claude progress (`ClaudeProgressDisplay.staleAfter`).
    static let freshFor: TimeInterval = ClaudeProgressDisplay.staleAfter

    /// The service observed this state recently enough to draw it as live. A row without an
    /// observed time is never fresh.
    static func isFresh(observedAt: Date?, now: Date) -> Bool {
        guard let observedAt else { return false }
        let age = now.timeIntervalSince(observedAt)
        return age >= -freshFor && age <= freshFor
    }

    init(operationID: String, workerID: String, state: State, observedAt: Date?) {
        self.operationID = operationID
        self.workerID = workerID
        self.state = state
        self.observedAt = observedAt
    }

    /// One row as the service writes it, or nil when it lacks an ID or names a state the
    /// service does not define.
    init?(_ value: AGUIValue) {
        guard let operation = value["operation_id"]?.stringValue, !operation.isEmpty,
              let worker = value["worker_id"]?.stringValue, !worker.isEmpty,
              let word = value["state"]?.stringValue, let state = State(rawValue: word) else { return nil }
        self.init(operationID: operation, workerID: worker, state: state,
                  observedAt: value["observed_at"]?.stringValue.flatMap(BackgroundJobs.date))
    }
}

/// Worker ID → operation ID → row: the run's `network_operations` member, owner-scoped.
typealias NetworkOperationRecords = [String: [String: NetworkOperationRecord]]

enum NetworkOperationLine {
    /// Rows of one run's `network_operations` member. Only rows of `owner` (the run's
    /// coordinator) are kept; the latest row for one operation wins.
    static func records(_ value: AGUIValue?, owner: String) -> NetworkOperationRecords {
        var records: NetworkOperationRecords = [:]
        guard !owner.isEmpty else { return records }
        for item in value?.arrayValue ?? [] {
            guard let row = NetworkOperationRecord(item), row.workerID == owner else { continue }
            records[row.workerID, default: [:]][row.operationID] = row
        }
        return records
    }

    /// The row for one call, by the console the call was made in and its exact operation ID.
    static func row(for call: CommanderCall, in records: NetworkOperationRecords) -> NetworkOperationRecord? {
        guard call.tool == .networkSubmit || call.tool == .networkReceipt,
              let worker = call.consoleWorker, let id = call.operationID else { return nil }
        return records[worker]?[id]
    }

    /// The job for one row. Its ID is the operation's, so it is stable as the state changes.
    static func job(_ row: NetworkOperationRecord, recent: Bool) -> BackgroundJob {
        var job = BackgroundJob(kind: .networkOperation, recordID: row.operationID, state: row.state.rawValue)
        job.observedAt = row.observedAt
        job.isSinceLastPrompt = recent
        return job
    }

    /// "Network operation `op-1a2b3c4d`".
    static func subject(_ recordID: String) -> [ActivitySentence.Part] {
        [.text("Network operation "), .mono(Identifier.short(recordID))]
    }

    /// The fixed words for a state after "last known". Never the row's own text.
    static func lastKnownWord(_ state: String) -> String {
        switch NetworkOperationRecord.State(rawValue: state) {
        case .queued: "queued"
        case .processing: "processing"
        case .completed: "finished"
        case .failed: "failed"
        case .cancelled: "cancelled"
        case .deliveryUnknown: "delivery unknown"
        case nil: "state unknown"
        }
    }

    /// The line over a live connection. A spinner needs a `processing` row observed within
    /// `freshFor`; the disconnected reading is `BackgroundJob.line(connected:)`'s.
    static func line(_ job: BackgroundJob, now: Date) -> BackgroundJob.Line {
        let subject = subject(job.recordID)
        func sentence(_ rest: String) -> ActivitySentence { ActivitySentence(parts: subject + [.text(rest)]) }
        switch NetworkOperationRecord.State(rawValue: job.state) {
        case .queued:
            // Held by the relay, not running: no spinner, as a queued follow-up.
            return BackgroundJob.Line(rank: .running, mark: .attention, sentence: sentence(" is queued"))
        case .processing:
            guard NetworkOperationRecord.isFresh(observedAt: job.observedAt, now: now) else {
                return BackgroundJob.Line(rank: .lostContact, mark: .hollow, sentence: sentence(": last known processing"))
            }
            return BackgroundJob.Line(rank: .running, mark: .spinner, sentence: sentence(" is processing"))
        case .completed:
            return BackgroundJob.Line(rank: .finished, mark: .solid, sentence: sentence(" finished"))
        case .failed:
            // The row holds no reason, so none is shown.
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

    /// The line's state can turn stale without a new record: the stack must re-read it.
    static func needsClock(_ jobs: [BackgroundJob]) -> Bool {
        jobs.contains { $0.kind == .networkOperation && $0.state == NetworkOperationRecord.State.processing.rawValue }
    }
}
