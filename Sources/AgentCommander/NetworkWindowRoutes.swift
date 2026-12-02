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

    @MainActor static func show(_ item: CommanderOpenRequest.Item, on server: String,
                                in ui: CockpitPresentationState, model: MultiplayerModel) {
        let network = LiveNetworkIntents(model: model, state: ui.networkPages, go: { ui.shellPlace = $0 })
        switch item {
        case .approval(let id): ui.networkPages.open(.share(server, .approval(id)))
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
