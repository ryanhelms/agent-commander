import Foundation

// TOOL KINDS FROM PLUGINS (DESIGN.md, "Pretty transcript", "Tool kind")
// `transcript.tool_kinds` is the Agents plugin's point (plugin platform, item 6.9). A third-party
// plugin gives one of its own tools a kind and its activity sentences, so a call reads
// "Searched Jira for login bug" in place of "Called extension acme.jira.search".
//
//   Values   ToolKind          one entry: the tool, the kind and its three sentences
//            ToolKindCatalog   the entries in force, by tool
//
// The rules:
//   1. Only a call of `commander_call_tool` whose `id` is one of the declaring plugin's own
//      tools is worded this way. A provider's or Commander's own tool never is.
//   2. The sentences are the plugin's words as plain text, each cut to one line of 64 characters.
//      The subject is one argument of the call, cut to one line and masked when the transcript
//      hides secrets.
//   3. A closed group counts the call under its kind's phrase; `other` keeps "called an extension".
//   4. The entry's symbol is carried and not drawn: a Pretty activity line has no symbol.

struct ToolKind: Equatable, Sendable {
    static let point = "transcript.tool_kinds"

    let plugin: String
    let tool: String
    /// Nil for `other`.
    let kind: ProviderToolKind?
    let running: String
    let done: String
    let failed: String
    /// The argument whose text follows the sentence.
    var subject: String?
    var symbol: String?

    init?(entry: ContributedEntry) {
        guard let kind = entry.fields["kind"]?.stringValue, kind == "other" || ProviderToolKind(wire: kind) != nil,
              let running = entry.text("running"), let done = entry.text("done"), let failed = entry.text("failed") else { return nil }
        plugin = entry.plugin
        tool = entry.id
        self.kind = ProviderToolKind(wire: kind)
        self.running = running
        self.done = done
        self.failed = failed
        if let subject = entry.fields["subject"]?.stringValue, !subject.isEmpty, subject.count <= 64 { self.subject = subject }
        symbol = entry.fields["symbol"]?.stringValue
    }

    /// The wording of one call. `subject` is the argument's text as the call holds it.
    func wording(subject text: String?, hidesSecrets: Bool, help: String?) -> ActivityWording {
        // Masked before it is cut: a cut secret no longer looks like one. An argument whose name
        // looks secret is hidden whole.
        var shown = text
        if hidesSecrets, let raw = text {
            shown = subject.map(SecretValues.keyLooksSecret) == true ? SecretValues.hidden(raw) : SecretValues.masked(prose: raw).text
        }
        let object = ContributedText.line(shown, limit: 120)
        func sentence(_ words: String) -> ActivitySentence {
            object.map { ActivitySentence(.text(words + " "), .strong($0)) } ?? ActivitySentence(words)
        }
        return ActivityWording(running: sentence(running), done: sentence(done), fallback: ActivitySentence(done),
                               failed: sentence(failed),
                               phrase: kind?.phrase ?? ActivityPhrase(key: CommanderTool.callTool.rawValue, one: "called an extension",
                                                                      many: "called %d extensions"),
                               help: help)
    }
}

struct ToolKindCatalog: Equatable, Sendable {
    static let none = ToolKindCatalog()

    private(set) var byTool: [String: ToolKind] = [:]

    init() {}

    /// The kinds in force. A kind is kept only for a tool its own plugin lists.
    init(registry: ContributionRegistry?) {
        guard let registry, !registry.thirdParty.isEmpty else { return }
        for entry in registry.entries(of: ToolKind.point, key: "tool") where registry.thirdParty(entry.plugin, hasTool: entry.id) {
            if let kind = ToolKind(entry: entry) { byTool[entry.id] = kind }
        }
    }

    func kind(for tool: String?) -> ToolKind? { tool.flatMap { byTool[$0] } }
}
