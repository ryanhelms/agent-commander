import SwiftUI

// ATOMIC LEVEL: Organisms and the page (People).
// Who wants to be a friend, your friends on each server, and beside them who you are and what has
// happened lately. The friend row, the identity band, the activity band and the profile editor are
// the tray's, used as they are; the request table and the grid are the main window's.
//
//   PeopleSelection        the one row the inspector shows: a friend request or a person
//   PeopleActivityLine     what one person did, in words, without their name or an ID
//   PeoplePersonCell       one friend in the grid, chosen into the inspector (molecule)
//   PeopleRequestTable     friend requests, with Accept and Decline (organism)
//   PeopleGrid             friends grouped by server, several to a line (organism)
//   PeoplePersonInspector  the chosen friend: who they are, what they did lately, Share (organism)
//   PeopleUnlistedPerson   a person the selection names whom no list holds: Looking, then Not found (organism)
//   PeopleInspector        you on each server and the activity feed, or the profile editor (organism)
//   PeoplePage             (page)

/// The People page has one selection, kept in `selection.friend`: a friend request's row ID, or
/// a person's key. Choosing either replaces what the inspector shows.
enum PeopleSelection {
    private static let personPrefix = "person:"

    /// The key a friend is selected by: the server and the handle, so someone on two servers is
    /// chosen on the one whose row was pressed.
    static func key(_ person: MultiplayerContactEntry) -> String { personPrefix + person.id }

    /// The same key, from a server and a handle: what a link to a person selects
    /// (`agentcommander://people/friends?server=<id>&person=<handle>`). A person has no ID but
    /// their handle on a server, so a renamed handle no longer matches.
    static func key(handle: String, on server: String) -> String {
        personPrefix + MultiplayerAvatarKey.make(server: server, handle: handle)
    }

    /// True when the selection names a person rather than a friend request.
    static func isPerson(_ selected: String?) -> Bool { selected?.hasPrefix(personPrefix) == true }

    /// The server and handle a person's key names, read against the servers listed. Nil for a
    /// friend request's ID, or when no listed server makes the key. Neither ID is split on a
    /// character it might hold: the longest server ID that makes the key wins.
    static func named(_ selected: String?, servers: [String]) -> (server: String, handle: String)? {
        guard let selected, selected.hasPrefix(personPrefix) else { return nil }
        let rest = selected.dropFirst(personPrefix.count)
        let matches = servers.compactMap { server -> (server: String, handle: String)? in
            let lead = MultiplayerAvatarKey.make(server: server, handle: "")
            guard rest.hasPrefix(lead), rest.count > lead.count else { return nil }
            return (server, String(rest.dropFirst(lead.count)))
        }
        return matches.max { $0.server.count < $1.server.count }
    }

    /// The friend a selection names, with the server group it is in. Nil for a friend request's
    /// ID, and for someone who is no longer listed.
    static func person(_ selected: String?, in groups: [MultiplayerFriendGroup])
        -> (person: MultiplayerContactEntry, group: MultiplayerFriendGroup)? {
        guard let selected, selected.hasPrefix(personPrefix) else { return nil }
        for group in groups {
            if let person = group.people.first(where: { key($0) == selected }) { return (person, group) }
        }
        return nil
    }
}

/// One person's part of the activity feed, said for the inspector that already names them and
/// their server: each line starts with what they did, and never repeats a name or an identifier.
enum PeopleActivityLine {
    /// The person's events on the server their row is on, in the feed's order (newest first).
    static func events(for person: MultiplayerContactEntry, in feed: [MultiplayerActivityEvent]) -> [MultiplayerActivityEvent] {
        feed.filter { $0.server == person.server && $0.actor == person.handle }
    }

    static func text(_ event: MultiplayerActivityEvent) -> String {
        let base: String
        switch event.kind {
        case "friend.request": base = "Sent you a friend request"
        case "friend.accepted": base = "Accepted your friend request"
        case "friend.removed": base = "Removed you as a friend"
        case "grant.received": base = "Shared access with you"
        case "grant.revoked": base = "Revoked your access"
        case "member.joined": base = "Joined the server"
        case "access.requested": base = "Asked for access"
        case "approval.pending":
            // The detail is the action's identifier; it is said in words.
            let wants = event.detail.isEmpty ? "use a resource you shared" : MultiplayerCapability.title(event.detail).lowercasedFirst
            return "Wants to \(wants). Answer it under Needs you"
        default: base = words(event.kind)
        }
        guard let note = note(event) else { return base }
        return "\(base): \(note)"
    }

