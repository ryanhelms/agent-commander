import SwiftUI
import Testing
@testable import AgentCommander

@MainActor struct WindowOverlayTests {
    @Test func overlaysKeepTheTemplateSlotsAndTheFirstContributionForEach() {
        let side = WindowOverlay(id: "first.side", slot: .side(pinned: true)) { AnyView(EmptyView()) }
        let duplicateSide = WindowOverlay(id: "second.side", slot: .side(pinned: false)) { AnyView(EmptyView()) }
        let floating = WindowOverlay(id: "first.floating", slot: .floating) { AnyView(EmptyView()) }
        let slots = WindowOverlays([floating, side, duplicateSide])

        #expect(slots.side?.id == side.id)
        #expect(slots.sidePinned)
        #expect(slots.floating?.id == floating.id)
        #expect(!WindowOverlays([floating]).sidePinned)
    }

    @Test func repeatedCompositionStartsOneCompanionForEachWindow() {
        final class Fixture {}
        var starts = 0
        let companion = WindowCompanion(id: "test.companion") {
            starts += 1
            return Fixture()
        }
        let firstWindow = WindowCompanions()
        let secondWindow = WindowCompanions()

        firstWindow.start([companion])
        firstWindow.start([companion])
        #expect(starts == 1)

        secondWindow.start([companion])
        #expect(starts == 2)
    }
}
