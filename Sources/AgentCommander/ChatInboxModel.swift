import Foundation
import Observation

// ATOMIC LEVEL: Values and the feature model (AC Chat inbox, issue #400). Provisional until the
// prototype is approved.
// One inbox for every account and relay this Mac is signed in to. It reads, searches and joins;
// it never sends. Agents send and reply from Codex or Claude.
//
//   ChatInboxSnapshot   what a source hands over: accounts, relays, messages, known history gaps,
//                       and a notice for what it could not hand over
//   ChatInboxSource     the one seam to a backend. The live window reads the network helper
//                       (ChatMailboxSource.swift); the design preview reads the fixture. A model
//                       made without a source says the inbox is unavailable
//   ChatInboxLiveSource a source that can say nothing changed, so the model can read it again
//                       while the page shows. The network helper's is one; the fixture is not
//   ChatThread          one explicit reply chain: every message that leads back to the same root
//   ChatTopic           what the Topics view lists: one thread, or several the person joined
//   ChatReading         what the reader draws: messages in the order sent, with a placeholder for
//                       a parent that isn't on this Mac and a marker for a known history gap
//   ChatInbox           the pure rules: chains, joins, conversations, search, rows
//   ChatInboxContent    everything the page draws, as one value
//   ChatInboxAction     everything the page can ask for
//   ChatInboxModel      owns the state: view, search, scope, selection, joins. The view and the
//                       joins are kept across launches in the defaults it is given. It reads a
//                       live source again every few seconds, one read at a time

// MARK: - What a source hands over

/// An account this Mac is signed in with.
struct ChatAccount: Identifiable, Equatable, Sendable {
    let id: String
    /// The profile's name on this Mac: "Work", "Personal".
    var name: String
    /// The person's own handle in that account.
    var handle: String
}

struct ChatRelay: Identifiable, Equatable, Sendable {
    let id: String
    var name: String
}

/// One account on one relay. A handle means one person only inside a scope.
struct ChatScope: Hashable, Sendable {
    let account: String
    let relay: String

    var id: String { "\(account)@\(relay)" }
}

/// One person inside a scope. The same handle in another scope is someone else.
struct ChatPeerKey: Hashable, Sendable {
    let scope: ChatScope
    /// The name the person is shown by.
    let handle: String
    /// The person's stable ID in the scope, when the source has one. Two people may share a handle
    /// or have none; the ID is then what tells them apart, and what keeps one person together.
    var peerID: String? = nil

    /// What the person is known by: the stable ID, or the handle for a source that has only handles.
    private var identity: String { peerID ?? handle }
    var id: String { "\(scope.id)/\(identity)" }

    static func == (left: ChatPeerKey, right: ChatPeerKey) -> Bool {
        left.scope == right.scope && left.identity == right.identity
    }

    func hash(into hasher: inout Hasher) {
        hasher.combine(scope)
        hasher.combine(identity)
    }
}

struct ChatAttachment: Identifiable, Equatable, Sendable {
    let id: String
    var filename: String
    var bytes: Int
    /// Sample text the prototype shows when the attachment is opened. Nil has no preview.
    var preview: String? = nil
    /// The file's SHA-256 digest as the helper recorded it. Nil when the source has none.
    var sha256: String? = nil
}

/// A message's text: in the message, or kept in a file. The reader shows both. Search reads the
/// first and, of the second, the file's name only.
enum ChatBody: Equatable, Sendable {
    case text(String)
    /// `preview` is the sample text the prototype shows when the file is opened. It is never searched.
    case file(name: String, bytes: Int, preview: String? = nil)
}

struct ChatMessage: Identifiable, Equatable, Sendable {
    enum Direction: String, Equatable, Sendable { case received, sent }

    /// The message ID used for reply correlation with this peer.
    let ref: String
    var scope: ChatScope
    /// The other person's handle.
    var peer: String
    /// The other person's stable ID in the scope (`ChatPeerKey.peerID`).
    var peerID: String? = nil
    var direction: Direction
    var topic: String? = nil
    /// The shared topic ID in this peer's account and relay, when the message names a topic.
    var topicID: String? = nil
    /// The `ref` this message replies to, in the same scope.
    var parent: String? = nil
    var sentAt: Date
    var body: ChatBody
    var attachments: [ChatAttachment] = []

    var id: String {
        guard let peerID else { return "\(scope.id)/\(ref)" }
        return "\(scope.id)/\(peerID)/\(ref)"
    }
    var peerKey: ChatPeerKey { ChatPeerKey(scope: scope, handle: peer, peerID: peerID) }

