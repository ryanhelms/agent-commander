import AppKit
import SwiftUI

// ATOMIC LEVEL: Values (Harnesses: client identity).
// The name, product mark and console colours that Harnesses supplies to the component vocabulary.

extension HarnessesSystemPlugin: ClientIdentitySource {
    nonisolated func displayName(forCustomID id: String) -> String? {
        ContributedHarnessNames.shared.name(for: id)
    }

    /// The client's bundled mark, tinted with its accent: the person's override, else its default.
    @MainActor func markStyle(for client: AgentClient, onHeader: Bool, strongContrast: Bool, opaque: Bool) -> ClientMarkStyle {
        let accent = HarnessAccentStore.shared.accent(for: client)
        let image = HarnessMarkLibrary.image(for: client)
        guard onHeader else {
            return ClientMarkStyle(image: image, ink: accent.ink(strong: strongContrast),
                                   fill: accent.fill(opaque: opaque), edge: accent.avatarEdge)
        }
        return ClientMarkStyle(image: image, ink: accent.headerGlyph(strong: strongContrast),
                               fill: accent.headerWell(opaque: opaque),
                               edge: accent.headerAvatarEdge(strong: strongContrast))
    }

    @MainActor func headerStyle(for client: AgentClient, strongContrast: Bool) -> ClientHeaderStyle {
        let accent = HarnessAccentStore.shared.accent(for: client)
        return ClientHeaderStyle(fill: accent.headerFill(strongContrast: strongContrast),
                                 rule: accent.headerRule(strongContrast: strongContrast))
    }

    @MainActor func consoleStyle(for client: AgentClient, strongContrast: Bool) -> ClientConsoleStyle {
        let accent = HarnessAccentStore.shared.accent(for: client)
        let width = strongContrast ? HarnessAccentTokens.increasedContrastOutlineWidth : HarnessAccentTokens.outlineWidth
        return ClientConsoleStyle(edge: accent.edge(strong: strongContrast), edgeWidth: width,
                                  attentionInset: HarnessAccentTokens.attentionInset)
    }

    /// Gives a custom harness its stable default accent.
    @MainActor func register(_ client: AgentClient) { HarnessAccentStore.shared.register(client) }
}

/// Which bundled product mark, if any, stands for a client. Typed identity only — never a session title.
enum HarnessMark {
    /// File stem inside `HarnessIcons`, or nil for the native terminal symbol (MCP, shells, custom, unknown).
    nonisolated static func assetName(for client: AgentClient) -> String? {
        switch client {
        case .claude: return "claudecode"
        case .codex: return "codex"
        case .mcp: return nil
        case .other(let name):
            // Exact normalized product-profile aliases; presentation only, routing stays `.other`.
            switch HarnessName.normalize(name) {
            case "agy", "antigravity", "antigravity cli", "antigravity-cli": return "antigravity"
            case "gemini", "gemini cli", "gemini-cli": return "geminicli"
            default: return nil
            }
        }
    }
}

/// Loads the local 24×24 single-ink template SVGs once. No network, no files outside the app's own resources.
@MainActor
enum HarnessMarkLibrary {
    private static let bundleName = "AgentCommander_AgentCommander.bundle"
    private static let directory = "HarnessIcons"
    private static var cache: [String: NSImage?] = [:]

    /// Nil means "draw the fallback symbol": unmapped client, missing bundle, or missing/unreadable asset.
    static func image(for client: AgentClient) -> NSImage? {
        guard let name = HarnessMark.assetName(for: client) else { return nil }
        if let cached = cache[name] { return cached }
        let image = load(name)
        cache[name] = image
        return image
    }

    private static let resources: Bundle? = {
        // Shipped .app: nested in Contents/Resources. SwiftPM launch: sibling of the executable.
        // `Bundle(url:)` is optional, so an absent or invalid bundle falls through to the terminal
        // symbol; `Bundle.module` is avoided because it traps when its bundle is missing.
        for root in [Bundle.main.resourceURL, Bundle.main.bundleURL] {
            if let url = root?.appendingPathComponent(bundleName, isDirectory: true),
               let bundle = Bundle(url: url) {
                return bundle
            }
        }
        return nil
    }()

    private static func load(_ name: String) -> NSImage? {
        guard let url = resources?.url(forResource: name, withExtension: "svg", subdirectory: directory),
              let image = NSImage(contentsOf: url), image.isValid
        else { return nil }
        image.isTemplate = true
        return image
    }
}
