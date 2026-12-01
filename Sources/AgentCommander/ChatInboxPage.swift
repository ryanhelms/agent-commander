import SwiftUI

// ATOMIC LEVEL: Foundations, molecules, organisms and the page (AC Chat inbox, issue #400).
// Provisional until the prototype is approved.
// An email-style inbox: a list of topics or conversations beside the open one. Every component
// reads `\.theme`, takes values and emits one targeted action. Nothing here sends a message.
//
//   ChatLayout            the list column, the reader's least width and the reading measure (foundation)
//   ChatClock             a message's time as a row and the reader say it (value)
//   ChatSenderMark        who wrote a message: the peer's round avatar, or the square mark of what was sent from this Mac (atom)
//   ChatSearchField       the search box with its clear action (molecule)
//   ChatScopeTag          a relay's swatch and name, with the account where a handle needs it (molecule)
//   ChatInboxRowView      one topic or conversation in the list (molecule)
//   ChatMissingParentRow  the placeholder for a message that isn't on this Mac (molecule)
//   ChatGapRow            a known gap in the history (molecule)
//   ChatTopicMarker       where a topic starts or resumes in a joined reading (molecule)
//   ChatAttachmentChip    an attachment's name and size; opens its sample preview (molecule)
//   ChatMessageView       one message: who, which way, when, what it replies to, its text (molecule)
//   ChatInboxList         header, view choice, scope, search and the rows (organism)
//   ChatReader            the open topic or conversation (organism)
//   ChatInboxPage         the list beside the reader, or one over the other in a narrow canvas (page)

enum ChatLayout {
    /// The list column beside the reader: the Needs you review's own.
    static let listWidth: CGFloat = 372
    /// The least the reader takes beside the list. Under it the reader covers the list.
    static let readerMinimum: CGFloat = 400
    /// The widest a message's text runs.
    static let measure: CGFloat = 640
    /// The sender's mark.
    static let mark: CGFloat = 22
}

enum ChatClock {
    /// A row's time: the time today, the day otherwise.
    static func short(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
        calendar.isDate(date, inSameDayAs: now)
            ? date.formatted(.dateTime.hour().minute())
            : date.formatted(.dateTime.month(.abbreviated).day())
    }

    /// A message's time in the reader: always the day and the time.
    static func full(_ date: Date) -> String {
        date.formatted(.dateTime.month(.abbreviated).day().hour().minute())
    }

    static func day(_ date: Date) -> String { date.formatted(.dateTime.month(.abbreviated).day()) }

    static func size(_ bytes: Int) -> String {
        ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
    }
}

// MARK: - Atoms and molecules

/// Who wrote a message. A person is round. What this Mac sent is square, because an agent wrote it.
struct ChatSenderMark: View {
    @Environment(\.theme) private var theme
    let author: String
    let direction: ChatMessage.Direction

    var body: some View {
        switch direction {
        case .received:
            MultiplayerAvatar(image: nil, name: author, size: ChatLayout.mark)
        case .sent:
            let shape = RoundedRectangle(cornerRadius: theme.radius.chip, style: .continuous)
            Image(systemName: "arrow.up.right")
                .font(.system(size: ChatLayout.mark * 0.42, weight: .semibold))
                .foregroundStyle(.theme(\.color.focus))
                .frame(width: ChatLayout.mark, height: ChatLayout.mark)
                .background(theme.surface.markFill.color, in: shape)
                .overlay { shape.strokeBorder(.theme(\.surface.markEdge)) }
                .accessibilityHidden(true)
        }
    }
}

/// The search box. It says what it reads, because it reads less than a person may expect.
struct ChatSearchField: View {
    @Environment(\.theme) private var theme
    let query: String
    var isFocused: FocusState<ChatInboxPage.Field?>.Binding
    let search: (String) -> Void
    /// Return and the down arrow go on to the rows.
    let leave: () -> Void

