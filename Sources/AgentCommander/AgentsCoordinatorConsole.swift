import SwiftUI
import UniformTypeIdentifiers

// MARK: - CoordinatorConsole

/// The coordinator in the stationary left pane: who it is, its live terminal output and any
/// request waiting inside the run. The assignment the developer gave this run stays out of the
/// scrollback; the title bar's assignment button opens it in a sheet.
struct CoordinatorConsole: View {
    let coordinator: WorkerPresentation
    let assignment: String
    let startedAt: String?
    let awaiting: [RequestPresentation]
    var isKeyFocused = false
    /// Sends a message to the coordinator. Present only where the service supports it.
    var sendMessage: ((String) -> Void)? = nil
    /// Sends the owner's follow-up to a coordinator the owner controls, and reports whether the
    /// service accepted it. Present only while the feature model's gate is open; it then takes the
    /// composer in place of `sendMessage`, and a refused draft stays in the field.
    var sendFollowUp: ((String) async -> Bool)? = nil
    /// The coordinator's provider source, when it has one.
    var source: ConsoleSourceAccess? = nil
    /// The coordinator's provider session: status, discovery and reattach, the same panel a
    /// worker's action list opens. Offered from the title-bar menu, the control this console has.
    var providerSession: ProviderSessionAccess? = nil
    let openRequest: (RequestPresentation) -> Void

    private var prettySession: NativeSession? {
        PrettyACPScope.applies(session: coordinator.session) ? coordinator.session : nil
    }

