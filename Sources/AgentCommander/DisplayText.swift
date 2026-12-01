import Foundation

enum DisplayText {
    /// Control and bidirectional-format characters become spaces, runs of whitespace collapse,
    /// and the result is bounded. Used for drawing only; values sent back keep their exact form.
    /// With `redact`, anything shaped like a credential is replaced before the text is bounded, so
    /// no part of one survives truncation.
    static func clean(_ text: String, limit: Int, redact: Bool = false) -> String {
        let unsafe = CharacterSet.controlCharacters.union(.newlines)
        var flattened = String.UnicodeScalarView()
        for scalar in text.unicodeScalars {
            flattened.append(unsafe.contains(scalar) ? " " : scalar)
        }
        let words = String(flattened).split(whereSeparator: \.isWhitespace).map(String.init)
        let collapsed = words.map { redact && looksSecret($0) ? "[redacted]" : $0 }.joined(separator: " ")
        guard collapsed.count > limit else { return collapsed }
        return String(collapsed.prefix(max(limit - 1, 0))) + "…"
    }

    static let secretPrefixes = ["ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "bearer", "token=", "authorization"]

    /// A known token prefix, or a long opaque run of letters and digits.
    static func looksSecret(_ word: String) -> Bool {
        let lower = word.lowercased()
        if secretPrefixes.contains(where: lower.contains) { return true }
        let opaque = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "_-"))
        let core = word.trimmingCharacters(in: .punctuationCharacters)
        return core.count >= 32 && core.unicodeScalars.allSatisfy(opaque.contains)
            && core.contains(where: \.isNumber) && core.contains(where: \.isLetter)
    }
}

extension String {
    /// A single line of bounded text for display.
    var sanitizedForDisplay: String { DisplayText.clean(self, limit: 120) }
}
