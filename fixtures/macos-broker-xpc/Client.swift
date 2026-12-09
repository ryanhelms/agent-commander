import Foundation

@main enum Client {
    static func main() {
        guard #available(macOS 13.0, *), CommandLine.arguments.count == 4 else { exit(1) }
        let cdhash = CommandLine.arguments[1]
        let version = Int(CommandLine.arguments[2]) ?? -1
        let nonce = CommandLine.arguments[3]
        guard cdhash.count == 40, cdhash.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }) else { exit(1) }
        guard let serviceName = Bundle.main.object(forInfoDictionaryKey: "FixtureServiceName") as? String,
              serviceName.hasPrefix("local.agentcommander.fixture.") else { exit(1) }
        let completion = Completion()
        let connection = NSXPCConnection(serviceName: serviceName)
        connection.remoteObjectInterface = NSXPCInterface(with: BrokerHandshake.self)
        connection.setCodeSigningRequirement("cdhash H\"\(cdhash)\"")
        connection.invalidationHandler = { completion.finish(.unavailable) }
        connection.interruptionHandler = { completion.finish(.unavailable) }
        connection.resume()
        let remote = connection.remoteObjectProxyWithErrorHandler { error in
            fputs("XPC error: \(error)\n", stderr)
            let nsError = error as NSError
            completion.finish(nsError.domain == NSCocoaErrorDomain && nsError.code == 4102 ? .peerMismatch : .unavailable)
        } as? BrokerHandshake
        guard let remote else { connection.invalidate(); exit(1) }
        // Only a non-secret challenge is sent before receipt of a verified reply.
        remote.handshake(version, nonce: nonce) { returnedVersion, returnedNonce, peerPID in
            // PID checks only that this fixture was served by another process;
            // PID is not identity evidence or an authorization decision.
            let valid = returnedVersion == 1 && returnedNonce == nonce && validNonce(nonce) && peerPID > 0 && peerPID != getpid()
            completion.finish(valid ? .accepted : .rejected)
        }
        let outcome = completion.wait()
        connection.invalidate()
        fputs("OUTCOME=\(outcome.rawValue)\n", stderr)
        switch outcome {
        case .accepted: exit(0)
        case .rejected: exit(2)
        case .peerMismatch: exit(3)
        case .unavailable: exit(4)
        case .timedOut: exit(5)
        }
    }
}
