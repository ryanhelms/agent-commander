import AppKit
import SwiftUI

// ATOMIC LEVEL: Values, molecules and organisms (a project's run, read in place).
// A run's facts open where the run is listed, beside the project's runs or as a full view, on the
// template the Needs you review and Network Approvals use (`ReviewDetailLayout`, `ReviewRowReturn`,
// `NeedsYouReviewState`, `NeedsYouFactList`). The detail only shows: it starts, stops and answers
// nothing. Its two ways on are the ones the project page already has, the run's wall and a worker
// on that wall, and they leave as `openRun` and `openWorker`.
//
// The detail lists agents as facts. It draws no console: an agent's console is on the run's wall.
//
//   RunDetail            a run as labelled facts, its link and the words for it (values)
//   RunDetailAction      what the detail asks for
//   RunDetailOpening     what a run's "Details" button needs from the page that lists it
//   RunDetailsButton     the way into a run's detail, and where focus returns (molecule)
//   ObjectDetailBar      back or title, the mode, the link and close, for any listed object (molecule)
//   RunCompactRow        a run in the column beside the open detail (molecule)
//   RunCompactList       the project's runs as compact rows (organism)
//   RunDetailReview      the open run (organism)

enum RunDetail {
    // MARK: Link

    /// The run's own address, `agentcommander://run/<id>`, exactly as `CommanderLink` reads it.
    /// Nil for an ID that reader would refuse, so no link is offered that would open nothing.
    static func link(to runID: String) -> String? {
        let address = "\(CommanderLink.scheme)://run/\(runID)"
        guard let url = URL(string: address), CommanderLink(url) == .run(runID) else { return nil }
        return address
    }

    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    // MARK: Facts

    /// A path as the detail shows it. A headless host's path is shown as it is.
    static func shown(_ path: String, hostPaths: Bool) -> String {
        hostPaths ? path : PathDisplay.abbreviated(path)
    }

    /// The run's record: where it runs and how it is known.
    static func record(_ run: RunContent, hostPaths: Bool = false) -> [NeedsYouFact] {
        var facts = [NeedsYouFact(label: "Project", value: run.project),
                     NeedsYouFact(label: "Directory", value: shown(run.path, hostPaths: hostPaths), isData: true)]
        if let branch = run.branch { facts.append(NeedsYouFact(label: "Branch", value: branch, isData: true)) }
        facts.append(NeedsYouFact(label: "Run ID", value: run.id, isData: true))
        if let startedAt = run.startedAt { facts.append(NeedsYouFact(label: "Started", value: startedAt)) }
        return facts
    }

    /// The coordinator: its harness, its host, its provider session and who holds its input.
    static func coordinator(_ run: RunContent) -> [NeedsYouFact] {
        var facts = [NeedsYouFact(label: "Harness", value: run.client.displayName)]
        guard let coordinator = run.coordinator else { return facts }
        facts.append(NeedsYouFact(label: "Host", value: coordinator.host))
        facts += session(coordinator)
        facts.append(NeedsYouFact(label: "Input", value: ownership(coordinator.control)))
        return facts
    }

    /// The provider session the service has bound a worker to. Empty for an unbound worker.
    static func session(_ worker: WorkerPresentation) -> [NeedsYouFact] {
        guard let session = worker.session, !session.sessionID.isEmpty else { return [] }
        return [NeedsYouFact(label: "Session", value: session.sessionID, isData: true)]
    }

    /// Who holds a worker's input, as a sentence.
    static func ownership(_ control: InputControl) -> String {
        switch control {
        case .held: "You hold it"
        case .observing(let holder): holder.isEmpty ? "Held elsewhere" : "Held by \(holder)"
        }
    }

    /// One worker's line under its name: its harness, its host and its branch or worktree.
    static func line(_ worker: WorkerPresentation) -> String {
        [worker.client.displayName, worker.host, worker.location].filter { !$0.isEmpty }.joined(separator: ", ")
    }

    static func workerCount(_ run: RunContent) -> String {
        let count = run.wall.workers.count
        return count == 1 ? "1 worker" : "\(count) workers"
    }

    /// The run as VoiceOver reads its row.
    static func spoken(_ run: RunContent) -> String {
        "\(run.title), \(run.status.label), \(workerCount(run))"
    }
}

/// What the detail asks for. Each is about the one open run.
enum RunDetailAction: Equatable {
    case close
    case setMode(NeedsYouReviewMode)
    /// Puts the run's link on the pasteboard.
    case copy(String)
    /// Opens the run's wall.
    case openRun
    /// Opens the run's wall on one worker, by the worker's ID.
    case openWorker(String)
}

