import SwiftUI

/// Network's contributions to the worker region. The window supplies its focus and navigation.
@MainActor struct NetworkWallSurfaces {
    let session: NetworkWindowSession?
    /// The shell can draw fixed or missing Network values. A standalone wall uses the live tray.
    let isInShell: Bool

    private var workers: [MultiplayerRemoteWorker] {
        if isInShell { return session?.wall.remoteWorkers ?? [] }
        return MultiplayerModel.shared.share.remoteWorkers
    }

    var workerIDs: [String] { workers.map(\.id) }

    @ViewBuilder func band(theme: Theme, focus: WindowFocusScope, zoom: @escaping (String) -> Void,
                           go: @escaping (String) -> Void) -> some View {
        if isInShell {
            let wall = session?.wall ?? WallLiveWork()
            Group {
                WallRemoteBand(workers: wall.remoteWorkers, work: wall.work, now: wall.now,
                               zoom: { zoom($0.id) },
                               openHandoffs: { go(NetworkPlace.handoffs) },
                               openWork: { item in open(item.kind, request: item.request, on: item.server, go: go) },
                               focus: focus)
                    .transition(.opacity)
            }
            .animation(theme.motion.animation(theme.motion.standard), value: wall.remoteWorkers.isEmpty && wall.work.isEmpty)
            .onAppear { session?.wallActions.appeared() }
            .onDisappear { session?.wallActions.disappeared() }
        } else {
            MultiplayerRemoteWorkerBand(model: .shared, onZoom: { zoom($0.id) }, focus: focus)
        }
    }

    func zoom(_ workerID: String, presentation: Binding<AttentionPresentation>,
              back: @escaping () -> Void, closeUnavailable: @escaping () -> Void,
              go: @escaping (String) -> Void) -> some View {
        let worker = workers.first { $0.id == workerID }
        return VStack(spacing: 0) {
            SectionBar {
                WallCrumb(name: worker?.agent ?? "Remote worker", back: back) { MultiplayerReadOnlyBadge() }
            } trailing: {
                HStack(spacing: 12) {
                    // The hand-off's report, artifacts and thread are on its page.
                    if let worker, isInShell {
                        Button("Open hand-off") { open(.handoff, request: worker.request, on: worker.server, go: go) }
                            .buttonStyle(ThemeButtonStyle(compact: true))
                            .help("Open this hand-off in Hand-offs: its report, what it left to apply, and its thread")
                    }
                    KeyHint(keys: "⌘[", title: "Return to wall", action: back)
                    AttentionPresentationMenu(selection: presentation)
                }
            }
            if isInShell {
                if let zoom = session?.wallActions.zoom {
                    zoom(workerID, back)
                } else {
                    Color.clear.onAppear(perform: closeUnavailable)
                }
            } else {
                MultiplayerRemoteWorkerZoomHost(model: .shared, workerID: workerID, onGone: back)
            }
        }
    }

    @ViewBuilder func controlDock(for workerID: String, go: @escaping (String) -> Void) -> some View {
        if isInShell {
            let wall = session?.wall ?? WallLiveWork()
            WallControlDock(controls: wall.controls(forWorker: workerID), suggestions: wall.suggestions(forWorker: workerID),
                            now: wall.now, isBusy: wall.isBusy,
                            takeBack: { control in session?.wallActions.takeBack(control) },
                            openShared: { go(NetworkPlace.shared) },
                            review: { suggestion in
                                go(NetworkWindowSession.openApproval(suggestion.approval, on: suggestion.server, in: session))
                            })
        }
    }

    private func open(_ kind: MultiplayerRemoteWork.Kind, request: String, on server: String, go: (String) -> Void) {
        session?.wallActions.openWork(kind, request, server)
        go(WallLiveWork.place(for: kind))
    }
}