    var body: some View {
        VStack(spacing: 0) {
            // Status lives in the terminal's status line, once.
            ConsoleTitleBar(title: coordinator.name, client: coordinator.client, host: coordinator.host,
                            platform: coordinator.platform, location: coordinator.location,
                            locationIsBranch: coordinator.locationIsBranch, density: .console) {
                // The assignment is not in the scrollback; this opens it.
                if CoordinatorAssignmentButton.isOffered(for: assignment) {
                    CoordinatorAssignmentButton(assignment: assignment, startedAt: startedAt)
                }
                ConsoleTitlebarMenu(consoleName: coordinator.name, client: coordinator.client, source: source,
                                    providerSession: providerSession)
            }
            if let session = prettySession {
                prettyScrollback(session: session)
            } else {
                // One scrollback: the transcript, then any waiting request directly after it. A long
                // transcript scrolls in place while the notices stay visible beneath it.
                VStack(alignment: .leading, spacing: 0) {
                    ConsoleHost(worker: coordinator, density: .regular, horizontalInset: 0,
                                live: PrettyLive(state: coordinator.state, workerName: coordinator.name,
                                                 turnIsRunning: coordinator.turnIsRunning),
                                reportsAsCoordinator: true)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .layoutPriority(1)
                    if let error = coordinator.error, !error.isEmpty {
                        ConsoleNotice(text: error, state: coordinator.state)
                            .padding(.top, 8)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    ForEach(awaiting) { request in
                        AttentionNotice(request: request, detail: detail(for: request)) { openRequest(request) }
                            .padding(.top, 8)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.top, 12).padding(.horizontal, 17).padding(.bottom, 10)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(Term.background)
            }
            TerminalStatusLine(state: coordinator.state, size: 11.5, inset: 17,
                               reconnectingHost: coordinator.hostIsReconnecting ? coordinator.host : nil) {
                if let telemetry = coordinator.console.telemetry {
                    ProviderUsageStatus(telemetry: telemetry, size: 10.5)
                }
                if isKeyFocused {
                    InputOwnership(workerName: coordinator.name, control: coordinator.control, isKeyFocused: true)
                }
            }
            if let sendFollowUp {
                // The same quiet footer line: only what the send reports differs.
                TerminalComposer(workerName: coordinator.name, prompt: "Message coordinator",
                                 outlined: false, send: sendFollowUp)
            } else if let sendMessage {
                TerminalComposer(workerName: coordinator.name, prompt: "Message coordinator",
                                 outlined: false, send: { text in
                                     sendMessage(text)
                                     return true
                                 })
            }
        }
        .clientConsoleSurface(coordinator.client, attention: coordinator.request != nil)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Coordinator \(coordinator.name), \(coordinator.state.label)"
                            + (coordinator.hostIsReconnecting ? ", host reconnecting" : ""))
    }

    /// Pretty on an ACP-bound coordinator: the structured console at the
    /// console's own inset, then the error and the waiting-request notices. Each notice opens its
    /// request where it is answered; the coordinator holds no reply form. The first waiting
    /// request that names its tool call is drawn read-only in the console in place of its notice:
    /// the call, the offered choices as text, and Open request for that exact request.
    private func prettyScrollback(session: NativeSession) -> some View {
        let linked = awaiting.first { $0.toolCall != nil }
        let notices = awaiting.filter { $0.id != linked?.id }
        return VStack(alignment: .leading, spacing: 0) {
            // Stories open each waiting request through the same route as its notice below.
            PrettyACPConsole(worker: coordinator, session: session, linkedRequest: linked,
                             openLinkedRequest: linked.map { exact in { openRequest(exact) } },
                             density: .regular, inset: 17,
                             stories: .opens(awaiting) { request in openRequest(request) })
            VStack(alignment: .leading, spacing: 8) {
                if let error = coordinator.error, !error.isEmpty {
                    ConsoleNotice(text: error, state: coordinator.state)
                        .fixedSize(horizontal: false, vertical: true)
                }
                ForEach(notices) { request in
                    AttentionNotice(request: request, detail: detail(for: request)) { openRequest(request) }
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(.horizontal, 17)
            .padding(.vertical, (coordinator.error?.isEmpty == false || !notices.isEmpty) ? 8 : 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Term.background)
    }

    private func detail(for request: RequestPresentation) -> String {
        request.workerIsCoordinator ? "Request \(request.shortID)" : "\(request.inputHolder) → \(request.workerName)"
    }
}

// MARK: - Composer

/// Compose line addressed to one named agent: a follow-up message to a worker the developer
/// controls, or a message to the coordinator. It sends a message; it is not keystrokes into a
/// terminal. It exists only where the matching action is available and emits the text for that
/// one target, exactly as written: several lines are kept and nothing is trimmed. While a send is
/// in flight the line is locked, so the same text cannot go twice, and the draft is cleared only
/// once the send is accepted.
struct TerminalComposer: View {
    let workerName: String
    /// Field prompt. Defaults to a follow-up for the worker.
    var prompt: String? = nil
    /// The follow-up line is outlined to mark that the developer controls the worker; the
    /// coordinator line is a quiet footer.
    var outlined = true
    /// Returns true when the message was accepted.
    let send: (String) async -> Bool
    /// File context for the follow-up: a link to a file in the worker's checkout or a snapshot of
    /// a file. Nil where the session accepts neither, and the line is as before. A draft without
    /// files always goes through `send`.
    var context: FollowUpContextAccess? = nil
    @State private var text = ""
    @State private var isSending = false
    /// Files attached to this draft, in the order they are sent.
    @State private var files: [FollowUpContextItem] = []
    /// The file chooser is open.
    @State private var isChoosing = false
    /// The kind of file the chooser is for. Kept until the chooser reports.
    @State private var chosenKind: FollowUpContextKind?
    /// Why the last chosen file could not be attached.
    @State private var fileError: String?
    @FocusState private var isFocused: Bool

    var body: some View {
        let isEmpty = text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && files.isEmpty
        let title = prompt ?? "Follow up with \(workerName)"
        VStack(alignment: .leading, spacing: 5) {
            if context != nil, !files.isEmpty || fileError != nil {
                attachments
            }
            HStack(alignment: .firstTextBaseline, spacing: 7) {
                Text("❯").font(Term.font(12, weight: .semibold))
                    .foregroundStyle(isSending ? AnyShapeStyle(.inkTermDim) : AnyShapeStyle(Term.cyan))
                    .accessibilityHidden(true)
                TextField(title, text: $text, prompt: Text(title.lowercased()), axis: .vertical)
                    .textFieldStyle(.plain).font(Term.font(12))
                    .foregroundStyle(Term.bright)
                    .lineLimit(1...5)
                    .focused($isFocused)
                    .disabled(isSending)
                    .onSubmit(submit)
                    .accessibilityLabel(prompt ?? "Follow-up message for \(workerName)")
                if let context {
                    FollowUpContextMenu(linkUnavailable: context.linkUnavailable,
                                        snapshotUnavailable: context.snapshotUnavailable,
                                        isEnabled: !isSending) { kind in
                        fileError = nil
                        chosenKind = kind
                        isChoosing = true
                    }
                    .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 4 }
                }
                if isSending {
                    Text("sending…").font(Term.font(11.5)).foregroundStyle(Term.cyan)
                        .accessibilityLabel("Sending to \(workerName)")
                } else {
                    Button(isFocused ? "send ↩" : "send", action: submit)
                        .buttonStyle(TermButtonStyle(ink: Term.cyan))
                        .disabled(isEmpty)
                        .help("Send to \(workerName) (↩; ⌥↩ for a new line)")
                        .accessibilityLabel("Send to \(workerName)")
                }
            }
        }
        .padding(.horizontal, 13).padding(.vertical, 7)
        .frame(minHeight: outlined ? 34 : 32)
        .background(Term.background)
        .overlay(alignment: .top) { Rectangle().fill(Term.rule).frame(height: 1) }
        .overlay {
            if outlined || isFocused {
                Rectangle().strokeBorder(isFocused ? Term.cyan : Term.promptEdge, lineWidth: 1)
            }
        }
        .fileImporter(isPresented: $isChoosing, allowedContentTypes: [.item],
                      allowsMultipleSelection: false) { result in
            attach(result)
        }
    }

    /// The selected files above the field, each removable, and why the last choice failed.
    private var attachments: some View {
        VStack(alignment: .leading, spacing: 4) {
            if !files.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(files) { file in
                            FollowUpContextChip(item: file, isEnabled: !isSending) {
                                files.removeAll { $0.id == file.id }
                            }
                        }
                    }
                }
                .padding(.leading, 19)
            }
            if let fileError {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(verbatim: "! " + fileError).foregroundStyle(Term.amber)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                    Spacer(minLength: 4)
                    Button("dismiss") { self.fileError = nil }
                        .buttonStyle(TermButtonStyle(ink: Term.text, size: 10))
                }
                .font(Term.font(10.75))
                .padding(.leading, 19)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("File not attached: \(fileError)")
            }
        }
    }

    private func attach(_ result: Result<[URL], Error>) {
        // The chooser clears its presentation before it reports, so the kind is kept apart.
        guard let kind = chosenKind, let context else { return }
        chosenKind = nil
        switch result {
        case .success(let urls):
            guard let url = urls.first else { return }
            switch context.prepare(url, kind) {
            case .success(let item):
                files.append(item)
                fileError = nil
            case .failure(let error):
                fileError = error.localizedDescription
            }
        case .failure(let error):
            fileError = error.localizedDescription
        }
        isFocused = true
    }

    private func submit() {
        // Emptiness is judged without whitespace, but the text that goes out is the literal draft.
        let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard !isSending, hasText || !files.isEmpty else { return }
        let message = text
        let attached = files
        isSending = true
        Task {
            // A draft without files keeps the original text request.
            let accepted: Bool
            if let context, !attached.isEmpty {
                accepted = await context.send(message, attached)
            } else {
                accepted = await send(message)
            }
            isSending = false
            // Cleared only on acceptance, and only if the developer has not edited it meanwhile.
            if accepted, text == message, files == attached {
                text = ""
                files = []
                fileError = nil
            }
        }
    }
}
