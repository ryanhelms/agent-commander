import AppKit
import Foundation

// ATOMIC LEVEL: Values (Teams, Knowledge: one item, and a version of it, named by a link).
// The Adapter between `agentcommander://teams/knowledge?server=<id>&item=<id>[&version=<n>]` and
// the window-opening Command (`CommanderOpenRequest`), beside `NetworkApprovalLink`
// (design/PATTERN-DECISIONS.md, "Opening a window page"). The router stays the only receiver.
//
// A link only navigates. It declares three keys, the server, the item and an optional version, so
// an address that carries anything else (an install, a destination, a token) is no link at all.
// Nothing here knows what a library lists: whether the item exists, whether this person may see
// it and whether it has the version named is the page's to say once the request is shown.
//
//   TeamsKnowledgeLink             the address, read exactly and written one way
//   TeamsLinkedKnowledge           the item a link named, while the window looks for it
//   TeamsUnlistedKnowledge         what the review says for an open item no library lists
//   TeamsSystemPlugin.open(urls:)  the Teams plugin's link handler

/// Identifies one knowledge item on one server, and optionally one version of it. It opens the
/// item where it is listed and carries no action or authority.
struct TeamsKnowledgeLink: Equatable, Sendable {
    private static let scheme = "agentcommander"
    private static let location = "teams/knowledge"
    private static let serverKey = "server"
    private static let itemKey = "item"
    private static let versionKey = "version"

    let server: String
    let item: String
    /// The version named. Nil names the latest.
    let version: Int?

    /// Nil when either ID is not one a link may carry (`NeedsYouRequestLink`'s rule: not empty,
    /// 1,024 bytes at most, no space at either end, no control character), or the version is not
    /// a positive whole number.
    init?(server: String, item: String, version: Int? = nil) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: item) != nil else { return nil }
        if let version, version < 1 { return nil }
        self.server = server
        self.item = item
        self.version = version
    }

    init?(url: URL) { self.init(address: url.absoluteString) }

    /// The link an address names, or nil. The whole address is rejected for another host or path,
    /// an extra path segment, user info, a port, a fragment, an unknown or repeated key, a missing
    /// or empty value, malformed percent-encoding, or a version that is not written as a positive
    /// whole number in plain decimal digits. Each value is decoded once.
    init?(address: String) {
        guard let mark = address.range(of: "://"), address[..<mark.lowerBound].lowercased() == Self.scheme else { return nil }
        let rest = address[mark.upperBound...]
        guard !rest.contains("#"), let question = rest.firstIndex(of: "?") else { return nil }
        // The host is the Teams mode and the path is the Knowledge place, with nothing beside them.
        guard let slash = rest[..<question].firstIndex(of: "/"),
              rest[..<slash].lowercased() + String(rest[slash..<question]) == Self.location else { return nil }
        var values: [String: String] = [:]
        for pair in rest[rest.index(after: question)...].split(separator: "&", omittingEmptySubsequences: false) {
            let parts = pair.split(separator: "=", omittingEmptySubsequences: false)
            guard parts.count == 2, let key = [Self.serverKey, Self.itemKey, Self.versionKey].first(where: { $0 == parts[0] }),
                  values[key] == nil, let value = Self.decoded(parts[1]) else { return nil }
            values[key] = value
        }
        guard let server = values[Self.serverKey], let item = values[Self.itemKey] else { return nil }
        var named: Int? = nil
        if let written = values[Self.versionKey] {
            // A version that can't be read is never dropped: that would open the latest in its place.
            guard let number = Self.number(written) else { return nil }
            named = number
        }
        self.init(server: server, item: item, version: named)
    }

    /// A positive decimal version with no sign, space or leading zero.
    static func number(_ written: String) -> Int? {
        guard written.utf8.allSatisfy({ (48...57).contains($0) }), let value = Int(written), value > 0,
              String(value) == written else { return nil }
        return value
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

    /// The one address of this link: the server, the item, then the version when one is named.
    var url: URL? {
        guard let server = server.addingPercentEncoding(withAllowedCharacters: Self.unreserved),
              let item = item.addingPercentEncoding(withAllowedCharacters: Self.unreserved) else { return nil }
        let suffix = version.map { "&\(Self.versionKey)=\($0)" } ?? ""
        return URL(string: "\(Self.scheme)://\(Self.location)?\(Self.serverKey)=\(server)&\(Self.itemKey)=\(item)\(suffix)")
    }

    /// The request the link opens: Knowledge, with that item in its review on the version named.
    /// It is marked as a link, so the item and the version are kept on a cold start and the page
    /// says when nothing lists them.
    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: TeamsPlace.knowledge, server: server, item: .knowledge(item, version: version), isLink: true)
    }

    /// The last knowledge link in the list. Launch Services may deliver several addresses at
    /// once; opening a page twice shows the second.
    static func last(in urls: [URL]) -> TeamsKnowledgeLink? {
        urls.compactMap { TeamsKnowledgeLink(url: $0) }.last
    }

    /// Writes the link to the pasteboard, as "Copy link" and "Copy Link to Knowledge Item" do.
    /// Nothing is written for a link with no address.
    @MainActor @discardableResult
    func copy() -> Bool {
        guard let address = url?.absoluteString else { return false }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(address, forType: .string)
        return true
    }
}

