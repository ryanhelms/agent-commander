import SwiftUI

// ATOMIC LEVEL: Values (main-window shell, keyboard focus).
// A window's shell owns its keyboard focus. Each window has one holder: one focus state whose
// value is the leaf that has the keyboard. A plugin never declares a focus state for a view it
// draws in the window: it binds through a scope the shell hands it, under its own plugin ID and a
// key only it reads. Another window (the floating request panel) keeps a holder of its own; no
// scope reaches across windows.
//
//   WindowFocusTarget   one leaf: the plugin that owns it and that plugin's key
//   WindowFocus         the window's holder, made by the view that owns the window from its one
//                       focus state: scopes, and focus set after the views settle
//   WindowFocusScope    one plugin's leaves of one kind, read and set by the plugin's own key
//   View.focused        binds a view to a scope's key
//   \.windowFocus       the holder in the environment of a page the shell draws for a plugin;
//                       nil where no window shell draws the view
//   WindowFocusHolder   a holder for a view drawn alone, outside any window shell (a preview, a
//                       render or a test); never made inside a window that has a holder
//
// The holder's value is always the leaf itself. A worker's pane holds that worker's reply field,
// and while the field has the keyboard the value is the field's leaf, never the pane's. Which
// pane a leaf sits in, and which pane the keyboard goes back to, is ordinary state the window's
// owner keeps from the changes of this one value.

/// One keyboard leaf in a window: the plugin that owns it and that plugin's own key for it.
struct WindowFocusTarget: Hashable, Sendable {
    let plugin: String
    let key: String
}

/// The window's keyboard focus as the shell hands it to what draws in the window. The view that
/// owns the window declares the one `@FocusState` of `WindowFocusTarget?`, and nothing else in
/// the window declares a focus state for a leaf of these kinds.
@MainActor
struct WindowFocus {
    private let state: FocusState<WindowFocusTarget?>.Binding

    init(_ state: FocusState<WindowFocusTarget?>.Binding) {
        self.state = state
    }

    /// The leaf that has the keyboard. Nil while the keyboard is on a control the window does
    /// not track, or nowhere.
    var leaf: WindowFocusTarget? {
        get { state.wrappedValue }
        nonmutating set { state.wrappedValue = newValue }
    }

    /// One plugin's leaves of one kind. `kind` keeps a plugin's own kinds of key apart.
    func scope(plugin: String, kind: String) -> WindowFocusScope {
        WindowFocusScope(state: state, plugin: plugin, kind: kind)
    }

    /// Returns the keyboard to the leaf `target` names. A view that is going away still holds the
    /// first responder when its work resolves, and AppKit clears the first responder as the view
    /// leaves, which would discard a focus set in the same update. So focus is set after the
    /// views settle, and once more if that did not hold.
    ///
    /// Both are read at each attempt. `target` names a leaf that is drawn now, or nil when there
    /// is none. `blocked` is true when the keyboard must stay where it is. The keyboard is never
    /// taken from another leaf: once any leaf has it, this one or one the person moved to, the
    /// return is over.
    func restore(_ target: @escaping @MainActor () -> WindowFocusTarget?,
                 unless blocked: @escaping @MainActor () -> Bool) {
        Task { @MainActor in
            for delay in [90, 220] {
                try? await Task.sleep(for: .milliseconds(delay))
                guard leaf == nil, !blocked(), let drawn = target() else { return }
                leaf = drawn
            }
        }
    }
}

private struct WindowFocusKey: EnvironmentKey {
    static var defaultValue: WindowFocus? { nil }
}

extension EnvironmentValues {
    /// The keyboard focus of the window that draws this view. The window's shell sets it on a
    /// page it draws for a plugin, so the page binds its leaves without a focus state of its own.
    /// Nil where no window shell draws the view: a preview, a render or a test.
    var windowFocus: WindowFocus? {
        get { self[WindowFocusKey.self] }
        set { self[WindowFocusKey.self] = newValue }
    }
}

/// One plugin's keyboard leaves of one kind in a window, by the plugin's own key. It reads as
/// nil while the keyboard is anywhere else, and setting it to nil only gives up a leaf of its
/// own, so one plugin never clears another's focus.
@MainActor
struct WindowFocusScope {
    fileprivate let state: FocusState<WindowFocusTarget?>.Binding
    let plugin: String
    let kind: String

    private var prefix: String { kind + ":" }

    /// The window's leaf for one of this scope's keys.
    func target(_ key: String) -> WindowFocusTarget {
        WindowFocusTarget(plugin: plugin, key: prefix + key)
    }

    /// This scope's key for a leaf, or nil when the leaf is another scope's.
    func key(of leaf: WindowFocusTarget?) -> String? {
        guard let leaf, leaf.plugin == plugin, leaf.key.hasPrefix(prefix) else { return nil }
        return String(leaf.key.dropFirst(prefix.count))
    }

    /// The key that has the keyboard, when it is one of this scope's.
    var wrappedValue: String? {
        get { key(of: state.wrappedValue) }
        nonmutating set {
            if let newValue {
                state.wrappedValue = target(newValue)
            } else if wrappedValue != nil {
                state.wrappedValue = nil
            }
        }
    }
}

extension View {
    /// Binds this view's keyboard focus to one key of a plugin's scope in the window.
    func focused(_ scope: WindowFocusScope, equals key: String) -> some View {
        focused(scope.state, equals: scope.target(key))
    }
}

/// The holder for a view that is drawn alone: a preview page, a render or a test, where no
/// window shell hands a `WindowFocus` down. A view that binds scopes makes one only when it was
/// given no `WindowFocus`, so a window that has a holder never gets a second one.
struct WindowFocusHolder<Content: View>: View {
    @FocusState private var leaf: WindowFocusTarget?
    private let content: (WindowFocus) -> Content

    init(@ViewBuilder content: @escaping (WindowFocus) -> Content) {
        self.content = content
    }

    var body: some View {
        // Read here, so what is drawn from the leaf (a field's focused edge) follows it.
        let _ = leaf
        content(WindowFocus($leaf))
    }
}
