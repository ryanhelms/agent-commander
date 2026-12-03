import SwiftUI

// ATOMIC LEVEL: Organisms and pages (Teams, the team tools).
// Groups, Hosts, Knowledge, Directory and Admin. Each is a collection beside an inspector, like
// the network pages. The group page, the run-on-host page, the knowledge form and item page and
// the reputation page are the tray's, used as they are inside the inspector. The policy form is
// drawn again at page scale from the tray's own fields, because the tray's form carries its
// moderation fields with it.
//
//   TeamsGroupsPage, TeamsHostsPage, TeamsKnowledgePage, TeamsDirectoryPage, TeamsAdminPage   pages
//   WindowFocus.knowledgeRows   the library rows' leaves in the window's keyboard focus
//   TeamsPolicyForm     the relay policy at page scale (organism)
//   TeamsPolicyChange   what a policy draft changes, in words (values)
//   TeamsPageView       the page for a Teams place

// MARK: - Groups

extension WindowFocus {
    var groupRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "group-row") }
    var groupCompactRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "group-compact-row") }
}

private struct TeamsLinkedReviewNote: View {
    let linked: TeamsLinkedReview

    var body: some View {
        let subject = linked.link.subject.rawValue
        VStack(alignment: .leading, spacing: Space.s) {
            NetworkInspectorNote(text: linked.isSettled
                ? "No \(subject) with this ID is listed for you on the server this link names."
                : "Looking for this \(subject)…")
            NeedsYouFactList(facts: [
                .init(label: "\(subject.capitalized) ID", value: linked.link.id, isData: true),
                .init(label: "Server ID", value: linked.link.server, isData: true)
            ])
        }
    }
}

struct TeamsGroupsPage: View {
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenGroup: String?
    let pages: TeamsPages

    private static let name = ShellColumn(title: "group")
    private static let role = ShellColumn(title: "you are", width: 76)
    private static let members = ShellColumn(title: "members", width: 132)
    private static let server = ShellColumn(title: "server", width: NetworkLayout.serverColumn)

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private var reviewedGroup: String? {
        guard !pages.content.isUnavailable || pages.selection.linkedReview?.link.subject == .group else { return nil }
        switch pages.selection.composer {
        case .group?, .workspace?: return nil
        default: return pages.selection.group
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in
            let width = geometry.size.width
            let rows = pages.content.groupRows
            let key = reviewedGroup
            let review = pages.selection.groupReview
            let shown = key.map { NeedsYouReviewLayout.shown(review.mode(for: $0), width: width) }
            overview(rows, focus: focus.groupRows, covered: shown != nil)
                .disabled(shown != nil)
                .accessibilityHidden(shown != nil)
                .overlay(alignment: .topLeading) {
                    if let key, let shown {
                        HStack(spacing: 0) {
                            if shown == .aside {
                                compactList(rows, focus: focus.groupCompactRows).frame(width: NeedsYouReviewLayout.listWidth)
                                ThemeRule(vertical: true)
                            }
                            detail(key, shown: shown, width: width).id(key)
                        }
                        .frame(width: width)
                        .frame(maxHeight: .infinity, alignment: .topLeading)
                        .background(theme.color.window.color)
                        .transition(.opacity)
                    }
                }
                .animation(theme.motion.animation(theme.motion.standard), value: shown)
        }
    }

    @ViewBuilder private var newGroup: some View {
        if let server = pages.content.servers.first {
            Button("New group…") { pages.send(.newGroup(server: server.id)) }.buttonStyle(ThemeButtonStyle())
                .accessibilityIdentifier("teams-new-group")
        }
    }

