import Foundation

// One connection to a `text/event-stream` route on the service's owner socket.
//
// The transport the snapshot feeds share: the catalog notices (AdapterUpdates.swift) and the
// contribution registry (ContributionMirror.swift). Each feed keeps its own reader, which turns
// the bytes into its values, and its own reconnect rule. Plan item 5.16 moves the remaining
// stream clients here.

enum ServiceEventStream {
    /// Reads `path` until the connection ends, handing every byte of the body to `consume`. The
    /// transport appends the HTTP status as a `commander-http-status` line, which
    /// `AGUIEventStreamParser` reads. It returns when the service closes the feed and throws when
    /// `consume` throws, when the task is cancelled or when the transport can't start.
    ///
    /// No bearer credential: the owner socket is the boundary. The service heartbeats with
    /// comments, so a feed silent for `silence` seconds is treated as gone.
    static func read(socket: String, path: String, silence: Int = 60, consume: (UInt8) throws -> Void) async throws {
        let client = Process()
        let pipe = Pipe()
        client.executableURL = URL(filePath: "/usr/bin/curl")
        client.arguments = [
            "--disable", "--silent", "--fail", "--no-buffer", "--noproxy", "*",
            "--connect-timeout", "3", "--speed-limit", "1", "--speed-time", "\(silence)",
            "--unix-socket", socket, "--header", "Accept: text/event-stream",
            "--write-out", "\ncommander-http-status: %{http_code}\n",
            "http://localhost\(path)"
        ]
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
