import Foundation
import Observation

// Plugin hooks, and the operations they blocked (plugin platform, items 6.6 and 6.7).
//
// A plugin's veto hook is asked before a run starts, a plugin tool is called, a workspace hand-off
// is sent or a commit is made. When it says no, or gives no usable answer, the service blocks the
// operation and records a block: which plugin's hook blocked what, and why. The person sees a
// block in Needs you, in the plugin's inspector and, for a tool call, in the transcript.
//
//   Values         PluginHook            one consented hook: its plugin, operation, mode, and whether it is disabled
//                  PluginHookBlock       one blocked operation, as the service lists it
//                  PluginHookOperation   an operation in the person's words
//                  PluginToolRefusal     a tool call that did not run, as its result states it
//   Reading        PluginHookSnapshot    reads GET /v1/hooks, GET /v1/hooks/blocks and the workspace feed's section
//   Feature model  PluginHookFeed        the hooks and blocks, and every call to /v1/hooks
//   For the pages  PluginHooksContext    the feed's state as values, its intents, and its Needs you rows
//
// The rules:
//   1. A block is shown as the service states it. The hook's reason is the plugin's own text and
//      is drawn as text only.
//   2. Only a block the service marks with an action offers that action: Allow once and Disable
//      hook for a hook that gave no usable answer. A hook's own decision offers neither here; the
//      hook is disabled from its plugin's inspector.
//   3. Nothing is assumed about an action in flight: the row changes when the service answers.
//   4. The blocks arrive in the workspace feed's `commander.hooks` section, so no stream of their
//      own is held. The list is also read when the plugin list is read.

// MARK: - Values

/// One hook of an installed plugin that the person consented to.
struct PluginHook: Identifiable, Equatable, Sendable {
    enum Mode: String, Equatable, Sendable {
        /// Told after the operation ends. It cannot stop it.
        case observe
        /// Asked before the operation, and may block it.
        case veto
    }

    let id: String
    var plugin: String
    var pluginVersion = ""
    /// The service's operation name: run.start, tool.call, handoff or commit.
    var operation: String
    /// Nil for a mode this build doesn't know. It is then shown as neither.
    var mode: Mode?
    var description = ""
    /// The person turned it off. It is not asked and not told.
    var isDisabled = false

    /// "Asked before a run starts" or "Told after each commit".
    var summary: String {
        let words = PluginHookOperation(operation)
        switch mode {
        case .veto?: return "Asked before \(words.before)"
        case .observe?: return "Told after \(words.after)"
        case nil: return "Hooked to \(words.name)"
        }
    }

    /// What the switch does next, for its tooltip.
    var switchHint: String {
        if isDisabled { return "Enable this hook. \(summary) again." }
        return mode == .veto ? "Disable this hook. It is no longer asked, so it can block nothing."
                             : "Disable this hook. The plugin is no longer told."
    }
}

/// An operation in the person's words.
struct PluginHookOperation: Equatable, Sendable {
    let raw: String

    init(_ raw: String) { self.raw = raw }

    /// After "Asked before".
    var before: String {
        switch raw {
        case "run.start": "a run starts"
        case "tool.call": "a plugin tool is called"
        case "handoff": "a workspace hand-off is sent"
        case "commit": "a commit is made"
        default: "“\(PluginReleaseText.line(raw, limit: 60))”"
        }
    }

    /// After "Told after".
    var after: String {
        switch raw {
        case "run.start": "each run starts"
        case "tool.call": "each plugin tool call"
        case "handoff": "each workspace hand-off"
        case "commit": "each commit"
        default: "each “\(PluginReleaseText.line(raw, limit: 60))”"
        }
    }

    /// The operation as a noun: "a run".
    var name: String {
        switch raw {
        case "run.start": "a run"
        case "tool.call": "a tool call"
        case "handoff": "a workspace hand-off"
        case "commit": "a commit"
        default: "“\(PluginReleaseText.line(raw, limit: 60))”"
        }
    }

