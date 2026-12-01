import Foundation
import Synchronization
import Testing
@testable import AgentCommander

// The Inbox's production source (ChatMailboxSource.swift, issue #400): what it asks the network
// helper, how it reads the replies, and what it says when it can't.
//
//     swift test --filter 'ChatInbox|ChatMailbox'
//
// The last section covers live refresh: the model reading the source again while the page shows.
//
// Every relay, account, person and message here is made up. The helper is a closure: no test
// starts a process, reads a mailbox or reaches a relay.

@MainActor @Suite struct ChatInboxSourceTests {
    // MARK: Scripted helper

    /// One peer in a `chat-mailboxes` reply.
    nonisolated static func peer(_ id: String, handle: String? = nil, inbox: Bool = false, sent: Bool = false) -> String {
        let name = handle.map { #","handle":"\#($0)""# } ?? ""
        return #"{"peerId":"\#(id)"\#(name),"hasInbox":\#(inbox),"hasSent":\#(sent)}"#
    }

    nonisolated static func profile(_ server: String, relay: String, account: String = "u-ryan", handle: String? = "fixture-ryan",
                        peers: [String]) -> String {
        let own = handle.map { #","handle":"\#($0)""# } ?? ""
        return #"{"serverId":"\#(server)","relayName":"\#(relay)","accountId":"\#(account)"\#(own),"available":true,"peers":[\#(peers.joined(separator: ","))]}"#
    }

    nonisolated static func unavailable(_ server: String, relay: String, reason: String) -> String {
        #"{"serverId":"\#(server)","relayName":"\#(relay)","available":false,"reason":"\#(reason)","peers":[]}"#
    }

    nonisolated static func catalogue(_ profiles: String...) -> String { #"{"profiles":[\#(profiles.joined(separator: ","))]}"# }

    nonisolated static func received(_ id: String, _ messageID: String, at: String, _ text: String, replyTo: String? = nil,
                         attachment: String? = nil) -> String {
        #"{"receivedAt":"\#(at)","id":"\#(id)","text":"\#(text)","messageId":"\#(messageID)""#
            + (replyTo.map { #","replyTo":"\#($0)""# } ?? "") + (attachment.map { #","attachment":\#($0)"# } ?? "") + "}"
    }

    nonisolated static func sent(_ messageID: String, at: String, _ text: String, replyTo: String? = nil, attachment: String? = nil) -> String {
        #"{"messageId":"\#(messageID)""# + (replyTo.map { #","replyTo":"\#($0)""# } ?? "")
            + (text.isEmpty ? "" : #","text":"\#(text)""#) + (attachment.map { #","attachment":\#($0)"# } ?? "")
            + #","attemptedAt":"\#(at)"}"#
    }

    nonisolated static func page(_ messages: [String], next: String? = nil, incomplete: Bool? = nil) -> String {
        #"{"messages":[\#(messages.joined(separator: ","))]"# + (next.map { #","nextBefore":"\#($0)""# } ?? "")
            + (incomplete.map { #","incomplete":\#($0)"# } ?? "") + "}"
    }

    /// A helper that answers `chat-mailboxes` with `catalogue` and each page from `pages`, keyed
    /// "server/peer/direction" with "/cursor" added for an older page. A page not listed is empty.
    nonisolated static func helper(_ catalogue: String, pages: [String: String] = [:]) -> RoutedMultiplayerHelper {
        RoutedMultiplayerHelper { call in
            guard call.verb == .chatMailboxPage else { return call.verb == .chatMailboxes ? catalogue : "!unexpected verb" }
            var key = ["serverId", "peerId", "direction"].map { call.input.firstText($0) ?? "" }.joined(separator: "/")
            if let before = call.input.firstText("before") { key += "/\(before)" }
            return pages[key] ?? page([])
        }
    }

    static func time(_ text: String) -> Date { MultiplayerTime.parse(text)! }

    static func content(_ snapshot: ChatInboxSnapshot, view: ChatInboxView = .topics, scope: ChatScope? = nil,
                        selection: String? = nil) -> ChatInboxContent {
        ChatInbox.content(snapshot: snapshot, phase: .loaded, view: view, query: "", scope: scope,
                          selection: selection, joins: [], openAttachment: nil)
    }

    static let studio = ChatScope(account: "u-ryan", relay: "s-studio")

    // MARK: Wire decoding

    @Test func aRecordBecomesAMessageWithItsOwnTimeAndAttachmentMetadata() async throws {
        let file = #"{"name":"trace.log","size":18400,"sha256":"9f2c"}"#
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true)])),
            pages: ["s-studio/u-sam/received": Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:00:00.123456789Z", "Trace attached.", attachment: file)]),
                    "s-studio/u-sam/sent": Self.page([Self.sent("m-2", at: "2026-11-30T11:00:00Z", "", replyTo: "m-1", attachment: file)])])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()

        #expect(snapshot.relays == [ChatRelay(id: "s-studio", name: "studio-relay")])
        #expect(snapshot.accounts == [ChatAccount(id: "u-ryan", name: "fixture-ryan", handle: "fixture-ryan")])
        #expect(snapshot.notices.isEmpty && snapshot.gaps.isEmpty)
        let messages = ChatInbox.ordered(snapshot.messages)
        #expect(messages.map(\.ref) == ["m-1", "m-2"])
        // The received note is named by its wire message ID, not by its place in the inbox.
        let first = messages[0], second = messages[1]
        #expect(first.direction == .received && first.scope == Self.studio && first.peer == "fixture-sam" && first.peerID == "u-sam")
        #expect(first.text == "Trace attached." && first.parent == nil && first.topic == nil)
        #expect(abs(first.sentAt.timeIntervalSince(Self.time("2026-11-30T10:00:00Z")) - 0.123) < 0.0005)
        // Name, size and digest only. Nothing reads the file, so nothing passes for its contents.
        #expect(first.attachments == [ChatAttachment(id: "9f2c", filename: "trace.log", bytes: 18_400, preview: nil, sha256: "9f2c")])
        #expect(second.direction == .sent && second.parent == "m-1" && second.sentAt == Self.time("2026-11-30T11:00:00Z"))
        #expect(second.text == "" && second.attachments.first?.filename == "trace.log")
        // A message that is only a file is listed by the file's name.
        #expect(ChatInbox.preview(of: second) == "Attachment trace.log")

        // What was asked: no input for the list, and one explicit scope and direction per page.
        #expect(helper.all.first?.verb == .chatMailboxes)
        #expect(helper.all.first?.input == .object([:]))
        let asked = try #require(helper.all.first { $0.verb == .chatMailboxPage })
        #expect(asked.input == .object(["serverId": .string("s-studio"), "accountId": .string("u-ryan"), "peerId": .string("u-sam"),
                                        "direction": .string("received"), "limit": .number(Double(ChatMailboxSource.pageLimit))]))
        #expect(MultiplayerVerb.chatMailboxes.arguments == ["tray", "chat-mailboxes"])
        #expect(MultiplayerVerb.chatMailboxPage.arguments == ["tray", "chat-mailbox-page"])
    }

