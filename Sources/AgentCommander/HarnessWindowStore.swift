/// The launchable harnesses and their adapter updates have independent feeds.
@MainActor
final class HarnessWindowStore {
    let harnesses: HarnessFeed
    let adapterUpdates: AdapterUpdateFeed

    init(reader: ServiceClient) {
        adapterUpdates = AdapterUpdateFeed { reader.watchAdapterUpdates() }
        harnesses = HarnessFeed {
            let endpoint = reader.endpointSelection
            return HarnessAPI(
                watch: { reader.watchHarnesses(at: endpoint) },
                check: { try await reader.checkHarness($0, expecting: endpoint) },
                start: { try await reader.startHarnessSession($0, purpose: $1, expecting: endpoint) },
                saveSettings: { try await reader.saveHarnessSettings($0, $1, expecting: endpoint) })
        }
        harnesses.notifyOutsideWindow()
    }
}