    /// The text search reads and a row previews. Nil for a body kept in a file.
    var text: String? {
        if case .text(let text) = body { return text }
        return nil
    }
}

/// A span of one conversation this Mac knows it does not hold.
struct ChatHistoryGap: Identifiable, Equatable, Sendable {
    let id: String
    var peer: ChatPeerKey
    var from: Date
    var to: Date
    /// One sentence in the person's words: why the messages aren't here.
    var reason: String
}

/// Something a source could not hand over, in one sentence: a relay it could not read, or older
/// messages this Mac no longer holds. A span whose dates are known is a `ChatHistoryGap` instead;
/// a notice never states a date the source does not have.
struct ChatInboxNotice: Equatable, Sendable {
    /// The relay it is about, and the account when the source knows one.
    var relay: String
    var account: String? = nil
    var text: String
}

struct ChatInboxSnapshot: Equatable, Sendable {
    var accounts: [ChatAccount] = []
    var relays: [ChatRelay] = []
    var messages: [ChatMessage] = []
    var gaps: [ChatHistoryGap] = []
    var notices: [ChatInboxNotice] = []
    var now = Date()

    func account(_ id: String) -> ChatAccount? { accounts.first { $0.id == id } }
    func relayName(_ id: String) -> String { relays.first { $0.id == id }?.name ?? id }
    func accountName(_ id: String) -> String { account(id)?.name ?? id }
    /// "Work on studio-relay".
    func scopeName(_ scope: ChatScope) -> String { "\(accountName(scope.account)) on \(relayName(scope.relay))" }
}

/// Where the inbox's messages come from. The backend implements this one call; the page and the
/// model need nothing else from it.
///
/// The source decides what this Mac may show: it hands over only the accounts, relays and messages
/// the owner authorized it to read. The model and the page show everything in a snapshot and ask
/// for nothing more, so nothing above this call reads a mailbox, a file or a relay.
///
/// The live window's source is the Inbox plugin's (InboxSystemPlugin.swift), which the composition
/// root sets to the network helper's (ChatMailboxSource.swift). While it is nil the inbox is
/// unavailable and lists nothing.
protocol ChatInboxSource: Sendable {
    func snapshot() async throws -> ChatInboxSnapshot
}

/// What a live source read the snapshot at.
enum ChatInboxRevision: Equatable, Sendable {
    /// The source can't tell whether anything changed, so it is read once and not again.
    case unsupported
    /// The next read must ask for everything: nothing is read yet, or part of the last read failed.
    case unsettled
    /// The next read may ask whether anything changed since this.
    case token(String)

    var token: String? {
        if case .token(let token) = self { return token }
        return nil
    }
}

struct ChatInboxRead: Equatable, Sendable {
    var snapshot: ChatInboxSnapshot
    var revision: ChatInboxRevision
}

enum ChatInboxChange: Equatable, Sendable {
    /// The source said, in so many words, that nothing differs from the revision asked about.
    case unchanged
    case changed(ChatInboxRead)
}

/// A source the model can read again while the page shows. `token` is the revision of the snapshot
/// the model holds, or nil to read everything. The source answers `unchanged` only when its backend
/// said so about that revision. It checks what the owner may read on every call, as `snapshot` does.
protocol ChatInboxLiveSource: ChatInboxSource {
    func read(ifChangedFrom token: String?) async throws -> ChatInboxChange
}

// MARK: - Derived values

/// One named topic or one reply chain whose messages lead to the same root.
struct ChatThread: Identifiable, Equatable, Sendable {
    let id: String
    let peer: ChatPeerKey
    /// The topic name, or the first title a message in an unnamed reply chain carries.
    var title: String?
    /// In the order sent.
    var messages: [ChatMessage]
    /// The root this chain replies to, when that message isn't on this Mac.
    var missingParent: String?

    var last: Date { messages.last?.sentAt ?? .distantPast }
    var shownTitle: String { title ?? "No topic" }
}

/// A row of the Topics view: one thread, or several joined for reading. The first is the one the
/// others were joined to.
struct ChatTopic: Identifiable, Equatable, Sendable {
    var threads: [ChatThread]

    var id: String { threads[0].id }
    var peer: ChatPeerKey { threads[0].peer }
    var isJoined: Bool { threads.count > 1 }
    var messages: [ChatMessage] { ChatInbox.ordered(threads.flatMap(\.messages)) }
    var last: Date { threads.map(\.last).max() ?? .distantPast }
}

/// Where a search found its words in one message.
enum ChatHit: Equatable, Sendable {
    /// The words in the message's text, with what stands around them.
    case body(String)
    case attachment(String)
}

