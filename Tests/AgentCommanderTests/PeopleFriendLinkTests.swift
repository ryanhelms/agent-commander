import Foundation
import Testing
@testable import AgentCommander

@MainActor @Suite struct PeopleFriendLinkTests {
    private let home = NetworkFriendTarget(server: "s-fixture-home", handle: "fixture-sam")
    private let studio = NetworkFriendTarget(server: "s-fixture-studio", handle: "fixture-sam")
    private let address = "agentcommander://people/friends?server=s-fixture-home&person=fixture-sam"

    @Test func onlyTheTwoExactLinkFieldsAreAccepted() throws {
        let link = try #require(PeopleFriendLink(address: address))
        #expect(link.server == home.server && link.handle == home.handle)
        #expect(link.url?.absoluteString == address)
        #expect(PeopleFriendLink(address: "AgentCommander://PEOPLE/friends?person=fixture-sam&server=s-fixture-home") == link)
        #expect(link.request.landingCrumbs == ["People"])
        for extra in ["invite", "grant", "remove", "token", "person", "server"] {
            #expect(PeopleFriendLink(address: address + "&\(extra)=x") == nil)
        }
        for malformed in [
            address + "#remove",
            address.replacingOccurrences(of: "people/", with: "user@people/"),
            address.replacingOccurrences(of: "people/", with: "people:80/"),
            address.replacingOccurrences(of: "/friends?", with: "/friends/other?"),
            "agentcommander://people/friends?person=fixture-sam",
            "agentcommander://people/friends?server=s-fixture-home&person=",
            "agentcommander://people/friends?server=s-fixture-home&person=fixture%2",
            "agentcommander://people/friends?server=s-fixture-home&person=fixture%0A",
        ] {
            #expect(PeopleFriendLink(address: malformed) == nil, "\(malformed)")
        }
        let escaped = try #require(PeopleFriendLink(server: "example/north", handle: "sam%26&team"))
        let escapedURL = try #require(escaped.url)
        #expect(PeopleFriendLink(url: escapedURL) == escaped)
    }

    @Test func anExactRequestSurvivesColdStartAndTheWarmRequestReplacesIt() throws {
        var shown: [CommanderOpenRequest] = []
        let router = CommanderWindowRouter(present: {})
        let cold = try #require(PeopleFriendLink(address: address)).request
        let warmLink = try #require(PeopleFriendLink(server: studio.server, handle: studio.handle))
        let invite = try #require(URL(string: "agentcommander://join?server=https%3A%2F%2Fexample.test&code=fixture"))
        let urls = try [#require(URL(string: address)), invite, #require(warmLink.url)]

        #expect(PeopleFriendLink.request(in: urls) == warmLink.request)
        #expect(PeopleFriendLink.request(in: [invite]) == nil)
        router.open(cold)
        #expect(router.waiting == cold)
        router.attach { shown.append($0) }
        router.open(warmLink.request)
        #expect(shown == [cold, warmLink.request])
        #expect(router.waiting == nil)

        let catalog = CommanderOpenCatalog(places: [NetworkPlace.people, NetworkPlace.handoffs]) { _, _ in false }
        #expect(cold.destination(in: catalog) == CommanderOpenDestination(place: NetworkPlace.people, server: home.server,
                                                                        item: .person(handle: home.handle), isAwaited: true))
        let wrongPlace = CommanderOpenRequest(place: NetworkPlace.handoffs, server: home.server,
                                              item: .person(handle: home.handle), isLink: true)
        #expect(wrongPlace.destination(in: catalog).item == nil)
    }

    @Test func aFriendOnlyResolvesOnTheNamedVisibleServer() throws {
        let other = group(studio, visible: true, title: "Sam on Studio")
        let listed = group(home, visible: true, title: "Sam at Home")
        let hidden = group(home, visible: false, title: "Cached Sam")
        #expect(home.listed(in: [other, hidden]) == nil)
        #expect(home.listed(in: [other, listed])?.person.title == "Sam at Home")
        #expect(studio.listed(in: [listed, other])?.person.title == "Sam on Studio")
        #expect(home.rowID != studio.rowID)
        #expect(NetworkFriendTarget(server: "a/b", handle: "c").rowID != NetworkFriendTarget(server: "a", handle: "b/c").rowID)

        let exact = MultiplayerActivityEvent(server: home.server, seq: 1, kind: "member.joined", actor: home.handle)
        let elsewhere = MultiplayerActivityEvent(server: studio.server, seq: 2, kind: "member.joined", actor: home.handle)
        let anotherFriend = MultiplayerActivityEvent(server: home.server, seq: 3, kind: "member.joined", actor: "somebody")
        #expect(home.activity(in: [elsewhere, exact, anotherFriend]) == [exact])
    }

    @Test func repeatedLinksGetIndependentGraceAndPerServerReviewModes() async {
        let state = NetworkPagesLiveState()
        state.selection.personReview.setMode(.full, for: home.rowID)
        state.selection.friend = "pending-request"
        state.selection.grant = home.server
        state.open(linkedFriend: home.handle, on: home.server, grace: .milliseconds(25))
        #expect(state.selection.person == home && state.selection.lookingForPerson)
        #expect(state.selection.friend == nil && state.selection.grant == nil)
        state.open(linkedFriend: home.handle, on: home.server, grace: .seconds(5))
        try? await Task.sleep(for: .milliseconds(70))
        #expect(state.selection.person == home && state.selection.lookingForPerson)

        state.open(linkedFriend: studio.handle, on: studio.server, grace: .zero)
        for _ in 0..<200 where state.selection.lookingForPerson {
            try? await Task.sleep(for: .milliseconds(10))
        }
        #expect(state.selection.person == studio && !state.selection.lookingForPerson)
        #expect(state.selection.personReview.mode(for: home.rowID) == .full)
        #expect(state.selection.personReview.mode(for: studio.rowID) == .aside)
    }

    private func group(_ target: NetworkFriendTarget, visible: Bool, title: String) -> MultiplayerFriendGroup {
        MultiplayerFriendGroup(server: MultiplayerServerSummary(id: target.server, url: "https://example.test", name: target.server),
                               friends: [], incoming: [], isOnline: visible, people: [
                                MultiplayerContactEntry(server: target.server, handle: target.handle, displayName: title,
                                                        presence: .online, statusMessage: "", hasAvatar: false, alsoOn: [])
                               ])
    }
}
