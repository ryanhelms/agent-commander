import AppKit
import SwiftUI

// ATOMIC LEVEL: Pages (setup, recovery and settings).
//
//   FirstRunPage         WorkspacePage: project + host selection | preflight + discovered sessions, step flow
//   HostsPage            WorkspacePage: CollectionInspector(host list | host detail + capability matrix)
//   ClientsPage          WorkspacePage: client tiles, launch-profile form | advertised capabilities
//   AdoptionPage         WorkspacePage: CollectionInspector(discovered panes | preservation checks)
//   RecoveryPage         TaskSheet: connection timeline + affected workers | uncertain delivery
//   OperationDetailPage  WorkspacePage: operation facts | operation history
//   PreferencesPage      WorkspacePage: PresentationChoiceCard set + recording settings
//
// Pages take values and keep presentation state only. Selecting, checking, verifying and adopting
// change that local state, so each view can be exercised before it is connected to the service.

// MARK: - Shared organisms

/// Small picture of how one attention presentation arranges the window.
struct PresentationThumbnail: View {
    @Environment(\.theme) private var theme
    let mode: AttentionPresentation

    private var block: RoundedRectangle { RoundedRectangle(cornerRadius: min(2, theme.radius.chip)) }

    var body: some View {
        let frame = RoundedRectangle(cornerRadius: min(6, theme.radius.control))
        HStack(spacing: 4) {
            block.fill(.theme(\.color.border)).frame(width: 26)
            content
        }
        .padding(5)
        .frame(width: 126, height: 76)
        .background(theme.surface.markFill.color, in: frame)
        .overlay { frame.strokeBorder(.theme(\.surface.markEdge)) }
        .accessibilityHidden(true)
    }

    @ViewBuilder private var content: some View {
        switch mode {
        case .pip:
            ZStack(alignment: .bottomTrailing) {
                grid(columns: 2)
                panel(lines: 2).frame(width: 46, height: 30).offset(x: 2, y: 2)
            }
        case .queue:
            panel(lines: 3, filled: true)
        case .drawer:
            HStack(spacing: 4) {
                grid(columns: 1)
                panel(lines: 3).frame(width: 40)
            }
        case .switchRun:
            panel(lines: 2)
        }
    }

    private func grid(columns: Int) -> some View {
        VStack(spacing: 4) {
            ForEach(0..<2, id: \.self) { _ in
                HStack(spacing: 4) {
                    ForEach(0..<columns, id: \.self) { _ in block.fill(.theme(\.color.border)) }
                }
            }
        }
    }

    private func panel(lines: Int, filled: Bool = false) -> some View {
        let shape = RoundedRectangle(cornerRadius: min(3, theme.radius.control))
        return VStack(alignment: .leading, spacing: 4) {
            ForEach(0..<lines, id: \.self) { index in
                Capsule().fill(.theme(\.color.secondary)).frame(width: filled ? nil : (index == 0 ? 26 : 18), height: filled ? 4 : 2)
            }
            if !filled { Spacer(minLength: 0) }
        }
        .padding(6)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.surface.fieldEdge.color, in: shape)
        .overlay { shape.strokeBorder(.theme(\.color.secondary)) }
    }
}

/// One attention presentation as a selectable card.
struct PresentationChoiceCard: View {
    @Environment(\.theme) private var theme
    let mode: AttentionPresentation
    let isSelected: Bool
    let choose: () -> Void

