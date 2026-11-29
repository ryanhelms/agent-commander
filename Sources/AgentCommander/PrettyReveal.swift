import Foundation
import SwiftUI

// STREAMING REPLY
// A provider streams a reply in bursts. Pretty eases each burst onto the screen at a reading pace
// instead of dropping it in at once (DESIGN.md, Pretty transcript, "Streaming reply").
//
//   Value      PrettyReveal         how many rendered characters show at a moment: a steady
//                                   pace, never more than a bounded time behind the text
//   Value      PrettyRevealPlan     which Markdown blocks show for that count, the last one cut
//                                   to it; code and tables by whole lines and rows
//   Feature    PrettyRevealStore    one pace per console and row, shared by every surface, kept
//                                   outside any view so a recycled row keeps its place
//   Molecule   PrettyAssistantTurn  draws the plan, with a fading edge unless Reduce Motion is on
//
// The reveal counts rendered characters of the whole reply as parsed now, never source
// characters: Markdown is laid out as it will be when the reply is final, and no half-written
// marker is drawn by the reveal. The entry, its row identity, Copy and Source keep the full text.

/// How many rendered characters of a reply show at a moment. One anchor: the count shown at a
/// time, chasing a target. The pace is `base` characters a second, or faster when the backlog is
/// larger than `lag` can clear, so the reveal is never more than `lag` behind the text it has.
/// When the reply is no longer the one being written, the backlog clears within `settle`.
struct PrettyReveal: Equatable {
    /// The slowest pace, in rendered characters a second.
    static let base: Double = 100
    /// The longest the reveal trails the text while the reply is being written.
    static let lag: TimeInterval = 1.0
    /// The longest a finished reply takes to finish showing.
    static let settle: TimeInterval = 0.35
    /// The fading edge, in characters: about the newest line. Decorative: off with Reduce Motion.
    static let edge = 48
    /// What a reply that appears while the agent writes it shows at once; the rest is paced.
    static let opening = 24
    /// A console drawn longer ago than this is being watched: a reply appearing in it now is new.
    static let watching: TimeInterval = 0.5

    /// Shown at `time`.
    var shown: Double
    var time: Date
    /// The reply's rendered length when the anchor was set.
    var target: Int
    /// The reply is no longer being written: the backlog clears within `settle`.
    var settling: Bool

    /// A reply first seen as it is: everything shows at once. A finished transcript, a worker
    /// opened mid-reply and a row scrolled back into view never replay.
    static func seen(_ target: Int, at time: Date, settling: Bool) -> PrettyReveal {
        PrettyReveal(shown: Double(target), time: time, target: target, settling: settling)
    }

    var pace: Double {
        let backlog = Double(target) - shown
        return max(Self.base, backlog / (settling ? Self.settle : Self.lag))
    }

    /// The rendered characters shown at `now`.
    func shown(at now: Date) -> Int {
        // At the deadline the reply is whole, whatever the rounding on the way.
        if now >= completes { return target }
        let elapsed = max(0, now.timeIntervalSince(time))
        return min(target, Int((shown + pace * elapsed).rounded(.down)))
    }

    /// When everything the anchor knows of has shown.
    var completes: Date {
        let backlog = Double(target) - shown
        return backlog <= 0 ? time : time.addingTimeInterval(backlog / pace)
    }

    func isComplete(at now: Date) -> Bool { shown(at: now) >= target }

    /// The anchor after the reply's text or state changed at `now`: what shows stays where it
    /// is, and the pace is set again from the new backlog. A shorter reply shows to its end.
    func retargeted(_ target: Int, settling: Bool, at now: Date) -> PrettyReveal {
        let current = min(shown(at: now), target)
        return PrettyReveal(shown: Double(current), time: now, target: target, settling: settling)
    }
}

/// The blocks of a reply that show for a count of rendered characters. A text block shows its
/// first characters; a code block whole lines, a table whole rows, so neither is drawn half
/// laid out. A block the count has not reached is not drawn.
enum PrettyRevealPlan {
    /// The rendered length of a reply: every block's weight.
    static func length(_ blocks: [PrettyBlock]) -> Int {
        blocks.reduce(0) { $0 + weight($1) }
    }

    static func weight(_ block: PrettyBlock) -> Int {
        switch block.content {
        case .text(let string, _): return max(1, string.characters.count)
        case .code(let code, _): return lines(code).reduce(0) { $0 + $1.count + 1 }
        case .table(let rows, _): return rows.reduce(0) { $0 + rowWeight($1) }
        case .rule: return 1
        }
    }

