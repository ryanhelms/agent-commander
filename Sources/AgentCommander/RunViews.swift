import AppKit
import SwiftUI

// ATOMIC LEVEL: Page (new run).
// NewRunView is the single run-setup page. It fills the TaskSheet template:
//   header  Kicker + title
//   form    LabeledField + StaticField / TextField / TextEditor, CapabilityChip, ChoiceRow
//   aside   run preview card: KeyValueRow, HostAvailabilityRow, delegation note
//   footer  CapsuleButtonStyle actions
//
// Opened from a project, the form shows that project's recorded folder and sends the project's ID
// (NewRunProject). On a headless host's service the directory is typed, never picked on this Mac.
//
// What the form offers is decided by RunSetupCapabilities. The live app passes the local default,
// which is exactly what POST /v1/runs accepts: a directory, a task and an optional title, with one
// coordinator client on this Mac. Worker policy, model choice, remote hosts, disconnect behavior
// and the delegation card appear only when a capability set declares them. Today only the design
// fixture does, so those panels are never shown on a live page.

/// The recorded project a run is started in. The form then shows the project's folder and
/// offers no other: the folder is the project's, whatever run was open before.
struct NewRunProject: Equatable {
    /// The catalog ID. Nil for a project known only by the directory its runs name.
    let id: String?
    let name: String
    let path: String
}

struct NewRunDraft: Equatable {
    var title = ""
    var path = ""
    var task = ""
    /// The project the form was opened from. Nil lets the person choose a directory.
    var project: NewRunProject? = nil
}

/// The form's initial draft and capability overrides for one window. The mounted form
/// keeps its edits and in-flight launch state in SwiftUI.
@Observable @MainActor
final class AgentsNewRunSession: WindowSession {
    var draft = NewRunDraft()
    var capabilities = RunSetupCapabilities()
}

/// Assembles the form from the window's current service, actions, and navigation state.
@MainActor
struct AgentsNewRun {
    let state: AgentsNewRunSession
    let ui: CockpitPresentationState
    let content: WorkspacePresentation
    let actions: WorkspaceIntents
    let sessions: WindowSessions?

    var crumbs: [String] {
        let project = state.draft.project?.name ?? content.selected?.project
        return (project.map { [$0] } ?? []) + ["New run"]
    }

    /// The navigation row and shortcut share the online gate and the project's return place.
    func open(in project: ProjectEntry?) {
        guard content.connection == .online else { return }
        if project == nil { ui.shellPlace = LiveShell.wall }
        compose(in: project)
    }

    func compose(in project: ProjectEntry? = nil) {
        if let project {
            state.draft = NewRunDraft(project: NewRunProject(id: project.projectID, name: project.name, path: project.path))
        } else {
            // The last directory used is this Mac's. It is no default for a headless host's service.
            let recent = sessions?.hosts?.serviceName == nil ? UserDefaults.standard.string(forKey: "recentProject") : nil
            state.draft = NewRunDraft(path: content.selected?.path ?? recent ?? "")
        }
        ui.composingRun = true
    }

    /// An older service opens the run form on the directory chosen in Open folder.
    func openLegacyFolder(_ path: String) {
        ui.shellPlace = LiveShell.wall
        state.draft = NewRunDraft(path: path)
        ui.composingRun = true
    }

    var view: NewRunView {
        let harnesses = sessions?.harnesses
        var setup = state.capabilities
        if setup.harnesses == nil { setup.harnesses = harnesses?.runHarnesses }
        // On a headless host's service the run is on that host, and so is its directory.
        if let host = sessions?.hosts?.serviceName {
            setup.typedDirectoryHost = host
            setup.localHostName = host
        }
        return NewRunView(connection: content.connection, draft: state.draft, projectName: content.selected?.project,
                          capabilities: setup,
                          create: { path, task, title, key in
                              try await actions.createRun(path, task, title, key)
                              showStartedRun()
                          },
                          // Cancel returns to the wall or project where the form was opened.
                          cancel: { ui.composingRun = false },
                          signIn: harnesses.map { harnesses in { id in harnesses.actions.signIn(id) } },
                          createInProject: createInProject,
                          createWithHarness: actions.createRunWithHarness.map { create in
                              { run in
                                  try await create(run)
                                  showStartedRun()
                              }
                          })
    }

