import AppKit
import SwiftUI

// ATOMIC LEVEL: Values, molecules, organisms, pages (Teams, the team tools).
// Groups, Hosts, Knowledge, Directory and Admin. Each is a collection beside an inspector, like
// the network pages. The group page, the run-on-host page, the knowledge form and item page and
// the reputation page are the tray's, used as they are. The policy form is drawn again at page
// scale from the tray's own fields, because the tray's form carries its moderation fields with it.
//
// A group, a knowledge item, a host and a directory result open where they are listed, beside the table or as a full view,
// on the template the Needs you review and the network pages use (`ReviewDetailLayout`,
// `ReviewRowOpening`, `ReviewRowReturn`, `ObjectDetailBar`). Which one is open, and which version
// of an item is read, stay the window's selection; what is kept here is only how each is shown
// and the row the keyboard returns to. Every action keeps its intent and its confirmation.
// Knowledge shows Beside in the page's resizable trailing aside (`pageAside`) over the library at
// its full width, as the Board does; Full is over the page.
//
//   TeamsDetailTarget       one group or knowledge item, by server and ID (values)
//   TeamsDetailReviewState  each object's mode and each page's return row (values)
//   TeamsDetailReviewStore  that state for this launch
//   TeamsDetailReview       the open object of a page, a row's press, and the pasteboard (values)
//   TeamsDetailChrome       how the open object is shown and what its bar asks for (values)
//   TeamsDetailRow          a row whose cells are the one way into its object (molecule)
//   TeamsDetailUnlisted     an object nothing lists, with what was asked for (molecule)
//   TeamsGroupTable, TeamsKnowledgeTable, TeamsHostTables, TeamsDirectoryTable   the page's rows, full or compact (organisms)
//   TeamsDetailCompactList  the rows in the column beside the open object (organism)
//   TeamsDetail             the open object: bar, title, the tray's organism, actions (organism)
//   TeamsGroupsPage, TeamsHostsPage, TeamsKnowledgePage, TeamsDirectoryPage, TeamsAdminPage   pages
//   TeamsUnlistedKnowledge  an item the selection names that no library lists: Looking, then Not found (organism)
//   TeamsUnlistedHost       a host the selection names that no host list holds: Looking, then Not found (organism)
//   TeamsPolicyForm     the relay policy at page scale (organism)
//   TeamsPolicyChange   what a policy draft changes, in words (values)
//   TeamsPageView       the page for a Teams place

// MARK: - Groups

/// The groups you are in. A row is one button that opens its group: it takes the keyboard back
/// when the group closes, Space and Return open it, and its menu copies the group's link.
/// `compact` keeps the group and your role for the column beside the open group.
struct TeamsGroupTable: View {
    let rows: [TeamsGroupRow]
    let selected: String?
    var compact = false
    /// Copies the link that opens a row. Nil offers no link.
    var copyLink: ((TeamsGroupRow) -> Void)? = nil
    /// The row keyboard focus goes back to when the group closes, by row ID.
    var returnTo: NeedsYouReviewState.Return? = nil
    /// The selected row is kept in view: the list beside an open group.
    var revealsSelected = false
    let open: (TeamsGroupRow) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let name = ShellColumn(title: "group")
    private static let role = ShellColumn(title: "you are", width: 76)
    private static let members = ShellColumn(title: "members", width: 132)
    private static let server = ShellColumn(title: "server", width: NetworkLayout.serverColumn)

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.name, Self.role] : [Self.name, Self.role, Self.members, Self.server], items: rows,
                   empty: "You are in no group yet. Create one to grant things to several friends at once.") { row in
            let isSelected = row.id == selected
            TeamsDetailRow(id: row.id, spoken: Self.spoken(row), identifier: "teams-group-\(row.group.id)", isSelected: isSelected,
                           help: "Show who is in this group", copyTitle: TeamsDetailTarget.Kind.group.copyTitle, focus: focus,
                           open: { open(row) }, copyLink: copyLink.map { copy in { copy(row) } }) {
                ShellCellText(title: row.group.name.multiplayerDisplay,
                              detail: compact ? "\(row.group.memberTitle), \(row.serverName)"
                                  : row.isOwner ? "You decide who is in it" : "Owned by \(row.group.owner.multiplayerDisplay)")
                    .shellCell(Self.name)
                MultiplayerBadge(text: row.isOwner ? "Owner" : "Member", tone: row.isOwner ? .focus : .neutral)
                    .shellCell(Self.role)
                if !compact {
                    HStack(spacing: Space.xs) {
                        ForEach(row.group.members.prefix(4), id: \.self) { member in
                            MultiplayerAvatar(image: nil, name: member.multiplayerDisplay, size: 20)
                        }
                        ShellCellFigure(text: "\(row.group.members.count)")
                    }
                    .shellCell(Self.members)
                    ShellServerTag(id: row.server, name: row.serverName).shellCell(Self.server)
                }
            }
            .padding(.vertical, Space.xs)
            // The open row, and the row a closed group returns to, are brought into view.
            .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-group", row: row.id, isSelected: isSelected,
                                                                     revealsSelected: revealsSelected, returnTo: returnTo)))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(\.id), selectedID: selected, focus: focus))
    }

    static func spoken(_ row: TeamsGroupRow) -> String {
        "\(row.group.name.multiplayerDisplay), \(row.group.memberTitle), \(row.isOwner ? "you own it" : "member"), on \(row.serverName)"
    }
}

/// Teams, Groups.
///
/// A row's one action opens its group here: beside the table when both fit, otherwise as a full
/// view, chosen per group (`ReviewDetailLayout`). The group shows the tray's group page, with its
/// add, remove and delete, each naming the group it was pressed on. Closing returns the keyboard
/// to the group's row. New group stays a form in the page's inspector.
struct TeamsGroupsPage: View {
    let pages: TeamsPages
    /// How each group is shown and where focus returns: the window's, for this launch.
    var store: TeamsDetailReviewStore = .launch
    /// Puts a link on the pasteboard.
    var copy: (String) -> Void = TeamsDetailReview.copy

    var body: some View {
        let rows = pages.content.groupRows
        let open = TeamsDetailReview.subject(selected: pages.selection.group, composer: pages.selection.composer,
                                             on: TeamsPlace.groups)
        let target = open.flatMap { TeamsDetailTarget(kind: .group, key: $0) }
        ReviewDetailLayout(mode: target.map { store.state.mode(for: $0) }) {
            page(rows, open: open)
        } list: {
            TeamsDetailCompactList(place: TeamsPlace.groups, pages: pages, heading: "Groups", count: "\(rows.count)") {
                newGroup
            } table: {
                TeamsGroupTable(rows: rows, selected: open, compact: true, copyLink: copyLink, revealsSelected: true,
                                open: { press($0, open: open) })
            }
        } detail: { shown, offersAside in
            if let target {
                detail(target, chrome: TeamsDetailChrome(shown: shown, mode: store.state.mode(for: target), offersAside: offersAside,
                                                         close: { close(target, rows: rows) },
                                                         setMode: { store.state.setMode($0, for: target) }, copy: copy))
                    .id(target.key)
            }
        }
    }

    @ViewBuilder private var newGroup: some View {
        if let server = pages.content.servers.first {
            Button("New group…") { pages.send(.newGroup(server: server.id)) }.buttonStyle(ThemeButtonStyle())
                .accessibilityIdentifier("teams-new-group")
        }
    }

    private func page(_ rows: [TeamsGroupRow], open: String?) -> some View {
        TeamsPageScaffold(place: TeamsPlace.groups, pages: pages) {
            newGroup
        } content: {
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Groups", count: "\(rows.count)")
                    TeamsGroupTable(rows: rows, selected: open, copyLink: copyLink,
                                    returnTo: store.state.returnTo(on: TeamsPlace.groups), open: { press($0, open: open) })
                }
            } inspector: {
                inspector
            }
        }
    }

    /// A row was pressed. The open group's own row changes nothing.
    private func press(_ row: TeamsGroupRow, open: String?) {
        guard TeamsDetailReview.opens(row.id, shown: open) else { return }
        pages.send(.openGroup(row.id))
    }

    private func copyLink(_ row: TeamsGroupRow) {
        if let link = TeamsDetailTarget(kind: .group, server: row.server, id: row.group.id).link() { copy(link) }
    }

    /// Back, the close mark and Escape: the group's row takes the keyboard, or the first row when
    /// the group has left. Closing puts any confirmation away with it.
    private func close(_ target: TeamsDetailTarget, rows: [TeamsGroupRow]) {
        store.state.close(row: target.key, on: TeamsPlace.groups, rows: rows.map(\.id))
        pages.send(.openGroup(nil))
    }

    /// The open group: the tray's group page and its delete, or what is said once nothing lists it.
    @ViewBuilder private func detail(_ target: TeamsDetailTarget, chrome: TeamsDetailChrome) -> some View {
        let state = pages.content, key = target.key
        if let found = state.group(key) {
            let owner = found.group.isOwned(by: found.server.handle)
            let busy = pages.isRunning("group", key)
            let removing: String? = { if case .removeMember(let handle, key)? = pages.selection.confirming { return handle } else { return nil } }()
            TeamsDetail(target: target, title: found.group.name.multiplayerDisplay, serverID: found.server.id,
                        serverName: found.server.name, chrome: chrome,
                        state: owner ? (.on, "Owner", .focus) : (.off, "Member", .neutral),
                        link: target.link(), pages: pages) {
                if pages.selection.confirming == .deleteGroup(key) {
                    // The window's own second press: the tray's reads "Its 1 member lose".
                    MultiplayerBand {
                        MultiplayerInlineConfirm(message: Self.deleteQuestion(found.group),
                                                 keepTitle: "Keep group", confirmTitle: "Delete group", isBusy: busy,
                                                 onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                    }
                }
                MultiplayerGroupPage(group: found.group, handle: found.server.handle,
                                     addable: state.addable(to: found.group, on: found.server.id), isBusy: busy,
                                     confirmingDelete: false, confirmingRemoval: removing,
                                     onAdd: { pages.send(.addMember($0, group: key)) },
                                     onRemove: { pages.send(.askRemoveMember($0, group: key)) },
                                     onConfirmRemove: { _ in pages.send(.confirm) },
                                     onCancelDelete: { pages.send(.cancelConfirmation) },
                                     onConfirmDelete: { pages.send(.confirm) })
            } footer: {
                if owner {
                    Button("Delete group…") { pages.send(.askDeleteGroup(key)) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .danger))
                        .disabled(busy || pages.selection.confirming == .deleteGroup(key))
                }
            }
        } else {
            // Deleted, or you left it, while it was open: said until it is closed.
            let server = state.server(target.server)
            TeamsDetail(target: target, title: "Group", serverID: server?.id, serverName: server?.name ?? "", chrome: chrome,
                        state: (.off, "No longer listed", .neutral), link: nil, pages: pages) {
                TeamsDetailUnlisted(text: Self.goneText(serverName: server?.name), facts: target.facts)
            }
        }
    }

    /// What the page's inspector holds: the New group form, or what choosing a row does.
    @ViewBuilder private var inspector: some View {
        let state = pages.content
        if case .group(let server)? = pages.selection.composer {
            NetworkInspector(title: "New group", serverID: server, serverName: state.serverName(server),
                             note: "You own it and add friends to it.", close: { pages.send(.closeComposer) }) {
                TeamsFormBand(refusal: state.refusal) {
                    MultiplayerBand {
                        VStack(alignment: .leading, spacing: Space.m) {
                            if state.servers.count > 1 {
                                MultiplayerField(label: "Server") {
                                    MultiplayerMenuField(label: "Server", placeholder: "Choose a server",
                                                         options: state.servers.map { ($0.id, $0.name) },
                                                         selection: Binding(get: { server }, set: { pages.send(.newGroup(server: $0)) }))
                                }
                            }
                            MultiplayerField(label: "Name", hint: "Members see this name.") {
                                MultiplayerTextField(label: "Group name", placeholder: "Relay crew", text: pages.drafts.groupName)
                                    .onSubmit { pages.send(.createGroup) }
                            }
                        }
                    }
                }
            } footer: {
                Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
                Button("Create group") { pages.send(.createGroup) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(pages.drafts.wrappedValue.groupName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                              || pages.isRunning("composer", server))
            }
        } else {
            // The open group is drawn once, in the detail over the page, never here as well.
            NetworkInspectorNote(text: "Choose a group to see who is in it. You can add friends to a group you own.")
        }
    }
}

