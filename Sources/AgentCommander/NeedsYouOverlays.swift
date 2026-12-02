import SwiftUI

// ATOMIC LEVEL: Values and their composition (Needs you over the workspace).
// Needs you draws the pending request over a window's workspace: the side panel or the PiP
// stack, in the slot the window's template keeps for each (ShellWindowOverlays.swift). In the
// live app the PiP is a floating window of its own, which Needs you keeps beside the window
// (FloatingAttentionPanel.swift). The window names none of the three.
//
//   NeedsYouSystemPlugin.windowOverlays     the side panel or the in-window stack, while one shows
//   NeedsYouSystemPlugin.windowCompanions   the floating window of the live app
//   NeedsYouAttention                       the queue, the request in front and what each control does
//
// The organisms are the shared ones (AttentionDrawer and AttentionStack, Organisms.swift), with
// the reply context the workspace's own consoles use. Keyboard focus is the window's: a reply
// field binds the window's reply scope, and a panel that gives the keyboard up hands it back to
// the window, which returns it to its own anchor (ShellWindowFocus.swift).

extension NeedsYouSystemPlugin {
    /// The companion's ID: the floating window for the PiP presentation.
    static let floatingPanel = "\(pluginID).floating-panel"

    /// The request in front, in the presentation the person chose. The side panel shows until it
    /// is closed. The stack shows in the window only where the PiP doesn't float (a fixture),
    /// over a run's wall.
    @MainActor func windowOverlays(in workspace: WindowWorkspace) -> [WindowOverlay] {
        let attention = NeedsYouAttention(workspace: workspace)
        guard let current = attention.current else { return [] }
        let ui = workspace.ui
        // Either surface draws one reply: the request in front.
        let leaves = [workspace.reply.focus.target(current.id)]
        switch ui.attentionPresentation {
        case .drawer where !ui.drawerClosed:
            return [WindowOverlay(id: "\(id).side-panel", slot: .side(pinned: ui.drawerPinned), leaves: leaves,
                                  content: { AnyView(attention.drawer(current)) })]
        case .pip where !ui.floatsPiP && !ui.composingRun && workspace.content.selected != nil:
            return [WindowOverlay(id: "\(id).stack", slot: .floating, leaves: leaves,
                                  content: { AnyView(attention.stack(current)) })]
        default:
            return []
        }
    }

    /// The live app's floating window. It lives as long as the live window, and shows itself
    /// while the PiP presentation is chosen and a request waits. Without the console stores the
    /// window files for it there is nothing to draw its conversation with, so there is no panel.
    @MainActor func windowCompanions(in window: WindowCompanionContext) -> [WindowCompanion] {
        guard let disclosures = window[id, as: ConsoleDisclosureStore.self] else { return [] }
        // The start closure takes the values it needs, not the context that carries them.
        let model = window.model, ui = window.ui, actions = window.actions
        return [WindowCompanion(id: Self.floatingPanel, start: { [model, ui, actions, disclosures] in
            let controller = FloatingAttentionController(model: model, ui: ui,
                                                         actions: actions, disclosures: disclosures)
            controller.start()
            return controller
        })]
    }
}

/// The pending requests over a workspace: the queue, the request in front, and what the panel's
/// and the stack's controls do. Built anew at every draw, so nothing holds an earlier value.
@MainActor
struct NeedsYouAttention {
    let workspace: WindowWorkspace

    private var content: WorkspacePresentation { workspace.content }
    private var ui: CockpitPresentationState { workspace.ui }
    private var actions: WorkspaceIntents { workspace.actions }

    /// A request answered inline in the focused worker is left out, so each request has exactly
    /// one reply field on screen.
    var queue: [RequestPresentation] { content.attentionQueue(ui) }

    var current: RequestPresentation? {
        let queue = queue
        return queue.first { $0.id == ui.activeRequestID } ?? queue.first
    }

    /// The side panel: the request in front beside the wall or the focused worker, with the
    /// others listed under it.
    func drawer(_ current: RequestPresentation) -> AttentionDrawer {
        let ui = ui, actions = actions
        let canControl = !current.workerIsCoordinator && (actions.canControlWorker?(current.workerID) ?? true)
        let takeControl: (() -> Void)? = canControl
            ? actions.takeControl.map { take in { take(current.workerID); expand(current) } } : nil
        return AttentionDrawer(current: current,
                               others: queue.filter { $0.id != current.id },
                               // A write approval shows its exact call in place of its text.
                               reply: workspace.reply.showing(detail: NeedsYouToolCallCard.slot),
                               takeControl: takeControl,
                               isPinned: ui.drawerPinned,
                               togglePin: { ui.drawerPinned.toggle() },
                               show: { request in ui.show(requestID: request.id) },
                               openWorker: { expand(current) },
                               close: { closeDrawer() })
    }

    /// The PiP stack inside the window.
    func stack(_ current: RequestPresentation) -> AttentionStack {
        let queue = queue, content = content, ui = ui
        let index = queue.firstIndex { $0.id == current.id } ?? 0
        return AttentionStack(current: current,
                              next: queue.count > 1 ? queue[(index + 1) % queue.count] : nil,
                              position: index + 1, count: queue.count,
                              reply: workspace.reply.showing(detail: NeedsYouToolCallCard.slot),
                              showNext: { showNext(after: current) },
                              expand: { expand(current) },
                              close: { close(current) },
                              source: ui.sourcePointer(for: current, reveal: { expand(current) }),
                              // The request in front, by the presentation state as it is when asked.
                              rowWay: SystemPlugins.pipRowWay(for: current.id, runID: content.selected?.id, in: ui, shown: {
                                  let queue = content.attentionQueue(ui)
                                  return (queue.first { $0.id == ui.activeRequestID } ?? queue.first)?.id
                              }))
    }

    /// Shows the worker that raised the request, in its run.
    private func expand(_ request: RequestPresentation) {
        let actions = actions
        ui.reveal(request, from: content.selected, selectRun: { id in actions.selectRun(id) })
    }

    private func showNext(after request: RequestPresentation) {
        let queue = queue
        guard queue.count > 1, let index = queue.firstIndex(where: { $0.id == request.id }) else { return }
        ui.show(requestID: queue[(index + 1) % queue.count].id)
    }

    /// Hides one request from the stack. It stays pending and its draft is kept.
    private func close(_ request: RequestPresentation) {
        let replies = workspace.reply.focus
        ui.dismissedRequests.insert(request.id)
        ui.surfacedRequests.remove(request.id)
        if replies.wrappedValue == request.id { replies.wrappedValue = nil }
        workspace.returnFocus()
    }

    /// Hides the side panel. Its requests stay pending and its drafts are kept. Keyboard focus
    /// returns to the pane that had it if a reply field in the panel held it.
    private func closeDrawer() {
        let replies = workspace.reply.focus
        ui.drawerClosed = true
        ui.surfacedRequests.removeAll()
        if let held = replies.wrappedValue, held != content.inlineRequestID(ui) {
            replies.wrappedValue = nil
            workspace.returnFocus()
        }
    }
}
