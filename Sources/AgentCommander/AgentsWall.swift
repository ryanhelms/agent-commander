import SwiftUI

// ATOMIC LEVEL: Page composition (the Agents system plugin).
// The coordinator wall of one run, as the Agents feature draws it: the run's header over the
// split, the coordinator's pane, and the worker region, which is the wall, a zoomed worker, an
// opened group or a remote worker's output.
//
//   WallOpenGroup   the group the worker pane shows, with the names of the levels above
//   AgentsWall      the view, which the Agents wall page builds (AgentsSystemPlugin.swift)
//
// The Agents presentation session keeps the wall's group navigation. Each draw receives the run,
// overlay slots, keyboard target and tile builder from WindowRunWorkspace. The window also tracks
// focus history for the reply and remote panes that share its keyboard focus.

/// The group the worker pane shows, with the names of every opened group down to it.
struct WallOpenGroup {
    /// The parent, its direct children and what is under each branch child.
    let inside: GroupInside
    /// Names of the opened groups, outermost first. The last is this group's.
    let trail: [String]

    var parent: WorkerPresentation { inside.parent }
    func hasChild(_ workerID: String) -> Bool { inside.children.contains { $0.id == workerID } }

    /// The innermost group of a route the wall still lists. Nil on the wall.
    init?(route: WallRoute, in run: RunContent) {
        guard let id = route.groupID, let inside = run.wall.inside(id) else { return nil }
        let names = Dictionary(run.wall.workers.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        self.inside = inside
        trail = route.groups.compactMap { names[$0.groupID] }
    }
}

/// One run's coordinator wall. The tile is the window's worker console for a wall tile, a focused
/// worker or a pinned parent: the wall places it and never builds it.
struct AgentsWall: View {
    /// This draw's values and what the wall asks of the window it is drawn in.
    let window: WindowRunWorkspace
    /// The opened group the pane is in, while the wall still lists it.
    private let group: WallOpenGroup?

    init(window: WindowRunWorkspace) {
        self.window = window
        // Where the worker pane is, as far as the wall still lists it. Derived at every draw, so
        // a passive update that removes a group only changes what is drawn.
        let ui = window.workspace.ui
        let route = SystemPlugins.wallNavigation(for: ui).route(in: window.run, zoomedWorkerID: ui.zoomedWorkerID)
        group = WallOpenGroup(route: route, in: window.run)
    }

    @Environment(\.theme) private var theme

    private var run: RunContent { window.run }
    /// The zoomed worker, while the run still lists it.
    private var zoomed: WorkerPresentation? { window.zoomed }
    /// The window's values, presentation state and keyboard focus at this draw.
    private var workspace: WindowWorkspace { window.workspace }
    /// What the system plugins draw over the workspace now, by the split's slot.
    private var overlays: WindowOverlays { window.overlays }
    /// The worker region is open: the run lists a worker, or a remote worker is zoomed.
    private var showsWorkerPane: Bool { window.showsWorkerPane }
    private var presentationChoice: Binding<AttentionPresentation> { window.presentationChoice }
    /// The window's plugin sessions, for the network's work on the wall. Nil without the
    /// redesigned shell, where the network's own band and zoom stand in.
    private var sessions: WindowSessions? { window.sessions }
    private var content: WorkspacePresentation { workspace.content }
    private var ui: CockpitPresentationState { workspace.ui }
    private var navigation: AgentsWallNavigation { SystemPlugins.wallNavigation(for: ui) }
    private var actions: WorkspaceIntents { workspace.actions }
    private var focus: WindowFocus { workspace.focus }
    private var isOnline: Bool { content.connection == .online }
    /// The pane that has the keyboard: the coordinator or a worker, by worker ID.
    private var paneFocus: String? { focus.panes.wrappedValue }

    private func tile(_ worker: WorkerPresentation, variant: WorkerPaneVariant, identityOnly: Bool = false) -> AnyView {
        window.tile(worker, variant, identityOnly)
    }

    /// The ⌘[ hint for the level the pane is at: the wall, or the group it goes back to.
    private func backTitle(trail: [String]) -> String { trail.isEmpty ? "Return to wall" : "Back to group" }

