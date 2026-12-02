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
        let first = CommanderWindowServices(selectionDefaults: defaults)
        let second = CommanderWindowServices(selectionDefaults: defaults)
        first.agents.runs = try runs()
        second.agents.runs = first.agents.runs

        first.agents.select("r-last")
        #expect(first.agents.agentsSession.selectedID == "r-last")
        #expect(first.agents.selected?.id == "r-last")
        #expect(second.agents.selected?.id == "r-first")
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
        let model = CommanderWindowServices(endpoint: endpoint, selectionDefaults: defaults)
        let agents = model.agents
        let ui = CockpitPresentationState()
        ui.shellPlace = LiveShell.settings
        let project = Project(id: projectID, path: "/linked", name: "Linked")
        agents.readProjects = { [project] }
        let router = CommanderWindowRouter(present: {})

        #expect(SystemPlugins.openWindowLinks([runURL], in: router))
        #expect(router.waitingLink == runURL && ui.shellPlace == LiveShell.settings)
        #expect(agents.selectedID == savedRunID)

        let attachment = router.attach({ _ in Issue.record("An Agents link should reach the follow handler") },
                                       follow: { SystemPlugins.followWindowLink($0, in: ui, model: model) })
        defer {
            router.detach(attachment)
            agents.agentsSession.cancelLinkFollow()
        }
        agents.runs = try Run.list(json: Data("""
        {"runs":[
          {"id":"\(savedRunID)","project":"Saved","path":"/saved","task":"t","client":"claude","coordinator_id":"w","status":"running"},
          {"id":"\(linkedRunID)","project":"Linked","path":"/linked","task":"t","client":"claude","coordinator_id":"w","status":"running"}
        ]}
        """.utf8))
        model.service.state = .online
        #expect(await NetworkPagesTests.eventually { ui.shellPlace == LiveShell.wall && agents.selected?.id == linkedRunID })
        #expect(router.waitingLink == nil && defaults.string(forKey: "selectedRun") == linkedRunID)

        #expect(SystemPlugins.openWindowLinks([projectURL], in: router))
        let projectPlace = LiveShell.project(projectID)
        #expect(await NetworkPagesTests.eventually { ui.shellPlace == projectPlace })
        #expect(agents.projects == [project])
        #expect(!SystemPlugins.openWindowLinks([malformedURL], in: router))
        #expect(agents.notice == nil && ui.shellPlace == projectPlace)

        agents.readProjects = { throw ServiceStatusError(status: 404, message: "No project catalog") }
        await agents.refreshProjects()
        #expect(SystemPlugins.openWindowLinks([missingURL], in: router))
        let missing = CommanderLink.project(missingProjectID)
        #expect(await NetworkPagesTests.eventually {
            agents.notice == "Couldn’t open the link. \(missing.subject) isn’t on this Mac."
        })
        #expect(ui.shellPlace == projectPlace && agents.selectedID == linkedRunID)
        #expect(defaults.string(forKey: "selectedRun") == linkedRunID)

        let next = CommanderWindowServices(endpoint: endpoint, selectionDefaults: defaults)
        next.agents.runs = agents.runs
        #expect(next.agents.selected?.id == linkedRunID)
    }

    @Test func reportsAnExactTargetOrTheExistingServiceName() async throws {
        let model = CommanderWindowServices()
        model.agents.runs = try runs()
        let session = model.agents.agentsSession
        let found = await withCheckedContinuation { result in
            session.follow(.run("r-first")) { result.resume(returning: $0) }
        }
        #expect(found == AgentsWindowSession.LinkResult.found(.run("r-first")))

        let missing = await withCheckedContinuation { result in
            session.follow(.run("R-first"), limit: .zero) { result.resume(returning: $0) }
        }
        #expect(missing == AgentsWindowSession.LinkResult.missing(.run("R-first"), serviceName: model.agents.serviceName))
    }

    @Test func cancellingAnInFlightCompatibilityLookupDropsItsLateCatalogResult() async {
        let model = CommanderWindowServices()
        let read = DeferredCatalogRead()
        model.service.state = .online
        model.agents.readProjects = { await read.load() }
        let lookup = Task { await model.agents.awaitTarget(of: .project(Self.linkedProject.id)) }

        await read.waitForStart()
        lookup.cancel()
        await read.finish(with: [Self.linkedProject])

        #expect(await lookup.value == false)
        #expect(model.agents.projects.isEmpty)
        #expect(model.agents.projectCatalog == .unknown)
    }

    @Test func anAlreadyCancelledCatalogRefreshDoesNotRead() async {
        let model = CommanderWindowServices()
        let reads = CatalogReadCount()
        let project = Self.linkedProject
        model.agents.readProjects = {
            _ = await reads.next()
            return [project]
        }

        let refresh = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            await model.agents.refreshProjects()
        }
        await refresh.value

        #expect(await reads.count == 0)
        #expect(model.agents.projects.isEmpty)
        #expect(model.agents.projectCatalog == .unknown)
    }

    @Test func anAlreadyCancelledCatalogRefreshDoesNotQueueAnotherRead() async {
        let model = CommanderWindowServices()
        let read = DeferredCatalogRead()
        let reads = CatalogReadCount()
        model.agents.readProjects = {
            if await reads.next() == 1 { return await read.load() }
            return []
        }
        let active = Task { await model.agents.refreshProjects() }
        await read.waitForStart()

        let cancelled = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            await model.agents.refreshProjects()
        }
        await cancelled.value
        await read.finish(with: [Self.linkedProject])
        await active.value

        #expect(await reads.count == 1)
        #expect(model.agents.projects == [Self.linkedProject])
    }

    @Test func cancellingOneWindowsLinkLeavesTheOtherWindowsLookupActive() async {
        let first = CommanderWindowServices()
        let second = CommanderWindowServices()
        let firstRead = DeferredCatalogRead()
        let secondRead = DeferredCatalogRead()
        first.service.state = .online
        second.service.state = .online
        first.agents.readProjects = { await firstRead.load() }
        second.agents.readProjects = { await secondRead.load() }
        let link = CommanderLink.project(Self.linkedProject.id)

        await confirmation(expectedCount: 0) { closedWindow in
            first.agents.agentsSession.follow(link) { _ in closedWindow() }
            let result = Task {
                await withCheckedContinuation { completion in
                    second.agents.agentsSession.follow(link) { completion.resume(returning: $0) }
                }
            }
            await firstRead.waitForStart()
            await secondRead.waitForStart()

            first.agents.agentsSession.cancelLinkFollow()
            await firstRead.finish(with: [Self.linkedProject])
            await secondRead.finish(with: [Self.linkedProject])

            #expect(await result.value == AgentsWindowSession.LinkResult.found(link))
            #expect(first.agents.projects.isEmpty)
            #expect(second.agents.projects == [Self.linkedProject])
        }
    }

    @Test func anInFlightLookupUsesTheNewServiceAfterAHostSwitch() async {
        let model = CommanderWindowServices()
        let read = DeferredCatalogRead()
        model.service.state = .online
        model.agents.readProjects = { await read.load() }
        let link = CommanderLink.project(Self.linkedProject.id)
        let received = Task {
            await withCheckedContinuation { result in
                model.agents.agentsSession.follow(link) { result.resume(returning: $0) }
            }
        }

        await read.waitForStart()
        model.hosts.serviceChanged()
        model.service.state = .online
        await read.finish(with: [Project(id: Self.linkedProject.id, path: "/old", name: "Old")])
        await read.waitForStart()
        #expect(model.agents.projects.isEmpty)
        await read.finish(with: [Self.linkedProject])

        #expect(await received.value == AgentsWindowSession.LinkResult.found(link))
        #expect(model.agents.projects == [Self.linkedProject])
    }

    @Test(arguments: [false, true])
    func lateProjectLookupCannotReportAfterCloseOrSupersession(supersede: Bool) async throws {
        let model = CommanderWindowServices()
        let read = DeferredCatalogRead()
        model.service.state = .online
        model.agents.runs = try runs()
        model.agents.readProjects = { await read.load() }
        let session = model.agents.agentsSession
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
            model.agents.readProjects = { await freshRead.load() }
            await model.agents.refreshProjects()
            await read.finish(with: [Self.linkedProject])
            await freshRead.waitForStart()
            #expect(model.agents.projects.isEmpty)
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
