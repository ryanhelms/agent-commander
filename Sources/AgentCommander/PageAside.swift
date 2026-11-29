import AppKit
import SwiftUI

// ATOMIC LEVEL: Template (a page's trailing aside).
// What a page opens beside itself on demand: a card, a server, a form. The aside lies over the
// trailing edge of the page at every window width. The page under it keeps its full width, its
// layout and its scroll position, and the aside scrolls on its own.
//
// Each aside has a width key. The person resizes it by dragging its leading edge, with the arrow
// keys while the edge has focus, or with VoiceOver's adjust actions. The width they choose is kept
// per key across navigation and relaunch. A window too narrow for it shows it narrower, and never
// writes that narrower width back.
//
//   PageAsideWidth   the stored, shown and resized widths (value)
//   PageAsidePanel   the aside: its resize edge, then its content in its own scroll view (template)
//   pageAside(...)   presents one aside over the page (modifier)
//   pageAsideHost()  the place a page draws its asides: over its scroll view (modifier)
//   pageAsideOpener  the button that opens an aside; it takes the keyboard back on close (modifier)
//
// A band inside a page's scroll view calls `pageAside` where it is. `WorkspacePage` is a host, so
// the aside is drawn over the page's whole visible area, not inside the scrolled column. Outside a
// host, `pageAside` draws the aside over the view it modifies.

/// The widths of an aside. Pure functions, so they are tested without a window.
enum PageAsideWidth {
    /// The aside's width before the person chooses one: the network inspector's.
    static let standard: CGFloat = NetworkLayout.inspectorWidth
    /// The least width a person can drag an aside to: room for a tray organism and its footer.
    static let minimum: CGFloat = 340
    /// The most width a person can drag an aside to.
    static let maximum: CGFloat = 880
    /// The least of the page that stays visible beside the aside, so the page can still be read
    /// and clicked.
    static let pageReveal: CGFloat = 96
    /// How far one arrow press or one VoiceOver adjustment moves the edge.
    static let step: CGFloat = 24

    /// The key a width is kept under in user defaults.
    static func defaultsKey(_ widthKey: String) -> String { "pageAside.width.\(widthKey)" }

    /// The width a person may choose: within the aside's own limits.
    static func chosen(_ width: CGFloat) -> CGFloat { min(max(width, minimum), maximum) }

    /// The most the aside can take in a container of `available` points.
    static func room(_ available: CGFloat) -> CGFloat {
        guard available.isFinite, available > 0 else { return maximum }
        return max(available - pageReveal, min(minimum, available))
    }

    /// The width shown: the stored choice (or the standard width when there is none), within the
    /// aside's limits and the room the container has. It never changes what is stored.
    static func shown(stored: Double, available: CGFloat) -> CGFloat {
        let preferred = stored > 0 ? chosen(CGFloat(stored)) : standard
        return min(preferred, room(available))
    }

    /// The width after a drag of `translation` points from `origin`. The edge is the aside's
    /// leading edge, so a drag to the left widens it.
    static func dragged(from origin: CGFloat, by translation: CGFloat, available: CGFloat) -> CGFloat {
        min(chosen(origin - translation), max(minimum, room(available)))
    }

    /// The width to store after a resize from `origin`, or nil when the visible edge didn't move,
    /// so a futile attempt at a window's cap never replaces a larger stored width.
    static func committed(_ width: CGFloat, from origin: CGFloat) -> CGFloat? {
        abs(width - origin) < 0.5 ? nil : width
    }

    /// The width after one step: wider or narrower by `step`, from the width shown.
    static func stepped(from shown: CGFloat, wider: Bool, available: CGFloat) -> CGFloat {
        dragged(from: shown, by: wider ? -step : step, available: available)
    }
}

/// One aside a page shows: its width key and its content.
struct PageAsideItem {
    let widthKey: String
    let label: String
    let content: AnyView
}

struct PageAsideKey: PreferenceKey {
    static var defaultValue: [PageAsideItem] { [] }
    static func reduce(value: inout [PageAsideItem], nextValue: () -> [PageAsideItem]) { value += nextValue() }
}

private struct PageAsideHostedKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    /// A page host above this view draws its asides.
    var pageAsideHosted: Bool {
        get { self[PageAsideHostedKey.self] }
        set { self[PageAsideHostedKey.self] = newValue }
    }
}

