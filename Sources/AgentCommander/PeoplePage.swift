import SwiftUI

// ATOMIC LEVEL: Organisms and the page (People).
// Who wants to be a friend and your friends on each server, at the page's full width. A request,
// your profile, the activity feed, the grant sheet and the page's composers open on demand in its
// trailing aside (`pageAside`). The friend row, the identity band, the activity band and the profile
// editor are the tray's, used as they are; the request table and the grid are the main window's.
//
//   PeopleRequestTable       friend requests, with Accept and Decline (organism)
//   PeopleGrid               friends grouped by server, several to a line (organism)
//   PeopleAside              what the aside shows, from the open thing that wins (value)
//   PeopleInspector          you on each server, or the profile editor (organism)
//   PeopleActivityInspector  the activity feed with its filters (organism)
//   PeoplePage               (page)

struct PeopleRequestTable: View {
    let rows: [NetworkFriendRow]
    /// The row in the inspector.
    var selected: String? = nil
    let isBusy: Bool
    /// Shows a request in the inspector. Nil leaves the rows as text.
    var select: ((NetworkFriendRow) -> Void)? = nil
    let accept: (NetworkFriendRow) -> Void
    /// Nil while the network model can't decline a friend request.
    let decline: ((NetworkFriendRow) -> Void)?

    private static let who = ShellColumn(title: "from")
    private static let server = ShellColumn(title: "server", width: NetworkLayout.serverColumn)
    private static let clock = ShellColumn(title: "time", width: NeedsYouLayout.clockWidth, alignment: .trailing)
    private static let verbs: CGFloat = 150

    var body: some View {
        ShellTable(columns: [Self.who, Self.server, Self.clock], trailing: Self.verbs, items: rows,
                   empty: "No one is waiting to be your friend.") { row in
            ShellTableRow(isSelected: row.id == selected,
                          spoken: "\(row.who) sent a friend request on \(row.serverName)"
                            + NetworkSpoken.suffix(NetworkSpoken.clock(waiting: row.waiting, expiresIn: nil)),
                          hint: "Shows the request", select: select.map { select in { select(row) } }, trailing: Self.verbs) {
                HStack(spacing: Space.s) {
                    MultiplayerAvatar(image: nil, name: row.who, size: 22)
                    ShellCellText(title: row.who,
                                  detail: row.result?.rowText ?? "Friends can see your presence and ask for access.",
                                  detailTone: row.result?.rowTone ?? .neutral)
                }
                .shellCell(Self.who)
                ShellServerTag(id: row.server, name: row.serverName).shellCell(Self.server)
                NeedsYouClockLabel(waiting: row.waiting, expiresIn: nil).shellCell(Self.clock)
            } verbs: {
                NetworkRowVerbs(isRunning: row.isRunning, result: row.result, verbs: verbs(row))
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("people-request-\(row.id)")
        }
    }

    private func verbs(_ row: NetworkFriendRow) -> [MultiplayerRowVerb] {
        var verbs: [MultiplayerRowVerb] = []
        if let decline {
            verbs.append(MultiplayerRowVerb(id: "decline", title: "Decline",
                                            hint: "Decline \(row.who)’s friend request", action: { decline(row) }))
        }
        verbs.append(MultiplayerRowVerb(id: "accept", title: "Accept", isPrimary: true,
                                        hint: "Accept \(row.who)’s friend request", action: { accept(row) }))
        return verbs
    }
}

/// Friends by server. Each server is a heading line, then its friends in as many columns as fit.
struct PeopleGrid: View {
    @Environment(\.theme) private var theme
    let groups: [MultiplayerFriendGroup]
    let isBusy: Bool
    let avatar: (_ handle: String, _ server: String) -> Data?
    let share: (_ handle: String, _ server: String) -> Void
    let loadAvatar: (_ handle: String, _ server: String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(groups.enumerated()), id: \.element.id) { index, group in
                if index > 0 { ThemeRule() }
                HStack(spacing: Space.s) {
                    MultiplayerSwatch(color: MultiplayerTheme.swatch(for: group.server.id))
                    Text(group.server.displayName).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
                    Text(group.caption).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, Space.m)
                .frame(minHeight: theme.space.controlHeightLarge)
                .background(theme.surface.headerFill.color)
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(.isHeader)
                if !group.people.isEmpty {
                    ThemeRule()
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: NetworkLayout.personCell), spacing: Space.l, alignment: .leading)],
                              alignment: .leading, spacing: 0) {
                        ForEach(group.people) { person in
                            MultiplayerFriendRow(person: person, avatar: avatar(person.handle, person.server),
                                                 canShare: group.canShare, isBusy: isBusy) {
                                share(person.handle, group.server.id)
                            }
                            .task(id: person.id) { if person.hasAvatar { loadAvatar(person.handle, person.server) } }
                        }
                    }
                    .padding(.horizontal, Space.m)
                    .padding(.vertical, Space.xs)
                }
            }
            if groups.isEmpty { ShellNote(text: "No server yet.") }
        }
        .themePanel()
    }
}