/// The item a link named, by its key (`server/item`), kept while it is still the open one. Until
/// `isSettled`, the libraries that would list it have not had time to arrive.
struct TeamsLinkedKnowledge: Equatable, Sendable {
    var key: String
    var isSettled = false
}

/// What the Knowledge review says for an open item that no library lists.
struct TeamsUnlistedKnowledge: Equatable {
    enum Phase: Equatable {
        /// A link named it and the libraries have not had time to arrive.
        case looking
        /// A link named it and nothing lists it.
        case notFound
        /// It was opened from the library and has since left it.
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

    /// The state word beside the title. Nil for an item that left the library while open.
    var stateText: String? {
        switch phase {
        case .looking: "Looking"
        case .notFound: "Not found"
        case .gone: nil
        }
    }

    /// What is said for the item the selection names.
    ///   key          the open item, as `server/item`
    ///   version      the version named, when one is
    ///   linked       the item a link named, when the open item is that link's
    ///   serverName   the saved server's own name; nil when no saved server has the ID
    /// A linked item reads the same whether it is gone, never existed or isn't shared with this
    /// person, and whatever version was named: nothing but the link's own IDs and the person's
    /// own server name is shown. No action is offered in any phase.
    static func make(key: String, version: Int?, linked: TeamsLinkedKnowledge?, serverName: String?) -> TeamsUnlistedKnowledge {
        guard let linked, linked.key == key else {
            return TeamsUnlistedKnowledge(phase: .gone, text: "This item is no longer shared with you.")
        }
        let parts = TeamsKey.split(key)
        var facts = [(label: "Item", value: parts?.id ?? key)]
        if let version { facts.append((label: "Version", value: "\(version)")) }
        facts.append((label: "Server", value: parts?.server ?? ""))
        guard let serverName else {
            return TeamsUnlistedKnowledge(
                phase: linked.isSettled ? .notFound : .looking,
                text: "None of your servers is the one this link names. Add the server under Servers, then open the link again.",
                facts: facts)
        }
        guard linked.isSettled else {
            let what = version.map { "version \($0) of this item" } ?? "this item"
            return TeamsUnlistedKnowledge(phase: .looking, text: "Looking for \(what) in the library on \(serverName)…", facts: facts)
        }
        return TeamsUnlistedKnowledge(
            phase: .notFound,
            text: "\(serverName) lists no item with this ID for you. It may have been removed, it may not be shared with you, or the server may be offline.",
            facts: facts)
    }
}

extension TeamsSystemPlugin {
    /// `agentcommander://teams/knowledge?server=<id>&item=<id>[&version=<n>]`: the main window
    /// opens Knowledge with that item in its review. It only navigates, through the window router,
    /// so a link that arrives at a cold launch waits for the cockpit. Nothing is installed, shared
    /// or copied, and any other address is left alone.
    @MainActor func open(urls: [URL]) {
        guard let link = TeamsKnowledgeLink.last(in: urls) else { return }
        CommanderWindowRouter.shared.open(link.request)
    }
}
