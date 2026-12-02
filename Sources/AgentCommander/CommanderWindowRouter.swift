import SwiftUI

// ATOMIC LEVEL: Values and the window's entry point (main-window shell, live).
// How anything outside the main window opens one of its pages. The network tray depends on the
// request value and on `CommanderWindowRouter.shared.open(_:)` only, never on the window's models
// or templates. The router is a Command (design/PATTERN-DECISIONS.md, "Opening a window page").
//
//   CommanderOpenRequest       a place, and optionally a server and an item on that place
//   CommanderOpenCatalog       what exists now, so an unknown item falls back to its place
//   CommanderOpenDestination   the place and item a request comes to, once checked
//   CommanderWindowRouter      brings the cockpit forward, reopening it when closed, and hands the
//                              request to the live window; it carries a run or project link
//                              (`CommanderLink`, Projects.swift) the same way
//   CommanderOpenRequest.init(page:server:)   the tray's moved pages as requests
//   CommanderOpenRequest.landingCrumbs        the breadcrumb to where a request lands, for a link's label
//   CommanderOpenRequest.isLink               the request came from an address (NetworkApprovalLink.swift,
//                                             NetworkHandoffLink.swift, TeamsKnowledgeLink.swift)

/// Reads and writes query values for the app's read-only review links. Each feature supplies
/// its accepted path and keys, then validates the decoded values before opening a route.
enum CommanderLinkQuery {
    private static let scheme = "agentcommander"
    private static let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    static func parse(_ address: String, location: String, keys: Set<String>) -> [String: String]? {
        guard let mark = address.range(of: "://"), address[..<mark.lowerBound].lowercased() == scheme else { return nil }
        let rest = address[mark.upperBound...]
        guard !rest.contains("#"), let question = rest.firstIndex(of: "?"),
              let slash = rest[..<question].firstIndex(of: "/"),
              rest[..<slash].lowercased() + String(rest[slash..<question]) == location else { return nil }

        var values: [String: String] = [:]
        for pair in rest[rest.index(after: question)...].split(separator: "&", omittingEmptySubsequences: false) {
            let parts = pair.split(separator: "=", omittingEmptySubsequences: false)
            guard parts.count == 2 else { return nil }
            let key = String(parts[0])
            guard keys.contains(key), values[key] == nil, let value = String(parts[1]).removingPercentEncoding else { return nil }
            values[key] = value
        }
        return values
    }

    static func url(location: String, values: [(key: String, value: String)]) -> URL? {
        var parts: [String] = []
        for (key, value) in values {
            guard let encoded = value.addingPercentEncoding(withAllowedCharacters: unreserved) else { return nil }
            parts.append("\(key)=\(encoded)")
        }
        return URL(string: "\(scheme)://\(location)?\(parts.joined(separator: "&"))")
    }
}

/// A page of the main window to open, by the same place IDs the navigation uses.
struct CommanderOpenRequest: Equatable, Sendable {
    static let linkGrace: Duration = .seconds(8)
    /// What to open on the place. Each names its target by the network's own ID.
    enum Item: Equatable, Sendable {
        case approval(String)
        case person(handle: String)
        case grant(String)
        case handoff(request: String)
        case thread(request: String, title: String)
        /// One resource's audit entries, or every resource's when empty.
        case audit(resource: String)
        /// A fan-out's answers, side by side.
        case fanout(request: String)
        case group(String)
        /// A workspace, on one of its bands, with a card open. Board when no band is named.
        case workspace(String, band: TeamsBand? = nil, card: String? = nil)
        case host(resource: String)
        /// A knowledge item, on the version named. Nil reads the latest.
        case knowledge(String, version: Int? = nil)
        case reputation(resource: String)
        /// A server's own settings on a page that has one per server: Admin's policy.
        case server
        /// A friend's worker that runs one of your hand-offs, by its resource: the wall zooms to its tile.
        case remoteWorker(resource: String)
        /// A review you sent, opened the way the wall's own review row opens it.
        case review(request: String)
        /// A request of the Needs you inbox, by its inbox ID, opened in its review. It needs no
        /// server and is never checked against a catalog: the page reads it from the live lists.
        case needsYou(request: String)
    }

