import AppKit
import SwiftUI

/// The toolbar's host menu: whether this Mac is hosting a relay, and the quick ways to start or
/// stop it, share its address, or connect to another relay.
struct ShellHostMenu: View {
    let host: MultiplayerHostSummary
    /// The relay is already in the server list.
    let isSaved: Bool
    let actions: ShellHostingActions

    var body: some View {
        ShellCommandMenu(readout: ShellReadout(id: "host", label: "host", value: host.figure, lamp: host.lamp,
                                               tone: host.phase == .unavailable ? .failure : .neutral, spoken: host.spoken),
                         label: "Hosting", help: "Start or stop the relay on this Mac, or add a server",
                         commands: commands)
    }

    private var commands: [ShellMenuCommand] {
        var list: [ShellMenuCommand] = []
        if host.canStop || host.phase == .stopping {
            list.append(ShellMenuCommand(id: "stop", title: "Stop hosting", isEnabled: host.canStop, run: actions.stop))
        } else {
            list.append(ShellMenuCommand(id: "start", title: host.phase == .unconfigured ? "Set up hosting…" : "Start hosting",
                                         isEnabled: host.canStart || host.phase == .unconfigured,
                                         run: host.phase == .unconfigured ? actions.openHosting : actions.start))
        }
        if host.phase == .running, !host.url.isEmpty {
            let url = host.url
            list.append(ShellMenuCommand(id: "copy", title: "Copy relay address") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(url, forType: .string)
            })
            if !isSaved {
                list.append(ShellMenuCommand(id: "add-hosted", title: "Add this relay as a server…", run: actions.addHosted))
            }
        }
        list.append(.separator("connect"))
        list.append(ShellMenuCommand(id: "add-server", title: "Connect to a server…", run: actions.addServer))
        list.append(ShellMenuCommand(id: "hosting", title: "Hosting on this Mac…", run: actions.openHosting))
        return list
    }
}

/// The toolbar's readouts: server health, this Mac's relay, then presence when the sidebar doesn't
/// hold it. A window's toolbar exposes each of its items as one element, so in a window they are
/// separate items (`part`): a "servers" button, a "Hosting" menu button and a "Your presence" menu
/// button, side by side. Drawn without a window they are one strip.
struct ShellToolbarReadouts: View {
    enum Part { case both, servers, host, presence }

    var part = Part.both
    let servers: CommanderServerHealth
    /// Nil where the profile and presence sit in the sidebar footer.
    let profile: CommanderProfile?
    let openServers: () -> Void
    let pickPresence: (String) -> Void
    /// This Mac's relay. Nil leaves the host menu out.
    var host: NetworkToolbarHost? = nil

    private var lamp: ThemeLamp.Kind {
        switch servers.tone {
        case .working: .on
        case .attention: .busy
        case .failure: .error
        default: .off
        }
    }

    var body: some View {
        let cell = ShellReadout(id: "servers", label: "servers", value: servers.figure, lamp: lamp,
                                tone: servers.tone == .working ? .neutral : servers.tone,
                                spoken: "servers, \(servers.spoken)")
        switch part {
        case .both:
            ShellReadoutStrip(cells: [cell], open: { _ in openServers() }) {
                if let host {
                    ShellHostMenu(host: host.summary, isSaved: host.isSaved, actions: host.actions)
                    if profile != nil { ThemeRule(vertical: true) }
                }
                if let profile { ShellPresenceMenu(profile: profile, pick: pickPresence) }
            }
        case .servers:
            ShellReadoutStrip(cells: [cell], open: { _ in openServers() })
        case .host:
            if let host {
                ShellReadoutStrip(cells: []) {
                    ShellHostMenu(host: host.summary, isSaved: host.isSaved, actions: host.actions)
                }
            }
        case .presence:
            if let profile {
                ShellReadoutStrip(cells: []) { ShellPresenceMenu(profile: profile, pick: pickPresence) }
            }
        }
    }
}
