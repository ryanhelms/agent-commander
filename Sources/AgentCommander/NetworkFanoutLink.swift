import AppKit

/// A fan-out link names one request on one relay. The Fan-out page resolves it against
/// the current viewer's sent list before it opens the comparison.
struct NetworkFanoutLink: Equatable, Sendable {
    private static let location = "network/fan-out"
    let target: NetworkFanoutTarget

    init?(target: NetworkFanoutTarget) {
        guard NeedsYouRequestLink(id: target.server) != nil, NeedsYouRequestLink(id: target.request) != nil else { return nil }
        self.target = target
    }

    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: ["server", "fanout"]),
              let server = values["server"], let fanout = values["fanout"] else { return nil }
        self.init(target: NetworkFanoutTarget(server: server, request: fanout))
    }

    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [("server", target.server), ("fanout", target.request)])
    }

    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.fanout, server: target.server,
                             item: .fanout(request: target.request), isLink: true)
    }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct NetworkLinkedFanout: Equatable {
    let target: NetworkFanoutTarget
    var viewer: MultiplayerLiveModel.FanoutViewer?
    var isSettled = false
}
