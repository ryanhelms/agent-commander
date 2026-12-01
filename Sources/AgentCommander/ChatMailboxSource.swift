import Foundation

// MULTIPLAYER ADAPTER (AC Chat inbox, issue #400).
// The Inbox's production source. It reads the AC Chat history this Mac keeps, through the bundled
// `commander-network` helper and its owner-local socket: `chat-mailboxes` for the relays, accounts
// and people, then `chat-mailbox-page` for each person's received and sent messages, a page at a
// time until there are no older ones. It only reads. Nothing here sends, replies or contacts a relay.
//
// The helper names what it listed with an opaque revision. A later read sends that revision back
// (`ifRevision`), and the helper answers `unchanged` when nothing it keeps is different. The source
// then reads no page and says nothing changed, so the model keeps the snapshot it has.
//
//   ChatMailboxWire     the helper's replies, as the device agent writes them
//   ChatMailboxError    why the inbox could not be read, in a sentence the page can show
//   ChatMailboxSource   the `ChatInboxSource` the live window uses
//
// What it will not do:
//   - show an empty inbox for a helper that is missing, too old to know the verbs, or refusing.
//     Each of those is an error, so the page says the messages could not be read.
//   - drop a healthy relay because another one failed. The failed one becomes a notice.
//   - state a date the helper did not send. A record without a readable time fails its mailbox.
//   - say nothing changed unless the helper said so, about the revision it was asked about.

// MARK: - Wire

/// The helper's replies. Field names are the device agent's (multiplayer/internal/device
/// chat_mailboxes.go and chat_sent.go, multiplayer/internal/actions chat.go and chat_history.go).
enum ChatMailboxWire {
    /// `revision` names what was listed. A helper from before revisions sends none. An empty one
    /// means part of the history could not be read, so the next read must ask for everything.
    /// `unchanged` answers `ifRevision`: nothing differs from that revision, and `profiles` is empty.
    struct Catalogue: Decodable, Sendable {
        let profiles: [Profile]
        let revision: String?
        let unchanged: Bool?
    }

    /// One configured relay. `accountId` and `peers` are set only while `available`.
    struct Profile: Decodable, Sendable {
        let serverId: String
        let relayName: String?
        let accountId: String?
        let handle: String?
        let available: Bool
        /// `profile-unavailable` or `history-unavailable` when not available.
        let reason: String?
        let peers: [Peer]?
    }

    struct Peer: Decodable, Sendable {
        let peerId: String
        let handle: String?
        let hasInbox: Bool
        let hasSent: Bool
    }

    /// One page of one direction, newest first. `incomplete` comes with received pages only: this
    /// Mac dropped older received messages before it kept a history.
    struct Page: Decodable, Sendable {
        let messages: [Record]
        let nextBefore: String?
        let incomplete: Bool?
    }

    /// A received note or a sent attempt. A received note has `id`, its place in the inbox and the
    /// cursor for older pages, and `receivedAt`. A sent attempt has `attemptedAt`. Both carry the
    /// `messageId` the two sides share, which is what `replyTo` names.
    struct Record: Decodable, Sendable {
        let id: String?
        let messageId: String?
        let replyTo: String?
        let topic: Topic?
        let text: String?
        let attachment: Attachment?
        let receivedAt: String?
        let attemptedAt: String?
    }

    struct Topic: Decodable, Sendable {
        let id: String
        let name: String
    }

    struct Attachment: Decodable, Sendable {
        let name: String
        let size: Int
        let sha256: String?
    }
}

// MARK: - Errors

/// Why the inbox could not be read. The model shows `errorDescription` after its own lead-in.
struct ChatMailboxError: LocalizedError, Equatable, Sendable {
    let message: String

    var errorDescription: String? { message }
}

// MARK: - Source

struct ChatMailboxSource: ChatInboxLiveSource {
    /// Messages asked for per page. The device agent allows up to 32.
    static let pageLimit = 16
    /// A message's text may be tens of kilobytes, so a page needs more room than a tray reply.
    static let outputLimit = 4 * 1024 * 1024
    /// More pages than any kept history has. A helper that keeps answering with a cursor stops here.
    static let pageCap = 10_000