/// What a run's "Details" button needs from the page that lists it.
struct RunDetailOpening {
    var isSelected = false
    /// The page's keyboard and VoiceOver focus, by run ID. Nil where focus is not returned.
    var focus: NeedsYouRowFocus? = nil
    let open: () -> Void
    var copyLink: (() -> Void)? = nil
}

// MARK: - Molecules

/// The way into a run's detail. It is a focus target whether or not the system's keyboard
/// navigation is on, so a closed detail can hand focus back to it; Space and Return open it; its
/// menu copies the run's link.
struct RunDetailsButton: View {
    let run: RunContent
    let opening: RunDetailOpening

    var body: some View {
        let button = Button("Details", action: opening.open)
            .buttonStyle(ThemeButtonStyle(compact: true))
            .help("Show this run’s record, coordinator and workers")
            .contextMenu {
                if let copyLink = opening.copyLink { Button("Copy Link to Run", action: copyLink) }
            }
            .accessibilityLabel("Details of \(run.title)")
            .accessibilityHint(opening.isSelected ? "Shown beside the list" : "Shows the run’s record, coordinator and workers")
            .accessibilityAddTraits(opening.isSelected ? .isSelected : [])
            .accessibilityIdentifier("run-details-\(run.id)")
        if let focus = opening.focus {
            button
                .focusable(true, interactions: [.activate, .edit])
                .focused(focus.keyboard, equals: run.id)
                .accessibilityFocused(focus.voiceOver, equals: run.id)
                // Opening the same run twice changes nothing, so the button's own key handling
                // and this one can both run.
                .onKeyPress(keys: [.space, .return]) { _ in
                    opening.open()
                    return .handled
                }
        } else {
            button
        }
    }
}

/// A detail's first row: the way back, how it is shown, the link and close. `noun` names the
/// object in the help tags and for VoiceOver ("run").
struct ObjectDetailBar: View {
    @Environment(\.theme) private var theme
    let noun: String
    /// The heading beside the list, where no Back is shown.
    let heading: String
    let shown: NeedsYouReviewMode
    let mode: NeedsYouReviewMode
    /// False when the window is too narrow to show the detail beside the list.
    let offersAside: Bool
    let link: String?
    /// The page the full view returns to, as Back names it.
    let backTitle: String
    let close: () -> Void
    let setMode: (NeedsYouReviewMode) -> Void
    let copy: (String) -> Void
    @State private var copied = false

    var body: some View {
        HStack(spacing: Space.s) {
            if shown == .full {
                Button(action: close) {
                    HStack(spacing: Space.xs) {
                        Image(systemName: "chevron.left").font(.system(size: 9.5, weight: .semibold)).accessibilityHidden(true)
                        Text(backTitle).lineLimit(1)
                    }
                }
                .buttonStyle(ThemeButtonStyle(compact: true))
                .keyboardShortcut(.cancelAction)
                .help("Back to the list, at this \(noun)’s row (Esc)")
                .accessibilityLabel("Back to \(backTitle)")
                .accessibilityIdentifier("object-detail-back")
            } else {
                ThemeHeading(text: heading).accessibilityAddTraits(.isHeader)
            }
            Spacer(minLength: Space.s)
            if offersAside {
                ShellSegments(options: NeedsYouReviewMode.allCases.map {
                                  (value: $0, title: $0.title,
                                   help: $0 == .aside ? "Show this \(noun) beside the list" : "Show this \(noun) as a full view")
                              },
                              selection: mode, choose: setMode)
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel("How this \(noun) is shown")
                    .accessibilityIdentifier("object-detail-mode")
            }
            if let link { copyLink(link) }
            if shown == .aside {
                SymbolButton(symbol: "xmark", label: "Close the details (Esc)", size: 10, action: close)
                    .foregroundStyle(.theme(\.color.secondary))
                    .keyboardShortcut(.cancelAction)
                    .accessibilityIdentifier("object-detail-close")
            }
        }
        .padding(.horizontal, theme.space.sectionInset)
        .frame(minHeight: theme.space.tabHeight + Space.s)
        .background(theme.surface.footerFill.color)
    }

