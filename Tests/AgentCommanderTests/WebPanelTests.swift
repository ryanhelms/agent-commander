import AppKit
import Foundation
import Network
import Testing
import WebKit
@testable import AgentCommander

// The web panel host (plugin platform, item 6.8). The first suite checks the rules as values.
// The second loads a panel in a real web view and checks what the panel can and cannot do,
// against a server on this Mac only: no test reaches the internet.

@Suite struct WebPanelPolicyTests {
    @Test func aDeclaredHostBecomesARuleAndAnythingElseIsRefused() {
        let plain = WebPanelHostRule("API.Example.com")
        #expect(plain?.host == "api.example.com" && plain?.isWildcard == false && plain?.port == nil)
        #expect(plain?.sources == ["https://api.example.com", "wss://api.example.com"])
        #expect(plain?.filters == ["^https://api\\.example\\.com/", "^wss://api\\.example\\.com/"])
        let wild = WebPanelHostRule("*.atlassian.net")
        #expect(wild?.isWildcard == true && wild?.sources.first == "https://*.atlassian.net")
        #expect(wild?.filters.first == "^https://[a-z0-9.-]+\\.atlassian\\.net/")
        let local = WebPanelHostRule("localhost:8891")
        #expect(local?.isLoopback == true && local?.schemes == ["https", "wss", "http", "ws"])
        #expect(local?.sources.contains("http://localhost:8891") == true)
        for bad in ["", "*", "*.", "https://example.com", "example.com/path", "exa mple.com", "example..com", ".example.com",
                    "-a.example.com", "example.com:0", "example.com:99999", "example.com:", "a@b.com", "exämple.com"] {
            #expect(WebPanelHostRule(bad) == nil, "\(bad) must not become a rule")
        }
        let spec = WebPanelSpec(plugin: "acme.plant", page: "acme.plant.lines", entry: "panel/index.html",
                                hosts: ["plant.example.com", "plant.example.com", "http://nope"])
        #expect(spec.rules.count == 1 && spec.refusedHosts == ["http://nope"])
    }

    @Test func aRuleAllowsOnlyItsOwnHostSchemeAndPort() throws {
        let plain = try #require(WebPanelHostRule("api.example.com"))
        #expect(plain.allows(URL(string: "https://api.example.com/v1")!))
        #expect(plain.allows(URL(string: "wss://api.example.com/socket")!))
        #expect(!plain.allows(URL(string: "http://api.example.com/v1")!), "only a loopback host is reached without TLS")
        #expect(!plain.allows(URL(string: "https://api.example.com:8443/v1")!))
        #expect(!plain.allows(URL(string: "https://api.example.com.evil.test/v1")!))
        #expect(!plain.allows(URL(string: "https://evil.test/api.example.com/")!))
        #expect(!plain.allows(URL(string: "https://user@api.example.com/")!))
        let wild = try #require(WebPanelHostRule("*.example.com"))
        #expect(wild.allows(URL(string: "https://a.b.example.com/")!) && !wild.allows(URL(string: "https://example.com/")!))
        #expect(!wild.allows(URL(string: "https://notexample.com/")!))
        let local = try #require(WebPanelHostRule("localhost:8891"))
        #expect(local.allows(URL(string: "http://localhost:8891/x")!) && !local.allows(URL(string: "http://localhost:8892/x")!))
        #expect(!local.allows(URL(string: "http://127.0.0.1:8891/x")!), "another name for the same machine is another host")
        // The filters read a URL the same way the rule does.
        for (rule, url, allowed) in [(plain, "https://api.example.com/v1", true), (plain, "https://api.example.com.evil.test/", false),
                                     (plain, "https://evil.test/?https://api.example.com/", false),
                                     (wild, "https://a.example.com/", true), (wild, "https://example.com/", false),
                                     (wild, "https://evil.test/.example.com/", false), (local, "http://localhost:8891/", true),
                                     (local, "http://localhost:88910/", false)] {
            let matches = try rule.filters.contains { try NSRegularExpression(pattern: $0).firstMatch(in: url, range: NSRange(url.startIndex..., in: url)) != nil }
            #expect(matches == allowed, "\(url)")
        }
    }

