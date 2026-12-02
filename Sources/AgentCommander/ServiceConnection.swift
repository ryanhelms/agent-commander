import Foundation
import Observation

/// Shared service selection and connection state for a window. Each client reads the same
/// endpoint. A generation change invalidates subscriptions, including a resume on the same
/// socket. A switch also invalidates state from the previous service.
@Observable @MainActor
final class ServiceConnection {
    enum State: Equatable { case connecting, online, offline(String) }
    enum Change { case switched, resumed }

    let endpoint: ServiceEndpoint
    let writer: ServiceClient
    let reader: ServiceClient
    private(set) var generation = 0
    /// Mutations keep their identity on a resume and discard results when the service changes.
    private(set) var selection = 0
    private(set) var host: String?
    var state: State = .connecting

    @ObservationIgnored var didChange: @MainActor (Change) -> Void = { _ in }
    @ObservationIgnored private var interruptedHost: String?

    init(endpoint: ServiceEndpoint, environment: [String: String] = ProcessInfo.processInfo.environment) {
        self.endpoint = endpoint
        writer = ServiceClient(environment: environment, endpoint: endpoint)
        reader = ServiceClient(environment: environment, endpoint: endpoint)
        host = endpoint.remote?.destination
    }

    func serviceSwitched() {
        host = endpoint.remote?.destination
        selection += 1
        advance(.switched)
    }

    func serviceInterrupted(host: String) {
        interruptedHost = host
        state = .offline(Self.interrupted(host))
    }

    func serviceResumed() {
        advance(.resumed)
    }

    private func advance(_ change: Change) {
        interruptedHost = nil
        state = .connecting
        generation += 1
        didChange(change)
    }

    @discardableResult func markOnline() -> Bool {
        let changed = state != .online
        state = .online
        return changed
    }

    func reportFailure(_ reason: String) {
        state = .offline(interruptedHost.map(Self.interrupted) ?? reason)
    }

    private static func interrupted(_ host: String) -> String {
        "The connection to \(host) dropped. Reconnecting."
    }
}
