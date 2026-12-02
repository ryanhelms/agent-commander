import SwiftUI

// ATOMIC LEVEL: Values and the live page pieces (main-window shell, live).
// What the live main window needs from the network model, as plain values, and the two builders
// that turn live state into the shell's values: the navigation and the Needs you inbox. Nothing
// here reads a model except `ShellNetwork.init(model:)`; the cockpit page passes the values on and
// routes every action back to the model that owns it.
//
//   ShellNetwork          the network model's state the shell shows, as values
//   ShellNetworkActions   the network model's intents the shell can ask for
//   NetworkWindowSession  both for one window, with the network's page and the wall's live work
//                         (WallLiveWork), filed under the Network plugin's ID
//   ShellContext          the window's sessions, how the toolbar is drawn and the contribution
//                         registry in force; given to CockpitScreen by the live page
//   LiveShell             place IDs, navigation(…) assembled from the contribution registry, places(…)
//                         and inbox(…) built from live state
//   LiveNeedsYouPage      the inbox page, re-read each second while a request counts down

/// The network model's state as the main window shows it.
struct ShellNetwork: Equatable {
    /// A friend request waiting on the person, with the server it came through.
    struct FriendRequest: Equatable, Identifiable {
        let server: String
        let request: MultiplayerIncoming

        var id: String { "\(server)/\(request.id)" }
    }

    var servers: [MultiplayerServerSummary] = []
    /// Every approval and access request the network lists. One just answered stays listed for
    /// the network's hold, and `answers` says how it came out.
    var approvals: [MultiplayerPending<MultiplayerApproval>] = []
    var access: [MultiplayerPending<MultiplayerAccessRequest>] = []
    /// How a listed request was answered, by its inbox ID. A request without one still waits.
    var answers: [String: MultiplayerAnswer] = [:]
    var friendRequests: [FriendRequest] = []
    var workspaces: [MultiplayerPending<MultiplayerWorkspace>] = []
    /// Resource names by `server/resource`, for the requests above.
    var resourceNames: [String: String] = [:]
    /// Everything the person sent that Hand-offs lists: hand-offs and reviews together.
    var sent = 0
    var friendsOnline = 0
    /// The presence the servers show now. Nil while signed out everywhere.
    var presence: MultiplayerPersonPresence?
    var presenceChoice: MultiplayerPresenceChoice?
    /// The person is an admin on at least one server, so Teams lists Admin.
    var isAdmin = false
    /// Membership requests waiting on the person, across the servers they administer.
    var membershipRequests = 0
    /// Why the last network action didn't go through.
    var failure: String?
    /// The network helper is missing or the server list can't be read.
    var isUnavailable = false
    /// This Mac's own relay, and whether it is already in the server list. Nil where nothing reads
    /// the relay (a preview), which leaves the toolbar's host menu out.
    var host: MultiplayerHostSummary?
    var hostIsSaved = false

    init() {}

    /// Reads the tray's model. Every property read here is observed by the view that calls it.
    @MainActor init(model: MultiplayerModel) {
        servers = model.servers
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
        isAdmin = model.servers.contains { model.isAdmin($0.id) }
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
        presence = model.shownPresence
        presenceChoice = model.effectivePresenceChoice
        failure = model.failure
        isUnavailable = model.unavailable != nil
        // A build without the relay helper has nothing to host with, so the toolbar leaves it out.
        host = model.host.control == nil ? nil : model.host.summary
        hostIsSaved = model.hostedServer != nil
    }

    /// The requests that still wait: the listed ones without an answer. Every count uses these.
    var waitingApprovals: [MultiplayerPending<MultiplayerApproval>] { approvals.filter { answers[LiveShell.id($0)] == nil } }
    var waitingAccess: [MultiplayerPending<MultiplayerAccessRequest>] { access.filter { answers[LiveShell.id($0)] == nil } }

    var health: CommanderServerHealth {
        CommanderServerHealth(online: servers.filter { $0.state == .online }.count, total: servers.count)
    }

    /// The person as the first signed-in server names them.
    var profile: CommanderProfile {
        let handle = servers.first { $0.signedIn && !$0.handle.isEmpty }?.handle.multiplayerDisplay ?? ""
        return CommanderProfile(name: handle, handle: handle, presence: presence, choice: presenceChoice)
    }

