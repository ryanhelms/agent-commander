import Foundation
import Testing
@testable import AgentCommander

// People's half of the shell's profile (plugin platform, item 5.8):
//   1. Every presence and choice reads as the shell's neutral profile: a word, a lamp, the choices.
//   2. A window's People session hands the shell that profile and takes a pick by ID.
//   3. The root files People's input under People's ID and carries the admin fact to Teams.

@MainActor @Suite struct PeopleWindowSessionTests {
    @Test func everyPresenceHasItsWordAndLamp() {
        let shown: [(MultiplayerPersonPresence, String, ThemeLamp.Kind)] = [
            (.online, "Online", .on), (.away, "Away", .away), (.busy, "Busy", .busy),
            (.dnd, "Do not disturb", .doNotDisturb), (.offline, "Offline", .off), (.unknown, "Unknown", .unknown)
        ]
        for (presence, title, lamp) in shown {
            let profile = PeoplePresence.profile(name: "Ryan", handle: "ryan", presence: presence, choice: .online)
            #expect(profile.presenceTitle == title && profile.lamp == lamp && profile.spokenPresence == title)
            // Auto is said before whatever the servers show.
            #expect(PeoplePresence.profile(name: "Ryan", handle: "ryan", presence: presence, choice: .auto).spokenPresence
                    == "Auto: \(title)")
        }
        let signedOut = PeoplePresence.profile(name: "", handle: "", presence: nil, choice: nil)
        #expect(signedOut.presenceTitle == "Signed out" && signedOut.lamp == .off && signedOut.chosen == nil)
    }

    @Test func theChoicesAreTheFiveInMenuOrderEachWithItsPreview() {
        let choices = PeoplePresence.choices
        #expect(choices.map(\.id) == ["auto", "online", "away", "busy", "dnd"])
        #expect(choices.map(\.title) == ["Auto", "Online", "Away", "Busy", "Do not disturb"])
        // Until the servers answer, a choice shows itself. Auto starts online.
        #expect(choices.map(\.preview.title) == ["Online", "Online", "Away", "Busy", "Do not disturb"])
        #expect(choices.map(\.preview.lamp) == [.on, .on, .away, .busy, .doNotDisturb])
        #expect(choices.map(\.spokenPrefix) == ["Auto", nil, nil, nil, nil])
    }

    @Test func aFixedSessionGivesItsProfileAndPassesThePickOn() {
        let asked = Asked()
        let profile = PeoplePresence.profile(name: "Ryan", handle: "ryan", presence: .busy, choice: .auto)
        let session = PeopleWindowSession(input: PeopleNavigationInput(profile: profile, isAdmin: true),
                                          pick: { asked.picked.append($0) }, showNetworkPanel: { asked.shown += 1 })
        #expect(session.profile == profile && session.navigationInput.isAdmin)

        let sessions = WindowSessions()
        sessions.install(session, for: PeopleSystemPlugin.pluginID)
        sessions.pickProfileChoice("away")
        sessions.showNetworkPanel()
        #expect(asked.picked == ["away"] && asked.shown == 1)
        // A window without the session has nothing to ask.
        WindowSessions().pickProfileChoice("away")
        WindowSessions().showNetworkPanel()
        #expect(asked.picked == ["away"] && asked.shown == 1)
    }

    /// What a fixed session was asked for.
    @MainActor final class Asked {
        var picked: [String] = []
        var shown = 0
    }

    @Test func theLiveSessionIgnoresAChoiceItDoesNotKnow() {
        let helper = RoutedMultiplayerHelper { _ in nil }
        let model = MultiplayerModel(client: MultiplayerClient(helper: helper), steadyPoll: .seconds(3600), fastPoll: .seconds(3600))
        let session = PeopleWindowSession(model: model)
        session.pick("no-such-choice")
        #expect(model.presenceChoice == nil && !model.isBusy)
        #expect(session.profile.presenceTitle == "Signed out" && !session.navigationInput.isAdmin)
    }

    @Test func theRootFilesPeoplesInputAndCarriesTheAdminFactToTeams() {
        var network = ShellLiveTests.network
        #expect(WindowSessions().navigationInputs[PeopleSystemPlugin.pluginID, as: PeopleNavigationInput.self] == nil)

        // The person the first signed-in server names, signed out until a profile says otherwise.
        let plain = WindowSessions.values(network: network).navigationInputs
        let filed = plain[PeopleSystemPlugin.pluginID, as: PeopleNavigationInput.self]
        #expect(filed?.profile.name == "ryan" && filed?.profile.presenceTitle == "Signed out" && filed?.isAdmin == false)

        func navigation(_ inputs: ShellNavigationState) -> CommanderNavigation {
            LiveShell.navigation(runs: [], openRunPath: nil, composing: false, place: TeamsPlace.admin, needsYou: 0,
                                 network: ShellLiveTests.network, inputs: inputs)
        }
        #expect(!navigation(plain).places.contains { $0.id == TeamsPlace.admin })

        // The network passed to the navigation says nothing of admin: People's input does.
        network.isAdmin = true
        let busy = PeoplePresence.profile(name: "Ryan", handle: "ryan", presence: .busy, choice: .auto)
        let admin = navigation(WindowSessions.values(network: network, profile: busy).navigationInputs)
        #expect(admin.selection == TeamsPlace.admin && admin.profile == busy)
        #expect(LiveShell.places(network: ShellLiveTests.network,
                                 inputs: WindowSessions.values(network: network).navigationInputs).contains(TeamsPlace.admin))
    }
}