    private func overview(_ rows: [TeamsGroupRow], focus: WindowFocusScope, covered: Bool) -> some View {
        let returnTo = pages.selection.groupReview.returnTo
        return TeamsPageScaffold(place: TeamsPlace.groups, pages: pages) {
            newGroup
        } content: {
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Groups", count: "\(rows.count)")
                    table(rows, focus: focus, returnTo: returnTo)
                        .modifier(NetworkApprovalRowReturn(returnTo: returnTo, listed: rows.map(\.id), isCovered: covered,
                                                           rows: focus, voiceOver: $spokenGroup))
                }
            } inspector: {
                inspector
            }
        }
    }

    private func compactList(_ rows: [TeamsGroupRow], focus: WindowFocusScope) -> some View {
        WorkspacePage {
            PageHeader(kicker: pages.content.kicker(for: TeamsPlace.groups), title: TeamsPlace.title(TeamsPlace.groups)) { newGroup }
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Groups", count: "\(rows.count)")
                table(rows, focus: focus, compact: true)
            }
        }
        .accessibilityIdentifier("teams-group-compact")
    }

    private func table(_ rows: [TeamsGroupRow], focus: WindowFocusScope, compact: Bool = false,
                       returnTo: NeedsYouReviewState.Return? = nil) -> some View {
        ShellTable(columns: compact ? [Self.name, Self.role] : [Self.name, Self.role, Self.members, Self.server], items: rows,
                   empty: "You are in no group yet. Create one to grant things to several friends at once.") { row in
            let selected = pages.selection.group == row.id
            let subtitle = compact ? "\(row.group.memberTitle), \(row.serverName)"
                : row.isOwner ? "You decide who is in it" : "Owned by \(row.group.owner.multiplayerDisplay)"
            let reveal = compact && selected ? "teams-group-open-\(row.id)"
                : returnTo.flatMap { $0.id == row.id ? "teams-group-return-\(row.id)-\($0.token)" : nil }
            ShellTableRow(isSelected: selected,
                          spoken: "\(row.group.name.multiplayerDisplay), \(row.group.memberTitle), \(row.isOwner ? "you own it" : "member"), on \(row.serverName)",
                          hint: "Shows its members", select: { pages.send(.openGroup(row.id)) },
                          focus: (scope: focus, voiceOver: $spokenGroup, key: row.id)) {
                ShellCellText(title: row.group.name.multiplayerDisplay, detail: subtitle).shellCell(Self.name)
                ThemeBadge(text: row.isOwner ? "Owner" : "Member", tone: row.isOwner ? .focus : .neutral)
                    .shellCell(Self.role)
                if !compact {
                    HStack(spacing: Space.xs) {
                        ForEach(row.group.members.prefix(4), id: \.self) { member in
                            ThemeAvatar(image: nil, name: member.multiplayerDisplay, size: 20)
                        }
                        ShellCellFigure(text: "\(row.group.members.count)")
                    }
                    .shellCell(Self.members)
                    ShellServerTag(id: row.server, name: row.serverName).shellCell(Self.server)
                }
            }
            .padding(.vertical, Space.xs)
            .accessibilityIdentifier("teams-group-\(row.group.id)")
            .contextMenu {
                if let link = TeamsReviewLink(subject: .group, key: row.id) {
                    Button("Copy Link to Group") { link.copy() }
                }
            }
            .modifier(NeedsYouRowReveal(id: reveal))
        }
    }

    private func detail(_ key: String, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let state = pages.content
        let link = pages.selection.canShowReview(.group, key: key, in: state) && state.group(key) != nil
            ? TeamsReviewLink(subject: .group, key: key) : nil
        return VStack(alignment: .leading, spacing: 0) {
            NeedsYouReviewBar(shown: shown, mode: pages.selection.groupReview.mode(for: key),
                              offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: link?.url?.absoluteString,
                              origin: TeamsPlace.title(TeamsPlace.groups), identifier: "teams-group-review", subject: "group") { action in
                switch action {
                case .close: pages.send(.openGroup(nil))
                case .setMode(let mode): pages.send(.showGroup(mode, group: key))
                case .copy: link?.copy()
                case .answer, .choose, .openSource: break
                }
            }
            ThemeRule()
            if let working = state.working {
                ShellAlertBand(kind: .progress, text: working)
            } else if let failure = state.failure {
                ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) })
            } else if let notice = state.notice {
                ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) })
            }
            reviewInspector(key)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("teams-group-review")
    }

    @ViewBuilder private func reviewInspector(_ key: String) -> some View {
        let state = pages.content
        if let found = state.group(key), pages.selection.canShowReview(.group, key: key, in: state) {
            let owner = found.group.isOwned(by: found.server.handle)
            let busy = pages.isRunning("group", key)
            let removing: String? = {
                if case .removeMember(let handle, let group)? = pages.selection.confirming, group == key { return handle }
                return nil
            }()
            NetworkInspector(title: found.group.name.multiplayerDisplay, serverID: found.server.id, serverName: found.server.name,
                             state: owner ? (.on, "Owner", .focus) : (.off, "Member", .neutral)) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 0) {
                        groupDetail(found.group, on: found.server, key: key, busy: busy, removing: removing)
                    }
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .scrollBounceBehavior(.basedOnSize)
            } footer: {
                if owner {
                    Button("Delete group…") { pages.send(.askDeleteGroup(key)) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .danger))
                        .disabled(busy || pages.selection.confirming == .deleteGroup(key))
                }
            }
        } else if let linked = pages.selection.linkedReview, linked.link.subject == .group, linked.link.key == key {
            TeamsLinkedReviewNote(linked: linked)
        } else if let parts = TeamsKey.split(key) {
            let server = state.server(parts.server)
            NetworkInspector(title: "Group", serverID: server?.id, serverName: server?.name,
                             state: (.off, "No longer listed", .neutral)) {
                ThemeBand {
                    VStack(alignment: .leading, spacing: Space.m) {
                        ShellNote(text: Self.goneText(serverName: server?.name))
                        NeedsYouFactList(facts: [.init(label: "Group ID", value: parts.id, isData: true),
                                                 .init(label: "Server ID", value: parts.server, isData: true)])
                    }
                }
            }
            .accessibilityIdentifier("teams-group-unlisted")
        }
    }

    @ViewBuilder private func groupDetail(_ group: MultiplayerGroup, on server: TeamsPagesContent.Server,
                                          key: String, busy: Bool, removing: String?) -> some View {
        if pages.selection.confirming == .deleteGroup(key) {
            // The window's own second press: the tray's reads "Its 1 member lose".
            ThemeBand{
                MultiplayerInlineConfirm(message: Self.deleteQuestion(group),
                                         keepTitle: "Keep group", confirmTitle: "Delete group", isBusy: busy,
                                         onCancel: { pages.send(.cancelConfirmation) }, onConfirm: { pages.send(.confirm) })
            }
        }
        MultiplayerGroupPage(group: group, handle: server.handle,
                             addable: pages.content.addable(to: group, on: server.id), isBusy: busy,
                             confirmingDelete: false, confirmingRemoval: removing,
                             onAdd: { pages.send(.addMember($0, group: key)) },
                             onRemove: { pages.send(.askRemoveMember($0, group: key)) },
                             onConfirmRemove: { _ in pages.send(.confirm) },
                             onCancelDelete: { pages.send(.cancelConfirmation) },
                             onConfirmDelete: { pages.send(.confirm) })
    }

    @ViewBuilder private var inspector: some View {
        let state = pages.content
        if case .group(let server)? = pages.selection.composer {
            NetworkInspector(title: "New group", serverID: server, serverName: state.serverName(server),
                             note: "You own it and add friends to it.", close: { pages.send(.closeComposer) }) {
                TeamsFormBand(refusal: state.refusal) {
                    ThemeBand{
                        VStack(alignment: .leading, spacing: Space.m) {
                            if state.servers.count > 1 {
                                ThemeLabeledField(label: "Server") {
                                    ThemeMenuField(label: "Server", placeholder: "Choose a server",
                                                         options: state.servers.map { ($0.id, $0.name) },
                                                         selection: Binding(get: { server }, set: { pages.send(.newGroup(server: $0)) }))
                                }
                            }
                            ThemeLabeledField(label: "Name", hint: "Members see this name.") {
                                ThemeTextField(label: "Group name", placeholder: "Relay crew", text: pages.drafts.groupName)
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
            NetworkInspectorNote(text: "Choose a group to see who is in it. You can add friends to a group you own.")
        }
    }
}

extension TeamsGroupsPage {
    /// "Its 1 member loses every grant", "Its 3 members lose every grant".
    static func deleteQuestion(_ group: MultiplayerGroup) -> String {
        "Delete \(group.name.multiplayerDisplay)? Its \(group.memberTitle) \(group.members.count == 1 ? "loses" : "lose") every grant made to the group."
    }

    private static func goneText(serverName: String?) -> String {
        guard let serverName else { return "This group’s server is no longer listed." }
        return "\(serverName) no longer lists this group for you."
    }
}

// MARK: - Hosts

extension WindowFocus {
    var hostRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "host-row") }
    var hostCompactRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "host-compact-row") }
}

struct TeamsHostsPage: View {
    @Environment(\.theme) private var theme
    @AccessibilityFocusState private var spokenHost: String?
    let pages: TeamsPages