    var body: some View {
        let well = RoundedRectangle(cornerRadius: min(7, theme.radius.control))
        Button(action: choose) {
            VStack(alignment: .leading, spacing: 0) {
                PresentationThumbnail(mode: mode)
                    .frame(maxWidth: .infinity, minHeight: 118)
                    .background(theme.color.well.color.opacity(0.75), in: well)
                    .overlay { well.strokeBorder(.theme(\.color.hair)) }
                HStack(spacing: 9) {
                    ChoiceMark(isSelected: isSelected)
                    Text(mode.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1)
                    Spacer(minLength: Space.xs)
                    if isSelected {
                        Text("Selected").themeType(theme.type.state).foregroundStyle(.theme(\.color.working))
                    }
                }
                .padding(.top, Space.l + 3)
                Text(mode.detail).themeType(theme.type.sub).lineSpacing(4).foregroundStyle(.theme(\.color.secondary))
                    .frame(maxWidth: .infinity, minHeight: 40, alignment: .topLeading)
                    .padding(.top, Space.m)
            }
            .padding(Space.l)
            .selectionCard(isSelected, radius: 11)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(mode.title). \(mode.detail)")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}

/// A moment in a connection's history.
struct TimelineEvent: Identifiable, Equatable {
    let id: Int
    let time: String
    let title: String
    let detail: String
    let tone: Tone
}

struct ConnectionTimeline: View {
    let events: [TimelineEvent]

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(events) { event in
                HStack(alignment: .top, spacing: 14) {
                    VStack(spacing: 0) {
                        Circle().fill(event.tone.color).frame(width: 8, height: 8).padding(.top, 5)
                        if event.id != events.last?.id {
                            Rectangle().fill(Color.white.opacity(0.14)).frame(width: 1).frame(maxHeight: .infinity)
                        }
                    }
                    .frame(width: 8)
                    Text(event.time).font(TypeRole.monoID).foregroundStyle(.inkSecondary).frame(width: 64, alignment: .leading)
                        .padding(.top, 1)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(event.title).font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(event.detail).font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.bottom, 16)
                    Spacer(minLength: 0)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

// MARK: - Recovery

/// A setup step that failed, in two sentences: what happened, then the one thing to do about it.
/// `output` is what the tool itself printed (agentctl, a harness's command), kept as it was sent.
struct SetupRecovery: Equatable {
    let problem: String
    /// Names the one action that retries: a button in the same region, or the page's Refresh.
    let next: String
    var output: String? = nil
    var tone: Tone = .failure

    /// What VoiceOver reads for the two sentences.
    var spoken: String { "\(problem) \(next)" }

    /// A message of ours is a lead sentence, then the tool's own reason ("Couldn’t start the
    /// sign-in. No such session."). The lead stays a sentence; the rest is output.
    static func split(_ message: String) -> (lead: String, rest: String?) {
        let text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let end = text.range(of: ". ") else { return (text, nil) }
        let rest = text[end.upperBound...].trimmingCharacters(in: .whitespacesAndNewlines)
        return (String(text[..<end.lowerBound]) + ".", rest.isEmpty ? nil : rest)
    }
}

/// A recovery in place (molecule): a 2 pt rule in the state's ink, the two sentences, then the
/// tool's output in the output well, which keeps its own height and scroll. It holds no button:
/// the region it sits in has the one action the second sentence names.
struct RecoveryNote: View {
    let recovery: SetupRecovery
    /// The most output lines shown before the well scrolls.
    var outputLines = 6
    @Environment(\.theme) private var theme

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            Rectangle().fill(.theme(recovery.tone.role)).frame(width: theme.line.selectedMarker > 0 ? theme.line.selectedMarker : 2)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Space.s) {
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text(recovery.problem).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    Text(recovery.next).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                }
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isStaticText)
                .accessibilityLabel(recovery.spoken)
                if let output = recovery.output, !output.isEmpty {
                    MultiplayerOutputWell(text: output, lines: outputLines)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .contain)
    }
}

// MARK: - Connect a workspace

struct SetupHost: Identifiable, Equatable {
    let id: String
    let detail: String
    let symbol: String
    let isRemote: Bool

    var name: String { id }
}

struct DiscoveredSession: Identifiable, Equatable {
    let id: String
    let client: AgentClient
    let place: String
    let state: TaskState
}

struct FirstRunPage: View {
    let hosts: [SetupHost]
    let sessions: [DiscoveredSession]
    let steps: [String]
    let proceed: () -> Void

    @State private var projectName: String
    @State private var projectKind: String
    @State private var projectPath: String
    @State private var selected: Set<String>

    init(projectName: String, projectKind: String, projectPath: String, hosts: [SetupHost], selected: Set<String>,
         sessions: [DiscoveredSession], steps: [String], proceed: @escaping () -> Void) {
        self.hosts = hosts
        self.sessions = sessions
        self.steps = steps
        self.proceed = proceed
        _projectName = State(initialValue: projectName)
        _projectKind = State(initialValue: projectKind)
        _projectPath = State(initialValue: projectPath)
        _selected = State(initialValue: selected)
    }

    /// Picks a directory with the system panel. Only this page's draft changes.
    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Use project"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let path = url.standardizedFileURL.path
        projectName = url.lastPathComponent
        projectPath = PathDisplay.abbreviated(path)
        projectKind = FileManager.default.fileExists(atPath: path + "/.git") ? "Git repository" : "Directory without Git"
    }

    private var checks: [String] {
        ["API online", "tmux available", "Git origin verified"]
            + hosts.filter { $0.isRemote && selected.contains($0.id) }.map { "\($0.name) reachable" }
    }

    private var visibleSessions: [DiscoveredSession] {
        sessions.filter { session in selected.contains { session.place.hasPrefix($0) } }
    }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "Workspace setup / Discovery", title: "Connect your workspace",
                       subtitle: "Choose a project and hosts, then review the agents already running there.") {
                EmptyView()
            }
        } content: {
            HStack(alignment: .top, spacing: 20) {
                projectCard
                discoveryCard.frame(width: 430)
            }
            flow
        }
    }

    private var projectCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 15) {
                Text("Project directory").font(TypeRole.section).tracking(-0.4).foregroundStyle(Palette.foreground)
                HStack(spacing: 14) {
                    IconTile(symbol: "folder", tone: .working, size: 44)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(projectName).font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(projectKind).font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                    }
                    Spacer(minLength: 12)
                    Button(action: chooseFolder) { Label("Choose folder", systemImage: "folder") }
                        .buttonStyle(CapsuleButtonStyle(height: 33))
                }
                HStack(spacing: 10) {
                    Image(systemName: "folder").font(.system(size: 13)).foregroundStyle(.inkSecondary)
                    Text(projectPath).font(.system(size: 13, design: .monospaced)).foregroundStyle(Palette.foreground)
                        .textSelection(.enabled)
                }
                .fieldBox()
            }
            .padding(24)
            Hairline()
            VStack(alignment: .leading, spacing: 16) {
                Text("Hosts to connect").font(TypeRole.section).tracking(-0.4).foregroundStyle(Palette.foreground)
                ForEach(hosts) { host in
                    HStack(spacing: 13) {
                        CheckToggle(label: "Connect \(host.name)", isOn: inclusion(of: host))
                        Image(systemName: host.symbol).font(.system(size: 15)).foregroundStyle(.inkSecondary).frame(width: 20)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(host.name).font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.foreground)
                            Text(host.detail).font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                        }
                        Spacer(minLength: 0)
                    }
                }
                Label("Remote aliases are read from ~/.ssh/config.", systemImage: "book")
                    .font(.system(size: 12)).foregroundStyle(.inkSecondary).padding(.top, 2)
            }
            .padding(24)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .panelSurface()
    }

    private var discoveryCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 12) {
                Kicker(text: "Preflight")
                Text("Connection checks").font(TypeRole.section).tracking(-0.4).foregroundStyle(Palette.foreground)
                LazyVGrid(columns: [GridItem(.flexible(), alignment: .leading), GridItem(.flexible(), alignment: .leading)],
                          alignment: .leading, spacing: 11) {
                    ForEach(checks, id: \.self) { check in
                        Label(check, systemImage: "checkmark").font(.system(size: 13))
                            .foregroundStyle(Color(hex: 0xCFE5D8))
                    }
                }
                .padding(.top, 3)
            }
            .padding(24)
            Hairline()
            VStack(alignment: .leading, spacing: 14) {
                HStack {
                    Kicker(text: "Existing sessions")
                    Spacer(minLength: 8)
                    MetaText(text: "\(visibleSessions.count)", monospaced: true)
                }
                if visibleSessions.isEmpty {
                    Text("No agent session found on the selected hosts.").font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                }
                ForEach(visibleSessions) { session in
                    HStack(spacing: 12) {
                        AgentAvatar(client: session.client, size: 34)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(session.client.displayName).font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(Palette.foreground)
                            Text(session.place).font(.system(size: 12)).foregroundStyle(.inkSecondary)
                        }
                        Spacer(minLength: 8)
                        StatusLabel(session.state, size: 12)
                    }
                    .accessibilityElement(children: .combine)
                }
                Label("Discovered panes are currently view-only.", systemImage: "eye")
                    .font(.system(size: 12)).foregroundStyle(.inkSecondary)
            }
            .padding(24)
        }
        .panelSurface()
    }

    private var flow: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Kicker(text: "Workspace setup")
                Spacer(minLength: 8)
                MetaText(text: "Step 1 of \(steps.count)")
            }
            HStack(spacing: 14) {
                ForEach(Array(steps.enumerated()), id: \.offset) { index, step in
                    if index > 0 {
                        Image(systemName: "chevron.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(.inkSecondary)
                    }
                    HStack(spacing: 9) {
                        Text("\(index + 1)").font(.system(size: 11, weight: .bold))
                            .foregroundStyle(index == 0 ? Palette.onAccent : Palette.secondary)
                            .frame(width: 22, height: 22)
                            .background(index == 0 ? Palette.focus : Palette.chrome, in: Circle())
                        Text(step).font(.system(size: 13, weight: index == 0 ? .semibold : .regular))
                            .foregroundStyle(index == 0 ? Palette.foreground : Palette.secondary)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityAddTraits(index == 0 ? .isSelected : [])
                }
                Spacer(minLength: 12)
                Button(action: proceed) { Label("Continue to clients", systemImage: "arrow.right") }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
                    .disabled(selected.isEmpty)
                    .help(selected.isEmpty ? "Select at least one host" : "Continue to client setup")
            }
        }
        .padding(.horizontal, 24).padding(.vertical, 18)
        .panelSurface()
    }

    private func inclusion(of host: SetupHost) -> Binding<Bool> {
        Binding(get: { selected.contains(host.id) },
                set: { isOn in
                    if isOn { selected.insert(host.id) } else { selected.remove(host.id) }
                })
    }
}

// MARK: - Hosts and capabilities