    /// What was blocked, after "blocked": "a run from starting", "a call to acme.jira.create_issue".
    func blocked(tool: String) -> String {
        switch raw {
        case "run.start": "a run from starting"
        case "tool.call": tool.isEmpty ? "a tool call" : "a call to \(PluginReleaseText.line(tool, limit: 80))"
        case "handoff": "a workspace hand-off"
        case "commit": "a commit"
        default: "“\(PluginReleaseText.line(raw, limit: 60))”"
        }
    }

    /// The label of the fact that names it: "Run start".
    var title: String {
        switch raw {
        case "run.start": "Starting a run"
        case "tool.call": "A plugin tool call"
        case "handoff": "A workspace hand-off"
        case "commit": "A commit"
        default: PluginReleaseText.line(raw, limit: 60)
        }
    }
}

/// One operation a hook blocked.
struct PluginHookBlock: Identifiable, Equatable, Sendable {
    /// Why a hook gave no usable answer. The service blocks the operation then too.
    enum Failure: String, Equatable, Sendable {
        case timeout, unavailable, invalid

        /// After "its hook": "did not answer in time".
        var words: String {
            switch self {
            case .timeout: "did not answer in time"
            case .unavailable: "could not be asked"
            case .invalid: "gave an answer Agent Commander could not read"
            }
        }
    }

    /// What the service lets the person do about a block.
    enum Action: String, Equatable, Sendable {
        case allowOnce = "allow_once"
        case disableHook = "disable_hook"
    }

    let id: String
    var at: Date? = nil
    var operation: String
    var plugin: String
    var pluginVersion = ""
    var hook: String
    /// The hook's own words, or the service's when the hook gave no usable answer.
    var reason: String
    /// Nil when the hook itself answered block.
    var failure: Failure? = nil
    /// A failure this build doesn't know, as the service named it. Empty otherwise.
    var failureWord = ""
    var runID = ""
    var workerID = ""
    var tool = ""
    var actions: [Action] = []
    /// The person chose Allow once: the next identical operation passes this hook one time.
    var allowedOnce = false

    /// The hook gave no usable answer, so the service blocked the operation itself.
    var isFailure: Bool { failure != nil || !failureWord.isEmpty }
    var canAllowOnce: Bool { actions.contains(.allowOnce) && !allowedOnce }
    var canDisableHook: Bool { actions.contains(.disableHook) }

    /// "Jira guard blocked a call to acme.jira.create_issue", or for a hook that gave no answer,
    /// "A call to acme.jira.create_issue was blocked: the hook of Jira guard did not answer in time".
    func headline(pluginName: String) -> String {
        let what = PluginHookOperation(operation).blocked(tool: tool)
        guard isFailure else { return "\(pluginName) blocked \(what)" }
        let failed = failure?.words ?? "gave no usable answer"
        return "\(what.prefix(1).uppercased() + what.dropFirst()) was blocked: the hook of \(pluginName) \(failed)"
    }

    /// The reason as one line, for a row.
    var reasonLine: String {
        let line = PluginReleaseText.line(reason, limit: 240)
        return line.isEmpty ? "The hook gave no reason." : line.prefix(1).uppercased() + line.dropFirst()
    }

    /// The reason in full, with its line breaks, safe to draw.
    var reasonText: String {
        let lines = reason.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline)
            .map { PluginReleaseText.line(String($0), limit: 2_000) }
        let text = lines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? "The hook gave no reason." : text.prefix(1).uppercased() + text.dropFirst()
    }

    /// What the block means for the person, in one sentence.
    var meaning: String {
        isFailure
            ? "The hook has to allow this before it can go ahead. It gave no usable answer, so Agent Commander blocked it. Nothing ran."
            : "The plugin’s hook said no, so this did not go ahead. Nothing ran."
    }
}

/// A scoped tool call that did not run, as its result states it:
/// `{"refused": {"by", "reason", "request", "plugin", "hook", "block", "failure"}}`.
struct PluginToolRefusal: Equatable, Sendable {
    /// Who or what refused: person, expired, cancelled, hook or commander.
    var by: String
    var reason: String
    var request = ""
    var plugin = ""
    var hook = ""
    var block = ""
    var failure = ""

