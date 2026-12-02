import SwiftUI

// ATOMIC LEVEL: Values (the Network system plugin).
// What Network contributes to the main window, in one place: its mode with the eight places, the
// page that draws them, and the mode's key. The shell reaches all of it through the contribution
// registry (ShellContributions.swift, ShellPages.swift, CockpitShortcuts.swift).
//
// The rest of Network's contribution stays where it was:
//   the window's readouts and fixed time     MultiplayerLiveViews.swift
//   NetworkWindowSession                    NetworkWindowSession.swift, read through
//                                            `WindowSessions.networkSession` (SystemPluginList.swift)

struct NetworkSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.network"
    let id = NetworkSystemPlugin.pluginID
    let name = "Network"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        let network = state[id, as: ShellNetwork.self] ?? ShellNetwork(), health = network.health
        let places = [
            SystemPlugins.row(LiveShell.servers, "Servers", "server.rack", figure: health.total > 0 ? health.figure : nil),
            SystemPlugins.row("network.directory", "Directory", "magnifyingglass"),
            SystemPlugins.row(LiveShell.approvals, "Approvals", "checkmark.shield", count: network.waitingApprovals.count, hot: true),
            SystemPlugins.row("network.handoffs", "Hand-offs", "arrow.up.right", count: network.sent, noun: "sent"),
            SystemPlugins.row("network.threads", "Threads", "bubble.left.and.bubble.right"),
            SystemPlugins.row("network.audit", "Audit", "list.bullet.rectangle"),
            SystemPlugins.row("network.fanout", "Fan-out", "arrow.triangle.branch"),
            SystemPlugins.row("network.shared", "Shared", "square.and.arrow.up.on.square")
        ]
        let mode = CommanderMode(id: "network", title: "Network", symbol: "network", sections: [
            CommanderPlaceGroup(id: "network", title: "Network", placeIDs: places.map(\.id))
        ])
        return NavigationContribution(mode: mode, order: 200, places: places)
    }

    // MARK: Pages

    /// Every network place but People. Without a network page the places keep the placeholder.
    var pages: [PageContribution] {
        [PageContribution("\(id).pages", draws: { NetworkPlace.hasPage($0) && $0 != NetworkPlace.people }) { context in
            context.shell.sessions.networkSession?.page.map { $0(context.place, context.show) }
        }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(1, name)] }
}

extension ShellNetwork {
    /// Reads the tray's model. Every property read here is observed by the view that calls it.
    @MainActor init(projecting model: MultiplayerModel) {
        self.init()
        servers = model.servers.map { server in
            Server(id: server.id, displayName: server.displayName, isOnline: server.state == .online,
                   signedInHandle: server.signedIn && !server.handle.isEmpty ? server.handle.sanitizedForDisplay : nil)
        }
        // Every listed row, with the network's own word on the answered ones. The network holds an
        // answered row for a moment so its outcome can be read; the window filters nothing out.
        approvals = model.share.pendingApprovals
        access = model.share.pendingAccess
        for pending in approvals {
            if let answer = model.share.answer(for: pending.item, on: pending.server) { answers[LiveShell.id(pending)] = answer }
        }
        for pending in access {
            if let answer = model.share.answer(for: pending.item, on: pending.server) { answers[LiveShell.id(pending)] = answer }
        }
        // The same rule as the tray's friend groups: a server's requests show only while its
        // session is online and its certificate is the pinned one.
        friendRequests = model.servers.flatMap { server -> [FriendRequest] in
            guard server.state != .certChanged, let session = model.session(server.id), session.isOnline else { return [] }
            return (session.status?.incoming ?? []).map { FriendRequest(server: server.id, request: $0) }
        }
        workspaces = model.share.teams.allWorkspaces
        membershipRequests = model.requests.waitingCount
        for pending in approvals {
            resourceNames["\(pending.server)/\(pending.item.resource)"] = model.share.resourceName(pending.item.resource, on: pending.server)
        }
        for pending in access {
            resourceNames["\(pending.server)/\(pending.item.resource)"] = model.share.resourceName(pending.item.resource, on: pending.server)
        }
        // The same lists, server by server, that the Hand-offs page reads (NetworkPagesContent.init(model:state:)).
        sent = model.servers.reduce(into: NetworkSentTally()) { tally, server in
            tally.handoffs += model.share.handoffs[server.id]?.count ?? 0
            tally.reviews += model.share.live.reviews[server.id]?.count ?? 0
        }.total
        friendsOnline = model.tally.friendsOnline
        failure = model.failure
        isUnavailable = model.unavailable != nil
    }
}
