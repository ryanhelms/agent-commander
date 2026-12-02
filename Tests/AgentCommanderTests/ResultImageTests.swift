import AppKit
import Foundation
import ImageIO
import Testing
import UniformTypeIdentifiers
@testable import AgentCommander

private let capturedRasterResult = ProcessInfo.processInfo.environment["PRETTY_RASTER_RECORD"]

/// Issue #122: a Read of a PNG keeps its image twice in the stored record, as Claude's result part
/// and as ACP tool content. The opened line draws one thumbnail per distinct image and the
/// sentence gains the `image` tag. Only those two exact forms are read.
@Suite struct ResultImageTests {
    /// A whole PNG of one colour. Two colours give two distinct images.
    static func png(red: CGFloat = 0.5, side: Int = 2) -> Data {
        let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: side, pixelsHigh: side, bitsPerSample: 8,
                                   samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                   colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        let colour = NSColor(deviceRed: red, green: 0.1, blue: 0.6, alpha: 1)
        for x in 0..<side { for y in 0..<side { rep.setColor(colour, atX: x, y: y) } }
        return rep.representation(using: .png, properties: [:])!
    }

    static let plum = png(red: 0.5)
    static let teal = png(red: 0.0)

    /// Claude's own result part, with `data` as the encoded text given.
    static func resultPart(_ data: String?) -> String {
        #"{"type":"image","source":{"type":"base64","media_type":"image/png""#
            + (data.map { #","data":""# + $0 + "\"" } ?? "") + "}}"
    }

    /// The ACP tool content part of the same call.
    static func contentPart(_ data: String?) -> String {
        #"{"type":"content","content":{"type":"image","mimeType":"image/png""#
            + (data.map { #","data":""# + $0 + "\"" } ?? "") + "}}"
    }

    static func list(_ parts: String...) -> String { "[" + parts.joined(separator: ",") + "]" }
    static func encoded(_ data: Data) -> String { data.base64EncodedString() }

    static func record(result: String?, content: String? = nil, kind: String = "tool") -> ToolDetailRecord {
        ToolDetailRecord(key: "call-w:1", kind: kind, name: "Read", input: #"{"file_path":"/tmp/swatch.png"}"#,
                         result: result, content: content)
    }

    /// One finished Read as the console sends it, and its sentence with the stored record given.
    static func read(_ record: ToolDetailRecord?, error: String? = nil) -> (entry: TranscriptEntry, step: ActivityStep) {
        var wire = Wire()
        wire.call("Read", detail: "/tmp/swatch.png", result: "[image]", error: error)
        let entry = wire.entries[0]
        let step = ActivitySteps.step(tool: entry, awaitingToolID: nil, facts: ActivityFacts(record: { _ in record }))!
        return (entry, step)
    }

    // MARK: The retained forms

    @Test func theResultFormAloneIsOneImage() {
        let stored = Self.list(Self.resultPart(Self.encoded(Self.plum)))
        let record = Self.record(result: stored)
        #expect(record.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))

        let (entry, step) = Self.read(record)
        #expect(step.tag == .image && step.state == .done)
        let source = ActivityResultSource(entry: entry, step: step, record: record)
        #expect(source.images?.images == [Self.kept(Self.plum)])
        // Source keeps the stored text exactly, for its view and its Copy.
        #expect(source.resultText == stored)
    }

    @Test func theContentFormAloneIsOneImage() {
        let record = Self.record(result: nil, content: Self.list(Self.contentPart(Self.encoded(Self.plum))))
        #expect(record.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
        #expect(Self.record(result: "  ", content: Self.list(Self.contentPart(Self.encoded(Self.plum)))).resultImages?.images == [Self.kept(Self.plum)])
    }

    @Test func whitespaceAndURLSafeBase64AreRead() {
        let spaced = " [ " + Self.resultPart(Self.encoded(Self.plum)) + " ]\n"
        #expect(Self.record(result: spaced).resultImages?.images == [Self.kept(Self.plum)])
        let urlSafe = Self.encoded(Self.plum).replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
        #expect(ResultImages.png(urlSafe) == Self.plum)
    }

    // MARK: Duplicates

    @Test func theSameBytesInBothFormsAreOneThumbnail() {
        let record = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum))),
                                 content: Self.list(Self.contentPart(Self.encoded(Self.plum))))
        #expect(record.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
    }

