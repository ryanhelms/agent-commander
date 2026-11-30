import Foundation
import Testing
@testable import AgentCommander

// ACP permission option kinds on a request's choices (Pretty spec, section H): decoding, the
// form's order and primary choice, the always line, and the legacy fallback. No view is drawn,
// no window opens and nothing calls the service.

private func question(_ choices: String) -> String {
    #"{"id":"q-9","worker_id":"w-1","question":"Run go test?","status":"pending","answer":"","choices":\#(choices)}"#
}

private func request(question text: String = "Run go test?", choices: [QuestionChoice]) -> RequestPresentation {
    RequestPresentation(
        id: "q-9", shortID: "q-9", question: text, workerID: "w-1", workerName: "Lease tests",
        workerIsCoordinator: false, client: .claude, runID: "r-1", runTitle: "Lease", project: "Relay",
        host: "local", platform: HostPlatform(serviceHost: "local"), inputHolder: "Lease",
        contextTail: [], choices: choices)
}

/// The four kinds as a provider might send them: not in the form's order.
private let shuffled = [
    QuestionChoice(id: "opt-deny-all", label: "Always deny", kind: .rejectAlways),
    QuestionChoice(id: "opt-always", label: "Always allow go test", kind: .allowAlways),
    QuestionChoice(id: "opt-deny", label: "Deny", kind: .rejectOnce),
    QuestionChoice(id: "opt-once", label: "Allow once", kind: .allowOnce),
]

@Test func aChoiceDecodesEachKnownKindByItsExactWireValue() throws {
    let json = question(#"[{"id":"a","label":"A","kind":"allow_once"},{"id":"b","label":"B","kind":"allow_always"},"#
                        + #"{"id":"c","label":"C","kind":"reject_once"},{"id":"d","label":"D","kind":"reject_always"}]"#)
    let decoded = try JSONDecoder().decode(Question.self, from: Data(json.utf8))
    #expect(decoded.choices?.map(\.kind) == [.allowOnce, .allowAlways, .rejectOnce, .rejectAlways])
    #expect(try Question(projection: AGUIValue(json: json)) == decoded)
}

@Test func aMissingUnknownOrUnreadableKindKeepsTheChoice() throws {
    for kind in [#""#, #","kind":"allow_sometimes""#, #","kind":"ALLOW_ONCE""#, #","kind":"""#,
                 #","kind":3"#, #","kind":null"#, #","kind":{"v":"allow_once"}"#] {
        let json = question(#"[{"id":"run-once","label":"Run once"\#(kind)},{"id":"skip","label":"Skip"}]"#)
        let decoded = try JSONDecoder().decode(Question.self, from: Data(json.utf8))
        #expect(decoded.choices == [QuestionChoice(id: "run-once", label: "Run once"), QuestionChoice(id: "skip", label: "Skip")],
                "kind field: \(kind)")
        #expect(try Question(projection: AGUIValue(json: json)) == decoded)
    }
}

@Test func kindsAreOrderedAllowOnceAllowAlwaysRejectOnceRejectAlways() {
    let ordered = QuestionChoice.presentationOrder(shuffled)
    #expect(ordered.map(\.kind) == [.allowOnce, .allowAlways, .rejectOnce, .rejectAlways])
    // IDs and labels are the provider's, exactly.
    #expect(ordered.map(\.id) == ["opt-once", "opt-always", "opt-deny", "opt-deny-all"])
    #expect(ordered.map(\.label) == ["Allow once", "Always allow go test", "Deny", "Always deny"])
    #expect(QuestionChoice.primaryID(shuffled) == "opt-once")
    #expect(Set(ordered) == Set(shuffled))
}

@Test func choicesOfTheSameKindKeepTheProvidersOrder() {
    let choices = [QuestionChoice(id: "r2", label: "No", kind: .rejectOnce),
                   QuestionChoice(id: "a1", label: "Yes, this file", kind: .allowOnce),
                   QuestionChoice(id: "a2", label: "Yes, this folder", kind: .allowOnce)]
    #expect(QuestionChoice.presentationOrder(choices).map(\.id) == ["a1", "a2", "r2"])
    #expect(QuestionChoice.primaryID(choices) == "a1")
}

@Test func legacyChoicesKeepTheProvidersOrderAndTheFirstIsPrimary() {
    let legacy = [QuestionChoice(id: "skip", label: "Skip"), QuestionChoice(id: "run-once", label: "Run once")]
    #expect(QuestionChoice.presentationOrder(legacy) == legacy)
    #expect(QuestionChoice.primaryID(legacy) == "skip")
    #expect(!QuestionChoice.offersAlways(legacy))
}

@Test func aListWithAnyChoiceWithoutAKindKeepsTheProvidersOrder() {
    let mixed = [QuestionChoice(id: "deny", label: "Deny", kind: .rejectOnce),
                 QuestionChoice(id: "other", label: "Ask me later"),
                 QuestionChoice(id: "once", label: "Allow once", kind: .allowOnce)]
    #expect(QuestionChoice.presentationOrder(mixed) == mixed)
    // The legacy rule: the provider's first choice is primary.
    #expect(QuestionChoice.primaryID(mixed) == "deny")
}

@Test func withoutAnAllowOnceChoiceNoKindedChoiceIsPrimary() {
    let choices = [QuestionChoice(id: "deny", label: "Deny", kind: .rejectOnce),
                   QuestionChoice(id: "always", label: "Always allow", kind: .allowAlways)]
    #expect(QuestionChoice.presentationOrder(choices).map(\.id) == ["always", "deny"])
    #expect(QuestionChoice.primaryID(choices) == nil)
}

@Test func theAlwaysLineIsShownOnlyWithAnAlwaysChoice() {
    #expect(request(choices: shuffled).offersAlwaysChoice)
    #expect(request(choices: [QuestionChoice(id: "x", label: "Never", kind: .rejectAlways)]).offersAlwaysChoice)
    #expect(!request(choices: [QuestionChoice(id: "o", label: "Allow once", kind: .allowOnce),
                               QuestionChoice(id: "n", label: "Deny", kind: .rejectOnce)]).offersAlwaysChoice)
    #expect(!request(choices: []).offersAlwaysChoice)
    #expect(PrettyRequestForm.alwaysChoiceNote == "An always choice also answers later requests of this kind.")
}

@Test func theServicesChoiceListIsStillLeftOutAfterReordering() {
    // The service appends the list in its own order; the form draws another.
    let text = "Run go test?\nReply with one of the IDs in brackets."
        + shuffled.map { "\n\($0.label) [\($0.id)]" }.joined()
    let presented = request(question: text, choices: shuffled)
    #expect(presented.promptWithoutChoiceList == "Run go test?")
    #expect(presented.choices == shuffled)
    #expect(presented.orderedChoices.first?.id == "opt-once")
}

@Test func aKindedChoiceStillAnswersWithItsExactID() {
    for choice in shuffled { #expect(RequestChoiceButtons.answer(for: choice) == choice.id) }
}
