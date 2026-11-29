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

/// The asides a host draws, over its trailing edge, sliding in from it.
struct PageAsideStack: View {
    @Environment(\.theme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let items: [PageAsideItem]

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
        // Every workspace page hosts asides; with none open the host takes no clicks and says nothing.
        .allowsHitTesting(!items.isEmpty)
        .accessibilityHidden(items.isEmpty)
    }
}

private struct PageAsideHost: ViewModifier {
    func body(content: Content) -> some View {
        content
            .environment(\.pageAsideHosted, true)
            .overlayPreferenceValue(PageAsideKey.self, alignment: .trailing) { items in
                PageAsideStack(items: items)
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
            content.modifier(PageAsideHost())
                .overlay(alignment: .trailing) {
                    PageAsideStack(items: isPresented ? [PageAsideItem(widthKey: widthKey, label: label, content: AnyView(aside))] : [])
                }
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

    /// Draws the asides presented inside this view over its trailing edge. `WorkspacePage` is one.
    func pageAsideHost() -> some View { modifier(PageAsideHost()) }
}
