import SwiftUI

// ATOMIC LEVEL: Organisms for the teams composers hosted outside the tray (DESIGN.md, "Hosts").
//   MultiplayerWorkspaceHost   a new workspace for a group
//   MultiplayerClaimHost       a claim on part of a workspace
//   MultiplayerCardHost        one card: claim it, complete it with a result, release or reopen it
//   MultiplayerQueueHost       a branch for a workspace's merge queue
//   MultiplayerKnowledgeHost   a knowledge item, or a new version of one
//   MultiplayerHostRunHost     one enrolled command on a friend's host, and its result
//   MultiplayerPolicyHost      a relay's policy, its members and its devices, for its admin
// Each draws the tray's own teams composer in `MultiplayerHostFrame` and adds nothing to its
// styling. Each keeps its draft, what it read, its second press and its refusal in its own state,
// names its target in every call, and never reads or moves the tray's route. The card host is the
// one exception: a page may keep its waiting release (`releasing`) and close it with Escape
// itself (`closesWithEscape`), so the page's Back, close and Escape answer Keep first. The view that
// presents a host closes it from `onCancel`, and from `onFinish` when the result is done; a
// refusal stays on the host so the person can fix it. A view that is the host's home passes no
// `onCancel`, and the host then draws no Cancel or Close.

/// The line a teams host shows in place of its composer: its server is offline, or what it was
/// opened for is gone.
private struct MultiplayerTeamsHostLine: View {
    let text: String

    var body: some View {
        MultiplayerBand {
            Text(text).font(MultiplayerTheme.sub).foregroundStyle(.inkSecondary)
        }
    }
}

extension MultiplayerModel {
    /// A server's name for a sentence, and whether its session can be used now.
    fileprivate func teamsPlace(_ id: String) -> (name: String, isOnline: Bool) {
        (server(id)?.displayName ?? "This server", session(id)?.isOnline == true)
    }
}

private func teamsOffline(_ name: String) -> String { "\(name) is offline. Team work resumes when it’s back." }
private func teamsGone(_ what: String) -> String { "Commander can’t find this \(what) any more." }

// MARK: - New workspace

/// New workspace for a view outside the tray. A workspace that was created reports its ID.
struct MultiplayerWorkspaceHost: View {
    let model: MultiplayerModel
    let server: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    @State private var draft = MultiplayerWorkspaceDraft()
    @State private var refusal: String?