/// What a message replies to, as the reader says it.
enum ChatReply: Equatable, Sendable {
    case to(author: String, at: Date)
    case missing(ref: String)
}

struct ChatLine: Identifiable, Equatable, Sendable {
    let message: ChatMessage
    /// The handle the message is from: the peer's, or the person's own in that account.
    var author: String
    var reply: ChatReply?
    var hit: ChatHit?

    var id: String { message.id }
}

enum ChatEntry: Identifiable, Equatable, Sendable {
    /// Where a topic starts or resumes, in a reading that holds more than one.
    case topic(id: String, title: String)
    /// The message a chain replies to isn't on this Mac.
    case missingParent(id: String, ref: String)
    case gap(ChatHistoryGap)
    case message(ChatLine)

    var id: String {
        switch self {
        case .topic(let id, _): "topic:\(id)"
        case .missingParent(let id, _): "missing:\(id)"
        case .gap(let gap): "gap:\(gap.id)"
        case .message(let line): line.id
        }
    }
}

struct ChatReading: Equatable, Sendable {
    enum Kind: Equatable, Sendable { case topic, joined(Int), conversation(topics: Int) }

    let id: String
    var kind: Kind
    var title: String
    var peer: ChatPeerKey
    /// "Work on studio-relay", and the person's own handle there.
    var scopeName: String
    var ownHandle: String
    var entries: [ChatEntry]

    var messageCount: Int {
        entries.reduce(0) { if case .message = $1 { $0 + 1 } else { $0 } }
    }
}

struct ChatInboxRow: Identifiable, Equatable, Sendable {
    let id: String
    var title: String
    var handle: String
    var relayID: String
    var relayName: String
    /// The account's name, only where the handle alone could mean someone in another account.
    var accountTag: String?
    var messageCount: Int
    var last: Date
    var lastDirection: ChatMessage.Direction
    /// The last message's first line, or the hit while a search is on.
    var preview: String
    var hit: ChatHit?
    var matchCount = 0
    /// Topics joined in this row (Topics view), or topics in the conversation (Conversations view).
    var topicCount = 1
    var isJoined = false
    var attachmentCount = 0
    var hasGap = false
    var hasMissingParent = false
}

/// The two ways the inbox lists the same messages.
enum ChatInboxView: String, CaseIterable, Equatable, Sendable {
    /// Each reply chain on its own. The first launch opens here.
    case topics
    /// One running conversation per person in a scope.
    case conversations

    var title: String { self == .topics ? "Topics" : "Conversations" }
    var noun: String { self == .topics ? "topic" : "conversation" }
}

struct ChatScopeOption: Identifiable, Equatable, Sendable {
    /// Nil is every account and relay.
    let scope: ChatScope?
    let title: String

    var id: String { scope?.id ?? "all" }
}

struct ChatJoinCandidate: Identifiable, Equatable, Sendable {
    let id: String
    var title: String
    var messageCount: Int
    var last: Date
}

struct ChatInboxContent: Equatable, Sendable {
    /// `unavailable`: this window has no source to read messages from.
    enum Phase: Equatable, Sendable { case loading, loaded, failed(String), unavailable }

    var phase = Phase.loading
    var view = ChatInboxView.topics
    var query = ""
    var scope: ChatScope? = nil
    var scopeOptions: [ChatScopeOption] = []
    /// One line under the page title.
    var summary = ""
    var rows: [ChatInboxRow] = []
    var selectedID: String? = nil
    var reading: ChatReading? = nil
    /// Topics the open one can join: the same person in the same account on the same relay.
    var joinCandidates: [ChatJoinCandidate] = []
    var openAttachment: String? = nil
    /// Messages in the scope whose text is in a file, which a search did not read.
    var unsearched = 0
    /// The scope holds no message at all, search or not.
    var isEmpty = true
    var now = Date()

    var isSearching: Bool { !ChatInbox.needle(query).isEmpty }
    var scopeTitle: String { scopeOptions.first { $0.scope == scope }?.title ?? ChatInbox.allScopes }
}

enum ChatInboxAction: Equatable, Sendable {
    case setView(ChatInboxView)
    case search(String)
    case setScope(ChatScope?)
    case open(String)
    case close
    /// Moves the selection up or down the rows.
    case move(Int)
    /// Joins the named topic to the open one.
    case join(String)
    /// Takes the open topic's joins apart.
    case separate
    case toggleAttachment(String)
    case reload
}

// MARK: - Rules

enum ChatInbox {
    static let allScopes = "All accounts"

    /// Messages in the order sent. Two sent in the same second keep the order of their IDs.
    static func ordered(_ messages: [ChatMessage]) -> [ChatMessage] {
        messages.sorted { ($0.sentAt, $0.ref) < ($1.sentAt, $1.ref) }
    }

