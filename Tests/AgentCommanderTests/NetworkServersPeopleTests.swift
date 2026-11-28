import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Servers: Add server opens on the first press with no server saved and with servers listed, and
// is not offered where there is no helper to save with. People: one selection, a friend request
// or a person, and a person's activity said without their name, the server or an identifier.

let slice3RenderDirectory = ProcessInfo.processInfo.environment["SLICE3_RENDER_DIR"]

@MainActor @Suite(.serialized) struct NetworkServersPeopleTests {
    // MARK: Servers

    /// The sample pages with a composer host, as the live window gives them.
    static func pages(_ change: (inout NetworkPagesContent) -> Void = { _ in }, composer: NetworkComposer? = nil,
                      hosted: Bool = true, offered: Bool = true) -> NetworkPages {
        var content = NetworkSample.content
        change(&content)
        var pages = NetworkPages(content: content)
        pages.selection.composer = composer
        if offered { pages.actions.addServer = {} }
        if hosted { pages.composerHost = { _ in AnyView(Text("Add server form").accessibilityIdentifier("add-server-form")) } }
        return pages
    }

    @Test func thePageSaysWhichOfItsStatesItIsIn() {
        #expect(NetworkServersMode(Self.pages()) == .populated)
        #expect(NetworkServersMode(Self.pages { $0.servers = [] }) == .empty(adding: false))
        #expect(NetworkServersMode(Self.pages({ $0.servers = [] }, composer: .addServer)) == .empty(adding: true))
        // Another composer is not the Add server form.
        #expect(NetworkServersMode(Self.pages({ $0.servers = [] }, composer: .addFriend(server: "s"))) == .empty(adding: false))
        // No helper outranks no server: there is nothing to check an address with.
        #expect(NetworkServersMode(Self.pages { $0.servers = []; $0.isUnavailable = true }) == .unavailable)
    }

    @Test func addServerIsOfferedOnlyWhereItsFormCanOpen() {
        let empty = Self.pages { $0.servers = [] }, listed = Self.pages()
        #expect(NetworkServersMode(empty).offersAdd(empty) && NetworkServersMode(listed).offersAdd(listed))
        let helperless = Self.pages { $0.isUnavailable = true }
        #expect(!NetworkServersMode(helperless).offersAdd(helperless))
        let unhosted = Self.pages(hosted: false), unoffered = Self.pages(offered: false)
        #expect(!NetworkServersMode(unhosted).offersAdd(unhosted) && !NetworkServersMode(unoffered).offersAdd(unoffered))
    }

    /// The live window: the first press sets the composer, and the page then draws the form in
    /// both states. Nothing of the tray moves.
    @Test func theFirstPressOpensTheFormWithNoServerAndWithServers() async throws {
        let model = try await MultiplayerRemoteTests.fixtureModel("servers-add-first-press")
        defer { model.close() }
        let state = NetworkPagesLiveState()
        let intents = LiveNetworkIntents(model: model, state: state, go: { _ in })
        let tray = model.route
        func pages(empty: Bool) -> NetworkPages {
            var content = NetworkPagesContent(model: model, state: state)
            if empty { content.servers = [] }
            return NetworkPages(content: content, selection: state.selection, actions: intents.actions(openPanel: nil),
                                composerHost: { intents.host($0) })
        }
        #expect(NetworkServersMode(pages(empty: true)) == .empty(adding: false))
        #expect(NetworkServersMode(pages(empty: true)).offersAdd(pages(empty: true)))

        let add = try #require(pages(empty: true).actions.addServer)
        add()
        #expect(state.selection.composer == .addServer)
        #expect(NetworkServersMode(pages(empty: true)) == .empty(adding: true))
        #expect(NetworkServersMode(pages(empty: false)) == .populated)
        #expect(model.route == tray)

        pages(empty: true).actions.closeComposer()
        #expect(NetworkServersMode(pages(empty: true)) == .empty(adding: false))
    }

    /// The live pages over a scripted helper, as the window builds them.
    static func live(_ model: MultiplayerModel, _ state: NetworkPagesLiveState) -> NetworkPages {
        let intents = LiveNetworkIntents(model: model, state: state, go: { _ in })
        return NetworkPages(content: NetworkPagesContent(model: model, state: state), selection: state.selection,
                            actions: intents.actions(openPanel: nil), composerHost: { intents.host($0) })
    }