    func serverName(_ id: String) -> String { servers.first { $0.id == id }?.displayName ?? id }

    func resourceName(_ resource: String, on server: String) -> String {
        (resourceNames["\(server)/\(resource)"] ?? resource).multiplayerDisplay
    }
}

/// The network model's intents the shell can ask for. Answers go through `answers`, the same
/// boundary the network pages use, and each comes back for its own request.
struct ShellNetworkActions {
    var setPresence: @MainActor (MultiplayerPresenceChoice) -> Void = { _ in }
    var answers = NetworkPageActions()
    /// Shows the network panel in its own window. Nil where there is no network helper.
    var openNetworkPanel: (@MainActor () -> Void)? = nil
    /// Opens a network request in the model, so its page shows it: an approval's review.
    var openLink: @MainActor (NetworkDeepLink) -> Void = { _ in }
    /// Fills the grant sheet from a friend's access request. False when the server can't take it.
    var reviewAccess: @MainActor (MultiplayerPending<MultiplayerAccessRequest>) -> Bool = { _ in false }
    /// The toolbar's host menu: this Mac's relay, and Add server.
    var hosting = ShellHostingActions()
}

/// The network as one window reads it: its state as values, its intents, the page that draws its
/// places, and what it adds to the coordinator wall. The state is read from its source each time
/// it is asked for, so a view that asks follows the model behind it.
@MainActor final class NetworkWindowSession: WindowSession {
    typealias Page = @MainActor (_ place: String, _ go: @escaping (String) -> Void) -> AnyView

    private let readNetwork: @MainActor () -> ShellNetwork
    private let readWall: @MainActor () -> WallLiveWork
    let actions: ShellNetworkActions
    /// The page for a network place. `go` takes the window to another place. Nil leaves the placeholder.
    let page: Page?
    let wallActions: WallLiveWorkActions

    init(network: @escaping @MainActor () -> ShellNetwork, actions: ShellNetworkActions = ShellNetworkActions(),
         page: Page? = nil, wall: @escaping @MainActor () -> WallLiveWork = { WallLiveWork() },
         wallActions: WallLiveWorkActions = WallLiveWorkActions()) {
        readNetwork = network
        readWall = wall
        self.actions = actions
        self.page = page
        self.wallActions = wallActions
    }

    var network: ShellNetwork { readNetwork() }
    /// Remote workers, who holds control of a worker, and suggestions waiting. Empty leaves the
    /// wall as it is without a network.
    var wall: WallLiveWork { readWall() }
}

extension WindowSessions {
    var networkSession: NetworkWindowSession? { session(NetworkWindowSession.self, for: NetworkSystemPlugin.pluginID) }
    /// The network's state now. Empty in a window without a network session.
    var network: ShellNetwork { networkSession?.network ?? ShellNetwork() }
    var networkActions: ShellNetworkActions { networkSession?.actions ?? ShellNetworkActions() }
    var wall: WallLiveWork { networkSession?.wall ?? WallLiveWork() }
    var wallActions: WallLiveWorkActions { networkSession?.wallActions ?? WallLiveWorkActions() }
}

/// What the live page hands the cockpit so it draws the redesigned shell. It names no feature:
/// each system plugin keeps what it reads for this window in its own session (WindowSessions.swift).
struct ShellContext {
    /// One session per system plugin, for the lifetime of the window.
    var sessions: WindowSessions
    /// `.hosted` in a window: the cockpit fills the native toolbar. `.drawn` for a headless render.
    var chrome = ShellChrome.hosted
    /// A fixed time for a render or a test. Nil reads the clock each second.
    var now: Date? = nil
    /// The contributions in force: the system plugins, and the third-party half as the service's
    /// registry last sent it (ContributionMirror.swift). The navigation and the pages come from it.
    var registry: ContributionRegistry = .system
    /// The feed of a third-party place's page (PluginPlacePage.swift). Nil leaves the placeholder.
    var pluginPages: PluginPagesContext? = nil

