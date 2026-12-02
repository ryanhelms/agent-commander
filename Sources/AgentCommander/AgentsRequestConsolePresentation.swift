/// The console data that follows a pending request into Agents and the Needs You PiP.
/// Shared request identity, evidence, and reply controls stay on the request itself.
struct RequestConsolePresentation: Equatable {
    /// The worker's most recent structured entries. Empty when the console shows its plain tail.
    var contextEntries: [TranscriptEntry] = []
    /// The worker's current conversation turn, grouped the same way as in its focused console.
    var turnEntries: [TranscriptEntry] = []
    /// The jobs and provider usage the same worker's console shows.
    var workerBackgroundJobs: [BackgroundJob] = []
    var workerTelemetry: ProviderTelemetry? = nil
    /// The service reports that the asking worker is still in its turn.
    var workerTurnIsRunning = false
    /// The call named by the permission itself. The one-open-call fallback never sets this value.
    var exactApprovalToolID: String? = nil
    /// The request's ask, waits, and linked result, resolved from the full transcript.
    var requestWorkflow: CommanderWorkflow? = nil

    var prettyEntries: [TranscriptEntry] { turnEntries.isEmpty ? contextEntries : turnEntries }

    var details: PresentationDetails? {
        self == Self() ? nil : PresentationDetails(self)
    }
}

extension RequestPresentation {
    var console: RequestConsolePresentation {
        details?.value(as: RequestConsolePresentation.self) ?? RequestConsolePresentation()
    }

    /// The call the permission named by exact ID, kept in the console details. The exact-plan
    /// decision (`PrettyPlanDecision.resolve`) reads it from the request it verifies.
    var exactApprovalToolID: String? {
        get { console.exactApprovalToolID }
        set {
            var console = console
            console.exactApprovalToolID = newValue
            details = console.details
        }
    }
}
