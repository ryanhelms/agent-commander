import AppKit
import Foundation
import ImageIO
import UniformTypeIdentifiers

// RESULT IMAGES
// The retained raster images for the opened Pretty line's thumbnail row
// and the sentence's `image` tag (DESIGN.md, "Pretty transcript"; spec section H, "Images in
// results"). Pure values, and the bounded preview decode; the row is `ResultImageRow` in
// ActivityResultViews.swift.
//
// Two retained forms are read, and only when the whole value is that form:
//
//   result    [{"type":"image","source":{"type":"base64","media_type":"image/png","data":"…"}}]
//             Claude's own tool result
//   content   [{"type":"content","content":{"type":"image","mimeType":"image/png","data":"…"}}]
//             the ACP tool content of the same call, which carries the same bytes again
//
// Each part's stated media type must match its bytes. A GIF is drawn as a still of its first
// frame. When the service writes only the exact ACP image markers into the result, the
// matching retained content supplies the image data.
//
// Nothing is inferred: text that mentions an image, a `type` field in other JSON, another media
// type and a list that mixes in any other part are all left to the existing renderers. Nothing
// is fetched; a `uri` beside the data is never followed. The stored text is not changed, so
// Source shows and copies it exactly.

struct ResultImages: Equatable, Sendable {
    /// Bounds on what is read. The service caps one stored value at 512 KB.
    struct Limits: Sendable {
        /// Bytes of record text considered, across the result and the content together.
        var textBytes = 4 << 20
        /// Base64 characters of one image.
        var encodedBytes = 1 << 20
        /// Parts in one list.
        var parts = 16
        /// Pixels along one side, and in the whole image, as the header and then the decoder
        /// state them.
        var side = 8_192
        var pixels = 32_000_000
    }

    /// A raster format accepted from a typed image part.
    enum Format: String, CaseIterable, Sendable {
        case png = "image/png"
        case gif = "image/gif"
        case jpeg = "image/jpeg"
        case jpg = "image/jpg"
        case tiff = "image/tiff"
        case bmp = "image/bmp"
        case webp = "image/webp"
        case heic = "image/heic"

        var mediaType: String { rawValue }

        /// The ImageIO type the bytes must decode as.
        var typeIdentifier: String {
            switch self {
            case .png: UTType.png.identifier
            case .gif: UTType.gif.identifier
            case .jpeg, .jpg: UTType.jpeg.identifier
            case .tiff: UTType.tiff.identifier
            case .bmp: UTType.bmp.identifier
            case .webp: UTType.webP.identifier
            case .heic: UTType.heic.identifier
            }
        }

        /// The format a stated media type names exactly, after trimming and case. A type with
        /// parameters, or any other type, is none.
        init?(stated value: OrderedJSON?) {
            guard let text = value?.string?.trimmingCharacters(in: .whitespaces).lowercased() else { return nil }
            self.init(rawValue: text)
        }
    }

    /// One usable image, in the format its part states, which its bytes are.
    struct Image: Equatable, Sendable {
        var format: Format
        var data: Data
        var mediaType: String { format.mediaType }
    }

    /// What stands in for a part whose bytes are not usable, naming the type the part states.
    static func unkeptSentence(_ format: Format) -> String {
        "Image (\(format.mediaType)). Commander did not keep it."
    }

    static let none = ResultImages(images: [], unkept: [])

    /// The distinct usable images, in the order sent. The same bytes held twice are one image.
    var images: [Image]
    /// The stated format of each part whose bytes are absent, shortened, invalid, of another
    /// format or over a limit, in the order sent.
    var unkept: [Format]

    var isEmpty: Bool { images.isEmpty && unkept.isEmpty }