/// One host in a host list (molecule): its mark, its name over what kind of host it is, then its
/// state. The chosen row is a selection card. `badge` is a short note beside the name ("In use").
struct HostListRow: View {
    let symbol: String
    let name: String
    let kind: String
    let status: String
    let tone: Tone
    let statusSymbol: String
    var isSelected = false
    /// The mark takes the working ink on the chosen row.
    var isLit = false
    var badge: String? = nil
    @Environment(\.theme) private var theme

    var body: some View {
        HStack(spacing: Space.m + 1) {
            IconTile(symbol: symbol, tone: isSelected && isLit ? .working : .neutral, size: 31)
            VStack(alignment: .leading, spacing: Space.xs) {
                HStack(spacing: Space.s) {
                    Text(name).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                        .lineLimit(1).truncationMode(.middle)
                    if let badge { MultiplayerBadge(text: badge, symbol: "checkmark", tone: .working) }
                }
                Text(kind).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(1)
            }
            Spacer(minLength: Space.s)
            ThemeStatus(text: status, tone: tone, symbol: statusSymbol)
        }
        .padding(.horizontal, Space.l - 1)
        .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight + 24, alignment: .leading)
        .background {
            if isSelected { Color.clear.selectionCard(true) }
        }
        .contentShape(Rectangle())
    }
}

struct EnrolledHost: Identifiable, Equatable {
    let id: String
    let kind: String
    let typeLabel: String
    let symbol: String
    let isConnected: Bool
    /// "Persistent helper", "SSH-only" or "Local service".
    let mode: String
    let checkout: String
    let activeRun: String?
    let lastSeen: String?

    var name: String { id }
}

struct CapabilityComparison: Identifiable, Equatable {
    let id: String
    let persistentHelper: String
    let sshOnly: String
}

struct HostsPage: View {
    let subtitle: String
    let hosts: [EnrolledHost]
    let capabilities: [CapabilityComparison]
    let configPath: String
    let policyTitle: String
    let policyDetail: String
    let policyStatus: String
    let enroll: () -> Void
    let recover: (EnrolledHost) -> Void

    @Environment(\.theme) private var theme
    @State private var selection: String
    @State private var checking = false
    @State private var lastCheck = "just now"

    init(subtitle: String, hosts: [EnrolledHost], selection: String, capabilities: [CapabilityComparison],
         configPath: String, policyTitle: String, policyDetail: String, policyStatus: String,
         enroll: @escaping () -> Void, recover: @escaping (EnrolledHost) -> Void) {
        self.subtitle = subtitle
        self.hosts = hosts
        self.capabilities = capabilities
        self.configPath = configPath
        self.policyTitle = policyTitle
        self.policyDetail = policyDetail
        self.policyStatus = policyStatus
        self.enroll = enroll
        self.recover = recover
        _selection = State(initialValue: selection)
    }

    private var host: EnrolledHost? { hosts.first { $0.id == selection } ?? hosts.first }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "Workspace / Infrastructure", title: "Hosts", subtitle: subtitle) {
                Button(action: enroll) { Label("Enroll SSH host", systemImage: "plus") }
                    .buttonStyle(ThemeButtonStyle(prominent: true))
            }
        } content: {
            CollectionInspector(collectionWidth: 382) {
                hostList
            } inspector: {
                if let host { detail(host) }
            }
            HStack(spacing: Space.l - 1) {
                IconTile(symbol: "checkmark.shield", tone: .focus)
                VStack(alignment: .leading, spacing: 5) {
                    Text(policyTitle).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                    Text(policyDetail).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                }
                Spacer(minLength: Space.m)
                ThemeStatus(text: policyStatus, tone: .focus, symbol: "pause.circle")
            }
            .padding(.horizontal, theme.space.sectionInset).padding(.vertical, theme.space.bandTop)
            .themePanel()
            .accessibilityElement(children: .combine)
        }
    }

    private var hostList: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack {
                ThemeHeading(text: "Enrolled hosts")
                Spacer(minLength: Space.s)
                MetaText(text: "\(hosts.count)", monospaced: true)
            }
            .padding(.horizontal, Space.l - 1).padding(.top, Space.s).padding(.bottom, Space.m)
            ForEach(hosts) { item in
                let isSelected = item.id == host?.id
                Button {
                    selection = item.id
                    lastCheck = "just now"
                } label: {
                    HostListRow(symbol: item.symbol, name: item.name, kind: item.kind,
                                status: item.isConnected ? "Connected" : "Disconnected",
                                tone: item.isConnected ? .working : .attention,
                                statusSymbol: item.isConnected ? "checkmark.circle.fill" : "bolt.slash",
                                isSelected: isSelected, isLit: item.isConnected)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(item.name), \(item.kind), \(item.isConnected ? "connected" : "disconnected")")
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }
            ThemeRule().padding(.horizontal, 14).padding(.top, 14)
            HStack(spacing: Space.m) {
                Image(systemName: "book").font(.system(size: theme.type.body.size - 1)).foregroundStyle(.theme(\.color.secondary))
                VStack(alignment: .leading, spacing: 3) {
                    Text("SSH configuration").themeType(theme.type.sub).foregroundStyle(.theme(\.surface.softInk))
                    Text(configPath).themeType(theme.type.mono).foregroundStyle(.theme(\.color.secondary))
                }
            }
            .padding(.horizontal, Space.l - 1).padding(.top, 10).padding(.bottom, 6)
        }
        .padding(10)
        .themePanel()
    }

    private func detail(_ host: EnrolledHost) -> some View {
        let inset = theme.space.sectionInset + 1
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: Space.l) {
                IconTile(symbol: host.symbol, tone: host.isConnected ? .working : .attention, size: 46)
                VStack(alignment: .leading, spacing: 6) {
                    ThemeHeading(text: host.typeLabel)
                    Text(host.name).themeType(theme.pageType.detailTitle)
                        .foregroundStyle(.theme(\.color.foreground)).accessibilityAddTraits(.isHeader)
                }
                Spacer(minLength: Space.m)
                ThemeStatus(text: host.isConnected ? "Connected" : "Disconnected",
                            tone: host.isConnected ? .working : .attention,
                            symbol: host.isConnected ? "checkmark.circle.fill" : "bolt.slash")
            }
            .padding(.horizontal, inset).padding(.top, theme.space.bandTop + 2)
            HStack(alignment: .top, spacing: Space.l) {
                FactColumn(label: "Connection mode", value: host.mode)
                ThemeRule(vertical: true).frame(height: 42)
                FactColumn(label: "Project checkout", value: host.checkout, monospaced: true)
                ThemeRule(vertical: true).frame(height: 42)
                FactColumn(label: "Active run", value: host.activeRun ?? "None")
            }
            .padding(.horizontal, inset).padding(.vertical, theme.space.bandTop + 2)
            ThemeRule()
            VStack(alignment: .leading, spacing: Space.l) {
                Text("Connection capabilities").themeType(theme.pageType.sectionTitle)
                    .foregroundStyle(.theme(\.color.foreground)).accessibilityAddTraits(.isHeader)
                DataTable(headers: ["During an SSH outage", "Persistent helper", "SSH-only"], weights: [36, 33, 31],
                          rows: capabilities, carded: false, rowHeight: 51) { row, column in
                    switch column {
                    case 0:
                        Text(row.id).themeType(theme.type.body).foregroundStyle(.theme(\.color.foreground))
                    case 1:
                        Text(row.persistentHelper).themeType(theme.type.body)
                            .foregroundStyle(.theme(host.mode == "Persistent helper" ? \.color.working : \.color.secondary))
                    default:
                        Text(row.sshOnly).themeType(theme.type.body)
                            .foregroundStyle(.theme(host.mode == "SSH-only" ? \.color.working : \.color.secondary))
                    }
                }
                if !host.isConnected {
                    Callout(symbol: "bolt.slash", title: "\(host.name) is disconnected",
                            detail: "Last output \(host.lastSeen ?? "unknown"). Existing tmux work can continue; decisions are reviewed on reconnect.",
                            tone: .attention)
                }
            }
            .padding(.horizontal, inset).padding(.vertical, theme.space.bandTop + 2)
            ThemeRule()
            HStack(spacing: 10) {
                if checking { ProgressView().controlSize(.small) } else {
                    Image(systemName: "waveform.path.ecg").font(.system(size: theme.pageType.meta.size)).foregroundStyle(.theme(\.color.secondary))
                }
                Text(checking ? "Checking connection…" : "Last connection check \(lastCheck)")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                Spacer(minLength: Space.m)
                if !host.isConnected {
                    Button { recover(host) } label: { Label("Review recovery", systemImage: "arrow.right") }
                        .buttonStyle(ThemeButtonStyle())
                }
                Button(action: check) { Label("Check connection", systemImage: "arrow.clockwise") }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(checking)
            }
            .padding(.horizontal, inset)
            .frame(minHeight: theme.space.controlHeightLarge + 31)
            .background(theme.surface.footerFill.color)
        }
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Host \(host.name)")
    }

    private func check() {
        checking = true
        Task {
            try? await Task.sleep(for: .milliseconds(900))
            checking = false
            lastCheck = "a moment ago"
        }
    }
}

