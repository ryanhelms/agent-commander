import AppKit
import SwiftUI

// ATOMIC LEVEL: Values (the People system plugin).
// What People contributes to the main window, in one place: its mode with the People place and
// the profile row, the page that draws the place, and the mode's key. The shell reaches all of
// it through the contribution registry (ShellContributions.swift, ShellPages.swift,
// CockpitShortcuts.swift). Its launch work and its invite link are here too; the app delegate
// asks every plugin for them (SingleInstanceLaunch.swift).
//
//   PeoplePresence          the person's presence as the shell's profile: titles, lamps, choices
//   PeopleNavigationInput   the profile and the admin fact, as values, for one window's navigation
//   PeopleWindowSession     both for one window, read from the network model each time they are
//                           asked for, with the presence pick and the network panel's window

struct PeopleSystemPlugin: CommanderSystemPlugin {
    static let pluginID = "commander.people"
    let id = PeopleSystemPlugin.pluginID
    let name = "People"

    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        // Friends online is the network's. The profile row is People's own: signed out, with no
        // name, where the window files nothing for it.
        let network = state[NetworkSystemPlugin.pluginID, as: ShellNetwork.self] ?? ShellNetwork()
        let people = state[id, as: PeopleNavigationInput.self] ?? PeopleNavigationInput()
        let place = SystemPlugins.row(LiveShell.people, "People", "person.2", count: network.friendsOnline, noun: "friends online")
        let mode = CommanderMode(id: "people", title: "People", symbol: "person.2", sections: [
            CommanderPlaceGroup(id: "people", title: "People", placeIDs: [place.id])
        ])
        var contribution = NavigationContribution(mode: mode, order: 300, places: [place])
        contribution.profile = people.profile
        return contribution
    }

    // MARK: Pages

    /// People is drawn by the network page, so its state stays when the window comes from Network.
    var pages: [PageContribution] {
        [PageContribution("\(id).people", places: [NetworkPlace.people]) { context in
            context.shell.sessions.networkSession?.page.map { $0(context.place, context.show) }
        }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(2, name)] }

    // MARK: Launch and links

    /// Keeps the activity feed arriving for notifications while the tray is closed.
    @MainActor func applicationDidFinishLaunching() {
        MultiplayerModel.shared.startActivityWatch()
    }

    /// An invite (`agentcommander://join…`): the network tray opens in its own window on the
    /// add-server page, filled in from the link. The join flow takes every address of the scheme,
    /// so only a join link is handed to it: any other would read as a broken invite.
    @MainActor func open(urls: [URL]) {
        if let invite = CommanderExternalLink.first(in: urls).invite {
            MultiplayerLinkWindow.open([invite], in: MultiplayerModel.shared)
        }
        if let request = PeopleFriendLink.request(in: urls) {
            CommanderWindowRouter.shared.open(request)
        }
    }
}

// MARK: - Presence as the shell's profile

/// The person's presence in the shell's own terms. The shell draws a status and offers choices by
/// ID (`CommanderProfile`); what each one means is decided here.
enum PeoplePresence {
    /// The five choices, in the order the menus list them. A choice's ID is its wire word.
    static let choices: [CommanderProfile.Choice] = MultiplayerPresenceChoice.allCases.map { choice in
        CommanderProfile.Choice(id: choice.rawValue, title: choice.title, preview: status(preview(choice)),
                                spokenPrefix: choice == .auto ? choice.title : nil)
    }

    /// The profile for a presence and a choice. A nil presence reads "Signed out".
    static func profile(name: String, handle: String, presence: MultiplayerPersonPresence?,
                        choice: MultiplayerPresenceChoice?) -> CommanderProfile {
        CommanderProfile(name: name, handle: handle, status: presence.map(status), choices: choices, chosen: choice?.rawValue)
    }

    /// The profile of the person the first signed-in server names.
    static func profile(servers: [MultiplayerServerSummary], presence: MultiplayerPersonPresence?,
                        choice: MultiplayerPresenceChoice?) -> CommanderProfile {
        let handle = servers.first { $0.signedIn && !$0.handle.isEmpty }?.handle.multiplayerDisplay ?? ""
        return profile(name: handle, handle: handle, presence: presence, choice: choice)
    }

    static func status(_ presence: MultiplayerPersonPresence) -> CommanderProfile.Status {
        CommanderProfile.Status(title: presence.title, lamp: presence.lamp)
    }

    /// What a choice shows until the servers answer. Auto starts online.
    private static func preview(_ choice: MultiplayerPresenceChoice) -> MultiplayerPersonPresence {
        switch choice {
        case .auto, .online: .online
        case .away: .away
        case .busy: .busy
        case .dnd: .dnd
        }
    }
}

