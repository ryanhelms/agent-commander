import Foundation

struct Question: Decodable, Identifiable, Equatable, Sendable {
    let id, workerID, question, status, answer: String
    /// What the service knows about the answer reaching the worker. Absent on older records and on
    /// requests that have no answer yet.
    var delivery: String? = nil
    /// The explicit choices the service offered with the question. When present, the service
    /// accepts only the exact ID of one of them as the answer. Absent on free-form requests.
    var choices: [QuestionChoice]? = nil
    /// The tool call a provider permission names, as the provider's own tool ID without the
    /// worker prefix. The worker's transcript names that call `<worker ID>:<this ID>`. Nil on a
    /// request that names no call, and on records that predate the field.
    var providerToolCallID: String? = nil
    /// Identifies the exact plan bytes of this permission, independent of earlier records
    /// for the same call.
    var providerPlanDigest: String? = nil
    /// The service's kind of request. Nil for a question or a provider permission;
    /// `tool_approval` for a write tool call that waits for the local owner. A kind this build
    /// doesn't know is kept as sent and read as an ordinary request with its choices.
    var kind: String? = nil
    /// The exact call a `tool_approval` request approves. Nil on any other request.
    var toolCall: QuestionToolCall? = nil

    /// The kind of a write tool call that waits for the local owner.
    static let toolApprovalKind = "tool_approval"

    init(id: String, workerID: String, question: String, status: String, answer: String,
         delivery: String? = nil, choices: [QuestionChoice]? = nil, providerToolCallID: String? = nil) {
        self.id = id
        self.workerID = workerID
        self.question = question
        self.status = status
        self.answer = answer
        self.delivery = delivery
        self.choices = choices
        self.providerToolCallID = providerToolCallID
    }

    /// One reader for the request API and the AG-UI projection, so both treat `choices` alike.
    init(from decoder: Decoder) throws { try self.init(projection: AGUIValue(from: decoder)) }

    /// The answer was accepted, and the service cannot say whether the worker received it.
    var deliveryIsUnknown: Bool { delivery?.lowercased() == "unknown" }
}

extension QuestionToolCall {
    /// Reads the call, whole or not at all: a call without its tool, version, project, arguments
    /// object or digest is not shown as one, because the person would approve what they can't see.
    init?(projection value: AGUIValue?) {
        guard let fields = value?.objectValue, let tool = fields["tool"]?.stringValue, !tool.isEmpty,
              let version = fields["version"]?.intValue,
              let project = fields["project"]?.stringValue,
              let arguments = fields["arguments"], arguments.objectValue != nil,
              let digest = fields["digest"]?.stringValue, !digest.isEmpty else { return nil }
        self.init(tool: tool, version: version, description: fields["description"]?.stringValue ?? "",
                  project: project, arguments: arguments, digest: digest,
                  presentation: Presentation(projection: fields["presentation"]))
    }
}

extension QuestionToolCall.Presentation {
    /// Reads each part by itself and never fails the call: an urgency that is not `normal` or
    /// `urgent` reads as none, and so does a label the request-kind schema would refuse. Nil when
    /// nothing usable is left, so the approval shows with the host's own words.
    init?(projection value: AGUIValue?) {
        guard let fields = value?.objectValue else { return nil }
        let verbs = fields["verbs"]?.objectValue
        self.init(urgency: fields["urgency"]?.stringValue.flatMap(Urgency.init(rawValue:)),
                  allow: Self.label(verbs?["allow"]), deny: Self.label(verbs?["deny"]))
        if urgency == nil, allow == nil, deny == nil { return nil }
    }

    /// A label exactly as `plugin-api/request-kind.schema.json` allows it: 1 to 64 code points,
    /// no C0 or C1 control, no line or paragraph separator, and not blank (a space of any kind
    /// and U+FEFF alone don't count). Anything else is no label. Joiners are kept, so a joined
    /// emoji and Persian or Arabic text read as written. The directional formatting controls
    /// U+202A to U+202E and U+2066 to U+2069 are refused: the label is set inside the host's
    /// sentence that says which button allows and which refuses, and an embedding, override or
    /// isolate could reorder that sentence. Right-to-left text itself needs none of them.
    static func label(_ value: AGUIValue?) -> String? {
        guard let text = value?.stringValue, (1...64).contains(text.unicodeScalars.count) else { return nil }
        var hasInk = false
        for scalar in text.unicodeScalars {
            if (0x202A...0x202E).contains(scalar.value) || (0x2066...0x2069).contains(scalar.value) { return nil }
            switch scalar.properties.generalCategory {
            case .control, .lineSeparator, .paragraphSeparator: return nil
            default: if !scalar.properties.isWhitespace, scalar.value != 0xFEFF { hasInk = true }
            }
        }
        return hasInk ? text : nil
    }
}

extension QuestionChoice {
    init(projection value: AGUIValue) throws {
        guard case .object(let fields) = value else { throw AGUIValueError("A choice is not an object") }
        self.init(id: try fields.string("id"), label: try fields.string("label"),
                  kind: fields["kind"]?.stringValue.flatMap(Kind.init(rawValue:)))
    }
}

extension Question {
    init(projection value: AGUIValue) throws {
        guard case .object(let fields) = value else { throw AGUIValueError("A request is not an object") }
        self.init(id: try fields.string("id"), workerID: try fields.string("worker_id"),
                  question: try fields.string("question"), status: try fields.string("status"),
                  answer: try fields.string("answer"), delivery: try fields.optionalString("delivery"),
                  choices: Self.choices(fields["choices"]),
                  // Never throws: an empty or unreadable ID reads as none, so the request stays.
                  providerToolCallID: fields["provider_tool_call_id"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 })
        providerPlanDigest = fields["provider_plan_digest"]?.stringValue
        // Never throws: a kind that is not text reads as none, and a call that is not whole reads
        // as none, so the request stays readable as its text.
        kind = fields["kind"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
        toolCall = kind == Self.toolApprovalKind ? QuestionToolCall(projection: fields["tool_call"]) : nil
    }

    /// The offered choices, all or none. A list with any element that is not an `{id, label}`
    /// object with both set, or a legacy list of strings, reads as no choices: the request stays
    /// free-form and its question keeps the service's text list. It never rejects the request.
    static func choices(_ value: AGUIValue?) -> [QuestionChoice]? {
        guard let list = try? AGUINode.list(value, make: QuestionChoice.init(projection:)),
              !list.isEmpty,
              list.allSatisfy({ !$0.id.isEmpty && !$0.label.isEmpty }) else { return nil }
        return list
    }
}

struct PendingDecision: Identifiable {
    let run: Run
    let worker: Worker
    let request: Question
    var id: String { request.id }
}

extension ServiceClient {
    private struct RequestReply: Encodable {
        let answer: String
        let generation: Int?
    }

    /// `generation` is the worker-control generation the developer answers a delegated worker's
    /// request under; the service refuses the reply once control has changed. Nil sends the
    /// request exactly as before: a coordinator's own request, and the legacy owner reply.
    func reply(to requestID: String, answer: String, operationID: String, generation: Int? = nil,
               expecting expected: ServiceEndpoint.Selection) throws {
        _ = try request(ServiceRoutes.postRequestsQidReply(qid: requestID),
                        fields: RequestReply(answer: answer, generation: generation),
                        operationID: operationID, expecting: expected)
    }

    /// The reply request's JSON. `generation` is left out when nil, never sent as null.
    static func replyBody(answer: String, generation: Int?) throws -> Data {
        try JSONEncoder().encode(RequestReply(answer: answer, generation: generation))
    }
}