/// What the People aside shows, from the open thing that wins. The model's own (the grant sheet, a
/// composer, the profile editor, a friend request) wins over the panel the page opened itself.
enum PeopleAside: Equatable {
    case grant(server: String)
    case composer(NetworkComposer)
    case profile
    case friendRequest(String)
    case you
    case activity

    /// A panel the page opens from its header, with no route in the network model.
    enum Panel: Equatable { case you, activity }

    static func resolve(grant: String?, composer: NetworkComposer?, editingProfile: Bool,
                        friendRequest: String?, panel: Panel?) -> PeopleAside? {
        if let grant { return .grant(server: grant) }
        if let composer {
            switch composer {
            case .addFriend, .invite, .membership: return .composer(composer)
            default: break
            }
        }
        if editingProfile { return .profile }
        if let friendRequest { return .friendRequest(friendRequest) }
        switch panel {
        case .you?: return .you
        case .activity?: return .activity
        case nil: return nil
        }
    }
}

/// The profile editor while it is open, otherwise you on each server, with Edit, Invite and Membership.
struct PeopleInspector: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages
    var close: (() -> Void)? = nil

    var body: some View {
        let state = pages.content, actions = pages.actions
        if let server = state.profileServer {
            NetworkInspector(title: "Your profile", serverID: server.id, serverName: server.name,
                             note: pages.drafts.profile.wrappedValue.hasChanges ? "Only what you changed is sent." : "Nothing changed yet.",
                             close: actions.close) {
                MultiplayerProfileEditor(draft: pages.drafts.profile, avatar: state.profileAvatar, serverName: server.name,
                                         onChoosePicture: actions.choosePicture, onDropPicture: actions.dropPicture,
                                         onRemovePicture: actions.removePicture)
            } footer: {
                Button("Cancel", action: actions.close).buttonStyle(MultiplayerTrayButtonStyle())
                Button("Save profile", action: actions.saveProfile)
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(!state.canSaveProfile)
            }
        } else {
            let mine = state.online.filter { !$0.handle.isEmpty }
            NetworkInspector(title: "You and your network", close: close) {
                if mine.isEmpty { ShellNote(text: "Sign in to a server to see yourself here.", lamp: .off) }
                ForEach(mine) { server in
                    HStack(spacing: Space.xs + 2) {
                        ShellServerTag(id: server.id, name: server.name)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, theme.space.sectionInset)
                    .padding(.top, Space.s)
                    MultiplayerIdentityBand(handle: server.handle, displayName: server.displayName,
                                            statusMessage: server.statusMessage,
                                            avatar: state.avatar(server.handle, on: server.id),
                                            presence: server.summary.presence, isAdmin: server.isAdmin,
                                            membershipMode: server.membershipMode, isBusy: state.isBusy,
                                            onEdit: { actions.editProfile(server.id) },
                                            onInvite: { actions.invite?(server.id) },
                                            onMembership: { actions.membership?(server.id) })
                }
            }
        }
    }
}

/// What has happened lately on your network: the tray's activity band, with its server and friend
/// filters and who did each thing.
struct PeopleActivityInspector: View {
    let pages: NetworkPages
    let close: () -> Void

    var body: some View {
        let state = pages.content
        NetworkInspector(title: "Activity", close: close) {
            MultiplayerActivityBand(events: state.activity, hasAny: state.hasActivity, unseen: state.unseen,
                                    servers: state.servers.map(\.summary), actors: state.activityActors,
                                    server: pages.drafts.activityServer, friend: pages.drafts.activityFriend,
                                    now: state.now, onMarkSeen: pages.actions.markActivitySeen)
        }
        .accessibilityIdentifier("people-activity")
    }
}

/// People.
struct PeoplePage: View {
    let pages: NetworkPages
    /// The panel opened from the header: you on each server, or the activity feed.
    @State private var panel: PeopleAside.Panel?

    /// The width key of the People aside: friend requests, your profile, the grant sheet and the
    /// page's composers share it.
    static let asideKey = "network.people.detail"
    /// The width key of the activity feed's aside.
    static let activityAsideKey = "network.people.activity"

