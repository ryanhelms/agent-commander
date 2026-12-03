import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Closing a Needs you review hands keyboard focus back to the row's own button (issue #215).
// The page is hosted in a window of its own, off screen, that can take the keyboard. Nothing here
// touches the running app, the pasteboard or user defaults.
//
// Every wait for something to happen is a wait for that outcome, with a deadline, never a fixed
// sleep: on a loaded machine the main thread is shared with every other suite and can be held for
// seconds. A fixed sleep is used only to show that something did not happen.

/// A window that can hold the keyboard without a title bar.
final class NeedsYouKeyboardWindow: NSWindow {
    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }
}

/// Stands in for the feature layer: the review state, and how often a row asked to open.
@Observable @MainActor
final class NeedsYouReviewHarness {
    var review = NeedsYouReviewState()
    var decided: [String] = []
    var replied: [String] = []
    /// For the list hosted alone: the rows can't take focus yet, as while a full view is leaving.
    var rowsBlocked = false
    var opened: [String] = []
    /// For the page hosted under a window's holder: each leaf that holder was given, in order.
    var leaves: [WindowFocusTarget] = []
}

struct NeedsYouReviewHarnessPage: View {
    let harness: NeedsYouReviewHarness
    let inbox: NeedsYouInbox
    /// The hosting window's focus. Nil draws the page alone, with a holder of its own.
    var focus: WindowFocus? = nil

    var body: some View {
        NeedsYouPage(inbox: inbox,
                     decide: { id, _ in harness.decided.append(id) },
                     open: { _ in },
                     reply: { harness.replied.append($0) },
                     review: NeedsYouReviewContext(
                         state: harness.review, detail: nil, now: NeedsYouReviewTests.now, draft: .constant(""),
                         open: { harness.review.open($0) },
                         close: { harness.review.close(rows: $0) },
                         setMode: { harness.review.setMode($0) },
                         copy: { _ in },
                         answer: { _, _ in },
                         openSource: { _ in },
                         remember: { harness.review = $0 }),
                     focus: focus)
    }
}

/// The page as the live shell draws it: under the window's one focus holder, which it is handed.
struct NeedsYouReviewHarnessWindow: View {
    let harness: NeedsYouReviewHarness
    let inbox: NeedsYouInbox
    @FocusState private var leaf: WindowFocusTarget?

    var body: some View {
        NeedsYouReviewHarnessPage(harness: harness, inbox: inbox, focus: WindowFocus($leaf))
            .onChange(of: leaf) { _, leaf in
                if let leaf { harness.leaves.append(leaf) }
            }
    }
}

/// The list alone, as the page draws it with a review context, with its rows turned off on demand.
struct NeedsYouReviewHarnessList: View {
    let harness: NeedsYouReviewHarness
    let inbox: NeedsYouInbox

    var body: some View {
        // Drawn alone, so the list is given a holder of its own, as a preview is.
        WindowFocusHolder { focus in
            NeedsYouList(items: inbox.ordered, decide: { _, _ in }, open: { harness.opened.append($0) }, focus: focus,
                         opensReview: true, returnTo: harness.review.returnTo)
        }
        .disabled(harness.rowsBlocked)
    }
}

private struct NeedsYouRevealProbe: View {
    let harness: NeedsYouReviewHarness
    let mounted: () -> Void
    let revealChanged: (Bool) -> Void

    var body: some View {
        Button("Resource") {}
            .onAppear(perform: mounted)
            .modifier(NeedsYouRowReveal(id: harness.review.returnTo?.id))
            .onPreferenceChange(PageRevealKey.self) { targets in
                revealChanged(targets.contains { $0.id == "N-1" })
            }
    }
}

@MainActor @Suite(.serialized) struct NeedsYouReviewFocusTests {
    static let inbox = NeedsYouInbox(items: [
        NeedsYouReviewTests.item("Q-018"),
        NeedsYouReviewTests.item("N-1", kind: .networkApproval, expiresIn: 600),
        NeedsYouReviewTests.item("Q-021")
    ])

    /// The page in a window of the given width, with the keyboard.
    static func host(_ harness: NeedsYouReviewHarness, width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        try await host(NeedsYouReviewHarnessPage(harness: harness, inbox: inbox), width: width)
    }

