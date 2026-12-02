import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// The AC Chat inbox's rules (issue #400), from the sample snapshot: reply chains, the missing-parent
// placeholder, conversations per account and relay, joins, search and the last-used view.
//
//     swift test --filter ChatInbox
//
// Nothing here reads the app's defaults or an account: each model test uses its own throwaway
// defaults domain and removes it.

@MainActor @Suite struct ChatInboxTests {
    static let now = Date(timeIntervalSince1970: 1_800_000_000)
    static let snapshot = ChatInboxFixture.sample(now: now)

    static func content(view: ChatInboxView = .topics, query: String = "", scope: ChatScope? = nil,
                        selection: String? = nil, joins: [[String]] = []) -> ChatInboxContent {
        ChatInbox.content(snapshot: snapshot, phase: .loaded, view: view, query: query, scope: scope,
                          selection: selection, joins: joins, openAttachment: nil)
    }

    static func refs(_ reading: ChatReading?) -> [String] {
        (reading?.entries ?? []).map { entry in
            switch entry {
            case .topic(_, let title): "topic:\(title)"
            case .missingParent(_, let ref): "missing:\(ref)"
            case .gap: "gap"
            case .message(let line): line.message.ref
            }
        }
    }

    static func withDefaults(_ body: (UserDefaults) async throws -> Void) async rethrows {
        let domain = "local.agentcommander.tests.chat-inbox.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: domain)!
        defer { defaults.removePersistentDomain(forName: domain) }
        try await body(defaults)
    }

    // MARK: Reply chains

    @Test func aChainHoldsReceivedAndSentInTheOrderSent() {
        let reading = Self.content(selection: ChatInboxFixture.leadTopic).reading
        #expect(Self.refs(reading) == ["m-2102", "m-2103", "m-2107", "m-2109"])
        #expect(reading?.kind == .topic)
        #expect(reading?.title == "Lease renewal backoff")
        let directions = (reading?.entries ?? []).compactMap { entry -> ChatMessage.Direction? in
            if case .message(let line) = entry { line.message.direction } else { nil }
        }
        #expect(directions == [.received, .sent, .received, .sent])
    }

    @Test func aReplySaysWhoseMessageItAnswers() {
        let reading = Self.content(selection: ChatInboxFixture.leadTopic).reading
        guard case .message(let second) = reading?.entries[1], case .message(let first) = reading?.entries[0] else {
            Issue.record("the lead topic has no messages")
            return
        }
        #expect(first.reply == nil)
        #expect(second.author == "ryan")
        #expect(second.reply == .to(author: "sam", at: first.message.sentAt))
    }

    @Test func aChainWhoseRootIsNotHereStartsWithThePlaceholder() {
        let threads = ChatInbox.threads(in: Self.snapshot.messages)
        let after = threads.first { $0.id == ChatInboxFixture.afterGap }
        #expect(after?.missingParent == "m-2041")
        #expect(after?.title == "Reconnect flake, fixed?")
        // The gap is marked ahead of a chain whose root fell inside it.
        let reading = Self.content(selection: ChatInboxFixture.afterGap).reading
        #expect(Self.refs(reading) == ["gap", "missing:m-2041", "m-2044", "m-2046"])
        guard case .message(let first) = reading?.entries[2] else {
            Issue.record("no first message")
            return
        }
        #expect(first.reply == .missing(ref: "m-2041"))
    }

    @Test func aTopicWithoutAGapOfItsOwnShowsNone() {
        #expect(!Self.refs(Self.content(selection: ChatInboxFixture.leadTopic).reading).contains("gap"))
        #expect(!Self.refs(Self.content(selection: ChatInboxFixture.beforeGap).reading).contains("gap"))
    }