    private var createInProject: (@MainActor (String, String, String?, String) async throws -> Void)? {
        guard let create = actions.createRunInProject else { return nil }
        let start: @MainActor (String, String, String?, String) async throws -> Void = { projectID, task, title, key in
            try await create(projectID, task, title, key)
            showStartedRun()
        }
        return start
    }

    /// The service selected the started run. Show its wall with no pending worker zoom.
    private func showStartedRun() {
        ui.composingRun = false
        ui.shellPlace = LiveShell.wall
        ui.zoomedRemoteWorkerID = nil
        ui.zoomAfterSelection = nil
    }
}

struct RunSetupCapabilities {
    struct Host: Identifiable {
        let id: String
        let symbol: String
        let name: String
        let detail: String
    }

    struct DisconnectChoice: Identifiable {
        let id: String
        let title: String
        let detail: String
        let isSelected: Bool
    }

    struct PreviewRow: Identifiable {
        let key: String
        let value: String
        var monospaced = false
        var id: String { key }
    }

    /// A harness a run can be started with, as the Harnesses mode reports it.
    struct RunHarness: Identifiable, Equatable {
        let id: String
        let name: String
        /// Installed and signed in (or it needs no sign-in).
        let isReady: Bool
        /// The word beside it: "Signed in", "Not signed in".
        let state: String
        /// The service's own reason a run can't start with it, when it gives one.
        var reason: String? = nil
        /// The harness has a sign-in command the app can open, and isn't signed in.
        var canSignIn = true
        /// The ID of the plugin that contributes it. Nil for a harness Agent Commander knows itself.
        var plugin: String? = nil
    }

    /// The harness the coordinator runs in. POST /v1/runs starts Claude Code.
    static let coordinatorHarness = "claude"

    struct Delegation {
        let title: String
        let detail: String
    }

    var localHostName = "This Mac"
    var coordinatorModel: String? = nil
    var allowedClients: [String] = []
    var allowedModels: String? = nil
    var workerLimit: String? = nil
    var disconnectChoices: [DisconnectChoice] = []
    var remoteHosts: [Host] = []
    var previewRows: [PreviewRow]? = nil
    var delegation: Delegation? = nil
    var limitsNote: String? = nil
    var footerNote: String? = nil
    var showsTaskEditor = true
    /// The managed harnesses that are turned on. Nil where nothing reports them: the form then
    /// names the coordinator alone and holds no run back.
    var harnesses: [RunHarness]? = nil
    /// The headless host whose service is in use. The directory is then that host's own absolute
    /// path, typed: this Mac's folder picker would name a folder on the wrong machine.
    var typedDirectoryHost: String? = nil

    /// Why a run can't start with the coordinator's harness now. Nil when it can, or when nothing
    /// reports harnesses.
    var coordinatorBlock: String? {
        guard let harnesses else { return nil }
        guard let coordinator = harnesses.first(where: { $0.id == Self.coordinatorHarness }) else {
            return "Claude Code is turned off. Turn it on in Harnesses to start a run."
        }
        if coordinator.isReady { return nil }
        return coordinator.reason ?? "\(coordinator.name) is \(coordinator.state.lowercased()). Sign in to start a run."
    }

    /// The harnesses the person can start the run with: Claude Code, and each other harness that
    /// is ready. Every listed harness is managed, so it can coordinate a run: Codex, and a
    /// plugin's harness (which starts only from this form, never from a coordinator).
    var startChoices: [RunHarness] {
        (harnesses ?? []).filter { $0.id == Self.coordinatorHarness || $0.isReady }
    }

    /// Why a run can't start with the chosen harness now. Claude Code keeps `coordinatorBlock`.
    /// A harness that is gone or no longer ready says so. A plugin's harness names its plugin.
    func startBlock(harness id: String) -> String? {
        guard id != Self.coordinatorHarness else { return coordinatorBlock }
        guard let harness = harnesses?.first(where: { $0.id == id }) else {
            return "That harness is no longer available. Choose another harness."
        }
        return Self.unavailableReason(harness)
    }

    /// Why a harness can't coordinate a run now, in one sentence. Nil while it is ready. The
    /// service's own reason comes first; otherwise the state says where to fix it.
    static func unavailableReason(_ harness: RunHarness) -> String? {
        if harness.isReady { return nil }
        if let reason = harness.reason { return reason }
        let state = harness.state.lowercased()
        if harness.plugin != nil { return "\(harness.name) can’t start a run: \(state). Check its plugin in Plugins." }
        if harness.canSignIn { return "\(harness.name) can’t start a run: \(state). Sign in to use it." }
        return "\(harness.name) can’t start a run: \(state). Check it in Harnesses."
    }