    @Test func thePolicyRefusesEverythingThatIsNotDeclared() throws {
        let none = WebPanelPolicy.contentSecurityPolicy(plugin: "acme.plant", rules: [])
        #expect(none.hasPrefix("default-src 'none'; "))
        #expect(none.contains("connect-src 'self' agentcommander-panel://acme.plant;"), "with nothing declared, only its own files")
        #expect(none.contains("frame-src 'none'") && none.contains("object-src 'none'"))
        #expect(none.contains("form-action 'none'") && none.contains("base-uri 'none'") && none.contains("worker-src 'none'"))
        #expect(none.contains("script-src 'self' agentcommander-panel://acme.plant;"), "scripts come from the package only")
        #expect(!none.contains("unsafe-eval") && !none.contains("script-src 'self' agentcommander-panel://acme.plant 'unsafe-inline'"))
        #expect(!none.contains("*") && !none.contains("http:") && !none.contains("https:"))
        let some = WebPanelPolicy.contentSecurityPolicy(plugin: "acme.plant", rules: WebPanelHostRule.rules(["plant.example.com"]))
        #expect(some.contains("connect-src 'self' agentcommander-panel://acme.plant https://plant.example.com wss://plant.example.com;"))

        let rules = try #require(try JSONSerialization.jsonObject(with: Data(
            WebPanelPolicy.contentRules(plugin: "acme.plant", rules: WebPanelHostRule.rules(["plant.example.com"])).utf8)) as? [[String: Any]])
        let filters = rules.compactMap { ($0["trigger"] as? [String: Any])?["url-filter"] as? String }
        let actions = rules.compactMap { ($0["action"] as? [String: Any])?["type"] as? String }
        #expect(filters == [".*", "^agentcommander-panel://acme\\.plant/", "^data:", "^https://plant\\.example\\.com/", "^wss://plant\\.example\\.com/"])
        #expect(actions.first == "block" && actions.dropFirst().allSatisfy { $0 == "ignore-previous-rules" })
        let headers = WebPanelPolicy.headers(plugin: "acme.plant", rules: [], mimeType: "text/html; charset=utf-8", length: 3)
        #expect(headers["X-Content-Type-Options"] == "nosniff" && headers["Cache-Control"] == "no-store")
        #expect(headers["Content-Security-Policy"] == none)
    }

    @Test func aPanelFileIsAPathInsideThePackage() {
        #expect(WebPanelPolicy.packagePath("panel/index.html") == "panel/index.html")
        for bad in ["", "/etc/hosts", "../secret", "panel/../../secret", "panel//x.js", "panel/.env", ".git/config", "panel/x y.js",
                    "panel\\x.js", "panel/x.js?y", "panel/%2e%2e/x", String(repeating: "a", count: 513)] {
            #expect(WebPanelPolicy.packagePath(bad) == nil, "\(bad) is not a package path")
        }
        #expect(WebPanelPolicy.mimeType(for: "panel/index.html") == "text/html; charset=utf-8")
        #expect(WebPanelPolicy.mimeType(for: "panel/app.MJS") == "text/javascript; charset=utf-8")
        #expect(WebPanelPolicy.mimeType(for: "bin/acme-plant") == nil && WebPanelPolicy.mimeType(for: "a.b/tool") == nil)
        #expect(WebPanelPolicy.mimeType(for: "panel/run.sh") == nil && WebPanelPolicy.mimeType(for: "panel/x.wasm") == nil)

        #expect(WebPanelPolicy.url(plugin: "acme.plant", path: "panel/index.html")?.absoluteString == "agentcommander-panel://acme.plant/panel/index.html")
        #expect(WebPanelPolicy.url(plugin: "Acme Plant", path: "panel/index.html") == nil)
        #expect(WebPanelPolicy.url(plugin: "acme.plant", path: "../x.html") == nil)
        func path(_ text: String) -> String? { URL(string: text).flatMap { WebPanelPolicy.path(of: $0, plugin: "acme.plant") } }
        #expect(path("agentcommander-panel://acme.plant/panel/index.html") == "panel/index.html")
        #expect(path("agentcommander-panel://other.plugin/panel/index.html") == nil, "another plugin's files")
        #expect(path("agentcommander-panel://acme.plant/panel/%2e%2e/x.html") == nil)
        #expect(path("agentcommander-panel://acme.plant/panel/..%2fx.html") == nil)
        #expect(path("agentcommander-panel://user@acme.plant/panel/index.html") == nil)
        #expect(path("agentcommander-panel://acme.plant:80/panel/index.html") == nil)
        #expect(path("file:///etc/hosts") == nil && path("https://acme.plant/panel/index.html") == nil)
    }

    @Test func theBridgeTakesTwoMessageTypes() {
        #expect(WebPanelMessage.parse(["type": "ready"]) == .success(.ready))
        #expect(WebPanelMessage.parse(["type": "command", "command": "lines.read"]) == .success(.command(name: "lines.read", args: nil)))
        #expect(WebPanelMessage.parse(["type": "command", "command": "lines.read", "args": ["line": 2]])
            == .success(.command(name: "lines.read", args: "{\"line\":2}")))
        #expect(WebPanelMessage.parse("ready") == .failure(.notAnObject))
        #expect(WebPanelMessage.parse(["type": 1]) == .failure(.notAnObject))
        #expect(WebPanelMessage.parse(["type": "ready", "extra": true]) == .failure(.unknownType))
        #expect(WebPanelMessage.parse(["type": "token"]) == .failure(.unknownType))
        #expect(WebPanelMessage.parse(["type": "open", "url": "file:///etc/hosts"]) == .failure(.unknownType))
        #expect(WebPanelMessage.parse(["type": "command", "command": "Lines Read"]) == .failure(.badCommand))
        #expect(WebPanelMessage.parse(["type": "command", "command": "a", "args": [1, 2]]) == .failure(.badCommand))
        #expect(WebPanelMessage.parse(["type": "command", "command": "a", "socket": "/tmp/x"]) == .failure(.badCommand))
        #expect(WebPanelMessage.parse(["type": "command", "command": "a", "args": ["when": Date()]]) == .failure(.notAnObject))
        let large = String(repeating: "x", count: WebPanelPolicy.messageLimit)
        #expect(WebPanelMessage.parse(["type": "command", "command": "a", "args": ["text": large]]) == .failure(.tooLarge))
    }

    @Test func aPanelThatSendsTooMuchIsHeldBack() {
        var budget = WebPanelMessageBudget()
        let start = Date(timeIntervalSince1970: 1_000)
        let admitted = (0..<WebPanelPolicy.messagesPerSecond).map { _ in budget.admit(at: start) }
        let over = budget.admit(at: start.addingTimeInterval(0.5))
        let later = budget.admit(at: start.addingTimeInterval(1.01))
        #expect(admitted.allSatisfy { $0 } && !over && later)
        let begun = (0..<WebPanelPolicy.commandsInFlight).map { _ in budget.begin() }
        let full = budget.begin()
        budget.end()
        let again = budget.begin()
        #expect(begun.allSatisfy { $0 } && !full && again)
    }

    @Test func theThemeBecomesCSSVariables() throws {
        #expect(WebPanelTheme.css(ThemeColor(hex: 0x0A0B0D)) == "#0a0b0d")
        #expect(WebPanelTheme.css(ThemeColor(hex: 0xFFFFFF, opacity: 0.5)) == "rgba(255, 255, 255, 0.5)")
        for theme in [Theme.console, Theme.blackGlass] {
            let variables = WebPanelTheme.variables(theme)
            let byName = Dictionary(uniqueKeysWithValues: variables.map { ($0.name, $0.value) })
            #expect(byName.count == variables.count, "every variable once")
            for role in ["window", "panel", "well", "hair", "border", "foreground", "secondary", "focus", "working", "attention",
                         "failure", "selection", "on-accent", "live"] {
                #expect(byName["--ac-color-\(role)"] != nil, "\(role)")
            }
            #expect(byName["--ac-color-window"] == WebPanelTheme.css(theme.color.window))
            #expect(byName["--color-background-primary"] == byName["--ac-color-window"], "the MCP Apps name carries the same value")
            #expect(byName["--color-text-primary"] == byName["--ac-color-foreground"])
            #expect(byName["--ac-type-body-size"]?.hasSuffix("px") == true && byName["--ac-radius-tile"]?.hasSuffix("px") == true)
            // Every value is plain CSS: nothing that could end the JSON literal or a declaration.
            #expect(variables.allSatisfy { !$0.value.contains(";") && !$0.value.contains("<") && !$0.value.contains("\n") })
            #expect(WebPanelTheme.isDark(theme))
            #expect(WebPanelTheme.script(theme).contains("\"--ac-color-window\":\"\(WebPanelTheme.css(theme.color.window))\""))
        }
        #expect(WebPanelTheme.script(.console) != WebPanelTheme.script(.blackGlass))
    }

    @Test func aPanelPageSaysWhatItMayReach() {
        #expect(WebPanelNote.network(WebPanelFixture.spec()) == "It can’t reach the network.")
        #expect(WebPanelNote.network(WebPanelFixture.spec(hosts: ["plant.example.com", "*.example.org"]))
            == "It can reach plant.example.com and *.example.org, and nothing else on the network.")
        #expect(WebPanelNote.subtitle(plugin: "Plant Monitor", spec: WebPanelFixture.spec())
            == "Plant Monitor draws this panel itself, in a sandbox. It can’t reach the network.")
    }

    @MainActor @Test func aPanelPlaceResolvesToItsEntryFile() throws {
        var registry = PluginPlaceTests.registry([
            PluginPlaceTests.entry("acme.plant", "pages", .object(["id": .string("acme.plant.lines"), "title": .string("Line status"),
                                                                    "kind": .string("panel"), "entry": .string("panel/index.html")])),
            PluginPlaceTests.entry("acme.plant", "nav.places", PluginPlaceTests.place("acme.plant.lines", page: "acme.plant.lines"))
        ], names: ["acme.plant": "Plant Monitor"])
        let target = try #require(registry.thirdPartyPage(for: "acme.plant.lines"))
        #expect(target.kind == .panel && target.entry == "panel/index.html" && target.plugin == "acme.plant")
        #expect(registry.pages(for: "acme.plant.lines").map(\.id) == ["acme.plant.lines"], "the kernel's host draws it")
        registry.thirdPartyIsOffline = true
        #expect(registry.pages(for: "acme.plant.lines").isEmpty, "its files come from the service")
    }
}

