import Testing
@testable import AgentCommander

// The follow-up pages' asides: each page keeps its width under its own key, and People's aside
// shows the open thing that wins, with the model's own over the page's header panels.

@MainActor @Suite struct PageAsideFollowUpTests {
    @Test func eachFollowUpPageHasItsOwnWidthKey() {
        let keys = [NetworkDirectoryPage.asideKey, NetworkApprovalsPage.asideKey, NetworkSharedPage.asideKey,
                    TeamsKnowledgePage.asideKey, PeoplePage.asideKey, PeoplePage.activityAsideKey,
                    TeamsBoardBand.asideKey, NetworkServersPage.serverAsideKey, NetworkServersPage.addAsideKey]
        #expect(Set(keys).count == keys.count)
    }

    @Test func peopleShowsNothingUntilSomethingIsOpen() {
        #expect(PeopleAside.resolve(grant: nil, composer: nil, editingProfile: false, friendRequest: nil, panel: nil) == nil)
    }

    @Test func peopleHeaderPanelsOpenTheirOwnAside() {
        #expect(PeopleAside.resolve(grant: nil, composer: nil, editingProfile: false, friendRequest: nil, panel: .activity) == .activity)
        #expect(PeopleAside.resolve(grant: nil, composer: nil, editingProfile: false, friendRequest: nil, panel: .you) == .you)
    }

    @Test func theGrantSheetWinsOverEverythingElse() {
        let aside = PeopleAside.resolve(grant: "s1", composer: .invite(server: "s1"), editingProfile: true,
                                        friendRequest: "s1/r1", panel: .activity)
        #expect(aside == .grant(server: "s1"))
    }

    @Test func theModelsOwnFormsWinOverAHeaderPanel() {
        #expect(PeopleAside.resolve(grant: nil, composer: .addFriend(server: "s1"), editingProfile: false,
                                    friendRequest: nil, panel: .activity) == .composer(.addFriend(server: "s1")))
        #expect(PeopleAside.resolve(grant: nil, composer: nil, editingProfile: true, friendRequest: "s1/r1",
                                    panel: .activity) == .profile)
        #expect(PeopleAside.resolve(grant: nil, composer: nil, editingProfile: false, friendRequest: "s1/r1",
                                    panel: .you) == .friendRequest("s1/r1"))
    }

    @Test func anotherPagesComposerIsNotPeoplesAside() {
        #expect(PeopleAside.resolve(grant: nil, composer: .consult(server: "s1", resource: "r"), editingProfile: false,
                                    friendRequest: nil, panel: nil) == nil)
        #expect(PeopleAside.resolve(grant: nil, composer: .addServer, editingProfile: false,
                                    friendRequest: nil, panel: .you) == .you)
    }
}