/// What People gives a window's navigation: the profile row, and whether the person administers a
/// server. The root files it under People's ID and hands the admin fact to the network's input,
/// which Teams reads (SystemPluginList.swift).
struct PeopleNavigationInput: Equatable {
    var profile: CommanderProfile
    var isAdmin: Bool

    init(profile: CommanderProfile = PeoplePresence.profile(name: "", handle: "", presence: nil, choice: nil),
         isAdmin: Bool = false) {
        self.profile = profile
        self.isAdmin = isAdmin
    }

    /// Reads the network model. Every property read here is observed by the view that calls it.
    @MainActor init(model: MultiplayerModel) {
        profile = PeoplePresence.profile(servers: model.servers, presence: model.shownPresence,
                                         choice: model.effectivePresenceChoice)
        isAdmin = model.servers.contains { model.isAdmin($0.id) }
    }
}

/// People as one window reads it. The state is read from its source each time it is asked for, so
/// a view that asks follows the model behind it.
@MainActor final class PeopleWindowSession: WindowSession {
    private let read: @MainActor () -> PeopleNavigationInput
    private let pickChoice: @MainActor (String) -> Void
    /// Shows the network panel in its own window: the one an invite link opens.
    let showNetworkPanel: @MainActor () -> Void

    /// A window drawn from fixed values: a preview, a render or a test.
    init(input: PeopleNavigationInput = PeopleNavigationInput(), pick: @escaping @MainActor (String) -> Void = { _ in },
         showNetworkPanel: @escaping @MainActor () -> Void = {}) {
        read = { input }
        pickChoice = pick
        self.showNetworkPanel = showNetworkPanel
    }

    /// The live window: the same model methods the tray calls.
    init(model: MultiplayerModel) {
        read = { PeopleNavigationInput(model: model) }
        pickChoice = { id in
            guard let choice = MultiplayerPresenceChoice(rawValue: id) else { return }
            model.setPresence(choice)
        }
        showNetworkPanel = { MultiplayerLinkWindow.show(model) }
    }

    var navigationInput: PeopleNavigationInput { read() }
    var profile: CommanderProfile { read().profile }

    /// Sets the presence choice with that ID on every signed-in server. An unknown ID changes nothing.
    func pick(_ id: String) { pickChoice(id) }
}

extension WindowSessions {
    var peopleSession: PeopleWindowSession? { session(PeopleWindowSession.self, for: PeopleSystemPlugin.pluginID) }
}

// MARK: - Exact friend links

/// Identifies one friend on one server, by their handle there: the only ID a person has. It opens
/// the friend where they are listed and carries no action or authority.
struct PeopleFriendLink: Equatable, Sendable {
    private static let location = "people/friends"
    private static let serverKey = "server"
    private static let personKey = "person"

    let server: String
    let handle: String

    /// Nil when either value is not one a link may carry (`NeedsYouRequestLink`'s rule: not empty,
    /// 1,024 bytes at most, no space at either end, no control character).
    init?(server: String, handle: String) {
        guard NeedsYouRequestLink(id: server) != nil, NeedsYouRequestLink(id: handle) != nil else { return nil }
        self.server = server
        self.handle = handle
    }

    init?(url: URL) { self.init(address: url.absoluteString) }

    /// The link an address names, or nil. The whole address is rejected for another host or path,
    /// an extra path segment, user info, a port, a fragment, an unknown or repeated key, a missing
    /// or empty value, or malformed percent-encoding. Each value is decoded once.
    init?(address: String) {
        guard let values = CommanderLinkQuery.parse(address, location: Self.location, keys: [Self.serverKey, Self.personKey]),
              let server = values[Self.serverKey], let handle = values[Self.personKey] else { return nil }
        self.init(server: server, handle: handle)
    }

    /// The canonical address with the server before the person.
    var url: URL? {
        CommanderLinkQuery.url(location: Self.location, values: [(Self.serverKey, server), (Self.personKey, handle)])
    }

    /// The request the link opens: People, with that friend in review. It is marked as a link, so
    /// the friend is kept on a cold start and the page says when nothing lists them.
    var request: CommanderOpenRequest {
        CommanderOpenRequest(place: NetworkPlace.people, server: server, item: .person(handle: handle), isLink: true)
    }

    /// The request of the last friend link in the list. Launch Services may deliver several
    /// addresses at once; opening a page twice shows the second.
    static func request(in urls: [URL]) -> CommanderOpenRequest? {
        urls.compactMap { PeopleFriendLink(url: $0)?.request }.last
    }

    /// Writes the link to the pasteboard, as "Copy link" and "Copy Link to Friend" do. Nothing is
    /// written for values a link may not carry.
    @MainActor
    static func copy(_ address: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(address, forType: .string)
    }
}