/// A web server on this Mac for the network tests. It answers every request with "ok" and
/// remembers the Host header of each, so a test can show a request never arrived.
final class WebPanelLoopbackServer: @unchecked Sendable {
    private let listener: NWListener
    private let lock = NSLock()
    private var seen: [String] = []
    private(set) var port = 0

    init() async throws {
        let parameters = NWParameters.tcp
        parameters.acceptLocalOnly = true
        listener = try NWListener(using: parameters, on: .any)
        listener.newConnectionHandler = { [weak self] connection in self?.serve(connection) }
        let listener = listener
        try await withCheckedThrowingContinuation { (ready: CheckedContinuation<Void, Error>) in
            let once = NSLock()
            nonisolated(unsafe) var resumed = false
            listener.stateUpdateHandler = { state in
                once.lock()
                defer { once.unlock() }
                guard !resumed else { return }
                switch state {
                case .ready:
                    resumed = true
                    ready.resume()
                case .failed(let error), .waiting(let error):
                    resumed = true
                    ready.resume(throwing: error)
                default: break
                }
            }
            listener.start(queue: .global())
        }
        port = Int(listener.port?.rawValue ?? 0)
    }

    deinit { listener.cancel() }

    /// The Host header of every request so far.
    var hosts: [String] {
        lock.lock()
        defer { lock.unlock() }
        return seen
    }

