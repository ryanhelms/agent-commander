import AppKit

/// A thread link names one request on one relay. The Threads page resolves it against
/// the current viewer's list before it reads the thread or offers the comment composer.
struct NetworkThreadLink: Equatable, Sendable {
    private static let location = "network/threads"
    let target: NetworkThreadTarget

    init?(target: NetworkThreadTarget) {
        guard NeedsYouRequestLink(id: target.server) != nil, NeedsYouRequestLink(id: target.request) != nil else { return nil }
        self.target = target
    }

    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: ["server", "thread"]),
              let server = values["server"], let thread = values["thread"] else { return nil }
        self.init(target: NetworkThreadTarget(server: server, request: thread))
    }

    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [("server", target.server), ("thread", target.request)])
    }

    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.threads, server: target.server,
                             item: .thread(request: target.request, title: ""), isLink: true)
    }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct NetworkLinkedThread: Equatable {
    let target: NetworkThreadTarget
    var viewer: NetworkThreadViewer?
    var isSettled = false
}
