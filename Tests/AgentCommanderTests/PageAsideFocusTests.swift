import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// Closing a page aside, by Escape or by its close button, hands the keyboard back to the button
// that opened it, and Space opens that same aside again. These are members of
// `NeedsYouReviewFocusTests`, whose `.serialized` trait runs them one at a time within that suite
// only. `make test-native-ci` runs the suite in its own pass without parallel suites, so the
// opener's return isn't starved past `PageAsideReturns.window`. Under `make test-native` other
// suites still share the main thread, which is why every wait has a deadline. Nothing here
// touches the running app or the person's saved widths: the keys are the test's.

@Observable @MainActor
final class PageAsideFocusHarness {
    var open: String?
    var adding = false
    var opened: [String] = []
    func show(_ id: String) { adding = false; open = id; opened.append(id) }
    func add() { open = nil; adding = true; opened.append("add") }
    /// What the header's close button and Escape both do.
    func close() { open = nil; adding = false }
}

/// The aside's header: one close button that Escape also presses, as `NetworkInspector`'s does.
private struct PageAsideFocusHeader: View {
    let harness: PageAsideFocusHarness
    var body: some View {
        Button("Close", action: harness.close).keyboardShortcut(.cancelAction)
    }
}

/// Two openers with their aside presented inside the page's host (the Board's shape).
struct PageAsideFocusHarnessPage: View {
    static let key = "test.pageAside.focus"
    let harness: PageAsideFocusHarness

    var body: some View {
        WorkspacePage(header: { EmptyView() }) {
            VStack(alignment: .leading) {
                ForEach(["a", "b"], id: \.self) { id in
                    Button("Open \(id)") { harness.show(id) }
                        .pageAsideOpener(widthKey: Self.key, id: "opener-\(id)", isOpen: harness.open == id,
                                         open: { harness.show(id) })
                }
            }
            .pageAside(widthKey: Self.key, isPresented: harness.open != nil) { PageAsideFocusHeader(harness: harness) }
        }
    }
}

/// Servers' shape: the openers inside a `WorkspacePage` host, and two asides (the server and
/// Add server) declared outside it, each with its own key.
struct PageAsideFocusServersPage: View {
    static let server = "test.pageAside.server", add = "test.pageAside.add"
    let harness: PageAsideFocusHarness

    var body: some View {
        WorkspacePage(header: {
            Button("Add server…", action: harness.add)
                .disabled(harness.adding)
                .pageAsideOpener(widthKey: Self.add, id: "opener-add", isOpen: harness.adding, open: harness.add)
        }) {
            VStack(alignment: .leading) {
                ForEach(["a", "b"], id: \.self) { id in
                    Button("Server \(id)") { harness.show(id) }
                        .pageAsideOpener(widthKey: Self.server, id: "opener-\(id)", isOpen: harness.open == id,
                                         open: { harness.show(id) })
                }
            }
        }
        .pageAside(widthKey: Self.server, isPresented: harness.open != nil) { PageAsideFocusHeader(harness: harness) }
        .pageAside(widthKey: Self.add, isPresented: harness.adding) { PageAsideFocusHeader(harness: harness) }
    }
}

extension NeedsYouReviewFocusTests {
    static func pressEscape(in window: NSWindow) throws {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            let event = try #require(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                      windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                                      charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
            window.sendEvent(event)
        }
    }

    /// Closes the open aside by Escape or by its close action, then checks the keyboard came back
    /// to a control and that Space opens `expected` again.
    static func closeAndReopen(_ harness: PageAsideFocusHarness, in window: NSWindow, byEscape: Bool, expected: String) async throws {
        if byEscape { try pressEscape(in: window) } else { harness.close() }
        let closed = try await wait(in: window, upTo: .seconds(10)) { harness.open == nil && !harness.adding }
        #expect(closed)
        let returned = try await wait(in: window) { window.firstResponder !== window }
        #expect(returned, "the keyboard is on a control again, not on the window")
        // Past the opener's requests, so another button that held the keyboard before (Add
        // server, after its form was replaced) has given it up.
        try await settle(window, for: .milliseconds(1_000))
        harness.opened = []
        try pressSpace(in: window)
        _ = try await wait(in: window, upTo: .seconds(10)) { !harness.opened.isEmpty }
        #expect(Set(harness.opened) == [expected], "opened \(harness.opened)")
    }

    @Test(arguments: [true, false])
    func closingAnAsideGivesTheKeyboardBackToItsOpener(byEscape: Bool) async throws {
        let harness = PageAsideFocusHarness()
        let window = try await Self.host(PageAsideFocusHarnessPage(harness: harness), width: 1_000)
        defer { window.close() }
        // A click on the second opener: the keyboard stays where it was.
        harness.show("b")
        try await Self.settle(window)
        #expect(window.firstResponder === window)
        try await Self.closeAndReopen(harness, in: window, byEscape: byEscape, expected: "b")
        #expect(harness.open == "b")
    }

    @Test(arguments: [true, false])
    func anAsideOutsideThePagesHostGivesTheKeyboardBackToItsOpener(byEscape: Bool) async throws {
        let harness = PageAsideFocusHarness()
        let window = try await Self.host(PageAsideFocusServersPage(harness: harness), width: 1_000)
        defer { window.close() }

        // Server b, then Add server in its place: Server's aside closes while Add's opens, so
        // the keyboard stays put and is not handed to server b behind the form.
        harness.show("b")
        try await Self.settle(window)
        harness.add()
        try await Self.settle(window, for: .milliseconds(1_200))
        #expect(window.firstResponder === window, "a replaced aside does not return the keyboard")

        try await Self.closeAndReopen(harness, in: window, byEscape: byEscape, expected: "add")
        #expect(harness.adding)

        // And from a server: the row's own button takes it back.
        harness.show("a")
        try await Self.settle(window)
        try await Self.closeAndReopen(harness, in: window, byEscape: byEscape, expected: "a")
        #expect(harness.open == "a")
    }
}

/// The return rule, without a window.
@MainActor @Suite struct PageAsideReturnsTests {
    @Test func aReturnIsForItsOpenerOnceAndNotWhileAnotherAsideIsShown() {
        let returns = PageAsideReturns()
        returns.openers["k"] = "x"
        returns.openers["add"] = "y"
        returns.changed(from: [], to: ["k"])
        returns.changed(from: ["k"], to: [])
        let token = returns.pending!.token
        #expect(returns.wants("x", token: token))
        #expect(!returns.wants("y", token: token))
        // Another stack shows its aside in the same change: nothing returns.
        returns.changed(from: [], to: ["add"])
        #expect(!returns.wants("x", token: token))
        returns.left(["add"])
        #expect(returns.wants("x", token: token))
        returns.done(token)
        #expect(!returns.wants("x", token: token))
        // An aside with no opener records nothing.
        returns.closed("other")
        #expect(returns.pending == nil)
    }
}
