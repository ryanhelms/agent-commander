import SwiftUI

// ATOMIC LEVEL: Pages (the composition root of the app's scenes).
// The one place that lists the app's scenes and names what each shows. SwiftUI scenes are static
// types, so a plugin can't contribute one as a value; they are listed here instead, as the
// compiled-in system plugins are in SystemPluginList.swift. The app (AgentCommander.swift) holds
// the model and these stores for the life of the process and names no feature.
//
//   SystemSceneStores   what the scenes share beside the window's model, made once with the app
//   SystemScenes        the scenes, in order: the cockpit window, Settings, the menu bar item

/// What the scenes share beside the window's model. Made once, when the app value is made, in
/// this order.
@MainActor
struct SystemSceneStores {
    /// Which console records are open, kept while the cockpit window is closed.
    let disclosures = ConsoleDisclosureStore()
    /// Live network panel state, shared by the menu bar item and the review window.
    let network = MultiplayerModel.shared
}

/// The app's scenes, in the order the app declares them.
struct SystemScenes: Scene {
    let model: CommanderWindowServices
    let stores: SystemSceneStores

    var body: some Scene {
        CockpitWindowScene {
            Group {
                // AGENT_COMMANDER_NETWORK_PANEL=1 shows the same live network panel for review.
                if MultiplayerLaunch.showsPanelInWindow {
                    MultiplayerPanelStage(model: stores.network)
                } else if let scenario = DesignPreviewScenario.requested {
                    // A design-preview launch renders a fixture page and never starts the live subscription.
                    DesignPreviewPage(scenario: scenario)
                } else {
                    CockpitView(model: model, companionContext: { ui in
                        .window(model: model, ui: ui, actions: model.workspaceIntents, disclosures: stores.disclosures)
                    })
                }
            }
            .environment(stores.disclosures)
            .environment(model.toolDetails)
            .environment(model.compactions)
            .environment(model.replyAttachments)
            .environment(model.sessionMessages)
            .environment(model.promptSuggestions)
            // The registry and what its contributed surfaces share, for the views that draw them.
            .environment(model.contributions)
            .environment(model.contributionHost)
            .appTheme(model.contributions)
        }

        // Agent Commander > Settings… (⌘,) from the system command.
        Settings {
            SingleInstanceSettingsPage()
                .environment(model.toolDetails)
                .singleInstanceAuxiliaryScene()
        }

        MenuBarExtra {
            MultiplayerPanel(model: stores.network)
                .multiplayerMenuBarPanel()
                .preferredColorScheme(.dark)
        } label: {
            MultiplayerMenuBarLabel(model: stores.network)
        }
        .menuBarExtraStyle(.window)
    }
}