    /// True when several coordinators, models or hosts can be chosen, so values show a chevron.
    var offersChoices: Bool { coordinatorModel != nil }
    var hasWorkerPolicy: Bool { !allowedClients.isEmpty || allowedModels != nil || workerLimit != nil }
}

struct NewRunView: View {
    private enum Field: Hashable { case title, task, directory }

    let connection: ServiceConnection.State
    let projectName: String?
    let capabilities: RunSetupCapabilities
    let create: @MainActor (_ path: String, _ task: String, _ title: String?, _ operationID: String) async throws -> Void
    /// Starts the run in a recorded project by its ID. Nil sends the project's directory instead.
    var createInProject: (@MainActor (_ projectID: String, _ task: String, _ title: String?,
                                      _ operationID: String) async throws -> Void)? = nil
    let cancel: () -> Void
    /// Opens a harness's own sign-in. Nil leaves the gate without a button.
    var signIn: ((String) -> Void)? = nil
    /// Starts the run with a harness other than Claude Code: Codex or a plugin's. Nil offers Claude
    /// Code alone: the others are then listed with their state and can't be chosen.
    var createWithHarness: (@MainActor (RunHarnessStart) async throws -> Void)? = nil
    /// The project the form was opened from. Its folder is fixed.
    private let project: NewRunProject?
    /// The harness the run starts with. Claude Code until the person chooses a plugin's harness.
    @State private var harnessID = RunSetupCapabilities.coordinatorHarness

    @State private var title: String
    @State private var path: String
    @State private var task: String
    @State private var key = UUID().uuidString
    @State private var busy = false
    @State private var message: String?
    @FocusState private var focus: Field?
    @Environment(\.theme) private var theme

    /// An open page region puts the setup and its preview on the same reading surface.
    private var hasOpenRegions: Bool { theme.page.regionEdge.opacity == 0 }

    init(connection: ServiceConnection.State, draft: NewRunDraft, projectName: String?,
         capabilities: RunSetupCapabilities = RunSetupCapabilities(),
         create: @escaping @MainActor (_ path: String, _ task: String, _ title: String?, _ operationID: String) async throws -> Void,
         cancel: @escaping () -> Void, signIn: ((String) -> Void)? = nil,
         createInProject: (@MainActor (_ projectID: String, _ task: String, _ title: String?,
                                       _ operationID: String) async throws -> Void)? = nil,
         createWithHarness: (@MainActor (RunHarnessStart) async throws -> Void)? = nil) {
        self.signIn = signIn
        self.createWithHarness = createWithHarness
        self.connection = connection
        self.projectName = draft.project?.name ?? projectName
        self.capabilities = capabilities
        self.create = create
        self.createInProject = createInProject
        self.cancel = cancel
        project = draft.project
        _title = State(initialValue: draft.title)
        // A project's own folder, never the directory of whichever run was open.
        _path = State(initialValue: draft.project?.path ?? draft.path)
        _task = State(initialValue: draft.task)
    }

