import Foundation

// Backend results mirror the internal C ABI. This is a trusted in-process
// interface, not an IPC identity or a policy decision. Validation failure
// retires the backend handle; close is attempted at most once by this owner.
// Open must return a zero handle on failure. A backend that violates this
// contract leaves ownership uncertain; the owner cannot safely close an
// unverified handle that might belong to another operation.
protocol BrokerAnchorBackend: AnyObject {
    func open() -> (Int32, UInt64)
    func validate(_ handle: UInt64) -> Int32
    func close(_ handle: UInt64) -> Int32
}

enum BrokerAnchorError: Error, Equatable {
    case unavailable
    case unsupported
    case invalidHandle
    case closed
}

private func anchorError(_ status: Int32) -> BrokerAnchorError {
    switch status {
    case 2: return .invalidHandle
    case 3: return .unsupported
    default: return .unavailable
    }
}

// This owner is not a protected store. The handle never proves checkout
// exclusion, signer enrollment, session identity, worker isolation or access.
// Backend calls run synchronously under the lock and must not re-enter this
// owner. A stalled backend can block validate, close or deinitialization.
final class BrokerAnchorOwner {
    private let lock = NSLock()
    private let backend: BrokerAnchorBackend
    private var handle: UInt64?

    init(backend: BrokerAnchorBackend) throws {
        let (status, opened) = backend.open()
        guard status == 0, opened != 0 else {
            throw status == 0 ? BrokerAnchorError.unavailable : anchorError(status)
        }
        self.backend = backend
        self.handle = opened
    }

    func validate() throws {
        lock.lock()
        defer { lock.unlock() }
        guard let handle else { throw BrokerAnchorError.closed }
        let status = backend.validate(handle)
        guard status == 0 else {
            // The C backend retires a handle on any validation failure.
            self.handle = nil
            throw anchorError(status)
        }
    }

    func close() throws {
        lock.lock()
        defer { lock.unlock() }
        guard let handle else { throw BrokerAnchorError.closed }
        self.handle = nil
        let status = backend.close(handle)
        guard status == 0 else { throw anchorError(status) }
    }

    deinit {
        // Last-resort release only. Errors are not retried and cannot be
        // reported from deinit; callers should explicitly close the owner.
        try? close()
    }
}