    private static let host = ShellColumn(title: "host")
    private static let commands = ShellColumn(title: "enrolled commands")
    private static let grants = ShellColumn(title: "grants", width: 52, alignment: .trailing)
    private static let access = ShellColumn(title: "access", width: 88)
    private static let verbs: CGFloat = 72

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus: focus) }
    }

    private func reviewed(width: CGFloat, focus: WindowFocus) -> some View {
        let state = pages.content
        let rows = state.hostRows.map(\.id) + state.offeredHostRows.map(\.id)
        let key: String?
        if case .workspace? = pages.selection.composer {
            key = nil
        } else if let linked = pages.selection.linkedReview, linked.link.subject == .host {
            key = linked.link.key
        } else {
            key = pages.selection.host.flatMap { rows.contains($0) && !state.isUnavailable ? $0 : nil }
        }
        let review = pages.selection.hostReview
        let shown = key.map { NeedsYouReviewLayout.shown(review.mode(for: $0), width: width) }
        return TeamsPageScaffold(place: TeamsPlace.hosts, pages: pages) {
            NetworkSplit {
                tables(focus: focus.hostRows, returnTo: review.returnTo)
                    .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo, listed: rows, isCovered: shown != nil,
                                                       rows: focus.hostRows, voiceOver: $spokenHost))
            } inspector: {
                NetworkInspectorNote(text: "Choose a host. On a friend’s host you choose an enrolled command, run it and read the end of its output.")
            }
        }
        .disabled(shown != nil)
        .accessibilityHidden(shown != nil)
        .overlay(alignment: .topLeading) {
            if let key, let shown {
                HStack(spacing: 0) {
                    if shown == .aside {
                        compactList(focus.hostCompactRows, count: rows.count)
                            .frame(width: NeedsYouReviewLayout.listWidth)
                        ThemeRule(vertical: true)
                    }
                    detail(key, shown: shown, width: width).id(key)
                }
                .frame(width: width)
                .frame(maxHeight: .infinity, alignment: .topLeading)
                .background(theme.color.window.color)
                .transition(.opacity)
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }

    private func compactList(_ focus: WindowFocusScope, count: Int) -> some View {
        WorkspacePage {
            PageHeader(kicker: pages.content.kicker(for: TeamsPlace.hosts), title: TeamsPlace.title(TeamsPlace.hosts)) { EmptyView() }
        } content: {
            VStack(alignment: .leading, spacing: Space.m) {
                ShellBandHeading(title: "Hosts", count: "\(count)")
                tables(focus: focus, compact: true, returnTo: nil)
            }
        }
        .accessibilityIdentifier("teams-host-compact")
    }

    private func tables(focus: WindowFocusScope, compact: Bool = false, returnTo: NeedsYouReviewState.Return?) -> some View {
        let state = pages.content
        return VStack(alignment: .leading, spacing: compact ? Space.m : theme.space.sectionGap) {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "You lend", count: "\(state.hostRows.count)",
                                 note: compact ? nil : "Nothing runs on your Mac except these commands.")
                ShellTable(columns: compact ? [Self.host, Self.grants] : [Self.host, Self.commands, Self.grants],
                           trailing: compact ? 0 : Self.verbs, items: state.hostRows,
                           empty: "You lend no host. Enroll a command in agentctl to lend this Mac.") { row in
                    lentRow(row, focus: focus, compact: compact, returnTo: returnTo)
                }
            }
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Friends lend", count: "\(state.offeredHostRows.count)",
                                 note: compact ? nil : "Each run follows the owner’s grant and approval.")
                ShellTable(columns: compact ? [Self.host, Self.access] : [Self.host, Self.commands, Self.access],
                           trailing: compact ? 0 : Self.verbs, items: state.offeredHostRows,
                           empty: "No friend lends a host on your servers.") { row in
                    offeredRow(row, focus: focus, compact: compact, returnTo: returnTo)
                }
            }
        }
    }

    private func lentRow(_ row: TeamsHostRow, focus: WindowFocusScope, compact: Bool,
                         returnTo: NeedsYouReviewState.Return?) -> some View {
        ShellTableRow(isSelected: pages.selection.host == row.id,
                      spoken: "\(row.host.name.multiplayerDisplay), \(MultiplayerPlural.count(row.host.commands.count, "command")), \(MultiplayerPlural.count(row.host.grants, "grant"))",
                      hint: "Shows its enrolled commands", select: { pages.send(.openHost(row.id)) },
                      trailing: compact ? 0 : Self.verbs, focus: (scope: focus, voiceOver: $spokenHost, key: row.id)) {
            hostCell(row.host.name, detail: [row.host.environment, row.serverName], tone: .focus).shellCell(Self.host)
            if !compact {
                ShellCellText(title: row.host.commands.map(\.name.multiplayerDisplay).joined(separator: ", "), isData: true)
                    .shellCell(Self.commands)
            }
            ShellCellFigure(text: "\(row.host.grants)").shellCell(Self.grants)
        } verbs: {
            MultiplayerVerbStrip(verbs: [
                MultiplayerRowVerb(id: "share", title: "Share…", hint: "Opens the share sheet for \(row.host.name.multiplayerDisplay)",
                                   action: { pages.send(.shareHost(resource: row.host.id, server: row.server)) })
            ])
        }
        .padding(.vertical, Space.xs)
        .accessibilityIdentifier("teams-lent-host-\(row.host.id)")
            .contextMenu {
                if let link = TeamsReviewLink(subject: .host, key: row.id) {
                    Button("Copy Link to Host") { link.copy() }
                }
            }
        .modifier(NeedsYouRowReveal(id: reveal(row.id, compact: compact, returnTo: returnTo)))
    }

    private func hostCell(_ name: String, detail: [String], tone: Tone) -> some View {
        HStack(spacing: Space.s) {
            MultiplayerMark(symbol: "cpu", tone: tone, size: 22)
            ShellCellText(title: name.multiplayerDisplay, detail: detail.filter { !$0.isEmpty }.map(\.multiplayerDisplay).joined(separator: ", "))
        }
    }

    private func offeredRow(_ row: TeamsOfferedHostRow, focus: WindowFocusScope, compact: Bool,
                            returnTo: NeedsYouReviewState.Return?) -> some View {
        let entry = row.entry, usable = entry.canRunOnHost
        let last = row.run.map { "Last run: exit \($0.exitCode), \(MultiplayerPlural.count($0.seconds, "second"))" }
        return ShellTableRow(isSelected: pages.selection.host == row.id,
                             spoken: "\(entry.name.multiplayerDisplay), \(entry.owner.multiplayerDisplay), \(usable ? "you can run on it" : "not granted")\(NetworkSpoken.suffix(last))",
                             hint: "Shows what you can run on it", select: { pages.send(.openHost(row.id)) },
                             trailing: compact ? 0 : Self.verbs, focus: (scope: focus, voiceOver: $spokenHost, key: row.id)) {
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
                                       action: { pages.send(.openHost(row.id)) })
                ])
            } else {
                MultiplayerVerbStrip(verbs: [
                    MultiplayerRowVerb(id: "request", title: "Request", hint: "Asks \(entry.owner.multiplayerDisplay) for access",
                                       action: { pages.send(.requestHost(resource: entry.id, server: row.server)) })
                ])
            }
        }
        .padding(.vertical, Space.xs)
        .accessibilityIdentifier("teams-host-\(entry.id)")
            .contextMenu {
                if let link = TeamsReviewLink(subject: .host, key: row.id) {
                    Button("Copy Link to Host") { link.copy() }
                }
            }
        .modifier(NeedsYouRowReveal(id: reveal(row.id, compact: compact, returnTo: returnTo)))
    }

    private func reveal(_ key: String, compact: Bool, returnTo: NeedsYouReviewState.Return?) -> String? {
        if compact, pages.selection.host == key { return "teams-host-open-\(key)" }
        if let returnTo, returnTo.id == key { return "teams-host-return-\(key)-\(returnTo.token)" }
        return nil
    }

    private func detail(_ key: String, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let state = pages.content
        let link = pages.selection.canShowReview(.host, key: key, in: state) &&
            (state.host(key) != nil || state.offeredHost(key) != nil) ? TeamsReviewLink(subject: .host, key: key) : nil
        return VStack(alignment: .leading, spacing: 0) {
            NeedsYouReviewBar(shown: shown, mode: pages.selection.hostReview.mode(for: key),
                              offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: link?.url?.absoluteString,
                              origin: TeamsPlace.title(TeamsPlace.hosts), identifier: "teams-host-review", subject: "host") { action in
                switch action {
                case .close: pages.send(.openHost(nil))
                case .setMode(let mode): pages.send(.showHost(mode, host: key))
                case .copy: link?.copy()
                case .answer, .choose, .openSource: break
                }
            }
            ThemeRule()
            if let working = state.working {
                ShellAlertBand(kind: .progress, text: working)
            } else if let failure = state.failure {
                ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) })
            } else if let notice = state.notice {
                ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) })
            }
            inspector(key)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("teams-host-review")
    }

    private func reviewContent(@ViewBuilder _ content: () -> some View) -> some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 0, content: content)
                .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                .frame(maxWidth: .infinity, alignment: .topLeading)
        }
        .scrollBounceBehavior(.basedOnSize)
    }

    @ViewBuilder private func inspector(_ key: String) -> some View {
        let state = pages.content
        if let linked = pages.selection.linkedReview, linked.link.subject == .host, linked.link.key == key,
           !pages.selection.canShowReview(.host, key: key, in: state) {
            TeamsLinkedReviewNote(linked: linked)
        } else if let found = state.offeredHost(key), let host = pages.host {
            // The network model's own host: it keeps the draft and shows the run's exit code and output.
            NetworkInspector(title: "Run on \(found.entry.name.multiplayerDisplay)", serverID: found.server.id, serverName: found.server.name,
                             state: found.entry.canRunOnHost ? (.on, "Granted", .working) : (.off, "Offered", .neutral)) {
                reviewContent { host(.hostRun(resource: key)) }
            }
        } else if let found = state.offeredHost(key) {
            let entry = found.entry, running = pages.isRunning("host", key)
            NetworkInspector(title: "Run on \(entry.name.multiplayerDisplay)", serverID: found.server.id, serverName: found.server.name,
                             state: entry.canRunOnHost ? (.on, "Granted", .working) : (.off, "Offered", .neutral),
                             note: running ? "Running on \(entry.owner.multiplayerDisplay)’s Mac…" : "The output’s last 64 KB comes back.") {
                reviewContent {
                    MultiplayerHostRunPage(draft: pages.drafts.hostRun, entry: entry, reply: running ? nil : state.hostRuns[key])
                }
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
            NetworkInspector(title: found.host.name.multiplayerDisplay, serverID: found.server.id, serverName: found.server.name,
                             note: MultiplayerPlural.count(found.host.grants, "grant")) {
                reviewContent { enrolledCommands(found.host) }
            } footer: {
                Button("Share…") { pages.send(.shareHost(resource: found.host.id, server: found.server.id)) }
                    .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
            }
        }
    }

    private func enrolledCommands(_ host: TeamsHost) -> some View {
        ThemeBand {
            VStack(alignment: .leading, spacing: 2) {
                MultiplayerBandHeading(title: "Enrolled commands", count: "\(host.commands.count)") { EmptyView() }
                ForEach(Array(host.commands.enumerated()), id: \.element.id) { index, command in
                    if index > 0 { ThemeRule() }
                    HStack(spacing: Space.s) {
                        Text(command.name.multiplayerDisplay).font(ThemeRole.data).foregroundStyle(ThemeRole.foreground)
                            .lineLimit(1).textSelection(.enabled)
                        Spacer(minLength: Space.s)
                        if !command.environment.isEmpty { ThemeBadge(text: command.environment.multiplayerDisplay) }
                        ThemeBadge(text: command.allowArgs ? "Takes arguments" : "Fixed arguments",
                                         tone: command.allowArgs ? .attention : .neutral)
                    }
                    .frame(minHeight: 30)
                    .accessibilityElement(children: .combine)
                }
                Text("Each is a fixed argument array with a working directory. A friend with a grant chooses one by name.")
                    .font(ThemeRole.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    .padding(.top, Space.s)
            }
        }
    }
}

// MARK: - Knowledge

extension WindowFocus {
    /// Teams › Knowledge's keyboard leaves in the window that draws the page
    /// (ShellWindowFocus.swift): a library row, by its item key `server/item`.
    var knowledgeRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "knowledge-row") }
}

