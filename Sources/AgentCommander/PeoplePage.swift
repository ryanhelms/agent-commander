import SwiftUI

// ATOMIC LEVEL: Values, organisms and the page (People).
// Who wants to be a friend and your friends on each server, at the page's full width. A request,
// a person, your profile, the activity feed, the grant sheet and the page's composers open on
// demand in its trailing aside (`pageAside`). The friend row, the identity band, the activity band
// and the profile editor are the tray's, used as they are; the request table and the grid are the
// main window's.
//
// A chosen friend opens on the detail Needs you, Directory and Shared use (`ReviewRowOpening`,
// `ReviewRowReturn`, `ObjectDetailBar`): in the page's aside, or over the page when the person
// chose Full (`ReviewDetailLayout`), per person. The window's selection
// (`NetworkPagesSelection.friend`) stays the one selection, so a link and the router open the same
// person. `PeopleReviewStore` holds only how each person is shown and the row focus returns to.
//
//   PeopleSelection        the one row the inspector shows: a friend request or a person
//   PeopleReviewStore      each person's mode and the row focus returns to, for this launch
//   PeopleReview           the open person of the page, and the person's link
//   PeopleActivityLine     what one person did, in words, without their name or an ID
//   PeoplePersonCell       one friend in the grid, opened into the detail (molecule)
//   PeopleRequestTable     friend requests, with Accept and Decline (organism)
//   PeopleGrid             friends grouped by server, several to a line, or one in the compact list (organism)
//   PeopleDetail           the open person's frame: bar, name and server, body, actions (organism)
//   PeoplePersonInspector  the chosen friend: who they are, what they did lately, Share (organism)
//   PeopleUnlistedPerson   a person the selection names whom no list holds: Looking, then Not found (organism)
//   PeopleAside            what the aside shows, from the open thing that wins (value)
//   PeopleInspector        you on each server, or the profile editor (organism)
//   PeopleActivityInspector  the activity feed with its filters (organism)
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

/// How each person was last shown and the row focus returns to, for this launch, as
/// `NetworkWorkReviewStore` keeps the work pages': never written to disk and never sent. Which
/// person is open is the window's selection, never this store. Keys are `PeopleSelection.key`, so
/// someone on two servers has a choice on each.
@Observable @MainActor
final class PeopleReviewStore {
    /// The state of this launch's window.
    static let launch = PeopleReviewStore()

    /// Needs you's own review state, for its modes and its return. Its open item is only ever the
    /// person being set or closed: the page reads the open person from the selection.
    private(set) var review = NeedsYouReviewState()

    init() {}

    /// How a person is shown: as last chosen for them, otherwise beside the list.
    func mode(for key: String) -> NeedsYouReviewMode { review.mode(for: key) }

    /// The row keyboard focus goes back to once the detail closes. Its token changes with each close.
    var returnTo: NeedsYouReviewState.Return? { review.returnTo }

    /// Sets how one person is shown. No one else's choice changes.
    func setMode(_ mode: NeedsYouReviewMode, for key: String) {
        var next = review
        next.open(key)
        next.setMode(mode)
        review = next
    }

    /// Names the row focus returns to after a person closes: their own row when it is still
    /// listed, otherwise the first person, otherwise none.
    ///   rows   the person keys in the order shown
    func close(_ key: String, rows: [String]) {
        var next = review
        next.open(key)
        next.close(rows: rows)
        review = next
    }
}

/// The open person of the page, as it is drawn.
enum PeopleReviewSubject: Equatable {
    /// A friend the lists hold, by `PeopleSelection.key`.
    case listed(String)
    /// A person the selection names whom no list holds: a link that arrived first, or someone gone.
    case unlisted(String)

    var key: String {
        switch self {
        case .listed(let key), .unlisted(let key): key
        }
    }
}

enum PeopleReview {
    /// The person open in the detail, or nil while none is. The selection names a person, and no
    /// form outranks them: the grant sheet and the profile editor are the page's inspector, so
    /// while either is open the page shows, and closing it shows the same person again.
    static func subject(_ selection: NetworkPagesSelection, people: [MultiplayerFriendGroup],
                        hasProfile: Bool) -> PeopleReviewSubject? {
        guard let key = selection.friend, PeopleSelection.isPerson(key), selection.grant == nil, !hasProfile else { return nil }
        return PeopleSelection.person(key, in: people) == nil ? .unlisted(key) : .listed(key)
    }

