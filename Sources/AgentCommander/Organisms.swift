import AppKit
import SwiftUI

// ATOMIC LEVEL: Organisms.
// Distinct regions of the cockpit, each composed from molecules and atoms.
// Organisms receive presentation values and emit targeted actions. They hold no API access.
//
//   RunHeader           = Breadcrumb + StatusLabel + run actions
//   NavigationRail      = BrandMark + NavigationRow

/// A feature's optional command in the worker menus and its optional focused worker content.
struct WorkerActionAccessory {
    let title: String
    let symbol: String
    let accessibilityLabel: String
    let open: () -> Void
    let inlineContent: (CGFloat) -> AnyView?
}

extension Array {
    func chunked(into size: Int) -> [[Element]] {
        guard size > 0, !isEmpty else { return [] }
        return stride(from: 0, to: count, by: size).map { Array(self[$0..<Swift.min($0 + size, count)]) }
    }
}

// MARK: - AttentionDrawer

/// The side-panel presentation of pending decisions: the same request the PiP would show, beside
/// the coordinator and wall. It carries the shared RequestReply, so a draft follows its request.
struct AttentionDrawer: View {
    let current: RequestPresentation
    let others: [RequestPresentation]
    let reply: ReplyContext
    var takeControl: (() -> Void)? = nil
    /// Pinned: the panel has its own width beside the content. Unpinned: it lies over the content.
    var isPinned = true
    /// Switches between pinned and unpinned. The toggle is shown only where this exists.
    var togglePin: (() -> Void)? = nil
    let show: (RequestPresentation) -> Void
    let openWorker: () -> Void
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 2) {
                Text("Needs attention").font(TypeRole.section).tracking(-0.4).foregroundStyle(Palette.foreground)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                if let togglePin {
                    SymbolButton(symbol: isPinned ? "pin.fill" : "pin",
                                 label: isPinned ? "Unpin panel so it overlays the content"
                                                 : "Pin panel beside the content",
                                 action: togglePin)
                        .foregroundStyle(isPinned ? AnyShapeStyle(Palette.foreground) : AnyShapeStyle(.inkSecondary))
                        .accessibilityValue(isPinned ? "Pinned" : "Unpinned")
                }
                SymbolButton(symbol: "xmark", label: "Close attention panel", action: close)
                    .foregroundStyle(.inkSecondary)
            }
            .padding(.bottom, 10)
            Hairline()
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    HStack {
                        StatusLabel(current.workerState, size: 11.5)
                        if current.hostIsReconnecting {
                            HostLinkStatus(host: current.host, style: .label, size: 11.5)
                        }
                        Spacer(minLength: 8)
                        Text(current.shortID).font(TypeRole.monoMeta).foregroundStyle(.inkSecondary)
                            .help("Request \(current.id)")
                    }
                    .padding(.top, 14).padding(.bottom, 12)
                    WorkerIdentity(name: current.workerName, client: current.client,
                                   details: [.init(text: current.runTitle), .init(text: current.host)], density: .pip)
                        .padding(.bottom, 16)
                    if let detail = reply.detail?(current, .drawer) {
                        // What the request's owning feature draws in place of the question's
                        // text, under its own heading.
                        VStack(alignment: .leading, spacing: 9) {
                            Hairline()
                            detail.padding(.top, 5)
                        }
                        .padding(.bottom, 14)
                    } else {
                        section("Question") {
                            // Its choices are the buttons below, so their appended text list is left out.
                            Text(current.promptWithoutChoiceList).font(.system(size: 13)).lineSpacing(4)
                                .foregroundStyle(Color(hex: 0xE6E8F0)).textSelection(.enabled)
                        }
                    }
                    if !current.contextTail.isEmpty {
                        section("Worker context") {
                            VStack(alignment: .leading, spacing: 4) {
                                ForEach(Array(current.contextTail.enumerated()), id: \.offset) { _, line in
                                    Text(line).font(.system(size: 11.5, design: .monospaced))
                                        .foregroundStyle(.inkSecondary).lineLimit(2)
                                }
                            }
                        }
                    }
                    section("Input owner") {
                        VStack(alignment: .leading, spacing: 5) {
                            Label(current.inputHolder, systemImage: "arrow.triangle.branch")
                                .font(.system(size: 14)).foregroundStyle(Palette.foreground)
                            Text("\(current.project) · \(current.runTitle) · \(current.runID)")
                                .font(TypeRole.meta).foregroundStyle(.inkSecondary)
                        }
                    }
                    if !others.isEmpty {
                        section("Also pending") {
                            VStack(alignment: .leading, spacing: 10) {
                                ForEach(others) { request in
                                    Button { show(request) } label: {
                                        VStack(alignment: .leading, spacing: 4) {
                                            HStack(spacing: 7) {
                                                Image(systemName: "bubble.left").font(.system(size: 12))
                                                Text(request.workerName).font(.system(size: 14))
                                                Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                                            }
                                            .foregroundStyle(Palette.foreground)
                                            Text("\(request.runTitle) · \(request.host) · \(request.shortID)")
                                                .font(TypeRole.meta).foregroundStyle(.inkSecondary)
                                        }
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel("Show request \(request.shortID) from \(request.workerName)")
                                }
                            }
                        }
                    }
                }
            }
            VStack(spacing: 8) {
                RequestReply(request: current, context: reply)
                if let takeControl {
                    Button(action: takeControl) {
                        Label("Take control", systemImage: "hand.raised").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(CapsuleButtonStyle())
                }
                Button(action: openWorker) {
                    Label("Open worker", systemImage: "arrow.up.left.and.arrow.down.right").frame(maxWidth: .infinity)
                }
                .buttonStyle(CapsuleButtonStyle())
            }
            .padding(.top, 12)
        }
        .padding(.horizontal, 15).padding(.top, 16).padding(.bottom, 14)
        .frame(maxHeight: .infinity, alignment: .top)
        .glassSurface(.floating, radius: Radius.overlay)
        .attentionGlow(true, radius: Radius.overlay)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Needs attention: \(current.workerName) in \(current.runTitle)")
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 9) {
            Hairline()
            Kicker(text: title).padding(.top, 5)
            content()
        }
        .padding(.bottom, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Banner shown after following a request into another run, with the way back.
struct ReturnStrip: View {
    let target: ReturnTarget
    let goBack: () -> Void
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "bell").font(.system(size: 12)).foregroundStyle(Palette.attention)
            Text("Switched to pending request").font(.system(size: 13, weight: .semibold))
                .foregroundStyle(Palette.foreground)
            Text(target.requestLabel).font(.system(size: 12)).foregroundStyle(.inkSecondary).lineLimit(1)
            Spacer(minLength: 12)
            Button(action: goBack) {
                Label("Return to \(target.title)", systemImage: "chevron.left")
            }
            .buttonStyle(CapsuleButtonStyle(height: 29))
            SymbolButton(symbol: "xmark", label: "Stay in this run", size: 10, action: dismiss)
                .foregroundStyle(.inkSecondary)
        }
        .padding(.horizontal, Metric.runHeaderInset)
        .frame(minHeight: 44)
        .background(Palette.attentionFill.opacity(0.7))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Switched to pending request \(target.requestLabel)")
    }
}

