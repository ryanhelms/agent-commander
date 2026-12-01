/// The launchable harnesses and their adapter updates have independent feeds.
@MainActor
final class HarnessWindowStore {
    let harnesses: HarnessFeed
    let adapterUpdates: AdapterUpdateFeed

    init(reader: ServiceClient) {
        adapterUpdates = AdapterUpdateFeed { reader.watchAdapterUpdates() }
        harnesses = HarnessFeed(api: HarnessAPI(
            watch: { reader.watchHarnesses() },
            check: { try await reader.checkHarness($0) },
            start: { try await reader.startHarnessSession($0, purpose: $1) },
            saveSettings: { try await reader.saveHarnessSettings($0, $1) }))
        harnesses.notifyOutsideWindow()
    }
}
