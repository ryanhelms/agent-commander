import Foundation
import Security

// These are component roles, not user-configured signer identities or grants.
enum BrokerRole: String {
    case broker = "local.agentcommander.broker"
    case client = "local.agentcommander.broker-client"

    // The broker exposes only a non-secret diagnostic to these fixed roles.
    // A same-team signature does not identify a service instance or session.
    var peerPredicate: String {
        switch self {
        case .broker:
            return "(identifier \"local.agentcommander.broker-client\" or identifier \"local.agentcommander.service\")"
        case .client:
            return "identifier \"local.agentcommander.broker\""
        }
    }
}

enum IdentityError: Error { case unavailable }

struct SigningFacts: Equatable {
    let identifier: String
    let team: String
    let hasCertificates: Bool
    let hasCMS: Bool
}

// Fact extraction before validity checking may only reject. The second read
// follows a successful dynamic signature check and must match the first.
protocol SigningInspector {
    func facts() throws -> SigningFacts
    func checkAppleAnchor() throws
}

struct PeerRequirement {
    let text: String
}

func peerRequirement(for role: BrokerRole, inspector: SigningInspector) throws -> PeerRequirement {
    func valid(_ facts: SigningFacts) -> Bool {
        facts.identifier == role.rawValue && facts.hasCertificates && facts.hasCMS &&
        facts.team.utf8.count == 10 && facts.team.utf8.allSatisfy {
            (48...57).contains($0) || (65...90).contains($0)
        }
    }
    let preliminary = try inspector.facts()
    guard valid(preliminary) else { throw IdentityError.unavailable }
    try inspector.checkAppleAnchor()
    let checked = try inspector.facts()
    guard valid(checked), checked == preliminary else { throw IdentityError.unavailable }
    // A valid signature from the same Apple-issued team is a relationship,
    // not proof of the intended distribution, user, session, or authorization.
    return PeerRequirement(text: "anchor apple generic and certificate leaf[subject.OU] = \"\(checked.team)\" and \(role.peerPredicate)")
}

final class SystemSigningInspector: SigningInspector {
    private let code: SecCode

    init() throws {
        var current: SecCode?
        guard SecCodeCopySelf(SecCSFlags(), &current) == errSecSuccess, let current else {
            throw IdentityError.unavailable
        }
        code = current
    }

    func facts() throws -> SigningFacts {
        var info: CFDictionary?
        // SecCode.h explicitly permits a SecCodeRef for this C API, although
        // Swift imports its parameter as SecStaticCode rather than SecCode.
        let signingCode = unsafeBitCast(code, to: SecStaticCode.self)
        guard SecCodeCopySigningInformation(signingCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let values = info as? [String: Any],
              let identifier = values[kSecCodeInfoIdentifier as String] as? String,
              let team = values[kSecCodeInfoTeamIdentifier as String] as? String else {
            throw IdentityError.unavailable
        }
        let certificates = values[kSecCodeInfoCertificates as String] as? [Any]
        let cms = values[kSecCodeInfoCMS as String] as? Data
        return SigningFacts(identifier: identifier, team: team,
                            hasCertificates: !(certificates?.isEmpty ?? true),
                            hasCMS: !(cms?.isEmpty ?? true))
    }

    func checkAppleAnchor() throws {
        var requirement: SecRequirement?
        guard SecRequirementCreateWithString("anchor apple generic" as CFString, SecCSFlags(), &requirement) == errSecSuccess,
              let requirement,
              SecCodeCheckValidity(code, SecCSFlags(), requirement) == errSecSuccess else {
            throw IdentityError.unavailable
        }
    }
}
