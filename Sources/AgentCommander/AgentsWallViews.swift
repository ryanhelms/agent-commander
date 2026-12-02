import AppKit
import SwiftUI

// MARK: - NestedWorkerGroup

/// A parent worker with the workers it delegated to. The header is a disclosure button, then,
/// where the group can be opened, a separate Open group button.
struct NestedWorkerGroup<Content: View>: View {
    let name: String
    let nestedCount: Int
    let collapsed: Bool
    var hasRequest = false
    /// A worker in the group is disconnected. Shown on the collapsed header, where its tile is hidden.
    var hasDisconnected = false
    /// Hosts of the group's workers whose persistent SSH link is reconnecting, named together.
    /// Shown on the collapsed header, where the tiles are hidden.
    var reconnectingHost: String? = nil
    let toggle: () -> Void
    /// Opens the group in the worker pane: the parent pinned over its direct children. Folded or
    /// expanded, the disclosure stays as it is. Nil where the group cannot be opened.
    var open: (() -> Void)? = nil
    @ViewBuilder let content: Content
    /// The group is part of the wall's frame, so it follows the theme. The tiles inside do not.
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: Space.s) {
                Button(action: toggle) {
                    HStack(spacing: 7) {
                        Image(systemName: collapsed ? "chevron.right" : "chevron.down")
                            .font(.system(size: 9, weight: .semibold)).frame(width: 12)
                        Image(systemName: "arrow.triangle.branch").font(.system(size: 11))
                        Text(name).themeType(theme.wall.groupTitleType).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1)
                        Text(nestedCount == 1 ? "1 nested worker" : "\(nestedCount) nested workers")
                            .themeType(theme.wall.groupNoteType).lineLimit(1)
                        Spacer(minLength: 8)
                        if collapsed && hasDisconnected { StatusLabel(.disconnected, size: 10.5) }
                        if collapsed, let reconnectingHost {
                            HostLinkStatus(host: reconnectingHost, style: .label, size: 10.5)
                        }
                        if collapsed && hasRequest {
                            StatusLabel(text: "Needs input", tone: .attention, symbol: "questionmark.circle.fill", size: 10.5)
                        }
                    }
                    .foregroundStyle(.inkSecondary)
                    .frame(minHeight: Metric.groupHeaderHeight)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(NestedWorkerGroupLabel.spoken(name: name, nestedCount: nestedCount, collapsed: collapsed,
                                                                  hasRequest: hasRequest, hasDisconnected: hasDisconnected,
                                                                  reconnectingHost: reconnectingHost))
                .accessibilityValue(collapsed ? "Collapsed" : "Expanded")
                .accessibilityHint("Shows or hides this worker group")
                if let open {
                    Button(action: open) {
                        HStack(spacing: 5) {
                            Text("Open group")
                            Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                        }
                        .themeType(theme.type.state)
                        .foregroundStyle(.theme(\.color.secondary))
                        .frame(minHeight: Metric.groupHeaderHeight)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("Show \(name) over the workers it delegated to")
                    .accessibilityLabel("Open group \(name)")
                    .accessibilityHint("Shows this worker pinned over the workers it delegated to")
                }
            }
            if !collapsed { content }
        }
        .wallGroupFrame(bottom: collapsed ? 0 : WallFrameLayout.groupInset)
    }
}

/// What VoiceOver reads for a worker group's heading. A folded group hides its tiles, so the
/// "Needs input" cue its heading shows is spoken with it; an open group's tiles say it themselves.
enum NestedWorkerGroupLabel {
    static func spoken(name: String, nestedCount: Int, collapsed: Bool, hasRequest: Bool,
                       hasDisconnected: Bool, reconnectingHost: String?) -> String {
        "\(name), \(nestedCount) nested" + (collapsed && hasRequest ? ", needs input" : "")
            + (hasDisconnected ? ", a worker is disconnected" : "")
            + (reconnectingHost.map { ", host \($0) reconnecting" } ?? "")
    }
}

// MARK: - WorkerWall

