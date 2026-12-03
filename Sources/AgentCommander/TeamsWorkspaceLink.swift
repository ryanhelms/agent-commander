import AppKit

/// Names a workspace on one relay, its optional band, and an optional Board card.
struct TeamsWorkspaceLink: Equatable, Sendable {
    private static let location = "teams/workspaces"
    let server: String
    let workspace: String
    let band: TeamsBand?
    let card: String?

    init?(server: String, workspace: String, band: TeamsBand? = nil, card: String? = nil) {
        guard NeedsYouRequestLink(id: server) != nil, !server.contains("/"),
              NeedsYouRequestLink(id: workspace) != nil,
              card.map({ NeedsYouRequestLink(id: $0) != nil }) ?? true,
              card == nil || band == nil || band == .board else { return nil }
        self.server = server
        self.workspace = workspace
        self.band = band
        self.card = card
    }

    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: ["server", "workspace", "band", "card"]),
              let server = values["server"], let workspace = values["workspace"] else { return nil }
        let band = values["band"].flatMap(TeamsBand.init(rawValue:))
        guard values["band"] == nil || band != nil else { return nil }
        self.init(server: server, workspace: workspace, band: band, card: values["card"])
    }

    var key: String { TeamsKey.make(workspace, on: server) }
    var place: String { TeamsPlace.linkedWorkspace(key) }

    var url: URL? {
        var values = [("server", server), ("workspace", workspace)]
        if let band { values.append(("band", band.rawValue)) }
        if let card { values.append(("card", card)) }
        return CommanderLinkQuery.url(location: Self.location, values: values)
    }

    var request: CommanderOpenRequest {
        let destinationBand: CommanderOpenRequest.WorkspaceBand? = switch band {
        case .board: .board
        case .combined: .combined
        case .integration: .integration
        case .claims: .claims
        case nil: nil
        }
        return CommanderOpenRequest(place: TeamsPlace.workspaceLink, server: server,
                                    item: .workspace(workspace, band: destinationBand, card: card), isLink: true, awaitsUnlistedPlace: true)
    }

    @MainActor func copy() {
        guard let url else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(url.absoluteString, forType: .string)
    }
}

struct TeamsLinkedWorkspace: Equatable {
    let link: TeamsWorkspaceLink
    let generation: Int
    var viewer: NetworkThreadViewer?
    var isSettled = false
    var hasOpened = false
}