    var body: some View {
        let place = model.teamsPlace(server)
        let groups = model.share.teams.groups[server] ?? []
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal, note: model.working ?? draft.hint) {
            if place.isOnline {
                MultiplayerWorkspaceForm(draft: $draft, groups: groups)
            } else {
                MultiplayerTeamsHostLine(text: teamsOffline(place.name))
            }
        } actions: {
            if let onCancel {
                Button("Cancel", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button("Create workspace") { create() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(model.isBusy || !draft.canSend || !place.isOnline)
        }
        .task(id: server) {
            // With one group there is nothing to choose.
            if draft.group.isEmpty, groups.count == 1 { draft.group = groups[0].id }
        }
    }

    private func create() {
        refusal = nil
        let asked = draft
        Task {
            let result = await model.createWorkspace(asked, on: server)
            if result.isDone { draft = MultiplayerWorkspaceDraft() }
            refusal = result.reason
            onFinish(result)
        }
    }
}

// MARK: - Claim

/// Claim for a view outside the tray: an issue or a set of paths in a workspace, for one of the
/// person's agents. A claim that was made reports its ID. A claim the relay refused because
/// someone else holds an overlapping one reports who, through `onRefused`, before `onFinish`.
struct MultiplayerClaimHost: View {
    let model: MultiplayerModel
    let server: String
    let workspace: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    /// The holder and the blocking claim, so the caller can mark that row.
    var onRefused: ((MultiplayerClaimRefusal) -> Void)? = nil
    @State private var draft = MultiplayerClaimDraft()
    @State private var refusal: String?

    var body: some View {
        let place = model.teamsPlace(server)
        let teams = model.share.teams
        let found = teams.workspace(workspace, on: server)
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal,
                             note: model.working ?? "Refused if someone already holds an overlapping claim.") {
            if !place.isOnline {
                MultiplayerTeamsHostLine(text: teamsOffline(place.name))
            } else if let found {
                MultiplayerClaimForm(draft: $draft, workspace: found, handle: teams.handle(on: server))
            } else {
                MultiplayerTeamsHostLine(text: teamsGone("workspace"))
            }
        } actions: {
            if let onCancel {
                Button("Cancel", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button("Claim") { send() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .keyboardShortcut(canSend(place.isOnline, found) ? KeyboardShortcut.defaultAction : nil)
                .disabled(!canSend(place.isOnline, found))
        }
        .task(id: "\(server)/\(workspace)") {
            if draft.agent.isEmpty { draft.agent = teams.defaultAgent(on: server) }
        }
    }

    private func canSend(_ online: Bool, _ found: MultiplayerWorkspace?) -> Bool {
        !model.isBusy && draft.canSend && online && found != nil
    }

    private func send() {
        refusal = nil
        let asked = draft
        Task {
            let answer = await model.claimAnswer(asked, in: workspace, on: server)
            if answer.result.isDone { draft = MultiplayerClaimDraft(agent: asked.agent) }
            refusal = answer.result.reason
            answer.report(to: onFinish, refused: onRefused)
        }
    }
}

// MARK: - Card

/// One card for a view outside the tray. It reads the board itself when it appears and after each
/// change, and stays open. `onFinish` is called for each change, with the card's ID. A change the
/// relay refused because someone else holds the card reports who, through `onRefused`, first.
struct MultiplayerCardHost: View {
    let model: MultiplayerModel
    let server: String
    let workspace: String
    let card: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    /// The holder and the blocking claim, so the caller can mark that row.
    var onRefused: ((MultiplayerClaimRefusal) -> Void)? = nil
    /// Release waiting for its second press, kept by the page that draws this host, so the page's
    /// own Back, close and Escape answer Keep first. Nil keeps it here.
    var releasing: Binding<Bool>? = nil
    /// False when the page that draws this host closes it with Escape itself. Close is still drawn.
    var closesWithEscape = true
    @State private var cards = MultiplayerLoad<[MultiplayerCard]>.loading
    @State private var result = ""
    @State private var ownRelease = false
    @State private var refusal: String?

    private var found: MultiplayerCard? { cards.value?.first { $0.id == card } }

    private var confirmingRelease: Bool {
        get { releasing?.wrappedValue ?? ownRelease }
        nonmutating set { if let releasing { releasing.wrappedValue = newValue } else { ownRelease = newValue } }
    }

    var body: some View {
        let me = model.share.teams.handle(on: server)
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal, note: model.working) {
            if let found {
                MultiplayerCardPage(card: found, handle: me, result: $result,
                                    confirmingRelease: confirmingRelease, isBusy: model.isBusy,
                                    onCancelRelease: { confirmingRelease = false },
                                    onConfirmRelease: { move(found, to: .open) })
            } else if cards.value == nil {
                MultiplayerBand {
                    MultiplayerLoadNote(loading: "Reading the card…", failure: cards.failure,
                                        onRetry: { Task { await load(showingProgress: true) } })
                }
            } else {
                MultiplayerTeamsHostLine(text: teamsGone("card"))
            }
        } actions: {
            if let onCancel {
                // Close answers a waiting release first, as Keep does.
                Button("Close") { if confirmingRelease { confirmingRelease = false } else { onCancel() } }
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(closesWithEscape ? KeyboardShortcut.cancelAction : nil)
            }
            if let found {
                switch found.known {
                case .open:
                    Button("Claim card") { move(found, to: .claimed) }
                        .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                        .disabled(model.isBusy)
                case .claimed:
                    if found.isAssigned(to: me) {
                        Button("Release…") { confirmingRelease = true }
                            .buttonStyle(MultiplayerTrayButtonStyle())
                            .disabled(model.isBusy || confirmingRelease)
                        Button("Complete card") { move(found, to: .done) }
                            .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                            .keyboardShortcut(.return, modifiers: .command)
                            .disabled(model.isBusy)
                            .help("Complete (⌘Return)")
                    }
                case .done:
                    Button("Reopen") { move(found, to: .open) }
                        .buttonStyle(MultiplayerTrayButtonStyle())
                        .disabled(model.isBusy)
                }
            }
        }
        .task(id: "\(server)/\(workspace)/\(card)") {
            result = ""
            // A page that keeps the release puts it away itself when another card opens; drawn
            // again for Beside or Full, the card keeps it waiting.
            if releasing == nil { ownRelease = false }
            await load(showingProgress: true)
            result = found?.result ?? ""
        }
    }

    private func load(showingProgress: Bool) async {
        if showingProgress { cards = .loading }
        let next = await model.share.teams.loadCards(in: workspace, on: server)
        // A failed read after a change keeps the card already shown.
        if next.value != nil || cards.value == nil { cards = next }
    }

    private func move(_ card: MultiplayerCard, to state: MultiplayerCard.State) {
        refusal = nil
        confirmingRelease = false
        let text = result
        Task {
            let answer = state == .done
                ? await model.completeCardAnswer(card, in: workspace, on: server, result: text)
                : await model.updateCardAnswer(card, in: workspace, on: server, to: state, result: text)
            if answer.result.isDone { await load(showingProgress: false) }
            refusal = answer.result.reason
            answer.report(to: onFinish, refused: onRefused)
        }
    }
}

// MARK: - Queue a branch

/// Queue a branch for a view outside the tray. The checkout and the test command start from the
/// workspace's last queued branch. A branch that was queued reports its entry's ID.
struct MultiplayerQueueHost: View {
    let model: MultiplayerModel
    let server: String
    let workspace: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    @State private var draft = MultiplayerQueueDraft()
    @State private var refusal: String?

    var body: some View {
        let place = model.teamsPlace(server)
        let teams = model.share.teams
        let found = teams.workspace(workspace, on: server)
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal,
                             note: model.working ?? "Nothing merges until you run the queue.") {
            if !place.isOnline {
                MultiplayerTeamsHostLine(text: teamsOffline(place.name))
            } else if let found {
                MultiplayerQueueForm(draft: $draft, workspace: found, onChooseCheckout: {
                    if let checkout = MultiplayerFilePanel.chooseCheckout(for: found.name.multiplayerDisplay) {
                        draft.checkout = checkout
                    }
                })
            } else {
                MultiplayerTeamsHostLine(text: teamsGone("workspace"))
            }
        } actions: {
            if let onCancel {
                Button("Cancel", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button("Queue branch") { send() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(model.isBusy || !draft.canSend || !place.isOnline || found == nil)
        }
        .task(id: "\(server)/\(workspace)") {
            guard draft == MultiplayerQueueDraft(), let last = teams.queue(for: workspace).last else { return }
            draft = MultiplayerQueueDraft(checkout: last.checkout, testText: last.test.joined(separator: " "))
        }
    }

    private func send() {
        refusal = nil
        let asked = draft
        Task {
            let result = await model.addToQueue(asked, for: workspace, on: server)
            if result.isDone { draft = MultiplayerQueueDraft(checkout: asked.checkout, testText: asked.testText) }
            refusal = result.reason
            onFinish(result)
        }
    }
}

// MARK: - Share knowledge

/// Share knowledge for a view outside the tray: a new item, or a new version of `editing`. A
/// refusal for a secret stays on the form with what to do about it. An item that was shared
/// reports its ID.
struct MultiplayerKnowledgeHost: View {
    let model: MultiplayerModel
    let server: String
    /// The item a new version is for; nil for a new item.
    var editing: MultiplayerKnowledgeItem? = nil
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    @State private var draft = MultiplayerKnowledgeDraft()
    @State private var secretRefusal: String?
    @State private var refusal: String?
    /// The widest scope the server lets knowledge reach, read when the host appears. Nil until the
    /// relay says.
    @State private var widest: MultiplayerKnowledgeScope?

    /// The widest scope a server allows, as the object of "lets knowledge reach …".
    static func reach(_ scope: MultiplayerKnowledgeScope) -> String {
        switch scope {
        case .private: "only you"
        case .friend: "one friend"
        case .group: "a group"
        case .server: "everyone on it"
        }
    }

    /// A refused share with the server's limit named: "Couldn’t share notes. Forbidden. studio
    /// lets knowledge reach a group at most." The limit is added only when the scope asked for is
    /// wider than the server allows, which is when the relay answers 403, and only once.
    static func refusal(_ reason: String?, scope: MultiplayerKnowledgeScope, widest: MultiplayerKnowledgeScope?,
                        serverName: String) -> String? {
        guard let reason, let widest, scope.rank > widest.rank else { return reason }
        let limit = "\(serverName) lets knowledge reach \(reach(widest)) at most."
        return reason.contains(limit) ? reason : "\(reason) \(limit)"
    }

    var body: some View {
        let place = model.teamsPlace(server)
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal,
                             note: model.working ?? (draft.secretProblem == nil ? nil : "Remove the secret to share this.")) {
            if place.isOnline {
                MultiplayerKnowledgeForm(draft: $draft, friends: model.session(server)?.status?.friends ?? [],
                                         groups: model.share.teams.groups[server] ?? [], refusal: secretRefusal)
            } else {
                MultiplayerTeamsHostLine(text: teamsOffline(place.name))
            }
        } actions: {
            if let onCancel {
                Button("Cancel", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button(draft.editing.isEmpty ? "Share" : "Save new version") { send() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(model.isBusy || !draft.canSend || !place.isOnline)
        }
        .task(id: "\(server)/\(editing?.id ?? "")") {
            draft = MultiplayerKnowledgeDraft(editing: editing)
            secretRefusal = nil
            await readLimit()
        }
    }

    /// Reads how widely the server lets knowledge travel, for the host's own refusal.
    private func readLimit() async {
        widest = nil
        if case .loaded(let me) = await model.share.teams.loadMe(on: server) { widest = me.knowledgeWidestScope }
    }

    private func send() {
        refusal = nil
        secretRefusal = nil
        let asked = draft
        Task {
            let result = await model.shareKnowledge(asked, on: server)
            if result.isDone { draft = MultiplayerKnowledgeDraft() }
            if let reason = result.reason, MultiplayerSecretCheck.isRefusal(reason) { secretRefusal = MultiplayerSecretCheck.refusal }
            // A server that only says "Forbidden." has its limit named beside it.
            if widest == nil, result.reason != nil { await readLimit() }
            refusal = Self.refusal(result.reason, scope: asked.scope, widest: widest, serverName: model.teamsPlace(server).name)
            onFinish(result)
        }
    }
}

// MARK: - Run on a host

/// Run on a host for a view outside the tray: one enrolled command on a friend's host. The host
/// stays open to show the exit code and the end of the output. `onFinish` is called for each run
/// sent, with the run's request as its ID.
struct MultiplayerHostRunHost: View {
    let model: MultiplayerModel
    let server: String
    let resource: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    @State private var draft = MultiplayerHostRunDraft()
    @State private var reply: MultiplayerSentRequest?
    @State private var refusal: String?

    var body: some View {
        let place = model.teamsPlace(server)
        let entry = model.share.entry(resource, on: server)
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal,
                             note: model.working ?? "Runs on the owner’s Mac, under their grant and approval rules.") {
            if place.isOnline {
                MultiplayerHostRunPage(draft: $draft, entry: entry, reply: reply)
            } else {
                MultiplayerTeamsHostLine(text: teamsOffline(place.name))
            }
        } actions: {
            if let onCancel {
                Button(reply == nil ? "Cancel" : "Close", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button("Run command") { run() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(model.isBusy || !draft.canSend || !place.isOnline)
                .help("Run (⌘Return)")
        }
        .task(id: "\(server)/\(resource)") {
            // A host with one enrolled command has nothing to choose.
            let commands = entry?.capabilities?.commandNames ?? []
            draft = MultiplayerHostRunDraft(command: commands.count == 1 ? commands[0] : "")
            reply = nil
        }
    }

    private func run() {
        refusal = nil
        let asked = draft
        Task {
            let answer = await model.runOnHost(asked, resource: resource, on: server)
            if let value = answer.value { reply = value }
            refusal = answer.failure
            onFinish(answer.result(id: answer.value?.request ?? "", server: server))
        }
    }
}

// MARK: - Relay policy

/// Relay policy for a view outside the tray, for the relay's admin: its sharing limits, and
/// suspending a member or revoking a device, each after a second press. It reads the policy when
/// it appears and keeps it itself. A change that went through stays on the host. `onFinish` is
/// called for each change: the server's ID for a save, the member's handle or the device's ID
/// otherwise.
struct MultiplayerPolicyHost: View {
    let model: MultiplayerModel
    let server: String
    var scrolls = true
    var onCancel: (() -> Void)? = nil
    let onFinish: (MultiplayerActionResult) -> Void
    @State private var state = MultiplayerLoad<MultiplayerRelayPolicy>.loading
    @State private var draft = MultiplayerPolicyDraft()
    @State private var confirming: MultiplayerTeamsConfirmation?
    @State private var refusal: String?
    @State private var confirmation: String?

    private var hasChanges: Bool { state.value.flatMap { draft.changes(from: $0) }?.isEmpty == false }

    var body: some View {
        MultiplayerHostFrame(scrolls: scrolls, refusal: $refusal, confirmation: $confirmation,
                             note: model.working ?? (state.value == nil ? nil
                                    : hasChanges ? "Applies to everyone on this relay." : "Nothing changed yet.")) {
            MultiplayerPolicyPage(state: state, draft: $draft, confirming: confirming, isBusy: model.isBusy,
                                  onRetry: { Task { await load() } },
                                  onAskSuspend: { confirming = .suspend(draft.trimmedMember) },
                                  onRestore: { setSuspended(false) },
                                  onAskRevoke: { confirming = .revokeDevice(draft.trimmedDevice) },
                                  onCancel: { confirming = nil },
                                  onConfirm: {
                                      if case .suspend? = confirming { setSuspended(true) } else { revoke() }
                                  })
        } actions: {
            if let onCancel {
                Button("Cancel", action: onCancel)
                    .buttonStyle(MultiplayerTrayButtonStyle())
                    .keyboardShortcut(.cancelAction)
            }
            Button("Save policy") { save() }
                .buttonStyle(MultiplayerTrayButtonStyle(role: .primary))
                .disabled(model.isBusy || !hasChanges)
        }
        .task(id: server) { await load() }
    }

    private func load() async {
        state = .loading
        confirming = nil
        let next = await model.share.teams.loadPolicy(on: server)
        if let policy = next.value { draft = MultiplayerPolicyDraft(policy) }
        state = next
    }

    private func begin() {
        refusal = nil
        confirmation = nil
        confirming = nil
    }

    private func save() {
        guard let saved = state.value else { return }
        begin()
        let asked = draft
        Task {
            let answer = await model.savePolicy(asked, from: saved, on: server)
            let message = "Saved. The policy applies to everyone on this relay."
            if let next = answer.value {
                // The member and the device typed below the policy are not part of the save.
                let (member, device) = (draft.member, draft.device)
                state = .loaded(next)
                draft = MultiplayerPolicyDraft(next)
                (draft.member, draft.device) = (member, device)
                confirmation = message
            }
            refusal = answer.failure
            onFinish(answer.result(id: server, server: server, message: message))
        }
    }

    private func setSuspended(_ suspended: Bool) {
        let member = draft.trimmedMember
        begin()
        Task {
            let result = await model.setSuspended(suspended, member: member, on: server)
            if result.isDone { draft.member = "" }
            confirmation = result.message
            refusal = result.reason
            onFinish(result)
        }
    }

    private func revoke() {
        let device = draft.trimmedDevice
        begin()
        Task {
            let result = await model.revokeDevice(device, on: server)
            if result.isDone { draft.device = "" }
            confirmation = result.message
            refusal = result.reason
            onFinish(result)
        }
    }
}