    @Test func aTimeIsReadAsWrittenOrNotAtAll() {
        let whole = Self.time("2026-11-30T10:00:00Z")
        #expect(ChatMailboxSource.date("2026-11-30T10:00:00Z") == whole)
        #expect(ChatMailboxSource.date("2026-11-30T12:00:00+02:00") == whole)
        #expect(ChatMailboxSource.date("2026-11-30T10:00:00.5Z") == whole.addingTimeInterval(0.5))
        let first = ChatMailboxSource.date("2026-11-30T10:00:00.000406104Z")
        let second = ChatMailboxSource.date("2026-11-30T10:00:00.000740201Z")
        #expect(first.flatMap { before in second.map { before < $0 } } == true)
        // Go's zero time is the absence of a time.
        #expect(ChatMailboxSource.date("0001-01-01T00:00:00Z") == nil)
        #expect(ChatMailboxSource.date("yesterday") == nil)
        #expect(ChatMailboxSource.date("") == nil)
    }

    @Test func aRecordWithoutAReadableTimeFailsItsMailboxInsteadOfGettingADate() async throws {
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true)])),
            pages: ["s-studio/u-sam/received": Self.page([Self.received("n-1", "m-1", at: "0001-01-01T00:00:00Z", "No time.")]),
                    "s-studio/u-sam/sent": Self.page([Self.sent("m-2", at: "2026-11-30T11:00:00Z", "Kept.")])])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()
        #expect(snapshot.messages.map(\.ref) == ["m-2"])
        #expect(snapshot.notices.map(\.text) == ["Some messages received from fixture-sam on studio-relay couldn’t be read. "
                                                 + MultiplayerFailure.invalidResponse.message])
    }

    // MARK: Scope separation

    @Test func peopleAreKeptApartByTheirIDWithinAnAccountAndRelay() async throws {
        let helper = Self.helper(
            Self.catalogue(
                Self.profile("s-studio", relay: "studio-relay", peers: [
                    Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true),
                    // Someone else with the same handle, and someone with none.
                    Self.peer("u-sam-2", handle: "fixture-sam", inbox: true),
                    Self.peer("u-anon", sent: true),
                    // Listed, with nothing kept either way: never asked for.
                    Self.peer("u-idle", handle: "fixture-idle")
                ]),
                // The same account ID and the same peer ID on another relay are another scope.
                Self.profile("s-lab", relay: "lab-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true)])),
            pages: ["s-studio/u-sam/received": Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:00:00Z", "From the first sam.")]),
                    "s-studio/u-sam/sent": Self.page([Self.sent("m-2", at: "2026-11-30T10:05:00Z", "To the first sam.")]),
                    "s-studio/u-sam-2/received": Self.page([Self.received("n-2", "m-1", at: "2026-11-30T10:10:00Z", "From the second sam.")]),
                    "s-studio/u-anon/sent": Self.page([Self.sent("m-4", at: "2026-11-30T10:15:00Z", "To someone without a handle.")]),
                    "s-lab/u-sam/received": Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:20:00Z", "On the lab relay.")])])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()

        #expect(snapshot.messages.count == 5)
        let conversations = Self.content(snapshot, view: .conversations).rows
        #expect(Set(conversations.map(\.id)) == ["u-ryan@s-studio/u-sam", "u-ryan@s-studio/u-sam-2", "u-ryan@s-studio/u-anon",
                                                 "u-ryan@s-lab/u-sam"])
        func row(_ id: String) -> ChatInboxRow? { conversations.first { $0.id == id } }
        // Two people who share a handle are two conversations, and neither is shown as the other.
        #expect(row("u-ryan@s-studio/u-sam")?.messageCount == 2)
        #expect(row("u-ryan@s-studio/u-sam")?.title == "fixture-sam (u-sam)")
        #expect(row("u-ryan@s-studio/u-sam-2")?.title == "fixture-sam (u-sam-2)")
        #expect(row("u-ryan@s-studio/u-sam-2")?.messageCount == 1)
        // Without a handle the person is shown by ID.
        #expect(row("u-ryan@s-studio/u-anon")?.title == "u-anon")
        // The same message ID in another scope is another message.
        #expect(row("u-ryan@s-lab/u-sam")?.title == "fixture-sam")
        #expect(row("u-ryan@s-lab/u-sam")?.relayName == "lab-relay")
        #expect(Set(snapshot.messages.map(\.id)).count == 5)
        let studioThreads = ChatInbox.threads(in: snapshot.messages.filter { $0.scope == Self.studio })
        let sameRef = studioThreads.filter { $0.messages.contains { $0.ref == "m-1" } }
        #expect(Set(sameRef.compactMap { $0.peer.peerID }) == ["u-sam", "u-sam-2"])

        #expect(ChatInbox.orderedScopes(snapshot) == [Self.studio, ChatScope(account: "u-ryan", relay: "s-lab")])
        #expect(Self.content(snapshot, view: .conversations, scope: Self.studio).rows.count == 3)
        // Only mailboxes the helper said hold something are read.
        #expect(!helper.all.contains { $0.input.firstText("peerId") == "u-idle" })
        #expect(helper.all.filter { $0.verb == .chatMailboxPage }.count == 5)
    }

    @Test func aPersonStaysOnePersonWhenOnlyTheirIDIsStable() {
        let scope = Self.studio
        let before = ChatPeerKey(scope: scope, handle: "fixture-sam", peerID: "u-sam")
        let renamed = ChatPeerKey(scope: scope, handle: "fixture-samantha", peerID: "u-sam")
        #expect(before == renamed && before.id == renamed.id && before.hashValue == renamed.hashValue)
        #expect(before != ChatPeerKey(scope: scope, handle: "fixture-sam", peerID: "u-sam-2"))
        #expect(before != ChatPeerKey(scope: ChatScope(account: "u-ryan", relay: "s-lab"), handle: "fixture-sam", peerID: "u-sam"))
        // A source with handles only, as the sample is, keeps the handle as the identity.
        #expect(ChatPeerKey(scope: scope, handle: "sam").id == "u-ryan@s-studio/sam")
    }

    // MARK: Pagination

    @Test func everyPageOfEachDirectionIsRead() async throws {
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true)])),
            pages: [
                // Received pages go back by inbox item ID; sent pages by message ID.
                "s-studio/u-sam/received": Self.page([Self.received("n-5", "m-5", at: "2026-11-30T10:05:00Z", "five"),
                                                      Self.received("n-4", "m-4", at: "2026-11-30T10:04:00Z", "four")], next: "n-4"),
                "s-studio/u-sam/received/n-4": Self.page([Self.received("n-3", "m-3", at: "2026-11-30T10:03:00Z", "three")], next: "n-3"),
                "s-studio/u-sam/received/n-3": Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:01:00Z", "one")]),
                "s-studio/u-sam/sent": Self.page([Self.sent("m-6", at: "2026-11-30T10:06:00Z", "six")], next: "m-6"),
                "s-studio/u-sam/sent/m-6": Self.page([Self.sent("m-2", at: "2026-11-30T10:02:00Z", "two")])
            ])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()

        #expect(ChatInbox.ordered(snapshot.messages).compactMap(\.text) == ["one", "two", "three", "four", "five", "six"])
        #expect(snapshot.notices.isEmpty)
        func cursors(_ direction: String) -> [String?] {
            helper.all.filter { $0.input.firstText("direction") == direction }.map { $0.input.firstText("before") }
        }
        #expect(cursors("received") == [nil, "n-4", "n-3"])
        #expect(cursors("sent") == [nil, "m-6"])
    }

    @Test func aCursorThatNeverEndsStopsTheReadAndKeepsWhatWasRead() async throws {
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true)])),
            pages: ["s-studio/u-sam/received": Self.page([Self.received("n-2", "m-2", at: "2026-11-30T10:02:00Z", "two")], next: "n-2"),
                    "s-studio/u-sam/received/n-2": Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:01:00Z", "one")], next: "n-2")])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()
        #expect(snapshot.messages.map(\.ref) == ["m-2", "m-1"])
        #expect(snapshot.notices.count == 1)
        #expect(helper.all.filter { $0.verb == .chatMailboxPage }.count == 2)
    }

    // MARK: Partial failure

    @Test func aRelayThatCannotBeReadLeavesTheOthersReadable() async throws {
        let helper = RoutedMultiplayerHelper { call in
            if call.verb == .chatMailboxes {
                return Self.catalogue(
                    Self.unavailable("s-out", relay: "out-relay", reason: "profile-unavailable"),
                    Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true)]),
                    Self.unavailable("s-torn", relay: "torn-relay", reason: "history-unavailable"))
            }
            // The sent journal can't be read. The received history can, and says it lost older notes.
            if call.input.firstText("direction") == "sent" { return "!service unavailable" }
            return Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:00:00Z", "Still here.")], incomplete: true)
        }
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()

        #expect(snapshot.messages.map(\.ref) == ["m-1"])
        #expect(snapshot.relays.map(\.id) == ["s-out", "s-studio", "s-torn"])
        #expect(snapshot.accounts.map(\.id) == ["u-ryan"])
        #expect(snapshot.notices == [
            ChatInboxNotice(relay: "s-out", text: "Messages on out-relay aren’t shown: no account is signed in there on this Mac, or the relay’s key changed."),
            ChatInboxNotice(relay: "s-studio", account: "u-ryan",
                            text: "Some messages sent to fixture-sam on studio-relay couldn’t be read. Service unavailable."),
            ChatInboxNotice(relay: "s-studio", account: "u-ryan", text: "Some older messages received on studio-relay are no longer on this Mac."),
            ChatInboxNotice(relay: "s-torn", text: "The messages kept for torn-relay couldn’t be read, so they aren’t shown.")
        ])
        // No date was sent for what is missing, so nothing is drawn as a dated gap.
        #expect(snapshot.gaps.isEmpty)

        // The page says it under the title, and for one scope only what concerns that scope.
        let all = Self.content(snapshot)
        #expect(all.rows.count == 1 && !all.isEmpty)
        #expect(all.summary.hasPrefix("1 topic with 1 person, across 1 account and relay."))
        for notice in snapshot.notices { #expect(all.summary.contains(notice.text)) }
        let scoped = Self.content(snapshot, scope: Self.studio).summary
        #expect(scoped.contains("no longer on this Mac") && !scoped.contains("out-relay") && !scoped.contains("torn-relay"))
    }

    @Test func nothingReadableIsAFailureNotAnEmptyInbox() async throws {
        // Every relay is unavailable.
        let allOut = Self.helper(Self.catalogue(Self.unavailable("s-out", relay: "out-relay", reason: "profile-unavailable")))
        await #expect(throws: ChatMailboxError(message: ChatMailboxSource.unavailable("out-relay", reason: "profile-unavailable"))) {
            _ = try await ChatMailboxSource(helper: allOut).snapshot()
        }
        // A helper from before these verbs refuses the first one.
        let old = RoutedMultiplayerHelper { _ in "!sign in to a server first" }
        await #expect(throws: ChatMailboxError(
            message: "The network helper couldn’t list AC Chat messages. It may be older than this copy of Agent Commander. Sign in to a server first.")) {
            _ = try await ChatMailboxSource(helper: old).snapshot()
        }
        #expect(old.all.map(\.verb) == [.chatMailboxes])
        // A reply that isn't the catalogue is not read as "no relays".
        let odd = RoutedMultiplayerHelper { _ in #"{"servers":[]}"# }
        await #expect(throws: ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)) {
            _ = try await ChatMailboxSource(helper: odd).snapshot()
        }
        // No helper in the bundle.
        await #expect(throws: ChatMailboxError(message: MultiplayerFailure.helperMissing.message)) {
            _ = try await ChatMailboxSource(location: .failure(.helperMissing)).snapshot()
        }
        // No relay configured, or a signed-in relay with nobody on it yet, is an inbox with no messages.
        let none = try await ChatMailboxSource(helper: Self.helper(Self.catalogue())).snapshot()
        #expect(none.messages.isEmpty && none.notices.isEmpty)
        let quiet = try await ChatMailboxSource(helper: Self.helper(Self.catalogue(
            Self.profile("s-studio", relay: "studio-relay", peers: []),
            Self.unavailable("s-out", relay: "out-relay", reason: "profile-unavailable")))).snapshot()
        #expect(quiet.messages.isEmpty && quiet.notices.count == 1)
    }

    @Test func theModelSaysAnUnreadableInboxFailedAndListsNothing() async {
        await ChatInboxTests.withDefaults { defaults in
            for source in [ChatMailboxSource(location: .failure(.helperMissing)),
                           ChatMailboxSource(helper: RoutedMultiplayerHelper { _ in "!sign in to a server first" })] {
                let model = ChatInboxModel(source: source, defaults: defaults)
                #expect(model.phase == .loading)
                await model.load()
                guard case .failed(let reason) = model.phase else {
                    Issue.record("an unreadable inbox loaded as \(model.phase)")
                    continue
                }
                #expect(reason.hasPrefix("Commander couldn’t read the messages on this Mac. The network helper"))
                #expect(model.content.rows.isEmpty && model.snapshot.messages.isEmpty)
            }
        }
    }

    // MARK: Replies

    @Test func namedTopicsAreReadFromBothMailboxDirections() async throws {
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", inbox: true, sent: true)])),
            pages: [
                "s-studio/u-sam/received": Self.page([
                    #"{"id":"n-1","messageId":"m-1","receivedAt":"2026-11-30T10:00:00Z","text":"Question","topic":{"id":"t1","name":"Deploy"}}"#
                ]),
                "s-studio/u-sam/sent": Self.page([
                    #"{"messageId":"m-2","attemptedAt":"2026-11-30T10:05:00Z","text":"Update","topic":{"id":"t1","name":"Deploy"}}"#
                ])
            ])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()
        let threads = ChatInbox.threads(in: snapshot.messages)
        let thread = try #require(threads.first)
        #expect(threads.count == 1)
        #expect(thread.title == "Deploy")
        #expect(thread.messages.map(\.direction) == [.received, .sent])
        #expect(thread.messages.map(\.topicID) == ["t1", "t1"])
    }

    @Test func aReplyFindsItsParentAcrossDirectionsByWireMessageID() async throws {
        let helper = Self.helper(
            Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", handle: "fixture-sam", inbox: true, sent: true)])),
            pages: [
                "s-studio/u-sam/received": Self.page([
                    // A reply to a message that isn't on this Mac.
                    Self.received("n-9", "m-9", at: "2026-11-30T12:00:00Z", "Following up.", replyTo: "m-gone"),
                    Self.received("n-3", "m-3", at: "2026-11-30T10:10:00Z", "Agreed.", replyTo: "m-2"),
                    Self.received("n-1", "m-1", at: "2026-11-30T10:00:00Z", "Does this match?")
                ]),
                "s-studio/u-sam/sent": Self.page([
                    // This names an inbox item ID, which is not a message ID: it finds no parent.
                    Self.sent("m-7", at: "2026-11-30T11:00:00Z", "Wrong kind of ID.", replyTo: "n-1"),
                    Self.sent("m-2", at: "2026-11-30T10:05:00Z", "It does.", replyTo: "m-1")
                ])
            ])
        let snapshot = try await ChatMailboxSource(helper: helper).snapshot()
        let threads = ChatInbox.threads(in: snapshot.messages)
        let chain = try #require(threads.first { $0.id == "u-ryan@s-studio/u-sam#m-1" })
        #expect(chain.messages.map(\.ref) == ["m-1", "m-2", "m-3"])
        #expect(chain.messages.map(\.direction) == [.received, .sent, .received])
        #expect(chain.missingParent == nil)
        #expect(Set(threads.compactMap(\.missingParent)) == ["m-gone", "n-1"])

        let reading = Self.content(snapshot, selection: chain.id).reading
        let lines = (reading?.entries ?? []).compactMap { entry -> ChatLine? in
            if case .message(let line) = entry { line } else { nil }
        }
        #expect(lines.map(\.author) == ["fixture-sam", "fixture-ryan", "fixture-sam"])
        #expect(lines.map(\.reply) == [nil, .to(author: "fixture-sam", at: Self.time("2026-11-30T10:00:00Z")),
                                       .to(author: "fixture-ryan", at: Self.time("2026-11-30T10:05:00Z"))])
        #expect(reading?.scopeName == "fixture-ryan on studio-relay")
    }

    // MARK: Cancellation

    @Test func aReadStoppedWithItsPageIsNotAFailure() async {
        await ChatInboxTests.withDefaults { defaults in
            let helper = Self.helper(Self.catalogue())
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            let read = Task { await model.load() }
            read.cancel()
            await read.value
            // Still to be read: the next visit reads again, and the helper was never run.
            #expect(model.phase == .loading)
            #expect(helper.all.isEmpty)
            await model.load()
            #expect(model.phase == .loaded)
        }
    }

    @Test func cancellationInsideAPageStopsTheWholeRead() async {
        let helper = RoutedMultiplayerHelper { call in
            if call.verb == .chatMailboxes {
                return Self.catalogue(Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", inbox: true, sent: true)]))
            }
            // The page read is where the page went away.
            withUnsafeCurrentTask { $0?.cancel() }
            return Self.page([])
        }
        await #expect(throws: CancellationError.self) {
            _ = try await ChatMailboxSource(helper: helper).snapshot()
        }
        #expect(helper.all.filter { $0.verb == .chatMailboxPage }.count == 1)
    }

    // MARK: Live refresh

    /// What a scripted helper keeps, changed by a test between reads.
    struct History: Sendable {
        /// Nil is a helper from before revisions. Empty is a history that is partly unreadable.
        var revision: String? = "r-1"
        var account = "u-ryan"
        var texts = ["one"]
        var refusal: String?
    }

    final class Kept<Value: Sendable>: Sendable {
        private let value: Mutex<Value>
        init(_ value: Value) { self.value = Mutex(value) }
        var now: Value { value.withLock { $0 } }
        func change(_ body: @Sendable (inout Value) -> Void) { value.withLock { body(&$0) } }
    }

    /// A helper that answers as the device agent does: the catalogue with its revision, or
    /// `unchanged` when `ifRevision` names the revision it holds.
    nonisolated static func liveHelper(_ kept: Kept<History>) -> RoutedMultiplayerHelper {
        RoutedMultiplayerHelper { call in
            let history = kept.now
            if let refusal = history.refusal { return "!\(refusal)" }
            if call.verb == .chatMailboxes {
                if let revision = history.revision, !revision.isEmpty, call.input.firstText("ifRevision") == revision {
                    return #"{"revision":"\#(revision)","unchanged":true,"profiles":[]}"#
                }
                let profile = profile("s-studio", relay: "studio-relay", account: history.account,
                                      peers: [peer("u-sam", handle: "fixture-sam", inbox: true)])
                return #"{"profiles":[\#(profile)]"# + (history.revision.map { #","revision":"\#($0)""# } ?? "") + "}"
            }
            guard call.verb == .chatMailboxPage else { return "!unexpected verb" }
            return page(history.texts.enumerated().reversed().map { index, text in
                received("n-\(index + 1)", "m-\(index + 1)", at: "2026-11-30T10:0\(index + 1):00Z", text)
            })
        }
    }

    static func lists(_ helper: RoutedMultiplayerHelper) -> [RoutedMultiplayerHelper.Call] { helper.all.filter { $0.verb == .chatMailboxes } }
    static func pages(_ helper: RoutedMultiplayerHelper) -> Int { helper.all.filter { $0.verb == .chatMailboxPage }.count }

    /// Waits for something another task does, for two seconds at most.
    static func until(_ done: () -> Bool) async {
        for _ in 0..<2_000 where !done() { try? await Task.sleep(for: .milliseconds(1)) }
    }

    static let sam = "u-ryan@s-studio/u-sam"

    @Test func anUnchangedRefreshReadsNoPageAndKeepsEverythingShowing() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let helper = Self.liveHelper(Kept(History()))
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            model.apply(.setView(.conversations))
            model.apply(.search("on"))
            model.apply(.open(Self.sam))
            let before = model.content
            #expect(before.phase == .loaded && before.selectedID == Self.sam && Self.pages(helper) == 1)

            await model.refresh()
            // The second list names the revision of the first, and no page is read for it.
            #expect(Self.lists(helper).map(\.input) == [.object([:]), .object(["ifRevision": .string("r-1")])])
            #expect(Self.pages(helper) == 1)
            // The very same snapshot: the same messages, view, search and open row, still loaded.
            #expect(model.content == before)

            // The source alone says "unchanged" only for the revision the helper holds.
            let source = ChatMailboxSource(helper: helper)
            #expect(try await source.read(ifChangedFrom: "r-1") == .unchanged)
            guard case .changed(let read) = try await source.read(ifChangedFrom: "r-0") else {
                Issue.record("another revision read as unchanged")
                return
            }
            #expect(read.revision == .token("r-1") && read.snapshot.messages.count == 1)
        }
    }

    @Test func unchangedAboutAnotherRevisionIsNotTakenAsNoChange() async throws {
        // A helper that says "unchanged" whatever it is asked, naming a revision that was not sent.
        let stuck = RoutedMultiplayerHelper { call in
            call.verb == .chatMailboxes ? #"{"revision":"r-9","unchanged":true,"profiles":[]}"# : Self.page([])
        }
        await #expect(throws: ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)) {
            _ = try await ChatMailboxSource(helper: stuck).read(ifChangedFrom: "r-1")
        }
        // It was asked once more, for everything, before the reply was refused.
        #expect(Self.lists(stuck).map(\.input) == [.object(["ifRevision": .string("r-1")]), .object([:])])
        await #expect(throws: ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)) {
            _ = try await ChatMailboxSource(helper: stuck).snapshot()
        }
    }

    @Test func aChangedRefreshShowsTheNewHistoryAndKeepsTheSelectionSearchAndView() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let kept = Kept(History())
            let helper = Self.liveHelper(kept)
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            model.apply(.setView(.conversations))
            model.apply(.search("o"))
            model.apply(.open(Self.sam))
            #expect(model.content.reading?.messageCount == 1)

            kept.change { $0.revision = "r-2"; $0.texts.append("two") }
            await model.refresh()
            let content = model.content
            #expect(content.phase == .loaded && content.view == .conversations && content.query == "o")
            #expect(content.selectedID == Self.sam && content.reading?.messageCount == 2)
            #expect(ChatInbox.ordered(model.snapshot.messages).compactMap(\.text) == ["one", "two"])
            // Every page was read again, and the next refresh asks about the newer revision.
            #expect(Self.pages(helper) == 2)
            await model.refresh()
            #expect(Self.lists(helper).last?.input == .object(["ifRevision": .string("r-2")]))
            #expect(Self.pages(helper) == 2)
        }
    }

    @Test func aHelperWithoutRevisionsIsReadOnceAsBefore() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let helper = Self.liveHelper(Kept(History(revision: nil)))
            let source = ChatMailboxSource(helper: helper)
            #expect(try await source.snapshot().messages.count == 1)
            guard case .changed(let read) = try await source.read(ifChangedFrom: "r-1") else {
                Issue.record("a helper without revisions read as unchanged")
                return
            }
            #expect(read.revision == .unsupported)

            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            let asked = helper.all.count
            // Nothing says whether anything changed, so the page is not read again and again.
            await model.refreshWhileVisible(every: .milliseconds(1))
            await model.refresh()
            #expect(model.phase == .loaded && helper.all.count == asked)
            // Reload still reads, in full.
            model.apply(.reload)
            await Self.until { model.phase == .loaded && helper.all.count == asked + 2 }
            #expect(helper.all.count == asked + 2 && Self.lists(helper).last?.input == .object([:]))
        }
    }

    @Test func anEmptyRevisionIsFollowedByAFullRead() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let kept = Kept(History(revision: ""))
            let helper = Self.liveHelper(kept)
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            kept.change { $0.revision = "r-3"; $0.texts.append("two") }
            await model.refresh()
            // No condition was sent for a history that was partly unreadable, and the pages were read.
            #expect(Self.lists(helper).map(\.input) == [.object([:]), .object([:])])
            #expect(Self.pages(helper) == 2 && model.snapshot.messages.count == 2)
            await model.refresh()
            #expect(Self.lists(helper).last?.input == .object(["ifRevision": .string("r-3")]))
        }
    }

    @Test func aMailboxPageThatFailedIsReadAgainByTheNextRefresh() async throws {
        let failing = Kept(true)
        let helper = RoutedMultiplayerHelper { call in
            if call.verb == .chatMailboxes {
                let profile = Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", inbox: true, sent: true)])
                return #"{"profiles":[\#(profile)],"revision":"r-1"}"#
            }
            if call.input.firstText("direction") == "sent", failing.now { return "!service unavailable" }
            return Self.page([])
        }
        let source = ChatMailboxSource(helper: helper)
        guard case .changed(let partial) = try await source.read(ifChangedFrom: nil) else { return }
        // The revision is not kept for a read with a hole in it.
        #expect(partial.revision == .unsettled && partial.snapshot.notices.count == 1)
        failing.change { $0 = false }
        guard case .changed(let whole) = try await source.read(ifChangedFrom: partial.revision.token) else { return }
        #expect(whole.revision == .token("r-1") && whole.snapshot.notices.isEmpty)
    }

    @Test func aRefusedRefreshIsShownAndAnotherAccountStartsClean() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let kept = Kept(History())
            let helper = Self.liveHelper(kept)
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            model.apply(.setView(.conversations))
            model.apply(.setScope(Self.studio))
            model.apply(.open(Self.sam))

            // The helper refuses: signed out. The page says so instead of showing the old inbox as current.
            kept.change { $0.refusal = "sign in to a server first" }
            await model.refresh()
            guard case .failed(let reason) = model.phase else {
                Issue.record("a refused refresh left the inbox \(model.phase)")
                return
            }
            #expect(reason.contains("Sign in to a server first."))
            #expect(model.content.rows.isEmpty && model.content.reading == nil)

            // Someone else signs in. The read asks for everything, whatever the revision says, and
            // neither the open row nor the scope of the earlier account is carried over.
            kept.change { $0.refusal = nil; $0.account = "u-other"; $0.texts = ["theirs"] }
            await model.refresh()
            #expect(Self.lists(helper).last?.input == .object([:]))
            #expect(model.phase == .loaded && model.snapshot.accounts.map(\.id) == ["u-other"])
            #expect(model.snapshot.messages.compactMap(\.text) == ["theirs"])
            #expect(model.scope == nil && model.selection.isEmpty && model.content.reading == nil)
            #expect(model.view == .conversations)
        }
    }

    @Test func refreshingStopsWhenThePageLeaves() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let helper = Self.liveHelper(Kept(History()))
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            let visible = Task { await model.refreshWhileVisible(every: .milliseconds(2)) }
            await Self.until { Self.lists(helper).count >= 4 }
            #expect(Self.lists(helper).count >= 4)
            visible.cancel()
            await visible.value
            let asked = helper.all.count
            try await Task.sleep(for: .milliseconds(40))
            #expect(helper.all.count == asked)
            // Every one of them found nothing changed: one page read, and the inbox still loaded.
            #expect(Self.pages(helper) == 1 && model.phase == .loaded && model.snapshot.messages.count == 1)

            // The fixture is read once: there is nothing to refresh, cancelled or not.
            let sample = ChatInboxModel(source: ChatInboxFixture(), defaults: defaults)
            await sample.load()
            await sample.refreshWhileVisible(every: .milliseconds(1))
            #expect(sample.phase == .loaded)
        }
    }

    @Test func aRefreshStoppedWithItsPageLeavesTheInboxAsItWas() async throws {
        try await ChatInboxTests.withDefaults { defaults in
            let leaving = Kept(false)
            let helper = RoutedMultiplayerHelper { call in
                if leaving.now { withUnsafeCurrentTask { $0?.cancel() } }
                if call.verb == .chatMailboxes {
                    // Changed every time, so each read goes on to the pages.
                    let profile = Self.profile("s-studio", relay: "studio-relay", peers: [Self.peer("u-sam", inbox: true)])
                    return #"{"profiles":[\#(profile)],"revision":"r-\#(UUID().uuidString)"}"#
                }
                return Self.page([Self.received("n-1", "m-1", at: "2026-11-30T10:01:00Z", "one")])
            }
            let model = ChatInboxModel(source: ChatMailboxSource(helper: helper), defaults: defaults)
            await model.load()
            let before = model.content
            leaving.change { $0 = true }
            let visible = Task { await model.refreshWhileVisible(every: .milliseconds(1)) }
            await visible.value
            // Not a failure and not a loading state: the read simply ended, and so did the refreshing.
            #expect(model.content == before && before.phase == .loaded)
        }
    }

    /// A live source whose reads wait to be answered, in the order they were asked.
    final class HeldSource: ChatInboxLiveSource {
        private let waiting = Mutex<[CheckedContinuation<ChatInboxChange, any Error>]>([])

        var count: Int { waiting.withLock { $0.count } }
        func snapshot() async throws -> ChatInboxSnapshot { throw CancellationError() }

        func read(ifChangedFrom token: String?) async throws -> ChatInboxChange {
            try await withCheckedThrowingContinuation { asked in waiting.withLock { $0.append(asked) } }
        }

        /// Answers the read at `index` with a snapshot holding one message of that text.
        func answer(_ index: Int, _ text: String) {
            let message = ChatMessage(ref: text, scope: ChatScope(account: "u-ryan", relay: "s-studio"), peer: "fixture-sam", peerID: "u-sam",
                                      direction: .received, sentAt: Date(timeIntervalSince1970: 1_800_000_000), body: .text(text))
            let snapshot = ChatInboxSnapshot(accounts: [ChatAccount(id: "u-ryan", name: "fixture-ryan", handle: "fixture-ryan")],
                                             relays: [ChatRelay(id: "s-studio", name: "studio-relay")], messages: [message])
            waiting.withLock { $0[index] }.resume(returning: .changed(ChatInboxRead(snapshot: snapshot, revision: .token(text))))
        }
    }

    @Test func aRefreshOvertakenByAReloadDoesNotInstallItsOlderAnswer() async throws {
        await ChatInboxTests.withDefaults { defaults in
            let source = HeldSource()
            let model = ChatInboxModel(source: source, defaults: defaults)
            let first = Task { await model.load() }
            await Self.until { source.count == 1 }
            source.answer(0, "first")
            await first.value
            #expect(model.snapshot.messages.map(\.ref) == ["first"])

            // A refresh is reading when the person reloads.
            let refresh = Task { await model.refresh() }
            await Self.until { source.count == 2 }
            model.apply(.reload)
            await Self.until { source.count == 3 }
            #expect(model.phase == .loading)
            // While the reload reads, a refresh stands aside instead of starting a third read.
            await model.refresh()
            #expect(source.count == 3)

            source.answer(2, "reloaded")
            await Self.until { model.phase == .loaded }
            #expect(model.snapshot.messages.map(\.ref) == ["reloaded"])
            // The refresh answers last, with what it read before the reload. It is not shown.
            source.answer(1, "stale")
            await refresh.value
            #expect(model.phase == .loaded && model.snapshot.messages.map(\.ref) == ["reloaded"])
        }
    }
}
