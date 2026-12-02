import SwiftUI

// ATOMIC LEVEL: Values (zooming into a group of workers).
// The worker pane's group values, layout rules, and per-window navigation. The route and layout
// rules can be exercised without a window.
//
//   WallLayout.children(of:)  a worker's direct children, in the wall's order
//   WallLayout.inside(_:)     what an opened group shows (GroupInside): its parent, its direct
//                             children as peers, and what is under each branch child
//   GroupBranchStatus         what a branch child's dock says about the workers under it
//   GroupZoomLevel            one opened group, with the pane the keyboard returns to
//   WallRoute                 where the worker pane is: the opened groups, then a zoomed worker
//   AgentsWallNavigation      the wall’s group path, scroll positions and pane return behavior
//   GroupZoomPlan             how the pinned parent is drawn for one height

// MARK: - Direct children

extension WallLayout {
    /// Every worker's direct children by the parent's ID, in the wall's order. A nested worker
    /// whose own parent is not in its group (an older record, a parent that left) counts as a
    /// direct child of the group's parent, so no worker is ever unreachable.
    var directChildren: [String: [WorkerPresentation]] {
        var children: [String: [WorkerPresentation]] = [:]
        for group in groups {
            let nested = group.members
            let ids = Set(nested.map(\.id)).union([group.parent.id])
            var own: [String: [WorkerPresentation]] = [:]
            for worker in nested {
                let named = worker.parentID.flatMap { ids.contains($0) && $0 != worker.id ? $0 : nil }
                own[named ?? group.parent.id, default: []].append(worker)
            }
            // A parent cycle would leave its workers under no one: they go under the group's parent.
            var reached: Set<String> = [group.parent.id]
            var queue = [group.parent.id]
            while let next = queue.popLast() {
                for child in own[next] ?? [] where reached.insert(child.id).inserted { queue.append(child.id) }
            }
            for worker in nested where !reached.contains(worker.id) {
                own = own.mapValues { $0.filter { $0.id != worker.id } }
                own[group.parent.id, default: []].append(worker)
            }
            children.merge(own.filter { !$0.value.isEmpty }) { first, _ in first }
        }
        return children
    }

    /// A worker's direct children, in the wall's order. Empty for a worker with none, and for one
    /// the wall does not list.
    func children(of workerID: String) -> [WorkerPresentation] { directChildren[workerID] ?? [] }

    /// What one group shows when it is opened. Nil when the wall does not list the worker or it
    /// has no children.
    func inside(_ groupID: String) -> GroupInside? {
        let children = directChildren
        guard let direct = children[groupID], !direct.isEmpty,
              let parent = workers.first(where: { $0.id == groupID }) else { return nil }
        func descendants(of id: String, seen: inout Set<String>) -> [WorkerPresentation] {
            (children[id] ?? []).flatMap { child -> [WorkerPresentation] in
                guard seen.insert(child.id).inserted else { return [] }
                return [child] + descendants(of: child.id, seen: &seen)
            }
        }
        var branches: [String: [WorkerPresentation]] = [:]
        for child in direct {
            var seen: Set<String> = [groupID, child.id]
            let below = descendants(of: child.id, seen: &seen)
            if !below.isEmpty { branches[child.id] = below }
        }
        return GroupInside(parent: parent, children: direct, branches: branches)
    }
}

/// An opened group: the worker that delegated and its direct children. Every direct child is a
/// peer in one grid, whether or not it has children of its own.
struct GroupInside: Equatable {
    let parent: WorkerPresentation
    /// The parent's direct children, in the wall's order.
    let children: [WorkerPresentation]
    /// Everything under each child that has children of its own, by that child's ID. None of it
    /// is tiled until the child's own group is opened; the child's dock counts it and says what
    /// it waits for.
    let branches: [String: [WorkerPresentation]]

    /// The children as a wall of standalone tiles, so the wall's own plan sizes them.
    var wall: WallLayout { WallLayout(leaves: children) }
}

/// What a branch child's dock says about the workers under it, whose tiles are not drawn.
struct GroupBranchStatus: Equatable {
    let count: Int
    let hasRequest: Bool
    let hasDisconnected: Bool
    /// Hosts whose persistent SSH link is reconnecting, named together. Nil when none is.
    let reconnectingHost: String?