    var place: String
    /// The server the item is on. An item without one can't be found, so its place opens alone.
    var server: String? = nil
    var item: Item? = nil
    /// The request came from an `agentcommander://` address. An address can arrive on a cold
    /// start, before any list is read. Where the item's page can look for it, the item is kept
    /// whatever the catalog lists and the page says when nothing lists it.
    var isLink = false
    /// Some links have a holding page supplied by their feature before any place is listed.
    var awaitsUnlistedPlace = false

    init(place: String, server: String? = nil, item: Item? = nil, isLink: Bool = false,
         awaitsUnlistedPlace: Bool = false) {
        self.place = place
        self.server = server
        self.item = item
        self.isLink = isLink
        self.awaitsUnlistedPlace = awaitsUnlistedPlace
    }
}

/// What exists now. The live window answers from the network model; a test answers from a list.
struct CommanderOpenCatalog {
    /// The places the navigation lists.
    var places: Set<String>
    /// True when the item is on the server.
    var has: @MainActor (_ item: CommanderOpenRequest.Item, _ server: String) -> Bool

    init(places: Set<String>, has: @escaping @MainActor (CommanderOpenRequest.Item, String) -> Bool = { _, _ in true }) {
        self.places = places
        self.has = has
    }
}

/// Where a request comes to: a place the navigation lists, and the item when it exists.
struct CommanderOpenDestination: Equatable {
    var place: String
    var server: String? = nil
    var item: CommanderOpenRequest.Item? = nil
    /// The item came from an address and is not checked against a catalog: its page looks for it
    /// in the live lists, and says "Looking", then "Not found", while nothing lists it.
    var isAwaited = false
}

extension CommanderOpenRequest {
    /// The items whose page looks for a linked target itself. A link to one keeps its item on a
    /// cold start. Every other linked item is checked against the catalog, as a tray request is.
    static func pageAwaits(_ item: Item) -> Bool {
        switch item {
        // Approvals says "Looking", then "Not found", for an approval no list holds.
        // Knowledge does the same for an item, and its version, that no library lists yet.
        // Hand-offs does the same for a hand-off the person's own sent list does not hold.
        case .approval, .knowledge, .handoff, .person, .thread, .fanout, .audit, .grant, .group, .host: return true
        default: return false
        }
    }

    /// The place and item this request opens, given what exists. An item that is unknown, or has
    /// no server, is dropped and its place opens alone. A workspace is its own place, so an unknown
    /// one opens Teams where the workspaces are listed. A review opens on the page the wall's
    /// review row goes to, so an unknown one opens the wall, and so does an unknown remote worker.
    @MainActor func destination(in catalog: CommanderOpenCatalog) -> CommanderOpenDestination {
        // A Needs you request keeps its item whatever the catalog lists. A link can arrive on a
        // cold start, before any list is read, and the page itself says when nothing lists it.
        if case .needsYou = item { return CommanderOpenDestination(place: LiveShell.needsYou, item: item) }
        // A person is only addressable through People.
        if case .person = item, place != NetworkPlace.people { return CommanderOpenDestination(place: place) }
        // A linked item its page can look for is kept the same way. Nothing about it is read here,
        // so a target this person can't see opens exactly as one that doesn't exist.
        if isLink, let item, let server,
           awaitsUnlistedPlace || (Self.pageAwaits(item) && catalog.places.contains(place)) {
            return CommanderOpenDestination(place: place, server: server, item: item, isAwaited: true)
        }
        guard let item, let server, catalog.has(item, server) else { return CommanderOpenDestination(place: place) }
        return destination(of: item, on: server, places: catalog.places)
    }

    /// The one mapping from an item that exists to its place. `destination(in:)` opens it and
    /// `landingCrumbs` names it, so the two can't differ.
    private func destination(of item: Item, on server: String, places: Set<String>) -> CommanderOpenDestination {
        if case .review = item {
            let own = WallLiveWork.place(for: .review)
            guard places.contains(own) else { return CommanderOpenDestination(place: place) }
            return CommanderOpenDestination(place: own, server: server, item: item)
        }
        if case .workspace(let id, _, _) = item {
            let own = TeamsPlace.workspace(id, on: server)
            guard places.contains(own) else { return CommanderOpenDestination(place: place) }
            return CommanderOpenDestination(place: own, server: server, item: item)
        }
        return CommanderOpenDestination(place: place, server: server, item: item)
    }
}

// MARK: - Where a request lands, in words

