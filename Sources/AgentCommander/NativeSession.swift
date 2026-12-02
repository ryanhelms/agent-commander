/// A worker's provider session, as the service reports it. It is shown for provenance only:
/// requests address the worker by its ID and the service resolves the session itself.
struct NativeSession: Hashable, Sendable {
    let harnessInstance: String
    let sessionID: String
}

extension NativeSession: Decodable {
    private enum CodingKeys: String, CodingKey {
        case harnessInstance = "harness_instance", sessionID = "session_id"
    }

    /// An unreadable binding reads as unbound, so it cannot cost the worker its ordinary console.
    init(projection value: AGUIValue) {
        harnessInstance = value["harness_instance"]?.stringValue ?? ""
        sessionID = value["session_id"]?.stringValue ?? ""
    }

    /// Never throws: an unreadable binding reads as unbound, so it cannot cost the worker its
    /// ordinary console.
    init(from decoder: Decoder) throws {
        let fields = try? decoder.container(keyedBy: CodingKeys.self)
        harnessInstance = (try? fields?.decodeIfPresent(String.self, forKey: .harnessInstance)) ?? ""
        sessionID = (try? fields?.decodeIfPresent(String.self, forKey: .sessionID)) ?? ""
    }
}
