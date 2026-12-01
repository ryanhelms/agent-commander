import SwiftUI

// ATOMIC LEVEL: Pages (design preview of the AC Chat inbox, issue #400).
// The inbox with sample messages only. Nothing here contacts the service, a relay or the network
// model, and nothing reads an account or a file on this Mac.
//
//   open "dist/Agent Commander.app" --args --design-preview chat-inbox              the sample inbox, one topic open
//   open "dist/Agent Commander.app" --args --design-preview chat-inbox-empty        signed in, no message yet
//   open "dist/Agent Commander.app" --args --design-preview chat-inbox-unavailable  no source, as the live window is today
//
// Each opens sidebar B on Inbox, the rail's envelope cell. Every shell preview lists the cell, as
// the live window does (InboxSystemPlugin.swift), and shows the sample inbox there.
//
//   AGENT_COMMANDER_PREVIEW_CHAT_RESET=1       forget the last-used view and the joins first, as on a first launch
//   AGENT_COMMANDER_PREVIEW_CHAT_SEARCH=<text> start with that search
//
// The last-used view and the joins are kept in the preview's own defaults domain
// (local.agentcommander.design-preview.chat-inbox), never in the app's.
//
//   ChatInboxFixture       the sample snapshot and the source that hands it over
//   ChatInboxPreviewHost   the page bound to the sample model

extension DesignPreviewScenario {
    /// The place an AC Chat scenario opens on.
    var chatPlace: String? {
        self == .chatInbox || self == .chatInboxEmpty || self == .chatInboxUnavailable ? ChatPlace.inbox : nil
    }
}

/// The sample inbox: two accounts on two relays, with the same handle meaning two people.
struct ChatInboxFixture: ChatInboxSource {
    var isEmpty = false

    func snapshot() async throws -> ChatInboxSnapshot { isEmpty ? Self.empty() : Self.sample() }

    static let work = "acct-work", personal = "acct-personal"
    static let studio = "srv-studio", lab = "srv-lab"
    static let workStudio = ChatScope(account: work, relay: studio)
    static let workLab = ChatScope(account: work, relay: lab)
    static let personalStudio = ChatScope(account: personal, relay: studio)

    /// The topic and the conversation the sample launch opens.
    static let leadTopic = "\(workStudio.id)/sam#m-2102"
    static let leadConversation = "\(workStudio.id)/sam"
    /// The two topics either side of the history gap, which join.
    static let beforeGap = "\(workStudio.id)/sam#m-1988"
    static let afterGap = "\(workStudio.id)/sam#m-2041"

    static let accounts = [
        ChatAccount(id: work, name: "Work", handle: "ryan"),
        ChatAccount(id: personal, name: "Personal", handle: "ryan-h")
    ]
    static let relays = [ChatRelay(id: studio, name: "studio-relay"), ChatRelay(id: lab, name: "lab-relay")]

    static func empty(now: Date = Date()) -> ChatInboxSnapshot {
        ChatInboxSnapshot(accounts: accounts, relays: relays, now: now)
    }