    /// Reads a result's text. Nil unless the result is exactly a refusal: one `refused` object
    /// that names who refused.
    init?(resultText: String?) {
        let payload = ResultPayload.read(resultText)
        guard let value = payload.value, let members = value.members, members.count == 1,
              let refused = value["refused"], refused.members != nil,
              let by = refused["by"]?.string, !by.isEmpty else { return nil }
        self.by = by
        reason = refused["reason"]?.string ?? ""
        request = refused["request"]?.string ?? ""
        plugin = refused["plugin"]?.string ?? ""
        hook = refused["hook"]?.string ?? ""
        block = refused["block"]?.string ?? ""
        failure = refused["failure"]?.string ?? ""
    }

    /// The service's own sentence, as one safe line.
    var stated: String {
        let line = PluginReleaseText.line(reason, limit: 600)
        return line.isEmpty ? "The call did not run." : line
    }

    /// The transcript's short words for why the call did not run.
    var words: String {
        let who = plugin.isEmpty ? "A plugin" : "The plugin \(PluginReleaseText.line(plugin, limit: 64))"
        let whose = plugin.isEmpty ? "A plugin’s hook" : "The hook of the plugin \(PluginReleaseText.line(plugin, limit: 64))"
        switch by {
        case "hook":
            if let failure = PluginHookBlock.Failure(rawValue: failure) {
                return "\(whose) \(failure.words), so Agent Commander blocked this call."
            }
            return failure.isEmpty ? "\(who) blocked this call: \(stated)" : "\(whose) gave no usable answer, so Agent Commander blocked this call."
        case "person": return "You refused this call in Needs you."
        case "expired": return "Nobody answered in Needs you in time, so the call did not run."
        case "cancelled": return "The approval request ended before it was answered, so the call did not run."
        default: return stated
        }
    }

    /// What "Blocked" means here, beside the outcome.
    var meaning: String {
        switch by {
        case "hook": "a plugin’s hook blocked the call; the tool never ran"
        case "person": "you refused the call; the tool never ran"
        case "expired", "cancelled": "the call was not approved; the tool never ran"
        default: "Agent Commander did not run the tool"
        }
    }

    /// The refusal as the Pretty transcript's failure: blocked, with the short words as its
    /// reason and the service's sentence as the exact text.
    var activityFailure: ActivityFailure {
        ActivityFailure(outcome: .blocked, reason: words, exact: stated, meaningOverride: meaning)
    }
}

// MARK: - Reading

enum PluginHookSnapshot {
    private struct HookList: Decodable { let hooks: [HookWire]? }
    private struct BlockList: Decodable { let blocks: [BlockWire]? }

    private struct HookWire: Decodable {
        let id: String?
        let plugin: String?
        let plugin_version: String?
        let operation: String?
        let mode: String?
        let description: String?
        let disabled: Bool?
    }

    private struct BlockWire: Decodable {
        let id: String?
        let at: String?
        let operation: String?
        let plugin: String?
        let plugin_version: String?
        let hook: String?
        let reason: String?
        let failure: String?
        let run_id: String?
        let worker_id: String?
        let tool: String?
        let actions: [String]?
        let allowed_once: Bool?

        var block: PluginHookBlock? {
            guard let id, !id.isEmpty, let plugin, !plugin.isEmpty else { return nil }
            var block = PluginHookBlock(id: id, operation: operation ?? "", plugin: plugin, hook: hook ?? "", reason: reason ?? "")
            block.at = HarnessSnapshot.date(at)
            block.pluginVersion = plugin_version ?? ""
            block.failure = failure.flatMap(PluginHookBlock.Failure.init(rawValue:))
            if block.failure == nil { block.failureWord = failure ?? "" }
            block.runID = run_id ?? ""
            block.workerID = worker_id ?? ""
            block.tool = tool ?? ""
            // An action this build doesn't know is left out: the row then offers less, never more.
            block.actions = (actions ?? []).compactMap(PluginHookBlock.Action.init(rawValue:))
            block.allowedOnce = allowed_once ?? false
            return block
        }
    }