    /// The images of one stored record. The result decides: when it is the exact form, the
    /// content adds its copy of each part by position. Content alone can also supply all parts
    /// when the result is empty or contains only their exact ACP markers.
    static func read(result: String?, content: String?, limits: Limits = Limits()) -> ResultImages {
        var budget = limits.textBytes
        let resultText = result?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let fromResult = parts(resultText, form: .result, limits: limits, budget: &budget)
        if fromResult == nil, !resultText.isEmpty, !resultText.hasPrefix("[ACP image] ") { return .none }
        let fromContent = parts(content?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "", form: .content,
                                limits: limits, budget: &budget)
        guard fromResult != nil || fromContent != nil else { return .none }
        if fromResult == nil, !resultText.isEmpty {
            let markers = fromContent?.compactMap(\.resultMarker).joined(separator: "\n")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            guard resultText == markers else { return .none }
        }

        var images: [Image] = []
        var unkept: [Format] = []
        for index in 0..<max(fromResult?.count ?? 0, fromContent?.count ?? 0) {
            let stated = [fromResult, fromContent].compactMap { list in
                list.flatMap { $0.indices.contains(index) ? $0[index] : nil }
            }
            let held = stated.compactMap(\.image)
            // The result's own statement names the part; the content's when the result has none.
            if held.isEmpty, let first = stated.first { unkept.append(first.format) }
            for image in held where !images.contains(image) { images.append(image) }
        }
        return ResultImages(images: images, unkept: unkept)
    }

    // MARK: The two forms

    /// One part as stated: its format, and its bytes when they are usable.
    private struct Part {
        var format: Format
        var image: Image?
        var resultMarker: String?
    }

    private enum Form {
        case result, content

        /// The object that holds the data, and the format it states, when `part` is this form's
        /// image part exactly: the named keys with the named values, and no other key.
        func image(_ part: OrderedJSON) -> (object: OrderedJSON, format: Format)? {
            switch self {
            case .result:
                guard Self.has(part, only: ["type", "source"]), part["type"]?.string == "image",
                      let source = part["source"], Self.has(source, only: ["type", "media_type", "data"]),
                      source["type"]?.string == "base64", let format = Format(stated: source["media_type"])
                else { return nil }
                return (source, format)
            case .content:
                guard Self.has(part, only: ["type", "content"]), part["type"]?.string == "content",
                      let content = part["content"], Self.has(content, only: ["type", "mimeType", "data", "uri", "annotations", "_meta"]),
                      content["type"]?.string == "image", let format = Format(stated: content["mimeType"])
                else { return nil }
                return (content, format)
            }
        }

        /// The SDK's content preview joins the non-empty type, MIME and URI with spaces.
        /// The address is used only to match the preview and never becomes an action here.
        func resultMarker(_ object: OrderedJSON) -> String? {
            guard case .content = self, let mimeType = object["mimeType"]?.string else { return nil }
            return ["[ACP image]", mimeType, object["uri"]?.string ?? ""]
                .filter { !$0.isEmpty }.joined(separator: " ")
        }

        private static func has(_ value: OrderedJSON, only keys: Set<String>) -> Bool {
            guard let members = value.members else { return false }
            return members.count <= keys.count && Set(members.map(\.key)).count == members.count
                && members.allSatisfy { keys.contains($0.key) }
        }
    }

    /// One list's parts. Nil when the text is not the form, or is larger than what is left of
    /// the budget.
    private static func parts(_ text: String, form: Form, limits: Limits, budget: inout Int) -> [Part]? {
        // A cheap test before any parsing: the form is a list.
        guard text.utf8.first == UInt8(ascii: "[") else { return nil }
        let size = text.utf8.count
        guard size <= budget else { return nil }
        budget -= size
        guard let reading = OrderedJSON.read(text), let items = reading.value.items,
              !items.isEmpty, items.count <= limits.parts else { return nil }
        var found: [Part] = []
        for (index, item) in items.enumerated() {
            guard let (object, format) = form.image(item) else { return nil }
            // A text that ends early ends inside its last part: those bytes are not whole.
            let isCut = reading.isCut && index == items.count - 1
            let data = isCut ? nil : bytes(object["data"]?.string, format: format, limits: limits)
            found.append(Part(format: format, image: data.map { Image(format: format, data: $0) },
                              resultMarker: form.resultMarker(object)))
        }
        return found
    }

