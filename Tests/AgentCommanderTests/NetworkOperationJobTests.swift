import Foundation
import Testing
@testable import AgentCommander

@Suite struct NetworkOperationJobTests {
    private let coordinator = "w-da045371c3671b03b68accb481575127"
    private let other = "w-779b15a33e2ed37dbe74d7bab6d102bf"
    private let operation = "op-5b1c9e2a7d3f4e6a8b0c1d2e3f405162"
    private let now = Date(timeIntervalSince1970: 1_800_000_000.125)
    private let receiptID = String(repeating: "a", count: 32)

    private func messages(prefix: String, tool: String = "commander_network_submit", argument: String? = nil,
                          projected: String? = nil, result: String = #"{"status":"completed"}"#) -> [AGUIMessage] {
        let id = prefix + ":toolu_1"
        var wrapper: [String: AGUIValue] = [:]
        if let argument { wrapper["detail"] = .string(AGUIValue.object(["id": .string(argument)]).compactText) }
        if let projected { wrapper["commander"] = .object(["operationId": .string(projected)]) }
        return [
            AGUIMessage(id: "prompt", role: "user", content: "Ask the peer."),
            AGUIMessage(id: "assistant", role: "assistant",
                        toolCalls: [AGUIToolCall(id: id, function: .init(name: tool, arguments: AGUIValue.object(wrapper).compactText))]),
            AGUIMessage(id: "result", role: "tool", content: result, toolCallID: id)
        ]
    }

    private func worker(id: String, run: String = "run-1", role: String = "coordinator", host: String = "localhost",
                        messages: [AGUIMessage]) -> Worker {
        Worker(id: id, name: "Worker", role: role, parentID: "", runID: run, state: "running", host: host,
               worktree: "/example", task: "Work", output: "", messages: messages)
    }

    private func run(id: String = "run-1", owner: String? = nil, workers: [Worker]? = nil) -> Run {
        Run(id: id, project: "Example", path: "/example", task: "Work", client: "codex",
            coordinatorID: owner ?? coordinator, status: "running",
            workers: workers ?? [worker(id: owner ?? coordinator, run: id,
                                       messages: messages(prefix: owner ?? coordinator, argument: operation))], requests: [])
    }

    private func row(_ state: String, run: String = "run-1", worker: String? = nil,
                     operation: String? = nil, observed: String? = "2027-01-15T08:00:00.125Z",
                     submitted: String = "2027-01-15T08:00:00Z") -> AGUIValue {
        let receiptState = switch state {
        case "queued": "pending"
        case "failed": "denied"
        case "cancelled": "revoked"
        default: state
        }
        var fields: [String: AGUIValue] = ["run_id": .string(run), "worker_id": .string(worker ?? coordinator),
                                           "operation_id": .string(operation ?? self.operation), "state": .string(state),
                                           "submitted_at": .string(submitted),
                                           "receipts": [["receipt_id": .string(receiptID), "state": .string(receiptState)]]]
        if let observed { fields["observed_at"] = .string(observed) }
        return .object(fields)
    }

    private func projection(_ rows: [AGUIValue]) -> NetworkOperationRecords {
        NetworkOperationRecords(section: NetworkOperationRecords.section(in: ["commander.network": ["coordinator_operations": .array(rows)]]))
    }

    @Test func realProjectionReadByTheRunPreservesLegacyReceiptFallback() throws {
        let run = run()
        let legacy = try #require(RunContent(run: run).coordinator)
        #expect(legacy.console.backgroundJobs.isEmpty)
        let oldCall = try #require(legacy.console.transcript.compactMap { CommanderCall(entry: $0) }.first)
        #expect(oldCall.operationState == "completed")

        let owner = try #require(RunContent(run: run, networkOperations: projection([row("queued")])).coordinator)
        let job = try #require(owner.console.backgroundJobs.first)
        #expect(job.id == "networkOperation:" + operation)
        #expect(job.state == "queued")
        #expect(job.line(connected: true, now: now).mark == .attention)
        let call = try #require(owner.console.transcript.compactMap { CommanderCall(entry: $0) }.first)
        #expect(call.operationState == "queued")
        #expect(call.response?["status"]?.stringValue == "completed")
        #expect(job.result == nil && job.text == nil && job.error == nil && job.workerID == nil)
        #expect(!job.line(connected: true, now: now).spoken.contains(receiptID))
    }