    static func host(_ content: some View, width: CGFloat) async throws -> NeedsYouKeyboardWindow {
        _ = NSApplication.shared
        let root = content
            .frame(width: width, height: 620)
            .environment(\.theme, .console)
        let window = NeedsYouKeyboardWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: 620),
                                    styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: root)
        window.makeKeyAndOrderFront(nil)
        try await settle(window)
        return window
    }

    static func settle(_ window: NSWindow, for duration: Duration = .milliseconds(450)) async throws {
        window.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: duration)
        window.contentView?.layoutSubtreeIfNeeded()
    }

    /// Waits until the condition holds, laying the window out between looks. Returns whether it
    /// held before the deadline. The deadline only bounds a failure; a pass returns at once.
    static func wait(in window: NSWindow, upTo deadline: Duration = .seconds(30),
                     until condition: @MainActor () -> Bool) async throws -> Bool {
        let clock = ContinuousClock()
        let end = clock.now.advanced(by: deadline)
        while true {
            window.contentView?.layoutSubtreeIfNeeded()
            if condition() { return true }
            if clock.now >= end { return false }
            try await Task.sleep(for: .milliseconds(20))
        }
    }

    /// Presses Space on whatever holds the keyboard. A row that holds it opens its own request,
    /// which names the row: the hosting view is the first responder for every SwiftUI control.
    static func pressSpace(in window: NSWindow) throws {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            let event = try #require(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                      windowNumber: window.windowNumber, context: nil, characters: " ",
                                                      charactersIgnoringModifiers: " ", isARepeat: false, keyCode: 49))
            window.sendEvent(event)
        }
    }

    @Test func revealingARowKeepsItsMountedControl() async throws {
        let harness = NeedsYouReviewHarness()
        var mounts = 0
        var revealed = false
        let probe = NeedsYouRevealProbe(harness: harness, mounted: { mounts += 1 }, revealChanged: { revealed = $0 })
        let window = try await Self.host(probe, width: 1_280)
        defer { window.close() }
        try #require(mounts == 1)

        harness.review.open("N-1")
        harness.review.close(rows: ["N-1"])
        try #require(try await Self.wait(in: window, upTo: .seconds(10)) { revealed })
        #expect(mounts == 1)
    }

    @Test(arguments: [700.0, 1_200.0])
    func closingTheReviewGivesTheKeyboardBackToItsRow(_ width: Double) async throws {
        let harness = NeedsYouReviewHarness()
        let window = try await Self.host(harness, width: CGFloat(width))
        defer { window.close() }
        // Nothing asked for the keyboard yet.
        #expect(window.firstResponder === window)

        harness.review.open("N-1")
        try await Self.settle(window)
        // Opening a request leaves the keyboard where it was; only closing sends it to the row.
        #expect(window.firstResponder === window)
        let shown = NeedsYouReviewLayout.shown(harness.review.mode, width: CGFloat(width))
        #expect(shown == (width < 772 ? .full : .aside))

        harness.review.close(rows: Self.inbox.ordered.map(\.id))
        #expect(harness.review.returnTo?.id == "N-1")
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        // The control is that row's own button: it is the last row, and Space opens it.
        #expect(Self.inbox.ordered.last?.id == "N-1" && !harness.review.isOpen)
        try Self.pressSpace(in: window)
        _ = try await Self.wait(in: window, upTo: .seconds(10)) { harness.review.isOpen }
        #expect(harness.review.selectedID == "N-1")
        // Nothing was decided or sent from the row.
        #expect(harness.decided.isEmpty && harness.replied.isEmpty)
    }

    /// Under a window's holder the row's return is a leaf of that holder, under Needs you's own
    /// plugin ID and row key: the page keeps no keyboard focus state of its own (issue #382).
    @Test func theRowsReturnIsALeafOfTheWindowsOneHolder() async throws {
        let harness = NeedsYouReviewHarness()
        let window = try await Self.host(NeedsYouReviewHarnessWindow(harness: harness, inbox: Self.inbox), width: 700)
        defer { window.close() }

        harness.review.open("N-1")
        try await Self.settle(window)
        #expect(harness.leaves.isEmpty, "opening a request moves no keyboard focus")

        harness.review.close(rows: Self.inbox.ordered.map(\.id))
        let returned = try await Self.wait(in: window) { !harness.leaves.isEmpty }
        #expect(returned, "the window's holder was given the row")
        #expect(harness.leaves.last == WindowFocusTarget(plugin: NeedsYouSystemPlugin.pluginID, key: "row:N-1"))
        // The row holds the keyboard: Space opens its request again.
        try Self.pressSpace(in: window)
        _ = try await Self.wait(in: window, upTo: .seconds(10)) { harness.review.isOpen }
        #expect(harness.review.selectedID == "N-1")
    }

    /// The element with this label in the window's accessibility tree, as assistive apps are given it.
    static func labelled(_ label: String, in window: NSWindow) -> NSObject? {
        guard let host = window.contentView else { return nil }
        // SwiftUI builds its accessibility tree when an assistive client first asks.
        (NSApp as NSObject).perform(NSSelectorFromString("accessibilitySetValue:forAttribute:"), with: true as NSNumber,
                                    with: "AXEnhancedUserInterface" as NSString)
        var nodes: [MultiplayerAXNode] = []
        MultiplayerAX.tree(host, into: &nodes)
        return nodes.first { $0.label == label }?.object
    }

    /// The preview's 800 pt window with its 224 pt sidebar open leaves the page 576 pt, less than
    /// the full list's least width (issue #241). The full view still ends inside the page: its bar's
    /// last control is within the window, not past its trailing edge.
    @Test func theFullViewFitsAPageNarrowerThanTheList() async throws {
        let inbox = ShellPreviewState(scenario: .needsYouReview).inbox(answered: [])
        let id = try #require(inbox.ordered.first?.id)
        let harness = NeedsYouReviewHarness()
        let window = try await Self.host(NeedsYouReviewHarnessPage(harness: harness, inbox: inbox), width: 576)
        defer { window.close() }
        harness.review.open(id)
        try await Self.settle(window)
        #expect(NeedsYouReviewLayout.shown(harness.review.mode, width: 576) == .full)
        let found = try await Self.wait(in: window, upTo: .seconds(10)) {
            Self.labelled("Copy link to this request", in: window) != nil
        }
        #expect(found)
        for label in ["Back to Needs you", "Copy link to this request"] {
            let element = try #require(Self.labelled(label, in: window))
            let frame = try #require((element.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue)
            #expect(!frame.isEmpty && frame.minX >= window.frame.minX - 0.5 && frame.maxX <= window.frame.maxX + 0.5,
                    "\(label) at \(frame) lies inside the 576 pt page \(window.frame)")
        }
    }

    @Test func aRowThatLeftGivesTheKeyboardToTheFirstRow() async throws {
        let harness = NeedsYouReviewHarness()
        let window = try await Self.host(harness, width: 700)
        defer { window.close() }
        harness.review.open("gone")
        harness.review.isSettled = true
        try await Self.settle(window)
        harness.review.close(rows: Self.inbox.ordered.map(\.id))
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        #expect(returned)
        try Self.pressSpace(in: window)
        _ = try await Self.wait(in: window, upTo: .seconds(10)) { harness.review.isOpen }
        #expect(harness.review.selectedID == Self.inbox.ordered.first?.id)
    }

    /// The row can't take the keyboard for longer than the first two requests last: SwiftUI turns
    /// each one down. The list keeps asking, and the row gets the keyboard once it can take it.
    @Test func aRowThatCannotTakeTheKeyboardYetGetsItWhenItCan() async throws {
        let harness = NeedsYouReviewHarness()
        harness.rowsBlocked = true
        let window = try await Self.host(NeedsYouReviewHarnessList(harness: harness, inbox: Self.inbox), width: 700)
        defer { window.close() }

        harness.review.open("N-1")
        harness.review.close(rows: Self.inbox.ordered.map(\.id))
        // Past the first request (90 ms) and the second (240 ms after it was turned down).
        try await Self.settle(window, for: .milliseconds(600))
        #expect(window.firstResponder === window, "a row that is turned off does not take the keyboard")

        harness.rowsBlocked = false
        let returned = try await Self.wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the row takes the keyboard once it can")
        try Self.pressSpace(in: window)
        _ = try await Self.wait(in: window, upTo: .seconds(10)) { !harness.opened.isEmpty }
        #expect(harness.opened.first == "N-1")
    }
}

