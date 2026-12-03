import Foundation
import Observation

/// The current service's workspace, project catalog, and worker and transcript operations.
@Observable @MainActor
final class AgentsStore {
    let service: ServiceConnection
    private var api: ServiceClient { service.writer }
    var serviceGeneration: Int { service.generation }
    var connection: ServiceConnection.State { service.state }
    var runs: [Run] = []
    private(set) var networkOperations = NetworkOperationRecords()
    let agentsSession: AgentsWindowSession
    var selectedID: String? { agentsSession.selectedID }
    var notice: String?
    var isStopping = false
    private(set) var workerActions: Set<String> = []
    private var followUpAttempts: [String: (text: String, generation: Int, id: String)] = [:]
    private var receivedStreamState = false
    private var usingLegacyService = false
    /// The folders the service in use has recorded as projects, in its order. Empty until the
    /// catalog is read, and for a service without one.
    private(set) var projects: [Project] = []
    /// Whether the service in use has a project catalog. An older one has none, and the window
    /// then lists the directories its runs name.
    private(set) var projectCatalog = ProjectCatalogState.unknown
    /// A folder is being recorded as a project.
    private(set) var isOpeningProject = false
    /// One catalog read at a time; a request that arrives meanwhile is read once more after it.
    @ObservationIgnored private var readingProjects = false
    @ObservationIgnored private var projectsReadAgain = false
    /// Project IDs a run named that the catalog didn't list when it was last read for them. Each
    /// asks for one read, so a run of a project that is gone never reads in a loop.
    @ObservationIgnored private var unknownProjectsAsked = Set<String>()
    @ObservationIgnored private var lastProjectActivationRead = Date.distantPast
    /// Reads the catalog. A test supplies its own.
    @ObservationIgnored var readProjects: (@Sendable () async throws -> [Project])?
    /// Source records for the one console being inspected. A read runs beside the client's other
    /// requests, so a slow provider history never waits in front of a reply or a control change.
    let source: ConsoleSourceModel
    /// The media of the one prompt being viewed, read by its worker and turn.
    let attachments: PromptAttachmentModel
    /// The provider session of the one worker whose panel is open, and the developer's reattach.
    let providerSessions: ProviderSessionModel
    /// What Pretty shows beyond the console preview: stored tool arguments, results, plan items
    /// and times, and the transcript setting. Read beside the client's other requests.
    let toolDetails: ToolDetailStore
    /// The provider's summary and error of each compaction row, read from its source record.
    let compactions: CompactionSummaryStore
    /// The link or text of each reply chunk that is a resource, read from its source record.
    let replyAttachments: ReplyAttachmentStore
    /// The sender and text of each message from another session, read from its source records.
    let sessionMessages: SessionMessageStore
    /// The focused composer's prompts from the worker's exact live suggestion update.
    let promptSuggestions: PromptSuggestionStore

    init(service: ServiceConnection, selectionDefaults: UserDefaults) {
        self.service = service
        agentsSession = AgentsWindowSession(defaults: selectionDefaults)
        let reader = service.reader
        attachments = .live(reader: reader)
        providerSessions = .live(reader: reader)
        compactions = CompactionFixture.isRequested ? CompactionFixture.store : .live(reader: reader)
        replyAttachments = .live(reader: reader)
        sessionMessages = .live(reader: reader)
        promptSuggestions = .live(reader: reader)
        toolDetails = ToolDetailStore(source: ToolDetailSource(
            page: { try await reader.toolDetails($0, after: $1) },
            record: { try await reader.toolDetail($0, key: $1) },
            readSettings: { try await reader.transcriptSettings() },
            writeSettings: { try await reader.setTranscriptSettings($0) }))
        source = ConsoleSourceModel { workerID, kind, cursor in
            try await reader.workerHistory(workerID, source: kind, cursor: cursor)
        }
        readProjects = { try await reader.projects() }
        agentsSession.store = self
    }