// MARK: - Clients and MCP

struct ClientCapability: Identifiable, Equatable {
    let id: String
    let detail: String
}

struct ClientProfile: Identifiable, Equatable {
    let id: String
    let kind: String
    let symbol: String
    let tone: Tone
    /// A launch profile's executable and arguments can be edited; a discovered client's cannot.
    let isLaunchProfile: Bool
    var name: String
    var executable: String
    var arguments: String
    let mcpCommand: String
    let connectionTest: String
    let capabilities: [ClientCapability]
    let delegationMode: String
    let delegationDetail: String
    let hint: String
}

struct ClientsPage: View {
    @State private var profiles: [ClientProfile]
    @State private var selection: String
    @State private var copied = false

    init(profiles: [ClientProfile], selection: String) {
        _profiles = State(initialValue: profiles)
        _selection = State(initialValue: selection)
    }

    /// Adds an empty launch profile to this page's draft list, modelled on the last launch profile.
    private func addProfile() {
        guard let template = profiles.last(where: \.isLaunchProfile) ?? profiles.last else { return }
        let id = "profile-\(profiles.count + 1)"
        profiles.append(ClientProfile(
            id: id, kind: "Reusable launch profile", symbol: "command", tone: .working, isLaunchProfile: true,
            name: "New profile", executable: "", arguments: "",
            mcpCommand: template.mcpCommand, connectionTest: "Not tested yet",
            capabilities: template.capabilities, delegationMode: template.delegationMode,
            delegationDetail: template.delegationDetail, hint: template.hint))
        selection = id
    }

    private var index: Int? { profiles.firstIndex { $0.id == selection } ?? (profiles.isEmpty ? nil : 0) }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "Workspace / Integrations", title: "Clients & MCP",
                       subtitle: "Configure launch profiles and the tools available to managed agents.") {
                Button(action: addProfile) { Label("Add launch profile", systemImage: "plus") }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
            }
        } content: {
            HStack(spacing: 14) {
                ForEach(profiles) { profile in
                    let isSelected = profile.id == selection
                    Button {
                        selection = profile.id
                        copied = false
                    } label: {
                        HStack(spacing: 14) {
                            IconTile(symbol: profile.symbol, tone: profile.tone, size: 44)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(profile.name).font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.foreground)
                                Text(profile.kind).font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                            }
                            Spacer(minLength: 8)
                            Image(systemName: "chevron.right").font(.system(size: 11, weight: .semibold)).foregroundStyle(.inkSecondary)
                        }
                        .padding(.horizontal, 18)
                        .frame(maxWidth: .infinity, minHeight: 78, alignment: .leading)
                        .selectionCard(isSelected, radius: 12)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(profile.name), \(profile.kind)")
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                }
            }
            if let index {
                HStack(alignment: .top, spacing: 20) {
                    profileCard(index)
                    capabilityCard(profiles[index])
                }
            }
        }
    }

    private func profileCard(_ index: Int) -> some View {
        let profile = profiles[index]
        return VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 14) {
                Kicker(text: profile.isLaunchProfile ? "Launch profile" : "Discovered client")
                HStack {
                    Text(profile.name).font(TypeRole.focusTitle).tracking(-0.5).foregroundStyle(Palette.foreground)
                    Spacer(minLength: 8)
                    StatusLabel(text: "Enabled", tone: .working, symbol: "checkmark.circle.fill", size: 12)
                }
                if profile.isLaunchProfile {
                    LabeledField(label: "Profile name") { editor("Profile name", symbol: "command", text: $profiles[index].name) }
                    LabeledField(label: "Executable") { editor("Executable", symbol: "terminal", text: $profiles[index].executable) }
                    LabeledField(label: "Launch arguments") {
                        editor("Launch arguments", symbol: "chevron.left.forwardslash.chevron.right",
                               text: $profiles[index].arguments)
                    }
                } else {
                    LabeledField(label: "Executable") { StaticField(symbol: "terminal", value: profile.executable) }
                    LabeledField(label: "Launch arguments") {
                        StaticField(symbol: "chevron.left.forwardslash.chevron.right", value: profile.arguments)
                    }
                    Text("Commander found this client on its own. Add a launch profile to start it with different arguments.")
                        .font(.system(size: 12.5)).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(24)
            Hairline()
            VStack(alignment: .leading, spacing: 13) {
                HStack {
                    Text("Commander MCP").font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.foreground)
                    Spacer(minLength: 8)
                    StatusLabel(text: "Connected", tone: .working, symbol: "checkmark.circle.fill", size: 12)
                }
                Text("Add this command as a stdio server in your client’s MCP settings.")
                    .font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                HStack(spacing: 10) {
                    Image(systemName: "terminal").font(.system(size: 12)).foregroundStyle(.inkSecondary)
                    Text(profile.mcpCommand).font(.system(size: 13, design: .monospaced)).foregroundStyle(Palette.foreground)
                        .textSelection(.enabled)
                    Spacer(minLength: 8)
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(profile.mcpCommand, forType: .string)
                        copied = true
                    } label: { Label(copied ? "Copied" : "Copy config", systemImage: copied ? "checkmark" : "doc.on.doc") }
                        .buttonStyle(CapsuleButtonStyle(height: 29))
                }
                .fieldBox(height: 46)
                KeyValueRow(key: "Connection test", value: profile.connectionTest)
            }
            .padding(24)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .panelSurface()
    }

    private func editor(_ label: String, symbol: String, text: Binding<String>) -> some View {
        HStack(spacing: 10) {
            Image(systemName: symbol).font(.system(size: 13)).foregroundStyle(.inkSecondary)
            TextField(label, text: text).textFieldStyle(.plain).font(.system(size: 13, design: .monospaced))
                .accessibilityLabel(label)
        }
        .fieldBox()
    }

    private func capabilityCard(_ profile: ClientProfile) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 15) {
                Kicker(text: "Advertised capabilities")
                Text("Delegation & control").font(TypeRole.focusTitle).tracking(-0.5).foregroundStyle(Palette.foreground)
                ForEach(profile.capabilities) { capability in
                    EvidenceRow(title: capability.id, detail: capability.detail)
                }
            }
            .padding(24)
            Hairline()
            VStack(alignment: .leading, spacing: 12) {
                HStack {
                    Text("Managed delegation").font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.foreground)
                    Spacer(minLength: 8)
                    StatusLabel(text: profile.delegationMode, tone: .focus, symbol: "person.2", size: 12)
                }
                Text(profile.delegationDetail).font(.system(size: 13)).lineSpacing(4).foregroundStyle(.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                Label(profile.hint, systemImage: "bubble.left").font(.system(size: 12)).foregroundStyle(.inkSecondary)
            }
            .padding(24)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .panelSurface()
    }
}