    var body: some View {
        HStack(spacing: Space.s) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: theme.type.body.size))
                .foregroundStyle(.theme(\.color.secondary))
                .accessibilityHidden(true)
            TextField("Search message text and file names", text: Binding(get: { query }, set: search))
                .textFieldStyle(.plain)
                .themeType(theme.type.body)
                .foregroundStyle(.theme(\.color.foreground))
                .focused(isFocused, equals: .search)
                .onSubmit(leave)
                .onKeyPress(.downArrow) { leave(); return .handled }
                .onExitCommand { if !query.isEmpty { search("") } }
                .accessibilityLabel("Search messages")
                .accessibilityHint("Searches message text and file names. Text kept in a file is not searched.")
                .accessibilityIdentifier("chat-search")
            if !query.isEmpty {
                SymbolButton(symbol: "xmark", label: "Clear search", size: 10) { search("") }
                    .foregroundStyle(.theme(\.color.secondary))
                    .accessibilityIdentifier("chat-search-clear")
            }
        }
        .themeField(focused: isFocused.wrappedValue == .search)
    }
}

/// Where a person is: the relay's swatch and name, and the account's name where the handle alone
/// could be someone in another account.
struct ChatScopeTag: View {
    @Environment(\.theme) private var theme
    let relayID: String
    let relayName: String
    var accountTag: String? = nil

    var body: some View {
        HStack(spacing: Space.xs + 2) {
            ShellServerTag(id: relayID, name: relayName)
            if let accountTag { MultiplayerBadge(text: accountTag, symbol: "person.crop.square") }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accountTag.map { "\($0) account on \(relayName)" } ?? "on \(relayName)")
    }
}

/// One topic or conversation. The whole row is one button that opens it.
struct ChatInboxRowView: View {
    @Environment(\.theme) private var theme
    let row: ChatInboxRow
    let view: ChatInboxView
    let isSelected: Bool
    let isSearching: Bool
    let now: Date
    let open: () -> Void

    var body: some View {
        Button(action: open) {
            HStack(alignment: .top, spacing: Space.s) {
                MultiplayerAvatar(image: nil, name: row.handle, size: ChatLayout.mark).padding(.top, 1)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        Text(row.title).themeType(theme.type.name).foregroundStyle(.theme(\.color.foreground))
                            .lineLimit(1).truncationMode(.tail)
                        Spacer(minLength: Space.s)
                        Text(ChatClock.short(row.last, now: now)).themeType(theme.type.fingerprint).monospacedDigit()
                            .foregroundStyle(.theme(\.color.secondary)).lineLimit(1).fixedSize()
                    }
                    HStack(spacing: Space.s) {
                        if view == .topics {
                            Text(row.handle).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground))
                                .lineLimit(1).truncationMode(.middle)
                        }
                        ChatScopeTag(relayID: row.relayID, relayName: row.relayName, accountTag: row.accountTag)
                        Spacer(minLength: 0)
                        facts
                    }
                    Text(row.preview).themeType(theme.type.sub)
                        .foregroundStyle(.theme(row.hit == nil ? \.color.secondary : \.color.foreground))
                        .lineLimit(row.hit == nil ? 1 : 2).truncationMode(.tail)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(.horizontal, Space.m)
            .padding(.vertical, Space.s)
            .frame(maxWidth: .infinity, minHeight: theme.space.rowHeight, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(ShellRowButtonStyle(isSelected: isSelected))
        .accessibilityLabel(spoken)
        .accessibilityHint("Opens the \(view.noun) beside the list")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
        .accessibilityIdentifier("chat-row-\(row.id)")
    }

    /// What the row holds, as small marks with their figures.
    @ViewBuilder private var facts: some View {
        HStack(spacing: Space.s) {
            if isSearching, row.matchCount > 0 {
                MultiplayerBadge(text: row.matchCount == 1 ? "1 match" : "\(row.matchCount) matches", tone: .attention)
            }
            if row.isJoined { MultiplayerBadge(text: "\(row.topicCount) joined", symbol: "arrow.triangle.merge", tone: .focus) }
            if row.hasGap { MultiplayerBadge(text: "gap", symbol: "ellipsis", tone: .attention) }
            if row.attachmentCount > 0 { figure("paperclip", "\(row.attachmentCount)") }
            figure(row.lastDirection == .sent ? "arrow.up.right" : "arrow.down.left", "\(row.messageCount)")
        }
        .accessibilityHidden(true)
    }