    init(nested: [WorkerPresentation]) {
        count = nested.count
        hasRequest = nested.contains { $0.request != nil }
        hasDisconnected = nested.contains(where: \.isDisconnected)
        let hosts = Set(nested.filter(\.hostIsReconnecting).map(\.host)).sorted()
        reconnectingHost = hosts.isEmpty ? nil : hosts.joined(separator: ", ")
    }

    var countLabel: String { count == 1 ? "1 nested worker" : "\(count) nested workers" }

    /// What VoiceOver reads for the dock: the same words as a folded group's heading.
    func spoken(name: String) -> String {
        NestedWorkerGroupLabel.spoken(name: name, nestedCount: count, collapsed: true, hasRequest: hasRequest,
                                      hasDisconnected: hasDisconnected, reconnectingHost: reconnectingHost)
    }
}

// MARK: - Route

/// One group the developer opened, by its parent's stable ID.
struct GroupZoomLevel: Equatable {
    let groupID: String
    /// The pane that held the keyboard where this group was opened from. Going back returns it.
    var returnFocus: String? = nil
}

/// Where the worker pane is: the wall, a group opened inside it, a group opened inside that one,
/// and last a zoomed worker. Going back always leaves exactly one of these.
struct WallRoute: Equatable {
    /// The opened groups, outermost first. Empty on the wall.
    var groups: [GroupZoomLevel] = []
    var zoomedWorkerID: String? = nil

    /// What going back one level left.
    enum Back: Equatable {
        /// A zoomed worker, back to the group or the wall it was zoomed in.
        case unzoomed(String)
        /// A group, back to the group or the wall it was opened from.
        case closed(GroupZoomLevel)
    }

    /// The group whose children the pane shows. Nil on the wall.
    var groupID: String? { groups.last?.groupID }

    /// Opens a group from where the route is now. A group that is not a direct child of the open
    /// one is opened from the wall, so the path is always a true line of parents.
    mutating func open(_ groupID: String, from focus: String?, in layout: WallLayout) {
        guard self.groupID != groupID else { zoomedWorkerID = nil; return }
        let level = GroupZoomLevel(groupID: groupID, returnFocus: focus)
        if let current = self.groupID, layout.children(of: current).contains(where: { $0.id == groupID }) {
            groups.append(level)
        } else {
            groups = [level]
        }
        zoomedWorkerID = nil
    }

    /// Goes back exactly one level: a zoomed worker to its group or the wall, a nested group to
    /// the group it was opened from, the outer group to the wall. Nil on the wall.
    mutating func back() -> Back? {
        if let workerID = zoomedWorkerID {
            zoomedWorkerID = nil
            return .unzoomed(workerID)
        }
        return groups.popLast().map(Back.closed)
    }

    /// The route the wall can still show. A group that is gone, has lost its last child or is no
    /// longer a child of the group before it ends the path there, so the pane falls back to the
    /// nearest level that survives. A zoomed worker that is gone falls back to its level.
    func surviving(in layout: WallLayout) -> WallRoute {
        let children = layout.directChildren
        var kept: [GroupZoomLevel] = []
        for level in groups {
            guard !(children[level.groupID] ?? []).isEmpty else { break }
            if let outer = kept.last, !(children[outer.groupID] ?? []).contains(where: { $0.id == level.groupID }) { break }
            if kept.isEmpty, !layout.workers.contains(where: { $0.id == level.groupID }) { break }
            kept.append(level)
        }
        let zoomed = zoomedWorkerID.flatMap { id in layout.workers.contains { $0.id == id } ? id : nil }
        return WallRoute(groups: kept, zoomedWorkerID: zoomed)
    }

    /// The panes drawn at the route's level while no worker is zoomed: the open group's parent and
    /// its direct children, or the wall's tiles. On the wall a tile inside a folded group is not
    /// drawn; an opened group draws every direct child.
    func shownPanes(in layout: WallLayout, collapsed: Set<String>) -> [String] {
        guard let groupID else {
            return layout.leaves.map(\.id) + layout.groups.filter { !collapsed.contains($0.id) }.flatMap { $0.all.map(\.id) }
        }
        guard let inside = layout.inside(groupID) else { return [] }
        return [inside.parent.id] + inside.children.map(\.id)
    }