extension TeamsGroupsPage {
    /// "Its 1 member loses every grant", "Its 3 members lose every grant".
    static func deleteQuestion(_ group: MultiplayerGroup) -> String {
        "Delete \(group.name.multiplayerDisplay)? Its \(group.memberTitle) \(group.members.count == 1 ? "loses" : "lose") every grant made to the group."
    }

    /// What the open group says once no list holds it. The same words whatever the reason.
    static func goneText(serverName: String?) -> String {
        guard let serverName else {
            return "None of your servers is the one this group was on. Add the server under Servers to see its groups again."
        }
        return "\(serverName) no longer lists this group for you. It may have been deleted, or you are no longer in it."
    }
}

// MARK: - Hosts

/// The hosts you lend and the hosts friends lend you, as two bands of one list: the keyboard
/// moves through both, and a closed host gives it back to its own row in either band. A row's
/// cells are the one way into its host; its verb (Share…, Run, Request) stays a button of its own.
/// `compact` keeps the host and its access for the column beside the open host, without verbs.
struct TeamsHostTables: View {
    @Environment(\.theme) private var theme
    let lent: [TeamsHostRow]
    let offered: [TeamsOfferedHostRow]
    let selected: String?
    var compact = false
    /// Copies the link that opens a row, by row ID. Nil offers no link.
    var copyLink: ((String) -> Void)? = nil
    var returnTo: NeedsYouReviewState.Return? = nil
    var revealsSelected = false
    /// Opens a row's host, by row ID.
    let open: (String) -> Void
    let share: (TeamsHostRow) -> Void
    let request: (TeamsOfferedHostRow) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let host = ShellColumn(title: "host")
    private static let commands = ShellColumn(title: "enrolled commands")
    private static let grants = ShellColumn(title: "grants", width: 52, alignment: .trailing)
    private static let access = ShellColumn(title: "access", width: 88)
    private static let verbs: CGFloat = 72

    /// Every row in the order shown: what you lend, then what friends lend.
    static func rows(lent: [TeamsHostRow], offered: [TeamsOfferedHostRow]) -> [String] { lent.map(\.id) + offered.map(\.id) }

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        VStack(alignment: .leading, spacing: compact ? Space.m : theme.space.sectionGap) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "You lend", count: "\(lent.count)",
                                 note: compact ? nil : "Nothing runs on your Mac except these commands.")
                ShellTable(columns: compact ? [Self.host, Self.grants] : [Self.host, Self.commands, Self.grants],
                           trailing: compact ? 0 : Self.verbs, items: lent,
                           empty: "You lend no host. Enroll a command in agentctl to lend this Mac.") { row in
                    lentRow(row, focus: focus)
                }
            }
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Friends lend", count: "\(offered.count)",
                                 note: compact ? nil : "Each run follows the owner’s grant and approval.")
                ShellTable(columns: compact ? [Self.host, Self.access] : [Self.host, Self.commands, Self.access],
                           trailing: compact ? 0 : Self.verbs, items: offered,
                           empty: "No friend lends a host on your servers.") { row in
                    offeredRow(row, focus: focus)
                }
            }
        }
        // One return for both bands: a row that left gives the keyboard to the first row of the list.
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: Self.rows(lent: lent, offered: offered), selectedID: selected, focus: focus))
    }

    private func hostCell(_ name: String, detail: [String], tone: Tone) -> some View {
        HStack(spacing: Space.s) {
            MultiplayerMark(symbol: "cpu", tone: tone, size: 22)
            ShellCellText(title: name.multiplayerDisplay, detail: detail.filter { !$0.isEmpty }.map(\.multiplayerDisplay).joined(separator: ", "))
        }
    }

    private func lentRow(_ row: TeamsHostRow, focus: NeedsYouRowFocus) -> some View {
        let isSelected = row.id == selected
        return TeamsDetailRow(id: row.id, spoken: Self.spoken(row), identifier: "teams-lent-host-\(row.host.id)", isSelected: isSelected,
                              help: "Show its enrolled commands", copyTitle: TeamsDetailTarget.Kind.host.copyTitle, focus: focus,
                              open: { open(row.id) }, copyLink: copyLink.map { copy in { copy(row.id) } },
                              trailing: compact ? 0 : Self.verbs) {
            hostCell(row.host.name, detail: [row.host.environment, row.serverName], tone: .focus).shellCell(Self.host)
            if !compact {
                ShellCellText(title: row.host.commands.map(\.name.multiplayerDisplay).joined(separator: ", "), isData: true)
                    .shellCell(Self.commands)
            }
            ShellCellFigure(text: "\(row.host.grants)").shellCell(Self.grants)
        } verbs: {
            MultiplayerVerbStrip(verbs: [
                MultiplayerRowVerb(id: "share", title: "Share…", hint: "Opens the share sheet for \(row.host.name.multiplayerDisplay)",
                                   action: { share(row) })
            ])
        }
        .padding(.vertical, Space.xs)
        .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-host", row: row.id, isSelected: isSelected,
                                                                 revealsSelected: revealsSelected, returnTo: returnTo)))
    }

    private func offeredRow(_ row: TeamsOfferedHostRow, focus: NeedsYouRowFocus) -> some View {
        let entry = row.entry, usable = entry.canRunOnHost, isSelected = row.id == selected
        let last = row.run.map { "Last run: exit \($0.exitCode), \(MultiplayerPlural.count($0.seconds, "second"))" }
        return TeamsDetailRow(id: row.id, spoken: Self.spoken(row, last: last), identifier: "teams-host-\(entry.id)",
                              isSelected: isSelected, help: "Show what you can run on it",
                              copyTitle: TeamsDetailTarget.Kind.host.copyTitle, focus: focus,
                              open: { open(row.id) }, copyLink: copyLink.map { copy in { copy(row.id) } },
                              trailing: compact ? 0 : Self.verbs) {
            hostCell(entry.name, detail: [entry.owner] + (entry.capabilities?.environments ?? []), tone: usable ? .working : .neutral)
                .shellCell(Self.host)
            if !compact {
                ShellCellText(title: row.commands.isEmpty ? "not published" : row.commands.map(\.multiplayerDisplay).joined(separator: ", "),
                              detail: last, isData: true, detailTone: row.run.map { $0.succeeded ? .working : .failure } ?? .neutral)
                    .shellCell(Self.commands)
            }
            MultiplayerStateLabel(lamp: usable ? .on : .off, text: usable ? "Granted" : "Offered", tone: usable ? .working : .neutral)
                .shellCell(Self.access)
        } verbs: {
            if row.isRunning {
                MultiplayerSpinner().accessibilityLabel("In progress")
            } else if usable {
                MultiplayerVerbStrip(verbs: [
                    MultiplayerRowVerb(id: "run", title: "Run", isPrimary: true, hint: "Opens the commands you can run on \(entry.name.multiplayerDisplay)",
                                       action: { open(row.id) })
                ])
            } else {
                MultiplayerVerbStrip(verbs: [
                    MultiplayerRowVerb(id: "request", title: "Request", hint: "Asks \(entry.owner.multiplayerDisplay) for access",
                                       action: { request(row) })
                ])
            }
        }
        .padding(.vertical, Space.xs)
        .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-host", row: row.id, isSelected: isSelected,
                                                                 revealsSelected: revealsSelected, returnTo: returnTo)))
    }

    static func spoken(_ row: TeamsHostRow) -> String {
        "\(row.host.name.multiplayerDisplay), \(MultiplayerPlural.count(row.host.commands.count, "command")), \(MultiplayerPlural.count(row.host.grants, "grant"))"
    }

    static func spoken(_ row: TeamsOfferedHostRow, last: String?) -> String {
        let entry = row.entry
        return "\(entry.name.multiplayerDisplay), \(entry.owner.multiplayerDisplay), \(entry.canRunOnHost ? "you can run on it" : "not granted")\(NetworkSpoken.suffix(last))"
    }
}

/// Teams, Hosts.
///
/// A row's one action opens its host here: beside the list when both fit, otherwise as a full
/// view, chosen per host. A friend's host shows its run form, which keeps its draft while the
/// host is open; yours shows its enrolled commands. Run, Request access and Share… keep their
/// intents. However the host closes (Back, the close mark, Escape or the run form's own Cancel),
/// the keyboard goes back to its row.
struct TeamsHostsPage: View {
    let pages: TeamsPages
    var store: TeamsDetailReviewStore = .launch
    var copy: (String) -> Void = TeamsDetailReview.copy

    var body: some View {
        let state = pages.content
        let open = TeamsDetailReview.subject(selected: pages.selection.host, composer: pages.selection.composer, on: TeamsPlace.hosts)
        let target = open.flatMap { TeamsDetailTarget(kind: .host, key: $0) }
        let rows = TeamsHostTables.rows(lent: state.hostRows, offered: state.offeredHostRows)
        ReviewDetailLayout(mode: target.map { store.state.mode(for: $0) }) {
            TeamsPageScaffold(place: TeamsPlace.hosts, pages: pages) {
                NetworkSplit {
                    tables(open: open, compact: false)
                } inspector: {
                    // The open host is drawn once, in the detail over the page, never here as well.
                    NetworkInspectorNote(text: "Choose a host. On a friend’s host you choose an enrolled command, run it and read the end of its output.")
                }
            }
        } list: {
            TeamsDetailCompactList(place: TeamsPlace.hosts, pages: pages, heading: "Hosts", count: "\(rows.count)") {
                EmptyView()
            } table: {
                tables(open: open, compact: true)
            }
        } detail: { shown, offersAside in
            if let target {
                detail(target, chrome: TeamsDetailChrome(shown: shown, mode: store.state.mode(for: target), offersAside: offersAside,
                                                         close: { pages.send(.openHost(nil)) },
                                                         setMode: { store.state.setMode($0, for: target) }, copy: copy))
                    .id(target.key)
            }
        }
        // Every way the open host closes names the row the keyboard returns to: the bar's, and the
        // run form's own Cancel, which clears the selection itself.
        .onChange(of: pages.selection.host) { old, new in
            guard let old, new == nil else { return }
            store.state.close(row: old, on: TeamsPlace.hosts, rows: rows)
        }
    }

