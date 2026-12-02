import SwiftUI

// ATOMIC LEVEL: Values and one molecule (Needs you, write tool approval; plugin platform item 6.5).
// A plugin's write tool runs only after the person allows that exact call. The service holds the
// call open, lists it as a request of kind `tool_approval` with the call itself, and takes the
// answer on the reply route every worker request uses: `allow` or `deny`, from the local owner
// only. The review shows the call in full before it offers the two answers.
//
//   QuestionToolCall (words)   the call's headline, its row line, its arguments as text, and the
//                              plugin's urgency and labels for the two answers
//   NeedsYouToolCallCard       the call: tool, version, project, what the tool says it does,
//                              the arguments in the output well, and the digest
//
// The rules:
//   1. Every part of the call that the digest covers is on screen: the tool, its version, the
//      project and every argument. Nothing is summarised, folded or cut; long arguments scroll
//      in their well.
//   2. The tool's description and the argument values are the plugin's and the agent's text.
//      They are drawn as text and never decide a colour, a label or an answer.
//   3. Neither answer is the default. Allow and Refuse are drawn alike, in the review's foot.
//   4. The plugin that owns the tool may mark the call urgent and give its own labels for the two
//      answers (`needs_you.request_kinds`). A label is matched to its choice by the service's
//      decision ID, and the answer sent is still that ID. The card says in the host's words which
//      label allows and which refuses. Without usable metadata the service's labels stand.
//   5. The review, the Attention drawer and the PiP draw this one card, with the same parts in
//      the same order. Only the height of the arguments well differs (`lines`). The drawer and
//      the PiP are the kernel's surfaces and never name the card: Needs you hands it to them in
//      the reply context's detail slot (`NeedsYouToolCallCard.slot`), where it takes the place
//      of the request's text. The labels are put on the choices by the request model itself
//      (`QuestionToolCall.labelled`, Components.swift).

extension QuestionToolCall {
    /// The folder name of the checkout the call would write in.
    var projectName: String {
        let name = URL(fileURLWithPath: project).lastPathComponent
        return name.isEmpty || name == "/" ? project : name
    }

    /// The row's title: "Allow acme.jira.create_issue to write in relay?".
    var headline: String {
        "Allow \(PluginReleaseText.line(tool, limit: 80)) to write in \(PluginReleaseText.line(projectName, limit: 60))?"
    }

    /// The row's second line.
    func waitingLine(worker: String) -> String {
        (isUrgent ? "Urgent. " : "")
            + "\(worker) waits for your answer. The call runs only if you allow it, and lapses after five minutes."
    }

    /// The tool's plugin marked the approval urgent.
    var isUrgent: Bool { presentation?.urgency == .urgent }

    /// What the urgency mark means, for its help tag and for VoiceOver.
    static let urgentNote = "The tool’s plugin marks this call as urgent."

    /// What the answers do, said once above them. With the plugin's labels it names each label
    /// and what it does in the host's words, so a label can't pass for the other answer.
    var answerNote: String {
        guard presentation?.allow != nil || presentation?.deny != nil else { return Self.answerNote }
        let allow = presentation?.allow.map { "“\($0)” allows this exact call, once" } ?? "Allow runs this exact call once"
        let deny = presentation?.deny.map { "“\($0)” refuses it and tells the agent you said no" } ?? "Refuse tells the agent you said no"
        return "\(allow). If the agent changes the tool, the project or any argument, it has to ask again. \(deny). With no answer in five minutes, nothing runs."
    }

    /// The arguments as the call carries them: JSON, one property to a line, keys in order.
    /// An empty object reads as no arguments.
    var argumentsText: String {
        arguments.objectValue?.isEmpty == false ? arguments.prettyText : ""
    }

    /// How many arguments the call carries, for the heading.
    var argumentCount: Int { arguments.objectValue?.count ?? 0 }

    /// What the answers do, said once above them.
    static let answerNote = "Allow runs this exact call once. If the agent changes the tool, the project or any argument, it has to ask again. Refuse tells the agent you said no. With no answer in five minutes, nothing runs."
}

/// The exact call a write tool approval is about, shown before the answers: what would run, where,
/// and with which arguments. It takes the call as a value and emits nothing.
struct NeedsYouToolCallCard: View {
    let call: QuestionToolCall
    /// The arguments well's height, in lines.
    var lines = 12
    @Environment(\.theme) private var theme

    /// The card for the reply context's detail slot: a write approval's exact call, at the
    /// surface's measure. Nil for any other request, which keeps its text form.
    static func slot(_ request: RequestPresentation, in place: RequestDetailPlace) -> AnyView? {
        guard let call = request.toolCall else { return nil }
        let lines = switch place {
        case .drawer: 8
        case .compact: 4
        case .regular: 10
        }
        return AnyView(NeedsYouToolCallCard(call: call, lines: lines))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            VStack(alignment: .leading, spacing: Space.s) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    ThemeHeading(text: "This call would run").accessibilityAddTraits(.isHeader)
                    if call.isUrgent {
                        Spacer(minLength: Space.s)
                        // The plugin's urgency, in the host's one word and the attention tone.
                        ThemeStatus(text: "Urgent", tone: .attention, symbol: "exclamationmark.circle.fill")
                            .help(QuestionToolCall.urgentNote)
                            .accessibilityElement(children: .ignore)
                            .accessibilityAddTraits(.isStaticText)
                            .accessibilityLabel("Urgent. \(QuestionToolCall.urgentNote)")
                            .accessibilityIdentifier("needs-you-tool-call-urgency")
                    }
                }
                NeedsYouFactList(facts: [
                    NeedsYouFact(label: "Tool", value: call.tool, isData: true),
                    NeedsYouFact(label: "Version", value: "\(call.version)", isData: true),
                    NeedsYouFact(label: "Writes in", value: call.project, isData: true)
                ])
                if !call.description.isEmpty {
                    // The plugin's own words about its tool, marked as such.
                    Text("The tool says: \(PluginReleaseText.line(call.description, limit: 600))")
                        .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
            }
            VStack(alignment: .leading, spacing: Space.s) {
                ShellBandHeading(title: "Arguments", count: "\(call.argumentCount)")
                if call.argumentCount == 0 {
                    Text("The call carries no arguments.").themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                } else {
                    ThemeOutputWell(text: call.argumentsText, lines: lines)
                        .textSelection(.enabled)
                        .accessibilityLabel("Arguments: \(call.argumentsText)")
                        .accessibilityIdentifier("needs-you-tool-call-arguments")
                }
            }
            VStack(alignment: .leading, spacing: Space.xs) {
                NeedsYouFactList(facts: [NeedsYouFact(label: "Call digest", value: call.digest, isData: true)])
                Text(call.answerNote)
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("The call that would run")
        .accessibilityIdentifier("needs-you-tool-call")
    }
}
