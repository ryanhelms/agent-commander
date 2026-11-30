import Foundation

// The web panel host's rules as values (plugin platform, item 6.8; design/PLUGIN-PLATFORM.md
// "Third-party pages"). A web panel is a plugin's own HTML, drawn in a sandboxed web view. Its
// content is untrusted. Everything here is pure: the WebKit half is in WebPanelHost.swift.
//
// ATOMIC LEVEL: Values. No component.
//
//   WebPanelSpec        one panel: its plugin, its page, its entry file and the hosts it may reach
//   WebPanelHostRule    one declared network host, as the content rules and the CSP allow it
//   WebPanelPolicy      the panel's address, the files it may ask for, its CSP and its content rules
//   WebPanelMessage     one message from the panel's script, after the bridge checked it
//   WebPanelTheme       the theme's tokens as CSS variables
//
// The rules:
//   1. A panel's files have one address: agentcommander-panel://<plugin id>/<package path>. The
//      web view is never given a file URL, and no other scheme or host is ever served.
//   2. Network is blocked twice: by a content rule list, which stops the request before it leaves
//      the web view, and by the Content-Security-Policy on every response. Both are built from the
//      same host rules, and with no rules both block everything but the panel's own files.
//   3. A declared host is reached over https and wss only. A loopback host (localhost, 127.0.0.1)
//      may also be reached over http and ws. A host without a port means the default port.
//   4. Scripts come from the panel's own files only: no inline script, no eval.
//   5. The bridge takes two message types, `ready` and `command`, of at most 64 KiB each.
//      Anything else is refused and answered with an error.

/// One web panel.
struct WebPanelSpec: Equatable, Hashable, Sendable {
    /// The plugin's ID. It is the host part of the panel's address.
    let plugin: String
    /// The ID of the plugin's `pages` entry.
    let page: String
    /// The HTML file the panel opens, as a path inside the package.
    let entry: String
    /// The network hosts the plugin declared and the person consented to, as the manifest
    /// writes them: "api.example.com", "*.example.com", "localhost:8891".
    var hosts: [String] = []

    var rules: [WebPanelHostRule] { WebPanelHostRule.rules(hosts) }
    /// The declared hosts no rule could be made for. They are not reachable.
    var refusedHosts: [String] { hosts.filter { WebPanelHostRule($0) == nil } }
}

/// One declared network host.
struct WebPanelHostRule: Equatable, Hashable, Sendable {
    /// Lowercase, without the "*." of a wildcard.
    let host: String
    /// "*.example.com": every subdomain, and not example.com itself.
    let isWildcard: Bool
    let port: Int?

    /// Reads a manifest `capabilities.network` entry (`^(\*\.)?[A-Za-z0-9.-]+(:[0-9]{1,5})?$`).
    /// Nil for anything else: a scheme, a path, a bare "*", an empty label.
    init?(_ declared: String) {
        var text = Substring(declared)
        guard text.count <= 253, text.allSatisfy(\.isASCII) else { return nil }
        isWildcard = text.hasPrefix("*.")
        if isWildcard { text = text.dropFirst(2) }
        let halves = text.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
        if halves.count == 2 {
            guard (1...5).contains(halves[1].count), halves[1].allSatisfy(\.isNumber),
                  let port = Int(halves[1]), (1...65535).contains(port) else { return nil }
            self.port = port
        } else {
            port = nil
        }
        let host = halves[0].lowercased()
        let labels = host.split(separator: ".", omittingEmptySubsequences: false)
        guard !labels.isEmpty, labels.allSatisfy({ label in
            !label.isEmpty && label.count <= 63 && !label.hasPrefix("-") && !label.hasSuffix("-")
                && label.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-") }
        }) else { return nil }
        self.host = host
    }

    /// The rules of the declared hosts, each once, in order.
    static func rules(_ declared: [String]) -> [WebPanelHostRule] {
        var seen = Set<WebPanelHostRule>()
        return declared.compactMap(WebPanelHostRule.init).filter { seen.insert($0).inserted }
    }

