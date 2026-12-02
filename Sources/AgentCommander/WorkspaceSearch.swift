import AppKit
import OSLog
import SwiftUI

/// The gallery and the live window use the same Search workspace toolbar label.
struct WorkspaceSearchLabel: View {
    var body: some View {
        HStack(spacing: 9) {
            Image(systemName: "magnifyingglass").font(.system(size: 11))
            Text("Search workspace").font(.system(size: 12))
            KeyCap(keys: CockpitShortcuts.searchChord)
        }
        .foregroundStyle(Color(hex: 0xE0E1EA))
        .padding(.horizontal, 6)
    }
}

struct WorkspaceSearchControl: View {
    let providers: [ContributedSearchProvider]
    let host: ContributionHost
    let openRequest: Int
    let theme: Theme

    @State private var session = WorkspaceSearchSession()
    @State private var isOpen = false
    @State private var restoreFocus = false
    @FocusState private var buttonFocused: Bool
    /// Asks AppKit whether the button really has the keyboard.
    @State private var keyboard = WorkspaceSearchKeyboard()

    var body: some View {
        Button(action: toggle) {
            WorkspaceSearchLabel()
                .background(theme.color.selection.color.opacity(isOpen ? 1 : 0), in: theme.controlShape)
                .background { WorkspaceSearchAnchor(keyboard: keyboard) }
        }
        .focusable(true, interactions: [.activate, .edit])
        .focused($buttonFocused)
        .onKeyPress(keys: [.space, .return], phases: .down) { _ in
            toggle()
            return .handled
        }
        .onKeyPress(.escape) {
            guard isOpen else { return .ignored }
            dismissToButton()
            return .handled
        }
        .accessibilityLabel("Search workspace")
        .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
        .accessibilityIdentifier("workspace-search")
        .popover(isPresented: $isOpen, arrowEdge: .bottom) {
            ContributedSearchPanel(providers: providers, host: host, session: session, focusRequest: openRequest,
                                   dismiss: dismissToButton, openResult: { isOpen = false })
                .padding(.vertical, Space.m)
                .padding(.horizontal, 14)
                .frame(width: 434, alignment: .leading)
                .background(ThemeRole.panelFill)
                .environment(\.theme, theme)
                .onDisappear {
                    guard !isOpen else { return }
                    session.cancelSearch()
                    WorkspaceSearchKeyboard.log.debug("panel gone: return=\(restoreFocus, privacy: .public) \(keyboard.state(focused: buttonFocused), privacy: .public)")
                    guard restoreFocus else { return }
                    restoreFocus = false
                    returnToButton()
                }
        }
        .onChange(of: providers, initial: true) { _, providers in session.updateProviders(providers) }
        .onChange(of: openRequest) { _, _ in isOpen = true }
    }

    private func toggle() {
        if isOpen {
            dismissToButton()
        } else {
            isOpen = true
        }
    }

    private func dismissToButton() {
        restoreFocus = true
        isOpen = false
    }

    /// Returns the keyboard to the button after the popover has gone, and never once the person
    /// has pressed a key or the mouse, reopened search, or started typing (`WindowFocusReturn`).
    ///
    /// The focus state alone does not say the button has the keyboard. Each toolbar item is drawn
    /// in a view of its own. With the system's keyboard navigation on, the window that gets the
    /// keyboard back gives it to the first of them, Collapse navigation, and the button's focus
    /// state can still read true. So AppKit is asked who has the keyboard, and the button's own
    /// view is asked to take it (`WorkspaceSearchKeyboard`).
    private func returnToButton() {
        let focused = $buttonFocused
        let keyboard = self.keyboard
        let log = WorkspaceSearchKeyboard.log
        Task { @MainActor in
            guard !isOpen else { return }
            focused.wrappedValue = true
            let button = WindowFocusTarget(plugin: "", key: "workspace-search")
            let watch = WindowFocusPressWatch(followsKeyWindow: false)
            defer { watch.stop() }
            await WindowFocusReturn.run(
                to: button,
                leaf: {
                    log.debug("return check: \(keyboard.state(focused: focused.wrappedValue), privacy: .public)")
                    return keyboard.holds(focused: focused.wrappedValue) ? button : nil
                },
                set: { _ in
                    if focused.wrappedValue {
                        let took = keyboard.take()
                        log.debug("return take: native=\(took, privacy: .public) \(keyboard.state(focused: true), privacy: .public)")
                    } else {
                        focused.wrappedValue = true
                        log.debug("return take: focus state")
                    }
                },
                automatic: { _ in false }, personActed: { watch.personActed },
                blocked: { isOpen || WindowFocusReturn.textHasKeyboard })
            log.debug("return ended: acted=\(watch.personActed, privacy: .public) \(keyboard.state(focused: focused.wrappedValue), privacy: .public)")
        }
    }
}

/// Whether the Search workspace button has the keyboard, as AppKit sees it. SwiftUI draws each
/// toolbar item in a hosting view of its own, and the button is the one control in its view that
/// takes the keyboard. So the button has the keyboard when that view, or a view inside it, is the
/// window's first responder.
///
/// AppKit is asked only while the system's keyboard navigation is on. With it off no other
/// toolbar control takes the keyboard, and the focus state is the whole answer.
@MainActor
final class WorkspaceSearchKeyboard {
    static let log = Logger(subsystem: Bundle.main.bundleIdentifier ?? "AgentCommander", category: "search-focus")

