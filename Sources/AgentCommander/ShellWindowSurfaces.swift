import SwiftUI

// ATOMIC LEVEL: Values and the window's composition of them (main-window shell).
// What a system plugin adds to a window around its pages: toolbar items, sheets and environment
// values. The plugin builds them from its own window session (`windowSurfaces(in:)`,
// ShellContributions.swift); the window places them and names no plugin.
//
//   WindowSurfaceContext   what the window hands a plugin: the sessions, the theme, a fixed time,
//                          and the values the window keeps for a plugin, filed under its ID
//   WindowToolbarItem      one item for the title bar, beside the service state
//   WindowReadouts         one plugin's readouts after the service state: separate title-bar
//                          items in a window, one strip where the shell draws its own toolbar
//   WindowSheetSlot        one sheet a plugin may present, its attach order, and how it is put away
//   WindowEnvironment      one environment value for the plugin's views in the window's frame
//   WindowSurfaces         one plugin's four lists; the registry joins them in plugin order
//   WindowToolbarItems     toolbar content: the items that show now
//   View.windowSurfaces    applies the environment in the order supplied, then the sheets in
//                          their attach order

/// What a window hands a plugin that adds to its frame.
@MainActor
struct WindowSurfaceContext {
    /// One session per system plugin, for the lifetime of the window.
    let sessions: WindowSessions
    /// The window's theme. Sheets and toolbar items don't inherit it, so a plugin hands it on.
    let theme: Theme
    /// A fixed time for a render or a test. Nil reads the clock.
    var now: Date? = nil
    private var inputs: [String: Any] = [:]

    init(sessions: WindowSessions, theme: Theme, now: Date? = nil) {
        self.sessions = sessions
        self.theme = theme
        self.now = now
    }

    /// A value the window keeps for one plugin's surfaces, filed under the plugin's ID.
    subscript<Value>(_ plugin: String, as type: Value.Type) -> Value? {
        get { inputs[plugin] as? Value }
        set { inputs[plugin] = newValue }
    }
}

/// One title-bar item. `isShown` and `content` are read by the toolbar alone, so a change in what
/// they read redraws the item and not the window.
struct WindowToolbarItem: Identifiable {
    let id: String
    let isShown: @MainActor () -> Bool
    let content: @MainActor () -> AnyView
}

/// One plugin's readouts, after the service state. A window's title bar exposes each of its
/// items as one element, so there the plugin supplies them apart (`items`); the title bar keeps
/// one position per item, in the order supplied, and leaves a position empty while its item
/// doesn't show. Where the shell draws its own toolbar they are one strip (`strip`).
struct WindowReadouts: Identifiable {
    /// The most items the title bar places, across every plugin.
    static let titleBarLimit = 3

    let id: String
    let items: [WindowToolbarItem]
    let strip: @MainActor () -> AnyView
}

/// A sheet over the window, while its slot has one to show.
struct WindowSheet: Identifiable {
    /// Changes when the slot shows another item, so the sheet is presented again.
    let id: String
    let content: @MainActor () -> AnyView
    /// Ends the item this sheet was built for. A sheet whose item can change while it shows sets
    /// it; the sheet is then scoped. Its presentation runs `ended` once it leaves the window, so
    /// each presentation ends its own item and never the slot's current one. The slot's
    /// `dismiss` doesn't run it. Nil leaves putting the sheet away to the slot's `dismiss`.
    let ended: (@MainActor () -> Void)?

    init(id: String, ended: (@MainActor () -> Void)? = nil, content: @escaping @MainActor () -> AnyView) {
        self.id = id
        self.ended = ended
        self.content = content
    }

    /// The content the window presents. A scoped sheet's content is keyed by its ID and ends
    /// its own item when it disappears, so a later item never inherits the action.
    @MainActor func presentation() -> AnyView {
        guard ended != nil else { return content() }
        return AnyView(content().id(id).onDisappear { [self] in disappeared() })
    }

    /// The presentation of this sheet left the window: a scoped sheet ends its item.
    @MainActor func disappeared() {
        ended?()
    }
}