// MARK: - Adopt an existing session

struct PreservationCheck: Identifiable, Equatable {
    let id: String
    let detail: String
    /// What the check reports before the identity is verified in the live pane.
    var pendingDetail: String? = nil
}

struct DiscoveredPane: Identifiable, Equatable {
    enum Identity: Equatable { case verified, needsVerification, consoleOnly }

    let id: String
    let name: String
    /// Typed provider reported by discovery. Nil for plain shells and unidentified sessions; never
    /// derived from `name`.
    var provider: AgentClient? = nil
    let place: String
    let identity: Identity
    var note: String? = nil
    let pane: String
    let conversation: String?
    let hostDirectory: String
    let taskState: String
    let joinMethod: String
    let checks: [PreservationCheck]
    var warningTitle: String? = nil
    var warningDetail: String? = nil
}

struct AdoptionPage: View {
    let panes: [DiscoveredPane]
    let runLabel: String
    let runID: String

    @State private var selection: String
    @State private var verified = Set<String>()
    @State private var adopted = Set<String>()
    @State private var refreshing = false

    init(panes: [DiscoveredPane], selection: String, runLabel: String, runID: String) {
        self.panes = panes
        self.runLabel = runLabel
        self.runID = runID
        _selection = State(initialValue: selection)
    }

    private var pane: DiscoveredPane? { panes.first { $0.id == selection } ?? panes.first }

    private func identity(of pane: DiscoveredPane) -> DiscoveredPane.Identity {
        pane.identity == .needsVerification && verified.contains(pane.id) ? .verified : pane.identity
    }

    private func label(for identity: DiscoveredPane.Identity) -> (String, Tone, String) {
        switch identity {
        case .verified: return ("Verified", Tone.working, "checkmark.circle.fill")
        case .needsVerification: return ("Verify identity", Tone.attention, "questionmark.circle.fill")
        case .consoleOnly: return ("Console only", Tone.neutral, "terminal")
        }
    }

    private var unverified: DiscoveredPane? { panes.first { identity(of: $0) == .needsVerification } }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "Workspace / Discovery", title: "Adopt a session",
                       subtitle: "Link an existing tmux pane to its live conversation.") {
                Button(action: refresh) {
                    Label(refreshing ? "Refreshing…" : "Refresh discovery", systemImage: "arrow.clockwise")
                }
                .buttonStyle(CapsuleButtonStyle())
                .disabled(refreshing)
            }
        } content: {
            CollectionInspector(collectionWidth: 430) {
                paneList
            } inspector: {
                if let pane { detail(pane) }
            }
            if let pending = unverified, let title = pending.warningTitle {
                HStack(spacing: 15) {
                    IconTile(symbol: "exclamationmark.triangle", tone: .attention)
                    VStack(alignment: .leading, spacing: 5) {
                        Text(title).font(.system(size: 15, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(pending.warningDetail ?? "").font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 12)
                    Button { selection = pending.id } label: { Label("View \(pending.name) pane", systemImage: "eye") }
                        .buttonStyle(CapsuleButtonStyle())
                }
                .padding(.horizontal, 24).padding(.vertical, 20)
                .panelSurface(edge: Palette.attentionSoftEdge)
            }
        }
    }

    private var paneList: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Kicker(text: "Discovered panes")
                Spacer(minLength: 8)
                MetaText(text: "\(panes.count)", monospaced: true)
            }
            .padding(.horizontal, 8).padding(.top, 6).padding(.bottom, 6)
            ForEach(panes) { item in
                let isSelected = item.id == pane?.id
                let state = label(for: identity(of: item))
                Button { selection = item.id } label: {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            if let provider = item.provider {
                                AgentAvatar(client: provider, size: 31)
                            } else {
                                IconTile(symbol: "terminal", tone: state.1, size: 31)
                            }
                            Spacer(minLength: 8)
                            StatusLabel(text: adopted.contains(item.id) ? "Adopted" : state.0, tone: state.1,
                                        symbol: state.2, size: 11.5)
                        }
                        Text(item.name).font(.system(size: 15, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(item.place).font(TypeRole.monoID).foregroundStyle(.inkSecondary)
                        if let note = item.note {
                            Text(note).font(.system(size: 12)).foregroundStyle(.inkSecondary)
                        }
                    }
                    .padding(15)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .selectionCard(isSelected)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(item.name), \(item.place), \(state.0)")
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }
        }
        .padding(14)
        .panelSurface()
    }

    private func detail(_ pane: DiscoveredPane) -> some View {
        let current = identity(of: pane)
        let state = label(for: current)
        let isAdopted = adopted.contains(pane.id)
        return VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 18) {
                HStack(alignment: .top) {
                    VStack(alignment: .leading, spacing: 7) {
                        Kicker(text: "Selected session")
                        Text(pane.name).font(.system(size: 26, weight: .semibold)).tracking(-0.8)
                            .foregroundStyle(Palette.foreground).accessibilityAddTraits(.isHeader)
                    }
                    Spacer(minLength: 12)
                    StatusLabel(text: current == .verified ? "Identity verified" : state.0, tone: state.1,
                                symbol: state.2, size: 12)
                }
                HStack(spacing: 12) {
                    endpoint("terminal", "tmux pane", pane.pane)
                    Image(systemName: current == .verified ? "link" : "link.badge.plus").font(.system(size: 15))
                        .foregroundStyle(current == .verified ? Palette.working : Palette.secondary)
                    endpoint("bubble.left", "Conversation", pane.conversation ?? "Not available")
                }
                VStack(spacing: 13) {
                    KeyValueRow(key: "Host and directory", value: pane.hostDirectory, monospaced: true)
                    KeyValueRow(key: "Existing task state", value: pane.taskState)
                    KeyValueRow(key: "Join method", value: pane.joinMethod)
                }
            }
            .padding(24)
            Hairline()
            VStack(alignment: .leading, spacing: 16) {
                Kicker(text: "Preservation checks")
                if pane.checks.isEmpty {
                    Text("This pane has no agent conversation. Its console stays visible and ordinary terminal use is unaffected.")
                        .font(.system(size: 12.5)).foregroundStyle(.inkSecondary).fixedSize(horizontal: false, vertical: true)
                } else {
                    LazyVGrid(columns: [GridItem(.flexible(), alignment: .topLeading), GridItem(.flexible(), alignment: .topLeading)],
                              alignment: .leading, spacing: 17) {
                        ForEach(pane.checks) { check in
                            let passed = current == .verified || check.pendingDetail == nil
                            EvidenceRow(title: check.id, detail: passed ? check.detail : (check.pendingDetail ?? check.detail),
                                        passed: passed)
                        }
                    }
                }
            }
            .padding(24)
            Hairline()
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Associate with run").font(.system(size: 12)).foregroundStyle(.inkSecondary)
                    HStack(spacing: 7) {
                        Text(runLabel).font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(runID).font(TypeRole.monoID).foregroundStyle(.inkSecondary)
                    }
                }
                Spacer(minLength: 12)
                if current == .needsVerification {
                    Button { verified.insert(pane.id) } label: { Label("Verify in live pane", systemImage: "eye") }
                        .buttonStyle(CapsuleButtonStyle())
                }
                if current == .consoleOnly {
                    UnavailableAction(title: "Adopt session", symbol: "link",
                                      reason: "This pane has no agent conversation to adopt.")
                } else {
                    Button { adopted.insert(pane.id) } label: {
                        Label(isAdopted ? "Adopted" : "Adopt session", systemImage: isAdopted ? "checkmark" : "link")
                    }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
                    .disabled(isAdopted || current != .verified)
                    .help(current == .verified ? "Adopt this session into \(runLabel)" : "Verify the session's identity first")
                }
            }
            .padding(.horizontal, 24)
            .frame(minHeight: 72)
            .background(Palette.footer.opacity(0.6))
        }
        .panelSurface()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Session \(pane.name)")
    }

    private func endpoint(_ symbol: String, _ title: String, _ value: String) -> some View {
        HStack(spacing: 11) {
            Image(systemName: symbol).font(.system(size: 14)).foregroundStyle(.inkSecondary)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.system(size: 13, weight: .semibold)).foregroundStyle(Palette.foreground)
                Text(value).font(TypeRole.monoID).foregroundStyle(.inkSecondary).lineLimit(1)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 14)
        .frame(maxWidth: .infinity, minHeight: 56, alignment: .leading)
        .background(Palette.well, in: RoundedRectangle(cornerRadius: Radius.field))
        .overlay { RoundedRectangle(cornerRadius: Radius.field).strokeBorder(.inkHairline) }
        .accessibilityElement(children: .combine)
    }

    private func refresh() {
        refreshing = true
        Task {
            try? await Task.sleep(for: .milliseconds(900))
            refreshing = false
        }
    }
}