    /// The event's own note, when it is something to read: not the resource's ID, the person's
    /// handle again, or a bare identifier.
    static func note(_ event: MultiplayerActivityEvent) -> String? {
        // Read as the relay sent it: cleaning redacts a long token, which would hide what it was.
        let raw = event.detail.trimmingCharacters(in: .whitespacesAndNewlines)
        guard raw != event.resource, raw != event.actor, !isIdentifier(raw) else { return nil }
        let note = MultiplayerText.clean(raw, limit: 120, redact: true)
        return note.isEmpty ? nil : note
    }

    /// A kind this build has no sentence for, as words: "claim.released" reads "Claim released".
    static func words(_ kind: String) -> String {
        let spaced = String(kind.map { ".-_".contains($0) ? " " : $0 })
        let text = spaced.split(separator: " ").joined(separator: " ").multiplayerDisplay
        return text.isEmpty ? "Did something this version can’t name" : text.prefix(1).uppercased() + text.dropFirst()
    }

    /// One unbroken token of 16 or more hexadecimal digits and dashes: a UUID or a hash, not a name.
    static func isIdentifier(_ text: String) -> Bool {
        text.count >= 16 && text.contains(where: \.isNumber) && text.allSatisfy { $0.isHexDigit || $0 == "-" }
    }
}

/// One friend in the grid: presence, picture, name and status as the tray's friend row draws
/// them, with the row itself a button that shows the person in the inspector, and Share beside it.
struct PeoplePersonCell: View {
    let person: MultiplayerContactEntry
    let avatar: Data?
    let canShare: Bool
    let isBusy: Bool
    var isSelected = false
    /// Shows the person in the inspector. Nil draws the row as text.
    var select: (() -> Void)? = nil
    let share: () -> Void

    var body: some View {
        HStack(spacing: Space.s) {
            if let select {
                Button(action: select) { who }
                    .buttonStyle(.plain)
                    .accessibilityLabel(spoken)
                    .accessibilityHint("Shows who they are and what they did lately")
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
            } else {
                who.accessibilityElement(children: .ignore).accessibilityLabel(spoken)
            }
            Button("Share", action: share)
                .buttonStyle(MultiplayerTrayButtonStyle())
                .disabled(isBusy || !canShare)
                .help(canShare ? "Share a resource with \(person.title)" : "Add a resource on this server first")
                .accessibilityLabel("Share with \(person.title)")
        }
        .padding(.horizontal, Space.xs)
        .frame(minHeight: 32)
        .modifier(ShellSelectable(isSelected: isSelected))
    }

    private var who: some View {
        HStack(spacing: Space.s) {
            MultiplayerLamp(kind: person.presence.lamp).frame(width: 20)
            MultiplayerAvatar(image: avatar, name: person.title)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(person.title)
                        .font(MultiplayerTheme.name)
                        .foregroundStyle(MultiplayerTheme.foreground)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .layoutPriority(1)
                    if let badge = person.linkBadge { MultiplayerBadge(text: badge, symbol: "link") }
                }
                Text([person.handleCaption, person.caption].compactMap { $0 }.joined(separator: ", "))
                    .font(MultiplayerTheme.sub)
                    .foregroundStyle(.inkSecondary)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(minHeight: 32)
        .contentShape(Rectangle())
    }

    private var spoken: String {
        ([person.title] + [person.handleCaption, person.caption, person.linkBadge].compactMap { $0 }).joined(separator: ", ")
    }
}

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
    /// The person in the inspector, as `PeopleSelection.key`.
    var selected: String? = nil
    let isBusy: Bool
    let avatar: (_ handle: String, _ server: String) -> Data?
    /// Shows a person in the inspector. Nil leaves the rows as text.
    var select: ((MultiplayerContactEntry) -> Void)? = nil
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
                            PeoplePersonCell(person: person, avatar: avatar(person.handle, person.server),
                                             canShare: group.canShare, isBusy: isBusy,
                                             isSelected: PeopleSelection.key(person) == selected,
                                             select: select.map { select in { select(person) } }) {
                                share(person.handle, group.server.id)
                            }
                            .accessibilityIdentifier("people-person-\(person.id)")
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

/// The chosen friend: the name over the server with their presence, then their handle, status and
/// other servers, what they did lately, and Share as the one action.
struct PeoplePersonInspector: View {
    @Environment(\.theme) private var theme
    let person: MultiplayerContactEntry
    let group: MultiplayerFriendGroup
    let pages: NetworkPages
    let share: () -> Void
    let close: () -> Void