    var body: some View {
        // The coordinator is the same view with the worker region open or closed, so the first
        // worker arriving, or the last one leaving, changes its width and nothing else.
        // The split keeps a slot for each overlay: where it sits among the panes and how wide
        // it is. What shows in a slot is its plugin's.
        let bound = Bindable(ui)
        let shown = overlays
        CoordinatorSplit(fraction: bound.splitFraction, showsTrailing: showsWorkerPane,
                         showsFloating: shown.floating != nil,
                         showsDrawer: shown.side != nil, drawerPinned: shown.sidePinned) {
            VStack(spacing: 0) {
                RunHeader(run: run, canStop: run.canStop && isOnline && !content.isStopping,
                          showingDetails: bound.showingRunDetails,
                          showRuns: { ui.showingRunChooser = true },
                          showProject: window.showProject,
                          stop: { ui.showingStopConfirmation = true },
                          share: content.runs.first { $0.id == run.id }.flatMap {
                              MultiplayerShareLauncher.action(.repo(path: $0.path, name: $0.project))
                          })
                if let target = ui.returnTarget, target.runID != run.id {
                    Hairline()
                    ReturnStrip(target: target, goBack: { window.followReturn(target) },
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
        .onAppear { sessions?.wallActions.appeared() }
        .onDisappear { sessions?.wallActions.disappeared() }
        // The last worker left: a pane that had the keyboard is gone, and the window moves it.
        .onChange(of: showsWorkerPane) { _, open in if !open { window.workerPaneClosed() } }
        // A worker moved into or out of a group: the window keeps the keyboard with it.
        .onChange(of: WallFocus.placement(of: run.wall)) { old, new in window.regrouped(old, new) }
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
                let inspectors = SystemPlugins.consoleInspectors(for: ui)
                let consoleIntents = SystemPlugins.consoleIntents(in: ui)
                CoordinatorConsole(coordinator: coordinator, assignment: run.task, startedAt: run.startedAt,
                                   awaiting: run.awaiting, isKeyFocused: paneFocus == coordinator.id,
                                   sendMessage: sendMessage, sendFollowUp: coordinatorFollowUp(coordinator),
                                   source: inspectors.sourceAccess(coordinator, content: content, intents: consoleIntents),
                                   providerSession: inspectors.providerSessionAccess(coordinator, intents: consoleIntents)) { request in
                    window.open(request)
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
            let remote = sessions?.wall.remoteWorkers.first { $0.id == remoteID }
            let name = sessions == nil
                ? MultiplayerModel.shared.share.remoteWorkers.first { $0.id == remoteID }?.agent ?? "Remote worker"
                : remote?.agent ?? "Remote worker"
            VStack(spacing: 0) {
                SectionBar {
                    WallCrumb(name: name, back: { window.back() }) { MultiplayerReadOnlyBadge() }
                } trailing: {
                    HStack(spacing: 12) {
                        // The hand-off's report, artifacts and thread are on its page.
                        if let remote, sessions != nil {
                            Button("Open hand-off") { openWork(.handoff, request: remote.request, on: remote.server) }
                                .buttonStyle(ThemeButtonStyle(compact: true))
                                .help("Open this hand-off in Hand-offs: its report, what it left to apply, and its thread")
                        }
                        KeyHint(keys: "⌘[", title: "Return to wall") { window.back() }
                        AttentionPresentationMenu(selection: presentationChoice)
                    }
                }
                if let sessions {
                    if let zoom = sessions.wallActions.zoom {
                        zoom(remoteID) { window.back() }
                    } else {
                        Color.clear.onAppear { ui.zoomedRemoteWorkerID = nil }
                    }
                } else {
                    MultiplayerRemoteWorkerZoomHost(model: .shared, workerID: remoteID) { window.back() }
                }
            }
        } else if let group, zoomed.map({ group.hasChild($0.id) }) ?? true {
            // An opened group: its parent pinned over its direct children, or over one zoomed child.
            groupRegion(group)
        } else if let zoomed = zoomed {
            // Inside an opened group this is a worker the group does not hold as a child (its own
            // parent, or one a request pointed at): the crumb keeps the path, and back returns to it.
            let trail = group?.trail ?? []
            VStack(spacing: 0) {
                SectionBar {
                    WallCrumb(trail: trail, name: zoomed.name, back: { window.back() })
                } trailing: {
                    HStack(spacing: 12) {
                        KeyHint(keys: "⌘[", title: backTitle(trail: trail)) { window.back() }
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
                WorkerWall(layout: run.wall, collapsed: navigation.collapsedGroups,
                           scrollOffset: Bindable(navigation).scrollOffset, reveal: navigation.reveal,
                           toggleGroup: { id in window.toggleGroup(id) },
                           openGroup: { id in window.openGroup(id) }) { worker in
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
                    if sessions != nil, content.selectedProject != nil {
                        KeyHint(keys: "⌘[", title: "Project") { window.back() }
                    }
                    KeyHint(keys: "⌘1", title: "Coordinator") { window.focusCoordinator() }
                    KeyHint(keys: "⇧⌘A", title: "Next request", isEnabled: !content.pending.isEmpty) { window.nextRequest() }
                    KeyHint(keys: "⌘]", title: "Zoom worker", isEnabled: count > 0) { window.zoomFocused() }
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
    private func groupRegion(_ group: WallOpenGroup) -> some View {
        let child = zoomed
        // The crumb names the levels above what is shown: over the children that is every opened
        // group but this one, over a zoomed child it is all of them.
        let trail = child == nil ? Array(group.trail.dropLast()) : group.trail
        let count = group.inside.children.count
        return VStack(spacing: 0) {
            SectionBar {
                WallCrumb(trail: trail, name: child?.name ?? group.parent.name, back: { window.back() }) {
                    if child == nil { WallCount(count: count, noun: count == 1 ? "nested worker" : "nested workers") }
                }
            } trailing: {
                HStack(spacing: 12) {
                    KeyHint(keys: "⌘[", title: backTitle(trail: trail)) { window.back() }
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
                    KeyHint(keys: "⌘1", title: "Coordinator") { window.focusCoordinator() }
                    KeyHint(keys: "⇧⌘A", title: "Next request", isEnabled: !content.pending.isEmpty) { window.nextRequest() }
                    KeyHint(keys: "⌘]", title: "Zoom worker") { window.zoomFocused() }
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
    private func groupWall(_ group: WallOpenGroup) -> some View {
        let id = group.parent.id
        let offset = Binding<CGFloat>(get: { navigation.groupScrollOffsets[id] ?? 0 },
                                      set: { navigation.groupScrollOffsets[id] = $0 })
        return WorkerWall(layout: group.inside.wall, collapsed: [],
                          scrollOffset: offset, reveal: navigation.reveal,
                          toggleGroup: { _ in }) { worker in
            VStack(spacing: 0) {
                tile(worker, variant: .wall).frame(maxWidth: .infinity, maxHeight: .infinity)
                if let nested = group.inside.branches[worker.id] {
                    WallBranchDock(name: worker.name, status: GroupBranchStatus(nested: nested)) { window.openGroup(worker.id) }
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
        if let sessions {
            let wall = sessions.wall
            Group {
                // The band draws nothing, and takes no room, when it has nothing to show.
                WallRemoteBand(workers: wall.remoteWorkers, work: wall.work, now: wall.now,
                               zoom: { worker in
                                   ui.zoomedWorkerID = nil
                                   ui.zoomedRemoteWorkerID = worker.id
                               },
                               openHandoffs: { window.show(NetworkPlace.handoffs) },
                               openWork: { item in openWork(item.kind, request: item.request, on: item.server) },
                               focus: focus.remoteTiles)
                    .transition(.opacity)
            }
            .animation(theme.motion.animation(theme.motion.standard), value: wall.remoteWorkers.isEmpty && wall.work.isEmpty)
            .onAppear { sessions.wallActions.appeared() }
            .onDisappear { sessions.wallActions.disappeared() }
        } else {
            MultiplayerRemoteWorkerBand(model: .shared, onZoom: { worker in
                ui.zoomedWorkerID = nil
                ui.zoomedRemoteWorkerID = worker.id
            }, focus: focus.remoteTiles)
        }
    }

    /// Who holds control of this worker and what a friend suggests for it, under its tile.
    @ViewBuilder private func controlDock(for worker: WorkerPresentation) -> some View {
        if let sessions {
            let wall = sessions.wall
            WallControlDock(controls: wall.controls(forWorker: worker.id), suggestions: wall.suggestions(forWorker: worker.id),
                            now: wall.now, isBusy: wall.isBusy,
                            takeBack: { control in sessions.wallActions.takeBack(control) },
                            openShared: { window.show(NetworkPlace.shared) },
                            review: { suggestion in
                                sessions.networkActions.openLink(.approval(id: suggestion.approval, server: suggestion.server))
                                window.show(NetworkPlace.approvals)
                            })
        }
    }

    /// Opens a hand-off, a review or a fan-out in the network and goes to the page that shows it.
    private func openWork(_ kind: MultiplayerRemoteWork.Kind, request: String, on server: String) {
        guard let sessions else { return }
        sessions.wallActions.openWork(kind, request, server)
        window.show(WallLiveWork.place(for: kind))
    }
}
