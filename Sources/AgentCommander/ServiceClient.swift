import Foundation

enum ServiceError: LocalizedError {
    case offline(String)
    case rejected(String)
    var errorDescription: String? {
        switch self { case .offline(let detail), .rejected(let detail): detail }
    }
}

/// A refusal with its HTTP status, for a caller that acts on the status itself.
struct ServiceStatusError: LocalizedError, Equatable {
    let status: Int
    let message: String

    var errorDescription: String? { message }

    /// The service no longer holds the addressed item in a state that takes this request.
    var isWithdrawn: Bool { status == 404 || status == 409 }
}

/// The service the app talks to now: this Mac's own, or a headless host's through its
/// SSH-forwarded socket. One value is shared by every client path (requests, the two event
/// streams and the agentctl children), and each reads it when it starts a request, so a change
/// reaches all of them. `CommanderHostsModel` is the only writer.
final class ServiceEndpoint: @unchecked Sendable {
    /// A headless host's service, reached through the socket `agentctl host connect` forwards.
    struct Remote: Equatable, Sendable {
        let destination: String
        let socket: String
    }

    struct Selection: Equatable, Sendable {
        let remote: Remote?
        let socket: String
        fileprivate let revision: Int
    }

    /// The endpoint the running app uses.
    static let live = ServiceEndpoint()

    /// This Mac's service socket.
    let localSocket: String
    private let lock = NSLock()
    private var selected: Remote?
    private var revision = 0

    init(environment: [String: String] = ProcessInfo.processInfo.environment) {
        let home = environment["AGENT_COMMANDER_HOME"].map { URL(filePath: $0, directoryHint: .isDirectory) } ??
            FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Application Support/Agent Commander")
        localSocket = environment["AGENT_COMMANDER_SOCKET"] ?? environment["AC_SOCKET"] ?? home.appending(path: "service.sock").path
    }

    /// The endpoint identity, including whether it was left and later selected again.
    var selection: Selection {
        lock.withLock { currentSelection }
    }

    private var currentSelection: Selection {
        Selection(remote: selected, socket: selected?.socket ?? localSocket, revision: revision)
    }

    /// The selected host, or nil while the app uses this Mac's service.
    var remote: Remote? { selection.remote }

    /// The socket every request goes to.
    var socket: String { selection.socket }

    /// Points every client path at a host's forwarded socket, or back at this Mac with nil.
    /// Returns whether the selected service changed.
    @discardableResult func select(_ remote: Remote?) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        let changed = selected != remote
        selected = remote
        if changed { revision += 1 }
        return changed
    }

    /// Validates the endpoint and launches the child before selection can change.
    fileprivate func launch(_ process: Process, expecting expected: Selection) throws {
        try lock.withLock {
            try Task.checkCancellation()
            guard expected == currentSelection else { throw CancellationError() }
            try process.run()
        }
    }

    /// The environment for an agentctl child that must reach the selected service: a remote
    /// host's forwarded socket replaces the socket setting. This Mac's settings are left as given.
    func agentctlEnvironment(from base: [String: String] = ProcessInfo.processInfo.environment) -> [String: String] {
        guard let remote else { return base }
        var values = base
        values.removeValue(forKey: "AC_SOCKET")
        values["AGENT_COMMANDER_SOCKET"] = remote.socket
        return values
    }

    /// The agentctl the app runs: the named override, else the one bundled beside the executable.
    static func agentctl(environment: [String: String] = ProcessInfo.processInfo.environment) -> URL? {
        if let path = environment["AGENT_COMMANDER_CLI"] ?? environment["AC_CLI"] { return URL(filePath: path) }
        return Bundle.main.url(forAuxiliaryExecutable: "agentctl") ??
            Bundle.main.executableURL?.deletingLastPathComponent().appending(path: "agentctl")
    }
}