    /// The lines shown before "Show all".
    static let preview = 6
    @State private var showsAll = false

    var body: some View {
        let state = pages.content
        let events = PeopleActivityLine.events(for: person, in: state.activity)
        NetworkInspector(title: person.title, serverID: person.server, serverName: group.server.displayName,
                         state: (person.presence.lamp, person.presence.title, .neutral),
                         note: group.canShare ? nil : "Add a resource on this server before you share.",
                         close: close) {
            MultiplayerBand {
                HStack(alignment: .top, spacing: Space.m) {
                    MultiplayerAvatar(image: state.avatar(person.handle, on: person.server), name: person.title, size: 40)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Space.s) {
                        MultiplayerSummaryLine(label: "Handle", value: person.handle.multiplayerDisplay, monospaced: true)
                        if !person.statusMessage.isEmpty {
                            MultiplayerSummaryLine(label: "Status", value: person.statusMessage.multiplayerDisplay)
                        }
                        if !person.alsoOn.isEmpty {
                            MultiplayerSummaryLine(label: "Also on", value: person.alsoOn.formatted(.list(type: .and)))
                        }
                    }
                }
            }
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.xs) {
                    MultiplayerBandHeading(title: "Activity", count: events.isEmpty ? nil : "\(events.count)")
                    if events.isEmpty {
                        Text(emptyActivity)
                            .font(MultiplayerTheme.sub)
                            .foregroundStyle(.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    } else {
                        ForEach(showsAll ? events : Array(events.prefix(Self.preview))) { event in
                            line(event, now: state.now)
                        }
                        if events.count > Self.preview {
                            Button(showsAll ? "Show fewer" : "Show all \(events.count)") { showsAll.toggle() }
                                .buttonStyle(MultiplayerTrayButtonStyle())
                                .padding(.top, Space.xs)
                        }
                    }
                }
            }
            .accessibilityIdentifier("people-person-activity")
        } footer: {
            Button("Share", action: share)
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(state.isBusy || !group.canShare)
                .accessibilityLabel("Share with \(person.title)")
        }
        .accessibilityIdentifier("people-person-inspector")
    }

    /// Nothing to list: either nothing happened, or the feed's filters leave this person out.
    private var emptyActivity: String {
        let filtered = pages.drafts.activityServer.wrappedValue != nil || pages.drafts.activityFriend.wrappedValue != nil
        return filtered ? "The activity filters leave \(person.title) out. Clear them to see what they did."
            : "Nothing from \(person.title) yet. Requests, shared access and joins show here."
    }

    /// When, then what they did. The header already says who and where.
    private func line(_ event: MultiplayerActivityEvent, now: Date) -> some View {
        let time = MultiplayerActivityRow.time(event.at, now: now), text = PeopleActivityLine.text(event)
        return HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(time)
                .font(MultiplayerTheme.mono)
                .foregroundStyle(.inkSecondary)
                .frame(width: 58, alignment: .leading)
            Text(text)
                .themeType(theme.type.body)
                .foregroundStyle(MultiplayerTheme.foreground)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(time.isEmpty ? text : "\(time), \(text)")
    }
}

/// A person the selection names whom no friend list holds: a link that arrived before the lists,
/// or a friend who is gone. It looks while the lists have time to arrive, then says nothing lists
/// them. Nothing here shares, asks or adds a friend: Add friend stays the page's own.
struct PeopleUnlistedPerson: View {
    let handle: String?
    let serverID: String?
    let serverName: String?
    var grace: Duration = CockpitPresentationState.needsYouLinkGrace
    let close: () -> Void
    @State private var isSettled = false

    var body: some View {
        NetworkInspector(title: handle?.multiplayerDisplay ?? "Person", serverID: serverID, serverName: serverName,
                         state: isSettled ? (.off, "Not found", .neutral) : (.waiting, "Looking", .neutral),
                         close: close) {
            NetworkInspectorNote(text: Self.text(handle: handle, serverName: serverName, isSettled: isSettled),
                                 lamp: isSettled ? .off : .waiting)
        }
        .task { try? await Task.sleep(for: grace); isSettled = true }
        .accessibilityIdentifier("people-person-unlisted")
    }

    /// What is said while looking, and once the lists have had time to arrive.
    static func text(handle: String?, serverName: String?, isSettled: Bool) -> String {
        let who = handle?.multiplayerDisplay ?? "this person"
        guard let serverName else {
            return "None of your servers is the one this link names. Add the server under Servers, then open the link again."
        }
        guard isSettled else { return "Looking for \(who) among your friends on \(serverName)…" }
        return "\(serverName) doesn’t list \(who) as your friend. The server may be offline, or the handle may have changed."
    }
}