    private func tables(open: String?, compact: Bool) -> some View {
        let state = pages.content
        return TeamsHostTables(lent: state.hostRows, offered: state.offeredHostRows, selected: open, compact: compact,
                               copyLink: copyLink, returnTo: compact ? nil : store.state.returnTo(on: TeamsPlace.hosts),
                               revealsSelected: compact,
                               open: { press($0, open: open) },
                               share: { pages.send(.shareHost(resource: $0.host.id, server: $0.server)) },
                               request: { pages.send(.requestHost(resource: $0.entry.id, server: $0.server)) })
    }

    /// A row or its Run was pressed. The open host's own row changes nothing: opening it again
    /// would start its run form over.
    private func press(_ row: String, open: String?) {
        guard TeamsDetailReview.opens(row, shown: open) else { return }
        pages.send(.openHost(row))
    }

    private func copyLink(_ row: String) {
        if let link = TeamsDetailTarget(kind: .host, key: row)?.link() { copy(link) }
    }

    /// The open host: a friend's run form, or your enrolled commands, or what is said once no list
    /// holds it.
    @ViewBuilder private func detail(_ target: TeamsDetailTarget, chrome: TeamsDetailChrome) -> some View {
        let state = pages.content, key = target.key
        if let found = state.offeredHost(key), let host = pages.host {
            // The network model's own host: it keeps the draft and shows the run's exit code and output.
            TeamsDetail(target: target, title: "Run on \(found.entry.name.multiplayerDisplay)", serverID: found.server.id,
                        serverName: found.server.name, chrome: chrome, state: Self.access(found.entry), link: target.link(),
                        pages: pages) {
                host(.hostRun(resource: key))
            }
        } else if let found = state.offeredHost(key) {
            let entry = found.entry, running = pages.isRunning("host", key)
            TeamsDetail(target: target, title: "Run on \(entry.name.multiplayerDisplay)", serverID: found.server.id,
                        serverName: found.server.name, chrome: chrome, state: Self.access(entry),
                        note: running ? "Running on \(entry.owner.multiplayerDisplay)’s Mac…" : "The output’s last 64 KB comes back.",
                        link: target.link(), pages: pages) {
                MultiplayerHostRunPage(draft: pages.drafts.hostRun, entry: entry, reply: running ? nil : state.hostRuns[key])
            } footer: {
                if running {
                    MultiplayerSpinner().accessibilityLabel("In progress")
                } else if entry.canRunOnHost {
                    Button("Run") { pages.send(.runHost(resource: entry.id, server: found.server.id)) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(!pages.drafts.wrappedValue.hostRun.canSend)
                        .accessibilityIdentifier("teams-run-host")
                } else {
                    Button("Request access") { pages.send(.requestHost(resource: entry.id, server: found.server.id)) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                }
            }
        } else if let found = state.host(key) {
            TeamsDetail(target: target, title: found.host.name.multiplayerDisplay, serverID: found.server.id,
                        serverName: found.server.name, chrome: chrome,
                        note: MultiplayerPlural.count(found.host.grants, "grant"), link: target.link(), pages: pages) {
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: 2) {
                        MultiplayerBandHeading(title: "Enrolled commands", count: "\(found.host.commands.count)") { EmptyView() }
                        ForEach(Array(found.host.commands.enumerated()), id: \.element.id) { index, command in
                            if index > 0 { ThemeRule() }
                            HStack(spacing: Space.s) {
                                Text(command.name.multiplayerDisplay).font(MultiplayerTheme.data).foregroundStyle(MultiplayerTheme.foreground)
                                    .lineLimit(1).textSelection(.enabled)
                                Spacer(minLength: Space.s)
                                if !command.environment.isEmpty { MultiplayerBadge(text: command.environment.multiplayerDisplay) }
                                MultiplayerBadge(text: command.allowArgs ? "Takes arguments" : "Fixed arguments",
                                                 tone: command.allowArgs ? .attention : .neutral)
                            }
                            .frame(minHeight: 30)
                            .accessibilityElement(children: .combine)
                        }
                        Text("Each is a fixed argument array with a working directory. A friend with a grant chooses one by name.")
                            .font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                            .padding(.top, Space.s)
                    }
                }
            } footer: {
                Button("Share…") { pages.send(.shareHost(resource: found.host.id, server: found.server.id)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
            }
        } else {
            // A link that arrived before the saved servers or their host lists, a host that is
            // gone or hidden, or one that stopped being lent while it was open: looked for, then
            // said to be missing, with the link's own IDs and nothing else.
            let server = state.server(target.server)
            TeamsUnlistedHost(target: target, serverID: server?.id, serverName: server?.name, chrome: chrome, pages: pages)
        }
    }

    /// A friend's host: granted to you, or only offered.
    static func access(_ entry: MultiplayerDirectoryEntry) -> (lamp: MultiplayerLamp.Kind, text: String, tone: Tone) {
        entry.canRunOnHost ? (.on, "Granted", .working) : (.off, "Offered", .neutral)
    }
}

/// A host the selection names that no host list holds: a link that arrived before the saved
/// servers or their lists, or a host that is gone or not lent to this person. It looks while the
/// lists have time to arrive, then says nothing lists it, as Knowledge does for an item. It offers
/// no link, no Run, no Share… and no Request access, and nothing is read for it; when a list holds
/// the host, the host's own detail takes its place.
struct TeamsUnlistedHost: View {
    let target: TeamsDetailTarget
    /// The saved server the link names. Nil while servers are still arriving, or when none is it.
    let serverID: String?
    let serverName: String?
    var grace: Duration = CockpitPresentationState.needsYouLinkGrace
    let chrome: TeamsDetailChrome
    var pages: TeamsPages? = nil
    @State private var isSettled = false

    var body: some View {
        TeamsDetail(target: target, title: "Host", serverID: serverID, serverName: serverName ?? "", chrome: chrome,
                    state: isSettled ? (.off, "Not found", .neutral) : (.waiting, "Looking", .neutral), link: nil, pages: pages) {
            TeamsDetailUnlisted(text: Self.text(serverName: serverName, isSettled: isSettled), lamp: isSettled ? .off : .waiting,
                                facts: target.facts)
        }
        .task { try? await Task.sleep(for: grace); isSettled = true }
        .accessibilityIdentifier("teams-host-unlisted")
    }

    /// What is said while looking, and once the lists have had time to arrive. The same words for
    /// a host that is gone, never existed, isn't lent to this person or is on a server that is
    /// offline. A server that isn't saved is named only once the saved servers have had time to
    /// arrive.
    static func text(serverName: String?, isSettled: Bool) -> String {
        guard isSettled else { return "Looking for this host\(serverName.map { " on \($0)" } ?? "")…" }
        guard let serverName else {
            return "None of your servers is the one this link names. Add the server under Servers, then open the link again."
        }
        return "\(serverName) doesn’t list this host for you. It may no longer be lent, your grant may have ended, or the server may be offline."
    }
}

// MARK: - Knowledge

/// The library. A row is one button that opens its item, as on Groups. `compact` keeps the item
/// and its version for the column beside the open item.
struct TeamsKnowledgeTable: View {
    let rows: [TeamsKnowledgeRow]
    let selected: String?
    let now: Date
    var compact = false
    var copyLink: ((TeamsKnowledgeRow) -> Void)? = nil
    var returnTo: NeedsYouReviewState.Return? = nil
    var revealsSelected = false
    let open: (TeamsKnowledgeRow) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let item = ShellColumn(title: "item")
    private static let visible = ShellColumn(title: "visible to")
    private static let version = ShellColumn(title: "version", width: 48, alignment: .trailing)
    private static let updated = ShellColumn(title: "shared", width: 124, alignment: .trailing)

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.item, Self.version] : [Self.item, Self.visible, Self.version, Self.updated], items: rows,
                   empty: "Nothing is shared yet. Share a prompt, a skill or an MCP configuration.") { row in
            let kind = MultiplayerKnowledgeKind.title(for: row.item.kind)
            let isSelected = row.id == selected
            TeamsDetailRow(id: row.id, spoken: Self.spoken(row), identifier: "teams-knowledge-\(row.item.id)", isSelected: isSelected,
                           help: "Show its content and versions", copyTitle: TeamsDetailTarget.Kind.knowledge.copyTitle, focus: focus,
                           open: { open(row) }, copyLink: copyLink.map { copy in { copy(row) } }) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerKnowledgeKind.symbol(for: row.item.kind), tone: row.isMine ? .focus : .neutral,
                                    size: 22)
                    ShellCellText(title: row.item.name.multiplayerDisplay,
                                  detail: "\(kind), \(row.isMine ? "by you" : "by \(TeamsPagesContent.owner(of: row.item).multiplayerDisplay)") on \(row.serverName)",
                                  detailWraps: !compact)
                }
                .shellCell(Self.item)
                if !compact { ShellCellText(title: row.visibility).shellCell(Self.visible) }
                ShellCellFigure(text: "v\(row.item.version)").shellCell(Self.version)
                if !compact {
                    ShellCellFigure(text: row.item.createdAt.map { MultiplayerTime.display($0, now: now) } ?? "–")
                        .shellCell(Self.updated)
                }
            }
            .padding(.vertical, Space.xs)
            .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-knowledge", row: row.id, isSelected: isSelected,
                                                                     revealsSelected: revealsSelected, returnTo: returnTo)))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: rows.map(\.id), selectedID: selected, focus: focus))
    }

    static func spoken(_ row: TeamsKnowledgeRow) -> String {
        "\(row.item.name.multiplayerDisplay), \(MultiplayerKnowledgeKind.title(for: row.item.kind)), visible to \(row.visibility.lowercased()), version \(row.item.version)"
    }
}

/// Teams, Knowledge.
///
/// A row's one action opens its item here, chosen per item: Beside, in the page's trailing aside
/// over the library at its full width (`pageAside`, resizable, narrower in a narrow window); or
/// Full, over the page. The item keeps the version being read while it is shown either way, and
/// Install names and acts on that version only. Share… opens its form in the same aside.
struct TeamsKnowledgePage: View {
    let pages: TeamsPages
    var store: TeamsDetailReviewStore = .launch
    var copy: (String) -> Void = TeamsDetailReview.copy

    var body: some View {
        let state = pages.content, rows = state.knowledgeRows
        let open = TeamsDetailReview.subject(selected: pages.selection.knowledge, composer: pages.selection.composer,
                                             on: TeamsPlace.knowledge)
        let target = open.flatMap { TeamsDetailTarget(kind: .knowledge, key: $0) }
        let mode = target.map { store.state.mode(for: $0) }
        // Only the full view is drawn over the page; Beside is the page's own aside.
        ReviewDetailLayout(mode: mode == .full ? .full : nil) {
            page(rows, open: open, beside: mode == .aside ? target : nil)
        } list: {
            EmptyView()
        } detail: { _, _ in
            if let target { detail(target, chrome: chrome(target, shown: .full, rows: rows)) }
        }
    }

