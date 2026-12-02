import Observation
import SwiftUI
import WebKit

// The web panel host (plugin platform, item 6.8): a plugin's own HTML in a sandboxed web view.
// The rules it enforces are values in WebPanel.swift. Panel content is untrusted.
//
// ATOMIC LEVEL: one atom, one organism and one page, over a controller.
//
//   WebPanelFiles        reads one package file of the panel. The web view has no other source.
//   WebPanelCommand      sends one command to the panel's own plugin and returns its answer.
//   WebPanelService      the two calls above, for any panel, and the hosts a plugin may reach
//   WebPanelController   owns the web view: its store, its content rules, its file scheme, its
//                        navigation rules and the bridge
//   WebPanelSurface      atom: the web view in the window
//   WebPanelFrame        organism: the surface on a panel, or the reason nothing is drawn
//   WebPanelPlacePage    page: header, what the panel may reach, and the frame
//
// What the web view can do:
//   1. Its site data (cookies, storage, caches) is kept in memory and is gone when the panel
//      closes. Two panels share nothing.
//   2. It loads nothing until its content rule list is installed. A list that can't be built
//      leaves the panel unloaded.
//   3. It reads files only through the panel scheme, which serves this plugin's package files of
//      the listed types and nothing else. It is never given a file URL.
//   4. The main frame stays on the panel's own files. Any other navigation, any frame, any new
//      window and any download is cancelled.
//   5. Its script reaches the host through one message handler with the two message types of
//      `WebPanelMessage`. The host answers with values only: the service's socket, a token or a
//      path never crosses the bridge.
//   6. It gets no camera, microphone, file picker or script dialog, and no peer connection.

/// Reads one package file of a panel by its path. Throws when the file can't be read.
typealias WebPanelFiles = @Sendable (_ path: String) async throws -> Data
/// Sends one command to the panel's plugin: the command and its arguments as JSON text. The
/// answer is JSON text.
typealias WebPanelCommand = @Sendable (_ command: String, _ args: String?) async throws -> String

/// What the page router needs to draw any web panel.
@MainActor struct WebPanelService {
    var files: (_ plugin: String, _ page: String) -> WebPanelFiles
    var command: (_ plugin: String, _ page: String) -> WebPanelCommand
    /// The network hosts a plugin declared and the person consented to.
    var hosts: @MainActor (_ plugin: String) -> [String] = { _ in [] }
}

/// One thing the host refused, kept for the page's note and for tests.
struct WebPanelRefusal: Equatable, Sendable {
    enum Kind: String, Sendable { case navigation, window, download, file, message, dialog, permission }
    let kind: Kind
    let detail: String
}

@Observable @MainActor
final class WebPanelController: NSObject {
    enum Phase: Equatable {
        case idle
        case loading
        case shown
        /// Nothing is drawn, and why.
        case failed(String)
    }

    /// Which of the two network blocks is installed. Both, always, outside tests: a test turns
    /// one off to show the other blocks on its own.
    struct Enforcement: OptionSet, Sendable {
        let rawValue: Int
        static let contentRules = Enforcement(rawValue: 1)
        static let contentSecurityPolicy = Enforcement(rawValue: 2)
        static let all: Enforcement = [.contentRules, .contentSecurityPolicy]
    }

    let spec: WebPanelSpec
    private(set) var phase: Phase = .idle
    private(set) var refusals: [WebPanelRefusal] = []

    @ObservationIgnored let webView: WKWebView
    @ObservationIgnored private let files: WebPanelFiles
    @ObservationIgnored private let command: WebPanelCommand
    @ObservationIgnored private let enforcement: Enforcement
    @ObservationIgnored private var theme: Theme
    @ObservationIgnored private var budget = WebPanelMessageBudget()
    /// The file requests the web view has not withdrawn. An answer for a withdrawn one is dropped.
    @ObservationIgnored private var open = Set<ObjectIdentifier>()
    @ObservationIgnored private var hasRules = false

    /// WebKit preferences the host turns off when they exist: peer connections and media capture.
    static let privateSwitches = ["peerConnectionEnabled", "mediaStreamEnabled"]

    static func setter(for key: String) -> Selector {
        Selector("_set" + key.prefix(1).uppercased() + key.dropFirst() + ":")
    }