    @Test func aLoopOfRepliesStillMakesOneChain() {
        let scope = ChatInboxFixture.workStudio
        let loop = [
            ChatMessage(ref: "a", scope: scope, peer: "sam", direction: .sent, parent: "b", sentAt: Self.now, body: .text("one")),
            ChatMessage(ref: "b", scope: scope, peer: "sam", direction: .received, parent: "a",
                        sentAt: Self.now.addingTimeInterval(1), body: .text("two"))
        ]
        let threads = ChatInbox.threads(in: loop)
        #expect(threads.count == 1)
        #expect(threads.first?.messages.map(\.ref) == ["a", "b"])
        #expect(threads.first?.missingParent == nil)
    }

    @Test func aNamedTopicGroupsIndependentMessagesAndUnnamedRepliesWithinOnePeerScope() {
        let scope = ChatInboxFixture.workStudio
        let first = ChatMessage(ref: "first", scope: scope, peer: "sam", peerID: "u-sam", direction: .sent,
                                topic: "Deploy", topicID: "deployment", sentAt: Self.now, body: .text("one"))
        let second = ChatMessage(ref: "second", scope: scope, peer: "sam", peerID: "u-sam", direction: .sent,
                                 topic: "Deploy", topicID: "deployment", sentAt: Self.now.addingTimeInterval(1), body: .text("two"))
        let reply = ChatMessage(ref: "reply", scope: scope, peer: "sam", peerID: "u-sam", direction: .received,
                                parent: "second", sentAt: Self.now.addingTimeInterval(2), body: .text("three"))
        var otherTopic = second
        otherTopic.topicID = "another-deployment"
        otherTopic.parent = first.ref
        var otherAccount = first
        otherAccount.scope = ChatInboxFixture.personalStudio
        var otherRelay = first
        otherRelay.scope = ChatInboxFixture.workLab
        var otherPerson = first
        otherPerson.peerID = "u-other"
        let legacy = ChatMessage(ref: "topic:deployment", scope: scope, peer: "sam", peerID: "u-sam",
                                 direction: .sent, topic: "Deploy", sentAt: Self.now, body: .text("earlier"))

        let messages = [first, second, reply, otherAccount, otherRelay, otherPerson, legacy]
        let threads = ChatInbox.threads(in: messages)
        #expect(threads.count == 5)
        #expect(Set(threads.map(\.id)).count == 5)
        let grouped = threads.first { $0.messages.contains { $0.ref == second.ref } }
        #expect(grouped?.title == "Deploy")
        #expect(grouped?.messages.map(\.ref) == ["first", "second", "reply"])
        #expect(ChatInbox.threads(in: [second]).first?.id == grouped?.id)
        let distinctTopics = ChatInbox.threads(in: [first, otherTopic, reply])
        #expect(distinctTopics.count == 2)
        #expect(distinctTopics.first { $0.id == grouped?.id }?.messages.map(\.ref) == ["first"])
    }

    // MARK: Accounts and relays

    @Test func theSameHandleInAnotherAccountIsAnotherPerson() {
        let rows = Self.content(view: .conversations).rows
        let sams = rows.filter { $0.handle == "sam" }
        #expect(sams.count == 3)
        #expect(Set(sams.map(\.id)).count == 3)
        // Each says which account it is, because the handle alone could be the other.
        #expect(Set(sams.compactMap(\.accountTag)) == ["Work", "Personal"])
        // A handle that is in one account only needs no account beside it.
        #expect(rows.first { $0.handle == "mei" }?.accountTag == nil)
        #expect(rows.first { $0.handle == "priya" }?.accountTag == nil)
        #expect(rows.allSatisfy { !$0.relayName.isEmpty })
    }