    @Test func foreignAndDuplicateRowsCannotSupplyLifecycleEvidence() throws {
        let current = run()
        let foreignRun = row("processing", run: "elsewhere")
        let foreignWorker = row("processing", worker: other)
        let wrongOperation = row("processing", operation: "different.operation")
        let known = row("queued")
        #expect(projection([foreignRun, foreignWorker]).owned(by: current).isEmpty)
        let one = try #require(projection([foreignRun, foreignWorker, wrongOperation, known]).owned(by: current)[operation])
        #expect(one.state == .queued)
        #expect(projection([known, row("completed")]).owned(by: current).isEmpty)
        #expect(projection([row("INVALID"), known, known]).owned(by: current).isEmpty)
        #expect(projection([known, row("queued", observed: nil)]).owned(by: current).isEmpty)
        let degraded = NetworkOperationRecords(section: ["status": "degraded", "coordinator_operations": [known]])
        #expect(degraded.owned(by: current).isEmpty)

        let remote = worker(id: coordinator, host: "another-host", messages: [])
        let member = worker(id: coordinator, role: "worker", messages: [])
        let oldRun = worker(id: coordinator, run: "different", messages: [])
        #expect(projection([known]).owned(by: run(workers: [remote])).isEmpty)
        #expect(projection([known]).owned(by: run(workers: [member])).isEmpty)
        #expect(projection([known]).owned(by: run(workers: [oldRun])).isEmpty)
        #expect(projection([known]).owned(by: run(workers: [remote, remote])).isEmpty)
    }

    @Test func onlyTypedStatesAndBoundTimestampsProduceLines() throws {
        let rejected = [
            row("Processing"), row("unknown_marker"), row("processing", observed: "yesterday"),
            row("processing", observed: nil), row("processing", observed: "2027-01-15T07:59:59Z"),
            row("processing", operation: "op with spaces")
        ]
        for malformed in rejected {
            #expect(projection([malformed]).owned(by: run()).isEmpty)
        }
        let cases: [(String, BackgroundJob.Mark)] = [
            ("queued", .attention), ("processing", .spinner), ("completed", .solid),
            ("failed", .solid), ("cancelled", .solid), ("delivery_unknown", .hollow)
        ]
        for (state, mark) in cases {
            let record = try #require(projection([row(state)]).owned(by: run())[operation])
            let job = NetworkOperationLine.job(record, recent: true)
            let line = job.line(connected: true, now: now)
            #expect(line.mark == mark)
            #expect(line.reason == nil)
            #expect(!line.spoken.contains("delivery_unknown"))
        }
        let processing = try #require(projection([row("processing")]).owned(by: run())[operation])
        #expect(processing.observedAt == now)
        let job = NetworkOperationLine.job(processing, recent: true)
        #expect(job.line(connected: true, now: now - 1).mark == .hollow)
        #expect(job.line(connected: true, now: now + NetworkOperationRecord.freshFor + 1).mark == .hollow)
        #expect(job.line(connected: false, now: now).sentence.plain.hasSuffix("last known processing"))
    }

    @Test func bothTheActualConsoleAndTheCallMustNameTheExactRecord() throws {
        let records = projection([row("processing")]).owned(by: run())
        func jobs(_ messages: [AGUIMessage], console: String?) -> [BackgroundJob] {
            BackgroundJobs.jobs(entries: TranscriptEntry.entries(from: messages), records: .init(networkOperations: records),
                                console: console)
        }
        let owned = messages(prefix: coordinator, projected: operation)
        #expect(jobs(owned, console: coordinator).count == 1)
        #expect(jobs(owned, console: nil).isEmpty)
        #expect(jobs(owned, console: other).isEmpty)
        #expect(jobs(messages(prefix: other, argument: operation), console: coordinator).isEmpty)
        #expect(jobs(messages(prefix: coordinator, argument: "different", projected: operation), console: coordinator).isEmpty)
        let resultOnly = messages(prefix: coordinator, result: #"{"id":"\#(operation)","status":"processing"}"#)
        #expect(jobs(resultOnly, console: coordinator).isEmpty)

        let receipt = messages(prefix: coordinator, tool: "commander_network_receipt", argument: operation)
        #expect(jobs(owned + receipt, console: coordinator).map(\.id) == ["networkOperation:" + operation])
    }
}
