import AppKit
import Foundation

// ATOMIC LEVEL: Values (Network, Approvals: one approval named by a link).
// The Adapter between `agentcommander://network/approvals?server=<id>&approval=<id>` and the
// window-opening Command (`CommanderOpenRequest`), beside `NeedsYouRequestLink`
// (design/PATTERN-DECISIONS.md, "Opening a window page"). The router stays the only receiver.
//
// A link only navigates. It declares two keys, the server and the approval, so an address that
// carries anything else (an answer, a decision, a token) is no link at all. Nothing here knows
// what the network lists: whether the approval exists, and whether this person may see it, is the
// page's to say once the request is shown.
//
//   NetworkApprovalLink              the address, read exactly and written one way
//   NetworkLinkedApproval            the approval a link named, while the window looks for it
//   NetworkUnlistedApproval          what the aside says for an open approval no list holds
//   NetworkSystemPlugin.open(urls:)  the Network plugin's link handler

/// Identifies one approval on one server. It opens the approval where it is listed and carries no
/// action or authority.
struct NetworkApprovalLink: Equatable, Sendable {
    private static let scheme = "agentcommander"
    private static let location = "network/approvals"
    private static let serverKey = "server"
    private static let approvalKey = "approval"

    let server: String
    let approval: String

    /// Nil when either ID is not one a link may carry (`NeedsYouRequestLink`'s rule: not empty,
    /// 1,024 bytes at most, no space at either end, no control character).
    init?(server: String, approval: String) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: approval) != nil else { return nil }
        self.server = server
        self.approval = approval
    }

    init?(url: URL) { self.init(address: url.absoluteString) }

    /// The link an address names, or nil. The whole address is rejected for another host or path,
    /// an extra path segment, user info, a port, a fragment, an unknown or repeated key, a missing
    /// or empty value, or malformed percent-encoding. Each value is decoded once.
    init?(address: String) {
        guard let mark = address.range(of: "://"), address[..<mark.lowerBound].lowercased() == Self.scheme else { return nil }
        let rest = address[mark.upperBound...]
        guard !rest.contains("#"), let question = rest.firstIndex(of: "?") else { return nil }
        // The host is the Network mode and the path is the Approvals place, with nothing beside them.
        guard let slash = rest[..<question].firstIndex(of: "/"),
              rest[..<slash].lowercased() + String(rest[slash..<question]) == Self.location else { return nil }
        var values: [String: String] = [:]
        for pair in rest[rest.index(after: question)...].split(separator: "&", omittingEmptySubsequences: false) {
            let parts = pair.split(separator: "=", omittingEmptySubsequences: false)
            guard parts.count == 2, let key = [Self.serverKey, Self.approvalKey].first(where: { $0 == parts[0] }),
                  values[key] == nil, let value = Self.decoded(parts[1]) else { return nil }
            values[key] = value
        }
        guard let server = values[Self.serverKey], let approval = values[Self.approvalKey] else { return nil }
        self.init(server: server, approval: approval)
    }

    /// One query value, decoded once. Nil when a "%" is not followed by two hex digits or the
    /// bytes are not UTF-8.
    private static func decoded(_ raw: Substring) -> String? {
        let bytes = Array(raw.utf8)
        for (index, byte) in bytes.enumerated() where byte == UInt8(ascii: "%") {
            guard index + 2 < bytes.count, isHex(bytes[index + 1]), isHex(bytes[index + 2]) else { return nil }
        }
        return String(raw).removingPercentEncoding
    }

    private static func isHex(_ byte: UInt8) -> Bool {
        (48...57).contains(byte) || (65...70).contains(byte) || (97...102).contains(byte)
    }

    /// What a value keeps as it is. Everything else is percent-encoded, once.
    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    /// The one address of this link: the server first, then the approval.
    var url: URL? {
        guard let server = server.addingPercentEncoding(withAllowedCharacters: Self.unreserved),
              let approval = approval.addingPercentEncoding(withAllowedCharacters: Self.unreserved) else { return nil }
        return URL(string: "\(Self.scheme)://\(Self.location)?\(Self.serverKey)=\(server)&\(Self.approvalKey)=\(approval)")
    }

    /// The request the link opens: Approvals, with that approval in its aside. It is marked as a
    /// link, so the approval is kept on a cold start and the page says when nothing lists it.
    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.approvals, server: server, item: .approval(approval), isLink: true)
    }

    /// The last approval link in the list. Launch Services may deliver several addresses at once;
    /// opening a page twice shows the second.
    static func last(in urls: [URL]) -> NetworkApprovalLink? {
        urls.compactMap { NetworkApprovalLink(url: $0) }.last
    }

    /// Writes the link to the pasteboard, as "Copy Link to Approval" does. Nothing is written for
    /// IDs a link may not carry.
    @MainActor @discardableResult
    static func copy(approval: String, on server: String) -> Bool {
        guard let address = NetworkApprovalLink(server: server, approval: approval)?.url?.absoluteString else { return false }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(address, forType: .string)
        return true
    }
}

