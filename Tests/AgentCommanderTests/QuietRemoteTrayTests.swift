import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

private let quietRemoteRenderDirectory = ProcessInfo.processInfo.environment["QUIET_REMOTE_RENDER_DIR"]

@MainActor @Suite struct QuietRemoteTrayTests {
    private static let now = MultiplayerRenderTests.fixedNow
    private static let device = "D2"
    private static let code = "ABCD2345"
    private static let address = "http://commander.example.test:8780"

    private static func fixture() -> (MultiplayerModel, ScriptedMultiplayerHelper) {
        let phone = #"{"id":"D1","name":"Test phone"}"#
        let devices = #"[\#(phone),{"id":"D2","name":"Test tablet"}]"#
        let renamedDevices = #"[\#(phone),{"id":"D2","name":"Kitchen tablet"}]"#
        let expiry = ISO8601DateFormatter().string(from: now.addingTimeInterval(MultiplayerRemotePairing.lifetime))
        let pairing = #"{"code":"\#(code)","expiresAt":"\#(expiry)","pairURL":"\#(address)/pair?code=\#(code)"}"#
        func serving(_ devices: String) -> MultiplayerHelperOutput {
            MultiplayerLiveFixture.ok(#"{"running":true,"url":"\#(address)","devices":\#(devices),"pairing":\#(pairing)}"#)
        }
        let helper = ScriptedMultiplayerHelper([
            .servers: [MultiplayerServerFixture.servers(MultiplayerServerFixture.home)],
            .status: [MultiplayerLiveFixture.status],
            .relayDiscover: [MultiplayerLiveFixture.ok(#"{"relays":[]}"#)],
            .remoteDevices: [
                MultiplayerLiveFixture.ok(#"{"running":false,"devices":\#(devices)}"#),
                serving(devices), serving(devices),
                serving(renamedDevices), serving("[\(phone)]"),
                MultiplayerLiveFixture.ok(#"{"running":false,"devices":[\#(phone)]}"#)
            ],
            .remoteEnable: [MultiplayerLiveFixture.ok(
                #"{"url":"\#(address)","code":"\#(code)","expiresAt":"\#(expiry)","pairURL":"\#(address)/pair?code=\#(code)"}"#
            )],
            .remoteRename: [MultiplayerLiveFixture.ok("{}")],
            .remoteRevoke: [MultiplayerLiveFixture.ok("{}")],
            .remoteDisable: [MultiplayerLiveFixture.ok("{}")]
        ])
        return (MultiplayerModel(client: MultiplayerClient(helper: helper), usesFixtureHelper: true,
                                 steadyPoll: .seconds(3600), fastPoll: .seconds(3600),
                                 winners: .scratch(), now: { now }), helper)
    }

    private static func panel(_ model: MultiplayerModel, defaults: UserDefaults) -> some View {
        MultiplayerPanel(model: model)
            .defaultAppStorage(defaults)
            .environment(\.multiplayerFixedNow, now)
            .environment(\._accessibilityReduceMotion, true)
            .transaction { transaction in
                transaction.animation = nil
                transaction.disablesAnimations = true
            }
    }

    private static func assertButtons(_ labels: [String], in nodes: [MultiplayerAXNode], theme: ThemeID) {
        for label in labels {
            #expect(nodes.contains { $0.role == "AXButton" && $0.label == label }, "\(theme.rawValue): \(label)")
        }
    }

    private static func capture(_ state: String, of model: MultiplayerModel, theme: ThemeID,
                                defaults: UserDefaults, baseline: UserDefaults, to folder: URL) async throws {
        let capture = "\(state)-\(theme.rawValue)"
        try await MultiplayerRenderTests.write(view: panel(model, defaults: defaults), capture, to: folder, settling: model)
        if theme == .console {
            let reference = "\(state)-default"
            try await MultiplayerRenderTests.write(view: panel(model, defaults: baseline), reference, to: folder, settling: model)
        }
    }

    @Test(.enabled(if: quietRemoteRenderDirectory != nil)) func theStoredThemeKeepsTheRemoteTrayControls() async throws {
        let path = try #require(quietRemoteRenderDirectory)
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let previousHeight = MultiplayerLayout.bodyHeightOverride
        MultiplayerLayout.bodyHeightOverride = 2400
        defer { MultiplayerLayout.bodyHeightOverride = previousHeight }

        let baselineSuite = "quiet-remote-tray-default-\(UUID())"
        let baseline = try #require(UserDefaults(suiteName: baselineSuite))
        defer { baseline.removePersistentDomain(forName: baselineSuite) }
        for theme in ThemeID.builtIn {
            let suite = "quiet-remote-tray-\(theme.rawValue)-\(UUID())"
            let defaults = try #require(UserDefaults(suiteName: suite))
            ThemeChoice.select(theme, in: defaults)
            defer { defaults.removePersistentDomain(forName: suite) }

            let (model, helper) = Self.fixture()
            let remote = model.remote
            model.tab = .network
            model.open()
            defer { model.close() }
            await model.settle()

            #expect(remote.status?.running == false && remote.livePairing == nil)
            let off = try await MultiplayerAX.nodes(of: Self.panel(model, defaults: defaults))
            #expect(off.contains { $0.role == "AXCheckBox" && $0.label == "Remote web view" })
            #expect(!off.contains { $0.label == "Copy the code" })
            Self.assertButtons(["Rename Test tablet", "Revoke Test tablet"], in: off, theme: theme)
            try await Self.capture("off", of: model, theme: theme, defaults: defaults, baseline: baseline, to: folder)

            remote.setRunning(true)
            await model.settle()
            let offer = try #require(remote.livePairing)
            #expect(remote.isRunning && helper.count(.remoteEnable) == 1)
            #expect(offer.code == Self.code && offer.pairURL == "\(Self.address)/pair?code=\(Self.code)")
            #expect(offer.expiresAt.timeIntervalSince(Self.now) == MultiplayerRemotePairing.lifetime)
            let serving = try await MultiplayerAX.nodes(of: Self.panel(model, defaults: defaults))
            #expect(serving.contains { $0.role == "AXCheckBox" && $0.label == "Remote web view" })
            #expect(serving.contains { $0.role == "AXImage" && $0.label == "QR code of the pairing link" })
            #expect(serving.contains { ($0.label + $0.value).contains("10 minutes left") },
                    "\(theme.rawValue): \(serving)")
            Self.assertButtons(["Copy the address", "Copy the code", "Copy the link", "New code"],
                               in: serving, theme: theme)
            try await Self.capture("serving", of: model, theme: theme, defaults: defaults, baseline: baseline, to: folder)

            remote.startRename(Self.device)
            let editing = try await MultiplayerAX.nodes(of: Self.panel(model, defaults: defaults))
            #expect(editing.contains { $0.role == "AXTextField" && $0.label == "Device name" })
            #expect(!editing.contains { $0.label == "Rename Test tablet" })
            Self.assertButtons(["Save name", "Cancel"], in: editing, theme: theme)
            #expect(helper.count(.remoteRename) == 0)
            try await Self.capture("rename", of: model, theme: theme, defaults: defaults, baseline: baseline, to: folder)
            await remote.rename(to: "Kitchen tablet")?.value
            await model.settle()
            #expect(helper.lastInput(.remoteRename) == ["device": Self.device, "name": "Kitchen tablet"])
            #expect(remote.devices.contains { $0.id == Self.device && $0.name == "Kitchen tablet" })

            remote.askRevoke(Self.device)
            let confirming = try await MultiplayerAX.nodes(of: Self.panel(model, defaults: defaults))
            #expect(confirming.contains { ($0.label + $0.value).contains("Revoke Kitchen tablet?") })
            Self.assertButtons(["Keep", "Revoke"], in: confirming, theme: theme)
            #expect(helper.count(.remoteRevoke) == 0)
            try await Self.capture("revoke", of: model, theme: theme, defaults: defaults, baseline: baseline, to: folder)

            remote.cancelRevoke()
            #expect(remote.confirmingRevoke == nil && remote.devices.count == 2 && helper.count(.remoteRevoke) == 0)
            remote.askRevoke(Self.device)
            await remote.confirmRevoke()?.value
            await model.settle()
            #expect(helper.lastInput(.remoteRevoke) == ["device": Self.device])
            #expect(remote.devices.map(\.id) == ["D1"])

            remote.setRunning(false)
            await model.settle()
            #expect(helper.count(.remoteDisable) == 1 && !remote.isRunning && remote.livePairing == nil)
            #expect(remote.devices.map(\.id) == ["D1"])
        }

        for state in ["off", "serving", "rename", "revoke"] {
            let baseline = try Data(contentsOf: folder.appendingPathComponent("\(state)-default.png"))
            for theme in [ThemeID.console, .blackGlass] {
                let capture = try Data(contentsOf: folder.appendingPathComponent("\(state)-\(theme.rawValue).png"))
                #expect(capture == baseline, "\(state): \(theme.rawValue) must retain the default tray rendering")
            }
        }
    }
}