    private func figure(_ symbol: String, _ text: String) -> some View {
        HStack(spacing: 3) {
            Image(systemName: symbol).font(.system(size: 8.5, weight: .semibold))
            Text(text).themeType(theme.type.fingerprint).monospacedDigit()
        }
        .foregroundStyle(.theme(\.color.secondary))
        .fixedSize()
    }

    private var spoken: String {
        var parts: [String] = []
        let place = row.accountTag.map { "\($0) account on \(row.relayName)" } ?? "on \(row.relayName)"
        switch view {
        case .topics: parts.append("\(row.title), with \(row.handle), \(place)")
        case .conversations:
            parts.append("\(row.handle), \(place)")
            parts.append(row.topicCount == 1 ? "1 topic" : "\(row.topicCount) topics")
        }
        parts.append(row.messageCount == 1 ? "1 message" : "\(row.messageCount) messages")
        if row.isJoined { parts.append("\(row.topicCount) topics joined") }
        if row.hasGap { parts.append("has a known history gap") }
        if row.attachmentCount > 0 { parts.append(row.attachmentCount == 1 ? "1 attachment" : "\(row.attachmentCount) attachments") }
        parts.append("last \(row.lastDirection == .sent ? "sent" : "received") \(ChatClock.short(row.last, now: now))")
        if isSearching, row.matchCount > 0 {
            parts.append(row.matchCount == 1 ? "1 match" : "\(row.matchCount) matches")
        }
        parts.append(row.preview)
        return parts.joined(separator: ", ")
    }
}

/// The message a chain replies to isn't on this Mac. It keeps the chain's shape honest: the first
/// message shown is a reply, not the start.
struct ChatMissingParentRow: View {
    @Environment(\.theme) private var theme
    let ref: String

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.chip, style: .continuous)
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: "questionmark")
                .font(.system(size: ChatLayout.mark * 0.42, weight: .semibold))
                .foregroundStyle(.theme(\.color.secondary))
                .frame(width: ChatLayout.mark, height: ChatLayout.mark)
                .overlay { shape.strokeBorder(.theme(\.color.border), style: StrokeStyle(lineWidth: theme.line.hairline, dash: [3, 3])) }
            VStack(alignment: .leading, spacing: 2) {
                Text("The message this replies to isn’t on this Mac.")
                    .themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                Text(ref).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.surface.quietInk))
                    .textSelection(.enabled)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, Space.m)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("The message this replies to isn’t on this Mac. Its ID is \(ref).")
        .accessibilityIdentifier("chat-missing-parent")
    }
}

/// A span of the conversation this Mac knows it doesn't hold.
struct ChatGapRow: View {
    @Environment(\.theme) private var theme
    let gap: ChatHistoryGap

    private var span: String { "\(ChatClock.day(gap.from)) to \(ChatClock.day(gap.to))" }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.control, style: .continuous)
        HStack(alignment: .firstTextBaseline, spacing: Space.m) {
            MultiplayerStateLabel(lamp: .unknown, text: "History gap", tone: .attention)
            VStack(alignment: .leading, spacing: 2) {
                Text(span).themeType(theme.type.data).monospacedDigit().foregroundStyle(.theme(\.color.foreground))
                Text(gap.reason).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, Space.s)
        .background(theme.surface.attentionFill.color, in: shape)
        .overlay { shape.strokeBorder(.theme(\.surface.attentionEdge), style: StrokeStyle(lineWidth: theme.line.hairline, dash: [4, 3])) }
        .padding(.vertical, Space.s)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel("History gap, \(span). \(gap.reason)")
        .accessibilityIdentifier("chat-gap-\(gap.id)")
    }
}

/// Where a topic starts or resumes, in a reading that holds more than one.
struct ChatTopicMarker: View {
    @Environment(\.theme) private var theme
    let title: String

    var body: some View {
        HStack(spacing: Space.s) {
            ThemeHeading(text: title).lineLimit(1).layoutPriority(1)
            ThemeRule()
        }
        .padding(.top, Space.m)
        .padding(.bottom, Space.xs)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isHeader)
        .accessibilityLabel("Topic: \(title)")
    }
}