    /// An explicit topic groups independent messages. An unnamed reply inherits the first named
    /// topic in its retained parent chain, or stays in its reply chain when no such parent exists.
    /// Parents, topic IDs and missing roots are resolved within the same person and scope.
    static func threads(in messages: [ChatMessage]) -> [ChatThread] {
        var index: [ChatPeerKey: [String: ChatMessage]] = [:]
        for message in messages { index[message.peerKey, default: [:]][message.ref] = message }
        struct Root: Hashable {
            enum Kind: Hashable {
                case reply(ref: String, missing: Bool)
                case topic(String)
            }
            let peer: ChatPeerKey
            let kind: Kind
        }
        var chains: [Root: [ChatMessage]] = [:]
        for message in messages {
            let known = index[message.peerKey] ?? [:]
            var current = message, seen: Set<String> = [message.ref], missing: String?, loop: String?
            while current.topicID == nil, let parent = current.parent {
                guard let next = known[parent] else { missing = parent; break }
                // A loop of replies has no root. Every message in it names the same one: the least ID.
                guard seen.insert(parent).inserted else { loop = seen.min(); break }
                current = next
            }
            let kind = current.topicID.map(Root.Kind.topic)
                ?? .reply(ref: missing ?? loop ?? current.ref, missing: missing != nil)
            chains[Root(peer: message.peerKey, kind: kind), default: []].append(message)
        }
        return chains.map { root, members in
            let inOrder = ordered(members)
            switch root.kind {
            case .topic(let topicID):
                let title = inOrder.lazy.filter { $0.topicID == topicID }.compactMap(\.topic).first { !$0.isEmpty }
                // Wire references cannot contain '#', so this stays distinct from a reply chain ID.
                return ChatThread(id: "\(root.peer.id)#topic#\(topicID)", peer: root.peer,
                                  title: title, messages: inOrder, missingParent: nil)
            case .reply(let ref, let missing):
                return ChatThread(id: "\(root.peer.id)#\(ref)", peer: root.peer,
                                  title: inOrder.compactMap(\.topic).first { !$0.isEmpty },
                                  messages: inOrder, missingParent: missing ? ref : nil)
            }
        }
        .sorted { ($1.last, $0.id) < ($0.last, $1.id) }
    }

    /// Two topics can be read as one only when they are with the same person, in the same account,
    /// on the same relay.
    static func canJoin(_ left: ChatThread, _ right: ChatThread) -> Bool {
        left.id != right.id && left.peer == right.peer
    }

    /// The Topics view's rows: each thread alone, or with the threads joined to it. A join that
    /// names a thread no longer listed, or one of another person or scope, is left out.
    static func topics(_ threads: [ChatThread], joins: [[String]]) -> [ChatTopic] {
        var taken = Set<String>(), topics: [ChatTopic] = []
        let byID = Dictionary(uniqueKeysWithValues: threads.map { ($0.id, $0) })
        for join in joins {
            guard let first = join.first.flatMap({ byID[$0] }), !taken.contains(first.id) else { continue }
            var members = [first]
            for id in join.dropFirst() {
                guard let thread = byID[id], !taken.contains(id), canJoin(first, thread),
                      !members.contains(where: { $0.id == id }) else { continue }
                members.append(thread)
            }
            guard members.count > 1 else { continue }
            members.forEach { taken.insert($0.id) }
            topics.append(ChatTopic(threads: members))
        }
        topics += threads.filter { !taken.contains($0.id) }.map { ChatTopic(threads: [$0]) }
        return topics.sorted { ($1.last, $0.id) < ($0.last, $1.id) }
    }

    /// The joins after `added` joins the topic `primary` leads. Nil when the two can't join.
    static func joining(_ added: String, to primary: String, joins: [[String]], threads: [ChatThread]) -> [[String]]? {
        guard let left = threads.first(where: { $0.id == primary }),
              let right = threads.first(where: { $0.id == added }), canJoin(left, right) else { return nil }
        let leftGroup = joins.first { $0.contains(primary) } ?? [primary]
        let rightGroup = joins.first { $0.contains(added) } ?? [added]
        guard leftGroup != rightGroup else { return joins }
        let merged: [String] = leftGroup + rightGroup
        let kept: [[String]] = joins.filter { $0 != leftGroup && $0 != rightGroup }
        return kept + [merged]
    }

    // MARK: Search

