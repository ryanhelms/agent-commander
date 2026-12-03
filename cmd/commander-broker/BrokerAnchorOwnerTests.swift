import Dispatch
import Foundation

private enum FixtureFailure: Error { case failed(String) }

private func require(_ condition: @autoclosure () -> Bool, _ message: String) throws {
    if !condition() { throw FixtureFailure.failed(message) }
}

private final class FakeAnchorBackend: BrokerAnchorBackend {
    private let lock = NSLock()
    var openResult: (Int32, UInt64) = (0, 1)
    var validationStatus: Int32 = 0
    var closeStatus: Int32 = 0
    var entered: DispatchSemaphore?
    var release: DispatchSemaphore?
    private var validations = 0
    private var closes = 0

    func open() -> (Int32, UInt64) { openResult }
    func validate(_ handle: UInt64) -> Int32 {
        lock.lock()
        validations += 1
        let status = validationStatus
        let entered = self.entered
        let release = self.release
        lock.unlock()
        entered?.signal()
        release?.wait()
        return status
    }
    func close(_ handle: UInt64) -> Int32 {
        lock.lock()
        defer { lock.unlock() }
        closes += 1
        return closeStatus
    }
    func counts() -> (Int, Int) {
        lock.lock()
        defer { lock.unlock() }
        return (validations, closes)
    }
}

private func expectError(_ expected: BrokerAnchorError, _ action: () throws -> Void) throws {
    do {
        try action()
        throw FixtureFailure.failed("expected \(expected)")
    } catch let error as BrokerAnchorError {
        try require(error == expected, "unexpected error \(error)")
    }
}

@main enum BrokerAnchorOwnerTests {
    static func main() throws {
        try openAndClose()
        try failedValidationAndClose()
        try deinitClosesOnce()
        try closeWaitsForValidation()
        print("anchor owner fake-backend checks passed")
    }

    static func openAndClose() throws {
        for (status, handle, expected) in [
            (Int32(0), UInt64(0), BrokerAnchorError.unavailable),
            (Int32(1), UInt64(0), BrokerAnchorError.unavailable),
            (Int32(2), UInt64(0), BrokerAnchorError.invalidHandle),
            (Int32(3), UInt64(0), BrokerAnchorError.unsupported),
            (Int32(99), UInt64(0), BrokerAnchorError.unavailable),
        ] {
            let fake = FakeAnchorBackend()
            fake.openResult = (status, handle)
            try expectError(expected) { _ = try BrokerAnchorOwner(backend: fake) }
        }
        let inconsistent = FakeAnchorBackend()
        inconsistent.openResult = (1, 99)
        try expectError(.unavailable) { _ = try BrokerAnchorOwner(backend: inconsistent) }
        try require(inconsistent.counts().1 == 0, "unverified handle was closed")
        let fake = FakeAnchorBackend()
        let owner = try BrokerAnchorOwner(backend: fake)
        try owner.validate()
        try owner.close()
        try expectError(.closed) { try owner.validate() }
        try expectError(.closed) { try owner.close() }
        let (validations, closes) = fake.counts()
        try require(validations == 1 && closes == 1, "unexpected lifecycle")
    }

    static func failedValidationAndClose() throws {
        let failedValidation = FakeAnchorBackend()
        failedValidation.validationStatus = 1
        let owner = try BrokerAnchorOwner(backend: failedValidation)
        try expectError(.unavailable) { try owner.validate() }
        failedValidation.validationStatus = 0
        try expectError(.closed) { try owner.validate() }
        try expectError(.closed) { try owner.close() }
        try require(failedValidation.counts().0 == 1 && failedValidation.counts().1 == 0,
                    "validation failure did not retire the owner")

        let failedClose = FakeAnchorBackend()
        failedClose.closeStatus = 1
        let another = try BrokerAnchorOwner(backend: failedClose)
        try expectError(.unavailable) { try another.close() }
        try expectError(.closed) { try another.close() }
        try require(failedClose.counts().1 == 1, "failed close was retried")
    }

    static func deinitClosesOnce() throws {
        let fake = FakeAnchorBackend()
        var owner: BrokerAnchorOwner? = try BrokerAnchorOwner(backend: fake)
        try require(owner != nil, "owner was not created")
        owner = nil
        try require(fake.counts().1 == 1, "deinit did not close")
    }

    static func closeWaitsForValidation() throws {
        let fake = FakeAnchorBackend()
        let entered = DispatchSemaphore(value: 0)
        let release = DispatchSemaphore(value: 0)
        let validationDone = DispatchSemaphore(value: 0)
        let closeStarted = DispatchSemaphore(value: 0)
        let closeDone = DispatchSemaphore(value: 0)
        fake.entered = entered
        fake.release = release
        let owner = try BrokerAnchorOwner(backend: fake)
        defer { release.signal() }
        DispatchQueue.global().async {
            try? owner.validate()
            validationDone.signal()
        }
        try require(entered.wait(timeout: .now() + .seconds(2)) == .success, "validate did not enter")
        DispatchQueue.global().async {
            closeStarted.signal()
            try? owner.close()
            closeDone.signal()
        }
        try require(closeStarted.wait(timeout: .now() + .seconds(2)) == .success, "close did not start")
        try require(closeDone.wait(timeout: .now() + .milliseconds(50)) == .timedOut && fake.counts().1 == 0,
                    "close passed an active validation")
        release.signal()
        try require(validationDone.wait(timeout: .now() + .seconds(2)) == .success, "validate did not return")
        try require(closeDone.wait(timeout: .now() + .seconds(2)) == .success, "close did not return")
        try require(fake.counts().0 == 1 && fake.counts().1 == 1, "unexpected concurrent lifecycle")
    }
}