    var isLoopback: Bool { !isWildcard && (host == "localhost" || host == "127.0.0.1") }

    /// The schemes the host is reached over, by rule 3.
    var schemes: [String] { isLoopback ? ["https", "wss", "http", "ws"] : ["https", "wss"] }

    /// The CSP sources: "https://*.example.com", "wss://api.example.com:8443".
    var sources: [String] {
        schemes.map { "\($0)://\(isWildcard ? "*." : "")\(host)\(port.map { ":\($0)" } ?? "")" }
    }

    /// The content rule filters: one regular expression per scheme, matched against the whole
    /// request URL. WebKit writes a URL without its default port and always with a path, so the
    /// authority ends at the first "/".
    var filters: [String] {
        let name = host.replacingOccurrences(of: ".", with: "\\.")
        let authority = (isWildcard ? "[a-z0-9.-]+\\." : "") + name + (port.map { ":\($0)" } ?? "")
        return schemes.map { "^\($0)://\(authority)/" }
    }

    /// True when the rule allows this URL. The same reading as `filters`, for tests and notes.
    func allows(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), schemes.contains(scheme), url.user == nil,
              let urlHost = url.host?.lowercased() else { return false }
        let defaultPort = scheme == "https" || scheme == "wss" ? 443 : 80
        guard (url.port ?? defaultPort) == (port ?? defaultPort) else { return false }
        return isWildcard ? urlHost.hasSuffix("." + host) : urlHost == host
    }
}

enum WebPanelPolicy {
    /// The scheme of every panel file. It is registered on the panel's own web view only.
    static let scheme = "agentcommander-panel"
    /// A panel file larger than this is not served.
    static let fileLimit = 4 << 20
    /// A message from the panel larger than this, as JSON, is refused.
    static let messageLimit = 64 << 10
    /// A command's answer larger than this, as JSON, is not passed to the panel.
    static let replyLimit = 256 << 10
    /// Commands the panel may have in flight at once.
    static let commandsInFlight = 4
    /// Messages the panel may send in one second.
    static let messagesPerSecond = 20

    /// The file types a panel may ship, and the type each is served as. A file of another type is
    /// not served, so the web view never has to guess one.
    static let mimeTypes: [String: String] = [
        "html": "text/html; charset=utf-8", "htm": "text/html; charset=utf-8",
        "css": "text/css; charset=utf-8", "js": "text/javascript; charset=utf-8", "mjs": "text/javascript; charset=utf-8",
        "json": "application/json; charset=utf-8", "txt": "text/plain; charset=utf-8",
        "svg": "image/svg+xml", "png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg",
        "gif": "image/gif", "webp": "image/webp", "woff2": "font/woff2", "woff": "font/woff", "ttf": "font/ttf"
    ]

