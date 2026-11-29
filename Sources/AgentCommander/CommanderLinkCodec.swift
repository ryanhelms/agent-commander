import Foundation

// ATOMIC LEVEL: Values (main-window links).
// The one codec between an `agentcommander://` address and the window-opening Command
// (`CommanderOpenRequest`). It is an Adapter beside `NeedsYouRequestLink`
// (design/PATTERN-DECISIONS.md, "Opening a window page"): the router stays the only receiver.
//
//   agentcommander://<mode>/<place>?server=<id>&<item key>=<id>[&<declared key>=<value>]
//   agentcommander://network/approvals?server=srv-studio&approval=ap-2
//   agentcommander://network/shared?server=srv-studio&resource=res-1&mark=gr-4
//   agentcommander://people/friends?server=srv-studio&person=mara
//   agentcommander://teams/knowledge?server=srv-studio&item=k-1&version=2
//
// A link only navigates. No destination declares a key for a credential, a token, a permission, a
// decision or an answer, so an address that carries one is rejected as an unknown key. The codec
// knows nothing of what the network lists: whether the target exists, and whether this person may
// see it, is the window's check when the request is shown.
//
// The `needs-you`, `run`, `project` and `join` addresses keep their own readers
// (`NeedsYouRequestLink`, `CommanderLink`, `MultiplayerInviteLink`). Their hosts are no mode here,
// so this codec reads none of them.
//
//   CommanderLinkCodec.Destination   one place a link can name, and the keys it declares
//   CommanderLinkCodec.destinations  the allowlist
//   request(from:)                   an address as a request, or nil for anything not exactly a link
//   url(for:)                        a request as its one canonical address
//   last(in:)                        the last link in a list Launch Services delivered

enum CommanderLinkCodec {
    static let scheme = "agentcommander"
    /// Every destination names its server: an item's ID is only unique on its server.
    static let serverKey = "server"

    /// One place a link can name.
    struct Destination: Sendable {
        /// The address's host: the window's mode.
        let mode: String
        /// The address's one path segment.
        let segment: String
        /// The place the request opens, by the navigation's own ID.
        let place: String
        /// The item's own ID key. Required, with `server`.
        let key: String
        /// Keys the place declares beside them. Each may be left out.
        var optional: [String] = []
        /// The item, from the decoded values. Nil when a declared value is not one the place has.
        let item: @Sendable (_ values: [String: String]) -> CommanderOpenRequest.Item?
        /// The values of an item of this destination, by key. Nil for any other item.
        let values: @Sendable (CommanderOpenRequest.Item) -> [String: String]?

        /// Every key the destination declares, in the order an address is written.
        var keys: [String] { [CommanderLinkCodec.serverKey, key] + optional }
    }

    /// The allowlist. A mode, place or key that is not here is no link.
    static let destinations: [Destination] = [
        Destination(mode: "network", segment: "approvals", place: NetworkPlace.approvals, key: "approval",
                    item: { $0["approval"].map { .approval($0) } },
                    values: { if case .approval(let id) = $0 { ["approval": id] } else { nil } }),
        Destination(mode: "network", segment: "handoffs", place: NetworkPlace.handoffs, key: "handoff",
                    item: { $0["handoff"].map { .handoff(request: $0) } },
                    values: { if case .handoff(let id) = $0 { ["handoff": id] } else { nil } }),
        Destination(mode: "network", segment: "threads", place: NetworkPlace.threads, key: "thread",
                    item: { $0["thread"].map { .thread(request: $0, title: "") } },
                    values: { if case .thread(let id, _) = $0 { ["thread": id] } else { nil } }),
        // A resource a friend offers, opened in Directory's detail.
        Destination(mode: "network", segment: "directory", place: NetworkPlace.directory, key: "resource",
                    item: { $0["resource"].map { .offer(resource: $0) } },
                    values: { if case .offer(let id) = $0 { ["resource": id] } else { nil } }),
        // One of your resources on Shared, with one of its grants marked when named. The grant's
        // ID is under `mark`, the row it marks: no key is named for an authority, and none asks
        // for a Revoke.
        Destination(mode: "network", segment: "shared", place: NetworkPlace.shared, key: "resource",
                    optional: ["mark"],
                    item: { values in values["resource"].map { .shared(resource: $0, grant: values["mark"]) } },
                    values: {
                        guard case .shared(let id, let grant) = $0 else { return nil }
                        var values = ["resource": id]
                        values["mark"] = grant
                        return values
                    }),
        Destination(mode: "network", segment: "fanout", place: NetworkPlace.fanout, key: "fanout",
                    item: { $0["fanout"].map { .fanout(request: $0) } },
                    values: { if case .fanout(let id) = $0 { ["fanout": id] } else { nil } }),
        // One resource's audit entries. The log of every resource has no item, so it has no link.
        Destination(mode: "network", segment: "audit", place: NetworkPlace.audit, key: "resource",
                    item: { $0["resource"].map { .audit(resource: $0) } },
                    values: { if case .audit(let id) = $0, !id.isEmpty { ["resource": id] } else { nil } }),
        Destination(mode: "teams", segment: "groups", place: TeamsPlace.groups, key: "group",
                    item: { $0["group"].map { .group($0) } },
                    values: { if case .group(let id) = $0 { ["group": id] } else { nil } }),
        Destination(mode: "teams", segment: "workspaces", place: TeamsPlace.workspaces, key: "workspace",
                    optional: ["band", "card"],
                    item: { values in
                        guard let id = values["workspace"] else { return nil }
                        var band: TeamsBand?
                        if let named = values["band"] {
                            guard let known = TeamsBand(rawValue: named) else { return nil }
                            band = known
                        }
                        return .workspace(id, band: band, card: values["card"])
                    },
                    values: {
                        guard case .workspace(let id, let band, let card) = $0 else { return nil }
                        var values = ["workspace": id]
                        values["band"] = band?.rawValue
                        values["card"] = card
                        return values
                    }),
        Destination(mode: "teams", segment: "hosts", place: TeamsPlace.hosts, key: "host",
                    item: { $0["host"].map { .host(resource: $0) } },
                    values: { if case .host(let id) = $0 { ["host": id] } else { nil } }),
        // A knowledge item, on one named version when `version` is given. A link without it is an
        // older item link and reads the latest, as it always has. No key asks for an install.
        Destination(mode: "teams", segment: "knowledge", place: TeamsPlace.knowledge, key: "item",
                    optional: ["version"],
                    item: { values in
                        guard let id = values["item"] else { return nil }
                        guard let named = values["version"] else { return .knowledge(id) }
                        guard let number = CommanderLinkCodec.version(named) else { return nil }
                        return .knowledge(id, version: number)
                    },
                    values: {
                        guard case .knowledge(let id, let version) = $0 else { return nil }
                        var values = ["item": id]
                        values["version"] = version.map(String.init)
                        return values
                    }),
        // A friend on People, by their handle on the server: the only ID a person has there.
        // People is its own mode in the navigation, so it is the address's host.
        Destination(mode: "people", segment: "friends", place: NetworkPlace.people, key: "person",
                    item: { $0["person"].map { .person(handle: $0) } },
                    values: { if case .person(let handle) = $0 { ["person": handle] } else { nil } })
    ]

