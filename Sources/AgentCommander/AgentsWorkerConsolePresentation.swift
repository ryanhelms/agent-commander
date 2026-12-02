/// The worker data presented by Agents consoles. The shell still routes by the shared worker
/// and request IDs. Keeping the feature state in one value preserves snapshot equality.
struct WorkerConsolePresentation: Equatable {
    /// Structured entries from the worker. Empty when the console shows its plain output.
    var transcript: [TranscriptEntry] = []
    /// Follow-ups the service has accepted for this worker and not yet delivered to it.
    var queuedFollowUps = 0
    /// The follow-ups the service holds for this worker's next turn, oldest first, as written.
    var queuedMessages: [QueuedFollowUp] = []
    /// Every follow-up receipt of a managed local Claude worker, from the service's durable
    /// `control.messages`, with what a queued one waits for. Nil for every other worker and while
    /// the service lists none; those keep the `queuedFollowUps` cue.
    var followUpReceipts: FollowUpReceipts? = nil
    /// The service has been asked to interrupt this worker's current turn and has not done so yet.
    var interruptRequested = false
    /// The service's receipt for the latest interrupt of this worker, with the last confirmed step
    /// and outcome, addressed to its original turn. Nil from an older service and for a coordinator,
    /// whose surfaces keep the `interruptRequested` cue.
    var interruptReceipt: InterruptReceiptStatement? = nil
    /// Short ID of this worker's most recent answered request whose delivery the service could not
    /// confirm. The answer was accepted; whether the worker received it is unknown.
    var unconfirmedReply: String? = nil
    /// What the bound provider session last reported about its consumption. Nil for a worker
    /// without a session, whose footer shows no usage cue; empty when it has reported nothing.
    var telemetry: ProviderTelemetry? = nil
    /// The service's reported progress for a delegated worker on the built-in local Claude
    /// session. Nil for every other worker, whose footer and Pretty status are unchanged.
    var claudeProgress: ClaudeProgressTrack? = nil
    /// The prompt content the session accepts beyond text, from the service's control record.
    /// Nil from an older service, and the follow-up then offers no file context.
    var promptCapabilities: WorkerPromptCapabilities? = nil
    /// The jobs this worker's calls started, each read from the run by exact ID.
    var backgroundJobs: [BackgroundJob] = []
    /// Who answers this delegated worker's input while the developer does not. Nil for a
    /// coordinator, and while the developer answers.
    var inputOwner: WorkerInputOwner? = nil

    var details: PresentationDetails? {
        self == Self() ? nil : PresentationDetails(self)
    }
}

extension WorkerPresentation {
    var console: WorkerConsolePresentation {
        details?.value(as: WorkerConsolePresentation.self) ?? WorkerConsolePresentation()
    }

    /// The owner this worker waits for: it needs input, and none of it is the developer's to give.
    var waitsOnOwner: WorkerInputOwner? {
        state == .needsInput && request == nil ? console.inputOwner : nil
    }

    /// The status word every surface of this worker reads: "Waiting for coordinator" while its
    /// owner answers, otherwise the task state's own label.
    var statusLabel: String { waitsOnOwner?.waitingLabel ?? state.label }
}