/// An attachment: its name and size. Pressing it shows the sample preview under the message.
struct ChatAttachmentChip: View {
    @Environment(\.theme) private var theme
    let attachment: ChatAttachment
    /// The file's key in the whole inbox: its message's account, relay and ID, then its own ID. Two
    /// messages may each call an attachment "a1", so the attachment's ID alone names no one file.
    let key: String
    /// A paperclip for an attachment; a document for the file that holds a message's text.
    var symbol = "paperclip"
    let isOpen: Bool
    /// The search found its words in this file's name.
    var isHit = false
    let toggle: () -> Void

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.chip, style: .continuous)
        Button(action: toggle) {
            HStack(spacing: Space.xs + 2) {
                Image(systemName: symbol).font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
                Text(attachment.filename).themeType(theme.type.data)
                    .foregroundStyle(.theme(isHit ? \.surface.highlightInk : \.color.foreground))
                    .padding(.horizontal, isHit ? 2 : 0)
                    .background { if isHit { theme.surface.highlightFill.color } }
                    .lineLimit(1).truncationMode(.middle)
                Text(ChatClock.size(attachment.bytes)).themeType(theme.type.fingerprint).monospacedDigit()
                    .foregroundStyle(.theme(\.color.secondary))
                Image(systemName: isOpen ? "chevron.down" : "chevron.right").font(.system(size: 7.5, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
            }
            .padding(.horizontal, Space.s)
            .frame(minHeight: theme.space.controlHeight)
            .background((isOpen ? theme.color.selection : theme.surface.tagFill).color, in: shape)
            .overlay { shape.strokeBorder(.theme(\.surface.tagEdge)) }
            .contentShape(shape)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(symbol == "paperclip" ? "Attachment" : "Message text in the file") \(attachment.filename), \(ChatClock.size(attachment.bytes))")
        .accessibilityValue(isOpen ? "Preview shown" : "Preview hidden")
        .accessibilityHint("Shows or hides the sample preview")
        .accessibilityIdentifier("chat-attachment-\(key)")
    }
}

/// One message. The sender's mark and the direction word say which way it went; colour says nothing alone.
struct ChatMessageView: View {
    @Environment(\.theme) private var theme
    let line: ChatLine
    let query: String
    let openAttachment: String?
    let toggleAttachment: (String) -> Void

    private var message: ChatMessage { line.message }

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            ChatSenderMark(author: line.author, direction: message.direction)
            VStack(alignment: .leading, spacing: Space.xs + 2) {
                heading
                if let reply = line.reply { replyNote(reply) }
                text
                if !message.attachments.isEmpty { attachments }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, Space.m)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(spokenHeading)
        .accessibilityIdentifier("chat-message-\(message.ref)")
    }

    private var heading: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(line.author).themeType(theme.type.data).foregroundStyle(.theme(\.color.foreground)).lineLimit(1)
            MultiplayerBadge(text: message.direction == .sent ? "sent" : "received",
                             symbol: message.direction == .sent ? "arrow.up.right" : "arrow.down.left",
                             tone: message.direction == .sent ? .focus : .neutral)
            if line.hit != nil { MultiplayerBadge(text: "match", tone: .attention) }
            Spacer(minLength: Space.s)
            Text(ChatClock.full(message.sentAt)).themeType(theme.type.fingerprint).monospacedDigit()
                .foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
            Text(message.ref).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.surface.quietInk))
                .lineLimit(1).textSelection(.enabled)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isHeader)
        .accessibilityLabel(spokenHeading)
    }

    private var spokenHeading: String {
        var text = "\(message.direction == .sent ? "Sent by" : "Received from") \(line.author), \(ChatClock.full(message.sentAt))"
        if line.hit != nil { text += ", matches the search" }
        return text
    }

    private func replyNote(_ reply: ChatReply) -> some View {
        let words: String = switch reply {
        case .to(let author, let at): "In reply to \(author), \(ChatClock.full(at))"
        case .missing: "In reply to a message that isn’t on this Mac"
        }
        return HStack(spacing: Space.xs) {
            Image(systemName: "arrow.turn.down.right").font(.system(size: 8.5, weight: .semibold)).accessibilityHidden(true)
            Text(words).themeType(theme.type.sub)
        }
        .foregroundStyle(.theme(\.color.secondary))
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isStaticText)
        .accessibilityLabel(words)
    }

    @ViewBuilder private var text: some View {
        switch message.body {
        case .text(let text):
            Text(highlighted(text))
                .themeType(theme.type.body)
                .foregroundStyle(.theme(\.color.foreground))
                .lineSpacing(3)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: ChatLayout.measure, alignment: .leading)
        case .file(let name, let bytes, let sample):
            // The text is read like an attachment: the file's chip opens it under the message.
            let key = "\(message.id)/body"
            let file = ChatAttachment(id: "body", filename: name, bytes: bytes, preview: sample)
            VStack(alignment: .leading, spacing: Space.xs + 2) {
                Text("This message keeps its text in a file. Search finds the file by its name and doesn’t read its text.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: ChatLayout.measure, alignment: .leading)
                    .accessibilityIdentifier("chat-file-body-\(message.id)")
                ChatAttachmentChip(attachment: file, key: key, symbol: "doc.text", isOpen: openAttachment == key,
                                   isHit: !ChatInbox.ranges(of: query, in: name).isEmpty) {
                    toggleAttachment(key)
                }
                if openAttachment == key { preview(file, isBody: true) }
            }
        }
    }

    /// The text with every place the search found its words marked in the highlight role.
    private func highlighted(_ text: String) -> AttributedString {
        var result = AttributedString(text)
        for range in ChatInbox.ranges(of: query, in: text) {
            guard let lower = AttributedString.Index(range.lowerBound, within: result),
                  let upper = AttributedString.Index(range.upperBound, within: result) else { continue }
            result[lower..<upper].backgroundColor = theme.surface.highlightFill.color
            result[lower..<upper].foregroundColor = theme.surface.highlightInk.color
        }
        return result
    }

    private var attachments: some View {
        VStack(alignment: .leading, spacing: Space.xs + 2) {
            ForEach(message.attachments) { attachment in
                let key = "\(message.id)/\(attachment.id)"
                ChatAttachmentChip(attachment: attachment, key: key, isOpen: openAttachment == key,
                                   isHit: !ChatInbox.ranges(of: query, in: attachment.filename).isEmpty) {
                    toggleAttachment(key)
                }
                if openAttachment == key { preview(attachment, isBody: false) }
            }
        }
        .padding(.top, 2)
    }

    /// The opened file's sample text. A message's own text reads as prose; an attachment's as data.
    /// The search's words are never marked here, because search doesn't read a file.
    private func preview(_ attachment: ChatAttachment, isBody: Bool) -> some View {
        let shape = RoundedRectangle(cornerRadius: theme.radius.control, style: .continuous)
        return VStack(alignment: .leading, spacing: Space.s) {
            if let preview = attachment.preview {
                Text(preview).themeType(isBody ? theme.type.body : theme.type.mono).foregroundStyle(.theme(\.color.foreground))
                    .lineSpacing(isBody ? 3 : 0)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            } else {
                Text("No preview for this kind of file.").themeType(theme.type.body).foregroundStyle(.theme(\.color.secondary))
            }
            Text(isBody ? "Sample text. This build reads no file, and search doesn’t read this text."
                        : "Sample content. This build keeps attachments on this Mac and reads no file.")
                .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(Space.m)
        .frame(maxWidth: ChatLayout.measure, alignment: .leading)
        .background(theme.color.well.color, in: shape)
        .overlay { shape.strokeBorder(.theme(\.color.hair), lineWidth: theme.line.hairline) }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("chat-attachment-preview-\(message.id)/\(attachment.id)")
    }
}

