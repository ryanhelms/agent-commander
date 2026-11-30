import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// A harness a third-party plugin contributes: reading it, its readiness for a run, its name and
// accent, and the run form's choice. `HARNESS_RENDER_DIR` also draws its pages:
//
//     HARNESS_RENDER_DIR=/tmp/harnesses swift test --filter HarnessContribution

@MainActor @Suite struct HarnessContributionTests {
    static let frame = """
    {"harnesses":[
      {"id":"claude","name":"Claude Code","managed":true,"verified":true,"installed":true,
       "auth":{"state":"signed_in","source":"status_command"},"acp":{"adapter":"claude-agent-acp","installed":true,"mode":"acp"},
       "login":{"available":true,"display":"claude auth login"}},
      {"id":"acme.plant.agent","name":"Plant  Agent\\n","vendor":"Acme Robotics","kind":"agent","group":"open_source","managed":true,
       "installed":true,"executable":"/opt/homebrew/bin/plant-agent",
       "auth":{"state":"unknown","source":"none","detail":"The plugin's adapter handles sign-in; Commander does not read it."},
       "acp":{"adapter":"plant-acp","installed":true,"mode":"acp"},"install":{"available":false},"login":{"available":false},
       "settings":{"enabled":true,"default_model":""},"models":["plant-large"],
       "plugin":"acme.plant","plugin_version":"0.4.0","accent":"#34D399","changed":"plugin"},
      {"id":"acme.plant.sim","name":"Claude Code","managed":true,"installed":false,"auth":{"state":"not_installed","source":"none"},
       "acp":{"adapter":"plant-sim-acp","installed":true,"mode":"acp"},"plugin":"acme.plant","plugin_version":"0.4.0","accent":"teal"}
    ]}
    """

    @Test func readsThePluginItsVersionAndItsAccent() throws {
        let harnesses = try HarnessSnapshot.decode(Self.frame.utf8)
        #expect(harnesses[0].contribution == nil && !harnesses[0].isContributed)
        let agent = harnesses[1]
        #expect(agent.contribution == Harness.Contribution(plugin: "acme.plant", version: "0.4.0", accent: HarnessAccent(0x34D399)))
        #expect(agent.name == "Plant Agent", "the plugin's name is one plain line")
        #expect(agent.changed == "plugin")
        #expect(agent.spoken == "Plant Agent, Acme Robotics · Agent, Adapter ready, from the plugin acme.plant")
        // A name that reads as a built-in harness says it is a plugin's; an accent that is not
        // #RRGGBB is read as none.
        #expect(harnesses[2].name == "Claude Code (plugin)")
        #expect(harnesses[2].contribution?.accent == nil)
    }

    @Test func aPluginsTextIsOnePlainLine() {
        #expect(HarnessName.plainLine("  Plant\u{202E}\tAgent\n\nv2 ") == "Plant Agent v2")
        #expect(HarnessName.plainLine(String(repeating: "x", count: 90)).count == HarnessName.contributedLimit)
        #expect(HarnessName.contributed("", id: "acme.plant.agent") == "acme.plant.agent")
        #expect(HarnessName.contributed("CODEX", id: "a.b") == "CODEX (plugin)")
        #expect(HarnessName.contributed("Plant Agent", id: "a.b") == "Plant Agent")
        #expect(HarnessAccent(text: "#34d399")?.text == "#34D399")
        for bad in ["34D399", "#34D39", "#34D3999", "#GGGGGG", "red", ""] { #expect(HarnessAccent(text: bad) == nil) }
    }

    @Test func aPluginsHarnessIsReadyWithoutASignIn() throws {
        let harnesses = try HarnessSnapshot.decode(Self.frame.utf8)
        var agent = harnesses[1]
        #expect(agent.isReady, "installed, adapter in place, turned on")
        #expect(agent.state.title == "Adapter ready" && !agent.needsSignIn)
        agent.acp = Harness.ACP(adapter: "plant-acp", installed: false, mode: .adapterMissing)
        #expect(!agent.isReady && agent.state.title == "Adapter not found" && agent.cantRun)
        agent = harnesses[1]
        agent.settings.enabled = false
        #expect(!agent.isReady)
        agent = harnesses[1]
        agent.runBlocker = "The plugin is disabled."
        #expect(!agent.isReady)
        agent = harnesses[1]
        agent.installed = false
        #expect(!agent.isReady && agent.state.title == "Not installed")

        // A harness Agent Commander knows itself still needs its sign-in.
        var claude = harnesses[0]
        #expect(claude.isReady)
        claude.auth.state = .unknown
        #expect(!claude.isReady && claude.state.title == "Unknown")
        claude.auth.state = .signedOut
        #expect(!claude.isReady)
    }

    @Test func theRunFormOffersAReadyPluginHarnessAndSaysWhereItIsFrom() throws {
        var context = HarnessesContext()
        context.harnesses = try HarnessSnapshot.decode(Self.frame.utf8)
        let rows = try #require(context.runHarnesses)
        #expect(rows.map(\.id) == ["claude", "acme.plant.agent", "acme.plant.sim"])
        #expect(rows[0].plugin == nil && rows[0].state == "Signed in" && rows[0].canSignIn == false)
        #expect(rows[1].plugin == "acme.plant" && rows[1].isReady && rows[1].state == "Ready" && !rows[1].canSignIn)
        #expect(!rows[2].isReady && rows[2].state == "Not installed")

        var setup = RunSetupCapabilities()
        setup.harnesses = rows
        #expect(setup.startChoices.map(\.id) == ["claude", "acme.plant.agent"], "only a ready plugin harness can be chosen")
        #expect(setup.startBlock(harness: "claude") == nil && setup.startBlock(harness: "acme.plant.agent") == nil)
        #expect(setup.startBlock(harness: "acme.plant.sim")?.contains("not installed") == true)
        #expect(setup.startBlock(harness: "gone.harness")?.contains("no longer available") == true)

        // Claude signed out holds a Claude run back and leaves the plugin's harness alone.
        context.harnesses[0].auth.state = .signedOut
        setup.harnesses = context.runHarnesses
        #expect(setup.coordinatorBlock != nil && setup.startBlock(harness: "claude") == setup.coordinatorBlock)
        #expect(setup.startBlock(harness: "acme.plant.agent") == nil)
    }

    @Test func aRunNamesItsHarnessAsTheClient() {
        #expect(ServiceClient.runFields(path: "/code/relay", task: "t", title: nil)["client"] == "claude")
        let fields = ServiceClient.runFields(path: "/code/relay", task: "t", title: " Retries ", client: "acme.plant.agent")
        #expect(fields == ["project": "relay", "path": "/code/relay", "task": "t", "client": "acme.plant.agent", "title": "Retries"])
        #expect(ServiceClient.runFields(projectID: "p1", task: "t", title: nil, client: "acme.plant.agent")
                == ["project_id": "p1", "task": "t", "client": "acme.plant.agent"])
    }

