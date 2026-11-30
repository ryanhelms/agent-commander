import SwiftUI

// ATOMIC LEVEL: Molecules and a template (one item reviewed in place).
// What a page other than Needs you needs to open one of its items where it is listed, as the
// Needs you review does (DESIGN.md, "Needs you review" and "Reviewing a request"). The values are
// Needs you's own and are not repeated: `NeedsYouReviewState` says which item is open and how it
// is shown, `NeedsYouReviewLayout` says whether it fits beside the list, `NeedsYouRowReturn` says
// when to ask for focus again, and `NeedsYouReview` draws the open item. Every component here
// takes values and emits one targeted action.
//
//   ReviewRowOpening     makes a row's one button the way into its item (molecule)
//   ReviewRowReturn      sends the keyboard and VoiceOver back to a row once its review closes
//   ReviewDetailLayout   a page with its open item beside a compact list, or over the page (template)

/// What makes a row's one button the way into its item: it takes keyboard focus whether or not the
/// system's keyboard navigation is on, so a closed review can hand focus back to it; Space and
/// Return open it; VoiceOver reads the row as one element; its menu copies the item's link.
struct ReviewRowOpening: ViewModifier {
    /// The item's ID, as the page's review state keys it.
    let id: String
    let spoken: String
    let identifier: String
    var isSelected = false
    var help = "Review this request"
    var copyTitle = "Copy Link"
    let focus: NeedsYouRowFocus?
    let open: () -> Void
    var copyLink: (() -> Void)? = nil

    func body(content: Content) -> some View {
        let row = content
            .help(help)
            .contextMenu {
                if let copyLink { Button(copyTitle, action: copyLink) }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(spoken)
            .accessibilityHint(isSelected ? "Shown in the review" : "Opens the review, where it is answered")
            .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
            .accessibilityAction { open() }
            .accessibilityIdentifier(identifier)
        if let focus {
            row
                // A plain button takes the keyboard only while the system's keyboard navigation is
                // on. This makes the row a focus target always, so `focused` can be set on it.
                .focusable(true, interactions: [.activate, .edit])
                .focused(focus.keyboard, equals: id)
                .accessibilityFocused(focus.voiceOver, equals: id)
                // Opening the same item twice changes nothing, so the button's own key handling
                // and this one can both run.
                .onKeyPress(keys: [.space, .return]) { _ in
                    open()
                    return .handled
                }
        } else {
            row
        }
    }
}

/// Sends keyboard and VoiceOver focus back to a row after its review closed, on the list that owns
/// the rows' focus. It asks, reads the outcome back and asks again on Needs you's own schedule
/// (`NeedsYouList.returnDelays`, `NeedsYouRowReturn`), and stops when the row holds focus, the
/// person has acted, the row has left or an item opens. A passive update never moves the keyboard:
/// only a new `returnTo` starts a return.
struct ReviewRowReturn: ViewModifier {
    /// The row to return to. Its token changes with each close.
    let returnTo: NeedsYouReviewState.Return?
    /// The rows in the order shown.
    let rows: [String]
    /// The open item. Opening one ends a return.
    let selectedID: String?
    let focus: NeedsYouRowFocus
    @State private var returning: NeedsYouRowReturn?

    func body(content: Content) -> some View {
        content
            .onChange(of: returnTo) { _, target in
                // The same row when it is still listed, otherwise the first row.
                guard let target, let row = rows.contains(target.id) ? target.id : rows.first else {
                    returning = nil
                    return
                }
                let first = NeedsYouRowReturn(row: row, token: target.token)
                returning = first
                Task { @MainActor in
                    try? await Task.sleep(for: NeedsYouList.returnDelays[0])
                    if returning == first { ask(first) }
                }
            }
            // This runs in the SwiftUI update that carried a request, so what is read back after it
            // is SwiftUI's answer to that request and never the request itself.
            .onChange(of: returning) { _, asked in
                guard let asked, asked.askedAt != nil else { return }
                guard asked.attempt + 1 < NeedsYouList.returnDelays.count else {
                    returning = nil
                    return
                }
                Task { @MainActor in
                    try? await Task.sleep(for: NeedsYouList.returnDelays[asked.attempt + 1])
                    guard returning == asked else { return }
                    let next = asked.next(focused: focus.keyboard.wrappedValue, listed: rows, lastPress: NeedsYouRowReturn.lastPress())
                    returning = next
                    if let next { ask(next) }
                }
            }
            .onChange(of: selectedID) { _, open in
                if open != nil { returning = nil }
            }
    }

    /// Asks for focus on the return's row, unless the person has put the keyboard on another row.
    private func ask(_ next: NeedsYouRowReturn) {
        guard focus.keyboard.wrappedValue == nil || focus.keyboard.wrappedValue == next.row else {
            returning = nil
            return
        }
        returning = next.asked(at: ProcessInfo.processInfo.systemUptime)
        focus.keyboard.wrappedValue = next.row
        focus.voiceOver.wrappedValue = next.row
    }
}

/// A page with one of its items open in place. The page stays where it is, at its own scroll
/// position, under the open item: closing returns to the same row without a scroll.
///   beside   a compact list in Needs you's 372 pt column, a hairline, then the item
///   full     the item over the page
/// `mode` is the open item's chosen mode, nil while none is open. Below the width where both
/// columns fit the full view shows whatever was chosen, and `detail` is told the choice is not
/// offered.
struct ReviewDetailLayout<Page: View, List: View, Detail: View>: View {
    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let mode: NeedsYouReviewMode?
    @ViewBuilder var page: Page
    /// The page's items as compact rows, for the column beside the open item.
    @ViewBuilder var list: List
    /// The open item, given how it is shown and whether "Beside" is offered.
    @ViewBuilder var detail: (_ shown: NeedsYouReviewMode, _ offersAside: Bool) -> Detail
    /// The canvas's width. Nil until the first layout, which reads as wide enough for both.
    @State private var width: CGFloat?

    var body: some View {
        let fits = width.map(NeedsYouReviewLayout.fitsAside(width:)) ?? true
        let shown = mode.map { $0 == .aside && fits ? NeedsYouReviewMode.aside : .full }
        page
            // The page is measured, not wrapped: it keeps the least width it asks the window for.
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            .opacity(shown == .aside ? 0 : 1)
            .disabled(shown != nil)
            .accessibilityHidden(shown != nil)
            .overlay {
                if shown == .aside {
                    HStack(spacing: 0) {
                        list.frame(width: NeedsYouReviewLayout.listWidth)
                        ThemeRule(vertical: true)
                        detail(.aside, true)
                            .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(x: theme.motion.travel)))
                    }
                } else if shown == .full {
                    detail(.full, fits).transition(.opacity)
                }
            }
            .animation(theme.motion.animation(theme.motion.standard), value: shown)
    }
}
