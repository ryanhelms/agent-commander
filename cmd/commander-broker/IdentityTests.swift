import Foundation
import Security

final class FakeInspector: SigningInspector {
    var readings: [SigningFacts]
    var checkFailure = false
    var checks = 0
    init(_ readings: [SigningFacts]) { self.readings = readings }
    func facts() throws -> SigningFacts {
        guard !readings.isEmpty else { throw IdentityError.unavailable }
        return readings.removeFirst()
    }
    func checkAppleAnchor() throws {
        checks += 1
        if checkFailure { throw IdentityError.unavailable }
    }
}

@main enum IdentityTests {
    static func main() throws {
        let valid = SigningFacts(identifier: BrokerRole.broker.rawValue, team: "ABCDE12345", hasCertificates: true, hasCMS: true)
        let fake = FakeInspector([valid, valid])
        let peer = try peerRequirement(for: .broker, inspector: fake)
        precondition(fake.checks == 1 && peer.text == "anchor apple generic and certificate leaf[subject.OU] = \"ABCDE12345\" and (identifier \"local.agentcommander.broker-client\" or identifier \"local.agentcommander.service\")")
        var parsed: SecRequirement?
        precondition(SecRequirementCreateWithString(peer.text as CFString, SecCSFlags(), &parsed) == errSecSuccess && parsed != nil)
        let client = SigningFacts(identifier: BrokerRole.client.rawValue, team: valid.team, hasCertificates: true, hasCMS: true)
        let clientPeer = try peerRequirement(for: .client, inspector: FakeInspector([client, client]))
        precondition(clientPeer.text == "anchor apple generic and certificate leaf[subject.OU] = \"ABCDE12345\" and identifier \"local.agentcommander.broker\"")

        for bad in [
            SigningFacts(identifier: "", team: valid.team, hasCertificates: true, hasCMS: true),
            SigningFacts(identifier: BrokerRole.client.rawValue, team: valid.team, hasCertificates: true, hasCMS: true),
            SigningFacts(identifier: valid.identifier, team: "", hasCertificates: true, hasCMS: true),
            SigningFacts(identifier: valid.identifier, team: "ABCDE1234\"", hasCertificates: true, hasCMS: true),
            SigningFacts(identifier: valid.identifier, team: valid.team, hasCertificates: false, hasCMS: true),
            SigningFacts(identifier: valid.identifier, team: valid.team, hasCertificates: true, hasCMS: false),
        ] {
            let inspector = FakeInspector([bad])
            precondition((try? peerRequirement(for: .broker, inspector: inspector)) == nil && inspector.checks == 0)
        }
        let failed = FakeInspector([valid])
        failed.checkFailure = true
        precondition((try? peerRequirement(for: .broker, inspector: failed)) == nil && failed.checks == 1)
        let changed = FakeInspector([valid, SigningFacts(identifier: valid.identifier, team: "ZZZZZ12345", hasCertificates: true, hasCMS: true)])
        precondition((try? peerRequirement(for: .broker, inspector: changed)) == nil)
        let missingSecondRead = FakeInspector([valid])
        precondition((try? peerRequirement(for: .broker, inspector: missingSecondRead)) == nil)
        let missingFirstRead = FakeInspector([])
        precondition((try? peerRequirement(for: .broker, inspector: missingFirstRead)) == nil && missingFirstRead.checks == 0)
        print("injected signing-identity checks passed")
    }
}
