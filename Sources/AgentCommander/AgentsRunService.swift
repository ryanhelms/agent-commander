import Foundation

extension ServiceClient {
    func runs(expecting expected: ServiceEndpoint.Selection? = nil) throws -> [Run] {
        try Run.list(json: request(ServiceRoutes.getRuns, expecting: expected))
    }

    /// `client` is the harness the run starts with: Claude Code, or the ID of a plugin's harness.
    func create(path: String, task: String, title: String? = nil, client: String = "claude", operationID: String,
                expecting expected: ServiceEndpoint.Selection) throws -> Run {
        let fields = Self.runFields(path: path, task: task, title: title, client: client)
        let data = try request(ServiceRoutes.postRuns, fields: fields, operationID: operationID, expecting: expected)
        return try Run(projection: AGUIValue(json: data))
    }

    /// Starts a run in a recorded project. The request names the project and no path: the
    /// service uses the folder it recorded.
    func create(projectID: String, task: String, title: String? = nil, client: String = "claude", operationID: String,
                expecting expected: ServiceEndpoint.Selection) throws -> Run {
        let fields = Self.runFields(projectID: projectID, task: task, title: title, client: client)
        let data = try request(ServiceRoutes.postRuns, fields: fields, operationID: operationID, expecting: expected)
        return try Run(projection: AGUIValue(json: data))
    }

    /// The body of a run started in a directory: the project's name, the path, the task, the
    /// client and an optional title.
    nonisolated static func runFields(path: String, task: String, title: String?, client: String = "claude") -> [String: String] {
        var fields = ["project": URL(filePath: path).lastPathComponent, "path": path, "task": task, "client": client]
        if let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { fields["title"] = title }
        return fields
    }

    /// The body of a run started in a recorded project: `project_id`, the task, the client and an
    /// optional title. It never carries `path` or `project`.
    nonisolated static func runFields(projectID: String, task: String, title: String?, client: String = "claude") -> [String: String] {
        var fields = ["project_id": projectID, "task": task, "client": client]
        if let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { fields["title"] = title }
        return fields
    }

    func stop(runID: String, expecting expected: ServiceEndpoint.Selection) throws {
        _ = try request(ServiceRoutes.postRunsRunStop(run: runID), fields: [String: String](), expecting: expected)
    }

    func setWorkerControl(_ workerID: String, held: Bool, generation: Int,
                          expecting expected: ServiceEndpoint.Selection) throws {
        struct Change: Encodable { let held: Bool; let generation: Int }
        _ = try request(ServiceRoutes.postWorkersWorkerControl(worker: workerID), fields: Change(held: held, generation: generation),
                        expecting: expected)
    }

    func sendFollowUp(to workerID: String, text: String, generation: Int, operationID: String,
                      expecting expected: ServiceEndpoint.Selection) throws {
        struct FollowUp: Encodable { let text: String; let generation: Int }
        _ = try request(ServiceRoutes.postWorkersWorkerMessages(worker: workerID),
                        fields: FollowUp(text: text, generation: generation), operationID: operationID, expecting: expected)
    }

    /// Sends a follow-up whose content carries file context: `body` is the whole JSON request,
    /// `{ "generation": N, "content": [...] }`, already encoded and checked against the service's
    /// request bound by `FollowUpContent.requestBody`. The same route and idempotency header as text.
    func sendFollowUp(to workerID: String, body: Data, operationID: String,
                      expecting expected: ServiceEndpoint.Selection) throws {
        _ = try request(ServiceRoutes.postWorkersWorkerMessages(worker: workerID),
                        body: body, operationID: operationID, expecting: expected)
    }

    /// Takes back a follow-up that is still queued. The service refuses once it has started.
    func cancelFollowUp(_ workerID: String, messageID: String, expecting expected: ServiceEndpoint.Selection) throws {
        _ = try request(ServiceRoutes.postWorkersWorkerMessagesMessageCancel(worker: workerID, message: messageID),
                        fields: [String: String](), expecting: expected)
    }

    func stopWorker(_ workerID: String, expecting expected: ServiceEndpoint.Selection) throws {
        _ = try request(ServiceRoutes.postWorkersWorkerStop(worker: workerID), fields: [String: String](), expecting: expected)
    }
}