    func serviceDidChange(_ change: ServiceConnection.Change) {
        receivedStreamState = false
        // Re-read what was recorded while the connection was away.
        unknownProjectsAsked = []
        guard change == .switched else { return }
        runs = []
        networkOperations = NetworkOperationRecords()
        // The last service's projects are not this one's.
        projects = []
        projectCatalog = .unknown
        notice = nil
        usingLegacyService = false
        // The new service's transcript setting is not known yet: values stay hidden until it is.
        toolDetails.serviceChanged()
        compactions.serviceChanged()
        replyAttachments.serviceChanged()
        sessionMessages.serviceChanged()
        promptSuggestions.serviceChanged()
        followUpAttempts = [:]
        workerActions = []
        isStopping = false
        isOpeningProject = false
        source.inspect(nil)
        attachments.close()
        providerSessions.serviceChanged()
    }

    var selected: Run? { agentsSession.selectedRun(in: runs) }

    func refreshLegacy() async {
        if usingLegacyService { await refresh() }
    }

    func select(_ id: String?) {
        agentsSession.select(id)
    }

    func follow(sections: (@MainActor @Sendable (AGUIValue?) -> Void)? = nil) async {
        guard !Task.isCancelled else { return }
        let generation = serviceGeneration
        let endpoint = service.endpoint.selection
        var lastNetworkSection: AGUIValue?
        var readNetworkSection = false
        await refresh(allowStart: true)
        while !Task.isCancelled, generation == serviceGeneration {
            do {
                // The workspace feed also carries each plugin's section: the hooks' blocks are one.
                let receiveSections: (@Sendable (AGUIValue?) -> Void)?
                if let sections {
                    receiveSections = { @Sendable [weak self] value in
                        guard !Task.isCancelled else { return }
                        Task { @MainActor in
                            guard self?.serviceGeneration == generation else { return }
                            sections(value)
                        }
                    }
                } else {
                    receiveSections = nil
                }
                for try await latest in await api.watchWorkspace(expecting: endpoint, sections: receiveSections) {
                    guard !Task.isCancelled, generation == serviceGeneration, endpoint == service.endpoint.selection else { return }
                    receivedStreamState = true
                    usingLegacyService = false
                    let section = endpoint.remote == nil ? NetworkOperationRecords.section(in: latest.pluginSections) : nil
                    if !readNetworkSection || section != lastNetworkSection {
                        readNetworkSection = true
                        lastNetworkSection = section
                        let operations = NetworkOperationRecords(section: section)
                        if networkOperations != operations { networkOperations = operations }
                    }
                    apply(latest.runs)
                }
            } catch AGUIStreamError.unsupported {
                guard !Task.isCancelled, generation == serviceGeneration else { return }
                usingLegacyService = true
                readNetworkSection = false
                lastNetworkSection = nil
                networkOperations = NetworkOperationRecords()
                await refresh()
            } catch {
                guard !Task.isCancelled, generation == serviceGeneration else { return }
                service.reportFailure(error.localizedDescription)
            }
            do {
                try await Task.sleep(for: usingLegacyService ? .seconds(2) : .seconds(1))
            } catch {
                break
            }
        }
    }

    private func apply(_ latest: [Run]) {
        // The first answer, and the first after the service was away, reads the catalog again:
        // a folder opened from Terminal meanwhile is then listed.
        let cameOnline = service.markOnline()
        // The service answers: read its saved transcript setting before a result is opened.
        if !toolDetails.settingsLoaded { Task { await toolDetails.loadSettingsIfNeeded() } }
        if runs != latest { runs = latest }
        agentsSession.reconcileSelection(in: latest)
        if cameOnline || namesUnknownProject(latest) { Task { await refreshProjects() } }
    }

    // MARK: Projects

    /// True when a run names a project the catalog doesn't list and no read was asked for it yet.
    /// A run started from Terminal in a new folder is how a project first reaches the window.
    private func namesUnknownProject(_ latest: [Run]) -> Bool {
        guard projectCatalog != .unsupported else { return false }
        let known = Set(projects.map(\.id))
        let unknown = Set(latest.compactMap(\.projectID)).subtracting(known).subtracting(unknownProjectsAsked)
        unknownProjectsAsked.formUnion(unknown)
        return !unknown.isEmpty
    }

