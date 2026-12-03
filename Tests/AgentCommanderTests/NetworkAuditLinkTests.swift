import Foundation
import Testing
@testable import AgentCommander

@MainActor struct NetworkAuditLinkTests {
    @Test func resourceAddressIsExactAndCannotRequestTheUnfilteredLog() throws {
        let link = try #require(NetworkAuditLink(server: "relay-1", resource: "resource/a%20b"))
        let url = try #require(link.url)
        #expect(url.absoluteString == "agentcommander://network/audit?server=relay-1&resource=resource%2Fa%2520b")
        #expect(NetworkAuditLink(address: url.absoluteString) == link)
        #expect(NetworkSystemPlugin.request(in: [url]) == link.request)
        let catalog = CommanderOpenCatalog(places: [NetworkPlace.audit], has: { _, _ in false })
        #expect(link.request.destination(in: catalog) == CommanderOpenDestination(
            place: NetworkPlace.audit, server: link.server, item: .audit(resource: link.resource), isAwaited: true))

        for suffix in ["&answer=allow", "&resource=other", "&token=x", "#fragment"] {
            #expect(NetworkAuditLink(address: url.absoluteString + suffix) == nil)
        }
        for id in ["", "%ZZ", "%00"] {
            #expect(NetworkAuditLink(address: "agentcommander://network/audit?server=relay-1&resource=" + id) == nil)
        }
        #expect(NetworkAuditLink(address: "agentcommander://network/audit?server=relay-1") == nil)
    }
}