    private func serve(_ connection: NWConnection) {
        connection.start(queue: .global())
        connection.receive(minimumIncompleteLength: 1, maximumLength: 16 << 10) { [weak self] data, _, _, _ in
            let request = String(decoding: data ?? Data(), as: UTF8.self)
            let host = request.split(separator: "\r\n").first { $0.lowercased().hasPrefix("host:") }
                .map { $0.dropFirst(5).trimmingCharacters(in: .whitespaces) } ?? "?"
            if let self {
                self.lock.lock()
                self.seen.append(host)
                self.lock.unlock()
            }
            let answer = "HTTP/1.1 200 OK\r\nAccess-Control-Allow-Origin: *\r\nContent-Type: text/plain\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok"
            connection.send(content: Data(answer.utf8), completion: .contentProcessed { _ in connection.cancel() })
        }
    }
}

let webPanelRenderDirectory = ProcessInfo.processInfo.environment["PLUGIN_RENDER_DIR"]

@MainActor @Suite(.serialized) struct WebPanelHostTests {
    /// Loads a panel and waits until it shows or fails.
    static func panel(hosts: [String] = [], files: [String: String] = WebPanelFixture.files, theme: Theme = .console,
                      enforcement: WebPanelController.Enforcement = .all,
                      command: @escaping WebPanelCommand = WebPanelFixture.command) async throws -> WebPanelController {
        _ = NSApplication.shared
        let controller = WebPanelController(spec: WebPanelFixture.spec(hosts: hosts), theme: theme, files: WebPanelFixture.source(files),
                                            command: command, enforcement: enforcement)
        controller.webView.frame = NSRect(x: 0, y: 0, width: 760, height: 420)
        await controller.load()
        for _ in 0..<200 where controller.phase == .loading { try await Task.sleep(for: .milliseconds(50)) }
        return controller
    }