    @Test func aConversationKeepsToItsAccountAndRelay() {
        let reading = Self.content(view: .conversations, selection: ChatInboxFixture.leadConversation).reading
        #expect(reading?.kind == .conversation(topics: 3))
        #expect(reading?.scopeName == "Work on studio-relay")
        #expect(Self.refs(reading) == [
            "topic:Reconnect flake", "m-1988", "m-1991",
            "gap", "topic:Reconnect flake, fixed?", "missing:m-2041", "m-2044", "m-2046",
            "topic:Lease renewal backoff", "m-2102", "m-2103", "m-2107", "m-2109"
        ])
        // The other sam's messages, and the same sam's on another relay, are not in it.
        #expect(!Self.refs(reading).contains("m-0412"))
        #expect(!Self.refs(reading).contains("m-0901"))
    }

    @Test func theScopeChoiceListsOnlyThatAccountAndRelay() {
        let content = Self.content(scope: ChatInboxFixture.personalStudio)
        #expect(Set(content.rows.map(\.handle)) == ["sam", "priya"])
        #expect(content.scopeOptions.map(\.title) == ["All accounts", "Work on studio-relay", "Work on lab-relay", "Personal on studio-relay"])
        #expect(content.scopeTitle == "Personal on studio-relay")
    }

    // MARK: Joins

    @Test func topicsJoinOnlyForTheSamePersonAccountAndRelay() {
        let threads = ChatInbox.threads(in: Self.snapshot.messages)
        let ride = "\(ChatInboxFixture.personalStudio.id)/sam#m-0412"
        let otherRelay = "\(ChatInboxFixture.workLab.id)/sam#m-0901"
        #expect(ChatInbox.joining(ride, to: ChatInboxFixture.leadTopic, joins: [], threads: threads) == nil)
        #expect(ChatInbox.joining(otherRelay, to: ChatInboxFixture.leadTopic, joins: [], threads: threads) == nil)
        #expect(ChatInbox.joining(ChatInboxFixture.leadTopic, to: ChatInboxFixture.leadTopic, joins: [], threads: threads) == nil)
        #expect(ChatInbox.joining(ChatInboxFixture.afterGap, to: ChatInboxFixture.beforeGap, joins: [], threads: threads)
                == [[ChatInboxFixture.beforeGap, ChatInboxFixture.afterGap]])
        // Only those two are offered to the open topic.
        let offered = Self.content(selection: ChatInboxFixture.leadTopic).joinCandidates.map(\.id)
        #expect(Set(offered) == [ChatInboxFixture.beforeGap, ChatInboxFixture.afterGap])
    }

    @Test func aJoinedReadingKeepsEveryReplyAndTheOrderSent() {
        let joins = [[ChatInboxFixture.beforeGap, ChatInboxFixture.afterGap]]
        let content = Self.content(selection: ChatInboxFixture.beforeGap, joins: joins)
        #expect(content.reading?.kind == .joined(2))
        #expect(Self.refs(content.reading) == [
            "topic:Reconnect flake", "m-1988", "m-1991",
            "gap", "topic:Reconnect flake, fixed?", "missing:m-2041", "m-2044", "m-2046"
        ])
        let replies = (content.reading?.entries ?? []).compactMap { entry -> ChatReply? in
            if case .message(let line) = entry { line.reply } else { nil }
        }
        #expect(replies.count == 3)
        #expect(replies.contains(.missing(ref: "m-2041")))
        // One row stands for both topics, and no topic is listed twice.
        let row = content.rows.first { $0.id == ChatInboxFixture.beforeGap }
        #expect(row?.isJoined == true)
        #expect(row?.topicCount == 2)
        #expect(row?.messageCount == 4)
        #expect(!content.rows.contains { $0.id == ChatInboxFixture.afterGap })
        #expect(content.rows.count == Self.content().rows.count - 1)
    }

    @Test func aJoinThatNamesAnotherPersonIsLeftOut() {
        let ride = "\(ChatInboxFixture.personalStudio.id)/sam#m-0412"
        let content = Self.content(selection: ChatInboxFixture.leadTopic, joins: [[ChatInboxFixture.leadTopic, ride]])
        #expect(content.reading?.kind == .topic)
        #expect(content.rows.contains { $0.id == ride })
    }

    // MARK: Search

    @Test func searchReadsMessageTextAndAttachmentNames() {
        let text = Self.content(query: "heartbeat")
        #expect(text.rows.map(\.id) == [ChatInboxFixture.leadTopic])
        #expect(text.rows.first?.matchCount == 1)
        if case .body(let snippet) = text.rows.first?.hit {
            #expect(snippet.localizedCaseInsensitiveContains("heartbeat"))
        } else {
            Issue.record("the hit is not in the text")
        }
        let name = Self.content(query: "RIDE-ROUTE")
        #expect(name.rows.map(\.handle) == ["sam"])
        #expect(name.rows.first?.hit == .attachment("ride-route.gpx"))
        #expect(name.rows.first?.accountTag == "Personal")
    }

    @Test func searchFindsAFileBackedMessageByFilenameAndSkipsTopicTitles() {
        let file = Self.content(query: "lease-trace-summary")
        #expect(file.rows.map(\.id) == [ChatInboxFixture.leadTopic])
        #expect(file.rows.first?.hit == .attachment("lease-trace-summary.txt"))
        #expect(!file.isEmpty)
        #expect(file.unsearched == 1)
        #expect(Self.content(query: "40 ms of drift").rows.isEmpty)
        // A topic's title is not searched: these words are in a title and in no message.
        #expect(Self.content(query: "Avatar upload retry").rows.isEmpty)
        #expect(Self.content(query: "avatar upload").rows.count == 1)
        // Nothing is counted as unsearched while no search is on.
        #expect(Self.content().unsearched == 0)
        #expect(Self.content(query: "   ").rows.count == Self.content().rows.count)
    }

    @Test func searchMarksTheMatchingMessageInTheReader() {
        let reading = Self.content(query: "jittered", selection: ChatInboxFixture.leadTopic).reading
        let hits = (reading?.entries ?? []).compactMap { entry -> String? in
            if case .message(let line) = entry, line.hit != nil { line.message.ref } else { nil }
        }
        #expect(hits == ["m-2102"])
        #expect(ChatInbox.ranges(of: "LEASE", in: "The lease renews. Lease again.").count == 2)
    }

    // MARK: Empty

    @Test func anInboxWithNoMessageSaysSo() {
        let content = ChatInbox.content(snapshot: ChatInboxFixture.empty(now: Self.now), phase: .loaded, view: .topics,
                                        query: "", scope: nil, selection: nil, joins: [], openAttachment: nil)
        #expect(content.isEmpty)
        #expect(content.rows.isEmpty)
        #expect(content.reading == nil)
        #expect(content.summary == "What your agents send and receive over AC Chat shows here.")
        #expect(Self.content().summary == "7 topics with 5 people, across 3 account and relay pairs.")
    }

    // MARK: The model

    @Test func theFirstLaunchOpensTopicsAndTheNextRestoresTheLastView() async throws {
        try await Self.withDefaults { defaults in
            let first = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            #expect(first.view == .topics)
            first.apply(.setView(.conversations))
            let next = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            #expect(next.view == .conversations)
            next.apply(.setView(.topics))
            #expect(ChatInboxModel(source: ChatInboxFixture(), defaults: defaults).view == .topics)
        }
    }

    @Test func theModelOpensMovesJoinsAndSeparates() async throws {
        try await Self.withDefaults { defaults in
            let model = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            #expect(model.content.phase == .loading)
            await model.load()
            #expect(model.content.phase == .loaded)
            #expect(model.content.reading == nil)

            model.apply(.move(1))
            #expect(model.content.selectedID == model.content.rows.first?.id)
            model.apply(.move(1))
            #expect(model.content.selectedID == model.content.rows[1].id)
            model.apply(.move(-5))
            #expect(model.content.selectedID == model.content.rows.first?.id)
            model.apply(.open("no such row"))
            #expect(model.content.selectedID == model.content.rows.first?.id)

            model.apply(.open(ChatInboxFixture.beforeGap))
            model.apply(.join(ChatInboxFixture.afterGap))
            #expect(model.content.reading?.kind == .joined(2))
            let reopened = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            await reopened.load()
            reopened.apply(.open(ChatInboxFixture.beforeGap))
            #expect(reopened.content.reading?.kind == .joined(2))
            // A topic of another person can't join, whatever asks.
            model.apply(.join("\(ChatInboxFixture.personalStudio.id)/sam#m-0412"))
            #expect(model.content.reading?.kind == .joined(2))
            model.apply(.separate)
            #expect(model.content.reading?.kind == .topic)

            // Each view keeps its own open row.
            model.apply(.setView(.conversations))
            #expect(model.content.reading == nil)
            model.apply(.open(ChatInboxFixture.leadConversation))
            model.apply(.setView(.topics))
            #expect(model.content.selectedID == ChatInboxFixture.beforeGap)
            model.apply(.close)
            #expect(model.content.reading == nil)

            model.apply(.toggleAttachment("x"))
            #expect(model.content.openAttachment == "x")
            model.apply(.toggleAttachment("x"))
            #expect(model.content.openAttachment == nil)
        }
    }
}

