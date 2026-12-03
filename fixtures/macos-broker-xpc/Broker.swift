import Foundation

final class Handshake: NSObject, BrokerHandshake {
    func handshake(_ version: Int, nonce: String, reply: @escaping (Int, String, Int32) -> Void) {
        // Fixture-only stalled response exercises the client's deadline.
        if version == 99 { return }
        guard version == 1, validNonce(nonce) else {
            reply(0, "", 0)
            return
        }
        reply(1, nonce, getpid())
    }
}

final class Listener: NSObject, NSXPCListenerDelegate {
    let requiredClient: String
    init(_ requiredClient: String) { self.requiredClient = requiredClient }

    func listener(_ listener: NSXPCListener, shouldAcceptNewConnection connection: NSXPCConnection) -> Bool {
        connection.setCodeSigningRequirement(requiredClient)
        connection.exportedInterface = NSXPCInterface(with: BrokerHandshake.self)
        connection.exportedObject = Handshake()
        connection.resume()
        return true
    }
}

@main enum Broker {
    static func main() {
        guard #available(macOS 13.0, *),
              let cdhash = Bundle.main.object(forInfoDictionaryKey: "FixtureClientCDHash") as? String,
              cdhash.count == 40, cdhash.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }) else {
            exit(1)
        }
        let delegate = Listener("cdhash H\"\(cdhash)\"")
        let listener = NSXPCListener.service()
        listener.delegate = delegate
        listener.resume()
        withExtendedLifetime(delegate) { dispatchMain() }
    }
}