    static func sample(now: Date = Date()) -> ChatInboxSnapshot {
        let hour: TimeInterval = 3_600, day: TimeInterval = 86_400
        func ago(_ seconds: TimeInterval) -> Date { now.addingTimeInterval(-seconds) }
        func message(_ ref: String, _ scope: ChatScope, _ peer: String, _ direction: ChatMessage.Direction, _ sentAt: TimeInterval,
                     topic: String? = nil, parent: String? = nil, _ text: String, attachments: [ChatAttachment] = []) -> ChatMessage {
            ChatMessage(ref: ref, scope: scope, peer: peer, direction: direction, topic: topic, parent: parent,
                        sentAt: ago(sentAt), body: .text(text), attachments: attachments)
        }
        var messages = [
            // Work on studio-relay, sam. Before the gap.
            message("m-1988", workStudio, "sam", .sent, 10 * day + 2 * hour, topic: "Reconnect flake",
                    "The reconnect test fails about one run in six on the relay branch. My agent bisected it to the lease clock. Can yours confirm on studio?"),
            message("m-1991", workStudio, "sam", .received, 10 * day, parent: "m-1988",
                    "Confirmed here. It fails when the lease expires inside the reconnect window. Trace attached.",
                    attachments: [ChatAttachment(id: "a1", filename: "reconnect-trace.log", bytes: 18_400,
                                                 preview: "12:04:07.118 lease expires in 40 ms\n12:04:07.131 reconnect begins\n12:04:07.162 lease expired, renewal refused\n12:04:07.163 FAIL TestReconnectKeepsLease")]),
            // After the gap: a reply to m-2041, which was sent while this Mac was signed out.
            message("m-2044", workStudio, "sam", .received, 5 * day + 20 * hour, topic: "Reconnect flake, fixed?", parent: "m-2041",
                    "Following up on the patch from Tuesday: the flake is gone in 200 runs with the pinned lease clock. Do you want the change as a hand-off?"),
            message("m-2046", workStudio, "sam", .sent, 5 * day + 19 * hour, parent: "m-2044",
                    "Yes. Send it as a hand-off to relay-worker and I will run the integration tests before it lands."),
            // The lead topic: received and sent in one chain, an attachment, and a body kept in a file.
            message("m-2102", workStudio, "sam", .received, day + 3 * hour, topic: "Lease renewal backoff",
                    "The lease renews at half its TTL. Under load the renewals bunch up, so I want jittered backoff between 250 ms and 2 s. Does that match what your client expects?"),
            message("m-2103", workStudio, "sam", .sent, day + 2 * hour, parent: "m-2102",
                    "It does. Notes from my agent attached: it wants the ceiling at 2 s and no retry after the first body byte.",
                    attachments: [ChatAttachment(id: "a1", filename: "backoff-notes.md", bytes: 4_100,
                                                 preview: "# Backoff notes\n\n- floor 250 ms, ceiling 2 s, full jitter\n- no retry once a body byte was delivered\n- the retry budget is per request, not per connection")]),
            message("m-2107", workStudio, "sam", .received, 3 * hour, parent: "m-2103",
                    "Agreed on both. I also captured a full renewal trace so we can check the heartbeat spacing."),
            // Personal on studio-relay: another person who is also called sam.
            message("m-0412", personalStudio, "sam", .received, 2 * day, topic: "Saturday ride route",
                    "Route for Saturday attached. 62 km, one climb, coffee at the halfway point.",
                    attachments: [ChatAttachment(id: "a1", filename: "ride-route.gpx", bytes: 96_000)]),
            message("m-0413", personalStudio, "sam", .sent, day + 22 * hour, parent: "m-0412",
                    "Looks good. I will bring the spare tube this time."),
            message("m-0420", personalStudio, "priya", .received, 7 * hour,
                    "Are you still on for the review on Thursday? I can move it to the afternoon."),
            // Work on lab-relay.
            message("m-0877", workLab, "mei", .sent, 4 * day, topic: "Fixture names for the relay tests",
                    "Proposal: every fixture account starts with fixture- so nobody mistakes one for a person. Naming notes attached.",
                    attachments: [ChatAttachment(id: "a1", filename: "naming.md", bytes: 2_300,
                                                 preview: "fixture-ryan, fixture-sam, fixture-mei\nrelays: lab-relay, studio-relay\nnever a real handle in a screenshot")]),
            message("m-0879", workLab, "mei", .received, 3 * day + 22 * hour, parent: "m-0877",
                    "Fine by me. Can the fixture relay be called lab-relay everywhere? Two of my tests still say lab.example."),
            message("m-0880", workLab, "mei", .sent, 3 * day + 20 * hour, parent: "m-0879",
                    "Yes. My agent renamed them in the hand-off it just sent."),
            message("m-0884", workLab, "mei", .received, 6 * hour, parent: "m-0877",
                    "One more on your first note: keep fixture-ryan out of the people grid screenshots."),
            message("m-0901", workLab, "sam", .sent, 2 * day + 5 * hour, topic: "Avatar upload retry",
                    "Add a retry to the avatar upload when the relay answers 503. One retry, then give up and say so.")
        ]
        messages.append(ChatMessage(ref: "m-2109", scope: workStudio, peer: "sam", direction: .sent, parent: "m-2107",
                                    sentAt: ago(40 * 60),
                                    body: .file(name: "lease-trace-summary.txt", bytes: 48_200,
                                                preview: "Summary of the renewal trace, written by my agent.\n\nThe heartbeat lands every 500 ms with at most 40 ms of drift, so renewals no longer bunch up. Three renewals out of 1,200 waited the full 2 s ceiling. None was retried after a body byte."),
                                    attachments: [ChatAttachment(id: "a1", filename: "renewal-trace.json", bytes: 212_000)]))
        let gap = ChatHistoryGap(id: "gap-studio-sam", peer: ChatPeerKey(scope: workStudio, handle: "sam"),
                                 from: ago(9 * day), to: ago(6 * day),
                                 reason: "This Mac was signed out of studio-relay on these days, so it has no copy of what was sent.")
        return ChatInboxSnapshot(accounts: accounts, relays: relays, messages: messages, gaps: [gap], now: now)
    }

    // MARK: Preview state

    /// The preview's own defaults: the last-used view and the joins live here across preview launches, and the
    /// app's own defaults are never read or written. AGENT_COMMANDER_PREVIEW_CHAT_RESET=1 empties it.
    @MainActor static let defaults: UserDefaults = {
        let domain = "local.agentcommander.design-preview.chat-inbox"
        let defaults = UserDefaults(suiteName: domain)!
        if ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_CHAT_RESET"] == "1" {
            defaults.removePersistentDomain(forName: domain)
        }
        return defaults
    }()

    /// `isUnavailable` gives the model no source, as the live window does until one exists.
    @MainActor static func model(isEmpty: Bool = false, isUnavailable: Bool = false) -> ChatInboxModel {
        let model = ChatInboxModel(source: isUnavailable ? nil : ChatInboxFixture(isEmpty: isEmpty), defaults: defaults)
        if let search = ProcessInfo.processInfo.environment["AGENT_COMMANDER_PREVIEW_CHAT_SEARCH"], !search.isEmpty {
            model.apply(.search(search))
        }
        return model
    }
}

/// The page on the sample model. It reads the snapshot through the source once. The `chat-inbox`
/// launch then opens its lead row in whichever view was last used; reached from the rail in any
/// other preview, the inbox opens with nothing chosen, as the live page does.
struct ChatInboxPreviewHost: View {
    let crumbs: [String]
    let model: ChatInboxModel
    /// Open the lead row after the first read.
    var opensLead = false

    var body: some View {
        ChatInboxPage(content: model.content, crumbs: crumbs) { model.apply($0) }
            .task {
                guard model.phase == .loading else { return }
                await model.load()
                if opensLead {
                    model.apply(.open(model.view == .topics ? ChatInboxFixture.leadTopic : ChatInboxFixture.leadConversation))
                }
            }
    }
}