/// The approval a link named, kept while the window's route still names it. Until `isSettled`,
/// the lists that would hold it have not had time to arrive.
struct NetworkLinkedApproval: Equatable, Sendable {
    var server: String
    var approval: String
    var isSettled = false

    func names(_ approval: String, on server: String) -> Bool { self.approval == approval && self.server == server }
}

/// What the Approvals aside says for an open approval that no list holds.
struct NetworkUnlistedApproval: Equatable {
    enum Phase: Equatable {
        /// A link named it and the lists have not had time to arrive.
        case looking
        /// A link named it and nothing lists it.
        case notFound
        /// It was opened from a list and has since left it.
        case gone
    }

    var phase: Phase
    var title: String
    var text: String
    /// The link's own IDs, shown as data while nothing else can be said. Empty off a link.
    var facts: [(label: String, value: String)] = []

    static func == (a: Self, b: Self) -> Bool {
        a.phase == b.phase && a.title == b.title && a.text == b.text
            && a.facts.map(\.label) == b.facts.map(\.label) && a.facts.map(\.value) == b.facts.map(\.value)
    }

    /// The state word beside the title. Nil for an approval that left its list while open.
    var stateText: String? {
        switch phase {
        case .looking: "Looking"
        case .notFound: "Not found"
        case .gone: nil
        }
    }

    /// What is said for the approval the route names.
    ///   linked       the approval a link named, when the route is that link's
    ///   serverName   the saved server's own name; nil when no saved server has the ID
    ///   hasRead      the network has been read once, or can't be read at all
    /// A linked approval reads the same whether it is gone, never existed or is someone else's:
    /// nothing but the link's own IDs and the person's own server name is shown.
    static func make(approval: String, server: String, linked: NetworkLinkedApproval?, serverName: String?,
                     hasRead: Bool) -> NetworkUnlistedApproval {
        guard let linked, linked.names(approval, on: server) else {
            return NetworkUnlistedApproval(phase: .gone, title: "Request", text: "This request was answered or expired.")
        }
        let facts = [(label: "Approval", value: approval), (label: "Server", value: server)]
        guard linked.isSettled, hasRead else {
            let place = serverName.map { " on \($0)" } ?? ""
            return NetworkUnlistedApproval(phase: .looking, title: "Approval", text: "Looking for this approval\(place)…", facts: facts)
        }
        guard let serverName else {
            return NetworkUnlistedApproval(
                phase: .notFound, title: "Approval",
                text: "None of your servers is the one this link names. Add the server under Servers, then open the link again.",
                facts: facts)
        }
        return NetworkUnlistedApproval(
            phase: .notFound, title: "Approval",
            text: "\(serverName) lists no approval with this ID for you. It may have been answered or expired, it may not be yours to answer, or the server may be offline.",
            facts: facts)
    }
}

extension NetworkSystemPlugin {
    /// `agentcommander://network/approvals?server=<id>&approval=<id>`: the main window opens
    /// Approvals with that approval in its aside. It only navigates, through the window router, so
    /// a link that arrives at a cold launch waits for the cockpit. Nothing is answered, and any
    /// other address is left alone.
    @MainActor func open(urls: [URL]) {
        guard let link = NetworkApprovalLink.last(in: urls) else { return }
        CommanderWindowRouter.shared.open(link.request)
    }
}
