// Teams translates tray links and router items into its workspace places and page selection keys.
extension CommanderOpenRequest {
    static func teamsTrayRequest(for page: MultiplayerSharePage, on server: String?) -> Self? {
        func request(_ place: String, _ item: Item? = nil) -> Self {
            Self(place: place, server: server, item: item)
        }
        switch page {
        case .groups: return request(TeamsPlace.groups)
        case .group(let id): return request(TeamsPlace.groups, .group(id))
        case .workspaces: return request(TeamsPlace.workspaces)
        case .workspace(let id): return request(TeamsPlace.workspaces, .workspace(id))
        case .claim(let id): return request(TeamsPlace.workspaces, .workspace(id, band: .claims))
        case .card(let id, let card): return request(TeamsPlace.workspaces, .workspace(id, band: .board, card: card))
        case .queueAdd(let id): return request(TeamsPlace.workspaces, .workspace(id, band: .integration))
        case .hosts: return request(TeamsPlace.hosts)
        case .hostRun(let resource): return request(TeamsPlace.hosts, .host(resource: resource))
        case .knowledge, .knowledgeShare: return request(TeamsPlace.knowledge)
        case .knowledgeItem(let id): return request(TeamsPlace.knowledge, .knowledge(id))
        case .reputation(let resource): return request(TeamsPlace.directory, .reputation(resource: resource))
        case .search: return request(TeamsPlace.directory)
        // The tray keeps Policy and moderation for now; the mapping is here for when it links.
        case .policy: return request(TeamsPlace.admin, .server)
        default: return nil
        }
    }
}

private extension CommanderOpenRequest.WorkspaceBand {
    var teamsBand: TeamsBand {
        switch self {
        case .board: .board
        case .combined: .combined
        case .integration: .integration
        case .claims: .claims
        }
    }
}

extension CommanderOpenRequest.Item {
    func workspaceLandingPlace(on server: String) -> String? {
        guard case .workspace(let id, _, _) = self else { return nil }
        return TeamsPlace.workspace(id, on: server)
    }
}

extension TeamsPagesState {
    @MainActor func selectRouteItem(_ item: CommanderOpenRequest.Item, on server: String) {
        switch item {
        case .group(let id): selection.group = TeamsKey.make(id, on: server)
        case .workspace(let id, let band, let card):
            let key = TeamsKey.make(id, on: server)
            if let band { selection.band[key] = band.teamsBand }
            if let card { selection.card = TeamsKey.make(card, on: key) }
        case .host(let resource): selection.host = TeamsKey.make(resource, on: server)
        case .knowledge(let id): selection.knowledge = TeamsKey.make(id, on: server)
        case .reputation(let resource):
            selection.searchServer = server
            selection.hit = TeamsKey.make(resource, on: server)
        case .server: selection.adminServer = server
        default: break
        }
    }
}
