import SwiftUI

// WHAT PLUGINS ADD TO THE PRETTY MESSAGE BOX (DESIGN.md, "Pretty transcript", "The frame")
// `composer.attachments` and `composer.commands` are the Agents plugin's points (plugin platform,
// item 6.11). An attachment source resolves to text the person adds to a message; a slash command
// becomes text in the box. The Terminal composer does not read them.
//
//   Values     ComposerAttachmentSource   one source: its title and where a press is sent
//              ComposerAttachment         resolved text, with the plugin it came from
//              ComposerChoice             one row of a source's picker
//              ComposerSourceAnswer       what a plugin answered: choices, an attachment, or neither
//              ComposerSlashCommand       one command: it expands to fixed text, or asks its plugin
//              ComposerDraft              the message as it is sent: the text, then each attachment
//   Molecules  ComposerPluginMenu         the Add menu's plugin sources
//              ComposerAttachmentChip     an attachment in the box: title, size, View and Remove
//              ComposerChoiceList         a source's picker
//              ComposerSlashList          the commands that match what was typed after "/"
//
// The rules:
//   1. A source and a command are offered only for a plugin with a tool granted, and in use, in
//      the project of the run that shows. What they add reaches an agent, and installing a plugin
//      grants nothing (design/PLUGIN-PLATFORM.md, "Rules from today's plugin design").
//   2. Nothing is sent to a plugin until the person chooses a source or a command. A source is
//      sent what is typed so far, cut to 256 characters; a command is sent the rest of its line.
//   3. A plugin's answer is plain text, cut to 16 KiB. It is shown in the box and can be read
//      and removed before the message is sent. Nothing reaches the agent before Send.
//   4. An attachment is sent as part of the person's message: after their text, under a line
//      that names the attachment and its plugin.

struct ComposerAttachmentSource: Identifiable, Equatable, Sendable {
    static let point = "composer.attachments"

    let id: String
    let plugin: String
    let pluginName: String
    let title: String
    var symbol: String?
    let page: ContributionHost.Page
    let command: String

    /// The sources offered now, by rule 1.
    static func list(in registry: ContributionRegistry?, granted: Set<String>) -> [ComposerAttachmentSource] {
        guard let registry, !registry.thirdPartyIsOffline, !granted.isEmpty else { return [] }
        return registry.entries(of: point).compactMap { entry -> ComposerAttachmentSource? in
            guard granted.contains(entry.plugin), let title = entry.text("title"), let page = entry.own("page"),
                  registry.thirdParty(entry.plugin, hasPage: page), let command = entry.name("command") else { return nil }
            return ComposerAttachmentSource(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, title: title,
                                            symbol: entry.fields["symbol"]?.stringValue,
                                            page: ContributionHost.Page(plugin: entry.plugin, page: page), command: command)
        }
    }
}

struct ComposerAttachment: Identifiable, Equatable, Sendable {
    let id = UUID()
    let title: String
    let text: String
    let pluginName: String

    static func == (lhs: ComposerAttachment, rhs: ComposerAttachment) -> Bool {
        lhs.title == rhs.title && lhs.text == rhs.text && lhs.pluginName == rhs.pluginName
    }

    /// "1.2 KB" or "340 bytes".
    var size: String {
        let bytes = text.utf8.count
        return bytes >= 1024 ? String(format: "%.1f KB", Double(bytes) / 1024) : "\(bytes) bytes"
    }
}

struct ComposerChoice: Identifiable, Equatable, Sendable {
    let id: String
    let title: String
    var detail: String?
}

enum ComposerSourceAnswer: Equatable {
    static let choiceLimit = 20

    case attachment(title: String, text: String)
    case choices([ComposerChoice])
    /// The plugin answered with neither.
    case nothing