    /// Reads `{"hooks": [...]}`. A hook without an ID or a plugin is skipped.
    static func decodeHooks(_ data: Data) throws -> [PluginHook] {
        var seen = Set<String>()
        return (try JSONDecoder().decode(HookList.self, from: data).hooks ?? []).compactMap { wire in
            guard let id = wire.id, !id.isEmpty, let plugin = wire.plugin, !plugin.isEmpty, seen.insert(id).inserted else { return nil }
            return PluginHook(id: id, plugin: plugin, pluginVersion: wire.plugin_version ?? "", operation: wire.operation ?? "",
                              mode: wire.mode.flatMap(PluginHook.Mode.init(rawValue:)), description: wire.description ?? "",
                              isDisabled: wire.disabled ?? false)
        }
    }

    /// Reads `{"blocks": [...]}`, newest first as the service sends them.
    static func decodeBlocks(_ data: Data) throws -> [PluginHookBlock] {
        var seen = Set<String>()
        return (try JSONDecoder().decode(BlockList.self, from: data).blocks ?? []).compactMap(\.block)
            .filter { seen.insert($0.id).inserted }
    }

    /// Reads one block, as Allow once answers.
    static func decodeBlock(_ data: Data) throws -> PluginHookBlock {
        guard let block = try JSONDecoder().decode(BlockWire.self, from: data).block else {
            throw ServiceError.rejected("the service sent a block Agent Commander couldn’t read")
        }
        return block
    }

    /// The workspace feed's section: the same list. Nil when the section can't be read, which
    /// keeps the list already held.
    static func blocks(section: AGUIValue?) -> [PluginHookBlock]? {
        guard let section, section.objectValue != nil else { return nil }
        return try? decodeBlocks(Data(section.compactText.utf8))
    }
}

// MARK: - Feature model

/// The service's hook routes, as the feed calls them.
struct PluginHookAPI: Sendable {
    var hooks: @Sendable () async throws -> [PluginHook] = { throw ServiceStatusError(status: 404, message: "this service has no hooks") }
    var blocks: @Sendable () async throws -> [PluginHookBlock] = { throw ServiceStatusError(status: 404, message: "this service has no hooks") }
    var allowOnce: @Sendable (_ block: String) async throws -> PluginHookBlock = { _ in
        throw ServiceError.rejected("this service has no hooks")
    }
    /// Enables or disables a hook by ID. The answer is the whole hook list.
    var setEnabled: @Sendable (_ hook: String, _ enabled: Bool) async throws -> [PluginHook] = { _, _ in
        throw ServiceError.rejected("this service has no hooks")
    }

    /// The routes of a running service.
    static func live(_ client: ServiceClient) -> PluginHookAPI {
        PluginHookAPI(hooks: { try await client.pluginHooks() },
                      blocks: { try await client.pluginHookBlocks() },
                      allowOnce: { try await client.allowPluginHookOnce($0) },
                      setEnabled: { try await client.setPluginHookEnabled($0, $1) })
    }
}

/// The plugins' hooks and the operations they blocked.
@Observable @MainActor
final class PluginHookFeed {
    /// The section of the workspace feed that carries the blocks.
    nonisolated static let workspaceSection = "commander.hooks"
    /// The inbox ID of a block: a prefix no other request uses.
    nonisolated static let inboxPrefix = "hook-block:"

    private(set) var hooks: [PluginHook] = []
    /// Newest first.
    private(set) var blocks: [PluginHookBlock] = []
    /// False once the service answered that it has no hook routes. Nothing is asked again until
    /// the plugin list is read from a service that has them.
    private(set) var isSupported = true
    /// Block and hook IDs with a call in flight.
    private(set) var busy = Set<String>()
    /// Why the last call for a block or a hook didn't go through, by its ID.
    private(set) var failures: [String: String] = [:]
    /// How a block was just answered. It keeps its row for a moment, with the outcome.
    private(set) var outcomes: [String: NeedsYouDecision] = [:]
    /// Blocks the person has dealt with here. They stay in the plugin's inspector.
    private(set) var dismissed = Set<String>()

