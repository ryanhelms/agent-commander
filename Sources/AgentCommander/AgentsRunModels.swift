import Foundation

struct Worker: Decodable, Identifiable, Sendable {
    let id, name, role, parentID, runID, state, host, worktree, task: String
    /// The retained terminal tail. The live feed sends it in chunks, which are joined here with
    /// nothing between them.
    let output: String
    /// The feed's `outputChunks` exactly as sent: the same pieces in the same order, unjoined.
    /// Nil when the worker came with a whole `output` or was not read from the feed. The array
    /// shares its storage with the reducer's until one of them changes.
    let outputChunks: [String]?
    let error: String?
    // Optional metadata. Older service records omit these; the interface shows them only when present.
    let client: String?
    let branch: String?
    let createdAt: String?
    let messages: [AGUIMessage]?
    let control: WorkerControl?
    /// Link to the execution host. Sent only for workers in persistent SSH mode, as `connected`
    /// or `reconnecting`. While it reconnects, `state` keeps the worker's own turn state.
    let connection: String?

    /// The service's value for a persistent link that is being re-established. A contract value.
    static let connectionReconnecting = "reconnecting"

    /// The provider session the service has bound this worker to. Legacy and unbound workers
    /// omit it, and they have no provider source to inspect.
    let nativeSession: NativeSession?

    /// Every field of the worker as the service sent it, including those this model does not
    /// name, such as `coding`, `handoff`, `result` and the whole `control` object. The feed's
    /// own `outputChunks` and `messages` are not repeated here: read `outputChunks` and `messages`.
    /// An empty object for a worker that was not read from the service.
    let allFields: AGUIValue

    private let stamp: UInt64

    /// The binding, when it names a session. Only then is the worker's source offered.
    var boundSession: NativeSession? {
        nativeSession.flatMap { $0.sessionID.isEmpty ? nil : $0 }
    }

    /// The members of `allFields` that have a typed property.
    static let namedFields: Set<String> = [
        "id", "name", "role", "parent_id", "run_id", "state", "host", "worktree", "task", "output", "error",
        "client", "branch", "created_at", "control", "connection", "native_session"
    ]

    init(id: String, name: String, role: String, parentID: String, runID: String, state: String, host: String,
         worktree: String, task: String, output: String, error: String? = nil, client: String? = nil,
         branch: String? = nil, createdAt: String? = nil, messages: [AGUIMessage]? = nil,
         control: WorkerControl? = nil, connection: String? = nil, nativeSession: NativeSession? = nil,
         outputChunks: [String]? = nil, allFields: AGUIValue = [:]) {
        self.id = id
        self.name = name
        self.role = role
        self.parentID = parentID
        self.runID = runID
        self.state = state
        self.host = host
        self.worktree = worktree
        self.task = task
        self.output = output
        self.error = error
        self.client = client
        self.branch = branch
        self.createdAt = createdAt
        self.messages = messages
        self.control = control
        self.connection = connection
        self.nativeSession = nativeSession
        self.outputChunks = outputChunks
        self.allFields = allFields
        stamp = 0
    }

    /// Builds a worker from its projected fields. `outputChunks` and `messages` are the feed's
    /// own members, which the reducer keeps apart from the rest.
    init(projection fields: [String: AGUIValue], outputChunks: [String]?, messages: [AGUIMessage]?) throws {
        id = try fields.string("id")
        name = try fields.string("name")
        role = try fields.string("role")
        parentID = try fields.string("parent_id")
        runID = try fields.string("run_id")
        state = try fields.string("state")
        host = try fields.string("host")
        worktree = try fields.string("worktree")
        task = try fields.string("task")
        output = try outputChunks?.joined() ?? fields.optionalString("output") ?? ""
        self.outputChunks = outputChunks
        error = try fields.optionalString("error")
        client = try fields.optionalString("client")
        branch = try fields.optionalString("branch")
        createdAt = try fields.optionalString("created_at")
        self.messages = messages
        control = try fields["control"].flatMap { $0.isNull ? nil : try WorkerControl(projection: $0) }
        connection = try fields.optionalString("connection")
        nativeSession = fields["native_session"].flatMap { $0.isNull ? nil : NativeSession(projection: $0) }
        allFields = .object(fields)
        stamp = AGUIStamp.next()
    }

    /// Reads a whole worker object, as the request API and the legacy feed send it.
    init(projection value: AGUIValue) throws {
        var node = try AGUIWorkerNode(value: value)
        self = try node.materialize()
    }

    init(from decoder: Decoder) throws { try self.init(projection: AGUIValue(from: decoder)) }
}

extension Worker: Equatable {
    static func == (lhs: Worker, rhs: Worker) -> Bool {
        // A worker the feed did not touch is the same value as before.
        if lhs.stamp != 0, lhs.stamp == rhs.stamp { return true }
        return lhs.id == rhs.id && lhs.state == rhs.state && lhs.name == rhs.name && lhs.role == rhs.role &&
            lhs.parentID == rhs.parentID && lhs.runID == rhs.runID && lhs.host == rhs.host &&
            lhs.worktree == rhs.worktree && lhs.task == rhs.task && lhs.error == rhs.error &&
            lhs.client == rhs.client && lhs.branch == rhs.branch && lhs.createdAt == rhs.createdAt &&
            lhs.connection == rhs.connection && lhs.nativeSession == rhs.nativeSession &&
            lhs.control == rhs.control && lhs.output == rhs.output && lhs.messages == rhs.messages &&
            lhs.outputChunks == rhs.outputChunks && lhs.allFields == rhs.allFields
    }
}