// MARK: - Recover a connection

struct AffectedWorker: Identifiable, Equatable {
    enum Follow: Equatable { case checkDelivery, heldByYou }

    let id: String
    let detail: String
    let branch: String
    let follow: Follow

    var name: String { id }
}

struct RecoveryReport {
    let kicker: String
    let summary: String
    let events: [TimelineEvent]
    let workers: [AffectedWorker]
    let heldWorker: String
    let gapNote: String
    let recipient: String
    let messageID: String
    let accepted: String
    let message: String
    let reconciled: String
}

struct RecoveryPage: View {
    private enum Delivery: Equatable { case unknown, checking, confirmed }

    let report: RecoveryReport
    let openWorker: (String) -> Void

    @State private var delivery = Delivery.unknown
    @State private var handedBack = false

    var body: some View {
        TaskSheet {
            PageHeader(kicker: report.kicker, title: "Connection recovery", subtitle: report.summary) { EmptyView() }
        } form: {
            VStack(alignment: .leading, spacing: 18) {
                FormSection(title: "Connection timeline") {
                    StatusLabel(text: "Connected", tone: .working, symbol: "checkmark.circle.fill", size: 12)
                } content: {
                    ConnectionTimeline(events: report.events)
                }
                Hairline()
                FormSection(title: "Affected workers") { EmptyView() } content: { workers }
                control
                Label(report.gapNote, systemImage: "clock").font(.system(size: 12)).foregroundStyle(.inkSecondary)
            }
        } aside: {
            operation
        } footer: {
            SheetFooter(symbol: "clock", note: delivery == .confirmed ? "Reconciled just now" : report.reconciled) {
                UnavailableAction(title: "Resend message",
                                  reason: delivery == .confirmed
                                      ? "The worker already received \(report.messageID)."
                                      : "Sending again is disabled until delivery can be ruled out.")
                Button(action: check) {
                    Label(delivery == .checking ? "Checking…" : "Check delivery", systemImage: "arrow.clockwise")
                }
                .buttonStyle(CapsuleButtonStyle(prominent: true))
                .disabled(delivery != .unknown)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Connection recovery")
    }

    private var workers: some View {
        DataTable(headers: ["Worker", "Connection", "Action"], weights: [44, 24, 32], rows: report.workers,
                  carded: false, rowHeight: 57) { worker, column in
            switch column {
            case 0:
                Button { openWorker(worker.id) } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(worker.name).font(.system(size: 13, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text("\(worker.detail) · \(worker.branch)").font(TypeRole.meta).foregroundStyle(.inkSecondary)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open \(worker.name)")
            case 1:
                StatusLabel(text: "Restored", tone: .working, symbol: "checkmark.circle.fill", size: 12)
            default:
                switch worker.follow {
                case .checkDelivery:
                    CapabilityChip(text: delivery == .confirmed ? "Delivered" : "Check delivery",
                                   tone: delivery == .confirmed ? .working : .attention)
                case .heldByYou:
                    Label(handedBack ? "Handed back" : "You have control", systemImage: handedBack ? "eye" : "hand.raised")
                        .font(.system(size: 12.5)).foregroundStyle(Color(hex: 0xD3D6E0))
                }
            }
        }
    }

    private var control: some View {
        HStack(alignment: .center, spacing: 12) {
            if handedBack {
                Callout(symbol: "eye", title: "\(report.heldWorker) is back with its coordinator",
                        detail: "You are observing again. Take terminal control from the worker's tile to type into it.")
            } else {
                Callout(symbol: "waveform.path.ecg", title: "You retain control of \(report.heldWorker)",
                        detail: "Only you can hand \(report.heldWorker) back to its coordinator. Reconnecting preserved your input control.")
            }
            if !handedBack {
                Button("Hand back") { handedBack = true }
                    .buttonStyle(HandbackButtonStyle())
                    .accessibilityLabel("Hand back input for \(report.heldWorker)")
            }
        }
    }

    private var operation: some View {
        VStack(alignment: .leading, spacing: 0) {
            PanelTitle(symbol: "bubble.left", kicker: "Operation detail", title: "Worker message")
            Group {
                switch delivery {
                case .unknown:
                    StatusLabel(text: "Delivery unknown", tone: .attention, symbol: "questionmark.circle.fill", size: 12)
                case .checking:
                    StatusLabel(text: "Checking the worker inbox", tone: .attention, symbol: "clock", size: 12)
                case .confirmed:
                    StatusLabel(text: "Delivered", tone: .working, symbol: "checkmark.circle.fill", size: 12)
                }
            }
            .padding(.top, 18)
            Hairline().padding(.top, 16).padding(.bottom, 20)
            VStack(spacing: 15) {
                KeyValueRow(key: "Recipient", value: report.recipient)
                KeyValueRow(key: "Message ID", value: report.messageID, monospaced: true)
                KeyValueRow(key: "Accepted", value: report.accepted)
                KeyValueRow(key: "Worker receipt", value: delivery == .confirmed ? "Found in inbox" : "Unverified")
                KeyValueRow(key: "Outcome", value: delivery == .confirmed ? "delivered" : "delivery_unknown", monospaced: true)
            }
            Hairline().padding(.top, 22).padding(.bottom, 20)
            Kicker(text: "Original message")
            Text(report.message).font(.system(size: 14)).lineSpacing(4).foregroundStyle(Color(hex: 0xE6E8F0))
                .padding(.leading, 14).padding(.vertical, 4)
                .overlay(alignment: .leading) { Rectangle().fill(Palette.assignmentRule).frame(width: 2) }
                .padding(.top, 13).padding(.bottom, 20)
                .textSelection(.enabled)
            if delivery == .confirmed {
                Callout(symbol: "checkmark", title: "Delivery confirmed",
                        detail: "\(report.messageID) is in the worker's inbox. Nothing was sent twice.")
            } else {
                Callout(symbol: "exclamationmark.triangle", title: "Awaiting delivery evidence",
                        detail: "Check the worker inbox for \(report.messageID). Sending again is disabled until delivery can be ruled out.",
                        tone: .attention)
            }
        }
        .inspectorCard()
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Operation detail for \(report.messageID)")
    }

    private func check() {
        delivery = .checking
        Task {
            try? await Task.sleep(for: .milliseconds(1100))
            delivery = .confirmed
        }
    }
}

// MARK: - Provider sign-in (operation detail)

struct OperationFact: Identifiable, Equatable {
    let id: String
    let value: String
    var monospaced = false
}

struct OperationEvent: Identifiable, Equatable {
    let id: Int
    let time: String
    let text: String
}

struct OperationDetail {
    let kicker: String
    let title: String
    let noticeTitle: String
    let noticeDetail: String
    let facts: [OperationFact]
    let history: [OperationEvent]
    let workerName: String
}

struct OperationDetailPage: View {
    private enum Phase: Equatable { case waiting, checking, resumed }

    let operation: OperationDetail
    let openPrompt: () -> Void

    @State private var phase = Phase.waiting

    private var history: [OperationEvent] {
        guard phase == .resumed else { return operation.history }
        let next = (operation.history.map(\.id).max() ?? 0) + 1
        return operation.history + [
            OperationEvent(id: next, time: "now", text: "Sign-in confirmed"),
            OperationEvent(id: next + 1, time: "now", text: "Assignment resumed on the same operation")
        ]
    }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: operation.kicker, title: "Operation detail",
                       subtitle: "Resume the original request after completing the provider step.") { EmptyView() }
        } content: {
            HStack(alignment: .top, spacing: 22) {
                main
                aside.frame(width: 340)
            }
        }
    }

    private var main: some View {
        VStack(alignment: .leading, spacing: 18) {
            SectionHeading(title: operation.title) {
                switch phase {
                case .waiting:
                    StatusLabel(text: "Needs your input", tone: .attention, symbol: "questionmark.circle.fill", size: 12)
                case .checking:
                    StatusLabel(text: "Checking sign-in", tone: .attention, symbol: "clock", size: 12)
                case .resumed:
                    StatusLabel(text: "Resumed", tone: .working, symbol: "checkmark.circle.fill", size: 12)
                }
            }
            if phase == .resumed {
                Callout(symbol: "checkmark", title: "Sign-in complete",
                        detail: "\(operation.workerName) resumed its existing assignment. No new operation was created.")
            } else {
                Callout(symbol: "lock", title: operation.noticeTitle, detail: operation.noticeDetail, tone: .attention)
            }
            DataTable(headers: ["Operation", "Value"], weights: [32, 68], rows: operation.facts, carded: false,
                      rowHeight: 48) { fact, column in
                if column == 0 {
                    Text(fact.id).font(.system(size: 13)).foregroundStyle(.inkSecondary)
                } else {
                    Text(fact.id == "Outcome" && phase == .resumed ? "resumed" : fact.value)
                        .font(fact.monospaced ? .system(size: 12.5, design: .monospaced) : .system(size: 13.5))
                        .foregroundStyle(Palette.foreground).textSelection(.enabled)
                }
            }
            .overlay { RoundedRectangle(cornerRadius: Radius.field).strokeBorder(.inkHairline) }
            .clipShape(RoundedRectangle(cornerRadius: Radius.field))
            HStack(spacing: 10) {
                Spacer(minLength: 0)
                Button(action: refresh) {
                    Label(phase == .checking ? "Checking…" : "Refresh status", systemImage: "arrow.clockwise")
                }
                .buttonStyle(CapsuleButtonStyle())
                .disabled(phase != .waiting)
                Button(action: openPrompt) { Label("Open sign-in prompt", systemImage: "terminal") }
                    .buttonStyle(CapsuleButtonStyle(prominent: true))
                    .disabled(phase == .resumed)
            }
        }
        .padding(24)
        .frame(maxWidth: .infinity, alignment: .leading)
        .panelSurface()
    }

    private var aside: some View {
        VStack(alignment: .leading, spacing: 0) {
            Label("Operation history", systemImage: "clock.arrow.circlepath")
                .font(.system(size: 16, weight: .semibold)).foregroundStyle(Palette.foreground)
                .accessibilityAddTraits(.isHeader)
                .padding(.bottom, 14)
            ForEach(history) { event in
                Hairline()
                VStack(alignment: .leading, spacing: 5) {
                    Text(event.time).font(TypeRole.monoMeta).foregroundStyle(.inkSecondary)
                    Text(event.text).font(.system(size: 13.5)).foregroundStyle(Palette.foreground)
                }
                .padding(.vertical, 12)
                .accessibilityElement(children: .combine)
            }
            Hairline()
            Label(phase == .resumed ? "Operation resumed" : "Waiting on you",
                  systemImage: phase == .resumed ? "checkmark" : "clock")
                .font(.system(size: 12)).foregroundStyle(.inkSecondary)
                .padding(.top, 14)
        }
        .padding(20)
        .frame(maxWidth: .infinity, alignment: .leading)
        .panelSurface()
    }

    private func refresh() {
        phase = .checking
        Task {
            try? await Task.sleep(for: .milliseconds(1100))
            phase = .resumed
        }
    }
}

// MARK: - Preferences

/// A section of the Preferences page: the name on its tab and over its heading.
enum PreferencesSection: String, CaseIterable, Identifiable {
    case appearance, attention, transcripts