    /// Removes the peer connection constructors in every frame, before the panel's script runs.
    static let guardScript = """
    (function () {
      ["RTCPeerConnection", "webkitRTCPeerConnection", "RTCDataChannel", "RTCSessionDescription", "RTCIceCandidate"].forEach(function (name) {
        try { Object.defineProperty(window, name, { value: undefined, writable: false, configurable: false }); } catch (error) {}
      });
    })();
    """

    static let handlerName = "agentCommander"
    /// The script world the host's own script runs in. The panel's script can't reach it.
    static let hostWorld = WKContentWorld.world(name: "agentcommander-host")

    init(spec: WebPanelSpec, theme: Theme, files: @escaping WebPanelFiles, command: @escaping WebPanelCommand,
         enforcement: Enforcement = .all) {
        self.spec = spec
        self.theme = theme
        self.files = files
        self.command = command
        self.enforcement = enforcement
        let configuration = WKWebViewConfiguration()
        // Rule 1: nothing the panel stores outlives it or is shared.
        configuration.websiteDataStore = .nonPersistent()
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = false
        configuration.preferences.isElementFullscreenEnabled = false
        configuration.preferences.isTextInteractionEnabled = true
        configuration.mediaTypesRequiringUserActionForPlayback = .all
        configuration.allowsAirPlayForMediaPlayback = false
        configuration.suppressesIncrementalRendering = false
        // A peer connection goes around the content rules and the CSP. WebKit's switch for it is
        // not public, so it is set only where this WebKit has it; the guard script below removes
        // the constructors either way.
        for key in Self.privateSwitches where configuration.preferences.responds(to: Self.setter(for: key)) {
            configuration.preferences.setValue(false, forKey: key)
        }
        let handler = WebPanelSchemeHandler()
        configuration.setURLSchemeHandler(handler, forURLScheme: WebPanelPolicy.scheme)
        webView = WKWebView(frame: .zero, configuration: configuration)
        super.init()
        handler.controller = self
        webView.navigationDelegate = self
        webView.uiDelegate = self
        webView.allowsBackForwardNavigationGestures = false
        webView.allowsLinkPreview = false
        webView.allowsMagnification = false
        webView.isInspectable = false
        webView.setAccessibilityIdentifier("web-panel-\(spec.plugin)")
        // The bridge takes messages from the panel's own script world. A weak relay, so the web
        // view's content controller never keeps the controller alive.
        configuration.userContentController.addScriptMessageHandler(WebPanelMessageRelay(self), contentWorld: .page,
                                                                    name: Self.handlerName)
        installScripts()
    }

    /// The entry file's address. Nil when the plugin ID or the entry path can't be one.
    var entryURL: URL? { WebPanelPolicy.url(plugin: spec.plugin, path: spec.entry) }

    // MARK: Loading

    /// Installs the content rules, then opens the entry file. Nothing loads without the rules.
    func load() async {
        guard let entryURL, WebPanelPolicy.mimeType(for: spec.entry)?.hasPrefix("text/html") == true else {
            phase = .failed("The plugin’s manifest names an entry file a panel can’t open. A panel opens an .html file inside its package.")
            return
        }
        phase = .loading
        if enforcement.contains(.contentRules), !hasRules {
            do {
                let list = try await Self.ruleList(for: spec)
                webView.configuration.userContentController.add(list)
                hasRules = true
            } catch {
                phase = .failed("Agent Commander couldn’t install the panel’s network rules, so it didn’t load the panel.")
                return
            }
        }
        guard !Task.isCancelled else { return }
        webView.load(URLRequest(url: entryURL))
    }

    /// Reads the entry file again.
    func reload() async {
        refusals = []
        await load()
    }

    /// Stops the panel and drops what it loaded.
    func close() {
        webView.stopLoading()
        webView.navigationDelegate = nil
        webView.uiDelegate = nil
        webView.configuration.userContentController.removeAllScriptMessageHandlers()
        open.removeAll()
    }

    private static let ruleStore: WKContentRuleListStore? = {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("agentcommander-panel-rules", isDirectory: true)
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        return WKContentRuleListStore(url: folder)
    }()