/// The aside: a full-height sheet at the trailing edge with a resize edge on its leading side.
/// Its content scrolls on its own, so the page under it keeps its place.
struct PageAsidePanel<Content: View>: View {
    @Environment(\.theme) private var theme
    let widthKey: String
    let label: String
    /// The width of the container the aside lies in.
    let available: CGFloat
    @ViewBuilder var content: Content

    @AppStorage private var stored: Double
    /// The width during a drag, and the width the drag started from.
    @State private var dragging: (origin: CGFloat, width: CGFloat)?
    @FocusState private var edgeFocused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var position = ScrollPosition(edge: .top)
    /// How far the aside is scrolled, and the heights of its window and its content.
    @State private var viewport = PageReveal.Viewport()

    private func reveal(_ frame: CGRect, anchor: UnitPoint?) {
        // After this layout pass, so the content has grown to hold the view.
        DispatchQueue.main.async {
            guard let y = PageReveal.offset(showing: frame, in: viewport, anchor: anchor, margin: Space.m) else { return }
            withAnimation(reduceMotion ? nil : theme.motion.animation(theme.motion.standard)) { position.scrollTo(y: y) }
        }
    }

    init(widthKey: String, label: String, available: CGFloat, @ViewBuilder content: () -> Content) {
        self.widthKey = widthKey
        self.label = label
        self.available = available
        self.content = content()
        _stored = AppStorage(wrappedValue: 0, PageAsideWidth.defaultsKey(widthKey))
    }

    private var shown: CGFloat { PageAsideWidth.shown(stored: stored, available: available) }

    var body: some View {
        let width = dragging?.width ?? shown
        let shadow = theme.surface.panelShadow
        ScrollView(.vertical) {
            content
                .padding(Space.m)
                .frame(maxWidth: .infinity, alignment: .topLeading)
                // A confirmation or form that opens below the aside's fold (`shellRevealed`)
                // scrolls the aside, as `WorkspacePage` does for the page; the page stays put.
                .overlayPreferenceValue(PageRevealKey.self, alignment: .topLeading) { targets in
                    GeometryReader { geometry in
                        ForEach(targets, id: \.id) { target in
                            Color.clear.frame(width: 1, height: 1)
                                .onAppear { reveal(geometry[target.bounds], anchor: target.anchor) }
                        }
                    }
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
                }
                .transformPreference(PageRevealKey.self) { $0 = [] }
        }
        .scrollPosition($position)
        .onScrollGeometryChange(for: PageReveal.Viewport.self) { geometry in
            PageReveal.Viewport(offset: geometry.contentOffset.y + geometry.contentInsets.top,
                                height: geometry.containerSize.height - geometry.contentInsets.top - geometry.contentInsets.bottom,
                                content: geometry.contentSize.height)
        } action: { _, next in viewport = next }
        .scrollBounceBehavior(.basedOnSize)
        .frame(width: width)
        .frame(maxHeight: .infinity)
        .background(theme.color.window.color)
        .overlay(alignment: .leading) { ThemeRule(vertical: true) }
        .overlay(alignment: .leading) { edge(width) }
        .shadow(color: .black.opacity(max(shadow.opacity, 0.18)), radius: max(shadow.radius, 10), x: -2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(label)
        .accessibilityIdentifier("page-aside-\(widthKey)")
    }

    /// The resize edge: dragged, moved with the arrow keys while it has focus, or adjusted.
    private func edge(_ width: CGFloat) -> some View {
        Color.clear
            .frame(width: 8)
            .frame(maxHeight: .infinity)
            .contentShape(Rectangle())
            .overlay {
                if edgeFocused {
                    Rectangle().fill(.theme(\.color.focus)).frame(width: 2).accessibilityHidden(true)
                }
            }
            .offset(x: -4)
            .onHover { inside in
                if inside { NSCursor.resizeLeftRight.push() } else { NSCursor.pop() }
            }
            .gesture(
                DragGesture(minimumDistance: 1, coordinateSpace: .global)
                    .onChanged { value in
                        // A drag starts from the width drawn, not from a stored width this window can't show.
                        let origin = dragging?.origin ?? width
                        dragging = (origin, PageAsideWidth.dragged(from: origin, by: value.translation.width, available: available))
                    }
                    .onEnded { _ in
                        // A drag that couldn't move the edge (a window at its cap) keeps the stored width.
                        if let drag = dragging, let next = PageAsideWidth.committed(drag.width, from: drag.origin) {
                            stored = Double(next)
                        }
                        dragging = nil
                    }
            )
            .focusable()
            .focused($edgeFocused)
            .focusEffectDisabled()
            .onMoveCommand { direction in
                if direction == .left { step(wider: true) }
                if direction == .right { step(wider: false) }
            }
            .help("Drag, or focus and use the arrow keys, to resize")
            .accessibilityElement()
            .accessibilityLabel("\(label) width")
            .accessibilityValue("\(Int(width.rounded())) points")
            .accessibilityAdjustableAction { direction in step(wider: direction == .increment) }
            .accessibilityIdentifier("page-aside-edge-\(widthKey)")
    }

    private func step(wider: Bool) {
        // A step the window's room can't show keeps the stored width.
        if let next = PageAsideWidth.committed(PageAsideWidth.stepped(from: shown, wider: wider, available: available), from: shown) {
            stored = Double(next)
        }
    }
}

/// Which button opened each aside, and the one to hand the keyboard back to when an aside closes.
/// A host owns one; its openers and its asides share it.
@Observable @MainActor
final class PageAsideReturns {
    /// The opener of each aside, by width key: the last one whose aside was shown.
    var openers: [String: String] = [:]
    /// The opener that should take the keyboard now. The token tells one return from the next.
    private(set) var pending: (id: String, token: Int, asked: Date)?
    private var token = 0
    /// How long a return waits for its opener. An opener that isn't drawn by then (the page moved
    /// on, or the row left) never takes the keyboard later.
    static let window: TimeInterval = 2
    /// When the opener asks for the keyboard after its aside closes, and asks again.
    static let delays: [Duration] = [.milliseconds(90), .milliseconds(240), .milliseconds(480), .milliseconds(960)]

