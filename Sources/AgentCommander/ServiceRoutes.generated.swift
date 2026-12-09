// Code generated from plugin-api/catalog/service-routes.json by `make generate`. DO NOT EDIT.

import Foundation

/// A catalog route available on the selected service's owner socket.
struct ServiceRoute: Equatable, Sendable {
    let method: String
    let path: String
    let isEventStream: Bool

    fileprivate init(method: String, path: String, isEventStream: Bool) {
        self.method = method
        self.path = path
        self.isEventStream = isEventStream
    }

    /// Appends present query values in the order supplied by the feature.
    func appendingQuery(_ items: [(String, String?)]) -> ServiceRoute {
        let query = items.compactMap { name, value in
            value.map { Self.escaped(name) + "=" + Self.escaped($0) }
        }
        guard !query.isEmpty else { return self }
        let separator = path.contains("?") ? "&" : "?"
        return ServiceRoute(method: method, path: path + separator + query.joined(separator: "&"),
                            isEventStream: isEventStream)
    }

    fileprivate static func pathSegment(_ value: String) -> String {
        // Do not let an HTTP client normalize a captured ID as a dot segment.
        if value == "." { return "%2E" }
        if value == ".." { return "%2E%2E" }
        return escaped(value)
    }

    private static let unreserved = CharacterSet(charactersIn:
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    private static func escaped(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ""
    }
}

enum ServiceRoutes {
    /// GET /v1/ag-ui/events
    static let getAgUIEvents = ServiceRoute(method: "GET", path: "/v1/ag-ui/events", isEventStream: true)

