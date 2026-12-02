import AppKit
import SwiftUI

/// Process entry. Launch admission runs before the App value exists, so a launch handed to an open
/// cockpit, or refused because arbitration failed, exits before any model, window, menu bar item
/// or service starts.
@main
enum AgentCommanderMain {
    @MainActor static func main() {
        SingleInstanceLaunch.admit()
        AgentCommander.main()
    }
}

/// The app. It holds what lives as long as the process: the window's model, and the stores the
/// scenes share. SwiftUI scenes are static types, so the scenes themselves are listed in one root
/// file (SystemSceneList.swift), as the system plugins are.
struct AgentCommander: App {
    @NSApplicationDelegateAdaptor(SingleInstanceAppDelegate.self) private var appDelegate
    @State private var model = CommanderWindowServices()
    @State private var stores = SystemSceneStores()

    var body: some Scene {
        SystemScenes(model: model, stores: stores)
    }
}

/// The cockpit window: its identity, size, title bar and commands. The scene list supplies what
/// it shows.
struct CockpitWindowScene<Content: View>: Scene {
    @ViewBuilder let content: () -> Content

    var body: some Scene {
        Window("Agent Commander", id: SingleInstanceLaunch.cockpitSceneID) {
            content()
                .frame(minWidth: 800, minHeight: 540)
                .preferredColorScheme(.dark)
                .singleInstanceCockpitScene()
        }
        .defaultSize(width: 1280, height: 800)
        // Unified (not compact) keeps the real title bar and traffic lights on the 52 pt chrome band.
        .windowToolbarStyle(.unified)
        // Agent Commander > Restart Agent Commander, above Quit.
        .commands { AppRestartCommands() }
    }
}