/// Beside the friends: the profile editor while it is open, otherwise you on each server and the
/// activity feed.
struct PeopleInspector: View {
    @Environment(\.theme) private var theme
    let pages: NetworkPages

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
            NetworkInspector(title: "You and your network") {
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
                MultiplayerActivityBand(events: state.activity, hasAny: state.hasActivity, unseen: state.unseen,
                                        servers: state.servers.map(\.summary), actors: state.activityActors,
                                        server: pages.drafts.activityServer, friend: pages.drafts.activityFriend,
                                        now: state.now, onMarkSeen: actions.markActivitySeen)
            }
        }
    }
}

/// People.
struct PeoplePage: View {
    let pages: NetworkPages

    var body: some View {
        let state = pages.content, actions = pages.actions
        let requests = state.friendRequests
        let addable = state.online.filter { $0.summary.state != .certChanged }
        NetworkPageScaffold(place: NetworkPlace.people, pages: pages) {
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
            NetworkSplit {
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
                        PeopleGrid(groups: state.people, selected: pages.selection.friend, isBusy: state.isBusy,
                                   avatar: state.avatar,
                                   select: { select(friend: PeopleSelection.key($0)) },
                                   share: { handle, server in share(with: handle, on: server) },
                                   loadAvatar: actions.loadAvatar)
                    }
                }
            } inspector: {
                // One inspector. A form outranks the row it was opened from: the grant sheet belongs
                // to the chosen friend, and the profile editor is opened with no row chosen.
                if let server = pages.selection.grant {
                    NetworkGrantInspector(server: server, pages: pages)
                } else if state.profileServer != nil {
                    PeopleInspector(pages: pages)
                } else if let row = requests.first(where: { $0.id == pages.selection.friend }) {
                    NetworkRequestInspector(
                        title: "Friend request", serverID: row.server, serverName: row.serverName,
                        lines: [("From", row.who), ("Server", row.serverName)]
                            + (row.waiting.map { [(label: "Waiting", value: NetworkSpoken.duration($0))] } ?? []),
                        note: "Friends see each other’s presence and can ask for access. Declining refuses this request; \(row.who) can ask again.",
                        close: { select(friend: nil) })
                } else if let found = PeopleSelection.person(pages.selection.friend, in: state.people) {
                    PeoplePersonInspector(person: found.person, group: found.group, pages: pages,
                                          share: { share(with: found.person.handle, on: found.group.server.id) },
                                          close: { select(friend: nil) })
                        // Another person is another inspector: "Show all" does not carry over.
                        .id(found.person.id)
                        // In a narrow window the inspector is under the friends: choosing shows it.
                        .shellRevealed("people-person-\(found.person.id)")
                } else if PeopleSelection.isPerson(pages.selection.friend) {
                    // A link, or a friend who has gone: said, never swapped for "You and your network".
                    let named = PeopleSelection.named(pages.selection.friend, servers: state.servers.map(\.id))
                    PeopleUnlistedPerson(handle: named?.handle, serverID: named?.server,
                                         serverName: named.flatMap { named in state.servers.first { $0.id == named.server }?.name },
                                         close: { select(friend: nil) })
                        .id(pages.selection.friend)
                } else {
                    PeopleInspector(pages: pages)
                }
            }
        }
    }
}

private extension PeoplePage {
    /// Chooses a row, or none. Choosing replaces what the inspector shows: a grant sheet or a
    /// profile editor opened before it is put away, so no form outlives the row it was for.
    func select(friend id: String?) {
        if id != nil, pages.content.profileServer != nil { pages.actions.close() }
        pages.actions.select(PeoplePage.selection(pages.selection, choosing: id))
    }

    /// Share from a friend's row or inspector: the friend becomes the selection, then the grant
    /// sheet opens for them, so the form in the inspector belongs to the highlighted row.
    func share(with handle: String, on server: String) {
        let person = pages.content.people.first { $0.server.id == server }?.people.first { $0.handle == handle }
        select(friend: person.map(PeopleSelection.key))
        pages.actions.share(server, handle, nil)
    }
}

extension PeoplePage {
    /// The selection after a row is chosen (or none): the one row, and no grant sheet left open.
    static func selection(_ current: NetworkPagesSelection, choosing id: String?) -> NetworkPagesSelection {
        var next = current
        next.friend = id
        next.grant = nil
        return next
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
