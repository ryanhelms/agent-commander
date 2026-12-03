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
                    ThemeAvatar(image: nil, name: row.who, size: 22)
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
    let selected: NetworkFriendTarget?
    let returnTo: NeedsYouReviewState.Return?
    let focus: WindowFocusScope
    let spokenRow: AccessibilityFocusState<String?>.Binding
    let select: (NetworkFriendTarget) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(groups.enumerated()), id: \.element.id) { index, group in
                if index > 0 { ThemeRule() }
                HStack(spacing: Space.s) {
                    MultiplayerSwatch(color: ThemeRole.swatch(for: group.server.id))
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
                            let target = NetworkFriendTarget(server: person.server, handle: person.handle)
                            let link = PeopleFriendLink(server: target.server, handle: target.handle)?.url?.absoluteString
                            PeopleFriendCell(person: person, group: group, target: target, isSelected: selected == target,
                                             avatar: avatar(target.handle, target.server), isBusy: isBusy, focus: focus,
                                             spokenRow: spokenRow, select: { select(target) },
                                             share: { share(target.handle, target.server) })
                                .contextMenu {
                                    if let link { Button("Copy Link to Friend") { PeopleFriendLink.copy(link) } }
                                }
                                .modifier(NeedsYouRowReveal(id: reveal(target)))
                                .task(id: person.id) { if person.hasAvatar { loadAvatar(target.handle, target.server) } }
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

    private func reveal(_ target: NetworkFriendTarget) -> String? {
        if selected == target { return "people-person-open-\(target.rowID)" }
        guard let returnTo, returnTo.id == target.rowID else { return nil }
        return "people-person-return-\(returnTo.id)-\(returnTo.token)"
    }
}

/// The friend grid’s identity button and its separate Share action.
private struct PeopleFriendCell: View {
    let person: MultiplayerContactEntry
    let group: MultiplayerFriendGroup
    let target: NetworkFriendTarget
    let isSelected: Bool
    let avatar: Data?
    let isBusy: Bool
    let focus: WindowFocusScope
    let spokenRow: AccessibilityFocusState<String?>.Binding
    let select: () -> Void
    let share: () -> Void

    var body: some View {
        HStack(spacing: Space.s) {
            Button(action: select) {
                HStack(spacing: Space.s) {
                    ThemeLamp(kind: person.presence.lamp).frame(width: 20)
                    ThemeAvatar(image: avatar, name: person.title)
                    VStack(alignment: .leading, spacing: 1) {
                        HStack(spacing: Space.xs) {
                            Text(person.title).font(ThemeRole.name).foregroundStyle(ThemeRole.foreground)
                                .lineLimit(1).truncationMode(.middle).layoutPriority(1)
                            if let badge = person.linkBadge { ThemeBadge(text: badge, symbol: "link") }
                        }
                        Text([person.handleCaption, person.caption].compactMap { $0 }.joined(separator: ", "))
                            .font(ThemeRole.sub).foregroundStyle(.inkSecondary).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(minHeight: 32)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .modifier(ShellSelectable(isSelected: isSelected))
            .focusable(true, interactions: [.activate, .edit])
            .focused(focus, equals: target.rowID)
            .accessibilityFocused(spokenRow, equals: target.rowID)
            .onKeyPress(keys: [.space, .return]) { _ in
                select()
                return .handled
            }
            .accessibilityLabel("\(person.title) on \(group.server.displayName), \(person.caption)")
            .accessibilityHint("Opens the friend’s details")
            .accessibilityAddTraits(isSelected ? .isSelected : [])
            .accessibilityIdentifier("people-person-\(person.id)")
            Button("Share", action: share)
                .buttonStyle(MultiplayerTrayButtonStyle())
                .disabled(isBusy || !group.canShare)
                .help(group.canShare ? "Share a resource with \(person.title)" : "Add a resource on this server first")
                .accessibilityLabel("Share with \(person.title)")
        }
    }
}

extension NetworkFriendTarget {
    /// Resolve both fields against a currently visible server group.
    func listed(in groups: [MultiplayerFriendGroup]) -> (person: MultiplayerContactEntry, group: MultiplayerFriendGroup)? {
        guard let group = groups.first(where: { $0.id == server && $0.isOnline }),
              let person = group.people.first(where: { $0.server == server && $0.handle == handle }) else { return nil }
        return (person, group)
    }

    func activity(in events: [MultiplayerActivityEvent]) -> [MultiplayerActivityEvent] {
        events.filter { $0.server == server && $0.actor == handle }
    }
}

extension WindowFocus {
    var friendRows: WindowFocusScope { scope(plugin: PeopleSystemPlugin.pluginID, kind: "friend-row") }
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

/// The listed friend’s identity and activity, with the existing grant form as the Share action.
private struct PeopleFriendInspector: View {
    let target: NetworkFriendTarget
    let person: MultiplayerContactEntry
    let group: MultiplayerFriendGroup
    let pages: NetworkPages
    @State private var showsAll = false

    var body: some View {
        let state = pages.content
        let events = target.activity(in: state.activity)
        NetworkInspector(title: person.title, serverID: target.server, serverName: group.server.displayName,
                         state: (person.presence.lamp, person.presence.title, .neutral),
                         note: group.canShare ? nil : "Add a resource on this server before you share.") {
            ThemeBand {
                HStack(alignment: .top, spacing: Space.m) {
                    ThemeAvatar(image: state.avatar(target.handle, on: target.server), name: person.title, size: 40)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Space.s) {
                        ThemeSummaryLine(label: "Handle", value: target.handle.multiplayerDisplay)
                        if !person.statusMessage.isEmpty {
                            ThemeSummaryLine(label: "Status", value: person.statusMessage.multiplayerDisplay)
                        }
                        if !person.alsoOn.isEmpty {
                            ThemeSummaryLine(label: "Also on", value: person.alsoOn.formatted(.list(type: .and)))
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            ThemeBand {
                VStack(alignment: .leading, spacing: Space.xs) {
                    ShellBandHeading(title: "Activity", count: "\(events.count)")
                    if events.isEmpty {
                        ShellNote(text: "No activity for this friend in the current feed.")
                    } else {
                        ForEach(showsAll ? events : Array(events.prefix(6))) { event in
                            MultiplayerActivityRow(event: event, serverName: group.server.displayName,
                                                   color: ThemeRole.swatch(for: target.server), isNew: false, now: state.now)
                        }
                        if events.count > 6 {
                            Button(showsAll ? "Show fewer" : "Show all \(events.count)") { showsAll.toggle() }
                                .buttonStyle(ThemeButtonStyle())
                        }
                    }
                }
            }
        } footer: {
            Button("Share") { pages.actions.share(target.server, target.handle, nil) }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(state.isBusy || !group.canShare)
                .accessibilityLabel("Share with \(person.title)")
        }
        .accessibilityIdentifier("people-person-inspector")
    }
}

/// People.
struct PeoplePage: View {
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenRow: String?
    let pages: NetworkPages
    /// The panel opened from the header: you on each server, or the activity feed.
    @State private var panel: PeopleAside.Panel?

    /// The width key of the People aside: friend requests, your profile, the grant sheet and the
    /// page's composers share it.
    static let asideKey = "network.people.detail"
    /// The width key of the activity feed's aside.
    static let activityAsideKey = "network.people.activity"

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus: focus.friendRows) }
    }

    private func reviewed(width: CGFloat, focus: WindowFocusScope) -> some View {
        let state = pages.content, actions = pages.actions
        let requests = state.friendRequests
        let addable = state.online.filter { $0.summary.state != .certChanged }
        let friendRequest = requests.first(where: { $0.id == pages.selection.friend })?.id
        let aside = PeopleAside.resolve(grant: pages.selection.grant,
                                        composer: NetworkComposerPanel.isShown(pages) ? pages.selection.composer : nil,
                                        editingProfile: state.profileServer != nil, friendRequest: friendRequest,
                                        panel: pages.selection.person == nil ? panel : nil)
        let target = aside == nil ? pages.selection.person : nil
        let review = pages.selection.personReview
        let shown = target.map { NeedsYouReviewLayout.shown(review.mode(for: $0.rowID), width: width) }
        // Add friend, Invite and Membership open in the aside, not on the page.
        return NetworkPageScaffold(place: NetworkPlace.people, pages: pages, showsComposerInline: false) {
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
                               loadAvatar: actions.loadAvatar, selected: target, returnTo: review.returnTo,
                               focus: focus, spokenRow: $spokenRow, select: select(person:))
                        .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo,
                                                           listed: state.people.filter(\.isOnline).flatMap(\.people).map {
                                                               NetworkFriendTarget(server: $0.server, handle: $0.handle).rowID
                                                           },
                                                           isCovered: aside != nil || target != nil, rows: focus,
                                                           voiceOver: $spokenRow))
                }
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            // One aside at a time; the activity feed keeps its own width.
            .pageAside(widthKey: Self.asideKey,
                       isPresented: (aside.map { $0 != .activity } ?? false) || shown == .aside,
                       label: target == nil ? label(aside) : "Friend") {
                if let target, shown == .aside {
                    VStack(alignment: .leading, spacing: Space.s) {
                        reviewBar(target, shown: .aside, width: width).themePanel()
                        friendInspector(target)
                    }
                } else if let aside, aside != .activity {
                    content(aside, requests: requests)
                }
            }
            .pageAside(widthKey: Self.activityAsideKey, isPresented: aside == .activity, label: "Activity") {
                PeopleActivityInspector(pages: pages, close: { panel = nil })
            }
        }
        .disabled(shown == .full)
        .accessibilityHidden(shown == .full)
        .overlay(alignment: .topLeading) {
            if let target, shown == .full {
                fullReview(target, width: width).transition(.opacity)
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: shown)
        .onChange(of: pages.selection.person) { _, selected in
            if selected != nil { panel = nil }
        }
    }

    private func reviewBar(_ target: NetworkFriendTarget, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let link = target.listed(in: pages.content.people).flatMap { _ in
            PeopleFriendLink(server: target.server, handle: target.handle)?.url?.absoluteString
        }
        return NeedsYouReviewBar(shown: shown, mode: pages.selection.personReview.mode(for: target.rowID),
                                offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: link,
                                origin: "People", identifier: "people-friend-review", subject: "friend") { action in
            switch action {
            case .close:
                close(target)
            case .setMode(let mode):
                var selection = pages.selection
                selection.personReview.setMode(mode, for: target.rowID)
                pages.actions.select(selection)
            case .copy(let address):
                PeopleFriendLink.copy(address)
            case .answer, .choose, .openSource:
                break
            }
        }
    }

    private func fullReview(_ target: NetworkFriendTarget, width: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            reviewBar(target, shown: .full, width: width)
            ThemeRule()
            ScrollView(.vertical) {
                friendInspector(target)
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                    .padding(theme.space.pageInset)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            .scrollBounceBehavior(.basedOnSize)
        }
        .frame(width: width)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("people-friend-review")
    }

    @ViewBuilder private func friendInspector(_ target: NetworkFriendTarget) -> some View {
        if let listed = target.listed(in: pages.content.people) {
            PeopleFriendInspector(target: target, person: listed.person, group: listed.group, pages: pages)
                .id(target.rowID)
        } else {
            let looking = pages.selection.lookingForPerson
            NetworkInspector(title: "Friend", state: looking ? (.waiting, "Looking", .neutral) : (.off, "Not found", .neutral)) {
                ThemeBand {
                    VStack(alignment: .leading, spacing: Space.s) {
                        ThemeSummaryLine(label: "Handle", value: target.handle.multiplayerDisplay)
                        ThemeSummaryLine(label: "Server", value: target.server.multiplayerDisplay)
                        NetworkInspectorNote(text: looking ? "Looking for this person among your friends…"
                                             : "This server doesn’t list that friend. The server may be offline or the handle may have changed.",
                                             lamp: looking ? .waiting : .off)
                    }
                }
            }
            .accessibilityIdentifier("people-person-unlisted")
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
        next.person = nil
        next.lookingForPerson = false
        pages.actions.select(next)
    }

    func select(person target: NetworkFriendTarget) {
        guard pages.selection.person != target else { return }
        panel = nil
        var next = pages.selection
        next.friend = nil
        next.person = target
        next.lookingForPerson = false
        next.grant = nil
        next.composer = nil
        pages.actions.select(next)
    }

    func close(_ target: NetworkFriendTarget) {
        guard pages.selection.person == target else { return }
        var next = pages.selection
        next.person = nil
        next.lookingForPerson = false
        next.personReview.close(target.rowID)
        pages.actions.select(next)
    }

    /// Opens a header panel. A friend request open in the aside gives way to it.
    func open(_ next: PeopleAside.Panel) {
        if pages.selection.friend != nil || pages.selection.person != nil { select(friend: nil) }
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