/// One sheet a plugin may present. `item` is nil while nothing shows. `dismiss` runs when the
/// person puts the sheet away. It names no item, so a scoped sheet ends through its own
/// presentation instead (`WindowSheet.ended`).
struct WindowSheetSlot: Identifiable {
    let id: String
    /// Where the sheet is attached among every plugin's sheets: the lowest goes nearest the
    /// window's content, and the rest follow outward. Slots with the same order keep the order
    /// they were supplied in. When two sheets are due at once, this decides which the window
    /// presents, so a plugin states it and plugin registration order doesn't change it.
    var order = 0
    let item: @MainActor () -> WindowSheet?
    let dismiss: @MainActor () -> Void

    /// The sheet's binding was set to nil. The binding names no item, so this runs only the
    /// slot's `dismiss` and never a scoped sheet's `ended`.
    @MainActor func putAway() {
        dismiss()
    }
}

/// One environment value for the views in the window's frame. Sheets are attached outside it.
struct WindowEnvironment {
    let apply: @MainActor (AnyView) -> AnyView
}

/// What plugins add to a window around its pages.
struct WindowSurfaces {
    var toolbar: [WindowToolbarItem] = []
    var readouts: [WindowReadouts] = []
    var sheets: [WindowSheetSlot] = []
    var environment: [WindowEnvironment] = []

    static func + (lhs: WindowSurfaces, rhs: WindowSurfaces) -> WindowSurfaces {
        WindowSurfaces(toolbar: lhs.toolbar + rhs.toolbar, readouts: lhs.readouts + rhs.readouts,
                       sheets: lhs.sheets + rhs.sheets,
                       environment: lhs.environment + rhs.environment)
    }
}

extension ContributionRegistry {
    /// Every system plugin's surfaces for a window, in registration order.
    @MainActor func windowSurfaces(in window: WindowSurfaceContext) -> WindowSurfaces {
        systemPlugins.reduce(WindowSurfaces()) { $0 + $1.windowSurfaces(in: window) }
    }
}

/// The plugins' title-bar items that show now, as one toolbar item in the order supplied. The
/// item is absent while none shows, so the title bar holds no empty slot.
struct WindowToolbarItems: ToolbarContent {
    let items: [WindowToolbarItem]

    var body: some ToolbarContent {
        let shown = items.filter { $0.isShown() }
        if !shown.isEmpty {
            ToolbarItem(placement: .primaryAction) {
                if shown.count == 1 {
                    shown[0].content()
                } else {
                    HStack(spacing: Space.s) {
                        ForEach(shown) { $0.content() }
                    }
                }
            }
        }
    }
}

private struct WindowSheetHost: ViewModifier {
    let slot: WindowSheetSlot

    func body(content: Content) -> some View {
        // The nil setter names no item, so it runs only the slot's dismissal. A scoped sheet's
        // own presentation ends the item it was built for (`WindowSheet.presentation()`).
        content.sheet(item: Binding(get: { slot.item() },
                                    set: { if $0 == nil { slot.putAway() } })) { sheet in
            sheet.presentation()
        }
    }
}

extension View {
    /// The plugins' environment values in the order supplied, then their sheets in attach order.
    @MainActor func windowSurfaces(_ surfaces: WindowSurfaces) -> AnyView {
        let framed = surfaces.environment.reduce(AnyView(self)) { view, value in value.apply(view) }
        return surfaces.sheetsInAttachOrder.reduce(framed) { view, slot in AnyView(view.modifier(WindowSheetHost(slot: slot))) }
    }
}

extension WindowSurfaces {
    /// The sheets as the window attaches them: by `order`, then by the order supplied.
    var sheetsInAttachOrder: [WindowSheetSlot] {
        sheets.enumerated()
            .sorted { ($0.element.order, $0.offset) < ($1.element.order, $1.offset) }
            .map(\.element)
    }

    /// The readout items for a window's title bar, one per position, in the order supplied.
    var titleBarReadouts: [WindowToolbarItem] {
        Array(readouts.flatMap(\.items).prefix(WindowReadouts.titleBarLimit))
    }
}