    /// A path inside the package, as the contract's `packagePath` and the panel's address allow
    /// it: relative, at most 512 characters, segments of letters, digits, ".", "_", "+" and "-",
    /// none of them "." or "..", and none starting with a dot. Nil for anything else.
    static func packagePath(_ raw: String) -> String? {
        guard !raw.isEmpty, raw.utf8.count <= 512 else { return nil }
        let segments = raw.split(separator: "/", omittingEmptySubsequences: false)
        for segment in segments {
            guard !segment.isEmpty, !segment.hasPrefix("."),
                  segment.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber || "._+-".contains($0)) }) else { return nil }
        }
        return raw
    }

    static func mimeType(for path: String) -> String? {
        let name = path.split(separator: "/").last ?? ""
        guard let dot = name.lastIndex(of: "."), dot != name.startIndex else { return nil }
        return mimeTypes[name[name.index(after: dot)...].lowercased()]
    }

    /// "agentcommander-panel://acme.plant"
    static func origin(plugin: String) -> String { "\(scheme)://\(plugin)" }

    /// The address of a package file. Nil when the plugin ID or the path can't be one.
    static func url(plugin: String, path: String) -> URL? {
        guard isPluginID(plugin), let path = packagePath(path) else { return nil }
        return URL(string: "\(origin(plugin: plugin))/\(path)")
    }

    /// The package path an address names, when the address is this plugin's and nothing else:
    /// no user, port, query or fragment that could carry something past the path check.
    static func path(of url: URL, plugin: String) -> String? {
        guard url.scheme?.lowercased() == scheme, url.host?.lowercased() == plugin, url.user == nil, url.password == nil,
              url.port == nil else { return nil }
        // The path as it was written: a percent-encoded "/" or ".." never passes.
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
              components.percentEncodedPath.hasPrefix("/"), !components.percentEncodedPath.contains("%") else { return nil }
        return packagePath(String(components.percentEncodedPath.dropFirst()))
    }

    /// The contract's `dottedId`, which is also a valid host name.
    static func isPluginID(_ id: String) -> Bool {
        let labels = id.split(separator: ".", omittingEmptySubsequences: false)
        return id.utf8.count <= 64 && labels.count >= 2 && labels.allSatisfy { label in
            guard let first = label.first, first.isASCII, first.isLowercase else { return false }
            return label.allSatisfy { $0.isASCII && ($0.isLowercase || $0.isNumber || $0 == "_") }
        }
    }

    /// The Content-Security-Policy sent with every panel file. Everything is refused first; the
    /// panel's own files may then be scripts, styles, images, fonts, media and fetched data, and
    /// only the declared hosts may be connected to besides.
    static func contentSecurityPolicy(plugin: String, rules: [WebPanelHostRule]) -> String {
        let own = "'self' \(origin(plugin: plugin))"
        // The panel may read its own files with fetch, and connect to the declared hosts.
        let connect = ([own] + rules.flatMap(\.sources)).joined(separator: " ")
        return [
            "default-src 'none'", "script-src \(own)", "style-src \(own) 'unsafe-inline'", "img-src \(own) data:",
            "font-src \(own)", "media-src \(own)", "connect-src \(connect)", "frame-src 'none'", "child-src 'none'",
            "worker-src 'none'", "object-src 'none'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'none'"
        ].joined(separator: "; ")
    }

    /// The headers of every panel file.
    static func headers(plugin: String, rules: [WebPanelHostRule], mimeType: String, length: Int) -> [String: String] {
        ["Content-Type": mimeType, "Content-Length": "\(length)",
         "Content-Security-Policy": contentSecurityPolicy(plugin: plugin, rules: rules),
         "X-Content-Type-Options": "nosniff", "Cache-Control": "no-store", "Referrer-Policy": "no-referrer",
         "Permissions-Policy": "camera=(), microphone=(), geolocation=(), display-capture=(), usb=(), serial=(), hid=()"]
    }

    /// The content rule list, as WebKit reads it: block every request, then let through the
    /// panel's own files, inline images, and the declared hosts.
    static func contentRules(plugin: String, rules: [WebPanelHostRule]) -> String {
        func rule(_ filter: String, _ action: String, types: [String]? = nil) -> [String: Any] {
            var trigger: [String: Any] = ["url-filter": filter]
            if let types { trigger["resource-type"] = types }
            return ["trigger": trigger, "action": ["type": action]]
        }
        var list = [rule(".*", "block")]
        list.append(rule("^\(scheme)://\(plugin.replacingOccurrences(of: ".", with: "\\."))/", "ignore-previous-rules"))
        list.append(rule("^data:", "ignore-previous-rules", types: ["image"]))
        for filter in rules.flatMap(\.filters) { list.append(rule(filter, "ignore-previous-rules")) }
        let data = (try? JSONSerialization.data(withJSONObject: list, options: [.sortedKeys])) ?? Data("[]".utf8)
        return String(decoding: data, as: UTF8.self)
    }
}