    private static func ruleList(for spec: WebPanelSpec) async throws -> WKContentRuleList {
        guard let store = ruleStore else { throw CocoaError(.fileWriteUnknown) }
        let rules = WebPanelPolicy.contentRules(plugin: spec.plugin, rules: spec.rules)
        // The list is compiled from the rules each time, under a name of its own content, so a
        // list kept from an earlier consent is never used for this one.
        var hash: UInt64 = 14_695_981_039_346_656_037
        for byte in rules.utf8 { hash = (hash ^ UInt64(byte)) &* 1_099_511_628_211 }
        guard let list = try await store.compileContentRuleList(forIdentifier: "panel-\(String(hash, radix: 16))",
                                                                encodedContentRuleList: rules) else {
            throw CocoaError(.fileReadCorruptFile)
        }
        return list
    }

    // MARK: Theme

    /// Draws the panel in another theme, now and after its next load.
    func apply(_ theme: Theme) {
        guard theme != self.theme else { return }
        self.theme = theme
        installScripts()
        webView.evaluateJavaScript(WebPanelTheme.script(theme), in: nil, in: Self.hostWorld) { _ in }
    }

    /// The host's scripts: the theme's variables, in the host's world; the guard that removes peer
    /// connections, in every frame; and the panel's small API over the message handler, in the
    /// panel's world and the main frame.
    private func installScripts() {
        let controller = webView.configuration.userContentController
        controller.removeAllUserScripts()
        controller.addUserScript(WKUserScript(source: WebPanelTheme.script(theme), injectionTime: .atDocumentStart,
                                              forMainFrameOnly: true, in: Self.hostWorld))
        controller.addUserScript(WKUserScript(source: Self.guardScript, injectionTime: .atDocumentStart, forMainFrameOnly: false, in: .page))
        controller.addUserScript(WKUserScript(source: Self.api, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: .page))
    }

    /// `agentCommander.ready()` and `agentCommander.command(name, args)`, each a promise. The
    /// panel's script may replace it; the host checks every message whoever sends it.
    static let api = """
    (function () {
      var handler = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.\(handlerName);
      if (!handler || window.agentCommander) { return; }
      window.agentCommander = Object.freeze({
        version: 1,
        ready: function () { return handler.postMessage({ type: "ready" }); },
        command: function (name, args) {
          var message = { type: "command", command: name };
          if (args !== undefined) { message.args = args; }
          return handler.postMessage(message);
        }
      });
    })();
    """

    // MARK: The bridge

    /// What the host answers to `ready`: values the panel may know, and nothing about the service.
    var context: [String: Any] {
        ["version": 1, "plugin": spec.plugin, "page": spec.page, "theme": WebPanelTheme.isDark(theme) ? "dark" : "light",
         "network": spec.rules.map { ($0.isWildcard ? "*." : "") + $0.host + ($0.port.map { ":\($0)" } ?? "") }]
    }

    /// One message from the panel. The answer is a value for the script's promise, or the error
    /// it rejects with.
    func receive(_ body: Any, fromMainFrame isMainFrame: Bool, origin: String, now: Date = .now) async -> (Any?, String?) {
        guard isMainFrame, origin == WebPanelPolicy.origin(plugin: spec.plugin) else {
            return refuse(.message, "A message came from outside the panel’s own page.")
        }
        guard budget.admit(at: now) else { return refuse(.message, "The panel sent too many messages. Slow down.") }
        switch WebPanelMessage.parse(body) {
        case .failure(let refusal):
            return refuse(.message, refusal.sentence)
        case .success(.ready):
            return (context, nil)
        case .success(.command(let name, let args)):
            guard budget.begin() else { return refuse(.message, "The panel has too many commands waiting. Wait for an answer first.") }
            defer { budget.end() }
            do {
                let answer = try await command(name, args)
                guard answer.utf8.count <= WebPanelPolicy.replyLimit,
                      let value = try? JSONSerialization.jsonObject(with: Data(answer.utf8), options: [.fragmentsAllowed]) else {
                    return (nil, "The plugin’s answer was too large or wasn’t JSON.")
                }
                return (value, nil)
            } catch {
                // The plugin's own sentence. It names no path, socket or token of the host.
                return (nil, "The plugin didn’t answer the command.")
            }
        }
    }