    @ObservationIgnored private let api: PluginHookAPI?
    @ObservationIgnored private let hold: Duration
    @ObservationIgnored private var reading = false
    @ObservationIgnored private var readAgain = false

    init(api: PluginHookAPI, hold: Duration = MultiplayerShareModel.answeredHold) {
        self.api = api
        self.hold = hold
    }

    /// A fixed list for previews and fixtures. It never connects; its actions change the list in place.
    init(fixture hooks: [PluginHook], blocks: [PluginHookBlock]) {
        api = nil
        hold = .zero
        self.hooks = hooks
        self.blocks = blocks
    }

    nonisolated static func inboxID(_ block: String) -> String { inboxPrefix + block }
    nonisolated static func blockID(inboxID: String) -> String? {
        inboxID.hasPrefix(inboxPrefix) ? String(inboxID.dropFirst(inboxPrefix.count)) : nil
    }

    // MARK: Reading

    /// Reads the hooks and the blocks. A read asked for while one runs is done once more after it.
    func read() async {
        guard let api else { return }
        guard !reading else { readAgain = true; return }
        reading = true
        defer { reading = false }
        repeat {
            readAgain = false
            do {
                let hooks = try await api.hooks()
                let blocks = try await api.blocks()
                isSupported = true
                self.hooks = hooks
                take(blocks)
            } catch let error as ServiceStatusError where error.status == 404 {
                isSupported = false
                hooks = []
                blocks = []
            } catch {
                // The last lists stay. The plugin list's own read says whether the service answers.
            }
        } while readAgain
    }

    /// Takes the workspace feed's section. Every frame carries the whole list.
    func take(section: AGUIValue?) {
        guard let blocks = PluginHookSnapshot.blocks(section: section) else { return }
        take(blocks)
    }

    private func take(_ next: [PluginHookBlock]) {
        if blocks != next { blocks = next }
        let known = Set(next.map(\.id))
        if !dismissed.isSubset(of: known) { dismissed.formIntersection(known) }
        let hookIDs = Set(hooks.map(\.id))
        failures = failures.filter { known.contains($0.key) || hookIDs.contains($0.key) }
    }

    // MARK: Actions

    /// Lets the next identical operation pass the hook that gave no answer, once.
    func allowOnce(_ blockID: String) async {
        guard !busy.contains(blockID), let index = blocks.firstIndex(where: { $0.id == blockID }), blocks[index].canAllowOnce else { return }
        guard let api else {
            blocks[index].allowedOnce = true
            settle(blockID, .allowedOnce)
            return
        }
        busy.insert(blockID)
        failures[blockID] = nil
        defer { busy.remove(blockID) }
        do {
            let answered = try await api.allowOnce(blockID)
            if let index = blocks.firstIndex(where: { $0.id == blockID }) { blocks[index] = answered }
            settle(blockID, .allowedOnce)
        } catch {
            failures[blockID] = HarnessFeed.sentence("Couldn’t allow it once. It is still blocked.", error)
        }
    }

    /// Enables or disables a hook. `blockID` is the block the press came from, when it came from one.
    func setEnabled(_ enabled: Bool, hook hookID: String, from blockID: String? = nil) async {
        let key = blockID ?? hookID
        guard !busy.contains(key) else { return }
        guard let api else {
            if let index = hooks.firstIndex(where: { $0.id == hookID }) { hooks[index].isDisabled = !enabled }
            if let blockID { settle(blockID, .hookDisabled) }
            return
        }
        busy.insert(key)
        failures[key] = nil
        defer { busy.remove(key) }
        do {
            hooks = try await api.setEnabled(hookID, enabled)
            if let blockID { settle(blockID, .hookDisabled) }
        } catch {
            failures[key] = HarnessFeed.sentence(enabled ? "Couldn’t enable the hook. It is still disabled."
                                                         : "Couldn’t disable the hook. It is still on.", error)
        }
    }

