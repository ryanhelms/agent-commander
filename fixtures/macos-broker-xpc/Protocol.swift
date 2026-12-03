import Foundation

// The fixture deliberately accepts only a non-secret challenge. It supplies no
// credentials, grants, storage, production identity, or authorization.
@objc protocol BrokerHandshake {
    func handshake(_ version: Int, nonce: String, reply: @escaping (Int, String, Int32) -> Void)
}

func validNonce(_ nonce: String) -> Bool {
    nonce.utf8.count == 32 && nonce.utf8.allSatisfy {
        (48...57).contains($0) || (97...102).contains($0)
    }
}