// MARK: - Organisms

/// The list column: the page header, the view choice, the scope, the search and the rows.
struct ChatInboxList: View {
    @Environment(\.theme) private var theme
    let content: ChatInboxContent
    let crumbs: [String]
    var focus: FocusState<ChatInboxPage.Field?>.Binding
    let act: (ChatInboxAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: Space.m) {
                PageHeader(kicker: crumbs.map { $0.uppercased() }.joined(separator: " / "), title: "AC Chat",
                           subtitle: content.summary) { EmptyView() }
                HStack(spacing: Space.s) {
                    ShellSegments(options: ChatInboxView.allCases.map { view in
                        (value: view, title: view.title,
                         help: view == .topics ? "Topics: each reply chain on its own"
                                               : "Conversations: everything with one person, in order")
                    }, selection: content.view) { act(.setView($0)) }
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("View")
                        .accessibilityIdentifier("chat-view")
                    Spacer(minLength: 0)
                    if content.scopeOptions.count > 2 {
                        FilterChip(name: "Account and relay", symbol: "person.crop.square",
                                   options: content.scopeOptions.map(\.title),
                                   selection: Binding(get: { content.scopeTitle }, set: { title in
                                       act(.setScope(content.scopeOptions.first { $0.title == title }?.scope))
                                   }))
                            .accessibilityIdentifier("chat-scope")
                    }
                }
                // With nothing to read there is nothing to search. The view choice stays, and is kept.
                ChatSearchField(query: content.query, isFocused: focus, search: { act(.search($0)) },
                                leave: { focus.wrappedValue = .list })
                    .disabled(content.phase == .unavailable)
            }
            .padding(.top, theme.space.pageInset - 6)
            .padding(.horizontal, theme.space.pageInset)
            .padding(.bottom, Space.m)
            rows
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    /// What the list says while the window has no source to read from.
    static let unavailableNote = "Agent Commander can’t read AC Chat messages here yet. Your agents still send and receive them. "
        + "To read one now, ask Codex or Claude."

