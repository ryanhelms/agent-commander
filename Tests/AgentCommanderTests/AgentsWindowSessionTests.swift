import Foundation
import Testing
@testable import AgentCommander

@MainActor @Suite(.timeLimit(.minutes(1)))
struct AgentsWindowSessionTests {
    private static let linkedProject = Project(id: "p-linked", path: "/linked", name: "Linked")

    private func runs() throws -> [Run] {
        try Run.list(json: Data("""
        {"runs":[
          {"id":"r-first","project":"First","path":"/first","task":"t","client":"claude","coordinator_id":"w","status":"running"},
          {"id":"r-last","project":"Last","path":"/last","task":"t","client":"claude","coordinator_id":"w","status":"running"}
        ]}
        """.utf8))
    }

    @Test(arguments: ["r-first", "R-first", nil] as [String?])
    func restoresTheExactSavedRunOrSelectsTheLastRun(saved: String?) throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(saved, forKey: "selectedRun")
        let session = AgentsWindowSession(defaults: defaults)
        let runs = try runs()

        #expect(session.selectedID == saved)
        session.reconcileSelection(in: runs)
        let expected = saved == "r-first" ? "r-first" : "r-last"
        #expect(session.selectedRun(in: runs)?.id == expected)
        #expect(defaults.string(forKey: "selectedRun") == expected)

