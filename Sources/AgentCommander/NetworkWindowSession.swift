import SwiftUI

/// This Mac's relay as the Network window session presents it in the toolbar.
struct NetworkToolbarHost {
    let summary: MultiplayerHostSummary
    let isSaved: Bool
    let actions: ShellHostingActions
}

/// The network as one window reads it: its state as values, its intents, the page that draws its
/// places, and what it adds to the coordinator wall. The state is read from its source each time
/// it is asked for, so a view that asks follows the model behind it.
@MainActor final class NetworkWindowSession: WindowSession {
    typealias Page = @MainActor (_ place: String, _ go: @escaping (String) -> Void) -> AnyView

    private let model: MultiplayerModel?
    private let pages: NetworkPagesLiveState?
    private var isViewing = false
    private let readNetwork: @MainActor () -> ShellNetwork
    private let readInbox: @MainActor () -> NetworkInboxSnapshot
    private let readToolbarHost: @MainActor () -> NetworkToolbarHost?
    private let readWall: @MainActor () -> WallLiveWork
    let actions: ShellNetworkActions
    /// The page for a network place. `go` takes the window to another place. Nil leaves the placeholder.
    let page: Page?
    let wallActions: WallLiveWorkActions

    init(network: @escaping @MainActor () -> ShellNetwork,
         inbox: @escaping @MainActor () -> NetworkInboxSnapshot = { NetworkInboxSnapshot() },
         actions: ShellNetworkActions = ShellNetworkActions(),
         toolbarHost: @escaping @MainActor () -> NetworkToolbarHost? = { nil },
         page: Page? = nil, model: MultiplayerModel? = nil, pages: NetworkPagesLiveState? = nil,
         wall: @escaping @MainActor () -> WallLiveWork = { WallLiveWork() },
         wallActions: WallLiveWorkActions = WallLiveWorkActions()) {
        readNetwork = network
        readInbox = inbox
        readToolbarHost = toolbarHost
        readWall = wall
        self.actions = actions
        self.page = page
        self.model = model
        self.pages = pages
        self.wallActions = wallActions
    }

    /// Holds this window's one viewer on the shared Network model for as long as it is visible.
    func setVisible(_ visible: Bool) {
        guard let model, visible != isViewing else { return }
        isViewing = visible
        if visible { model.open() } else { model.close() }
    }

    /// Shares a repository or worker through the model already used by this window.
    static func shareAction(_ target: MultiplayerShareTarget, in session: NetworkWindowSession?) -> (() -> Void)? {
        MultiplayerShareLauncher.action(target, in: session?.model ?? .shared)
    }

    /// Resolves the inbox source even in a window without live Network data.
    static func openInboxSource(_ id: String, in session: NetworkWindowSession?) -> String? {
        guard let link = NetworkDeepLink(inboxID: id) else { return nil }
        if case .approval(let id, let server) = link {
            return openApproval(id, on: server, in: session)
        }
        return link.place
    }

    /// Opens the approval in the window's own page state and leaves the tray on its route.
    static func openApproval(_ id: String, on server: String, in session: NetworkWindowSession?) -> String {
        session?.pages?.open(.share(server, .approval(id)))
        return NetworkPlace.approvals
    }

    /// Opens Shared for a Teams resource after preparing the grant on its exact server.
    /// The session's page hosts the sheet, leaving the tray and other windows' selections alone.
    func shareTeamsResource(_ resource: String, on server: String) -> String? {
        guard let pages, actions.answers.prepareGrant(server, nil, resource, []) else { return nil }
        pages.selection.grant = server
        return NetworkPlace.shared
    }

    func containsWindowItem(_ item: CommanderOpenRequest.Item, on server: String) -> Bool {
        guard let model else { return false }
        return NetworkWindowRoutes.contains(item, on: server, model: model)
    }

    /// `awaited` is true for a link's item, which no catalog checked. It opens in this window's
    /// page state as a link, and the page looks for it. The tray's route is never moved.
    func openWindowItem(_ item: CommanderOpenRequest.Item, on server: String, in ui: CockpitPresentationState,
                        awaited: Bool = false) {
        guard let model, let pages else { return }
        NetworkWindowRoutes.show(item, on: server, in: ui, state: pages, model: model, awaited: awaited)
    }

    var network: ShellNetwork { readNetwork() }
    var inbox: NetworkInboxSnapshot { readInbox() }
    /// The host menu is available only when this window's model has relay controls.
    var toolbarHost: NetworkToolbarHost? { readToolbarHost() }
    /// Remote workers, who holds control of a worker, and suggestions waiting. Empty leaves the
    /// wall as it is without a network.
    var wall: WallLiveWork { readWall() }
}

extension NetworkWindowSession {
    /// Creates the live window's session. The page and wall use the same Network state and actions.
    static func live(model: MultiplayerModel, pages: NetworkPagesLiveState = NetworkPagesLiveState(),
                     workerIDs: @escaping @MainActor () -> [String],
                     showPanel: @escaping @MainActor () -> Void) -> NetworkWindowSession {
        let actions = ShellNetworkActions(
            answers: .live(model),
            openNetworkPanel: model.client == nil ? nil : showPanel,
            reviewAccess: { pending in
                // Fills the grant sheet from the request; Approvals then hosts it beside the request.
                guard model.share.prepareGrant(on: pending.server, handle: pending.item.requester,
                                               resourceID: pending.item.resource, actions: Set(pending.item.actions)) else { return false }
                pages.selection.grant = pending.server
                return true
            })
        // The host menu acts on the shared model and opens the same panel as the tray.
        let hosting = ShellHostingActions(
            start: { model.host.start() },
            stop: { model.host.stop() },
            addHosted: {
                model.addHostedServer()
                showPanel()
            },
            addServer: {
                model.startAddServer()
                showPanel()
            },
            openHosting: {
                model.go(.hosting)
                showPanel()
            })
        return NetworkWindowSession(
            network: { ShellNetwork(projecting: model) }, inbox: { NetworkInboxSnapshot(model: model) },
            actions: actions,
            toolbarHost: {
                guard model.host.control != nil else { return nil }
                return NetworkToolbarHost(summary: model.host.summary, isSaved: model.hostedServer != nil,
                                          actions: hosting)
            },
            page: { place, go in
                AnyView(LiveNetworkPage(place: place, model: model, state: pages, go: go,
                                        openPanel: actions.openNetworkPanel))
            },
            model: model, pages: pages,
            wall: { WallLiveWork(model: model, workers: workerIDs()) },
            wallActions: .live(model, pages: pages))
    }
}
