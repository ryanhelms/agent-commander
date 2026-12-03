import AppKit

/// Opens one grant already listed for the viewer on the named relay.
struct NetworkGrantLink: Equatable, Sendable {
    private static let location = "network/shared"
    let server: String
    let grant: String

    init?(server: String, grant: String) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: grant) != nil else { return nil }
        self.server = server
        self.grant = grant
    }

    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: ["server", "grant"]),
              let server = values["server"], let grant = values["grant"] else { return nil }
        self.init(server: server, grant: grant)
    }

    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [("server", server), ("grant", grant)])
    }

    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.shared, server: server, item: .grant(grant), isLink: true)
    }

    var reviewID: String { "grant/" + server + "/" + grant }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct NetworkLinkedGrant: Equatable {
    let link: NetworkGrantLink
    var isSettled = false
}
