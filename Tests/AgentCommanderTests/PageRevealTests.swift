import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

// A confirmation that opens below the fold on the page is scrolled into view by its page. A sheet
// or a confirmation in a page aside is not: the aside scrolls on its own and the page keeps its
// place. The first three tests host a page in a window that is never shown, with the bands'
// sideways scroll on as it is in the live window, open something and read the page's and the
// aside's scroll views. The last checks the offsets themselves.

@MainActor @Suite struct PageRevealTests {
    /// Shorter than the default window, so the sample pages reach under the fold as the fixture's do at 1280 x 800.
    static let window = CGSize(width: 1280, height: 460)

    static func scrollViews(in view: NSView) -> [NSScrollView] {
        var found: [NSScrollView] = []
        if let scroll = view as? NSScrollView { found.append(scroll) }
        for sub in view.subviews { found += scrollViews(in: sub) }
        return found
    }

    /// Hosts the page, runs `open`, and returns how far the page's column was scrolled: the widest
    /// scroll view whose content is taller than it.
    ///   inDetail   read the open detail's own scroll view instead of the page's column
    static func scrolled(_ view: some View, height: CGFloat = window.height, inDetail: Bool = false,
                         after open: () -> Void) async throws -> CGFloat {
        _ = NSApplication.shared
        let root = view.frame(width: window.width, height: height)
            .environment(\.theme, .console)
            .environment(\.reduceTransparencyOverride, true)
            .environment(\.networkPageScrollsSideways, true)
        let host = NSHostingView(rootView: root)
        let panel = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: window.width, height: height),
                             styleMask: [.borderless], backing: .buffered, defer: false)
        panel.contentView = host
        defer { panel.contentView = nil }
        for _ in 0..<3 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(120))
        }
        #expect(scrollViews(in: host).allSatisfy { $0.contentView.bounds.origin.y == 0 }, "the page starts at its top")
        open()
        for _ in 0..<8 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(120))
        }
        let page = scrollViews(in: host)
            .filter { ($0.documentView?.frame.height ?? 0) > $0.contentView.bounds.height }
            .max { $0.frame.width < $1.frame.width }
        if inDetail {
            // The detail beside the list scrolls itself, and the page hidden under it stays at its
            // top: the detail is the overflowing scroll view narrower than the page.
            let widest = scrollViews(in: host).map(\.frame.width).max() ?? 0
            let detail = scrollViews(in: host)
                .filter { $0.frame.width < widest && ($0.documentView?.frame.height ?? 0) > $0.contentView.bounds.height }
                .max { $0.frame.width < $1.frame.width }
            return try #require(detail).contentView.bounds.origin.y
        }
        let found = try #require(page)
        return found.contentView.bounds.origin.y
    }

    @Test func theMergeConfirmationIsScrolledIntoView() async throws {
        let relay = TeamsSample.relayKey
        let state = TeamsRenderTests.state(.teamsWorkspace, [.showBand(.integration, workspace: relay)])
        let offset = try await Self.scrolled(TeamsRenderTests.shell(.teamsWorkspace, state: state)) {
            state.teams.pages(go: { _ in }).send(.askMerge(workspace: relay))
        }
        #expect(offset > 0)
    }

    /// A hosted page's scroll views: the page's own column (the widest whose content is taller
    /// than it) and the aside's (at the window's trailing edge, at an aside's width, most of the
    /// window's height). Frames are in the host's coordinates.
    struct Scrolls {
        let page: NSScrollView?
        let aside: NSScrollView?
    }

    static func frame(_ scroll: NSScrollView, in host: NSView) -> CGRect { scroll.convert(scroll.bounds, to: host) }

    static func scrolls(in host: NSView) -> Scrolls {
        let all = scrollViews(in: host)
        let page = all.filter { ($0.documentView?.frame.height ?? 0) > $0.contentView.bounds.height }
            .max { $0.frame.width < $1.frame.width }
        let aside = all.filter { scroll in
            let rect = frame(scroll, in: host)
            return scroll !== page
                && rect.width >= PageAsideWidth.minimum - 1
                && rect.width <= host.bounds.width - PageAsideWidth.pageReveal + 1
                && abs(rect.maxX - host.bounds.maxX) < 2
                && rect.height > host.bounds.height / 2
        }.max { $0.frame.height < $1.frame.height }
        return Scrolls(page: page, aside: aside)
    }

    /// Hosts the page, lays it out, and hands the host to `body`.
    static func hosting(_ view: some View, height: CGFloat = window.height,
                        _ body: (NSView) async throws -> Void) async throws {
        _ = NSApplication.shared
        let root = view.frame(width: window.width, height: height)
            .environment(\.theme, .console)
            .environment(\.reduceTransparencyOverride, true)
            .environment(\.networkPageScrollsSideways, true)
        let host = NSHostingView(rootView: root)
        let panel = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: window.width, height: height),
                             styleMask: [.borderless], backing: .buffered, defer: false)
        panel.contentView = host
        defer { panel.contentView = nil }
        try await settle(host)
        try await body(host)
    }

    /// Lets the hosted page lay out and finish its animations.
    static func settle(_ host: NSView) async throws {
        for _ in 0..<8 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(120))
        }
    }

    @Test func theRevokeConfirmationStaysInTheSharedAsidesOwnScroll() async throws {
        let state = ShellPreviewState(selection: NetworkPlace.shared)
        let shared = state.network.pages(go: { _ in }).content.sharedRows.first { !$0.grants.isEmpty }
        let row = try #require(shared)
        let grant = try #require(row.grants.last)
        try await Self.hosting(NetworkRenderTests.shell(.networkShared, state: state), height: 340) { host in
            state.network.selection.shared = row.id
            try await Self.settle(host)
            let opened = Self.scrolls(in: host)
            let aside = try #require(opened.aside, "the resource opens in its own scroll view at the trailing edge")
            let page = try #require(opened.page)
            #expect(page.contentView.bounds.origin.y == 0, "opening the aside leaves the page where it was")
            #expect(Self.frame(aside, in: host).width < Self.frame(page, in: host).width, "the page keeps its width under the aside")

            state.network.selection.revoking = "\(row.server)/\(grant.id)"
            try await Self.settle(host)
            let confirming = Self.scrolls(in: host)
            let same = try #require(confirming.aside)
            #expect(same === aside, "the confirm is drawn in the same aside")
            // The open resource scrolls to the confirm below its fold: the aside's own scroll view,
            // or the detail's inside it when the detail fills the aside and keeps its footer.
            let asideFrame = Self.frame(same, in: host).insetBy(dx: -1, dy: -1)
            let inAside = Self.scrollViews(in: host).filter { asideFrame.contains(Self.frame($0, in: host)) }
            #expect(inAside.contains { $0.contentView.bounds.origin.y > 0 }, "the aside scrolls to the confirm")
            #expect(confirming.page === page)
            #expect(page.contentView.bounds.origin.y == 0, "the page under the aside doesn't scroll to the confirm")
        }
    }

    @Test func theGrantSheetOpensInTheApprovalsAsideWithoutMovingThePage() async throws {
        let state = ShellPreviewState(selection: NetworkPlace.approvals)
        let pages = state.network.pages(go: { _ in })
        let incoming = pages.content.accessRows.first { $0.isIncoming }
        let row = try #require(incoming)
        try await Self.hosting(NetworkRenderTests.shell(.networkApprovals, state: state)) { host in
            // The fixture opens its first approval in the aside; the grant sheet takes its place.
            let before = Self.scrolls(in: host)
            let approval = before.aside?.documentView?.frame.height
            let page = try #require(before.page)
            let pageFrame = Self.frame(page, in: host)
            pages.actions.reviewAccess(row.request, row.server)
            try await Self.settle(host)
            let opened = Self.scrolls(in: host)
            let aside = try #require(opened.aside, "the grant sheet opens in its own scroll view at the trailing edge")
            #expect(opened.page === page, "the page's own scroll view is kept")
            #expect(page.contentView.bounds.origin.y == 0, "the page isn't scrolled to the sheet")
            #expect(Self.frame(page, in: host) == pageFrame, "the page keeps its frame under the aside")
            #expect(Self.frame(aside, in: host).minX > pageFrame.minX, "the aside lies over the page's trailing part")
            let sheet = aside.documentView?.frame.height ?? 0
            #expect(sheet > 0, "the sheet is drawn in the aside")
            if let approval { #expect(sheet != approval, "the grant sheet replaces the approval in the aside") }
        }
    }

    @Test func thePageMovesTheLeastThatShowsTheView() {
        let page = PageReveal.Viewport(offset: 0, height: 400, content: 600)
        // Under the fold: its bottom edge, with the margin, comes to the bottom of the page.
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 430, width: 500, height: 150), in: page, anchor: nil, margin: 16) == 196)
        // Already showing: nothing moves.
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 100, width: 500, height: 150), in: page, anchor: nil, margin: 16) == nil)
        // Above the page: its top edge comes down to the top.
        let lower = PageReveal.Viewport(offset: 200, height: 400, content: 600)
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 60, width: 500, height: 100), in: lower, anchor: nil, margin: 16) == 44)
        // Taller than the page, or anchored to the top: its top edge leads.
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 300, width: 500, height: 700), in: page, anchor: nil, margin: 16) == 284)
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 150, width: 500, height: 100), in: page, anchor: .top, margin: 16) == 134)
        // A column measured before it grew still reaches the view; an unmeasured page waits.
        let stale = PageReveal.Viewport(offset: 0, height: 400, content: 400)
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 430, width: 500, height: 150), in: stale, anchor: nil, margin: 16) == 196)
        #expect(PageReveal.offset(showing: CGRect(x: 0, y: 430, width: 500, height: 150), in: PageReveal.Viewport(), anchor: nil, margin: 16) == nil)
    }
}