    /// Without sessions every system plugin shows what it shows with nothing to read.
    @MainActor init(sessions: WindowSessions = WindowSessions(), chrome: ShellChrome = .hosted, now: Date? = nil,
                    registry: ContributionRegistry = .system, pluginPages: PluginPagesContext? = nil) {
        self.sessions = sessions
        self.chrome = chrome
        self.now = now
        self.registry = registry
        self.pluginPages = pluginPages
    }
}

enum LiveShell {
    /// The coordinator wall, the run chooser, the new-run form and the empty state.
    static let wall = "runs"
    static let needsYou = "needs-you"
    static let newRun = "new-run"
    static let settings = "settings"
    /// The services the app can talk to: this Mac and the headless hosts.
    static let hosts = "hosts"
    static let people = "network.people"
    static let servers = "network.servers"
    static let approvals = "network.approvals"
    /// Shown in Teams while the person works in no workspace.
    static let workspaces = "teams.workspaces"

    /// The keys held with a mode's number. ⌘1 stays the coordinator's.
    static let modeModifiers: EventModifiers = [.command, .option]

    /// Records a folder as a project. It is an action, never the window's place.
    static let openFolder = "open-folder"

    /// A project's place, by its row's key: the project ID, or the directory of runs that name
    /// no project (`ProjectEntry.key`).
    static func project(_ key: String) -> String { "project:\(key)" }
    static func team(_ pending: MultiplayerPending<MultiplayerWorkspace>) -> String { "team:\(pending.id)" }

    /// The key of a project place.
    static func projectKey(of placeID: String) -> String? {
        placeID.hasPrefix("project:") ? String(placeID.dropFirst("project:".count)) : nil
    }

    static func id(_ approval: MultiplayerPending<MultiplayerApproval>) -> String { "approval:\(approval.id)" }
    static func id(_ access: MultiplayerPending<MultiplayerAccessRequest>) -> String { "access:\(access.id)" }
    static func id(_ friend: ShellNetwork.FriendRequest) -> String { "friend:\(friend.id)" }

    // MARK: Navigation

    /// The whole navigation of the live window.
    ///   Agents    Needs you, Runs, New run, Open folder, Hosts, then one place per project
    ///   Network   Servers, Directory, Approvals, Hand-offs, Threads, Audit, Fan-out, Shared
    ///   People    People
    ///   Teams     one place per workspace, then the team tools: Groups, Hosts, Knowledge, Directory
    ///             and, for an admin, Admin
    ///   Harnesses Needs sign-in (while a harness needs it), Installed, Available
    ///   Plugins   Installed, Problems (while a plugin is refused), panels, then third-party places
    ///   Inbox     Inbox: the AC Chat inbox
    ///   Settings  Settings, at the foot of the rail
    /// `place` is where the window is. A project's place shows its overview. On the wall the
    /// selected row is the open run's project, and the new-run form selects New run.
    /// `serviceHost` is the headless host in use, shown as the Hosts row's figure; `showsHosts`
    /// lists the Hosts place.
    /// `projects` is the Projects group (`ProjectEntry.list`); without it the group is the
    /// directories the runs name. `openRunID` finds the open run's project by the run itself,
    /// before its directory. `canOpenFolder` lists Open folder.
    /// Every mode, group and place is a contribution in `registry` (ShellContributions.swift): each
    /// system plugin gives its own from this live state, and the registry merges them in order.
    static func navigation(runs: [RunSummary], openRunPath: String?, composing: Bool, place: String,
                           needsYou: Int, network: ShellNetwork, isOnline: Bool = true,
                           showsHosts: Bool = false, serviceHost: String? = nil,
                           harnesses: HarnessTally = HarnessTally(),
                           plugins: PluginTally = PluginTally(),
                           projects entries: [ProjectEntry]? = nil, openRunID: String? = nil,
                           canOpenFolder: Bool = false,
                           registry: ContributionRegistry = .system) -> CommanderNavigation {
        let entries = entries ?? ProjectEntry.list(catalog: [], runs: runs)
        // The open run's project: the row that holds the run, else the row for its directory.
        let openProject = openRunID.flatMap { id in entries.first { $0.runIDs.contains(id) } }
            ?? openRunPath.flatMap { path in entries.first { $0.path == path } }
        // Each plugin reads the input filed under its own ID (SystemPluginList.swift).
        let state = ShellNavigationState.system(isOnline: isOnline, runCount: runs.count, projects: entries,
                                                canOpenFolder: canOpenFolder, needsYou: needsYou, network: network,
                                                showsHosts: showsHosts, serviceHost: serviceHost,
                                                harnesses: harnesses, plugins: plugins)
        var navigation = registry.navigation(state, selection: place)

        let known = Set(navigation.places.map(\.id))
        let selection: String
        if composing {
            selection = newRun
        } else if isTeamsPlace(place), !known.contains(place) {
            // A workspace that is gone, or the empty Teams place once workspaces arrive, stays in Teams.
            selection = network.workspaces.first.map(team) ?? workspaces
        } else if !known.contains(place), let fallback = registry.fallbackPlace(for: place) {
            // A place its plugin no longer lists goes where the plugin says, so its mode stays open.
            selection = fallback
        } else if PluginPlace.hasPage(place), !known.contains(place) {
            // Problems leaves the list once every plugin passes, and a panel when its plugin is removed.
            selection = PluginPlace.installed
        } else if place == wall || place == openFolder || !known.contains(place) {
            // Open folder is an action, so it is never where the window is.
            selection = openProject.map { project($0.key) } ?? wall
        } else {
            selection = place
        }
        navigation.selection = selection
        return navigation
    }