    /// GET /v1/ag-ui/workers/{worker}
    static func getAgUIWorkersWorker(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))", isEventStream: false)
    }

    /// GET /v1/ag-ui/workers/{worker}/operations
    static func getAgUIWorkersWorkerOperations(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))/operations", isEventStream: false)
    }

    /// GET /v1/ag-ui/workers/{worker}/operations/{operation}
    static func getAgUIWorkersWorkerOperationsOperation(`worker` workerValue: String, `operation` operationValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))/operations/\(ServiceRoute.pathSegment(operationValue))", isEventStream: true)
    }

    /// POST /v1/ag-ui/workers/{worker}/operations/{operation}/tools/{call}/result
    static func postAgUIWorkersWorkerOperationsOperationToolsCallResult(`worker` workerValue: String, `operation` operationValue: String, `call` callValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))/operations/\(ServiceRoute.pathSegment(operationValue))/tools/\(ServiceRoute.pathSegment(callValue))/result", isEventStream: false)
    }

    /// POST /v1/ag-ui/workers/{worker}/requests/{qid}/reply
    static func postAgUIWorkersWorkerRequestsQidReply(`worker` workerValue: String, `qid` qidValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))/requests/\(ServiceRoute.pathSegment(qidValue))/reply", isEventStream: false)
    }

    /// POST /v1/ag-ui/workers/{worker}/run
    static func postAgUIWorkersWorkerRun(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/ag-ui/workers/\(ServiceRoute.pathSegment(workerValue))/run", isEventStream: true)
    }

    /// GET /v1/catalog/notices/events
    static let getCatalogNoticesEvents = ServiceRoute(method: "GET", path: "/v1/catalog/notices/events", isEventStream: true)

    /// GET /v1/notices
    static let getNotices = ServiceRoute(method: "GET", path: "/v1/notices", isEventStream: false)

    /// GET /v1/notices/events
    static let getNoticesEvents = ServiceRoute(method: "GET", path: "/v1/notices/events", isEventStream: true)

    /// GET /v1/harnesses
    static let getHarnesses = ServiceRoute(method: "GET", path: "/v1/harnesses", isEventStream: false)

    /// GET /v1/harnesses/events
    static let getHarnessesEvents = ServiceRoute(method: "GET", path: "/v1/harnesses/events", isEventStream: true)

    /// POST /v1/harnesses/{id}/check
    static func postHarnessesIDCheck(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/harnesses/\(ServiceRoute.pathSegment(idValue))/check", isEventStream: false)
    }

    /// POST /v1/harnesses/{id}/install
    static func postHarnessesIDInstall(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/harnesses/\(ServiceRoute.pathSegment(idValue))/install", isEventStream: false)
    }

    /// POST /v1/harnesses/{id}/login
    static func postHarnessesIDLogin(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/harnesses/\(ServiceRoute.pathSegment(idValue))/login", isEventStream: false)
    }

    /// PUT /v1/harnesses/{id}/settings
    static func putHarnessesIDSettings(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "PUT", path: "/v1/harnesses/\(ServiceRoute.pathSegment(idValue))/settings", isEventStream: false)
    }

    /// GET /v1/health
    static let getHealth = ServiceRoute(method: "GET", path: "/v1/health", isEventStream: false)

    /// GET /v1/network/workspace-handoffs/{handoff}
    static func getNetworkWorkspaceHandoffsHandoff(`handoff` handoffValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/network/workspace-handoffs/\(ServiceRoute.pathSegment(handoffValue))", isEventStream: false)
    }

    /// POST /v1/network/workspace-handoffs/{handoff}
    static func postNetworkWorkspaceHandoffsHandoff(`handoff` handoffValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/network/workspace-handoffs/\(ServiceRoute.pathSegment(handoffValue))", isEventStream: false)
    }

    /// GET /v1/plugins
    static let getPlugins = ServiceRoute(method: "GET", path: "/v1/plugins", isEventStream: false)

    /// POST /v1/plugins/grants
    static let postPluginsGrants = ServiceRoute(method: "POST", path: "/v1/plugins/grants", isEventStream: false)

    /// POST /v1/plugins/grants/revoke
    static let postPluginsGrantsRevoke = ServiceRoute(method: "POST", path: "/v1/plugins/grants/revoke", isEventStream: false)

    /// GET /v1/plugins/{id}/log
    static func getPluginsIDLog(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/log", isEventStream: false)
    }

    /// POST /v1/plugins/{id}/enable
    static func postPluginsIDEnable(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/enable", isEventStream: false)
    }

    /// POST /v1/plugins/{id}/disable
    static func postPluginsIDDisable(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/disable", isEventStream: false)
    }

    /// POST /v1/plugins/releases
    static let postPluginsReleases = ServiceRoute(method: "POST", path: "/v1/plugins/releases", isEventStream: false)

    /// GET /v1/plugins/staged
    static let getPluginsStaged = ServiceRoute(method: "GET", path: "/v1/plugins/staged", isEventStream: false)

    /// POST /v1/plugins/staged/{id}/consent
    static func postPluginsStagedIDConsent(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/staged/\(ServiceRoute.pathSegment(idValue))/consent", isEventStream: false)
    }

    /// POST /v1/plugins/staged/{id}/discard
    static func postPluginsStagedIDDiscard(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/staged/\(ServiceRoute.pathSegment(idValue))/discard", isEventStream: false)
    }

    /// POST /v1/plugins/{id}/rollback
    static func postPluginsIDRollback(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/rollback", isEventStream: false)
    }

    /// GET /v1/plugins/updates
    static let getPluginsUpdates = ServiceRoute(method: "GET", path: "/v1/plugins/updates", isEventStream: false)

    /// POST /v1/plugins/updates/check
    static let postPluginsUpdatesCheck = ServiceRoute(method: "POST", path: "/v1/plugins/updates/check", isEventStream: false)

    /// GET /v1/plugins/contributions
    static let getPluginsContributions = ServiceRoute(method: "GET", path: "/v1/plugins/contributions", isEventStream: false)

    /// GET /v1/plugins/contributions/events
    static let getPluginsContributionsEvents = ServiceRoute(method: "GET", path: "/v1/plugins/contributions/events", isEventStream: true)

    /// GET /v1/plugins/{id}/pages/{page}
    static func getPluginsIDPagesPage(`id` idValue: String, `page` pageValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/pages/\(ServiceRoute.pathSegment(pageValue))", isEventStream: false)
    }

    /// GET /v1/plugins/{id}/pages/{page}/events
    static func getPluginsIDPagesPageEvents(`id` idValue: String, `page` pageValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/pages/\(ServiceRoute.pathSegment(pageValue))/events", isEventStream: true)
    }

    /// POST /v1/plugins/{id}/pages/{page}/commands
    static func postPluginsIDPagesPageCommands(`id` idValue: String, `page` pageValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/pages/\(ServiceRoute.pathSegment(pageValue))/commands", isEventStream: false)
    }

    /// GET /v1/plugins/{id}/pages/{page}/files/{path...}
    static func getPluginsIDPagesPageFilesPath(`id` idValue: String, `page` pageValue: String, `path` pathValue: [String]) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/pages/\(ServiceRoute.pathSegment(pageValue))/files/\(pathValue.map(ServiceRoute.pathSegment).joined(separator: "/"))", isEventStream: false)
    }

    /// POST /v1/plugins/{id}/sharing
    static func postPluginsIDSharing(`id` idValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/plugins/\(ServiceRoute.pathSegment(idValue))/sharing", isEventStream: false)
    }

    /// POST /v1/protected-runs
    static let postProtectedRuns = ServiceRoute(method: "POST", path: "/v1/protected-runs", isEventStream: false)

    /// GET /v1/workspaces
    static let getWorkspaces = ServiceRoute(method: "GET", path: "/v1/workspaces", isEventStream: false)

    /// GET /v1/workspaces/{workspace}/roots/{host}
    static func getWorkspacesWorkspaceRootsHost(`workspace` workspaceValue: String, `host` hostValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workspaces/\(ServiceRoute.pathSegment(workspaceValue))/roots/\(ServiceRoute.pathSegment(hostValue))", isEventStream: false)
    }

    /// POST /v1/workspaces/{workspace}/roots/{host}
    static func postWorkspacesWorkspaceRootsHost(`workspace` workspaceValue: String, `host` hostValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workspaces/\(ServiceRoute.pathSegment(workspaceValue))/roots/\(ServiceRoute.pathSegment(hostValue))", isEventStream: false)
    }

    /// GET /v1/projects/{project}/roots/{host}
    static func getProjectsProjectRootsHost(`project` projectValue: String, `host` hostValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/projects/\(ServiceRoute.pathSegment(projectValue))/roots/\(ServiceRoute.pathSegment(hostValue))", isEventStream: false)
    }

    /// POST /v1/projects/{project}/roots/{host}
    static func postProjectsProjectRootsHost(`project` projectValue: String, `host` hostValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/projects/\(ServiceRoute.pathSegment(projectValue))/roots/\(ServiceRoute.pathSegment(hostValue))", isEventStream: false)
    }

    /// GET /v1/projects
    static let getProjects = ServiceRoute(method: "GET", path: "/v1/projects", isEventStream: false)

    /// POST /v1/projects
    static let postProjects = ServiceRoute(method: "POST", path: "/v1/projects", isEventStream: false)

    /// POST /v1/requests/{qid}/reconcile
    static func postRequestsQidReconcile(`qid` qidValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/requests/\(ServiceRoute.pathSegment(qidValue))/reconcile", isEventStream: false)
    }

    /// POST /v1/requests/{qid}/reply
    static func postRequestsQidReply(`qid` qidValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/requests/\(ServiceRoute.pathSegment(qidValue))/reply", isEventStream: false)
    }

    /// GET /v1/runs
    static let getRuns = ServiceRoute(method: "GET", path: "/v1/runs", isEventStream: false)

    /// POST /v1/runs
    static let postRuns = ServiceRoute(method: "POST", path: "/v1/runs", isEventStream: false)

    /// GET /v1/runs/{run}
    static func getRunsRun(`run` runValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/runs/\(ServiceRoute.pathSegment(runValue))", isEventStream: false)
    }

    /// POST /v1/runs/{run}/integrations
    static func postRunsRunIntegrations(`run` runValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/runs/\(ServiceRoute.pathSegment(runValue))/integrations", isEventStream: false)
    }

    /// POST /v1/runs/{run}/stop
    static func postRunsRunStop(`run` runValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/runs/\(ServiceRoute.pathSegment(runValue))/stop", isEventStream: false)
    }

    /// POST /v1/runs/{run}/delegations-v2
    static func postRunsRunDelegationsV2(`run` runValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/runs/\(ServiceRoute.pathSegment(runValue))/delegations-v2", isEventStream: false)
    }

    /// POST /v1/runs/{run}/workers
    static func postRunsRunWorkers(`run` runValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/runs/\(ServiceRoute.pathSegment(runValue))/workers", isEventStream: false)
    }

    /// GET /v1/settings/transcript
    static let getSettingsTranscript = ServiceRoute(method: "GET", path: "/v1/settings/transcript", isEventStream: false)

    /// POST /v1/settings/transcript
    static let postSettingsTranscript = ServiceRoute(method: "POST", path: "/v1/settings/transcript", isEventStream: false)

    /// POST /v1/workers/{worker}/control
    static func postWorkersWorkerControl(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/control", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/elicitations
    static func getWorkersWorkerElicitations(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/elicitations", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/elicitations/{elicitation}/reply
    static func postWorkersWorkerElicitationsElicitationReply(`worker` workerValue: String, `elicitation` elicitationValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/elicitations/\(ServiceRoute.pathSegment(elicitationValue))/reply", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/history
    static func getWorkersWorkerHistory(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/history", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/interrupt
    static func postWorkersWorkerInterrupt(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/interrupt", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/live-source/events
    static func getWorkersWorkerLiveSourceEvents(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/live-source/events", isEventStream: true)
    }

    /// POST /v1/workers/{worker}/messages
    static func postWorkersWorkerMessages(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/messages", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/messages/{message}/cancel
    static func postWorkersWorkerMessagesMessageCancel(`worker` workerValue: String, `message` messageValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/messages/\(ServiceRoute.pathSegment(messageValue))/cancel", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/native-session
    static func postWorkersWorkerNativeSession(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/native-session", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/provider-sessions
    static func getWorkersWorkerProviderSessions(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/provider-sessions", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/questions/{qid}
    static func getWorkersWorkerQuestionsQid(`worker` workerValue: String, `qid` qidValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/questions/\(ServiceRoute.pathSegment(qidValue))", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/reattach
    static func postWorkersWorkerReattach(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/reattach", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/session
    static func getWorkersWorkerSession(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/session", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/ssh-link
    static func postWorkersWorkerSshLink(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/ssh-link", isEventStream: false)
    }

    /// POST /v1/workers/{worker}/stop
    static func postWorkersWorkerStop(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/stop", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/terminal
    static func getWorkersWorkerTerminal(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/terminal", isEventStream: false)
    }

    /// GET /v1/workers/{worker}/tool-details
    static func getWorkersWorkerToolDetails(`worker` workerValue: String) -> ServiceRoute {
        ServiceRoute(method: "GET", path: "/v1/workers/\(ServiceRoute.pathSegment(workerValue))/tool-details", isEventStream: false)
    }

    /// GET /v1/hooks
    static let getHooks = ServiceRoute(method: "GET", path: "/v1/hooks", isEventStream: false)

    /// GET /v1/hooks/blocks
    static let getHooksBlocks = ServiceRoute(method: "GET", path: "/v1/hooks/blocks", isEventStream: false)

    /// POST /v1/hooks/blocks/{block}/allow-once
    static func postHooksBlocksBlockAllowOnce(`block` blockValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/hooks/blocks/\(ServiceRoute.pathSegment(blockValue))/allow-once", isEventStream: false)
    }

    /// POST /v1/hooks/{hook}/disable
    static func postHooksHookDisable(`hook` hookValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/hooks/\(ServiceRoute.pathSegment(hookValue))/disable", isEventStream: false)
    }

    /// POST /v1/hooks/{hook}/enable
    static func postHooksHookEnable(`hook` hookValue: String) -> ServiceRoute {
        ServiceRoute(method: "POST", path: "/v1/hooks/\(ServiceRoute.pathSegment(hookValue))/enable", isEventStream: false)
    }
}