/// Teams, Knowledge. An item opens in its review: beside the library in the page's aside, or as a
/// full view over the page, chosen per item, with the parts of the Approvals review
/// (NetworkApprovalReview.swift). In a window too narrow for both, it is the full view. The
/// version being read is the window's selection, so it is the same in either view, and Install
/// names and acts on that version only. Share… stays a form in the aside.
struct TeamsKnowledgePage: View {
    @Environment(\.theme) private var theme
    let pages: TeamsPages
    /// The library row VoiceOver is on. The keyboard's row is the window's (`knowledgeRows`).
    @AccessibilityFocusState private var spokenRow: String?

    private static let item = ShellColumn(title: "item")
    private static let visible = ShellColumn(title: "visible to")
    private static let version = ShellColumn(title: "version", width: 48, alignment: .trailing)
    private static let updated = ShellColumn(title: "shared", width: 124, alignment: .trailing)

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus) }
    }

    /// The item in review, by its key: the one the selection names, unless the Share form has the aside.
    private var openKey: String? { sharing ? nil : pages.selection.knowledge }

    /// The page with the open item beside it, or under its full view. The page stays in place
    /// under a full view, so closing it returns to the same row at the same scroll position.
    private func reviewed(width: CGFloat, _ focus: WindowFocus) -> some View {
        let state = pages.content, rows = state.knowledgeRows
        let key = openKey
        let review = pages.selection.knowledgeReview
        let shown = key.map { NeedsYouReviewLayout.shown(review.mode(for: $0), width: width) }
        let covered = sharing || key != nil
        return TeamsPageScaffold(place: TeamsPlace.knowledge, pages: pages) {
            if let server = state.servers.first {
                Button("Share…") { pages.send(.startShare(server: server.id)) }.buttonStyle(ThemeButtonStyle())
                    .accessibilityIdentifier("teams-share-knowledge")
            }
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Library", count: "\(rows.count)")
                table(rows, focus: focus.knowledgeRows)
                    .modifier(NetworkApprovalRowReturn(returnTo: review.returnTo, listed: rows.map(\.id), isCovered: covered,
                                                       rows: focus.knowledgeRows, voiceOver: $spokenRow))
            }
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .pageAside(widthKey: Self.asideKey, isPresented: covered && shown != .full,
                       label: sharing ? "Share knowledge" : "Knowledge item") {
                aside(width: width)
            }
        }
        .disabled(shown == .full)
        .accessibilityHidden(shown == .full)
        .overlay {
            if shown == .full, let key {
                fullReview(key, width: width).transition(.opacity)
            }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }

    /// A row was pressed. The open item's own row changes nothing: opening it again would read
    /// the latest in place of the version being read.
    private func press(_ row: TeamsKnowledgeRow) {
        guard row.id != openKey else { return }
        pages.send(.openKnowledge(row.id))
    }

    private func table(_ rows: [TeamsKnowledgeRow], focus: WindowFocusScope) -> some View {
        let state = pages.content
        return ShellTable(columns: [Self.item, Self.visible, Self.version, Self.updated], items: rows,
                          empty: "Nothing is shared yet. Share a prompt, a skill or an MCP configuration.") { row in
                    let kind = MultiplayerKnowledgeKind.title(for: row.item.kind)
                    ShellTableRow(isSelected: pages.selection.knowledge == row.id,
                                  spoken: "\(row.item.name.multiplayerDisplay), \(kind), visible to \(row.visibility.lowercased()), version \(row.item.version)",
                                  hint: "Shows its content and versions", select: { press(row) },
                                  focus: (scope: focus, voiceOver: $spokenRow, key: row.id)) {
                        HStack(spacing: Space.s) {
                            MultiplayerMark(symbol: MultiplayerKnowledgeKind.symbol(for: row.item.kind), tone: row.isMine ? .focus : .neutral,
                                            size: 22)
                            ShellCellText(title: row.item.name.multiplayerDisplay,
                                          detail: "\(kind), \(row.isMine ? "by you" : "by \(TeamsPagesContent.owner(of: row.item).multiplayerDisplay)") on \(row.serverName)",
                                          detailWraps: true)
                        }
                        .shellCell(Self.item)
                        ShellCellText(title: row.visibility).shellCell(Self.visible)
                        ShellCellFigure(text: "v\(row.item.version)").shellCell(Self.version)
                        ShellCellFigure(text: row.item.createdAt.map { MultiplayerTime.display($0, now: state.now) } ?? "–")
                            .shellCell(Self.updated)
                    }
                    .padding(.vertical, Space.xs)
                    .accessibilityIdentifier("teams-knowledge-\(row.item.id)")
                    // The link opens this item here, on the version the row shows, and nothing more.
                    .contextMenu {
                        Button("Copy Link to Knowledge Item") {
                            TeamsKnowledgeLink(server: row.server, item: row.item.id, version: row.item.version)?.copy()
                        }
                    }
        }
    }

    /// The width key of the Knowledge aside: an item and the Share knowledge form share it.
    static let asideKey = "teams.knowledge.item"

    /// The Share knowledge form is open.
    private var sharing: Bool {
        if case .knowledge? = pages.selection.composer { return true }
        return false
    }

    // MARK: The review

    /// The link to the open item: the version asked for, otherwise the one on screen, never "the
    /// latest". Nil while no library lists the item, so nothing unlisted is ever copied.
    private func link(to key: String) -> TeamsKnowledgeLink? {
        let state = pages.content
        guard let found = state.item(key) else { return nil }
        let shown = state.reading(found.item, version: pages.selection.knowledgeVersion, on: found.server.id)
        return TeamsKnowledgeLink(server: found.server.id, item: found.item.id, version: pages.selection.knowledgeVersion ?? shown.version)
    }

    /// The review's first row, the Needs you review's own: the named way back or the title, the
    /// mode, the link and close. It installs nothing.
    private func bar(_ key: String, shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let target = link(to: key)
        return NeedsYouReviewBar(shown: shown, mode: pages.selection.knowledgeReview.mode(for: key),
                                 offersAside: NeedsYouReviewLayout.fitsAside(width: width),
                                 link: target?.url?.absoluteString,
                                 origin: TeamsPlace.title(TeamsPlace.knowledge), identifier: "teams-knowledge-review") { action in
            switch action {
            // Close, the named Back and Escape: the keyboard goes back to the item's own row.
            case .close: pages.send(.openKnowledge(nil))
            case .setMode(let mode): pages.send(.showKnowledge(mode, item: key))
            case .copy: target?.copy()
            case .answer, .choose, .openSource:
                // The bar sends none of these: Install is the inspector's own button.
                break
            }
        }
    }

    /// The item as a full view: the bar, then the same inspector at a reading measure.
    private func fullReview(_ key: String, width: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            bar(key, shown: .full, width: width)
            ThemeRule()
            ScrollView(.vertical) {
                inspector(key)
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                    .padding(theme.space.pageInset)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            .scrollBounceBehavior(.basedOnSize)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.color.window.color)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Review of \(pages.content.item(key)?.item.name.multiplayerDisplay ?? "a linked knowledge item")")
        .accessibilityIdentifier("teams-knowledge-review")
    }

    /// The Share knowledge form, otherwise the open item's review, in the page's aside.
    @ViewBuilder private func aside(width: CGFloat) -> some View {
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
        } else if let key = pages.selection.knowledge {
            // An item is its review: the bar, then its inspector.
            VStack(alignment: .leading, spacing: Space.s) {
                bar(key, shown: .aside, width: width).themePanel()
                inspector(key)
            }
        }
    }

    /// The open item on the version being read, or what is said while no library lists it. The
    /// review's bar closes it, so the inspector has no close of its own.
    @ViewBuilder private func inspector(_ key: String) -> some View {
        let state = pages.content
        if let found = state.item(key) {
            let item = found.item, version = pages.selection.knowledgeVersion
            let versions = state.versions[key] ?? .loading
            // The version being read. Install names it and acts on it, never on another.
            let shown = state.reading(item, version: version, on: found.server.id)
            // A named version not read yet, or one the item doesn't have: `shown` is the latest
            // then, so nothing acts on it.
            let named = state.named(item, version: version, on: found.server.id)
            let kind = MultiplayerKnowledgeKind(rawValue: item.kind)
            let installing: TeamsInstallDraft? = {
                if case .install(let draft)? = pages.selection.confirming, draft.item == item.id, draft.server == found.server.id { return draft }
                return nil
            }()
            let result = pages.result("install", key), running = pages.isRunning("install", key)
            NetworkInspector(title: item.name.multiplayerDisplay, serverID: found.server.id, serverName: found.server.name,
                             state: running ? (.waiting, "Installing", .neutral) : result.map { $0.isDone ? (.on, "Done", .working) : (.error, "Not installed", .failure) },
                             note: result?.rowText) {
                if let text = Self.namedNote(named, versions: versions, latest: item.version) {
                    ThemeBand {
                        ShellNote(text: text, lamp: Self.namedLamp(named, versions: versions))
                    }
                    .accessibilityIdentifier("teams-knowledge-named-version")
                }
                if let installing {
                    ThemeBand{
                        TeamsConfirmWell(question: installing.question, target: installing.shownDestination,
                                         changes: Self.versionChange(installing, latest: item.version),
                                         consequence: installing.consequence, keepTitle: installing.keepTitle,
                                         confirmTitle: installing.confirmTitle,
                                         cancel: { pages.send(.cancelConfirmation) }, confirm: { pages.send(.confirm) })
                    }
                }
                MultiplayerKnowledgeItemPage(item: item, versions: versions,
                                             groupName: { state.groupName($0, on: found.server.id) }, now: state.now,
                                             onRetry: { pages.send(.readVersionsAgain(key)) },
                                             selected: Binding(get: { pages.selection.knowledgeVersion },
                                                               set: { pages.send(.readVersion($0)) }))
            } footer: {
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
            // Nothing lists the open item. One a link named is looked for, then said to be not
            // found, with the link's own IDs and no action: never another server's item, and
            // never the latest of something else. One opened from the library has left it.
            let saved = TeamsKey.split(key).flatMap { state.server($0.server) }
            let unlisted = TeamsUnlistedKnowledge.make(key: key, version: pages.selection.knowledgeVersion,
                                                       linked: pages.selection.knowledgeLinked, serverName: saved?.name)
            let lamp: ThemeLamp.Kind = unlisted.phase == .looking ? .waiting : .off
            let label: (lamp: ThemeLamp.Kind, text: String, tone: Tone)? = unlisted.stateText.map { (lamp: lamp, text: $0, tone: Tone.neutral) }
            NetworkInspector(title: "Knowledge item", serverID: unlisted.facts.isEmpty ? nil : saved?.id,
                             serverName: unlisted.facts.isEmpty ? nil : saved?.name, state: label) {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellNote(text: unlisted.text, lamp: lamp)
                    if !unlisted.facts.isEmpty {
                        ThemeBand {
                            VStack(alignment: .leading, spacing: Space.s) {
                                ForEach(Array(unlisted.facts.enumerated()), id: \.offset) { _, fact in
                                    ThemeSummaryLine(label: fact.label, value: fact.value, monospaced: true)
                                }
                            }
                        }
                    }
                }
            }
            .accessibilityIdentifier(unlisted.phase == .gone ? "teams-knowledge-gone" : "teams-knowledge-unlisted")
            .id("\(key)#\(unlisted.phase)")
        }
    }

    /// What is said above the content while a named version can't be read. Nil when it can.
    static func namedNote(_ named: TeamsPagesContent.NamedVersion, versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>,
                          latest: Int) -> String? {
        switch named {
        case .shown: return nil
        case .looking(let version):
            if versions.failure != nil {
                return "Couldn’t read this item’s versions, so version \(version) can’t be shown or installed. Version \(latest), the latest, is shown."
            }
            return "Looking for version \(version). Version \(latest), the latest, is shown until it arrives, and can’t be installed in its place."
        case .missing(let version):
            return "This item has no version \(version). Version \(latest), the latest, is shown. Choose a version below to install it."
        }
    }

    static func namedLamp(_ named: TeamsPagesContent.NamedVersion, versions: MultiplayerLoad<[MultiplayerKnowledgeItem]>) -> ThemeLamp.Kind {
        switch named {
        case .shown, .missing: .off
        case .looking: versions.failure != nil ? .error : .waiting
        }
    }

    /// The line an install confirmation adds when it is for a version that isn't the latest.
    static func versionChange(_ draft: TeamsInstallDraft, latest: Int) -> [(label: String, value: String)] {
        guard let version = draft.reading?.version, version != latest else { return [] }
        return [(label: "Version", value: "\(version). The latest is \(latest).")]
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

// MARK: - Directory

extension WindowFocus {
    var directoryQuery: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "directory-query") }
    var directoryRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "directory-row") }
    var directoryCompactRows: WindowFocusScope { scope(plugin: TeamsSystemPlugin.pluginID, kind: "directory-compact-row") }
}