    /// The open item's bar. The aside fits every window (`PageAsideWidth.room`), so Beside is
    /// always offered.
    private func chrome(_ target: TeamsDetailTarget, shown: NeedsYouReviewMode, rows: [TeamsKnowledgeRow]) -> TeamsDetailChrome {
        TeamsDetailChrome(shown: shown, mode: store.state.mode(for: target), offersAside: true,
                          close: { close(target, rows: rows) },
                          setMode: { store.state.setMode($0, for: target) }, copy: copy)
    }

    @ViewBuilder private var share: some View {
        if let server = pages.content.servers.first {
            Button("Share…") { pages.send(.startShare(server: server.id)) }.buttonStyle(ThemeButtonStyle())
                .accessibilityIdentifier("teams-share-knowledge")
        }
    }

    /// The library at the page's full width. `beside` is the item shown in the aside, nil while
    /// none is (none is open, or it is shown full).
    private func page(_ rows: [TeamsKnowledgeRow], open: String?, beside: TeamsDetailTarget?) -> some View {
        TeamsPageScaffold(place: TeamsPlace.knowledge, pages: pages) {
            share
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Library", count: "\(rows.count)")
                TeamsKnowledgeTable(rows: rows, selected: open, now: pages.content.now, copyLink: copyLink,
                                    returnTo: store.state.returnTo(on: TeamsPlace.knowledge), open: { press($0, open: open) })
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: sharing || beside != nil,
                       label: sharing ? "Share knowledge" : "Knowledge item") {
                aside(beside, rows: rows)
            }
        }
    }

    /// A row was pressed. The open item's own row changes nothing: opening it again would read
    /// the latest in place of the version being read.
    private func press(_ row: TeamsKnowledgeRow, open: String?) {
        guard TeamsDetailReview.opens(row.id, shown: open) else { return }
        pages.send(.openKnowledge(row.id))
    }

    /// A row's link names the version the row shows.
    private func copyLink(_ row: TeamsKnowledgeRow) {
        let target = TeamsDetailTarget(kind: .knowledge, server: row.server, id: row.item.id)
        if let link = target.link(version: row.item.version) { copy(link) }
    }

    private func close(_ target: TeamsDetailTarget, rows: [TeamsKnowledgeRow]) {
        store.state.close(row: target.key, on: TeamsPlace.knowledge, rows: rows.map(\.id))
        pages.send(.openKnowledge(nil))
    }

    /// The open item on the version being read, or what is said while no library lists it.
    @ViewBuilder private func detail(_ target: TeamsDetailTarget, chrome: TeamsDetailChrome) -> some View {
        let state = pages.content, key = target.key
        if let found = state.item(key) {
            let item = found.item
            // The version being read. Install names it and acts on it, never on another.
            let shown = state.reading(item, version: pages.selection.knowledgeVersion, on: found.server.id)
            // A named version not read yet, or gone: `shown` is the latest then, so nothing acts on it.
            let named = state.named(item, version: pages.selection.knowledgeVersion, on: found.server.id)
            let kind = MultiplayerKnowledgeKind(rawValue: item.kind)
            let installing: TeamsInstallDraft? = {
                if case .install(let draft)? = pages.selection.confirming, draft.item == item.id, draft.server == found.server.id { return draft }
                return nil
            }()
            let result = pages.result("install", key), running = pages.isRunning("install", key)
            TeamsDetail(target: target, title: item.name.multiplayerDisplay, serverID: found.server.id, serverName: found.server.name,
                        chrome: chrome,
                        state: running ? (.waiting, "Installing", .neutral) : result.map { $0.isDone ? (.on, "Done", .working) : (.error, "Not installed", .failure) },
                        note: result?.rowText,
                        // The link names the version asked for, or the one on screen: never "the latest".
                        link: target.link(version: Self.linkedVersion(selected: pages.selection.knowledgeVersion, shown: shown.version)),
                        // The confirmation's Keep takes Escape while it waits.
                        holdsBar: installing != nil, pages: pages) {
                if let text = Self.namedNote(named, versions: state.versions[key] ?? .loading, latest: item.version) {
                    MultiplayerBand {
                        ShellNote(text: text, lamp: Self.namedLamp(named, versions: state.versions[key] ?? .loading))
                    }
                    .accessibilityIdentifier("teams-knowledge-named-version")
                }
                if let installing {
                    MultiplayerBand {
                        TeamsConfirmWell(question: installing.question, target: installing.shownDestination,
                                         consequence: installing.consequence, keepTitle: installing.keepTitle,
                                         confirmTitle: installing.confirmTitle,
                                         cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
                    }
                }
                MultiplayerKnowledgeItemPage(item: item, versions: state.versions[key] ?? .loading,
                                             groupName: { state.groupName($0, on: found.server.id) }, now: state.now,
                                             onRetry: { pages.send(.readAgain(.versions(key))) },
                                             selected: Binding(get: { pages.selection.knowledgeVersion },
                                                               set: { pages.send(.readVersion($0)) }))
            } footer: {
                // An older version is named on the button; the confirmation names every version.
                if shown.version != item.version {
                    Text("Version \(shown.version) of \(item.version)").font(MultiplayerTheme.sub).foregroundStyle(MultiplayerTheme.attention)
                        .accessibilityLabel("Reading version \(shown.version). The latest is version \(item.version).")
                }
                Button("\(kind?.installTitle ?? "Copy")\(kind == .mcp ? "" : "…")") {
                    // Never the latest in place of a version that was named and can't be read.
                    guard named == .shown else { return }
                    pages.send(.askInstall(shown, server: found.server.id))
                }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(running || installing != nil || named != .shown)
                .accessibilityLabel("\(kind?.installTitle ?? "Copy"), version \(shown.version)")
                .accessibilityIdentifier("teams-install")
            }
            .id(key)
        } else {
            // A link that arrived before the library, or an item that has gone: said, never
            // swapped for another server's item or the latest of something else.
            let server = state.server(target.server)
            TeamsUnlistedKnowledge(target: target, version: pages.selection.knowledgeVersion, serverID: server?.id,
                                   serverName: server?.name, chrome: chrome, pages: pages)
                .id("\(key)#\(pages.selection.knowledgeVersion.map(String.init) ?? "")")
        }
    }

    /// The version an item's link names: the one the selection asked for, otherwise the one shown.
    static func linkedVersion(selected: Int?, shown: Int) -> Int { selected ?? shown }

    /// The width key of the Knowledge aside: an item and the Share knowledge form share it.
    static let asideKey = "teams.knowledge.item"

    /// The Share knowledge form is open.
    private var sharing: Bool {
        if case .knowledge? = pages.selection.composer { return true }
        return false
    }

    /// The page's aside: the Share knowledge form, otherwise the open item shown beside the library.
    @ViewBuilder private func aside(_ beside: TeamsDetailTarget?, rows: [TeamsKnowledgeRow]) -> some View {
        let state = pages.content
        if case .knowledge(let server)? = pages.selection.composer, let found = state.server(server), let host = pages.host {
            // The form is the network model's own. The window adds what it knows of the server's
            // limit, so a share the relay only calls "Forbidden." can be read against it.
            NetworkInspector(title: "Share knowledge", serverID: server, serverName: found.name,
                             note: state.reachNote(on: server), close: { pages.send(.closeComposer) }) {
                host(.knowledge(server: server))
            }
        } else if case .knowledge(let server)? = pages.selection.composer, let found = state.server(server) {
            NetworkInspector(title: "Share knowledge", serverID: server, serverName: found.name,
                             note: state.reachNote(on: server) ?? "\(found.name) lets knowledge reach everyone on it.",
                             close: { pages.send(.closeComposer) }) {
                // A secret refusal has its own well in the form; any other refusal shows above it.
                TeamsFormBand(refusal: state.refusal.flatMap { MultiplayerSecretCheck.isRefusal($0) ? nil : $0 }) {
                    MultiplayerKnowledgeForm(draft: pages.drafts.knowledge, friends: found.friends, groups: found.groups,
                                             refusal: state.refusal.flatMap { MultiplayerSecretCheck.isRefusal($0) ? $0 : nil })
                }
            } footer: {
                Button("Cancel") { pages.send(.closeComposer) }.buttonStyle(MultiplayerTrayButtonStyle())
                Button("Share") { pages.send(.sendShare) }.buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                    .disabled(!pages.drafts.wrappedValue.knowledge.canSend || pages.isRunning("composer", server))
            }
        } else if case .knowledge? = pages.selection.composer {
            // The server the form was opened on is gone.
            NetworkInspector(title: "Share knowledge", close: { pages.send(.closeComposer) }) {
                ShellNote(text: "This server is no longer available.", lamp: .off)
            }
        } else if let beside {
            // The open item on the version being read. One no library lists keeps its exact
            // target (`TeamsUnlistedKnowledge`), never another item or its latest version.
            detail(beside, chrome: chrome(beside, shown: .aside, rows: rows))
                .teamsFillsPageAside()
        }
    }

    /// What is said above the content while a named version can't be read. Nil when it can.
    static func namedNote(_ named: TeamsPagesContent.NamedVersion, versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>,
                          latest: Int) -> String? {
        switch named {
        case .shown: return nil
        case .looking(let version):
            if versions.failure != nil {
                return "Couldn’t read this item’s versions, so version \(version) can’t be shown. Read them again below. Version \(latest), the latest, is shown meanwhile and can’t be installed from here."
            }
            return "Looking for version \(version). Version \(latest), the latest, is shown until it arrives."
        case .missing(let version):
            return "This item has no version \(version). Version \(latest), the latest, is shown. Choose a version below to install it."
        }
    }

    static func namedLamp(_ named: TeamsPagesContent.NamedVersion, versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>) -> MultiplayerLamp.Kind {
        switch named {
        case .shown: .off
        case .looking: versions.failure != nil ? .error : .waiting
        case .missing: .off
        }
    }

    /// The widest scope a server allows, as "… at most".
    static func reach(_ scope: MultiplayerKnowledgeScope) -> String {
        switch scope {
        case .private: "only you"
        case .friend: "one friend"
        case .group: "a group"
        case .server: "everyone on it"
        }
    }
}

/// A knowledge item the selection names that no library lists: a link that arrived before the
/// library, or an item that has gone. It looks while the library has time to arrive, then says
/// nothing lists it, as People does for a person. It has no Install, offers no link and reads no
/// versions; when the item is listed, the item's own detail takes its place.
struct TeamsUnlistedKnowledge: View {
    let target: TeamsDetailTarget
    let version: Int?
    let serverID: String?
    let serverName: String?
    var grace: Duration = CockpitPresentationState.needsYouLinkGrace
    let chrome: TeamsDetailChrome
    var pages: TeamsPages? = nil
    @State private var isSettled = false

    var body: some View {
        TeamsDetail(target: target, title: "Knowledge item", serverID: serverID, serverName: serverName ?? "", chrome: chrome,
                    state: isSettled ? (.off, "Not found", .neutral) : (.waiting, "Looking", .neutral), link: nil, pages: pages) {
            TeamsDetailUnlisted(text: Self.text(version: version, serverName: serverName, isSettled: isSettled),
                                lamp: isSettled ? .off : .waiting)
        }
        .task { try? await Task.sleep(for: grace); isSettled = true }
        .accessibilityIdentifier("teams-knowledge-unlisted")
    }

