import Foundation

/// Where a worker's source records are read from. The provider's own history is the default;
/// the other two are named in the request.
enum ConsoleSourceKind: String, CaseIterable, Identifiable, Sendable {
    case provider, live, journal

    var id: String { rawValue }

    /// The `source` query value. The provider history is the request without one.
    var queryValue: String? { self == .provider ? nil : rawValue }
}

/// One record of a worker's source, in the portable SDK envelope. Optional strings that the
/// service leaves out are empty here. `record` is the original structured record as sent.
struct SourceObservation: Identifiable, Equatable, Sendable {
    enum Body: Equatable, Sendable {
        case text(speaker: String, text: String)
        case tool(callID: String, name: String, phase: String, summary: String)
        /// A historical input request. It is shown and never answered from here.
        case input(prompt: String, choices: [String])
        case turnEnded(reason: String)
        /// The source states that records are missing here, and why.
        case gap(reason: String)
        /// A provider extension. `data` is the decoded bytes, nil when the base64 is unreadable.
        case attachment(type: String, mediaType: String, data: Data?)
        /// A record with none of the known bodies.
        case unrecognized
    }

    /// Position in the selected source, assigned as pages arrive. Stable while that source is open.
    var id: String
    let session: NativeSession?
    let cursor: String
    let turnID: String
    let body: Body
    /// The whole original record, as indented JSON. Every member the source sent is in it,
    /// named by the envelope or not, and each number keeps the literal it was written with.
    let record: String
}

struct SourcePage: Sendable {
    var observations: [SourceObservation]
    let nextCursor: String?
}

extension SourcePage {
    /// Reads the envelope `{ "observations": [...], "nextCursor": "..." }`. Either field may be absent.
    init(envelope data: Data) throws {
        // Read without converting numbers, so each observation keeps what the source wrote.
        guard case .object(let root)? = try? AGUIValue(json: data) else {
            throw ServiceError.rejected("The service returned an unreadable source page.")
        }
        let items = root["observations"]?.arrayValue ?? []
        observations = items.enumerated().map { index, item in SourceObservation(json: item, index: index) }
        let next = root["nextCursor"]?.stringValue ?? ""
        nextCursor = next.isEmpty ? nil : next
    }
}

extension SourceObservation {
    /// Reads one observation. The typed fields are for the row's heading and preview; `record`
    /// is the whole value, so nothing the typed fields do not name is lost.
    init(json: AGUIValue, index: Int) {
        let fields = json.objectValue ?? [:]
        func string(_ object: [String: AGUIValue], _ key: String) -> String {
            switch object[key] {
            case .string(let value)?: value
            case .number(let value)?: value.literal
            case .bool(let value)?: value ? "true" : "false"
            default: ""
            }
        }

        id = String(index)
        if let session = fields["session"]?.objectValue {
            self.session = NativeSession(harnessInstance: string(session, "harnessInstance"),
                                         sessionID: string(session, "sessionId"))
        } else {
            session = nil
        }
        cursor = string(fields, "cursor")
        turnID = string(fields, "turnId")

        if let gap = fields["gap"]?.objectValue {
            body = .gap(reason: string(gap, "reason"))
        } else if let text = fields["text"]?.objectValue {
            body = .text(speaker: string(text, "speaker"), text: string(text, "text"))
        } else if let tool = fields["tool"]?.objectValue {
            body = .tool(callID: string(tool, "callId"), name: string(tool, "name"),
                         phase: string(tool, "phase"), summary: string(tool, "summary"))
        } else if let input = fields["input"]?.objectValue {
            let choices = (input["choices"]?.arrayValue ?? []).map(Self.choiceLabel)
            body = .input(prompt: string(input, "prompt"), choices: choices)
        } else if let ended = fields["turnEnded"]?.objectValue {
            body = .turnEnded(reason: string(ended, "reason"))
        } else if let ext = fields["extension"]?.objectValue {
            let encoded = string(ext, "data")
            body = .attachment(type: string(ext, "type"), mediaType: string(ext, "mediaType"),
                               data: encoded.isEmpty ? Data() : Data(base64Encoded: encoded, options: .ignoreUnknownCharacters))
        } else {
            body = .unrecognized
        }

        record = json.prettyText
    }