    /// The words a search looks for.
    static func needle(_ query: String) -> String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Every place the words stand in a text, ignoring case and accents.
    static func ranges(of query: String, in text: String) -> [Range<String.Index>] {
        let words = needle(query)
        guard !words.isEmpty else { return [] }
        var found: [Range<String.Index>] = [], start = text.startIndex
        while start < text.endIndex,
              let range = text.range(of: words, options: [.caseInsensitive, .diacriticInsensitive], range: start..<text.endIndex) {
            found.append(range)
            start = range.upperBound
        }
        return found
    }

    /// Where a search finds its words in a message: its text first, then the name of the file that
    /// holds its text, then an attachment's file name. Text kept in a file is not read, and
    /// neither is a topic, a handle or an ID.
    static func hit(in message: ChatMessage, query: String) -> ChatHit? {
        guard !needle(query).isEmpty else { return nil }
        if let text = message.text, let range = ranges(of: query, in: text).first {
            return .body(snippet(of: text, around: range))
        }
        if case .file(let name, _, _) = message.body, !ranges(of: query, in: name).isEmpty {
            return .attachment(name)
        }
        if let attachment = message.attachments.first(where: { !ranges(of: query, in: $0.filename).isEmpty }) {
            return .attachment(attachment.filename)
        }
        return nil
    }

    /// One line of a text around a match, cut at word ends where it can be.
    static func snippet(of text: String, around range: Range<String.Index>, reach: Int = 36) -> String {
        let flat = text.replacingOccurrences(of: "\n", with: " ")
        let lower = flat.distance(from: flat.startIndex, to: range.lowerBound)
        let upper = flat.distance(from: flat.startIndex, to: range.upperBound)
        let from = flat.index(flat.startIndex, offsetBy: max(0, lower - reach))
        let to = flat.index(flat.startIndex, offsetBy: min(flat.count, upper + reach))
        var piece = String(flat[from..<to])
        if from > flat.startIndex {
            if let space = piece.firstIndex(of: " "), piece.distance(from: piece.startIndex, to: space) < reach / 2 {
                piece = String(piece[piece.index(after: space)...])
            }
            piece = "…" + piece
        }
        if to < flat.endIndex { piece += "…" }
        return piece
    }

    /// The first line of a message, for a row. A message that is only a file names the file.
    static func preview(of message: ChatMessage) -> String {
        switch message.body {
        case .text(let text):
            if let line = text.split(separator: "\n", omittingEmptySubsequences: true).first { return String(line) }
            return message.attachments.first.map { "Attachment \($0.filename)" } ?? ""
        case .file(let name, _, _):
            return "Text kept in the file \(name)"
        }
    }

    // MARK: Reading

    /// What the reader draws for some threads of one person: every message in the order sent, each
    /// with what it replies to. A chain whose root isn't on this Mac gets a placeholder before its
    /// first message. A reading with more than one thread marks where each topic starts or resumes.
    /// A known gap is marked where it falls: always in a conversation, and in a topic only between
    /// two of its messages or ahead of a chain whose root is missing.
    static func reading(id: String, kind: ChatReading.Kind, title: String, threads: [ChatThread],
                        gaps: [ChatHistoryGap], snapshot: ChatInboxSnapshot, query: String) -> ChatReading? {
        guard let peer = threads.first?.peer else { return nil }
        let own = snapshot.account(peer.scope.account)?.handle ?? "you"
        let owner = Dictionary(threads.flatMap { thread in thread.messages.map { ($0.id, thread) } }, uniquingKeysWith: { first, _ in first })
        let messages = ordered(threads.flatMap(\.messages))
        let byRef = Dictionary(messages.map { ($0.ref, $0) }, uniquingKeysWith: { first, _ in first })
        var pending = gaps.filter { $0.peer == peer }.sorted { $0.from < $1.from }
        var entries: [ChatEntry] = [], started = Set<String>(), lastThread: String?
        let marksTopics = threads.count > 1
        let isConversation: Bool = { if case .conversation = kind { true } else { false } }()

        for (position, message) in messages.enumerated() {
            guard let thread = owner[message.id] else { continue }
            let opensChain = !started.contains(thread.id)
            while let gap = pending.first, gap.to <= message.sentAt {
                pending.removeFirst()
                let between = position > 0 && messages[position - 1].sentAt <= gap.from
                if isConversation || between || (opensChain && thread.missingParent != nil) { entries.append(.gap(gap)) }
            }
            if marksTopics, lastThread != thread.id {
                entries.append(.topic(id: "\(thread.id)@\(position)", title: thread.shownTitle))
            }
            if opensChain, let missing = thread.missingParent {
                entries.append(.missingParent(id: thread.id, ref: missing))
            }
            started.insert(thread.id)
            lastThread = thread.id
            var reply: ChatReply?
            if let parent = message.parent {
                if let source = byRef[parent] {
                    reply = .to(author: source.direction == .sent ? own : source.peer, at: source.sentAt)
                } else {
                    reply = .missing(ref: parent)
                }
            }
            entries.append(.message(ChatLine(message: message, author: message.direction == .sent ? own : message.peer,
                                             reply: reply, hit: hit(in: message, query: query))))
        }
        // A gap after the last message is part of a conversation's history too.
        if isConversation { entries += pending.map(ChatEntry.gap) }
        return ChatReading(id: id, kind: kind, title: title, peer: peer, scopeName: snapshot.scopeName(peer.scope),
                           ownHandle: own, entries: entries)
    }