extension FileHandle {
    /// What is written to this handle, in the chunks it arrives in, read on the handle's own
    /// dispatch source. The stream ends when the writer closes its end.
    ///
    /// `FileHandle.bytes` reads every handle in the process through one shared actor, one blocking
    /// read at a time. A handle that stays quiet, like the output of `agentctl host connect`
    /// between events, holds that actor, and nothing reaches any other `bytes` reader until the
    /// quiet handle has data. Every long-lived child (both event streams and the host connection)
    /// is read this way instead, so each is independent of the others.
    var ownChunks: AsyncStream<Data> {
        AsyncStream { output in
            readabilityHandler = { handle in
                let data = handle.availableData
                // No data means the writer closed its end.
                if data.isEmpty {
                    handle.readabilityHandler = nil
                    output.finish()
                } else {
                    output.yield(data)
                }
            }
            output.onTermination = { [weak self] _ in self?.readabilityHandler = nil }
        }
    }

    /// The lines written to this handle, read as `ownChunks` reads.
    var ownLines: AsyncStream<String> {
        let chunks = ownChunks
        return AsyncStream { output in
            let reader = Task.detached {
                var buffer = LineBuffer()
                for await chunk in chunks {
                    for line in buffer.take(chunk) { output.yield(line) }
                }
                if let rest = buffer.rest() { output.yield(rest) }
                output.finish()
            }
            output.onTermination = { _ in reader.cancel() }
        }
    }
}

/// Splits what a child writes into lines.
struct LineBuffer {
    private var pending = Data()

    /// The lines `chunk` completes.
    mutating func take(_ chunk: Data) -> [String] {
        pending.append(chunk)
        var lines: [String] = []
        while let end = pending.firstIndex(of: 10) {
            lines.append(String(decoding: pending[pending.startIndex..<end], as: UTF8.self))
            pending.removeSubrange(pending.startIndex...end)
        }
        return lines
    }

    /// A last line that was not ended, once the writer closed.
    mutating func rest() -> String? {
        defer { pending.removeAll() }
        return pending.isEmpty ? nil : String(decoding: pending, as: UTF8.self)
    }
}