    /// A choice as text: the string itself, or the naming field of a structured choice.
    private static func choiceLabel(_ choice: AGUIValue) -> String {
        if let text = choice.stringValue { return text }
        if let object = choice.objectValue {
            for key in ["label", "title", "name", "text", "value", "id"] {
                if let text = object[key]?.stringValue, !text.isEmpty { return text }
            }
        }
        return choice.compactText
    }
}

extension ServiceClient {
    /// One page of a worker's source records. The worker ID is the only address: the service has
    /// already bound the provider session. `cursor` is the `nextCursor` of an earlier page of the
    /// same worker and source.
    ///
    /// A read is not queued behind this client's other requests, and cancelling the calling task
    /// ends the transfer, so an abandoned read does not hold up the next one.
    nonisolated func workerHistory(_ workerID: String, source: ConsoleSourceKind, cursor: String? = nil,
                                   limit: Int = 12, turnID: String? = nil,
                                   kind: String? = nil) async throws -> SourcePage {
        try await historyPage(Self.historyRoute(workerID, source: source, cursor: cursor, limit: limit,
                                                turnID: turnID, kind: kind))
    }

    /// The page that holds one record of a worker's provider history: the record whose cursor is
    /// `recordCursor`, or one gap that says why it cannot be read. `pageCursor` is the opaque hint
    /// the message gave for where that record sits; without it the service starts at the first
    /// page. Nothing else narrows the request, so the service's default reader, the provider's own
    /// history, answers it.
    nonisolated func workerRecord(_ workerID: String, recordCursor: String,
                                  pageCursor: String? = nil) async throws -> SourcePage {
        try await historyPage(Self.recordRoute(workerID, recordCursor: recordCursor, pageCursor: pageCursor))
    }

    /// The path and query of a one-record read. Only `recordCursor` and, when given, `cursor` are
    /// sent: no source, kind, turn, view or limit. Every value is percent-encoded.
    nonisolated static func recordPath(_ workerID: String, recordCursor: String, pageCursor: String? = nil) -> String {
        recordRoute(workerID, recordCursor: recordCursor, pageCursor: pageCursor).path
    }

    private nonisolated static func recordRoute(_ workerID: String, recordCursor: String,
                                                pageCursor: String?) -> ServiceRoute {
        ServiceRoutes.getWorkersWorkerHistory(worker: workerID)
            .appendingQuery([
                ("recordCursor", recordCursor),
                ("cursor", pageCursor.flatMap { $0.isEmpty ? nil : $0 }),
            ])
    }

    private nonisolated func historyPage(_ route: ServiceRoute) async throws -> SourcePage {
        try await read(route, timeout: 20, decode: SourcePage.init(envelope:))
    }

    /// The path and query of one history page. `turnID` and `kind` narrow the page to one turn's
    /// records of one kind, such as the media parts of a prompt. Every ID is percent-encoded.
    nonisolated static func historyPath(_ workerID: String, source: ConsoleSourceKind, cursor: String? = nil,
                                        limit: Int = 12, turnID: String? = nil, kind: String? = nil) -> String {
        historyRoute(workerID, source: source, cursor: cursor, limit: limit, turnID: turnID, kind: kind).path
    }

    private nonisolated static func historyRoute(_ workerID: String, source: ConsoleSourceKind, cursor: String?,
                                                  limit: Int, turnID: String?, kind: String?) -> ServiceRoute {
        ServiceRoutes.getWorkersWorkerHistory(worker: workerID)
            .appendingQuery([
                ("limit", String(limit)),
                ("source", source.queryValue),
                ("turnId", turnID.flatMap { $0.isEmpty ? nil : $0 }),
                ("kind", kind.flatMap { $0.isEmpty ? nil : $0 }),
                ("cursor", cursor.flatMap { $0.isEmpty ? nil : $0 }),
            ])
    }
}