    /// The blocks to draw for `shown` rendered characters, and how many characters of the last
    /// text block are new enough to fade. Every block shows whole once the count covers it.
    static func visible(_ blocks: [PrettyBlock], shown: Int) -> (blocks: [PrettyBlock], fading: Int) {
        var budget = shown
        var result: [PrettyBlock] = []
        var fading = 0
        for block in blocks {
            guard budget > 0 else { break }
            let full = weight(block)
            if budget >= full {
                result.append(block)
                budget -= full
                fading = 0
                if case .text = block.content { fading = min(PrettyReveal.edge, full) }
                continue
            }
            var cut = block
            switch block.content {
            case .text(let string, let level):
                let end = string.characters.index(string.startIndex, offsetBy: budget)
                cut.content = .text(AttributedString(string[string.startIndex..<end]), headingLevel: level)
                fading = min(PrettyReveal.edge, budget)
            case .code(let code, let language):
                var kept: [Substring] = []
                var used = 0
                // A contiguous prefix: the first line that does not fit ends it.
                for line in lines(code) {
                    guard used + line.count + 1 <= budget else { break }
                    kept.append(line)
                    used += line.count + 1
                }
                if kept.isEmpty { return (result, fading) }
                cut.content = .code(kept.joined(separator: "\n"), language: language)
                fading = 0
            case .table(let rows, let hasHeader):
                var kept: [[AttributedString]] = []
                var used = 0
                for row in rows {
                    guard used + rowWeight(row) <= budget else { break }
                    kept.append(row)
                    used += rowWeight(row)
                }
                if kept.isEmpty { return (result, fading) }
                cut.content = .table(rows: kept, hasHeader: hasHeader)
                fading = 0
            case .rule:
                break
            }
            result.append(cut)
            return (result, fading)
        }
        return (result, fading)
    }

    /// `string` with its last `count` characters fading toward the reveal's edge, in `ink`.
    static func fading(_ string: AttributedString, count: Int, ink: Color) -> AttributedString {
        let total = string.characters.count
        let count = min(count, total)
        guard count > 0 else { return string }
        var result = string
        var index = result.characters.index(result.startIndex, offsetBy: total - count)
        for step in 0..<count {
            let next = result.characters.index(after: index)
            // The oldest of the fading characters is nearly solid; the newest is faint.
            let opacity = 1 - 0.8 * Double(step + 1) / Double(count)
            result[index..<next].foregroundColor = ink.opacity(opacity)
            index = next
        }
        return result
    }

    /// The reply as words, for VoiceOver while it is still showing.
    static func plain(_ blocks: [PrettyBlock]) -> String {
        blocks.map { block -> String in
            switch block.content {
            case .text(let string, _): return (block.marker.map { $0 + " " } ?? "") + String(string.characters)
            case .code(let code, _): return code
            case .table(let rows, _):
                return rows.map { $0.map { String($0.characters) }.joined(separator: ", ") }.joined(separator: "\n")
            case .rule: return ""
            }
        }
        .filter { !$0.isEmpty }
        .joined(separator: "\n")
    }

    private static func lines(_ code: String) -> [Substring] {
        code.split(separator: "\n", omittingEmptySubsequences: false)
    }

    private static func rowWeight(_ row: [AttributedString]) -> Int {
        row.reduce(1) { $0 + $1.characters.count }
    }
}

/// Which reply a reveal belongs to: the console and the row's own ID. A streamed reply's row ID
/// comes from its first chunk, so it holds while the reply grows.
struct PrettyRevealKey: Hashable {
    let console: String
    let row: String
}

/// The reveal of every reply a surface has drawn, shared by the wall, zoom and PiP so a reply
/// shows the same on each. Kept outside the views: a lazy stack recycles rows, and a row drawn
/// again continues where it was. Changed only from a row's appear and change handlers, never
/// while a view is being drawn, and observed by no one: the row's timeline reads it.
@MainActor
final class PrettyRevealStore {
    static let shared = PrettyRevealStore()

    private var anchors: [PrettyRevealKey: PrettyReveal] = [:]
    private var order: [PrettyRevealKey] = []
    /// When each console was first drawn.
    private var consoles: [String: Date] = [:]
    /// Replies remembered. An older one shows whole, as a reply first seen does.
    private let limit: Int

    init(limit: Int = 512) {
        self.limit = limit
    }

    /// The anchor of `key`, nil before the row was first drawn.
    func reveal(_ key: PrettyRevealKey) -> PrettyReveal? { anchors[key] }

    /// The rendered characters of `key` that show at `now`. A reply not yet seen shows whole.
    func shown(_ key: PrettyRevealKey, target: Int, at now: Date) -> Int {
        guard let anchor = anchors[key] else { return target }
        // The text changed since the anchor was set and the change handler has not run yet:
        // what shows stays where it was, within the new text.
        return min(anchor.shown(at: now), target)
    }

    /// The row was drawn. The first time, its reply shows as it is.
    func appear(_ key: PrettyRevealKey, target: Int, settling: Bool, at now: Date) {
        guard anchors[key] == nil else { return }
        let first = consoles[key.console] ?? now
        consoles[key.console] = first
        if !settling, now.timeIntervalSince(first) > PrettyReveal.watching {
            // A reply that appears while it is written, in a conversation already on screen: a
            // short opening shows at once and the rest eases in, however long the first burst.
            anchors[key] = PrettyReveal.seen(min(target, PrettyReveal.opening), at: now, settling: false)
                .retargeted(target, settling: false, at: now)
        } else {
            anchors[key] = .seen(target, at: now, settling: settling)
        }
        order.append(key)
        if order.count > limit {
            let dropped = order.removeFirst()
            anchors[dropped] = nil
        }
    }

    /// The reply's text or state changed.
    func update(_ key: PrettyRevealKey, target: Int, settling: Bool, at now: Date) {
        guard let anchor = anchors[key] else {
            appear(key, target: target, settling: settling, at: now)
            return
        }
        guard anchor.target != target || anchor.settling != settling else { return }
        anchors[key] = anchor.retargeted(target, settling: settling, at: now)
    }
}