// The Inbox on the main window's rail (issue #400): its cell and its row, the route to the AC Chat
// page from every feature, the page with no source, and the view each visit restores.

@MainActor @Suite struct ChatInboxNavigationTests {
    static func live(place: String = LiveShell.wall) -> CommanderNavigation {
        LiveShell.navigation(runs: ShellLiveTests.runs, openRunPath: nil, composing: false, place: place,
                             needsYou: 3, network: ShellLiveTests.network)
    }

    static func sample(selection: String = "all-agents") -> CommanderNavigation {
        ShellSample.navigation(inbox: ShellSample.inbox, attention: 2, selection: selection)
    }

    // MARK: The rail and the list

    @Test func theRailHasAnEnvelopeCellNamedInbox() {
        for navigation in [Self.live(), Self.sample()] {
            let cell = navigation.modeItems.first { $0.mode.id == ChatPlace.inbox }
            #expect(cell?.mode.symbol == "envelope")
            // The cell's tooltip and accessibility label are the mode's title (ShellModeCell).
            #expect(cell?.mode.title == "Inbox")
            #expect(cell?.mode.isTrailing == false)
            #expect(cell?.mode.placeIDs == [ChatPlace.inbox])
            // It follows Plugins, so no mode above it moved, and Settings is still the foot.
            #expect(navigation.modeItems.map(\.mode.id).suffix(3) == [PluginPlace.mode, ChatPlace.inbox, LiveShell.settings])
            #expect(navigation.modeItems.last?.mode.isTrailing == true)
        }
        #expect(Self.live().modeItems.first { $0.mode.id == ChatPlace.inbox }?.shortcut == 7)
    }

