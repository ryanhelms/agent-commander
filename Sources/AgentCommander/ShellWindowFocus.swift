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
//   WindowFocusSuccessor, View.focusSuccession   the key that takes the keyboard when the one
//                       that held it leaves a surface, and the report of that to the surface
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

extension WindowFocusScope {
    /// The same plugin's leaves of another kind, in the same window.
    func sibling(kind: String) -> WindowFocusScope {
        WindowFocusScope(state: state, plugin: plugin, kind: kind)
    }

    /// True when no leaf of the window has the keyboard, or this scope's `key` already does: the
    /// key can take the keyboard without taking it from another leaf.
    func isFree(for key: String) -> Bool {
        state.wrappedValue == nil || state.wrappedValue == target(key)
    }

    /// Moves the keyboard to the first of `targets` that takes it, after the views settle. A leaf
    /// that is not drawn, or is off, does not hold the keyboard, so the next one is tried. The
    /// keyboard is never taken from another leaf, and `blocked` stops the move while it is true.
    /// For a control that held the keyboard and has just left the screen.
    func settle(on targets: [WindowFocusTarget], unless blocked: @escaping @MainActor () -> Bool = { false }) {
        let state = state
        Task { @MainActor in
            for (index, target) in targets.enumerated() {
                try? await Task.sleep(for: .milliseconds(index == 0 ? 90 : 130))
                guard state.wrappedValue == nil, !blocked() else { return }
                state.wrappedValue = target
            }
        }
    }
}

/// Which key takes the keyboard when the one that held it leaves a surface: the next one in drawn
/// order that is still there, then the one before it. Nil when none is left, or when `held` is
/// still drawn or was never there.
enum WindowFocusSuccessor {
    static func key(after held: String, in old: [String], surviving new: [String]) -> String? {
        guard let index = old.firstIndex(of: held), !new.contains(held) else { return nil }
        let kept = Set(new)
        return old[(index + 1)...].first(where: kept.contains) ?? old[..<index].last(where: kept.contains)
    }
}

/// The keys of one surface that take the keyboard, in drawn order, with what happens when the key
/// that holds it leaves. The surface gives `lost` the key to move to, or nil when none is left.
/// A key that left the keyboard less than 0.4 seconds before it left the screen still counts as
/// holding it, because a control that is going away gives the keyboard up first.
private struct FocusSuccession: ViewModifier {
    let keys: [String]
    let scope: WindowFocusScope?
    let lost: (_ successor: String?) -> Void
    @State private var loss: (key: String, at: Date)?

    func body(content: Content) -> some View {
        content
            .onChange(of: scope?.wrappedValue) { old, new in
                if new != nil { loss = nil } else if let old { loss = (old, Date()) }
            }
            .onChange(of: keys) { old, new in
                guard let scope else { return }
                let recent = loss.flatMap { Date().timeIntervalSince($0.at) < 0.4 ? $0.key : nil }
                guard let held = scope.wrappedValue ?? recent, old.contains(held), !new.contains(held) else { return }
                loss = nil
                lost(WindowFocusSuccessor.key(after: held, in: old, surviving: new))
            }
    }
}

extension View {
    /// Binds this view's keyboard focus to one key of a plugin's scope in the window.
    func focused(_ scope: WindowFocusScope, equals key: String) -> some View {
        focused(scope.state, equals: scope.target(key))
    }

    /// The same, for a surface that is also drawn where no window hands it a scope.
    @ViewBuilder func focused(_ scope: WindowFocusScope?, key: String) -> some View {
        if let scope { focused(scope, equals: key) } else { self }
    }

    /// Reports when the key that holds the keyboard leaves this surface (`FocusSuccession`).
    func focusSuccession(_ keys: [String], in scope: WindowFocusScope?,
                         lost: @escaping (_ successor: String?) -> Void) -> some View {
        modifier(FocusSuccession(keys: keys, scope: scope, lost: lost))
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
