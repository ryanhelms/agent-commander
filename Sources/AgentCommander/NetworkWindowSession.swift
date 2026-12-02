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

    private let readNetwork: @MainActor () -> ShellNetwork
    private let readToolbarHost: @MainActor () -> NetworkToolbarHost?
    private let readWall: @MainActor () -> WallLiveWork
    let actions: ShellNetworkActions
    /// The page for a network place. `go` takes the window to another place. Nil leaves the placeholder.
    let page: Page?
    let wallActions: WallLiveWorkActions

    init(network: @escaping @MainActor () -> ShellNetwork, actions: ShellNetworkActions = ShellNetworkActions(),
         toolbarHost: @escaping @MainActor () -> NetworkToolbarHost? = { nil },
         page: Page? = nil, wall: @escaping @MainActor () -> WallLiveWork = { WallLiveWork() },
         wallActions: WallLiveWorkActions = WallLiveWorkActions()) {
        readNetwork = network
        readToolbarHost = toolbarHost
        readWall = wall
        self.actions = actions
        self.page = page
        self.wallActions = wallActions
    }

    var network: ShellNetwork { readNetwork() }
    /// The host menu is available only when this window's model has relay controls.
    var toolbarHost: NetworkToolbarHost? { readToolbarHost() }
    /// Remote workers, who holds control of a worker, and suggestions waiting. Empty leaves the
    /// wall as it is without a network.
    var wall: WallLiveWork { readWall() }
}

extension NetworkWindowSession {
    /// Creates the live window's session. The page and wall use the same Network state and actions.
    static func live(model: MultiplayerModel, pages: NetworkPagesLiveState,
                     workerIDs: @escaping @MainActor () -> [String],
                     showPanel: @escaping @MainActor () -> Void) -> NetworkWindowSession {
        let actions = ShellNetworkActions(
            answers: .live(model),
            openNetworkPanel: model.client == nil ? nil : showPanel,
            // The window opens the approval on its own page. The tray stays where it is.
            openLink: { link in
                if case .approval(let id, let server) = link { pages.open(.share(server, .approval(id))) }
            },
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
            network: { ShellNetwork(projecting: model) }, actions: actions,
            toolbarHost: {
                guard model.host.control != nil else { return nil }
                return NetworkToolbarHost(summary: model.host.summary, isSaved: model.hostedServer != nil,
                                          actions: hosting)
            },
            page: { place, go in
                AnyView(LiveNetworkPage(place: place, model: model, state: pages, go: go,
                                        openPanel: actions.openNetworkPanel))
            },
            wall: { WallLiveWork(model: model, workers: workerIDs()) },
            wallActions: .live(model, pages: pages))
    }
}