/// Multirow wall, laid out from a `WallPlan`. Standalone workers fill rows of up to three columns;
/// each parent with nested workers gets a collapsible group. The PiP lies over the wall and takes
/// no width from it. Whatever follows the local workers (the remote band) is the `footer`, in the
/// same scroll, so it never takes height the tiles need. Every tile is one child keyed by its
/// worker's ID, so a new column count, or a worker moving into a group, moves tiles without
/// rebuilding them.
struct WorkerWall<Tile: View, Footer: View>: View {
    let layout: WallLayout
    let collapsed: Set<String>
    /// Where the wall is scrolled to, kept by its owner so it survives a zoom and the way back.
    /// The wall starts from it and reports every change. Nil keeps the offset to the wall itself.
    var scrollOffset: Binding<CGFloat>? = nil
    /// The worker whose tile is brought into view when this changes.
    var reveal: WallReveal? = nil
    /// The part of the footer that is brought into view when this changes.
    var footerReveal: WallFooterReveal? = nil
    let toggleGroup: (String) -> Void
    /// Opens a group in the worker pane, by its parent's ID. Nil offers no Open group.
    var openGroup: ((String) -> Void)? = nil
    @ViewBuilder let tile: (WorkerPresentation) -> Tile
    @ViewBuilder let footer: Footer

    /// The footer's laid-out height, so the local rows are planned in the height it leaves.
    @State private var footerHeight: CGFloat = 0
    @State private var position = ScrollPosition(edge: .top)
    /// The offset as last reported. A reference, so scrolling never invalidates the wall.
    @State private var tracker = WallScrollTracker()

