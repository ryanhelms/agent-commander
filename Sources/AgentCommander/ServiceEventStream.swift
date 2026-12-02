import Foundation

// One connection to a `text/event-stream` route.
//
// The one transport every feed uses: the workspace (AGUIStream.swift), the harness list
// (Harnesses.swift), the catalog notices (AdapterUpdates.swift), the notice bus
// (PluginUpdates.swift), the contribution registry
// (ContributionMirror.swift), a plugin page's data (PluginPage.swift) and the MQTT bridge
// (MQTTBridge.swift). Each feed keeps its own reader, which turns the bytes into its values, and
// its own reconnect rule.

enum ServiceEventStream {
    /// Reads the route on the service's owner socket until the connection ends, handing every byte
    /// of the body to `consume`. The transport appends the HTTP status as a
    /// `commander-http-status` line, which `AGUIEventStreamParser` reads. It returns when the
    /// service closes the feed and throws when `consume` throws, when the task is cancelled or
    /// when the transport can't start.
    ///
    /// No bearer credential: the owner socket is the boundary. The service heartbeats with
    /// comments, so a feed silent for `silence` seconds is treated as gone.
    static func read(socket: String, route: ServiceRoute, silence: Int = 60, consume: (UInt8) throws -> Void) async throws {
        try await read(arguments: arguments(socket: socket, path: route.path, silence: silence, method: route.method),
                       consume: consume)
    }

    /// Reads `path` at a loopback or tailnet `address` the same way. No status line is appended:
    /// a server that answers with an error sends no body, so the feed ends without a byte.
    static func read(address: String, path: String, silence: Int, consume: (UInt8) throws -> Void) async throws {
        try await read(arguments: arguments(address: address, path: path, silence: silence), consume: consume)
    }

    /// What the transport is run with for a route on the owner socket.
    static func arguments(socket: String, path: String, silence: Int, method: String = "GET") -> [String] {
        [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*",
            "--connect-timeout", "3", "--speed-limit", "1", "--speed-time", "\(silence)",
            "--unix-socket", socket, "--header", "Accept: text/event-stream",
            "--write-out", "\ncommander-http-status: %{http_code}\n"
        ] + (method == "GET" ? [] : ["--request", method]) + ["http://localhost\(path)"]
    }

    /// What the transport is run with for a route at an address.
    static func arguments(address: String, path: String, silence: Int) -> [String] {
        [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*", "--connect-timeout", "2",
            "--speed-limit", "1", "--speed-time", "\(silence)", "--header", "Accept: text/event-stream",
            "http://\(address)\(path)"
        ]
    }

    private static func read(arguments: [String], consume: (UInt8) throws -> Void) async throws {
        let client = Process()
        let pipe = Pipe()
        client.executableURL = URL(filePath: "/usr/bin/curl")
        client.arguments = arguments
        client.standardOutput = pipe
        client.standardError = FileHandle.nullDevice
        try client.run()
        let transfer = Transfer(client)
        defer { transfer.end() }
        _ = try? pipe.fileHandleForWriting.close()
        try await withTaskCancellationHandler {
            // Its own reader, so a quiet feed never holds up another (`FileHandle.ownChunks`).
            for await chunk in pipe.fileHandleForReading.ownChunks {
                for byte in chunk { try consume(byte) }
            }
            try Task.checkCancellation()
        } onCancel: {
            transfer.end()
        }
    }

    /// The transport process of one connection. Ending it closes the feed, which ends the read.
    private final class Transfer: @unchecked Sendable {
        private let process: Process

        init(_ process: Process) { self.process = process }

        func end() {
            if process.isRunning { process.terminate() }
        }
    }
}
