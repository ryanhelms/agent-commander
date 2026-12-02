import SwiftUI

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
            },
            // The host menu acts on the shared model and opens the same panel as the tray.
            hosting: ShellHostingActions(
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
                }))
        return NetworkWindowSession(
            network: { ShellNetwork(projecting: model) }, actions: actions,
            page: { place, go in
                AnyView(LiveNetworkPage(place: place, model: model, state: pages, go: go,
                                        openPanel: actions.openNetworkPanel))
            },
            wall: { WallLiveWork(model: model, workers: workerIDs()) },
            wallActions: .live(model, pages: pages))
    }
}
