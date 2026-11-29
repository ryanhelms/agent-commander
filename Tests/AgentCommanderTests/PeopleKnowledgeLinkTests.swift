import Foundation
import Testing
@testable import AgentCommander

// Links to a People person and to a Teams Knowledge item on a named version:
//   1. Each writes one canonical address with server-scoped IDs and reads it back. An older
//      knowledge link, with no version, reads and writes exactly as before.
//   2. A version is a positive whole number in decimal; every other spelling is rejected whole.
//   3. A link only shows: no key shares, revokes, installs or copies.
//   4. A person link is kept on a cold start and People says it is looking; a knowledge link is
//      still checked against the catalog, as it always was.
//   5. Opening either puts away a form drawn for something else, and a named version that can't
//      be read is said and never installed in place of the latest.

@MainActor @Suite struct PeopleKnowledgeLinkTests {
    static let server = "srv-studio"
    static let person = "agentcommander://people/friends?server=srv-studio&person=mara"
    /// The old guess at a person's address: People is no Network place, so it names nothing.
    static let notAPlace = "agentcommander://network/people?server=srv-studio&person=mara"
    static let older = "agentcommander://teams/knowledge?server=srv-studio&item=k-1"
    static let versioned = "agentcommander://teams/knowledge?server=srv-studio&item=k-1&version=2"

    // MARK: Addresses

    @Test func anOlderKnowledgeLinkReadsTheLatestAndWritesTheSameAddress() throws {
        let request = try #require(CommanderLinkCodec.request(from: Self.older))
        #expect(request.item == .knowledge("k-1", version: nil))
        #expect(CommanderLinkCodec.url(for: request)?.absoluteString == Self.older)
    }

    @Test func aVersionedKnowledgeLinkAndAPersonLinkRoundTrip() throws {
        for address in [Self.versioned, Self.person] {
            let request = try #require(CommanderLinkCodec.request(from: address), "\(address)")
            #expect(request.server == Self.server)
            #expect(request.isLink)
            #expect(CommanderLinkCodec.url(for: request)?.absoluteString == address)
        }
        #expect(CommanderLinkCodec.request(from: Self.versioned)?.item == .knowledge("k-1", version: 2))
        #expect(CommanderLinkCodec.request(from: Self.person)?.item == .person(handle: "mara"))
        // A handle is percent-encoded once, like every other ID.
        let odd = CommanderOpenRequest(place: NetworkPlace.people, server: Self.server, item: .person(handle: "mara lee"))
        #expect(CommanderLinkCodec.url(for: odd)?.absoluteString == "agentcommander://people/friends?server=srv-studio&person=mara%20lee")
    }

    @Test(arguments: ["0", "-1", "+2", "02", "2.0", "abc", "1e3", "%32x", "99999999999999999999"])
    func aVersionNotWrittenAsAPositiveWholeNumberIsRejected(_ version: String) {
        #expect(CommanderLinkCodec.request(from: "\(Self.older)&version=\(version)") == nil, "\(version)")
        #expect(CommanderLinkCodec.version(version) == nil)
    }

    @Test func aPersonOrVersionLinkMissingItsServerOrIDIsRejected() {
        for address in [Self.notAPlace,
                        "agentcommander://people/friends?person=mara",
                        "agentcommander://people/friends?server=srv-studio",
                        "agentcommander://people/friends?server=srv-studio&person=",
                        "agentcommander://teams/knowledge?server=srv-studio&version=2",
                        "agentcommander://teams/knowledge?server=srv-studio&item=k-1&version=",
                        "\(Self.versioned)&version=3",
                        // A version belongs to a knowledge item, not a person.
                        "\(Self.person)&version=2"] {
            #expect(CommanderLinkCodec.request(from: address) == nil, "\(address)")
        }
    }

    @Test(arguments: ["install", "share", "revoke", "copy", "destination", "path", "handle", "friend"])
    func aKeyThatWouldActIsRejected(_ key: String) {
        for address in [Self.person, Self.older, Self.versioned] {
            #expect(CommanderLinkCodec.request(from: "\(address)&\(key)=1") == nil, "\(address)&\(key)")
        }
    }

    // MARK: Cold and warm