    /// What is said while looking, and once the library has had time to arrive. The same words
    /// for an item that is gone, never existed or isn't shared with this person.
    static func text(version: Int?, serverName: String?, isSettled: Bool) -> String {
        let what = version.map { "version \($0) of this item" } ?? "this item"
        guard let serverName else {
            return "None of your servers is the one this link names. Add the server under Servers, then open the link again."
        }
        guard isSettled else { return "Looking for \(what) in the library on \(serverName)…" }
        return "\(serverName) doesn’t list this item for you. It may have been removed or not shared with you, or the server may be offline."
    }
}

// MARK: - Directory

/// A search's resources. A row is one button that opens its resource's reputation, as on Groups:
/// it takes the keyboard back when the reputation closes, and Space and Return open it. No link is
/// offered: the codec declares no address for a search result. `compact` keeps the resource and
/// its action count for the column beside the open reputation.
struct TeamsDirectoryTable: View {
    let result: MultiplayerDirectorySearch
    /// The server the search was asked of. Every row's key is made with it.
    let server: String
    let selected: String?
    /// The results are an earlier search's, kept under a failed one.
    var isStale = false
    var compact = false
    var returnTo: NeedsYouReviewState.Return? = nil
    var revealsSelected = false
    /// Opens a row's reputation, by row key.
    let open: (String) -> Void
    @FocusState private var focusedRow: String?
    @AccessibilityFocusState private var spokenRow: String?

    private static let resource = ShellColumn(title: "resource")
    private static let endorsed = ShellColumn(title: "endorsed for")
    private static let actions = ShellColumn(title: "actions", width: 52, alignment: .trailing)

    /// The rows' keys in the order shown.
    static func rows(_ result: MultiplayerDirectorySearch?, on server: String) -> [String] {
        result?.resources.map { TeamsKey.make($0.id, on: server) } ?? []
    }

    var body: some View {
        let focus = NeedsYouRowFocus(keyboard: $focusedRow, voiceOver: $spokenRow)
        ShellTable(columns: compact ? [Self.resource, Self.actions] : [Self.resource, Self.endorsed, Self.actions], items: result.resources,
                   empty: "No listed resource matches “\(result.query)”.") { hit in
            let key = TeamsKey.make(hit.id, on: server)
            let isSelected = key == selected
            TeamsDetailRow(id: key, spoken: Self.spoken(hit, isStale: isStale), identifier: "teams-hit-\(hit.id)", isSelected: isSelected,
                           help: "Show how it has done", copyTitle: TeamsDetailTarget.Kind.hit.copyTitle, focus: focus,
                           open: { open(key) }) {
                HStack(spacing: Space.s) {
                    MultiplayerMark(symbol: MultiplayerResourceKind.symbol(for: hit.kind), size: 22)
                    ShellCellText(title: hit.name.multiplayerDisplay,
                                  detail: "\(MultiplayerResourceKind.title(for: hit.kind)), \(hit.handle.multiplayerDisplay)")
                }
                .shellCell(Self.resource)
                if !compact {
                    Group {
                        if hit.endorsements.isEmpty { ShellCellFigure(text: "–") } else {
                            MultiplayerEndorsementChips(endorsements: hit.endorsements, limit: 2)
                        }
                    }
                    .shellCell(Self.endorsed)
                }
                ShellCellFigure(text: "\(hit.actions.count)").shellCell(Self.actions)
            }
            .padding(.vertical, Space.xs)
            .modifier(NeedsYouRowReveal(id: TeamsDetailReview.reveal("teams-hit", row: key, isSelected: isSelected,
                                                                     revealsSelected: revealsSelected, returnTo: returnTo)))
        }
        .modifier(ReviewRowReturn(returnTo: returnTo, rows: Self.rows(result, on: server), selectedID: selected, focus: focus))
    }

    static func spoken(_ hit: MultiplayerDirectoryHit, isStale: Bool) -> String {
        "\(hit.name.multiplayerDisplay), \(MultiplayerResourceKind.title(for: hit.kind)) of \(hit.handle.multiplayerDisplay), \(MultiplayerPlural.count(hit.endorsements.count, "endorsement"))\(isStale ? ", from an earlier search" : "")"
    }
}

/// Teams, Directory.
///
/// A result's one action opens its reputation here: beside the results when both fit, otherwise
/// as a full view, chosen per resource. The reputation opens only on a result the page lists now,
/// the answered search's or, under a failed search, the earlier one's, said to be out of date.
/// Search, Search again, Endorse and Request access keep their intents. The search field stays on
/// the page: Back returns to it.
struct TeamsDirectoryPage: View {
    @Environment(\.theme) private var theme
    let pages: TeamsPages
    var store: TeamsDetailReviewStore = .launch
    var copy: (String) -> Void = TeamsDetailReview.copy
    @FocusState private var searching: Bool

    /// The open reputation: the selected result, while the results the page lists hold it.
    static func subject(hit: String?, found: MultiplayerDirectorySearch?, on server: String) -> String? {
        guard let hit, TeamsDirectoryTable.rows(found, on: server).contains(hit) else { return nil }
        return hit
    }

    var body: some View {
        let state = pages.content
        // Results belong to the server they were asked of: every key under them is made with it.
        let server = state.searched?.server ?? pages.selection.searchServer ?? state.servers.first?.id ?? ""
        let found = state.foundSearch
        let open = Self.subject(hit: pages.selection.hit, found: found, on: server)
        let target = open.flatMap { TeamsDetailTarget(kind: .hit, key: $0) }
        ReviewDetailLayout(mode: target.map { store.state.mode(for: $0) }) {
            page(server: server, found: found, open: open)
        } list: {
            TeamsDetailCompactList(place: TeamsPlace.directory, pages: pages, heading: "Resources",
                                   count: found.map { "\($0.resources.count)" } ?? "0") {
                EmptyView()
            } table: {
                if let found {
                    VStack(alignment: .leading, spacing: Space.s) {
                        if let stale = state.staleSearch, state.search?.value == nil {
                            ShellNote(text: Self.staleText(stale.request.query))
                                .accessibilityIdentifier("teams-directory-stale")
                        }
                        TeamsDirectoryTable(result: found, server: server, selected: open, isStale: state.search?.value == nil,
                                            compact: true, revealsSelected: true, open: { press($0, open: open) })
                    }
                }
            }
        } detail: { shown, offersAside in
            if let target, let hit = found?.resources.first(where: { TeamsKey.make($0.id, on: server) == target.key }) {
                detail(target, hit: hit, server: server,
                       chrome: TeamsDetailChrome(shown: shown, mode: store.state.mode(for: target), offersAside: offersAside,
                                                 close: { close(target, rows: TeamsDirectoryTable.rows(found, on: server)) },
                                                 setMode: { store.state.setMode($0, for: target) }, copy: copy))
                    .id(target.key)
            }
        }
    }

    /// "These are the results of your earlier search for “swift”. They may be out of date."
    static func staleText(_ query: String) -> String {
        "These are the results of your earlier search for “\(query)”. They may be out of date."
    }

    /// A result was pressed. The open result's own row changes nothing: opening it again would
    /// clear the endorsement being written.
    private func press(_ key: String, open: String?) {
        guard TeamsDetailReview.opens(key, shown: open) else { return }
        pages.send(.openHit(key))
    }

    private func close(_ target: TeamsDetailTarget, rows: [String]) {
        store.state.close(row: target.key, on: TeamsPlace.directory, rows: rows)
        pages.send(.openHit(nil))
    }

    /// The open resource's reputation, as the inspector drew it.
    private func detail(_ target: TeamsDetailTarget, hit: MultiplayerDirectoryHit, server: String,
                        chrome: TeamsDetailChrome) -> some View {
        let state = pages.content, key = target.key, busy = pages.isRunning("endorse", key)
        return TeamsDetail(target: target, title: "Reputation", serverID: server, serverName: state.serverName(server), chrome: chrome,
                           note: "An endorsement is listed with the resource.", link: target.link(), pages: pages) {
            MultiplayerReputationPage(name: hit.name, owner: hit.handle, kind: hit.kind,
                                      state: state.reputation[key] ?? .loading,
                                      endorsements: hit.endorsements, judgeable: [], outcomes: [:],
                                      skill: pages.drafts.skill,
                                      canEndorse: !pages.drafts.wrappedValue.skill.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                                      now: state.now, isBusy: busy,
                                      onEndorse: { pages.send(.endorse(resource: hit.id, server: server)) },
                                      onReport: { _, _ in }, onRetry: { pages.send(.readAgain(.reputation(key))) })
        } footer: {
            Button("Request access") { pages.send(.requestAccess(resource: hit.id, server: server)) }
                .buttonStyle(MultiplayerTrayButtonStyle())
        }
    }

    private func page(server: String, found: MultiplayerDirectorySearch?, open: String?) -> some View {
        let state = pages.content
        return TeamsPageScaffold(place: TeamsPlace.directory, pages: pages) {
            HStack(spacing: Space.s) {
                if state.servers.count > 1 {
                    ShellSegments(options: state.servers.map { (value: $0.id, title: $0.name, help: "Search \($0.name)") },
                                  selection: server, choose: { pages.send(.chooseSearchServer($0)) })
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("Server to search")
                }
                TextField("A handle, a name, a tool or an environment", text: pages.drafts.query)
                    .textFieldStyle(.plain)
                    .themeType(theme.type.body)
                    .focused($searching)
                    .themeField(focused: searching)
                    .onSubmit { pages.send(.search) }
                    .accessibilityLabel("Search the directory")
                    .accessibilityIdentifier("teams-directory-query")
                Button("Search") { pages.send(.search) }.buttonStyle(ThemeButtonStyle(prominent: true))
                    .disabled(pages.drafts.wrappedValue.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Resources", count: found.map { "\($0.resources.count)" },
                                     note: "Only what owners chose to list.")
                    switch state.search {
                    case nil:
                        ShellNote(text: "Search \(state.serverName(server)) for a person or a listed resource.").themePanel()
                    case .loading?:
                        ShellNote(text: state.searched.map { "Searching \(state.serverName(server)) for “\($0.query)”…" }
                                  ?? "Searching \(state.serverName(server))…", lamp: .waiting).themePanel()
                    case .failed(let reason)?:
                        // The failed search says why and offers itself again. What the last
                        // answered search found stays under it, said to be out of date.
                        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                            ShellNote(text: state.searched.map { "Couldn’t search \(state.serverName(server)) for “\($0.query)”. \(reason)" } ?? reason,
                                      lamp: .error)
                            if state.searched != nil {
                                Button("Search again") { pages.send(.retrySearch) }.buttonStyle(ThemeButtonStyle(compact: true))
                                    .padding(.trailing, Space.m)
                                    .accessibilityIdentifier("teams-directory-retry")
                            }
                        }
                        .themePanel()
                        if let stale = state.staleSearch {
                            ShellNote(text: Self.staleText(stale.request.query))
                                .accessibilityIdentifier("teams-directory-stale")
                            results(stale.found, on: server, open: open, isStale: true)
                        }
                    case .loaded(let result)?:
                        results(result, on: server, open: open)
                    }
                }
            } inspector: {
                // The open reputation is drawn once, in the detail over the page, never here as well.
                NetworkInspectorNote(text: "Choose a resource to see how its finished requests went and who vouches for it.")
            }
        }
    }

    /// A search's resources and people. `server` is the one the search was asked of. Results kept
    /// from an earlier search are drawn the same and spoken as earlier results.
    @ViewBuilder private func results(_ result: MultiplayerDirectorySearch, on server: String, open: String?,
                                      isStale: Bool = false) -> some View {
        TeamsDirectoryTable(result: result, server: server, selected: open, isStale: isStale,
                            returnTo: store.state.returnTo(on: TeamsPlace.directory), open: { press($0, open: open) })
        if !result.handles.isEmpty {
            ShellBandHeading(title: "People", count: "\(result.handles.count)")
            HStack(spacing: Space.s) {
                ForEach(result.handles, id: \.self) { handle in
                    HStack(spacing: Space.xs + 2) {
                        MultiplayerAvatar(image: nil, name: handle.multiplayerDisplay, size: 20)
                        ShellCellFigure(text: handle.multiplayerDisplay)
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityAddTraits(.isStaticText)
                    .accessibilityLabel(handle.multiplayerDisplay)
                }
                Spacer(minLength: 0)
            }
            .padding(Space.m)
            .themePanel()
        }
    }
}