    /// The live window's source: the helper the network tray runs. It is made once.
    static let live = ChatMailboxSource(location: MultiplayerHelperLocator.resolve())

    /// The helper to ask, or why there is none. A missing helper is an error the page shows, never
    /// an empty inbox.
    let client: Result<MultiplayerClient, MultiplayerFailure>
    var now: @Sendable () -> Date = { Date() }

    init(helper: any MultiplayerHelper) {
        client = .success(MultiplayerClient(helper: helper))
    }

    init(location: Result<MultiplayerHelperLocation, MultiplayerFailure>) {
        client = location.map {
            MultiplayerClient(helper: MultiplayerProcessHelper(executable: $0.url, outputLimit: Self.outputLimit))
        }
    }

    /// One read of everything, with no condition.
    func snapshot() async throws -> ChatInboxSnapshot {
        guard let read = try await everything(ifChangedFrom: nil) else {
            throw ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)
        }
        return read.snapshot
    }

    func read(ifChangedFrom token: String?) async throws -> ChatInboxChange {
        guard let read = try await everything(ifChangedFrom: token) else { return .unchanged }
        return .changed(read)
    }

    /// `chat-mailboxes`, with the revision to compare against when there is one.
    private func list(_ client: MultiplayerClient, ifRevision token: String?) async throws -> ChatMailboxWire.Catalogue {
        do {
            let payload: [String: MultiplayerPayloadValue] = token.map { ["ifRevision": .string($0)] } ?? [:]
            return try await client.fetch(.chatMailboxes, payload, as: ChatMailboxWire.Catalogue.self)
        } catch {
            throw try Self.listFailure(error)
        }
    }

    /// The whole inbox, or nil when the helper says nothing changed since `token`. The helper
    /// checks the signed-in identity on every call, this one included. Nothing is kept here
    /// between calls, so there is no earlier account's snapshot to hand back.
    private func everything(ifChangedFrom token: String?) async throws -> ChatInboxRead? {
        let client: MultiplayerClient
        switch self.client {
        case .success(let found): client = found
        case .failure(let failure): throw ChatMailboxError(message: failure.message)
        }

        let condition = token.flatMap { $0.isEmpty ? nil : $0 }
        var catalogue = try await list(client, ifRevision: condition)
        if catalogue.unchanged == true {
            if let condition, catalogue.revision == condition { return nil }
            // "Unchanged" about a revision that was not asked about says nothing. Ask for everything.
            catalogue = try await list(client, ifRevision: nil)
            guard catalogue.unchanged != true else {
                throw ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)
            }
        }

        // A mailbox page that failed is asked for again by the next read, whatever the revision.
        var pageFailed = false
        var snapshot = ChatInboxSnapshot(now: now())
        // Something read without a problem: a mailbox, or a signed-in relay with nobody on it yet.
        var cleanReads = 0
        var seen = Set<String>()
        for profile in catalogue.profiles {
            try Task.checkCancellation()
            let relay = profile.serverId
            let relayName = Self.shown(profile.relayName) ?? relay.multiplayerDisplay
            if !snapshot.relays.contains(where: { $0.id == relay }) {
                snapshot.relays.append(ChatRelay(id: relay, name: relayName))
            }
            guard profile.available, let account = profile.accountId, !account.isEmpty else {
                snapshot.notices.append(ChatInboxNotice(relay: relay, text: Self.unavailable(relayName, reason: profile.reason)))
                continue
            }
            let own = Self.shown(profile.handle)
            if !snapshot.accounts.contains(where: { $0.id == account }) {
                snapshot.accounts.append(ChatAccount(id: account, name: own ?? account.multiplayerDisplay, handle: own ?? "you"))
            }
            let scope = ChatScope(account: account, relay: relay)
            let peers = profile.peers ?? []
            if peers.isEmpty { cleanReads += 1 }
            let names = Self.names(for: peers)
            var isIncomplete = false
            for peer in peers {
                let name = names[peer.peerId] ?? peer.peerId.multiplayerDisplay
                for direction in [ChatMessage.Direction.received, .sent] where direction == .received ? peer.hasInbox : peer.hasSent {
                    let mailbox = try await read(client, scope: scope, peer: peer.peerId, name: name, direction: direction)
                    // The same message is listed once, even if a helper hands it over twice.
                    snapshot.messages += mailbox.messages.filter { seen.insert($0.id).inserted }
                    isIncomplete = isIncomplete || mailbox.isIncomplete
                    if let failure = mailbox.failure {
                        pageFailed = true
                        let lead = "Some messages \(direction == .sent ? "sent to" : "received from") \(name) on \(relayName) couldn’t be read."
                        snapshot.notices.append(ChatInboxNotice(relay: relay, account: account,
                                                                text: MultiplayerSentence.join(lead, failure.message)))
                    } else {
                        cleanReads += 1
                    }
                }
            }
            if isIncomplete {
                snapshot.notices.append(ChatInboxNotice(
                    relay: relay, account: account,
                    text: "Some older messages received on \(relayName) are no longer on this Mac."))
            }
        }
        // Nothing could be read at all: that is a failure to say, not an inbox with no messages.
        if snapshot.messages.isEmpty, cleanReads == 0, !snapshot.notices.isEmpty {
            throw ChatMailboxError(message: snapshot.notices.map(\.text).joined(separator: " "))
        }
        let revision: ChatInboxRevision = switch catalogue.revision {
        case nil: .unsupported
        case let token? where !token.isEmpty && !pageFailed: .token(token)
        default: .unsettled
        }
        return ChatInboxRead(snapshot: snapshot, revision: revision)
    }

    // MARK: Pages

    struct Mailbox: Sendable {
        var messages: [ChatMessage] = []
        var isIncomplete = false
        /// Set when a page could not be read. `messages` then holds the newer pages that could.
        var failure: MultiplayerFailure?
    }

    /// Every page of one person's messages in one direction, newest first, until the helper names
    /// no older one. A page that fails ends the read and keeps what came before it. Only
    /// cancellation throws.
    private func read(_ client: MultiplayerClient, scope: ChatScope, peer: String, name: String,
                      direction: ChatMessage.Direction) async throws -> Mailbox {
        var mailbox = Mailbox()
        var before: String?
        var cursors = Set<String>()
        for _ in 0..<Self.pageCap {
            try Task.checkCancellation()
            var payload: [String: MultiplayerPayloadValue] = [
                "serverId": .string(scope.relay), "accountId": .string(scope.account), "peerId": .string(peer),
                "direction": .string(direction.rawValue), "limit": .number(Self.pageLimit)
            ]
            if let before { payload["before"] = .string(before) }
            let page: ChatMailboxWire.Page
            do {
                page = try await client.fetch(.chatMailboxPage, payload, as: ChatMailboxWire.Page.self)
            } catch {
                let failure = MultiplayerFailure.from(error)
                if failure == .cancelled || Task.isCancelled { throw CancellationError() }
                mailbox.failure = failure
                return mailbox
            }
            mailbox.isIncomplete = mailbox.isIncomplete || page.incomplete == true
            for record in page.messages {
                guard let message = Self.message(record, scope: scope, peer: peer, name: name, direction: direction) else {
                    mailbox.failure = .invalidResponse
                    return mailbox
                }
                mailbox.messages.append(message)
            }
            guard let next = page.nextBefore, !next.isEmpty else { return mailbox }
            // A cursor that comes back, or one with no messages before it, would never end.
            guard !page.messages.isEmpty, cursors.insert(next).inserted else {
                mailbox.failure = .invalidResponse
                return mailbox
            }
            before = next
        }
        mailbox.failure = .invalidResponse
        return mailbox
    }

    // MARK: Mapping

    /// One record as the inbox's message. Nil when the record has no ID or no readable time: the
    /// inbox never makes one up.
    static func message(_ record: ChatMailboxWire.Record, scope: ChatScope, peer: String, name: String,
                        direction: ChatMessage.Direction) -> ChatMessage? {
        // A reply names its parent by the message ID both sides share. The inbox item ID is this
        // Mac's alone; it stands in only for a note kept before message IDs were recorded.
        let wire = record.messageId.flatMap { $0.isEmpty ? nil : $0 }
        let local = direction == .received ? record.id.flatMap { $0.isEmpty ? nil : $0 } : nil
        guard let ref = wire ?? local,
              let stamp = direction == .received ? record.receivedAt : record.attemptedAt,
              let date = date(stamp) else { return nil }
        let attachments = record.attachment.map { file in
            [ChatAttachment(id: file.sha256.flatMap { $0.isEmpty ? nil : $0 } ?? "file", filename: file.name,
                            bytes: file.size, sha256: file.sha256.flatMap { $0.isEmpty ? nil : $0 })]
        } ?? []
        let topic = record.topic.flatMap { $0.id.isEmpty || $0.name.isEmpty ? nil : $0 }
        return ChatMessage(ref: ref, scope: scope, peer: name, peerID: peer, direction: direction,
                           topic: topic?.name, topicID: topic?.id,
                           parent: record.replyTo.flatMap { $0.isEmpty ? nil : $0 }, sentAt: date,
                           body: .text(record.text ?? ""), attachments: attachments)
    }

    /// The device agent's timestamp: RFC 3339 with up to nine fractional digits. Nil for anything
    /// else, and for Go's zero time, which is the absence of a time.
    static func date(_ text: String) -> Date? {
        let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
        let whole = Date.ISO8601FormatStyle()
        guard let date = (try? fractional.parse(text)) ?? (try? whole.parse(text)),
              date.timeIntervalSince1970 > 0 else { return nil }
        return date
    }

    /// The name each person is shown by: the handle when the helper has one, otherwise the ID. Two
    /// people in the scope who would be shown alike get their ID added, so no two rows read the same.
    static func names(for peers: [ChatMailboxWire.Peer]) -> [String: String] {
        let handles = peers.map { (id: $0.peerId, handle: shown($0.handle)) }
        let shownName = handles.map { $0.handle ?? $0.id.multiplayerDisplay }
        let counts = Dictionary(shownName.map { ($0, 1) }, uniquingKeysWith: +)
        var names: [String: String] = [:]
        for (peer, name) in zip(handles, shownName) {
            names[peer.id] = counts[name] == 1 || peer.handle == nil ? name : "\(name) (\(peer.id.multiplayerDisplay))"
        }
        return names
    }

    /// Helper-supplied text made safe to draw. Nil when there is none.
    private static func shown(_ text: String?) -> String? {
        guard let clean = text?.multiplayerDisplay, !clean.isEmpty else { return nil }
        return clean
    }

    /// Why a relay's messages aren't shown, from the helper's reason.
    static func unavailable(_ relayName: String, reason: String?) -> String {
        switch reason {
        case "history-unavailable":
            "The messages kept for \(relayName) couldn’t be read, so they aren’t shown."
        case "profile-unavailable":
            "Messages on \(relayName) aren’t shown: no account is signed in there on this Mac, or the relay’s key changed."
        default:
            "Messages on \(relayName) aren’t available."
        }
    }

    /// The error for a `chat-mailboxes` call that failed. Cancellation stays cancellation.
    static func listFailure(_ error: any Error) throws -> ChatMailboxError {
        let failure = MultiplayerFailure.from(error)
        if failure == .cancelled { throw CancellationError() }
        if case .rejected(let reason) = failure {
            // A helper older than this verb refuses it. It is not an inbox with no messages.
            return ChatMailboxError(message: MultiplayerSentence.join(
                "The network helper couldn’t list AC Chat messages. It may be older than this copy of Agent Commander.",
                reason))
        }
        return ChatMailboxError(message: failure.message)
    }
}