    private func refuse(_ kind: WebPanelRefusal.Kind, _ detail: String) -> (Any?, String?) {
        note(kind, detail)
        return (nil, detail)
    }

    fileprivate func note(_ kind: WebPanelRefusal.Kind, _ detail: String) {
        // The newest hundred: a panel can't grow the list without end.
        if refusals.count >= 100 { refusals.removeFirst() }
        refusals.append(WebPanelRefusal(kind: kind, detail: String(detail.prefix(300))))
    }

    // MARK: Files

    fileprivate func start(_ task: any WKURLSchemeTask) {
        let id = ObjectIdentifier(task)
        open.insert(id)
        guard task.request.httpMethod ?? "GET" == "GET", let url = task.request.url,
              let path = WebPanelPolicy.path(of: url, plugin: spec.plugin),
              let mimeType = WebPanelPolicy.mimeType(for: path) else {
            note(.file, "Refused \(task.request.url?.absoluteString ?? "a request"): not a file a panel may read.")
            return fail(task, id)
        }
        let files = files
        Task { @MainActor [weak self] in
            let data = try? await files(path)
            guard let self else { return }
            guard let data, data.count <= WebPanelPolicy.fileLimit else {
                self.note(.file, "Couldn’t read \(path) from the plugin’s package.")
                return self.fail(task, id)
            }
            self.answer(task, id, mimeType: mimeType, body: data)
        }
    }

    fileprivate func stop(_ task: any WKURLSchemeTask) {
        open.remove(ObjectIdentifier(task))
    }

    /// A file the host doesn't serve fails as a load, so nothing of it is ever shown.
    private func fail(_ task: any WKURLSchemeTask, _ id: ObjectIdentifier) {
        guard open.remove(id) != nil else { return }
        task.didFailWithError(URLError(.fileDoesNotExist))
    }

    private func answer(_ task: any WKURLSchemeTask, _ id: ObjectIdentifier, mimeType: String, body: Data) {
        // The web view withdrew the request: answering it now would be an error.
        guard open.remove(id) != nil, let url = task.request.url else { return }
        var headers = WebPanelPolicy.headers(plugin: spec.plugin, rules: spec.rules, mimeType: mimeType, length: body.count)
        if !enforcement.contains(.contentSecurityPolicy) { headers["Content-Security-Policy"] = nil }
        guard let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: headers) else {
            return task.didFailWithError(URLError(.badServerResponse))
        }
        task.didReceive(response)
        task.didReceive(body)
        task.didFinish()
    }
}

// MARK: - Navigation: the main frame stays on the panel's own files

extension WebPanelController: WKNavigationDelegate {
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard let url = action.request.url else { return .cancel }
        let isOwnFile = WebPanelPolicy.path(of: url, plugin: spec.plugin).flatMap(WebPanelPolicy.mimeType)?.hasPrefix("text/html") == true
        guard action.targetFrame?.isMainFrame == true, isOwnFile, !action.shouldPerformDownload else {
            let kind: WebPanelRefusal.Kind = action.shouldPerformDownload ? .download : action.targetFrame == nil ? .window : .navigation
            note(kind, "Refused to open \(url.absoluteString).")
            return .cancel
        }
        return .allow
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse) async -> WKNavigationResponsePolicy {
        guard response.isForMainFrame, response.canShowMIMEType, let url = response.response.url,
              WebPanelPolicy.path(of: url, plugin: spec.plugin) != nil else {
            note(.navigation, "Refused a response the panel can’t show.")
            return .cancel
        }
        return .allow
    }

    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
        note(.download, "Refused a download.")
        download.cancel { _ in }
    }

    func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) {
        note(.download, "Refused a download.")
        download.cancel { _ in }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        phase = .shown
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: any Error) {
        failed(error)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) {
        failed(error)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        phase = .failed("The panel stopped. Reload it to try again.")
    }

    private func failed(_ error: any Error) {
        // A navigation the host cancelled leaves the panel that shows in place.
        let code = (error as NSError).code
        if phase == .shown, code == NSURLErrorCancelled || code == 102 { return }
        if phase == .loading {
            phase = .failed("The panel’s entry file couldn’t be read. The service may not serve panel files yet, or the plugin’s package doesn’t hold \(spec.entry).")
        }
    }
}