    /// Takes a block out of Needs you. It stays in its plugin's inspector.
    func dismiss(_ blockID: String) {
        guard blocks.contains(where: { $0.id == blockID }) else { return }
        dismissed.insert(blockID)
        outcomes[blockID] = nil
        failures[blockID] = nil
    }

    /// Shows a block's outcome for a moment, then takes the block out of Needs you.
    private func settle(_ blockID: String, _ decision: NeedsYouDecision) {
        outcomes[blockID] = decision
        guard hold > .zero else { return }
        Task { [hold] in
            try? await Task.sleep(for: hold)
            self.dismiss(blockID)
        }
    }
}

// MARK: - For the pages

/// What the pages can ask of the hooks.
struct PluginHookActions {
    var allowOnce: @MainActor (_ block: String) -> Void = { _ in }
    var setEnabled: @MainActor (_ enabled: Bool, _ hook: String) -> Void = { _, _ in }
    /// Disables the hook that a block names, from that block's row.
    var disableHook: @MainActor (_ block: String) -> Void = { _ in }
    var dismiss: @MainActor (_ block: String) -> Void = { _ in }
}

/// The hook feed's state as values, and its intents.
struct PluginHooksContext {
    var hooks: [PluginHook] = []
    var blocks: [PluginHookBlock] = []
    /// Plugin names by ID, from the plugin list.
    var names: [String: String] = [:]
    var busy = Set<String>()
    var failures: [String: String] = [:]
    var outcomes: [String: NeedsYouDecision] = [:]
    var dismissed = Set<String>()
    var actions = PluginHookActions()

    init() {}

