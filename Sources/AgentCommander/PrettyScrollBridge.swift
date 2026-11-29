import AppKit
import SwiftUI

// PRETTY SCROLL FOLLOW
// The Pretty conversation follows its end only while the reader is there. SwiftUI's own scroll
// state proved unreliable on the live path: growth of a streamed reply could put a reader who had
// scrolled up back at the end. So the follow is owned by AppKit, on Pretty's own scroll view only.
//
//   Value    PrettyScrollFollow   the decision: follow the end, or keep the reader's top
//   Bridge   PrettyScrollBridge   attaches to the enclosing NSScrollView and applies it
//
// A reader's move is a change of the clip view's bounds while the document's height is unchanged
// and the bridge is not moving the view itself: a wheel, a drag, a swipe or accessibility Scroll
// Up. A change of the document's height is never a reader's move. Following, the view goes to the
// exact end; detached, it is put back at the reader's own top, whatever SwiftUI did meanwhile.

/// What the scroll view does next. Distances are from the document's top, in points.
struct PrettyScrollFollow: Equatable {
    /// Within this distance of the end, a reader's move counts as returning to it.
    static let reach: CGFloat = 2

    var follows = true
    /// The reader's own top while detached.
    var top: CGFloat = 0
    /// The document height when the last decision was made.
    var height: CGFloat = 0

    static func end(height: CGFloat, column: CGFloat) -> CGFloat { max(0, height - column) }

    /// The reader moved the view to `top`. Back at the end, the view follows again.
    mutating func readerMoved(to top: CGFloat, height: CGFloat, column: CGFloat) {
        self.top = top
        self.height = height
        follows = Self.end(height: height, column: column) - top <= Self.reach
    }

    /// The document or the column changed size. Returns the top the view must have now.
    mutating func resized(height: CGFloat, column: CGFloat) -> CGFloat {
        self.height = height
        let end = Self.end(height: height, column: column)
        if follows { top = end; return end }
        // Detached: the reader's top, unless the document no longer reaches it.
        top = min(top, end)
        return top
    }
}

/// Attaches the follow to the enclosing NSScrollView. Place it inside the scroll view's content.
struct PrettyScrollBridge: NSViewRepresentable {
    func makeNSView(context: Context) -> BridgeView { BridgeView() }
    func updateNSView(_ view: BridgeView, context: Context) { view.attach() }

    final class BridgeView: NSView {
        private(set) var follow = PrettyScrollFollow()
        private weak var scrollView: NSScrollView?
        /// The bridge is setting the bounds itself.
        private var adjusting = false
        private var observers: [NSObjectProtocol] = []

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            attach()
        }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        func attach() {
            guard let found = enclosingScrollView, found !== scrollView, let document = found.documentView else { return }
            detach()
            scrollView = found
            let clip = found.contentView
            clip.postsBoundsChangedNotifications = true
            document.postsFrameChangedNotifications = true
            let center = NotificationCenter.default
            observers = [
                center.addObserver(forName: NSView.boundsDidChangeNotification, object: clip, queue: nil) { [weak self] _ in
                    MainActor.assumeIsolated { self?.boundsChanged() }
                },
                center.addObserver(forName: NSView.frameDidChangeNotification, object: document, queue: nil) { [weak self] _ in
                    MainActor.assumeIsolated { self?.sizeChanged() }
                },
                center.addObserver(forName: NSView.frameDidChangeNotification, object: clip, queue: nil) { [weak self] _ in
                    MainActor.assumeIsolated { self?.sizeChanged() }
                },
            ]
            clip.postsFrameChangedNotifications = true
            // Opens at the latest content.
            follow = PrettyScrollFollow()
            sizeChanged()
        }

        private func detach() {
            observers.forEach(NotificationCenter.default.removeObserver)
            observers = []
        }

        deinit {
            MainActor.assumeIsolated { detach() }
        }

        private var metrics: (top: CGFloat, height: CGFloat, column: CGFloat)? {
            guard let scrollView, let document = scrollView.documentView else { return nil }
            let clip = scrollView.contentView
            let height = document.frame.height
            let column = clip.bounds.height
            let y = clip.bounds.origin.y
            // Distance from the document's top, whichever way the document is flipped.
            let top = document.isFlipped ? y : height - column - y
            return (top, height, column)
        }

        private func boundsChanged() {
            guard !adjusting, let now = metrics else { return }
            if abs(now.height - follow.height) < 0.5 {
                // The document held its height: the reader moved.
                follow.readerMoved(to: now.top, height: now.height, column: now.column)
            } else {
                // A layout pass moved the view before the document's frame was reported.
                sizeChanged()
            }
        }

        private func sizeChanged() {
            guard let now = metrics else { return }
            let top = follow.resized(height: now.height, column: now.column)
            guard abs(top - now.top) >= 0.5 else { return }
            set(top: top, height: now.height, column: now.column)
        }

        private func set(top: CGFloat, height: CGFloat, column: CGFloat) {
            guard let scrollView, let document = scrollView.documentView else { return }
            let clip = scrollView.contentView
            let y = document.isFlipped ? top : height - column - top
            adjusting = true
            clip.scroll(to: NSPoint(x: clip.bounds.origin.x, y: y))
            scrollView.reflectScrolledClipView(clip)
            adjusting = false
        }
    }
}