    /// Reads `{"attachment": {"title", "text"}}` or `{"choices": [{"id", "title", "detail"}]}`.
    /// The text is cut to 16 KiB and the choices to 20; an attachment wins when both are sent.
    static func read(_ answer: ContractJSON, fallbackTitle: String) -> ComposerSourceAnswer {
        let fields = answer.objectValue ?? [:]
        if let attachment = fields["attachment"]?.objectValue, let text = ContributedText.block(attachment["text"]?.stringValue) {
            return .attachment(title: ContributedText.line(attachment["title"]?.stringValue, limit: ContributedLimits.title) ?? fallbackTitle,
                               text: text)
        }
        if case .array(let rows)? = fields["choices"] {
            var seen = Set<String>()
            let choices = rows.prefix(choiceLimit * 4).compactMap { row -> ComposerChoice? in
                guard let id = ContributedText.line(row.objectValue?["id"]?.stringValue, limit: ContributedLimits.item),
                      let title = ContributedText.line(row.objectValue?["title"]?.stringValue, limit: 128),
                      seen.insert(id).inserted else { return nil }
                return ComposerChoice(id: id, title: title,
                                      detail: ContributedText.line(row.objectValue?["detail"]?.stringValue, limit: ContributedLimits.detail))
            }
            if !choices.isEmpty { return .choices(Array(choices.prefix(choiceLimit))) }
        }
        return .nothing
    }
}

struct ComposerSlashCommand: Identifiable, Equatable, Sendable {
    static let point = "composer.commands"

    enum Effect: Equatable, Sendable {
        /// The command becomes this text.
        case expands(String)
        /// The rest of the line is sent to the plugin, whose answer becomes the text.
        case asks(page: ContributionHost.Page, command: String)
    }

    let id: String
    let plugin: String
    let pluginName: String
    /// What is typed after the slash.
    let name: String
    let title: String
    var detail: String?
    let effect: Effect

    /// The commands offered now, by rule 1. A name is taken once: the first plugin by name keeps it.
    static func list(in registry: ContributionRegistry?, granted: Set<String>) -> [ComposerSlashCommand] {
        guard let registry, !registry.thirdPartyIsOffline, !granted.isEmpty else { return [] }
        var names = Set<String>()
        return registry.entries(of: point).compactMap { entry -> ComposerSlashCommand? in
            guard granted.contains(entry.plugin), let title = entry.text("title"),
                  let name = entry.fields["name"]?.stringValue, isName(name) else { return nil }
            let effect: Effect
            if let text = ContributedText.block(entry.fields["expands"]?.stringValue, bytes: 4096) {
                effect = .expands(text)
            } else if let page = entry.own("page"), registry.thirdParty(entry.plugin, hasPage: page), let command = entry.name("command") {
                effect = .asks(page: ContributionHost.Page(plugin: entry.plugin, page: page), command: command)
            } else {
                return nil
            }
            guard names.insert(name).inserted else { return nil }
            return ComposerSlashCommand(id: entry.id, plugin: entry.plugin, pluginName: entry.pluginName, name: name, title: title,
                                        detail: entry.text("detail", limit: ContributedLimits.detail), effect: effect)
        }
    }

    static func isName(_ name: String) -> Bool {
        guard let first = name.unicodeScalars.first, name.count <= 32, ("a"..."z").contains(Character(first)) else { return false }
        return name.unicodeScalars.allSatisfy { ("a"..."z").contains(Character($0)) || ("0"..."9").contains(Character($0)) || $0 == "-" }
    }

    /// What a draft says about slash commands: the name typed so far and the rest of its line.
    /// Nil unless the draft is one line that starts with a slash and a letter, or is the slash alone.
    static func typed(_ draft: String) -> (name: String, rest: String)? {
        guard draft.hasPrefix("/"), !draft.contains("\n") else { return nil }
        let body = draft.dropFirst()
        let name = String(body.prefix { $0 != " " })
        guard name.isEmpty || isName(name) else { return nil }
        let rest = body.dropFirst(name.count).trimmingCharacters(in: .whitespaces)
        return (name, rest)
    }