    /// Reads the feed. Every property read here is observed by the view that calls it.
    @MainActor init(feed: PluginHookFeed, plugins: [Plugin] = []) {
        hooks = feed.hooks
        blocks = feed.blocks
        names = Dictionary(plugins.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        busy = feed.busy
        failures = feed.failures
        outcomes = feed.outcomes
        dismissed = feed.dismissed
        actions = PluginHookActions(
            allowOnce: { block in Task { await feed.allowOnce(block) } },
            setEnabled: { enabled, hook in Task { await feed.setEnabled(enabled, hook: hook) } },
            disableHook: { block in
                guard let hook = feed.blocks.first(where: { $0.id == block })?.hook else { return }
                Task { await feed.setEnabled(false, hook: hook, from: block) }
            },
            dismiss: { feed.dismiss($0) })
    }

    func hooks(of plugin: String) -> [PluginHook] { hooks.filter { $0.plugin == plugin } }
    func blocks(of plugin: String) -> [PluginHookBlock] { blocks.filter { $0.plugin == plugin } }
    func hook(_ id: String) -> PluginHook? { hooks.first { $0.id == id } }

    /// The plugin's name, or its ID until the plugin list gives one.
    func name(of plugin: String) -> String {
        PluginReleaseText.line(names[plugin] ?? plugin, limit: 80)
    }

    // MARK: Needs you

    /// The blocks Needs you lists: each one until the person deals with it, its hook is disabled
    /// or it was allowed once. One just answered keeps its row with the outcome.
    var waiting: [PluginHookBlock] {
        blocks.filter { block in
            if outcomes[block.id] != nil { return true }
            if dismissed.contains(block.id) || block.allowedOnce { return false }
            return hook(block.hook)?.isDisabled != true
        }
    }

    /// The Needs you rows, newest block first.
    func inboxItems(now: Date) -> [NeedsYouItem] {
        waiting.map { block in
            var answers: [NeedsYouVerb] = []
            if block.canDisableHook { answers.append(.disableHook) }
            if block.canAllowOnce { answers.append(.allowOnce) }
            if answers.isEmpty { answers = [.dismiss] }
            var item = NeedsYouItem(id: PluginHookFeed.inboxID(block.id), kind: .blockedOperation,
                                    origin: .plugin(name: name(of: block.plugin), hook: block.hook),
                                    title: block.headline(pluginName: name(of: block.plugin)), detail: block.reasonLine,
                                    waiting: block.at.map { max(0, now.timeIntervalSince($0)) }, answers: answers)
            item.decision = outcomes[block.id]
            item.failure = failures[block.id]
            return item
        }
    }

    /// One block in full, for its review. Nil when the list no longer holds it.
    func detail(for inboxID: String) -> NeedsYouDetail? {
        guard let id = PluginHookFeed.blockID(inboxID: inboxID), let block = blocks.first(where: { $0.id == id }) else { return nil }
        var scope = [NeedsYouFact(label: "Blocked", value: PluginHookOperation(block.operation).title)]
        if !block.tool.isEmpty { scope.append(NeedsYouFact(label: "Tool", value: block.tool, isData: true)) }
        if !block.runID.isEmpty { scope.append(NeedsYouFact(label: "Run", value: block.runID, isData: true)) }
        if !block.workerID.isEmpty { scope.append(NeedsYouFact(label: "Worker", value: block.workerID, isData: true)) }
        if let at = block.at { scope.append(NeedsYouFact(label: "When", value: at.formatted(date: .abbreviated, time: .standard))) }
        var identity = [NeedsYouFact(label: "Plugin", value: name(of: block.plugin)),
                        NeedsYouFact(label: "Plugin ID", value: block.plugin, isData: true)]
        if !block.pluginVersion.isEmpty { identity.append(NeedsYouFact(label: "Version", value: block.pluginVersion, isData: true)) }
        identity.append(NeedsYouFact(label: "Hook", value: block.hook, isData: true))
        if let hook = hook(block.hook), !hook.description.isEmpty {
            identity.append(NeedsYouFact(label: "Its purpose", value: PluginReleaseText.line(hook.description, limit: 300)))
        }
        identity.append(NeedsYouFact(label: "Block ID", value: block.id, isData: true))
        var leaves: [String] = []
        if block.canAllowOnce {
            leaves.append("Allow once lets the same operation pass this hook one time in the next ten minutes. The agent has to try it again.")
        }
        if block.canDisableHook {
            leaves.append("Disable hook turns the hook off until you enable it again in the plugin’s inspector.")
        }
        if leaves.isEmpty {
            leaves.append("The plugin decided this, so it can’t be allowed from here. Dismiss takes it out of Needs you; it stays in the plugin’s inspector, where the hook can be disabled.")
        }
        return NeedsYouDetail(reference: block.id, prompt: block.meaning, identity: identity, scope: scope,
                              evidence: [block.reasonText],
                              evidenceTitle: block.isFailure ? "What Agent Commander recorded" : "The plugin’s reason, in its own words",
                              sourceTitle: "Open in Plugins", leavesNote: leaves.joined(separator: " "))
    }

    /// Routes one of a block row's answers. False when the request is not a block.
    @MainActor @discardableResult func decide(_ inboxID: String, _ decision: NeedsYouDecision) -> Bool {
        guard let id = PluginHookFeed.blockID(inboxID: inboxID) else { return false }
        guard !busy.contains(id) else { return true }
        switch decision {
        case .allowedOnce: actions.allowOnce(id)
        case .hookDisabled: actions.disableHook(id)
        case .dismissed: actions.dismiss(id)
        default: break
        }
        return true
    }

    /// The plugin a block row belongs to, so "Open in Plugins" can show it.
    func plugin(ofInboxID inboxID: String) -> String? {
        guard let id = PluginHookFeed.blockID(inboxID: inboxID) else { return nil }
        return blocks.first { $0.id == id }?.plugin
    }
}

// MARK: - Fixtures

/// FIXTURE ONLY. Sample hooks and blocks behind the design preview and the headless pictures.
enum PluginHookFixture {
    static let hooks = [
        PluginHook(id: "acme.jira.guard", plugin: "acme.jira", pluginVersion: "1.2.0", operation: "tool.call", mode: .veto,
                   description: "Stops a write to a Jira project outside the allowed list."),
        PluginHook(id: "acme.jira.audit", plugin: "acme.jira", pluginVersion: "1.2.0", operation: "commit", mode: .observe,
                   description: "Adds the commit to the linked issue’s activity."),
        PluginHook(id: "acme.jira.runs", plugin: "acme.jira", pluginVersion: "1.2.0", operation: "run.start", mode: .veto,
                   description: "Checks that the task names an open issue.", isDisabled: true)
    ]