    @Test func aPersonLinkIsKeptOnAColdStartAndAKnowledgeLinkIsChecked() throws {
        let cold = CommanderOpenCatalog(places: [NetworkPlace.people, TeamsPlace.knowledge]) { _, _ in false }
        let person = try #require(CommanderLinkCodec.request(from: Self.person))
        #expect(person.destination(in: cold) == CommanderOpenDestination(place: NetworkPlace.people, server: Self.server,
                                                                          item: .person(handle: "mara"), isAwaited: true))
        // As before: a knowledge item nothing lists yet opens Knowledge alone, whatever the version.
        let knowledge = try #require(CommanderLinkCodec.request(from: Self.versioned))
        #expect(knowledge.destination(in: cold) == CommanderOpenDestination(place: TeamsPlace.knowledge))
        let warm = CommanderOpenCatalog(places: [TeamsPlace.knowledge]) { _, _ in true }
        #expect(knowledge.destination(in: warm) == CommanderOpenDestination(place: TeamsPlace.knowledge, server: Self.server,
                                                                             item: .knowledge("k-1", version: 2)))
        #expect(person.landingCrumbs == ["People"])
    }

    // MARK: People

    @Test func aLinkedPersonIsSelectedByTheSameKeyAsTheirRow() {
        let mara = MultiplayerContactEntry(server: Self.server, handle: "mara", displayName: "Mara", presence: .offline,
                                           statusMessage: "", hasAvatar: false, alsoOn: [])
        #expect(PeopleSelection.key(handle: "mara", on: Self.server) == PeopleSelection.key(mara))
        #expect(PeopleSelection.isPerson(PeopleSelection.key(mara)))
        #expect(!PeopleSelection.isPerson("fr-1"))
        #expect(!PeopleSelection.isPerson(nil))
    }

    @Test func aPersonKeyIsReadBackAgainstTheListedServersWithoutSplittingAnID() throws {
        let key = PeopleSelection.key(handle: "mara", on: "team/relay")
        let named = try #require(PeopleSelection.named(key, servers: ["team", "team/relay", "srv-studio"]))
        #expect(named.server == "team/relay")
        #expect(named.handle == "mara")
        #expect(PeopleSelection.named(key, servers: ["srv-studio"]) == nil)
        #expect(PeopleSelection.named("fr-1", servers: ["srv-studio"]) == nil)
    }

    @Test func choosingALinkedPersonPutsTheGrantSheetAway() {
        var current = NetworkPagesSelection()
        current.grant = Self.server
        let next = PeoplePage.selection(current, choosing: PeopleSelection.key(handle: "mara", on: Self.server))
        #expect(next.friend == PeopleSelection.key(handle: "mara", on: Self.server))
        #expect(next.grant == nil)
    }

    @Test func anUnlistedPersonIsLookedForThenSaidToBeMissing() {
        let looking = PeopleUnlistedPerson.text(handle: "mara", serverName: "Studio", isSettled: false)
        let missing = PeopleUnlistedPerson.text(handle: "mara", serverName: "Studio", isSettled: true)
        #expect(looking.hasPrefix("Looking for mara"))
        #expect(missing.contains("doesn’t list mara"))
        #expect(PeopleUnlistedPerson.text(handle: nil, serverName: nil, isSettled: true).contains("Add the server"))
    }

    // MARK: Knowledge

    @Test func openingAKnowledgeLinkPutsAwayAComposerAndAConfirmation() {
        var current = TeamsPagesSelection()
        current.composer = .knowledge(server: Self.server)
        current.confirming = .install(TeamsInstallDraft(server: Self.server, item: "k-2", name: "Review checklist",
                                                        kind: "prompt", destination: .clipboard))
        current.knowledgeVersion = 1
        let key = TeamsKey.make("k-1", on: Self.server)
        let next = current.opening(knowledge: key, version: 2)
        #expect(next.knowledge == key)
        #expect(next.knowledgeVersion == 2)
        #expect(next.composer == nil)
        #expect(next.confirming == nil)
        #expect(current.opening(knowledge: key, version: nil).knowledgeVersion == nil)
    }

    @Test func aNamedVersionIsReadOnlyWhenTheVersionsHoldIt() throws {
        var content = TeamsSample.content
        let server = try #require(content.servers.first { $0.knowledge.contains { $0.id == "k-1" } }?.id)
        let item = try #require(content.item(TeamsKey.make("k-1", on: server))?.item)
        #expect(item.version == 3)
        #expect(content.named(item, version: nil, on: server) == .shown)
        #expect(content.named(item, version: 3, on: server) == .shown)
        #expect(content.named(item, version: 2, on: server) == .shown)
        #expect(content.reading(item, version: 2, on: server).version == 2)
        #expect(content.named(item, version: 9, on: server) == .missing(9))
        // Read as the latest while missing: the inspector says so and offers no Install.
        #expect(content.reading(item, version: 9, on: server).version == 3)

        let key = TeamsKey.make("k-1", on: server)
        content.versions[key] = .loading
        #expect(content.named(item, version: 2, on: server) == .looking(2))
        content.versions[key] = .failed("Offline.")
        #expect(content.named(item, version: 2, on: server) == .looking(2))
        content.versions[key] = nil
        #expect(content.named(item, version: 2, on: server) == .looking(2))
    }

    @Test func aNamedVersionThatCantBeReadIsSaid() {
        let none: MultiplayerLoad<[MultiplayerKnowledgeItem]> = .loading
        #expect(TeamsKnowledgePage.namedNote(.shown, versions: none, latest: 3) == nil)
        #expect(TeamsKnowledgePage.namedNote(.looking(2), versions: none, latest: 3)?.hasPrefix("Looking for version 2") == true)
        #expect(TeamsKnowledgePage.namedNote(.looking(2), versions: .failed("Offline."), latest: 3)?.hasPrefix("Couldn’t read") == true)
        #expect(TeamsKnowledgePage.namedNote(.missing(9), versions: .loaded([]), latest: 3)?.hasPrefix("This item has no version 9") == true)
        #expect(TeamsKnowledgePage.namedLamp(.looking(2), versions: none) == .waiting)
        #expect(TeamsKnowledgePage.namedLamp(.looking(2), versions: .failed("Offline.")) == .error)
    }
}
