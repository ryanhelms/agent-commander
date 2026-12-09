import Foundation

// A single waiter observes the first terminal result. Callbacks may arrive on
// different queues, and an XPC invalidation can race the reply and timeout.
enum Outcome: String {
    case accepted, rejected, peerMismatch, unavailable, timedOut
}

final class Completion {
    private let lock = NSLock()
    private let done = DispatchSemaphore(value: 0)
    private let deadline: DispatchTime
    private let now: () -> UInt64
    private var result: Outcome?

    init(deadline: DispatchTime = .now() + 5, now: @escaping () -> UInt64 = { DispatchTime.now().uptimeNanoseconds }) {
        self.deadline = deadline
        self.now = now
    }

    func finish(_ value: Outcome) {
        lock.lock()
        guard result == nil else { lock.unlock(); return }
        // Check at the linearization point: a callback that obtains the lock
        // after the deadline cannot win while the waiter is latching timeout.
        result = now() >= deadline.uptimeNanoseconds ? .timedOut : value
        lock.unlock()
        done.signal()
    }

    func wait(onTimeout: () -> Void = {}) -> Outcome {
        if done.wait(timeout: deadline) == .timedOut {
            onTimeout() // Test-only ordering hook; the client uses the default.
            finish(.timedOut)
        }
        lock.lock()
        defer { lock.unlock() }
        return result ?? .unavailable
    }

    func snapshot() -> Outcome? {
        lock.lock()
        defer { lock.unlock() }
        return result
    }
}
