/// Opens Network items in the window using the same actions as its pages and wall.
enum NetworkWindowRoutes {
    /// The wall's first hand-off for a friend's worker. It lists running hand-offs first, then the newest.
    static func remoteWorker(_ resource: String, on server: String, among workers: [MultiplayerRemoteWorker]) -> MultiplayerRemoteWorker? {
        workers.first { $0.server == server && $0.resource == resource }
    }

    /// Zooms the wall to the remote tile. The window keeps its current zoom if the tile is gone.
    @MainActor static func zoom(_ ui: CockpitPresentationState, toRemoteWorker resource: String, on server: String,
                                among workers: [MultiplayerRemoteWorker]) {
        guard let worker = remoteWorker(resource, on: server, among: workers) else { return }
        ui.zoomedWorkerID = nil
        ui.zoomedRemoteWorkerID = worker.id
    }

    /// The shared model lists what the window can open now. Thread, audit and reputation
    /// read on open, so they count as known on any saved server.
    @MainActor static func contains(_ item: CommanderOpenRequest.Item, on server: String, model: MultiplayerModel) -> Bool {
        guard model.server(server) != nil else { return false }
        let share = model.share, teams = share.teams
        switch item {
        case .approval(let id): return share.approvals[server]?.contains { $0.id == id } == true
        case .handoff(let request): return share.handoff(request, on: server) != nil
        case .fanout(let request): return share.live.fanouts[server]?.contains { $0.id == request } == true
        case .group(let id): return teams.group(id, on: server) != nil
        case .workspace(let id, _, _): return teams.workspace(id, on: server) != nil
        case .host(let resource):
            return teams.myHosts(on: server).contains { $0.id == resource } || teams.friendHosts(on: server).contains { $0.id == resource }
        case .knowledge(let id): return teams.item(id, on: server) != nil
        case .remoteWorker(let resource): return remoteWorker(resource, on: server, among: share.remoteWorkers) != nil
        case .review(let request): return share.live.review(request, on: server) != nil
        case .thread, .audit, .reputation, .server, .needsYou: return true
        }
    }

    @MainActor static func show(_ item: CommanderOpenRequest.Item, on server: String, in ui: CockpitPresentationState,
                                state: NetworkPagesLiveState, model: MultiplayerModel) {
        let network = LiveNetworkIntents(model: model, state: state, go: { ui.shellPlace = $0 })
        switch item {
        case .approval(let id): state.open(.share(server, .approval(id)))
        case .handoff(let request): network.openWork(.handoff, request: request, on: server)
        case .thread(let request, let title): network.openThread(request, title: title, on: server)
        case .audit(let resource): network.openAudit(resource, on: server)
        case .fanout(let request): network.openWork(.fanout, request: request, on: server)
        case .remoteWorker(let resource): zoom(ui, toRemoteWorker: resource, on: server, among: model.share.remoteWorkers)
        // The wall's review row opens the review on Hand-offs.
        case .review(let request): network.openWork(.review, request: request, on: server)
        default: break
        }
    }
}

extension CommanderOpenRequest {
    /// The tray pages that moved to the main window (design/MAIN-WINDOW-INCREMENT-6-PLAN.md), each
    /// as the request that opens its window page. Teams maps its own cases through composition.
    /// Nil for a page that has no window entry: a quick
    /// action or a composer (Consult, Share, Request access, Hand off, Request review, New workspace).
    init?(page: MultiplayerSharePage, server: String? = nil) {
        func request(_ place: String, _ item: Item? = nil) -> CommanderOpenRequest {
            CommanderOpenRequest(place: place, server: server, item: item)
        }
        switch page {
        case .directory: self = request(NetworkPlace.directory)
        // Access requests are answered on Approvals, beside the approvals.
        case .requests: self = request(NetworkPlace.approvals)
        case .approval(let id): self = request(NetworkPlace.approvals, .approval(id))
        case .handoffs: self = request(NetworkPlace.handoffs)
        case .handoffDetail(let id): self = request(NetworkPlace.handoffs, .handoff(request: id))
        case .thread(let id, let title): self = request(NetworkPlace.threads, .thread(request: id, title: title))
        case .audit(let resource): self = request(NetworkPlace.audit, .audit(resource: resource))
        case .fanout: self = request(NetworkPlace.fanout)
        case .compare(let id): self = request(NetworkPlace.fanout, .fanout(request: id))
        case .groups, .group, .workspaces, .workspace, .claim, .card, .queueAdd,
             .hosts, .hostRun, .knowledge, .knowledgeShare, .knowledgeItem, .reputation, .search, .policy:
            guard let teamsRequest = SystemPlugins.teamsTrayWindowRequest(for: page, on: server) else { return nil }
            self = teamsRequest
        // Live work is on the wall. Watch names a friend's worker, whose hand-off is a remote tile.
        // Control names a worker by its resource too; one that is no remote tile opens the wall.
        case .watch(let resource), .control(let resource): self = request(LiveShell.wall, .remoteWorker(resource: resource))
        case .review(let id): self = request(LiveShell.wall, .review(request: id))
        // Request review is a composer, as Hand off and Consult are.
        case .requestAccess, .grant, .consult, .handoff, .reviewRequest, .workspaceCreate:
            return nil
        }
    }
}