    @Test func aListSidebarShowsTheInboxRowWithItsLabel() {
        // The live list is complete, and the sample list shows the row too.
        for navigation in [Self.live(), Self.sample()] {
            let rows = navigation.sections(pinningInbox: false, folding: false).flatMap(\.items).map(\.place)
            let row = rows.first { $0.id == ChatPlace.inbox }
            #expect(row?.title == "Inbox")
            #expect(row?.mark == .symbol("envelope"))
            #expect(row?.spoken == "Inbox")
            #expect(row?.isDisabled == false)
        }
        // The Needs you first layout keeps it under the pinned inbox.
        #expect(Self.live().sections(pinningInbox: true).flatMap(\.items).contains { $0.place.id == ChatPlace.inbox })
    }

    @Test func theInboxOpensFromEveryFeature() {
        let starts = [LiveShell.wall, LiveShell.needsYou, LiveShell.servers, LiveShell.people,
                      LiveShell.team(ShellLiveTests.network.workspaces[0]), HarnessPlace.installed, PluginPlace.installed,
                      LiveShell.settings]
        for start in starts {
            // A click on the rail's cell, or its key.
            var byMode = Self.live(place: start)
            byMode.apply(.selectMode(ChatPlace.inbox))
            #expect(byMode.selection == ChatPlace.inbox, "the cell from \(start)")
            // A click or Return on the row of a list sidebar.
            var byRow = Self.live(place: start)
            byRow.apply(.select(ChatPlace.inbox))
            #expect(byRow.selection == ChatPlace.inbox, "the row from \(start)")
            // The window stays there when the navigation is built again.
            let kept = Self.live(place: byMode.selection)
            #expect(kept.selection == ChatPlace.inbox && kept.selectedModeID == ChatPlace.inbox)
            #expect(kept.crumbs == ["Inbox"])
            #expect(kept.contextSections.flatMap(\.items).map(\.place.id) == [ChatPlace.inbox])
        }
    }