    private var heading: String {
        content.isSearching ? "Matching \(content.view.title.lowercased())" : content.view.title
    }

    private var rows: some View {
        ScrollViewReader { reader in
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: Space.s) {
                    ShellBandHeading(title: heading, count: content.phase == .loaded ? "\(content.rows.count)" : nil)
                    if content.isSearching, content.unsearched > 0 {
                        Text(content.unsearched == 1
                             ? "Not searched: the text of 1 message, which is kept in a file. Its file name is searched."
                             : "Not searched: the text of \(content.unsearched) messages, which is kept in files. Their file names are searched.")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("chat-unsearched")
                    }
                    state
                    if !content.rows.isEmpty {
                        VStack(spacing: 0) {
                            ForEach(Array(content.rows.enumerated()), id: \.element.id) { index, row in
                                if index > 0 { ThemeRule() }
                                ChatInboxRowView(row: row, view: content.view, isSelected: row.id == content.selectedID,
                                                 isSearching: content.isSearching, now: content.now) {
                                    act(.open(row.id))
                                    focus.wrappedValue = .list
                                }
                                .id(row.id)
                            }
                        }
                        .themePanel()
                    }
                }
                .padding(.horizontal, theme.space.pageInset)
                .padding(.bottom, theme.space.pageInset - 8)
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            // The rows take the keyboard as one list: the arrows move the open row.
            .focusable()
            .focused(focus, equals: .list)
            .onKeyPress(.upArrow) { act(.move(-1)); return .handled }
            .onKeyPress(.downArrow) { act(.move(1)); return .handled }
            .onKeyPress(.escape) {
                guard content.selectedID != nil else { return .ignored }
                act(.close)
                return .handled
            }
            .onChange(of: content.selectedID) { _, next in
                if let next { reader.scrollTo(next) }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel(heading)
            .accessibilityIdentifier("chat-list")
        }
    }

    /// What the list says when it has no rows: reading, failed, nothing yet, or nothing found.
    @ViewBuilder private var state: some View {
        switch content.phase {
        case .loading:
            ShellLoadNote(text: "Reading the messages on this Mac.", lamp: .waiting)
        case .failed(let reason):
            ShellLoadNote(text: reason, lamp: .error).accessibilityIdentifier("chat-failed")
            Button("Read again") { act(.reload) }.buttonStyle(ThemeButtonStyle(compact: true))
        case .unavailable:
            // The live window until a source is connected. It lists nothing and says who can read.
            ShellLoadNote(text: ChatInboxList.unavailableNote).accessibilityIdentifier("chat-unavailable")
        case .loaded:
            if content.isEmpty {
                ShellLoadNote(text: content.scope == nil
                              ? "No messages yet. To start a conversation, ask Codex or Claude to send a message over AC Chat. It shows here once it is sent."
                              : "No messages for \(content.scopeTitle) yet.")
                    .accessibilityIdentifier("chat-empty")
                if content.scope != nil {
                    Button("Show all accounts") { act(.setScope(nil)) }.buttonStyle(ThemeButtonStyle(compact: true))
                }
            } else if content.rows.isEmpty {
                ShellLoadNote(text: "Nothing matches “\(ChatInbox.needle(content.query))” in message text or file names"
                              + (content.scope == nil ? "." : " for \(content.scopeTitle)."))
                    .accessibilityIdentifier("chat-no-results")
                Button("Clear search") { act(.search("")) }.buttonStyle(ThemeButtonStyle(compact: true))
                    .accessibilityIdentifier("chat-clear-search")
            }
        }
    }
}

