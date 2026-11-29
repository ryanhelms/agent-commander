import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// The page aside: the width a person chooses is kept per surface, a narrow window shows it
// narrower without writing that back, and the Board and Servers each use their own keys.

@MainActor @Suite struct PageAsideTests {
    @Test func withNoChoiceTheAsideTakesTheInspectorWidth() {
        #expect(PageAsideWidth.shown(stored: 0, available: 1280) == NetworkLayout.inspectorWidth)
    }

    @Test func aStoredWidthIsShownWithinTheAsidesLimits() {
        #expect(PageAsideWidth.shown(stored: 600, available: 1600) == 600)
        #expect(PageAsideWidth.shown(stored: 10, available: 1600) == PageAsideWidth.minimum)
        #expect(PageAsideWidth.shown(stored: 5000, available: 4000) == PageAsideWidth.maximum)
    }

    @Test func aNarrowWindowShowsTheAsideNarrowerAndLeavesSomeOfThePage() {
        let shown = PageAsideWidth.shown(stored: 700, available: 640)
        #expect(shown == 640 - PageAsideWidth.pageReveal)
        // The stored choice is an input only: the shown width comes back when the window widens.
        #expect(PageAsideWidth.shown(stored: 700, available: 1600) == 700)
    }

    @Test func aWindowNarrowerThanTheMinimumShowsTheAsideAtTheWindowsWidth() {
        #expect(PageAsideWidth.shown(stored: 0, available: 300) == 300)
    }

    @Test func draggingTheLeadingEdgeLeftWidensTheAside() {
        #expect(PageAsideWidth.dragged(from: 420, by: -100, available: 1600) == 520)
        #expect(PageAsideWidth.dragged(from: 420, by: 200, available: 1600) == PageAsideWidth.minimum)
        // A drag can't take more than the room the window has.
        #expect(PageAsideWidth.dragged(from: 420, by: -2000, available: 900) == 900 - PageAsideWidth.pageReveal)
    }

    @Test func oneStepMovesTheEdgeByTheStep() {
        #expect(PageAsideWidth.stepped(from: 420, wider: true, available: 1600) == 420 + PageAsideWidth.step)
        #expect(PageAsideWidth.stepped(from: 420, wider: false, available: 1600) == 420 - PageAsideWidth.step)
    }

    @Test func aResizeThatCantMoveTheEdgeAtTheCapStoresNothing() {
        // Stored 700, window room 544: shown at the cap. Widening can't move the edge.
        let shown = PageAsideWidth.shown(stored: 700, available: 640)
        let wider = PageAsideWidth.stepped(from: shown, wider: true, available: 640)
        #expect(PageAsideWidth.committed(wider, from: shown) == nil)
        let dragged = PageAsideWidth.dragged(from: shown, by: -200, available: 640)
        #expect(PageAsideWidth.committed(dragged, from: shown) == nil)
        // Narrowing does move it, and is stored.
        let narrower = PageAsideWidth.stepped(from: shown, wider: false, available: 640)
        #expect(PageAsideWidth.committed(narrower, from: shown) == shown - PageAsideWidth.step)
    }

    @Test func eachSurfaceKeepsItsWidthUnderItsOwnKey() {
        let keys = [TeamsBoardBand.asideKey, NetworkServersPage.serverAsideKey, NetworkServersPage.addAsideKey]
        #expect(Set(keys.map(PageAsideWidth.defaultsKey)).count == 3)
        #expect(PageAsideWidth.defaultsKey("teams.board.card") == "pageAside.width.teams.board.card")
    }

    @Test func showingTheAsideInANarrowWindowDoesNotOverwriteTheStoredWidth() {
        let key = "test.pageAside.\(UUID().uuidString)"
        let defaults = UserDefaults.standard
        defaults.set(640.0, forKey: PageAsideWidth.defaultsKey(key))
        defer { defaults.removeObject(forKey: PageAsideWidth.defaultsKey(key)) }
        let page = Color.clear.frame(width: 500, height: 400)
            .pageAside(widthKey: key, isPresented: true) { Text("Aside") }
            .environment(\.theme, .console)
        let host = NSHostingView(rootView: page)
        host.frame = CGRect(x: 0, y: 0, width: 500, height: 400)
        host.layoutSubtreeIfNeeded()
        #expect(defaults.double(forKey: PageAsideWidth.defaultsKey(key)) == 640)
    }
}