extension CommanderOpenRequest {
    /// The window's breadcrumb to the place this request opens when its item exists: ["Network",
    /// "Hand-offs"] for a review, ["Agents", "Workspace", "Runs"] for Watch and Control,
    /// ["Teams", "Team tools", "Hosts"] for a host. A link outside the window labels itself with
    /// these, so its words are where the router lands.
    ///
    /// The place comes from the mapping `destination(in:)` uses, and the words from the live
    /// navigation's own crumbs. The navigation is read with every place listed (an admin's) and
    /// no workspace or run, because a label can't name one: a workspace reads "Teams › Workspaces"
    /// and the wall reads its Runs place, whichever project is open.
    var landingCrumbs: [String] {
        var network = ShellNetwork()
        network.isAdmin = true
        func navigation(at place: String) -> CommanderNavigation {
            LiveShell.navigation(runs: [], openRunPath: nil, composing: false, place: place, needsYou: 0, network: network)
        }
        let places = Set(navigation(at: LiveShell.wall).places.map(\.id))
        let landing = item.flatMap { item in server.map { destination(of: item, on: $0, places: places).place } } ?? place
        return navigation(at: landing).crumbs
    }
}

// MARK: - A linked Needs you request

extension CommanderOpenRequest {
    /// The request an `agentcommander://needs-you?request=<ID>` link opens: Needs you, with that
    /// request in its review.
    init(needsYou link: NeedsYouRequestLink) {
        self.init(place: LiveShell.needsYou, item: .needsYou(request: link.id))
    }
}

// MARK: - The tray's moved pages

extension CommanderOpenRequest {
    /// The tray pages that moved to the main window (design/MAIN-WINDOW-INCREMENT-6-PLAN.md), each
    /// as the request that opens its window page. Nil for a page that stays in the tray: a quick
    /// action or a composer (Consult, Share, Request access, Hand off, Request review, New workspace).
    init?(page: MultiplayerSharePage, server: String? = nil) {
        func request(_ place: String, _ item: Item? = nil) -> CommanderOpenRequest {
            CommanderOpenRequest(place: place, server: server, item: item)
        }
        switch page {
        case .directory: self = request(NetworkPlace.directory)
        // Access requests are answered on Approvals, beside the approvals.
        case .requests: self = request(NetworkPlace.approvals)
        case .approval(let id): self = request(NetworkPlace.approvals, .approval(id))
        case .handoffs: self = request(NetworkPlace.handoffs)
        case .handoffDetail(let id): self = request(NetworkPlace.handoffs, .handoff(request: id))
        case .thread(let id, let title): self = request(NetworkPlace.threads, .thread(request: id, title: title))
        case .audit(let resource): self = request(NetworkPlace.audit, .audit(resource: resource))
        case .fanout: self = request(NetworkPlace.fanout)
        case .compare(let id): self = request(NetworkPlace.fanout, .fanout(request: id))
        case .groups: self = request(TeamsPlace.groups)
        case .group(let id): self = request(TeamsPlace.groups, .group(id))
        case .workspaces: self = request(TeamsPlace.workspaces)
        case .workspace(let id): self = request(TeamsPlace.workspaces, .workspace(id))
        case .claim(let id): self = request(TeamsPlace.workspaces, .workspace(id, band: .claims))
        case .card(let id, let card): self = request(TeamsPlace.workspaces, .workspace(id, band: .board, card: card))
        case .queueAdd(let id): self = request(TeamsPlace.workspaces, .workspace(id, band: .integration))
        case .hosts: self = request(TeamsPlace.hosts)
        case .hostRun(let resource): self = request(TeamsPlace.hosts, .host(resource: resource))
        case .knowledge, .knowledgeShare: self = request(TeamsPlace.knowledge)
        case .knowledgeItem(let id): self = request(TeamsPlace.knowledge, .knowledge(id))
        case .reputation(let resource): self = request(TeamsPlace.directory, .reputation(resource: resource))
        case .search: self = request(TeamsPlace.directory)
        // The tray keeps Policy and moderation for now; the mapping is here for when it links.
        case .policy: self = request(TeamsPlace.admin, .server)
        // Live work is on the wall. Watch names a friend's worker, whose hand-off is a remote tile.
        // Control names a worker by its resource too; one that is no remote tile opens the wall.
        case .watch(let resource), .control(let resource): self = request(LiveShell.wall, .remoteWorker(resource: resource))
        case .review(let id): self = request(LiveShell.wall, .review(request: id))
        // Request review is a composer, as Hand off and Consult are.
        case .requestAccess, .grant, .consult, .handoff, .reviewRequest, .workspaceCreate:
            return nil
        }
    }
}

