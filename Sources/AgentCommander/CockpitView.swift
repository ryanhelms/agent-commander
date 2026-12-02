import AppKit
import SwiftUI

// ATOMIC LEVEL: Pages.
//
//   CockpitScreen  fills the templates with organisms from presentation values. It is the one
//                  composition used by both the live app and the design preview.
//                    CockpitShell
//                      navigation  NavigationRail (+ RunChooser popover)
//                      banners     NoticeBanner
//                      canvas      CoordinatorSplit
//                                    header    RunHeader
//                                    leading   SectionBar + CoordinatorConsole
//                                    trailing  SectionBar + WorkerWall of WorkerTile, or one focused WorkerTile,
//                                    side      WindowOverlayHost: the plugins' side overlay,
//                                              beside either (Needs you's panel, the default)
//                                    floating  WindowOverlayHost: the plugins' floating overlay
//                                              (Needs you's PiP stack, the alternative)
//                                  or TaskSheet via NewRunView
//                  Given a ShellContext (the live page), the same canvas sits in the redesigned
//                  shell instead:
//                    ShellTemplate
//                      navigation  ShellLayoutNavigation: the template of the layout in force
//                                  (+ RunChooser popover), from LiveShell.navigation
//                      toolbar     ShellToolbarTitle, service state, the plugins' readouts
//                                  (WindowSurfaces.readouts, ShellWindowSurfaces.swift)
//                      canvas      banners over the wall above, LiveNeedsYouPage, PreferencesPage
//                                  or ShellPlaceholderPage, by the selected place
//   CockpitView    the live page: binds the window services to CockpitScreen and owns the subscription.

/// Presentation state keyed by stable IDs. It survives data refreshes and belongs to the feature
/// layer, never to a component: zoom, collapsed groups, the split, and one draft per request.
@Observable @MainActor
final class CockpitPresentationState {
    var zoomedWorkerID: String?
    /// A remote worker (a hand-off on a friend's Mac) shown in the zoom view, by `server/request`.
    var zoomedRemoteWorkerID: String?
    var zoomAfterSelection: String?
    /// The groups opened in the worker pane, outermost first, each by its parent's ID with the
    /// pane the keyboard returns to. Empty on the wall. The page reads it through
    /// `WallRoute.surviving`, so a group that is gone is never drawn.
    var groupPath: [GroupZoomLevel] = []
    /// Where each opened group's child grid is scrolled, by the group's ID, so a child's zoom, a
    /// deeper group and the way back return to the same place. The grids report it; nothing
    /// reads it while drawing.
    var groupScrollOffsets: [String: CGFloat] = [:]
    var collapsedGroups = Set<String>()
    var drafts: [String: String] = [:]
    var activeRequestID: String?
    var dismissedRequests = Set<String>()
    /// The pane the keyboard returns to: the return anchor among the window's own panes. Naming
    /// a pane here ends a return to a remote tile, so the latest choice is the one anchor.
    var returnFocusWorkerID: String? {
        get { returnFocusPaneID }
        set {
            returnFocusPaneID = newValue
            returnFocusRemoteID = nil
        }
    }
    private var returnFocusPaneID: String?
    /// The remote tile the keyboard returns to, while one is the return anchor. It is set when
    /// the tile takes the keyboard and leaves the panes' own history as it was: `returnFocusWorkerID`
    /// and `lastPaneFocusID` still name the pane to use when the tile is no longer drawn.
    private(set) var returnFocusRemoteID: String?

    /// A remote tile took the keyboard, so it is where the keyboard returns.
    func anchorReturnFocus(toRemoteTile id: String) {
        returnFocusRemoteID = id
    }
    /// The pane that last actually held the keyboard. Unlike `returnFocusWorkerID`, following a
    /// request never sets it, so another worker's request is never where the keyboard returns.
    var lastPaneFocusID: String?
    /// The coordinator's share of the split, as the developer last set it with the divider. It
    /// holds across runs and returns to the wall; the live page keeps it between launches.
    var splitFraction = Metric.coordinatorFraction
    /// Where the worker wall is scrolled to, so a zoom and the way back return to the same place.
    /// The wall reports it; nothing reads it while drawing.
    var wallScrollOffset: CGFloat = 0
    /// The worker whose tile the wall brings into view, for a keyboard return to a tile that was
    /// scrolled away.
    private(set) var wallReveal: WallReveal?

    /// Asks the wall to bring a worker's tile into view.
    func revealOnWall(_ workerID: String) {
        wallReveal = WallReveal(workerID: workerID, token: (wallReveal?.token ?? 0) + 1)
    }
    var sidebarExpanded = false
    /// The redesigned shell's place, by `LiveShell` ID. The wall is the default, as before.
    var shellPlace = LiveShell.wall
    /// The navigation's list is put away. The mode rail keeps its rail; a list sidebar leaves the
    /// canvas the whole window.
    var contextListHidden = false
    /// The groups folded in a list sidebar that folds (Needs you first), by group ID.
    var foldedNavigationGroups = Set<String>()
    /// Network requests answered in Needs you a moment ago, kept while their outcome shows.
    var needsYouDecided: [NeedsYouItem] = []
    /// Why the last answer to a network request didn't go through, by request.
    var needsYouFailures: [String: String] = [:]
    /// Network requests whose answer is still on its way.
    var needsYouRunning = Set<String>()
    /// The request open in Needs you, how each request is shown, and what was last seen of it.
    var needsYouReview = NeedsYouReviewState()
    /// How long a linked request may stay unlisted before it reads as not found: the lists that
    /// would hold it are read after the window opens.
    static let needsYouLinkGrace: Duration = .seconds(8)

    /// Opens a request in Needs you from a link. Nothing is checked here: the page reads the
    /// request from the live lists, and says it is looking until they have had time to arrive.
    func openNeedsYou(linked id: String, grace: Duration = CockpitPresentationState.needsYouLinkGrace) {
        needsYouReview.open(id, settled: false)
        Task { [weak self] in
            try? await Task.sleep(for: grace)
            guard let self, self.needsYouReview.selectedID == id, !self.needsYouReview.isSettled else { return }
            self.needsYouReview.isSettled = true
        }
    }
    /// The network pages' own selections and each row's last result.
    let networkPages = NetworkPagesLiveState()
    /// The window's own place, reads and drafts on the Teams pages.
    let teamsPages = TeamsPagesLiveState()
    /// The harness shown in the Harnesses inspector. Nil shows the place's first.
    var harnessShown: String?
    /// The plugin shown in the Plugins inspector. Nil shows the place's first.
    var pluginShown: String?
    /// The shell shows a page other than the wall, so no console is in front of the developer.
    var wallHidden: Bool { shellPlace != LiveShell.wall }
    /// The last key command pressed and how many there have been. The page runs each one from
    /// its current state (CockpitShortcuts.swift).
    private(set) var keyCommand: CockpitCommand?
    private(set) var keyCommandCount = 0

    /// Records a key command for the page to run.
    func press(_ command: CockpitCommand) {
        keyCommand = command
        keyCommandCount += 1
    }
    var composingRun = false
    /// The run form's fields. Once the person has written in them they are kept while the person
    /// is elsewhere in the window, until the run starts or the form is cancelled. They belong to
    /// one service and one project and to this window; nothing stores them.
    var newRunDraft = NewRunDraft()
    /// The service the form was opened for: its host's exact `destination`. Nil is this Mac's.
    /// A host's display name is not used: it does not identify a service.
    private(set) var newRunDraftEndpoint: String?
    /// The person has written in the form since it was last opened clean.
    private(set) var newRunDraftIsWritten = false
    /// Names the form's fields from one clean opening until they are discarded. A form opened
    /// for earlier fields carries their number, and can no longer start, write or discard.
    private(set) var newRunFormID = 0
    /// Counts each time the form's fields are set from outside the form, so the form reads them anew.
    private(set) var newRunDraftRevision = 0

    /// Opens the run form. Fields the person wrote earlier come back when the form opens for the
    /// same service and the same project (or, both times, for no project). Any other service or
    /// project gets `fresh`, and the earlier fields are dropped: they are never shown or sent there.
    /// `endpoint` is the destination of the host in use, nil for this Mac.
    /// `directory` is true when the person has just named `fresh`'s directory (Open folder on a
    /// service with no catalog). That directory is then the project: the kept fields come back
    /// only when they are for the same directory. Without it, a form with no project keeps its
    /// fields whatever directory `fresh` suggests.
    func composeRun(_ fresh: NewRunDraft, endpoint: String?, directory: Bool = false) {
        defer { composingRun = true }
        let kept = newRunDraft
        let sameProject: Bool
        switch (kept.project, fresh.project) {
        case (nil, nil): sameProject = !directory || kept.path == fresh.path
        case (let old?, let new?): sameProject = old.isSame(as: new)
        default: sameProject = false
        }
        guard newRunDraftIsWritten, newRunDraftEndpoint == endpoint, sameProject else {
            // A new form number: a start still in flight for the earlier fields cannot write to,
            // close or clear these.
            newRunDraft = fresh
            newRunDraftEndpoint = endpoint
            newRunDraftIsWritten = false
            newRunFormID += 1
            newRunDraftRevision += 1
            return
        }
        // The project as it is recorded now, with what the person wrote.
        newRunDraft.project = fresh.project
        if newRunDraft != kept { newRunDraftRevision += 1 }
    }

    /// Whether `form` is the form showing now and the service in use is still the one it was
    /// opened for. A start is sent only while this holds.
    func showsNewRunForm(_ form: Int, on endpoint: String?) -> Bool {
        composingRun && form == newRunFormID && newRunDraftEndpoint == endpoint
    }

    /// Keeps what the form holds now. Fields from an earlier form, or of another project than
    /// the form's, are not taken.
    func keepNewRunDraft(_ draft: NewRunDraft, form: Int) {
        guard form == newRunFormID, draft.project == newRunDraft.project else { return }
        newRunDraft = draft
        newRunDraftIsWritten = true
    }

    /// The form's run started or the person cancelled it: the form closes and opens clean next
    /// time. False, and nothing changes, when `form` is an earlier form than the one held now.
    @discardableResult func finishNewRun(form: Int) -> Bool {
        guard form == newRunFormID else { return false }
        composingRun = false
        discardNewRunDraft()
        return true
    }

    /// The app now talks to another service. The form closes and its fields are dropped: they
    /// name a directory or a project of the service the form was opened for.
    func serviceEndpointChanged() {
        composingRun = false
        discardNewRunDraft()
    }

    /// Drops the fields. The form opens clean next time.
    func discardNewRunDraft() {
        newRunDraft = NewRunDraft()
        newRunDraftEndpoint = nil
        newRunDraftIsWritten = false
        newRunFormID += 1
        newRunDraftRevision += 1
    }
    /// A headless host's service is in use and Open folder asks for that host's own path.
    var promptingFolderPath = false
    var folderPathDraft = ""
    var folderPathHost = ""
    /// Why the path last typed was not sent.
    var folderPathProblem: String?

    /// Shows a run's wall, by the run's exact ID, with one of its workers zoomed when named.
    /// `current` is the run the wall holds now: the same run is shown at once, another one is
    /// selected and zooms when it arrives.
    func showRun(_ id: String, worker: String? = nil, current: String?, selectRun: (String) -> Void) {
        composingRun = false
        showingRunChooser = false
        shellPlace = LiveShell.wall
        zoomedRemoteWorkerID = nil
        if id == current {
            zoomedWorkerID = worker
            if let worker { returnFocusWorkerID = worker }
        } else {
            zoomAfterSelection = worker
            selectRun(id)
        }
    }

    /// Shows a project's overview, by its row's key.
    func showProject(_ key: String) {
        composingRun = false
        showingRunChooser = false
        shellPlace = LiveShell.project(key)
    }
    var showingRunChooser = false
    var showingRunDetails = false
    var showingStopConfirmation = false
    /// Focus to apply once after the first layout. Used by design fixtures.
    var initialPaneFocus: String?
    var initialReplyFocus: String?
    /// Worker whose action list is open.
    var actionMenuWorkerID: String?
    /// The one worker the developer has asked to stop and not yet confirmed.
    var stopWorkerCandidate: StopWorkerCandidate?
    /// How pending decisions are shown. The side panel is the default; the PiP stack is the
    /// alternative, chosen from the worker pane's menu.
    var attentionPresentation = AttentionPresentation.drawer
    /// The side panel was closed by the developer. A deliberate Next request or View request, a
    /// change of presentation, or a newly arrived request shows it again.
    var drawerClosed = false
    /// Pinned, the side panel takes its own width beside the wall or focused worker. Unpinned, it
    /// lies over them at the same edge and they keep their size.
    var drawerPinned = true
    /// When set, following a request into another run records where to return to.
    var offersReturnNavigation = false
    var returnTarget: ReturnTarget?
    /// The live app shows the PiP presentation in its own floating window. Fixtures leave this
    /// off and keep the PiP inside the cockpit window, where it is deterministic to capture.
    var floatsPiP = false
    /// A deliberate request to type a reply in the floating window. The window's own view moves
    /// its keyboard focus there and clears this. Arrival of a request never sets it.
    var floatingReplyFocus: String?
    /// Brings the floating window forward so it can take the keyboard. Set by its controller.
    var bringFloatingPanelForward: (() -> Void)?
    /// Where the cockpit's workspace is on screen, for the floating window to sit over it. A
    /// constant reference, so it is not observed: the probe and the floating window's controller
    /// read and call it directly.
    let workspace = WorkspaceAnchor()

    /// True when the PiP presentation is shown in the floating window.
    var usesFloatingPanel: Bool { floatsPiP && attentionPresentation == .pip }

    /// The live app leaves a request out of the attention surfaces while its waiting console is
    /// already in view. Fixtures leave this off, so each preview shows the state it is named for.
    var suppressesVisibleSources = false
    /// Consoles whose tile is at least half inside the worker viewport right now, as
    /// `ConsoleVisibility.key(variant, workerID)`. Reported by the tiles themselves as they are
    /// laid out, scrolled, zoomed or removed with a collapsed group.
    var visibleConsoles = Set<String>()
    /// The cockpit window is in front of the developer: this app is active and the window is
    /// neither minimized nor fully covered. Reported by WindowAttentionProbe.
    var cockpitWindowAttended = false
    /// Requests the developer asked for by View request or Next request. They are shown even
    /// while their console is in view, until answered or closed.
    var surfacedRequests = Set<String>()
    /// The request Next request or View request last brought forward, by request ID, inline or
    /// in Attention. Pressing Next request again moves past it, so a choice-only request, whose
    /// reply has no text field to hold focus, still advances. Cleared when the developer picks
    /// another request by hand or it is no longer pending.
    var reachedRequestID: String?
    /// Worker whose source inspector is open. The console showing that worker presents it; the
    /// cockpit page starts and abandons the reading as this changes.
    var sourceInspectorWorkerID: String?
    /// Worker whose provider-session panel is open. The console showing that worker presents it;
    /// the cockpit page starts and abandons the reading as this changes.
    var providerSessionWorkerID: String?
    /// Worker whose input-request panel is open. The console showing that worker presents it; the
    /// cockpit page starts and abandons the reading as this changes.
    var elicitationWorkerID: String?

    /// Opens a worker's source inspector on its console, once the menu or list that asked for it
    /// has closed and, after a reveal, once that console is in place.
    func presentSource(of workerID: String, after delay: Duration = .milliseconds(120)) {
        Task {
            try? await Task.sleep(for: delay)
            sourceInspectorWorkerID = workerID
        }
    }

    /// Opens a worker's provider-session panel on its console, once the menu that asked for it
    /// has closed.
    func presentProviderSession(of workerID: String, after delay: Duration = .milliseconds(120)) {
        Task {
            try? await Task.sleep(for: delay)
            providerSessionWorkerID = workerID
        }
    }

    /// Opens a worker's input-request panel on its console, once the menu that asked for it has
    /// closed.
    func presentElicitations(of workerID: String, after delay: Duration = .milliseconds(120)) {
        Task {
            try? await Task.sleep(for: delay)
            elicitationWorkerID = workerID
        }
    }

    /// Source access for a compact request surface (the PiP, in the window or floating). Its
    /// action shows the asking worker's console and opens the inspector there.
    func sourcePointer(for request: RequestPresentation, intents: ConsoleSourceIntents?,
                       reveal: @escaping () -> Void) -> ConsoleSourceAccess? {
        guard let session = request.workerSession, intents != nil else { return nil }
        return ConsoleSourceAccess(workerName: request.workerName, client: request.client, session: session,
                                   open: { [weak self] in
                                       reveal()
                                       self?.presentSource(of: request.workerID, after: .milliseconds(400))
                                   })
    }

    /// Shows this request in the attention surfaces, picked by hand (Also pending, the stack's
    /// next card or its position). The next Next request starts from it.
    func show(requestID: String) {
        activeRequestID = requestID
        reachedRequestID = nil
    }

    /// Shows the worker that raised a request: zooms it in the selected run, or selects its run
    /// and zooms it there. The in-window surfaces and the floating window both use this.
    func reveal(_ request: RequestPresentation, from run: RunContent?, selectRun: (String) -> Void) {
        let target = request.workerIsCoordinator ? nil : request.workerID
        shellPlace = LiveShell.wall
        if request.runID == run?.id {
            zoomedRemoteWorkerID = nil
            zoomedWorkerID = target
            returnFocusWorkerID = request.workerID
        } else {
            if offersReturnNavigation, let run {
                let zoomed = run.wall.workers.first { $0.id == zoomedWorkerID }
                let origin = zoomed ?? run.wall.workers.first { $0.id == returnFocusWorkerID }
                returnTarget = ReturnTarget(runID: run.id, runTitle: run.title,
                                            workerID: zoomed?.id, workerName: origin?.name,
                                            requestLabel: "\(request.workerName) · \(request.shortID)")
            }
            zoomAfterSelection = target
            selectRun(request.runID)
        }
    }
}