    /// Reads the project catalog of the service in use. A service without the route is noted as
    /// having no catalog, once, and is not asked again until the service changes. Any other
    /// failure leaves the last list in place: the run feed says whether the service answers.
    func refreshProjects() async {
        guard !Task.isCancelled, projectCatalog != .unsupported, let readProjects else { return }
        guard !readingProjects else { projectsReadAgain = true; return }
        readingProjects = true
        defer {
            readingProjects = false
            if Task.isCancelled && projectsReadAgain {
                // Another reader asked while this read was in flight.
                Task { [weak self] in await self?.refreshProjects() }
            }
        }
        repeat {
            projectsReadAgain = false
            let generation = serviceGeneration
            do {
                let latest = try await readProjects()
                guard !Task.isCancelled else { return }
                // An answer from the service the window just left is dropped, and the new one is read.
                guard generation == serviceGeneration else { projectsReadAgain = true; continue }
                projectCatalog = .supported
                if projects != latest { projects = latest }
            } catch let refusal as ServiceStatusError where Self.meansNoCatalog(refusal) {
                guard !Task.isCancelled else { return }
                guard generation == serviceGeneration else { projectsReadAgain = true; continue }
                projectCatalog = .unsupported
                projects = []
            } catch {
                // Offline or a passing error. The list stays as it was last read.
            }
        } while !Task.isCancelled && projectsReadAgain && projectCatalog != .unsupported
    }

    /// The service has no such route: it is older than the project catalog.
    private static func meansNoCatalog(_ refusal: ServiceStatusError) -> Bool {
        [404, 405, 501].contains(refusal.status)
    }

    /// The app came forward. A folder may have been opened from Terminal meanwhile, so the catalog
    /// is read again, at most once in five seconds.
    func refreshProjectsOnActivation(now: Date = Date()) {
        guard connection == .online, now.timeIntervalSince(lastProjectActivationRead) >= 5 else { return }
        lastProjectActivationRead = now
        Task { await refreshProjects() }
    }

    /// Records a folder as a project of the service in use. The path is sent as given: on this
    /// Mac it comes from the folder picker, on a headless host it is the host's own path as typed.
    /// Returns nil when the service refuses it, with the reason in the notice. An older service
    /// has no catalog: nil with no notice, and `projectCatalog` says so.
    func openProject(path: String) async -> Project? {
        guard !isOpeningProject else { return nil }
        isOpeningProject = true
        let selection = service.selection
        let endpoint = service.endpoint.selection
        defer { if selection == service.selection { isOpeningProject = false } }
        let generation = serviceGeneration
        do {
            let project = try await api.openProject(path: path, expecting: endpoint)
            guard generation == serviceGeneration else { return nil }
            projectCatalog = .supported
            if let index = projects.firstIndex(where: { $0.id == project.id }) {
                projects[index] = project
            } else {
                projects.append(project)
            }
            return project
        } catch let refusal as ServiceStatusError where Self.meansNoCatalog(refusal) {
            if generation == serviceGeneration { projectCatalog = .unsupported }
            return nil
        } catch is CancellationError {
            return nil
        } catch {
            guard selection == service.selection else { return nil }
            notice = "Open folder: \(error.localizedDescription)"
            return nil
        }
    }

    /// Whether a link's target is listed by the service in use right now.
    func lists(_ link: CommanderLink) -> Bool {
        switch link {
        case .run(let id): runs.contains { $0.id == id }
        case .project(let id): projects.contains { $0.id == id }
        }
    }

    /// Waits for a link's target to be listed by the service in use: a run that was just started
    /// reaches the window with its stream, a project with the next catalog read. The service is
    /// never changed and nothing is started. False once the wait is over: `settle` after the
    /// service began answering without it, or `limit` in all.
    func awaitTarget(of link: CommanderLink, settle: Duration = .seconds(6), limit: Duration = .seconds(30),
                     step: Duration = .milliseconds(400)) async -> Bool {
        await AgentsWindowSession.waitForTarget(of: link, settle: settle, limit: limit, step: step,
                                                store: { [weak self] in self }) == .found(link)
    }