    private var trimmedTitle: String { title.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var trimmedTask: String { task.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var isOnline: Bool { connection == .online }
    /// The directory as it is sent. On a headless host it is typed, so it is trimmed and must be
    /// absolute; nil until it is.
    private var runPath: String? {
        guard project == nil, capabilities.typedDirectoryHost != nil else { return path.isEmpty ? nil : path }
        return ProjectFolderPicker.typed(path)
    }
    private var canStart: Bool {
        runPath != nil && !trimmedTask.isEmpty && isOnline && !busy && startBlock == nil
    }

    /// The harnesses the person can choose between. Empty unless a harness other than Claude Code
    /// is ready (Codex or a plugin's) and the form can start one, so with Claude Code alone the
    /// form is the one it always was. With Claude Code turned off, a sole ready harness is still
    /// offered, so the person can leave the unavailable default.
    private var startChoices: [RunSetupCapabilities.RunHarness] {
        guard createWithHarness != nil else { return [] }
        let choices = capabilities.startChoices
        let offersOther = choices.contains { $0.id != RunSetupCapabilities.coordinatorHarness }
        // A chosen harness that stopped being ready leaves Claude Code to go back to.
        return offersOther || harnessID != RunSetupCapabilities.coordinatorHarness ? choices : []
    }
    /// The chosen harness, while it can still be chosen. A harness that left the list or
    /// stopped being ready stays chosen and holds the run back with its reason.
    private var chosenHarness: RunSetupCapabilities.RunHarness? {
        capabilities.harnesses?.first { $0.id == harnessID }
    }
    private var startBlock: String? { capabilities.startBlock(harness: harnessID) }
    private var coordinatorName: String {
        harnessID == RunSetupCapabilities.coordinatorHarness ? "Claude Code" : chosenHarness?.name ?? "Claude Code"
    }

    /// What a harness does in this run, for its gate row.
    private func role(of harness: RunSetupCapabilities.RunHarness) -> String {
        if let plugin = harness.plugin {
            return harness.id == harnessID ? "Coordinator · from the plugin \(plugin)" : "From the plugin \(plugin)"
        }
        if harness.id == RunSetupCapabilities.coordinatorHarness || harness.id == harnessID {
            return harnessID == harness.id ? "Coordinator" : "Not chosen"
        }
        // Codex coordinates the run when it is ready and the form can start it.
        if startChoices.contains(where: { $0.id == harness.id }) { return "Not chosen" }
        if !harness.isReady, createWithHarness != nil { return "Can’t coordinate now" }
        // A service that starts Claude Code runs alone: the harness works only as a worker.
        return "Workers"
    }

    /// A path as the form shows it. A headless host's path is shown as it is: this Mac's home
    /// folder says nothing about it.
    private func shown(_ path: String) -> String {
        capabilities.typedDirectoryHost == nil ? PathDisplay.abbreviated(path) : path
    }

    private var directoryLabel: String { project == nil ? "Project directory" : "Project folder" }

    private var previewTitle: String {
        if !trimmedTitle.isEmpty { return trimmedTitle }
        if let line = trimmedTask.split(whereSeparator: \.isNewline).first { return String(line) }
        return "Untitled run"
    }

    var body: some View {
        TaskSheet {
            header
        } form: {
            form
        } aside: {
            aside
        } footer: {
            footer
        }
        .onChange(of: title) { _, _ in key = UUID().uuidString }
        .onChange(of: task) { _, _ in key = UUID().uuidString }
        .onChange(of: path) { _, _ in key = UUID().uuidString }
        // Another coordinator is another run: a retry keeps its key only while nothing in the
        // draft, the harness included, has changed.
        .onChange(of: harnessID) { _, _ in key = UUID().uuidString }
        .onAppear { if capabilities.showsTaskEditor { focus = .task } }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Start a coordinator run")
    }

    // MARK: Header

    private var headerText: String {
        if capabilities.hasWorkerPolicy {
            return "Choose the coordinator, its workspace, and the limits for everyone it delegates to."
        }
        if let project { return "Describe the task for the coordinator. It runs in \(project.name)’s folder." }
        return "Choose the project directory and describe the task for the coordinator."
    }

    @ViewBuilder private var header: some View {
        if hasOpenRegions {
            PageHeader(crumbs: projectName.map { [$0, "Runs"] } ?? ["Runs"],
                       title: "Start a coordinator run", subtitle: headerText) {}
        } else {
            VStack(alignment: .leading, spacing: 8) {
                Kicker(text: projectName.map { "\($0) / Runs" } ?? "Runs")
                Text("Start a coordinator run").font(TypeRole.pageTitle).tracking(-1.1)
                    .foregroundStyle(Palette.foreground).accessibilityAddTraits(.isHeader)
                Text(headerText)
                    .font(TypeRole.body).foregroundStyle(.inkSecondary)
            }
        }
    }

    // MARK: Form

    private var form: some View {
        VStack(alignment: .leading, spacing: 16) {
            sectionTitle("Run setup")
            LabeledField(label: "Run name") {
                TextField("Optional. Defaults to the first line of the task.", text: $title)
                    .textFieldStyle(.plain).font(TypeRole.body)
                    .focused($focus, equals: .title)
                    .disabled(busy)
                    .fieldBox(focused: focus == .title)
                    .accessibilityLabel("Run name, optional")
            }
            if let model = capabilities.coordinatorModel {
                HStack(alignment: .top, spacing: 16) {
                    LabeledField(label: "Coordinator") {
                        StaticField(symbol: "terminal", value: "Claude Code", showsChevron: true)
                    }
                    LabeledField(label: "Coordinator model") {
                        StaticField(symbol: "slider.horizontal.3", value: model, showsChevron: true)
                    }
                }
                HStack(alignment: .top, spacing: 16) {
                    LabeledField(label: directoryLabel) { directoryField }
                    LabeledField(label: "Coordinator host") {
                        StaticField(symbol: "desktopcomputer", value: capabilities.localHostName, showsChevron: true)
                    }
                }
            } else if let harnesses = capabilities.harnesses {
                // What the Harnesses mode reports: a harness that isn't signed in is off, with the
                // way to sign in beside it. The rows follow the live list while the form is open.
                LabeledField(label: "Harnesses") {
                    VStack(spacing: 7) {
                        ForEach(harnesses) { harness in
                            let canChoose = startChoices.contains { $0.id == harness.id }
                            RunHarnessGateRow(harness: harness, role: role(of: harness),
                                              signIn: signIn.map { open in { open(harness.id) } },
                                              isChosen: !startChoices.isEmpty && (canChoose || harness.id == harnessID)
                                                  ? harness.id == harnessID : nil,
                                              choose: canChoose && !busy ? { harnessID = harness.id } : nil)
                        }
                        if harnesses.isEmpty {
                            StaticField(symbol: "exclamationmark.triangle", value: "No harness is turned on. Turn one on in Harnesses.")
                        }
                    }
                }
                HStack(alignment: .top, spacing: 16) {
                    LabeledField(label: directoryLabel) { directoryField }
                    LabeledField(label: "Coordinator host") {
                        StaticField(symbol: "desktopcomputer", value: capabilities.localHostName)
                    }
                }
            } else {
                HStack(alignment: .top, spacing: 16) {
                    LabeledField(label: "Coordinator") { StaticField(symbol: "terminal", value: "Claude Code") }
                    LabeledField(label: "Coordinator host") {
                        StaticField(symbol: "desktopcomputer", value: capabilities.localHostName)
                    }
                }
                LabeledField(label: directoryLabel) { directoryField }
            }
            if capabilities.hasWorkerPolicy {
                Hairline().padding(.vertical, 4)
                sectionTitle("Worker policy")
                if !capabilities.allowedClients.isEmpty {
                    LabeledField(label: "Allowed clients") {
                        HStack(spacing: 8) {
                            ForEach(capabilities.allowedClients, id: \.self) { CapabilityChip(text: $0) }
                        }
                    }
                }
                HStack(alignment: .top, spacing: 16) {
                    if let models = capabilities.allowedModels {
                        LabeledField(label: "Allowed models") {
                            StaticField(symbol: "slider.horizontal.3", value: models, showsChevron: true)
                        }
                    }
                    if let limit = capabilities.workerLimit {
                        LabeledField(label: "Worker limit") { StaticField(value: limit) }
                    }
                }
            }
            if !capabilities.disconnectChoices.isEmpty {
                Hairline().padding(.vertical, 4)
                sectionTitle("When a host disconnects")
                VStack(spacing: 7) {
                    ForEach(capabilities.disconnectChoices) { choice in
                        ChoiceRow(title: choice.title, detail: choice.detail, isSelected: choice.isSelected)
                    }
                }
            }
            if capabilities.showsTaskEditor {
                Hairline().padding(.vertical, 4)
                sectionTitle("Coordinator task")
                LabeledField(label: "What should the coordinator plan and delegate?") {
                    let shape = RoundedRectangle(cornerRadius: Radius.field, style: .continuous)
                    TextEditor(text: $task)
                        .scrollContentBackground(.hidden)
                        .font(.system(size: 13, design: .monospaced))
                        .foregroundStyle(Palette.foreground)
                        .padding(8)
                        .frame(height: 150)
                        .background(Palette.field, in: shape)
                        .overlay { shape.strokeBorder(focus == .task ? Palette.focus : Palette.fieldBorder, lineWidth: focus == .task ? 1.5 : 1) }
                        .focused($focus, equals: .task)
                        .disabled(busy)
                        .accessibilityLabel("Coordinator task")
                }
            }
        }
    }

    private func sectionTitle(_ text: String) -> some View {
        sectionText(text).accessibilityAddTraits(.isHeader)
    }

    @ViewBuilder private func sectionText(_ text: String) -> some View {
        if hasOpenRegions {
            Text(text).themeType(theme.pageType.sectionTitle).foregroundStyle(.theme(\.color.foreground))
        } else {
            Text(text).font(TypeRole.section).tracking(-0.4).foregroundStyle(Palette.foreground)
        }
    }

    @ViewBuilder private func previewLabel(_ label: String) -> some View {
        if theme.style.labelCase == .sentence {
            Text(label).themeType(theme.type.label).foregroundStyle(.theme(\.color.secondary))
        } else {
            Kicker(text: label)
        }
    }

    /// The run's directory, in one of three forms.
    ///   A project's folder   shown, not chosen: the form was opened from that project.
    ///   A headless host      typed, as that host's own absolute path. No local picker.
    ///   This Mac             chosen with the folder picker, as before.
    @ViewBuilder private var directoryField: some View {
        if let project {
            HStack(spacing: 10) {
                Image(systemName: "folder").font(.system(size: 13)).foregroundStyle(.inkSecondary)
                Text(shown(project.path))
                    .font(.system(size: 13, design: .monospaced)).foregroundStyle(Palette.foreground)
                    .lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled)
                    .help(project.path)
                Spacer(minLength: 8)
                Text(project.name).font(TypeRole.caption).foregroundStyle(.inkSecondary).lineLimit(1)
            }
            .fieldBox()
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Project folder")
            .accessibilityValue("\(project.path), the folder of \(project.name)")
        } else if let host = capabilities.typedDirectoryHost {
            HStack(spacing: 10) {
                Image(systemName: "folder").font(.system(size: 13)).foregroundStyle(.inkSecondary)
                TextField("Absolute path on \(host)", text: $path)
                    .textFieldStyle(.plain).font(.system(size: 13, design: .monospaced))
                    .autocorrectionDisabled()
                    .focused($focus, equals: .directory)
                    .disabled(busy)
                    .accessibilityLabel("Project directory on \(host)")
            }
            .fieldBox(focused: focus == .directory)
            .help("The directory’s absolute path on \(host). This Mac’s folders are not on that host.")
        } else {
            HStack(spacing: 10) {
                Image(systemName: "folder").font(.system(size: 13)).foregroundStyle(.inkSecondary)
                Text(path.isEmpty ? "Choose a directory" : PathDisplay.abbreviated(path))
                    .font(.system(size: 13, design: .monospaced))
                    .foregroundStyle(path.isEmpty ? Palette.secondary : Palette.foreground)
                    .lineLimit(1).truncationMode(.middle)
                    .help(path)
                Spacer(minLength: 8)
                Button("Choose…", action: pickDirectory).disabled(busy)
            }
            .fieldBox()
        }
    }

    // MARK: Aside

    private var previewRows: [RunSetupCapabilities.PreviewRow] {
        if let rows = capabilities.previewRows { return rows }
        return [
            .init(key: "Project", value: project?.name ?? (path.isEmpty ? "Not chosen" : URL(filePath: path).lastPathComponent)),
            .init(key: "Directory", value: path.isEmpty ? "Not chosen" : shown(path), monospaced: true),
            .init(key: "Coordinator", value: coordinatorName),
            .init(key: "Host", value: capabilities.localHostName)
        ]
    }

    private var aside: some View {
        previewRegion
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Run preview")
    }

    @ViewBuilder private var previewRegion: some View {
        if hasOpenRegions {
            preview.frame(maxWidth: .infinity, alignment: .leading)
        } else {
            preview
                .padding(.horizontal, 25).padding(.vertical, 28)
                .frame(maxWidth: .infinity, alignment: .leading)
                .panelSurface()
        }
    }

    private var preview: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 14) {
                Image(systemName: "arrow.triangle.branch")
                    .font(.system(size: 15)).foregroundStyle(.inkSecondary)
                    .frame(width: 37, height: 37)
                    .background(Palette.chrome, in: RoundedRectangle(cornerRadius: Radius.avatar))
                    .overlay { RoundedRectangle(cornerRadius: Radius.avatar).strokeBorder(.inkHairline) }
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 5) {
                    previewLabel("Run preview")
                    sectionText(previewTitle).lineLimit(2)
                }
            }
            // Section rhythm from the concept card: 33 pt row pitch, 59 pt host pitch, and wider
            // gaps around each divider.
            Hairline().padding(.top, 20).padding(.bottom, 22)
            VStack(spacing: 17) {
                ForEach(previewRows) { row in
                    KeyValueRow(key: row.key, value: row.value, monospaced: row.monospaced)
                }
            }
            Hairline().padding(.top, 26).padding(.bottom, 25)
            previewLabel("Host availability")
            VStack(spacing: 21) {
                localHostRow
                ForEach(capabilities.remoteHosts) { host in
                    HostAvailabilityRow(symbol: host.symbol, name: host.name, detail: host.detail,
                                        status: "Online", tone: .working)
                }
            }
            .padding(.top, 22)
            if let delegation = capabilities.delegation {
                let shape = RoundedRectangle(cornerRadius: Radius.field, style: .continuous)
                Hairline().padding(.top, 24).padding(.bottom, 25)
                previewLabel("Delegation")
                HStack(alignment: .top, spacing: 11) {
                    Image(systemName: "checkmark").font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(Palette.working).padding(.top, 2)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(delegation.title).font(.system(size: 14, weight: .semibold)).foregroundStyle(Palette.foreground)
                        Text(delegation.detail).font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 15).padding(.vertical, 16)
                .background(Palette.well, in: shape)
                .overlay { shape.strokeBorder(.inkHairline) }
                .padding(.top, 14)
                .accessibilityElement(children: .combine)
            }
            if let note = capabilities.limitsNote {
                Text(note).font(.system(size: 12.5)).lineSpacing(3).foregroundStyle(.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 22)
            }
        }
    }

    private var localHostRow: some View {
        var status = "Offline"
        var tone = Tone.failure
        var symbol = "exclamationmark.circle.fill"
        switch connection {
        case .online:
            status = "Online"; tone = .working; symbol = "checkmark.circle.fill"
        case .connecting:
            status = "Connecting"; tone = .attention; symbol = "clock"
        case .offline:
            break
        }
        return HostAvailabilityRow(symbol: "desktopcomputer", name: capabilities.localHostName,
                                   detail: "Local service · coordinator",
                                   status: status, tone: tone, statusSymbol: symbol)
    }

    // MARK: Footer

    private var footer: some View {
        HStack(spacing: 10) {
            if let message {
                Label(message, systemImage: "exclamationmark.circle")
                    .font(.system(size: 12.5)).foregroundStyle(Palette.failure).lineLimit(2).textSelection(.enabled)
            } else if !isOnline {
                Label("The local service is offline. Reconnect to start a run.", systemImage: "bolt.slash")
                    .font(.system(size: 12.5)).foregroundStyle(Palette.attention)
            } else if let block = startBlock {
                Label(block, systemImage: "person.crop.circle.badge.exclamationmark")
                    .font(.system(size: 12.5)).foregroundStyle(Palette.attention).lineLimit(2)
            } else if let note = capabilities.footerNote {
                Label(note, systemImage: "lock").font(.system(size: 12.5)).foregroundStyle(.inkSecondary)
            }
            Spacer(minLength: 12)
            Button("Cancel", action: cancel)
                .buttonStyle(CapsuleButtonStyle())
                .keyboardShortcut(.cancelAction)
                .disabled(busy)
            Button(action: start) {
                Label(busy ? "Starting…" : "Start run", systemImage: "play")
            }
            .buttonStyle(CapsuleButtonStyle(prominent: true))
            .keyboardShortcut(.return, modifiers: [.command])
            .disabled(!canStart)
            .help(canStart ? "Start run (⌘↩)" : startBlock ?? "Choose a directory and enter a task")
        }
    }

    // MARK: Intents

    private func start() {
        guard canStart, let runPath = runPath else { return }
        busy = true
        message = nil
        let runTask = task, runKey = key
        let runTitle = trimmedTitle.isEmpty ? nil : trimmedTitle
        // A recorded project is named by its ID, and the service uses the folder it recorded.
        let projectID = createInProject == nil ? nil : project?.id
        let remembersDirectory = project == nil && capabilities.typedDirectoryHost == nil
        let harness = harnessID
        Task {
            do {
                if harness != RunSetupCapabilities.coordinatorHarness {
                    // Codex or a plugin's harness. `canStart` holds the run back while it isn't ready.
                    guard let createWithHarness else { throw ServiceError.rejected("This service can’t start a run with that harness.") }
                    try await createWithHarness(RunHarnessStart(harness: harness, path: runPath, projectID: projectID, task: runTask,
                                                                title: runTitle, operationID: runKey))
                } else if let projectID, let createInProject {
                    try await createInProject(projectID, runTask, runTitle, runKey)
                } else {
                    try await create(runPath, runTask, runTitle, runKey)
                }
                // Remember real directories of this Mac only, so neither a sample path nor a
                // headless host's path becomes the next default.
                if remembersDirectory, FileManager.default.fileExists(atPath: runPath) {
                    UserDefaults.standard.set(runPath, forKey: "recentProject")
                }
            } catch is CancellationError {
                // The service in use changed while the run was starting. Nothing started and
                // nothing failed: the draft stays as written, with no message.
            } catch {
                message = error.localizedDescription
            }
            busy = false
        }
    }

    /// This Mac's folder picker. It is never offered for a headless host's service.
    private func pickDirectory() {
        guard capabilities.typedDirectoryHost == nil else { return }
        if let chosen = ProjectFolderPicker.pick(prompt: "Use project", startingAt: path) { path = chosen }
        if capabilities.showsTaskEditor { focus = .task }
    }
}

