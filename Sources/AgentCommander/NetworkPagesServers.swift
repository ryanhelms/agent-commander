import SwiftUI

// ATOMIC LEVEL: Organisms and the page (Network, Servers).
// Every saved server as a table, and the open server beside it: the certificate review while it is
// blocked, otherwise its key, its settings and who you are on it. The review, the settings and the
// identity band are the tray's organisms, used as they are.
//
//   NetworkServerTable       the servers (organism)
//   NetworkServerInspector   the open server (organism)
//   NetworkServersPage       both, under the page header (page)

struct NetworkServerTable: View {
    @Environment(\.theme) private var theme
    let servers: [NetworkPagesContent.Server]
    let openID: String?
    let now: Date
    let isBusy: Bool
    let open: (String) -> Void
    let signIn: (String) -> Void

    private static let name = ShellColumn(title: "server")
    private static let state = ShellColumn(title: "state", width: 152)
    private static let key = ShellColumn(title: "key", width: 120)
    private static let friends = ShellColumn(title: "friends", width: 52, alignment: .trailing)
    private static let requests = ShellColumn(title: "requests", width: 60, alignment: .trailing)
    private static let verbs: CGFloat = 64

    var body: some View {
        ShellTable(columns: [Self.name, Self.state, Self.key, Self.friends, Self.requests], trailing: Self.verbs,
                   items: servers, empty: "No server yet.") { server in
            let summary = server.summary
            ShellTableRow(isSelected: server.id == openID, spoken: spoken(summary),
                          hint: "Shows its certificate and settings", select: { open(server.id) }, trailing: Self.verbs,
                          opener: (NetworkServersPage.serverAsideKey, "network-server-\(server.id)")) {
                HStack(spacing: Space.s) {
                    MultiplayerSwatch(color: MultiplayerTheme.swatch(for: server.id))
                    ShellCellText(title: summary.displayName,
                                  detail: summary.signedIn && !summary.handle.isEmpty
                                    ? "\(summary.host), as \(summary.handle.multiplayerDisplay)" : summary.host)
                    if summary.favorite {
                        Image(systemName: "star.fill").font(.system(size: 9)).foregroundStyle(.theme(\.color.attention))
                            .accessibilityHidden(true)
                    }
                }
                .shellCell(Self.name)
                MultiplayerStateLabel(lamp: summary.state.lamp, text: summary.stateTitle(now: now), tone: summary.state.tone)
                    .lineLimit(1)
                    .shellCell(Self.state)
                keyCell(summary).shellCell(Self.key)
                ShellCellFigure(text: server.isOnline ? "\(summary.friendsOnline)" : "–").shellCell(Self.friends)
                ShellCellFigure(text: server.isOnline ? "\(summary.incoming)" : "–", tone: summary.incoming > 0 ? .attention : .neutral)
                    .shellCell(Self.requests)
            } verbs: {
                if summary.state == .signedOut {
                    MultiplayerVerbStrip(verbs: [
                        MultiplayerRowVerb(id: "sign-in", title: "Sign in", isPrimary: true, isEnabled: !isBusy,
                                           hint: "Sign in to \(summary.displayName)", action: { signIn(server.id) })
                    ])
                }
            }
            .padding(.vertical, Space.xs)
            // The row has no line of its own for it: what to do while it waits for Keychain is its help.
            .help(summary.state == .keychainPending ? MultiplayerModel.problemLine(summary) ?? "" : "")
        }
    }

    /// Whether the key is pinned, and the short hash.
    private func keyCell(_ server: MultiplayerServerSummary) -> some View {
        let changed = server.state == .certChanged
        return HStack(spacing: Space.xs + 2) {
            Image(systemName: changed ? "exclamationmark.triangle.fill" : server.pin.isEmpty ? "checkmark.shield" : "pin.fill")
                .font(.system(size: 9, weight: .semibold))
                .foregroundStyle(.theme(changed ? \.color.failure : \.color.working))
            Text(changed ? "changed" : server.pin.isEmpty ? "system trust" : MultiplayerHashChip.short(server.pin))
                .themeType(theme.type.fingerprint).lineLimit(1)
                .foregroundStyle(.theme(changed ? \.color.failure : \.color.secondary))
        }
    }

    private func spoken(_ server: MultiplayerServerSummary) -> String {
        var parts = [server.displayName, server.stateTitle(now: now)]
        if server.signedIn, !server.handle.isEmpty { parts.append("signed in as \(server.handle.multiplayerDisplay)") }
        // The state already says a changed certificate; it is said once.
        if server.incoming > 0 { parts.append(MultiplayerPlural.count(server.incoming, "friend request")) }
        // The same sentence the tray shows under the row and the inspector shows under its header.
        if server.state == .keychainPending, let line = MultiplayerModel.problemLine(server) { parts.append(line) }
        return parts.joined(separator: ", ")
    }
}

