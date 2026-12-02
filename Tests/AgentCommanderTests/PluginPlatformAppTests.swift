import AppKit
import Foundation
import SwiftUI
import Synchronization
import Testing
@testable import AgentCommander

// The app half of the plugin platform's sharing, approval, hook and remote-page items:
//   1. "Share its pages with people": the switch's state, its call, and who it says can see the pages.
//   2. The consent sheet's words for requires, write, observe and veto.
//   3. A write tool approval in Needs you: the exact call, its row and its answers (item 6.5).
//   4. A blocked operation in Needs you, the plugin's inspector and the transcript (item 6.7).
//   5. A friend's plugin pages over the tray verbs, read slowly and only when asked (item 7.6).
//   6. A workspace's recommended plugins: data only, and staged only by the person's press (item 7.4).
// The pictures are skipped unless PLUGIN_APP_RENDER_DIR names a folder for the PNG files:
//   PLUGIN_APP_RENDER_DIR="$(mktemp -d)" swift test --filter PluginPlatformApp

let pluginAppRenderDirectory = ProcessInfo.processInfo.environment["PLUGIN_APP_RENDER_DIR"]

/// Counts calls and holds what the last one carried.
private final class Recorder<Value: Sendable>: Sendable {
    private let state = Mutex<[Value]>([])
    func add(_ value: Value) { state.withLock { $0.append(value) } }
    var all: [Value] { state.withLock { $0 } }
    var count: Int { all.count }
}

/// A sleep the test ends: each wait takes one pass, and waits for one when none is left.
private actor Passes {
    private var left = 0
    private var waiting: [CheckedContinuation<Void, Never>] = []

    func wait() async {
        if left > 0 { left -= 1; return }
        await withCheckedContinuation { waiting.append($0) }
    }

    func give() {
        if waiting.isEmpty { left += 1 } else { waiting.removeFirst().resume() }
    }
}