    fileprivate func refreshLinkTarget(_ link: CommanderLink) async {
        switch link {
        case .project: await refreshProjects()
        case .run where usingLegacyService: await refresh()
        case .run: break
        }
    }

    /// The service a link's target was looked for on, for a sentence.
    var serviceName: String { service.host ?? "this Mac" }

    func refresh(allowStart: Bool = false) async {
        guard !Task.isCancelled else { return }
        let generation = serviceGeneration
        let endpoint = service.endpoint.selection
        do {
            let latest: [Run]
            do {
                latest = try await api.runs(expecting: endpoint)
            } catch ServiceError.offline where allowStart {
                guard !Task.isCancelled, generation == serviceGeneration else { return }
                try await api.startService(expecting: endpoint)
                guard !Task.isCancelled, generation == serviceGeneration else { return }
                latest = try await api.runs(expecting: endpoint)
            }
            // An answer from the service the window just left is not shown.
            guard !Task.isCancelled, generation == serviceGeneration, endpoint == service.endpoint.selection else { return }
            if !receivedStreamState || usingLegacyService {
                apply(latest)
            }
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled, generation == serviceGeneration, endpoint == service.endpoint.selection else { return }
            service.reportFailure(error.localizedDescription)
        }
    }

    func create(path: String, task: String, title: String? = nil, client: String = "claude", operationID: String) async throws {
        try await create { endpoint in
            try await api.create(path: path, task: task, title: title, client: client,
                                 operationID: operationID, expecting: endpoint)
        }
    }

    /// Starts a run in a recorded project. The service takes the folder from its own record.
    func create(projectID: String, task: String, title: String? = nil, client: String = "claude", operationID: String) async throws {
        try await create { endpoint in
            try await api.create(projectID: projectID, task: task, title: title, client: client,
                                 operationID: operationID, expecting: endpoint)
        }
    }

    private func create(_ submit: (ServiceEndpoint.Selection) async throws -> Run) async throws {
        let selection = service.selection
        let endpoint = service.endpoint.selection
        let result: Result<Run, Error>
        do { result = .success(try await submit(endpoint)) }
        catch { result = .failure(error) }
        guard !Task.isCancelled, selection == service.selection, endpoint == service.endpoint.selection else {
            throw CancellationError()
        }
        let run = try result.get()
        if !runs.contains(where: { $0.id == run.id }) { runs.append(run) }
        select(run.id)
        if usingLegacyService { await refresh() }
        guard !Task.isCancelled, selection == service.selection, endpoint == service.endpoint.selection else {
            throw CancellationError()
        }
    }

    func stop(_ run: Run) async {
        guard !isStopping else { return }
        isStopping = true
        let selection = service.selection
        let endpoint = service.endpoint.selection
        defer { if selection == service.selection { isStopping = false } }
        do {
            try await api.stop(runID: run.id, expecting: endpoint)
        } catch is CancellationError {
            return
        } catch {
            if selection == service.selection { notice = error.localizedDescription }
        }
        guard selection == service.selection else { return }
        if usingLegacyService { await refresh() }
    }

    func workerTarget(_ id: String) -> (Run, Worker)? {
        guard let run = runs.first(where: { $0.workers?.contains(where: { $0.id == id }) == true }),
              id != run.coordinatorID, let worker = run.workers?.first(where: { $0.id == id })
        else { return nil }
        return (run, worker)
    }

    /// The one gate for taking and handing back control, and through it interrupting and sending a
    /// follow-up. A worker whose Claude adapter has exited or is being checked after a restart is
    /// offered none of them: the service rejects every control change in both.
    func canControlWorker(_ id: String) -> Bool {
        guard let (run, worker) = workerTarget(id) else { return false }
        return controlRecordApplies(run, worker) && ProviderAvailability.allowsControl(ProviderAvailability(worker: worker))
    }

    private func controlRecordApplies(_ run: Run, _ worker: Worker) -> Bool {
        run.status == "running" && worker.control != nil &&
            ["working", "waiting", "idle", "completed"].contains(worker.state)
    }