// MARK: - Admin

/// What a policy draft changes, as the confirmation names it.
enum TeamsPolicyChange {
    static func list(_ draft: MultiplayerPolicyDraft, from saved: MultiplayerRelayPolicy) -> [(label: String, value: String)] {
        guard let next = draft.policy else { return [] }
        func scope(_ raw: String) -> String { MultiplayerKnowledgeScope(rawValue: raw)?.title ?? raw }
        func limit(_ value: Int, _ unit: String) -> String { value == 0 ? "no limit" : "\(value.formatted()) \(unit)" }
        var lines: [(String, String)] = []
        if next.knowledgeDefault != saved.knowledgeDefault {
            lines.append(("Knowledge shared by default with", "\(scope(saved.knowledgeDefault)) → \(scope(next.knowledgeDefault))"))
        }
        if next.knowledgeWidest != saved.knowledgeWidest {
            lines.append(("Widest knowledge scope", "\(scope(saved.knowledgeWidest)) → \(scope(next.knowledgeWidest))"))
        }
        if next.reputationVisibility != saved.reputationVisibility {
            func title(_ raw: String) -> String { MultiplayerReputationVisibility(rawValue: raw)?.title ?? raw }
            lines.append(("Reputation is visible to", "\(title(saved.reputationVisibility)) → \(title(next.reputationVisibility))"))
        }
        if next.directory != saved.directory {
            lines.append(("Directory search", "\(saved.directory ? "On" : "Off") → \(next.directory ? "On" : "Off")"))
        }
        if next.maxGrantDays != saved.maxGrantDays {
            lines.append(("Longest grant", "\(limit(saved.maxGrantDays, "days")) → \(limit(next.maxGrantDays, "days"))"))
        }
        if next.maxBudgetTokens != saved.maxBudgetTokens {
            lines.append(("Largest token budget", "\(limit(saved.maxBudgetTokens, "tokens")) → \(limit(next.maxBudgetTokens, "tokens"))"))
        }
        if next.retentionDays != saved.retentionDays {
            lines.append(("Keep records for", "\(saved.retentionDays) days → \(next.retentionDays) days"))
        }
        return lines
    }
}

/// The relay policy at page scale: the tray's own fields in three groups on one panel.
struct TeamsPolicyForm: View {
    @Binding var draft: MultiplayerPolicyDraft
    @FocusState private var focus: Field?