/// One harness in the run form: its name, what it does in the run, and whether a run can use it
/// now. A harness that isn't ready is dimmed, says why in the attention role, and offers its own
/// sign-in. It follows the live harness list, so it turns back on as soon as the sign-in lands.
/// Where the run can start with more than one harness, the row is one choice of them: a radio
/// mark leads it, and pressing the row chooses it. A plugin's harness says which plugin it is from.
/// Codex that isn't ready reads "Can’t coordinate now" with its reason, and is no choice until ready.
struct RunHarnessGateRow: View {
    let harness: RunSetupCapabilities.RunHarness
    let role: String
    var signIn: (() -> Void)? = nil
    /// Whether the run starts with this harness. Nil where the row is not a choice.
    var isChosen: Bool? = nil
    /// Chooses this harness for the run. Nil where it can't be chosen.
    var choose: (() -> Void)? = nil

    var body: some View {
        if let choose, isChosen == false {
            Button(action: choose) { row }
                .buttonStyle(.plain)
                .accessibilityLabel("\(harness.name), \(role.lowercased()), \(harness.reason ?? harness.state.lowercased())")
                .accessibilityHint("Starts the run with \(harness.name)")
                .accessibilityIdentifier("run-harness-choose-\(harness.id)")
        } else {
            row
                .accessibilityElement(children: .contain)
                .accessibilityLabel("\(harness.name), \(role.lowercased()), \(harness.reason ?? harness.state.lowercased())")
                .accessibilityAddTraits(isChosen == true ? .isSelected : [])
        }
    }

