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
    /// Finds the native view that takes the keyboard for the button.
    @State private var keyboard = WorkspaceSearchKeyboard()

    var body: some View {
        // The button draws the control and takes the click. The native target laid over it is the
        // one keyboard stop and the one accessibility button (`WorkspaceSearchTarget`).
        Button(action: toggle) {
            WorkspaceSearchLabel()
                .background(theme.color.selection.color.opacity(isOpen ? 1 : 0), in: theme.controlShape)
        }
        .focusable(false)
        .accessibilityHidden(true)
        .overlay {
            WorkspaceSearchTarget(keyboard: keyboard, isOpen: isOpen, cornerRadius: theme.controlShape.cornerSize.width,
                                  toggle: toggle, cancel: cancel)
                .allowsHitTesting(false)
        }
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

    /// Escape on the button closes an open panel. False when it is closed, so the key goes on.
    private func cancel() -> Bool {
        guard isOpen else { return false }
        dismissToButton()
        return true
    }

    private func dismissToButton() {
        restoreFocus = true
        isOpen = false
    }

    /// Returns the keyboard to the button after the popover has gone, and never once the person
    /// has pressed a key or the mouse, reopened search, or started typing (`WindowFocusReturn`).
    ///
    /// The window that gets the keyboard back can give it to the first toolbar control, Collapse
    /// navigation. So the button's native target is asked to take it, and AppKit is asked whether
    /// it holds it.
    private func returnToButton() {
        let keyboard = self.keyboard
        Task { @MainActor in
            guard !isOpen else { return }
            let button = WindowFocusTarget(plugin: "", key: "workspace-search")
            let watch = WindowFocusPressWatch(followsKeyWindow: false)
            defer { watch.stop() }
            await WindowFocusReturn.run(
                to: button,
                leaf: { keyboard.holds ? button : nil },
                set: { _ in keyboard.take() },
                automatic: { _ in false }, personActed: { watch.personActed },
                blocked: { isOpen || WindowFocusReturn.textHasKeyboard })
            // Diagnostic for the native check of #536. Remove once the return is verified.
            WorkspaceSearchKeyboard.log.debug("return ended: \(keyboard.state, privacy: .public) acted=\(watch.personActed, privacy: .public)")
        }
    }
}

/// Finds the Search workspace button's native target, to ask whether it has the keyboard and to
/// give it the keyboard.
@MainActor
final class WorkspaceSearchKeyboard {
    static let log = Logger(subsystem: Bundle.main.bundleIdentifier ?? "AgentCommander", category: "search-focus")

    weak var target: NSView?

    /// True when the target is its window's first responder.
    var holds: Bool {
        guard let target else { return false }
        return target.window?.firstResponder === target
    }

    /// True when the target took the keyboard.
    @discardableResult func take() -> Bool {
        guard let target, let window = target.window else { return false }
        return window.makeFirstResponder(target)
    }

    /// One line for the log: what AppKit has.
    var state: String {
        let window = target?.window
        let responder = window?.firstResponder.map { NSStringFromClass(type(of: $0)) } ?? "none"
        return "holds=\(holds) target=\(target != nil) windowIsKey=\(window?.isKeyWindow == true) responder=\(responder)"
    }
}

/// The Search workspace button's keyboard stop and accessibility button, as a native view laid
/// over the SwiftUI button. The SwiftUI button still draws the control and takes the click: this
/// view takes no click.
///
/// A SwiftUI button in a toolbar item gives AppKit no view that can be asked to take the keyboard,
/// so the keyboard could not be returned to it once the popover closed (#536). This view is a
/// first responder of its own. It is a Tab stop whether or not the system's keyboard navigation is
/// on, as the button was. It draws the system focus ring in the control's shape.
struct WorkspaceSearchTarget: NSViewRepresentable {
    let keyboard: WorkspaceSearchKeyboard
    let isOpen: Bool
    let cornerRadius: CGFloat
    let toggle: () -> Void
    /// Closes the open panel and returns true. False when it is closed, so Escape goes on.
    let cancel: () -> Bool

    final class Target: NSView {
        var toggle: () -> Void = {}
        var cancel: () -> Bool = { false }
        var isOpen = false
        var cornerRadius: CGFloat = 0 {
            didSet { if cornerRadius != oldValue { noteFocusRingMaskChanged() } }
        }

        override var acceptsFirstResponder: Bool { true }
        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override var focusRingMaskBounds: NSRect { bounds }

        override func drawFocusRingMask() {
            let radius = min(cornerRadius, bounds.height / 2, bounds.width / 2)
            NSBezierPath(roundedRect: bounds, xRadius: radius, yRadius: radius).fill()
        }

        override func keyDown(with event: NSEvent) {
            let chord: NSEvent.ModifierFlags = [.shift, .control, .option, .command]
            guard event.modifierFlags.intersection(chord).isEmpty else { return super.keyDown(with: event) }
            switch event.keyCode {
            case 36, 76, 49:
                // Return, Enter and Space toggle once: a held key does not toggle again.
                if !event.isARepeat { toggle() }
            case 53:
                if !cancel() { super.keyDown(with: event) }
            default:
                super.keyDown(with: event)
            }
        }

        override func isAccessibilityElement() -> Bool { true }
        override func accessibilityRole() -> NSAccessibility.Role? { .button }
        override func accessibilityLabel() -> String? { "Search workspace" }
        override func accessibilityValue() -> Any? { isOpen ? "Expanded" : "Collapsed" }
        override func accessibilityIdentifier() -> String { "workspace-search" }
        override func isAccessibilityFocused() -> Bool { window?.firstResponder === self }

        override func setAccessibilityFocused(_ focused: Bool) {
            if focused { window?.makeFirstResponder(self) }
        }

        override func accessibilityPerformPress() -> Bool {
            toggle()
            return true
        }
    }

    func makeNSView(context: Context) -> Target {
        let view = Target()
        updateNSView(view, context: context)
        return view
    }

    func updateNSView(_ view: Target, context: Context) {
        view.toggle = toggle
        view.cancel = cancel
        view.isOpen = isOpen
        view.cornerRadius = cornerRadius
        keyboard.target = view
    }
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