struct TeamsDirectoryPage: View {
    @Environment(\.theme) private var theme
    let pages: TeamsPages
    @AccessibilityFocusState private var spokenRow: String?

    private static let resource = ShellColumn(title: "resource")
    private static let endorsed = ShellColumn(title: "endorsed for")
    private static let actions = ShellColumn(title: "actions", width: 52, alignment: .trailing)

    var body: some View {
        if let focus = pages.focus {
            page(focus)
        } else {
            WindowFocusHolder { page($0) }
        }
    }

    private func page(_ focus: WindowFocus) -> some View {
        GeometryReader { geometry in reviewed(width: geometry.size.width, focus: focus) }
    }

    private func reviewed(width: CGFloat, focus: WindowFocus) -> some View {
        let search = pages.content.search
        let found = pages.content.isUnavailable ? nil : search?.visible
        let review = pages.selection.directoryReview
        let hit = found.flatMap { results in
            results.found.resources.first { TeamsKey.make($0.id, on: results.request.server) == pages.selection.hit }
        }
        let key = hit.flatMap { _ in pages.selection.hit }
        let shown = key.map { NeedsYouReviewLayout.shown(review.mode(for: $0), width: width) }
        return overview(search, focus: focus, covered: shown != nil)
            .disabled(shown != nil)
            .accessibilityHidden(shown != nil)
            .overlay(alignment: .topLeading) {
                if let shown, let hit, let found, let key {
                    HStack(spacing: 0) {
                        if shown == .aside {
                            compactList(found, search: search, focus: focus.directoryCompactRows)
                                .frame(width: NeedsYouReviewLayout.listWidth)
                            ThemeRule(vertical: true)
                        }
                        detail(hit, key: key, server: found.request.server, shown: shown, width: width)
                            .id(key)
                    }
                    .frame(width: width)
                    .frame(maxHeight: .infinity, alignment: .topLeading)
                    .background(theme.color.window.color)
                    .transition(.opacity)
                }
            }
            .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }

