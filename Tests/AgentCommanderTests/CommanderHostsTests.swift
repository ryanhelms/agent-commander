import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Headless Commander hosts: the list and event contracts of `agentctl host`, the hosts model's
// connection states, and that the selected host's socket reaches every client path. No test here
// starts agentctl, SSH or the app.

/// A connect process the test drives: it yields the events and records that it was stopped.
private final class FakeConnect: @unchecked Sendable {
    private let lock = NSLock()
    private var continuations: [String: AsyncStream<HostConnectEvent>.Continuation] = [:]
    private var stoppedHosts: [String] = []
    private var openedHosts: [String] = []

    var stopped: [String] { lock.withLock { stoppedHosts } }
    var opened: [String] { lock.withLock { openedHosts } }

    func open(_ destination: String) -> HostConnection {
        let (events, continuation) = AsyncStream<HostConnectEvent>.makeStream()
        lock.withLock {
            continuations[destination] = continuation
            openedHosts.append(destination)
        }
        return HostConnection(events: events, stop: { [weak self] in
            self?.lock.withLock { self?.stoppedHosts.append(destination) }
            continuation.finish()
        })
    }

    func send(_ line: String, to destination: String) {
        guard let event = HostConnectEvent(line: line) else { return }
        _ = lock.withLock { continuations[destination] }?.yield(event)
    }

    func exit(_ destination: String) { lock.withLock { continuations[destination] }?.finish() }
}

/// A Unix socket that records each request and can hold its reply until the test switches hosts.
private final class RecordingSocket: @unchecked Sendable {
    let path: String
    private let descriptor: Int32
    private let lock = NSLock()
    private var seen: [String] = []

    var requests: [String] { lock.withLock { seen } }
    var paths: [String] { requests.compactMap { $0.split(separator: " ").dropFirst().first.map(String.init) } }