    /// The person keys in the order the grid shows them: the rows focus can return to.
    static func rows(_ people: [MultiplayerFriendGroup]) -> [String] {
        people.flatMap(\.people).map(PeopleSelection.key)
    }

    /// The request that opens a person: the Command the router and the codec share.
    static func request(handle: String, on server: String) -> CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.people, server: server, item: .person(handle: handle))
    }

    /// A person's link, exactly as the codec writes it. Nil when a value can't be linked: no link
    /// is then offered.
    static func link(handle: String, on server: String) -> String? {
        CommanderLinkCodec.url(for: request(handle: handle, on: server))?.absoluteString
    }

    static func copy(_ text: String) { NetworkSharingReview.copy(text) }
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
/// them, with the row itself a button that opens the person, and Share beside it. The row button
/// takes the keyboard back when the detail closes, Space and Return open it, and its menu copies
/// the person's link. Share stays its own button.
struct PeoplePersonCell: View {
    let person: MultiplayerContactEntry
    let avatar: Data?
    let canShare: Bool
    let isBusy: Bool
    var isSelected = false
    /// The grid's row focus. Nil leaves the row out of focus return.
    var focus: NeedsYouRowFocus? = nil
    /// Copies the link that opens the person. Nil offers no link.
    var copyLink: (() -> Void)? = nil
    /// Opens the person. Nil draws the row as text.
    var select: (() -> Void)? = nil
    let share: () -> Void

