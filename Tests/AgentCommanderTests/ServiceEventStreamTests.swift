import Foundation
import Testing
@testable import AgentCommander

// The stream feeds, read through the real transport from a local fixture server
// (Tests/Fixtures/sse-stream-fixture.py). Each test pins what a feed does when its connection
// delivers, ends, is refused, loses sync or is left: the elements it yields, the error it ends
// with, how often it reconnects, and that leaving it closes the connection.
//
// Nothing here reaches a network: the fixture listens on a unix socket or a loopback port.

@Suite(.serialized, .timeLimit(.minutes(1))) struct ServiceEventStreamTests {

    /// One running fixture server. It ends with the value.
    final class Server: @unchecked Sendable {
        enum Listener { case socket, port }

        let folder: URL
        /// The unix socket, for a feed of the service.
        let socket: String
        /// The loopback address, for a feed of the bridge.
        private(set) var address = ""
        private let process = Process()

        var client: ServiceClient { ServiceClient(environment: ["AGENT_COMMANDER_SOCKET": socket]) }

        init(_ listener: Listener, status: Int = 200, body: String = "", secondBody: String? = nil,
             hold: Bool = false) throws {
            // A short path: a unix socket's name has to fit in 104 bytes.
            folder = URL(fileURLWithPath: "/tmp/ac-sse-\(UUID().uuidString.prefix(8))")
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            socket = folder.appendingPathComponent("s").path
            let bodyFile = folder.appendingPathComponent("body")
            try Data(body.utf8).write(to: bodyFile)
            let fixture = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
                .appendingPathComponent("Fixtures/sse-stream-fixture.py")
            let portFile = folder.appendingPathComponent("port")
            var arguments = ["python3", fixture.path, "--status", "\(status)", "--body", bodyFile.path, "--log", log.path]
            if let secondBody {
                let secondFile = folder.appendingPathComponent("second-body")
                try Data(secondBody.utf8).write(to: secondFile)
                arguments += ["--second-body", secondFile.path]
            }
            arguments += listener == .socket ? ["--socket", socket] : ["--port-file", portFile.path]
            if hold { arguments.append("--hold") }
            process.executableURL = URL(fileURLWithPath: "/usr/bin/env")
            process.arguments = arguments
            process.standardOutput = FileHandle.nullDevice
            process.standardError = FileHandle.nullDevice
            try process.run()
            let ready = listener == .socket ? socket : portFile.path
            let deadline = Date().addingTimeInterval(10)
            while !FileManager.default.fileExists(atPath: ready), process.isRunning, Date() < deadline { usleep(20_000) }
            guard FileManager.default.fileExists(atPath: ready) else { throw ServiceError.rejected("The fixture server did not start.") }
            if listener == .port { address = "127.0.0.1:" + (try String(contentsOf: portFile, encoding: .utf8)) }
        }

        deinit {
            if process.isRunning { process.terminate() }
            try? FileManager.default.removeItem(at: folder)
        }

        private var log: URL { folder.appendingPathComponent("log") }

        /// What the server recorded, one line per event.
        var events: [String] {
            ((try? String(contentsOf: log, encoding: .utf8)) ?? "").split(separator: "\n").map(String.init)
        }

        /// Waits until the server recorded that the client left a held connection.
        func sawClientLeave(within seconds: Double = 5) async -> Bool {
            let deadline = Date().addingTimeInterval(seconds)
            while Date() < deadline {
                if events.contains("closed") { return true }
                try? await Task.sleep(for: .milliseconds(25))
            }
            return false
        }
    }

    /// Everything a feed yields, and the error it ends with.
    static func drain<Element: Sendable>(_ stream: AsyncThrowingStream<Element, Error>) async -> (elements: [Element], error: (any Error)?) {
        var elements: [Element] = []
        do {
            for try await element in stream { elements.append(element) }
            return (elements, nil)
        } catch {
            return (elements, error)
        }
    }

    /// Takes a feed's first element in a task, then cancels the task.
    static func takeOneThenLeave<Element: Sendable>(_ stream: AsyncThrowingStream<Element, Error>) async -> Element? {
        let (values, received) = AsyncStream<Element>.makeStream(bufferingPolicy: .bufferingOldest(1))
        let reader = Task {
            defer { received.finish() }
            for try await value in stream { received.yield(value) }
        }
        var iterator = values.makeAsyncIterator()
        let first = await iterator.next()
        reader.cancel()
        _ = await reader.result
        return first
    }

    static let nowhere = "/tmp/ac-sse-no-such-socket"

    // MARK: The transport

    /// Each feed runs the transport exactly as its own copy of it did before the copies were
    /// folded into one: the same options, the same timeouts and the same route.
    @Test func eachFeedRunsTheTransportAsItsOwnCopyDid() {
        #expect(ServiceEventStream.arguments(socket: "/s", path: AGUIStream.path, silence: AGUIStream.silence) == [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*",
            "--connect-timeout", "3", "--speed-limit", "1", "--speed-time", "15",
            "--unix-socket", "/s", "--header", "Accept: text/event-stream",
            "--write-out", "\ncommander-http-status: %{http_code}\n",
            "http://localhost/v1/ag-ui/events?projection=incremental"
        ])
        #expect(ServiceEventStream.arguments(socket: "/s", path: HarnessStream.path, silence: HarnessStream.silence) == [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*",
            "--connect-timeout", "3", "--speed-limit", "1", "--speed-time", "60",
            "--unix-socket", "/s", "--header", "Accept: text/event-stream",
            "--write-out", "\ncommander-http-status: %{http_code}\n",
            "http://localhost/v1/harnesses/events"
        ])
        #expect(ServiceEventStream.arguments(address: "127.0.0.1:8787", path: "/api/stream", silence: MQTTStream.silence) == [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*", "--connect-timeout", "2",
            "--speed-limit", "1", "--speed-time", "20", "--header", "Accept: text/event-stream",
            "http://127.0.0.1:8787/api/stream"
        ])
    }

    /// The transport hands over every byte, then the status line; an error from the consumer
    /// ends the read with that error.
    @Test func theTransportHandsOverTheBodyThenTheStatusAndStopsOnAnError() async throws {
        let server = try Server(.socket, body: "data: one\n\n")
        var bytes: [UInt8] = []
        try await ServiceEventStream.read(socket: server.socket, route: ServiceRoutes.getNoticesEvents) { bytes.append($0) }
        #expect(String(decoding: bytes, as: UTF8.self) == "data: one\n\n\ncommander-http-status: 200\n")

        struct Stop: Error {}
        var taken = 0
        await #expect(throws: Stop.self) {
            try await ServiceEventStream.read(socket: server.socket, route: ServiceRoutes.getNoticesEvents) { _ in
                taken += 1
                throw Stop()
            }
        }
        #expect(taken == 1)
        #expect(server.events == ["open /v1/notices/events", "open /v1/notices/events"])
    }

    // MARK: Harnesses

    static let harnessFrames = """
        : heartbeat

        data: {"harnesses":[{"id":"claude"}]}

        data: not a list

        data: {"harnesses":[{"id":"claude"},{"id":"codex"}]}


        """

    @Test func theHarnessFeedYieldsEachListInOrderThenSaysItDisconnected() async throws {
        let server = try Server(.socket, body: Self.harnessFrames)
        let (lists, error) = await Self.drain(HarnessStream.connect(socket: server.socket))
        #expect(lists.map { $0.map(\.id) } == [["claude"], ["claude", "codex"]])
        #expect(error as? HarnessStream.Failure == .disconnected)
        #expect(server.events == ["open /v1/harnesses/events"])
    }

    @Test func reopeningTheSelectedHarnessFeedReadsTheNewListUntilCancelled() async throws {
        let before = #"data: {"harnesses":[{"id":"claude"}]}"# + "\n\n"
        let after = #"data: {"harnesses":[{"id":"codex"}]}"# + "\n\n"
        let server = try Server(.socket, body: before, secondBody: after, hold: true)
        let client = server.client
        let selection = client.endpointSelection

        let (lists, error) = await Self.drain(client.watchHarnesses(at: selection))
        #expect(lists.map { $0.map(\.id) } == [["claude"]])
        #expect(error as? HarnessStream.Failure == .disconnected)
        let next = await Self.takeOneThenLeave(client.watchHarnesses(at: selection))
        #expect(next?.map(\.id) == ["codex"])
        #expect(await server.sawClientLeave())
        let request = "open /v1/harnesses/events"
        #expect(server.events == [request, request, "closed"])
    }

    @Test func theHarnessFeedSaysAServiceWithoutTheRouteIsUnsupported() async throws {
        let server = try Server(.socket, status: 404)
        let (lists, error) = await Self.drain(HarnessStream.connect(socket: server.socket))
        #expect(lists.isEmpty)
        #expect(error as? HarnessStream.Failure == .unsupported)
    }

    @Test func theHarnessFeedSaysAServiceThatIsNotThereDisconnected() async {
        let (lists, error) = await Self.drain(HarnessStream.connect(socket: Self.nowhere))
        #expect(lists.isEmpty)
        #expect(error as? HarnessStream.Failure == .disconnected)
    }

    @Test func leavingTheHarnessFeedClosesItsConnection() async throws {
        let server = try Server(.socket, body: Self.harnessFrames, hold: true)
        let first = await Self.takeOneThenLeave(HarnessStream.connect(socket: server.socket))
        #expect(first?.map(\.id) == ["claude"])
        #expect(await server.sawClientLeave())
    }

    // MARK: The workspace

    static func workspaceFrames(runID: String = "r") -> String {
        """
        : heartbeat

        data: {"type":"STATE_SNAPSHOT","snapshot":{"runs":[{"id":"\(runID)","project":"p","path":"/p","task":"t","client":"codex","coordinator_id":"w1","status":"running","workers":[]}]}}


        """
    }

    @Test func theWorkspaceFeedYieldsTheStateThenSaysItDisconnected() async throws {
        let server = try Server(.socket, body: Self.workspaceFrames())
        let (states, error) = await Self.drain(AGUIStream.follow(socket: server.socket))
        #expect(states.last?.map(\.id) == ["r"])
        guard case .disconnected? = error as? AGUIStreamError else {
            Issue.record("The feed ended with \(String(describing: error))")
            return
        }
        // A disconnect is not reopened here: the window's model decides when to follow again.
        #expect(server.events == ["open /v1/ag-ui/events?projection=incremental"])
    }

    @Test func reopeningTheWorkspaceReadsANewSnapshotFromTheSameProjection() async throws {
        let server = try Server(.socket, body: Self.workspaceFrames(runID: "before"),
                                secondBody: Self.workspaceFrames(runID: "after"))
        let client = server.client
        for runID in ["before", "after"] {
            let (states, error) = await Self.drain(client.watchRuns())
            #expect(states.map { $0.map(\.id) } == [[runID]])
            #expect(error as? AGUIStreamError == .disconnected)
        }
        let request = "open /v1/ag-ui/events?projection=incremental"
        #expect(server.events == [request, request])
    }

    @Test func theWorkspaceFeedDeliversPluginChangesWithTheSameRunRevision() async throws {
        let frames = """
            data: {"type":"STATE_SNAPSHOT","snapshot":{"runs":[{"id":"r","project":"p","path":"/p","task":"t","client":"codex","coordinator_id":"w1","status":"running","workers":[]}],"plugins":{"commander.network":{"coordinator_operations":[]}}}}

            data: {"type":"STATE_DELTA","delta":[{"op":"replace","path":"/plugins/commander.network","value":{"status":"degraded","retryable":true}}]}


            """
        let server = try Server(.socket, body: frames)
        let (states, error) = await Self.drain(AGUIStream.followWorkspace(socket: server.socket))
        let last = try #require(states.last)
        #expect(last.runs.map(\.id) == ["r"])
        #expect(last.pluginSections?["commander.network"]?["status"]?.stringValue == "degraded")
        guard case .disconnected? = error as? AGUIStreamError else {
            Issue.record("The feed ended with \(String(describing: error))")
            return
        }
    }

    @Test func theWorkspaceFeedSaysAServiceWithoutTheRouteIsUnsupported() async throws {
        let server = try Server(.socket, status: 404)
        let (states, error) = await Self.drain(AGUIStream.follow(socket: server.socket))
        #expect(states.isEmpty)
        guard case .unsupported? = error as? AGUIStreamError else {
            Issue.record("The feed ended with \(String(describing: error))")
            return
        }
        #expect(server.events.count == 1)
    }

    @Test func theWorkspaceFeedSaysAServiceThatIsNotThereDisconnected() async {
        let (states, error) = await Self.drain(AGUIStream.follow(socket: Self.nowhere))
        #expect(states.isEmpty)
        guard case .disconnected? = error as? AGUIStreamError else {
            Issue.record("The feed ended with \(String(describing: error))")
            return
        }
    }

    /// A frame that cannot be applied reopens the feed, a little later each time, and the
    /// failure is reported after the third reopening in a row.
    @Test func theWorkspaceFeedReopensThreeTimesAfterLosingSyncThenReportsIt() async throws {
        let server = try Server(.socket, body: "data: {\"no\":\"type\"}\n\n")
        let started = Date()
        let (states, error) = await Self.drain(AGUIStream.follow(socket: server.socket))
        let elapsed = Date().timeIntervalSince(started)
        #expect(states.isEmpty)
        guard case .badFrame? = error as? AGUIStreamError else {
            Issue.record("The feed ended with \(String(describing: error))")
            return
        }
        #expect(server.events.count == AGUIStream.resyncLimit + 1)
        // 250 ms, 500 ms, then 750 ms between the four connections.
        #expect(elapsed >= 1.5)
    }

    @Test func leavingTheWorkspaceFeedClosesItsConnection() async throws {
        let server = try Server(.socket, body: Self.workspaceFrames(), hold: true)
        let first = await Self.takeOneThenLeave(AGUIStream.follow(socket: server.socket))
        #expect(first?.map(\.id) == ["r"])
        #expect(await server.sawClientLeave())
    }

    // MARK: The MQTT bridge

    static let bridgeFrames = """
        data: {"mqtt_address":"127.0.0.1:1883","uptime_seconds":5}

        data: {"unknown":true}


        """

    @Test func theBridgeFeedYieldsItsEventsThenSaysItDisconnected() async throws {
        let server = try Server(.port, body: Self.bridgeFrames)
        let (events, error) = await Self.drain(MQTTStream.connect(filter: "site/+/temp #", address: server.address))
        #expect(events.count == 1)
        if case .status(let status)? = events.first { #expect(status.mqttAddress == "127.0.0.1:1883") } else {
            Issue.record("The feed yielded \(events)")
        }
        #expect(error as? MQTTStream.Failure == .disconnected)
        #expect(server.events == ["open /api/stream?filter=site%2F%2B%2Ftemp%20%23"])
    }

    @Test func reopeningTheBridgeStreamKeepsTheAddressAndEncodedFilter() async throws {
        let after = #"data: {"mqtt_address":"127.0.0.1:1883","uptime_seconds":12}"# + "\n\n"
        let server = try Server(.port, body: Self.bridgeFrames, secondBody: after)
        let api = MQTTBridgeAPI.live(server.address)
        for uptime in [5, 12] {
            let (events, error) = await Self.drain(api.stream("site/+/temp #"))
            #expect(events == [.status(MQTTStatus(mqttAddress: "127.0.0.1:1883", uptimeSeconds: uptime))])
            #expect(error as? MQTTStream.Failure == .disconnected)
        }
        let request = "open /api/stream?filter=site%2F%2B%2Ftemp%20%23"
        #expect(server.events == [request, request])
    }

    @Test func theBridgeFeedSaysAnAnswerWithoutAnEventIsOffline() async throws {
        let server = try Server(.port, body: ": nothing\n\n")
        let (events, error) = await Self.drain(MQTTStream.connect(filter: nil, address: server.address))
        #expect(events.isEmpty)
        #expect(error as? MQTTStream.Failure == .offline)
        #expect(server.events == ["open /api/stream"])
    }

    @Test func theBridgeFeedSaysARefusalIsOffline() async throws {
        let server = try Server(.port, status: 404)
        let (events, error) = await Self.drain(MQTTStream.connect(filter: nil, address: server.address))
        #expect(events.isEmpty)
        #expect(error as? MQTTStream.Failure == .offline)
    }

    @Test func leavingTheBridgeFeedClosesItsConnection() async throws {
        let server = try Server(.port, body: Self.bridgeFrames, hold: true)
        let first = await Self.takeOneThenLeave(MQTTStream.connect(filter: nil, address: server.address))
        #expect(first != nil)
        #expect(await server.sawClientLeave())
    }
}