    @Test func theInboxKeyIsOptionCommandSeven() {
        let command = CockpitShortcuts.modeCommand(characters: "7", keyCode: 26, modifiers: [.command, .option])
        guard case .mode(let slot)? = command else {
            Issue.record("⌥⌘7 is no mode key")
            return
        }
        #expect(Self.live().modeItems[slot].mode.id == ChatPlace.inbox)
        #expect(CockpitShortcuts.modes[slot].title == "Inbox" && CockpitShortcuts.modes[slot].chord == "⌥⌘7")
        // Settings moved one key down the rail, and its key is heard.
        #expect(CockpitShortcuts.modeCommand(characters: "8", keyCode: 28, modifiers: [.command, .option]) == .mode(7))
        #expect(Self.live().modeItems[7].mode.id == LiveShell.settings)
        #expect(CockpitShortcuts.collisions.isEmpty)
    }

    @Test func needsYouAndPeopleAreAsTheyWere() {
        let navigation = Self.live()
        // Needs you is still the combined inbox and the first place of Agents.
        #expect(navigation.inbox?.placeID == LiveShell.needsYou)
        #expect(navigation.inboxItem?.place.title == "Needs you")
        #expect(navigation.inboxItem?.place.count == 3)
        #expect(navigation.modes.first?.placeIDs.first == LiveShell.needsYou)
        // People holds People alone: the inbox is no page of it, here or in the preview.
        #expect(navigation.modes.first { $0.id == "people" }?.placeIDs == [LiveShell.people])
        let sample = Self.sample()
        #expect(sample.modes.first { $0.id == "people" }?.placeIDs == ["network.people", "people.requests", "people.groups"])
        #expect(sample.place("people.chat") == nil)
        var people = Self.live(place: ChatPlace.inbox)
        people.apply(.selectMode("people"))
        #expect(people.selection == LiveShell.people)
        var needsYou = Self.live(place: ChatPlace.inbox)
        needsYou.apply(.select(LiveShell.needsYou))
        #expect(needsYou.selection == LiveShell.needsYou && needsYou.crumbs.last == "Needs you")
    }

    // MARK: The route

    @Test func thePlaceIsDrawnByTheInboxPluginsPageWithOrWithoutASource() {
        let registry = ContributionRegistry.system
        #expect(registry.pages(for: ChatPlace.inbox).map(\.id) == ["commander.inbox.chat"])
        // A system place: no third-party plugin can take its ID.
        #expect(registry.isSystemPlace(ChatPlace.inbox))
        let shell = ShellContext(sessions: .values(network: ShellLiveTests.network))
        #expect(registry.page(for: ShellPagesTests.context(ChatPlace.inbox, shell: shell)).id == "commander.inbox.chat")
        // The composition root gives the live plugin the network helper's source.
        let live = SystemPlugins.all.compactMap { $0 as? InboxSystemPlugin }
        #expect(live.count == 1 && live.first?.source is ChatMailboxSource)
        // A source enters through the Inbox plugin and nowhere else. With an explicit nil the
        // inbox is unavailable, and the route still draws the page, not the placeholder.
        let bare = InboxSystemPlugin(source: nil)
        #expect(bare.source == nil)
        let sourced = InboxSystemPlugin(source: ChatInboxFixture())
        #expect(sourced.source is ChatInboxFixture)
        for plugin in [bare, sourced] {
            let injected = ContributionRegistry(system: [plugin])
            #expect(injected.pages(for: ChatPlace.inbox).map(\.id) == ["commander.inbox.chat"])
            #expect(injected.page(for: ShellPagesTests.context(ChatPlace.inbox, shell: shell)).id == "commander.inbox.chat")
        }
        // The preview opens the same place.
        for scenario in [DesignPreviewScenario.chatInbox, .chatInboxEmpty, .chatInboxUnavailable] {
            #expect(scenario.chatPlace == ChatPlace.inbox && scenario.isShell)
            #expect(ShellPreviewState(scenario: scenario).selection == ChatPlace.inbox)
        }
    }