/// One message from the panel's script, after the bridge checked it. The panel's content is
/// untrusted, so a message is only ever one of these.
enum WebPanelMessage: Equatable {
    /// The panel has loaded and asks for the host's context.
    case ready
    /// A command for the panel's own plugin, with its arguments as JSON text.
    case command(name: String, args: String?)

    enum Refusal: Error, Equatable {
        case notAnObject, tooLarge, unknownType, badCommand

        var sentence: String {
            switch self {
            case .notAnObject: "A message is a JSON object with a type."
            case .tooLarge: "A message is at most \(WebPanelPolicy.messageLimit / 1024) KiB."
            case .unknownType: "The host takes the message types ready and command."
            case .badCommand: "A command names a command of up to 128 characters, and its args are a JSON object."
            }
        }
    }

    /// Reads what the script posted. Only plain JSON passes: a date, a number that isn't finite
    /// or any other object is refused with the whole message.
    static func parse(_ body: Any) -> Result<WebPanelMessage, Refusal> {
        guard let object = body as? [String: Any], JSONSerialization.isValidJSONObject(object),
              let data = try? JSONSerialization.data(withJSONObject: object) else { return .failure(.notAnObject) }
        guard data.count <= WebPanelPolicy.messageLimit else { return .failure(.tooLarge) }
        guard let type = object["type"] as? String else { return .failure(.notAnObject) }
        switch type {
        case "ready":
            return object.count == 1 ? .success(.ready) : .failure(.unknownType)
        case "command":
            guard Set(object.keys).isSubset(of: ["type", "command", "args"]), let name = object["command"] as? String,
                  isCommandName(name) else { return .failure(.badCommand) }
            guard let args = object["args"] else { return .success(.command(name: name, args: nil)) }
            guard let args = args as? [String: Any], let text = try? JSONSerialization.data(withJSONObject: args, options: [.sortedKeys])
            else { return .failure(.badCommand) }
            return .success(.command(name: name, args: String(decoding: text, as: UTF8.self)))
        default:
            return .failure(.unknownType)
        }
    }

    /// The contract's `localId`: `^[a-z][a-z0-9_.:-]*$`, at most 128 characters.
    static func isCommandName(_ name: String) -> Bool {
        guard let first = name.first, first.isASCII, first.isLowercase, name.utf8.count <= 128 else { return false }
        return name.allSatisfy { $0.isASCII && ($0.isLowercase || $0.isNumber || "_.:-".contains($0)) }
    }
}

/// How many messages a panel may send. A panel that sends more is answered with an error and
/// nothing reaches its plugin.
struct WebPanelMessageBudget {
    private var window: [Date] = []
    private(set) var inFlight = 0

    /// Counts one message at `now`. False when the panel sent too many in the last second.
    mutating func admit(at now: Date) -> Bool {
        window.removeAll { now.timeIntervalSince($0) >= 1 }
        guard window.count < WebPanelPolicy.messagesPerSecond else { return false }
        window.append(now)
        return true
    }

    /// Takes a command slot. False when too many commands are already in flight.
    mutating func begin() -> Bool {
        guard inFlight < WebPanelPolicy.commandsInFlight else { return false }
        inFlight += 1
        return true
    }

    mutating func end() { inFlight = max(0, inFlight - 1) }
}

/// The theme's tokens as CSS variables. The panel reads them as `var(--ac-color-window)`; the
/// same values are also given under the MCP Apps host style variable names it standardises, so
/// a view written for another host picks up the theme.
enum WebPanelTheme {
    static func css(_ color: ThemeColor) -> String {
        let r = (color.hex >> 16) & 0xff, g = (color.hex >> 8) & 0xff, b = color.hex & 0xff
        if color.opacity >= 1 { return String(format: "#%02x%02x%02x", r, g, b) }
        return "rgba(\(r), \(g), \(b), \(String(format: "%.3g", max(0, color.opacity))))"
    }

    /// True when the theme's window is dark, by its relative luminance.
    static func isDark(_ theme: Theme) -> Bool {
        let hex = theme.color.window.hex
        let r = Double((hex >> 16) & 0xff), g = Double((hex >> 8) & 0xff), b = Double(hex & 0xff)
        return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255 < 0.5
    }