        session.reconcileSelection(in: [])
        #expect(session.selectedID == nil)
        #expect(defaults.string(forKey: "selectedRun") == nil)
    }

    @Test func selectionIsTransientPerWindowAndPersistsForTheNextWindow() throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set("r-first", forKey: "selectedRun")
        let first = CockpitModel(selectionDefaults: defaults)
        let second = CockpitModel(selectionDefaults: defaults)
        first.runs = try runs()
        second.runs = first.runs

        first.select("r-last")
        #expect(first.agentsSession.selectedID == "r-last")
        #expect(first.selected?.id == "r-last")
        #expect(second.selected?.id == "r-first")
        #expect(AgentsWindowSession(defaults: defaults).selectedID == "r-last")
    }

    @Test func aColdRunThenWarmProjectKeepsTheRunSelectionForTheNextWindow() async throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let savedRunID = "r-11111111111111111111111111111111"
        let linkedRunID = "r-22222222222222222222222222222222"
        let projectID = "p-33333333333333333333333333333333"
        let missingProjectID = "p-44444444444444444444444444444444"
        let runURL = try #require(URL(string: "agentcommander://run/\(linkedRunID)"))
        let projectURL = try #require(URL(string: "agentcommander://project/\(projectID)"))
        let malformedURL = try #require(URL(string: "agentcommander://run/\(savedRunID)?task=invalid"))
        let missingURL = try #require(URL(string: "agentcommander://project/\(missingProjectID)"))
        defaults.set(savedRunID, forKey: "selectedRun")
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/ac-window-link-\(suite).sock"])
        let model = CockpitModel(endpoint: endpoint, selectionDefaults: defaults)
        let ui = CockpitPresentationState()
        ui.shellPlace = LiveShell.settings
        let project = Project(id: projectID, path: "/linked", name: "Linked")
        model.readProjects = { [project] }
        let router = CommanderWindowRouter(present: {})

        #expect(router.open(links: [runURL]))
        #expect(router.waitingLink == .run(linkedRunID) && ui.shellPlace == LiveShell.settings)
        #expect(model.selectedID == savedRunID)

        let attachment = router.attach({ _ in Issue.record("An Agents link should reach the follow handler") },
                                       follow: { CockpitView.follow($0, in: ui, model: model) })
        defer {
            router.detach(attachment)
            model.agentsSession.cancelLinkFollow()
        }
        model.runs = try Run.list(json: Data("""
        {"runs":[
          {"id":"\(savedRunID)","project":"Saved","path":"/saved","task":"t","client":"claude","coordinator_id":"w","status":"running"},
          {"id":"\(linkedRunID)","project":"Linked","path":"/linked","task":"t","client":"claude","coordinator_id":"w","status":"running"}
        ]}
        """.utf8))
        model.connection = .online
        #expect(await NetworkPagesTests.eventually { ui.shellPlace == LiveShell.wall && model.selected?.id == linkedRunID })
        #expect(router.waitingLink == nil && defaults.string(forKey: "selectedRun") == linkedRunID)

        #expect(router.open(links: [projectURL]))
        let projectPlace = LiveShell.project(projectID)
        #expect(await NetworkPagesTests.eventually { ui.shellPlace == projectPlace })
        #expect(model.projects == [project])
        #expect(!router.open(links: [malformedURL]))
        #expect(model.notice == nil && ui.shellPlace == projectPlace)

        model.readProjects = { throw ServiceStatusError(status: 404, message: "No project catalog") }
        await model.refreshProjects()
        #expect(router.open(links: [missingURL]))
        let missing = CommanderLink.project(missingProjectID)
        #expect(await NetworkPagesTests.eventually {
            model.notice == "Couldn’t open the link. \(missing.subject) isn’t on this Mac."
        })
        #expect(ui.shellPlace == projectPlace && model.selectedID == linkedRunID)
        #expect(defaults.string(forKey: "selectedRun") == linkedRunID)

        let next = CockpitModel(endpoint: endpoint, selectionDefaults: defaults)
        next.runs = model.runs
        #expect(next.selected?.id == linkedRunID)
    }

    @Test func reportsAnExactTargetOrTheExistingServiceName() async throws {
        let model = CockpitModel()
        model.runs = try runs()
        let session = model.agentsSession
        let found = await withCheckedContinuation { result in
            session.follow(.run("r-first")) { result.resume(returning: $0) }
        }
        #expect(found == AgentsWindowSession.LinkResult.found(.run("r-first")))

        let missing = await withCheckedContinuation { result in
            session.follow(.run("R-first"), limit: .zero) { result.resume(returning: $0) }
        }
        #expect(missing == AgentsWindowSession.LinkResult.missing(.run("R-first"), serviceName: model.serviceName))
    }

    @Test func cancellingAnInFlightCompatibilityLookupDropsItsLateCatalogResult() async {
        let model = CockpitModel()
        let read = DeferredCatalogRead()
        model.connection = .online
        model.readProjects = { await read.load() }
        let lookup = Task { await model.awaitTarget(of: .project(Self.linkedProject.id)) }

        await read.waitForStart()
        lookup.cancel()
        await read.finish(with: [Self.linkedProject])

        #expect(await lookup.value == false)
        #expect(model.projects.isEmpty)
        #expect(model.projectCatalog == .unknown)
    }

    @Test func anAlreadyCancelledCatalogRefreshDoesNotRead() async {
        let model = CockpitModel()
        let reads = CatalogReadCount()
        let project = Self.linkedProject
        model.readProjects = {
            _ = await reads.next()
            return [project]
        }

        let refresh = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            await model.refreshProjects()
        }
        await refresh.value

        #expect(await reads.count == 0)
        #expect(model.projects.isEmpty)
        #expect(model.projectCatalog == .unknown)
    }

    @Test func anAlreadyCancelledCatalogRefreshDoesNotQueueAnotherRead() async {
        let model = CockpitModel()
        let read = DeferredCatalogRead()
        let reads = CatalogReadCount()
        model.readProjects = {
            if await reads.next() == 1 { return await read.load() }
            return []
        }
        let active = Task { await model.refreshProjects() }
        await read.waitForStart()

        let cancelled = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            await model.refreshProjects()
        }
        await cancelled.value
        await read.finish(with: [Self.linkedProject])
        await active.value

        #expect(await reads.count == 1)
        #expect(model.projects == [Self.linkedProject])
    }

    @Test func cancellingOneWindowsLinkLeavesTheOtherWindowsLookupActive() async {
        let first = CockpitModel()
        let second = CockpitModel()
        let firstRead = DeferredCatalogRead()
        let secondRead = DeferredCatalogRead()
        first.connection = .online
        second.connection = .online
        first.readProjects = { await firstRead.load() }
        second.readProjects = { await secondRead.load() }
        let link = CommanderLink.project(Self.linkedProject.id)

        await confirmation(expectedCount: 0) { closedWindow in
            first.agentsSession.follow(link) { _ in closedWindow() }
            let result = Task {
                await withCheckedContinuation { completion in
                    second.agentsSession.follow(link) { completion.resume(returning: $0) }
                }
            }
            await firstRead.waitForStart()
            await secondRead.waitForStart()

            first.agentsSession.cancelLinkFollow()
            await firstRead.finish(with: [Self.linkedProject])
            await secondRead.finish(with: [Self.linkedProject])

            #expect(await result.value == AgentsWindowSession.LinkResult.found(link))
            #expect(first.projects.isEmpty)
            #expect(second.projects == [Self.linkedProject])
        }
    }

    @Test func anInFlightLookupUsesTheNewServiceAfterAHostSwitch() async {
        let model = CockpitModel()
        let read = DeferredCatalogRead()
        model.connection = .online
        model.readProjects = { await read.load() }
        let link = CommanderLink.project(Self.linkedProject.id)
        let received = Task {
            await withCheckedContinuation { result in
                model.agentsSession.follow(link) { result.resume(returning: $0) }
            }
        }

        await read.waitForStart()
        model.hosts.serviceChanged()
        model.connection = .online
        await read.finish(with: [Project(id: Self.linkedProject.id, path: "/old", name: "Old")])
        await read.waitForStart()
        #expect(model.projects.isEmpty)
        await read.finish(with: [Self.linkedProject])

        #expect(await received.value == AgentsWindowSession.LinkResult.found(link))
        #expect(model.projects == [Self.linkedProject])
    }

    @Test(arguments: [false, true])
    func lateProjectLookupCannotReportAfterCloseOrSupersession(supersede: Bool) async throws {
        let model = CockpitModel()
        let read = DeferredCatalogRead()
        model.connection = .online
        model.runs = try runs()
        model.readProjects = { await read.load() }
        let session = model.agentsSession
        let project = CommanderLink.project(Self.linkedProject.id)

        await confirmation(expectedCount: 0) { staleResult in
            session.follow(project) { _ in staleResult() }
            await read.waitForStart()

            if supersede {
                let result = await withCheckedContinuation { result in
                    session.follow(.run("r-last")) { result.resume(returning: $0) }
                }
                #expect(result == AgentsWindowSession.LinkResult.found(.run("r-last")))
            } else {
                session.cancelLinkFollow()
            }

            // Queue a separate reader while the old read is blocked. It must get its own
            // result after the cancelled read returns, with no old link result delivered.
            let freshRead = DeferredCatalogRead()
            model.readProjects = { await freshRead.load() }
            await model.refreshProjects()
            await read.finish(with: [Self.linkedProject])
            await freshRead.waitForStart()
            #expect(model.projects.isEmpty)
            await freshRead.finish(with: [])
        }
    }
}

private actor CatalogReadCount {
    private(set) var count = 0

    func next() -> Int {
        count += 1
        return count
    }
}

/// A catalog response that stays suspended through task cancellation.
private actor DeferredCatalogRead {
    private var result: CheckedContinuation<[Project], Never>?
    private var started: CheckedContinuation<Void, Never>?

    func load() async -> [Project] {
        await withCheckedContinuation { continuation in
            result = continuation
            started?.resume()
            started = nil
        }
    }

    func waitForStart() async {
        guard result == nil else { return }
        await withCheckedContinuation { started = $0 }
    }

    func finish(with projects: [Project]) {
        result?.resume(returning: projects)
        result = nil
    }
}
