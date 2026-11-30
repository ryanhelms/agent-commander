import Foundation
import Testing
@testable import AgentCommander

// The network submit's background line (spec section G): read only from the run's
// `network_operations` row, by the exact operation ID and the worker whose console made the call.

@Suite struct NetworkOperationJobTests {
    static let coordinator = "w-da045371c3671b03b68accb481575127"
    static let other = "w-779b15a33e2ed37dbe74d7bab6d102bf"
    static let now = Date(timeIntervalSince1970: 1_800_000_000)
    static let operation = "op-5b1c9e2a7d3f4e6a8b0c1d2e3f405162"

    static func stamp(_ date: Date) -> String { date.formatted(.iso8601) }

    /// A network submit (and, optionally, a receipt) as the feed sends them: the console's worker
    /// prefixes the call ID. `result` is the receipt snapshot inside the call's result.
    static func entries(worker: String = coordinator, operation: String = operation, result: String = #"{"status":"completed"}"#,
                        receipt: Bool = false, promptAfter: Bool = false) -> [TranscriptEntry] {
        var messages = [AGUIMessage(id: "u1", role: "user", content: "Ask the peer.")]
        func call(_ n: Int, _ tool: String, _ arguments: String, _ content: String) {
            let id = worker + ":toolu_\(n)"
            // As the service writes them: the arguments' JSON is the call's `detail`.
            let wrapped = AGUIValue.object(["detail": .string(arguments)]).compactText
            messages.append(AGUIMessage(id: "a\(n)", role: "assistant",
                                        toolCalls: [AGUIToolCall(id: id, function: .init(name: tool, arguments: wrapped))]))
            messages.append(AGUIMessage(id: "t\(n)", role: "tool", content: content, toolCallID: id))
        }
        call(1, "commander_network_submit",
             #"{"id":"\#(operation)","targets":[{"resource":"r","action":"agent.ask","payload":{}}]}"#, result)
        if promptAfter { messages.append(AGUIMessage(id: "u2", role: "user", content: "Next.")) }
        if receipt { call(2, "commander_network_receipt", #"{"id":"\#(operation)"}"#, #"{"status":"completed"}"#) }
        return TranscriptEntry.entries(from: messages)
    }

    static func row(_ state: String, worker: String = coordinator, operation: String = operation,
                    observed: Date? = now) -> AGUIValue {
        var fields: [String: AGUIValue] = ["operation_id": .string(operation), "worker_id": .string(worker),
                                           "state": .string(state)]
        if let observed { fields["observed_at"] = .string(stamp(observed)) }
        return .object(fields)
    }

    static func jobs(_ rows: [AGUIValue], entries: [TranscriptEntry] = entries()) -> [BackgroundJob] {
        let records = NetworkOperationLine.records(.array(rows), owner: coordinator)
        return BackgroundJobs.jobs(entries: entries, records: BackgroundJobs.Records(networkOperations: records))
    }

    static func layout(_ jobs: [BackgroundJob], connected: Bool = true, at: Date = now) -> BackgroundStackLayout {
        BackgroundStackLayout(jobs: jobs, density: .regular, connected: connected, now: at)
    }

    // MARK: No record, no line

    @Test func aReceiptSnapshotWithoutARowMakesNoLine() {
        for snapshot in [#"{"status":"processing"}"#, #"{"status":"completed"}"#, #"{"status":"queued"}"#] {
            #expect(Self.jobs([], entries: Self.entries(result: snapshot)).isEmpty)
        }
    }

    @Test func aRowIsReadOnlyByTheExactWorkerAndOperation() {
        // Another worker's row with the same operation ID: not this console's.
        #expect(Self.jobs([Self.row("processing", worker: Self.other)]).isEmpty)
        // The same worker, another operation.
        #expect(Self.jobs([Self.row("processing", operation: "op-ffffffffffffffffffffffffffffffff")]).isEmpty)
        // A call made in another worker's console, with a coordinator row for the operation.
        #expect(Self.jobs([Self.row("processing")], entries: Self.entries(worker: Self.other)).isEmpty)
        // A row of a non-owner is dropped even when the call is that worker's.
        #expect(Self.jobs([Self.row("processing", worker: Self.other)], entries: Self.entries(worker: Self.other)).isEmpty)
    }

    @Test func malformedOrUnknownRowsAreNotRecords() {
        let rows: [AGUIValue] = [
            .object(["worker_id": .string(Self.coordinator), "state": .string("processing")]),
            .object(["operation_id": .string(Self.operation), "state": .string("processing")]),
            .object(["operation_id": .string(Self.operation), "worker_id": .string(Self.coordinator)]),
            Self.row("x_secret_token_value"),
            Self.row("Processing"),
        ]
        #expect(NetworkOperationLine.records(.array(rows), owner: Self.coordinator).isEmpty)
        #expect(Self.jobs(rows).isEmpty)
        #expect(NetworkOperationLine.records(nil, owner: Self.coordinator).isEmpty)
        #expect(NetworkOperationLine.records(.array([Self.row("queued")]), owner: "").isEmpty)
    }

    // MARK: The line

    @Test func eachStateReadsItsOwnLine() throws {
        let cases: [(String, BackgroundJob.Rank, BackgroundJob.Mark, String, String?)] = [
            ("queued", .running, .attention, "Network operation op-5b1c is queued", nil),
            ("processing", .running, .spinner, "Network operation op-5b1c is processing", nil),
            ("completed", .finished, .solid, "Network operation op-5b1c finished", nil),
            ("failed", .failed, .solid, "Network operation op-5b1c failed", "Failed"),
            ("cancelled", .finished, .solid, "Network operation op-5b1c was cancelled", "cancelled"),
            ("delivery_unknown", .lostContact, .hollow, "Network operation op-5b1c: delivery unknown", "uncertain"),
        ]
        let short = Identifier.short(Self.operation)
        for (state, rank, mark, words, tag) in cases {
            let job = try #require(Self.jobs([Self.row(state)]).first)
            let line = job.line(connected: true, now: Self.now)
            #expect(line.rank == rank && line.mark == mark, "\(state)")
            #expect(line.sentence.plain == words.replacingOccurrences(of: "op-5b1c", with: short), "\(state)")
            #expect(line.tag?.word.lowercased() == tag?.lowercased(), "\(state)")
            #expect(line.reason == nil)
        }
    }

    @Test func onlyAFreshProcessingRowOverALiveConnectionSpins() throws {
        let fresh = try #require(Self.jobs([Self.row("processing")]).first)
        #expect(fresh.line(connected: true, now: Self.now).mark == .spinner)
        #expect(fresh.line(connected: true, now: Self.now + NetworkOperationRecord.freshFor).mark == .spinner)
        // Stale: last known, lost contact, no spinner.
        let stale = fresh.line(connected: true, now: Self.now + NetworkOperationRecord.freshFor + 1)
        #expect(stale.mark == .hollow && stale.rank == .lostContact)
        #expect(stale.sentence.plain.hasSuffix(": last known processing"))
        // No observed time: never fresh.
        let untimed = try #require(Self.jobs([Self.row("processing", observed: nil)]).first)
        #expect(untimed.line(connected: true, now: Self.now).mark == .hollow)
        // Disconnected: hollow, last known, no timer.
        let offline = fresh.line(connected: false, now: Self.now)
        #expect(offline.mark == .hollow && offline.started == nil)
        #expect(offline.sentence.plain.hasSuffix(": last known processing"))
        // The stack does not count a stale row as running.
        let layout = Self.layout([fresh], at: Self.now + 60)
        #expect(layout.rows.map(\.line.mark) == [.hollow])
        #expect(NetworkOperationLine.needsClock([fresh]))
    }

    @Test func aCompletedCallWithAQueuedRowReadsQueued() throws {
        let job = try #require(Self.jobs([Self.row("queued")], entries: Self.entries(result: #"{"status":"completed"}"#)).first)
        #expect(job.line(connected: true, now: Self.now).sentence.plain.hasSuffix(" is queued"))
    }

    @Test func noRowWordsReachTheLineOrItsDisconnectedReading() throws {
        let job = try #require(Self.jobs([Self.row("delivery_unknown")]).first)
        for connected in [true, false] {
            let line = job.line(connected: connected, now: Self.now)
            #expect(!line.spoken.contains("delivery_unknown") && !line.spoken.contains(Self.coordinator))
        }
        #expect(NetworkOperationLine.lastKnownWord("x_secret") == "state unknown")
    }

    // MARK: Lifecycle

    @Test func theJobIDIsStableAsTheStateChangesAndAReceiptNamesTheSameJob() throws {
        let ids = ["queued", "processing", "completed"].map { Self.jobs([Self.row($0)]).map(\.id) }
        #expect(ids.allSatisfy { $0 == ["networkOperation:" + Self.operation] })
        let both = Self.jobs([Self.row("processing")], entries: Self.entries(receipt: true))
        #expect(both.map(\.id) == ["networkOperation:" + Self.operation])
    }

    @Test func anEndedOperationShowsUntilTheNextPrompt() throws {
        let before = try #require(Self.jobs([Self.row("completed")]).first)
        #expect(before.isShown(connected: true))
        let after = try #require(Self.jobs([Self.row("completed")], entries: Self.entries(promptAfter: true)).first)
        #expect(!after.isShown(connected: true))
        // A failure stays.
        let failed = try #require(Self.jobs([Self.row("failed")], entries: Self.entries(promptAfter: true)).first)
        #expect(failed.isShown(connected: true))
    }

    // MARK: The call's own tag and the run projection

    @Test func annotateAppliesTheRowToTheCallOnlyByWorkerAndOperation() {
        func status(_ rows: [AGUIValue], entries: [TranscriptEntry] = Self.entries()) -> String? {
            let live = CommanderLiveState(networkOperations: NetworkOperationLine.records(.array(rows), owner: Self.coordinator))
            return CommanderActivity.annotate(entries, live: live).compactMap(\.commander?.liveOperationStatus).first
        }
        #expect(status([Self.row("queued")]) == "queued")
        #expect(status([Self.row("queued", operation: "op-other")]) == nil)
        #expect(status([Self.row("queued")], entries: Self.entries(worker: Self.other)) == nil)
        #expect(!CommanderLiveState(networkOperations: NetworkOperationLine.records(.array([Self.row("queued")]),
                                                                                    owner: Self.coordinator)).isEmpty)
    }

    @Test func theRunProjectionReadsOnlyTheCoordinatorsRowsAndIsPure() {
        let rows: AGUIValue = .array([Self.row("processing"), Self.row("failed", worker: Self.other)])
        let run = Run(id: "r-1", project: "p", path: "/tmp", task: "", client: "claude", coordinatorID: Self.coordinator,
                      status: "running", workers: [], requests: [], allFields: .object(["network_operations": rows]))
        let live = CommanderLiveState(run: run)
        #expect(live.networkOperations.keys.sorted() == [Self.coordinator])
        #expect(live.networkOperations[Self.coordinator]?[Self.operation]?.state == .processing)
        #expect(CommanderLiveState(run: run) == live)
    }
}