    private var row: some View {
        HStack(spacing: 10) {
            if let isChosen {
                Image(systemName: isChosen ? "largecircle.fill.circle" : "circle").font(.system(size: 13))
                    .foregroundStyle(isChosen ? Palette.focus : Palette.secondary)
                    .accessibilityHidden(true)
            }
            if harness.plugin != nil {
                // The plugin's harness wears its own accent, as it does on the wall.
                AgentAvatar(client: AgentClient(harness.id), size: 18)
            } else {
                Image(systemName: "terminal").font(.system(size: 13)).foregroundStyle(.inkSecondary)
            }
            Text(harness.name).font(TypeRole.body)
                .foregroundStyle(harness.isReady ? Palette.foreground : Palette.secondary).lineLimit(1)
            Text(role).font(TypeRole.caption).foregroundStyle(.inkSecondary).lineLimit(1).truncationMode(.middle)
                .layoutPriority(-1)
            Spacer(minLength: 8)
            Label(harness.isReady ? harness.state : harness.reason ?? harness.state,
                  systemImage: harness.isReady ? "checkmark.circle.fill" : "exclamationmark.circle")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(harness.isReady ? Palette.working : Palette.attention)
                .lineLimit(1)
            if !harness.isReady, harness.canSignIn, let signIn {
                Button("Sign in", action: signIn)
                    .accessibilityLabel("Sign in to \(harness.name)")
                    .accessibilityIdentifier("run-harness-sign-in-\(harness.id)")
            }
        }
        .fieldBox(focused: isChosen == true)
        .contentShape(Rectangle())
        .help(RunSetupCapabilities.unavailableReason(harness)
              ?? (harness.plugin.map { "\(harness.name) is contributed by the plugin \($0)." } ?? ""))
    }
}
