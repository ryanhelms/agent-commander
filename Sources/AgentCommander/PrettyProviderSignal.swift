import Foundation

// PRETTY PROVIDER SIGNAL (DESIGN.md, "Pretty transcript"; spec section H, "API error" and
// "Hook messages")
// A legacy Claude stream or journal can say, on its own envelope, that a model request failed or
// that a hook spoke. The service keeps the row where the event arrived, gives it the `system`
// role, and states the type in `metadata.providerSignal` as exactly one of `model_api_error`,
// `hook_system_message`, `hook_non_blocking_error` or `hook_blocked`
// (internal/service/console_event.go). The row's text is the provider's own words, bounded by the
// service: the first sentence of a model error, or a hook's message. Raw hook output, commands and
// API payloads stay in the original source.
//
//   Values          ProviderSignalMark       what the message's metadata says: one exact type
//   Feature layer   ActivityEvent            a hook's label, ink and whether it folds
//                   ActivityStep             the model failure's failure line
//
// Nothing is inferred. The mark is read only from `metadata.providerSignal`, matched on the whole
// value, on a `system` message with no tool call. Text that reads like an error or a hook is never
// a signal, and a value that is not one of the four leaves the row as it was.

/// What the service's metadata says about one legacy provider signal.
enum ProviderSignalMark: String, Equatable, Sendable {
    /// The model request failed. Drawn as a failure line; never folds.
    case modelAPIError = "model_api_error"
    /// A hook's message to the session. The quiet line "Hook"; folds.
    case hookSystemMessage = "hook_system_message"
    /// A hook reported an error that did not stop the work. Stays visible in attention ink.
    case hookNonBlockingError = "hook_non_blocking_error"
    /// A hook blocked the work. Stays visible in attention ink.
    case hookBlocked = "hook_blocked"

    /// The metadata field the service writes.
    static let field = "providerSignal"
    /// The role the service gives every signal row.
    static let role = "system"

    /// Nil unless the message is a signal row: a `system` message with no tool call or tool
    /// result whose `metadata.providerSignal` is a string equal to one of the four types.
    init?(message: AGUIMessage) {
        guard message.role == Self.role, message.toolCallID == nil, message.toolCalls?.isEmpty ?? true,
              message.error?.isEmpty ?? true, !message.hasStructuredContent,
              let value = message.metadata?[Self.field]?.stringValue,
              let mark = Self(rawValue: value) else { return nil }
        self = mark
    }

    /// The row joins the group of finished lines beside it: only a hook's own message.
    var folds: Bool { self == .hookSystemMessage }

    /// The model failure's fixed sentence (spec section H, "API error").
    static let failedSentence = ActivitySentence("The model request failed")

    /// The row's text as Pretty shows it. With `hidesSecrets` (the transcript setting,
    /// `ToolDetailStore.hidesSecrets`), a value that looks like a secret is hidden as
    /// `SecretValues.masked(prose:)` hides it; the record keeps the text as sent.
    static func shown(_ body: String, hidesSecrets: Bool) -> String {
        let text = body.trimmingCharacters(in: .whitespacesAndNewlines)
        return hidesSecrets ? SecretValues.masked(prose: text).text : text
    }
}

extension ActivityStep {
    /// The failure line of a failed model request: "The model request failed" with the `failed`
    /// tag, then the provider's first sentence as the service kept it. With no text there is no
    /// reason line. Nil for any entry that is not a model failure.
    init?(modelFailure entry: TranscriptEntry, hidesSecrets: Bool = false) {
        guard entry.providerSignal == .modelAPIError, case .other(_, let text) = entry.kind else { return nil }
        self.init(id: entry.id, kind: .quiet, entries: [entry], state: .failed,
                  sentence: ProviderSignalMark.failedSentence, tag: .failed)
        let reason = ProviderSignalMark.shown(text, hidesSecrets: hidesSecrets)
        if !reason.isEmpty {
            failure = ActivityFailure(outcome: .failed, reason: reason, exact: reason)
        }
    }
}

extension ActivityEvent {
    /// The row of a hook signal, by its type alone.
    ///
    /// - `hook_system_message`: the quiet line "Hook", folded with the lines beside it.
    /// - `hook_non_blocking_error`: "Hook error" in attention ink, never folded.
    /// - `hook_blocked`: "Hook blocked" in attention ink, never folded.
    ///
    /// Nil for a model failure, which is a failure line and not an event. The message is prepared
    /// once, here, so the row, the folded line and VoiceOver read the same text.
    init?(hook signal: ProviderSignalMark, body: String, hidesSecrets: Bool = false) {
        let detail = ProviderSignalMark.shown(body, hidesSecrets: hidesSecrets)
        switch signal {
        case .modelAPIError:
            return nil
        case .hookSystemMessage:
            self.init(symbol: "arrow.turn.down.right", label: "Hook", detail: detail, tone: .quiet)
        case .hookNonBlockingError:
            self.init(symbol: "exclamationmark.triangle", label: "Hook error", detail: detail, tone: .attention)
        case .hookBlocked:
            self.init(symbol: "hand.raised", label: "Hook blocked", detail: detail, tone: .attention)
        }
        assert(folds == signal.folds)
    }
}