// MARK: - RunHeader

/// Identity and state of the selected run with its run-level actions.
struct RunHeader: View {
    /// The contribution registry and its host, for the actions plugins offer in this menu.
    @Environment(ContributionMirror.self) private var contributions: ContributionMirror?
    @Environment(ContributionHost.self) private var contributionHost: ContributionHost?
    let run: RunContent
    let canStop: Bool
    @Binding var showingDetails: Bool
    let showRuns: () -> Void
    /// Goes back to the run's project. Nil where the window has no project overview, and the
    /// project's name is then plain text.
    var showProject: (() -> Void)? = nil
    let stop: () -> Void
    /// Opens the network tray's share sheet for this run's repository.
    var share: (() -> Void)? = nil

    var body: some View {
        HStack(alignment: .center, spacing: 18) {
            VStack(alignment: .leading, spacing: 7) {
                HStack(spacing: 8) {
                    Image(systemName: "folder").font(.system(size: 11))
                    if let showProject {
                        Button(run.project, action: showProject).buttonStyle(.plain).lineLimit(1)
                            .help("Back to \(run.project)")
                            .accessibilityLabel("Back to project \(run.project)")
                    } else {
                        Text(run.project).lineLimit(1)
                    }
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .semibold)).opacity(0.7)
                    Button("Runs", action: showRuns).buttonStyle(.plain)
                        .accessibilityLabel("Show projects and runs")
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .semibold)).opacity(0.7)
                    Text(run.shortID).font(TypeRole.monoID).help("Run \(run.id)").accessibilityLabel("Run \(run.id)")
                    if let startedAt = run.startedAt {
                        Text("· Started \(startedAt)").font(.system(size: 11))
                    }
                }
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.inkSecondary)
                HStack(spacing: 14) {
                    Text(run.title).font(TypeRole.pageTitle).tracking(-1.1)
                        .foregroundStyle(Palette.foreground).lineLimit(1).help(run.task)
                        .accessibilityAddTraits(.isHeader)
                    StatusLabel(run.status, pill: true)
                }
            }
            Spacer(minLength: 12)
            HStack(spacing: 14) {
                Label(run.wall.workers.count == 1 ? "1 worker" : "\(run.wall.workers.count) workers",
                      systemImage: "square.stack.3d.up")
                    .foregroundStyle(.inkSecondary)
                if !run.awaiting.isEmpty {
                    Label("\(run.awaiting.count) awaiting input", systemImage: "bell")
                        .foregroundStyle(Palette.attention)
                }
                Hairline(vertical: true).frame(height: 17)
                Button { showingDetails.toggle() } label: {
                    Label("Run details", systemImage: "slider.horizontal.3")
                }
                .buttonStyle(CapsuleButtonStyle(height: 31))
                .popover(isPresented: $showingDetails, arrowEdge: .bottom) { RunDetails(run: run) }
                Menu {
                    if let share {
                        Button("Share repository…", action: share)
                        Divider()
                    }
                    Button("Stop run…", role: .destructive, action: stop).disabled(!canStop)
                    ContributedActionItems(subject: .run(run.id), registry: contributions?.registry, host: contributionHost, divides: true)
                } label: {
                    Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold)).frame(width: 33, height: 31)
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .overlay { Capsule().strokeBorder(Palette.controlEdge).allowsHitTesting(false) }
                .accessibilityLabel("Run actions")
            }
            .font(.system(size: 12, weight: .medium))
        }
        .padding(.horizontal, Metric.runHeaderInset)
        .frame(maxWidth: .infinity, minHeight: Metric.runHeaderHeight, alignment: .leading)
    }
}

