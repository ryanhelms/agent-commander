import Foundation
import Testing
@testable import AgentCommander

/// A request that completes only when the test releases it, even after cancellation.
actor InspectorMutationGate {
    private var response: CheckedContinuation<Void, Error>?
    private var started: CheckedContinuation<Void, Never>?

    func hold() async throws {
        try await withCheckedThrowingContinuation { continuation in
            response = continuation
            started?.resume()
            started = nil
        }
    }

    func waitForStart() async {
        if response == nil { await withCheckedContinuation { started = $0 } }
    }

    func finish(_ result: Result<Void, Error> = .success(())) {
        response?.resume(with: result)
        response = nil
    }
}

// Structured requests from a worker's agent: the service's JSON, the typed form and its literal
// payload, the URL open rule, and the feature model's scope, replies and withdrawal, with a
// scripted service in place of the socket.

private let bound = NativeSession(harnessInstance: "h-1", sessionID: "s-1")
private let scope = ElicitationScope(workerID: "w-1", session: bound)

private func object(_ json: String) throws -> AGUIValue { try AGUIValue(json: json) }

private func form(_ id: String = "e-form", worker: String = "w-1", session: NativeSession = bound,
                  schema: String = #"{"type":"object","properties":{"name":{"type":"string"}}}"#) throws -> Elicitation {
    Elicitation(id: id, workerID: worker, session: session, mode: .form, message: "Who?",
                requestedSchema: try object(schema))
}

private func link(_ id: String = "e-url", url: String = "https://auth.example.com/login?x=1",
                  host: String = "auth.example.com") -> Elicitation {
    Elicitation(id: id, workerID: "w-1", session: bound, mode: .url, message: "Sign in",
                url: url, urlHost: host)
}

private struct Failure: LocalizedError {
    let errorDescription: String?
    init(_ text: String) { errorDescription = text }
}

/// A service that answers from scripts and records what it was asked.
private actor ScriptedService {
    struct Reply: Equatable {
        let workerID: String
        let id: String
        let body: String
    }

    private(set) var lists: [String] = []
    private(set) var replies: [Reply] = []
    private var answers: [Result<[Elicitation], Error>]
    private var replyResults: [Result<Void, Error>]

    init(lists: [Result<[Elicitation], Error>], replies: [Result<Void, Error>] = []) {
        answers = lists
        replyResults = replies
    }

    func list(_ workerID: String) throws -> [Elicitation] {
        lists.append(workerID)
        return try (answers.count > 1 ? answers.removeFirst() : answers[0]).get()
    }

    func reply(_ workerID: String, _ id: String, _ body: Data) throws {
        replies.append(Reply(workerID: workerID, id: id, body: String(decoding: body, as: UTF8.self)))
        try replyResults.removeFirst().get()
    }
}

@MainActor
private final class Opened {
    var urls: [URL] = []
}

@MainActor
private func model(_ service: ScriptedService, opened: Opened = Opened()) -> ElicitationModel {
    ElicitationModel(
        service: .init(list: { workerID in try await service.list(workerID) },
                       reply: { workerID, id, body in try await service.reply(workerID, id, body) }),
        pollInterval: .seconds(3600),
        openExternally: { opened.urls.append($0) })
}

@Suite struct ElicitationValueTests {
    @Test func readsFormAndURLRequests() throws {
        let json = #"{"elicitations":[{"id":"e-1","worker_id":"w-1","session":{"harness_instance":"h-1","session_id":"s-1"},"status":"pending","sessionId":"native-1","mode":"form","message":"Pick","toolCallId":"t-9","requestedSchema":{"type":"object"}},{"id":"e-2","worker_id":"w-1","session":{"harness_instance":"h-1","session_id":"s-1"},"status":"accept","mode":"url","message":"Sign in","elicitationId":"opaque","url":"https://xn--80ak6aa92e.com/a","url_host":"xn--80ak6aa92e.com","punycode":true},{"worker_id":"w-1"}]}"#
        let items = try Elicitation.list(json: Data(json.utf8))
        #expect(items.count == 2)
        #expect(items[0].session == bound && items[0].mode == .form && items[0].status == .pending)
        #expect(items[0].toolCallID == "t-9" && items[0].nativeSessionID == "native-1" && items[0].url == nil)
        #expect(items[1].status == .accepted && items[1].elicitationID == "opaque")
        #expect(items[1].link == ElicitationLink(text: "https://xn--80ak6aa92e.com/a", host: "xn--80ak6aa92e.com", punycode: true))
        #expect(try Elicitation.list(json: Data(#"{"elicitations":null}"#.utf8)).isEmpty)
        #expect(throws: ServiceError.self) { try Elicitation.list(json: Data(#"{"elicitations":{}}"#.utf8)) }
    }