    /// The asides shown now, across every stack that shares this value. While one is shown, no
    /// opener takes the keyboard: Server replaced by Add server keeps it in the new aside's place.
    private(set) var shown: Set<String> = []

    /// A stack's asides went from `old` to `new`. Each one that left records a return.
    func changed(from old: [String], to new: [String]) {
        shown.subtract(old)
        shown.formUnion(new)
        for key in old where !new.contains(key) { closed(key) }
    }

    /// A stack left the window with these asides: they're gone, and nothing returns.
    func left(_ keys: [String]) { shown.subtract(keys) }

    func closed(_ widthKey: String) {
        guard let id = openers[widthKey] else { return }
        token += 1
        pending = (id, token, Date())
    }

    /// Whether `id` should still take the keyboard for the return `token`.
    func wants(_ id: String, token: Int) -> Bool {
        guard shown.isEmpty, let pending, pending.id == id, pending.token == token else { return false }
        return Date().timeIntervalSince(pending.asked) < Self.window
    }

    func done(_ token: Int) { if pending?.token == token { pending = nil } }
}

private struct PageAsideReturnsKey: EnvironmentKey {
    static let defaultValue: PageAsideReturns? = nil
}

extension EnvironmentValues {
    var pageAsideReturns: PageAsideReturns? {
        get { self[PageAsideReturnsKey.self] }
        set { self[PageAsideReturnsKey.self] = newValue }
    }
}

/// What makes a button the way into an aside: it takes keyboard focus whether or not the system's
/// keyboard navigation is on, so a closed aside can hand the keyboard back to it; Space and Return
/// open its aside again. Opening twice changes nothing, so the button's own key handling and this
/// one can both run.
private struct PageAsideOpener: ViewModifier {
    @Environment(\.pageAsideReturns) private var returns
    @FocusState private var focused: Bool
    let widthKey: String
    let id: String
    let isOpen: Bool
    let open: () -> Void

    func body(content: Content) -> some View {
        content
            .focusable(true, interactions: [.activate, .edit])
            .focused($focused)
            .onKeyPress(keys: [.space, .return]) { _ in
                open()
                return .handled
            }
            .accessibilityIdentifier(id)
            .onChange(of: isOpen, initial: true) { _, open in
                if open { returns?.openers[widthKey] = id }
            }
            .onChange(of: returns?.pending?.token) { _, token in
                guard let token, let returns, returns.wants(id, token: token) else { return }
                Task { @MainActor in
                    // SwiftUI drops a request while the aside is still leaving, or while the button
                    // is still turned off (Add server is, while its form is open). So the request is
                    // made after the aside's update and asked again until the button holds it.
                    for delay in PageAsideReturns.delays {
                        try? await Task.sleep(for: delay)
                        guard returns.wants(id, token: token) else { return }
                        if focused { break }
                        focused = true
                    }
                    returns.done(token)
                }
            }
    }
}

/// The asides a host draws, over its trailing edge, sliding in from it.
struct PageAsideStack: View {
    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let items: [PageAsideItem]
    var returns: PageAsideReturns? = nil

