import Foundation

private let serviceName = "local.agentcommander.broker"

final class Diagnostic: NSObject, BrokerHandshake {
    func handshake(_ version: Int, nonce: String, reply: @escaping (Int, String, Int32) -> Void) {
        guard version == 1, validNonce(nonce) else { reply(0, "", 0); return }
        reply(1, nonce, getpid())
    }
}

final class DiagnosticListener: NSObject, NSXPCListenerDelegate {
    let requirement: PeerRequirement
    init(_ requirement: PeerRequirement) { self.requirement = requirement }

    func listener(_ listener: NSXPCListener, shouldAcceptNewConnection connection: NSXPCConnection) -> Bool {
        connection.setCodeSigningRequirement(requirement.text)
        connection.exportedInterface = NSXPCInterface(with: BrokerHandshake.self)
        connection.exportedObject = Diagnostic()
        connection.resume()
        return true
    }
}

@main enum BrokerMain {
    static func main() {
        guard #available(macOS 13.0, *), CommandLine.arguments.count == 2 else { exit(1) }
        let action = CommandLine.arguments[1]
        let role: BrokerRole
        switch action {
        case "serve": role = .broker
        case "probe": role = .client
        default: exit(1)
        }
        do {
            let requirement = try peerRequirement(for: role, inspector: SystemSigningInspector())
            if role == .broker {
                let delegate = DiagnosticListener(requirement)
                let listener = NSXPCListener(machServiceName: serviceName)
                listener.delegate = delegate
                listener.resume()
                withExtendedLifetime(delegate) { dispatchMain() }
            }
            probe(requirement)
        } catch {
            // Fail before creating either the listener or the connection.
            fputs("diagnostic unavailable\n", stderr)
            exit(1)
        }
    }

    static func probe(_ requirement: PeerRequirement) -> Never {
        let completion = Completion()
        let connection = NSXPCConnection(machServiceName: serviceName, options: .privileged)
        connection.remoteObjectInterface = NSXPCInterface(with: BrokerHandshake.self)
        connection.setCodeSigningRequirement(requirement.text)
        connection.interruptionHandler = { completion.finish(.unavailable) }
        connection.invalidationHandler = { completion.finish(.unavailable) }
        connection.resume()
        let remote = connection.remoteObjectProxyWithErrorHandler { _ in completion.finish(.unavailable) } as? BrokerHandshake
        guard let remote else { connection.invalidate(); exit(1) }
        // Non-secret only: incoming peer requirements do not prevent an
        // untrusted recipient from seeing this initial outgoing message.
        let nonce = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        remote.handshake(1, nonce: nonce) { version, echoed, peerPID in
            completion.finish(version == 1 && echoed == nonce && validNonce(nonce) && peerPID > 0 && peerPID != getpid() ? .accepted : .rejected)
        }
        let result = completion.wait()
        connection.invalidate()
        if result == .accepted {
            print("diagnostic handshake completed; signer enrollment and authorization remain unverified")
            exit(0)
        }
        fputs("diagnostic unavailable\n", stderr)
        exit(1)
    }
}
