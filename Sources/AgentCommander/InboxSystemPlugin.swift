import SwiftUI

// ATOMIC LEVEL: Values and the live page host (the Inbox system plugin, issue #400).
// What Inbox contributes to the main window, in one place: its mode on the rail with the one
// Inbox place, the page that draws the AC Chat inbox there, and the mode's key. The shell reaches
// all of it through the contribution registry (ShellContributions.swift, ShellPages.swift,
// CockpitShortcuts.swift).
//
//   ChatPlace            the place's and the mode's ID, and the values both the live window and
//                        the design preview list
//   InboxSystemPlugin    the mode, the page and the key
//   LiveChatInboxPage    the page bound to a model of its own
//
// The seam to a backend is `ShellContext.chatSource`, one `ChatInboxSource`. The live window has
// none yet, so the page says the inbox can't be read and lists nothing. Nothing here seeds a
// message, and nothing here reads a mailbox, a file or a relay.

enum ChatPlace {
    /// The Inbox mode and its one place share the ID.
    static let inbox = "inbox"
    static let title = "Inbox"
    static let symbol = "envelope"

    /// The place as the rail's context list and a list sidebar draw it: an envelope and "Inbox".
    static func place(isDetail: Bool = true) -> CommanderPlace {
        CommanderPlace(id: inbox, title: title, mark: .symbol(symbol), isDetail: isDetail)
    }

    /// The mode: an envelope cell on the rail, named "Inbox" for its tooltip and for VoiceOver.
    static let mode = CommanderMode(id: inbox, title: title, symbol: symbol, sections: [
        CommanderPlaceGroup(id: inbox, title: title, placeIDs: [inbox])
    ])
}

struct InboxSystemPlugin: CommanderSystemPlugin {
    let id = "commander.inbox"
    let name = ChatPlace.title

    /// After Plugins, so every mode above keeps its cell and its key. Settings stays at the foot.
    func navigation(_ state: ShellNavigationState) -> NavigationContribution {
        NavigationContribution(mode: ChatPlace.mode, order: 650, places: [ChatPlace.place()])
    }

    // MARK: Pages

    /// The page starts again when a source arrives or leaves, so it never shows one source's
    /// messages under another's state.
    var pages: [PageContribution] {
        [PageContribution("\(id).chat", places: [ChatPlace.inbox]) { context in
            AnyView(LiveChatInboxPage(crumbs: context.crumbs, source: context.shell.chatSource)
                .id(context.shell.chatSource != nil))
        }]
    }

    // MARK: Commands

    var commands: [CockpitShortcut] { [.mode(6, name)] }
}

/// The AC Chat inbox in the live window. It owns a model for as long as the page is showing. The
/// last-used view and the joins are kept in the app's defaults, so each visit opens the view the
/// last one left: Topics on the first.
struct LiveChatInboxPage: View {
    let crumbs: [String]
    @State private var model: ChatInboxModel

    init(crumbs: [String], source: (any ChatInboxSource)?, defaults: UserDefaults = .standard) {
        self.crumbs = crumbs
        _model = State(wrappedValue: ChatInboxModel(source: source, defaults: defaults))
    }

    var body: some View {
        ChatInboxPage(content: model.content, crumbs: crumbs) { model.apply($0) }
            .task {
                guard model.phase == .loading else { return }
                await model.load()
            }
    }
}