    enum Field: Hashable { case grantDays, budget, retention }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.m) {
                    MultiplayerBandHeading(title: "Knowledge") { EmptyView() }
                    MultiplayerChoice(label: "Shared by default with", options: MultiplayerKnowledgeScope.allCases, title: \.title,
                                      selection: $draft.knowledgeDefault)
                    MultiplayerField(label: "Widest scope allowed", hint: "Nobody can share knowledge more widely than this.",
                                     problem: draft.scopeProblem) {
                        MultiplayerSegments(label: "Widest scope allowed", options: MultiplayerKnowledgeScope.allCases, title: \.title,
                                            selection: $draft.knowledgeWidest)
                    }
                }
            }
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.m) {
                    MultiplayerBandHeading(title: "Reputation and directory") { EmptyView() }
                    MultiplayerChoice(label: "Reputation is visible to", options: MultiplayerReputationVisibility.allCases, title: \.title,
                                      selection: $draft.reputationVisibility, note: draft.reputationVisibility.explanation)
                    MultiplayerSettingRow(label: "Directory search") {
                        HStack(spacing: Space.s) {
                            Toggle("Directory search", isOn: $draft.directory).toggleStyle(MultiplayerSwitchStyle())
                            MultiplayerStateLabel(lamp: draft.directory ? .on : .off, text: draft.directory ? "On" : "Off",
                                                  tone: draft.directory ? .working : .neutral)
                                .accessibilityHidden(true)
                        }
                    }
                }
            }
            MultiplayerBand {
                VStack(alignment: .leading, spacing: Space.s) {
                    MultiplayerBandHeading(title: "Limits") { EmptyView() }
                    number("Longest grant", unit: "days", text: $draft.maxGrantDays, field: .grantDays, problem: draft.grantDaysProblem)
                    number("Largest token budget", unit: "tokens", text: $draft.maxBudgetTokens, field: .budget, problem: draft.budgetProblem)
                    number("Keep records for", unit: "days", text: $draft.retentionDays, field: .retention, problem: draft.retentionProblem)
                    Text("0 means no limit for grants and budgets. With a budget limit, every grant must set a budget.")
                        .font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .themePanel()
    }

    private func number(_ label: String, unit: String, text: Binding<String>, field: Field, problem: String?) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            MultiplayerSettingRow(label: label) {
                HStack(spacing: Space.s) {
                    MultiplayerTextField(label: label, placeholder: "0", text: text, monospaced: true, isFocused: focus == field)
                        .focused($focus, equals: field)
                        .frame(width: 120)
                    Text(unit).font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary).accessibilityHidden(true)
                }
            }
            if let problem {
                Label(problem, systemImage: "exclamationmark.circle").font(MultiplayerTheme.sub)
                    .foregroundStyle(MultiplayerTheme.failure).fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

struct TeamsAdminPage: View {
    @Environment(\.theme) private var theme
    let pages: TeamsPages

    var body: some View {
        let state = pages.content
        let server = pages.selection.adminServer.flatMap(state.server) ?? state.adminServers.first
        TeamsPageScaffold(place: TeamsPlace.admin, pages: pages) {
            if let server, server.isAdmin {
                // The policy and the lists are the window's own reads, each by itself: a policy
                // that can't be read leaves the members, devices and requests usable, and the
                // other way round. A member or a device is chosen from the list the relay gives,
                // never typed.
                serverChoice(server)
                NetworkSplit {
                    if let saved = server.policy {
                        policy(server, saved: saved)
                    } else {
                        unreadPolicy(server)
                    }
                } inspector: {
                    moderation(server)
                }
                // The draft starts from the server's saved policy.
                .task(id: server.id) { if pages.selection.adminServer != server.id { pages.send(.chooseAdminServer(server.id)) } }
            } else {
                ShellLoadNote(text: "You administer no server. A relay’s admin sets its policy and moderates its members here.")
            }
        }
    }

    /// Which server is administered, when the person runs more than one.
    @ViewBuilder private func serverChoice(_ server: TeamsPagesContent.Server) -> some View {
        let servers = pages.content.adminServers
        if servers.count > 1 {
            ShellSegments(options: servers.map { (value: $0.id, title: $0.name, help: "Administer \($0.name)") },
                          selection: server.id, choose: { pages.send(.chooseAdminServer($0)) })
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Server to administer")
        }
    }

    private func policy(_ server: TeamsPagesContent.Server, saved: MultiplayerRelayPolicy) -> some View {
        let draft = pages.drafts.wrappedValue.policy
        let changes = TeamsPolicyChange.list(draft, from: saved)
        let confirming = pages.selection.confirming == .setPolicy(server: server.id)
        let running = pages.isRunning("policy", server.id)
        return VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Policy", note: "What \(server.name) allows everyone on it.")
            if let problem = server.policyProblem {
                // A later read failed. The form keeps the policy read before it.
                readFailure("Couldn’t read \(server.name)’s policy again. \(problem) This is the policy as it was last read.",
                            read: .policy(server: server.id))
            }
            TeamsPolicyForm(draft: pages.drafts.policy)
            HStack(spacing: Space.s) {
                if running { MultiplayerSpinner() }
                Text(draft.policy == nil ? "Fix the marked fields first."
                     : changes.isEmpty ? "Nothing is changed." : "\(MultiplayerPlural.count(changes.count, "change")) not saved.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                Spacer(minLength: Space.s)
                Button("Set policy…") { pages.send(.askSetPolicy(server: server.id)) }
                    .buttonStyle(ThemeButtonStyle(prominent: true, compact: true))
                    .disabled(changes.isEmpty || confirming || running)
                    .accessibilityIdentifier("teams-set-policy")
            }
            if confirming {
                TeamsConfirmWell(question: "Set this policy on \(server.name)?", changes: changes,
                                 consequence: "It applies to everyone on \(server.name) at once. Grants and knowledge that already exist are not changed.",
                                 keepTitle: "Keep current policy", confirmTitle: "Set policy on \(server.name)",
                                 cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
            }
        }
        .frame(maxWidth: TeamsLayout.rowPanel, alignment: .leading)
    }

    /// The policy band before a policy has been read: the read running, or why it failed and a
    /// way to ask again. The members and devices beside it are their own read.
    private func unreadPolicy(_ server: TeamsPagesContent.Server) -> some View {
        VStack(alignment: .leading, spacing: Space.s) {
            ShellBandHeading(title: "Policy", note: "What \(server.name) allows everyone on it.")
            if let problem = server.policyProblem, !pages.content.reads.contains(.policy(server: server.id)) {
                readFailure("Couldn’t read \(server.name)’s policy. \(problem)", read: .policy(server: server.id))
            } else {
                ShellNote(text: "Reading \(server.name)’s policy…", lamp: .waiting).themePanel()
            }
        }
        .frame(maxWidth: TeamsLayout.rowPanel, alignment: .leading)
    }

    /// A read of the page's own that failed: why, and the one way to ask for it again.
    private func readFailure(_ text: String, read: TeamsRead) -> some View {
        let running = pages.content.reads.contains(read)
        return HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            ShellNote(text: text, lamp: running ? .waiting : .error)
            Button("Try again") { pages.send(.readAgain(read)) }.buttonStyle(ThemeButtonStyle(compact: true))
                .disabled(running)
                .padding(.trailing, Space.m)
        }
        .themePanel()
    }

    private func moderation(_ server: TeamsPagesContent.Server) -> some View {
        let state = pages.content
        let members = state.memberRows(on: server.id)
        let roster = TeamsRead.roster(server: server.id)
        return NetworkInspector(title: "Members and devices", serverID: server.id, serverName: server.name,
                                note: "Each of these asks first and names who or what it cuts off.") {
            if let requests = server.requests { requestsBand(requests, server: server) }
            if !server.hasRoster || server.rosterProblem != nil {
                // The members and devices are one read. Unread, it says so here and lists nothing:
                // an unread list is not an empty one. Failed after a good read, the lists below
                // are the ones read before it.
                MultiplayerBand {
                    VStack(alignment: .leading, spacing: Space.s) {
                        if !server.hasRoster { MultiplayerBandHeading(title: "Members and devices") { EmptyView() } }
                        MultiplayerLoadNote(loading: "Reading \(server.name)’s members and devices…",
                                            failure: state.reads.contains(roster) ? nil : server.rosterProblem.map {
                                                server.hasRoster ? "Couldn’t read the members and devices again. \($0) These are the lists as they were last read."
                                                                 : "Couldn’t read the members and devices. \($0)"
                                            },
                                            onRetry: { pages.send(.readAgain(roster)) })
                    }
                }
            }
            if server.hasRoster { rosterBands(members, server: server) }
        }
    }

    @ViewBuilder private func rosterBands(_ members: [TeamsMemberRow], server: TeamsPagesContent.Server) -> some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: 2) {
                MultiplayerBandHeading(title: "Members", count: "\(members.count)") { EmptyView() }
                if members.isEmpty {
                    Text("No member is listed.").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
                }
                ForEach(Array(members.enumerated()), id: \.element.id) { index, row in
                    if index > 0 { ThemeRule() }
                    memberRow(row, server: server)
                }
            }
        }
        MultiplayerBand {
            VStack(alignment: .leading, spacing: 2) {
                MultiplayerBandHeading(title: "Devices", count: "\(server.devices.count)") { EmptyView() }
                if server.devices.isEmpty {
                    Text("No device is signed in.").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
                }
                ForEach(Array(server.devices.enumerated()), id: \.element.id) { index, device in
                    if index > 0 { ThemeRule() }
                    deviceRow(device, server: server)
                }
            }
        }
    }

    /// People this relay turned away at sign-in who asked to be let in. Each is answered where it
    /// is listed; an approval admits the person the next time they sign in.
    private func requestsBand(_ requests: [MultiplayerMembershipRequest], server: TeamsPagesContent.Server) -> some View {
        MultiplayerBand {
            VStack(alignment: .leading, spacing: 2) {
                MultiplayerBandHeading(title: "Membership requests", count: "\(requests.count)") { EmptyView() }
                if requests.isEmpty {
                    Text("No one is waiting to join.").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
                }
                ForEach(Array(requests.enumerated()), id: \.element.id) { index, request in
                    if index > 0 { ThemeRule() }
                    let key = TeamsKey.make(request.id, on: server.id)
                    let result = pages.result("request", key)
                    MultiplayerNeedRow(color: MultiplayerTheme.swatch(for: server.id), title: request.shownEmail,
                                       detail: Self.detail(request, now: pages.content.now),
                                       declineTitle: "Deny", onDecline: { pages.send(.decideRequest(request.id, server: server.id, approve: false)) },
                                       actionTitle: "Approve", isBusy: pages.isRunning("request", key) || pages.content.isBusy,
                                       action: { pages.send(.decideRequest(request.id, server: server.id, approve: true)) })
                        .accessibilityIdentifier("teams-request-\(request.id)")
                    if let text = result?.rowText, result?.isDone == false {
                        Text(text).font(MultiplayerTheme.sub).foregroundStyle(MultiplayerTheme.failure)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.leading, 28)
                    }
                }
            }
        }
    }

    @ViewBuilder private func memberRow(_ row: TeamsMemberRow, server: TeamsPagesContent.Server) -> some View {
        let member = row.member, name = member.canModerate ? member.handle.multiplayerDisplay : "No handle yet"
        let confirming = pages.selection.confirming == .suspend(handle: member.handle, server: server.id)
        HStack(spacing: Space.s) {
            MultiplayerAvatar(image: nil, name: name, size: 24)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: Space.xs + 2) {
                    Text(name).font(MultiplayerTheme.name).foregroundStyle(MultiplayerTheme.foreground).lineLimit(1)
                    if row.isYou { MultiplayerBadge(text: "You") }
                    if member.isAdmin { MultiplayerBadge(text: "Admin", tone: .focus) }
                }
                MultiplayerStateLabel(lamp: member.isSuspended ? .error : .on, text: member.isSuspended ? "Suspended" : "Active",
                                      tone: member.isSuspended ? .failure : .working)
                if let text = row.result?.rowText, row.result?.isDone == false {
                    Text(text).font(MultiplayerTheme.sub).foregroundStyle(MultiplayerTheme.failure)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityAddTraits(.isStaticText)
            .accessibilityLabel("\(name), \(member.isSuspended ? "suspended" : "active")\(member.isAdmin ? ", admin" : "")")
            Spacer(minLength: Space.s)
            if row.isRunning {
                MultiplayerSpinner().accessibilityLabel("In progress")
            } else if !member.canModerate {
                // Suspending names a member by handle, and this one hasn't chosen one.
                Text("Can’t be suspended yet").font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
            } else if member.isSuspended {
                Button("Unsuspend") { pages.send(.unsuspend(member.handle, server: server.id)) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .accessibilityLabel("Unsuspend \(name)")
            } else if !row.isYou {
                Button("Suspend…") { pages.send(.askSuspend(member.handle, server: server.id)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .danger)).disabled(confirming)
                    .accessibilityLabel("Suspend \(name)")
            }
        }
        .frame(minHeight: 40)
        .accessibilityIdentifier("teams-member-\(member.id)")
        if confirming {
            MultiplayerInlineConfirm(message: "Suspend \(name) on \(server.name)? Every device of theirs is cut off from this relay until you unsuspend them, and they leave the directory.",
                                     keepTitle: "Keep member", confirmTitle: "Suspend \(name)", isBusy: row.isRunning,
                                     onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                .padding(.bottom, Space.xs + 2)
        }
    }

    @ViewBuilder private func deviceRow(_ device: TeamsDevice, server: TeamsPagesContent.Server) -> some View {
        let confirming = pages.selection.confirming == .revokeDevice(device: device.id, server: server.id)
        let running = pages.isRunning("device", TeamsKey.make(device.id, on: server.id))
        let name = device.name.multiplayerDisplay
        HStack(spacing: Space.s) {
            MultiplayerMark(symbol: "laptopcomputer", size: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(MultiplayerTheme.name).foregroundStyle(MultiplayerTheme.foreground).lineLimit(1)
                Text(Self.detail(device, now: pages.content.now))
                    .font(MultiplayerTheme.fingerprint).foregroundStyle(.inkSecondary).lineLimit(1).truncationMode(.middle)
            }
            .accessibilityElement(children: .combine)
            Spacer(minLength: Space.s)
            if running {
                MultiplayerSpinner().accessibilityLabel("In progress")
            } else {
                Button("Revoke…") { pages.send(.askRevoke(device.id, server: server.id)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .danger)).disabled(confirming)
                    .accessibilityLabel("Revoke \(name)")
            }
        }
        .frame(minHeight: 40)
        if confirming {
            MultiplayerInlineConfirm(message: "Revoke \(name), \(Self.owner(device))’s device, on \(server.name)? It is signed out of this relay at once, and its owner has to sign in on it again.",
                                     keepTitle: "Keep device", confirmTitle: "Revoke \(name)", isBusy: running,
                                     onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
                .padding(.bottom, Space.xs + 2)
        }
    }
}

extension TeamsAdminPage {
    /// A request's note in the person's own words, then when they asked.
    static func detail(_ request: MultiplayerMembershipRequest, now: Date) -> String {
        let asked = MultiplayerMembershipRequest.age(request.createdAt, now: now).map { "Asked \($0)." } ?? "Asked to join."
        let note = request.shownNote
        return note.isEmpty ? "\(asked) No note." : "“\(note)” \(asked)"
    }

    static func owner(_ device: TeamsDevice) -> String { device.owner.isEmpty ? "a member without a handle" : device.owner.multiplayerDisplay }

    /// Whose device it is, its ID when it has a name of its own, and whether it is connected or
    /// when it last was.
    static func detail(_ device: TeamsDevice, now: Date) -> String {
        var parts = [owner(device)]
        if device.name != device.id { parts.append(device.id.multiplayerDisplay) }
        if device.isOnline == true {
            parts.append("online now")
        } else if let seen = device.lastSeen {
            parts.append("seen \(MultiplayerTime.display(seen, now: now))")
        } else if device.isOnline == false {
            parts.append("never connected")
        }
        return parts.joined(separator: ", ")
    }
}

// MARK: - One group, item, host or result read in place

/// One group, knowledge item, host or directory resource, by the server's own IDs. Its key is the
/// selection's (`TeamsKey`): the same object whichever row, link or version names it.
struct TeamsDetailTarget: Hashable, Sendable {
    enum Kind: String, Sendable {
        case group, knowledge
        /// A host you lend, or one a friend lends you.
        case host
        /// A resource a directory search found, read for its reputation.
        case hit

        /// What a row's menu calls its link.
        var copyTitle: String {
            switch self {
            case .group: "Copy Link to Group"
            case .knowledge: "Copy Link to Item"
            case .host: "Copy Link to Host"
            case .hit: "Copy Link to Resource"
            }
        }
    }

    let kind: Kind
    let server: String
    let id: String

    init(kind: Kind, server: String, id: String) {
        self.kind = kind
        self.server = server
        self.id = id
    }

    /// The target a selection key names. Nil for a key with no server or no ID.
    init?(kind: Kind, key: String) {
        guard let parts = TeamsKey.split(key) else { return nil }
        self.init(kind: kind, server: parts.server, id: parts.id)
    }

    /// The selection's key, and the key its mode is kept under. A version is not part of it:
    /// reading another version keeps how the item is shown.
    var key: String { TeamsKey.make(id, on: server) }

    var place: String {
        switch kind {
        case .group: TeamsPlace.groups
        case .knowledge: TeamsPlace.knowledge
        case .host: TeamsPlace.hosts
        case .hit: TeamsPlace.directory
        }
    }

    /// The object in a sentence: "this group".
    var noun: String {
        switch kind {
        case .group: "group"
        case .knowledge: "knowledge item"
        case .host: "host"
        case .hit: "resource"
        }
    }

    /// The request that opens it, through the window's own router. A knowledge item's names a
    /// version when one is given.
    func request(version: Int? = nil) -> CommanderOpenRequest {
        switch kind {
        case .group: CommanderOpenRequest(place: TeamsPlace.groups, server: server, item: .group(id))
        case .knowledge: CommanderOpenRequest(place: TeamsPlace.knowledge, server: server, item: .knowledge(id, version: version))
        case .host: CommanderOpenRequest(place: TeamsPlace.hosts, server: server, item: .host(resource: id))
        case .hit: CommanderOpenRequest(place: TeamsPlace.directory, server: server, item: .reputation(resource: id))
        }
    }

    /// Its link, exactly as the codec writes it. Nil when an ID can't be linked, and for a kind
    /// the codec declares no address for: a directory resource has none.
    func link(version: Int? = nil) -> String? { CommanderLinkCodec.url(for: request(version: version))?.absoluteString }

    /// What the detail says it was asked for while nothing lists it: the IDs and nothing else.
    var facts: [NeedsYouFact] {
        let label = switch kind {
        case .group: "Group"
        case .knowledge: "Item"
        case .host: "Host"
        case .hit: "Resource"
        }
        return [NeedsYouFact(label: label, value: id, isData: true), NeedsYouFact(label: "Server", value: server, isData: true)]
    }
}

/// How Groups and Knowledge show their open object. It says nothing about which one is open:
/// that is the window's selection (`TeamsPagesSelection.group`, `.knowledge`, `.knowledgeVersion`).
struct TeamsDetailReviewState: Equatable, Sendable {
    /// The mode each object was last shown in, by kind and key.
    private(set) var modes: [String: NeedsYouReviewMode] = [:]
    /// The row the keyboard goes back to, by place.
    private(set) var returns: [String: NeedsYouReviewState.Return] = [:]

    private static func slot(_ target: TeamsDetailTarget) -> String { "\(target.kind.rawValue):\(target.key)" }

    /// An object never opened is shown beside the list, as on Needs you.
    func mode(for target: TeamsDetailTarget) -> NeedsYouReviewMode { modes[Self.slot(target)] ?? .aside }

    /// Sets the mode of one object only.
    mutating func setMode(_ mode: NeedsYouReviewMode, for target: TeamsDetailTarget) { modes[Self.slot(target)] = mode }

    func returnTo(on place: String) -> NeedsYouReviewState.Return? { returns[place] }

    /// Closes the open object of a place and names the row focus returns to: its own row when it
    /// is still listed, otherwise the first row, otherwise none.
    mutating func close(row: String?, on place: String, rows: [String]) {
        let target = row.flatMap { rows.contains($0) ? $0 : nil } ?? rows.first
        returns[place] = target.map { NeedsYouReviewState.Return(id: $0, token: (returns[place]?.token ?? 0) + 1) }
    }
}

/// That state for this launch, as `NetworkWorkReviewStore` keeps the network's: never written
/// to disk and never sent.
@Observable @MainActor
final class TeamsDetailReviewStore {
    static let launch = TeamsDetailReviewStore()

    var state = TeamsDetailReviewState()

    init() {}
}

enum TeamsDetailReview {
    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    /// The object a page shows open: the selection's, unless a form the page draws is open. Nil
    /// while none is.
    static func subject(selected: String?, composer: TeamsComposer?, on place: String) -> String? {
        switch composer {
        // The scaffold draws New workspace on every page; each page draws its own form.
        case .workspace?: return nil
        case .group?: return place == TeamsPlace.groups ? nil : selected
        case .knowledge?: return place == TeamsPlace.knowledge ? nil : selected
        default: return selected
        }
    }

    /// Whether pressing a row opens it. The open object's own row opens nothing: opening a
    /// knowledge item again would read its latest in place of the version shown.
    static func opens(_ row: String, shown: String?) -> Bool { row != shown }

    /// The name a row is brought into view by: the open row in the list beside it, and the row a
    /// closed object returns to.
    static func reveal(_ prefix: String, row: String, isSelected: Bool, revealsSelected: Bool,
                       returnTo: NeedsYouReviewState.Return?) -> String? {
        if revealsSelected && isSelected { return "\(prefix)-open-\(row)" }
        if let returnTo, returnTo.id == row { return "\(prefix)-return-\(row)-\(returnTo.token)" }
        return nil
    }
}

/// How the open object is shown, and what its bar asks for.
struct TeamsDetailChrome {
    let shown: NeedsYouReviewMode
    let mode: NeedsYouReviewMode
    /// False when the window is too narrow to show the object beside the list.
    let offersAside: Bool
    let close: () -> Void
    let setMode: (NeedsYouReviewMode) -> Void
    let copy: (String) -> Void
}

extension View {
    /// A Teams detail that scrolls on its own and keeps its actions at its foot (`TeamsDetail`,
    /// `TeamsCardDetail`), drawn in a page aside. It takes the aside's whole height and, past the
    /// aside's padding, its whole width, so the aside's own scroll view has nothing to scroll and
    /// the detail's footer stays in view, as the network pages' details do.
    func teamsFillsPageAside() -> some View {
        containerRelativeFrame(.vertical).padding(-Space.m)
    }
}

/// A table row whose cells are the one way into its object, laid out as `ShellTableRow` lays out
/// its cells, so it lines up with the header. It takes the keyboard back when the detail closes,
/// Space and Return open it, and its menu copies the object's link.
struct TeamsDetailRow<Cells: View, Verbs: View>: View {
    @Environment(\.theme) private var theme
    /// The row's ID: the selection's key.
    let id: String
    let spoken: String
    let identifier: String
    var isSelected = false
    let help: String
    let copyTitle: String
    let focus: NeedsYouRowFocus
    let open: () -> Void
    var copyLink: (() -> Void)? = nil
    /// The room kept for the verbs, so every row's cells line up with the header. Zero draws none.
    var trailing: CGFloat = 0
    @ViewBuilder var cells: Cells
    /// The row's own buttons after its cells. They stay buttons of their own, outside the opening one.
    @ViewBuilder var verbs: Verbs

    var body: some View {
        HStack(spacing: Space.m) {
            Button(action: open) {
                HStack(spacing: Space.m) { cells }
                    .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .modifier(ReviewRowOpening(id: id, spoken: spoken, identifier: identifier, isSelected: isSelected, help: help,
                                       copyTitle: copyTitle, focus: focus, open: open, copyLink: copyLink))
            .accessibilityHint(isSelected ? "Shown in the details" : "Shows its details")
            if trailing > 0 {
                ZStack(alignment: .trailing) {
                    Color.clear.frame(width: trailing, height: 1)
                    verbs
                }
            }
        }
        .padding(.horizontal, Space.m)
        .frame(minHeight: theme.space.rowHeight)
        .modifier(ShellSelectable(isSelected: isSelected))
    }
}

extension TeamsDetailRow where Verbs == EmptyView {
    init(id: String, spoken: String, identifier: String, isSelected: Bool = false, help: String, copyTitle: String,
         focus: NeedsYouRowFocus, open: @escaping () -> Void, copyLink: (() -> Void)? = nil, @ViewBuilder cells: () -> Cells) {
        self.init(id: id, spoken: spoken, identifier: identifier, isSelected: isSelected, help: help, copyTitle: copyTitle,
                  focus: focus, open: open, copyLink: copyLink, trailing: 0, cells: cells) { EmptyView() }
    }
}

/// An object nothing lists, as the body of the detail: one sentence and what was asked for.
struct TeamsDetailUnlisted: View {
    @Environment(\.theme) private var theme
    let text: String
    var lamp: MultiplayerLamp.Kind = .off
    var facts: [NeedsYouFact] = []

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            ShellNote(text: text, lamp: lamp).themePanel()
            if !facts.isEmpty { NeedsYouFactList(facts: facts) }
        }
        .padding(.horizontal, theme.space.sectionInset)
        .padding(.vertical, Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityIdentifier("teams-detail-unlisted")
    }
}

/// The page's rows in the column beside the open object: the page's title with its one action,
/// the band's heading and the page's own narrow table.
struct TeamsDetailCompactList<Action: View, Table: View>: View {
    let place: String
    let pages: TeamsPages
    let heading: String
    let count: String
    /// The page's one way to start something, kept in reach while an object is open.
    @ViewBuilder var action: Action
    @ViewBuilder var table: Table

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: pages.content.kicker(for: place), title: pages.content.title(for: place)) { action }
        } content: {
            VStack(alignment: .leading, spacing: Space.s + 2) {
                ShellBandHeading(title: heading, count: count)
                table
            }
        }
        .accessibilityIdentifier("teams-detail-compact")
    }
}

