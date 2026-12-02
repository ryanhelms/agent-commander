import Foundation
import Testing
@testable import AgentCommander

@MainActor struct TeamsWorkspaceLinkTests {
    @Test func exactAddressRoundTripsAndRejectsMisplacedCards() throws {
        let link = try #require(TeamsWorkspaceLink(server: "relay-1", workspace: "team/a", band: .board, card: "card%2Fb"))
        let url = try #require(link.url)
        #expect(url.absoluteString == "agentcommander://teams/workspaces?server=relay-1&workspace=team%2Fa&band=board&card=card%252Fb")
        #expect(TeamsWorkspaceLink(address: url.absoluteString) == link)
        #expect(TeamsSystemPlugin.request(in: [url]) == link.request)
        let cold = CommanderOpenCatalog(places: [], has: { _, _ in false })
        #expect(link.request.destination(in: cold) == CommanderOpenDestination(
            place: TeamsPlace.workspaceLink, server: link.server, item: link.request.item, isAwaited: true))
        for band in ["combined", "claims", "integration", "typo"] {
            #expect(TeamsWorkspaceLink(address: url.absoluteString.replacingOccurrences(of: "band=board", with: "band=" + band)) == nil)
        }
        for suffix in ["&claim=true", "&card=another", "&token=x", "#fragment"] {
            #expect(TeamsWorkspaceLink(address: url.absoluteString + suffix) == nil)
        }
    }

    @Test func aPendingWorkspaceLinkHasItsOwnPlaceEvenWhenAnotherWorkspaceExists() throws {
        let navigation = ShellLiveTests.navigation(place: TeamsPlace.workspaceLink)
        #expect(navigation.selection == TeamsPlace.workspaceLink)
        #expect(navigation.selectedModeID == "teams")
        #expect(navigation.place(TeamsPlace.workspaceLink)?.title == "Workspace link")
        let groups = ShellLiveTests.navigation(place: TeamsPlace.groups)
        #expect(groups.place(TeamsPlace.workspaceLink) == nil)

        let removed = TeamsPlace.linkedWorkspace("relay-1/removed")
        let retained = ShellLiveTests.navigation(place: removed)
        #expect(retained.selection == removed)
        #expect(retained.place(removed)?.title == "Workspace link")
        let listed = try #require(ShellLiveTests.network.workspaces.first)
        let canonical = LiveShell.team(listed)
        let key = try #require(TeamsPlace.workspaceKey(of: canonical))
        let open = TeamsPlace.linkedWorkspace(key)
        let selected = ShellLiveTests.navigation(place: open)
        #expect(selected.selection == open)
        #expect(selected.place(open)?.title == ShellLiveTests.navigation(place: canonical).place(canonical)?.title)
        #expect(selected.place(canonical) == nil)
    }

    @Test func onlyTheViewerScopedWorkspaceOpensAndItsCardIsReadFromItsBoard() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("teams-workspace-link")
        defer { model.close() }
        let live = TeamsPagesLiveState()
        let server = MultiplayerRemoteTests.home
        let link = try #require(TeamsWorkspaceLink(server: server, workspace: "ws-relay", card: "card-2"))
        let missing = try #require(TeamsWorkspaceLink(server: server, workspace: "unlisted", card: "card-2"))
        let tray = model.route

        live.pages.open(linkedWorkspace: missing, grace: .zero)
        let unresolved = try #require(live.pages.selection.linkedWorkspace)
        #expect(await live.resolveLinkedWorkspace(unresolved, model: model) == nil)
        #expect(live.pages.selection.card == nil)
        #expect(live.cards.isEmpty)

        live.pages.open(linkedWorkspace: link)
        let pending = try #require(live.pages.selection.linkedWorkspace)
        #expect(await live.resolveLinkedWorkspace(pending, model: model) == link.place)
        #expect(live.pages.selection.band(of: link.key) == .board)
        #expect(live.pages.selection.card == TeamsKey.make("card-2", on: link.key))
        #expect(live.pages.selection.confirming == nil && live.pages.selection.composer == nil)
        live.pages.left(TeamsPlace.workspaceLink)
        #expect(live.pages.selection.linkedWorkspace?.link == link)
        await live.readWorkspace(link.key, model)
        #expect(live.content(model).card("card-2", in: link.key)?.id == "card-2")
        #expect(live.content(model).card("card-7", in: link.key) == nil)
        #expect(model.route == tray)

        let combined = try #require(TeamsWorkspaceLink(server: server, workspace: link.workspace, band: .combined))
        live.pages.open(linkedWorkspace: combined)
        // A warm link first replaces the old review, then navigates from the neutral place.
        live.pages.left(link.place)
        let next = try #require(live.pages.selection.linkedWorkspace)
        #expect(await live.resolveLinkedWorkspace(next, model: model) == combined.place)
        #expect(live.pages.selection.band(of: link.key) == .combined)
        #expect(live.pages.selection.card == nil)
    }
}
