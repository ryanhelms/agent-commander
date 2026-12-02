import AppKit
import SwiftUI

// MARK: - AttentionStack (PiP)

/// Floating request from any run. The front card names its source and carries the shared
/// RequestReply; the back card identifies the next waiting worker. Arrival never takes focus.
struct AttentionStack: View {
    let current: RequestPresentation
    let next: RequestPresentation?
    let position: Int
    let count: Int
    let reply: ReplyContext
    let showNext: () -> Void
    let expand: () -> Void
    let close: () -> Void
    /// Laid over the header's title area when the stack is the content of its own window, so that
    /// area moves the window. The in-window PiP has none.
    var dragHandle: AnyView? = nil
    /// The asking worker's provider source, when it has one. The stack stays compact: its action
    /// opens the source inspector on that worker's own console.
    var source: ConsoleSourceAccess? = nil
    /// The conversation's exact height when the stack fills a resizable window of its own: it
    /// takes exactly this much, so the window's room goes to the transcript and everything else
    /// keeps its size. Nil keeps the compact in-window PiP (92 pt at most).
    var conversationHeight: CGFloat? = nil
    /// The way back to a plugins' row after it opened a place, as the surface that shows the
    /// stack keeps it. The default keeps none.
    var rowWay = ContributedRowWay()

    /// The stack's own keyboard leaves beside the reply, in the reply's window: the plugins' rows
    /// by entry ID, and the Hide control.
    private static let rowFocus = "pip-row"
    private static let controlFocus = "pip-control"
    private static let hideKey = "hide"

    /// The asking worker's session when the PiP shows `PrettyACPConsole`: an ACP-bound session.
    private var prettySession: NativeSession? {
        PrettyACPScope.applies(session: current.workerSession) ? current.workerSession : nil
    }

    var body: some View {
        // Layered stack: the opaque back card sits behind and above the front card, with its own lit
        // edge, so the next request reads as a separate sheet.
        VStack(spacing: -6) {
            if let next {
                let backShape = RoundedRectangle(cornerRadius: Radius.overlay, style: .continuous)
                Button(action: showNext) {
                    HStack(spacing: 7) {
                        Image(systemName: "square.stack.3d.up").font(.system(size: 10))
                        Text(next.workerName).font(.system(size: 11, weight: .semibold)).lineLimit(1)
                        Spacer(minLength: 8)
                        Text("\(next.runTitle) · \(next.shortID)").font(.system(size: 10)).lineLimit(1)
                    }
                    .foregroundStyle(Color(hex: 0xC6C8D2))
                    .padding(.horizontal, 12).padding(.top, 8).padding(.bottom, 14)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .background(LinearGradient(colors: [Palette.stackBackTop, Palette.stackBackBottom],
                                           startPoint: .top, endPoint: .bottom), in: backShape)
                .overlay {
                    backShape.strokeBorder(LinearGradient(colors: [Palette.rimBright, Palette.rimDim],
                                                          startPoint: .top, endPoint: .bottom))
                        .allowsHitTesting(false)
                }
                .padding(.horizontal, 12)
                .shadow(color: .black.opacity(0.45), radius: 8, y: 3)
                .help("Show the request from \(next.workerName)")
                .accessibilityLabel("Next request: \(next.workerName) in \(next.runTitle)")
            }
            front.zIndex(1)
        }
        .shadow(color: .black.opacity(0.62), radius: 22, y: 13)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Request from \(current.workerName) in \(current.runTitle)"
                            + (current.isWorkerDisconnected ? ". \(current.workerName) is disconnected." : "")
                            + (current.replyHeldStatement.map { ". \($0)" } ?? ""))
    }

