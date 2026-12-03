import Foundation
import Testing
@testable import AgentCommander

@MainActor struct NetworkThreadLinkTests {
    @Test func exactThreadAddressRoundTripsAndWaitsForItsVisibleList() throws {
        let target = NetworkThreadTarget(server: "relay-1", request: "request/a%20b")
        let link = try #require(NetworkThreadLink(target: target))
        let url = try #require(link.url)
        #expect(url.absoluteString == "agentcommander://network/threads?server=relay-1&thread=request%2Fa%2520b")
        #expect(NetworkThreadLink(address: url.absoluteString) == link)
        #expect(NetworkSystemPlugin.request(in: [url]) == link.request)
        let cold = link.request.destination(in: CommanderOpenCatalog(places: [NetworkPlace.threads], has: { _, _ in false }))
        #expect(cold.isAwaited && cold.server == target.server && cold.item == .thread(request: target.request, title: ""))

        for suffix in ["&answer=allow", "&thread=other", "&token=x", "#fragment"] {
            #expect(NetworkThreadLink(address: url.absoluteString + suffix) == nil)
        }
        for argument in ["", "%ZZ", "%00"] {
            #expect(NetworkThreadLink(address: "agentcommander://network/threads?server=relay-1&thread=" + argument) == nil)
        }
    }
}