    /// Copies the link and names what it did for a moment: "Copy link", then "Copied link".
    private func copyLink(_ link: String) -> some View {
        Button {
            copy(link)
            copied = true
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(1.6))
                copied = false
            }
        } label: {
            HStack(spacing: Space.xs + 1) {
                Image(systemName: copied ? "checkmark" : "link").font(.system(size: 9.5, weight: .semibold))
                    .accessibilityHidden(true)
                Text(copied ? "Copied link" : "Copy link")
            }
        }
        .buttonStyle(ThemeButtonStyle(compact: true))
        .help("Copy a link that opens this \(noun) in Agent Commander on this Mac")
        .accessibilityLabel(copied ? "Copied link" : "Copy link to this \(noun)")
        .accessibilityIdentifier("object-detail-copy-link")
        .animation(theme.motion.animation(theme.motion.fast), value: copied)
    }
}

/// A run in the column beside the open detail: its title, its ID and harness, and its state, as
/// one button that shows it.
struct RunCompactRow: View {
    @Environment(\.theme) private var theme
    let run: RunContent
    let isSelected: Bool
    let open: () -> Void

    var body: some View {
        Button(action: open) {
            HStack(alignment: .top, spacing: Space.s) {
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text(run.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(2).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    Text("\(run.shortID), \(RunDetail.workerCount(run))")
                        .themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: Space.xs)
                ThemeStatus(text: run.status.label, tone: run.status.tone, symbol: run.status.symbol)
            }
            .padding(.vertical, Space.m - 2)
            .padding(.horizontal, Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .modifier(ShellSelectable(isSelected: isSelected))
        }
        .buttonStyle(.plain)
        .help("Show this run’s details")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(RunDetail.spoken(run))
        .accessibilityHint(isSelected ? "Shown in the details" : "Shows this run’s details")
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityIdentifier("run-compact-\(run.id)")
    }
}

// MARK: - Organisms

/// The project's runs as compact rows, in the column beside the open one: the project's name, the
/// running coordinators, then the earlier runs. A row's one action shows that run.
struct RunCompactList: View {
    let projectName: String
    let runs: [RunContent]
    var history: [RunContent] = []
    let selectedID: String?
    let open: (String) -> Void

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "Project", title: projectName) { EmptyView() }
        } content: {
            VStack(alignment: .leading, spacing: Space.l) {
                if !runs.isEmpty { band("Running coordinators", runs) }
                if !history.isEmpty { band("Earlier runs", history) }
            }
        }
        .accessibilityIdentifier("project-runs-compact")
    }

    private func band(_ title: String, _ rows: [RunContent]) -> some View {
        VStack(alignment: .leading, spacing: Space.s + 2) {
            ShellBandHeading(title: title, count: "\(rows.count)")
            VStack(spacing: 0) {
                ForEach(Array(rows.enumerated()), id: \.element.id) { index, run in
                    if index > 0 { ThemeRule() }
                    RunCompactRow(run: run, isSelected: run.id == selectedID) { open(run.id) }
                        // The open row is kept in view.
                        .modifier(NeedsYouRowReveal(id: run.id == selectedID ? "project-run-open-\(run.id)" : nil))
                }
            }
            .themePanel()
        }
    }
}

/// The open run: how it stands, its assignment, its record, its coordinator and its workers as
/// facts, with the way to its wall at the foot. Beside the list or as a full view it is the same
/// organism; only its measure changes.
struct RunDetailReview: View {
    @Environment(\.theme) private var theme
    let run: RunContent
    let shown: NeedsYouReviewMode
    let mode: NeedsYouReviewMode
    let offersAside: Bool
    /// The page the detail is on, as Back names it.
    let backTitle: String
    /// A headless host's service is in use: its paths are shown as they are.
    var showsHostPaths = false
    let act: (RunDetailAction) -> Void
    @AccessibilityFocusState private var titleFocused: Bool

    private var inset: CGFloat { shown == .full ? theme.space.pageInset : theme.space.sectionInset }
    private var workers: [WorkerPresentation] { run.wall.workers }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ObjectDetailBar(noun: "run", heading: "Run details", shown: shown, mode: mode, offersAside: offersAside,
                            link: RunDetail.link(to: run.id), backTitle: backTitle,
                            close: { act(.close) }, setMode: { act(.setMode($0)) }, copy: { act(.copy($0)) })
            ThemeRule()
            ScrollView(.vertical) {
                content
                    .padding(.horizontal, inset)
                    .padding(.vertical, inset - 4)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            ThemeRule()
            foot
                .padding(.horizontal, inset)
                .padding(.vertical, Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(theme.surface.footerFill.color)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.surface.panelFill.style)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Details of \(run.title)")
        .accessibilityIdentifier("run-detail")
        .onAppear { titleFocused = true }
        .onChange(of: run.id) { titleFocused = true }
    }