    // MARK: Content

    /// Everything the page draws, from the snapshot and the model's state.
    static func content(snapshot: ChatInboxSnapshot, phase: ChatInboxContent.Phase, view: ChatInboxView, query: String,
                        scope: ChatScope?, selection: String?, joins: [[String]], openAttachment: String?) -> ChatInboxContent {
        var content = ChatInboxContent(phase: phase, view: view, query: query, scope: scope, now: snapshot.now)
        let scopes = orderedScopes(snapshot)
        content.scopeOptions = [ChatScopeOption(scope: nil, title: allScopes)]
            + scopes.map { ChatScopeOption(scope: $0, title: snapshot.scopeName($0)) }
        let messages = snapshot.messages.filter { scope == nil || $0.scope == scope }
        let chains = threads(in: messages)
        let listed = topics(chains, joins: joins)
        let people = Set(messages.map(\.peerKey))
        content.isEmpty = messages.isEmpty
        // What the source could not hand over is said with the count, for the scope that is showing.
        let notices = snapshot.notices.filter { notice in
            scope.map { $0.relay == notice.relay && (notice.account == nil || notice.account == $0.account) } ?? true
        }
        content.summary = ([summary(topics: chains.count, people: people.count, scopes: Set(messages.map(\.scope)).count)]
                           + notices.map(\.text)).joined(separator: " ")
        let searching = !needle(query).isEmpty
        content.unsearched = searching ? messages.filter { $0.text == nil }.count : 0
        // Whose handle could be read as someone else's: the same handle in another account.
        let everyone = Set(snapshot.messages.map(\.peerKey))
        func accountTag(_ peer: ChatPeerKey) -> String? {
            everyone.contains { $0.handle == peer.handle && $0.scope.account != peer.scope.account }
                ? snapshot.accountName(peer.scope.account) : nil
        }
        func row(id: String, title: String, peer: ChatPeerKey, messages: [ChatMessage], topicCount: Int,
                 isJoined: Bool, hasGap: Bool, hasMissingParent: Bool) -> ChatInboxRow? {
            guard let last = messages.last else { return nil }
            let hits = searching ? messages.reversed().compactMap { hit(in: $0, query: query) } : []
            if searching, hits.isEmpty { return nil }
            var line = preview(of: last)
            if let first = hits.first {
                switch first {
                case .body(let found): line = found
                case .attachment(let name): line = "Attachment \(name)"
                }
            }
            return ChatInboxRow(id: id, title: title, handle: peer.handle, relayID: peer.scope.relay,
                                relayName: snapshot.relayName(peer.scope.relay), accountTag: accountTag(peer),
                                messageCount: messages.count, last: last.sentAt, lastDirection: last.direction,
                                preview: line, hit: hits.first, matchCount: hits.count, topicCount: topicCount,
                                isJoined: isJoined, attachmentCount: messages.reduce(0) { $0 + $1.attachments.count },
                                hasGap: hasGap, hasMissingParent: hasMissingParent)
        }
        switch view {
        case .topics:
            content.rows = listed.compactMap { topic in
                row(id: topic.id, title: topic.threads[0].shownTitle, peer: topic.peer, messages: topic.messages,
                    topicCount: topic.threads.count, isJoined: topic.isJoined, hasGap: false,
                    hasMissingParent: topic.threads.contains { $0.missingParent != nil })
            }
            if let open = listed.first(where: { $0.id == selection }) {
                content.reading = reading(id: open.id, kind: open.isJoined ? .joined(open.threads.count) : .topic,
                                          title: open.threads[0].shownTitle, threads: open.threads,
                                          gaps: snapshot.gaps, snapshot: snapshot, query: query)
                content.joinCandidates = listed
                    .filter { $0.id != open.id && $0.peer == open.peer }
                    .map { ChatJoinCandidate(id: $0.id, title: $0.threads[0].shownTitle, messageCount: $0.messages.count, last: $0.last) }
            }
        case .conversations:
            let byPeer = Dictionary(grouping: chains, by: \.peer)
            let conversations: [ChatInboxRow] = byPeer.compactMap { peer, theirs in
                row(id: peer.id, title: peer.handle, peer: peer, messages: ordered(theirs.flatMap(\.messages)),
                    topicCount: theirs.count, isJoined: false, hasGap: snapshot.gaps.contains { $0.peer == peer },
                    hasMissingParent: theirs.contains { $0.missingParent != nil })
            }
            content.rows = conversations.sorted { ($1.last, $0.id) < ($0.last, $1.id) }
            if let open = byPeer.first(where: { $0.key.id == selection }) {
                content.reading = reading(id: open.key.id, kind: .conversation(topics: open.value.count), title: open.key.handle,
                                          threads: open.value, gaps: snapshot.gaps, snapshot: snapshot, query: query)
            }
        }
        content.selectedID = content.reading?.id
        content.openAttachment = openAttachment
        return content
    }

