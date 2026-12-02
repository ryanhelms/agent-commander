import Testing
@testable import AgentCommander

struct ServiceRoutesTests {
    @Test func ownerRoutePreservesTheCatalogMethodAndStreamKind() {
        let check = ServiceRoutes.postHarnessesIDCheck(id: "codex")
        #expect(check.method == "POST")
        #expect(check.path == "/v1/harnesses/codex/check")
        #expect(!check.isEventStream)

        let events = ServiceRoutes.getAgUIEvents.appendingQuery([("projection", "incremental")])
        #expect(events.method == "GET")
        #expect(events.path == "/v1/ag-ui/events?projection=incremental")
        #expect(events.isEventStream)
    }

    @Test func pathSegmentsAndQueryValuesKeepTheirOwnBoundaries() {
        let page = ServiceRoutes.getPluginsIDPagesPageEvents(id: "example.notes", page: "café/live?")
        let events = page.appendingQuery([("filter", "+ &/#"), ("omit", nil)])
        #expect(events.path == "/v1/plugins/example.notes/pages/caf%C3%A9%2Flive%3F/events?filter=%2B%20%26%2F%23")

        let file = ServiceRoutes.getPluginsIDPagesPageFilesPath(
            id: "example.notes", page: "detail", path: ["assets", "a/b#%.png"]
        )
        #expect(file.path == "/v1/plugins/example.notes/pages/detail/files/assets/a%2Fb%23%25.png")
        #expect(ServiceRoutes.getRunsRun(run: "..").path == "/v1/runs/%2E%2E")
    }
}
