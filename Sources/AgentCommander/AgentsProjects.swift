import SwiftUI

extension AgentsSystemPlugin {
    /// The overview uses the same project catalog and run snapshot as the window's navigation.
    @MainActor static func projectOverview(_ project: ProjectEntry, content: WorkspacePresentation,
                                          serviceHost: String?, openRun: @escaping (String, String?) -> Void,
                                          startCoordinator: @escaping (ProjectEntry) -> Void) -> some View {
        let runs = content.runs(in: project)
        // Only a path on this Mac can use this Mac's home directory.
        let path = serviceHost == nil ? PathDisplay.abbreviated(project.path) : project.path
        return ProjectPage(name: project.name, path: path, runs: runs.active, history: runs.earlier,
                           openRun: { openRun($0.id, nil) },
                           openWorker: { openRun($0.id, $1.id) },
                           startCoordinator: { startCoordinator(project) },
                           canStart: content.connection == .online)
            .id(project.key)
    }
}

/// The window hosts this prompt across page changes. The same command opens the local picker
/// or asks for an absolute path on the selected headless host.
@MainActor
struct AgentsProjectFolder: ViewModifier {
    @Bindable var ui: CockpitPresentationState
    let serviceHost: String?
    let isOnline: Bool
    let isOpeningProject: Bool
    let openProject: (@MainActor (String) async -> ProjectOpenOutcome)?
    let openLegacyRun: (String) -> Void

    var command: CockpitCommandAction {
        CockpitCommandAction(isEnabled: { isOnline && openProject != nil && !isOpeningProject },
                             perform: { chooseFolder() })
    }

    private func chooseFolder() {
        if let serviceHost {
            ui.folderPathHost = serviceHost
            ui.folderPathProblem = nil
            ui.promptingFolderPath = true
            return
        }
        if let path = ProjectFolderPicker.pick() { register(folder: path) }
    }

    func body(content: Content) -> some View {
        content.alert("Open a folder on \(ui.folderPathHost)", isPresented: $ui.promptingFolderPath) {
            TextField("/absolute/path/on/\(ui.folderPathHost)", text: $ui.folderPathDraft)
                .autocorrectionDisabled()
            Button("Open Folder") { openTypedFolder() }
            Button("Cancel", role: .cancel) { ui.folderPathProblem = nil }
        } message: {
            Text(ui.folderPathProblem
                 ?? "Type the folder’s absolute path on \(ui.folderPathHost). This Mac’s folders are not on that host.")
        }
    }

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

    private func register(folder path: String) {
        guard let openProject else { return }
        Task {
            switch await openProject(path) {
            case .opened(let project):
                ui.showProject(project.id)
            case .noCatalog:
                openLegacyRun(path)
            case .refused:
                break
            }
        }
    }
}
