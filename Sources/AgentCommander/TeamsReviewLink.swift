import AppKit

/// A link to an existing Teams Group or Host review on one relay.
struct TeamsReviewLink: Equatable, Sendable {
    enum Subject: String, CaseIterable, Sendable {
        case group, host

        var place: String {
            switch self {
            case .group: TeamsPlace.groups
            case .host: TeamsPlace.hosts
            }
        }

        var location: String { "teams/" + rawValue + "s" }
    }

    let subject: Subject
    let server: String
    let id: String

    init?(subject: Subject, server: String, id: String) {
        guard NeedsYouRequestLink(id: server) != nil, !server.contains("/"), NeedsYouRequestLink(id: id) != nil else { return nil }
        self.subject = subject
        self.server = server
        self.id = id
    }

    init?(address: String) {
        for subject in Subject.allCases {
            if let values = CommanderLinkQuery.parse(address, location: subject.location, keys: ["server", subject.rawValue]),
               let server = values["server"], let id = values[subject.rawValue] {
                self.init(subject: subject, server: server, id: id)
                return
            }
        }
        return nil
    }

    init?(subject: Subject, key: String) {
        guard let parts = TeamsKey.split(key) else { return nil }
        self.init(subject: subject, server: parts.server, id: parts.id)
    }

    var key: String { TeamsKey.make(id, on: server) }

    var url: URL? {
        CommanderLinkQuery.url(location: subject.location, values: [("server", server), (subject.rawValue, id)])
    }

    var request: CommanderOpenRequest {
        let item: CommanderOpenRequest.Item = switch subject {
        case .group: .group(id)
        case .host: .host(resource: id)
        }
        return CommanderOpenRequest(place: subject.place, server: server, item: item, isLink: true)
    }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct TeamsLinkedReview: Equatable {
    let link: TeamsReviewLink
    let generation: Int
    var viewer: NetworkThreadViewer?
    var isSettled = false
}
