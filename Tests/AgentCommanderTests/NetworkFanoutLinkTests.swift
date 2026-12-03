import Foundation
import Testing
@testable import AgentCommander

@MainActor struct NetworkFanoutLinkTests {
    @Test func exactFanoutAddressRoundTripsAndCannotCarryActions() throws {
        let target = NetworkFanoutTarget(server: "relay-1", request: "request/a%20b")
        let link = try #require(NetworkFanoutLink(target: target))
        let url = try #require(link.url)
        #expect(url.absoluteString == "agentcommander://network/fan-out?server=relay-1&fanout=request%2Fa%2520b")
        #expect(NetworkFanoutLink(address: url.absoluteString) == link)
        #expect(NetworkSystemPlugin.request(in: [url]) == link.request)

        let catalog = CommanderOpenCatalog(places: [NetworkPlace.fanout], has: { _, _ in false })
        let cold = link.request.destination(in: catalog)
        #expect(cold == CommanderOpenDestination(place: NetworkPlace.fanout, server: target.server,
                                                  item: .fanout(request: target.request), isAwaited: true))
        for suffix in ["&winner=child", "&fanout=other", "&credential=x", "#fragment"] {
            #expect(NetworkFanoutLink(address: url.absoluteString + suffix) == nil)
        }
        for id in ["", "%ZZ", "%00"] {
            #expect(NetworkFanoutLink(address: "agentcommander://network/fan-out?server=relay-1&fanout=" + id) == nil)
        }
    }
}