    /// From no server at all: the first press opens the form, and the form's own two calls (check,
    /// then save with the checked pin) end with the server listed.
    @Test func fromNoServerTheFormChecksSavesAndTheServerIsListed() async throws {
        let added = MultiplayerServerFixture.server("s-lab", name: "lab", pin: MultiplayerServerFixture.pin)
        let helper = ScriptedMultiplayerHelper([
            .servers: [MultiplayerServerFixture.servers(), MultiplayerServerFixture.servers(added)],
            .serverProbe: [MultiplayerServerFixture.probe()],
            .serverAdd: [MultiplayerFixture.output(#"{"ok":true,"data":\#(added)}"#)],
            .status: [MultiplayerFixture.output(#"{"ok":true,"data":{"online":false,"signedIn":false}}"#)],
        ])
        let model = MultiplayerServerFixture.model(helper)
        defer { model.close() }
        await model.refresh()?.value
        let state = NetworkPagesLiveState()
        #expect(NetworkServersMode(Self.live(model, state)) == .empty(adding: false))
        #expect(NetworkServersMode(Self.live(model, state)).offersAdd(Self.live(model, state)))

        let add = try #require(Self.live(model, state).actions.addServer)
        add()
        #expect(NetworkServersMode(Self.live(model, state)) == .empty(adding: true))

        // What MultiplayerAddServerHost sends: the check, then the save with the confirmed pin.
        var draft = MultiplayerServerDraft()
        draft.address = "lab.example:8443"
        let check = await model.checkServer(at: draft.trimmedAddress)
        let probe = try #require(check.value)
        #expect(!MultiplayerServerForm(draft: draft, probe: .finished(probe, address: draft.trimmedAddress), servers: model.servers).canSave,
                "the fingerprint is confirmed before a pinned server is saved")
        draft.pinConfirmed = true
        let result = await model.saveServer(draft, checked: probe)
        #expect(result.isDone && result.reason == nil)
        #expect(helper.lastInput(.serverAdd) == ["url": "lab.example:8443", "pin": MultiplayerServerFixture.pin])
        #expect(model.servers.map(\.id) == ["s-lab"])
        #expect(NetworkServersMode(Self.live(model, state)) == .populated)
        // The tray's own form and route were never used.
        #expect(model.route == .home && model.serverDraft == MultiplayerServerDraft())
    }

    /// A save the helper refuses says why, adds nothing, and leaves the page on the form. The
    /// draft is the form's own (`MultiplayerAddServerHost` clears it only after a save that went
    /// through), so it is there to correct and send again, and the retry goes through.
    @Test func aRefusedSaveSaysWhyKeepsTheFormAndCanBeRetried() async throws {
        let added = MultiplayerServerFixture.server("s-lab", name: "lab", pin: MultiplayerServerFixture.pin)
        let helper = ScriptedMultiplayerHelper([
            .servers: [MultiplayerServerFixture.servers()],
            .serverProbe: [MultiplayerServerFixture.probe()],
            .serverAdd: [MultiplayerFixture.output(#"{"ok":false,"error":"the relay refused this device"}"#),
                         MultiplayerFixture.output(#"{"ok":true,"data":\#(added)}"#)],
            .status: [MultiplayerFixture.output(#"{"ok":true,"data":{"online":false,"signedIn":false}}"#)],
        ])
        let model = MultiplayerServerFixture.model(helper)
        defer { model.close() }
        await model.refresh()?.value
        let state = NetworkPagesLiveState()
        let add = try #require(Self.live(model, state).actions.addServer)
        add()

        var draft = MultiplayerServerDraft()
        draft.address = "lab.example:8443"
        draft.name = "lab"
        let check = await model.checkServer(at: draft.trimmedAddress)
        let probe = try #require(check.value)
        draft.pinConfirmed = true
        let asked = draft
        let refused = await model.saveServer(draft, checked: probe)
        #expect(!refused.isDone)
        let reason = try #require(refused.reason)
        #expect(reason.hasPrefix("Couldn’t save the server.") && reason.localizedCaseInsensitiveContains("refused this device"), "\(reason)")
        #expect(model.servers.isEmpty)
        #expect(NetworkServersMode(Self.live(model, state)) == .empty(adding: true), "the form stays open on a refusal")
        #expect(draft == asked)

        // The same draft, sent again, goes through.
        let retried = await model.saveServer(draft, checked: probe)
        #expect(retried.isDone && helper.count(.serverAdd) == 2)
        #expect(helper.lastInput(.serverAdd) == ["url": "lab.example:8443", "name": "lab", "pin": MultiplayerServerFixture.pin])
    }

    /// A check that fails is the form's to show: it comes back as a failure with its reason, and
    /// nothing can be saved from it.
    @Test func aFailedCheckComesBackWithItsReason() async throws {
        let helper = ScriptedMultiplayerHelper([
            .servers: [MultiplayerServerFixture.servers()],
            .serverProbe: [MultiplayerFixture.output(#"{"ok":false,"error":"no such host"}"#)],
        ])
        let model = MultiplayerServerFixture.model(helper)
        defer { model.close() }
        await model.refresh()?.value
        let check = await model.checkServer(at: "nowhere.example")
        #expect(check.value == nil)
        guard case .failed(let message) = check else {
            Issue.record("the check should fail, got \(check)")
            return
        }
        #expect(!message.isEmpty)
        #expect(model.servers.isEmpty)
    }

    /// Both states lay out at the window's size, with the form and without it.
    @Test func theEmptyPageLaysOutWithAndWithoutTheForm() {
        _ = NSApplication.shared
        for composer in [nil, NetworkComposer.addServer] {
            let page = NetworkServersPage(pages: Self.pages({ $0.servers = [] }, composer: composer))
            let width = NetworkFitTests.leastWidth(ThemeCanvas { page })
            #expect(width > 0 && width <= NetworkFitTests.window.width, "\(String(describing: composer)) asks for \(width) pt")
        }
        let listed = NetworkFitTests.leastWidth(ThemeCanvas { NetworkServersPage(pages: Self.pages(composer: .addServer)) })
        #expect(listed > 0 && listed <= NetworkFitTests.window.width)
    }

    // MARK: People

    @Test func oneSelectionNamesARequestOrAPerson() throws {
        let content = NetworkSample.content
        let group = try #require(content.people.first { !$0.people.isEmpty })
        let person = try #require(group.people.first)
        let key = PeopleSelection.key(person)
        let found = try #require(PeopleSelection.person(key, in: content.people))
        #expect(found.person == person && found.group.id == group.id)

        // A friend request's row ID is never read as a person, and nothing chosen is no one.
        let request = try #require(content.friendRequests.first)
        #expect(PeopleSelection.person(request.id, in: content.people) == nil)
        #expect(PeopleSelection.person(nil, in: content.people) == nil)
        #expect(key != request.id)
        // Someone who left the list is no longer in the inspector.
        #expect(PeopleSelection.person(key, in: content.people.filter { $0.id != group.id }) == nil)
    }

    @Test func someoneOnTwoServersIsChosenOnTheRowThatWasPressed() {
        let people = NetworkSample.content.people.flatMap(\.people)
        let keys = people.map(PeopleSelection.key)
        #expect(Set(keys).count == keys.count)
        for person in people {
            #expect(PeopleSelection.person(PeopleSelection.key(person), in: NetworkSample.content.people)?.person.server == person.server)
        }
    }

    @Test func choosingARowPutsAwayTheGrantSheet() {
        var current = NetworkPagesSelection()
        current.grant = NetworkSample.studio
        current.friend = "srv-studio/fr-1"
        current.shared = "kept"
        let next = PeoplePage.selection(current, choosing: "person:x")
        #expect(next.friend == "person:x" && next.grant == nil && next.shared == "kept")
        #expect(PeoplePage.selection(next, choosing: nil).friend == nil)
    }

    /// Share from a friend's row selects the friend and opens the grant sheet for them.
    @Test func shareSelectsTheFriendItIsFor() throws {
        let state = NetworkPagesTests.preview()
        let pages = state.pages(go: { _ in })
        let group = try #require(pages.content.people.first { $0.canShare && !$0.people.isEmpty })
        let person = try #require(group.people.first)
        pages.actions.select(PeoplePage.selection(pages.selection, choosing: PeopleSelection.key(person)))
        pages.actions.share(group.server.id, person.handle, nil)
        #expect(state.selection.friend == PeopleSelection.key(person))
        #expect(state.selection.grant == group.server.id)
        // Choosing another row closes the sheet: no form outlives its row.
        let after = state.pages(go: { _ in })
        after.actions.select(PeoplePage.selection(after.selection, choosing: "srv-studio/fr-1"))
        #expect(state.selection.grant == nil && state.selection.friend == "srv-studio/fr-1")
    }

    @Test func aPersonsActivityIsSaidWithoutTheirNameTheServerOrAnID() {
        func event(_ kind: String, actor: String = "jonah", resource: String = "", detail: String = "") -> MultiplayerActivityEvent {
            MultiplayerActivityEvent(server: NetworkSample.lab, seq: 1, kind: kind, actor: actor, resource: resource, detail: detail)
        }
        #expect(PeopleActivityLine.text(event("friend.request")) == "Sent you a friend request")
        #expect(PeopleActivityLine.text(event("friend.accepted")) == "Accepted your friend request")
        #expect(PeopleActivityLine.text(event("member.joined")) == "Joined the server")
        // A readable note is kept; the resource's ID, the handle again and a bare identifier are not.
        #expect(PeopleActivityLine.text(event("grant.received", resource: "d-jonah", detail: "jonah-codex")) == "Shared access with you: jonah-codex")
        #expect(PeopleActivityLine.text(event("grant.received", resource: "d-jonah", detail: "d-jonah")) == "Shared access with you")
        #expect(PeopleActivityLine.text(event("grant.revoked", detail: "jonah")) == "Revoked your access")
        #expect(PeopleActivityLine.text(event("access.requested", detail: "9f1c2a44-7b0e-4d1a-9c55-0a1b2c3d4e5f")) == "Asked for access")
        #expect(PeopleActivityLine.isIdentifier("0123456789abcdef") && !PeopleActivityLine.isIdentifier("deadbeef") && !PeopleActivityLine.isIdentifier("Run the tests"))
        // An action's identifier is said in words, and a kind with no sentence reads as words.
        let pending = PeopleActivityLine.text(event("approval.pending", detail: MultiplayerSharePolicy.ask))
        #expect(pending.hasPrefix("Wants to ") && !pending.contains(MultiplayerSharePolicy.ask))
        #expect(PeopleActivityLine.text(event("claim.released")) == "Claim released")
        for line in NetworkSample.content.activity.map(PeopleActivityLine.text) {
            #expect(!line.contains("res-") && !line.contains("srv-"), "\(line)")
        }
        for sample in NetworkSample.content.activity where !sample.actor.isEmpty {
            #expect(!PeopleActivityLine.text(sample).lowercased().hasPrefix(sample.actor), "the header names the person once")
        }
    }

    @Test func aPersonsActivityIsTheirOwnOnTheirRowsServer() throws {
        let content = NetworkSample.content
        let jonah = try #require(content.people.flatMap(\.people).first { $0.handle == "jonah" })
        let events = PeopleActivityLine.events(for: jonah, in: content.activity)
        #expect(!events.isEmpty && events.allSatisfy { $0.actor == "jonah" && $0.server == jonah.server })
        // Newest first, as the feed holds them.
        #expect(events.map(\.seq) == events.map(\.seq).sorted(by: >))
        let stranger = MultiplayerContactEntry(server: jonah.server, handle: "nobody", displayName: "", presence: .offline,
                                               statusMessage: "", hasAvatar: false, alsoOn: [])
        #expect(PeopleActivityLine.events(for: stranger, in: content.activity).isEmpty)
    }

    /// Writes the states of this file for a look, at 1280 x 800 and at the smallest window:
    ///
    ///     SLICE3_RENDER_DIR=.build/slice3-render swift test --filter NetworkServersPeople
    @Test(.enabled(if: slice3RenderDirectory != nil)) func drawsTheServersAndPeopleStates() async throws {
        let folder = URL(fileURLWithPath: try #require(slice3RenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let helper = ScriptedMultiplayerHelper([.servers: [MultiplayerServerFixture.servers()]])
        let model = MultiplayerServerFixture.model(helper)
        defer { model.close() }
        await model.refresh()?.value
        func servers(_ state: NetworkPagesLiveState) -> some View {
            ThemeCanvas { LiveNetworkPage(place: NetworkPlace.servers, model: model, state: state, go: { _ in }, openPanel: nil) }
        }
        let adding = NetworkPagesLiveState()
        adding.selection.composer = .addServer
        for (size, tag) in [(NetworkFitTests.window, "1280"), (CGSize(width: 800, height: 540), "800")] {
            try await ShellRenderTests.write(servers(NetworkPagesLiveState()), "servers-empty-\(tag)", theme: .console, to: folder, size: size)
            try await ShellRenderTests.write(servers(adding), "servers-empty-add-\(tag)", theme: .console, to: folder, size: size)
            let people = NetworkPagesTests.preview()
            if let person = people.pages(go: { _ in }).content.people.flatMap(\.people).first(where: { $0.handle == "jonah" }) {
                people.selection.friend = PeopleSelection.key(person)
            }
            try await ShellRenderTests.write(ThemeCanvas { PeoplePage(pages: people.pages(go: { _ in })) }, "people-person-\(tag)",
                                             theme: .console, to: folder, size: size)
        }
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("servers-empty-add-1280-console.png").path))
    }

    /// The page lays out at the window's size with a person in the inspector.
    @Test func thePageFitsWithAPersonInTheInspector() throws {
        _ = NSApplication.shared
        let state = NetworkPagesTests.preview()
        let person = try #require(state.pages(go: { _ in }).content.people.flatMap(\.people).first { $0.handle == "jonah" })
        state.selection.friend = PeopleSelection.key(person)
        let width = NetworkFitTests.leastWidth(ThemeCanvas { PeoplePage(pages: state.pages(go: { _ in })) })
        #expect(width > 0 && width <= NetworkFitTests.window.width, "People asks for \(width) pt")
    }
}
