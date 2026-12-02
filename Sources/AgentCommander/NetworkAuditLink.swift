import AppKit

/// A read-only link to one resource's Audit log on the named relay.
struct NetworkAuditLink: Equatable, Sendable {
    private static let location = "network/audit"
    let server: String
    let resource: String

    init?(server: String, resource: String) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: resource) != nil else { return nil }
        self.server = server
        self.resource = resource
    }

    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: ["server", "resource"]),
              let server = values["server"], let resource = values["resource"] else { return nil }
        self.init(server: server, resource: resource)
    }

    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [("server", server), ("resource", resource)])
    }

    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.audit, server: server, item: .audit(resource: resource), isLink: true)
    }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct NetworkLinkedAudit: Equatable {
    let link: NetworkAuditLink
    var viewer: NetworkThreadViewer?
    var isSettled = false
}