    /// The one gate for interrupting a turn. Every surface and `interruptWorker` read it. A
    /// session the service reports as not interruptible is never offered the action; a worker
    /// with no reported capabilities is treated as before.
    func canInterruptWorker(_ id: String) -> Bool {
        guard canControlWorker(id), let (_, worker) = workerTarget(id), let control = worker.control else { return false }
        // An unresolved receipt for the turn the worker is in now waits like `interrupt_requested`:
        // asking again would only return the same receipt.
        return ["working", "waiting"].contains(worker.state) && control.interruptRequested != true &&
            !control.interruptPendsOnActiveTurn && control.sessionCanInterrupt
    }

    func canStopWorker(_ id: String) -> Bool {
        guard let (run, worker) = workerTarget(id), run.status == "running" || run.status == "failed" else { return false }
        return worker.state != "stopped" && (worker.state != "stopping" || worker.error != nil)
    }

    func takeControl(_ id: String) async { await setWorkerControl(id, held: true) }
    func handBack(_ id: String) async { await setWorkerControl(id, held: false) }

    private func setWorkerControl(_ id: String, held: Bool) async {
        guard canControlWorker(id),
              let generation = workerTarget(id)?.1.control?.generation else { return }
        _ = await performWorkerAction(id, label: held ? "Take control" : "Hand back input") { endpoint in
            try await api.setWorkerControl(id, held: held, generation: generation, expecting: endpoint)
        }
    }

    /// The one gate for the owner's text to a coordinator. Open only after the service has verified
    /// a native resume: it then reports the coordinator bound to its session, `available`, and
    /// under a control record the owner holds. Before and during recovery (`starting`, `unknown`,
    /// `reattaching`, no session, no record) and once the record is no longer held, it is closed.
    /// It grants nothing else: taking and handing back control, interrupting, stopping, file
    /// context and structured requests stay with delegated workers (`workerTarget`).
    func canSendCoordinatorFollowUp(_ id: String) -> Bool { coordinatorFollowUpControl(id) != nil }

    private func coordinatorFollowUpControl(_ id: String) -> WorkerControl? {
        guard let run = runs.first(where: { $0.coordinatorID == id }),
              let worker = run.workers?.first(where: { $0.id == id }), worker.role == "coordinator",
              worker.boundSession != nil, controlRecordApplies(run, worker),
              ProviderAvailability.allowsControl(ProviderAvailability(worker: worker)),
              // An absent or unknown value is normal for a worker. A coordinator is sent to only
              // on the service's own word that the resumed session answers.
              worker.allFields[ProviderAvailability.fieldName]?.stringValue == ProviderAvailability.availableValue,
              let control = worker.control, control.held else { return nil }
        return control
    }

    /// The held control record a text follow-up is sent under: a delegated worker's, or the
    /// record of a coordinator whose gate is open. Read again on every send, so the request
    /// always carries the current generation of exactly the worker it names.
    private func followUpControl(_ id: String) -> WorkerControl? {
        guard canControlWorker(id) else { return coordinatorFollowUpControl(id) }
        return workerTarget(id)?.1.control.flatMap { $0.held ? $0 : nil }
    }

    func sendFollowUp(to id: String, text: String) async -> Bool {
        guard let control = followUpControl(id), !workerActions.contains(id) else { return false }
        let prior = followUpAttempts[id]
        let operationID = prior.flatMap { attempt in
            attempt.text == text && attempt.generation == control.generation ? attempt.id : nil
        } ?? UUID().uuidString
        followUpAttempts[id] = (text, control.generation, operationID)
        let accepted = await performWorkerAction(id, label: "Send follow-up") { endpoint in
            try await api.sendFollowUp(to: id, text: text, generation: control.generation,
                                       operationID: operationID, expecting: endpoint)
        }
        if accepted, followUpAttempts[id]?.id == operationID { followUpAttempts[id] = nil }
        return accepted
    }