/// The open server. Blocked: the tray's certificate review, with Remove, Trust and Keep blocked.
/// Otherwise its key as a hash chip, the tray's settings, and who you are on it.
struct NetworkServerInspector: View {
    @Environment(\.theme) private var theme
    let server: NetworkPagesContent.Server
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        let summary = server.summary
        let header = (summary.state.lamp, summary.stateTitle(now: state.now), summary.state.tone)
        if summary.state == .certChanged {
            NetworkInspector(title: summary.displayName, serverID: server.id, serverName: summary.host, state: header,
                             close: actions.close) {
                MultiplayerCertificateReview(server: summary, presented: state.probe,
                                             confirmingTrust: state.confirmingTrust == server.id,
                                             confirmingRemoval: state.confirmingRemoval == server.id,
                                             isBusy: state.isBusy,
                                             onCheck: { actions.checkCertificate(summary) },
                                             onCancelTrust: actions.cancelTrust, onConfirmTrust: actions.confirmTrust,
                                             onCancelRemove: actions.cancelRemove, onConfirmRemove: actions.confirmRemove)
            } footer: {
                Button("Remove…") { actions.askRemove(summary) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .danger))
                    .disabled(state.isBusy)
                    .accessibilityLabel("Remove server")
                Button("Trust new certificate…") { actions.askTrust(summary) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .disabled(!state.canTrust || state.confirmingTrust == server.id)
                Button("Keep blocked", action: actions.close)
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
            }
        } else {
            NetworkInspector(title: summary.displayName, serverID: server.id, serverName: summary.host, state: header,
                             note: summary.signedIn && !summary.handle.isEmpty ? "Signed in as \(summary.handle.multiplayerDisplay)" : nil,
                             close: actions.close) {
                // Only for a server with no session (waiting for Keychain, or refused by macOS):
                // the tray's line under the row, above the switch that is the way out of it.
                if summary.hasNoSession, let problem = MultiplayerModel.problemLine(summary) {
                    MultiplayerBand {
                        Text(problem)
                            .font(MultiplayerTheme.sub)
                            .foregroundStyle(summary.state == .error ? MultiplayerTheme.failure : MultiplayerTheme.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .textSelection(.enabled)
                    }
                    .accessibilityIdentifier("network-server-problem")
                }
                if !summary.pin.isEmpty {
                    MultiplayerBand {
                        MultiplayerHashChip(label: "Server key", hash: summary.pin, trust: .pinned)
                    }
                }
                MultiplayerServerSettings(server: summary, nickname: pages.drafts.nickname, canRename: state.canRename,
                                          isBusy: state.isBusy, confirmingRemoval: state.confirmingRemoval == server.id,
                                          onRename: actions.rename,
                                          onAutoConnect: { actions.setAutoConnect(summary, $0) },
                                          onFavorite: { actions.toggleFavorite(summary) },
                                          onAskRemove: { actions.askRemove(summary) },
                                          onCancelRemove: actions.cancelRemove, onConfirmRemove: actions.confirmRemove)
                if server.isOnline, !server.handle.isEmpty {
                    MultiplayerIdentityBand(handle: server.handle, displayName: server.displayName,
                                            statusMessage: server.statusMessage,
                                            avatar: state.avatar(server.handle, on: server.id), presence: summary.presence,
                                            isAdmin: server.isAdmin, membershipMode: server.membershipMode,
                                            isBusy: state.isBusy,
                                            onEdit: {
                                                actions.go(NetworkPlace.people)
                                                actions.editProfile(server.id)
                                            },
                                            onInvite: { actions.invite?(server.id) },
                                            onMembership: { actions.membership?(server.id) })
                }
            } footer: {
                if summary.signedIn {
                    Button("Sign out") { actions.signOut(server.id) }
                        .buttonStyle(MultiplayerTrayButtonStyle())
                        .disabled(state.isBusy)
                } else if summary.state == .signedOut {
                    Button("Sign in") { actions.signIn(server.id) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(state.isBusy)
                }
            }
        }
    }
}

/// Network, Servers. The table takes the page's full width. The chosen server, and the Add server
/// form, each open in a trailing aside over the page with a width of its own. Nothing opens until
/// a row is chosen or a route names a server.
struct NetworkServersPage: View {
    let pages: NetworkPages

    /// The width keys of the page's two asides.
    static let serverAsideKey = "network.servers.server"
    static let addAsideKey = "network.servers.add"

    var body: some View {
        let state = pages.content, actions = pages.actions
        let adding = pages.selection.composer == .addServer
        let open = adding ? nil : state.openServer
        NetworkPageScaffold(place: NetworkPlace.servers, pages: pages) {
            if let add = actions.addServer {
                Button("Add server…", action: add).buttonStyle(ThemeButtonStyle())
                    .disabled(adding)
                    .help("Opens the Add server form beside the list")
                    .pageAsideOpener(widthKey: Self.addAsideKey, id: "network-add-server", isOpen: adding, open: add)
            }
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Servers", count: "\(state.servers.count)")
                NetworkServerTable(servers: state.servers, openID: open?.id, now: state.now,
                                   isBusy: state.isBusy, open: actions.openServer, signIn: actions.signIn)
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
        // On the page itself, not inside its bands, so Add server opens with no server listed.
        .pageAside(widthKey: Self.serverAsideKey, isPresented: open != nil, label: open?.summary.displayName ?? "Server") {
            if let open {
                VStack(alignment: .leading, spacing: Space.s) {
                    // The page's alert band lies under the aside, so a refused Trust, Remove or
                    // rename shows here too, with the same text and dismissal.
                    if let failure = state.failure, state.working == nil {
                        ShellAlertBand(kind: .failure, text: failure, dismiss: actions.dismissFailure)
                            .accessibilityIdentifier("network-server-refusal")
                    }
                    NetworkServerInspector(server: open, pages: pages).id(open.id)
                }
            }
        }
        .pageAside(widthKey: Self.addAsideKey, isPresented: adding, label: "Add server") {
            if adding, let host = pages.composerHost {
                NetworkInspector(title: NetworkComposer.addServer.title, close: actions.closeComposer) {
                    host(.addServer)
                }
                .accessibilityIdentifier("network-composer")
            } else if adding {
                NetworkInspector(title: NetworkComposer.addServer.title, close: actions.closeComposer) {
                    ShellNote(text: "Add a server in the network panel.", lamp: .off)
                }
            }
        }
    }
}