extension WorkspacePresentation {
    /// The request answered inline in the focused worker, if there is one: that worker's first
    /// pending request. Its other pending requests are answered from Attention.
    @MainActor func inlineRequestID(_ ui: CockpitPresentationState) -> String? {
        guard let id = ui.zoomedWorkerID else { return nil }
        return selected?.wall.workers.first { $0.id == id }?.request?.id
    }

    /// The inline request while its form is actually in front of the developer. The focused
    /// worker's inline prompt answers its request only while the developer can see it. When the
    /// PiP floats and the cockpit is behind another app, minimized or showing the new-run form,
    /// that request joins the queue so the floating window can carry it. Back in an attended
    /// cockpit it leaves the queue again, and the inline prompt is the one field. The side panel
    /// and the fixtures render in the cockpit window itself, beside the inline prompt, so there
    /// the inline request always stays out.
    @MainActor func shownInlineRequestID(_ ui: CockpitPresentationState) -> String? {
        let inlineIsOutOfSight = ui.usesFloatingPanel && ui.suppressesVisibleSources
            && (!ui.cockpitWindowAttended || ui.composingRun || ui.wallHidden)
        return inlineIsOutOfSight ? nil : inlineRequestID(ui)
    }

    /// Pending requests for the attention surfaces, oldest first: every run's requests, by request
    /// ID, without the ones the developer hid and without the one answered inline in the focused
    /// worker, so each request has exactly one reply field. A second request from the focused or a
    /// visible worker stays in, because no console shows it. The side panel, the in-window PiP and
    /// the floating window all read this one queue.
    @MainActor func attentionQueue(_ ui: CockpitPresentationState) -> [RequestPresentation] {
        let inline = shownInlineRequestID(ui)
        return pending.filter { request in
            !ui.dismissedRequests.contains(request.id) && request.id != inline
                && (ui.surfacedRequests.contains(request.id) || !isSourceInView(request, ui))
        }
    }

    /// The explicit Next request step for the current presentation state.
    @MainActor func attentionNavigation(_ ui: CockpitPresentationState, answering: String?) -> AttentionNavigation {
        AttentionNavigation(order: pending.map(\.id), inline: shownInlineRequestID(ui),
                            dismissed: ui.dismissedRequests, active: ui.activeRequestID,
                            current: answering ?? ui.reachedRequestID)
    }

    /// The request a worker's console marks: its first pending one. A console shows exactly one
    /// request, so only that request ID counts as already in view.
    @MainActor func shownRequestID(ofWorker workerID: String) -> String? {
        guard let run = selected else { return nil }
        if run.coordinator?.id == workerID { return run.coordinator?.request?.id }
        return run.wall.workers.first { $0.id == workerID }?.request?.id
    }

    /// True when the console that raised this request is already in front of the developer and
    /// shows this very request, so surfacing it again would repeat what its highlighted console
    /// shows. That needs all of: the live rule is on; the cockpit window is attended; the request
    /// belongs to the selected run and the run is showing; the request is the one its worker's
    /// console marks (decided by request ID, never by worker); and the worker's tile is inside the
    /// worker viewport (the coordinator's console is always in the pane). A request from another
    /// run, a worker's further request, a worker scrolled away or inside a collapsed group, or a
    /// cockpit that is behind another app or minimized is not in view.
    @MainActor func isSourceInView(_ request: RequestPresentation, _ ui: CockpitPresentationState) -> Bool {
        guard ui.suppressesVisibleSources, ui.cockpitWindowAttended, !ui.composingRun, !ui.wallHidden,
              request.runID == selected?.id,
              shownRequestID(ofWorker: request.workerID) == request.id else { return false }
        if request.workerIsCoordinator { return true }
        return ui.visibleConsoles.contains(ConsoleVisibility.key(.wall, request.workerID))
            || ui.visibleConsoles.contains(ConsoleVisibility.key(.focused, request.workerID))
    }
}

/// One step of Next request, as plain values so it can be exercised without a window. It walks
/// every pending request by ID in the cockpit's stable order, including those left out of the
/// attention surfaces because their console is in view, and the focused worker's inline request,
/// which is reached in its own form. Requests the developer hid are skipped until none is left.
struct AttentionNavigation: Equatable {
    /// Every pending request ID, oldest first, across runs.
    let order: [String]
    /// The request answered inline in the focused worker and shown there now. Nil otherwise.
    let inline: String?
    let dismissed: Set<String>
    /// The request the attention surfaces show.
    let active: String?
    /// The request the developer is answering or last reached: pressing again moves past it.
    let current: String?

    enum Target: Equatable {
        /// Show this request in Attention and move to its reply.
        case attention(String)
        /// Move to the focused worker's inline form for this request.
        case inline(String)
        case none
    }

    /// The requests Next request steps through, and whether reaching them restores hidden ones:
    /// once every request Attention could show is hidden, they all come back.
    var candidates: (ids: [String], restoresDismissed: Bool) {
        let open = order.filter { !dismissed.contains($0) }
        let restores = !open.contains { $0 != inline } && order.contains { $0 != inline && dismissed.contains($0) }
        return restores ? (order, true) : (open, false)
    }

    var target: Target {
        let ids = candidates.ids
        guard !ids.isEmpty else { return .none }
        let id: String
        if let current, let index = ids.firstIndex(of: current) {
            // Pressing it again on the request already being answered moves to the next one.
            id = ids.count > 1 ? ids[(index + 1) % ids.count] : current
        } else if let active, active != inline, ids.contains(active) {
            id = active
        } else {
            // The first request Attention can show; the inline one only when it is the only one.
            id = ids.first { $0 != inline } ?? ids[0]
        }
        return id == inline ? .inline(id) : .attention(id)
    }
}

/// Names for the worker viewport and the consoles reported inside it.
enum ConsoleVisibility {
    /// Coordinate space of the clipped region that shows worker consoles: the wall's scroll view,
    /// or the focused worker's area.
    static let viewport = "workerViewport"
    /// Share of a tile's area that must be inside the viewport for it to count as in view.
    static let threshold: CGFloat = 0.5

    static func key(_ variant: WorkerTile.Variant, _ workerID: String) -> String {
        (variant == .focused ? "focused:" : "wall:") + workerID
    }
}

/// The worker named in a stop confirmation.
struct StopWorkerCandidate: Equatable {
    let id: String
    let name: String
}

/// The whole navigation model, supplied by a page that owns more destinations than the live
/// cockpit has (the design preview). Production never supplies this and builds its own rows.
struct FixtureNavigation {
    var groups: [NavigationGroup] = []
    var footer: [NavigationItem] = []
}

/// Title-bar content shared by every page in the window: the navigation toggle, wordmark and
/// breadcrumb at the leading edge, then optional search, an optional accessory and the service state.
struct WorkspaceToolbar: ToolbarContent {
    @Binding var sidebarExpanded: Bool
    let crumbs: [String]
    let connection: ServiceConnection.State
    /// The headless host whose service is in use. Nil for this Mac's.
    var serviceHost: String? = nil
    /// Workspace search is offered only where a search action exists.
    var search: (@MainActor () -> Void)? = nil
    var accessory: AnyView? = nil
    /// What plugins place in the title bar beside the service state (ShellWindowSurfaces.swift).
    /// Each is absent while it has nothing to show.
    var pluginItems: [WindowToolbarItem] = []
    /// The redesigned shell's wordmark and breadcrumb, in place of the ones drawn here.
    var title: AnyView? = nil
    /// The plugins' readouts after the service state (`WindowSurfaces.titleBarReadouts`), one per
    /// position; nil leaves a position empty. Each is its own toolbar item, so each is its own
    /// element for assistive apps.
    var readouts: [AnyView?] = []
    /// What plugins add to the toolbar (`toolbar.readouts`), between the service state and the
    /// window's own readouts. Nil when no plugin adds one, so the toolbar holds no empty item.
    var pluginReadouts: AnyView? = nil

    private func readout(_ position: Int) -> AnyView? {
        position < readouts.count ? readouts[position] : nil
    }

    /// The shell's items sit flat on the toolbar: no shared glass capsule behind them. The console
    /// display menu and the adapter notice are the console's own controls and keep their look.
    private var capsule: Visibility { title == nil ? .automatic : .hidden }

    /// The body is split in two because a toolbar builder block takes at most ten items on the
    /// Swift toolchain the release runner uses. The order on screen is leading, then trailing.
    var body: some ToolbarContent {
        leadingItems
        trailingItems
    }

    /// The navigation toggle, the title, the flexible space and the console's own controls.
    @ToolbarContentBuilder private var leadingItems: some ToolbarContent {
        ToolbarItem(placement: .navigation) {
            Button { sidebarExpanded.toggle() } label: { Image(systemName: "sidebar.left") }
                .buttonStyle(.plain)
                .help(sidebarExpanded ? "Collapse navigation" : "Expand navigation")
                .accessibilityLabel(sidebarExpanded ? "Collapse navigation" : "Expand navigation")
        }
        .sharedBackgroundVisibility(capsule)
        ToolbarItem(placement: .navigation) {
            if let title {
                title
            } else {
                HStack(spacing: 12) {
                    Text("Agent Commander").font(.system(size: 13, weight: .semibold)).foregroundStyle(Palette.foreground)
                    if !crumbs.isEmpty {
                        Hairline(vertical: true).frame(height: 18)
                        Breadcrumb(items: crumbs)
                    }
                }
                .padding(.horizontal, 6)
            }
        }
        .sharedBackgroundVisibility(capsule)
        // Flexible space keeps the breadcrumb leading and pins the service indicator to the trailing
        // edge. Without it the native toolbar packs the indicator directly after the breadcrumb.
        ToolbarSpacer(.flexible, placement: .automatic)
        if let accessory {
            ToolbarItem(placement: .primaryAction) { accessory }
        }
        if let search {
            ToolbarItem(placement: .primaryAction) {
                Button { search() } label: {
                    HStack(spacing: 9) {
                        Image(systemName: "magnifyingglass").font(.system(size: 11))
                        Text("Search workspace").font(.system(size: 12))
                        KeyCap(keys: "⌘K")
                    }
                    .foregroundStyle(Color(hex: 0xE0E1EA))
                    .padding(.horizontal, 6)
                }
                .keyboardShortcut(KeyEquivalent(CockpitShortcuts.search.key), modifiers: CockpitShortcuts.search.modifiers)
                .accessibilityLabel("Search workspace")
            }
            .sharedBackgroundVisibility(capsule)
        }
        WindowToolbarItems(items: pluginItems)
    }

    /// The service state and the redesigned shell's readouts, in their trailing order.
    @ToolbarContentBuilder private var trailingItems: some ToolbarContent {
        ToolbarItem(placement: .primaryAction) {
            ConnectionIndicator(connection: connection, host: serviceHost)
        }
        .sharedBackgroundVisibility(capsule)
        if let pluginReadouts {
            ToolbarItem(placement: .primaryAction) { pluginReadouts }
                .sharedBackgroundVisibility(capsule)
        }
        // One item per position: `WindowReadouts.titleBarLimit` of them.
        if let first = readout(0) {
            ToolbarItem(placement: .primaryAction) { first }
                .sharedBackgroundVisibility(capsule)
        }
        if let second = readout(1) {
            ToolbarItem(placement: .primaryAction) { second }
                .sharedBackgroundVisibility(capsule)
        }
        if let third = readout(2) {
            ToolbarItem(placement: .primaryAction) { third }
                .sharedBackgroundVisibility(capsule)
        }
    }
}

struct CockpitScreen: View {
    let content: WorkspacePresentation
    @Bindable var ui: CockpitPresentationState
    let actions: WorkspaceIntents
    var fixtureNavigation: FixtureNavigation? = nil
    /// What the run setup form may offer. The live app uses the local default.
    var runSetup = RunSetupCapabilities()
    /// Extra title-bar control supplied by the hosting page (the preview gallery).
    var toolbarAccessory: AnyView? = nil
    /// The redesigned shell: the mode rail, the toolbar readouts and the Needs you inbox, with
    /// the network's state. The live page supplies it. Without it the cockpit keeps the earlier
    /// navigation rail, as the design previews of the cockpit do.
    var shell: ShellContext? = nil

    @Environment(\.theme) private var theme
    @Environment(\.navigationLayout) private var navigationLayout
    @Environment(\.openSettings) private var openSettings
    /// The registry and its host, handed on to the toolbar's plugin readouts.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?
    @Environment(ContributionHost.self) private var contributionHost: ContributionHost?
    /// The window's keyboard focus: its one holder (ShellWindowFocus.swift). This is the only
    /// focus state for the workspace, what is drawn over it and the Needs you page, and its value
    /// is the leaf that has the keyboard: a pane, a reply, a remote tile, or a Needs you row or
    /// review reply field. A plugin's views bind a scope of
    /// `focus`, under the plugin's ID. The pane the keyboard returns to is ordinary state
    /// (`ui.returnFocusWorkerID`, `ui.lastPaneFocusID`), kept by `focusMoved`.
    @FocusState private var focusLeaf: WindowFocusTarget?
    private var focus: WindowFocus { WindowFocus($focusLeaf) }
    /// Counts the runs this window has shown. A return of the keyboard that was asked for in one
    /// run is dropped once another run is in front.
    @State private var runEpoch = 0
    /// The pane that has the keyboard: the coordinator or a worker, by worker ID.
    private var paneFocus: String? {
        get { focus.panes.wrappedValue }
        nonmutating set { focus.panes.wrappedValue = newValue }
    }
    /// The request whose reply field or choices have the keyboard, by request ID.
    private var replyFocus: String? {
        get { focus.replies.wrappedValue }
        nonmutating set { focus.replies.wrappedValue = newValue }
    }
    /// Keyboard focus among the wall's remote tiles, by remote worker ID.
    private var remoteFocus: String? {
        get { focus.remoteTiles.wrappedValue }
        nonmutating set { focus.remoteTiles.wrappedValue = newValue }
    }
    /// The pane that just gave up the keyboard, and when. A regrouped wall reads it to tell a
    /// tile that lost the keyboard to the regrouping from one the developer left.
    @State private var paneFocusLoss: (id: String, at: Date)?

    // MARK: Derived values

    private var isOnline: Bool { content.connection == .online }
    private var run: RunContent? { content.selected }

    private var zoomed: WorkerPresentation? {
        guard let id = ui.zoomedWorkerID else { return nil }
        return run?.wall.workers.first { $0.id == id }
    }

    /// Where the worker pane is, as far as the wall still lists it: the opened groups, then the
    /// zoomed worker. Derived on every read, so a passive update that removes a group or a worker
    /// only changes what is drawn. It never moves the keyboard.
    private func route(in run: RunContent) -> WallRoute {
        WallRoute(groups: ui.groupPath, zoomedWorkerID: ui.zoomedWorkerID).surviving(in: run.wall)
    }

    /// The group the worker pane shows, with the names of every opened group down to it.
    private struct OpenGroup {
        /// The parent, its direct children and what is under each branch child.
        let inside: GroupInside
        /// Names of the opened groups, outermost first. The last is this group's.
        let trail: [String]

        var parent: WorkerPresentation { inside.parent }
        func hasChild(_ workerID: String) -> Bool { inside.children.contains { $0.id == workerID } }
    }