    /// Every place the network gives the navigation, for a request from outside the window
    /// (CommanderWindowRouter.swift). Runs and projects are the cockpit's own and are left out.
    static func places(network: ShellNetwork) -> Set<String> {
        Set(navigation(runs: [], openRunPath: nil, composing: false, place: wall, needsYou: 0, network: network).places.map(\.id))
    }

    /// True while the selected row means the cockpit's own canvas: the coordinator wall, the
    /// new-run form, the empty state, or a project, whose row is selected both on its overview
    /// and on the wall of one of its runs.
    static func showsWall(_ selection: String) -> Bool {
        selection == wall || selection == newRun || projectKey(of: selection) != nil
    }

    /// The project whose overview the window shows: the place names it and it is still listed.
    /// Nil on the wall, in the new-run form and once the project is gone.
    static func shownProject(place: String, composing: Bool, in projects: [ProjectEntry]) -> ProjectEntry? {
        guard !composing, let key = projectKey(of: place) else { return nil }
        return projects.first { $0.key == key }
    }

    /// What a place without a page yet says.
    static func note(for placeID: String, network: ShellNetwork) -> String {
        if network.isUnavailable { return "The network helper isn’t available on this Mac, so there is nothing to show here." }
        if network.servers.isEmpty { return "No server yet. Add one in the network panel; this page arrives with the network pages." }
        if placeID.hasPrefix("team:") { return "This workspace’s goal, claims, board and merge queue arrive with the Teams pages. Open it in the network panel until then." }
        switch placeID {
        case workspaces: return "You work in no workspace yet. Workspaces arrive here with the Teams pages."
        case people: return "Your friends, their presence and their agents arrive with the network pages. They are in the network panel until then."
        case servers: return "Server health, certificates and settings arrive with the network pages. They are in the network panel until then."
        case approvals: return "Decide these in Needs you. The full list arrives with the network pages."
        case "network.shared": return "What you share and what friends share with you arrives with the network pages."
        default: return "This page arrives with the network pages. It is in the network panel until then."
        }
    }

    // MARK: Needs you