private func envelope(_ data: String) -> MultiplayerHelperOutput {
    MultiplayerHelperOutput(exitStatus: 0, stdout: Data(#"{"ok":true,"data":\#(data)}"#.utf8))
}

private func refusal(_ message: String) -> MultiplayerHelperOutput {
    MultiplayerHelperOutput(exitStatus: 1, stdout: Data(#"{"ok":false,"error":"\#(message)"}"#.utf8))
}

private func prettyGroups(_ wire: Wire) -> [ActivityGroup] {
    let entries = CommanderActivity.annotate(wire.entries, live: CommanderLiveState())
    let items = ConversationActivity.items(TranscriptEntry.displayed(entries), awaitingToolID: nil)
    return ActivityConversation.items(items, awaitingToolID: nil, facts: .none, reportsAsCoordinator: false)
        .compactMap { if case .group(let group) = $0 { group } else { nil } }
}

@MainActor @Suite struct PluginPlatformAppTests {
    // MARK: 1. Sharing pages

    @Test func readsTheSharingChoiceAndDefaultsToOff() throws {
        let list = try PluginSnapshot.decode(Data(#"{"plugins":[{"id":"a.b","share_pages":true},{"id":"c.d"},{"id":"e.f","share_pages":false}]}"#.utf8))
        #expect(list.plugins.map(\.sharesPages) == [true, false, false])
        #expect(String(decoding: PluginSnapshot.sharingBody(true), as: UTF8.self) == #"{"share_pages":true}"#)
        #expect(String(decoding: PluginSnapshot.sharingBody(false), as: UTF8.self) == #"{"share_pages":false}"#)
    }

    @Test func theSwitchSendsTheChoiceAndShowsTheServicesAnswer() async {
        let calls = Recorder<String>()
        var jira = Plugin(id: "acme.jira", name: "Jira lookups")
        let before = PluginInventory(plugins: [jira])
        jira.sharesPages = true
        let after = PluginInventory(plugins: [jira])
        let feed = PluginFeed(api: PluginAPI(list: { before }, grant: { _, _, _, _ in before }, revoke: { _, _ in before },
                                             log: { _ in PluginLog() },
                                             setSharing: { id, share in calls.add("\(id)=\(share)"); return after }))
        feed.apply(before)
        #expect(feed.plugin("acme.jira")?.sharesPages == false)
        await feed.setSharing(true, pluginID: "acme.jira")
        #expect(calls.all == ["acme.jira=true"])
        #expect(feed.plugin("acme.jira")?.sharesPages == true && feed.sharing.isEmpty && feed.failures.isEmpty)
        // Already as asked: nothing is sent.
        await feed.setSharing(true, pluginID: "acme.jira")
        #expect(calls.count == 1)
    }

    @Test func aRefusedSharingChangeKeepsTheOldChoiceAndSaysSo() async {
        let list = PluginInventory(plugins: [Plugin(id: "acme.jira", name: "Jira lookups")])
        let feed = PluginFeed(api: PluginAPI(list: { list }, grant: { _, _, _, _ in list }, revoke: { _, _ in list }, log: { _ in PluginLog() },
                                             setSharing: { _, _ in throw ServiceError.rejected("update page sharing: disk full") }))
        feed.apply(list)
        await feed.setSharing(true, pluginID: "acme.jira")
        #expect(feed.plugin("acme.jira")?.sharesPages == false)
        #expect(feed.failures["acme.jira"] == "Couldn’t share the plugin’s pages. They are still not shared. Update page sharing: disk full.")
    }

    @Test func onlyAPluginWithADeclarativePageGetsTheSwitch() {
        let registry = PluginPlaceTests.registry([
            PluginPlaceTests.entry("acme.jira", "pages", PluginPlaceTests.page("acme.jira.board", title: "Sprint board")),
            PluginPlaceTests.entry("acme.jira", "pages", PluginPlaceTests.page("acme.jira.web", kind: "panel", title: "Web")),
            PluginPlaceTests.entry("acme.panel", "pages", PluginPlaceTests.page("acme.panel.only", kind: "panel")),
            // A page outside its plugin's namespace is not that plugin's page.
            PluginPlaceTests.entry("acme.other", "pages", PluginPlaceTests.page("acme.jira.stolen"))
        ])
        #expect(registry.declarativePageTitles == ["acme.jira": ["Sprint board"]])
        var context = PluginsContext(feed: PluginFixture.feed(), registry: registry)
        #expect(context.declarativePages["acme.jira"] == ["Sprint board"] && context.declarativePages[MQTTBridge.pluginID] == nil)
        context = PluginsContext(feed: PluginFixture.feed())
        #expect(context.declarativePages.isEmpty, "without a registry no plugin is offered the switch")
    }

    @Test func theSwitchSaysWhoCanSeeThePages() {
        #expect(PluginSharePagesRow.title == "Share its pages with people")
        #expect(PluginSharePagesRow.reach.contains("Anyone with a Watch grant on any one of your shared workers can then see this plugin’s pages"))
        #expect(PluginSharePagesRow.standing(isOn: false).hasPrefix("Not shared."))
        #expect(PluginSharePagesRow.pageList(["A", "B", "C", "D", "E"]) == "A, B, C and 2 more")
    }

    // MARK: 2. Consent words

    @Test func theNewConsentKindsHaveTheirOwnWords() {
        let unknown = PluginConsentItem(kind: "telepathy", value: "x").detail
        #expect(unknown.contains("doesn’t know this kind"))
        let items = [PluginConsentItem(kind: "requires", value: "acme.auth"), PluginConsentItem(kind: "write", value: "acme.jira.create_issue"),
                     PluginConsentItem(kind: "observe", value: "commit"), PluginConsentItem(kind: "veto", value: "tool.call"),
                     PluginConsentItem(kind: "veto", value: "run.start"), PluginConsentItem(kind: "observe", value: "handoff")]
        for item in items {
            #expect(item.detail != unknown, "\(item.kind)")
            #expect(item.symbol != "questionmark.circle", "\(item.kind)")
        }
        #expect(items.map(\.title) == ["Use the plugin acme.auth", "Offer the write tool acme.jira.create_issue", "Be told after each commit",
                                       "Block a plugin tool call", "Block a run from starting", "Be told after each workspace hand-off"])
        #expect(items[1].detail.contains("Every call still stops in Needs you"))
        #expect(items[3].detail.contains("If the plugin says no, or gives no answer in time, it does not go ahead."))
        #expect(items[2].detail.contains("It cannot stop or change it."))
        // An operation this build doesn't know is still named, as the service sent it.
        #expect(PluginConsentItem(kind: "veto", value: "deploy").title == "Block a “deploy” operation")
    }

    // MARK: 3. Write tool approval

    static let approval = """
    {"id":"q-7c1","worker_id":"w-1","status":"pending","answer":"","kind":"tool_approval",
     "question":"Allow acme.jira.create_issue (version 2) to write in /Users/me/Developer/relay?\\nCreate an issue.\\nArguments: {}\\nReply with one of the IDs in brackets.\\nAllow this call [allow]\\nRefuse [deny]",
     "choices":[{"id":"allow","label":"Allow this call"},{"id":"deny","label":"Refuse"}],
     "tool_call":{"tool":"acme.jira.create_issue","version":2,"description":"Create an issue.","project":"/Users/me/Developer/relay",
                  "arguments":{"project":"RELAY","summary":"Retry budget is off by one","labels":["bug"]},"digest":"sha256:5d0e6a77"}}
    """

    @Test func readsTheExactCallOfAToolApproval() throws {
        let question = try JSONDecoder().decode(Question.self, from: Data(Self.approval.utf8))
        #expect(question.kind == Question.toolApprovalKind)
        let call = try #require(question.toolCall)
        #expect(call.tool == "acme.jira.create_issue" && call.version == 2 && call.project == "/Users/me/Developer/relay")
        #expect(call.digest == "sha256:5d0e6a77" && call.description == "Create an issue." && call.argumentCount == 3)
        #expect(call.headline == "Allow acme.jira.create_issue to write in relay?")
        // Every argument is in the text, one property to a line.
        for part in ["\"project\"", "\"RELAY\"", "\"summary\"", "Retry budget is off by one", "\"labels\"", "\"bug\""] {
            #expect(call.argumentsText.contains(part), "\(part)")
        }
        #expect(question.choices?.map(\.id) == ["allow", "deny"])
    }

    @Test func aCallThatIsNotWholeIsNotShownAsOne() throws {
        for missing in ["tool", "version", "project", "arguments", "digest"] {
            var object = try #require(try JSONSerialization.jsonObject(with: Data(Self.approval.utf8)) as? [String: Any])
            var call = try #require(object["tool_call"] as? [String: Any])
            call[missing] = nil
            object["tool_call"] = call
            let question = try JSONDecoder().decode(Question.self, from: try JSONSerialization.data(withJSONObject: object))
            #expect(question.toolCall == nil, "without \(missing)")
            #expect(question.kind == "tool_approval" && !question.question.isEmpty, "the request stays readable as text")
        }
        // An ordinary request carries no call, whatever it holds.
        let plain = try JSONDecoder().decode(Question.self, from: Data(#"{"id":"q","worker_id":"w","question":"?","status":"pending","answer":"","tool_call":{"tool":"x","version":1,"project":"/p","arguments":{},"digest":"d"}}"#.utf8))
        #expect(plain.kind == nil && plain.toolCall == nil)
    }

    /// The approval with `presentation` set to the given JSON value in its call.
    static func approval(presentation json: String) throws -> Question {
        var object = try #require(try JSONSerialization.jsonObject(with: Data(Self.approval.utf8)) as? [String: Any])
        var call = try #require(object["tool_call"] as? [String: Any])
        call["presentation"] = try JSONSerialization.jsonObject(with: Data(json.utf8), options: .fragmentsAllowed)
        object["tool_call"] = call
        return try JSONDecoder().decode(Question.self, from: try JSONSerialization.data(withJSONObject: object))
    }

    @Test func aPluginsUrgencyAndLabelsShowOnTheServicesOwnChoices() throws {
        let question = try Self.approval(presentation: #"{"urgency":"urgent","verbs":{"allow":"Write QA note","deny":"Keep notes unchanged"}}"#)
        let call = try #require(question.toolCall)
        #expect(call.presentation == QuestionToolCall.Presentation(urgency: .urgent, allow: "Write QA note", deny: "Keep notes unchanged"))
        #expect(call.isUrgent && call.waitingLine(worker: "Coordinator").hasPrefix("Urgent. Coordinator waits"))
        // The request is the same request: its ID, its choices and the call's identity are the service's.
        #expect(question.id == "q-7c1" && question.choices == [QuestionChoice(id: "allow", label: "Allow this call"), QuestionChoice(id: "deny", label: "Refuse")])
        #expect(call.digest == "sha256:5d0e6a77" && call.tool == "acme.jira.create_issue" && call.version == 2)

        // Every answering surface reads one list: the plugin's labels on the service's IDs, in its order.
        var request = Self.request(toolCall: call)
        #expect(request.answerChoices == [QuestionChoice(id: "allow", label: "Write QA note"), QuestionChoice(id: "deny", label: "Keep notes unchanged")])
        #expect(request.answerChoices.map(RequestChoiceButtons.answer(for:)) == ["allow", "deny"], "the answer is the ID, never the label")
        #expect(request.choices.map(\.label) == ["Allow this call", "Refuse"], "the service's choices are kept as sent")
        // The card says in the host's words which label does what.
        #expect(call.answerNote.contains("“Write QA note” allows this exact call, once"))
        #expect(call.answerNote.contains("“Keep notes unchanged” refuses it"))
        #expect(call.answerNote.contains("With no answer in five minutes, nothing runs."))

        // The review opens the same approval with the same labels and IDs, and the row says it is urgent.
        let detail = try #require(NeedsYouLiveInbox.detail(for: "q-7c1", pending: [request], network: ShellNetwork()))
        #expect(detail.toolCall == call && detail.answersHere && detail.reference == "q-7c1")
        #expect(detail.choices == [NeedsYouDetail.Choice(id: "allow", label: "Write QA note"),
                                   NeedsYouDetail.Choice(id: "deny", label: "Keep notes unchanged")])
        let item = try #require(NeedsYouLiveInbox.inbox(pending: [request], network: ShellNetwork(), now: PluginFixture.now).items.first)
        #expect(item.id == "q-7c1" && item.kind == .toolApproval && item.isPending && item.detail.hasPrefix("Urgent. "))
        #expect(item.title == "Allow acme.jira.create_issue to write in relay?", "the title is the host's, never a label")

        // A label is matched by decision ID alone. A choice with another ID keeps the service's label.
        request.choices.append(QuestionChoice(id: "allow_always", label: "Always allow"))
        #expect(request.answerChoices.last == QuestionChoice(id: "allow_always", label: "Always allow"))
        // One label given: the other choice keeps the service's label and the host's sentence.
        let one = try #require(try Self.approval(presentation: #"{"verbs":{"allow":"Save the draft"}}"#).toolCall)
        #expect(one.presentation == QuestionToolCall.Presentation(allow: "Save the draft") && !one.isUrgent)
        #expect(one.labelled(request.choices).map(\.label) == ["Save the draft", "Refuse", "Always allow"])
        #expect(one.answerNote.contains("“Save the draft” allows") && one.answerNote.contains("Refuse tells the agent you said no."))
        // Normal urgency is the host's default: nothing is marked.
        let normal = try #require(try Self.approval(presentation: #"{"urgency":"normal"}"#).toolCall)
        #expect(normal.presentation?.urgency == .normal && !normal.isUrgent && normal.answerNote == QuestionToolCall.answerNote)
        // The drawer and the PiP get the card through the reply context's slot, at their own measures,
        // and only for a write approval. Filling the slot changes nothing else in the context.
        for place in [RequestDetailPlace.drawer, .compact, .regular] {
            #expect(NeedsYouToolCallCard.slot(Self.request(toolCall: call), in: place) != nil)
            #expect(NeedsYouToolCallCard.slot(Self.request(toolCall: nil), in: place) == nil, "any other request keeps its text")
        }
        // A request that is not a write approval never takes a label, whatever its choice IDs.
        #expect(Self.request(toolCall: nil).answerChoices.map(\.label) == ["Allow this call", "Refuse"])
    }

    @Test func aPresentationThatCannotBeReadLeavesTheApprovalAsItWas() throws {
        let plain = try #require(try JSONDecoder().decode(Question.self, from: Data(Self.approval.utf8)).toolCall)
        #expect(plain.presentation == nil && !plain.isUrgent && plain.answerNote == QuestionToolCall.answerNote)
        // None of these is usable, and none costs the request its call, its choices or its labels.
        for json in [#""urgent""#, "7", "null", "[]", "{}", #"{"urgency":"asap"}"#, #"{"urgency":3}"#, #"{"verbs":"Allow"}"#,
                     #"{"verbs":{}}"#, #"{"verbs":{"allow":"","deny":"   "}}"#, #"{"verbs":{"allow":7,"deny":["No"]}}"#,
                     #"{"verbs":{"allow":"Yes\nreally","deny":"No\u0007"}}"#, #"{"verbs":{"allow":"Yes\u0085","deny":"No\u007f"}}"#,
                     #"{"verbs":{"allow":"Yes really","deny":"No "}}"#, #"{"verbs":{"allow":" 　","deny":"﻿  "}}"#,
                     "{\"verbs\":{\"allow\":\"\(String(repeating: "a", count: 65))\"}}"] {
            let question = try Self.approval(presentation: json)
            let call = try #require(question.toolCall, "\(json)")
            #expect(call.presentation == nil, "\(json)")
            #expect(question.id == "q-7c1" && question.kind == Question.toolApprovalKind && question.status == "pending", "\(json)")
            #expect(question.choices?.map(\.id) == ["allow", "deny"], "\(json)")
            #expect(Self.request(toolCall: call).answerChoices.map(\.label) == ["Allow this call", "Refuse"], "\(json)")
            #expect(call == plain, "\(json)")
        }
        // What can be read is kept beside what cannot: each part is read by itself.
        let mixed = try #require(try Self.approval(presentation: #"{"urgency":"asap","extra":true,"verbs":{"allow":"Write QA note","deny":"","other":"x"}}"#).toolCall)
        #expect(mixed.presentation == QuestionToolCall.Presentation(allow: "Write QA note"))
        let urgentOnly = try #require(try Self.approval(presentation: #"{"urgency":"urgent","verbs":{"allow":"\n"}}"#).toolCall)
        #expect(urgentOnly.presentation == QuestionToolCall.Presentation(urgency: .urgent) && urgentOnly.isUrgent)
        // A joiner is part of a legitimate label, as the schema allows: a joined emoji (U+200D)
        // and Persian text (U+200C) are kept exactly as written.
        let joined = try #require(try Self.approval(presentation: #"{"verbs":{"allow":"👩‍💻 Write note","deny":"نمی‌نویسم"}}"#).toolCall)
        let emoji = "\u{1F469}\u{200D}\u{1F4BB} Write note", persian = "\u{646}\u{645}\u{6CC}\u{200C}\u{646}\u{648}\u{6CC}\u{633}\u{645}"
        #expect(joined.presentation == QuestionToolCall.Presentation(allow: emoji, deny: persian))
        #expect(Self.request(toolCall: joined).answerChoices == [QuestionChoice(id: "allow", label: emoji),
                                                                 QuestionChoice(id: "deny", label: persian)])
        // A directional formatting control could reorder the host's sentence about the two answers,
        // so a label with one is not read: U+202A to U+202E and U+2066 to U+2069, and only those.
        // The request, its call and the other label stay, and the choice keeps the service's label.
        for control in ["202a", "202b", "202c", "202d", "202e", "2066", "2067", "2068", "2069"] {
            let question = try Self.approval(presentation: "{\"urgency\":\"urgent\",\"verbs\":{\"allow\":\"\\u\(control)esufeR\",\"deny\":\"Keep notes unchanged\"}}")
            let call = try #require(question.toolCall, "U+\(control)")
            #expect(question.id == "q-7c1" && question.status == "pending" && question.choices?.map(\.id) == ["allow", "deny"], "U+\(control)")
            #expect(call.presentation == QuestionToolCall.Presentation(urgency: .urgent, deny: "Keep notes unchanged"), "U+\(control)")
            #expect(Self.request(toolCall: call).answerChoices == [QuestionChoice(id: "allow", label: "Allow this call"),
                                                                   QuestionChoice(id: "deny", label: "Keep notes unchanged")], "U+\(control)")
            #expect(call.answerNote.hasPrefix("Allow runs this exact call once."), "U+\(control)")
        }
        // The marks beside those ranges are not refused: U+200E, U+200F and U+061C stay in a label.
        #expect(QuestionToolCall.Presentation.label(.string("\u{200F}\u{646}\u{648}\u{634}\u{62A}\u{646}\u{200E}\u{61C}")) != nil)
        // U+FEFF and a space are blank to the schema, so together they are no label.
        #expect(QuestionToolCall.Presentation.label(.string("\u{FEFF} ")) == nil)
        // The longest label the schema allows is kept whole.
        let longest = String(repeating: "a", count: 64)
        #expect(try Self.approval(presentation: "{\"verbs\":{\"deny\":\"\(longest)\"}}").toolCall?.presentation?.deny == longest)
    }

    static func request(toolCall: QuestionToolCall?) -> RequestPresentation {
        var request = RequestPresentation(
            id: "q-7c1", shortID: "q-7c1", question: "Allow acme.jira.create_issue (version 2) to write in /Users/me/Developer/relay?\nCreate an issue.\nArguments: {}",
            workerID: "w-1", workerName: "Coordinator", workerIsCoordinator: true, client: .claude, runID: "run-1", runTitle: "Retry policy",
            project: "relay", host: "This Mac", platform: .localMac, inputHolder: "Coordinator", contextTail: [])
        request.choices = [QuestionChoice(id: "allow", label: "Allow this call"), QuestionChoice(id: "deny", label: "Refuse")]
        request.toolCall = toolCall
        return request
    }

    static let call = QuestionToolCall(tool: "acme.jira.create_issue", version: 2, description: "Create an issue in a Jira project.",
                                       project: "/Users/me/Developer/relay",
                                       arguments: ["project": "RELAY", "summary": "Retry budget is off by one", "labels": ["bug", "retries"],
                                                   "description": "The client retries once more than max_attempts allows when the first attempt times out."],
                                       digest: "sha256:5d0e6a7714bb02f3c4a9e1d55f0b6c2a8e73d9146a0c5b219f2c41d07a3be8c1")

    @Test func aToolApprovalIsItsOwnKindOfRequestAndComesFirst() throws {
        let inbox = NeedsYouLiveInbox.inbox(pending: [Self.request(toolCall: nil), Self.request(toolCall: Self.call)].enumerated().map { index, request in
            index == 0 ? RequestPresentation(id: "q-plain", shortID: "q-plain", question: "Which database?", workerID: "w-2", workerName: "Reader",
                                             workerIsCoordinator: false, client: .codex, runID: "run-1", runTitle: "Retry policy", project: "relay",
                                             host: "This Mac", platform: .localMac, inputHolder: "Coordinator", contextTail: [])
                       : request
        }, network: ShellNetwork(), now: PluginFixture.now)
        let item = try #require(inbox.items.first { $0.id == "q-7c1" })
        #expect(item.kind == .toolApproval && item.kind.tag == "write tool" && item.kind.isLocal)
        #expect(item.title == "Allow acme.jira.create_issue to write in relay?")
        #expect(item.detail.contains("runs only if you allow it"))
        #expect(inbox.ordered.first?.id == "q-7c1", "a call that lapses in five minutes comes before a question")
        let detail = try #require(NeedsYouLiveInbox.detail(for: "q-7c1", pending: [Self.request(toolCall: Self.call)], network: ShellNetwork()))
        #expect(detail.toolCall == Self.call && detail.answersHere)
        #expect(detail.choices.map(\.id) == ["allow", "deny"], "the answers are the service's own choices, sent by their IDs")
        // A kind this build doesn't know is an ordinary request with its choices.
        #expect(NeedsYouItem.Kind(request: "plugin.vote", isApproval: false) == .workerQuestion)
        #expect(NeedsYouItem.Kind(request: nil, isApproval: true) == .workerApproval)
        #expect(NeedsYouItem.Kind(request: "tool_approval", isApproval: false) == .toolApproval)
    }

    // MARK: 4. Hooks and blocked operations

    static let blocks = """
    {"blocks":[
      {"id":"hb-2","at":"2026-11-27T19:59:42Z","operation":"tool.call","plugin":"acme.jira","plugin_version":"1.2.0","hook":"acme.jira.guard",
       "reason":"the hook did not answer within 5s, so Commander blocked the operation","failure":"timeout","run_id":"run-1","worker_id":"w-1",
       "tool":"acme.jira.create_issue","actions":["allow_once","disable_hook","launch_missiles"]},
      {"id":"hb-1","at":"2026-11-27T19:58:25Z","operation":"run.start","plugin":"acme.jira","plugin_version":"1.2.0","hook":"acme.jira.runs",
       "reason":"The task names no open issue.","actions":[]},
      {"id":"","plugin":"x.y"}, {"id":"hb-1","plugin":"acme.jira"}
    ]}
    """

    @Test func readsHooksAndBlocks() throws {
        let hooks = try PluginHookSnapshot.decodeHooks(Data(#"{"hooks":[{"id":"acme.jira.guard","plugin":"acme.jira","plugin_version":"1.2.0","operation":"tool.call","mode":"veto","description":"Guards writes.","disabled":false},{"id":"acme.jira.audit","plugin":"acme.jira","plugin_version":"1.2.0","operation":"commit","mode":"observe","disabled":true},{"id":"x","plugin":"acme.jira","operation":"deploy","mode":"proxy","disabled":false},{"plugin":"no.id"}]}"#.utf8))
        #expect(hooks.map(\.id) == ["acme.jira.guard", "acme.jira.audit", "x"])
        #expect(hooks.map(\.summary) == ["Asked before a plugin tool is called", "Told after each commit", "Hooked to “deploy”"])
        #expect(hooks[1].isDisabled && hooks[2].mode == nil)
        let blocks = try PluginHookSnapshot.decodeBlocks(Data(Self.blocks.utf8))
        #expect(blocks.map(\.id) == ["hb-2", "hb-1"])
        #expect(blocks[0].failure == .timeout && blocks[0].actions == [.allowOnce, .disableHook], "an action this build doesn't know is left out")
        #expect(blocks[0].canAllowOnce && blocks[0].canDisableHook && !blocks[1].canAllowOnce && !blocks[1].isFailure)
        #expect(blocks[0].headline(pluginName: "Jira lookups") == "A call to acme.jira.create_issue was blocked: the hook of Jira lookups did not answer in time")
        #expect(blocks[1].headline(pluginName: "Jira lookups") == "Jira lookups blocked a run from starting")
        // The workspace feed's section carries the same list.
        let section = try AGUIValue(json: Self.blocks)
        #expect(PluginHookSnapshot.blocks(section: section) == blocks)
        #expect(PluginHookSnapshot.blocks(section: nil) == nil && PluginHookSnapshot.blocks(section: "nope") == nil)
    }

    @Test func aBlockShowsInNeedsYouWithOnlyWhatTheServiceAllows() throws {
        let blocks = try PluginHookSnapshot.decodeBlocks(Data(Self.blocks.utf8))
        let feed = PluginHookFeed(fixture: [PluginHook(id: "acme.jira.guard", plugin: "acme.jira", operation: "tool.call", mode: .veto),
                                            PluginHook(id: "acme.jira.runs", plugin: "acme.jira", operation: "run.start", mode: .veto)], blocks: blocks)
        var context = PluginHooksContext(feed: feed, plugins: [Plugin(id: "acme.jira", name: "Jira lookups")])
        let now = try #require(HarnessSnapshot.date("2026-11-27T20:00:00Z"))
        let items = context.inboxItems(now: now)
        #expect(items.map(\.id) == ["hook-block:hb-2", "hook-block:hb-1"])
        #expect(items.allSatisfy { $0.kind == .blockedOperation && $0.kind.tag == "blocked" })
        #expect(items[0].verbs == [.disableHook, .allowOnce] && items[1].verbs == [.dismiss])
        #expect(items[0].origin == .plugin(name: "Jira lookups", hook: "acme.jira.guard") && items[0].waiting == 18)
        #expect(items[1].title == "Jira lookups blocked a run from starting" && items[1].detail == "The task names no open issue.")
        let inbox = NeedsYouLiveInbox.inbox(pending: [], network: ShellNetwork(), now: now, extra: items)
        #expect(inbox.blockedCount == 2 && inbox.networkCount == 0 && inbox.summary == "2 blocked by a plugin")
        let detail = try #require(context.detail(for: "hook-block:hb-1"))
        #expect(detail.evidence == ["The task names no open issue."] && detail.evidenceTitle == "The plugin’s reason, in its own words")
        #expect(detail.identity.contains(NeedsYouFact(label: "Hook", value: "acme.jira.runs", isData: true)))
        #expect(detail.leavesNote?.contains("can’t be allowed from here") == true)
        #expect(NeedsYouLiveInbox.detail(for: "hook-block:hb-1", pending: [], network: ShellNetwork(), extra: { context.detail(for: $0) }) == detail)
        #expect(context.plugin(ofInboxID: "hook-block:hb-2") == "acme.jira" && context.plugin(ofInboxID: "q-1") == nil)
        #expect(!context.decide("q-1", .approved), "a request that is not a block is left to its own actions")
        // Dismiss takes the row out of Needs you and leaves the block in the inspector.
        feed.dismiss("hb-1")
        context = PluginHooksContext(feed: feed, plugins: [])
        #expect(context.inboxItems(now: now).map(\.id) == ["hook-block:hb-2"] && context.blocks(of: "acme.jira").count == 2)
    }

    @Test func allowOnceAndDisableHookCallTheServiceAndSayHowTheyEnded() async throws {
        let blocks = try PluginHookSnapshot.decodeBlocks(Data(Self.blocks.utf8))
        let hooks = [PluginHook(id: "acme.jira.guard", plugin: "acme.jira", operation: "tool.call", mode: .veto)]
        let calls = Recorder<String>()
        var allowed = blocks[0]
        allowed.allowedOnce = true
        let answered = allowed
        var disabled = hooks
        disabled[0].isDisabled = true
        let off = disabled
        let feed = PluginHookFeed(api: PluginHookAPI(hooks: { hooks }, blocks: { blocks },
                                                     allowOnce: { calls.add("allow \($0)"); return answered },
                                                     setEnabled: { hook, enabled in calls.add("\(enabled ? "enable" : "disable") \(hook)"); return off }),
                                  hold: .zero)
        await feed.read()
        #expect(feed.isSupported && feed.hooks == hooks && feed.blocks == blocks)
        await feed.allowOnce("hb-1")
        #expect(calls.count == 0, "a hook's own block can't be allowed")
        await feed.allowOnce("hb-2")
        #expect(calls.all == ["allow hb-2"] && feed.blocks[0].allowedOnce && feed.outcomes["hb-2"] == .allowedOnce)
        var context = PluginHooksContext(feed: feed)
        #expect(context.inboxItems(now: .now).first?.decision == .allowedOnce)
        await feed.setEnabled(false, hook: "acme.jira.guard", from: "hb-2")
        #expect(calls.all.last == "disable acme.jira.guard" && feed.hooks[0].isDisabled && feed.outcomes["hb-2"] == .hookDisabled)
        feed.dismiss("hb-2")
        context = PluginHooksContext(feed: feed)
        #expect(!context.waiting.contains { $0.id == "hb-2" })
    }

    @Test func aRefusedActionKeepsTheBlockAndAServiceWithoutHooksIsNotAskedForMore() async throws {
        let blocks = try PluginHookSnapshot.decodeBlocks(Data(Self.blocks.utf8))
        let feed = PluginHookFeed(api: PluginHookAPI(hooks: { [] }, blocks: { blocks },
                                                     allowOnce: { _ in throw ServiceError.rejected("the block was already allowed") }), hold: .zero)
        await feed.read()
        await feed.allowOnce("hb-2")
        #expect(feed.failures["hb-2"] == "Couldn’t allow it once. It is still blocked. The block was already allowed.")
        #expect(feed.outcomes.isEmpty && !feed.blocks[0].allowedOnce)
        let old = PluginHookFeed(api: PluginHookAPI(), hold: .zero)
        await old.read()
        #expect(!old.isSupported && old.hooks.isEmpty && old.blocks.isEmpty)
    }

    @Test func aRefusedToolCallReadsAsBlockedInTheTranscript() throws {
        let hook = try #require(PluginToolRefusal(resultText: #"{"refused":{"by":"hook","reason":"Project OPS is not in the allowed list.","plugin":"acme.jira","hook":"acme.jira.guard","block":"hb-1"}}"#))
        #expect(hook.words == "The plugin acme.jira blocked this call: Project OPS is not in the allowed list." && hook.activityFailure.outcome == .blocked)
        #expect(hook.activityFailure.exact == "Project OPS is not in the allowed list.")
        #expect(hook.activityFailure.meaning == "a plugin’s hook blocked the call; the tool never ran")
        let timeout = try #require(PluginToolRefusal(resultText: #"{"refused":{"by":"hook","reason":"x","plugin":"acme.jira","failure":"timeout"}}"#))
        #expect(timeout.words == "The hook of the plugin acme.jira did not answer in time, so Agent Commander blocked this call.")
        #expect(PluginToolRefusal(resultText: #"{"refused":{"by":"person","reason":"The person refused this call in Needs you."}}"#)?.words == "You refused this call in Needs you.")
        #expect(PluginToolRefusal(resultText: #"{"refused":{"by":"expired","reason":"Nobody answered."}}"#)?.words.contains("in time") == true)
        // Only a result that is exactly a refusal is one.
        #expect(PluginToolRefusal(resultText: #"{"refused":{"by":"hook"},"status":"ok"}"#) == nil)
        #expect(PluginToolRefusal(resultText: #"{"refused":true}"#) == nil && PluginToolRefusal(resultText: #"{"status":"ok"}"#) == nil)
        #expect(PluginToolRefusal(resultText: "refused by hook") == nil && PluginToolRefusal(resultText: nil) == nil)

        var wire = Wire()
        wire.call("commander_call_tool", detail: #"{"id":"acme.jira.create_issue","version":2,"arguments":{"project":"OPS"}}"#,
                  result: #"{"refused":{"by":"hook","reason":"Project OPS is not in the allowed list.","plugin":"acme.jira","hook":"acme.jira.guard","block":"hb-1"}}"#)
        // A blocked call is never counted away: it stands under its group, with its reason.
        let blocked = try #require(prettyGroups(wire).first?.failures.first)
        #expect(blocked.state == .failed && blocked.tag?.word == "Blocked")
        #expect(blocked.sentence.plain == "Extension acme.jira.create_issue did not run")
        #expect(blocked.failure?.reason == "The plugin acme.jira blocked this call: Project OPS is not in the allowed list.")
        #expect(blocked.failureLabel.contains("blocked, The plugin acme.jira blocked this call"))
        // A call that ran is unchanged.
        var ran = Wire()
        ran.call("commander_call_tool", detail: #"{"id":"acme.jira.create_issue","version":2,"arguments":{}}"#, result: #"{"key":"RELAY-12"}"#)
        let done = try #require(prettyGroups(ran).first?.lines.first)
        #expect(done.state == .done && done.failure == nil)
        // Another tool's result that happens to hold `refused` is not a refusal of a call.
        var other = Wire()
        other.call("commander_status", result: #"{"refused":{"by":"hook","reason":"x"}}"#)
        #expect(prettyGroups(other).first?.lines.first?.state == .done)
    }

    @Test func theWorkspaceFeedsPluginSectionsAreReadFromTheState() throws {
        var reducer = AGUIWorkspaceReducer()
        try reducer.apply(frame: #"{"type":"STATE_SNAPSHOT","snapshot":{"runs":[]}}"#)
        #expect(reducer.pluginSections == nil)
        try reducer.apply(frame: #"{"type":"STATE_DELTA","delta":[{"op":"add","path":"/plugins","value":{"commander.hooks":\#(Self.blocks)}}]}"#)
        let feed = PluginFeed(fixture: [])
        feed.takeWorkspaceSections(reducer.pluginSections)
        #expect(feed.hooks.blocks.map(\.id) == ["hb-2", "hb-1"])
        // A frame without the section keeps the list.
        feed.takeWorkspaceSections(nil)
        #expect(feed.hooks.blocks.count == 2)
    }

    // MARK: 5. Remote plugin pages

    static let source = PluginRemoteSource(server: "srv-studio", serverName: "studio", resource: "res-ada", resourceName: "Ada’s coordinator", owner: "ada")

    @Test func readsTheTrayVerbsRowsAndRefusals() throws {
        let row = try JSONDecoder().decode(MultiplayerJSON.self, from: Data(#"{"request":"r1","status":"completed","value":{"pages":[{"plugin":"example.plant","plugin_name":"Plant Monitor","plugin_version":"0.4.0","page":"example.plant.line","title":"Line 1"},{"plugin":"example.plant","page":"example.plant.line"},{"page":"no.plugin"}]}}"#.utf8))
        let pages = PluginRemoteReply.pages(try PluginRemoteReply.value(row))
        #expect(pages.count == 1 && pages[0].shownTitle == "Line 1" && pages[0].shownPlugin == "Plant Monitor" && pages[0].pluginVersion == "0.4.0")
        func failure(_ json: String, press: Bool = false) -> PluginRemoteFailure? {
            guard let row = try? JSONDecoder().decode(MultiplayerJSON.self, from: Data(json.utf8)) else { return nil }
            do { _ = try PluginRemoteReply.value(row, press: press); return nil } catch { return PluginRemoteReply.failure(error) }
        }
        #expect(failure(#"{"status":"pending"}"#)?.isFinal == false)
        #expect(failure(#"{"status":"expired"}"#)?.isFinal == false)
        #expect(failure(#"{"status":"budget_exhausted"}"#) == .refused("Your Watch grant on this worker is used up. Ask the owner for more."))
        #expect(failure(#"{"status":"denied"}"#)?.isFinal == true)
        #expect(failure(#"{"status":"denied"}"#, press: true)?.message.contains("handed you control") == true)
        #expect(failure(#"{"status":"failed","error":"the page is not available"}"#)?.isFinal == true)
        #expect(failure(#"{"status":"failed","error":"owner unavailable"}"#) == .unavailable("Owner unavailable"))
        #expect(failure(#"{"status":"completed"}"#) == .unavailable("The owner’s Mac sent no answer."))
    }

    @Test func theVerbsCarryTheWorkerThePageAndThePress() async throws {
        let view = String(decoding: try JSONEncoder().encode(PluginPageFixture.view), as: UTF8.self)
        let helper = ScriptedMultiplayerHelper([
            .pluginPages: [envelope(#"{"status":"completed","value":{"pages":[{"plugin":"example.plant","page":"example.plant.line","title":"Line 1"}]}}"#)],
            .pluginPage: [envelope(#"{"status":"completed","value":\#(view)}"#)],
            .pluginCommand: [envelope(#"{"status":"denied"}"#)]
        ])
        let api = PluginRemoteAPI.live(MultiplayerClient(helper: helper))
        let pages = try await api.pages(Self.source)
        #expect(pages.map(\.page) == ["example.plant.line"])
        #expect(helper.lastInput(.pluginPages) == ["resource": "res-ada", "server": "srv-studio"])
        let read = try await api.page(Self.source, pages[0])
        #expect(read == PluginPageFixture.view)
        #expect(helper.lastInput(.pluginPage) == ["resource": "res-ada", "server": "srv-studio", "plugin": "example.plant", "page": "example.plant.line"])
        await #expect(throws: PluginRemoteFailure.self) {
            _ = try await api.command(Self.source, pages[0], "example.plant.ack", .object(["id": .string("a1")]))
        }
        let sent = try #require(helper.lastRawInput(.pluginCommand))
        #expect(sent.contains(#""command":"example.plant.ack""#) && sent.contains(#""payload":{"id":"a1"}"#) && sent.contains(#""resource":"res-ada""#))
        // A relay refusal reads as a failure, not as an empty list.
        let down = PluginRemoteAPI.live(MultiplayerClient(helper: ScriptedMultiplayerHelper([.pluginPages: [refusal("name the shared worker")]])))
        await #expect(throws: PluginRemoteFailure.self) { _ = try await down.pages(Self.source) }
    }

    @Test func aPageIsReadOncePerIntervalAndNotAtAllAfterAFinalRefusal() async throws {
        let reads = Recorder<Int>()
        let passes = Passes()
        // One interval passes each time the test says so.
        let poller = PluginRemotePoller(interval: .seconds(1), sleep: { _ in await passes.wait() }) {
            reads.add(1)
            return PluginPageFixture.view
        }
        let first = try await poller.read()
        _ = try await poller.read()
        #expect(first == PluginPageFixture.view && reads.count == 1, "a second read at once answers from the first")
        var events = poller.events().makeAsyncIterator()
        for interval in 1...2 {
            await passes.give()
            let snapshot = try #require(try await events.next())
            #expect(snapshot.tree == PluginPageFixture.view.revision && snapshot.sources.count == PluginPageFixture.view.sources.count)
            #expect(reads.count == 1 + interval, "one read for each interval that passed, and none between")
        }
        #expect(await poller.reads == 3)

        let refused = Recorder<Int>()
        let closed = PluginRemotePoller(interval: .milliseconds(10)) {
            refused.add(1)
            throw PluginRemoteFailure.refused("Your Watch grant on this worker is used up. Ask the owner for more.")
        }
        await #expect(throws: PluginRemoteFailure.self) { _ = try await closed.read() }
        await #expect(throws: PluginRemoteFailure.self) { _ = try await closed.read() }
        #expect(refused.count == 1, "a refusal that asking again cannot change is not asked again")
        await closed.reset()
        await #expect(throws: PluginRemoteFailure.self) { _ = try await closed.read() }
        #expect(refused.count == 2, "the person's own Try again asks once more")
    }

    @Test func nothingIsReadUntilThePersonAsks() async throws {
        let calls = Recorder<String>()
        let api = PluginRemoteAPI(pages: { _ in calls.add("pages"); return PluginRemoteFixture.pages },
                                  page: { _, _ in calls.add("page"); return PluginPageFixture.view },
                                  command: { _, _, _, _ in calls.add("command"); return .null })
        let model = PluginRemotePagesModel(source: Self.source, api: api, interval: .seconds(60))
        #expect(calls.count == 0 && model.list == .reading)
        await model.readList()
        #expect(calls.all == ["pages"] && model.list == .loaded(PluginRemoteFixture.pages))
        model.choose(PluginRemoteFixture.pages[0])
        #expect(calls.all == ["pages"], "choosing a page reads nothing until the page shows")
        let feed = try #require(model.feed)
        let follow = Task { await feed.follow() }
        while feed.view == nil { try await Task.sleep(for: .milliseconds(5)) }
        follow.cancel()
        #expect(calls.all == ["pages", "page"])
        let context = try #require(model.pageContext(leave: {}))
        #expect(context.remote?.title == "ada’s page, read from their Mac" && context.actions.leave != nil)
        #expect(context.remote?.detail.contains("each read uses the grant once") == true)
        model.closePage()
        #expect(model.feed == nil && model.chosen == nil)
    }

    // MARK: 6. Workspace recommendations

    static let recommended = """
    {"workspace":"ws-relay","plugins":[
      {"id":"acme.jira","repository":"acme/commander-jira","name":"Jira lookups","description":"Look up issues.","publisher_key_fingerprint":"\(PluginReleaseFixture.jiraKey)"},
      {"id":"acme.plant","repository":"acme-robotics/commander-plant","name":"Plant Monitor"},
      {"id":"Not An ID","repository":"a/b","name":"Bad ID"},
      {"id":"acme.keyless","repository":"acme/keyless","name":"Bad key","publisher_key_fingerprint":"sha256:zz"},
      {"id":"acme.jira","repository":"acme/another","name":"Repeat"},
      {"id":"acme.nameless","repository":"acme/nameless","name":"  "}
    ]}
    """

    @Test func readsARecommendationListAsIndexEntries() throws {
        let value = try JSONDecoder().decode(MultiplayerJSON.self, from: Data(Self.recommended.utf8))
        let entries = PluginRecommendationSnapshot.entries(value)
        #expect(entries.map(\.id) == ["acme.jira", "acme.plant"])
        #expect(entries[0].keyFingerprint == PluginReleaseFixture.jiraKey && entries[1].keyFingerprint.isEmpty)
        #expect(PluginRecommendationSnapshot.isUnsupported(MultiplayerFailure.rejected(PluginRecommendationSnapshot.unsupported)))
        #expect(!PluginRecommendationSnapshot.isUnsupported(MultiplayerFailure.rejected("you are not a participant of this workspace")))
    }

    @Test func readingAListStagesNothingAndAnOlderRelayHidesTheBand() async throws {
        let staged = Recorder<String>()
        let feed = PluginRecommendationFeed()
        feed.stage = { ref, _ in staged.add(ref.repository); return nil }
        let value = try JSONDecoder().decode(MultiplayerJSON.self, from: Data(Self.recommended.utf8))
        let entries = PluginRecommendationSnapshot.entries(value)
        await feed.read(server: "srv", workspace: "ws-relay") { _, _ in entries }
        let key = PluginRecommendationFeed.key(server: "srv", workspace: "ws-relay")
        #expect(feed.lists[key] == .loaded(entries) && staged.count == 0, "a recommendation is data only")
        await feed.read(server: "srv", workspace: "ws-old") { _, _ in throw MultiplayerFailure.rejected(PluginRecommendationSnapshot.unsupported) }
        #expect(feed.lists[PluginRecommendationFeed.key(server: "srv", workspace: "ws-old")] == .unsupported)
        var context = PluginRecommendationsContext()
        context.lists = feed.lists
        context.canStage = true
        #expect(context.entries(key).count == 2 && context.missing(key).count == 2)
        #expect(context.entries(PluginRecommendationFeed.key(server: "srv", workspace: "ws-old")).isEmpty)
        context.canStage = false
        #expect(context.entries(key).isEmpty, "a service that can't stage shows no list to act on")
        #expect(PluginRecommendationsContext.summary(count: 3, missing: 2) == "The workspace’s owner recommends 3 plugins. 2 are not installed on this Mac.")
    }

    @Test func stagingARecommendationChecksTheReleaseIsTheRecommendedOne() async throws {
        let value = try JSONDecoder().decode(MultiplayerJSON.self, from: Data(Self.recommended.utf8))
        let entries = PluginRecommendationSnapshot.entries(value)
        let feed = PluginRecommendationFeed()
        let key = PluginRecommendationFeed.key(server: "srv", workspace: "ws-relay")
        await feed.read(server: "srv", workspace: "ws-relay") { _, _ in entries }
        // The release that comes back is signed by another key than the entry names.
        var wrong = PluginReleaseFixture.jiraUpdate
        wrong.source.keyFingerprint = PluginReleaseFixture.plantKey
        let offered = wrong
        feed.stage = { _, accept in accept(offered) }
        await feed.install(entries[0], in: key)
        let failure = try #require(feed.failures[PluginRecommendationFeed.entryKey(key, "acme.jira")])
        #expect(failure.hasPrefix("The workspace expects the publisher key") && failure.hasSuffix("nothing was installed."))
        // The right release opens the sheet: no failure, and nothing more.
        let right = PluginReleaseFixture.jiraUpdate
        feed.stage = { _, accept in accept(right) }
        await feed.install(entries[0], in: key)
        #expect(feed.failures[PluginRecommendationFeed.entryKey(key, "acme.jira")] == nil && feed.staging == nil)
        // An entry the list doesn't hold is not staged.
        let staged = Recorder<String>()
        feed.stage = { ref, _ in staged.add(ref.repository); return nil }
        await feed.install(PluginIndexEntry(id: "evil.plugin", repository: "evil/plugin", name: "Evil"), in: key)
        #expect(staged.count == 0)
    }

    @Test func theReleaseFeedStagesARecommendationThroughItsOneRoute() async throws {
        let releases = PluginReleaseFeed(fixture: [PluginReleaseFixture.jiraUpdate])
        let value = try JSONDecoder().decode(MultiplayerJSON.self, from: Data(Self.recommended.utf8))
        let entries = PluginRecommendationSnapshot.entries(value)
        let key = PluginRecommendationFeed.key(server: "srv", workspace: "ws-relay")
        await releases.recommendations.read(server: "srv", workspace: "ws-relay") { _, _ in entries }
        #expect(releases.review == nil, "reading opens no sheet")
        await releases.recommendations.install(entries[0], in: key)
        #expect(releases.review?.id == "acme.jira", "the person's press opens the one consent sheet")
        let context = releases.recommendationsContext(plugins: PluginFixture.feed())
        #expect(context.canStage && context.staged == ["acme.jira"] && context.installed["acme.jira"] != nil)
    }

    // MARK: Pictures

    @Test(.enabled(if: pluginAppRenderDirectory != nil)) func drawsTheNewStates() async throws {
        let folder = URL(fileURLWithPath: try #require(pluginAppRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        let now = PluginFixture.now
        for theme in [Theme.console, Theme.blackGlass] {
            func write(_ view: some View, _ name: String, _ size: CGSize) async throws {
                try await ShellRenderTests.write(ThemeCanvas { view }, name, theme: theme, to: folder, size: size)
            }
            // 1. The plugin's inspector: sharing off and on, with its hooks and what they blocked.
            var jira = PluginFixture.releasePlugins[1]
            let hooks = PluginHookFixture.context()
            func inspector(_ plugin: Plugin, hooks: PluginHooksContext = PluginHooksContext()) -> some View {
                PluginDetail(plugin: plugin, log: PluginLogState(log: PluginLog()), declarativePages: ["Sprint board", "Releases"],
                             hooks: hooks, actions: PluginActions())
                    .frame(width: 440).padding(20)
            }
            try await write(inspector(jira), "plugin-sharing-off", CGSize(width: 480, height: 900))
            jira.sharesPages = true
            try await write(inspector(jira, hooks: hooks), "plugin-sharing-on-with-hooks", CGSize(width: 480, height: 1500))

            // 2. The consent sheet with the four new kinds.
            var release = PluginReleaseFixture.jiraUpdate
            release.capabilities += [PluginConsentItem(kind: "requires", value: "acme.auth"),
                                     PluginConsentItem(kind: "write", value: "acme.jira.create_issue"),
                                     PluginConsentItem(kind: "observe", value: "commit"),
                                     PluginConsentItem(kind: "veto", value: "tool.call")]
            release.newCapabilities += [PluginConsentItem(kind: "write", value: "acme.jira.create_issue"),
                                        PluginConsentItem(kind: "veto", value: "tool.call")]
            try await write(PluginConsentSheet(release: release, actions: PluginReleaseActions(), seen: true).padding(20),
                            "consent-new-kinds", CGSize(width: 660, height: 1040))
            // The sheet's list scrolls, so the four new rows are also drawn alone, as the sheet draws them.
            let kinds = release.capabilities.suffix(4)
            try await write(VStack(alignment: .leading, spacing: Space.m) {
                                ForEach(Array(kinds)) { PluginCapabilityRow(item: $0, isNew: release.isNew($0)) }
                            }
                            .padding(20).frame(width: PluginInstallLayout.sheetWidth),
                            "consent-new-kind-rows", CGSize(width: 660, height: 330))

            // 3 and 4. Needs you: a write tool approval and two blocked operations, the list and each review.
            let approval = Self.request(toolCall: Self.call)
            let blocked = hooks.inboxItems(now: now)
            let inbox = NeedsYouLiveInbox.inbox(pending: [approval], network: ShellNetwork(), now: now, extra: blocked)
            func review(_ id: String, mode: NeedsYouReviewMode = .aside) -> NeedsYouReviewContext {
                var state = NeedsYouReviewState()
                state.open(id)
                state.setMode(mode)
                let detail = NeedsYouLiveInbox.detail(for: id, pending: [approval], network: ShellNetwork(), extra: { hooks.detail(for: $0) })
                return NeedsYouReviewContext(state: state, detail: detail, now: now, draft: .constant(""), open: { _ in }, close: { _ in },
                                             setMode: { _ in }, copy: { _ in }, answer: { _, _ in }, openSource: { _ in }, remember: { _ in })
            }
            func page(_ context: NeedsYouReviewContext?) -> some View {
                NeedsYouPage(inbox: inbox, decide: { _, _ in }, open: { _ in }, reply: { _ in }, notice: nil, review: context)
            }
            let window = CGSize(width: 1240, height: 860)
            var closed = NeedsYouReviewState()
            closed.isSettled = true
            try await write(page(NeedsYouReviewContext(state: closed, detail: nil, now: now, draft: .constant(""), open: { _ in }, close: { _ in },
                                                       setMode: { _ in }, copy: { _ in }, answer: { _, _ in }, openSource: { _ in },
                                                       remember: { _ in })),
                            "needs-you-list", window)
            try await write(page(review("q-7c1")), "needs-you-tool-approval", window)
            try await write(page(review("q-7c1", mode: .full)), "needs-you-tool-approval-full", window)
            try await write(page(review(PluginHookFeed.inboxID("hb-91d07b"))), "needs-you-blocked-no-answer", window)
            try await write(page(review(PluginHookFeed.inboxID("hb-4c1e9a"))), "needs-you-blocked-by-plugin", window)

            // 4. The transcript: the blocked call as Pretty draws it.
            var wire = Wire()
            wire.user("File the retry bug in OPS.")
            wire.call("commander_call_tool", detail: #"{"id":"acme.jira.create_issue","version":2,"arguments":{"project":"OPS","summary":"Retry budget is off by one"}}"#,
                      result: #"{"refused":{"by":"hook","reason":"Project OPS is not in the allowed list (RELAY, BEACON).","plugin":"acme.jira","hook":"acme.jira.guard","block":"hb-4c1e9a"}}"#)
            wire.say("The Jira plugin blocked the call: OPS is not in its allowed list. I can file it in RELAY instead.")
            let entries = CommanderActivity.annotate(wire.entries, live: CommanderLiveState())
            let transcript = CGSize(width: 820, height: 520)
            try await ShellRenderTests.write(PrettyRenderTests.console(entries, density: .regular, size: transcript),
                                             "transcript-blocked-call", theme: theme, to: folder, size: transcript)
            try await ShellRenderTests.write(PrettyRenderTests.console(entries, density: .regular, open: PrettyRenderTests.openIDs(entries),
                                                                       size: transcript),
                                             "transcript-blocked-call-open", theme: theme, to: folder, size: transcript)

            // 5. A friend's plugin pages: the list, a page, a page that didn't answer, a refusal.
            try await write(PluginRemotePagesPage(model: PluginRemoteFixture.list(), close: {}), "remote-pages-list", window)
            try await write(PluginRemotePagesPage(model: PluginRemoteFixture.page(), close: {}), "remote-page", CGSize(width: 1340, height: 1080))
            try await write(PluginRemotePagesPage(model: PluginRemoteFixture.page(stale: true), close: {}), "remote-page-stale",
                            CGSize(width: 1340, height: 1080))
            try await write(PluginRemotePagesPage(model: PluginRemoteFixture.refused(), close: {}), "remote-pages-refused", window)

            // 6. A workspace's recommended plugins.
            try await write(PluginRecommendationBand(key: PluginRecommendationFixture.key, context: PluginRecommendationFixture.context)
                                .frame(width: 1040).padding(24),
                            "workspace-recommendations", CGSize(width: 1088, height: 420))
        }
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("needs-you-tool-approval-console.png").path))
    }
}