    // In a wide full view the record and coordinator sit beside the assignment; otherwise under it.
    private var content: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .top, spacing: Space.xl) {
                VStack(alignment: .leading, spacing: theme.space.sectionGap) {
                    head
                    assignment
                    workerList
                }
                .frame(minWidth: NeedsYouReviewLayout.reviewMinimum, maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
                ThemeRule(vertical: true)
                VStack(alignment: .leading, spacing: theme.space.sectionGap) { facts }
                    .frame(width: 280, alignment: .leading)
            }
            VStack(alignment: .leading, spacing: theme.space.sectionGap) {
                head
                assignment
                facts
                workerList
            }
            .frame(maxWidth: NeedsYouReviewLayout.measure, alignment: .leading)
        }
    }

    private var head: some View {
        VStack(alignment: .leading, spacing: Space.s + 2) {
            HStack(alignment: .center, spacing: Space.s) {
                ValueTag(symbol: nil, text: run.shortID)
                    .accessibilityLabel("Run \(run.shortID)")
                Spacer(minLength: Space.s)
                ThemeStatus(text: run.status.label, tone: run.status.tone, symbol: run.status.symbol)
                    .accessibilityIdentifier("run-detail-state")
            }
            Text(run.title)
                .themeType(shown == .full ? theme.pageType.pageTitle : theme.type.title)
                .foregroundStyle(.theme(\.color.foreground))
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .accessibilityAddTraits(.isHeader)
                .accessibilityFocused($titleFocused)
        }
    }

    @ViewBuilder private var assignment: some View {
        if !run.task.isEmpty {
            section("Assignment") {
                Text(run.task)
                    .themeType(theme.type.body).lineSpacing(3)
                    .foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                    .accessibilityIdentifier("run-detail-assignment")
            }
        }
    }

    @ViewBuilder private var facts: some View {
        section("Run") { NeedsYouFactList(facts: RunDetail.record(run, hostPaths: showsHostPaths)) }
        section("Coordinator") { NeedsYouFactList(facts: RunDetail.coordinator(run)) }
    }

    private var workerList: some View {
        section(workers.isEmpty ? "Workers" : "Workers, \(workers.count)") {
            if workers.isEmpty {
                Text("The coordinator has delegated to no worker yet.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            } else {
                VStack(spacing: 0) {
                    ForEach(Array(workers.enumerated()), id: \.element.id) { index, worker in
                        if index > 0 { ThemeRule() }
                        workerRow(worker)
                    }
                }
                .background(theme.surface.fieldFill.color)
                .overlay { Rectangle().strokeBorder(.theme(\.color.hair), lineWidth: theme.line.hairline) }
            }
        }
    }

    /// One worker as facts: its name and state, where it runs, its provider session and who holds
    /// its input. Open goes to its console on the run's wall.
    private func workerRow(_ worker: WorkerPresentation) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            VStack(alignment: .leading, spacing: Space.xs) {
                Text(worker.name).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.tail)
                Text(RunDetail.line(worker)).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(1).truncationMode(.middle)
                if let session = RunDetail.session(worker).first {
                    Text(session.value).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                        .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        .help("Provider session \(session.value)")
                }
                Text("Input: \(RunDetail.ownership(worker.control).lowercased())")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("\(worker.name), \(worker.state.label), \(RunDetail.line(worker)), input \(RunDetail.ownership(worker.control).lowercased())")
            Spacer(minLength: Space.s)
            ThemeStatus(text: worker.state.label, tone: worker.state.tone, symbol: worker.state.symbol)
                .accessibilityHidden(true)
            Button("Open") { act(.openWorker(worker.id)) }
                .buttonStyle(ThemeButtonStyle(compact: true))
                .help("Open this worker on the run’s wall")
                .accessibilityLabel("Open \(worker.name)")
                .accessibilityIdentifier("run-detail-open-worker-\(worker.id)")
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s)
    }

    private var foot: some View {
        HStack(spacing: Space.m) {
            if !run.awaiting.isEmpty {
                ThemeStatus(text: run.awaiting.count == 1 ? "1 request awaits you" : "\(run.awaiting.count) requests await you",
                            tone: .attention, symbol: "questionmark.circle.fill")
            }
            Spacer(minLength: Space.s)
            Button { act(.openRun) } label: { Text("Open coordinator") }
                .buttonStyle(ThemeButtonStyle(prominent: true))
                .help("Open this run’s wall")
                .accessibilityIdentifier("run-detail-open-run")
        }
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: Space.s) {
            ThemeHeading(text: title).accessibilityAddTraits(.isHeader)
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