// MARK: - No windows, dialogs, pickers or devices

extension WebPanelController: WKUIDelegate {
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
                 windowFeatures: WKWindowFeatures) -> WKWebView? {
        note(.window, "Refused to open a window for \(action.request.url?.absoluteString ?? "a page").")
        return nil
    }

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo) async {
        note(.dialog, "Refused a script dialog.")
    }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo) async -> Bool {
        note(.dialog, "Refused a script dialog.")
        return false
    }

    func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                 initiatedByFrame frame: WKFrameInfo) async -> String? {
        note(.dialog, "Refused a script dialog.")
        return nil
    }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame frame: WKFrameInfo) async -> [URL]? {
        note(.permission, "Refused a file picker.")
        return nil
    }

    func webView(_ webView: WKWebView, decideMediaCapturePermissionsFor origin: WKSecurityOrigin, initiatedBy frame: WKFrameInfo,
                 type: WKMediaCaptureType) async -> WKPermissionDecision {
        note(.permission, "Refused the camera or microphone.")
        return .deny
    }
}

/// Serves the panel scheme. The web view keeps it, so it holds the controller weakly.
private final class WebPanelSchemeHandler: NSObject, WKURLSchemeHandler {
    weak var controller: WebPanelController?

    func webView(_ webView: WKWebView, start task: any WKURLSchemeTask) {
        guard let controller else { return task.didFailWithError(URLError(.cancelled)) }
        controller.start(task)
    }

    func webView(_ webView: WKWebView, stop task: any WKURLSchemeTask) {
        controller?.stop(task)
    }
}

/// Passes the panel's messages on. The content controller keeps it, so it holds the controller weakly.
private final class WebPanelMessageRelay: NSObject, WKScriptMessageHandlerWithReply {
    private weak var controller: WebPanelController?

    init(_ controller: WebPanelController) { self.controller = controller }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) async -> (Any?, String?) {
        guard let controller else { return (nil, "The panel is closed.") }
        let frame = message.frameInfo
        let origin = "\(frame.securityOrigin.protocol)://\(frame.securityOrigin.host)"
        return await controller.receive(message.body, fromMainFrame: frame.isMainFrame, origin: origin)
    }
}

// MARK: - Views

/// The web view in the window.
struct WebPanelSurface: NSViewRepresentable {
    let controller: WebPanelController

    func makeNSView(context: Context) -> WKWebView { controller.webView }
    func updateNSView(_ view: WKWebView, context: Context) {}
}

/// What a web panel may reach, as one sentence under the page's title.
enum WebPanelNote {
    static func network(_ spec: WebPanelSpec) -> String {
        let rules = spec.rules
        guard !rules.isEmpty else { return "It can’t reach the network." }
        let names = rules.map { ($0.isWildcard ? "*." : "") + $0.host + ($0.port.map { ":\($0)" } ?? "") }
        return "It can reach \(ListFormatter.localizedString(byJoining: names)), and nothing else on the network."
    }

    static func subtitle(plugin: String, spec: WebPanelSpec) -> String {
        "\(plugin) draws this panel itself, in a sandbox. \(network(spec))"
    }
}

/// The web panel on a panel surface, or the reason nothing is drawn.
struct WebPanelFrame: View {
    let controller: WebPanelController
    var reload: () -> Void = {}
    @Environment(\.theme) private var theme

    static let minimumHeight: CGFloat = 420

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            switch controller.phase {
            case .failed(let reason):
                ShellNote(text: reason, lamp: .error)
                Button("Reload panel", action: reload)
                    .buttonStyle(ThemeButtonStyle())
                    .padding(.horizontal, Space.m).padding(.bottom, theme.space.bandBottom)
                    .accessibilityIdentifier("web-panel-reload")
            case .idle, .loading, .shown:
                WebPanelSurface(controller: controller)
                    .frame(maxWidth: .infinity, minHeight: Self.minimumHeight, maxHeight: .infinity)
                    .clipShape(RoundedRectangle(cornerRadius: theme.radius.tile, style: .continuous))
                    .overlay(alignment: .topLeading) {
                        if controller.phase != .shown { ShellNote(text: "Loading the panel…", lamp: .waiting) }
                    }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .themePanel()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("web-panel-frame")
    }
}

