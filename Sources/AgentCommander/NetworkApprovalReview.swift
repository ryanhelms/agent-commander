import SwiftUI

// ATOMIC LEVEL: Values and a modifier (Network, Approvals: one approval in review).
// An approval opens where it is listed: beside the tables in the page's aside, or as a full view
// over the page, chosen per approval. This file holds what the page keeps for that and nothing
// that answers: an answer is the inspector's own button, sent through the page's one `decide`.
// The parts are the Needs you review's own (NeedsYouReviewModel.swift, NeedsYouReview.swift):
// its modes, its width rule, its bar and its row return. Only what Approvals adds is here.
//
//   NetworkApprovalReviewState   each approval's mode, and the row a closed review returns to
//   NetworkApprovalSendCheck     why an answer is not sent: the approval left the list or lapsed
//   WindowFocus.approvalRows     the approval rows' leaves in the window's keyboard focus
//   NetworkApprovalRowReturn     hands the keyboard back to the row a closed review names

/// What the Approvals page keeps about its review, by `server/approval`. Which approval is open
/// is the window's route; this never names one.
struct NetworkApprovalReviewState: Equatable, Sendable {
    /// The mode each approval was last shown in. One never opened is shown beside the tables.
    private(set) var modes: [String: NeedsYouReviewMode] = [:]
    /// The row keyboard focus goes back to. `token` changes with each close.
    private(set) var returnTo: NeedsYouReviewState.Return?

    func mode(for row: String) -> NeedsYouReviewMode { modes[row] ?? .aside }

    /// Sets the mode of one approval only.
    mutating func setMode(_ mode: NeedsYouReviewMode, for row: String) {
        modes[row] = mode
    }

    /// The review of `row` closed: Close, the named Back or Escape. The keyboard goes back to that
    /// row, when the table still lists it by then.
    mutating func close(_ row: String) {
        returnTo = NeedsYouReviewState.Return(id: row, token: (returnTo?.token ?? 0) + 1)
    }
}

/// Reads an approval again at the moment its answer is sent. The network model stays the one
/// authority on an answer: this only keeps back one the live list already says can't be taken.
enum NetworkApprovalSendCheck {
    /// Why the answer is not sent, as that request's own result, or nil when it goes on to the
    /// model. `listed` is what the network lists on the server now.
    static func refusal(_ approval: MultiplayerApproval, on server: String, listed: [MultiplayerApproval], now: Date,
                        approve: Bool) -> NetworkActionResult? {
        let lead = approval.answerFailure(approve)
        guard let current = listed.first(where: { $0.id == approval.id }) else {
            return .failed(id: approval.id, server: server,
                           reason: MultiplayerSentence.join(lead, "It was answered or expired, or it is no longer yours to answer."))
        }
        if let expires = current.expires, expires <= now {
            return .failed(id: approval.id, server: server, reason: MultiplayerSentence.join(lead, "It expired."))
        }
        return nil
    }
}

extension WindowFocus {
    /// Network › Approvals' keyboard leaves in the window that draws the page
    /// (ShellWindowFocus.swift): an approval's row, by `server/approval`.
    var approvalRows: WindowFocusScope { scope(plugin: NetworkSystemPlugin.pluginID, kind: "approval-row") }
}

/// Hands the keyboard and VoiceOver back to the row a closed review names. It is the Needs you
/// list's return (`NeedsYouRowReturn`, `NeedsYouList.returnDelays`), asked of the window's own
/// focus: a request 90 ms after the close, then its outcome read back and asked again while the
/// row does not hold it, four requests at most.
///
/// The return is to the exact row. It is dropped when the table no longer lists that row, when
/// the person has pressed a key or the mouse since, when
/// anything opens in the aside or the full view, and when the page leaves.
struct NetworkApprovalRowReturn: ViewModifier {
    let returnTo: NeedsYouReviewState.Return?
    /// The approval rows listed now, as `server/approval`.
    let listed: [String]
    /// Something is open beside or over the page: no row takes the keyboard from it.
    let isCovered: Bool
    let rows: WindowFocusScope
    let voiceOver: AccessibilityFocusState<String?>.Binding

    /// The return in progress, from the review closing until the row holds focus or it gives up.
    @State private var returning: NeedsYouRowReturn?
    @State private var returnStartedAt: TimeInterval = 0
    /// Whether the page is drawn. The window's focus outlives it, so a request that was waiting
    /// when the page left must not be made: it would take the keyboard from another page.
    @State private var presence = NeedsYouListPresence()

    func body(content: Content) -> some View {
        content
            .onChange(of: returnTo) { _, target in
                guard let target, listed.contains(target.id) else {
                    returning = nil
                    return
                }
                let first = NeedsYouRowReturn(row: target.id, token: target.token)
                returnStartedAt = ProcessInfo.processInfo.systemUptime
                returning = first
                Task { @MainActor in
                    try? await Task.sleep(for: NeedsYouList.returnDelays[0])
                    if presence.isShown, returning == first { ask(first) }
                }
            }
            // This runs in the SwiftUI update that carried a request, so what is read back after
            // it is SwiftUI's answer to that request and never the request itself.
            .onChange(of: returning) { _, asked in
                guard let asked, asked.askedAt != nil else { return }
                guard asked.attempt + 1 < NeedsYouList.returnDelays.count else {
                    returning = nil
                    return
                }
                Task { @MainActor in
                    try? await Task.sleep(for: NeedsYouList.returnDelays[asked.attempt + 1])
                    guard presence.isShown, returning == asked else { return }
                    let focused = rows.wrappedValue == asked.row ? asked.row : nil
                    let next = asked.next(focused: focused, listed: listed, lastPress: NeedsYouRowReturn.lastPress())
                    returning = next
                    if let next { ask(next) }
                }
            }
            .onChange(of: isCovered) { _, covered in
                if covered { returning = nil }
            }
            .onAppear { presence.isShown = true }
            .onDisappear {
                presence.isShown = false
                returning = nil
            }
    }

    /// AppKit can focus another row as an aside leaves. A press after this return began cancels
    /// the request, while automatic focus still goes back to the exact opener.
    private func ask(_ next: NeedsYouRowReturn) {
        guard !isCovered, listed.contains(next.row),
              (NeedsYouRowReturn.lastPress() ?? 0) <= returnStartedAt else {
            returning = nil
            return
        }
        returning = next.asked(at: ProcessInfo.processInfo.systemUptime)
        rows.wrappedValue = next.row
        voiceOver.wrappedValue = next.row
    }
}