/// Facts about a run that the service reports. Absent metadata is left out.
struct RunDetails: View {
    let run: RunContent

    var body: some View {
        VStack(alignment: .leading, spacing: 11) {
            Kicker(text: "Run details")
            Text(run.title).font(TypeRole.section).foregroundStyle(Palette.foreground).lineLimit(2)
            Hairline()
            KeyValueRow(key: "Project", value: run.project)
            KeyValueRow(key: "Directory", value: PathDisplay.abbreviated(run.path), monospaced: true)
            if let branch = run.branch { KeyValueRow(key: "Branch", value: branch, monospaced: true) }
            KeyValueRow(key: "Coordinator", value: run.client.displayName)
            KeyValueRow(key: "Run ID", value: run.id, monospaced: true)
            if let startedAt = run.startedAt { KeyValueRow(key: "Started", value: startedAt, monospaced: true) }
            Hairline()
            Kicker(text: "Assignment")
            ScrollView {
                Text(run.task).font(TypeRole.terminalSmall).foregroundStyle(Palette.terminalText)
                    .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 160)
        }
        .padding(18)
        .frame(width: 380, alignment: .leading)
    }
}

// MARK: - NavigationRail

struct NavigationGroup: Identifiable {
    let id: String
    var title: String? = nil
    let items: [NavigationItem]
}