    @Test func anUntrustedAccentStaysLegibleAndNeverTakesAnotherHarnesssColour() {
        let protected = HarnessAccentStore.protectedAccents
        // Used as asked.
        let mint = HarnessAccentStore.vet(HarnessAccent(0x34D399), taken: protected)
        #expect(mint.accent == HarnessAccent(0x34D399) && mint.standing == .asIs)
        // Too dark for dark chrome: lifted to the luminance floor.
        let navy = HarnessAccentStore.vet(HarnessAccent(0x1E3A8A), taken: protected)
        #expect(navy.standing == .lightened)
        #expect((navy.accent?.luminance ?? 0) >= HarnessAccentTokens.minimumAccentLuminance)
        #expect(HarnessAccentStore.vet(HarnessAccent(0x000000), taken: protected).standing == .lightened)
        // Claude's, Codex's and the attention colour are refused, exactly or nearly.
        for hex in [HarnessAccentTokens.claude, HarnessAccentTokens.codex, HarnessAccentTokens.attentionReference, 0xD87656] {
            let result = HarnessAccentStore.vet(HarnessAccent(hex), taken: protected)
            #expect(result.accent == nil && result.standing == .replaced)
        }
        // Two harnesses that ask for one colour: the first by ID keeps it, whatever the order.
        let asked = [(id: "b.second", accent: HarnessAccent(0x34D399)), (id: "a.first", accent: HarnessAccent(0x34D399))]
        let all = HarnessAccentStore.vetAll(asked)
        #expect(all["a.first"]?.standing == .asIs && all["b.second"]?.standing == .replaced)
        #expect(HarnessAccentLine.note(.asIs, asked: HarnessAccent(0x34D399)) == nil)
        #expect(HarnessAccentLine.note(.lightened, asked: HarnessAccent(0x1E3A8A))?.contains("#1E3A8A") == true)
    }