    // MARK: No source

    @Test func withoutASourceTheInboxIsUnavailableAndListsNothing() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let model = ChatInboxModel(source: nil, defaults: defaults)
            #expect(model.content.phase == .unavailable)
            await model.load()
            model.apply(.reload)
            let content = model.content
            #expect(content.phase == .unavailable)
            // No sample mail: no message, no account, no relay, nothing to open.
            #expect(model.snapshot.messages.isEmpty && model.snapshot.accounts.isEmpty && model.snapshot.relays.isEmpty)
            #expect(content.rows.isEmpty && content.reading == nil && content.isEmpty)
            #expect(content.scopeOptions.map(\.title) == ["All accounts"])
            model.apply(.move(1))
            model.apply(.open(ChatInboxFixture.leadTopic))
            #expect(model.content.selectedID == nil)
            // The note says so, and points at the agents that can read a message today.
            #expect(ChatInboxList.unavailableNote.contains("can’t read AC Chat messages here yet"))
            #expect(ChatInboxList.unavailableNote.contains("ask Codex or Claude"))
        }
    }

    // MARK: Visits

    @Test func theFirstVisitOpensTopicsAndLaterVisitsRestoreTheChosenView() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            // The live page makes a model per visit, on the same defaults, with or without a source.
            for source in [nil, ChatInboxFixture()] as [ChatInboxFixture?] {
                defaults.removeObject(forKey: ChatInboxModel.viewKey)
                let first = ChatInboxModel(source: source, defaults: defaults)
                #expect(first.content.view == .topics, "the first visit")
                first.apply(.setView(.conversations))
                let second = ChatInboxModel(source: source, defaults: defaults)
                #expect(second.content.view == .conversations, "the next visit")
                second.apply(.setView(.topics))
                #expect(ChatInboxModel(source: source, defaults: defaults).content.view == .topics)
            }
        }
    }

    @Test func thePreviewKeepsTheInboxWhileTheWindowVisitsAnotherFeature() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let state = ShellPreviewState(scenario: .shellB)
            state.chat = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            await state.chat.load()
            // Reached from the rail, nothing is open and the view is Topics.
            #expect(!state.chatOpensLead)
            state.apply(.selectMode(ChatPlace.inbox), to: state.navigation(attention: 0, answered: []))
            #expect(state.selection == ChatPlace.inbox)
            #expect(state.chat.content.view == .topics && state.chat.content.reading == nil)
            state.chat.apply(.setView(.conversations))
            state.chat.apply(.open(ChatInboxFixture.leadConversation))
            // Away to People and Needs you, then back.
            state.apply(.selectMode("people"), to: state.navigation(attention: 0, answered: []))
            #expect(state.selection == "network.people")
            state.apply(.select("needs-you"), to: state.navigation(attention: 0, answered: []))
            #expect(state.selection == "needs-you")
            state.apply(.selectMode(ChatPlace.inbox), to: state.navigation(attention: 0, answered: []))
            #expect(state.chat.content.view == .conversations)
            #expect(state.chat.content.selectedID == ChatInboxFixture.leadConversation)
        }
    }
}