    var id: String { rawValue }

    var title: String {
        switch self {
        case .appearance: "Appearance"
        case .attention: "Attention"
        case .transcripts: "Transcripts"
        }
    }
}

struct PreferencesPage: View {
    let projectName: String
    let retentionOptions: [String]
    /// Shown when the page is drawn with the system's reduced-transparency and contrast settings.
    let showsSystemAppearance: Bool
    let presentation: AttentionPresentation
    let choosePresentation: (AttentionPresentation) -> Void
    /// The themes on offer. The current one comes from the environment.
    let themes: [Theme]
    let chooseTheme: (ThemeID) -> Void
    /// The presentations on offer. The live window offers the ones the cockpit can show.
    var presentations = AttentionPresentation.allCases
    /// Recording and retention are shown only where they can be set.
    var showsRecording = true
    /// Opens the app's own Settings window (launch settings), where there is one.
    var openAppSettings: (() -> Void)? = nil

    @Environment(\.theme) private var theme
    @Environment(\.usesOpaqueSurfaces) private var opaqueSurfaces
    @Environment(\.usesStrongContrast) private var strongContrast
    @State private var recording = true
    @State private var retention: String
    /// The section last chosen in the section tabs, and how many times one was chosen: each
    /// choice asks the page to bring that section's heading to the top.
    @State private var section = PreferencesSection.appearance
    @State private var jumps = 0