/// The open topic or conversation: who it is with and where, then every message in the order sent.
struct ChatReader: View {
    @Environment(\.theme) private var theme
    let reading: ChatReading
    let content: ChatInboxContent
    /// The reader covers the list, so its header leads back to it.
    let coversList: Bool
    let act: (ChatInboxAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            ThemeRule()
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 0) {
                    if case .joined(let count) = reading.kind {
                        Text("\(count) topics joined, in the order the messages were sent. Each message still says what it replies to.")
                            .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, Space.m)
                            .accessibilityIdentifier("chat-joined-note")
                    }
                    ForEach(Array(reading.entries.enumerated()), id: \.element.id) { index, entry in
                        if index > 0, case .message = entry, case .message = reading.entries[index - 1] { ThemeRule() }
                        switch entry {
                        case .topic(_, let title): ChatTopicMarker(title: title)
                        case .missingParent(_, let ref): ChatMissingParentRow(ref: ref)
                        case .gap(let gap): ChatGapRow(gap: gap)
                        case .message(let line):
                            ChatMessageView(line: line, query: content.query, openAttachment: content.openAttachment) {
                                act(.toggleAttachment($0))
                            }
                        }
                    }
                }
                .padding(.horizontal, theme.space.pageInset)
                .padding(.bottom, Space.l)
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            footer
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(spokenTitle)
        .accessibilityIdentifier("chat-reader")
    }

    private var spokenTitle: String {
        switch reading.kind {
        case .topic: "Topic: \(reading.title)"
        case .joined(let count): "\(count) joined topics, starting with \(reading.title)"
        case .conversation: "Conversation with \(reading.title)"
        }
    }

    private var subtitle: String {
        let place = "\(reading.scopeName), as \(reading.ownHandle)"
        switch reading.kind {
        case .topic, .joined: return "with \(reading.peer.handle) in \(place)"
        case .conversation(let topics): return "\(place), \(topics == 1 ? "1 topic" : "\(topics) topics")"
        }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: Space.m) {
            if coversList {
                Button { act(.close) } label: { Label("AC Chat", systemImage: "chevron.left") }
                    .buttonStyle(ThemeButtonStyle(compact: true))
                    .keyboardShortcut(.cancelAction)
                    .accessibilityLabel("Back to the list")
                    .accessibilityIdentifier("chat-back")
            }
            MultiplayerSwatch(color: MultiplayerTheme.swatch(for: reading.peer.scope.relay))
            MultiplayerAvatar(image: nil, name: reading.peer.handle, size: theme.space.rowIcon)
            VStack(alignment: .leading, spacing: 2) {
                Text(reading.title).themeType(theme.type.title).foregroundStyle(.theme(\.color.foreground))
                    .lineLimit(1).truncationMode(.tail).accessibilityAddTraits(.isHeader)
                Text(subtitle).themeType(theme.type.fingerprint).foregroundStyle(.theme(\.color.secondary))
                    .lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: Space.s)
            if content.view == .topics { joinControls }
            if !coversList {
                SymbolButton(symbol: "xmark", label: "Close \(reading.title)", size: 10) { act(.close) }
                    .foregroundStyle(.theme(\.color.secondary))
                    .accessibilityIdentifier("chat-close")
            }
        }
        .padding(.horizontal, theme.space.pageInset)
        .frame(minHeight: theme.space.tabHeight + Space.l)
    }

    /// Join another topic of the same person, account and relay to this one, or take the join apart.
    @ViewBuilder private var joinControls: some View {
        let where_ = "\(reading.peer.handle) in \(reading.scopeName)"
        if case .joined = reading.kind {
            Button("Separate") { act(.separate) }
                .buttonStyle(ThemeButtonStyle(compact: true))
                .help("Show these topics on their own again")
                .accessibilityIdentifier("chat-separate")
        }
        Menu {
            Section("Topics with \(where_)") {
                ForEach(content.joinCandidates) { candidate in
                    Button("\(candidate.title) (\(candidate.messageCount == 1 ? "1 message" : "\(candidate.messageCount) messages"), \(ChatClock.day(candidate.last)))") {
                        act(.join(candidate.id))
                    }
                }
            }
        } label: {
            Label("Join topic", systemImage: "arrow.triangle.merge")
        }
        .modifier(FilterChipFrame())
        .disabled(content.joinCandidates.isEmpty)
        .help(content.joinCandidates.isEmpty
              ? "No other topic with \(where_). Topics join only for the same person, account and relay."
              : "Read another topic with \(where_) together with this one")
        .accessibilityLabel("Join topic")
        .accessibilityHint(content.joinCandidates.isEmpty
                           ? "No other topic with \(where_)"
                           : "Chooses another topic with \(where_) to read with this one")
        .accessibilityIdentifier("chat-join")
    }

    private var footer: some View {
        VStack(spacing: 0) {
            ThemeRule()
            HStack(spacing: Space.s) {
                Text("Reading only. Your agents send and reply from Codex or Claude.")
                    .themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary))
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Space.s)
                Text(reading.messageCount == 1 ? "1 message" : "\(reading.messageCount) messages")
                    .themeType(theme.type.fingerprint).monospacedDigit().foregroundStyle(.theme(\.color.secondary))
            }
            .padding(.horizontal, theme.space.pageInset)
            .padding(.vertical, Space.s)
            .background(theme.surface.footerFill.color)
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("chat-reader-footer")
    }
}