    @Test func theStoreGivesAPluginHarnessItsAccentAndForgetsIt() throws {
        let suite = "harness-contribution-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = HarnessAccentStore(defaults: defaults)
        let client = AgentClient("acme.plant.agent")
        let allocated = store.accent(for: client)
        store.setContributed([(id: "acme.plant.agent", accent: HarnessAccent(0x34D399)),
                              (id: "acme.plant.copy", accent: HarnessAccent(HarnessAccentTokens.claude))])
        #expect(store.accent(for: client) == HarnessAccent(0x34D399))
        #expect(store.accent(for: AgentClient("acme.plant.copy")) != HarnessAccent(HarnessAccentTokens.claude),
                "a plugin's harness never wears Claude's colour")
        #expect(store.accent(for: .claude) == HarnessAccent(HarnessAccentTokens.claude))
        // Registering it writes nothing: the accent comes with the harness list, not from disk.
        store.register(client)
        #expect(store.assigned[client.harnessKey] == nil)
        // The person's own choice still comes first.
        let choice = try #require(store.choices(for: client).first)
        store.setOverride(choice.hex, for: client)
        #expect(store.accent(for: client) == HarnessAccent(choice.hex))
        store.setOverride(nil, for: client)
        // The plugin is removed: the harness returns to an allocated colour.
        store.setContributed([])
        #expect(store.accent(for: client) == allocated)
    }

    @Test func aRunShowsThePluginHarnesssOwnName() {
        let names = ContributedHarnessNames()
        names.set([(id: "acme.plant.agent", name: "Plant\nAgent"), (id: "acme.plant.fake", name: "Codex")])
        #expect(names.name(for: "ACME.plant.agent") == "Plant Agent")
        #expect(names.name(for: "acme.plant.fake") == "Codex (plugin)")
        #expect(names.name(for: "claude") == nil)
        names.set([])
        #expect(names.name(for: "acme.plant.agent") == nil)
    }

    @Test func theFeedPublishesIdentityOnlyWhenItChanges() throws {
        let feed = HarnessFeed(fixture: HarnessFixture.harnesses)
        var published: [[String]] = []
        feed.publishIdentity = { list in published.append(list.filter(\.isContributed).map(\.name)) }
        feed.apply(HarnessFixture.harnesses)
        #expect(published.isEmpty, "no plugin harness: nothing to publish")
        feed.apply(HarnessFixture.harnesses + HarnessFixture.contributed)
        #expect(published == [["Plant Agent", "Plant Simulator"]])
        var renamed = HarnessFixture.contributed
        renamed[0].auth.detail = "changed"
        feed.apply(HarnessFixture.harnesses + renamed)
        #expect(published.count == 1, "a change that is not name or accent publishes nothing")
        renamed[0].name = "Plant Agent 2"
        feed.apply(HarnessFixture.harnesses + renamed)
        feed.apply(HarnessFixture.harnesses)
        #expect(published.count == 3 && published.last == [], "a withdrawn harness loses its name and accent")
    }

    @Test func theInspectorSaysWhereAPluginHarnessComesFrom() {
        let agent = HarnessFixture.contributed[0], simulator = HarnessFixture.contributed[1]
        #expect(HarnessDetail.note(for: agent) == "From the plugin acme.plant. Its adapter handles sign-in; Agent Commander doesn’t read it.")
        #expect(HarnessDetail.note(for: simulator).hasPrefix("Install it from https://plant.example.com/simulator."))
        // The built-in harnesses keep their own notes.
        #expect(HarnessDetail.note(for: HarnessFixture.harnesses[2]).hasPrefix("Sign in runs OpenCode’s own command."))
        #expect(HarnessTally(HarnessFixture.harnesses + HarnessFixture.contributed).needsSignIn == HarnessTally(HarnessFixture.harnesses).needsSignIn)
    }

    @Test func theScenarioOpensOnThePluginsHarness() {
        #expect(DesignPreviewScenario.harnessesPlugin.harnessPlace == HarnessPlace.installed)
        let state = ShellPreviewState(scenario: .harnessesPlugin)
        #expect(state.harnessShown == "acme.plant.agent" && state.harnesses.harness("acme.plant.sim") != nil)
        #expect(ShellPreviewState(scenario: .harnesses).harnesses.harnesses.count == HarnessFixture.harnesses.count,
                "the Harnesses scenarios without a plugin are unchanged")
    }

    @Test(.enabled(if: harnessRenderDirectory != nil)) func drawsThePluginHarness() async throws {
        let folder = URL(fileURLWithPath: try #require(harnessRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        _ = NSApplication.shared
        func shell(place: String? = nil, shown: String? = nil) -> some View {
            let state = ShellPreviewState(scenario: .harnessesPlugin)
            if let place { state.selection = place }
            if let shown { state.harnessShown = shown }
            return ShellPreviewPage(store: PreviewStore(scenario: .harnessesPlugin), state: state, chrome: .drawn)
        }
        try await ShellRenderTests.write(shell(), "harnesses-plugin", theme: .console, to: folder)
        try await ShellRenderTests.write(shell(), "harnesses-plugin", theme: .blackGlass, to: folder)
        try await ShellRenderTests.write(shell(place: HarnessPlace.available, shown: "acme.plant.sim"), "harnesses-plugin-available",
                                         theme: .console, to: folder)
        var setup = RunSetupCapabilities()
        var context = HarnessesContext()
        context.harnesses = HarnessFixture.harnesses + HarnessFixture.contributed
        setup.harnesses = context.runHarnesses
        try await ShellRenderTests.write(
            NewRunView(connection: .online, draft: NewRunDraft(path: "/code/relay", task: "Read line 1’s status."), projectName: "Relay",
                       capabilities: setup, create: { _, _, _, _ in }, cancel: {}, signIn: { _ in }, createWithHarness: { _ in }),
            "new-run-plugin-harness", theme: .console, to: folder)
        #expect(FileManager.default.fileExists(atPath: folder.appendingPathComponent("harnesses-plugin-console.png").path))
    }
}