    /// The hook's own decision: nothing to allow here.
    static var decided: PluginHookBlock {
        var block = PluginHookBlock(id: "hb-4c1e9a", operation: "tool.call", plugin: "acme.jira", hook: "acme.jira.guard",
                                    reason: "Project OPS is not in the allowed list (RELAY, BEACON). Ask the plugin’s owner to add it, or file the issue in RELAY.")
        block.at = PluginFixture.now.addingTimeInterval(-95)
        block.pluginVersion = "1.2.0"
        block.runID = "run-7f2a41c0"
        block.workerID = "w-coord-19ab"
        block.tool = "acme.jira.create_issue"
        return block
    }

    /// The hook gave no answer in time: Allow once and Disable hook are offered.
    static var timedOut: PluginHookBlock {
        var block = PluginHookBlock(id: "hb-91d07b", operation: "tool.call", plugin: "acme.jira", hook: "acme.jira.guard",
                                    reason: "the hook did not answer within 5s, so Commander blocked the operation")
        block.at = PluginFixture.now.addingTimeInterval(-18)
        block.pluginVersion = "1.2.0"
        block.failure = .timeout
        block.runID = "run-7f2a41c0"
        block.workerID = "w-coord-19ab"
        block.tool = "acme.jira.create_issue"
        block.actions = [.allowOnce, .disableHook]
        return block
    }

    static var blocks: [PluginHookBlock] { [timedOut, decided] }

    @MainActor static func feed() -> PluginHookFeed { PluginHookFeed(fixture: hooks, blocks: blocks) }

    /// The context as the pages read it, with the plugin's name.
    @MainActor static func context(feed: PluginHookFeed? = nil) -> PluginHooksContext {
        PluginHooksContext(feed: feed ?? self.feed(), plugins: PluginFixture.plugins)
    }
}

// MARK: - The hook routes of the service client

extension ServiceClient {
    /// One call to a hook route. A refusal carries its HTTP status, so a service without the
    /// routes (404) is told apart from one that refused.
    private nonisolated func hookCall(_ route: ServiceRoute) async throws -> Data {
        let socket = socket
        return try await Task.detached(priority: .userInitiated) {
            let data = try Self.send(socket: socket, route: route, body: nil, operationID: nil, timeout: 10,
                                     reportsStatus: true)
            try Task.checkCancellation()
            return data
        }.value
    }

    /// The bound plugins' consented hooks, with whether the person disabled each.
    nonisolated func pluginHooks() async throws -> [PluginHook] {
        try PluginHookSnapshot.decodeHooks(try await hookCall(ServiceRoutes.getHooks))
    }

    /// The last blocked operations, newest first.
    nonisolated func pluginHookBlocks() async throws -> [PluginHookBlock] {
        try PluginHookSnapshot.decodeBlocks(try await hookCall(ServiceRoutes.getHooksBlocks))
    }

    /// Lets the next identical operation pass a hook that gave no answer, once.
    nonisolated func allowPluginHookOnce(_ block: String) async throws -> PluginHookBlock {
        try PluginHookSnapshot.decodeBlock(try await hookCall(ServiceRoutes.postHooksBlocksBlockAllowOnce(block: block)))
    }

    /// Enables or disables a hook by ID. The answer is the whole hook list.
    nonisolated func setPluginHookEnabled(_ hook: String, _ enabled: Bool) async throws -> [PluginHook] {
        let route = enabled ? ServiceRoutes.postHooksHookEnable(hook: hook)
                            : ServiceRoutes.postHooksHookDisable(hook: hook)
        return try PluginHookSnapshot.decodeHooks(try await hookCall(route))
    }
}