    /// Runs script in the panel's own world, as the panel's script would.
    static func run(_ script: String, _ arguments: [String: Any] = [:], in controller: WebPanelController) async throws -> Any? {
        try await controller.webView.callAsyncJavaScript(script, arguments: arguments, in: nil, contentWorld: .page)
    }

    /// Fetches a URL from the panel and says what came back: the body, or "blocked".
    static func fetch(_ url: String, in controller: WebPanelController) async throws -> String {
        let script = """
        try {
          const controller = new AbortController();
          const timer = setTimeout(() => controller.abort(), 4000);
          const response = await fetch(url, { signal: controller.signal, cache: "no-store" });
          clearTimeout(timer);
          return await response.text();
        } catch (error) { return "blocked"; }
        """
        return try #require(try await run(script, ["url": url], in: controller) as? String)
    }

    @Test func theFixturePanelDrawsInTheTheme() async throws {
        for theme in [Theme.console, Theme.blackGlass] {
            let controller = try await Self.panel(theme: theme)
            #expect(controller.phase == .shown)
            #expect(try await Self.run("return document.documentElement.dataset.panel", in: controller) as? String == "drawn",
                    "the panel's own script ran")
            #expect(try await Self.run("return document.querySelectorAll('#lines li').length", in: controller) as? Int == 3)
            let window = try await Self.run("return getComputedStyle(document.documentElement).getPropertyValue('--ac-color-window').trim()",
                                            in: controller) as? String
            #expect(window == WebPanelTheme.css(theme.color.window))
            // The panel's stylesheet names no colour of its own, so its background is the theme's.
            let hex = theme.color.window.hex
            let expected = "rgb(\((hex >> 16) & 0xff), \((hex >> 8) & 0xff), \(hex & 0xff))"
            #expect(try await Self.run("return getComputedStyle(document.body).backgroundColor", in: controller) as? String == expected)
            #expect(try await Self.run("return document.documentElement.getAttribute('data-theme')", in: controller) as? String == "dark")
            controller.close()
        }
    }

    @Test func aChangeOfThemeReachesAPanelThatShows() async throws {
        let controller = try await Self.panel(theme: .console)
        controller.apply(.blackGlass)
        var value: String?
        for _ in 0..<40 {
            value = try await Self.run("return getComputedStyle(document.documentElement).getPropertyValue('--ac-color-window').trim()",
                                       in: controller) as? String
            if value == WebPanelTheme.css(Theme.blackGlass.color.window) { break }
            try await Task.sleep(for: .milliseconds(50))
        }
        #expect(value == WebPanelTheme.css(Theme.blackGlass.color.window))
        controller.close()
    }

    @Test func aPanelCannotReachAnUndeclaredHost() async throws {
        let server = try await WebPanelLoopbackServer()
        let declared = "http://localhost:\(server.port)/declared"
        let undeclared = "http://127.0.0.1:\(server.port)/undeclared"
        // Each block alone, then both: the same server under a declared and an undeclared name.
        for enforcement in [WebPanelController.Enforcement.all, .contentRules, .contentSecurityPolicy] {
            let controller = try await Self.panel(hosts: ["localhost:\(server.port)"], enforcement: enforcement)
            #expect(controller.phase == .shown)
            let before = server.hosts.count
            #expect(try await Self.fetch(declared, in: controller) == "ok", "the declared host answers, so a block is the host's doing")
            #expect(try await Self.fetch(undeclared, in: controller) == "blocked")
            // An image and a form are other ways out.
            _ = try await Self.run("""
            await new Promise((done) => { const image = new Image(); image.onload = done; image.onerror = done; image.src = url; setTimeout(done, 1500); });
            """, ["url": undeclared + "/image.png"], in: controller)
            _ = try await Self.run("""
            const form = document.createElement("form"); form.action = url; form.method = "post"; document.body.appendChild(form);
            form.submit(); await new Promise((done) => setTimeout(done, 400));
            """, ["url": undeclared + "/form"], in: controller)
            _ = try await Self.run("""
            navigator.sendBeacon && navigator.sendBeacon(url, "x"); await new Promise((done) => setTimeout(done, 300));
            """, ["url": undeclared + "/beacon"], in: controller)
            let arrived = server.hosts.dropFirst(before)
            #expect(arrived.contains("localhost:\(server.port)"))
            #expect(!arrived.contains { $0.hasPrefix("127.0.0.1") }, "no request reached the undeclared host (\(enforcement.rawValue))")
            #expect(controller.webView.url == controller.entryURL, "the panel is still on its own page")
            controller.close()
        }
    }

    @Test func aPanelThatDeclaresNothingHasNoNetwork() async throws {
        let server = try await WebPanelLoopbackServer()
        let controller = try await Self.panel()
        #expect(try await Self.fetch("http://localhost:\(server.port)/x", in: controller) == "blocked")
        #expect(try await Self.fetch("http://127.0.0.1:\(server.port)/x", in: controller) == "blocked")
        let socket = try await Self.run("""
        return await new Promise((done) => {
          try {
            const socket = new WebSocket(url);
            socket.onopen = () => done("open"); socket.onerror = () => done("blocked");
            setTimeout(() => done("blocked"), 1500);
          } catch (error) { done("blocked"); }
        });
        """, ["url": "ws://127.0.0.1:\(server.port)/socket"], in: controller) as? String
        #expect(socket == "blocked")
        #expect(server.hosts.isEmpty, "nothing left the web view")
        // A peer connection would go around both blocks, so the panel has none, in any frame.
        let peers = try await Self.run("""
        const frame = document.createElement("iframe"); document.body.appendChild(frame);
        const inner = frame.contentWindow;
        return [typeof RTCPeerConnection, typeof webkitRTCPeerConnection, inner ? typeof inner.RTCPeerConnection : "undefined"].join(" ");
        """, in: controller) as? String
        #expect(peers == "undefined undefined undefined")
        controller.close()
    }

    @Test func aPanelCannotLeaveItsPageOpenAWindowOrReadAFile() async throws {
        let server = try await WebPanelLoopbackServer()
        let controller = try await Self.panel(hosts: ["localhost:\(server.port)"])
        let away = "http://localhost:\(server.port)/away"
        // Even a declared host is for requests, never for the page itself.
        _ = try await Self.run("location.href = url; await new Promise((done) => setTimeout(done, 500));", ["url": away], in: controller)
        #expect(controller.webView.url == controller.entryURL)
        #expect(controller.refusals.contains { $0.kind == .navigation && $0.detail.contains("/away") })
        #expect(!server.hosts.contains { _ in true }, "the navigation never left the web view")

        let opened = try await Self.run("return window.open(url) === null ? 'refused' : 'opened'", ["url": away], in: controller) as? String
        #expect(opened == "refused")

        _ = try await Self.run("""
        const frame = document.createElement("iframe"); frame.src = url; document.body.appendChild(frame);
        await new Promise((done) => setTimeout(done, 500));
        """, ["url": away + "/frame"], in: controller)
        #expect(server.hosts.isEmpty, "a frame is not loaded")

        #expect(try await Self.fetch("file:///etc/hosts", in: controller) == "blocked")
        _ = try await Self.run("location.href = 'file:///etc/hosts'; await new Promise((done) => setTimeout(done, 400));", in: controller)
        #expect(controller.webView.url == controller.entryURL)
        #expect(try await Self.run("return document.documentElement.dataset.panel", in: controller) as? String == "drawn")
        controller.close()
    }

    @Test func thePanelSchemeServesOnlyThisPluginsListedFiles() async throws {
        final class Asked: @unchecked Sendable {
            private let lock = NSLock()
            private var list: [String] = []
            func add(_ path: String) { lock.lock(); list.append(path); lock.unlock() }
            var all: [String] { lock.lock(); defer { lock.unlock() }; return list }
        }
        let asked = Asked()
        var files = WebPanelFixture.files
        files["panel/data.json"] = "{\"lines\":3}"
        files["bin/acme-plant"] = "binary"
        files["panel/run.sh"] = "#!/bin/sh"
        let source = WebPanelFixture.source(files)
        _ = NSApplication.shared
        let controller = WebPanelController(spec: WebPanelFixture.spec(), theme: .console,
                                            files: { path in asked.add(path); return try await source(path) },
                                            command: WebPanelFixture.command)
        await controller.load()
        for _ in 0..<200 where controller.phase == .loading { try await Task.sleep(for: .milliseconds(50)) }
        #expect(controller.phase == .shown)
        #expect(try await Self.fetch("data.json", in: controller) == "{\"lines\":3}", "a listed file of the package is read")
        #expect(try await Self.fetch("../bin/acme-plant", in: controller) == "blocked" || !asked.all.contains("bin/acme-plant"))
        for url in ["run.sh", "%2e%2e/%2e%2e/etc/hosts", "agentcommander-panel://other.plugin/panel/index.html",
                    "agentcommander-panel://acme.plant/panel/../../etc/hosts", ".env"] {
            _ = try await Self.fetch(url, in: controller)
        }
        #expect(Set(asked.all).isSubset(of: ["panel/index.html", "panel/panel.css", "panel/panel.js", "panel/data.json"]),
                "the host asked its source only for listed files inside the package: \(asked.all)")
        #expect(!controller.webView.configuration.websiteDataStore.isPersistent)
        controller.close()
    }

    @Test func inlineScriptAndEvalDoNotRun() async throws {
        var files = WebPanelFixture.files
        files["panel/index.html"] = """
        <!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="panel.css"></head>
        <body><p id="p" onclick="document.documentElement.dataset.handler = 'ran'">x</p>
        <script>document.documentElement.dataset.inline = "ran";</script>
        <script src="panel.js"></script></body></html>
        """
        files["panel/panel.js"] = """
        document.documentElement.dataset.panel = "drawn";
        try { document.documentElement.dataset.evaluated = String(eval("1 + 1")); } catch (error) { document.documentElement.dataset.evaluated = "refused"; }
        document.getElementById("p").click();
        """
        let controller = try await Self.panel(files: files)
        #expect(try await Self.run("return document.documentElement.dataset.panel", in: controller) as? String == "drawn")
        #expect(try await Self.run("return document.documentElement.dataset.inline || 'not run'", in: controller) as? String == "not run")
        #expect(try await Self.run("return document.documentElement.dataset.handler || 'not run'", in: controller) as? String == "not run")
        #expect(try await Self.run("return document.documentElement.dataset.evaluated", in: controller) as? String == "refused")
        controller.close()
    }

    @Test func theBridgeAnswersWithValuesAndRefusesTheRest() async throws {
        final class Sent: @unchecked Sendable {
            private let lock = NSLock()
            private var list: [String] = []
            func add(_ text: String) { lock.lock(); list.append(text); lock.unlock() }
            var all: [String] { lock.lock(); defer { lock.unlock() }; return list }
        }
        let sent = Sent()
        let controller = try await Self.panel(hosts: ["plant.example.com"]) { name, args in
            sent.add("\(name) \(args ?? "-")")
            return "{\"lines\":3}"
        }
        let context = try #require(try await Self.run("return await window.agentCommander.ready()", in: controller) as? [String: Any])
        #expect(Set(context.keys) == ["version", "plugin", "page", "theme", "network"])
        #expect(context["plugin"] as? String == "acme.plant" && context["network"] as? [String] == ["plant.example.com"])
        // Nothing of the service is in the context, whatever its key.
        let text = String(decoding: try JSONSerialization.data(withJSONObject: context), as: UTF8.self).lowercased()
        #expect(!text.contains("sock") && !text.contains("token") && !text.contains("/users/") && !text.contains("bearer"))

        let answer = try await Self.run("return await window.agentCommander.command('lines.read', { line: 2 })", in: controller) as? [String: Any]
        #expect(answer?["lines"] as? Int == 3 && sent.all == ["lines.read {\"line\":2}"])

        func refused(_ script: String, _ arguments: [String: Any] = [:]) async throws -> String {
            try #require(try await Self.run("try { await \(script); return 'accepted'; } catch (error) { return String(error); }",
                                            arguments, in: controller) as? String)
        }
        let handler = "window.webkit.messageHandlers.agentCommander.postMessage"
        #expect(try await refused("\(handler)({ type: 'socket' })").contains("ready and command"))
        #expect(try await refused("\(handler)('ready')").contains("JSON object"))
        #expect(try await refused("\(handler)({ type: 'command', command: 'a', path: '/etc/hosts' })").contains("command"))
        #expect(try await refused("\(handler)({ type: 'command', command: 'a', args: { text: 'x'.repeat(size) } })",
                                  ["size": WebPanelPolicy.messageLimit]).contains("KiB"))
        #expect(sent.all.count == 1, "a refused message never reaches the plugin")
        #expect(controller.refusals.filter { $0.kind == .message }.count == 4)

        controller.close()
    }

    @Test func aMessageFromOutsideThePanelsPageIsRefused() async throws {
        let controller = WebPanelController(spec: WebPanelFixture.spec(), theme: .console, files: WebPanelFixture.source(),
                                            command: { _, _ in Issue.record("the command must not be sent"); return "{}" })
        let frame = await controller.receive(["type": "command", "command": "a"], fromMainFrame: false,
                                             origin: "agentcommander-panel://acme.plant")
        #expect(frame.0 == nil && frame.1 != nil)
        let origin = await controller.receive(["type": "command", "command": "a"], fromMainFrame: true, origin: "https://evil.test")
        #expect(origin.0 == nil && origin.1 != nil)
        #expect(controller.refusals.count == 2)
        // A plugin's failure reaches the panel as one fixed sentence.
        let failing = WebPanelController(spec: WebPanelFixture.spec(), theme: .console, files: WebPanelFixture.source(),
                                         command: { _, _ in throw ServiceError.offline("The service is unreachable at /private/socket.") })
        let failure = await failing.receive(["type": "command", "command": "a"], fromMainFrame: true,
                                            origin: "agentcommander-panel://acme.plant")
        #expect(failure.1 == "The plugin didn’t answer the command.")
    }

    @Test func aMissingEntryFileFailsWithoutLoadingAnything() async throws {
        let controller = try await Self.panel(files: [:])
        guard case .failed(let reason) = controller.phase else {
            Issue.record("the panel must fail, not \(controller.phase)")
            return
        }
        #expect(reason.contains("panel/index.html"))
        _ = NSApplication.shared
        let wrong = WebPanelController(spec: WebPanelSpec(plugin: "acme.plant", page: "acme.plant.lines", entry: "../outside.html"),
                                       theme: .console, files: WebPanelFixture.source(), command: WebPanelFixture.command)
        await wrong.load()
        guard case .failed = wrong.phase else {
            Issue.record("an entry outside the package must fail")
            return
        }
        #expect(wrong.webView.url == nil)
    }

    @Test(.enabled(if: webPanelRenderDirectory != nil)) func drawsTheFixturePanel() async throws {
        let folder = URL(fileURLWithPath: try #require(webPanelRenderDirectory), isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        for theme in [Theme.console, Theme.blackGlass] {
            let controller = try await Self.panel(theme: theme)
            let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: 760, height: 420), styleMask: [.borderless],
                                  backing: .buffered, defer: false)
            window.contentView = controller.webView
            try await Task.sleep(for: .milliseconds(400))
            let configuration = WKSnapshotConfiguration()
            configuration.rect = CGRect(x: 0, y: 0, width: 760, height: 420)
            let image = try await controller.webView.takeSnapshot(configuration: configuration)
            let data = try #require(image.tiffRepresentation.flatMap(NSBitmapImageRep.init(data:))?.representation(using: .png, properties: [:]))
            try data.write(to: folder.appendingPathComponent(ShellRenderTests.fileName("web-panel-fixture", theme)))
            window.contentView = nil
            controller.close()
        }
    }
}
