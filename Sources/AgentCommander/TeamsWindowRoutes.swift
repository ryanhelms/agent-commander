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