    /// The commands a draft matches: those whose name starts with what was typed, while no
    /// argument has been typed, and the one named exactly once one has.
    static func matching(_ draft: String, in commands: [ComposerSlashCommand]) -> [ComposerSlashCommand] {
        guard let typed = typed(draft), !commands.isEmpty else { return [] }
        if draft.dropFirst().contains(" ") { return commands.filter { $0.name == typed.name } }
        return commands.filter { $0.name.hasPrefix(typed.name) }
    }

    /// The text a plugin's answer gives an asking command: `{"insert": text}`, cut to 16 KiB.
    static func insert(from answer: ContractJSON) -> String? {
        ContributedText.block(answer.objectValue?["insert"]?.stringValue)
    }
}

enum ComposerDraft {
    /// The message as it is sent (rule 4): the person's text, then each attachment under a line
    /// that names it and its plugin.
    static func message(text: String, attachments: [ComposerAttachment]) -> String {
        guard !attachments.isEmpty else { return text }
        let blocks = attachments.map { "[\($0.title), added from the plugin \($0.pluginName)]\n\($0.text)" }
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? [] : [text]
        return (body + blocks).joined(separator: "\n\n")
    }
}

/// What a message box holds when it first shows, for a preview or a render.
struct ComposerPreview {
    var text = ""
    var attachments: [ComposerAttachment] = []
    var picker: (source: ComposerAttachmentSource, choices: [ComposerChoice])? = nil
}

// MARK: - Molecules

/// The plugin sources of the message box's Add menu. Drawn only when a source is offered.
struct ComposerPluginMenu: View {
    let sources: [ComposerAttachmentSource]
    var isEnabled = true
    let choose: (ComposerAttachmentSource) -> Void

    var body: some View {
        Menu {
            ForEach(sources) { source in
                Button { choose(source) } label: {
                    Label("\(source.title) (\(source.pluginName))",
                          systemImage: PluginPageText.symbol(source.symbol, fallback: "puzzlepiece.extension"))
                }
                .accessibilityIdentifier("composer-source-\(source.id)")
            }
        } label: {
            Image(systemName: "puzzlepiece.extension").font(.system(size: 12, weight: .medium))
                .foregroundStyle(.inkSecondary)
                .frame(width: 26, height: 26).contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .disabled(!isEnabled)
        .help("Add text from a plugin. The plugin is asked only when you choose it.")
        .accessibilityLabel("Add from a plugin")
    }
}

/// An attachment in the box: its title and size, the text on a press, and Remove.
struct ComposerAttachmentChip: View {
    let attachment: ComposerAttachment
    let metrics: PrettyMetrics
    var isEnabled = true
    let remove: () -> Void
    @State private var showsText = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
        HStack(spacing: 6) {
            Button { showsText.toggle() } label: {
                HStack(spacing: 6) {
                    Image(systemName: "puzzlepiece.extension").font(.system(size: metrics.detailSize - 1.5, weight: .medium))
                        .foregroundStyle(.inkSecondary).accessibilityHidden(true)
                    Text(verbatim: attachment.title).font(.system(size: metrics.detailSize, weight: .medium))
                        .foregroundStyle(Palette.foreground).lineLimit(1)
                    Text(verbatim: attachment.size).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary).lineLimit(1)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Read what \(attachment.pluginName) added before you send it")
            .accessibilityLabel("\(attachment.title), \(attachment.size), from the plugin \(attachment.pluginName)")
            .accessibilityHint("Shows the text that will be sent")
            .popover(isPresented: $showsText, arrowEdge: .top) {
                ScrollView {
                    Text(verbatim: attachment.text).font(.system(size: metrics.detailSize, design: .monospaced))
                        .foregroundStyle(Palette.foreground).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(12)
                }
                .frame(width: 420, height: 260)
                .accessibilityLabel("Text added from \(attachment.pluginName)")
            }
            Button(action: remove) {
                Image(systemName: "xmark").font(.system(size: 8, weight: .bold)).foregroundStyle(.inkSecondary)
                    .frame(width: 16, height: 16).contentShape(Rectangle())
            }
            .buttonStyle(.plain).disabled(!isEnabled)
            .help("Remove it from the message")
            .accessibilityLabel("Remove \(attachment.title)")
        }
        .padding(.leading, 8).padding(.trailing, 4).padding(.vertical, 3)
        .overlay { shape.strokeBorder(Palette.border, lineWidth: 1) }
    }
}

/// A source's picker: the rows its plugin answered with.
struct ComposerChoiceList: View {
    let source: ComposerAttachmentSource
    let choices: [ComposerChoice]
    let metrics: PrettyMetrics
    let choose: (ComposerChoice) -> Void
    let close: () -> Void

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text(verbatim: "\(source.title), from \(source.pluginName)").font(.system(size: metrics.detailSize, weight: .medium))
                    .foregroundStyle(.inkSecondary).accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                Button("Close", action: close).buttonStyle(.plain).font(.system(size: metrics.detailSize)).foregroundStyle(Palette.focus)
                    .keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(choices) { choice in
                        Rectangle().fill(Palette.hairline).frame(height: 1)
                        Button { choose(choice) } label: {
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Text(verbatim: choice.title).font(.system(size: metrics.detailSize + 0.5)).foregroundStyle(Palette.foreground)
                                    .lineLimit(1)
                                if let detail = choice.detail {
                                    Text(verbatim: detail).font(.system(size: metrics.detailSize)).foregroundStyle(.inkSecondary).lineLimit(1)
                                }
                                Spacer(minLength: 0)
                            }
                            .padding(.horizontal, 10).frame(minHeight: 26).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel([choice.title, choice.detail].compactMap { $0 }.joined(separator: ", "))
                        .accessibilityHint("Adds it to the message")
                    }
                }
            }
            // As tall as its rows, to six; more scroll.
            .frame(height: min(CGFloat(choices.count), 6) * 27)
        }
        .overlay { shape.strokeBorder(Palette.border, lineWidth: 1) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Choose what to add from \(source.pluginName)")
    }
}