    private func openGroup(in run: RunContent) -> OpenGroup? {
        let route = route(in: run)
        guard let id = route.groupID, let inside = run.wall.inside(id) else { return nil }
        let names = Dictionary(run.wall.workers.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        return OpenGroup(inside: inside, trail: route.groups.compactMap { names[$0.groupID] })
    }

    /// The ⌘[ hint for the level the pane is at: the wall, or the group it goes back to.
    private func backTitle(trail: [String]) -> String { trail.isEmpty ? "Return to wall" : "Back to group" }

    /// A request answered inline in the focused worker is left out of the PiP, so each request has
    /// exactly one reply field on screen.
    private var inlineRequestID: String? { content.inlineRequestID(ui) }

    /// What the window hands a plugin that draws over its workspace: its values, the reply
    /// context its own consoles use, and its keyboard focus with the pane the keyboard goes back
    /// to when an overlay gives it up.
    private var workspace: WindowWorkspace {
        WindowWorkspace(content: content, ui: ui, actions: actions, reply: replyContext,
                        focus: focus, returnFocus: { returnFocus(to: focusReturn()) })
    }

    /// What the system plugins draw over the workspace now: the pending request's side panel or
    /// its PiP stack, each in the split's own slot (ShellWindowOverlays.swift).
    private var overlays: WindowOverlays {
        (shell?.registry ?? .system).windowOverlays(in: workspace)
    }

    /// The worker region is open: the run lists a worker, in any state, or a remote worker is
    /// zoomed. Without either the coordinator takes the whole width.
    private var showsWorkerPane: Bool {
        WorkspaceSplitGeometry.showsWorkers(localWorkers: run?.wall.workers.count ?? 0,
                                            zoomsRemoteWorker: ui.zoomedRemoteWorkerID != nil)
    }

    /// The presentation menu's binding. Choosing a presentation shows it, even if the panel was closed.
    private var presentationChoice: Binding<AttentionPresentation> {
        Binding(get: { ui.attentionPresentation },
                set: { mode in
                    ui.attentionPresentation = mode
                    ui.drawerClosed = false
                })
    }

    private var replyContext: ReplyContext {
        ReplyContext(
            draft: { id in Binding(get: { ui.drafts[id] ?? "" }, set: { ui.drafts[id] = $0 }) },
            focus: focus.replies,
            sending: content.sending,
            isOnline: isOnline,
            send: { request in send(request) })
    }

    /// Pending requests whose worker is disconnected, across every run.
    private var disconnectedRequestIDs: [String] {
        content.pending.filter(\.isWorkerDisconnected).map(\.id)
    }

    /// Pending requests whose host link is reconnecting, across every run. Their reply stays open.
    private var heldReplyRequestIDs: [String] {
        content.pending.filter { $0.replyHeldStatement != nil }.map(\.id)
    }

    private var stopWorkerTitle: String {
        ui.stopWorkerCandidate.map { "Stop \($0.name)?" } ?? "Stop worker?"
    }

    /// Opens a worker's Source inspector. Nil when the service offers no source. The closure is
    /// typed as main-actor where it is written, so it is never converted from an unisolated one.
    private var openSource: (@MainActor (_ workerID: String) -> Void)? {
        guard actions.source != nil else { return nil }
        let present: @MainActor (String) -> Void = { workerID in ui.presentSource(of: workerID) }
        return present
    }

    /// What a console's background stack may do here: go to a worker of the selected run, and
    /// open a pending request where it is answered. Offline, the stack draws no spinner or timer.
    private var backgroundWork: BackgroundWorkAccess {
        let openWorker: @MainActor (String) -> Void = { workerID in
            ui.zoomedRemoteWorkerID = nil
            ui.zoomedWorkerID = workerID
            ui.returnFocusWorkerID = workerID
        }
        let openRequest: @MainActor (String) -> Void = { requestID in
            if let request = content.pending.first(where: { $0.id == requestID }) { open(request) }
        }
        return BackgroundWorkAccess(isConnected: isOnline, openWorker: openWorker, openRequest: openRequest)
    }

    // MARK: Body

    var body: some View {
        reactions
            // A project that left the list (another service, a folder the service dropped) leaves
            // the window on the wall, so the place and what is drawn agree.
            .onChange(of: content.projects.map(\.key)) { _, keys in
                if let key = LiveShell.projectKey(of: ui.shellPlace), !keys.contains(key) { ui.shellPlace = LiveShell.wall }
            }
            .modifier(FolderPathPrompt(ui: ui, open: { openTypedFolder() }))
    }

    private var reactions: some View {
        // Reactions to data sit apart from the window chrome, which keeps each expression small
        // enough for the type checker.
        chrome
            .consoleRecordAccess(actions, openSource: openSource)
            .environment(\.backgroundWork, backgroundWork)
            .onChange(of: run?.id) { _, _ in runChanged() }
            // Another service: the run form closes and its fields go, before anything is sent.
            .onChange(of: activeEndpoint) { _, _ in ui.serviceEndpointChanged() }
            // A key command is run here, where the page's values are current.
            .onChange(of: ui.keyCommandCount) { _, _ in if let command = ui.keyCommand { perform(command) } }
            .onChange(of: focusLeaf) { old, leaf in focusMoved(from: old, to: leaf) }
            .onChange(of: content.pending.map(\.id)) { old, new in pendingChanged(from: old, to: new) }
            .onChange(of: disconnectedRequestIDs) { old, new in disconnectedRequestsChanged(from: old, to: new) }
            .onChange(of: heldReplyRequestIDs) { old, new in heldReplyRequestsChanged(from: old, to: new) }
            // One inspector at a time. Opening it on a worker starts that worker's reading, and
            // closing it or moving to another worker abandons the one in flight.
            .onChange(of: ui.sourceInspectorWorkerID) { _, workerID in actions.source?.inspect(workerID) }
            // The same for the provider-session panel: one worker at a time, read while it is open.
            .onChange(of: ui.providerSessionWorkerID) { _, workerID in actions.providerSession?.inspect(workerID) }
            // And for input requests: read on opening and while open, dropped on closing.
            .onChange(of: ui.elicitationWorkerID) { _, workerID in actions.elicitations?.inspect(workerID) }
            .onAppear { seedFocus() }
    }

    /// The window's frame: the redesigned shell when the page supplies one, otherwise the
    /// earlier navigation rail.
    private var frame: AnyView {
        guard let shell else {
            return AnyView(CockpitShell {
                self.navigation
            } banners: {
                banners
            } canvas: {
                canvas
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    // The workspace the floating PiP sits over.
                    .background { WorkspaceScreenProbe(anchor: ui.workspace) }
            })
        }
        // The plugins' environment values and sheets go around the shell, in registration order.
        let liveNavigation = shellNavigation(shell)
        let added = surfaces(shell, liveNavigation)
        return shellFrame(shell, liveNavigation, added).windowSurfaces(added)
    }

    /// What the system plugins add to this window around its pages: title-bar items, readouts,
    /// sheets and environment values, each built by its plugin from its own session.
    private func surfaces(_ shell: ShellContext, _ navigation: CommanderNavigation) -> WindowSurfaces {
        shell.registry.windowSurfaces(in: .window(sessions: shell.sessions, theme: theme, now: shell.now,
                                                  go: { show(place: $0) },
                                                  profileInSidebar: sidebarHoldsProfile(navigation),
                                                  plugins: { pluginsContext(shell) }))
    }

    private var chrome: some View {
        let shellNavigation = shell.map { self.shellNavigation($0) }
        return frame
        .background { shortcuts }
        .background { WindowAttentionProbe { attended in ui.cockpitWindowAttended = attended } }
        .toolbar {
            if let shell, let shellNavigation {
                if shell.chrome == .hosted {
                    let added = surfaces(shell, shellNavigation)
                    WorkspaceToolbar(sidebarExpanded: Binding(get: { !ui.contextListHidden },
                                                              set: { ui.contextListHidden = !$0 }),
                                     crumbs: [], connection: content.connection,
                                     serviceHost: shell.sessions.hosts?.serviceName,
                                     search: actions.searchWorkspace, accessory: toolbarAccessory,
                                     // The plugins' own items, each built from its window session.
                                     pluginItems: added.toolbar,
                                     // Toolbar items don't inherit the window's theme, so it is handed on.
                                     title: AnyView(ShellToolbarTitle(crumbs: shellCrumbs(shellNavigation))
                                        .environment(\.theme, theme)),
                                     // A readout keeps its position; one that doesn't show leaves it empty.
                                     readouts: added.titleBarReadouts.map { $0.isShown() ? $0.content() : nil },
                                     pluginReadouts: pluginReadouts)
                }
            } else {
                WorkspaceToolbar(sidebarExpanded: $ui.sidebarExpanded, crumbs: crumbs, connection: content.connection,
                                 search: actions.searchWorkspace, accessory: toolbarAccessory)
            }
        }
        .toolbar(removing: .title)
        .toolbarBackground(.hidden, for: .windowToolbar)
        .alert("Stop this run?", isPresented: $ui.showingStopConfirmation, presenting: run) { run in
            Button("Stop run", role: .destructive) { actions.stopRun(run.id) }
            Button("Cancel", role: .cancel) {}
        } message: { run in
            Text("Stop delegation and cancel the managed agents in “\(run.title)”.")
        }
        .alert(stopWorkerTitle,
               isPresented: Binding(get: { ui.stopWorkerCandidate != nil },
                                    set: { if !$0 { ui.stopWorkerCandidate = nil } }),
               presenting: ui.stopWorkerCandidate) { candidate in
            Button("Stop worker", role: .destructive) { actions.stopWorker?(candidate.id) }
            Button("Cancel", role: .cancel) {}
        } message: { candidate in
            Text("This stops only “\(candidate.name)”. The run, its coordinator and the other workers keep going.")
        }
    }

    // MARK: Navigation

    private var navigation: some View {
        NavigationRail(groups: navigationGroups, footer: navigationFooter, expanded: ui.sidebarExpanded)
            .popover(isPresented: $ui.showingRunChooser, arrowEdge: .trailing) {
                RunChooser(runs: content.runs, selected: run?.id) { id in
                    ui.showingRunChooser = false
                    ui.composingRun = false
                    actions.selectRun(id)
                }
            }
    }

    // MARK: Shell (the redesigned main window)

    /// The inbox as the navigation counts it: what waits now, without rows showing an outcome.
    private func shellNavigation(_ shell: ShellContext) -> CommanderNavigation {
        let inbox = LiveShell.inbox(pending: content.pending, network: shell.sessions.network, now: shell.now ?? Date(),
                                    decided: ui.needsYouDecided, harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
                                    extra: shell.sessions.plugins?.hooks.inboxItems(now: shell.now ?? Date()) ?? [])
        var navigation = LiveShell.navigation(runs: content.runs, openRunPath: run?.path, composing: ui.composingRun,
                                    place: ui.shellPlace, needsYou: inbox.pendingCount, network: shell.sessions.network,
                                    isOnline: isOnline, showsHosts: shell.sessions.hosts != nil,
                                    serviceHost: shell.sessions.hosts?.serviceName,
                                    harnesses: shell.sessions.harnesses?.tally ?? HarnessTally(),
                                    plugins: shell.sessions.plugins?.tally ?? PluginTally(),
                                    // Without a project list (a fixture) the group is the runs' directories.
                                    projects: content.projects.isEmpty ? nil : content.projects,
                                    openRunID: run?.id, canOpenFolder: actions.openProject != nil,
                                    inputs: shell.sessions.navigationInputs,
                                    registry: shell.registry)
        navigation.collapsed = ui.foldedNavigationGroups
        // The line under a pinned inbox: where its requests come from.
        navigation.inbox?.summary = inbox.summary
        return navigation
    }

    /// The sidebar's footer holds the person and their presence, so the toolbar leaves them out.
    private func sidebarHoldsProfile(_ navigation: CommanderNavigation) -> Bool {
        ShellLayoutNavigation.holdsProfile(navigationLayout, navigation, showsList: !ui.contextListHidden)
    }

    /// Back from a run's wall to its project. Nil where the window lists no projects (a fixture
    /// without the shell), and the run header then names the project as plain text.
    private var backToProject: (() -> Void)? {
        guard shell != nil, let project = content.selectedProject else { return nil }
        let key = project.key
        return { ui.showProject(key) }
    }

    /// The project whose overview is showing. Nil on the wall and in the new-run form.
    private var shownProject: ProjectEntry? {
        guard shell != nil else { return nil }
        return LiveShell.shownProject(place: ui.shellPlace, composing: ui.composingRun, in: content.projects)
    }

    /// On the wall the breadcrumb is the cockpit's own: project, run, then the zoomed worker. A
    /// project's overview reads as its place: "Agents › Projects › Relay".
    private func shellCrumbs(_ navigation: CommanderNavigation) -> [String] {
        guard LiveShell.showsWall(navigation.selection), shownProject == nil else { return navigation.crumbs }
        // With no run open the wall has no crumbs of its own, so the place says where this is.
        if crumbs.isEmpty {
            let mode = navigation.modes.first { $0.id == navigation.selectedModeID }?.title
            return [mode, navigation.place(LiveShell.wall)?.title].compactMap { $0 }
        }
        return crumbs
    }

    /// The plugins' readouts as an item of the window's toolbar. The shell's own band draws them
    /// in `shellFrame`; a hosted shell draws no band, so they are handed to the toolbar here.
    private var pluginReadouts: AnyView? {
        guard let registry = contributions?.registry, ContributedToolbarReadouts.shows(in: registry) else { return nil }
        // Toolbar items don't inherit the window's theme, so it is handed on, and the registry
        // and its host with it.
        return AnyView(ContributedToolbarReadouts()
            .environment(contributions)
            .environment(contributionHost)
            .environment(\.theme, theme))
    }

    private func shellFrame(_ shell: ShellContext, _ navigation: CommanderNavigation,
                            _ surfaces: WindowSurfaces) -> some View {
        ShellTemplate(chrome: shell.chrome) {
            // The modes' keys are bound once, with the window's other shortcuts.
            ShellLayoutNavigation(navigation: navigation, keys: .window, showsList: !ui.contextListHidden,
                                  brand: ShellBrand(connection: content.connection, host: shell.sessions.hosts?.serviceName)) { action in
                act(action, in: navigation, shell)
            }
            .popover(isPresented: $ui.showingRunChooser, arrowEdge: .trailing) {
                RunChooser(runs: content.runs, selected: run?.id) { id in
                    ui.showingRunChooser = false
                    ui.composingRun = false
                    ui.shellPlace = LiveShell.wall
                    actions.selectRun(id)
                }
            }
        } toolbarLeading: {
            ShellToolbarTitle(crumbs: shellCrumbs(navigation))
        } toolbarTrailing: {
            HStack(spacing: Space.m) {
                ConnectionIndicator(connection: content.connection, host: shell.sessions.hosts?.serviceName)
                // What third-party plugins add to the toolbar, before the system plugins' readouts.
                ContributedToolbarReadouts()
                ForEach(surfaces.readouts) { $0.strip() }
            }
        } canvas: {
            VStack(spacing: 0) {
                banners
                shellCanvas(shell, navigation).frame(maxWidth: .infinity, maxHeight: .infinity)
                    // The workspace the floating PiP sits over, on every place the canvas shows.
                    .background { WorkspaceScreenProbe(anchor: ui.workspace) }
                AppVersionFooter()
            }
        }
    }

    /// The page for the selected place. The registry resolves the place to the page its system
    /// plugin registered (ShellPages.swift); a place without a page shows the placeholder.
    private func shellCanvas(_ shell: ShellContext, _ navigation: CommanderNavigation) -> AnyView {
        // A contributed page binds its leaves through the window's one holder, read from the
        // environment (ShellWindowFocus.swift), so no page factory carries it.
        AnyView(shell.registry.page(for: pageContext(shell, navigation)).view
            .environment(\.windowFocus, focus))
    }

    /// What the page builders read. The pages drawn from the cockpit's own state are handed over
    /// as builders, so only the page that draws the place is made.
    private func pageContext(_ shell: ShellContext, _ navigation: CommanderNavigation) -> ShellPageContext {
        let selection = navigation.selection
        // Each builder is filed under the page its plugin contributes (SystemPluginList.swift).
        let cockpit = CockpitPages.window(
            // The coordinator wall, the new-run form or the empty state.
            wall: { AnyView(canvas) },
            // The overview of the project the window shows. Nil on the wall of one of its runs.
            project: { shownProject.map { AnyView(projectPage($0, shell)) } },
            // The inbox, with the drafts, outcomes and review the window keeps for it.
            needsYou: {
                AnyView(LiveNeedsYouPage(pending: content.pending, network: shell.sessions.network, decided: ui.needsYouDecided,
                                         failures: ui.needsYouFailures, harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
                                         // Operations a plugin's hook blocked, listed by the plugins' own model.
                                         extra: { shell.sessions.plugins?.hooks.inboxItems(now: $0) ?? [] }, now: shell.now,
                                         decide: { inbox, id, decision in decide(id, decision, in: inbox, shell) },
                                         open: { id in openFromInbox(id, shell) },
                                         reply: { id in
                                             // A signed-out harness's one answer opens its own sign-in.
                                             if let harness = HarnessAlert.harnessID(inboxID: id) {
                                                 shell.sessions.harnesses?.actions.signIn(harness)
                                             } else {
                                                 openFromInbox(id, shell)
                                             }
                                         },
                                         // The inbox's rows and review reply bind this window's focus.
                                         focus: focus,
                                         review: needsYouReview(shell)))
            },
            // What the Preferences page reads: the window's choices, and the way to change them.
            preferences: {
                PreferencesContext(projectName: run?.project ?? "", retention: "", retentionOptions: [],
                                   showsSystemAppearance: false, presentation: ui.attentionPresentation,
                                   choosePresentation: { mode in presentationChoice.wrappedValue = mode },
                                   chooseTheme: { id in ThemeChoice.select(id) },
                                   chooseLayout: { id in LayoutChoice.select(id) },
                                   presentations: AttentionPresentationMenu.options, showsRecording: false,
                                   openAppSettings: { openSettings() })
            },
            plugins: {
                AnyView(PluginsPage(place: selection, crumbs: navigation.crumbs,
                                    context: pluginsContext(shell), shown: $ui.pluginShown,
                                    openPanel: { place in show(place: place) }))
            })
        return ShellPageContext(place: selection, crumbs: navigation.crumbs, title: navigation.selectedPlace?.title ?? "",
                                shell: shell, show: { place in show(place: place) }, cockpit: cockpit)
    }

    /// A project's overview, from the service's catalog and runs: its folder, the coordinators
    /// running in it and the runs that ended. A run opens by its exact ID.
    private func projectPage(_ project: ProjectEntry, _ shell: ShellContext) -> some View {
        let runs = content.runs(in: project)
        // A headless host's path is shown as it is: this Mac's home folder says nothing about it.
        let path = shell.sessions.hosts?.serviceName == nil ? PathDisplay.abbreviated(project.path) : project.path
        return ProjectPage(name: project.name, path: path, runs: runs.active, history: runs.earlier,
                           openRun: { run in openRun(run.id) },
                           openWorker: { run, worker in openRun(run.id, worker: worker.id) },
                           startCoordinator: { startComposing(in: project) },
                           canStart: isOnline)
            .id(project.key)
    }

    /// The plugins as the page shows them, with the cockpit's own checkouts offered first in the
    /// grant form. Where nothing reports plugins, the mode says so and offers no action.
    private func pluginsContext(_ shell: ShellContext) -> PluginsContext {
        guard var context = shell.sessions.plugins else {
            var missing = PluginsContext()
            missing.link = .unavailable
            return missing
        }
        var seen = Set<String>()
        let known = content.runs.filter { seen.insert($0.path).inserted }.map { PluginProject(path: $0.path, name: $0.project) }
        context.projects = PluginProject.choices(known: known, plugins: context.plugins)
        return context
    }

    /// What the run form offers: the caller's capabilities, with the harnesses the Harnesses mode
    /// reports. A harness that isn't signed in is off in the form until the list says otherwise.
    private var liveRunSetup: RunSetupCapabilities {
        var setup = runSetup
        if setup.harnesses == nil { setup.harnesses = shell?.sessions.harnesses?.runHarnesses }
        // On a headless host's service the run is on that host, and so is its directory.
        if let host = shell?.sessions.hosts?.serviceName {
            setup.typedDirectoryHost = host
            setup.localHostName = host
        }
        return setup
    }

    /// Routes one navigation action. The navigation value itself is rebuilt from state.
    private func act(_ action: CommanderNavigationAction, in navigation: CommanderNavigation, _ shell: ShellContext) {
        switch action {
        case .select(let id):
            unfoldNavigationGroup(of: id, in: navigation)
            show(place: id, from: navigation)
        case .selectMode:
            var next = navigation
            next.apply(action)
            // A mode's key opens its first place, so a folded group that holds it opens too.
            unfoldNavigationGroup(of: next.selection, in: navigation)
            if next.selection != navigation.selection { show(place: next.selection, from: navigation) }
        case .setPresence(let choice):
            shell.sessions.pickProfileChoice(choice)
        case .share(let id):
            guard let key = LiveShell.projectKey(of: id), let name = navigation.place(id)?.title else { return }
            // A recorded project shares its folder; a row grouped by directory is keyed by it.
            let path = content.project(key)?.path ?? key
            MultiplayerShareLauncher.action(.repo(path: path, name: name))?()
        case .toggleGroup(let id):
            guard navigation.groups.contains(where: { $0.id == id && $0.isCollapsible }) else { return }
            if ui.foldedNavigationGroups.contains(id) {
                ui.foldedNavigationGroups.remove(id)
            } else {
                ui.foldedNavigationGroups.insert(id)
            }
        }
    }

    /// Opens the folded group that holds a place, so the place chosen is a row that shows.
    private func unfoldNavigationGroup(of place: String, in navigation: CommanderNavigation) {
        guard let group = navigation.groups.first(where: { $0.placeIDs.contains(place) }) else { return }
        ui.foldedNavigationGroups.remove(group.id)
    }

    /// Goes to a place. Runs shows the wall, and offers the run chooser when the wall is already
    /// showing; a project opens its overview, and its newest run when the overview is already
    /// showing; New run opens the form; Open folder records a folder and changes no place itself.
    func show(place id: String, from navigation: CommanderNavigation? = nil) {
        if id == LiveShell.wall {
            if let navigation, LiveShell.showsWall(navigation.selection), shownProject == nil, !ui.composingRun,
               !content.runs.isEmpty {
                ui.showingRunChooser.toggle()
            }
            ui.composingRun = false
            ui.shellPlace = LiveShell.wall
        } else if id == LiveShell.newRun {
            // No run can start while the service is offline; the row and ⌘N are both off.
            guard isOnline else { return }
            // From a project's overview the form is that project's, and Cancel returns to it.
            let project = shownProject
            if project == nil { ui.shellPlace = LiveShell.wall }
            startComposing(in: project)
        } else if id == LiveShell.openFolder {
            openFolder()
        } else if let key = LiveShell.projectKey(of: id) {
            if let project = content.project(key) {
                // The row of the overview already showing goes on to the project's newest run.
                if shownProject?.key == key, let latest = project.runIDs.last {
                    openRun(latest)
                } else {
                    ui.showProject(key)
                }
            } else {
                // No project list (a fixture): the row is a directory and opens its newest run.
                ui.shellPlace = LiveShell.wall
                ui.composingRun = false
                if let latest = content.runs.last(where: { $0.path == key }) { actions.selectRun(latest.id) }
            }
        } else {
            ui.composingRun = false
            ui.shellPlace = id
        }
    }

    /// A worker's request chosen in Needs you is answered where it always is: the wall comes
    /// back and the request opens exactly as Next request opens it. A network request opens on
    /// its page: an approval in Approvals with its review beside it, an access request in
    /// Approvals, a friend request in People.
    private func openFromInbox(_ id: String, _ shell: ShellContext) {
        if let harness = HarnessAlert.harnessID(inboxID: id) {
            // A signed-out harness opens in the Harnesses mode, shown in the inspector.
            ui.harnessShown = harness
            show(place: HarnessPlace.signIn)
            return
        }
        if let link = NetworkDeepLink(inboxID: id) {
            shell.sessions.networkActions.openLink(link)
            show(place: link.place)
            return
        }
        if let plugin = shell.sessions.plugins?.hooks.plugin(ofInboxID: id) {
            // A blocked operation opens its plugin, where its hooks are.
            ui.pluginShown = plugin
            show(place: PluginPlace.installed)
            return
        }
        guard let request = content.pending.first(where: { $0.id == id }) else { return }
        ui.composingRun = false
        ui.shellPlace = LiveShell.wall
        open(request)
    }

    /// What Needs you needs to open a request in place. The state is the window's own; every
    /// intent goes to the action that already owns it. While the service is still connecting, a
    /// linked request that isn't listed reads as being looked for, never as missing.
    private func needsYouReview(_ shell: ShellContext) -> NeedsYouReviewContext {
        var state = ui.needsYouReview
        if content.connection == .connecting { state.isSettled = false }
        let id = state.selectedID
        return NeedsYouReviewContext(
            state: state,
            detail: id.flatMap { LiveShell.detail(for: $0, pending: content.pending, network: shell.sessions.network,
                                                  harnessAlerts: shell.sessions.harnesses?.alerts ?? [],
                                                  extra: { shell.sessions.plugins?.hooks.detail(for: $0) }) },
            now: shell.now ?? Date(),
            // The request's one draft, by its ID: the same text the Attention surfaces hold.
            draft: Binding(get: { id.flatMap { ui.drafts[$0] } ?? "" }, set: { if let id { ui.drafts[id] = $0 } }),
            // A worker's reply in flight, or a network answer on its way through the network's actions.
            isSending: id.map { content.sending.contains($0) || ui.needsYouRunning.contains($0) } ?? false,
            isOnline: isOnline,
            open: { ui.needsYouReview.open($0) },
            close: { rows in ui.needsYouReview.close(rows: rows) },
            setMode: { ui.needsYouReview.setMode($0) },
            copy: { copy($0) },
            answer: { id, text in answerFromReview(id, text) },
            openSource: { openFromInbox($0, shell) },
            remember: { ui.needsYouReview = $0 })
    }

    /// A worker's answer from the review: the text as written, or a choice's exact ID, through the
    /// cockpit's one reply action. The model checks who answers the request at the moment of
    /// sending. An accepted answer stays readable in the review; a refused one keeps the draft and
    /// says so on the request.
    private func answerFromReview(_ id: String, _ text: String) {
        guard let request = content.pending.first(where: { $0.id == id }), !request.isWorkerDisconnected,
              !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, !content.sending.contains(id) else { return }
        ui.needsYouFailures[id] = nil
        Task {
            if await actions.reply(id, text) {
                ui.drafts[id] = nil
                ui.needsYouReview.recordAnswer(id, .replied(text))
            } else {
                ui.needsYouFailures[id] = "The reply wasn’t accepted, so \(request.workerName) still waits. Your answer is kept here. Send it again."
            }
        }
    }

    /// One answer to a network request. The network model does the work and says how it ended
    /// for this request alone: the row shows the outcome for a moment and then leaves, or says
    /// why the answer didn't go through and keeps its answers.
    private func decide(_ id: String, _ decision: NeedsYouDecision, in inbox: NeedsYouInbox, _ shell: ShellContext) {
        guard var item = inbox.items.first(where: { $0.id == id }), item.isPending, !ui.needsYouRunning.contains(id) else { return }
        // A blocked operation's answers belong to the plugins' own model, which shows how each ended.
        if shell.sessions.plugins?.hooks.decide(id, decision) == true { return }
        let network = shell.sessions.network, answers = shell.sessions.networkActions.answers
        let work: @MainActor () async -> NetworkActionResult
        switch (item.kind, decision) {
        case (.networkApproval, .approved), (.networkApproval, .denied),
             (.networkApproval, .startRequested), (.networkApproval, .declined):
            // A workspace hand-off's Start and Decline take the same approve and deny calls, for this row alone.
            guard let approval = network.approvals.first(where: { LiveShell.id($0) == id }) else { return }
            let approve = decision == .approved || decision == .startRequested
            work = { await answers.decide(approval.item, approval.server, approve) }
        case (.accessRequest, .declined):
            guard let request = network.access.first(where: { LiveShell.id($0) == id }) else { return }
            work = { await answers.removeAccess(request.item, request.server, true) }
        case (.accessRequest, .inReview):
            // The grant sheet is the review. It opens beside the request in Approvals.
            guard let request = network.access.first(where: { LiveShell.id($0) == id }) else { return }
            if shell.sessions.networkActions.reviewAccess(request) { show(place: NetworkPlace.approvals) }
            return
        case (.friendRequest, .accepted), (.friendRequest, .declined):
            guard let friend = network.friendRequests.first(where: { LiveShell.id($0) == id }) else { return }
            if decision == .accepted {
                work = { await answers.acceptFriend(friend.request, friend.server) }
            } else {
                guard let decline = answers.declineFriend else { return }
                work = { await decline(friend.request, friend.server) }
            }
        default:
            return
        }
        ui.needsYouRunning.insert(id)
        ui.needsYouFailures[id] = nil
        Task {
            let result = await work()
            ui.needsYouRunning.remove(id)
            guard result.isDone else {
                ui.needsYouFailures[id] = result.reason
                return
            }
            // The network holds an answered approval or access request itself, with its outcome
            // (`ShellNetwork.answers`), so the window keeps no copy and adds no time of its own.
            guard item.kind == .friendRequest else { return }
            // A friend request leaves the network's list at once. The window shows its outcome
            // for as long as the network holds an answered row.
            item.decision = decision
            item.failure = nil
            ui.needsYouDecided.append(item)
            try? await Task.sleep(for: MultiplayerShareModel.answeredHold)
            ui.needsYouDecided.removeAll { $0.id == id }
        }
    }

    private var navigationGroups: [NavigationGroup] {
        if let fixtureNavigation { return fixtureNavigation.groups }
        let workspace = [
            NavigationItem(id: "runs", title: "Runs", mark: .symbol("square.grid.2x2"),
                           isEnabled: !content.runs.isEmpty,
                           action: { ui.showingRunChooser.toggle() }),
            NavigationItem(id: "attention", title: "Attention", mark: .symbol("bell"),
                           badge: content.pending.count, isEnabled: !content.pending.isEmpty,
                           shortcut: CockpitShortcuts.nextRequest.shortcut,
                           action: { nextRequest() })
        ]

        var seen = Set<String>()
        var projects: [NavigationItem] = []
        for summary in content.runs where seen.insert(summary.path).inserted {
            let path = summary.path
            let latest = content.runs.last { $0.path == path }?.id ?? summary.id
            projects.append(NavigationItem(
                id: "project-\(path)", title: summary.project,
                mark: .letter(String(summary.project.prefix(1)).uppercased()),
                isActive: run?.path == path && !ui.composingRun,
                share: MultiplayerShareLauncher.action(.repo(path: path, name: summary.project)),
                action: {
                    ui.composingRun = false
                    actions.selectRun(latest)
                }))
        }

        var groups = [NavigationGroup(id: "workspace", title: "Workspace", items: workspace)]
        if !projects.isEmpty { groups.append(NavigationGroup(id: "projects", title: "Projects", items: projects)) }
        return groups
    }

    private var navigationFooter: [NavigationItem] {
        if let fixtureNavigation { return fixtureNavigation.footer }
        return [NavigationItem(id: "new-run", title: "New run", mark: .symbol("plus"),
                               isActive: ui.composingRun, isEnabled: isOnline,
                               shortcut: CockpitShortcuts.newRun.shortcut,
                               action: { startComposing() })]
    }

    @ViewBuilder private var banners: some View {
        if let notice = content.notice {
            NoticeBanner(text: notice, symbol: "exclamationmark.triangle", tone: .failure,
                         actionTitle: "Dismiss") { actions.dismissNotice() }
        }
        if case .offline(let reason) = content.connection {
            NoticeBanner(text: reason, symbol: "bolt.slash", tone: .attention,
                         actionTitle: "Reconnect") { actions.reconnect() }
        }
    }

    private var crumbs: [String] {
        // The form names the project it starts the run in, before the run that happens to be open.
        if ui.composingRun {
            let project = ui.newRunDraft.project?.name ?? run?.project
            return (project.map { [$0] } ?? []) + ["New run"]
        }
        guard let run else { return [] }
        // The project's recorded name, the opened groups, then the zoomed worker, as the worker
        // pane's own crumb names them.
        return [content.selectedProject?.name ?? run.project, run.title]
            + (openGroup(in: run)?.trail ?? []) + (zoomed.map { [$0.name] } ?? [])
    }

    /// Keyboard paths that must work whichever region is showing. Native defaults from the design
    /// system: ⌘1 coordinator, ⌘] zoom, ⌘[ return, and the shell's modes on ⌥⌘1 to ⌥⌘8. The
    /// commands and their keys are the ones the system plugins register (CockpitShortcuts.swift).
    /// Each button only records its command; `perform` runs it from the page's current state, so a
    /// shortcut never acts on values captured when the window opened.
    private var shortcuts: some View {
        Group {
            // The shell's modes come before ⌘1.
            if shell != nil {
                ForEach(CockpitShortcuts.modes) { key in
                    Button(key.title) { ui.press(key.command) }.keyboardShortcut(key.shortcut)
                }
                // The window hears the mode keys itself too, before anything else can take one.
                CockpitModeKeys { ui.press($0) }
            }
            // The other commands the system plugins registered, each on its default key.
            ForEach(boundShortcuts) { key in
                Button(key.title) { ui.press(key.command) }.keyboardShortcut(key.shortcut)
            }
        }
        .opacity(0)
        .frame(width: 0, height: 0)
        .accessibilityHidden(true)
    }

    /// What each registered command does in this window, as its plugin supplies it. Read anew at
    /// every use, so a closure never holds values from when the window opened.
    private var commandActions: [CockpitCommand: CockpitCommandAction] {
        ContributionRegistry.system.commandActions(in: self)
    }

    /// The registered commands this window binds a key for. The modes are bound with the shell,
    /// beside the window's own listener, and have no action here.
    private var boundShortcuts: [CockpitShortcut] {
        let actions = commandActions
        return CockpitShortcuts.actions.filter { actions[$0.command]?.isEnabled() == true }
    }

    /// Runs a key command against what the page shows now.
    private func perform(_ command: CockpitCommand) {
        if case .mode(let index) = command {
            guard let shell else { return }
            let navigation = shellNavigation(shell)
            let modes = navigation.modeItems
            guard modes.indices.contains(index) else { return }
            act(.selectMode(modes[index].mode.id), in: navigation, shell)
            return
        }
        // A command a plugin registered: its plugin says whether this window takes it, and what it does.
        guard let action = commandActions[command], action.isEnabled() else { return }
        action.perform()
    }

    // MARK: Canvas

    @ViewBuilder private var canvas: some View {
        if ui.composingRun {
            // The closures carry this form's number. A form left from an earlier opening, or from
            // another service, can neither start a run nor change or drop the fields held now.
            let form = ui.newRunFormID
            NewRunView(connection: content.connection, draft: ui.newRunDraft, projectName: run?.project,
                       capabilities: liveRunSetup,
                       create: { path, task, title, key in
                           try requireCurrentForm(form)
                           try await actions.createRun(path, task, title, key)
                           showStartedRun(form: form)
                       },
                       // Cancel returns to where the form was opened: the wall, or the project.
                       // It also drops what was written, so the form opens clean next time.
                       cancel: { ui.finishNewRun(form: form) },
                       signIn: shell?.sessions.harnesses.map { harnesses in { id in harnesses.actions.signIn(id) } },
                       createInProject: createInProject(form: form),
                       createWithHarness: actions.createRunWithHarness.map { create in
                           { run in
                               try requireCurrentForm(form)
                               try await create(run)
                               showStartedRun(form: form)
                           }
                       },
                       keep: { ui.keepNewRunDraft($0, form: form) })
                // Fields set from outside the form (another project, a folder just opened) are read anew.
                .id(ui.newRunDraftRevision)
        } else if let run = run {
            // The coordinator is the same view with the worker region open or closed, so the first
            // worker arriving, or the last one leaving, changes its width and nothing else.
            // The split keeps a slot for each overlay: where it sits among the panes and how wide
            // it is. What shows in a slot is its plugin's.
            let shown = overlays
            CoordinatorSplit(fraction: $ui.splitFraction, showsTrailing: showsWorkerPane,
                             showsFloating: shown.floating != nil,
                             showsDrawer: shown.side != nil, drawerPinned: shown.sidePinned) {
                VStack(spacing: 0) {
                    RunHeader(run: run, canStop: run.canStop && isOnline && !content.isStopping,
                              showingDetails: $ui.showingRunDetails,
                              showRuns: { ui.showingRunChooser = true },
                              showProject: backToProject,
                              stop: { ui.showingStopConfirmation = true },
                              share: content.runs.first { $0.id == run.id }.flatMap {
                                  MultiplayerShareLauncher.action(.repo(path: $0.path, name: $0.project))
                              })
                    if let target = ui.returnTarget, target.runID != run.id {
                        Hairline()
                        ReturnStrip(target: target, goBack: { followReturn(target) },
                                    dismiss: { ui.returnTarget = nil })
                    }
                }
            } leading: {
                coordinatorPane(run)
            } trailing: {
                workerPane(run)
            } floating: {
                WindowOverlayHost(overlay: shown.floating)
            } drawer: {
                WindowOverlayHost(overlay: shown.side)
            }
            // The network's hand-offs, reviews and fan-outs are read while a run is in front,
            // with or without a wall, so their counts and pages stay current.
            .onAppear { shell?.sessions.wallActions.appeared() }
            .onDisappear { shell?.sessions.wallActions.disappeared() }
            // The last worker left: a pane that had the keyboard is gone, so it goes to the coordinator.
            .onChange(of: showsWorkerPane) { _, open in if !open { workerPaneClosed() } }
            // A worker moved into or out of a group: the keyboard stays with it.
            .onChange(of: WallFocus.placement(of: run.wall)) { old, new in wallRegrouped(from: old, to: new) }
        } else {
            emptyState
        }
    }

    private var emptyState: some View {
        VStack(alignment: .leading, spacing: 16) {
            Image(systemName: "rectangle.split.2x1").font(.system(size: 32)).foregroundStyle(Palette.working)
            Text("Open a project").font(TypeRole.pageTitle).tracking(-1.1)
            Text(actions.openProject == nil
                 ? "Choose a directory and give your coordinator a task."
                 : "Open a folder to keep it in Projects, or start a run and give your coordinator a task.")
                .font(TypeRole.body).foregroundStyle(.inkSecondary)
            HStack(spacing: 10) {
                Button { startComposing() } label: { Label("Start a run…", systemImage: "play") }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
                    .disabled(!isOnline)
                // A folder becomes a project before any run starts in it.
                if actions.openProject != nil {
                    Button { openFolder() } label: { Label("Open Folder…", systemImage: "folder.badge.plus") }
                        .buttonStyle(CapsuleButtonStyle())
                        .disabled(!isOnline || content.isOpeningProject)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func coordinatorPane(_ run: RunContent) -> some View {
        VStack(spacing: 0) {
            SectionBar {
                WallHeading(symbol: "terminal", title: "Coordinator")
            } trailing: {
                // With no worker pane, the choice of attention presentation stays reachable here.
                if !showsWorkerPane { AttentionPresentationMenu(selection: presentationChoice) }
            }
            if let coordinator = run.coordinator {
                let sendMessage: ((String) -> Void)? = actions.messageCoordinator.map { send in { text in send(run.id, text) } }
                CoordinatorConsole(coordinator: coordinator, assignment: run.task, startedAt: run.startedAt,
                                   awaiting: run.awaiting, isKeyFocused: paneFocus == coordinator.id,
                                   sendMessage: sendMessage, sendFollowUp: coordinatorFollowUp(coordinator),
                                   source: sourceAccess(coordinator),
                                   providerSession: providerSessionAccess(coordinator)) { request in
                    open(request)
                }
                .focusable()
                .focusEffectDisabled()
                .focused(focus.panes, equals: coordinator.id)
                .simultaneousGesture(TapGesture().onEnded { ui.returnFocusWorkerID = coordinator.id })
            } else {
                ContentUnavailableView("Coordinator unavailable", systemImage: "terminal",
                                       description: Text("The service has not reported a coordinator for this run."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
    }

    /// The owner's follow-up to this coordinator, when the feature model's gate is open for it.
    /// The view asks the gate and holds none of its conditions; the model checks them again on
    /// every send. Nil without the gate, so a fixture keeps `messageCoordinator`.
    private func coordinatorFollowUp(_ coordinator: WorkerPresentation) -> ((String) async -> Bool)? {
        guard let send = actions.sendFollowUp, actions.canSendCoordinatorFollowUp?(coordinator.id) == true
        else { return nil }
        let id = coordinator.id
        return { text in await send(id, text) }
    }

    /// The wall or the focused worker. The attention side panel is the split's own overlay at its
    /// trailing edge, beside either one or beside the coordinator when it is alone, so pinning,
    /// unpinning and the worker region opening or closing keep the same panel with its draft,
    /// focus and scroll position. Pinned, the pane beside it gives up the panel's width while a
    /// readable tile is left; otherwise the panel lies over it.
    private func workerPane(_ run: RunContent) -> some View {
        VStack(spacing: 0) { workerRegion(run) }
    }

    @ViewBuilder private func workerRegion(_ run: RunContent) -> some View {
        if let remoteID = ui.zoomedRemoteWorkerID {
            // A remote worker's output, read-only (network tray, increment 4 Watch).
            let remote = shell?.sessions.wall.remoteWorkers.first { $0.id == remoteID }
            let name = shell == nil
                ? MultiplayerModel.shared.share.remoteWorkers.first { $0.id == remoteID }?.agent ?? "Remote worker"
                : remote?.agent ?? "Remote worker"
            VStack(spacing: 0) {
                SectionBar {
                    WallCrumb(name: name, back: { returnToWall() }) { MultiplayerReadOnlyBadge() }
                } trailing: {
                    HStack(spacing: 12) {
                        // The hand-off's report, artifacts and thread are on its page.
                        if let remote, shell != nil {
                            Button("Open hand-off") { openWork(.handoff, request: remote.request, on: remote.server) }
                                .buttonStyle(ThemeButtonStyle(compact: true))
                                .help("Open this hand-off in Hand-offs: its report, what it left to apply, and its thread")
                        }
                        KeyHint(keys: "⌘[", title: "Return to wall") { returnToWall() }
                        AttentionPresentationMenu(selection: presentationChoice)
                    }
                }
                if let shell {
                    if let zoom = shell.sessions.wallActions.zoom {
                        zoom(remoteID) { returnToWall() }
                    } else {
                        Color.clear.onAppear { ui.zoomedRemoteWorkerID = nil }
                    }
                } else {
                    MultiplayerRemoteWorkerZoomHost(model: .shared, workerID: remoteID) { returnToWall() }
                }
            }
        } else if let group = openGroup(in: run), zoomed.map({ group.hasChild($0.id) }) ?? true {
            // An opened group: its parent pinned over its direct children, or over one zoomed child.
            groupRegion(group)
        } else if let zoomed = zoomed {
            // Inside an opened group this is a worker the group does not hold as a child (its own
            // parent, or one a request pointed at): the crumb keeps the path, and back returns to it.
            let trail = openGroup(in: run)?.trail ?? []
            VStack(spacing: 0) {
                SectionBar {
                    WallCrumb(trail: trail, name: zoomed.name, back: { returnToWall() })
                } trailing: {
                    HStack(spacing: 12) {
                        KeyHint(keys: "⌘[", title: backTitle(trail: trail)) { returnToWall() }
                        AttentionPresentationMenu(selection: presentationChoice)
                    }
                }
                tile(zoomed, variant: .focused)
                    .coordinateSpace(.named(ConsoleVisibility.viewport))
                controlDock(for: zoomed)
            }
        } else {
            let count = run.wall.workers.count
            VStack(spacing: 0) {
                SectionBar {
                    WallHeading(symbol: "square.grid.2x2", title: "Worker wall", count: count > 0 ? count : nil)
                } trailing: {
                  HStack(spacing: 12) {
                    // Offered only where the wall can actually be regrouped.
                    if let chooseGrouping = actions.chooseWallGrouping {
                        Button { chooseGrouping() } label: {
                            HStack(spacing: 8) {
                                Image(systemName: "square.stack.3d.up").font(.system(size: 11))
                                Text("Group by parent")
                                Image(systemName: "chevron.down").font(.system(size: 9, weight: .medium))
                                Hairline(vertical: true).frame(height: 17).padding(.horizontal, 3)
                                Image(systemName: "square.grid.2x2").font(.system(size: 12))
                            }
                            .font(.system(size: 12))
                            .foregroundStyle(.inkSecondary)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Wall grouping: by parent")
                    }
                    AttentionPresentationMenu(selection: presentationChoice)
                  }
                }
                WorkerWall(layout: run.wall, collapsed: ui.collapsedGroups,
                           scrollOffset: $ui.wallScrollOffset, reveal: ui.wallReveal,
                           toggleGroup: { id in toggleGroup(id) },
                           openGroup: { id in openGroup(id) }) { worker in
                    // The dock sits under the tile, outside its shell.
                    VStack(spacing: 0) {
                        tile(worker, variant: .wall).frame(maxWidth: .infinity, maxHeight: .infinity)
                        controlDock(for: worker)
                    }
                } footer: {
                    // In the wall's own scroll, so remote work never takes height from the tiles.
                    remoteBand
                }
                HStack(spacing: 17) {
                    // Back from the wall is the run's project, as back from a worker is the wall.
                    if shell != nil, content.selectedProject != nil {
                        KeyHint(keys: "⌘[", title: "Project") { returnToWall() }
                    }
                    KeyHint(keys: "⌘1", title: "Coordinator") { focusCoordinator() }
                    KeyHint(keys: "⇧⌘A", title: "Next request", isEnabled: !content.pending.isEmpty) { nextRequest() }
                    KeyHint(keys: "⌘]", title: "Zoom worker", isEnabled: count > 0) { zoomFocused() }
                    Spacer(minLength: 0)
                }
                .frame(height: 31, alignment: .bottom)
                .padding(.bottom, -11)
            }
        }
    }

    /// An opened group in the worker pane. The parent stays pinned across the top, outside the
    /// scroll, while its direct children tile under it as a wall of their own, or while one of
    /// them is zoomed under it. The remote band belongs to the wall and is not drawn here.
    private func groupRegion(_ group: OpenGroup) -> some View {
        let child = zoomed
        // The crumb names the levels above what is shown: over the children that is every opened
        // group but this one, over a zoomed child it is all of them.
        let trail = child == nil ? Array(group.trail.dropLast()) : group.trail
        let count = group.inside.children.count
        return VStack(spacing: 0) {
            SectionBar {
                WallCrumb(trail: trail, name: child?.name ?? group.parent.name, back: { returnToWall() }) {
                    if child == nil { WallCount(count: count, noun: count == 1 ? "nested worker" : "nested workers") }
                }
            } trailing: {
                HStack(spacing: 12) {
                    KeyHint(keys: "⌘[", title: backTitle(trail: trail)) { returnToWall() }
                    AttentionPresentationMenu(selection: presentationChoice)
                }
            }
            // The parent's slot is the frame's own, planned from the height alone: zooming a child
            // or leaving it swaps only the content under the parent.
            GroupZoomFrame(zoomsChild: child != nil) { form in
                pinnedParent(group.parent, form: form)
            } content: {
                if let child {
                    VStack(spacing: 0) {
                        tile(child, variant: .focused)
                            .coordinateSpace(.named(ConsoleVisibility.viewport))
                        controlDock(for: child)
                    }
                } else {
                    groupWall(group)
                }
            } hints: {
                HStack(spacing: 17) {
                    KeyHint(keys: "⌘1", title: "Coordinator") { focusCoordinator() }
                    KeyHint(keys: "⇧⌘A", title: "Next request", isEnabled: !content.pending.isEmpty) { nextRequest() }
                    KeyHint(keys: "⌘]", title: "Zoom worker") { zoomFocused() }
                    Spacer(minLength: 0)
                }
                .frame(height: 31, alignment: .bottom)
                .padding(.bottom, -11)
            }
        }
    }

    /// The opened group's parent, pinned: its wall tile where the pane leaves a readable row
    /// under it, otherwise its identity and status alone. Keyed by the parent, so a deeper group's
    /// parent is its own view.
    @ViewBuilder private func pinnedParent(_ parent: WorkerPresentation, form: GroupZoomPlan.Parent) -> some View {
        switch form {
        case .tile(let height):
            VStack(spacing: 0) {
                tile(parent, variant: .wall).frame(maxWidth: .infinity, maxHeight: .infinity)
                controlDock(for: parent)
            }
            .frame(height: height)
            // The pinned tile is always in view, so its request counts as shown.
            .coordinateSpace(.named(ConsoleVisibility.viewport))
            .id(parent.id)
        case .strip:
            tile(parent, variant: .wall, identityOnly: true)
                .fixedSize(horizontal: false, vertical: true)
                .id(parent.id)
        }
    }

    /// The opened group's direct children as one grid of peers, laid out by the wall's own plan
    /// in the room under the parent. A child that delegated workers of its own carries a dock
    /// under its tile with the way into its group. Each opened group keeps its own scroll
    /// position by its ID.
    private func groupWall(_ group: OpenGroup) -> some View {
        let id = group.parent.id
        let offset = Binding<CGFloat>(get: { ui.groupScrollOffsets[id] ?? 0 },
                                      set: { ui.groupScrollOffsets[id] = $0 })
        return WorkerWall(layout: group.inside.wall, collapsed: [],
                          scrollOffset: offset, reveal: ui.wallReveal,
                          toggleGroup: { _ in }) { worker in
            VStack(spacing: 0) {
                tile(worker, variant: .wall).frame(maxWidth: .infinity, maxHeight: .infinity)
                if let nested = group.inside.branches[worker.id] {
                    WallBranchDock(name: worker.name, status: GroupBranchStatus(nested: nested)) { openGroup(worker.id) }
                }
                controlDock(for: worker)
            }
        }
        // A deeper group is another grid, with its own scroll position.
        .id(id)
    }

    /// Hand-offs running on friends' Macs, as remote workers, and the reviews and fan-outs that
    /// still need a look. The redesigned shell draws them from values in the wall's own frame;
    /// without it the network's own band stands in.
    @ViewBuilder private var remoteBand: some View {
        if let shell {
            let wall = shell.sessions.wall
            Group {
                // The band draws nothing, and takes no room, when it has nothing to show.
                WallRemoteBand(workers: wall.remoteWorkers, work: wall.work, now: wall.now,
                               zoom: { worker in
                                   ui.zoomedWorkerID = nil
                                   ui.zoomedRemoteWorkerID = worker.id
                               },
                               openHandoffs: { show(place: NetworkPlace.handoffs) },
                               openWork: { item in openWork(item.kind, request: item.request, on: item.server) },
                               focus: focus.remoteTiles)
                    .transition(.opacity)
            }
            .animation(theme.motion.animation(theme.motion.standard), value: wall.remoteWorkers.isEmpty && wall.work.isEmpty)
            .onAppear { shell.sessions.wallActions.appeared() }
            .onDisappear { shell.sessions.wallActions.disappeared() }
        } else {
            MultiplayerRemoteWorkerBand(model: .shared, onZoom: { worker in
                ui.zoomedWorkerID = nil
                ui.zoomedRemoteWorkerID = worker.id
            }, focus: focus.remoteTiles)
        }
    }

    /// The remote workers the wall lists, in the order it draws their tiles.
    private var remoteWorkerIDs: [String] {
        (shell?.sessions.wall.remoteWorkers ?? MultiplayerModel.shared.share.remoteWorkers).map(\.id)
    }

    /// Who holds control of this worker and what a friend suggests for it, under its tile.
    @ViewBuilder private func controlDock(for worker: WorkerPresentation) -> some View {
        if let shell {
            let wall = shell.sessions.wall
            WallControlDock(controls: wall.controls(forWorker: worker.id), suggestions: wall.suggestions(forWorker: worker.id),
                            now: wall.now, isBusy: wall.isBusy,
                            takeBack: { control in shell.sessions.wallActions.takeBack(control) },
                            openShared: { show(place: NetworkPlace.shared) },
                            review: { suggestion in
                                shell.sessions.networkActions.openLink(.approval(id: suggestion.approval, server: suggestion.server))
                                show(place: NetworkPlace.approvals)
                            })
        }
    }

    /// Opens a hand-off, a review or a fan-out in the network and goes to the page that shows it.
    private func openWork(_ kind: MultiplayerRemoteWork.Kind, request: String, on server: String) {
        guard let shell else { return }
        shell.sessions.wallActions.openWork(kind, request, server)
        show(place: WallLiveWork.place(for: kind))
    }

    private func tile(_ worker: WorkerPresentation, variant: WorkerTile.Variant, identityOnly: Bool = false) -> some View {
        let openRequest: (() -> Void)? = worker.request.map { request in { open(request) } }
        // The worker's further requests, by ID. Repeated presses step past the one already shown.
        let further = worker.allRequests.dropFirst()
        let openFurtherRequest: (() -> Void)? = (further.first { $0.id != ui.activeRequestID } ?? further.first)
            .map { request in { open(request) } }
        // The exact pending request a queued follow-up waits for, through the same ID routing: its
        // inline form when it is the one shown there, otherwise Attention. Never Next request.
        let openFollowUpBlocker: (() -> Void)? = worker.followUpReceipts?.blockingRequest
            .map { request in { open(request) } }
        // One mapping for every surface of a worker (wall tile, focused view, action list). Each
        // action is offered only where it exists and the service says it applies to this worker
        // now; every closure is bound to this worker's ID.
        let held = worker.control == .held
        // An exited or checking Claude adapter offers no take control, handback, interrupt or
        // follow-up. One gate decides taking and returning control, read from the same policy as
        // the model, so fixtures without model gates agree with the live app. Stop and passive
        // source remain.
        let controlAllowed = ProviderAvailability.allowsControl(worker.providerAvailability)
        let canControl = controlAllowed && (actions.canControlWorker?(worker.id) ?? true)
        let canInterrupt = controlAllowed && (actions.canInterruptWorker?(worker.id) ?? true)
        let canStop = actions.canStopWorker?(worker.id) ?? true
        let handBack: (() -> Void)? = held && canControl
            ? actions.handBack.map { handBack in { handBack(worker.id) } } : nil
        let sendInput: ((String) async -> Bool)? = controlAllowed ? actions.sendFollowUp.map { send in
            { text in await send(worker.id, text) }
        } : nil
        let followUpContext = sendInput == nil ? nil : followUpContextAccess(worker)
        let takeControl: (() -> Void)? = !held && canControl
            ? actions.takeControl.map { take in { take(worker.id) } } : nil
        let interrupt: (() -> Void)? = canInterrupt
            ? actions.interruptWorker.map { interrupt in { interrupt(worker.id) } } : nil
        // Stopping asks first, naming this worker.
        let stop: (() -> Void)? = canStop && actions.stopWorker != nil
            ? { ui.stopWorkerCandidate = StopWorkerCandidate(id: worker.id, name: worker.name) } : nil
        // The richer action list exists only where the service offers worker operations. Viewing the
        // assignment and sending a follow-up open the worker, where both are shown.
        let rich = actions.offersWorkerOperations
        let showWorker: (() -> Void)? = rich && variant == .wall ? { toggleZoom(worker.id) } : nil
        // A follow-up is written in the focused worker. Taking control first when it is not held.
        let followUp: (() -> Void)? = rich && sendInput != nil && (held || takeControl != nil)
            ? { if !held { takeControl?() }; if ui.zoomedWorkerID != worker.id { toggleZoom(worker.id) } } : nil
        let tileActions = WorkerTileActions(
            toggleZoom: { toggleZoom(worker.id) },
            openRequest: openRequest,
            openFurtherRequest: openFurtherRequest,
            openFollowUpBlocker: openFollowUpBlocker,
            copyID: { copy(worker.id) },
            handBack: handBack,
            sendInput: sendInput,
            followUpContext: followUpContext,
            removeQueued: controlAllowed ? actions.cancelFollowUp.map { cancel in { message in cancel(worker.id, message) } } : nil,
            isBusy: actions.workerIsBusy?(worker.id) ?? false,
            viewAssignment: showWorker,
            followUp: followUp,
            takeControl: takeControl,
            interrupt: interrupt,
            stop: stop,
            share: MultiplayerShareLauncher.action(.agent(id: worker.id, name: worker.name)))
        let menuPresented: Binding<Bool>? = rich ? Binding(
            get: { ui.actionMenuWorkerID == worker.id },
            set: { open in
                if open { ui.actionMenuWorkerID = worker.id }
                else if ui.actionMenuWorkerID == worker.id { ui.actionMenuWorkerID = nil }
            }) : nil
        return WorkerTile(worker: worker, variant: variant, identityOnly: identityOnly,
                          isKeyFocused: paneFocus == worker.id,
                          reply: variant == .focused ? replyContext : nil, actions: tileActions,
                          menuPresented: menuPresented, source: sourceAccess(worker),
                          providerSession: providerSessionAccess(worker),
                          elicitations: elicitationAccess(worker))
            .focusable()
            .focusEffectDisabled()
            .focused(focus.panes, equals: worker.id)
            .simultaneousGesture(TapGesture().onEnded { ui.returnFocusWorkerID = worker.id })
            .modifier(ConsoleVisibilityReport(key: ConsoleVisibility.key(variant, worker.id), ui: ui))
    }

    /// Source access for a console that hosts the inspector: a wall tile, the focused worker or
    /// the coordinator. Nil for a worker without a provider session, and where no source can be
    /// read, so those consoles are unchanged. The inspection is handed over only when it is this
    /// worker's, so another worker's records are never drawn here.
    private func sourceAccess(_ worker: WorkerPresentation) -> ConsoleSourceAccess? {
        guard let session = worker.session, let intents = actions.source else { return nil }
        let id = worker.id
        let isPresented = Binding(
            get: { ui.sourceInspectorWorkerID == id },
            set: { shown in
                if shown { ui.sourceInspectorWorkerID = id }
                else if ui.sourceInspectorWorkerID == id { ui.sourceInspectorWorkerID = nil }
            })
        let panel = ConsoleSourceAccess.Panel(
            isPresented: isPresented,
            inspection: content.sourceInspection.flatMap { $0.workerID == id ? $0 : nil },
            select: { source in intents.select(source) },
            loadMore: { intents.loadMore() },
            retry: { intents.retry() },
            copy: { text in copy(text) },
            follow: { intents.follow?() },
            // Changes when the worker gains an entry or changes state, not as text streams into
            // an entry, so the open source is checked for new records at that pace.
            revision: "\(worker.transcript.count) \(worker.state)")
        return ConsoleSourceAccess(workerName: worker.name, client: worker.client, session: session,
                                   open: { ui.presentSource(of: id) }, panel: panel)
    }

    /// File context for a worker's focused follow-up, bound to that worker's checkout and the
    /// prompt content its session accepts. Nil where the session or the service offers none.
    private func followUpContextAccess(_ worker: WorkerPresentation) -> FollowUpContextAccess? {
        guard let scope = worker.followUpContextScope, let sendContext = actions.sendFollowUpWithContext,
              let prepare = actions.prepareFollowUpContext else { return nil }
        let id = worker.id
        return FollowUpContextAccess(
            linkUnavailable: scope.linkUnavailableReason,
            snapshotUnavailable: scope.snapshotUnavailableReason,
            prepare: { url, kind in prepare(url, kind, scope) },
            send: { text, context in await sendContext(id, text, context) })
    }

    /// Provider-session access for a console: a wall tile, the focused worker or the coordinator.
    /// Nil where `ProviderSessionAccess.isOffered` says the worker has no action and where the
    /// service offers none. The reading is handed over only when it is this worker's, and reattach
    /// always names this worker.
    private func providerSessionAccess(_ worker: WorkerPresentation) -> ProviderSessionAccess? {
        guard ProviderSessionAccess.isOffered(to: worker), let intents = actions.providerSession else { return nil }
        let session = worker.session
        let id = worker.id
        let isPresented = Binding(
            get: { ui.providerSessionWorkerID == id },
            set: { shown in
                if shown { ui.providerSessionWorkerID = id }
                else if ui.providerSessionWorkerID == id { ui.providerSessionWorkerID = nil }
            })
        let panel = ProviderSessionAccess.Panel(
            isPresented: isPresented,
            inspection: intents.inspection().flatMap { $0.workerID == id ? $0 : nil },
            refresh: { intents.refresh() },
            discover: { intents.discover() },
            loadMore: { intents.loadMore() },
            reattach: { acknowledge in intents.reattach(id, acknowledge) },
            copy: { text in copy(text) },
            isCoordinator: worker.isCoordinator)
        return ProviderSessionAccess(workerID: id, workerName: worker.name, client: worker.client, session: session,
                                     open: { ui.presentProviderSession(of: id) }, panel: panel)
    }

    /// Input-request access for a worker console: a wall tile or the focused worker. Nil for a
    /// worker without a bound session and where the service offers none. The reading is handed
    /// over only when it is this worker's, and every reply and open names this worker; the model
    /// checks each against the worker's bound session.
    private func elicitationAccess(_ worker: WorkerPresentation) -> ElicitationAccess? {
        guard !worker.isCoordinator, let session = worker.session, let intents = actions.elicitations else { return nil }
        let id = worker.id
        let isPresented = Binding(
            get: { ui.elicitationWorkerID == id },
            set: { shown in
                if shown { ui.elicitationWorkerID = id }
                else if ui.elicitationWorkerID == id { ui.elicitationWorkerID = nil }
            })
        let panel = ElicitationAccess.Panel(
            isPresented: isPresented,
            inspection: intents.inspection().flatMap { $0.workerID == id ? $0 : nil },
            refresh: { intents.refresh() },
            edit: { elicitationID, field, value in intents.edit(elicitationID, field, value) },
            reply: { elicitationID, action in intents.reply(id, elicitationID, action) },
            open: { elicitationID in intents.open(id, elicitationID) },
            copy: { text in copy(text) })
        return ElicitationAccess(workerID: id, workerName: worker.name, client: worker.client, session: session,
                                 open: { ui.presentElicitations(of: id) }, panel: panel)
    }

    // MARK: Intents

    /// Opens the run form. From a project it is that project's: its recorded folder, fixed, and
    /// its ID for the request. Otherwise the directory starts at the open run's and can be chosen.
    /// What the person wrote before leaving the form comes back for the same service and project
    /// (`composeRun`). The form already showing stays as it is.
    private func startComposing(in project: ProjectEntry? = nil) {
        guard !ui.composingRun else { return }
        let endpoint = activeEndpoint
        if let project {
            ui.composeRun(NewRunDraft(project: NewRunProject(id: project.projectID, name: project.name, path: project.path)),
                          endpoint: endpoint)
        } else {
            // The last directory used is this Mac's. It is no default for a headless host's service.
            let recent = endpoint == nil ? UserDefaults.standard.string(forKey: "recentProject") : nil
            ui.composeRun(NewRunDraft(path: run?.path ?? recent ?? ""), endpoint: endpoint)
        }
    }

    /// The service the app talks to now, by its host's exact `destination`. Nil is this Mac's.
    /// The Hosts context is read each time, so the value is current after an `await` too.
    private var activeEndpoint: String? {
        shell?.sessions.hosts?.entries.first(where: \.isInUse)?.destination
    }

    /// Holds a start back unless `form` is the form showing and the service in use is the one it
    /// was opened for. The form reads the cancellation as nothing started and nothing failed.
    private func requireCurrentForm(_ form: Int) throws {
        guard ui.showsNewRunForm(form, on: activeEndpoint) else { throw CancellationError() }
    }

    /// Starts a run in a recorded project by its ID, then shows its wall. Nil where the service
    /// records no projects.
    private func createInProject(form: Int) -> (@MainActor (String, String, String?, String) async throws -> Void)? {
        guard let create = actions.createRunInProject else { return nil }
        let start: @MainActor (String, String, String?, String) async throws -> Void = { projectID, task, title, key in
            try requireCurrentForm(form)
            try await create(projectID, task, title, key)
            showStartedRun(form: form)
        }
        return start
    }

    /// A run was started from the form. The model selected it; the window shows its wall, unzoomed.
    /// A form that is no longer the one held (the person opened another, or the service changed,
    /// while the run was starting) changes nothing here.
    private func showStartedRun(form: Int) {
        guard ui.finishNewRun(form: form) else { return }
        ui.shellPlace = LiveShell.wall
        ui.zoomedRemoteWorkerID = nil
        ui.zoomAfterSelection = nil
    }

    /// Shows one run's wall by its exact ID, zoomed to a worker when one is named.
    private func openRun(_ id: String, worker: String? = nil) {
        ui.showRun(id, worker: worker, current: run?.id, selectRun: { actions.selectRun($0) })
    }

    /// Records a folder as a project. On this Mac the folder comes from the system's picker. On a
    /// headless host's service the person types that host's own path: a folder picked here would
    /// be a path on the wrong machine.
    private func openFolder() {
        guard isOnline, actions.openProject != nil, !content.isOpeningProject else { return }
        if let host = shell?.sessions.hosts?.serviceName {
            ui.folderPathHost = host
            ui.folderPathProblem = nil
            ui.promptingFolderPath = true
            return
        }
        if let path = ProjectFolderPicker.pick() { register(folder: path) }
    }

    /// The path typed for a headless host. One that isn't absolute is asked for again.
    private func openTypedFolder() {
        guard let path = ProjectFolderPicker.typed(ui.folderPathDraft) else {
            ui.folderPathProblem = "That isn’t an absolute path. Start it with a slash."
            Task {
                // The prompt is put away by its button first.
                try? await Task.sleep(for: .milliseconds(250))
                ui.promptingFolderPath = true
            }
            return
        }
        ui.folderPathDraft = ""
        ui.folderPathProblem = nil
        register(folder: path)
    }

    /// Sends the folder to the service and shows the project it recorded. An older service has no
    /// catalog: the run form opens on the folder, and the folder is listed once a run names it.
    private func register(folder path: String) {
        guard let open = actions.openProject else { return }
        let endpoint = activeEndpoint
        Task {
            let result = await open(path)
            // The service changed while the folder was being recorded. The answer is the earlier
            // service's: neither its project nor its path belongs in this window now.
            guard endpoint == activeEndpoint else { return }
            switch result {
            case .opened(let project):
                ui.showProject(project.id)
            case .noCatalog:
                ui.shellPlace = LiveShell.wall
                ui.composeRun(NewRunDraft(path: path), endpoint: endpoint, directory: true)
            case .refused:
                break
            }
        }
    }

    private func send(_ request: RequestPresentation) {
        let text = ui.drafts[request.id] ?? ""
        guard !request.isWorkerDisconnected,
              !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        // Where the keyboard goes back to is read now, while the reply still has it.
        let anchor = focusReturn()
        Task {
            if await actions.reply(request.id, text) {
                ui.drafts[request.id] = nil
                if replyFocus == request.id { replyFocus = nil }
                returnFocus(to: anchor)
            }
        }
    }

    // MARK: Keyboard focus

    /// The window's one focus value changed. The panes' history is kept here, in ordinary state,
    /// from the leaf that has the keyboard now:
    ///
    /// - A pane is the return anchor and the pane that last held the keyboard.
    /// - A reply inside a pane (the focused worker's inline form) makes that pane the return
    ///   anchor. The pane itself was not focused, so `lastPaneFocusID` stays.
    /// - A reply in the side panel or the PiP stack changes nothing: the keyboard goes back to
    ///   where it was before the panel took it.
    /// - A remote tile is the return anchor, and the panes' own history stays as it was.
    private func focusMoved(from old: WindowFocusTarget?, to leaf: WindowFocusTarget?) {
        let focus = focus
        if let pane = focus.panes.key(of: leaf) {
            ui.returnFocusWorkerID = pane
            ui.lastPaneFocusID = pane
            paneFocusLoss = nil
            return
        }
        if let lost = focus.panes.key(of: old) { paneFocusLoss = (lost, Date()) }
        if let remote = focus.remoteTiles.key(of: leaf) {
            ui.anchorReturnFocus(toRemoteTile: remote)
        } else if let reply = focus.replies.key(of: leaf), reply == inlineRequestID, let pane = ui.zoomedWorkerID {
            ui.returnFocusWorkerID = pane
        }
    }

    /// Where the keyboard returns to, and what must still be true when it does.
    private struct FocusReturn {
        /// The leaves to try, the anchor first. The first one that is drawn gets the keyboard.
        let leaves: [WindowFocusTarget]
        let runEpoch: Int
        /// The cockpit's window had the keyboard when the return was asked for.
        let windowWasKey: Bool
    }

    /// The return anchor now: the remote tile when one is the anchor, then the pane, which is
    /// also where the keyboard goes when the tile is no longer drawn.
    private func focusReturn() -> FocusReturn {
        let focus = focus
        let remote = ui.returnFocusRemoteID.map { focus.remoteTiles.target($0) }
        let pane = (ui.returnFocusWorkerID ?? run?.coordinator?.id).map { focus.panes.target($0) }
        return FocusReturn(leaves: [remote, pane].compactMap { $0 }, runEpoch: runEpoch,
                           windowWasKey: ui.workspace.window?.isKeyWindow ?? false)
    }

    /// Returns keyboard focus to where it was before a reply field took it. The answered
    /// request's field is still being removed when the reply resolves, so the window's focus sets
    /// it after the views settle and once more if that did not hold (`WindowFocus.restore`). The
    /// keyboard stays where it is when another tracked leaf has it, when a text field has it,
    /// when another run is in front, or when the keyboard has left this window since.
    private func returnFocus(to anchor: FocusReturn) {
        focus.restore({ anchor.leaves.first { isDrawn($0) } },
                      unless: {
                          runEpoch != anchor.runEpoch || textHasKeyboard
                              || (anchor.windowWasKey && ui.workspace.window?.isKeyWindow == false)
                      })
    }

    /// Returns keyboard focus to one pane, on the same terms.
    private func restorePaneFocus(_ pane: String?) {
        guard let pane else { return }
        returnFocus(to: FocusReturn(leaves: [focus.panes.target(pane)], runEpoch: runEpoch,
                                    windowWasKey: ui.workspace.window?.isKeyWindow ?? false))
    }

    /// The leaf is on screen now, so focus set to it lands on a view.
    private func isDrawn(_ leaf: WindowFocusTarget) -> Bool {
        let focus = focus
        guard let run, !ui.composingRun, !ui.wallHidden else { return false }
        if let pane = focus.panes.key(of: leaf) {
            if pane == run.coordinator?.id { return true }
            guard ui.zoomedRemoteWorkerID == nil, run.wall.workers.contains(where: { $0.id == pane }) else { return false }
            // A zoomed worker or an open group fills the worker pane with its own tiles.
            if let zoomed = ui.zoomedWorkerID { return zoomed == pane || !ui.groupPath.isEmpty }
            if !ui.groupPath.isEmpty { return true }
            return WallFocus.foldedGroup(hiding: pane, layout: run.wall, collapsed: ui.collapsedGroups) == nil
        }
        if let remote = focus.remoteTiles.key(of: leaf) {
            return ui.zoomedWorkerID == nil && ui.zoomedRemoteWorkerID == nil && ui.groupPath.isEmpty
                && WallFocus.remoteReturnTarget(remote, listed: remoteWorkerIDs) != nil
        }
        if let reply = focus.replies.key(of: leaf) {
            return reply == content.shownInlineRequestID(ui) || overlays.draws(leaf)
        }
        return false
    }

    /// Deliberate move into a reply field. Arrival of a request never calls this.
    private func focusReply(_ requestID: String) {
        // A request shown in the floating window is answered there: bring that window forward and
        // let its own view take the keyboard.
        if ui.usesFloatingPanel, requestID != content.shownInlineRequestID(ui) {
            ui.floatingReplyFocus = requestID
            ui.bringFloatingPanelForward?()
            return
        }
        let epoch = runEpoch
        Task {
            try? await Task.sleep(for: .milliseconds(80))
            // Only the reply that is on screen takes the keyboard, in the run it was asked in.
            guard runEpoch == epoch, isDrawn(focus.replies.target(requestID)) else { return }
            replyFocus = requestID
        }
    }

    private func open(_ request: RequestPresentation) {
        ui.drawerClosed = false
        ui.surfacedRequests.insert(request.id)
        ui.dismissedRequests.remove(request.id)
        if request.id != inlineRequestID { ui.activeRequestID = request.id }
        ui.reachedRequestID = request.id
        focusReply(request.id)
    }

    /// A deliberate step through every pending request by ID (see `AttentionNavigation`),
    /// including a second request from the focused or a visible worker and ones left out of the
    /// attention surfaces because their console is in view.
    func nextRequest() {
        // Requests are answered beside the wall, so Next request brings it back.
        if !content.pending.isEmpty, ui.wallHidden { ui.shellPlace = LiveShell.wall }
        ui.drawerClosed = false
        let answering = replyFocus.flatMap { id in content.pending.contains { $0.id == id } ? id : nil }
        let navigation = content.attentionNavigation(ui, answering: answering)
        if navigation.candidates.restoresDismissed { ui.dismissedRequests.removeAll() }
        switch navigation.target {
        case .attention(let id):
            ui.surfacedRequests.insert(id)
            ui.activeRequestID = id
            ui.reachedRequestID = id
            focusReply(id)
        case .inline(let id):
            // The focused worker's own form answers it; Attention keeps showing the others.
            ui.reachedRequestID = id
            focusReply(id)
        case .none:
            break
        }
    }

    /// Goes back to the run and worker recorded before following a request.
    private func followReturn(_ target: ReturnTarget) {
        ui.returnTarget = nil
        ui.zoomAfterSelection = target.workerID
        actions.selectRun(target.runID)
    }

    private func toggleZoom(_ workerID: String) {
        if ui.zoomedWorkerID == workerID {
            returnToWall()
        } else {
            ui.zoomedRemoteWorkerID = nil
            ui.zoomedWorkerID = workerID
            ui.returnFocusWorkerID = workerID
            refocus(workerID)
        }
    }

    /// Opens a group in the worker pane, from the wall or from inside the group that holds it.
    /// The pane that has the keyboard now is where going back returns it. The keyboard moves to
    /// the group's pinned parent, as a zoom moves it to the zoomed worker.
    private func openGroup(_ groupID: String) {
        guard let run else { return }
        var route = route(in: run)
        route.open(groupID, from: paneFocus ?? ui.lastPaneFocusID, in: run.wall)
        ui.zoomedRemoteWorkerID = nil
        ui.zoomedWorkerID = route.zoomedWorkerID
        ui.groupPath = route.groups
        // A group opened again starts at the top; one returned to keeps its place.
        ui.groupScrollOffsets[groupID] = nil
        ui.returnFocusWorkerID = groupID
        refocus(groupID)
    }

    /// Back exactly one level: a zoomed worker to the group or the wall it was zoomed in, a
    /// nested group to the group it was opened from, the outer group to the wall. Each level comes
    /// back where it was scrolled to. After a zoom the keyboard is on the tile that was zoomed; a
    /// tile inside a folded group has its group opened, and one scrolled away is brought into
    /// view. After a group the keyboard is on the pane that had it when the group was opened. When
    /// that pane is gone the keyboard goes to the nearest level's parent or the coordinator. A
    /// remote worker's way back returns to its own tile (`returnFromRemote`). From the wall itself,
    /// with nothing zoomed and no group open, back is the run's project.
    func returnToWall() {
        if let remoteID = ui.zoomedRemoteWorkerID {
            ui.zoomedRemoteWorkerID = nil
            returnFromRemote(remoteID)
            return
        }
        guard let run else { return }
        var route = route(in: run)
        let stale = ui.zoomedWorkerID
        guard let back = route.back() else {
            // A zoomed worker the run no longer lists: the wall is already showing.
            ui.zoomedWorkerID = nil
            ui.groupPath = []
            if let stale { returnToWallTile(stale, in: run); return }
            // Already on the wall: back is the run's project.
            if shell != nil, !ui.composingRun, !ui.wallHidden, let project = content.selectedProject {
                ui.showProject(project.key)
            }
            return
        }
        ui.zoomedWorkerID = route.zoomedWorkerID
        ui.groupPath = route.groups
        switch back {
        case .unzoomed(let workerID):
            guard route.groupID != nil else { returnToWallTile(workerID, in: run); return }
        case .closed(let level):
            ui.groupScrollOffsets[level.groupID] = nil
        }
        let target = route.focus(after: back, in: run.wall, collapsed: ui.collapsedGroups, coordinator: run.coordinator?.id)
        ui.returnFocusWorkerID = target
        guard let target else { return }
        refocus(target)
        // Leaving a group only restores where its level was scrolled to. A zoomed child is also
        // brought into view, as a zoomed tile is on the wall.
        if case .unzoomed = back, target != run.coordinator?.id { revealAfterReturn(target) }
    }

    /// Back on the wall from a zoomed worker, with the keyboard on its tile.
    private func returnToWallTile(_ preferred: String, in run: RunContent) {
        let target = WallFocus.returnTarget(preferred: preferred, layout: run.wall, coordinator: run.coordinator?.id)
        ui.returnFocusWorkerID = target
        guard let target else { return }
        if let group = WallFocus.foldedGroup(hiding: target, layout: run.wall, collapsed: ui.collapsedGroups) {
            ui.collapsedGroups.remove(group)
        }
        refocus(target)
        if target != run.coordinator?.id { revealAfterReturn(target) }
    }

    /// Back from a remote worker's zoom: the keyboard returns to that worker's own tile while the
    /// wall still draws it. The tile is a native button, so it takes the keyboard only where
    /// macOS lets buttons have it (Keyboard navigation). When the hand-off is gone, its tile is
    /// not drawn or the button can't take the keyboard, the pane that last held it gets it back:
    /// the pane the developer was actually in, never one a request pointed at.
    private func returnFromRemote(_ remoteID: String) {
        guard let run else { return }
        let fallback = WallFocus.returnTarget(preferred: ui.lastPaneFocusID, layout: run.wall,
                                              coordinator: run.coordinator?.id)
        ui.returnFocusWorkerID = fallback
        guard let tile = WallFocus.remoteReturnTarget(remoteID, listed: remoteWorkerIDs) else {
            if let fallback { refocus(fallback) }
            return
        }
        Task {
            try? await Task.sleep(for: .milliseconds(120))
            guard replyFocus == nil, ui.zoomedWorkerID == nil, ui.zoomedRemoteWorkerID == nil else { return }
            remoteFocus = tile
            try? await Task.sleep(for: .milliseconds(160))
            if remoteFocus != tile, replyFocus == nil, paneFocus == nil, !textHasKeyboard, let fallback {
                paneFocus = fallback
            }
        }
    }

    /// A text field has the keyboard in the cockpit's window: a draft is being typed.
    private var textHasKeyboard: Bool { NSApp.keyWindow?.firstResponder is NSText }

    /// The wall's grouping changed. A worker that held the keyboard right before it moved into or
    /// out of a group keeps the keyboard and is brought into view. Its tile is the same view, so
    /// focus normally holds; this puts it back if the move dropped it. Nothing else is touched:
    /// another pane, a reply field or a text field that has the keyboard keeps it, and a worker
    /// that did not hold the keyboard is never given it.
    private func wallRegrouped(from old: [String: String], to new: [String: String]) {
        let justLost = paneFocusLoss.flatMap { loss in Date().timeIntervalSince(loss.at) < 0.4 ? loss.id : nil }
        guard let held = paneFocus ?? justLost, WallFocus.regrouped(held, from: old, to: new) else { return }
        Task {
            // Twice, like every focus set after views move: AppKit can clear the first one.
            for delay in [120, 240] {
                try? await Task.sleep(for: .milliseconds(delay))
                guard ui.zoomedWorkerID == nil, ui.zoomedRemoteWorkerID == nil else { return }
                if WallFocus.restoresFocus(paneFocus: paneFocus, replyFocus: replyFocus, textHasKeyboard: textHasKeyboard) {
                    paneFocus = held
                }
            }
            if paneFocus == held { ui.revealOnWall(held) }
        }
    }

    /// Brings the tile into view once the wall is back and has returned to its kept offset.
    private func revealAfterReturn(_ workerID: String) {
        Task {
            try? await Task.sleep(for: .milliseconds(160))
            guard ui.zoomedWorkerID == nil, ui.zoomedRemoteWorkerID == nil else { return }
            ui.revealOnWall(workerID)
        }
    }

    /// The worker region closed with the last worker. Keyboard focus that was on a worker's pane
    /// moves to the coordinator; focus in a reply field or on the coordinator stays where it is.
    private func workerPaneClosed() {
        guard let coordinator = run?.coordinator?.id else { return }
        let hadWorkerFocus = ui.returnFocusWorkerID != nil && ui.returnFocusWorkerID != coordinator
        ui.returnFocusWorkerID = coordinator
        if hadWorkerFocus, replyFocus == nil { restorePaneFocus(coordinator) }
    }

    func zoomFocused() {
        guard let run else { return }
        if ui.zoomedWorkerID != nil || ui.zoomedRemoteWorkerID != nil { returnToWall(); return }
        // A remote tile that has the keyboard zooms as choosing it does.
        if let remote = remoteFocus, remoteWorkerIDs.contains(remote) {
            ui.zoomedRemoteWorkerID = remote
            return
        }
        let candidate = paneFocus ?? ui.returnFocusWorkerID
        guard let candidate, run.wall.workers.contains(where: { $0.id == candidate }) else { return }
        toggleZoom(candidate)
    }

    func focusCoordinator() {
        if let id = run?.coordinator?.id { paneFocus = id }
    }

    /// Restore keyboard focus after the worker's view is rebuilt in its new position.
    private func refocus(_ workerID: String) {
        Task {
            try? await Task.sleep(for: .milliseconds(80))
            paneFocus = workerID
        }
    }

    private func toggleGroup(_ id: String) {
        if ui.collapsedGroups.contains(id) { ui.collapsedGroups.remove(id) } else { ui.collapsedGroups.insert(id) }
    }

    private func copy(_ value: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(value, forType: .string)
    }

    // MARK: Reactions to data

    private func runChanged() {
        runEpoch += 1
        if ui.zoomAfterSelection != nil { ui.zoomedRemoteWorkerID = nil }
        ui.zoomedWorkerID = ui.zoomAfterSelection
        ui.zoomAfterSelection = nil
        ui.collapsedGroups.removeAll()
        ui.groupPath = []
        ui.groupScrollOffsets = [:]
        ui.wallScrollOffset = 0
        ui.showingRunDetails = false
        ui.sourceInspectorWorkerID = nil
        // A panel left open on the previous run's worker would keep reading it out of view.
        ui.elicitationWorkerID = nil
        ui.returnFocusWorkerID = ui.zoomedWorkerID ?? run?.coordinator?.id
    }

    /// A new decision is announced once and leaves the current first responder alone.
    private func pendingChanged(from old: [String], to new: [String]) {
        let known = Set(old)
        for request in content.pending where !known.contains(request.id) {
            AccessibilityNotification.Announcement(
                "\(request.workerName) in \(request.runTitle) needs input").post()
            // A new request shows a closed side panel again. It does not move keyboard focus.
            ui.drawerClosed = false
        }
        let live = Set(new)
        ui.dismissedRequests.formIntersection(live)
        ui.surfacedRequests.formIntersection(live)
        ui.drafts = ui.drafts.filter { live.contains($0.key) }
        if let active = ui.activeRequestID, !live.contains(active) { ui.activeRequestID = nil }
        if let reached = ui.reachedRequestID, !live.contains(reached) { ui.reachedRequestID = nil }
    }

    /// A worker that drops with a request waiting is announced once. A reply field that held the
    /// keyboard is now closed, so focus goes back to the pane that had it. The draft is kept.
    private func disconnectedRequestsChanged(from old: [String], to new: [String]) {
        let known = Set(old)
        for request in content.pending where request.isWorkerDisconnected && !known.contains(request.id) {
            AccessibilityNotification.Announcement(
                "\(request.workerName) in \(request.runTitle) is disconnected. Its request stays pending and cannot be answered until it reconnects.").post()
            if replyFocus == request.id {
                let anchor = focusReturn()
                replyFocus = nil
                returnFocus(to: anchor)
            }
        }
    }

    /// A host that starts reconnecting with a request waiting is announced once. The reply stays
    /// open, so focus and the draft are left where they are.
    private func heldReplyRequestsChanged(from old: [String], to new: [String]) {
        let known = Set(old)
        for request in content.pending where !known.contains(request.id) {
            if let statement = request.replyHeldStatement {
                AccessibilityNotification.Announcement(statement).post()
            }
        }
    }

    private func seedFocus() {
        guard ui.initialPaneFocus != nil || ui.initialReplyFocus != nil else { return }
        Task {
            try? await Task.sleep(for: .milliseconds(450))
            // The window has one focus value, so a fixture that names both a pane and a reply
            // gets the pane as its history and the reply as its leaf. The history is written
            // first, as a pane that had the keyboard would have left it.
            if let id = ui.initialPaneFocus {
                ui.returnFocusWorkerID = id
                ui.lastPaneFocusID = id
            }
            if let id = ui.initialReplyFocus {
                replyFocus = id
            } else if let id = ui.initialPaneFocus {
                paneFocus = id
            }
            ui.initialPaneFocus = nil
            ui.initialReplyFocus = nil
        }
    }
}

// MARK: - Folder path prompt

/// Asks for a folder's path on the headless host whose service is in use. A native alert with one
/// field: Open Folder on this Mac uses the system's folder picker instead, and the two are never
/// mixed, so a path of this Mac is not sent to a host by mistake.
struct FolderPathPrompt: ViewModifier {
    @Bindable var ui: CockpitPresentationState
    let open: () -> Void

    func body(content: Content) -> some View {
        content.alert("Open a folder on \(ui.folderPathHost)", isPresented: $ui.promptingFolderPath) {
            TextField("/absolute/path/on/\(ui.folderPathHost)", text: $ui.folderPathDraft)
                .autocorrectionDisabled()
            Button("Open Folder") { open() }
            Button("Cancel", role: .cancel) { ui.folderPathProblem = nil }
        } message: {
            Text(ui.folderPathProblem
                 ?? "Type the folder’s absolute path on \(ui.folderPathHost). This Mac’s folders are not on that host.")
        }
    }
}

// MARK: - Visibility reporting

/// Reports whether a console's tile is in view, into `visibleConsoles`. In view means at least
/// `ConsoleVisibility.threshold` of the tile's area lies inside the worker viewport's bounds, so a
/// tile scrolled out of the wall is not in view. A tile that leaves the hierarchy (its group was
/// collapsed, the wall gave way to a focused worker, another run was selected) is removed.
struct ConsoleVisibilityReport: ViewModifier {
    let key: String
    let ui: CockpitPresentationState

    func body(content: Content) -> some View {
        content
            .onGeometryChange(for: Bool.self) { proxy in
                guard let viewport = proxy.bounds(of: .named(ConsoleVisibility.viewport)) else { return false }
                let own = CGRect(origin: .zero, size: proxy.size)
                let shared = own.intersection(viewport)
                guard !shared.isNull, own.width > 0, own.height > 0 else { return false }
                return shared.width * shared.height >= own.width * own.height * ConsoleVisibility.threshold
            } action: { inView in
                if inView { ui.visibleConsoles.insert(key) } else { ui.visibleConsoles.remove(key) }
            }
            .onDisappear { ui.visibleConsoles.remove(key) }
    }
}

/// Reports whether the window this view sits in is in front of the developer: the app is active,
/// and the window is neither minimized nor fully covered. It follows the app's activation, the
/// window's miniaturization and its occlusion state.
struct WindowAttentionProbe: NSViewRepresentable {
    let report: (Bool) -> Void

    final class Probe: NSView {
        var report: ((Bool) -> Void)?
        private var last: Bool?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            let center = NotificationCenter.default
            center.removeObserver(self)
            if let window {
                for name in [NSWindow.didMiniaturizeNotification, NSWindow.didDeminiaturizeNotification,
                             NSWindow.didChangeOcclusionStateNotification] {
                    center.addObserver(self, selector: #selector(changed(_:)), name: name, object: window)
                }
                for name in [NSApplication.didBecomeActiveNotification, NSApplication.didResignActiveNotification] {
                    center.addObserver(self, selector: #selector(changed(_:)), name: name, object: nil)
                }
            }
            publish()
        }

        @objc private func changed(_ notification: Notification) { publish() }

        private func publish() {
            let attended = window.map { window in
                NSApp.isActive && !window.isMiniaturized && window.occlusionState.contains(.visible)
            } ?? false
            guard attended != last else { return }
            last = attended
            // Delivered after the current view update, so state is not changed mid-layout.
            Task { @MainActor [weak self] in self?.report?(attended) }
        }
    }

    func makeNSView(context: Context) -> Probe {
        let probe = Probe()
        probe.report = report
        return probe
    }

    func updateNSView(_ probe: Probe, context: Context) { probe.report = report }
}

/// Where the cockpit's workspace is on screen. The cockpit window's WorkspaceScreenProbe attaches
/// itself; the floating PiP's controller reads `frame` when it places the panel and sets `moved`
/// to follow the workspace. Neither is observed, so reading it never invalidates a view.
@MainActor
final class WorkspaceAnchor {
    private weak var probe: WorkspaceScreenProbe.Probe?
    private var isPending = false
    /// Called once after the workspace moves or changes size, after the window's layout settles.
    var moved: (() -> Void)?

    /// The workspace in screen coordinates (y up) while its window is on screen; nil while it is
    /// closed, minimized or hidden, or before a probe has attached.
    var frame: NSRect? { probe?.screenFrame }

    /// The window that draws the workspace, while a probe is attached.
    var window: NSWindow? { probe?.window }

    func attach(_ probe: WorkspaceScreenProbe.Probe) {
        self.probe = probe
        changed()
    }

    /// Only the probe that is attached detaches, so a replaced one leaves its successor in place.
    func detach(_ probe: WorkspaceScreenProbe.Probe) {
        guard self.probe === probe else { return }
        self.probe = nil
    }

    /// Several reports in one pass (the window's move or resize and the view's own frame change)
    /// become one call, made after the pass, when the view's frame is final.
    func changed() {
        guard !isPending else { return }
        isPending = true
        Task { @MainActor [weak self] in
            guard let self else { return }
            isPending = false
            moved?()
        }
    }
}

/// Reports where the cockpit's workspace (the canvas beside the navigation) is on screen, so the
/// floating PiP can sit over it. It attaches to the presentation state's WorkspaceAnchor when it
/// joins a window, and reports when the window moves, resizes, comes on screen (its occlusion
/// changes, which also covers the first show at launch) or is restored from the Dock, and when
/// the workspace's own frame changes. Draws nothing and takes no clicks.
struct WorkspaceScreenProbe: NSViewRepresentable {
    let anchor: WorkspaceAnchor

    final class Probe: NSView {
        weak var anchor: WorkspaceAnchor?

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        /// The probe's bounds in screen coordinates while its window is on screen.
        var screenFrame: NSRect? {
            guard let window, window.isVisible, !window.isMiniaturized, !NSApp.isHidden else { return nil }
            return window.convertToScreen(convert(bounds, to: nil))
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            let center = NotificationCenter.default
            center.removeObserver(self)
            guard let window else {
                anchor?.detach(self)
                return
            }
            for name in [NSWindow.didMoveNotification, NSWindow.didResizeNotification,
                         NSWindow.didChangeOcclusionStateNotification, NSWindow.didDeminiaturizeNotification] {
                center.addObserver(self, selector: #selector(windowChanged(_:)), name: name, object: window)
            }
            anchor?.attach(self)
        }

        override func setFrameSize(_ newSize: NSSize) {
            super.setFrameSize(newSize)
            if window != nil { anchor?.changed() }
        }

        override func setFrameOrigin(_ newOrigin: NSPoint) {
            super.setFrameOrigin(newOrigin)
            if window != nil { anchor?.changed() }
        }

        @objc private func windowChanged(_ notification: Notification) { anchor?.changed() }
    }

    func makeNSView(context: Context) -> Probe {
        let probe = Probe()
        probe.anchor = anchor
        return probe
    }

    func updateNSView(_ probe: Probe, context: Context) {
        guard probe.anchor !== anchor else { return }
        probe.anchor?.detach(probe)
        probe.anchor = anchor
        if probe.window != nil { anchor.attach(probe) }
    }

    static func dismantleNSView(_ probe: Probe, coordinator: ()) {
        NotificationCenter.default.removeObserver(probe)
        probe.anchor?.detach(probe)
    }
}

// MARK: - Live page

/// The production cockpit. It maps the feature model to presentation values on every refresh and
/// routes each intent back to the model by run or request ID.
struct CockpitView: View {
    @Environment(ConsoleDisclosureStore.self) private var disclosures
    let model: CommanderWindowServices
    /// The network tray's model. The main window reads it and calls its intents; it owns nothing
    /// of the network's.
    private let network = MultiplayerModel.shared
    @State private var ui = CockpitView.initialState()
    /// Each system plugin's state for this window (WindowSessions.swift), filled once in `body`.
    @State private var sessions = WindowSessions()
    /// The windows the system plugins keep beside this one (the floating request panel), started
    /// once. They live as long as the live page.
    @State private var companions = WindowCompanions()
    /// This window's place with the open-in-window router, while it shows.
    @State private var routerAttachment: Int?

    /// Where the developer's choice of attention presentation is kept on this Mac.
    private static let attentionPresentationKey = "attentionPresentation"
    private static let attentionPanelPinnedKey = "attentionPanelPinned"
    /// Where the divider's position is kept on this Mac, once the developer has moved it.
    static let coordinatorSplitKey = "coordinatorSplitFraction"

    /// The kept divider position, when there is a usable one. A value outside the divider's own
    /// limits is not a position the developer could have set, so the default applies.
    static func storedSplitFraction(in defaults: UserDefaults = .standard) -> Double? {
        guard let stored = defaults.object(forKey: coordinatorSplitKey) as? Double,
              WorkspaceSplitGeometry.fractionLimits.contains(stored) else { return nil }
        return stored
    }

    /// Starts from the stored choice when there is one. Without one the side-panel default applies
    /// and nothing is written, so a default never replaces a choice.
    private static func initialState() -> CockpitPresentationState {
        let ui = CockpitPresentationState()
        ui.floatsPiP = true
        ui.suppressesVisibleSources = true
        if let raw = UserDefaults.standard.string(forKey: attentionPresentationKey),
           let stored = AttentionPresentation(rawValue: raw),
           AttentionPresentationMenu.options.contains(stored) {
            ui.attentionPresentation = stored
        }
        if let pinned = UserDefaults.standard.object(forKey: attentionPanelPinnedKey) as? Bool {
            ui.drawerPinned = pinned
        }
        if let fraction = storedSplitFraction() { ui.splitFraction = fraction }
        return ui
    }

    var body: some View {
        CockpitScreen(content: model.workspacePresentation, ui: ui, actions: actions,
                      shell: ShellContext(sessions: installedSessions(),
                                          registry: model.contributions.registry,
                                          pluginPages: PluginPagesContext(feeds: model.pluginPages,
                                                                          generation: model.serviceGeneration,
                                                                          panels: model.pluginPanels)))
            // Both subscriptions start again when the service changes, on the new socket.
            .task(id: model.serviceGeneration) { await model.follow() }
            // The window is one more viewer of the network model: it polls while the window shows.
            .onAppear { network.open() }
            .onDisappear { network.close() }
            // A plugin's link says what it would open and waits here. Only Open opens it.
            .sheet(item: Binding(get: { model.contributionHost.pendingLink },
                                 set: { model.contributionHost.pendingLink = $0 })) { link in
                let registry = model.contributions.registry
                let handler = registry.thirdPartyIsOffline ? nil : link.handler(in: registry)
                ContributedLinkSheet(link: link, handler: handler,
                                     placeTitle: handler.flatMap { registry.thirdPartyPlaceTitle($0.place) },
                                     open: {
                                         model.contributionHost.pendingLink = nil
                                         if let handler { Task { await model.contributionHost.open(handler, item: link.item) } }
                                     },
                                     close: { model.contributionHost.pendingLink = nil })
            }
            // The tray's "Open in Agent Commander" arrives here (CommanderWindowRouter.swift). A
            // request sent while the window was closed is handed over as it reopens.
            .onAppear {
                let ui = ui, network = network, model = model, sessions = sessions
                routerAttachment = CommanderWindowRouter.shared.attach({ request in
                    // The sessions' own inputs say whether the person is an admin, so Admin is a place.
                    let places = LiveShell.places(network: ShellNetwork(model: network), inputs: sessions.navigationInputs)
                    request.destination(in: CommanderOpenCatalog(places: places, model: network)).show(in: ui, model: network)
                }, follow: { link in
                    // An agentcommander://run/… or …/project/… link, also one that waited for a cold launch.
                    Self.follow(link, in: ui, model: model)
                }, ask: { link in
                    // An agentcommander://plugin/… link waits in a sheet for the person's answer.
                    model.contributionHost.pendingLink = link
                })
            }
            .onDisappear {
                if let routerAttachment { CommanderWindowRouter.shared.detach(routerAttachment) }
                routerAttachment = nil
                // A link this window was following is no longer its to open.
                model.agentsSession.cancelLinkFollow()
            }
            // Its own task: a missing or old catalog endpoint never holds up the workspace feed.
            .task(id: model.serviceGeneration) { await model.adapterUpdates.follow() }
            // The notices about plugin releases, on their own subscription. Following reads the
            // service's own state: an update check runs only on the person's press.
            .task(id: model.serviceGeneration) { await model.pluginReleases.updates.follow() }
            // The harness list, on its own subscription for the same reason. The service probes a
            // harness again when the app comes forward (design/HARNESSES.md).
            .task(id: model.serviceGeneration) { await model.harnesses.follow() }
            // The service's contribution registry, mirrored on its own subscription. Its last
            // third-party snapshot is already applied from the cache, so the shell draws without it.
            .task(id: model.serviceGeneration) { await model.contributions.follow() }
            .onChange(of: ContributionMirror.names(of: model.plugins.plugins), initial: true) { _, names in
                model.contributions.use(names: names)
            }
            // A third-party place leaves when its plugin is disabled or removed. A window on it
            // goes to Installed, where the plugin's switch is.
            .onChange(of: model.contributions.registry.thirdPartyPlaces) { old, new in
                if let next = PluginPlace.afterWithdrawal(of: ui.shellPlace, from: old, to: new) { ui.shellPlace = next }
            }
            // The plugin list has no stream: it is read when the window opens, when the app comes
            // forward, and when the registry's stream shows another set of plugins, because
            // `agentctl plugin` changes it from outside.
            .task(id: ContributorListRead(generation: model.serviceGeneration, contributors: model.contributions.contributors)) {
                await model.plugins.follow()
                await model.pluginReleases.read()
            }
            // The MQTT Bridge is followed only while its panel shows, and again for each chosen topic
            // and each bridge. The bridge is the one the plugin's grants name in `bridge_url`.
            .task(id: MQTTFollow(isShown: ui.shellPlace == PluginPlace.mqtt, filter: model.mqtt.filter,
                                 address: model.mqtt.address)) {
                if ui.shellPlace == PluginPlace.mqtt { await model.mqtt.follow() }
            }
            .onChange(of: MQTTBridge.address(in: model.plugins.plugins), initial: true) { _, address in
                model.mqtt.use(address: address)
            }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
                model.harnesses.refreshOnActivation()
                model.plugins.refreshOnActivation()
                // `agentctl plugin install owner/repo` stages outside the app.
                Task { await model.pluginReleases.read() }
                // A folder opened from Terminal while the app was behind shows when it comes forward.
                model.refreshProjectsOnActivation()
            }
            .onAppear {
                // Each plugin's companion is started once, however often the window appears.
                companions.start(model.contributions.registry.windowCompanions(
                    in: .window(model: model, ui: ui, actions: actions, disclosures: disclosures)))
            }
            // Written only when the developer changes it from the menu.
            .onChange(of: ui.attentionPresentation) { _, mode in
                UserDefaults.standard.set(mode.rawValue, forKey: Self.attentionPresentationKey)
            }
            .onChange(of: ui.drawerPinned) { _, pinned in
                UserDefaults.standard.set(pinned, forKey: Self.attentionPanelPinnedKey)
            }
            // Written only when the developer moves the divider: nothing else sets the share.
            .onChange(of: ui.splitFraction) { _, fraction in
                UserDefaults.standard.set(fraction, forKey: Self.coordinatorSplitKey)
            }
    }

    /// Follows a run or project link: shows the run's wall or the project's overview, by exact ID,
    /// on the service the app is using. It only navigates: nothing is started, stopped or sent,
    /// and the service in use is never changed for a link. A target the service doesn't list yet
    /// (a run just started from Terminal, whose stream hasn't arrived) is waited for, bounded;
    /// one that never shows leaves the window where it is and says so. A newer link takes over.
    /// The lookup is the window's Agents session's one task, so it ends when the window leaves the
    /// router and never outlives the window.
    @MainActor static func follow(_ link: CommanderLink, in ui: CockpitPresentationState, model: CommanderWindowServices) {
        model.agentsSession.follow(link) { [weak model] result in
            guard let model else { return }
            switch result {
            case .missing(let link, let serviceName):
                model.notice = "Couldn’t open the link. \(link.subject) isn’t on \(serviceName)."
            case .found(.run(let id)):
                ui.showRun(id, current: model.selectedID, selectRun: { model.select($0) })
            case .found(.project(let id)):
                ui.showProject(id)
            }
        }
    }

    /// The window's sessions, one per system plugin, made once and kept for as long as the window
    /// shows. Each reads the model that owns its state when a view asks, so the view follows it.
    private func installedSessions() -> WindowSessions {
        let sessions = sessions
        guard !sessions.holdsLiveSessions else { return sessions }
        let ui = ui, model = model, network = network, actions = networkActions
        // Each is filed under its plugin's ID (SystemPluginList.swift).
        sessions.installLive(
            agents: model.agentsSession,
            network: NetworkWindowSession(
                network: { ShellNetwork(model: network) }, actions: actions,
                page: { place, go in
                    AnyView(LiveNetworkPage(place: place, model: network, state: ui.networkPages, go: go,
                                            openPanel: actions.openNetworkPanel))
                },
                // The wall's live work, read from the network model as values.
                wall: { WallLiveWork(model: network, workers: model.workspacePresentation.selected?.wall.workers.map(\.id) ?? []) },
                wallActions: .live(network, pages: ui.networkPages)),
            teamsPage: { place, go in
                AnyView(LiveTeamsPage(place: place, model: network, state: ui.teamsPages, go: go,
                                      share: { resource, server in
                                          // The grant sheet is the network pages' own, on Shared.
                                          guard actions.answers.prepareGrant(server, nil, resource, []) else { return }
                                          ui.networkPages.selection.grant = server
                                          go(NetworkPlace.shared)
                                      },
                                      recommendations: model.pluginReleases.recommendationsContext(plugins: model.plugins)))
            },
            linkedTeamsPlace: { ui.teamsPages.pages.selection.linkedWorkspace?.link.place },
            hosts: { model.hostsContext },
            harnesses: { HarnessesContext(feed: model.harnesses) },
            harnessShown: Binding(get: { ui.harnessShown }, set: { ui.harnessShown = $0 }),
            // Staged adapter updates, for the Harnesses plugin's title-bar notice.
            adapterUpdates: model.adapterUpdates,
            plugins: { PluginsContext(feed: model.plugins, releases: model.pluginReleases, registry: model.contributions.registry) },
            mqtt: {
                MQTTContext(feed: model.mqtt, openWebUI: { [address = model.mqtt.address] in
                    _ = NSWorkspace.shared.open(MQTTBridge.webUI(address))
                })
            })
        return sessions
    }

    /// The network intents the shell may ask for: the same model methods the tray calls.
    private var networkActions: ShellNetworkActions {
        // Both are references, so the actions outlive this value of the view in the window's session.
        let network = network, ui = ui, sessions = sessions
        // The network panel's window belongs to the session that owns it, asked for when it is used.
        // The sessions keep these actions, so the opener holds them weakly: the window owns them.
        let showPanel: @MainActor () -> Void = { [weak sessions] in sessions?.showNetworkPanel() }
        var panel: (@MainActor () -> Void)?
        if network.client != nil { panel = showPanel }
        return ShellNetworkActions(
            answers: .live(network),
            openNetworkPanel: panel,
            // The window opens the approval on its own page. The tray stays where it is.
            openLink: { link in
                if case .approval(let id, let server) = link { ui.networkPages.open(.share(server, .approval(id))) }
            },
            reviewAccess: { pending in
                // Fills the grant sheet from the request; Approvals then hosts it beside the request.
                guard network.share.prepareGrant(on: pending.server, handle: pending.item.requester,
                                                 resourceID: pending.item.resource, actions: Set(pending.item.actions)) else { return false }
                ui.networkPages.selection.grant = pending.server
                return true
            },
            // The host menu acts on the shared model, and opens the network panel's own pages in
            // its window, so the window and the tray show one hosting state.
            hosting: ShellHostingActions(
                start: { network.host.start() },
                stop: { network.host.stop() },
                addHosted: {
                    network.addHostedServer()
                    showPanel()
                },
                addServer: {
                    network.startAddServer()
                    showPanel()
                },
                openHosting: {
                    network.go(.hosting)
                    showPanel()
                }))
    }

    private var actions: WorkspaceIntents {
        model.workspaceIntents
    }
}