    /// Sends a follow-up with file context: the text exactly as written, then each file in the
    /// order it was attached. A draft without files is the text request above. The same draft
    /// retried under the same generation carries the same idempotency key. The whole request is
    /// checked against the service's bound before it is sent; an oversized draft stays in place.
    func sendFollowUp(to id: String, text: String, context: [FollowUpContextItem]) async -> Bool {
        guard !context.isEmpty else { return await sendFollowUp(to: id, text: text) }
        guard canControlWorker(id), let control = workerTarget(id)?.1.control, control.held,
              !workerActions.contains(id) else { return false }
        let capabilities = control.promptCapabilities ?? WorkerPromptCapabilities()
        if context.contains(where: { $0.kind == .link }) && !capabilities.resourceLink
            || context.contains(where: { $0.kind == .snapshot }) && !capabilities.embeddedContext {
            notice = "Send follow-up: this session no longer accepts that file context. Remove it and send again."
            return false
        }
        let body: Data
        do {
            body = try FollowUpContent.requestBody(text: text, context: context, generation: control.generation)
        } catch {
            notice = "Send follow-up: \(error.localizedDescription)"
            return false
        }
        let fingerprint = FollowUpContent.fingerprint(text: text, context: context)
        let prior = followUpAttempts[id]
        let operationID = prior.flatMap { attempt in
            attempt.text == fingerprint && attempt.generation == control.generation ? attempt.id : nil
        } ?? UUID().uuidString
        followUpAttempts[id] = (fingerprint, control.generation, operationID)
        let accepted = await performWorkerAction(id, label: "Send follow-up") { endpoint in
            try await api.sendFollowUp(to: id, body: body, operationID: operationID, expecting: endpoint)
        }
        if accepted, followUpAttempts[id]?.id == operationID { followUpAttempts[id] = nil }
        return accepted
    }

    /// Takes back a follow-up that is still queued for the worker's next turn.
    func cancelFollowUp(_ id: String, messageID: String) async {
        guard canControlWorker(id) else { return }
        _ = await performWorkerAction(id, label: "Remove queued follow-up") { endpoint in
            try await api.cancelFollowUp(id, messageID: messageID, expecting: endpoint)
        }
    }

    func interruptWorker(_ id: String) async {
        guard canInterruptWorker(id) else { return }
        // Addressed to the turn and generation of the same control record the gate just read. An
        // older service or another provider reports no active turn and keeps the original request.
        let target = interruptTarget(id)
        _ = await performWorkerAction(id, label: "Interrupt worker") { endpoint in
            try await api.interruptWorker(id, target: target, expecting: endpoint)
        }
    }

    /// The turn and generation an interrupt of this worker is addressed to, read from its current
    /// control record. Nil when the service reports no active turn.
    func interruptTarget(_ id: String) -> WorkerInterruptTarget? {
        WorkerInterruptTarget(control: workerTarget(id)?.1.control)
    }

    func stopWorker(_ id: String) async {
        guard canStopWorker(id) else { return }
        _ = await performWorkerAction(id, label: "Stop worker") { endpoint in
            try await api.stopWorker(id, expecting: endpoint)
        }
    }

    private func performWorkerAction(_ id: String, label: String,
                                     perform: (ServiceEndpoint.Selection) async throws -> Void) async -> Bool {
        guard connection == .online, workerActions.insert(id).inserted else { return false }
        let selection = service.selection
        let endpoint = service.endpoint.selection
        defer { if selection == service.selection { workerActions.remove(id) } }
        do {
            try await perform(endpoint)
            guard selection == service.selection else { return false }
            if usingLegacyService { await refresh() }
            return selection == service.selection
        } catch is CancellationError {
            return false
        } catch {
            guard selection == service.selection else { return false }
            notice = "\(label): \(error.localizedDescription)"
            return false
        }
    }
}

/// The Agents feature's selection and run/project link lookup for one window.
@Observable @MainActor
final class AgentsWindowSession {
    enum LinkResult: Equatable {
        case found(CommanderLink)
        case missing(CommanderLink, serviceName: String)
    }

    private static let selectedRunKey = "selectedRun"
    private let defaults: UserDefaults
    private(set) var selectedID: String?
    @ObservationIgnored fileprivate weak var store: AgentsStore?
    @ObservationIgnored private var linkTask: Task<Void, Never>?
    private var reviewServiceSelection = 0
    private var projectRunReviews: [String: NeedsYouReviewState] = [:]