/// The rule the list follows while focus is on its way back to a row, without a window.
@Suite struct NeedsYouRowReturnTests {
    static let rows = ["Q-018", "Q-021", "N-1"]
    static let asked = NeedsYouRowReturn(row: "N-1", token: 1).asked(at: 100)

    @Test func aRowThatHoldsFocusEndsTheReturn() {
        #expect(Self.asked.next(focused: "N-1", listed: Self.rows, lastPress: nil) == nil)
    }

    @Test func aRequestTheRowDidNotTakeIsMadeAgain() {
        let next = Self.asked.next(focused: nil, listed: Self.rows, lastPress: nil)
        #expect(next == NeedsYouRowReturn(row: "N-1", token: 1, attempt: 1))
        // A press from before the request, such as the Escape that closed the review, is not the person moving on.
        #expect(Self.asked.next(focused: nil, listed: Self.rows, lastPress: 99.9)?.attempt == 1)
    }

    @Test func thePersonMovingTheKeyboardEndsTheReturn() {
        // To another row.
        #expect(Self.asked.next(focused: "Q-018", listed: Self.rows, lastPress: nil) == nil)
        // Out of the list, by a key or a click after the request.
        #expect(Self.asked.next(focused: nil, listed: Self.rows, lastPress: 100.5) == nil)
    }

    @Test func aRowThatLeftTheListIsNotAskedAgain() {
        #expect(Self.asked.next(focused: nil, listed: ["Q-018", "Q-021"], lastPress: nil) == nil)
    }

    @Test func nothingFollowsARequestThatWasNotMade() {
        #expect(NeedsYouRowReturn(row: "N-1", token: 1).next(focused: nil, listed: Self.rows, lastPress: nil) == nil)
    }

    @Test @MainActor func theListAsksFourTimesAtMost() {
        // One request per delay, the first 90 ms after the review closes.
        #expect(NeedsYouList.returnDelays == [.milliseconds(90), .milliseconds(240), .milliseconds(480), .milliseconds(960)])
    }
}