    /// The scopes that hold a message, by account then relay, in the order the source lists them.
    static func orderedScopes(_ snapshot: ChatInboxSnapshot) -> [ChatScope] {
        let used = Set(snapshot.messages.map(\.scope))
        return snapshot.accounts.flatMap { account in
            snapshot.relays.map { ChatScope(account: account.id, relay: $0.id) }.filter(used.contains)
        }
    }

    static func summary(topics: Int, people: Int, scopes: Int) -> String {
        guard topics > 0 else { return "What your agents send and receive over AC Chat shows here." }
        func count(_ number: Int, _ noun: String, _ plural: String) -> String { "\(number) \(number == 1 ? noun : plural)" }
        return "\(count(topics, "topic", "topics")) with \(count(people, "person", "people")), across "
            + "\(count(scopes, "account and relay", "account and relay pairs"))."
    }
}

// MARK: - Feature model

/// Owns the inbox's state. The page draws `content` and sends back `ChatInboxAction`s.
@Observable @MainActor
final class ChatInboxModel {
    /// Where the last-used view is kept.
    static let viewKey = "chat.inbox.view"
    /// Where the joins are kept: a list of groups of topic IDs, each led by the topic the others joined.
    static let joinsKey = "chat.inbox.joins"

    private(set) var snapshot = ChatInboxSnapshot()
    private(set) var phase = ChatInboxContent.Phase.loading
    private(set) var view: ChatInboxView
    private(set) var query = ""
    private(set) var scope: ChatScope?
    /// The open row of each view, so changing view and back returns to it.
    private(set) var selection: [ChatInboxView: String] = [:]
    /// Topics joined for reading, each group led by the topic the others joined. Kept in
    /// `defaults` across launches. A join changes nothing on a relay, and a kept join is checked
    /// again every time it is drawn: one that names a topic no longer listed, or a topic of
    /// another person, account or relay, is left out (`ChatInbox.topics`).
    private(set) var joins: [[String]] = []
    private(set) var openAttachment: String?

    /// How long the page waits between one read settling and the next starting.
    static let refreshInterval = Duration.seconds(3)

    @ObservationIgnored private let source: (any ChatInboxSource)?
    @ObservationIgnored private let defaults: UserDefaults
    /// The revision `snapshot` was read at. It changes only together with `snapshot`.
    @ObservationIgnored private var revision = ChatInboxRevision.unsettled
    /// Counts reads as they start. A read installs its result only while it is still the latest
    /// one started, so a reload and a refresh never leave the older answer showing.
    @ObservationIgnored private var reads = 0

    /// The view is the one last used, from `defaults`, and the joins are the ones kept there. With
    /// nothing kept, the first launch, the view is Topics and nothing is joined.
    /// Without a source the inbox is unavailable from the start: it lists nothing, and the view
    /// choice is still kept.
    init(source: (any ChatInboxSource)?, defaults: UserDefaults) {
        self.source = source
        self.defaults = defaults
        if source == nil { phase = .unavailable }
        view = defaults.string(forKey: Self.viewKey).flatMap(ChatInboxView.init(rawValue:)) ?? .topics
        joins = (defaults.array(forKey: Self.joinsKey) as? [[String]]) ?? []
    }

    var content: ChatInboxContent {
        let visible: ChatInboxSnapshot
        if case .failed = phase {
            visible = ChatInboxSnapshot(now: snapshot.now)
        } else {
            visible = snapshot
        }
        return ChatInbox.content(snapshot: visible, phase: phase, view: view, query: query, scope: scope,
                                 selection: selection[view], joins: joins, openAttachment: openAttachment)
    }