/// A third-party place drawn by the plugin's own web panel.
struct WebPanelPlacePage: View {
    let target: PluginPlaceTarget
    var crumbs: [String] = []
    var generation = 0
    let service: WebPanelService
    /// The way back to where the place was opened from. Nil on an ordinary visit.
    var back: PageBack? = nil
    @State private var controller: WebPanelController?
    @Environment(\.theme) private var theme

    private struct Load: Hashable {
        let spec: WebPanelSpec
        let generation: Int
    }

    private var spec: WebPanelSpec {
        WebPanelSpec(plugin: target.plugin, page: target.page, entry: target.entry ?? "", hosts: service.hosts(target.plugin))
    }

    var body: some View {
        let spec = spec
        WorkspacePage {
            PageHeader(kicker: crumbs.map { $0.uppercased() }.joined(separator: " / "), title: target.title,
                       subtitle: WebPanelNote.subtitle(plugin: target.pluginName, spec: spec)) {
                Button { reload() } label: { Label("Reload", systemImage: "arrow.clockwise") }
                    .buttonStyle(ThemeButtonStyle())
                    .disabled(controller == nil)
                    .help("Read the panel’s files again")
                    .accessibilityIdentifier("web-panel-reload-header")
            }
            .pageBack(back)
        } content: {
            if !spec.refusedHosts.isEmpty {
                Callout(symbol: "network.slash", title: "Some declared hosts can’t be reached",
                        detail: "\(target.pluginName) declares \(ListFormatter.localizedString(byJoining: spec.refusedHosts)), which isn’t a host name Agent Commander can allow.",
                        tone: .attention)
            }
            if let controller {
                WebPanelFrame(controller: controller, reload: reload)
            } else {
                ShellNote(text: "Loading the panel…", lamp: .waiting).themePanel()
            }
        }
        // A change of the consented hosts, or a service that answers again, starts a new web
        // view: the old one's rules are never widened in place.
        .task(id: Load(spec: spec, generation: generation)) {
            controller?.close()
            let next = WebPanelController(spec: spec, theme: theme, files: service.files(spec.plugin, spec.page),
                                          command: service.command(spec.plugin, spec.page))
            controller = next
            await next.load()
        }
        .onChange(of: theme) { _, theme in controller?.apply(theme) }
        .onDisappear {
            controller?.close()
            controller = nil
        }
        .accessibilityIdentifier("web-panel-page")
    }

    private func reload() {
        guard let controller else { return }
        Task { await controller.reload() }
    }
}

// MARK: - The panel routes of the service client. Owner socket only.

extension ServiceClient {
    /// One file of a plugin's web panel, by its path inside the package. The service serves it
    /// only for an enabled plugin's panel page. A service without the route answers 404.
    nonisolated func pluginPanelFile(_ plugin: String, page: String, path: String) async throws -> Data {
        guard let path = WebPanelPolicy.packagePath(path) else { throw ServiceError.rejected("That isn’t a file inside the package.") }
        let segments = path.split(separator: "/").map { Self.percentEncoded(String($0)) }.joined(separator: "/")
        return try await pluginCall("GET", "/\(Self.percentEncoded(plugin))/pages/\(Self.percentEncoded(page))/files/\(segments)",
                                    timeout: 10, reportsStatus: true)
    }

    /// The calls a web panel makes, for any panel.
    @MainActor func webPanelService(hosts: @escaping @MainActor (String) -> [String]) -> WebPanelService {
        WebPanelService(
            files: { [self] plugin, page in { path in try await self.pluginPanelFile(plugin, page: page, path: path) } },
            command: { [self] plugin, page in
                { name, args in
                    let value = try args.map { try JSONDecoder().decode(ContractJSON.self, from: Data($0.utf8)) }
                    let answer = try await self.pluginPageCommand(plugin, page: page, command: name, args: value)
                    return String(decoding: try JSONEncoder().encode(answer), as: UTF8.self)
                }
            },
            hosts: hosts)
    }
}
