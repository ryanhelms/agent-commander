import Foundation

enum AGUIStreamError: LocalizedError {
    case unsupported
    case badFrame
    case disconnected

    var errorDescription: String? {
        switch self {
        case .unsupported: "The local service needs an update to stream AG-UI."
        case .badFrame: "The live console feed lost sync. Reconnecting."
        case .disconnected: "The live console feed disconnected. Reconnecting."
        }
    }
}

/// Splits a `text/event-stream` body into event payloads, one byte at a time. It also reads the
/// HTTP status line the transport appends after the body.
struct AGUIEventStreamParser {
    enum Output: Equatable {
        /// The joined `data` lines of one complete event.
        case event([UInt8])
        case status(Int)
    }

    /// The default bound on the bytes in a single line.
    static let lineLimit = 256 << 20
    static let statusField = Array("commander-http-status".utf8)

    private var line: [UInt8] = []
    private var data: [UInt8] = []
    private var hasData = false
    private var afterCarriageReturn = false
    private let maximumLine: Int
    /// The most `data` bytes one event may join. Nil leaves only the line bound.
    private let maximumEvent: Int?

    /// Callers can set tighter bounds on the line and on the combined event payload.
    init(lineLimit: Int = AGUIEventStreamParser.lineLimit, eventLimit: Int? = nil) {
        maximumLine = lineLimit
        maximumEvent = eventLimit
    }

    /// Feeds one byte. An event is returned at the blank line that ends it, so a frame cut off
    /// by a disconnect is never delivered.
    mutating func consume(_ byte: UInt8) throws -> Output? {
        if byte == 0x0A, afterCarriageReturn {
            afterCarriageReturn = false
            return nil
        }
        afterCarriageReturn = byte == 0x0D
        guard byte == 0x0A || byte == 0x0D else {
            guard line.count < maximumLine else { throw AGUIValueError("An event line is too long") }
            line.append(byte)
            return nil
        }
        defer { line.removeAll(keepingCapacity: line.capacity <= 1 << 16) }
        if line.isEmpty {
            guard hasData else { return nil }
            defer {
                data = []
                hasData = false
            }
            return .event(data)
        }
        let colon = line.firstIndex(of: UInt8(ascii: ":")) ?? line.endIndex
        guard colon > 0 else { return nil } // a comment, which the service uses as its heartbeat
        var start = min(colon + 1, line.endIndex)
        if start < line.endIndex, line[start] == 0x20 { start += 1 }
        let field = line[..<colon]
        if field.elementsEqual("data".utf8) {
            if let maximumEvent, data.count + (line.endIndex - start) + 1 > maximumEvent {
                throw AGUIValueError("An event is too long")
            }
            if hasData { data.append(0x0A) }
            data.append(contentsOf: line[start...])
            hasData = true
        } else if field.elementsEqual(Self.statusField) {
            return Int(String(decoding: line[start...], as: UTF8.self)).map(Output.status)
        }
        return nil
    }
}

/// Reconnect backoff shared by feeds that retry after a connection failure.
enum EventStreamRetry {
    static let maximumDelayFailureCount = 6

    /// 1, 2, 4, 8, 16 and then 30 seconds between attempts.
    static func delay(afterFailures failures: Int) -> Duration {
        .seconds(min(30, 1 << min(max(failures - 1, 0), 5)))
    }

    static func sleep(afterFailures failures: Int) async throws {
        try await Task.sleep(for: delay(afterFailures: failures))
    }
}