    // MARK: Bytes

    private static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]
    private static let pngHeaderChunk: [UInt8] = [0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52]
    private static let pngEndChunk: [UInt8] = [0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82]
    private static let gifSignatures: [[UInt8]] = [Array("GIF87a".utf8), Array("GIF89a".utf8)]
    private static let gifTrailer: UInt8 = 0x3B
    private static let jpegSignature: [UInt8] = [0xFF, 0xD8, 0xFF]
    private static let jpegEnd: [UInt8] = [0xFF, 0xD9]

    /// The bytes of base64 text when they are a whole image of `format` within the limits.
    /// Nil for anything else, so a shortened, blanked or mislabelled value is never handed to a
    /// decoder.
    static func bytes(_ encoded: String?, format: Format, limits: Limits = Limits()) -> Data? {
        guard let data = decoded(encoded, limits: limits), isWhole(data, format: format, limits: limits)
        else { return nil }
        return data
    }

    /// A whole PNG: its signature, a header that states a bounded size, and its closing chunk.
    static func png(_ encoded: String?, limits: Limits = Limits()) -> Data? {
        bytes(encoded, format: .png, limits: limits)
    }

    /// A whole GIF: its signature, a bounded logical screen, bounded frames inside that
    /// screen, and its trailer.
    static func gif(_ encoded: String?, limits: Limits = Limits()) -> Data? {
        bytes(encoded, format: .gif, limits: limits)
    }

    private static func isWhole(_ data: Data, format: Format, limits: Limits) -> Bool {
        guard hasExpectedContainer(data, format: format, limits: limits) else { return false }
        switch format {
        case .png, .gif:
            // These formats already passed an explicit bounded header and end check.
            return true
        default:
            return imageSource(data, format: format, limits: limits) != nil
        }
    }

    private static func hasExpectedContainer(_ data: Data, format: Format, limits: Limits) -> Bool {
        switch format {
        case .png: isWholePNG(data, limits: limits)
        case .gif: isWholeGIF(data, limits: limits)
        case .jpeg, .jpg:
            data.starts(with: jpegSignature) && data.suffix(jpegEnd.count).elementsEqual(jpegEnd)
        case .webp:
            isWholeWebP(data)
        case .tiff, .bmp, .heic:
            // ImageIO checks the declared type, completeness and dimensions before thumbnailing.
            true
        }
    }

    private static func isWholeWebP(_ data: Data) -> Bool {
        let header = [UInt8](data.prefix(12))
        guard header.count == 12, header[0..<4].elementsEqual("RIFF".utf8),
              header[8..<12].elementsEqual("WEBP".utf8) else { return false }
        let size = header[4..<8].reversed().reduce(0) { $0 << 8 | Int($1) }
        return size == data.count - 8
    }

    private static func isWholePNG(_ data: Data, limits: Limits) -> Bool {
        let bytes = [UInt8](data.prefix(24))
        guard bytes.count == 24, Array(bytes[0..<8]) == pngSignature, Array(bytes[8..<16]) == pngHeaderChunk,
              data.count >= 24 + pngEndChunk.count, [UInt8](data.suffix(pngEndChunk.count)) == pngEndChunk
        else { return false }
        func side(_ at: Int) -> Int { bytes[at..<(at + 4)].reduce(0) { $0 << 8 | Int($1) } }
        return isBounded(width: side(16), height: side(20), limits: limits)
    }

    /// Walk the encoded blocks without decompressing any frame. ImageIO can report the logical
    /// screen size even when a frame declares a larger image.
    private static func isWholeGIF(_ data: Data, limits: Limits) -> Bool {
        let bytes = [UInt8](data)
        guard bytes.count > 13, gifSignatures.contains(Array(bytes[0..<6])), bytes.last == gifTrailer
        else { return false }

        func u16(_ at: Int) -> Int { Int(bytes[at]) | Int(bytes[at + 1]) << 8 }
        func tableSize(_ flags: UInt8) -> Int {
            flags & 0x80 == 0 ? 0 : 3 << (Int(flags & 0x07) + 1)
        }
        func skipBlocks(_ offset: inout Int) -> Bool {
            while offset < bytes.count {
                let count = Int(bytes[offset])
                offset += 1
                if count == 0 { return true }
                offset += count
            }
            return false
        }

        let screenWidth = u16(6), screenHeight = u16(8)
        guard isBounded(width: screenWidth, height: screenHeight, limits: limits) else { return false }
        var at = 13 + tableSize(bytes[10])
        var foundFrame = false
        while at < bytes.count {
            switch bytes[at] {
            case 0x21:
                at += 2  // Extension introducer and label.
                guard skipBlocks(&at) else { return false }
            case 0x2C:
                guard at + 10 <= bytes.count else { return false }
                let left = u16(at + 1), top = u16(at + 3), width = u16(at + 5), height = u16(at + 7)
                guard isBounded(width: width, height: height, limits: limits),
                      left + width <= screenWidth, top + height <= screenHeight else { return false }
                at += 11 + tableSize(bytes[at + 9])  // Descriptor, optional table, LZW code size.
                guard skipBlocks(&at) else { return false }
                foundFrame = true
            case gifTrailer:
                return foundFrame && at == bytes.count - 1
            default:
                return false
            }
        }
        return false
    }

    private static func decoded(_ encoded: String?, limits: Limits) -> Data? {
        guard let encoded, !encoded.isEmpty, encoded.utf8.count <= limits.encodedBytes,
              let data = RecordBase64.decode(encoded[...].utf8), data.count <= SourceAttachment.maximumImageBytes
        else { return nil }
        return data
    }

    private static func isBounded(width: Int, height: Int, limits: Limits) -> Bool {
        width > 0 && height > 0 && width <= limits.side && height <= limits.side && width * height <= limits.pixels
    }

    // MARK: Preview

    /// Checks the format and dimensions before a thumbnail can allocate decoded pixels.
    private static func imageSource(_ data: Data, format: Format, limits: Limits) -> CGImageSource? {
        guard let source = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary),
              let type = CGImageSourceGetType(source), type as String == format.typeIdentifier,
              CGImageSourceGetStatus(source) == .statusComplete,
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let width = (properties[kCGImagePropertyPixelWidth] as? NSNumber)?.intValue,
              let height = (properties[kCGImagePropertyPixelHeight] as? NSNumber)?.intValue,
              isBounded(width: width, height: height, limits: limits)
        else { return nil }
        return source
    }

    /// A reduced still of the image's first frame, decoded on this Mac. Nil unless the bytes pass
    /// their format's byte check again, and ImageIO reads them as that format and states a
    /// bounded first frame, so the decoder never builds an image larger than the header said.
    /// Only frame 0 is decoded.
    @MainActor static func preview(_ image: Image, maxPixel: Int, limits: Limits = Limits()) -> NSImage? {
        let data = image.data
        guard data.count <= SourceAttachment.maximumImageBytes, hasExpectedContainer(data, format: image.format, limits: limits),
              let source = imageSource(data, format: image.format, limits: limits)
        else { return nil }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: false,
            kCGImageSourceThumbnailMaxPixelSize: maxPixel
        ]
        guard let still = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        return NSImage(cgImage: still, size: NSSize(width: still.width, height: still.height))
    }
}

extension ToolDetailRecord {
    /// The usable raster images or fallback descriptors in this result. The store
    /// reads them once when it keeps the record (`images`); a record built elsewhere is read here.
    var resultImages: ResultImages? {
        guard kind == "tool" else { return nil }
        let found = images ?? ResultImages.read(result: result, content: content)
        return found.isEmpty ? nil : found
    }
}

extension ActivityTag {
    /// Beside the sentence of a call whose stored result is an image.
    static let image = ActivityTag(word: "image")
}