/// Glass navigation: a 54 pt rail, or a 204 pt sidebar with labels when expanded.
struct NavigationRail: View {
    let groups: [NavigationGroup]
    var footer: [NavigationItem] = []
    let expanded: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 11) {
                BrandMark()
                if expanded {
                    VStack(alignment: .leading, spacing: 1) {
                        Text("Commander").font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text("Local service").font(.system(size: 11)).foregroundStyle(.inkSecondary)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: expanded ? .leading : .center)
            .padding(.horizontal, expanded ? 5 : 0)
            .padding(.bottom, expanded ? 18 : 14)
            ForEach(Array(groups.enumerated()), id: \.element.id) { index, group in
                if expanded, let title = group.title {
                    Kicker(text: title).padding(.horizontal, 10).padding(.top, index == 0 ? 0 : 18).padding(.bottom, 7)
                } else if index > 0 {
                    Hairline().padding(.vertical, 10)
                }
                ForEach(group.items) { item in
                    NavigationRow(item: item, expanded: expanded).padding(.vertical, 2)
                }
            }
            Spacer(minLength: 8)
            if !footer.isEmpty {
                Hairline().padding(.bottom, 9)
                ForEach(footer) { item in
                    NavigationRow(item: item, expanded: expanded).padding(.vertical, 2)
                }
            }
        }
        .padding(.top, expanded ? 18 : 14)
        .padding(.horizontal, expanded ? 12 : 6)
        .padding(.bottom, expanded ? 15 : 8)
        .frame(width: expanded ? Metric.sidebarWidth : Metric.railWidth)
        .frame(maxHeight: .infinity)
        .glassSurface(.navigation, radius: Radius.sidebar)
        .padding(.leading, Metric.navigationLeading)
        .padding(.trailing, Metric.navigationTrailing)
        .padding(.bottom, Metric.navigationBottom)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Navigation")
    }
}

// MARK: - RunChooser

/// Projects and their runs, newest first, for switching the selected run.
struct RunChooser: View {
    let runs: [RunSummary]
    let selected: String?
    let choose: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Projects and runs").font(.headline)
            if runs.isEmpty {
                Text("No runs yet.").foregroundStyle(.inkSecondary)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 10) {
                        let groups = Dictionary(grouping: runs, by: \.path)
                        ForEach(groups.keys.sorted(), id: \.self) { path in
                            let projectRuns = groups[path] ?? []
                            VStack(alignment: .leading, spacing: 4) {
                                Label(projectRuns.first?.project ?? path, systemImage: "folder")
                                    .font(.system(size: 13, weight: .semibold))
                                Text(PathDisplay.abbreviated(path)).font(.caption).foregroundStyle(.inkSecondary)
                                    .lineLimit(1).truncationMode(.middle)
                                ForEach(projectRuns.reversed()) { run in
                                    Button { choose(run.id) } label: {
                                        HStack {
                                            Image(systemName: run.id == selected ? "checkmark.circle.fill" : "circle")
                                                .foregroundStyle(run.id == selected ? Palette.working : Palette.secondary)
                                            Text(run.title).lineLimit(1)
                                            Spacer()
                                            StatusLabel(run.status, size: 11)
                                        }
                                        .padding(.vertical, 4).contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel("\(run.title), \(run.status.label)")
                                    .accessibilityAddTraits(run.id == selected ? .isSelected : [])
                                }
                            }
                            .padding(.vertical, 4)
                            Hairline()
                        }
                    }
                }
                .frame(maxHeight: 360)
            }
        }
        .foregroundStyle(Palette.foreground)
        .padding(16)
        .frame(width: 365, alignment: .leading)
    }
}