// Headless pictures of the inbox's states, from the sample snapshot. Skipped unless
// CHAT_RENDER_DIR names a folder for the PNG files:
//
//     CHAT_RENDER_DIR=design/demos/ac-chat-inbox swift test --filter ChatInboxRender
//
// Each is the whole preview window at 1280 x 800 points, one pixel per point, in the Console theme
// unless named otherwise. Nothing opens a window on screen or touches the running app.

let chatRenderDirectory = ProcessInfo.processInfo.environment["CHAT_RENDER_DIR"]

@MainActor @Suite struct ChatInboxRenderTests {
    static let size = CGSize(width: 1280, height: 800)

    /// The preview window on AC Chat, with the sample model already read and prepared.
    static func window(_ scenario: DesignPreviewScenario = .chatInbox, defaults: UserDefaults,
                       prepare: (ChatInboxModel) -> Void = { _ in }) async -> some View {
        let state = ShellPreviewState(scenario: scenario)
        let source: ChatInboxFixture? = scenario == .chatInboxUnavailable ? nil : ChatInboxFixture(isEmpty: scenario == .chatInboxEmpty)
        let model = ChatInboxModel(source: source, defaults: defaults)
        await model.load()
        prepare(model)
        state.chat = model
        return ShellPreviewPage(store: PreviewStore(scenario: scenario), state: state, chrome: .drawn)
    }

    @Test(.enabled(if: chatRenderDirectory != nil)) func drawsTheInboxStates() async throws {
        let folder = URL(fileURLWithPath: try #require(chatRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        @MainActor func draw(_ name: String, _ scenario: DesignPreviewScenario = .chatInbox, theme: Theme = .console,
                             size: CGSize = Self.size, prepare: @escaping (ChatInboxModel) -> Void = { _ in }) async throws {
            try await ChatInboxTests.withDefaults { defaults in
                let view = await Self.window(scenario, defaults: defaults, prepare: prepare)
                try await ShellRenderTests.write(view, name, theme: theme, to: folder, size: size)
            }
        }
        try await draw("01-topics-first-launch")
        try await draw("02-topic-open") { $0.apply(.open(ChatInboxFixture.leadTopic)) }
        try await draw("02-topic-open", theme: .blackGlass) { $0.apply(.open(ChatInboxFixture.leadTopic)) }
        try await draw("03-topic-attachment-open") {
            $0.apply(.open(ChatInboxFixture.leadTopic))
            $0.apply(.toggleAttachment("\(ChatInboxFixture.workStudio.id)/m-2103/a1"))
        }
        try await draw("04-missing-parent") { $0.apply(.open(ChatInboxFixture.afterGap)) }
        try await draw("05-joined-across-the-gap") {
            $0.apply(.open(ChatInboxFixture.beforeGap))
            $0.apply(.join(ChatInboxFixture.afterGap))
        }
        try await draw("06-conversation") {
            $0.apply(.setView(.conversations))
            $0.apply(.open(ChatInboxFixture.leadConversation))
        }
        try await draw("07-search-match") {
            $0.apply(.search("backoff"))
            $0.apply(.open(ChatInboxFixture.leadTopic))
        }
        try await draw("08-search-no-results") { $0.apply(.search("nonexistent attachment")) }
        try await draw("09-one-account-and-relay") { $0.apply(.setScope(ChatInboxFixture.personalStudio)) }
        try await draw("10-empty", .chatInboxEmpty)
        try await draw("11-narrow-reader", size: CGSize(width: 800, height: 540)) {
            $0.apply(.open(ChatInboxFixture.leadTopic))
        }
        // The live window today: the rail's Inbox cell selected, no source, no message.
        try await draw("12-unavailable", .chatInboxUnavailable)
        try await draw("12-unavailable", .chatInboxUnavailable, theme: .blackGlass)
        #expect(FileManager.default.fileExists(
            atPath: folder.appendingPathComponent(ShellRenderTests.fileName("02-topic-open", .console)).path))
    }
}