    var body: some View {
        let state = pages.content, actions = pages.actions
        let requests = state.friendRequests
        let addable = state.online.filter { $0.summary.state != .certChanged }
        let friendRequest = requests.first(where: { $0.id == pages.selection.friend })?.id
        let aside = PeopleAside.resolve(grant: pages.selection.grant,
                                        composer: NetworkComposerPanel.isShown(pages) ? pages.selection.composer : nil,
                                        editingProfile: state.profileServer != nil, friendRequest: friendRequest, panel: panel)
        // Add friend, Invite and Membership open in the aside, not on the page.
        NetworkPageScaffold(place: NetworkPlace.people, pages: pages, showsComposerInline: false) {
            Button("Profile") { open(.you) }.buttonStyle(ThemeButtonStyle())
                .help("Your profile on each server, with Invite and Membership")
                .accessibilityIdentifier("people-you")
            Button("Activity") { open(.activity) }.buttonStyle(ThemeButtonStyle())
                .help("What has happened lately on your network")
                .accessibilityIdentifier("people-activity-open")
            if let add = actions.addFriend {
                if addable.count == 1, let only = addable.first {
                    Button("Add friend…") { add(only.id) }.buttonStyle(ThemeButtonStyle()).disabled(state.isBusy)
                        .help("Look up a friend on \(only.name) by exact handle")
                } else {
                    Menu("Add friend…") {
                        ForEach(addable) { server in Button("On \(server.name)") { add(server.id) } }
                    }
                    .menuStyle(.button)
                    .buttonStyle(ThemeButtonStyle())
                    .fixedSize()
                    .disabled(state.isBusy || addable.isEmpty)
                    .help(addable.isEmpty ? "Sign in to a server first" : "Choose the server to add a friend on")
                }
            }
        } content: {
            VStack(alignment: .leading, spacing: Space.l) {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Friend requests", count: "\(requests.count)")
                    PeopleRequestTable(rows: requests, selected: pages.selection.friend, isBusy: state.isBusy,
                                       select: { select(friend: $0.id) },
                                       accept: { actions.acceptFriend($0.request, $0.server) },
                                       decline: actions.declineFriend.map { decline in { decline($0.request, $0.server) } })
                }
                VStack(alignment: .leading, spacing: Space.s) {
                    let available = state.friendsAvailable ?? state.people.reduce(0) { $0 + $1.onlineCount }
                    ShellBandHeading(title: "Friends", count: "\(available) online",
                                     note: "Someone on two servers counts once.")
                    PeopleGrid(groups: state.people, isBusy: state.isBusy, avatar: state.avatar,
                               share: { handle, server in actions.share(server, handle, nil) },
                               loadAvatar: actions.loadAvatar)
                }
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            // One aside at a time; the activity feed keeps its own width.
            .pageAside(widthKey: Self.asideKey, isPresented: aside.map { $0 != .activity } ?? false,
                       label: label(aside)) {
                if let aside, aside != .activity { content(aside, requests: requests) }
            }
            .pageAside(widthKey: Self.activityAsideKey, isPresented: aside == .activity, label: "Activity") {
                PeopleActivityInspector(pages: pages, close: { panel = nil })
            }
        }
    }

    @ViewBuilder private func content(_ aside: PeopleAside, requests: [NetworkFriendRow]) -> some View {
        switch aside {
        case .grant(let server):
            NetworkGrantInspector(server: server, pages: pages)
        case .composer:
            NetworkComposerPanel(pages: pages)
        case .profile, .you:
            PeopleInspector(pages: pages, close: { panel = nil })
        case .friendRequest(let id):
            if let row = requests.first(where: { $0.id == id }) {
                NetworkRequestInspector(
                    title: "Friend request", serverID: row.server, serverName: row.serverName,
                    lines: [("From", row.who), ("Server", row.serverName)]
                        + (row.waiting.map { [(label: "Waiting", value: NetworkSpoken.duration($0))] } ?? []),
                    note: "Friends see each other’s presence and can ask for access. Declining refuses this request; \(row.who) can ask again.",
                    close: { select(friend: nil) })
            }
        case .activity:
            EmptyView()
        }
    }

    private func label(_ aside: PeopleAside?) -> String {
        switch aside {
        case .grant?: "Share"
        case .composer(let composer)?: composer.title
        case .profile?: "Your profile"
        case .friendRequest?: "Friend request"
        case .you?: "You and your network"
        case .activity?: "Activity"
        case nil: "Details"
        }
    }
}

private extension PeoplePage {
    func select(friend id: String?) {
        // A request opened from the table takes the page's own panel's place.
        if id != nil { panel = nil }
        var next = pages.selection
        next.friend = id
        pages.actions.select(next)
    }

    /// Opens a header panel. A friend request open in the aside gives way to it.
    func open(_ next: PeopleAside.Panel) {
        if pages.selection.friend != nil { select(friend: nil) }
        panel = next
    }
}

// MARK: - Router

/// The page for a network place, from one value.
struct NetworkPageView: View {
    let place: String
    let pages: NetworkPages

    var body: some View {
        switch place {
        case NetworkPlace.servers: NetworkServersPage(pages: pages)
        case NetworkPlace.directory: NetworkDirectoryPage(pages: pages)
        case NetworkPlace.approvals: NetworkApprovalsPage(pages: pages)
        case NetworkPlace.handoffs: NetworkHandoffsPage(pages: pages)
        case NetworkPlace.threads: NetworkThreadsPage(pages: pages)
        case NetworkPlace.audit: NetworkAuditPage(pages: pages)
        case NetworkPlace.fanout: NetworkFanoutPage(pages: pages)
        case NetworkPlace.shared: NetworkSharedPage(pages: pages)
        case NetworkPlace.people: PeoplePage(pages: pages)
        default: EmptyView()
        }
    }
}