    private func overview(_ search: TeamsSearchState?, focus: WindowFocus, covered: Bool) -> some View {
        let state = pages.content
        let server = pages.selection.searchServer ?? state.servers.first?.id ?? ""
        let found = search?.visible
        let returnTo = pages.selection.directoryReview.returnTo
        return TeamsPageScaffold(place: TeamsPlace.directory, pages: pages) {
            HStack(spacing: Space.s) {
                if state.servers.count > 1 || (!state.servers.isEmpty && state.server(server) == nil) {
                    ShellSegments(options: state.servers.map { (value: $0.id, title: $0.name, help: "Search \($0.name)") },
                                  selection: server, choose: { pages.send(.chooseSearchServer($0)) })
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("Server to search")
                }
                TextField("A handle, a name, a tool or an environment", text: pages.drafts.query)
                    .textFieldStyle(.plain)
                    .themeType(theme.type.body)
                    .focused(focus.directoryQuery, equals: "query")
                    .themeField(focused: focus.directoryQuery.wrappedValue == "query")
                    .onSubmit { pages.send(.search) }
                    .accessibilityLabel("Search the directory")
                    .accessibilityIdentifier("teams-directory-query")
                Button("Search") { pages.send(.search) }.buttonStyle(ThemeButtonStyle(prominent: true))
                    .disabled(state.server(server) == nil
                              || pages.drafts.wrappedValue.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            NetworkSplit {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: "Resources", count: found.map { "\($0.found.resources.count)" },
                                     note: "Only what owners chose to list.")
                    searchNote(search, server: server)
                    if let found {
                        results(found, isStale: search?.stale != nil, focus: focus.directoryRows, returnTo: returnTo)
                            .modifier(NetworkApprovalRowReturn(returnTo: returnTo,
                                                               listed: found.found.resources.map { TeamsKey.make($0.id, on: found.request.server) },
                                                               isCovered: covered, rows: focus.directoryRows, voiceOver: $spokenRow))
                            .id(found.request)
                    }
                }
            } inspector: {
                NetworkInspectorNote(text: "Choose a resource to see how its finished requests went and who vouches for it.")
            }
        }
    }