// MARK: - The router

/// Opens a page of the main window from outside it.
///   open(_:)     brings the cockpit forward (reopening it when it is closed), which also activates
///                the app, then hands the request to the window
///   attach(_:)   the live window says how it shows a request; one that arrived first is handed over
///   detach(_:)   the window closed
/// A request that arrives while the window is closed waits for the reopened window. Only the last
/// one waits: opening a page twice shows the second.
@MainActor
final class CommanderWindowRouter {
    static let shared = CommanderWindowRouter()

    private let present: @MainActor () -> Void
    private var show: (@MainActor (CommanderOpenRequest) -> Void)?
    private var follow: (@MainActor (CommanderLink) -> Void)?
    private var ask: (@MainActor (ContributedLink) -> Void)?
    private var attachment = 0
    private(set) var waiting: CommanderOpenRequest?
    /// An `agentcommander://run/…` or `agentcommander://project/…` link that arrived before the
    /// window could take it: at a cold launch, or while the window was closed. Only the last waits.
    private(set) var waitingLink: CommanderLink?
    /// An `agentcommander://plugin/…` link that waits for the window, which asks the person before
    /// anything opens. Only the last waits.
    private(set) var waitingPluginLink: ContributedLink?

    /// `present` brings the cockpit window forward and activates the app. A test passes its own.
    init(present: @escaping @MainActor () -> Void = { SingleInstanceCoordinator.shared.bringCockpitForward() }) {
        self.present = present
    }

    func open(_ request: CommanderOpenRequest) {
        waiting = request
        present()
        deliver()
    }

    /// Shows a run or a project named by a link. The cockpit comes forward, reopening when it is
    /// closed, and the window looks the target up on the service it is using. The router only
    /// carries the link: nothing is started and no service is chosen.
    func open(_ link: CommanderLink) {
        waitingLink = link
        present()
        deliver()
    }

    /// Hands a plugin's link to the window. The cockpit comes forward and shows what the link
    /// would open; nothing opens and nothing reaches the plugin until the person chooses Open.
    func open(_ link: ContributedLink) {
        waitingPluginLink = link
        present()
        deliver()
    }

    /// Every run and project link in the list, in order; the last one is the one shown. Join
    /// links and anything else are left for their own handler. Returns whether any was taken.
    @discardableResult func open(links urls: [URL]) -> Bool {
        let links = urls.compactMap { CommanderLink($0) }
        guard let last = links.last else { return false }
        open(last)
        return true
    }

    /// The window's own way to show a request, and to follow a link. Returns a token for `detach`.
    @discardableResult func attach(_ show: @escaping @MainActor (CommanderOpenRequest) -> Void,
                                   follow: (@MainActor (CommanderLink) -> Void)? = nil,
                                   ask: (@MainActor (ContributedLink) -> Void)? = nil) -> Int {
        attachment += 1
        self.show = show
        self.follow = follow
        self.ask = ask
        deliver()
        return attachment
    }

    /// Forgets the window, unless a newer one has attached since.
    func detach(_ token: Int) {
        if token == attachment {
            show = nil
            follow = nil
            ask = nil
        }
    }

    private func deliver() {
        if let show, let request = waiting {
            waiting = nil
            show(request)
        }
        if let follow, let link = waitingLink {
            waitingLink = nil
            follow(link)
        }
        if let ask, let link = waitingPluginLink {
            waitingPluginLink = nil
            ask(link)
        }
    }
}

// MARK: - The live window

extension CommanderOpenCatalog {
    /// What the network model lists now. A thread, an audit log and a reputation are read when
    /// they open, so they count as known on any saved server.
    @MainActor init(places: Set<String>, model: MultiplayerModel) {
        self.init(places: places) { item, server in
            guard model.server(server) != nil else { return false }
            let share = model.share, teams = model.share.teams
            switch item {
            case .person, .grant: return false // These links resolve against the page's visible list.
            case .approval(let id): return share.approvals[server]?.contains { $0.id == id } == true
            case .handoff(let request): return share.handoff(request, on: server) != nil
            case .fanout(let request): return share.live.fanouts[server]?.contains { $0.id == request } == true
            case .group(let id): return teams.group(id, on: server) != nil
            case .workspace(let id, _, _): return teams.workspace(id, on: server) != nil
            case .host(let resource):
                return teams.myHosts(on: server).contains { $0.id == resource } || teams.friendHosts(on: server).contains { $0.id == resource }
            case .knowledge(let id, _): return teams.item(id, on: server) != nil
            case .remoteWorker(let resource):
                return CommanderOpenDestination.remoteWorker(resource, on: server, among: share.remoteWorkers) != nil
            case .review(let request): return share.live.review(request, on: server) != nil
            case .thread, .audit, .reputation, .server, .needsYou: return true
            }
        }
    }
}