    var body: some View {
        GeometryReader { geometry in
            ZStack(alignment: .trailing) {
                ForEach(items, id: \.widthKey) { item in
                    PageAsidePanel(widthKey: item.widthKey, label: item.label, available: geometry.size.width) {
                        item.content
                    }
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing))
                }
            }
            .frame(width: geometry.size.width, height: geometry.size.height, alignment: .trailing)
            .animation(reduceMotion ? nil : theme.motion.animation(theme.motion.standard), value: items.map(\.widthKey))
        }
        // An aside that closed (Escape, its close button, or a cleared selection) hands the
        // keyboard back to the button that opened it.
        .onChange(of: items.map(\.widthKey), initial: true) { old, new in
            returns?.changed(from: old, to: new)
        }
        .onDisappear { returns?.left(items.map(\.widthKey)) }
        // Every workspace page hosts asides; with none open the host takes no clicks and says nothing.
        .allowsHitTesting(!items.isEmpty)
        .accessibilityHidden(items.isEmpty)
    }
}

private struct PageAsideHost: ViewModifier {
    /// The aside of a `pageAside` with no host above it, drawn with the ones presented inside.
    var own: [PageAsideItem] = []
    @State private var ownReturns = PageAsideReturns()
    /// A host further out (Servers' asides lie around its scaffold's `WorkspacePage`). Nested hosts
    /// share its returns, so an opener inside hears the close of an aside drawn outside.
    @Environment(\.pageAsideReturns) private var inherited

    func body(content: Content) -> some View {
        let returns = inherited ?? ownReturns
        content
            .environment(\.pageAsideHosted, true)
            .environment(\.pageAsideReturns, returns)
            .overlayPreferenceValue(PageAsideKey.self, alignment: .trailing) { items in
                PageAsideStack(items: items + own, returns: returns)
            }
            // The asides are drawn here; a host further out draws none of them again.
            .transformPreference(PageAsideKey.self) { $0 = [] }
    }
}

private struct PageAsideModifier<Aside: View>: ViewModifier {
    @Environment(\.pageAsideHosted) private var hosted
    let widthKey: String
    let label: String
    let isPresented: Bool
    let aside: Aside

    func body(content: Content) -> some View {
        if hosted {
            content.transformPreference(PageAsideKey.self) { items in
                if isPresented { items.append(PageAsideItem(widthKey: widthKey, label: label, content: AnyView(aside))) }
            }
        } else {
            // No page host above: the aside lies over this view.
            content.modifier(PageAsideHost(own: isPresented ? [PageAsideItem(widthKey: widthKey, label: label, content: AnyView(aside))] : []))
        }
    }
}

extension View {
    /// Presents `content` in a trailing aside over the page. The page keeps its width and its
    /// scroll position; the aside scrolls on its own. `widthKey` names the width the person
    /// chooses for it, which is kept across navigation and relaunch. Give each kind of aside its
    /// own key ("teams.board.card", "network.servers.server"). `label` names the aside for VoiceOver.
    func pageAside<Content: View>(widthKey: String, isPresented: Bool, label: String = "Details",
                                  @ViewBuilder content: () -> Content) -> some View {
        modifier(PageAsideModifier(widthKey: widthKey, label: label, isPresented: isPresented, aside: content()))
    }

    /// Marks the button that opens the aside under `widthKey`. `id` is its stable accessibility
    /// identifier; `isOpen` is whether what it opens is shown. When the aside closes (Escape, its
    /// close button, a cleared selection), the keyboard goes back to the last opener whose aside
    /// was shown, and Space or Return opens it again. An opener not drawn within
    /// `PageAsideReturns.window` (the page moved on, the row left) never takes the keyboard.
    func pageAsideOpener(widthKey: String, id: String, isOpen: Bool, open: @escaping () -> Void) -> some View {
        modifier(PageAsideOpener(widthKey: widthKey, id: id, isOpen: isOpen, open: open))
    }

    /// Draws the asides presented inside this view over its trailing edge. `WorkspacePage` is one.
    func pageAsideHost() -> some View { modifier(PageAsideHost()) }
}
