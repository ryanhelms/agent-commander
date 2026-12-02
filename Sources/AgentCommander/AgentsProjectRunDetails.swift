import AppKit
import SwiftUI

// ATOMIC LEVEL: Values, molecule and organism (an exact run on its project's page).
// The record uses the live run projection. It has no source request, terminal input, answer
// or run operation of its own. Open coordinator and Open worker use the project's existing actions.

enum ProjectRunFacts {
    static func link(to id: String) -> String? {
        guard CommanderLink.isID(id, prefix: "r-") else { return nil }
        return "\(CommanderLink.scheme)://run/\(id)"
    }

    @MainActor static func copy(_ address: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(address, forType: .string)
    }

    static func record(_ run: RunContent, remote: Bool) -> [NeedsYouFact] {
        var result = [
            NeedsYouFact(label: "Run ID", value: run.id, isData: true),
            NeedsYouFact(label: "Project", value: run.project),
            NeedsYouFact(label: "Directory", value: remote ? run.path : PathDisplay.abbreviated(run.path), isData: true),
        ]
        if let branch = run.branch { result.append(NeedsYouFact(label: "Branch", value: branch, isData: true)) }
        if let started = run.startedAt { result.append(NeedsYouFact(label: "Started", value: started)) }
        return result
    }

    static func agent(_ worker: WorkerPresentation) -> [NeedsYouFact] {
        var result = [
            NeedsYouFact(label: "Agent ID", value: worker.id, isData: true),
            NeedsYouFact(label: "Harness", value: worker.client.displayName),
            NeedsYouFact(label: "Host", value: worker.host),
            NeedsYouFact(label: "Input", value: ownership(worker.control)),
        ]
        if !worker.location.isEmpty {
            result.append(NeedsYouFact(label: worker.locationIsBranch ? "Branch" : "Worktree",
                                       value: worker.location, isData: true))
        }
        if let session = worker.session, !session.sessionID.isEmpty {
            result.append(NeedsYouFact(label: "Provider session", value: session.sessionID, isData: true))
        }
        if !worker.console.transcript.isEmpty {
            result.append(NeedsYouFact(label: "Source", value: "Structured transcript"))
        } else if !worker.output.isEmpty {
            result.append(NeedsYouFact(label: "Source", value: "Unformatted output"))
        }
        return result
    }

    static func ownership(_ control: InputControl) -> String {
        switch control {
        case .held: "You hold it"
        case .observing(let holder): holder.isEmpty ? "Held elsewhere" : "Held by \(holder)"
        }
    }
}

extension WindowFocus {
    var projectRunDetails: WindowFocusScope { scope(plugin: AgentsSystemPlugin.pluginID, kind: "project-run-details") }
}

/// Details is separate from the run or worker's existing wall navigation.
struct ProjectRunDetailsButton: View {
    let run: RunContent
    let isSelected: Bool
    /// Only the overview's button owns the shared focus leaf. The compact list is a separate view.
    var focus: (scope: WindowFocusScope, spoken: AccessibilityFocusState<String?>.Binding)? = nil
    let open: () -> Void

    var body: some View {
        let button = Button("Details", action: open)
            .buttonStyle(ThemeButtonStyle(compact: true))
            .accessibilityLabel("Details of \(run.title)")
            .accessibilityHint("Shows the run record, coordinator and workers")
            .accessibilityAddTraits(isSelected ? .isSelected : [])
            .accessibilityIdentifier("project-run-details-\(run.id)")
            .contextMenu {
                if let link = ProjectRunFacts.link(to: run.id) {
                    Button("Copy Link to Run") { ProjectRunFacts.copy(link) }
                }
            }
        if let focus {
            button
                .focusable(true, interactions: [.activate, .edit])
                .focused(focus.scope, equals: run.id)
                .accessibilityFocused(focus.spoken, equals: run.id)
                .onKeyPress(keys: [.space, .return]) { _ in
                    open()
                    return .handled
                }
        } else {
            button
        }
    }
}

struct ProjectRunInspector: View {
    @Environment(\.theme) private var theme
    let run: RunContent
    let remote: Bool
    let openRun: () -> Void
    let openWorker: (WorkerPresentation) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: theme.space.sectionGap) {
            VStack(alignment: .leading, spacing: Space.s) {
                ThemeStatus(text: run.status.label, tone: run.status.tone, symbol: run.status.symbol)
                Text(run.title)
                    .themeType(theme.pageType.pageTitle)
                    .foregroundStyle(.theme(\.color.foreground))
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("project-run-review-title")
            }
            if !run.task.isEmpty {
                section("Assignment") {
                    Text(run.task).themeType(theme.type.body)
                        .foregroundStyle(.theme(\.color.foreground))
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
            }
            section("Run record") { NeedsYouFactList(facts: ProjectRunFacts.record(run, remote: remote)) }
            section("Coordinator") {
                if let coordinator = run.coordinator {
                    NeedsYouFactList(facts: ProjectRunFacts.agent(coordinator))
                } else {
                    NeedsYouFactList(facts: [NeedsYouFact(label: "Harness", value: run.client.displayName)])
                }
                Button("Open coordinator", action: openRun)
                    .buttonStyle(ThemeButtonStyle(prominent: true))
                    .accessibilityIdentifier("project-run-review-open-wall")
            }
            section("Workers") {
                if run.wall.workers.isEmpty {
                    ShellNote(text: "The coordinator has delegated to no worker yet.")
                } else {
                    VStack(alignment: .leading, spacing: Space.m) {
                        ForEach(run.wall.workers) { worker in
                            ThemeBand {
                                VStack(alignment: .leading, spacing: Space.s) {
                                    HStack(spacing: Space.s) {
                                        ThemeHeading(text: worker.name).accessibilityAddTraits(.isHeader)
                                        Spacer(minLength: Space.s)
                                        ThemeStatus(text: worker.statusLabel, tone: worker.state.tone, symbol: worker.state.symbol)
                                    }
                                    NeedsYouFactList(facts: ProjectRunFacts.agent(worker))
                                    Button("Open worker") { openWorker(worker) }
                                        .buttonStyle(ThemeButtonStyle(compact: true))
                                        .accessibilityLabel("Open \(worker.name)")
                                }
                            }
                        }
                    }
                }
            }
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