extension Worker {
    /// The fields with no typed property, for an inspector. An object.
    var extendedFields: AGUIValue {
        .object((allFields.objectValue ?? [:]).filter { !Self.namedFields.contains($0.key) })
    }
}

struct Run: Decodable, Identifiable, Sendable {
    let id, project, path, task, client, coordinatorID, status: String
    let workers: [Worker]?
    let requests: [Question]?
    // Optional metadata. Older service records omit these; the interface shows them only when present.
    let givenTitle: String?
    let createdAt: String?
    let branch: String?
    /// The recorded project the run belongs to. Nil from a service without a project catalog.
    let projectID: String?

    /// Every field of the run as the service sent it, including those this model does not name,
    /// such as `worker_limit`, `test_command` and `integrations`.
    /// Workers are not repeated here: read `workers`. An empty object for a run that was not
    /// read from the service.
    let allFields: AGUIValue

    private let stamp: UInt64

    /// The members of `allFields` that have a typed property.
    static let namedFields: Set<String> = [
        "id", "project", "path", "task", "client", "coordinator_id", "status", "requests",
        "title", "created_at", "branch", "project_id"
    ]

    init(id: String, project: String, path: String, task: String, client: String, coordinatorID: String,
         status: String, workers: [Worker]?, requests: [Question]?, givenTitle: String? = nil,
         createdAt: String? = nil, branch: String? = nil, projectID: String? = nil, allFields: AGUIValue = [:]) {
        self.id = id
        self.project = project
        self.path = path
        self.task = task
        self.client = client
        self.coordinatorID = coordinatorID
        self.status = status
        self.workers = workers
        self.requests = requests
        self.givenTitle = givenTitle
        self.createdAt = createdAt
        self.branch = branch
        self.projectID = projectID
        self.allFields = allFields
        stamp = 0
    }

    /// Builds a run from its projected fields and its workers, which the reducer keeps apart.
    init(projection fields: [String: AGUIValue], workers: [Worker]?) throws {
        id = try fields.string("id")
        project = try fields.string("project")
        path = try fields.string("path")
        task = try fields.string("task")
        client = try fields.string("client")
        coordinatorID = try fields.string("coordinator_id")
        status = try fields.string("status")
        self.workers = workers
        requests = try fields.optionalList("requests", make: Question.init(projection:))
        givenTitle = try fields.optionalString("title")
        createdAt = try fields.optionalString("created_at")
        branch = try fields.optionalString("branch")
        // The ID is a plain member of the run. An empty or non-text value reads as no project.
        projectID = fields["project_id"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
        allFields = .object(fields)
        stamp = AGUIStamp.next()
    }

    /// Reads a whole run object, as the request API and the legacy feed send it.
    init(projection value: AGUIValue) throws {
        var node = try AGUIRunNode(value: value)
        self = try node.materialize()
    }

    init(from decoder: Decoder) throws { try self.init(projection: AGUIValue(from: decoder)) }

    /// Reads the request API's `{ "runs": [...] }`. A missing or null list is empty.
    static func list(json data: Data) throws -> [Run] {
        try AGUINode.list(AGUIValue(json: data)["runs"], make: Run.init(projection:)) ?? []
    }

    /// The fields with no typed property, for an inspector. An object.
    var extendedFields: AGUIValue {
        .object((allFields.objectValue ?? [:]).filter { !Self.namedFields.contains($0.key) })
    }

    var canStop: Bool {
        if status == "running" { return true }
        return status == "failed" && (workers ?? []).contains { !["completed", "failed", "stopped"].contains($0.state) }
    }

    var coordinator: Worker? { workers?.first { $0.id == coordinatorID } }
    var delegates: [Worker] { (workers ?? []).filter { $0.id != coordinatorID } }
    var title: String {
        if let given = givenTitle?.trimmingCharacters(in: .whitespacesAndNewlines), !given.isEmpty { return given }
        return String(task.split(whereSeparator: \.isNewline).first ?? "Untitled run")
    }
}

extension Run: Equatable {
    static func == (lhs: Run, rhs: Run) -> Bool {
        // A run the feed did not touch is the same value as before.
        if lhs.stamp != 0, lhs.stamp == rhs.stamp { return true }
        return lhs.id == rhs.id && lhs.status == rhs.status && lhs.project == rhs.project && lhs.path == rhs.path &&
            lhs.task == rhs.task && lhs.client == rhs.client && lhs.coordinatorID == rhs.coordinatorID &&
            lhs.givenTitle == rhs.givenTitle && lhs.createdAt == rhs.createdAt && lhs.branch == rhs.branch &&
            lhs.projectID == rhs.projectID && lhs.requests == rhs.requests && lhs.workers == rhs.workers && lhs.allFields == rhs.allFields
    }
}

struct RunList: Decodable, Sendable { let runs: [Run]? }

/// One follow-up the service accepted for a worker, from `control.messages`. The service keeps
/// the whole list in acceptance order, terminal entries included. The message text is not read:
/// a receipt is identified by its ID. See `FollowUpReceipt` for the status vocabulary.
struct WorkerFollowUp: Decodable, Identifiable, Equatable, Sendable {
    let id: String
    /// The status exactly as sent, so a value this version does not know is still shown.
    let status: String
    /// The control generation the follow-up was accepted under. Nil from an older service.
    let generation: Int?
    /// The message as written. Nil from an older service.
    let text: String?

