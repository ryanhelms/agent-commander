import AppKit
import Testing
@testable import AgentCommander

/// The Search workspace button's native keyboard stop (#536), in a window that is never shown.
@MainActor @Suite struct WorkspaceSearchTargetTests {
    private final class Other: NSView {
        override var acceptsFirstResponder: Bool { true }
    }

    private struct Fixture {
        let window: NSWindow
        let target: WorkspaceSearchTarget.Target
        let other: NSView
        let keyboard: WorkspaceSearchKeyboard
    }

    private func fixture() -> Fixture {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 100),
                              styleMask: [.titled], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let content = NSView(frame: NSRect(x: 0, y: 0, width: 200, height: 100))
        let target = WorkspaceSearchTarget.Target(frame: NSRect(x: 0, y: 0, width: 100, height: 28))
        let other = Other(frame: NSRect(x: 100, y: 0, width: 100, height: 28))
        content.addSubview(target)
        content.addSubview(other)
        window.contentView = content
        let keyboard = WorkspaceSearchKeyboard()
        keyboard.target = target
        return Fixture(window: window, target: target, other: other, keyboard: keyboard)
    }

    private func key(_ code: UInt16, repeats: Bool = false) throws -> NSEvent {
        try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
                                      context: nil, characters: "", charactersIgnoringModifiers: "", isARepeat: repeats,
                                      keyCode: code))
    }

    @Test func theTargetTakesTheKeyboardFromAnotherViewWhenAsked() {
        let fixture = fixture()
        #expect(fixture.window.makeFirstResponder(fixture.other))
        #expect(!fixture.keyboard.holds)

        #expect(fixture.keyboard.take())
        #expect(fixture.keyboard.holds)
        #expect(fixture.window.firstResponder === fixture.target)
        #expect(fixture.target.isAccessibilityFocused())

        #expect(fixture.window.makeFirstResponder(fixture.other))
        #expect(!fixture.keyboard.holds)
    }

    @Test func aTargetOutsideAWindowTakesNothing() {
        let keyboard = WorkspaceSearchKeyboard()
        #expect(!keyboard.take())
        keyboard.target = WorkspaceSearchTarget.Target()
        #expect(!keyboard.take())
        #expect(!keyboard.holds)
    }

    @Test func itIsATabStopAndTakesNoClick() {
        let target = fixture().target
        #expect(target.acceptsFirstResponder)
        #expect(target.canBecomeKeyView)
        #expect(target.hitTest(NSPoint(x: 10, y: 10)) == nil)
    }

    @Test func spaceReturnAndEnterToggleOncePerPress() throws {
        let target = fixture().target
        var toggles = 0
        target.toggle = { toggles += 1 }

        for code: UInt16 in [49, 36, 76] {
            target.keyDown(with: try key(code))
            target.keyDown(with: try key(code, repeats: true))
        }
        #expect(toggles == 3)
    }

    @Test func escapeAsksToCloseAndTogglesNothing() throws {
        let target = fixture().target
        var toggles = 0
        var cancels = 0
        target.toggle = { toggles += 1 }
        target.cancel = {
            cancels += 1
            return true
        }

        target.keyDown(with: try key(53))
        #expect(cancels == 1)
        #expect(toggles == 0)
    }

    @Test func accessibilityReadsOneButtonNamedWorkspaceSearch() {
        let target = fixture().target
        var toggles = 0
        target.toggle = { toggles += 1 }

        #expect(target.isAccessibilityElement())
        #expect(target.accessibilityRole() == .button)
        #expect(target.accessibilityLabel() == "Search workspace")
        #expect(target.accessibilityIdentifier() == "workspace-search")
        #expect(target.accessibilityValue() as? String == "Collapsed")
        target.isOpen = true
        #expect(target.accessibilityValue() as? String == "Expanded")

        #expect(target.accessibilityPerformPress())
        #expect(toggles == 1)
    }

    @Test func accessibilityFocusMovesTheKeyboard() {
        let fixture = fixture()
        #expect(fixture.window.makeFirstResponder(fixture.other))
        fixture.target.setAccessibilityFocused(true)
        #expect(fixture.keyboard.holds)
    }
}