    var body: some View {
        HStack(spacing: Space.s) {
            if let select {
                Button(action: select) { who }
                    .buttonStyle(.plain)
                    // Only the row button: Share stays its own VoiceOver element and Tab stop.
                    .modifier(ReviewRowOpening(id: PeopleSelection.key(person), spoken: spoken,
                                               identifier: "people-person-open-\(person.id)", isSelected: isSelected,
                                               help: "Show who they are and what they did lately",
                                               copyTitle: "Copy Link to Person", focus: focus, open: select, copyLink: copyLink))
                    .accessibilityHint(isSelected ? "Shown in the details" : "Shows who they are and what they did lately")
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

/// Friends by server. Each server is a heading line, then its friends in as many columns as fit:
/// one, in the compact list beside an open person. The grid owns its rows' focus and returns it to
/// a person's row when their detail closes.
struct PeopleGrid: View {
    @Environment(\.theme) private var theme
    let groups: [MultiplayerFriendGroup]
    /// The person in the inspector, as `PeopleSelection.key`.
    var selected: String? = nil
    let isBusy: Bool
    let avatar: (_ handle: String, _ server: String) -> Data?
    /// One friend to a line, for the column beside the open person.
    var compact = false
    /// The row keyboard focus goes back to when the detail closes, by person key.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The selected row is kept in view: the list beside an open person.
    var revealsSelected = false
    /// Copies the link that opens a person. Nil offers no link.
    var copyLink: ((MultiplayerContactEntry) -> Void)? = nil
    /// Shows a person in the inspector. Nil leaves the rows as text.
    var select: ((MultiplayerContactEntry) -> Void)? = nil
    let share: (_ handle: String, _ server: String) -> Void
    let loadAvatar: (_ handle: String, _ server: String) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private var columns: [GridItem] {
        compact ? [GridItem(.flexible(), alignment: .leading)]
            : [GridItem(.adaptive(minimum: NetworkLayout.personCell), spacing: Space.l, alignment: .leading)]
    }

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        grid(focus)
            .modifier(ReviewRowReturn(returnTo: returnTo, rows: PeopleReview.rows(groups),
                                      selectedID: PeopleSelection.isPerson(selected) ? selected : nil, focus: focus))
    }

    /// The open row, and the row a closed detail returns to, are brought into view.
    private func reveal(_ person: MultiplayerContactEntry) -> String? {
        let key = PeopleSelection.key(person)
        if revealsSelected && key == selected { return "people-person-open-\(person.id)" }
        if let returnTo, returnTo.id == key { return "people-person-return-\(person.id)-\(returnTo.token)" }
        return nil
    }

    private func grid(_ focus: NeedsYouRowFocus) -> some View {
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
                    LazyVGrid(columns: columns, alignment: .leading, spacing: 0) {
                        ForEach(group.people) { person in
                            PeoplePersonCell(person: person, avatar: avatar(person.handle, person.server),
                                             canShare: group.canShare, isBusy: isBusy,
                                             isSelected: PeopleSelection.key(person) == selected,
                                             focus: focus, copyLink: copyLink.map { copy in { copy(person) } },
                                             select: select.map { select in { select(person) } }) {
                                share(person.handle, group.server.id)
                            }
                            .accessibilityIdentifier("people-person-\(person.id)")
                            .modifier(NeedsYouRowReveal(id: reveal(person)))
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

/// The open person's frame. Its first row is the way back, how the person is shown, their link and
/// close; then what the network is doing, the person's name over their server with their state,
/// the body, and the actions at the foot. Beside the list or as a full view it is the same
/// organism; only its measure changes.
struct PeopleDetail<Content: View, Footer: View>: View {
    @Environment(\.theme) private var theme
    let title: String
    let serverID: String?
    let serverName: String?
    var state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil
    /// One line of context at the foot, beside the actions.
    var note: String? = nil
    /// The person's link. Nil offers none.
    let link: String?
    let chrome: NetworkSharingChrome
    /// The network's own alert is drawn here too: the page is under the open person.
    var pages: NetworkPages? = nil
    @ViewBuilder var content: Content
    @ViewBuilder var footer: Footer
    @AccessibilityFocusState private var titleFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: "person", heading: "Details", shown: chrome.shown, mode: chrome.mode,
                            offersAside: chrome.offersAside, link: link, backTitle: NetworkPlace.title(NetworkPlace.people),
                            close: chrome.close, setMode: chrome.setMode, copy: chrome.copy)
            ThemeRule()
            if let pages, let band = alert(pages) {
                band.padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
                ThemeRule()
            }
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    head
                    ThemeRule()
                    content
                }
                .frame(maxWidth: chrome.shown == .full ? NeedsYouReviewLayout.measure : .infinity, alignment: .topLeading)
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            if Footer.self != EmptyView.self || note != nil {
                ThemeRule()
                HStack(spacing: Space.s) {
                    if let note {
                        Text(note).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 0)
                    footer
                }
                .padding(.horizontal, theme.space.sectionInset)
                .padding(.vertical, Space.s)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(theme.surface.footerFill.color)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.surface.panelFill.style)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Details of \(title)")
        // VoiceOver lands on the person's name. The keyboard stays where it was.
        .onAppear { titleFocused = true }
    }

    /// The person's name and the server their row is on, as the inspector's header drew them.
    private var head: some View {
        HStack(alignment: .center, spacing: Space.s) {
            if let serverID { MultiplayerSwatch(color: MultiplayerTheme.swatch(for: serverID)) }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader).accessibilityFocused($titleFocused)
                if let serverName, !serverName.isEmpty {
                    Text(serverName).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
            }
            Spacer(minLength: Space.s)
            if let state { MultiplayerStateLabel(lamp: state.lamp, text: state.text, tone: state.tone) }
        }
        .padding(.horizontal, theme.space.sectionInset)
        .frame(minHeight: theme.space.tabHeight + Space.s)
    }

    /// What the network is doing now, why its last action failed, or what it last confirmed.
    private func alert(_ pages: NetworkPages) -> ShellAlertBand? {
        let state = pages.content
        if let working = state.working { return ShellAlertBand(kind: .progress, text: working) }
        if let failure = state.failure { return ShellAlertBand(kind: .failure, text: failure, dismiss: pages.actions.dismissFailure) }
        if let notice = state.notice { return ShellAlertBand(kind: .success, text: notice, dismiss: pages.actions.dismissNotice) }
        return nil
    }
}

extension PeopleDetail where Footer == EmptyView {
    init(title: String, serverID: String?, serverName: String?,
         state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil, note: String? = nil,
         link: String?, chrome: NetworkSharingChrome, pages: NetworkPages? = nil, @ViewBuilder content: () -> Content) {
        self.init(title: title, serverID: serverID, serverName: serverName, state: state, note: note, link: link,
                  chrome: chrome, pages: pages, content: content) { EmptyView() }
    }
}

/// The chosen friend: the name over the server with their presence, then their handle, status and
/// other servers, what they did lately, and Share as the one action.
struct PeoplePersonInspector: View {
    @Environment(\.theme) private var theme
    let person: MultiplayerContactEntry
    let group: MultiplayerFriendGroup
    let pages: NetworkPages
    let chrome: NetworkSharingChrome
    let share: () -> Void

    /// The lines shown before "Show all".
    static let preview = 6
    @State private var showsAll = false

    var body: some View {
        let state = pages.content
        let events = PeopleActivityLine.events(for: person, in: state.activity)
        PeopleDetail(title: person.title, serverID: person.server, serverName: group.server.displayName,
                     state: (person.presence.lamp, person.presence.title, .neutral),
                     note: group.canShare ? nil : "Add a resource on this server before you share.",
                     link: PeopleReview.link(handle: person.handle, on: person.server), chrome: chrome, pages: pages) {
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
    let chrome: NetworkSharingChrome
    @State private var isSettled = false

    var body: some View {
        PeopleDetail(title: handle?.multiplayerDisplay ?? "Person", serverID: serverID, serverName: serverName,
                     state: isSettled ? (.off, "Not found", .neutral) : (.waiting, "Looking", .neutral),
                     link: handle.flatMap { handle in serverID.flatMap { PeopleReview.link(handle: handle, on: $0) } },
                     chrome: chrome) {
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

/// What the People aside shows, from the open thing that wins. The model's own (the grant sheet, a
/// composer, the profile editor, a friend request) wins over the panel the page opened itself.
/// A chosen person is the page's review, not one of these: it shows when none of them wins.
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
///
/// A friend's row opens them here: in the page's aside, or over the page when the person chose
/// Full, per person. Back, the close button and Escape close the person and return the keyboard to
/// their row, where Space opens them again. A friend request, the grant sheet, the profile editor
/// and the composers take the same aside; the activity feed has its own.
struct PeoplePage: View {
    let pages: NetworkPages
    /// How each person is shown and the row focus returns to.
    var store: PeopleReviewStore = .launch
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = PeopleReview.copy

    /// The panel opened from the header: you on each server, or the activity feed.
    @State private var panel: PeopleAside.Panel?

    /// The width key of the People aside: friend requests, a person, your profile, the grant sheet
    /// and the page's composers share it.
    static let asideKey = "network.people.detail"
    /// The width key of the activity feed's aside.
    static let activityAsideKey = "network.people.activity"

    var body: some View {
        let state = pages.content
        let subject = PeopleReview.subject(pages.selection, people: state.people, hasProfile: state.profileServer != nil)
        let aside = resolveAside(subject)
        // Full, when the person chose it, covers the page; otherwise the person lies in the aside.
        // Anything the model opens (a composer, the grant sheet) takes the aside over either.
        ReviewDetailLayout(mode: subject != nil && aside == nil && subject.map { store.mode(for: $0.key) } == .full ? .full : nil) {
            page(subject: subject, aside: aside)
        } list: {
            EmptyView()
        } detail: { _, _ in
            if let subject { detail(subject, shown: .full) }
        }
    }

    /// What the aside shows. A person open beside the page shows when none of the model's own wins,
    /// and over the page's own panel, which choosing a person puts away.
    private func resolveAside(_ subject: PeopleReviewSubject?) -> PeopleAside? {
        let state = pages.content
        return PeopleAside.resolve(grant: pages.selection.grant,
                                   composer: NetworkComposerPanel.isShown(pages) ? pages.selection.composer : nil,
                                   editingProfile: state.profileServer != nil,
                                   friendRequest: state.friendRequests.first(where: { $0.id == pages.selection.friend })?.id,
                                   panel: subject == nil ? panel : nil)
    }

    /// The friends online, counted once across servers.
    private var available: Int {
        let state = pages.content
        return state.friendsAvailable ?? state.people.reduce(0) { $0 + $1.onlineCount }
    }

    /// The open person, beside the page or Full. The aside fits at every width, so Beside is always offered.
    private func detail(_ subject: PeopleReviewSubject, shown: NeedsYouReviewMode) -> some View {
        detail(subject, chrome: NetworkSharingChrome(shown: shown, mode: store.mode(for: subject.key), offersAside: true,
                                                     close: { close(subject.key) },
                                                     setMode: { store.setMode($0, for: subject.key) }, copy: copy))
    }

    @ViewBuilder private func detail(_ subject: PeopleReviewSubject, chrome: NetworkSharingChrome) -> some View {
        let state = pages.content
        if case .listed(let key) = subject, let found = PeopleSelection.person(key, in: state.people) {
            PeoplePersonInspector(person: found.person, group: found.group, pages: pages, chrome: chrome,
                                  share: { share(with: found.person.handle, on: found.group.server.id) })
                // Another person is another inspector: "Show all" does not carry over.
                .id(found.person.id)
        } else {
            // A link, or a friend who has gone: said, never swapped for "You and your network".
            let named = PeopleSelection.named(subject.key, servers: state.servers.map(\.id))
            PeopleUnlistedPerson(handle: named?.handle, serverID: named?.server,
                                 serverName: named.flatMap { named in state.servers.first { $0.id == named.server }?.name },
                                 chrome: chrome)
                .id(subject.key)
        }
    }

    private func page(subject: PeopleReviewSubject?, aside: PeopleAside?) -> some View {
        let state = pages.content, actions = pages.actions
        let requests = state.friendRequests
        let addable = state.online.filter { $0.summary.state != .certChanged }
        let person = aside == nil ? subject.flatMap { store.mode(for: $0.key) == .aside ? $0 : nil } : nil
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
                    ShellBandHeading(title: "Friends", count: "\(available) online",
                                     note: "Someone on two servers counts once.")
                    PeopleGrid(groups: state.people, selected: pages.selection.friend, isBusy: state.isBusy,
                               avatar: state.avatar, returnTo: store.returnTo, copyLink: copyLink,
                               select: { select(friend: PeopleSelection.key($0)) },
                               share: { handle, server in share(with: handle, on: server) },
                               loadAvatar: actions.loadAvatar)
                }
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            // One aside at a time; the activity feed keeps its own width.
            .pageAside(widthKey: Self.asideKey, isPresented: person != nil || (aside.map { $0 != .activity } ?? false),
                       label: person.map { PeopleSelection.person($0.key, in: state.people)?.person.title ?? "Person" } ?? label(aside)) {
                if let aside, aside != .activity {
                    content(aside, requests: requests)
                } else if let person {
                    detail(person, shown: .aside).fillsPageAside()
                }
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
    /// Closes the open person and names their row for focus to return to: theirs when still
    /// listed, otherwise the first friend. Nothing is sent.
    func close(_ key: String) {
        select(friend: nil)
        store.close(key, rows: PeopleReview.rows(pages.content.people))
    }

    func copyLink(_ person: MultiplayerContactEntry) {
        if let link = PeopleReview.link(handle: person.handle, on: person.server) { copy(link) }
    }

    /// Chooses a row, or none. Choosing replaces what the inspector shows: a grant sheet or a
    /// profile editor opened before it is put away, so no form outlives the row it was for.
    func select(friend id: String?) {
        // A row chosen from the table or the grid takes the page's own panel's place.
        if id != nil { panel = nil }
        if id != nil, pages.content.profileServer != nil { pages.actions.close() }
        pages.actions.select(PeoplePage.selection(pages.selection, choosing: id))
    }

    /// Opens a header panel. A friend request or a person open in the aside gives way to it.
    func open(_ next: PeopleAside.Panel) {
        if pages.selection.friend != nil { select(friend: nil) }
        panel = next
    }

    /// Share from a friend's row or inspector: the friend becomes the selection, then the grant
    /// sheet opens for them, so the form in the inspector belongs to the highlighted row.
    func share(with handle: String, on server: String) {
        let person = pages.content.people.first { $0.server.id == server }?.people.first { $0.handle == handle }
        select(friend: person.map(PeopleSelection.key))
        pages.actions.share(server, handle, nil)
    }
}

fileprivate extension View {
    /// A detail that scrolls on its own and keeps its actions at its foot (`PeopleDetail`), drawn
    /// in a page aside. It takes the aside's whole height and, past the aside's padding, its whole
    /// width, so the aside's own scroll view has nothing to scroll and the footer stays in view.
    func fillsPageAside() -> some View {
        containerRelativeFrame(.vertical).padding(-Space.m)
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