    /// The pane the keyboard goes to after `back`, on the route as it is now. After a zoom: the
    /// worker that was zoomed. After a group: the pane that held the keyboard when it was opened,
    /// then the group's own tile. Each only while the level draws it; otherwise the open group's
    /// parent, the coordinator, or the first pane drawn.
    func focus(after back: Back, in layout: WallLayout, collapsed: Set<String>, coordinator: String?) -> String? {
        let shown = shownPanes(in: layout, collapsed: collapsed)
        let preferred: [String?]
        switch back {
        case .unzoomed(let workerID): preferred = [workerID]
        case .closed(let level): preferred = [level.returnFocus, level.groupID]
        }
        for case let id? in preferred where id == coordinator || shown.contains(id) { return id }
        return groupID ?? coordinator ?? shown.first
    }
}

// MARK: - Window presentation

/// Agents keeps the run form's seed and the wall's navigation together in its presentation slot.
@MainActor
final class AgentsPresentationSession: WindowSession {
    let newRun = AgentsNewRunSession()
    let wall = AgentsWallNavigation()
    let consoleInspectors = AgentsConsoleInspectors()
    var consoleIntents = AgentsConsoleIntents()
}

/// A press on a contributed control that opened a plugin place: the control, the run whose wall
/// the window showed, and the place. The control is a wall tile or work list row, or a row of the
/// PiP of one request.
struct WallContributionDeparture: Equatable {
    let runID: String
    let key: String
    let place: String
    /// The request whose PiP row was pressed, where `key` is that row's entry ID. Nil for a
    /// control on the wall.
    var request: String? = nil

    /// Back returns to the wall only from the place the press opened, while it still shows.
    func isWayBack(from shown: String, composing: Bool) -> Bool {
        !composing && shown == place && shown != LiveShell.wall
    }
}

/// What Back returns the keyboard to on one run's wall: a contributed control, or the coordinator
/// when `key` is nil (the press was on a PiP row, which the PiP returns to itself). A return is
/// taken within a second of Back or not at all, so a wall that shows later moves nothing.
struct WallContributionReturn: Equatable {
    let runID: String
    let key: String?
    var at = Date()

    func isFresh(at now: Date = Date()) -> Bool { now.timeIntervalSince(at) < 1 }
}

@Observable @MainActor
final class AgentsWallNavigation {
    private var groups: [GroupZoomLevel] = []
    var groupScrollOffsets: [String: CGFloat] = [:]
    private(set) var collapsedGroups = Set<String>()
    var scrollOffset: CGFloat = 0
    private(set) var reveal: WallReveal?
    private(set) var footerReveal: WallFooterReveal?
    /// The contributed control whose press opened a plugin place, kept while that place may still
    /// be the one showing (WallContributions.swift). It moves nothing by itself. The place reads
    /// it to offer its Back button, so it is observed.
    private(set) var contributionDeparture: WallContributionDeparture?
    /// Set only by Back from that place: the control the wall returns the keyboard to. The wall
    /// takes it once.
    private(set) var contributionReturn: WallContributionReturn?

    var hasOpenGroup: Bool { !groups.isEmpty }

    func setPreviewGroups(_ ids: [String]) {
        groups = ids.map { GroupZoomLevel(groupID: $0) }
    }

    /// A passive update that invalidates a level only changes what is drawn.
    func route(in run: RunContent, zoomedWorkerID: String?) -> WallRoute {
        WallRoute(groups: groups, zoomedWorkerID: zoomedWorkerID).surviving(in: run.wall)
    }

    func open(_ groupID: String, in run: RunContent, ui: CockpitPresentationState, from paneFocus: String?) {
        var route = route(in: run, zoomedWorkerID: ui.zoomedWorkerID)
        route.open(groupID, from: paneFocus ?? ui.lastPaneFocusID, in: run.wall)
        ui.zoomedRemoteWorkerID = nil
        ui.zoomedWorkerID = route.zoomedWorkerID
        groups = route.groups
        // A group opened again starts at the top. Returning to a group keeps its scroll position.
        groupScrollOffsets[groupID] = nil
        ui.returnFocusWorkerID = groupID
    }