extension CommanderOpenDestination {
    /// The wall's tile for a friend's worker: the first hand-off listed that runs on it. The wall
    /// lists running hand-offs first, then the newest.
    static func remoteWorker(_ resource: String, on server: String, among workers: [MultiplayerRemoteWorker]) -> MultiplayerRemoteWorker? {
        workers.first { $0.server == server && $0.resource == resource }
    }

    /// Zooms the wall to a remote worker's tile, as choosing the tile does. Nothing changes when
    /// no hand-off runs on the worker.
    @MainActor static func zoom(_ ui: CockpitPresentationState, toRemoteWorker resource: String, on server: String,
                                among workers: [MultiplayerRemoteWorker]) {
        guard let worker = remoteWorker(resource, on: server, among: workers) else { return }
        ui.zoomedWorkerID = nil
        ui.zoomedRemoteWorkerID = worker.id
    }

    /// Shows this destination in the live window: the place, then the item in the window's own
    /// state. The tray's route is never read or moved.
    @MainActor func show(in ui: CockpitPresentationState, model: MultiplayerModel) {
        ui.composingRun = false
        ui.showingRunChooser = false
        ui.shellPlace = place
        if case .needsYou(let request) = item {
            ui.openNeedsYou(linked: request)
            return
        }
        guard let item, let server else { return }
        let network = LiveNetworkIntents(model: model, state: ui.networkPages, go: { ui.shellPlace = $0 })
        let teams = ui.teamsPages.pages
        switch item {
        case .approval(let id):
            if isAwaited { ui.networkPages.open(linkedApproval: id, on: server) } else { ui.networkPages.open(.share(server, .approval(id))) }
        case .person(let handle):
            if isAwaited { ui.networkPages.open(linkedFriend: handle, on: server) }
        case .grant(let grant):
            if isAwaited { network.openLinkedGrant(grant, on: server) }
        case .handoff(let request):
            // A link is looked for by the page. A tray request was checked, so it opens as its row does.
            if isAwaited {
                ui.networkPages.open(linkedHandoff: request, on: server)
            } else {
                network.openWork(.handoff, request: request, on: server)
            }
        case .thread(let request, let title):
            if isAwaited {
                network.openLinkedThread(request, on: server)
            } else {
                network.openThread(request, title: title, on: server)
            }
        case .audit(let resource):
            if isAwaited {
                network.openLinkedAudit(resource, on: server)
            } else {
                network.openAudit(resource, on: server)
            }
        case .fanout(let request):
            if isAwaited {
                network.openLinkedFanout(request, on: server)
            } else {
                network.openWork(.fanout, request: request, on: server)
            }
        case .group(let id): teams.selectReview(.group, id: id, on: server, linked: isAwaited)
        case .workspace(let id, let band, let card):
            teams.selectWorkspace(id, band: band, card: card, on: server, linked: isAwaited)
        case .host(let resource): teams.selectReview(.host, id: resource, on: server, linked: isAwaited)
        case .knowledge(let id, let version):
            // A link is looked for by the page. A tray request was checked, so it opens as its row does.
            let key = TeamsKey.make(id, on: server)
            if isAwaited {
                teams.open(linkedKnowledge: key, version: version)
            } else {
                teams.selection = teams.selection.opening(knowledge: key, version: version)
            }
        case .reputation(let resource):
            teams.selection.searchServer = server
            teams.selection.hit = TeamsKey.make(resource, on: server)
        case .server: teams.selection.adminServer = server
        case .remoteWorker(let resource): Self.zoom(ui, toRemoteWorker: resource, on: server, among: model.share.remoteWorkers)
        // The wall has no review view of its own: its review row opens the review on Hand-offs.
        case .review(let request): network.openWork(.review, request: request, on: server)
        // Shown above: it has no server.
        case .needsYou: break
        }
    }
}