// MARK: - Page

/// AC Chat, the page of the rail's Inbox: the list beside the open topic or conversation. In a
/// canvas too narrow for both, the reader covers the list and its header leads back. The page owns
/// nothing but keyboard focus.
struct ChatInboxPage: View {
    enum Field: Hashable { case search, list }

    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let content: ChatInboxContent
    var crumbs: [String] = [ChatPlace.title]
    let act: (ChatInboxAction) -> Void
    @FocusState private var focus: Field?

    var body: some View {
        GeometryReader { geometry in
            let beside = geometry.size.width >= ChatLayout.listWidth + ChatLayout.readerMinimum
            let covers = !beside && content.reading != nil
            HStack(spacing: 0) {
                ChatInboxList(content: content, crumbs: crumbs, focus: $focus, act: act)
                    .frame(width: beside ? ChatLayout.listWidth : nil)
                    .disabled(covers)
                    .accessibilityHidden(covers)
                if beside {
                    ThemeRule(vertical: true)
                    reader(coversList: false)
                }
            }
            .overlay {
                if covers {
                    reader(coversList: true)
                        .background(theme.color.window.color)
                        .transition(.opacity)
                }
            }
            .animation(theme.motion.animation(theme.motion.standard), value: covers)
        }
        .background { keys }
        .accessibilityIdentifier("chat-inbox")
    }

    @ViewBuilder private func reader(coversList: Bool) -> some View {
        if let reading = content.reading {
            ChatReader(reading: reading, content: content, coversList: coversList, act: act)
                .id(reading.id)
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(x: theme.motion.travel)))
        } else {
            VStack(alignment: .leading, spacing: 0) {
                ShellNote(text: content.phase == .unavailable
                          ? "A \(content.view.noun) opens here once Agent Commander can read AC Chat messages."
                          : content.view == .topics
                          ? "Choose a topic to read its messages. The arrow keys move through the list."
                          : "Choose a conversation to read everything with that person. The arrow keys move through the list.")
                    .themePanel()
                    .frame(maxWidth: ChatLayout.measure, alignment: .leading)
                    .accessibilityIdentifier("chat-reader-empty")
            }
            .padding(theme.space.pageInset)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    /// ⌘F goes to the search box from anywhere on the page.
    private var keys: some View {
        Button("Search messages") { focus = .search }
            .keyboardShortcut("f", modifiers: .command)
            .opacity(0).frame(width: 0, height: 0).accessibilityHidden(true)
    }
}