    static let sans = "-apple-system, system-ui, sans-serif"
    static let mono = "ui-monospace, \"SF Mono\", Menlo, monospace"

    /// Every variable, in a fixed order.
    static func variables(_ theme: Theme) -> [(name: String, value: String)] {
        let c = theme.color, t = theme.type
        let colors: [(String, ThemeColor)] = [
            ("window", c.window), ("panel", c.panel), ("well", c.well), ("hair", c.hair), ("border", c.border),
            ("foreground", c.foreground), ("secondary", c.secondary), ("focus", c.focus), ("working", c.working),
            ("attention", c.attention), ("failure", c.failure), ("selection", c.selection), ("on-accent", c.onAccent),
            ("live", c.live)
        ]
        var list = colors.map { (name: "--ac-color-\($0.0)", value: css($0.1)) }
        list.append(("--ac-font-sans", sans))
        list.append(("--ac-font-mono", mono))
        let types: [(String, ThemeFont)] = [("title", t.title), ("name", t.name), ("body", t.body), ("sub", t.sub),
                                            ("heading", t.heading), ("state", t.state), ("data", t.data), ("mono", t.mono),
                                            ("label", t.label), ("figure", t.figure)]
        for (name, font) in types {
            list.append(("--ac-type-\(name)-size", px(font.size)))
            list.append(("--ac-type-\(name)-weight", font.weight == .regular ? "400" : font.weight == .medium ? "500" : "600"))
        }
        list.append(("--ac-radius-tile", px(theme.radius.tile)))
        list.append(("--ac-radius-control", px(theme.radius.control)))
        list.append(("--ac-radius-chip", px(theme.radius.chip)))
        // The MCP Apps names for the same values.
        let standard: [(String, String)] = [
            ("--color-background-primary", css(c.window)), ("--color-background-secondary", css(c.panel)),
            ("--color-background-tertiary", css(c.well)), ("--color-text-primary", css(c.foreground)),
            ("--color-text-secondary", css(c.secondary)), ("--color-text-info", css(c.focus)),
            ("--color-text-success", css(c.working)), ("--color-text-warning", css(c.attention)),
            ("--color-text-danger", css(c.failure)), ("--color-border-primary", css(c.border)),
            ("--color-border-secondary", css(c.hair)), ("--color-ring-primary", css(c.focus)),
            ("--font-sans", sans), ("--font-mono", mono), ("--font-text-md-size", px(t.body.size)),
            ("--font-text-sm-size", px(t.sub.size)), ("--border-radius-sm", px(theme.radius.chip)),
            ("--border-radius-md", px(theme.radius.control)), ("--border-radius-lg", px(theme.radius.tile))
        ]
        return list + standard.map { (name: $0.0, value: $0.1) }
    }

    private static func px(_ value: CGFloat) -> String { String(format: "%gpx", Double(value)) }

    /// The script that sets the variables on the document's root. It runs in the host's own
    /// script world, where the panel's script can't replace it. The values go in as one JSON
    /// literal, so no token text is ever read as script.
    static func script(_ theme: Theme) -> String {
        let pairs = Dictionary(uniqueKeysWithValues: variables(theme).map { ($0.name, $0.value) })
        let json = (try? JSONSerialization.data(withJSONObject: pairs, options: [.sortedKeys])).map { String(decoding: $0, as: UTF8.self) } ?? "{}"
        let scheme = isDark(theme) ? "dark" : "light"
        return """
        (function () {
          var values = \(json);
          var root = document.documentElement;
          if (!root) { return; }
          for (var name in values) { root.style.setProperty(name, values[name]); }
          root.style.colorScheme = "\(scheme)";
          root.setAttribute("data-theme", "\(scheme)");
          document.dispatchEvent(new Event("agentcommander:theme"));
        })();
        """
    }
}