    var body: some View {
        if layout.workers.isEmpty {
            VStack(spacing: 0) {
                ContentUnavailableView("Waiting for workers", systemImage: "terminal",
                                       description: Text("Delegated workers will appear here."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                footer
            }
        } else {
            GeometryReader { geo in
                let plan = WallPlan(WallPlan.Input(width: geo.size.width, height: geo.size.height, layout: layout,
                                                   collapsed: collapsed,
                                                   footerHeight: footerHeight))
                ScrollView(.vertical) {
                    VStack(spacing: 0) {
                        // Every tile on the wall is a child of this one layout, standalone or inside
                        // a group, and each group's heading and frame is drawn under its tiles. So
                        // a worker that gains its first nested worker moves into the new group as
                        // the same view, with its keyboard focus and terminal.
                        let shown = plan.shownWorkers
                        let byID = Dictionary(layout.workers.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
                        WallFrames(frames: plan.groups.map(\.frame) + shown.map { plan.frame(of: $0) ?? .zero },
                                   height: plan.tilesHeight) {
                            ForEach(layout.groups) { group in groupFrame(group) }
                            ForEach(shown.compactMap { byID[$0] }) { worker in tile(worker) }
                        }
                        VStack(spacing: 0) { footer }
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { footerHeight = $0 }
                    }
                }
                .scrollPosition($position)
                .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y + $0.contentInsets.top } action: { _, offset in
                    tracker.report(offset, to: scrollOffset)
                }
                // The clipped region tiles measure themselves against to report whether they are in view.
                .coordinateSpace(.named(ConsoleVisibility.viewport))
                .onAppear { restore() }
                // The same worker stays at the top when the wall is laid out again.
                .onChange(of: plan) { old, new in
                    let anchored = WallPlan.anchoredOffset(tracker.offset, from: old, to: new)
                    if abs(anchored - tracker.offset) > 0.5 { scroll(to: anchored) }
                }
                .onChange(of: reveal) { _, reveal in
                    guard let reveal, let offset = plan.offset(revealing: reveal.workerID, from: tracker.offset) else { return }
                    scroll(to: offset)
                }
                .onChange(of: footerReveal) { _, reveal in
                    // The frame was measured in the viewport, so the offset places it in the content.
                    guard let reveal else { return }
                    let frame = reveal.frame.offsetBy(dx: 0, dy: tracker.offset)
                    guard let offset = plan.offset(revealing: frame, from: tracker.offset) else { return }
                    scroll(to: offset)
                }
            }
        }
    }

    private func scroll(to offset: CGFloat) {
        tracker.offset = offset
        position.scrollTo(y: offset)
    }

    /// Returns to the offset the owner kept. Reports are held back until then, so the wall's
    /// first layout at the top does not replace the kept offset.
    private func restore() {
        let kept = scrollOffset?.wrappedValue ?? 0
        guard kept > 0.5 else { tracker.isRestored = true; return }
        scroll(to: kept)
        Task {
            // Once more after the first layout, in case the content was not yet measured.
            try? await Task.sleep(for: .milliseconds(60))
            if !tracker.isRestored, abs(tracker.offset - kept) < 0.5 { position.scrollTo(y: kept) }
            tracker.isRestored = true
        }
    }

    /// A group's heading and frame. Its tiles are the wall's own children, placed over it.
    @ViewBuilder private func groupFrame(_ group: WorkerGroup) -> some View {
        let isClosed = collapsed.contains(group.id)
        let reconnecting = Set(group.all.filter(\.hostIsReconnecting).map(\.host)).sorted()
        NestedWorkerGroup(name: group.parent.name, nestedCount: group.members.count, collapsed: isClosed,
                          hasRequest: group.all.contains { $0.request != nil },
                          hasDisconnected: group.all.contains(where: \.isDisconnected),
                          reconnectingHost: reconnecting.isEmpty ? nil : reconnecting.joined(separator: ", "),
                          toggle: { toggleGroup(group.id) },
                          open: openGroup.map { open in { open(group.id) } }) {
            Color.clear.frame(maxWidth: .infinity, maxHeight: .infinity).accessibilityHidden(true)
        }
    }
}

extension WorkerWall where Footer == EmptyView {
    /// A wall with nothing after its local workers.
    init(layout: WallLayout, collapsed: Set<String>,
         scrollOffset: Binding<CGFloat>? = nil, reveal: WallReveal? = nil,
         toggleGroup: @escaping (String) -> Void, openGroup: ((String) -> Void)? = nil,
         @ViewBuilder tile: @escaping (WorkerPresentation) -> Tile) {
        self.init(layout: layout, collapsed: collapsed, scrollOffset: scrollOffset,
                  reveal: reveal, toggleGroup: toggleGroup, openGroup: openGroup, tile: tile, footer: { EmptyView() })
    }
}

/// The wall's scroll offset as last reported, held outside view state.
@MainActor final class WallScrollTracker {
    var offset: CGFloat = 0
    /// The kept offset has been applied, so reports may replace it.
    var isRestored = false

    func report(_ offset: CGFloat, to binding: Binding<CGFloat>?) {
        guard isRestored || offset > 0.5 else { return }
        isRestored = true
        self.offset = offset
        if let binding, abs(binding.wrappedValue - offset) > 0.5 { binding.wrappedValue = offset }
    }
}

// MARK: - CoordinatorSplit

/// The coordinator stays in the leading pane while the trailing region switches between wall and
/// zoom. With the trailing region closed the coordinator takes the whole width and there is no
/// divider. The leading slot is the same view in both forms, so opening or closing the trailing
/// region never rebuilds it. The divider is draggable, focusable and adjustable through
/// accessibility, and reports the width as drawn. The side panel and the floating stack are
/// anchored to the region's trailing edge in both forms.
struct CoordinatorSplit<Header: View, Leading: View, Trailing: View, Floating: View, Drawer: View>: View {
    /// The coordinator's remembered share of the width. Written only when the divider is moved.
    @Binding var fraction: Double
    /// The trailing region is open.
    var showsTrailing = true
    let showsFloating: Bool
    /// The side panel is on screen, and whether it is pinned. Pinned, the pane beside it gives up
    /// the panel's width while a readable tile is left; otherwise the panel lies over the pane.
    var showsDrawer = false
    var drawerPinned = false
    @ViewBuilder let header: Header
    @ViewBuilder let leading: Leading
    @ViewBuilder let trailing: Trailing
    @ViewBuilder let floating: Floating
    @ViewBuilder let drawer: Drawer
    @State private var dragOrigin: Double?

    var body: some View {
        VStack(spacing: 0) {
            header
            Hairline()
            GeometryReader { geo in
                let geometry = WorkspaceSplitGeometry(width: geo.size.width, fraction: fraction, showsWorkers: showsTrailing,
                                                      showsDrawer: showsDrawer, drawerPinned: drawerPinned)
                HStack(spacing: 0) {
                    leading
                        .padding(.horizontal, Metric.paneInset)
                        .padding(.bottom, Metric.paneBottom)
                        .padding(.trailing, showsTrailing ? 0 : geometry.drawerReservation)
                        .frame(width: geometry.coordinatorWidth)
                    if showsTrailing {
                        divider(geometry)
                        trailing
                            .padding(.horizontal, Metric.paneInset)
                            .padding(.bottom, Metric.paneBottom)
                            .padding(.trailing, geometry.drawerReservation)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                .overlay(alignment: .trailing) {
                    if showsDrawer { drawer }
                }
                .overlay(alignment: .bottomTrailing) {
                    if showsFloating {
                        floating
                            .frame(width: geometry.floatingWidth)
                            .padding(.trailing, Metric.pipTrailing)
                            .padding(.bottom, Metric.pipBottom)
                    }
                }
            }
        }
    }

    private func divider(_ geometry: WorkspaceSplitGeometry) -> some View {
        Rectangle()
            .fill(Color.white.opacity(0.2))
            .frame(width: WorkspaceSplitGeometry.divider)
            .frame(maxHeight: .infinity)
            .overlay {
                ZStack {
                    Color.clear.frame(width: Metric.dividerHitWidth).contentShape(Rectangle())
                    Capsule().fill(Color(hex: 0x5E6372))
                        .overlay { Capsule().strokeBorder(Color(hex: 0x999DAE)) }
                        .frame(width: 5, height: 36)
                }
                .frame(maxHeight: .infinity)
                .onHover { inside in
                    if inside { NSCursor.resizeLeftRight.push() } else { NSCursor.pop() }
                }
                .gesture(
                    DragGesture(minimumDistance: 1)
                        .onChanged { value in
                            // A drag starts from where the divider is drawn, not from a remembered
                            // share this window could not show.
                            let origin = dragOrigin ?? geometry.renderedFraction
                            dragOrigin = origin
                            adjust(geometry.adjustedFraction(from: origin,
                                                             movedBy: value.translation.width / max(1, geometry.width)))
                        }
                        .onEnded { _ in dragOrigin = nil }
                )
            }
            .zIndex(1)
            .focusable()
            .onMoveCommand { direction in
                if direction == .left { adjust(geometry.adjustedFraction(movedBy: -0.02)) }
                if direction == .right { adjust(geometry.adjustedFraction(movedBy: 0.02)) }
            }
            .help("Drag, or focus and use the arrow keys, to resize the coordinator")
            .accessibilityElement()
            .accessibilityLabel("Coordinator width")
            .accessibilityValue("\(geometry.percent) percent")
            .accessibilityAdjustableAction { direction in
                adjust(geometry.adjustedFraction(movedBy: direction == .increment ? 0.04 : -0.04))
            }
    }

    /// Writes the remembered share only when the divider actually moves.
    private func adjust(_ next: Double?) {
        if let next { fraction = next }
    }
}

extension CoordinatorSplit where Drawer == EmptyView {
    /// A split with no side panel.
    init(fraction: Binding<Double>, showsTrailing: Bool = true, showsFloating: Bool,
         @ViewBuilder header: () -> Header, @ViewBuilder leading: () -> Leading,
         @ViewBuilder trailing: () -> Trailing, @ViewBuilder floating: () -> Floating) {
        self.init(fraction: fraction, showsTrailing: showsTrailing, showsFloating: showsFloating,
                  header: header, leading: leading, trailing: trailing, floating: floating, drawer: { EmptyView() })
    }
}