    /// One inbox from the person's own stopped workers and the network's requests.
    ///   pending   the cockpit's pending requests, oldest first. Each offers Reply alone, because
    ///             the answer is written in the Attention surfaces.
    ///   network   approvals (Deny, Approve), access requests (Decline, Review) and friend
    ///             requests (Decline, Accept).
    ///   decided   requests answered a moment ago. Each replaces its waiting form, so the outcome
    ///             shows even after the source has dropped the request.
    ///   failures  why the last answer to a request didn't go through, by request. The row says so
    ///             and keeps its answers.
    ///   harnessAlerts  harnesses that were signed in and no longer are. Each offers Sign in.
    ///   extra     rows another feature lists as they stand, such as an operation a plugin's hook
    ///             blocked. Each carries its own answers, outcome and failure.
    static func inbox(pending: [RequestPresentation], network: ShellNetwork, now: Date,
                      decided: [NeedsYouItem] = [], failures: [String: String] = [:],
                      harnessAlerts: [HarnessAlert] = [], extra: [NeedsYouItem] = []) -> NeedsYouInbox {
        var items: [NeedsYouItem] = pending.map { request in
            let isApproval = !request.choices.isEmpty && request.awaitingApprovalToolID != nil
            let detail = request.isWorkerDisconnected
                ? "\(request.workerName) is disconnected. It can’t be answered until \(request.host) reconnects."
                : "\(request.runTitle) in \(request.project) is stopped until this is answered."
            // A write tool call that waits for the owner: named by what would run, never by the
            // first line of the text form.
            if let call = request.toolCall {
                return NeedsYouItem(id: request.id, kind: .toolApproval,
                                    origin: .worker(name: request.workerName, host: request.host),
                                    title: call.headline,
                                    detail: request.isWorkerDisconnected ? detail : call.waitingLine(worker: request.workerName),
                                    waiting: nil, answers: [.reply])
            }
            return NeedsYouItem(id: request.id, kind: isApproval ? .workerApproval : .workerQuestion,
                                origin: .worker(name: request.workerName, host: request.host),
                                title: firstLine(request.promptWithoutChoiceList), detail: detail,
                                waiting: nil, answers: [.reply])
        }
        items += harnessAlerts.map { alert in
            NeedsYouItem(id: alert.inboxID, kind: .harnessSignIn, origin: .worker(name: alert.name, host: "This Mac"),
                         title: alert.title,
                         detail: alert.expired ? "Its sign-in ran out. Sign in again to keep using \(alert.name)."
                                               : "It was signed in and no longer is. Sign in again to keep using \(alert.name).",
                         waiting: max(0, now.timeIntervalSince(alert.since)))
        }
        items += network.approvals.map { pending in
            let approval = pending.item
            let server = network.serverName(pending.server)
            let name = "\(network.resourceName(approval.resource, on: pending.server)) on \(server)"
            let detail = approval.isSuggestion
                ? (approval.request.isEmpty ? "For \(name)." : "For \(name): \(approval.request)")
                : (approval.request.isEmpty ? "\(name). Grant is set to Ask each time." : "\(name): \(approval.request)")
            // An answered row keeps its place with its outcome, and its countdown stops.
            let answer = network.answers[id(pending)]
            var item = NeedsYouItem(id: id(pending), kind: .networkApproval,
                                    origin: .friend(handle: handle(approval.peer), server: server, serverID: pending.server),
                                    title: approval.headline, detail: detail,
                                    waiting: answer == nil ? approval.arrived.map { max(0, now.timeIntervalSince($0)) } : nil,
                                    expiresIn: answer == nil ? approval.expires.map { max(0, $0.timeIntervalSince(now)) } : nil)
            // A queued workspace hand-off is started or declined, one item at a time.
            if approval.workspaceHandoff { item.answers = [.decline, .start] }
            item.decision = answer.map { Self.decision($0, handoff: approval.workspaceHandoff) }
            return item
        }
        items += network.access.map { pending in
            let request = pending.item
            let server = network.serverName(pending.server)
            let answer = network.answers[id(pending)]
            var item = NeedsYouItem(id: id(pending), kind: .accessRequest,
                                    origin: .friend(handle: handle(request.requester), server: server, serverID: pending.server),
                                    title: "\(handle(request.requester)) asks for access",
                                    detail: "\(network.resourceName(request.resource, on: pending.server)) on \(server). \(MultiplayerAccessRequestsPage.detail(request))",
                                    waiting: answer == nil ? request.createdAt.map { max(0, now.timeIntervalSince($0)) } : nil)
            item.decision = answer.map { Self.decision($0) }
            return item
        }
        items += network.friendRequests.map { friend in
            let server = network.serverName(friend.server)
            return NeedsYouItem(id: id(friend), kind: .friendRequest,
                                origin: .friend(handle: handle(friend.request.handle), server: server, serverID: friend.server),
                                title: "\(handle(friend.request.handle)) sent a friend request",
                                detail: "On \(server). Friends can see presence and ask for access.",
                                waiting: friend.request.requestedAt.map { max(0, now.timeIntervalSince($0)) })
        }
        items += extra
        let answered = Dictionary(decided.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let live = Set(items.map(\.id))
        let shown = items.map { item -> NeedsYouItem in
            if let done = answered[item.id] { return done }
            var item = item
            item.failure = failures[item.id] ?? item.failure
            return item
        }
        return NeedsYouInbox(items: shown + decided.filter { !live.contains($0.id) })
    }

    /// One inbox request in full, for its review: the whole prompt and its choices, who asks, what
    /// it reaches and what the app already holds about it. Read from the same lists as `inbox`.
    /// Nil when nothing lists the request now.
    static func detail(for id: String, pending: [RequestPresentation], network: ShellNetwork,
                       harnessAlerts: [HarnessAlert] = [],
                       extra: (String) -> NeedsYouDetail? = { _ in nil }) -> NeedsYouDetail? {
        if let request = pending.first(where: { $0.id == id }) {
            var scope = [NeedsYouFact(label: "Project", value: request.project),
                         NeedsYouFact(label: "Run", value: request.runTitle)]
            if !request.inputHolder.isEmpty { scope.append(NeedsYouFact(label: "Input held by", value: request.inputHolder)) }
            if let tool = request.awaitingApprovalToolID {
                scope.append(NeedsYouFact(label: "Tool call", value: tool, isData: true))
            }
            var identity = [NeedsYouFact(label: "Worker", value: request.workerIsCoordinator ? "\(request.workerName), the coordinator" : request.workerName),
                            NeedsYouFact(label: "Agent", value: request.client.displayName),
                            NeedsYouFact(label: "Host", value: request.host),
                            NeedsYouFact(label: "Request ID", value: request.id, isData: true)]
            if let session = request.workerSession?.sessionID, !session.isEmpty {
                identity.append(NeedsYouFact(label: "Session", value: session, isData: true))
            }
            var detail = NeedsYouDetail(reference: request.shortID, prompt: request.promptWithoutChoiceList,
                                        choices: request.choices.map { NeedsYouDetail.Choice(id: $0.id, label: $0.label) },
                                        identity: identity, scope: scope, evidence: request.contextTail,
                                        evidenceTitle: "Recent output from \(request.workerName)", answersHere: true,
                                        unavailable: request.replyUnavailableStatement, held: request.replyHeldStatement,
                                        sourceTitle: "Open worker")
            // A write tool approval shows the exact call in place of its text form.
            detail.toolCall = request.toolCall
            return detail
        }
        if let harness = HarnessAlert.harnessID(inboxID: id), let alert = harnessAlerts.first(where: { $0.harnessID == harness }) {
            return NeedsYouDetail(reference: alert.harnessID,
                                  prompt: alert.expired ? "\(alert.name)’s sign-in ran out. Sign in again to keep using it."
                                                        : "\(alert.name) was signed in and no longer is. Sign in again to keep using it.",
                                  identity: [NeedsYouFact(label: "Harness", value: alert.name),
                                             NeedsYouFact(label: "Host", value: "This Mac")],
                                  scope: [NeedsYouFact(label: "Affects", value: "New runs and workers that use \(alert.name)")],
                                  sourceTitle: "Open in Harnesses",
                                  leavesNote: "Sign in opens \(alert.name)’s own sign-in in a sheet. This request stays selected until the harness is signed in.")
        }
        if let pending = network.approvals.first(where: { self.id($0) == id }) {
            let approval = pending.item, server = network.serverName(pending.server)
            let resource = network.resourceName(approval.resource, on: pending.server)
            return NeedsYouDetail(reference: approval.id,
                                  prompt: approval.request.isEmpty ? "\(approval.headline) on \(resource)." : approval.request,
                                  identity: [NeedsYouFact(label: "From", value: handle(approval.peer)),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: approval.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Resource", value: "\(resource) on \(server)"),
                                          NeedsYouFact(label: "Action", value: MultiplayerCapability.title(approval.action)),
                                          approval.workspaceHandoff
                                              ? NeedsYouFact(label: "Start", value: "Asks for this hand-off to be scheduled. It runs when its turn comes, not necessarily now.")
                                              : NeedsYouFact(label: "Grant", value: approval.isSuggestion ? "A suggestion always waits for you"
                                                                                                          : "Ask each time")],
                                  sourceTitle: "Open in Approvals")
        }
        if let pending = network.access.first(where: { self.id($0) == id }) {
            let request = pending.item, server = network.serverName(pending.server)
            let resource = network.resourceName(request.resource, on: pending.server)
            let note = MultiplayerText.clean(request.note, limit: 2_000, redact: true)
            return NeedsYouDetail(reference: request.id,
                                  prompt: note.isEmpty ? "\(handle(request.requester)) asks for access to \(resource) and left no note." : note,
                                  identity: [NeedsYouFact(label: "From", value: handle(request.requester)),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: request.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Resource", value: "\(resource) on \(server)"),
                                          NeedsYouFact(label: "Asks for", value: request.actionsTitle)],
                                  sourceTitle: "Open in Approvals",
                                  leavesNote: "Review opens the grant sheet in Network › Approvals, where you choose what to share. Decline answers here. This request stays selected.")
        }
        if let friend = network.friendRequests.first(where: { self.id($0) == id }) {
            let server = network.serverName(friend.server), who = handle(friend.request.handle)
            return NeedsYouDetail(reference: friend.request.id,
                                  prompt: "\(who) wants to be friends on \(server).",
                                  identity: [NeedsYouFact(label: "From", value: who),
                                             NeedsYouFact(label: "Server", value: server),
                                             NeedsYouFact(label: "Request ID", value: friend.request.id, isData: true)],
                                  scope: [NeedsYouFact(label: "Accepting gives", value: "Each other’s presence, and the right to ask for access. No access is given by itself.")],
                                  sourceTitle: "Open in People")
        }
        return extra(id)
    }

    /// The network's word on an answered request, as the inbox's outcome.
    /// A workspace hand-off's yes is a start asked for, and its no settles it as declined.
    private static func decision(_ answer: MultiplayerAnswer, handoff: Bool = false) -> NeedsYouDecision {
        switch answer {
        case .approved: handoff ? .startRequested : .approved
        case .denied: handoff ? .declined : .denied
        case .declined, .withdrawn: .declined
        }
    }

    private static func handle(_ raw: String) -> String { raw.isEmpty ? "A friend" : raw.multiplayerDisplay }

    private static func firstLine(_ text: String) -> String {
        let line = text.split(whereSeparator: \.isNewline).first.map(String.init) ?? text
        return line.trimmingCharacters(in: .whitespaces)
    }
}

/// The live inbox page. While a request counts down, the inbox is built again each second so the
/// time left and the order stay true. With a fixed time it is built once.
struct LiveNeedsYouPage: View {
    let pending: [RequestPresentation]
    let network: ShellNetwork
    let decided: [NeedsYouItem]
    var failures: [String: String] = [:]
    var harnessAlerts: [HarnessAlert] = []
    /// Rows another feature lists, built for the page's own time.
    var extra: (Date) -> [NeedsYouItem] = { _ in [] }
    var now: Date? = nil
    let decide: (NeedsYouInbox, String, NeedsYouDecision) -> Void
    let open: (String) -> Void
    let reply: (String) -> Void
    /// The keyboard focus of the window that draws the page. Required: the live page never keeps
    /// a holder of its own.
    let focus: WindowFocus
    /// Opens a request in place. Its time is set to the page's own each second.
    var review: NeedsYouReviewContext? = nil

    var body: some View {
        if let now {
            page(at: now)
        } else {
            TimelineView(.periodic(from: .now, by: 1)) { context in page(at: context.date) }
        }
    }

    private func page(at date: Date) -> some View {
        let inbox = LiveShell.inbox(pending: pending, network: network, now: date, decided: decided, failures: failures,
                                    harnessAlerts: harnessAlerts, extra: extra(date))
        var review = review
        review?.now = date
        return NeedsYouPage(inbox: inbox, decide: { id, decision in decide(inbox, id, decision) }, open: open,
                            reply: reply, notice: nil, review: review, focus: focus)
    }
}