    private func compactList(_ found: TeamsSearchResults, search: TeamsSearchState?, focus: WindowFocusScope) -> some View {
        WorkspacePage {
            PageHeader(kicker: pages.content.kicker(for: TeamsPlace.directory), title: TeamsPlace.title(TeamsPlace.directory)) { EmptyView() }
        } content: {
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Resources", count: "\(found.found.resources.count)")
                searchNote(search, server: found.request.server)
                table(found, isStale: search?.stale != nil, compact: true, focus: focus)
            }
        }
        .accessibilityIdentifier("teams-directory-compact")
    }

    private func detail(_ hit: MultiplayerDirectoryHit, key: String, server: String,
                        shown: NeedsYouReviewMode, width: CGFloat) -> some View {
        let state = pages.content
        return VStack(alignment: .leading, spacing: 0) {
            NeedsYouReviewBar(shown: shown, mode: pages.selection.directoryReview.mode(for: key),
                              offersAside: NeedsYouReviewLayout.fitsAside(width: width), link: nil,
                              origin: TeamsPlace.title(TeamsPlace.directory), identifier: "teams-directory-review",
                              subject: "resource") { action in
                switch action {
                case .close: pages.send(.openHit(nil))
                case .setMode(let mode): pages.send(.showHit(mode, resource: key))
                case .copy, .answer, .choose, .openSource: break
                }
            }
            ThemeRule()
            if let working = state.working {
                ShellAlertBand(kind: .progress, text: working)
            } else if let failure = state.failure {
                ShellAlertBand(kind: .failure, text: failure, dismiss: { pages.send(.dismissFailure) })
            } else if let notice = state.notice {
                ShellAlertBand(kind: .success, text: notice, dismiss: { pages.send(.dismissNotice) })
            }
            NetworkInspector(title: "Reputation", serverID: server, serverName: state.serverName(server),
                             note: "An endorsement is listed with the resource.") {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 0) {
                        MultiplayerReputationPage(name: hit.name, owner: hit.handle, kind: hit.kind,
                                                  state: state.reputation[key] ?? .loading,
                                                  endorsements: hit.endorsements, judgeable: [], outcomes: [:],
                                                  skill: pages.drafts.skill,
                                                  canEndorse: !pages.drafts.wrappedValue.skill.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                                                  now: state.now, isBusy: pages.isRunning("endorse", key),
                                                  onEndorse: { pages.send(.endorse(resource: hit.id, server: server)) },
                                                  onReport: { _, _ in }, onRetry: {})
                    }
                    .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .scrollBounceBehavior(.basedOnSize)
            } footer: {
                Button("Request access") { pages.send(.requestAccess(resource: hit.id, server: server)) }
                    .buttonStyle(MultiplayerTrayButtonStyle())
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Details of \(hit.name.multiplayerDisplay)")
        .accessibilityIdentifier("teams-directory-review")
    }

    @ViewBuilder private func searchNote(_ search: TeamsSearchState?, server: String) -> some View {
        let state = pages.content
        if let search {
            let name = state.serverName(search.request.server)
            let query = search.request.query
            switch search.load {
            case .loading:
                ShellNote(text: "Searching \(name) for “\(query)”…", lamp: .waiting).themePanel()
            case .failed(let reason):
                VStack(alignment: .leading, spacing: 0) {
                    ShellNote(text: "Couldn’t search \(name) for “\(query)”. \(reason)", lamp: .error)
                        .accessibilityIdentifier("teams-directory-search-error")
                    Button("Retry") { pages.send(.retrySearch) }
                        .buttonStyle(ThemeButtonStyle(compact: true))
                        .accessibilityLabel("Retry search for \(query) on \(name)")
                        .accessibilityIdentifier("teams-directory-retry")
                        .padding(.horizontal, Space.m).padding(.bottom, Space.m)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .themePanel()
                if let stale = search.stale {
                    ShellNote(text: "Earlier results for “\(stale.request.query)” on \(name) may be out of date.")
                        .accessibilityIdentifier("teams-directory-stale")
                }
            case .loaded:
                EmptyView()
            }
        } else if let listed = state.server(server) {
            ShellNote(text: "Search \(listed.name) for a person or a listed resource.").themePanel()
        } else {
            ShellNote(text: state.servers.isEmpty ? "Sign in to a server to search its directory."
                     : "Choose an available server to search its directory.").themePanel()
        }
    }

    private func table(_ results: TeamsSearchResults, isStale: Bool, compact: Bool = false,
                       focus: WindowFocusScope, returnTo: NeedsYouReviewState.Return? = nil) -> some View {
        ShellTable(columns: compact ? [Self.resource, Self.actions] : [Self.resource, Self.endorsed, Self.actions],
                   items: results.found.resources, empty: "No listed resource matches “\(results.request.query)”.") { hit in
            let key = TeamsKey.make(hit.id, on: results.request.server)
            let selected = pages.selection.hit == key
            let description = "\(hit.name.multiplayerDisplay), \(MultiplayerResourceKind.title(for: hit.kind)) of \(hit.handle.multiplayerDisplay)"
            let endorsements = MultiplayerPlural.count(hit.endorsements.count, "endorsement")
            let earlier = isStale ? ", from an earlier search" : ""
            let reveal = compact && selected ? "teams-directory-open-\(key)"
                : returnTo.flatMap { $0.id == key ? "teams-directory-return-\(key)-\($0.token)" : nil }
            ShellTableRow(isSelected: selected, spoken: "\(description), \(endorsements)\(earlier)",
                          hint: "Shows how it has done", select: { pages.send(.openHit(key)) },
                          focus: (scope: focus, voiceOver: $spokenRow, key: key)) {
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
            .accessibilityIdentifier("teams-hit-\(hit.id)")
            .modifier(NeedsYouRowReveal(id: reveal))
        }
    }

    @ViewBuilder private func results(_ results: TeamsSearchResults, isStale: Bool, focus: WindowFocusScope,
                                      returnTo: NeedsYouReviewState.Return?) -> some View {
        let result = results.found
        let earlier = isStale ? ", from an earlier search" : ""
        table(results, isStale: isStale, focus: focus, returnTo: returnTo)
        if !result.handles.isEmpty {
            ShellBandHeading(title: "People", count: "\(result.handles.count)")
            HStack(spacing: Space.s) {
                ForEach(result.handles, id: \.self) { handle in
                    HStack(spacing: Space.xs + 2) {
                        ThemeAvatar(image: nil, name: handle.multiplayerDisplay, size: 20)
                        ShellCellName(text: handle.multiplayerDisplay, keepsFigureDigits: true)
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityAddTraits(.isStaticText)
                    .accessibilityLabel(handle.multiplayerDisplay + earlier)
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
            ThemeBand{
                VStack(alignment: .leading, spacing: Space.m) {
                    MultiplayerBandHeading(title: "Knowledge") { EmptyView() }
                    MultiplayerChoice(label: "Shared by default with", options: MultiplayerKnowledgeScope.allCases, title: \.title,
                                      selection: $draft.knowledgeDefault)
                    ThemeLabeledField(label: "Widest scope allowed", hint: "Nobody can share knowledge more widely than this.",
                                     problem: draft.scopeProblem) {
                        MultiplayerSegments(label: "Widest scope allowed", options: MultiplayerKnowledgeScope.allCases, title: \.title,
                                            selection: $draft.knowledgeWidest)
                    }
                }
            }
            ThemeBand{
                VStack(alignment: .leading, spacing: Space.m) {
                    MultiplayerBandHeading(title: "Reputation and directory") { EmptyView() }
                    MultiplayerChoice(label: "Reputation is visible to", options: MultiplayerReputationVisibility.allCases, title: \.title,
                                      selection: $draft.reputationVisibility, note: draft.reputationVisibility.explanation)
                    MultiplayerSettingRow(label: "Directory search") {
                        HStack(spacing: Space.s) {
                            Toggle("Directory search", isOn: $draft.directory).toggleStyle(ThemeSwitchStyle())
                            MultiplayerStateLabel(lamp: draft.directory ? .on : .off, text: draft.directory ? "On" : "Off",
                                                  tone: draft.directory ? .working : .neutral)
                                .accessibilityHidden(true)
                        }
                    }
                }
            }
            ThemeBand{
                VStack(alignment: .leading, spacing: Space.s) {
                    MultiplayerBandHeading(title: "Limits") { EmptyView() }
                    number("Longest grant", unit: "days", text: $draft.maxGrantDays, field: .grantDays, problem: draft.grantDaysProblem)
                    number("Largest token budget", unit: "tokens", text: $draft.maxBudgetTokens, field: .budget, problem: draft.budgetProblem)
                    number("Keep records for", unit: "days", text: $draft.retentionDays, field: .retention, problem: draft.retentionProblem)
                    Text("0 means no limit for grants and budgets. With a budget limit, every grant must set a budget.")
                        .font(ThemeRole.sub).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .themePanel()
    }

    private func number(_ label: String, unit: String, text: Binding<String>, field: Field, problem: String?) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            MultiplayerSettingRow(label: label) {
                HStack(spacing: Space.s) {
                    ThemeTextField(label: label, placeholder: "0", text: text, monospaced: true, isFocused: focus == field)
                        .focused($focus, equals: field)
                        .frame(width: 120)
                    Text(unit).font(ThemeRole.sub).foregroundStyle(.inkSecondary).accessibilityHidden(true)
                }
            }
            if let problem {
                Label(problem, systemImage: "exclamationmark.circle").font(ThemeRole.sub)
                    .foregroundStyle(ThemeRole.failure).fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

struct TeamsAdminPage: View {
    @Environment(\.theme) private var theme
    let pages: TeamsPages

    var body: some View {
        let state = pages.content
        let server = pages.selection.adminServer.flatMap { id in state.adminServers.first { $0.id == id } } ?? state.adminServers.first
        TeamsPageScaffold(place: TeamsPlace.admin, pages: pages) {
            if let server {
                serverChoice(server)
                NetworkSplit {
                    VStack(alignment: .leading, spacing: Space.s) {
                        sectionRead(.policy, server: server, keepsEarlier: server.policy != nil)
                        if let saved = server.policy, pages.adminDraftScope == server.adminScope {
                            policy(server, saved: saved).disabled(server.policyRead != .ready)
                        }
                    }
                } inspector: {
                    moderation(server)
                }
                .task(id: server.adminScope) { pages.send(.chooseAdminServer(server.id)) }
            } else {
                ShellLoadNote(text: "You administer no server. A relay’s admin sets its policy and moderates its members here.")
            }
        }
    }

    /// Errors and Retry belong to the read that failed. Other sections keep their normal controls.
    @ViewBuilder private func sectionRead(_ section: TeamsAdminSection, server: TeamsPagesContent.Server,
                                         keepsEarlier: Bool = false) -> some View {
        switch server.adminRead(section) {
        case .loading:
            ShellLoadNote(text: "Reading \(section.title.lowercased()) on \(server.name)…", lamp: .waiting)
                .accessibilityIdentifier("teams-admin-\(section.rawValue)-loading")
        case .failed(let reason):
            VStack(alignment: .leading, spacing: Space.s) {
                ShellLoadNote(text: "Couldn’t read \(section.title.lowercased()) on \(server.name). \(reason)", lamp: .error)
                    .accessibilityIdentifier("teams-admin-\(section.rawValue)-error")
                if keepsEarlier {
                    Text("Showing the last read results.").themeType(theme.type.sub)
                        .foregroundStyle(.theme(\.color.secondary))
                }
                Button("Retry") { pages.send(.retryAdmin(section, server: server.id)) }
                    .buttonStyle(ThemeButtonStyle(compact: true))
                    .accessibilityLabel("Retry \(section.title.lowercased()) on \(server.name)")
                    .accessibilityIdentifier("teams-admin-\(section.rawValue)-retry")
            }
        case .ready:
            EmptyView()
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

    private func moderation(_ server: TeamsPagesContent.Server) -> some View {
        let state = pages.content
        let members = state.memberRows(on: server.id)
        return NetworkInspector(title: "Members and devices", serverID: server.id, serverName: server.name,
                                note: "Each of these asks first and names who or what it cuts off.") {
            if let requests = server.requests { requestsBand(requests, server: server) }
            if server.requestsRead != .ready {
                ThemeBand { sectionRead(.requests, server: server) }
            }
            if server.rosterRead != .ready {
                ThemeBand {
                    sectionRead(.roster, server: server, keepsEarlier: !members.isEmpty || !server.devices.isEmpty)
                }
            }
            if server.rosterRead == .ready || !members.isEmpty || !server.devices.isEmpty {
                ThemeBand {
                    VStack(alignment: .leading, spacing: 2) {
                        MultiplayerBandHeading(title: "Members", count: "\(members.count)") { EmptyView() }
                        if members.isEmpty {
                            Text("No member is listed.").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
                        }
                        ForEach(Array(members.enumerated()), id: \.element.id) { index, row in
                            if index > 0 { ThemeRule() }
                            memberRow(row, server: server)
                        }
                    }
                }
                .disabled(server.rosterRead != .ready)
                ThemeBand {
                    VStack(alignment: .leading, spacing: 2) {
                        MultiplayerBandHeading(title: "Devices", count: "\(server.devices.count)") { EmptyView() }
                        if server.devices.isEmpty {
                            Text("No device is signed in.").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
                        }
                        ForEach(Array(server.devices.enumerated()), id: \.element.id) { index, device in
                            if index > 0 { ThemeRule() }
                            deviceRow(device, server: server)
                        }
                    }
                }
                .disabled(server.rosterRead != .ready)
            }
        }
    }

    /// People this relay turned away at sign-in who asked to be let in. Each is answered where it
    /// is listed; an approval admits the person the next time they sign in.
    private func requestsBand(_ requests: [MultiplayerMembershipRequest], server: TeamsPagesContent.Server) -> some View {
        ThemeBand{
            VStack(alignment: .leading, spacing: 2) {
                MultiplayerBandHeading(title: "Membership requests", count: "\(requests.count)") { EmptyView() }
                if requests.isEmpty {
                    Text("No one is waiting to join.").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
                }
                ForEach(Array(requests.enumerated()), id: \.element.id) { index, request in
                    if index > 0 { ThemeRule() }
                    let key = TeamsKey.make(request.id, on: server.id)
                    let result = pages.result("request", key)
                    MultiplayerNeedRow(color: ThemeRole.swatch(for: server.id), title: request.shownEmail,
                                       detail: Self.detail(request, now: pages.content.now),
                                       declineTitle: "Deny", onDecline: { pages.send(.decideRequest(request.id, server: server.id, approve: false)) },
                                       actionTitle: "Approve", isBusy: pages.isRunning("request", key) || pages.content.isBusy,
                                       action: { pages.send(.decideRequest(request.id, server: server.id, approve: true)) })
                        .accessibilityIdentifier("teams-request-\(request.id)")
                    if let text = result?.rowText, result?.isDone == false {
                        Text(text).font(ThemeRole.sub).foregroundStyle(ThemeRole.failure)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.leading, 28)
                    }
                }
            }
        }
    }

    @ViewBuilder private func memberRow(_ row: TeamsMemberRow, server: TeamsPagesContent.Server) -> some View {
        let member = row.member, name = member.canModerate ? member.handle.multiplayerDisplay : "No handle yet"
        let confirming = server.adminScope.map { pages.selection.confirming == .suspend(handle: member.handle, scope: $0) } ?? false
        HStack(spacing: Space.s) {
            ThemeAvatar(image: nil, name: name, size: 24)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: Space.xs + 2) {
                    Text(name).font(ThemeRole.name).foregroundStyle(ThemeRole.foreground).lineLimit(1)
                    if row.isYou { ThemeBadge(text: "You") }
                    if member.isAdmin { ThemeBadge(text: "Admin", tone: .focus) }
                }
                MultiplayerStateLabel(lamp: member.isSuspended ? .error : .on, text: member.isSuspended ? "Suspended" : "Active",
                                      tone: member.isSuspended ? .failure : .working)
                if let text = row.result?.rowText, row.result?.isDone == false {
                    Text(text).font(ThemeRole.sub).foregroundStyle(ThemeRole.failure)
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
                Text("Can’t be suspended yet").font(ThemeRole.sub).foregroundStyle(.inkSecondary)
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
        let confirming = server.adminScope.map { pages.selection.confirming == .revokeDevice(device: device.id, scope: $0) } ?? false
        let running = pages.isRunning("device", TeamsKey.make(device.id, on: server.id))
        let name = device.name.multiplayerDisplay
        HStack(spacing: Space.s) {
            MultiplayerMark(symbol: "laptopcomputer", size: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(ThemeRole.name).foregroundStyle(ThemeRole.foreground).lineLimit(1)
                Text(Self.detail(device, now: pages.content.now))
                    .font(ThemeRole.fingerprint).foregroundStyle(.inkSecondary).lineLimit(1).truncationMode(.middle)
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