/// The slash commands that match what was typed. A press runs the command; nothing is sent
/// to the agent.
struct ComposerSlashList: View {
    let commands: [ComposerSlashCommand]
    let metrics: PrettyMetrics
    var isEnabled = true
    let run: (ComposerSlashCommand) -> Void

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: metrics.listRadius, style: .continuous)
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(commands.prefix(6).enumerated()), id: \.element.id) { index, command in
                if index > 0 { Rectangle().fill(Palette.hairline).frame(height: 1) }
                Button { run(command) } label: {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(verbatim: "/\(command.name)").font(.system(size: metrics.detailSize + 0.5, design: .monospaced))
                            .foregroundStyle(Palette.foreground).lineLimit(1)
                        Text(verbatim: command.detail ?? command.title).font(.system(size: metrics.detailSize))
                            .foregroundStyle(.inkSecondary).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(verbatim: command.pluginName).font(.system(size: metrics.detailSize - 1)).foregroundStyle(.inkSecondary).lineLimit(1)
                    }
                    .padding(.horizontal, 10).frame(minHeight: 26).contentShape(Rectangle())
                }
                .buttonStyle(.plain).disabled(!isEnabled)
                .accessibilityLabel("Slash \(command.name): \(command.title), from the plugin \(command.pluginName)")
                .accessibilityHint(command.effect.hint)
                .accessibilityIdentifier("composer-command-\(command.id)")
            }
        }
        .overlay { shape.strokeBorder(Palette.border, lineWidth: 1) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Slash commands from plugins")
    }
}

extension ComposerSlashCommand.Effect {
    var hint: String {
        switch self {
        case .expands: "Puts its text in the message box"
        case .asks: "Asks the plugin, then puts its answer in the message box"
        }
    }
}