    @Test func distinctImagesAreAllKeptInOrder() {
        let two = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum)), Self.resultPart(Self.encoded(Self.teal))),
                              content: Self.list(Self.contentPart(Self.encoded(Self.plum)), Self.contentPart(Self.encoded(Self.teal))))
        #expect(two.resultImages == ResultImages(images: [Self.kept(Self.plum), Self.kept(Self.teal)], unkept: []))
        // The two forms disagree at one position: both images are real, and both show.
        let differing = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum))),
                                    content: Self.list(Self.contentPart(Self.encoded(Self.teal))))
        #expect(differing.resultImages?.images == [Self.kept(Self.plum), Self.kept(Self.teal)])
    }

    @Test func theSameBytesTwiceInOneListAreOneThumbnail() {
        let part = Self.resultPart(Self.encoded(Self.plum))
        #expect(Self.record(result: Self.list(part, part)).resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
    }

    // MARK: Bytes that are absent or not usable

    @Test func aPartWithoutUsableBytesIsNamedAsNotKept() {
        let truncated = Self.plum.dropLast(12)
        let unusable: [String?] = [
            nil,                                                        // no data member
            "",                                                         // blanked by the service
            String(Self.encoded(Self.plum).prefix(40)) + PrettyJSON.storedMark, // shortened before it was stored
            "not base64 at all!",
            Data("plain text, not a PNG".utf8).base64EncodedString(),   // valid base64, wrong bytes
            Data(truncated).base64EncodedString(),                      // a PNG without its end
        ]
        for data in unusable {
            let record = Self.record(result: Self.list(Self.resultPart(data)))
            #expect(record.resultImages == ResultImages(images: [], unkept: [.png]), "data: \(data ?? "nil")")
            // The line still opens, with its tag, and Source still has the stored text.
            let (entry, step) = Self.read(record)
            #expect(step.tag == .image && step.opens)
            #expect(ActivityResultSource(entry: entry, step: step, record: record).resultText == record.result)
        }
        #expect(ResultImages.unkeptSentence(.png) == "Image (image/png). Commander did not keep it.")
    }

    @Test func theOtherFormSuppliesBytesTheResultLost() {
        let record = Self.record(result: Self.list(Self.resultPart("")),
                                 content: Self.list(Self.contentPart(Self.encoded(Self.plum))))
        #expect(record.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
        // Each position is settled on its own: one kept in either form, one in neither.
        let mixed = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum)), Self.resultPart("")),
                                content: Self.list(Self.contentPart(""), Self.contentPart("")))
        #expect(mixed.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: [.png]))
    }

    @Test func aResultCutInsideItsDataKeepsTheDescriptor() {
        let whole = Self.list(Self.resultPart(Self.encoded(Self.plum)))
        let cut = String(whole.prefix(whole.count - 30))
        #expect(Self.record(result: cut).resultImages == ResultImages(images: [], unkept: [.png]))
    }

    // MARK: Limits

    @Test func valuesOverALimitAreNotDecoded() {
        let stored = Self.list(Self.resultPart(Self.encoded(Self.plum)))
        var limits = ResultImages.Limits()
        limits.encodedBytes = 16
        #expect(ResultImages.read(result: stored, content: nil, limits: limits) == ResultImages(images: [], unkept: [.png]))

        // The header states more pixels than the limit: the bytes never reach a decoder.
        limits = ResultImages.Limits()
        limits.side = 1
        #expect(ResultImages.read(result: stored, content: nil, limits: limits) == ResultImages(images: [], unkept: [.png]))
        limits = ResultImages.Limits()
        limits.pixels = 3
        #expect(ResultImages.read(result: stored, content: nil, limits: limits) == ResultImages(images: [], unkept: [.png]))

        // More text than is considered at all: the record is left to the existing renderers.
        limits = ResultImages.Limits()
        limits.textBytes = stored.utf8.count - 1
        #expect(ResultImages.read(result: stored, content: nil, limits: limits).isEmpty)

        // The budget is shared: the result uses it, and the content is then not read.
        limits.textBytes = stored.utf8.count
        let content = Self.list(Self.contentPart(Self.encoded(Self.teal)))
        #expect(ResultImages.read(result: stored, content: content, limits: limits).images == [Self.kept(Self.plum)])

        // More parts than one list may hold.
        limits = ResultImages.Limits()
        limits.parts = 1
        let part = Self.resultPart(Self.encoded(Self.plum))
        #expect(ResultImages.read(result: Self.list(part, part), content: nil, limits: limits).isEmpty)
    }

    // MARK: No false match

    @Test func nothingElseIsReadAsAnImage() {
        let data = Self.encoded(Self.plum)
        let others: [String] = [
            "The file is an image (image/png).",
            "image/png",
            #"[{"type":"image"}]"#,
            #"[{"type":"image","mimeType":"image/png","data":""# + data + #""}]"#,
            #"{"type":"image","source":{"type":"base64","media_type":"image/png","data":""# + data + #""}}"#,
            #"[{"name":"swatch","type":"image","media_type":"image/png"}]"#,
            #"{"result":"# + Self.list(Self.resultPart(data)) + "}",
            // Other media types, and a source that is not base64.
            #"[{"type":"image","source":{"type":"base64","media_type":"image/svg+xml","data":""# + data + #""}}]"#,
            #"[{"type":"audio","source":{"type":"base64","media_type":"audio/wav","data":""# + data + #""}}]"#,
            #"[{"type":"image","source":{"type":"url","media_type":"image/png","url":"https://example.org/a.png"}}]"#,
            // A list that mixes in another part, and a part with a member the form does not have.
            Self.list(#"{"type":"text","text":"Here is the image."}"#, Self.resultPart(data)),
            #"[{"type":"image","note":"x","source":{"type":"base64","media_type":"image/png","data":""# + data + #""}}]"#,
            #"["data:image/png;base64,"# + data + #""]"#,
            "[]",
        ]
        for text in others {
            let record = Self.record(result: text)
            #expect(record.resultImages == nil, "read as an image: \(text.prefix(60))")
            #expect(Self.read(record).step.tag == nil)
        }
        // A result that is something else is not overruled by the content beside it.
        let withContent = Self.record(result: "1\tline one", content: Self.list(Self.contentPart(data)))
        #expect(withContent.resultImages == nil)
        // The content form is not accepted where the result form belongs, nor the reverse.
        #expect(Self.record(result: Self.list(Self.contentPart(data))).resultImages == nil)
        #expect(Self.record(result: nil, content: Self.list(Self.resultPart(data))).resultImages == nil)
        // Only a tool record is read.
        #expect(Self.record(result: Self.list(Self.resultPart(data)), kind: "job").resultImages == nil)
    }

    @Test func existingResultsKeepTheirRenderers() {
        // A text file read, with no image in its record: the same source and selection as before.
        let record = Self.record(result: "1\tline one\n2\tline two")
        let (entry, step) = Self.read(record)
        let source = ActivityResultSource(entry: entry, step: step, record: record)
        #expect(source.images == nil && step.tag == nil)
        let payload = ResultPayload.read(source.resultText, cut: source.resultCut)
        #expect(ResultShape.select(tool: "Read", payload: payload, resultText: source.resultText, failed: false).shape == .textFile)
    }

    // MARK: When the tag shows

    @Test func theTagNeedsTheStoredRecordAndAFinishedCall() {
        let record = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum))))
        // Before the record is read there is no evidence, and no tag.
        #expect(Self.read(nil).step.tag == nil)
        #expect(Self.read(record).step.tag == .image)
        // A failed call keeps its failure tag and its failure renderer.
        let failed = Self.read(record, error: "File does not exist.")
        #expect(failed.step.state == .failed && failed.step.tag != .image)
        // It is not a state, so a closed group's summary does not count it.
        #expect(!ActivityTag.image.isNamedOnSummary)
    }

    @MainActor @Test func theStoreReadsARecordsImagesOnce() {
        let record = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum))))
        #expect(record.images == nil)
        let store = ToolDetailStore(summaries: [:], records: ["w": [
            ToolDetailRecord(key: "k0", kind: "tool", name: "Read", result: record.result),
            ToolDetailRecord(key: "k1", kind: "tool", name: "Read", result: "plain"),
        ]])
        #expect(store.record(worker: "w", key: "k0")?.images == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
        #expect(store.record(worker: "w", key: "k1")?.images == ResultImages.none)
        #expect(store.record(worker: "w", key: "k1")?.resultImages == nil)
    }

    @MainActor @Test func aKeptImageDecodesToABoundedThumbnail() throws {
        let large = Self.png(side: 400)
        let images = try #require(Self.record(result: Self.list(Self.resultPart(Self.encoded(large)))).resultImages)
        let thumbnail = try #require(ResultImages.preview(images.images[0], maxPixel: Int(ResultImageRow.box.width) * 2))
        #expect(thumbnail.size.width == 352 && thumbnail.size.height == 352)
    }

    // MARK: GIF (#237)

    /// A GIF of the given colours, one frame each, written by ImageIO.
    static func gif(colours: [CGFloat] = [0.5], side: Int = 2) -> Data {
        // Empty data when ImageIO cannot write it, which every test that uses it then reports.
        let output = NSMutableData()
        guard let destination = CGImageDestinationCreateWithData(output as CFMutableData, UTType.gif.identifier as CFString,
                                                                 colours.count, nil) else { return Data() }
        for red in colours {
            guard let source = CGImageSourceCreateWithData(png(red: red, side: side) as CFData, nil),
                  let frame = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return Data() }
            CGImageDestinationAddImage(destination, frame, nil)
        }
        guard CGImageDestinationFinalize(destination) else { return Data() }
        return output as Data
    }

    static func kept(_ data: Data, _ format: ResultImages.Format = .png) -> ResultImages.Image {
        ResultImages.Image(format: format, data: data)
    }

    static func resultPart(_ data: String?, mediaType: String) -> String {
        resultPart(data).replacingOccurrences(of: "image/png", with: mediaType)
    }

    static func contentPart(_ data: String?, mediaType: String) -> String {
        contentPart(data).replacingOccurrences(of: "image/png", with: mediaType)
    }

    static let swatchGIF = gif()

    /// Assumes the two stored forms of the real PNG Read (#126) with `image/gif`. A real stock
    /// Claude ACP 0.109.1 GIF block was observed live (#237, verification/pretty-237/
    /// native-pretty-only.md); its stored record text was not captured. Both forms, one thumbnail.
    @Test func aGIFReadInBothFormsIsOneThumbnailNamedAsGIF() throws {
        let encoded = Self.encoded(Self.swatchGIF)
        let record = Self.record(result: Self.list(Self.resultPart(encoded, mediaType: "image/gif")),
                                 content: Self.list(Self.contentPart(encoded, mediaType: "image/gif")))
        let images = try #require(record.resultImages)
        #expect(images == ResultImages(images: [Self.kept(Self.swatchGIF, .gif)], unkept: []))
        #expect(images.images[0].mediaType == "image/gif")
        // Each form alone is read as well.
        #expect(Self.record(result: Self.list(Self.resultPart(encoded, mediaType: "image/gif"))).resultImages == images)
        #expect(Self.record(result: nil, content: Self.list(Self.contentPart(encoded, mediaType: " IMAGE/GIF "))).resultImages == images)

        let (entry, step) = Self.read(record)
        #expect(step.tag == .image)
        #expect(ActivityResultSource(entry: entry, step: step, record: record).resultText == record.result)
        #expect(ResultImages.unkeptSentence(.gif) == "Image (image/gif). Commander did not keep it.")
    }

    @MainActor @Test func aGIFPreviewIsAStillOfItsFirstFrame() throws {
        // Two frames of different colours: the preview is the first.
        let animated = Self.gif(colours: [1.0, 0.0], side: 8)
        let data = try #require(ResultImages.gif(Self.encoded(animated)))
        let still = try #require(ResultImages.preview(Self.kept(data, .gif), maxPixel: 352))
        let bitmap = try #require(still.cgImage(forProposedRect: nil, context: nil, hints: nil).map(NSBitmapImageRep.init))
        let colour = try #require(bitmap.colorAt(x: 0, y: 0)?.usingColorSpace(.deviceRGB))
        #expect(colour.redComponent > 0.8, "the first frame is red, got \(colour)")
    }

    @Test func aMislabelledImageIsNotKeptAndNamesItsStatedType() {
        // GIF bytes stated as PNG, and PNG bytes stated as GIF: the bytes must be what is stated.
        let gifAsPNG = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.swatchGIF))))
        #expect(gifAsPNG.resultImages == ResultImages(images: [], unkept: [.png]))
        let pngAsGIF = Self.record(result: Self.list(Self.resultPart(Self.encoded(Self.plum), mediaType: "image/gif")))
        #expect(pngAsGIF.resultImages == ResultImages(images: [], unkept: [.gif]))
        #expect(Self.read(pngAsGIF).step.tag == .image)
        // The result states GIF and holds none; the content's PNG still shows, under its own type.
        let mixed = Self.record(result: Self.list(Self.resultPart("", mediaType: "image/gif")),
                                content: Self.list(Self.contentPart(Self.encoded(Self.plum))))
        #expect(mixed.resultImages == ResultImages(images: [Self.kept(Self.plum)], unkept: []))
        // A GIF without its trailer is shortened.
        #expect(ResultImages.gif(Self.encoded(Self.swatchGIF.dropLast())) == nil)
    }

    @MainActor @Test func thePreviewRejectsBytesOfAnotherFormat() {
        // Even past the byte check, ImageIO must read the bytes as the stated type.
        #expect(ResultImages.preview(Self.kept(Self.plum, .gif), maxPixel: 352) == nil)
        #expect(ResultImages.preview(Self.kept(Self.swatchGIF, .png), maxPixel: 352) == nil)
        #expect(ResultImages.preview(Self.kept(Self.swatchGIF, .gif), maxPixel: 352) != nil)
    }

    @MainActor @Test func aGIFOverALimitIsNotDecoded() {
        let large = Self.gif(side: 64)
        let stored = Self.list(Self.resultPart(Self.encoded(large), mediaType: "image/gif"))
        var limits = ResultImages.Limits()
        limits.side = 63
        #expect(ResultImages.read(result: stored, content: nil, limits: limits) == ResultImages(images: [], unkept: [.gif]))
        limits = ResultImages.Limits()
        limits.pixels = 64 * 64 - 1
        #expect(ResultImages.read(result: stored, content: nil, limits: limits) == ResultImages(images: [], unkept: [.gif]))
        // The decoder's own size of the first frame is checked before it decodes.
        limits = ResultImages.Limits()
        limits.side = 63
        #expect(ResultImages.preview(Self.kept(large, .gif), maxPixel: 352, limits: limits) == nil)
        // A logical screen that understates its first frame. ImageIO would report the 1x1
        // screen, so the 64x64 frame is rejected before anything reaches the decoder.
        var understated = [UInt8](large)
        understated[6] = 1; understated[7] = 0; understated[8] = 1; understated[9] = 0
        #expect(ResultImages.gif(Data(understated).base64EncodedString()) == nil)
        #expect(ResultImages.preview(Self.kept(Data(understated), .gif), maxPixel: 352) == nil)
        // A true one-pixel GIF is still kept and previewed.
        let onePixel = Self.gif(side: 1)
        #expect(ResultImages.gif(Self.encoded(onePixel)) == onePixel)
        #expect(ResultImages.preview(Self.kept(onePixel, .gif), maxPixel: 352) != nil)
        // A header that states a side over the limit.
        var oversized = [UInt8](Self.swatchGIF)
        oversized[6] = 0xFF; oversized[7] = 0xFF
        #expect(ResultImages.gif(Data(oversized).base64EncodedString()) == nil)
    }

    @Test func aGIFRejectsTruncatedDataAndInvalidLaterFrames() throws {
        let single = try #require(Data(base64Encoded: "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"))
        let descriptor = try #require(single.firstIndex(of: 0x2C))
        #expect(ResultImages.gif(Self.encoded(single)) == single)
        let shortened = Data(single.prefix(descriptor + 10)) + Data([0x3B])
        #expect(ResultImages.gif(Self.encoded(shortened)) == nil)

        var secondFrame = Data(single[descriptor..<(single.count - 1)])
        secondFrame[5] = 2   // A later frame claims width 2 on a one-pixel screen.
        let badAnimation = Data(single.dropLast()) + secondFrame + Data([0x3B])
        #expect(ResultImages.gif(Self.encoded(badAnimation)) == nil)
    }

    static func jpeg() throws -> Data {
        let image = try #require(NSBitmapImageRep(data: Self.plum))
        return try #require(image.representation(using: .jpeg, properties: [:]))
    }

    @MainActor @Test func aJPEGIsDrawnFromTheExactRetainedContentBesideItsServiceMarker() throws {
        let jpeg = try Self.jpeg()
        let marker = "[ACP image] image/jpeg"
        let content = Self.list(Self.contentPart(Self.encoded(jpeg), mediaType: "image/jpeg"))
        let record = Self.record(result: marker, content: content)
        let image = Self.kept(jpeg, .jpeg)
        #expect(record.resultImages == ResultImages(images: [image], unkept: []))
        #expect(ResultImages.preview(image, maxPixel: 176)?.size == NSSize(width: 2, height: 2))
        let (entry, step) = Self.read(record)
        #expect(step.tag == .image)
        #expect(ActivityResultSource(entry: entry, step: step, record: record).resultText == marker)
        #expect(Self.record(result: "[ACP image] image/png", content: content).resultImages == nil)
        #expect(Self.record(result: marker + "\nAdditional result text.", content: content).resultImages == nil)
        #expect(Self.record(result: marker, content: nil).resultImages == nil)
    }

    @Test func exactImageMarkersFollowTheEntireContentListAndItsDeclaredAddresses() throws {
        let data = try Self.jpeg()
        let encoded = Self.encoded(data)
        let jpeg = #"{"type":"content","content":{"type":"image","mimeType":"image/jpeg","uri":"fixture://sample.jpg","data":"\#(encoded)"}}"#
        let png = Self.contentPart(Self.encoded(Self.plum))
        let markers = "[ACP image] image/jpeg fixture://sample.jpg\n[ACP image] image/png"
        let content = Self.list(jpeg, png)
        let expected = ResultImages(images: [Self.kept(data, .jpeg), Self.kept(Self.plum)], unkept: [])
        #expect(Self.record(result: markers, content: content).resultImages == expected)
        #expect(Self.record(result: markers.replacingOccurrences(of: "sample.jpg", with: "other.jpg"),
                            content: content).resultImages == nil)
        #expect(Self.record(result: markers, content: Self.list(png, jpeg)).resultImages == nil)
    }

    @Test func aShortenedMislabeledOrOversizedJPEGUsesTheDeclaredFallback() throws {
        let jpeg = try Self.jpeg()
        let invalid = [Self.plum, Data(jpeg.dropLast()), Data([0xFF, 0xD8, 0xFF, 0xFF, 0xD9])]
        for bytes in invalid {
            let record = Self.record(result: Self.list(Self.resultPart(Self.encoded(bytes), mediaType: "image/jpeg")))
            #expect(record.resultImages == ResultImages(images: [], unkept: [.jpeg]))
        }
        var limits = ResultImages.Limits()
        limits.side = 1
        #expect(ResultImages.bytes(Self.encoded(jpeg), format: .jpeg, limits: limits) == nil)
    }

    static func retainedRasterFixtures() throws -> [(ResultImages.Format, Data)] {
        let image = try #require(NSBitmapImageRep(data: Self.plum))
        let tiff = try #require(image.representation(using: .tiff, properties: [:]))
        let bmp = try #require(image.representation(using: .bmp, properties: [:]))
        // A 16-by-16-pixel swatch encoded with cwebp and macOS ImageIO, respectively.
        let webp = try #require(Data(base64Encoded: "UklGRh4AAABXRUJQVlA4TBEAAAAvD8ADAAfQx/Y0rv+BiOh/AAA="))
        let heic = try #require(Data(base64Encoded: "AAAAJGZ0eXBoZWljAAAAAG1pZjFNaVBybWlhZk1pSEJoZWljAAABhm1ldGEAAAAAAAAAIWhkbHIAAAAAAAAAAHBpY3QAAAAAAAAAAAAAAAAAAAAAJGRpbmYAAAAcZHJlZgAAAAAAAAABAAAADHVybCAAAAABAAAADnBpdG0AAAAAAAEAAAAjaWluZgAAAAAAAQAAABVpbmZlAgAAAAABAABodmMxAAAAAOZpcHJwAAAAxWlwY28AAAATY29scm5jbHgAAgACAAaAAAAADGNsbGkAywBAAAAAFGlzcGUAAAAAAAAAEAAAABAAAAAJaXJvdAAAAAAQcGl4aQAAAAADCAgIAAAAcWh2Y0MBA3AAAACwAAAAAAAe8AD8/fj4AAALA6AAAQAXQAEMAf//A3AAAAMAsAAAAwAAAwAecCShAAEAI0IBAQNwAAADALAAAAMAAAMAHqAUIEHAkwziHuRZVNwICBgCogABAAlEAcBhcshEU2QAAAAZaXBtYQAAAAAAAAABAAEGgQIDBYaEAAAAHmlsb2MAAAAARAAAAQABAAAAAQAAAboAAAA3AAAAAW1kYXQAAAAAAAAARwAAADMoAa+i5kaBfP/3OH/D//2jD9V/7IfFzn+5TPdMsmf6IPnCOXKVL3xpIRewr8FbhCTZFcA="))
        return [(.tiff, tiff), (.bmp, bmp), (.webp, webp), (.heic, heic), (.jpg, try Self.jpeg())]
    }

    @MainActor @Test func eachSourceRasterFormatWorksInAnExactACPImageResult() throws {
        #expect(Set(ResultImages.Format.allCases.map(\.mediaType)) == SourceAttachment.rasterTypes)
        for (format, bytes) in try Self.retainedRasterFixtures() {
            let content = Self.list(Self.contentPart(Self.encoded(bytes), mediaType: format.mediaType))
            let record = Self.record(result: "[ACP image] " + format.mediaType, content: content)
            let image = Self.kept(bytes, format)
            #expect(record.resultImages == ResultImages(images: [image], unkept: []))
            let preview = try #require(ResultImages.preview(image, maxPixel: 8))
            #expect(preview.size.width <= 8 && preview.size.height <= 8)
            #expect(ResultImages.bytes(Self.encoded(Self.plum), format: format) == nil)
            var limits = ResultImages.Limits()
            limits.side = 1
            #expect(ResultImages.bytes(Self.encoded(bytes), format: format, limits: limits) == nil)
        }
    }

    @MainActor @Test(.enabled(if: capturedRasterResult != nil))
    func actualOwnerScopedACPResultDecodesEveryRetainedRaster() throws {
        let path = try #require(capturedRasterResult)
        let data = try Data(contentsOf: URL(fileURLWithPath: path))
        let stored = try JSONDecoder().decode(ToolDetailRecord.self, from: data)
        let result = try #require(stored.resultImages)
        #expect(stored.key == "raster-read")
        #expect(result.images.map(\.format) == [.bmp, .tiff, .heic, .webp, .jpg])
        #expect(result.unkept.isEmpty)
        for image in result.images {
            let preview = try #require(ResultImages.preview(image, maxPixel: 8))
            #expect(preview.size == NSSize(width: 8, height: 8))
        }
    }

    @Test func aShortenedWebPDoesNotPassItsDeclaredRIFFSize() throws {
        let webp = try #require(Self.retainedRasterFixtures().first { $0.0 == .webp }?.1)
        #expect(ResultImages.bytes(Self.encoded(webp + Data([0])), format: .webp) == nil)
        #expect(ResultImages.bytes(Self.encoded(Data(webp.dropLast())), format: .webp) == nil)
    }

    @Test func otherImageTypesAndAudioStayWithTheExistingRenderers() {
        let data = Self.encoded(Self.plum)
        for type in ["image/heic-sequence", "image/avif", "image/svg+xml", "image/gif; charset=x", "audio/wav"] {
            #expect(Self.record(result: Self.list(Self.resultPart(data, mediaType: type))).resultImages == nil, "\(type)")
            #expect(Self.record(result: nil, content: Self.list(Self.contentPart(data, mediaType: type))).resultImages == nil, "\(type)")
        }
        // One unsupported part makes the whole list not the form.
        let gif = Self.resultPart(Self.encoded(Self.swatchGIF), mediaType: "image/gif")
        #expect(Self.record(result: Self.list(gif, Self.resultPart(data, mediaType: "image/svg+xml"))).resultImages == nil)
    }

    @Test @MainActor func unkeptPartsGroupByStatedType() {
        let groups = ResultImageRow.unkeptGroups([.png, .gif, .png])
        #expect(groups.map(\.format) == [.png, .gif] && groups.map(\.count) == [2, 1])
    }
}
