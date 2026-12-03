import AppKit
import SwiftUI
import Testing
@testable import AgentCommander

extension NeedsYouReviewFocusTests {
    @Test(arguments: [720.0, 1_280.0])
    func closingApprovalReturnsToTheExactRelayRow(_ width: Double) async throws {
        let preview = NetworkPreviewState()
        let row = try #require(preview.content.approvalRows.first { $0.server == NetworkSample.lab })
        let preceding = try #require(preview.content.approvalRows.first { $0.server == NetworkSample.studio })
        preview.pages(go: { _ in }).actions.openApproval(preceding.approval.id, preceding.server)
        var focused: WindowFocusTarget?
        let fixture = ApprovalFocusProbe(preview: preview, update: { focused = $0 })
        let window = try await Self.host(fixture, width: CGFloat(width))
        defer { window.close() }

        preview.pages(go: { _ in }).actions.openApproval(row.approval.id, row.server)
        try await Self.settle(window)
        try #require(preview.content.route == .share(row.server, .approval(row.approval.id)))
        try Self.pressEscape(in: window)
        try #require(try await Self.wait(in: window, upTo: .seconds(10)) { preview.content.route == .home })
        try #require(preview.selection.approvalReview.returnTo?.id == row.id)
        let returned = try await Self.wait(in: window, upTo: .seconds(10)) {
            focused?.key == "approval-row:\(row.id)" && window.firstResponder !== window
        }
        try #require(returned, "Focus leaf: \(focused?.key ?? "nil")")
        try Self.pressSpace(in: window)
        #expect(try await Self.wait(in: window, upTo: .seconds(10)) {
            preview.content.route == .share(row.server, .approval(row.approval.id))
        })
    }
}

private struct ApprovalFocusProbe: View {
    let preview: NetworkPreviewState
    let update: (WindowFocusTarget?) -> Void
    @FocusState private var focused: WindowFocusTarget?

    var body: some View {
        var pages = preview.pages(go: { _ in })
        pages.focus = WindowFocus($focused)
        return NetworkApprovalsPage(pages: pages)
            .onChange(of: focused) { _, focus in update(focus) }
    }
}