    @Test func typesEachSupportedField() throws {
        let schema = ElicitationSchema(try object(#"{"type":"object","required":["level","email"],"properties":{"zeta":{"type":"boolean","default":true},"email":{"type":"string","format":"email","title":"Email"},"level":{"type":"integer","minimum":1,"maximum":5},"ratio":{"type":"number","default":0.50},"tier":{"type":"string","enum":["a","b"],"enumNames":["Alpha","Beta"]},"tone":{"oneOf":[{"const":"calm","title":"Calm"},{"const":"loud"}]}}}"#))
        #expect(schema.fields.map(\.name) == ["level", "email", "ratio", "tier", "tone", "zeta"])
        #expect(schema.fields[0].kind == .number(integer: true) && schema.fields[0].hint == "whole number · 1 to 5")
        #expect(schema.fields[1].kind == .text(format: "email") && schema.fields[1].title == "Email" && schema.fields[1].isRequired)
        #expect(schema.fields[2].defaultValue == .text("0.50"))
        #expect(schema.fields[3].kind == .choice([.init(value: "a", title: "Alpha"), .init(value: "b", title: "Beta")]))
        #expect(schema.fields[4].kind == .choice([.init(value: "calm", title: "Calm"), .init(value: "loud", title: "loud")]))
        #expect(schema.fields[5].defaultValue == .flag(true))
        #expect(schema.acceptUnavailableReason == nil)
    }

    @Test func explainsUnsupportedShapes() throws {
        let optional = ElicitationSchema(try object(#"{"type":"object","properties":{"tags":{"type":"array"},"ok":{"type":"boolean"}}}"#))
        #expect(optional.fields[1].unsupportedReason != nil)
        #expect(optional.acceptUnavailableReason == nil)
        let required = ElicitationSchema(try object(#"{"type":"object","required":["meta"],"properties":{"meta":{"type":"object"}}}"#))
        #expect(required.acceptUnavailableReason?.contains("required") == true)
        #expect(ElicitationSchema(try object(#"{"type":"array"}"#)).acceptUnavailableReason != nil)
        #expect(ElicitationSchema(nil).acceptUnavailableReason != nil)
        let numbers = ElicitationSchema(try object(#"{"properties":{"n":{"enum":[1,2]}}}"#))
        #expect(numbers.fields[0].unsupportedReason == "Only text choices can be answered here.")
    }

    @Test func sendsLiteralValuesAndLeavesOutEmptyOptionals() throws {
        let schema = ElicitationSchema(try object(#"{"type":"object","required":["note","count"],"properties":{"note":{"type":"string"},"count":{"type":"integer"},"ratio":{"type":"number"},"skip":{"type":"string"},"on":{"type":"boolean"},"tier":{"enum":["a","b"]}}}"#))
        let draft = ElicitationDraft(values: ["note": .text("  say \"$HOME\"\n`ok` ✓ "), "count": .text(" 42 "),
                                              "ratio": .text("1.50"), "on": .flag(false), "tier": .choice("b")])
        let content = try schema.content(from: draft).get()
        let body = String(decoding: ElicitationReply.body(action: .accept, content: content), as: UTF8.self)
        #expect(body == #"{"action":"accept","content":{"count":42,"note":"  say \"$HOME\"\n`ok` ✓ ","on":false,"ratio":1.50,"tier":"b"}}"#)
        // The text survives a JSON round trip exactly.
        let decoded = try JSONSerialization.jsonObject(with: Data(body.utf8)) as? [String: Any]
        #expect((decoded?["content"] as? [String: Any])?["note"] as? String == "  say \"$HOME\"\n`ok` ✓ ")
    }

    @Test func marksEachFieldThatIsNotReady() throws {
        let schema = ElicitationSchema(try object(#"{"type":"object","required":["note","count","on","tier"],"properties":{"note":{"type":"string"},"count":{"type":"integer"},"ratio":{"type":"number"},"on":{"type":"boolean"},"tier":{"enum":["a"]}}}"#))
        let draft = ElicitationDraft(values: ["count": .text("1.5"), "ratio": .text("1e"), "tier": .choice("z")])
        guard case .failure(let error) = schema.content(from: draft) else { Issue.record("expected problems"); return }
        #expect(Set(error.problems.keys) == ["note", "count", "ratio", "on", "tier"])
        #expect(error.problems["count"] == "Enter a whole number, such as 42.")
    }

    @Test func typesListsOfTextChoices() throws {
        let schema = ElicitationSchema(try object(#"{"type":"object","properties":{"plain":{"type":"array","items":{"type":"string","enum":["a","b","c"]},"minItems":1,"maxItems":2,"default":["c","a"]},"titled":{"type":"array","items":{"anyOf":[{"const":"x","title":"Ex"},{"const":"y","title":"Why"}]},"default":[]},"bare":{"type":"array","items":{"enum":["p","q"]},"default":["p","p"]}}}"#))
        #expect(schema.fields.map(\.name) == ["bare", "plain", "titled"])
        #expect(schema.fields[0].kind == .multiChoice([.init(value: "p", title: "p"), .init(value: "q", title: "q")],
                                                      minItems: nil, maxItems: nil))
        // A repeated default could not be sent, so it is not offered.
        #expect(schema.fields[0].defaultValue == nil && schema.fields[0].hint == "choose any")
        #expect(schema.fields[1].kind == .multiChoice([.init(value: "a", title: "a"), .init(value: "b", title: "b"),
                                                       .init(value: "c", title: "c")], minItems: 1, maxItems: 2))
        #expect(schema.fields[1].defaultValue == .list(["c", "a"]) && schema.fields[1].hint == "choose 1–2")
        #expect(schema.fields[2].kind == .multiChoice([.init(value: "x", title: "Ex"), .init(value: "y", title: "Why")],
                                                      minItems: nil, maxItems: nil))
        #expect(schema.fields[2].defaultValue == .list([]))
        #expect(ElicitationDraft(defaultsOf: schema).values == ["plain": .list(["c", "a"]), "titled": .list([])])
        #expect(schema.acceptUnavailableReason == nil)
        let bounds = ElicitationSchema(try object(#"{"properties":{"least":{"type":"array","items":{"enum":["a","b"]},"minItems":1},"most":{"type":"array","items":{"enum":["a","b"]},"maxItems":1},"exact":{"type":"array","items":{"enum":["a","b"]},"minItems":2,"maxItems":2}}}"#))
        #expect(bounds.fields.map(\.hint) == ["choose 2", "choose at least 1", "choose up to 1"])
    }

    @Test func explainsListsItCannotAnswer() throws {
        func reason(_ spec: String) throws -> String? {
            try ElicitationSchema(object(#"{"properties":{"f":"# + spec + "}}")).fields[0].unsupportedReason
        }
        let textOnly = "Only a list of text choices can be answered here."
        #expect(try reason(#"{"type":"array"}"#) == "A list of several choices cannot be answered here.")
        #expect(try reason(#"{"type":"array","items":{"type":"string"}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"type":"object","properties":{}}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"type":"array","items":{"enum":["a"]}}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"type":"integer","enum":["a"]}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"enum":[1,2]}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"type":"string","anyOf":[{"const":"a","title":"A"}]}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"anyOf":[{"const":"a","title":"A"},{"type":"string"}]}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"enum":["a"],"anyOf":[{"const":"a"}]}}"#) == textOnly)
        #expect(try reason(#"{"type":"array","items":{"enum":[]}}"#) == "This list offers no options.")
        #expect(try reason(#"{"type":"array","items":{"enum":["a","a"]}}"#) == "This list repeats an option.")
        #expect(try reason(#"{"type":"array","items":{"enum":["a"]},"minItems":2}"#) == "This list asks for more choices than it offers.")
        for bounds in [#""minItems":2,"maxItems":1"#, #""minItems":1.5"#, #""maxItems":-1"#, #""maxItems":"2""#] {
            #expect(try reason(#"{"type":"array","items":{"enum":["a","b"]},"# + bounds + "}") == "This list's size limits cannot be read.")
        }
        let required = ElicitationSchema(try object(#"{"required":["f"],"properties":{"f":{"type":"array","items":{"type":"object"}}}}"#))
        #expect(required.acceptUnavailableReason?.contains("required") == true)
    }

    @Test func sendsListsLiterallyAndChecksSelections() throws {
        let schema = ElicitationSchema(try object(#"{"type":"object","required":["must"],"properties":{"must":{"type":"array","items":{"enum":["a","b"]}},"pick":{"type":"array","items":{"anyOf":[{"const":" Ünï \"q\"","title":"Q"},{"const":"z","title":"Z"}]},"maxItems":2},"skip":{"type":"array","items":{"enum":["a"]},"minItems":1}}}"#))
        // A required list with nothing chosen sends the empty list; an optional one is left out.
        let empty = try schema.content(from: ElicitationDraft()).get()
        #expect(String(decoding: ElicitationReply.body(action: .accept, content: empty), as: UTF8.self)
                == #"{"action":"accept","content":{"must":[]}}"#)
        let chosen = try schema.content(from: ElicitationDraft(values: ["must": .list(["b", "a"]),
                                                                        "pick": .list(["z", " Ünï \"q\""])])).get()
        #expect(chosen == .object(["must": .array([.string("b"), .string("a")]),
                                   "pick": .array([.string("z"), .string(" Ünï \"q\"")])]))
        func problems(_ values: [String: ElicitationValue]) -> [String: String] {
            guard case .failure(let error) = schema.content(from: ElicitationDraft(values: values)) else { return [:] }
            return error.problems
        }
        #expect(problems(["must": .list(["c"])]) == ["must": "Choose only the listed options."])
        #expect(problems(["must": .list(["a", "a"])]) == ["must": "Choose each option once."])
        #expect(problems(["pick": .list(["z", " Ünï \"q\"", "z"])]) == ["pick": "Choose each option once."])
        #expect(problems(["skip": .list([])]) == ["skip": "Choose at least 1."])
        #expect(problems(["must": .text("a")]) == ["must": "Choose from the list."])
        #expect(ElicitationSchema.listProblem(["a", "b", "c"], options: [.init(value: "a", title: "a"),
                                                                         .init(value: "b", title: "b"),
                                                                         .init(value: "c", title: "c")],
                                              minItems: nil, maxItems: 2) == "Choose at most 2.")
    }

    @Test func declineCancelAndURLAcceptCarryNoContent() {
        #expect(String(decoding: ElicitationReply.body(action: .decline, content: nil), as: UTF8.self) == #"{"action":"decline"}"#)
        #expect(String(decoding: ElicitationReply.body(action: .cancel, content: nil), as: UTF8.self) == #"{"action":"cancel"}"#)
        #expect(ServiceClient.elicitationReplyPath("w 1", id: "e/2") == "/v1/workers/w%201/elicitations/e%2F2/reply")
        #expect(ServiceClient.elicitationsPath("w-1") == "/v1/workers/w-1/elicitations")
    }

    @Test func opensOnlyTheCheckedWebHost() {
        let good = ElicitationLink(text: "https://Auth.Example.com:8443/p?q#f", host: "auth.example.com", punycode: false)
        #expect(good.openUnavailableReason == nil && good.openableURL != nil)
        #expect(good.hostRange.map { String(good.text[$0]) } == "Auth.Example.com")
        // The service's host is after the user information, so that is the one marked and checked.
        let disguised = ElicitationLink(text: "https://auth.example.com@evil.test/x", host: "evil.test", punycode: false)
        #expect(disguised.hostRange.map { String(disguised.text[$0]) } == "evil.test")
        #expect(ElicitationLink(text: "https://evil.test/", host: "auth.example.com", punycode: false).openableURL == nil)
        #expect(ElicitationLink(text: "file:///etc/passwd", host: "", punycode: false).openableURL == nil)
        #expect(ElicitationLink(text: "javascript:alert(1)", host: "x", punycode: false).openableURL == nil)
        #expect(ElicitationLink(text: "https://xn--pple-43d.com", host: "xn--pple-43d.com", punycode: false).isPunycode)
    }
}

@MainActor
@Suite struct ElicitationAccessoryTests {
    @Test func theWindowOffersInputRequestsOnlyForBoundDelegatedWorkers() throws {
        let model = CommanderWindowServices()
        let live = CockpitPresentationState()
        let preview = CockpitPresentationState()
        let boundWorker = worker("w-bound", session: bound)
        let unboundWorker = worker("w-unbound", session: nil)
        let coordinator = worker("w-lead", session: bound, isCoordinator: true)
        let copy: (String) -> Void = { _ in }

        live.bindWorkerActionAccessory(using: model.workspaceIntents)

        let accessory = try #require(live.workerActionAccessory(for: boundWorker, copy: copy))
        #expect(accessory.title == "Input requests…")
        #expect(accessory.accessibilityLabel == "Structured input requests from the agent of w-bound")
        #expect(live.workerActionAccessory(for: unboundWorker, copy: copy) == nil)
        #expect(live.workerActionAccessory(for: coordinator, copy: copy) == nil)
        #expect(preview.workerActionAccessory(for: boundWorker, copy: copy) == nil)
        #expect(model.needsYou.elicitations.inspection == nil)
    }

    @Test func revealingTheInlineRequestsTracksTheExactFocusedWorker() throws {
        let model = CommanderWindowServices()
        let live = CockpitPresentationState()
        let boundWorker = worker("w-bound", session: bound)
        var revealed: [String] = []
        live.bindWorkerActionAccessory(using: model.workspaceIntents)
        let accessory = try #require(live.workerActionAccessory(
            for: boundWorker, copy: { _ in }, reveal: { revealed.append(boundWorker.id) }))

        #expect(accessory.inlineContent(21) == nil)
        accessory.open()
        #expect(revealed == [boundWorker.id])
        #expect(accessory.inlineContent(21) != nil)
        live.dismissWorkerActionAccessory(unlessFocused: boundWorker.id)
        #expect(accessory.inlineContent(21) != nil)
        live.dismissWorkerActionAccessory(unlessFocused: "w-other")
        #expect(accessory.inlineContent(21) == nil)
        #expect(model.needsYou.elicitations.inspection == nil)
    }

    private func worker(_ id: String, session: NativeSession?, isCoordinator: Bool = false) -> WorkerPresentation {
        WorkerPresentation(id: id, shortID: id, name: id, client: .codex, host: "localhost", platform: .localMac,
                           location: "main", locationIsBranch: true, task: "work", output: "", error: nil,
                           state: .working, isCoordinator: isCoordinator, lineage: [id], control: .observing(holder: "lead"),
                           request: nil, startedAt: nil, session: session)
    }
}

@MainActor
@Suite struct ElicitationModelTests {
    @MainActor @Test func overlappingRepliesFromThePreviousHostLeaveTheReopenedInspectorAlone() async throws {
        let first = InspectorMutationGate()
        let second = InspectorMutationGate()
        let items = try [form("first"), form("second")]
        let model = ElicitationModel(service: .init(list: { _ in items }, reply: { _, id, _ in
            try await (id == "first" ? first : second).hold()
        }), pollInterval: .seconds(3600), openExternally: { _ in })
        defer { model.inspect(nil, scope: nil) }

        try await confirmation(expectedCount: 0) { archive in
            model.formReplied = { _, _ in archive() }
            model.inspect(scope.workerID, scope: scope)
            await model.loadTask?.value

            model.reply(scope.workerID, elicitationID: "first", action: .decline)
            let earlier = try #require(model.replyTask)
            await first.waitForStart()
            model.reply(scope.workerID, elicitationID: "second", action: .decline)
            let later = try #require(model.replyTask)
            await second.waitForStart()

            model.serviceChanged()
            model.inspect(scope.workerID, scope: scope)
            await model.loadTask?.value
            let reopened = model.inspection
            #expect(reopened?.items == items)

            await first.finish()
            await earlier.value
            #expect(model.inspection == reopened)
            #expect(model.loadTask == nil)

            await second.finish(.failure(Failure("Old host failed")))
            await later.value
            #expect(model.inspection == reopened)
            #expect(model.loadTask == nil)
        }
    }

    @MainActor @Test(arguments: [false, true])
    func sameHostReplyRefreshesArchiveAfterInspectorCloses(reopen: Bool) async throws {
        let gate = InspectorMutationGate()
        let item = try form()
        let model = ElicitationModel(service: .init(list: { _ in [item] }, reply: { _, _, _ in
            try await gate.hold()
        }), pollInterval: .seconds(3600), openExternally: { _ in })
        defer { model.inspect(nil, scope: nil) }

        try await confirmation { archive in
            model.formReplied = { worker, id in
                #expect(worker == scope.workerID && id == item.id)
                archive()
            }
            model.inspect(scope.workerID, scope: scope)
            await model.loadTask?.value
            model.reply(scope.workerID, elicitationID: item.id, action: .decline)
            let reply = try #require(model.replyTask)
            await gate.waitForStart()
            model.inspect(nil, scope: nil)
            if reopen {
                model.inspect(scope.workerID, scope: scope)
                await model.loadTask?.value
            }
            let inspection = model.inspection
            await gate.finish()
            await reply.value
            #expect(model.inspection == inspection)
            #expect(model.loadTask == nil)
        }
    }

    @Test func showsOnlyThisWorkersOwnSession() async throws {
        let other = NativeSession(harnessInstance: "h-1", sessionID: "s-old")
        let service = ScriptedService(lists: [.success([try form("e-1"), try form("e-2", session: other),
                                                        try form("e-3", worker: "w-2")])])
        let model = model(service)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        #expect(model.inspection?.items.map(\.id) == ["e-1"])
        #expect(model.inspection?.outOfScope == 2)
        #expect(await service.lists == ["w-1"])
        // Without a confirmed session nothing is read.
        model.inspect("w-9", scope: nil)
        #expect(model.inspection?.phase != .loading && model.inspection?.scope == nil)
        #expect(await service.lists == ["w-1"])
    }

    @Test func repliesOnlyForTheOpenWorkerAndSendsTheDraft() async throws {
        let service = ScriptedService(lists: [.success([try form("e-1")]), .success([])], replies: [.success(())])
        let model = model(service)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        model.reply("w-2", elicitationID: "e-1", action: .decline)
        model.reply("w-1", elicitationID: "e-9", action: .decline)
        #expect(model.inspection?.replying.isEmpty == true)
        model.edit("e-1", field: "name", value: .text(" Ada "))
        model.reply("w-1", elicitationID: "e-1", action: .accept)
        #expect(model.inspection?.replying["e-1"] == .accept)
        await model.replyTask?.value
        await model.loadTask?.value
        #expect(await service.replies == [.init(workerID: "w-1", id: "e-1",
                                                body: #"{"action":"accept","content":{"name":" Ada "}}"#)])
        #expect(model.inspection?.items.isEmpty == true)
        #expect(model.inspection?.notes.last?.text == "Accepted request e-1.")
    }

    @Test func aConflictReadsAsWithdrawn() async throws {
        let service = ScriptedService(lists: [.success([link()])],
                                      replies: [.failure(ServiceStatusError(status: 409, message: "gone"))])
        let model = model(service)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        model.reply("w-1", elicitationID: "e-url", action: .accept)
        await model.replyTask?.value
        await model.loadTask?.value
        // The stale read that still lists it as pending does not bring it back.
        #expect(model.inspection?.items.isEmpty == true)
        #expect(model.inspection?.notes.last?.text.contains("withdrawn") == true)
        #expect(await service.replies.first?.body == #"{"action":"accept"}"#)
    }

    @Test func otherFailuresKeepTheRequestAndDraft() async throws {
        let service = ScriptedService(lists: [.success([try form("e-1")])], replies: [.failure(Failure("busy"))])
        let model = model(service)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        model.edit("e-1", field: "name", value: .text("x"))
        model.reply("w-1", elicitationID: "e-1", action: .accept)
        await model.replyTask?.value
        #expect(model.inspection?.failures["e-1"] == "busy")
        #expect(model.inspection?.draft(for: "e-1").values["name"] == .text("x"))
    }

    @Test func opensOnlyAnInScopeAddressTheOwnerChose() async throws {
        let opened = Opened()
        let service = ScriptedService(lists: [.success([link(), link("e-bad", url: "https://evil.test/", host: "auth.example.com")])])
        let model = model(service, opened: opened)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        #expect(opened.urls.isEmpty)
        #expect(!model.open("w-2", elicitationID: "e-url"))
        #expect(!model.open("w-1", elicitationID: "e-bad"))
        #expect(model.open("w-1", elicitationID: "e-url"))
        #expect(opened.urls == [URL(string: "https://auth.example.com/login?x=1")!])
    }
}