/// The open group or item. Its first row is the way back, how it is shown, its link and close;
/// then what Teams is doing, the object's name and server, the tray's organism for it, and its
/// actions at the foot. Beside the list or as a full view it is the same organism; only its
/// measure changes.
struct TeamsDetail<Content: View, Footer: View>: View {
    @Environment(\.theme) private var theme
    let target: TeamsDetailTarget
    let title: String
    /// The server's ID for its swatch. Nil for a server that isn't saved.
    let serverID: String?
    let serverName: String
    let chrome: TeamsDetailChrome
    var state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil
    /// One line of context at the foot, beside the actions.
    var note: String? = nil
    /// The link the bar copies. Nil offers none.
    let link: String?
    /// A confirmation in the body waits for its answer. Its Keep takes Escape, so the bar's Back,
    /// close and mode wait with it; Keep, then Escape again, goes back.
    var holdsBar = false
    /// Teams' own alert is drawn here too: the page is under the open object.
    var pages: TeamsPages? = nil
    @ViewBuilder var content: Content
    @ViewBuilder var footer: Footer
    @AccessibilityFocusState private var titleFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: target.noun, heading: "Details", shown: chrome.shown, mode: chrome.mode,
                            offersAside: chrome.offersAside, link: link, backTitle: TeamsPlace.title(target.place),
                            close: chrome.close, setMode: chrome.setMode, copy: chrome.copy)
                .disabled(holdsBar)
            ThemeRule()
            if let pages, pages.content.working != nil || pages.content.failure != nil || pages.content.notice != nil {
                alert(pages).padding(.horizontal, theme.space.sectionInset).padding(.vertical, Space.s)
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
        .accessibilityIdentifier("teams-detail")
        // VoiceOver lands on the object's name. The keyboard stays where it was.
        .onAppear { titleFocused = true }
        .onChange(of: target) { titleFocused = true }
    }

    /// The object's name and the server it is on, as the inspector's header drew them.
    private var head: some View {
        HStack(alignment: .center, spacing: Space.s) {
            if let serverID { MultiplayerSwatch(color: MultiplayerTheme.swatch(for: serverID)) }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader).accessibilityFocused($titleFocused)
                if !serverName.isEmpty {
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

    /// What Teams is doing now, why its last action failed, or what it last confirmed.
    @ViewBuilder private func alert(_ pages: TeamsPages) -> some View {
        let state = pages.content
        if let working = state.working {
            ShellAlertBand(kind: .progress, text: working)
        } else if let failure = state.failure {
            ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) })
        } else if let notice = state.notice {
            ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) })
        }
    }
}

extension TeamsDetail where Footer == EmptyView {
    init(target: TeamsDetailTarget, title: String, serverID: String?, serverName: String, chrome: TeamsDetailChrome,
         state: (lamp: MultiplayerLamp.Kind, text: String, tone: Tone)? = nil, note: String? = nil, link: String?,
         holdsBar: Bool = false, pages: TeamsPages? = nil, @ViewBuilder content: () -> Content) {
        self.init(target: target, title: title, serverID: serverID, serverName: serverName, chrome: chrome, state: state,
                  note: note, link: link, holdsBar: holdsBar, pages: pages, content: content) { EmptyView() }
    }
}

// MARK: - The page for a place

/// The full-size page for a Teams place.
struct TeamsPageView: View {
    let place: String
    let pages: TeamsPages

    var body: some View {
        switch place {
        case TeamsPlace.groups: TeamsGroupsPage(pages: pages)
        case TeamsPlace.hosts: TeamsHostsPage(pages: pages)
        case TeamsPlace.knowledge: TeamsKnowledgePage(pages: pages)
        case TeamsPlace.directory: TeamsDirectoryPage(pages: pages)
        case TeamsPlace.admin: TeamsAdminPage(pages: pages)
        default: TeamsWorkspacePage(place: place, pages: pages)
        }
    }
}