    /// True when Back left a zoom or group, including a zoom whose worker vanished.
    func back(in run: RunContent, ui: CockpitPresentationState, refocus: (String) -> Void,
              revealAfterReturn: (String) -> Void) -> Bool {
        if backFromContributedPlace(runID: run.id, ui: ui) { return true }
        var route = route(in: run, zoomedWorkerID: ui.zoomedWorkerID)
        let stale = ui.zoomedWorkerID
        guard let back = route.back() else {
            ui.zoomedWorkerID = nil
            groups = []
            guard let stale else { return false }
            returnToTile(stale, in: run, ui: ui, refocus: refocus, revealAfterReturn: revealAfterReturn)
            return true
        }
        ui.zoomedWorkerID = route.zoomedWorkerID
        groups = route.groups
        switch back {
        case .unzoomed(let workerID):
            if route.groupID == nil {
                returnToTile(workerID, in: run, ui: ui, refocus: refocus, revealAfterReturn: revealAfterReturn)
                return true
            }
        case .closed(let level):
            groupScrollOffsets[level.groupID] = nil
        }
        let target = route.focus(after: back, in: run.wall, collapsed: collapsedGroups, coordinator: run.coordinator?.id)
        ui.returnFocusWorkerID = target
        if let target {
            refocus(target)
            if case .unzoomed = back, target != run.coordinator?.id { revealAfterReturn(target) }
        }
        return true
    }

    private func returnToTile(_ preferred: String, in run: RunContent, ui: CockpitPresentationState,
                              refocus: (String) -> Void, revealAfterReturn: (String) -> Void) {
        let target = WallFocus.returnTarget(preferred: preferred, layout: run.wall, coordinator: run.coordinator?.id)
        ui.returnFocusWorkerID = target
        guard let target else { return }
        if let group = WallFocus.foldedGroup(hiding: target, layout: run.wall, collapsed: collapsedGroups) {
            collapsedGroups.remove(group)
        }
        refocus(target)
        if target != run.coordinator?.id { revealAfterReturn(target) }
    }

    func drawsPane(_ pane: String, in run: RunContent, ui: CockpitPresentationState) -> Bool {
        if pane == run.coordinator?.id { return true }
        guard ui.zoomedRemoteWorkerID == nil, run.wall.workers.contains(where: { $0.id == pane }) else { return false }
        if let zoomed = ui.zoomedWorkerID { return zoomed == pane || hasOpenGroup }
        if hasOpenGroup { return true }
        return WallFocus.foldedGroup(hiding: pane, layout: run.wall, collapsed: collapsedGroups) == nil
    }

    func regrouped(from old: [String: String], to new: [String: String], held: String?,
                   ui: CockpitPresentationState, focus: WindowFocus, textHasKeyboard: @escaping () -> Bool) {
        guard let held, WallFocus.regrouped(held, from: old, to: new) else { return }
        Task {
            // AppKit can clear the first focus set after views move.
            for delay in [120, 240] {
                try? await Task.sleep(for: .milliseconds(delay))
                guard ui.zoomedWorkerID == nil, ui.zoomedRemoteWorkerID == nil else { return }
                if WallFocus.restoresFocus(paneFocus: focus.panes.wrappedValue, replyFocus: focus.replies.wrappedValue,
                                          textHasKeyboard: textHasKeyboard()) {
                    focus.panes.wrappedValue = held
                }
            }
            if focus.panes.wrappedValue == held { revealTile(held) }
        }
    }

    func toggleGroup(_ id: String) {
        if collapsedGroups.contains(id) { collapsedGroups.remove(id) } else { collapsedGroups.insert(id) }
    }

    func revealTile(_ workerID: String) {
        reveal = WallReveal(workerID: workerID, token: (reveal?.token ?? 0) + 1)
    }

    /// Brings a control of the wall's footer into view, by its frame in the wall's viewport.
    func revealFooter(_ frame: CGRect) {
        footerReveal = WallFooterReveal(frame: frame, token: (footerReveal?.token ?? 0) + 1)
    }

