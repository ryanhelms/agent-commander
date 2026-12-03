import AppKit
import Foundation

// ATOMIC LEVEL: Values (Network, Hand-offs: one hand-off named by a link).
// The Adapter between `agentcommander://network/handoffs?server=<id>&handoff=<id>` and the
// window-opening Command (`CommanderOpenRequest`), beside `NetworkApprovalLink`
// (design/PATTERN-DECISIONS.md, "Opening a window page"). The router stays the only receiver.
//
// A link only navigates. It declares two keys, the server and the hand-off, so an address that
// carries anything else (an artifact, a checkout, a token) is no link at all. Nothing here knows
// what the network lists: whether the hand-off exists, and whether this person sent it, is the
// page's to say once the request is shown. Nothing is checked, read, applied or sent.
//
//   NetworkHandoffLink        the address, read exactly and written one way
//   NetworkLinkedHandoff      the hand-off a link named, while the window looks for it
//   NetworkUnlistedHandoff    what the review says for an open hand-off no list holds
//   WindowFocus.handoffRows   the Hand-offs rows' leaves in the window's keyboard focus

/// Identifies one hand-off on one server. It opens the hand-off where it is listed and carries no
/// action or authority.
struct NetworkHandoffLink: Equatable, Sendable {
    private static let location = "network/handoffs"
    private static let serverKey = "server"
    private static let handoffKey = "handoff"

    let server: String
    let handoff: String

    /// Nil when either ID is not one a link may carry (`NeedsYouRequestLink`'s rule: not empty,
    /// 1,024 bytes at most, no space at either end, no control character).
    init?(server: String, handoff: String) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: handoff) != nil else { return nil }
        self.server = server
        self.handoff = handoff
    }

    init?(url: URL) { self.init(address: url.absoluteString) }

    /// The link an address names, or nil. The whole address is rejected for another host or path,
    /// an extra path segment, user info, a port, a fragment, an unknown or repeated key, a missing
    /// or empty value, or malformed percent-encoding. Each value is decoded once.
    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: [Self.serverKey, Self.handoffKey]),
              let server = values[Self.serverKey], let handoff = values[Self.handoffKey] else { return nil }
        self.init(server: server, handoff: handoff)
    }

    /// The canonical address with the server before the handoff.
    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [(Self.serverKey, server), (Self.handoffKey, handoff)])
    }

    /// The request the link opens: Hand-offs, with that hand-off in its review. It is marked as a
    /// link, so the hand-off is kept on a cold start and the page says when nothing lists it.
    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.handoffs, server: server, item: .handoff(request: handoff), isLink: true)
    }

    /// Writes the link to the pasteboard, as "Copy link" and "Copy Link to Hand-off" do. Nothing
    /// is written for IDs a link may not carry.
    @MainActor @discardableResult
    static func copy(handoff: String, on server: String) -> Bool {
        guard let address = NetworkHandoffLink(server: server, handoff: handoff)?.url?.absoluteString else { return false }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(address, forType: .string)
        return true
    }
}

/// The hand-off a link named, kept while the window's route still names it. Until `isSettled`,
/// the lists that would hold it have not had time to arrive.
struct NetworkLinkedHandoff: Equatable, Sendable {
    var server: String
    var handoff: String
    var isSettled = false

    func names(_ handoff: String, on server: String) -> Bool { self.handoff == handoff && self.server == server }
}

/// What the Hand-offs review says for an open hand-off that no list holds.
struct NetworkUnlistedHandoff: Equatable {
    enum Phase: Equatable {
        /// A link named it and the lists have not had time to arrive.
        case looking
        /// A link named it and nothing lists it.
        case notFound
        /// It was opened from the list and has since left it.
        case gone
    }

    var phase: Phase
    var text: String
    /// The link's own IDs, shown as data while nothing else can be said. Empty off a link.
    var facts: [(label: String, value: String)] = []

    static func == (a: Self, b: Self) -> Bool {
        a.phase == b.phase && a.text == b.text
            && a.facts.map(\.label) == b.facts.map(\.label) && a.facts.map(\.value) == b.facts.map(\.value)
    }

    /// The state word beside the title. Nil for a hand-off that left the list while open.
    var stateText: String? {
        switch phase {
        case .looking: "Looking"
        case .notFound: "Not found"
        case .gone: nil
        }
    }

    /// What is said for the hand-off the route names.
    ///   linked       the hand-off a link named, when the route is that link's
    ///   serverName   the saved server's own name; nil when no saved server has the ID
    ///   hasRead      the network has been read once, or can't be read at all
    /// A linked hand-off reads the same whether it is gone, never existed or is someone else's:
    /// nothing but the link's own IDs and the person's own server name is shown. No action is
    /// offered in any phase.
    static func make(handoff: String, server: String, linked: NetworkLinkedHandoff?, serverName: String?,
                     hasRead: Bool) -> NetworkUnlistedHandoff {
        guard let linked, linked.names(handoff, on: server) else {
            return NetworkUnlistedHandoff(phase: .gone, text: "Commander can’t find this request any more.")
        }
        let facts = [(label: "Hand-off", value: handoff), (label: "Server", value: server)]
        guard linked.isSettled, hasRead else {
            let place = serverName.map { " on \($0)" } ?? ""
            return NetworkUnlistedHandoff(phase: .looking, text: "Looking for this hand-off\(place)…", facts: facts)
        }
        guard let serverName else {
            return NetworkUnlistedHandoff(
                phase: .notFound,
                text: "None of your servers is the one this link names. Add the server under Servers, then open the link again.",
                facts: facts)
        }
        return NetworkUnlistedHandoff(
            phase: .notFound,
            text: "\(serverName) lists no hand-off with this ID for you. It may have been removed, it may not be one you sent, or the server may be offline.",
            facts: facts)
    }
}

extension WindowFocus {
    /// Network › Hand-offs' keyboard leaves in the window that draws the page
    /// (ShellWindowFocus.swift): a sent request's row, by `server/request`.
    var handoffRows: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "handoff-row") }
}