    /// A view inside the button's label.
    weak var anchor: NSView?

    /// The hosting view that draws the button's toolbar item.
    private var host: NSView? {
        var view = anchor?.superview
        while let candidate = view {
            if NSStringFromClass(type(of: candidate)).contains("HostingView") { return candidate }
            view = candidate.superview
        }
        return nil
    }

    /// True when the first responder is the button's view or inside it. Nil when that cannot be
    /// told: the button is not in a window, or its item's view was not found.
    private var isFirstResponder: Bool? {
        guard let host, let window = host.window else { return nil }
        guard let responder = window.firstResponder as? NSView else { return false }
        return responder.isDescendant(of: host)
    }

    /// `focused` is the button's focus state.
    func holds(focused: Bool) -> Bool {
        guard focused else { return false }
        guard NSApp?.isFullKeyboardAccessEnabled == true else { return true }
        return isFirstResponder ?? true
    }

    /// Asks the button's view to take the keyboard. For when the focus state already names the
    /// button and another view has the keyboard, so setting the focus state again changes nothing.
    @discardableResult func take() -> Bool {
        guard let host, let window = host.window, host.acceptsFirstResponder else { return false }
        return window.makeFirstResponder(host)
    }

    /// One line for the log: what the focus state says and what AppKit has.
    func state(focused: Bool) -> String {
        let window = anchor?.window
        let responder = window?.firstResponder
        let key = NSApp?.keyWindow
        return [
            "focusState=\(focused)",
            "navigation=\(NSApp?.isFullKeyboardAccessEnabled == true)",
            "host=\(host.map { NSStringFromClass(type(of: $0)) } ?? "none")",
            "hostAccepts=\(host?.acceptsFirstResponder == true)",
            "inHost=\(isFirstResponder.map { String($0) } ?? "unknown")",
            "responder=\(responder.map { NSStringFromClass(type(of: $0)) } ?? "none")",
            "responderIsWindow=\(responder === window)",
            "windowIsKey=\(window?.isKeyWindow == true)",
            "keyWindow=\(key.map { NSStringFromClass(type(of: $0)) } ?? "none")",
        ].joined(separator: " ")
    }
}

/// Puts a view inside the button's label, so `WorkspaceSearchKeyboard` can find the button's
/// window and toolbar item. It draws nothing and takes no click.
private struct WorkspaceSearchAnchor: NSViewRepresentable {
    let keyboard: WorkspaceSearchKeyboard

    final class Anchor: NSView {
        override func hitTest(_ point: NSPoint) -> NSView? { nil }
    }

    func makeNSView(context: Context) -> Anchor {
        let view = Anchor()
        keyboard.anchor = view
        return view
    }

    func updateNSView(_ view: Anchor, context: Context) { keyboard.anchor = view }
}

/// The toolbar keeps its draft and current provider while its popover is dismissed. Results
/// belong to the exact draft and provider that requested them.
@Observable @MainActor
final class WorkspaceSearchSession {
    enum Notice: Equatable {
        case empty
        case failed(ContributionHost.SendFailure)
    }

    private(set) var provider: ContributedSearchProvider?
    var query: String {
        didSet { if query != oldValue { clearResults() } }
    }
    private(set) var results: [ContributedSearchResult]
    private(set) var notice: Notice?
    private(set) var searchTask: Task<Void, Never>?
    @ObservationIgnored private var isOpeningResult = false

    init(provider: ContributedSearchProvider? = nil, query: String = "", results: [ContributedSearchResult] = []) {
        self.provider = provider
        self.query = query
        self.results = results
    }

    func updateProviders(_ providers: [ContributedSearchProvider]) {
        select(providers.first { $0.id == provider?.id } ?? providers.first)
    }

    func select(_ provider: ContributedSearchProvider?) {
        guard self.provider != provider else { return }
        self.provider = provider
        clearResults()
    }

    var canSearch: Bool {
        provider != nil && searchTask == nil && ContributedText.line(query, limit: ContributedLimits.query) != nil
    }

    func search(using host: ContributionHost?) {
        guard let provider, let host, canSearch else { return }
        results = []
        notice = nil
        searchTask = Task { [weak self, query] in
            guard !Task.isCancelled else { return }
            let answer = await host.search(provider, query: query)
            guard !Task.isCancelled, let self else { return }
            switch answer {
            case .success(let found):
                results = found
                notice = found.isEmpty ? .empty : nil
            case .failure(let failure):
                notice = .failed(failure)
            }
            searchTask = nil
        }
    }

    func open(_ result: ContributedSearchResult, from provider: ContributedSearchProvider, using host: ContributionHost?,
              dismiss: () -> Void) async {
        guard self.provider == provider, let host, results.contains(result), !isOpeningResult else { return }
        isOpeningResult = true
        defer { isOpeningResult = false }
        dismiss()
        await host.open(provider.handler, item: result.item)
    }

    func cancelSearch() {
        searchTask?.cancel()
        searchTask = nil
    }

    private func clearResults() {
        cancelSearch()
        results = []
        notice = nil
    }
}