    init(defaults: UserDefaults) {
        self.defaults = defaults
        selectedID = defaults.string(forKey: Self.selectedRunKey)
    }

    var canOpenFolder: Bool { store != nil }
    var isOpeningProject: Bool { store?.isOpeningProject ?? false }

    func openProject(_ path: String) async -> ProjectOpenOutcome {
        guard let store else { return .refused }
        if let project = await store.openProject(path: path) { return .opened(project) }
        return store.projectCatalog == .unsupported ? .noCatalog : .refused
    }

    deinit { linkTask?.cancel() }

    func select(_ id: String?) {
        selectedID = id
        defaults.set(id, forKey: Self.selectedRunKey)
    }

    func selectedRun(in runs: [Run]) -> Run? {
        runs.first { $0.id == selectedID }
    }

    func reconcileSelection(in runs: [Run]) {
        if selectedRun(in: runs) == nil { select(runs.last?.id) }
    }

    var showsRemoteRunPaths: Bool { store?.service.host != nil }

    /// Each project keeps its review by its navigation key on this service. A switch hides
    /// the previous endpoint’s presentation, even if it lists the same project key.
    func projectRunReview(for key: String) -> NeedsYouReviewState {
        guard reviewServiceSelection == (store?.service.selection ?? 0) else { return NeedsYouReviewState() }
        return projectRunReviews[key] ?? NeedsYouReviewState()
    }

    func setProjectRunReview(_ review: NeedsYouReviewState, for key: String) {
        let selection = store?.service.selection ?? 0
        if reviewServiceSelection != selection {
            projectRunReviews.removeAll()
            reviewServiceSelection = selection
        }
        projectRunReviews[key] = review
    }

    /// Resolves the newest routed link against this window's current service. The caller
    /// presents the result, captures its window weakly, and cancels when detaching routing.
    func follow(_ link: CommanderLink, settle: Duration = .seconds(6), limit: Duration = .seconds(30),
                step: Duration = .milliseconds(400), receive: @escaping @MainActor (LinkResult) -> Void) {
        cancelLinkFollow()
        linkTask = Task { [weak self, weak store] in
            let result = await Self.waitForTarget(of: link, settle: settle, limit: limit, step: step,
                                                  store: { [weak store] in store })
            guard !Task.isCancelled, let self else { return }
            linkTask = nil
            if let result { receive(result) }
        }
    }

    func cancelLinkFollow() {
        linkTask?.cancel()
        linkTask = nil
    }

    fileprivate static func waitForTarget(of link: CommanderLink, settle: Duration, limit: Duration, step: Duration,
                                          store: () -> AgentsStore?) async -> LinkResult? {
        let clock = ContinuousClock()
        let start = clock.now
        var onlineSince: ContinuousClock.Instant?
        var observedGeneration: Int?
        while !Task.isCancelled {
            // Keep the in-flight probe scoped to the current model, and release it before sleeping.
            do {
                guard let model = store() else { return nil }
                let generation = model.serviceGeneration
                if observedGeneration != generation {
                    observedGeneration = generation
                    onlineSince = nil
                }
                if model.lists(link) { return .found(link) }
                if model.connection == .online {
                    if onlineSince == nil { onlineSince = clock.now }
                    if case .project = link, model.projectCatalog == .unsupported {
                        return .missing(link, serviceName: model.serviceName)
                    }
                    await model.refreshLinkTarget(link)
                    guard !Task.isCancelled else { return nil }
                    if generation != model.serviceGeneration {
                        onlineSince = nil
                    }
                    if model.lists(link) { return .found(link) }
                } else {
                    onlineSince = nil
                }
                if let onlineSince, clock.now - onlineSince >= settle {
                    return .missing(link, serviceName: model.serviceName)
                }
                if clock.now - start >= limit { return .missing(link, serviceName: model.serviceName) }
            }
            do {
                try await Task.sleep(for: step)
            } catch {
                return nil
            }
        }
        return nil
    }
}