    init(id: String, status: String, generation: Int? = nil, text: String? = nil) {
        self.id = id
        self.status = status
        self.generation = generation
        self.text = text
    }
}

/// What the worker's session can do, as the service reports it under `control`.
struct WorkerSessionCapabilities: Decodable, Equatable, Sendable {
    /// Whether the session's current turn can be interrupted. The service always states it.
    let canInterrupt: Bool?

    init(canInterrupt: Bool?) { self.canInterrupt = canInterrupt }

    private enum CodingKeys: String, CodingKey {
        case canInterrupt = "can_interrupt"
    }
}

struct WorkerControl: Decodable, Equatable, Sendable {
    let held: Bool
    let generation: Int
    let interruptRequested: Bool?
    let messages: [WorkerFollowUp]?
    /// Nil from an older service or a legacy runner, which leaves every action as it was.
    let sessionCapabilities: WorkerSessionCapabilities?
    /// The ACP turn the service expects the worker to be in now. Sent for a bound managed local
    /// Claude worker; nil from an older service or another provider.
    let activeTurnID: String?
    /// The receipt of the latest interrupt, kept after its outcome. Nil from an older service.
    let interrupt: WorkerInterruptReceipt?
    /// The prompt content the session accepts beyond text. Nil from an older service or a
    /// session that has not reported it; a follow-up then offers no file context.
    let promptCapabilities: WorkerPromptCapabilities?

    /// False only when the service says this session cannot be interrupted.
    var sessionCanInterrupt: Bool { sessionCapabilities?.canInterrupt != false }

    init(held: Bool, generation: Int, interruptRequested: Bool?, messages: [WorkerFollowUp]?,
         sessionCapabilities: WorkerSessionCapabilities? = nil, activeTurnID: String? = nil,
         interrupt: WorkerInterruptReceipt? = nil, promptCapabilities: WorkerPromptCapabilities? = nil) {
        self.held = held
        self.generation = generation
        self.interruptRequested = interruptRequested
        self.messages = messages
        self.sessionCapabilities = sessionCapabilities
        self.activeTurnID = activeTurnID
        self.interrupt = interrupt
        self.promptCapabilities = promptCapabilities
    }

    private enum CodingKeys: String, CodingKey {
        case held, generation, interruptRequested = "interrupt_requested", messages
        case sessionCapabilities = "session_capabilities"
        case activeTurnID = "active_turn_id", interrupt
        case promptCapabilities = "prompt_capabilities"
    }
}

extension WorkerSessionCapabilities {
    init(projection value: AGUIValue) throws {
        guard case .object(let fields) = value else {
            throw AGUIValueError("A worker's session capabilities are not an object")
        }
        self.init(canInterrupt: try fields.optionalBool("can_interrupt"))
    }
}

extension WorkerFollowUp {
    init(projection value: AGUIValue) throws {
        guard case .object(let fields) = value else { throw AGUIValueError("A follow-up is not an object") }
        self.init(id: try fields.string("id"), status: try fields.string("status"),
                  generation: try fields.optionalInt("generation"),
                  // Shown only in the message box, as "Queued for the next turn". A receipt never reads it.
                  text: try fields.optionalString("text"))
    }
}

extension WorkerControl {
    init(projection value: AGUIValue) throws {
        guard case .object(let fields) = value else { throw AGUIValueError("A worker control is not an object") }
        guard let held = try fields.optionalBool("held"), let generation = try fields.optionalInt("generation") else {
            throw AGUIValueError("A worker control has no held or generation")
        }
        self.init(held: held, generation: generation,
                  interruptRequested: try fields.optionalBool("interrupt_requested"),
                  messages: try fields.optionalList("messages", make: WorkerFollowUp.init(projection:)),
                  sessionCapabilities: try fields["session_capabilities"].flatMap {
                      $0.isNull ? nil : try WorkerSessionCapabilities(projection: $0)
                  },
                  activeTurnID: try fields.optionalString("active_turn_id"),
                  interrupt: try fields["interrupt"].flatMap {
                      $0.isNull ? nil : try WorkerInterruptReceipt(projection: $0)
                  },
                  // Never throws: an unreadable set reads as not reported, so it cannot cost the
                  // worker its control record.
                  promptCapabilities: fields["prompt_capabilities"].flatMap(WorkerPromptCapabilities.init(projection:)))
    }
}