    /// The sections this page stacks, in order. Recording is listed only where it can be set.
    var sections: [PreferencesSection] {
        showsRecording ? PreferencesSection.allCases : PreferencesSection.allCases.filter { $0 != .transcripts }
    }

    init(projectName: String, retention: String, retentionOptions: [String], showsSystemAppearance: Bool,
         presentation: AttentionPresentation, choosePresentation: @escaping (AttentionPresentation) -> Void,
         themes: [Theme] = ThemeID.allCases.map(Theme.named), chooseTheme: @escaping (ThemeID) -> Void = { _ in },
         presentations: [AttentionPresentation] = AttentionPresentation.allCases, showsRecording: Bool = true,
         openAppSettings: (() -> Void)? = nil) {
        self.presentations = presentations
        self.showsRecording = showsRecording
        self.openAppSettings = openAppSettings
        self.projectName = projectName
        self.retentionOptions = retentionOptions
        self.showsSystemAppearance = showsSystemAppearance
        self.presentation = presentation
        self.choosePresentation = choosePresentation
        self.themes = themes
        self.chooseTheme = chooseTheme
        _retention = State(initialValue: retention)
    }

    var body: some View {
        WorkspacePage {
            PageHeader(kicker: "WORKSPACE / SETTINGS", title: "Preferences",
                       subtitle: showsRecording
                           ? "Set how Commander looks, presents pending decisions and records project activity."
                           : "Set how Commander looks and how it presents pending decisions.") {
                if let openAppSettings {
                    Button("Launch settings…", action: openAppSettings).buttonStyle(ThemeButtonStyle())
                        .help("Open Agent Commander’s Settings window (⌘,)")
                }
            }
        } content: {
            ShellTabBar(tabs: sections.map { ShellTab(id: $0.rawValue, title: $0.title) }, selection: section.rawValue,
                        label: "Settings sections", identifierPrefix: "settings-section") { id in
                guard let chosen = PreferencesSection(rawValue: id) else { return }
                section = chosen
                jumps += 1
            }
            if showsSystemAppearance { systemAppearance }
            heading(.appearance, "Theme", note: "This Mac", symbol: "desktopcomputer")
            // As many cards across as fit at their least width: three on a wide page, two and one
            // at the default width, one column in a narrow window.
            LazyVGrid(columns: [GridItem(.adaptive(minimum: ThemeChoiceCard.leastWidth), spacing: 14, alignment: .top)],
                      alignment: .leading, spacing: 14) {
                ForEach(themes, id: \.id) { option in
                    ThemeChoiceCard(option: option, isSelected: option.id == theme.id) { chooseTheme(option.id) }
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Theme")
            Label("Agent transcripts look the same in every theme.", systemImage: "terminal")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            if ThemeChoice.isFixedByLaunchArgument {
                Label("This run was launched with a theme argument, so the theme stays as it is until the app is opened without it.",
                      systemImage: "lock")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.attention))
                    .accessibilityIdentifier("theme-fixed-note")
            }
            heading(.attention, "When a worker needs you", note: "Workspace preference", symbol: "desktopcomputer")
            HStack(alignment: .top, spacing: 14) {
                ForEach(presentations) { mode in
                    PresentationChoiceCard(mode: mode, isSelected: mode == presentation) { choosePresentation(mode) }
                }
            }
            if showsRecording { recordingSection }
        }
        .animation(theme.motion.animation(theme.motion.standard), value: theme.id)
    }

    @ViewBuilder private var recordingSection: some View {
            heading(.transcripts, "Recording & retention", note: "\(projectName) project", symbol: "folder")
            VStack(spacing: 0) {
                SettingRow(title: "Record terminal output",
                           detail: "Make timestamped worker output searchable for \(projectName).") {
                    HStack(spacing: 9) {
                        Text(recording ? "On" : "Off").themeType(theme.type.sub).foregroundStyle(.theme(\.surface.softInk))
                        Toggle("Record terminal output", isOn: $recording).labelsHidden().themeSwitch()
                    }
                }
                ThemeRule()
                SettingRow(title: "Keep recordings for",
                           detail: "Expired output and its search index entries are removed together.") {
                    MenuField(name: "Keep recordings for", options: retentionOptions, selection: $retention)
                        .frame(width: 132)
                        .disabled(!recording)
                }
            }
            .themePanel()
            Label("Transcripts are private to your local user. Recording captures terminal output and excludes raw input keystrokes.",
                  systemImage: "lock")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
    }

    @ViewBuilder private func heading(_ part: PreferencesSection, _ title: String, note: String, symbol: String) -> some View {
        let row = HStack(alignment: .bottom) {
            VStack(alignment: .leading, spacing: Space.m - 1) {
                ThemeHeading(text: part.title)
                Text(title).themeType(theme.pageType.sectionTitle).foregroundStyle(.theme(\.color.foreground))
                    .accessibilityAddTraits(.isHeader)
            }
            Spacer(minLength: Space.m)
            Label(note, systemImage: symbol).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
        }
        .padding(.top, 6)
        .accessibilityIdentifier("settings-heading-\(part.rawValue)")
        // Only the section just chosen asks to be shown, under a new name each time, so choosing
        // the same section again brings it back after the page was scrolled away.
        if part == section, jumps > 0 {
            row.shellRevealed("settings-\(part.rawValue)-\(jumps)", anchor: .top)
        } else {
            row
        }
    }

    private var systemAppearance: some View {
        HStack(spacing: Space.l) {
            IconTile(symbol: "desktopcomputer", size: 44)
            VStack(alignment: .leading, spacing: Space.xs) {
                Text("System appearance").themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                Text("Follows macOS display settings").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
            }
            Spacer(minLength: Space.m)
            systemState("Reduce Transparency", isOn: opaqueSurfaces)
            systemState("Increase Contrast", isOn: strongContrast)
        }
        .padding(.horizontal, theme.space.sectionInset).padding(.vertical, theme.space.bandTop - 4)
        .themePanel()
    }

    private func systemState(_ name: String, isOn: Bool) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(name).themeType(theme.pageType.meta).foregroundStyle(.theme(\.color.secondary))
            Label(isOn ? "On" : "Off", systemImage: isOn ? "checkmark" : "minus")
                .themeType(theme.type.state).foregroundStyle(.theme(\.color.foreground))
        }
        .padding(.horizontal, 18)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(name) is \(isOn ? "on" : "off")")
    }
}
