import Foundation

// ACP CHILD SESSIONS (DESIGN.md, "Pretty transcript"; spec sections G and H)
// A provider's own child session, as the service states it on an event's reference:
//
//   metadata.acp.child = {id: 64 lower-case hex, state?: running | completed | failed | stopped |
//                         needs_action | unknown | idle | unset | blocked}
//
//   kind subagent_update    announces a child or reports its state. An omitted state leaves the
//                           last one as it was; `unset` clears it.
//   kind child_permission   Commander's policy declined a child's request. Always `blocked`. It is
//                           its own line, by the event's cursor, and never changes the child's state.
//
//   Value          ChildActivityMark     what one event's reference says about one child
//   Feature layer  ACPChildJobs.jobs     the background jobs those events describe, in order
//
// The ID is the service's opaque fingerprint of the provider session and the child. Two events
// are about the same child only when their IDs are equal. It is never drawn, spoken or copied.
// Nothing of the child's own (its title, description, text or error) reaches this console.

struct ChildActivityMark: Equatable, Sendable {
    enum State: String, Equatable, Sendable {
        case running, completed, failed, stopped, idle, unknown, unset, blocked
        case needsAction = "needs_action"
    }

    static let updateKind = "subagent_update"
    static let permissionKind = "child_permission"

    /// The service's fingerprint of the child. Never drawn, spoken or copied.
    let id: String
    /// The state the event reports. Nil when it reports none: the child's state is unchanged.
    let state: State?
    /// The event is a declined child permission, not a state report.
    let isPermission: Bool
    /// The reference's source is exactly `live`: this console observed the event.
    let isLive: Bool
    /// The event's own cursor, when it states one. A declined permission is placed by it.
    let cursor: String?

    /// Nil unless the reference is a `subagent_update` or `child_permission` whose `child.id` is
    /// exactly 64 lower-case hexadecimal digits, and whose `child.state`, when present, is one the
    /// contract names. A `child_permission` must state `blocked`; a `subagent_update` must not.
    init?(kind: String, acp: [String: AGUIValue]) {
        guard kind == Self.updateKind || kind == Self.permissionKind,
              case .object(let child)? = acp["child"],
              let id = child["id"]?.stringValue, Self.isOpaqueID(id) else { return nil }
        let state: State?
        if let value = child["state"] {
            guard let word = value.stringValue, let known = State(rawValue: word) else { return nil }
            state = known
        } else {
            state = nil
        }
        let permission = kind == Self.permissionKind
        guard permission ? state == .blocked : state != .blocked else { return nil }
        self.id = id
        self.state = state
        isPermission = permission
        isLive = acp["source"]?.stringValue == ConversationChunks.liveSource
        cursor = acp["cursor"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
    }

    static func isOpaqueID(_ text: String) -> Bool {
        let digits = UInt8(ascii: "0")...UInt8(ascii: "9"), letters = UInt8(ascii: "a")...UInt8(ascii: "f")
        return text.utf8.count == 64 && text.utf8.allSatisfy { digits.contains($0) || letters.contains($0) }
    }
}

enum ACPChildJobs {
    /// The line a declined child permission reads (spec section H).
    static let declinedSentence = "A child session's request was declined by Commander policy"

    /// One job per child the events in `entries` name, where it was first named, then one per
    /// declined child permission, by its cursor. A child's state is the last one its updates
    /// stated: an update with no state leaves it, `unset` clears it. A declined permission never
    /// changes it. A child with no stated state is drawn with no claim about what it is doing.
    static func jobs(entries: [TranscriptEntry]) -> [BackgroundJob] {
        let lastPrompt = entries.lastIndex(where: \.isFromUser) ?? -1
        struct Child { var state: ChildActivityMark.State?; var isLive: Bool; var last: Int }
        var order: [String] = []
        var children: [String: Child] = [:]
        var declined: [BackgroundJob] = []
        var permissionsByCursor: [String: Int] = [:]
        for (position, entry) in entries.enumerated() {
            guard let mark = entry.origin?.child else { continue }
            if mark.isPermission {
                guard let cursor = mark.cursor else { continue }
                let recent = position > lastPrompt
                if let index = permissionsByCursor[cursor] {
                    declined[index].isSinceLastPrompt = declined[index].isSinceLastPrompt || recent
                } else {
                    var job = BackgroundJob(kind: .childPermission, recordID: cursor, state: ChildActivityMark.State.blocked.rawValue)
                    job.isSinceLastPrompt = recent
                    permissionsByCursor[cursor] = declined.count
                    declined.append(job)
                }
                continue
            }
            var child = children[mark.id] ?? Child(state: nil, isLive: false, last: position)
            if children[mark.id] == nil { order.append(mark.id) }
            child.last = position
            switch mark.state {
            case nil: break
            case .unset?: (child.state, child.isLive) = (nil, false)
            case let state?: (child.state, child.isLive) = (state, mark.isLive)
            }
            children[mark.id] = child
        }
        let reported: [BackgroundJob] = order.compactMap { id in
            guard let child = children[id] else { return nil }
            var job = BackgroundJob(kind: .acpChild, recordID: id, state: child.state?.rawValue ?? "")
            // Only a state this console observed live may draw a spinner.
            job.evidence = child.isLive ? .record : .description
            job.isSinceLastPrompt = child.last > lastPrompt
            return job
        }
        return reported + declined
    }
}
