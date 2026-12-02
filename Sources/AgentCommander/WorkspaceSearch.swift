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

    var body: some View {
        Button(action: toggle) {
            WorkspaceSearchLabel()
                .background(theme.color.selection.color.opacity(isOpen ? 1 : 0), in: theme.controlShape)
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

    /// Returns the keyboard to the button after the popover has gone. The window that gets the
    /// keyboard back can give it to a control of its own choosing after the first attempt: with
    /// the system's keyboard navigation on, the first control in the toolbar. So the button is
    /// asked for again while it does not hold the keyboard, and never once the person has pressed
    /// a key or the mouse, reopened search, or started typing (`WindowFocusReturn`).
    private func returnToButton() {
        let focused = $buttonFocused
        Task { @MainActor in
            guard !isOpen else { return }
            focused.wrappedValue = true
            let button = WindowFocusTarget(plugin: "", key: "workspace-search")
            let watch = WindowFocusPressWatch(followsKeyWindow: false)
            defer { watch.stop() }
            await WindowFocusReturn.run(to: button, leaf: { focused.wrappedValue ? button : nil },
                                        set: { _ in focused.wrappedValue = true },
                                        automatic: { _ in false }, personActed: { watch.personActed },
                                        blocked: { isOpen || WindowFocusReturn.textHasKeyboard })
        }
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
