import SwiftUI

// ATOMIC LEVEL: Values and the window's composition of them (main-window shell).
// What a system plugin draws over a window's workspace, and the windows of its own it keeps
// beside a live window. The plugin builds them (`windowOverlays(in:)` and
// `windowCompanions(in:)`, ShellContributions.swift); the window places them and names no plugin.
//
//   WindowWorkspace          what the window hands a plugin that draws over its workspace
//   WindowOverlay            one overlay that shows now, and the slot it takes
//   WindowOverlays           the overlays of one draw, by slot
//   WindowOverlayHost        draws one slot's overlay where the workspace's template places it
//   WindowCompanionContext   what a live window hands a plugin that keeps a window beside it
//   WindowCompanion          one such window, started once for the life of the live window
//   WindowCompanions         keeps what the companions started
//
// The slots are the workspace template's own (CoordinatorSplit): the side slot at its trailing
// edge and the floating slot in its lower trailing corner. The template keeps their order among
// the panes, the side slot's reserved width and the floating slot's width, so an overlay changes
// neither the Tab order nor the size of what is under it.

/// What the window hands a plugin that draws over its workspace.
@MainActor
struct WindowWorkspace {
    /// The window's values at this draw.
    let content: WorkspacePresentation
    /// The window's presentation state.
    let ui: CockpitPresentationState
    let actions: WorkspaceIntents
    /// The reply fields' drafts, focus and send. The workspace's own consoles use the same value,
    /// so a draft and its field's focus follow a request wherever it is answered.
    let reply: ReplyContext
    /// The window's keyboard focus.
    let focus: WindowFocus
    /// Returns the keyboard to where it was in the workspace before an overlay took it: the
    /// window's return anchor, read when the overlay acts. The window keeps the anchor and
    /// decides whether the keyboard may still move (CockpitScreen).
    let returnFocus: @MainActor () -> Void
}

/// One overlay over the workspace. A plugin supplies it only while it shows.
struct WindowOverlay: Identifiable {
    enum Slot: Equatable {
        /// A panel at the workspace's trailing edge, in the width the template reserves for it.
        /// Pinned, the pane beside it gives up that width; unpinned, the panel lies over the pane.
        case side(pinned: Bool)
        /// A card in the workspace's lower trailing corner, in the width the template gives it.
        case floating

        var isSide: Bool {
            if case .side = self { return true }
            return false
        }
    }

    let id: String
    let slot: Slot
    /// The window's keyboard leaves the overlay draws now, so the window focuses only a leaf
    /// that is on screen.
    var leaves: [WindowFocusTarget] = []
    let content: @MainActor () -> AnyView
}

/// The overlays of one draw, by slot. A slot shows the first overlay supplied for it.
struct WindowOverlays {
    let side: WindowOverlay?
    let floating: WindowOverlay?

    init(_ overlays: [WindowOverlay] = []) {
        side = overlays.first { $0.slot.isSide }
        floating = overlays.first { $0.slot == .floating }
    }

    /// One of the overlays that show draws this leaf.
    func draws(_ leaf: WindowFocusTarget) -> Bool {
        side?.leaves.contains(leaf) == true || floating?.leaves.contains(leaf) == true
    }

    /// The side slot's overlay is pinned. False while the slot is empty.
    var sidePinned: Bool { side?.slot == .side(pinned: true) }
}

/// Draws one slot's overlay. The side slot's width and insets are the template's: the panel
/// reaches the split's trailing and bottom edges, outside the panes' insets.
struct WindowOverlayHost: View {
    let overlay: WindowOverlay?

    var body: some View {
        if let overlay {
            switch overlay.slot {
            case .side:
                overlay.content()
                    .frame(width: Metric.attentionDrawerWidth)
                    .padding(.top, 10)
                    .padding(.leading, 14)
                    .padding(.trailing, 6)
                    .padding(.bottom, 8)
            case .floating:
                overlay.content()
            }
        }
    }
}

extension ContributionRegistry {
    /// Every system plugin's overlays over a window's workspace, in registration order.
    @MainActor func windowOverlays(in workspace: WindowWorkspace) -> WindowOverlays {
        WindowOverlays(systemPlugins.flatMap { $0.windowOverlays(in: workspace) })
    }

    /// Every system plugin's companions of a live window, in registration order.
    @MainActor func windowCompanions(in window: WindowCompanionContext) -> [WindowCompanion] {
        systemPlugins.flatMap { $0.windowCompanions(in: window) }
    }
}

/// What a live window hands a plugin that keeps a window of its own beside it.
@MainActor
struct WindowCompanionContext {
    let model: CommanderWindowServices
    let ui: CockpitPresentationState
    let actions: WorkspaceIntents
    private var inputs: [String: Any] = [:]

    init(model: CommanderWindowServices, ui: CockpitPresentationState, actions: WorkspaceIntents) {
        self.model = model
        self.ui = ui
        self.actions = actions
    }

    /// A value the window keeps for one plugin's companions, filed under the plugin's ID.
    subscript<Value>(_ plugin: String, as type: Value.Type) -> Value? {
        get { inputs[plugin] as? Value }
        set { inputs[plugin] = newValue }
    }
}

/// A window of its own that a plugin keeps beside a live window. `start` runs once and returns
/// what keeps the companion alive; the live window holds it for as long as it shows.
struct WindowCompanion: Identifiable {
    let id: String
    let start: @MainActor () -> AnyObject
}

/// What a live window's companions started, by companion ID. A companion is started once.
@MainActor
final class WindowCompanions {
    private var running: [String: AnyObject] = [:]

    func start(_ companions: [WindowCompanion]) {
        for companion in companions where running[companion.id] == nil {
            running[companion.id] = companion.start()
        }
    }
}
