import Foundation
import Testing
@testable import AgentCommander

@MainActor struct NetworkGrantLinkTests {
    @Test func grantAddressNamesOneGrantAndCarriesNoRevokeAction() throws {
        let link = try #require(NetworkGrantLink(server: "relay-1", grant: "grant/a%20b"))
        let url = try #require(link.url)
        #expect(url.absoluteString == "agentcommander://network/shared?server=relay-1&grant=grant%2Fa%2520b")
        #expect(NetworkGrantLink(address: url.absoluteString) == link)
        #expect(NetworkSystemPlugin.request(in: [url]) == link.request)
        let catalog = CommanderOpenCatalog(places: [NetworkPlace.shared], has: { _, _ in false })
        #expect(link.request.destination(in: catalog) == CommanderOpenDestination(
            place: NetworkPlace.shared, server: link.server, item: .grant(link.grant), isAwaited: true))

        for suffix in ["&revoke=true", "&grant=other", "&token=x", "#fragment"] {
            #expect(NetworkGrantLink(address: url.absoluteString + suffix) == nil)
        }
        for id in ["", "%ZZ", "%00"] {
            #expect(NetworkGrantLink(address: "agentcommander://network/shared?server=relay-1&grant=" + id) == nil)
        }
        #expect(NetworkGrantLink(address: "agentcommander://network/shared?server=relay-1") == nil)
    }
}