    /// A knowledge version as a link writes it: a positive whole number in decimal, with no sign
    /// and no leading zero, so one version has one address. Nil for anything else.
    static func version(_ text: String) -> Int? {
        guard text.utf8.allSatisfy({ (48...57).contains($0) }), let value = Int(text), value > 0,
              String(value) == text else { return nil }
        return value
    }

    // MARK: Reading

    static func request(from url: URL) -> CommanderOpenRequest? { request(from: url.absoluteString) }

    /// The request an address names, or nil. The whole address is rejected for an unknown mode or
    /// place, an extra path segment, an unknown, repeated or undeclared key, a missing or empty
    /// required value, malformed percent-encoding, user info, a port or a fragment. Each value is
    /// decoded once.
    static func request(from address: String) -> CommanderOpenRequest? {
        guard let mark = address.range(of: "://"), address[..<mark.lowerBound].lowercased() == scheme else { return nil }
        let rest = address[mark.upperBound...]
        guard !rest.contains("#"), let question = rest.firstIndex(of: "?") else { return nil }
        let location = rest[..<question], query = rest[rest.index(after: question)...]
        // The host is a mode and the path is one place. User info and a port are part of neither.
        guard let slash = location.firstIndex(of: "/") else { return nil }
        let mode = location[..<slash].lowercased(), segment = String(location[location.index(after: slash)...])
        guard let destination = destinations.first(where: { $0.mode == mode && $0.segment == segment }) else { return nil }

        var values: [String: String] = [:]
        for pair in query.split(separator: "&", omittingEmptySubsequences: false) {
            let parts = pair.split(separator: "=", omittingEmptySubsequences: false)
            guard parts.count == 2, let key = destination.keys.first(where: { $0 == parts[0] }), values[key] == nil,
                  let value = decoded(parts[1]) else { return nil }
            values[key] = value
        }
        guard let server = values[serverKey], values[destination.key] != nil, let item = destination.item(values) else { return nil }
        return CommanderOpenRequest(place: destination.place, server: server, item: item, isLink: true)
    }

    /// One query value, decoded once. Nil when it is empty, when a "%" is not followed by two hex
    /// digits, when the bytes are not UTF-8, or when the text is not an ID as a link may carry it.
    private static func decoded(_ raw: Substring) -> String? {
        let bytes = Array(raw.utf8)
        for (index, byte) in bytes.enumerated() where byte == UInt8(ascii: "%") {
            guard index + 2 < bytes.count, isHex(bytes[index + 1]), isHex(bytes[index + 2]) else { return nil }
        }
        guard let value = String(raw).removingPercentEncoding, isID(value) else { return nil }
        return value
    }

    private static func isHex(_ byte: UInt8) -> Bool {
        (48...57).contains(byte) || (65...70).contains(byte) || (97...102).contains(byte)
    }

    /// The rule `NeedsYouRequestLink` holds an ID to: not empty, 1,024 bytes at most, no space at
    /// either end and no control character.
    static func isID(_ text: String) -> Bool { NeedsYouRequestLink(id: text) != nil }

    // MARK: Writing

    /// What a value keeps as it is. Everything else is percent-encoded, once.
    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    /// The one address of a request, or nil when it names no linkable item: no server, no item, an
    /// item with no destination here, or an ID a link may not carry.
    static func url(for request: CommanderOpenRequest) -> URL? {
        guard let server = request.server, let item = request.item else { return nil }
        for destination in destinations where destination.place == request.place {
            guard var values = destination.values(item) else { continue }
            values[serverKey] = server
            var pairs: [String] = []
            for key in destination.keys {
                guard let value = values[key] else { continue }
                guard isID(value), let encoded = value.addingPercentEncoding(withAllowedCharacters: unreserved) else { return nil }
                pairs.append("\(key)=\(encoded)")
            }
            return URL(string: "\(scheme)://\(destination.mode)/\(destination.segment)?\(pairs.joined(separator: "&"))")
        }
        return nil
    }

    // MARK: Launch Services

    /// The last link in the list, as its request. Launch Services may deliver several addresses at
    /// once; opening a page twice shows the second.
    static func last(in urls: [URL]) -> CommanderOpenRequest? {
        urls.compactMap { request(from: $0) }.last
    }
}