// All GUI operations use the service's HTTP API over the selected endpoint's socket. The
// serialized client keeps short requests off the UI thread and sends project paths and prompt
// text as JSON data.
//
// This file holds the client's core: the endpoint, one request, one cancellable read, and the
// run and worker calls the window's model makes. A feature's routes are an extension in that
// feature's file (Harnesses.swift, Plugins.swift, PluginReleases.swift, Projects.swift,
// ToolDetails.swift, ProviderSession.swift, Elicitation.swift, InterruptReceipt.swift,
// AdapterUpdates.swift, AGUIStream.swift), built on `request`, `read`, `pluginCall` and `send`.
actor ServiceClient {
    private let endpoint: ServiceEndpoint
    private let command: URL?

    /// The selected service's socket, read for each request.
    nonisolated var socket: String { endpoint.socket }
    nonisolated var endpointSelection: ServiceEndpoint.Selection { endpoint.selection }

    /// `endpoint` is the shared selection. Without one the client keeps to the local service the
    /// environment names.
    init(environment: [String: String] = ProcessInfo.processInfo.environment, endpoint: ServiceEndpoint? = nil) {
        self.endpoint = endpoint ?? ServiceEndpoint(environment: environment)
        command = ServiceEndpoint.agentctl(environment: environment)
    }

    /// The socket a request started now would use.
    nonisolated var currentSocket: String { socket }

    /// One connection to the service's contribution registry: the whole registry on connection
    /// and after each change. It runs beside every other feed and request.
    nonisolated func watchContributions() -> AsyncThrowingStream<ContractContributionSnapshot, Error> {
        ContributionStream.connect(socket: socket)
    }

    /// Reads one GET answer at `path`, off the request queue and cancellable.
    nonisolated func read(_ path: String, timeout: Int, reportsStatus: Bool = false) async throws -> Data {
        try await read(path, timeout: timeout, reportsStatus: reportsStatus) { $0 }
    }

    nonisolated func read<Value: Sendable>(_ path: String, timeout: Int, reportsStatus: Bool = false,
                                          decode: @escaping @Sendable (Data) throws -> Value) async throws -> Value {
        let socket = socket
        let transfer = Transfer()
        return try await withTaskCancellationHandler {
            try await Task.detached(priority: .userInitiated) {
                let data = try Self.send(socket: socket, path: path, body: nil, operationID: nil,
                                         timeout: timeout, transfer: transfer, reportsStatus: reportsStatus)
                try Task.checkCancellation()
                return try decode(data)
            }.value
        } onCancel: {
            transfer.cancel()
        }
    }

    /// The process of one cancellable request. Cancelling before it starts stops it at launch.
    final class Transfer: @unchecked Sendable {
        private let lock = NSLock()
        private var process: Process?
        private var cancelled = false

        func started(_ process: Process) {
            lock.lock()
            defer { lock.unlock() }
            self.process = process
            if cancelled { process.terminate() }
        }

        func cancel() {
            lock.lock()
            defer { lock.unlock() }
            cancelled = true
            if let process, process.isRunning { process.terminate() }
        }
    }

    /// Percent-encodes everything outside the RFC 3986 unreserved set, for one path segment or
    /// query value.
    static func percentEncoded(_ value: String) -> String {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        return value.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
    }

    // MARK: Plugin pages (plugin-api/README.md "Declarative pages")

    /// A plugin's declarative page: the tree it rendered and each source's current value. The
    /// plugin has five seconds to render, so the call waits a little longer. A refusal carries
    /// its HTTP status (`ServiceStatusError`).
    nonisolated func pluginPage(_ plugin: String, page: String) async throws -> ContractPageView {
        let data = try await pluginCall("GET", "/\(Self.percentEncoded(plugin))/pages/\(Self.percentEncoded(page))",
                                        timeout: 8, reportsStatus: true)
        return try JSONDecoder().decode(ContractPageView.self, from: data)
    }

    /// One press on a plugin page, sent to the plugin. The answer is the plugin's own JSON object.
    nonisolated func pluginPageCommand(_ plugin: String, page: String, command: String, args: ContractJSON?) async throws -> ContractJSON {
        var body: [String: ContractJSON] = ["command": .string(command)]
        if let args { body["args"] = args }
        let data = try await pluginCall("POST", "/\(Self.percentEncoded(plugin))/pages/\(Self.percentEncoded(page))/commands",
                                        body: try JSONEncoder().encode(body), timeout: 8, reportsStatus: true)
        return (try? JSONDecoder().decode([String: ContractJSON].self, from: data))?["result"] ?? .null
    }

    /// One connection to a plugin page's events: its tree revision and each source, whole. It
    /// runs beside every other feed and request.
    nonisolated func watchPluginPage(_ plugin: String, page: String) -> AsyncThrowingStream<PluginPageStream.Snapshot, Error> {
        PluginPageStream.connect(socket: socket, plugin: plugin, page: page)
    }

    /// The three page routes, bound to one plugin's page, as `PluginPageFeed` calls them.
    nonisolated func pluginPageAPI(plugin: String, page: String) -> PluginPageAPI {
        PluginPageAPI(read: { [self] in try await pluginPage(plugin, page: page) },
                      events: { [self] in watchPluginPage(plugin, page: page) },
                      command: { [self] command, args in try await pluginPageCommand(plugin, page: page, command: command, args: args) })
    }

    /// One plugin request, off the request queue and cancellable. No bearer credential is sent:
    /// the routes are the owner's and refuse an Authorization header.
    nonisolated func pluginCall(_ method: String, _ rest: String, body: Data? = nil, timeout: Int,
                                        reportsStatus: Bool = false) async throws -> Data {
        let socket = socket
        let transfer = Transfer()
        return try await withTaskCancellationHandler {
            try await Task.detached(priority: .userInitiated) {
                let data = try Self.send(socket: socket, path: "/v1/plugins\(rest)", body: body,
                                         operationID: nil, timeout: timeout, transfer: transfer,
                                         reportsStatus: reportsStatus, method: method)
                try Task.checkCancellation()
                return data
            }.value
        } onCancel: {
            transfer.cancel()
        }
    }

    func startService(expecting expected: ServiceEndpoint.Selection) throws {
        _ = try checkedSocket(expecting: expected)
        // A headless host's service is started on that host. Only this Mac's is started from here.
        if let remote = expected.remote {
            throw ServiceError.offline("The service on \(remote.destination) is unreachable.")
        }
        guard let command, FileManager.default.isExecutableFile(atPath: command.path) else {
            throw ServiceError.offline("Start the local service with agentctl start, or open the built Agent Commander app.")
        }
        let process = Process()
        process.executableURL = command
        process.arguments = ["start"]
        let output = Pipe()
        process.standardOutput = output
        process.standardError = output
        try endpoint.launch(process, expecting: expected)
        let data = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        if process.terminationStatus != 0 {
            throw ServiceError.offline(String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines))
        }
    }

    /// Pins a queued request to the endpoint its caller selected before the actor hop.
    private func checkedSocket(expecting expected: ServiceEndpoint.Selection) throws -> String {
        try Task.checkCancellation()
        guard endpoint.selection == expected else { throw CancellationError() }
        return expected.socket
    }

    func request(_ path: String, fields: (any Encodable)? = nil, operationID: String? = nil,
                 expecting expected: ServiceEndpoint.Selection? = nil) throws -> Data {
        let socket = try expected.map { try checkedSocket(expecting: $0) } ?? self.socket
        let body = try fields.map { try JSONEncoder().encode($0) }
        if let expected {
            return try send(path: path, body: body, operationID: operationID, expecting: expected)
        }
        return try Self.send(socket: socket, path: path, body: body, operationID: operationID)
    }

    func request(_ path: String, body: Data, operationID: String? = nil, reportsStatus: Bool = false,
                 expecting expected: ServiceEndpoint.Selection) throws -> Data {
        try send(path: path, body: body, operationID: operationID, reportsStatus: reportsStatus, expecting: expected)
    }

    /// Validates the captured selection at process launch, including for callers off the actor queue.
    nonisolated func send(path: String, body: Data?, operationID: String? = nil, reportsStatus: Bool = false,
                          expecting expected: ServiceEndpoint.Selection) throws -> Data {
        try Self.send(socket: expected.socket, path: path, body: body, operationID: operationID,
                      reportsStatus: reportsStatus, launch: { try endpoint.launch($0, expecting: expected) })
    }

    /// One request over the owner socket. `transfer`, when given, lets the caller end it early.
    /// With `reportsStatus`, a refusal is a `ServiceStatusError` carrying its HTTP status.
    static func send(socket: String, path: String, body: Data?, operationID: String?,
                      timeout: Int = 6, transfer: Transfer? = nil, reportsStatus: Bool = false,
                      method: String? = nil) throws -> Data {
        try send(socket: socket, path: path, body: body, operationID: operationID, timeout: timeout,
                 transfer: transfer, reportsStatus: reportsStatus, method: method, launch: { try $0.run() })
    }

    private static func send(socket: String, path: String, body: Data?, operationID: String?,
                             timeout: Int = 6, transfer: Transfer? = nil, reportsStatus: Bool = false,
                             method: String? = nil, launch: (Process) throws -> Void) throws -> Data {
        let process = Process()
        process.executableURL = URL(filePath: "/usr/bin/curl")
        var args = ["--disable", "--silent", "--show-error", "--max-time", String(timeout), "--noproxy", "*",
                    "--unix-socket", socket, "--write-out", "\n%{http_code}"]
        if let operationID { args += ["--header", "Idempotency-Key: \(operationID)"] }
        if let method { args += ["--request", method] }
        let input = Pipe()
        if body != nil {
            args += ["--header", "Content-Type: application/json", "--data-binary", "@-"]
            process.standardInput = input
        }
        process.arguments = args + ["http://localhost\(path)"]
        let output = Pipe()
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        try launch(process)
        transfer?.started(process)
        if let body {
            try input.fileHandleForWriting.write(contentsOf: body)
            try input.fileHandleForWriting.close()
        }
        let bytes = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        guard process.terminationStatus == 0 else {
            throw ServiceError.offline("The service is unreachable at \(socket).")
        }
        guard let separator = bytes.lastIndex(of: 10), let status = Int(String(decoding: bytes.suffix(from: separator + 1), as: UTF8.self)) else {
            throw ServiceError.rejected("The service returned an unreadable response.")
        }
        let payload = bytes.prefix(upTo: separator)
        guard (200..<300).contains(status) else {
            let info = try? JSONSerialization.jsonObject(with: payload) as? [String: Any]
            let message = info?["error"] as? String ?? info?["message"] as? String ?? HTTPURLResponse.localizedString(forStatusCode: status)
            if reportsStatus { throw ServiceStatusError(status: status, message: message) }
            throw ServiceError.rejected(message)
        }
        return Data(payload)
    }
}