    /// Back from the plugin place a tile, a work list row or a PiP row opened is the wall of the
    /// run it was pressed on, as it was left. True when Back did that. From any other place the
    /// press is over, Back is as before and this is false. The place's Back button and Return to
    /// wall (⌘[) both come here first, before a zoom or a group is looked at.
    func backFromContributedPlace(runID: String?, ui: CockpitPresentationState) -> Bool {
        guard let left = contributionDeparture else { return false }
        contributionDeparture = nil
        guard left.isWayBack(from: ui.shellPlace, composing: ui.composingRun) else { return false }
        ui.shellPlace = LiveShell.wall
        // Another run's wall comes back without a control to return to.
        guard left.runID == runID else { return true }
        if let request = left.request {
            // The PiP returns the keyboard to its own row. The window's goes to the coordinator,
            // which keeps it when the row is gone.
            ui.contributedRowReturn = ContributedRowReturn(request: request, row: left.key)
            contributionReturn = WallContributionReturn(runID: left.runID, key: nil)
        } else {
            contributionReturn = WallContributionReturn(runID: left.runID, key: left.key)
        }
        return true
    }

    /// The run whose wall Back returns to from the place `shown`, while a contributed control's
    /// press is still the way the window got there. Nil on any other visit to the place.
    func wayBack(from shown: String, composing: Bool) -> String? {
        guard let left = contributionDeparture, left.isWayBack(from: shown, composing: composing) else { return nil }
        return left.runID
    }

    /// A press on a contributed control is about to open `place` in the window that shows
    /// `runID`'s wall. `request` names the request whose PiP row was pressed.
    func leavesWall(from key: String, runID: String, to place: String, request: String? = nil) {
        contributionReturn = nil
        contributionDeparture = WallContributionDeparture(runID: runID, key: key, place: place, request: request)
    }

    /// The wall is on screen. A press that is still kept did not come back by Back: the person
    /// reached the wall another way, so the press is over and nothing is returned to.
    func wallShown() {
        contributionDeparture = nil
    }

    /// What Back returns the keyboard to on `runID`'s wall, once. Nil when there is no return,
    /// when the wall now shows another run, or when Back was more than a second ago.
    func takeContributionReturn(runID: String?, now: Date = Date()) -> WallContributionReturn? {
        guard let kept = contributionReturn else { return nil }
        contributionReturn = nil
        return kept.runID == runID && kept.isFresh(at: now) ? kept : nil
    }

    func resetForRun() {
        collapsedGroups.removeAll()
        groups = []
        groupScrollOffsets = [:]
        scrollOffset = 0
        contributionDeparture = nil
        contributionReturn = nil
    }
}

// MARK: - Plan

/// How the open group's parent is pinned for one height of the room under the crumb. The parent's
/// form and height come from that height alone, never from what is under it, so the parent is the
/// same mounted tile over its children and over a zoomed child, and its terminal stays attached.
struct GroupZoomPlan: Equatable {
    enum Parent: Equatable {
        /// The parent's wall tile, at this height.
        case tile(height: CGFloat)
        /// The parent's identity and status alone: its title bar and its status line.
        case strip
    }

    /// The share of the height the parent's tile takes, and the range it stays in.
    static let tileShare: CGFloat = 0.34
    static let tileHeights: ClosedRange<CGFloat> = 170...280
    /// The key hints under the children's grid. A zoomed child has none, and takes that room.
    static let hintsHeight: CGFloat = 20

    let parent: Parent
    /// Height the hints take under the content: under the grid only.
    let hints: CGFloat
    /// Room for the children's grid or the zoomed child under a tile and its gap. Nil under the
    /// strip, whose height is its own.
    let content: CGFloat?

    /// The parent keeps its tile while a row of children, with the hints under it, stays readable
    /// below. A zoomed child is judged by the same room, so selecting one never changes the
    /// parent. In a shorter pane the parent is its identity and status alone, in both states.
    init(height: CGFloat, zoomsChild: Bool) {
        let tile = min(max((height * Self.tileShare).rounded(), Self.tileHeights.lowerBound), Self.tileHeights.upperBound)
        let left = height - tile - Metric.wallRowGap
        hints = zoomsChild ? 0 : Self.hintsHeight
        if left - Self.hintsHeight >= Metric.minimumWallRowHeight {
            parent = .tile(height: tile)
            content = left - hints
        } else {
            parent = .strip
            content = nil
        }
    }
}