    /// Reads everything. The first read of a visit, and what Reload asks for.
    func load() async {
        guard let source else {
            phase = .unavailable
            return
        }
        reads += 1
        let mine = reads
        do {
            let read: ChatInboxRead
            if let live = source as? any ChatInboxLiveSource {
                guard case .changed(let all) = try await live.read(ifChangedFrom: nil) else {
                    throw ChatMailboxError(message: MultiplayerFailure.invalidResponse.message)
                }
                read = all
            } else {
                read = ChatInboxRead(snapshot: try await source.snapshot(), revision: .unsupported)
            }
            guard mine == reads, !Task.isCancelled else { return }
            install(read)
        } catch {
            guard mine == reads else { return }
            // A read stopped because the page went away is not a failure. The next visit reads again.
            if Task.isCancelled || error is CancellationError {
                phase = .loading
                return
            }
            fail(error)
        }
    }

    /// Reads a live source again every `interval` until the task is cancelled, which is when the
    /// page leaves. One read at a time: the wait starts only after the read before it has settled.
    /// It returns at once for a source that is read once (the fixture, or no source), and ends
    /// when the helper turns out to be one that can't say whether anything changed.
    func refreshWhileVisible(every interval: Duration = ChatInboxModel.refreshInterval) async {
        guard source is any ChatInboxLiveSource else { return }
        while !Task.isCancelled, revision != .unsupported {
            do { try await Task.sleep(for: interval) } catch { return }
            await refresh()
        }
    }

    /// One later read. It asks whether anything changed since the snapshot showing. "Unchanged"
    /// leaves everything as it is: no loading state, the same snapshot. A change replaces the
    /// snapshot. A failure is shown as a failed read is, and the read after it asks for everything.
    /// It stands aside while a load or reload is still reading.
    func refresh() async {
        guard let live = source as? any ChatInboxLiveSource, phase != .loading, revision != .unsupported else { return }
        reads += 1
        let mine = reads
        do {
            let change = try await live.read(ifChangedFrom: phase == .loaded ? revision.token : nil)
            guard mine == reads, !Task.isCancelled else { return }
            if case .changed(let read) = change { install(read) }
        } catch {
            // Stopped with its page, or overtaken by a reload: what shows stays as it is.
            guard mine == reads, !Task.isCancelled, !(error is CancellationError) else { return }
            fail(error)
        }
    }

    /// The view, the search and what is open stay. When an account that was showing is no longer
    /// handed over, what named it goes: the open rows and the scope are not carried to another account.
    private func install(_ read: ChatInboxRead) {
        let kept = Set(read.snapshot.accounts.map(\.id))
        let scopeMissing = scope.map { selected in
            !read.snapshot.messages.contains { $0.scope == selected }
        } ?? false
        if scopeMissing || !Set(snapshot.accounts.map(\.id)).isSubset(of: kept) {
            selection = [:]
            scope = nil
            openAttachment = nil
        }
        snapshot = read.snapshot
        revision = read.revision
        phase = .loaded
    }

    private func fail(_ error: any Error) {
        revision = .unsettled
        phase = .failed("Commander couldn’t read the messages on this Mac. \(error.localizedDescription)")
    }

    func apply(_ action: ChatInboxAction) {
        switch action {
        case .setView(let next):
            guard next != view else { return }
            view = next
            defaults.set(next.rawValue, forKey: Self.viewKey)
            openAttachment = nil
        case .search(let text):
            query = text
        case .setScope(let next):
            scope = next
        case .open(let id):
            guard content.rows.contains(where: { $0.id == id }) else { return }
            selection[view] = id
            openAttachment = nil
        case .close:
            selection[view] = nil
            openAttachment = nil
        case .move(let offset):
            let rows = content.rows
            guard !rows.isEmpty else { return }
            let current = rows.firstIndex { $0.id == selection[view] }
            let next = current.map { min(max($0 + offset, 0), rows.count - 1) } ?? (offset < 0 ? rows.count - 1 : 0)
            selection[view] = rows[next].id
            openAttachment = nil
        case .join(let added):
            guard view == .topics, let primary = selection[.topics],
                  let next = ChatInbox.joining(added, to: primary, joins: joins,
                                               threads: ChatInbox.threads(in: snapshot.messages)) else { return }
            joins = next
            defaults.set(joins, forKey: Self.joinsKey)
        case .separate:
            guard let primary = selection[.topics] else { return }
            joins.removeAll { $0.first == primary }
            defaults.set(joins, forKey: Self.joinsKey)
        case .toggleAttachment(let id):
            openAttachment = openAttachment == id ? nil : id
        case .reload:
            guard source != nil else { return }
            reads += 1
            phase = .loading
            Task { await load() }
        }
    }
}
