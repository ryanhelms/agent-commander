import AppKit
import Testing
@testable import AgentCommander

// Issue #256: the floating PiP's first placement, before the developer moves it. It sits over the
// cockpit's workspace in the in-window PiP's lower trailing corner, and falls back to the main
// screen's corner without a cockpit on screen. The geometry is exercised as plain values in screen
// coordinates (y up). Nothing here opens a window, touches the running app or writes preferences.

@MainActor @Suite struct FloatingPiPPlacementTests {
    private typealias Geometry = FloatingPiPGeometry

    /// A laptop screen's visible area, below the menu bar.
    private let laptop = NSRect(x: 0, y: 0, width: 1728, height: 1079)
    /// A second display to the left of it.
    private let leftDisplay = NSRect(x: -1920, y: 0, width: 1920, height: 1050)

    private func place(_ workspace: NSRect?, screens: [NSRect]? = nil, main: NSRect? = nil,
                       stack: NSSize = FloatingPiPGeometry.defaultStack, isChosen: Bool = false) -> NSRect? {
        Geometry.unplacedFrame(stack: stack, isChosen: isChosen, workspace: workspace,
                               screens: screens ?? [laptop], main: main ?? laptop)
    }

    /// The visible card inside the panel's clear margin.
    private func stack(_ frame: NSRect) -> NSRect {
        frame.insetBy(dx: Geometry.margin, dy: Geometry.margin)
    }

    /// The stack's lower trailing corner sits the in-window PiP's insets in from the area's.
    private func expectCorner(_ frame: NSRect, of area: NSRect, sourceLocation: SourceLocation = #_sourceLocation) {
        let card = stack(frame)
        #expect(card.maxX == area.maxX - Metric.pipTrailing, sourceLocation: sourceLocation)
        #expect(card.minY == area.minY + Metric.pipBottom, sourceLocation: sourceLocation)
    }

    @Test func aFullSizeCockpitHasTheDefaultStackOverItsWorkspace() throws {
        // The preview's 1600 x 1000 window, 62 pt below the top; the canvas beside a 250 pt sidebar.
        let workspace = NSRect(x: 314, y: 41, width: 1350, height: 924)
        let frame = try #require(place(workspace))
        expectCorner(frame, of: workspace)
        #expect(stack(frame).size == Geometry.defaultStack)
        #expect(workspace.contains(stack(frame)))
    }

    @Test func aCompactOffsetWindowKeepsTheDefaultStackInsideItsWorkspace() throws {
        let workspace = NSRect(x: 400, y: 300, width: 760, height: 560)
        let frame = try #require(place(workspace))
        let card = stack(frame)
        expectCorner(frame, of: workspace)
        #expect(card.maxY <= workspace.maxY - Geometry.screenInset)
        #expect(card.minX >= workspace.minX + Geometry.screenInset)
        #expect(card.width == Geometry.defaultStack.width)
        #expect(card.height == 560 - Metric.pipBottom - Geometry.screenInset)
    }

    @Test func theSmallestCockpitStillGetsTheMinimumStack() throws {
        let workspace = NSRect(x: 500, y: 400, width: 300, height: 200)
        let frame = try #require(place(workspace))
        expectCorner(frame, of: workspace)
        #expect(stack(frame).size == Geometry.minimumStack)
    }

    @Test func aCockpitOnAnotherDisplayHasThePanelOnThatDisplay() throws {
        let workspace = NSRect(x: -1700, y: 100, width: 1200, height: 800)
        let frame = try #require(place(workspace, screens: [laptop, leftDisplay]))
        expectCorner(frame, of: workspace)
        #expect(leftDisplay.contains(stack(frame)))
    }

    @Test func aWindowPartlyOffScreenHasThePanelOverItsVisiblePart() throws {
        // The window hangs past the screen's trailing edge.
        let workspace = NSRect(x: 1300, y: 200, width: 1000, height: 700)
        let visible = workspace.intersection(laptop)
        let frame = try #require(place(workspace))
        expectCorner(frame, of: visible)
        #expect(laptop.contains(stack(frame)))
        #expect(stack(frame).width == visible.width - Metric.pipTrailing - Geometry.screenInset)
    }

    @Test func aWindowAcrossTwoDisplaysUsesTheOneShowingMostOfIt() throws {
        let workspace = NSRect(x: -400, y: 100, width: 1400, height: 800)
        let frame = try #require(place(workspace, screens: [laptop, leftDisplay]))
        expectCorner(frame, of: workspace.intersection(laptop))
    }

    @Test func aSizeTheDeveloperChoseIsFittedToTheScreenNotTheWorkspace() throws {
        let workspace = NSRect(x: 400, y: 300, width: 760, height: 560)
        let chosen = NSSize(width: 900, height: 900)
        let frame = try #require(place(workspace, stack: chosen, isChosen: true))
        expectCorner(frame, of: workspace)
        #expect(stack(frame).size == chosen)
    }

    @Test func withoutACockpitThePanelTakesTheMainScreensCornerAsBefore() throws {
        let frame = try #require(place(nil))
        // The placement before #256, written out.
        let size = Geometry.panelSize(stack: Geometry.fitted(Geometry.defaultStack, in: laptop))
        let before = NSRect(x: laptop.maxX - Metric.pipTrailing - size.width + Geometry.margin,
                            y: laptop.minY + Metric.pipBottom - Geometry.margin,
                            width: size.width, height: size.height)
        #expect(frame == before)
    }

    @Test func aCockpitOnNoScreenFallsBackToTheMainScreen() throws {
        let offscreen = NSRect(x: 5000, y: 5000, width: 1200, height: 800)
        #expect(place(offscreen) == place(nil))
    }

    @Test func thereIsNoPlacementWithoutAnyScreen() {
        #expect(Geometry.unplacedFrame(stack: Geometry.defaultStack, isChosen: false,
                                       workspace: nil, screens: [], main: nil) == nil)
    }
}

@MainActor @Suite struct WorkspaceAnchorTests {
    @Test func reportsInOnePassBecomeOneCall() async throws {
        let anchor = WorkspaceAnchor()
        var calls = 0
        anchor.moved = { calls += 1 }
        anchor.changed()
        anchor.changed()
        anchor.changed()
        #expect(calls == 0)
        try await Task.sleep(for: .milliseconds(50))
        #expect(calls == 1)
    }

    @Test func aProbeOutsideAWindowReportsNoWorkspace() {
        let anchor = WorkspaceAnchor()
        let probe = WorkspaceScreenProbe.Probe()
        anchor.attach(probe)
        #expect(anchor.frame == nil)
    }
}

@MainActor @Suite struct FloatingPiPFixtureTests {
    @Test func theWindowSwitchReadsASizeAndAnOptionalOffset() throws {
        let plain = try #require(FloatingPiPFixture.windowFrame("1100x700"))
        #expect(plain.size == NSSize(width: 1100, height: 700))
        #expect(plain.offset == nil)
        let offset = try #require(FloatingPiPFixture.windowFrame("1100x700+120+160"))
        #expect(offset.offset == NSPoint(x: 120, y: 160))
    }

    @Test func theWindowSwitchKeepsTheCockpitMinimumAndRejectsOtherValues() {
        #expect(FloatingPiPFixture.windowFrame("600x400")?.size == NSSize(width: 800, height: 540))
        #expect(FloatingPiPFixture.windowFrame(nil) == nil)
        #expect(FloatingPiPFixture.windowFrame("wide") == nil)
        #expect(FloatingPiPFixture.windowFrame("1100x700+5") == nil)
    }
}