    private var front: some View {
        VStack(spacing: 0) {
            HStack(spacing: 5) {
                // The title area: everything in the header that is not a control. In its own
                // window this whole area, including the empty space up to the controls, is the
                // drag handle.
                HStack(spacing: 5) {
                    Image(systemName: "bell").font(.system(size: 11))
                    Text("Needs attention").font(.system(size: 12, weight: .semibold))
                }
                .padding(.leading, 13)
                .frame(maxWidth: .infinity, minHeight: 24, alignment: .leading)
                .overlay { if let dragHandle { dragHandle } }
                if count > 1 {
                    Button(action: showNext) {
                        Text("\(position) of \(count)").font(TypeRole.monoMeta)
                    }
                    .buttonStyle(.plain)
                    .help("Show next request")
                    .accessibilityLabel("Request \(position) of \(count). Show next.")
                }
                SymbolButton(symbol: "arrow.up.left.and.arrow.down.right", label: "Show \(current.workerName) in its run",
                             size: 10, action: expand)
                SymbolButton(symbol: "xmark", label: "Hide this request", size: 10, action: close)
                    .focused(reply.focus.sibling(kind: Self.controlFocus), equals: Self.hideKey)
            }
            .foregroundStyle(Palette.attention)
            .padding(.trailing, 8).padding(.vertical, 2)
            Hairline()
            VStack(alignment: .leading, spacing: 0) {
                // The same terminal pane as the wall and the focused worker, at PiP density: the
                // shared title bar naming the source run, worker and host, the worker's recent
                // output, the request as an inline prompt, and the slim status line.
                VStack(spacing: 0) {
                    ConsoleTitleBar(title: current.workerName, client: current.client, host: current.host,
                                    platform: current.platform, lineage: [current.runTitle], density: .pip) {
                        ConsoleTitlebarMenu(consoleName: current.workerName, client: current.client, source: source)
                    }
                    if let session = prettySession {
                        // An ACP-bound worker: the recent part of its current turn and this
                        // request's one reply form, at PiP density.
                        PrettyACPConsole(request: current, session: session, reply: reply,
                                         inset: 11, conversationHeight: conversationHeight ?? 92)
                    } else {
                        // A worker with no provider session: the recent part of its current turn,
                        // or the tail of its output, or the host's statement that it waits for the
                        // first output. With a conversation height the console keeps that height
                        // whatever it holds, so the stack's size never depends on it. Without one,
                        // the compact PiP gives the one-line statement only the room it needs.
                        let hasOutput = !current.console.contextEntries.isEmpty || !current.contextTail.isEmpty
                        ConsoleHost(request: current, density: .pip, horizontalInset: 8,
                                    live: PrettyLive(state: current.workerState, workerName: current.workerName,
                                                     turnIsRunning: current.console.workerTurnIsRunning))
                            .frame(height: conversationHeight ?? (hasOutput ? 92 : 30))
                        RequestPrompt(request: current, reply: reply, density: .compact, inset: 11)
                    }
                    // The asking worker's status: disconnected ahead of needs input, as on its tile.
                    TerminalStatusLine(state: current.workerState, size: 10.75, inset: 11,
                                       reconnectingHost: current.hostIsReconnecting ? current.host : nil) {
                        if let telemetry = current.console.workerTelemetry {
                            ProviderUsageStatus(telemetry: telemetry, size: 10)
                        }
                        // The shared ownership cue: its words whole, or the symbol alone with the
                        // full statement in its help tag and accessibility label.
                        InputOwnership(workerName: current.workerName,
                                       control: .observing(holder: current.inputHolder), size: 10.5)
                    }
                }
                .harnessConsoleSurface(current.client, raised: false)
                // What plugins add under the request: up to three figures, each a way to its page.
                // A row that opens a place is one more keyboard stop after the request's own
                // controls. When the row that held the keyboard leaves and no other row is there,
                // the keyboard goes to this request's reply, or to Hide when the reply is off.
                // A row that opens a place leaves this request and its draft as they are; Back
                // from that place returns the keyboard to the row (`rowWay`).
                ContributedRows(topGap: 6, focus: reply.focus.sibling(kind: Self.rowFocus), lostFocus: {
                    reply.focus.settle(on: [reply.focus.target(current.id),
                                            reply.focus.sibling(kind: Self.controlFocus).target(Self.hideKey)])
                }, way: rowWay,
                // Back's row comes before a pane or Hide that the window gave the keyboard to by
                // itself. This request's reply, with its draft, keeps the keyboard.
                landsByItself: { reply.focus.key(of: $0) == nil })
            }
            .padding(.horizontal, 11).padding(.top, 10).padding(.bottom, 11)
        }
        .glassSurface(.floating, radius: Radius.overlay)
        .attentionGlow(true, radius: Radius.overlay)
    }
}