    init(response: @escaping @Sendable (String) -> String? = { _ in
        "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    }) throws {
        path = NSTemporaryDirectory() + "ach-\(getpid())-\(UInt32.random(in: 0..<999_999)).sock"
        let listener = socket(AF_UNIX, SOCK_STREAM, 0)
        descriptor = listener
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        let capacity = MemoryLayout.size(ofValue: address.sun_path)
        try #require(path.utf8.count < capacity)
        withUnsafeMutableBytes(of: &address.sun_path) { buffer in
            buffer.copyBytes(from: path.utf8)
        }
        let bound = withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { bind(listener, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
        }
        guard bound == 0 && listen(listener, 16) == 0 else {
            let error = POSIXError(.init(rawValue: errno) ?? .EIO)
            close(listener)
            if bound == 0 { unlink(path) }
            throw error
        }
        Thread.detachNewThread { [weak self] in
            while true {
                let client = accept(listener, nil, nil)
                guard client >= 0 else { return }
                var head = [UInt8]()
                var byte = [UInt8](repeating: 0, count: 1024)
                while !String(decoding: head, as: UTF8.self).contains("\r\n\r\n") {
                    let count = read(client, &byte, byte.count)
                    guard count > 0 else { break }
                    head.append(contentsOf: byte[0..<count])
                }
                let line = String(decoding: head, as: UTF8.self).split(separator: "\r\n").first.map(String.init) ?? ""
                if !line.isEmpty { self?.lock.withLock { self?.seen.append(line) } }
                if let reply = response(line) {
                    var enabled: Int32 = 1
                    setsockopt(client, SOL_SOCKET, SO_NOSIGPIPE, &enabled, socklen_t(MemoryLayout<Int32>.size))
                    _ = reply.withCString { write(client, $0, strlen($0)) }
                }
                close(client)
            }
        }
    }

    deinit {
        shutdown(descriptor, SHUT_RDWR)
        close(descriptor)
        unlink(path)
    }
}

@MainActor @Suite struct CommanderHostsTests {
    static let listJSON = """
    [{"destination":"acx-headless","options":["-F","/path"],"version":"v0.0.6-test.1","api":1,"updated":"2026-11-26T18:05:25Z"}]
    """
    static let ready = #"{"event":"ready","destination":"acx-headless","socket":"/tmp/hosts/7904df2629a0.sock","version":"v0.0.6-test.1","api":1}"#
    static let disconnected = #"{"event":"disconnected","destination":"acx-headless","detail":"ssh: connection reset"}"#
    static let failed = #"{"event":"failed","destination":"acx-headless","detail":"host API 2 is newer than this app's API 1"}"#

    private static let runJSON = #"{"id":"r-created","project":"Project","path":"/project","task":"t","client":"claude","coordinator_id":"w","status":"running"}"#

    private nonisolated static func ok(_ body: String) -> String {
        "HTTP/1.1 200 OK\r\nContent-Length: \(body.utf8.count)\r\nConnection: close\r\n\r\n\(body)"
    }

    /// Waits for the model's listener to take what the fake sent.
    static func settle(_ condition: @MainActor () -> Bool) async {
        for _ in 0..<400 where !condition() { try? await Task.sleep(for: .milliseconds(5)) }
    }

    fileprivate static func model(hosts: [CommanderHost] = [CommanderHost(destination: "acx-headless", version: "v0.0.6-test.1", api: 1)])
        -> (CommanderHostsModel, FakeConnect, ServiceEndpoint) {
        let fake = FakeConnect()
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/local.sock"])
        let model = CommanderHostsModel(endpoint: endpoint,
                                        service: CommanderHostsService(list: { hosts }, connect: { fake.open($0) }))
        return (model, fake, endpoint)
    }

    // MARK: The agentctl contract

    @Test func readsTheHostList() throws {
        let hosts = try CommanderHost.list(json: Data(Self.listJSON.utf8))
        #expect(hosts == [CommanderHost(destination: "acx-headless", options: ["-F", "/path"], version: "v0.0.6-test.1",
                                        api: 1, updated: "2026-11-26T18:05:25Z")])
        #expect(try CommanderHost.list(json: Data("[]\n".utf8)).isEmpty)
        #expect(try CommanderHost.list(json: Data()).isEmpty)
        #expect(try CommanderHost.list(json: Data("null".utf8)).isEmpty)
        // A host deployed by an older agentctl has only its destination.
        #expect(try CommanderHost.list(json: Data(#"[{"destination":"lab-02"}]"#.utf8)) == [CommanderHost(destination: "lab-02")])
        #expect(throws: (any Error).self) { try CommanderHost.list(json: Data("not json".utf8)) }
    }

    @Test func readsEachConnectEvent() {
        #expect(HostConnectEvent(line: Self.ready) == .ready(destination: "acx-headless", socket: "/tmp/hosts/7904df2629a0.sock",
                                                             version: "v0.0.6-test.1", api: 1))
        #expect(HostConnectEvent(line: Self.disconnected) == .disconnected(destination: "acx-headless", detail: "ssh: connection reset"))
        #expect(HostConnectEvent(line: Self.failed)
                == .failed(destination: "acx-headless", detail: "host API 2 is newer than this app's API 1"))
        // Anything else on stdout is not an event: a blank line, prose, an event not known yet, a ready with no socket.
        for line in ["", "  ", "connecting…", #"{"event":"progress","destination":"x"}"#, #"{"event":"ready","destination":"x"}"#] {
            #expect(HostConnectEvent(line: line) == nil)
        }
    }

    // MARK: The hosts model

    @Test func thisMacIsFirstAndInUseUntilAHostAnswers() async {
        let (model, fake, endpoint) = Self.model()
        await model.refresh()
        var entries = model.entries()
        #expect(entries.map(\.name) == ["This Mac", "acx-headless"])
        #expect(entries[0].isInUse && entries[0].state == .connected)
        #expect(entries[1].state == .idle && entries[1].kind == "Headless · v0.0.6-test.1")

        var changes = 0
        model.serviceChanged = { changes += 1 }
        model.use("acx-headless")
        entries = model.entries()
        #expect(entries[1].state == .connecting && !entries[1].isInUse)
        // Nothing moves until the forwarded socket answers.
        #expect(entries[0].isInUse && endpoint.socket == "/tmp/local.sock" && changes == 0)
        #expect(fake.opened == ["acx-headless"])
    }

    @Test func followsReadyDisconnectedReady() async {
        let (model, fake, endpoint) = Self.model()
        await model.refresh()
        var changes = 0, interrupted: [String] = [], resumed = 0
        model.serviceChanged = { changes += 1 }
        model.serviceInterrupted = { interrupted.append($0) }
        model.serviceResumed = { resumed += 1 }
        model.use("acx-headless")

        fake.send(Self.ready, to: "acx-headless")
        await Self.settle { model.inUse != nil }
        // The first answer moves the endpoint. It is not a resumed connection.
        #expect(interrupted.isEmpty && resumed == 0)
        #expect(model.link == .connected(version: "v0.0.6-test.1"))
        #expect(endpoint.remote == ServiceEndpoint.Remote(destination: "acx-headless", socket: "/tmp/hosts/7904df2629a0.sock"))
        #expect(changes == 1)
        #expect(model.entries().map(\.isInUse) == [false, true])
        #expect(model.entries()[0].state == .idle)

        fake.send(Self.disconnected, to: "acx-headless")
        await Self.settle { model.link == .disconnected(detail: "ssh: connection reset") }
        let dropped = model.entries()[1]
        #expect(dropped.state == .disconnected && dropped.detail == "ssh: connection reset" && dropped.isInUse)
        // agentctl is retrying: the app stays on the host's socket and nothing restarts.
        #expect(endpoint.socket == "/tmp/hosts/7904df2629a0.sock" && changes == 1)
        // The window is told at once that the service in use is unreachable.
        #expect(interrupted == ["acx-headless"] && resumed == 0)

        fake.send(Self.ready, to: "acx-headless")
        await Self.settle { model.link == .connected(version: "v0.0.6-test.1") }
        #expect(model.entries()[1].state == .connected && model.entries()[1].detail == nil)
        #expect(changes == 1 && fake.stopped.isEmpty)
        // The same socket answers again: the window is told once, so both streams start again.
        #expect(resumed == 1)

        // Back to this Mac: the process is ended and the local socket is used again.
        model.use(nil)
        #expect(fake.stopped == ["acx-headless"])
        #expect(endpoint.remote == nil && endpoint.socket == "/tmp/local.sock" && changes == 2)
        #expect(model.entries().map(\.isInUse) == [true, false])
        #expect(model.entries()[1].state == .idle)
    }

    @Test func aFailedHostShowsItsDetailAndTheAppStaysOnThisMac() async {
        let (model, fake, endpoint) = Self.model()
        await model.refresh()
        var changes = 0
        model.serviceChanged = { changes += 1 }
        model.use("acx-headless")
        fake.send(Self.failed, to: "acx-headless")
        fake.exit("acx-headless")
        await Self.settle { model.link == .failed(detail: "host API 2 is newer than this app's API 1") }

        let entries = model.entries()
        #expect(entries[1].state == .failed && entries[1].detail == "host API 2 is newer than this app's API 1")
        #expect(entries[0].isInUse && endpoint.remote == nil && changes == 0)
        #expect(fake.stopped == ["acx-headless"])

        // Trying again clears the old failure and opens a new connection.
        model.use("acx-headless")
        #expect(model.entries()[1].state == .connecting && model.entries()[1].detail == nil)
        #expect(fake.opened == ["acx-headless", "acx-headless"])
    }

    @Test func aFailureAfterReadyReturnsToThisMac() async {
        let (model, fake, endpoint) = Self.model()
        var changes = 0
        model.serviceChanged = { changes += 1 }
        model.use("acx-headless")
        fake.send(Self.ready, to: "acx-headless")
        await Self.settle { model.inUse != nil }
        // The process exits without saying why.
        fake.exit("acx-headless")
        await Self.settle { model.inUse == nil }
        #expect(model.link == .failed(detail: "The connection to acx-headless ended."))
        #expect(endpoint.remote == nil && changes == 2)
        // The host is no longer listed, and keeps its row while it is the one chosen.
        #expect(model.entries().map(\.name) == ["This Mac", "acx-headless"])
    }

    @Test func eventsOfAConnectionThatWasLeftAreIgnored() async {
        let (model, fake, endpoint) = Self.model(hosts: [CommanderHost(destination: "a"), CommanderHost(destination: "b")])
        await model.refresh()
        model.use("a")
        model.use("b")
        #expect(fake.stopped == ["a"])
        fake.send(#"{"event":"ready","destination":"b","socket":"/tmp/b.sock"}"#, to: "b")
        await Self.settle { model.inUse == "b" }
        #expect(endpoint.socket == "/tmp/b.sock")
        #expect(model.entries().map(\.state) == [.idle, .idle, .connected])
    }

    @Test func aListThatCannotBeReadKeepsThisMac() async {
        let model = CommanderHostsModel(endpoint: ServiceEndpoint(environment: [:]),
                                        service: CommanderHostsService(list: { throw ServiceError.offline("no agentctl") },
                                                                       connect: { _ in HostConnection(events: AsyncStream { $0.finish() }, stop: {}) }))
        await model.refresh()
        #expect(model.listError == "no agentctl")
        #expect(model.entries().map(\.name) == ["This Mac"])
    }

    // MARK: The selected socket reaches every client path

    @Test func theEndpointNamesTheSocketForEveryChild() {
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_HOME": "/tmp/home"])
        #expect(endpoint.socket == "/tmp/home/service.sock")
        #expect(endpoint.agentctlEnvironment(from: ["AC_SOCKET": "/tmp/alias.sock"]) == ["AC_SOCKET": "/tmp/alias.sock"])

        let host = ServiceEndpoint.Remote(destination: "acx-headless", socket: "/tmp/hosts/x.sock")
        let moved = endpoint.select(host), movedAgain = endpoint.select(host)
        #expect(moved && !movedAgain)
        #expect(endpoint.socket == "/tmp/hosts/x.sock")
        // agentctl reads only the full name, and the host's socket replaces any local setting.
        #expect(endpoint.agentctlEnvironment(from: ["AC_SOCKET": "/tmp/alias.sock", "AGENT_COMMANDER_SOCKET": "/tmp/local.sock"])
                == ["AGENT_COMMANDER_SOCKET": "/tmp/hosts/x.sock"])
        // The native terminal's agentctl attaches to the selected host's worker.
        let terminal = NativeTerminalLaunch.environment(from: ["AGENT_COMMANDER_SOCKET": "/tmp/local.sock"], endpoint: endpoint)
        #expect(terminal.contains("AGENT_COMMANDER_SOCKET=/tmp/hosts/x.sock"))
        #expect(!terminal.contains("AGENT_COMMANDER_SOCKET=/tmp/local.sock"))

        let back = endpoint.select(nil)
        #expect(back)
        #expect(NativeTerminalLaunch.environment(from: ["AGENT_COMMANDER_SOCKET": "/tmp/local.sock"], endpoint: endpoint)
            .contains("AGENT_COMMANDER_SOCKET=/tmp/local.sock"))
    }

    @Test func everyRequestAndStreamGoesToTheSelectedSocket() async throws {
        let local = try RecordingSocket(), remote = try RecordingSocket()
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": local.path])
        let client = ServiceClient(environment: ["AGENT_COMMANDER_CLI": "/usr/bin/false"], endpoint: endpoint)

        func exercise() async {
            _ = try? await client.runs()
            _ = try? await client.workerHistory("w-1", source: .live)
            _ = try? await client.elicitations("w-1")
            _ = try? await client.stop(runID: "r-1", expecting: endpoint.selection)
            do { for try await _ in await client.watchRuns() {} } catch {}
            do { for try await _ in client.watchAdapterUpdates() {} } catch {}
        }
        func kinds(_ socket: RecordingSocket) -> Set<String> {
            Set(socket.paths.map { String($0.split(separator: "?").first ?? "") })
        }
        let all: Set<String> = ["/v1/runs", "/v1/workers/w-1/history", "/v1/workers/w-1/elicitations", "/v1/runs/r-1/stop",
                                "/v1/ag-ui/events", "/v1/catalog/notices/events"]

        await exercise()
        #expect(kinds(local) == all)
        #expect(remote.paths.isEmpty)

        let before = local.paths.count
        endpoint.select(.init(destination: "acx-headless", socket: remote.path))
        #expect(client.currentSocket == remote.path)
        await exercise()
        #expect(kinds(remote) == all)
        #expect(local.paths.count == before)
        // A host's service is never started from this Mac.
        await #expect(throws: ServiceError.self) { try await client.startService(expecting: endpoint.selection) }
    }

    @Test(arguments: [false, true])
    func elicitationReplyDispatchRejectsAStaleSelection(returnToOriginal: Bool) async {
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/dev/null/local.sock"])
        let client = ServiceClient(endpoint: endpoint)
        let selection = client.endpointSelection
        endpoint.select(.init(destination: "fixture", socket: "/dev/null/remote.sock"))
        if returnToOriginal {
            endpoint.select(nil)
            #expect(client.endpointSelection.socket == selection.socket)
        }

        let body = ElicitationReply.body(action: .decline, content: nil)
        await #expect(throws: CancellationError.self) {
            try await client.replyToElicitation("w-1", id: "e-1", body: body, expecting: selection)
        }
    }

    @Test func elicitationReplyDispatchUsesTheUnchangedSelectionAndReportsRefusals() async throws {
        let remote = try RecordingSocket { line in
            if line.contains("/withdrawn/reply") {
                let body = #"{"error":"Withdrawn"}"#
                return "HTTP/1.1 409 Conflict\r\nContent-Length: \(body.utf8.count)\r\nConnection: close\r\n\r\n\(body)"
            }
            return Self.ok("{}")
        }
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/dev/null/local.sock"])
        let host = ServiceEndpoint.Remote(destination: "fixture", socket: remote.path)
        endpoint.select(host)
        let client = ServiceClient(endpoint: endpoint)
        let selection = client.endpointSelection
        endpoint.select(host)

        let body = ElicitationReply.body(action: .decline, content: nil)
        try await client.replyToElicitation("w 1", id: "e/2", body: body, expecting: selection)
        await #expect(throws: ServiceStatusError(status: 409, message: "Withdrawn")) {
            try await client.replyToElicitation("w 1", id: "withdrawn", body: body, expecting: selection)
        }
        #expect(remote.requests == ["POST /v1/workers/w%201/elicitations/e%2F2/reply HTTP/1.1",
                                    "POST /v1/workers/w%201/elicitations/withdrawn/reply HTTP/1.1"])
    }

    // MARK: A dropped connection and the event streams

    /// A script standing in for `agentctl host connect`: it says `ready`, then stays quiet.
    private static func quietAgentctl() throws -> URL {
        let url = URL(fileURLWithPath: NSTemporaryDirectory()).appending(path: "ach-quiet-\(getpid())-\(UInt32.random(in: 0..<999_999)).sh")
        try "#!/bin/sh\necho '\(ready)'\nexec sleep 30\n".write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    /// The defect: the connect child was read with `FileHandle.bytes`, which reads every handle in
    /// the process through one shared actor. While agentctl was quiet after `ready`, nothing
    /// reached any other reader, so the event streams of the reconnected host never delivered.
    @Test func aQuietConnectChildHoldsUpNoOtherReader() async throws {
        let script = try Self.quietAgentctl()
        defer { try? FileManager.default.removeItem(at: script) }
        let connection = CommanderHostsService.live(agentctl: script, environment: [:]).connect("acx-headless")
        defer { connection.stop() }
        var events = connection.events.makeAsyncIterator()
        let first = await events.next()
        #expect(first == HostConnectEvent(line: Self.ready))

        // agentctl now waits, with its output open. Another handle read the system's way, as the
        // event streams were, and one read the app's way must both still deliver.
        let system = Pipe(), own = Pipe()
        let arrived = Task.detached { () -> [UInt8] in
            var got: [UInt8] = []
            for try await byte in system.fileHandleForReading.bytes { got.append(byte) }
            for await chunk in own.fileHandleForReading.ownChunks { got.append(contentsOf: chunk) }
            return got
        }
        // Give the connect child's reader time to be waiting on its quiet handle.
        try await Task.sleep(for: .milliseconds(200))
        try system.fileHandleForWriting.write(contentsOf: Data("a".utf8))
        try system.fileHandleForWriting.close()
        try own.fileHandleForWriting.write(contentsOf: Data("b".utf8))
        try own.fileHandleForWriting.close()
        let deadline = Task.detached { () -> [UInt8]? in
            try? await Task.sleep(for: .seconds(5))
            return nil
        }
        let result = await withTaskGroup(of: [UInt8]?.self) { group in
            group.addTask { try? await arrived.value }
            group.addTask { await deadline.value }
            let winner = await group.next() ?? nil
            arrived.cancel()
            deadline.cancel()
            return winner
        }
        #expect(result == Array("ab".utf8), "a quiet connect child must not hold up another reader")
    }

    @Test func linesAreReadAcrossChunksAndAtTheEnd() async {
        var buffer = LineBuffer()
        #expect(buffer.take(Data("{\"event\":\"rea".utf8)).isEmpty)
        #expect(buffer.take(Data("dy\"}\n{\"event\":\"failed\"}\nrest".utf8)) == [#"{"event":"ready"}"#, #"{"event":"failed"}"#])
        #expect(buffer.rest() == "rest" && buffer.rest() == nil)

        let pipe = Pipe()
        let lines = pipe.fileHandleForReading.ownLines
        try? pipe.fileHandleForWriting.write(contentsOf: Data("one\ntwo\nthree".utf8))
        try? pipe.fileHandleForWriting.close()
        var read: [String] = []
        for await line in lines { read.append(line) }
        #expect(read == ["one", "two", "three"])
    }

    @Test func aDropKeepsTheWorkspaceUntilAServiceSwitch() async {
        let fake = FakeConnect()
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/local.sock"])
        let model = CommanderWindowServices(endpoint: endpoint, hostsService: .init(list: { [] }, connect: { fake.open($0) }))
        let service = model.service
        let agents = model.agents
        let hosts = model.hosts
        let run = Run(id: "remote-run", project: "Remote", path: "/remote", task: "", client: "claude",
                      coordinatorID: "", status: "running", workers: nil, requests: nil)
        let project = Project(id: "remote-project", path: "/remote", name: "Remote")

        hosts.use("acx-headless")
        fake.send(Self.ready, to: "acx-headless")
        await Self.settle { service.host == "acx-headless" }
        #expect(service.generation == 1)
        #expect(service.writer.currentSocket == service.reader.currentSocket)
        #expect(service.reader.currentSocket == "/tmp/hosts/7904df2629a0.sock")

        service.markOnline()
        agents.runs = [run]
        agents.readProjects = { [project] }
        await agents.refreshProjects()
        agents.notice = "Remote notice"

        fake.send(Self.disconnected, to: "acx-headless")
        await Self.settle { hosts.link == .disconnected(detail: "ssh: connection reset") }
        service.reportFailure("Generic stream failure")
        #expect(service.state == .offline("The connection to acx-headless dropped. Reconnecting."))
        #expect(service.generation == 1)
        #expect(agents.runs == [run] && agents.projects == [project])

        fake.send(Self.ready, to: "acx-headless")
        await Self.settle { service.generation == 2 }
        #expect(service.state == .connecting)
        #expect(agents.runs == [run] && agents.projects == [project] && agents.notice == "Remote notice")

        hosts.use(nil)
        #expect(service.generation == 3 && service.host == nil)
        #expect(service.writer.currentSocket == "/tmp/local.sock" && service.reader.currentSocket == "/tmp/local.sock")
        #expect(agents.runs.isEmpty && agents.projects.isEmpty && agents.notice == nil)
        #expect(agents.projectCatalog == .unknown)
    }

    @Test(arguments: [false, true], [false, true])
    func gatedCreateCompletesOnlyForTheSameHost(inProject: Bool, resumes: Bool) async throws {
        let gate = DispatchSemaphore(value: 0)
        let response = Self.ok(Self.runJSON)
        let old = try RecordingSocket { _ in
            guard gate.wait(timeout: .now() + 5) == .success else { return nil }
            return response
        }
        defer { gate.signal() }
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/unused-ac-\(suite).sock"])
        endpoint.select(.init(destination: "old", socket: old.path))
        let model = CommanderWindowServices(endpoint: endpoint, selectionDefaults: defaults)
        let agents = model.agents

        await confirmation(expectedCount: resumes ? 1 : 0) { succeeded in
            let start = Task {
                if inProject {
                    try await agents.create(projectID: "project", task: "t", operationID: "key")
                } else {
                    try await agents.create(path: "/project", task: "t", operationID: "key")
                }
                succeeded()
            }
            await Self.settle { !old.requests.isEmpty }
            #expect(old.requests == ["POST /v1/runs HTTP/1.1"])
            if resumes {
                model.service.serviceInterrupted(host: "old")
                model.service.serviceResumed()
            } else {
                endpoint.select(nil)
                model.service.serviceSwitched()
                agents.select("current")
                agents.notice = "Current host"
            }
            gate.signal()
            if resumes {
                await #expect(throws: Never.self) { try await start.value }
                #expect(agents.runs.map(\.id) == ["r-created"])
                #expect(defaults.string(forKey: "selectedRun") == "r-created")
            } else {
                await #expect(throws: CancellationError.self) { try await start.value }
                #expect(agents.runs.isEmpty)
                #expect(agents.selectedID == "current")
                #expect(defaults.string(forKey: "selectedRun") == "current")
                #expect(agents.notice == "Current host")
                #expect(model.service.state == .connecting)
            }
        }
    }

    @Test(arguments: [false, true])
    func queuedWorkerStopStaysWithItsService(resumes: Bool) async throws {
        let gate = DispatchSemaphore(value: 0)
        let old = try RecordingSocket { line in
            if line == "GET /v1/runs HTTP/1.1" {
                guard gate.wait(timeout: .now() + 5) == .success else { return nil }
                return Self.ok(#"{"runs":[]}"#)
            }
            return Self.ok("{}")
        }
        defer { gate.signal() }
        let current = try RecordingSocket { _ in Self.ok("{}") }
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": current.path])
        endpoint.select(.init(destination: "old", socket: old.path))
        let model = CommanderWindowServices(endpoint: endpoint)
        let service = model.service
        let agents = model.agents
        func run(on host: String) -> Run {
            let worker = Worker(id: "w-1", name: "Worker", role: "worker", parentID: "lead", runID: "r-1",
                                state: "working", host: host, worktree: "", task: "", output: "")
            return Run(id: "r-1", project: host, path: "/project", task: "", client: "claude",
                       coordinatorID: "lead", status: "running", workers: [worker], requests: nil)
        }
        service.markOnline()
        agents.runs = [run(on: "old")]

        // Occupy the writer until after the stop has entered the store and suspended.
        let read = Task { try await service.writer.runs() }
        await Self.settle { old.paths == ["/v1/runs"] }
        try #require(old.paths == ["/v1/runs"])
        let stop = Task { await agents.stopWorker("w-1") }
        await Self.settle { agents.workerActions.contains("w-1") }
        #expect(agents.workerActions == ["w-1"])
        if resumes {
            service.serviceInterrupted(host: "old")
            service.serviceResumed()
        } else {
            endpoint.select(nil)
            service.serviceSwitched()
            agents.runs = [run(on: "current")]
        }
        service.markOnline()
        gate.signal()
        _ = try await read.value
        await stop.value

        let stopRequest = "POST /v1/workers/w-1/stop HTTP/1.1"
        #expect(old.requests == (resumes ? ["GET /v1/runs HTTP/1.1", stopRequest] : ["GET /v1/runs HTTP/1.1"]))
        #expect(current.requests.isEmpty)
        #expect(agents.workerActions.isEmpty && agents.notice == nil)
        if !resumes {
            await agents.stopWorker("w-1")
            #expect(current.requests == [stopRequest])
        }
    }

    @Test func workerStopRejectsAnEndpointThatWasLeftAndReselected() async {
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/unused-ac-\(UUID()).sock"])
        let service = ServiceConnection(endpoint: endpoint)
        let initial = endpoint.selection
        endpoint.select(.init(destination: "old", socket: "/tmp/unused-ac-\(UUID()).sock"))
        endpoint.select(nil)

        await #expect(throws: CancellationError.self) {
            try await service.writer.stopWorker("w-1", expecting: initial)
        }
    }

    @Test func queuedAgentsMutationsStayWithTheirService() async throws {
        let mutations: [(
            path: String,
            isPending: @MainActor (AgentsStore) -> Bool,
            perform: @MainActor (AgentsStore, Run) async -> Void
        )] = [
            ("/v1/runs/r-1/stop", { $0.isStopping }, { agents, run in
                await agents.stop(run)
            }),
            ("/v1/workers/w-1/control", { $0.workerActions.contains("w-1") }, { agents, _ in
                await agents.handBack("w-1")
            }),
            ("/v1/projects", { $0.isOpeningProject }, { agents, _ in
                _ = await agents.openProject(path: "/project")
            })
        ]

        // Give each queued mutation its own writer, sockets and preferences.
        for mutation in mutations {
            for resumes in [false, true] {
                let gate = DispatchSemaphore(value: 0)
                let readRequest = "GET /v1/runs HTTP/1.1"
                let mutationRequest = "POST \(mutation.path) HTTP/1.1"
                let response = Self.ok(mutation.path == "/v1/projects"
                    ? #"{"id":"p-1","path":"/project","name":"Project"}"# : "{}")
                let old = try RecordingSocket { line in
                    if line == readRequest {
                        guard gate.wait(timeout: .now() + 5) == .success else { return nil }
                        return Self.ok(#"{"runs":[]}"#)
                    }
                    return response
                }
                defer { gate.signal() }
                let current = try RecordingSocket { _ in response }
                let suite = UUID().uuidString
                let defaults = try #require(UserDefaults(suiteName: suite))
                defer { defaults.removePersistentDomain(forName: suite) }
                let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": current.path])
                endpoint.select(.init(destination: "old", socket: old.path))
                let service = ServiceConnection(endpoint: endpoint)
                let agents = AgentsStore(service: service, selectionDefaults: defaults)
                service.didChange = { [weak agents] change in agents?.serviceDidChange(change) }
                func run(on host: String) -> Run {
                    let control = WorkerControl(held: true, generation: 3, interruptRequested: nil, messages: nil)
                    let worker = Worker(id: "w-1", name: "Worker", role: "worker", parentID: "lead", runID: "r-1",
                                        state: "working", host: host, worktree: "", task: "", output: "", control: control)
                    return Run(id: "r-1", project: host, path: "/project", task: "", client: "claude",
                               coordinatorID: "lead", status: "running", workers: [worker], requests: nil)
                }
                let oldRun = run(on: "old")
                agents.runs = [oldRun]
                service.markOnline()
                let read = Task { try await service.writer.runs() }
                await Self.settle { old.requests == [readRequest] }
                try #require(old.requests == [readRequest])
                let queued = Task { await mutation.perform(agents, oldRun) }
                await Self.settle { mutation.isPending(agents) }
                #expect(mutation.isPending(agents), "\(mutation.path)")

                let currentRun = run(on: "current")
                if resumes {
                    service.serviceInterrupted(host: "old")
                    service.serviceResumed()
                } else {
                    endpoint.select(nil)
                    service.serviceSwitched()
                    agents.runs = [currentRun]
                    agents.notice = "Current host"
                }
                service.markOnline()
                gate.signal()
                _ = try await read.value
                await queued.value

                #expect(old.requests == (resumes ? [readRequest, mutationRequest] : [readRequest]))
                #expect(current.requests.isEmpty)
                #expect(!mutation.isPending(agents))
                #expect(agents.notice == (resumes ? nil : "Current host"))
                if !resumes {
                    #expect(agents.projects.isEmpty)
                    await mutation.perform(agents, currentRun)
                    #expect(current.requests == [mutationRequest])
                    if mutation.path == "/v1/projects" { #expect(agents.projects.map(\.id) == ["p-1"]) }
                }
            }
        }
    }

    @Test(arguments: [false, true])
    func queuedNeedsYouReplyStaysWithItsService(resumes: Bool) async throws {
        let gate = DispatchSemaphore(value: 0)
        let readRequest = "GET /v1/runs HTTP/1.1"
        let replyRequest = "POST /v1/requests/q-1/reply HTTP/1.1"
        let old = try RecordingSocket { line in
            if line == readRequest {
                guard gate.wait(timeout: .now() + 5) == .success else { return nil }
                return Self.ok(#"{"runs":[]}"#)
            }
            return Self.ok("{}")
        }
        defer { gate.signal() }
        let current = try RecordingSocket { _ in Self.ok("{}") }
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": current.path])
        endpoint.select(.init(destination: "old", socket: old.path))
        let model = CommanderWindowServices(endpoint: endpoint, selectionDefaults: defaults)
        func run(on host: String) -> Run {
            let coordinator = Worker(id: "w-1", name: "Coordinator", role: "coordinator", parentID: "", runID: "r-1",
                                     state: "waiting", host: host, worktree: "", task: "", output: "")
            let question = Question(id: "q-1", workerID: coordinator.id, question: "Continue?", status: "pending", answer: "")
            return Run(id: "r-1", project: host, path: "/project", task: "", client: "claude",
                       coordinatorID: coordinator.id, status: "running", workers: [coordinator], requests: [question])
        }
        model.agents.runs = [run(on: "old")]
        model.service.markOnline()
        let read = Task { try await model.service.writer.runs() }
        await Self.settle { old.requests == [readRequest] }
        try #require(old.requests == [readRequest])
        let queued = Task { await model.needsYou.reply(requestID: "q-1", text: "Old answer") }
        await Self.settle { model.needsYou.sending.contains("q-1") }
        try #require(model.needsYou.sending == ["q-1"])
        if resumes {
            model.service.serviceInterrupted(host: "old")
            model.service.serviceResumed()
        } else {
            endpoint.select(nil)
            model.service.serviceSwitched()
            model.agents.runs = [run(on: "current")]
            model.agents.notice = "Current host"
        }
        model.service.markOnline()
        gate.signal()
        _ = try await read.value
        #expect(await queued.value == resumes)
        #expect(old.requests == (resumes ? [readRequest, replyRequest] : [readRequest]))
        #expect(current.requests.isEmpty && model.needsYou.sending.isEmpty)
        #expect(model.agents.notice == (resumes ? nil : "Current host"))
        if !resumes {
            #expect(await model.needsYou.reply(requestID: "q-1", text: "Current answer"))
            #expect(current.requests == [replyRequest])
        }
    }

    @Test func aSupersededOfflineRefreshCannotStartOrReadTheLocalService() async throws {
        let gate = DispatchSemaphore(value: 0)
        let remote = try RecordingSocket { _ in
            _ = gate.wait(timeout: .now() + 5)
            return nil
        }
        defer { gate.signal() }
        let response = Self.ok("{\"runs\":[\(Self.runJSON)]}")
        let local = try RecordingSocket { _ in response }
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: folder) }
        let command = folder.appending(path: "agentctl")
        let marker = folder.appending(path: "agentctl.started")
        try Data("#!/bin/sh\n/usr/bin/touch \"$0.started\"\n".utf8).write(to: command)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: command.path)
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": local.path])
        endpoint.select(.init(destination: "old", socket: remote.path))
        let service = ServiceConnection(endpoint: endpoint, environment: ["AGENT_COMMANDER_CLI": command.path])
        let agents = AgentsStore(service: service, selectionDefaults: defaults)
        agents.readProjects = { [] }
        let refresh = Task { await agents.refresh(allowStart: true) }
        await Self.settle { !remote.requests.isEmpty }
        #expect(remote.requests == ["GET /v1/runs HTTP/1.1"])

        endpoint.select(nil)
        service.serviceSwitched()
        gate.signal()
        await refresh.value
        #expect(local.requests.isEmpty)
        #expect(!FileManager.default.fileExists(atPath: marker.path))
        #expect(agents.runs.isEmpty)
        #expect(service.state == .connecting)

        await agents.refresh(allowStart: true)
        #expect(local.paths.filter { $0 == "/v1/runs" }.count == 1)
        #expect(!FileManager.default.fileExists(atPath: marker.path))
        #expect(agents.runs.map(\.id) == ["r-created"])
        #expect(service.state == .online)
    }

    @Test func localStartRequiresTheCapturedEndpoint() async {
        let endpoint = ServiceEndpoint(environment: ["AGENT_COMMANDER_SOCKET": "/tmp/local.sock"])
        let client = ServiceClient(environment: ["AGENT_COMMANDER_CLI": "/usr/bin/false"], endpoint: endpoint)
        let firstLocal = endpoint.selection
        endpoint.select(.init(destination: "old", socket: "/tmp/remote.sock"))
        let oldRemote = endpoint.selection
        endpoint.select(nil)

        await #expect(throws: CancellationError.self) { try await client.startService(expecting: oldRemote) }
        await #expect(throws: CancellationError.self) { try await client.startService(expecting: firstLocal) }
        let current = endpoint.selection
        let cancelled = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            try await client.startService(expecting: current)
        }
        await #expect(throws: CancellationError.self) { try await cancelled.value }
        // A current local start reaches the supplied command and surfaces its failure.
        await #expect(throws: ServiceError.self) { try await client.startService(expecting: current) }
    }

    // MARK: Where the choice sits

    @Test func hostsIsAPlaceOfTheWorkspaceGroup() {
        let network = ShellNetwork()
        let without = LiveShell.navigation(runs: [], openRunPath: nil, composing: false, place: LiveShell.hosts,
                                           needsYou: 0, network: network)
        #expect(without.place(LiveShell.hosts) == nil)

        let navigation = LiveShell.navigation(runs: [], openRunPath: nil, composing: false, place: LiveShell.hosts,
                                              needsYou: 0, network: network, showsHosts: true, serviceHost: "acx-headless")
        #expect(navigation.selection == LiveShell.hosts)
        #expect(navigation.crumbs == ["Agents", "Workspace", "Hosts"])
        #expect(navigation.place(LiveShell.hosts)?.badge == "acx-headless")
        #expect(navigation.modes.first?.sections.first?.placeIDs == [LiveShell.needsYou, LiveShell.wall, LiveShell.newRun, LiveShell.hosts])
        #expect(!LiveShell.showsWall(LiveShell.hosts))
    }

    @Test func theToolbarNamesAHostOnlyWhileOneIsInUse() {
        let mac = CommanderHostEntry(id: CommanderHostEntry.localID, destination: nil, name: "This Mac", kind: "Local service",
                                     typeLabel: "Local service", symbol: "desktopcomputer", state: .connected, isInUse: true)
        #expect(CommanderHostsContext(entries: [mac]).serviceName == nil)
        #expect(CommanderHostEntry.State(.offline("gone")) == .disconnected)
        #expect(CommanderHostDetail.deployed("not a time") == "not a time")
        #expect(CommanderHostDetail.deployed(nil) == "Unknown")
    }

    @Test func theInspectorsWordsFitTheirPlace() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try #require(TimeZone(identifier: "America/New_York"))
        let locale = Locale(identifier: "en_US")
        let now = try Date("2026-11-26T19:00:00Z", strategy: .iso8601)
        // This year: the day and the time, no year ("Nov 26 at 1:05 PM"). An earlier year: the day and the year.
        #expect(CommanderHostDetail.deployed("2026-11-26T18:05:25Z", now: now, calendar: calendar, locale: locale)
            .replacingOccurrences(of: "\u{202F}", with: " ") == "Nov 26 at 1:05 PM")
        #expect(CommanderHostDetail.deployed("2025-03-02T18:05:25Z", now: now, calendar: calendar, locale: locale) == "Mar 2, 2025")

        func host(_ state: CommanderHostEntry.State, inUse: Bool) -> CommanderHostEntry {
            CommanderHostEntry(id: "h", destination: "h", name: "h", kind: "Headless host", typeLabel: "Headless host",
                               symbol: "server.rack", state: state, isInUse: inUse)
        }
        // Every footer line sits beside its action on one line; the rest is the tooltip's.
        for entry in [host(.disconnected, inUse: true), host(.connecting, inUse: false), host(.connected, inUse: true),
                      host(.idle, inUse: false), host(.failed, inUse: false)] {
            #expect(CommanderHostDetail.note(for: entry).count <= 56)
        }
        #expect(CommanderHostDetail.note(for: host(.disconnected, inUse: true)) == "Waiting for SSH. The host keeps its workers running.")
        #expect(CommanderHostDetail.noteHelp(for: host(.disconnected, inUse: true))?.contains("holds their questions") == true)
        #expect(CommanderHostDetail.noteHelp(for: host(.connected, inUse: true)) == nil)

        // The Hosts row's figure is a name and gives way; a tally never does.
        #expect(CommanderPlace(id: "hosts", title: "Hosts", mark: .symbol("desktopcomputer"), figure: "acx-headless").figureIsName)
        #expect(!CommanderPlace(id: "servers", title: "Servers", mark: .symbol("server.rack"), figure: "2/3").figureIsName)
        #expect(!CommanderPlace(id: "runs", title: "Runs", mark: .symbol("plus"), count: 3).figureIsName)
    }

    // MARK: Pictures

    /// HOSTS_RENDER_DIR=<folder> swift test --filter CommanderHosts draws the page in both themes.
    @Test(.enabled(if: ProcessInfo.processInfo.environment["HOSTS_RENDER_DIR"] != nil)) func drawsTheHostsPage() async throws {
        let folder = URL(fileURLWithPath: try #require(ProcessInfo.processInfo.environment["HOSTS_RENDER_DIR"]), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let mac = CommanderHostEntry(id: CommanderHostEntry.localID, destination: nil, name: "This Mac", kind: "Local service",
                                     typeLabel: "Local service", symbol: "desktopcomputer", state: .idle, isInUse: false)
        func host(_ name: String, _ state: CommanderHostEntry.State, inUse: Bool = false, detail: String? = nil) -> CommanderHostEntry {
            CommanderHostEntry(id: name, destination: name, name: name, kind: "Headless · v0.0.6-test.1",
                               typeLabel: "Headless host", symbol: "server.rack", state: state, isInUse: inUse,
                               version: "v0.0.6-test.1", api: 1, updated: "2026-11-26T18:05:25Z", detail: detail)
        }
        let connected = [mac, host("acx-headless", .connected, inUse: true), host("lab-02", .idle)]
        let failed = [CommanderHostEntry(id: CommanderHostEntry.localID, destination: nil, name: "This Mac", kind: "Local service",
                                         typeLabel: "Local service", symbol: "desktopcomputer", state: .connected, isInUse: true),
                      host("acx-headless", .failed, detail: "The host's API 2 is newer than this app's API 1. Update Agent Commander.")]
        for id in ThemeID.builtIn {
            let theme = Theme.named(id)
            try await ThemeRenderTests.write(CommanderHostsPage(hosts: CommanderHostsContext(entries: connected)),
                                             "commander-hosts-connected", theme: theme, to: folder)
            try await ThemeRenderTests.write(
                HStack(alignment: .top, spacing: 20) {
                    CommanderHostList(entries: failed, shown: "acx-headless") { _ in }.frame(width: 382)
                    CommanderHostDetail(entry: failed[1]) { _ in }
                }.padding(32).frame(maxHeight: .infinity, alignment: .top),
                "commander-hosts-failed", theme: theme, to: folder)
            // The states the inspector and the Hosts row must fit: a dropped host beside
            // Disconnect, and the row with a short and a long host in use.
            func row(_ figure: String) -> some View {
                ShellPlaceRow(item: .init(place: CommanderPlace(id: "hosts", title: "Hosts", mark: .symbol("desktopcomputer"),
                                                                figure: figure), isSelected: true, shortcut: nil)) { _ in }
                    .frame(width: 180)
            }
            try await ThemeRenderTests.write(
                HStack(alignment: .top, spacing: 20) {
                    VStack(alignment: .leading, spacing: 8) {
                        row("acx-headless")
                        row("ops@build-server-01.example.com")
                    }
                    CommanderHostDetail(entry: host("acx-headless", .disconnected, inUse: true,
                                                    detail: "ssh: exit status 255: Connection to 127.0.0.1 closed by remote host.")) { _ in }
                        .frame(width: 585)
                }.padding(32).frame(maxHeight: .infinity, alignment: .top),
                "commander-hosts-dropped", theme: theme, to: folder)
        }
    }
}
