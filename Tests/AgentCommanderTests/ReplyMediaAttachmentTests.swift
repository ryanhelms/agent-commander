import Foundation
import Testing
@testable import AgentCommander

// An image and an embedded blob sent as chunks of a reply (spec section H, "ACP content blocks").
// They follow the resource link and the text resource (`ReplyAttachmentTests`): the mark comes
// from the service's message, and what is drawn comes only from the chunk's own original update
// at the message's exact cursor. An image's bytes pass the result image checks (`ResultImages`);
// a blob is named by its address, type and decoded size, and its bytes are not kept.

private func message(_ json: String) throws -> AGUIMessage {
    try AGUIMessage(fields: AGUIValue(json: json))
}

private func prose(_ sequence: Int, _ text: String, role: String = "assistant") throws -> AGUIMessage {
    try message(#"{"id":"w:\#(sequence)","role":"\#(role)","content":"\#(text)"}"#)
}

/// The service's message for a reply chunk that is not text, stating `mime`.
private func chunk(_ sequence: Int, type: String, mime: String, cursor: String = "c-3") throws -> AGUIMessage {
    let acp = #""source":"live","kind":"agent_message_chunk","contentType":"\#(type)","mimeType":"\#(mime)","cursor":"\#(cursor)","turnId":"op-7""#
    return try message(#"{"id":"w:\#(sequence)","role":"system","content":"[ACP \#(type)] \#(mime)","metadata":{"acp":{\#(acp)}}}"#)
}

private func mark(_ type: String, mime: String) throws -> ReplyAttachmentMark? {
    TranscriptEntry.entries(from: [try chunk(3, type: type, mime: mime)]).first?.replyAttachment
}

/// One live source record holding the provider's original params for a reply chunk.
private func observation(cursor: String = "c-3", content: String, session: String = "s-1", params: String = "s-1") -> String {
    let original = #"{"sessionId":"\#(params)","update":{"sessionUpdate":"agent_message_chunk","content":\#(content)}}"#
    let data = Data(original.utf8).base64EncodedString()
    return #"{"cursor":"\#(cursor)","turnId":"op-7","sourceRecord":{"type":"acp.session_update_params","mediaType":"application/json","data":"\#(data)"},"session":{"harnessInstance":"claude","sessionId":"\#(session)"}}"#
}

private func find(_ mark: ReplyAttachmentMark, _ observations: [String]) throws -> ReplyAttachment? {
    let page = try SourcePage(envelope: Data(#"{"observations":[\#(observations.joined(separator: ","))],"nextCursor":""}"#.utf8))
    return ReplyAttachment.find(mark, in: page.observations)
}

private func image(_ data: String, mime: String = "image/png", extra: String = "") -> String {
    #"{"type":"image","mimeType":"\#(mime)","data":"\#(data)"\#(extra)}"#
}

private func blob(_ blob: String?, mime: String? = "application/pdf", uri: String = "file:///tmp/lease.pdf") -> String {
    var fields = #""uri":"\#(uri)""#
    if let mime { fields += #","mimeType":"\#(mime)""# }
    if let blob { fields += #","blob":"\#(blob)""# }
    return #"{"type":"resource","resource":{\#(fields)}}"#
}

@Suite struct ReplyMediaAttachmentTests {
    private let png = ResultImageTests.plum
    private let gif = ResultImageTests.swatchGIF

    // MARK: The mark

    @Test func anImageIsMarkedOnlyForAFormatTheResultChecksRead() throws {
        #expect(try mark("image", mime: "image/png")?.format == .png)
        #expect(try mark("image", mime: "image/gif")?.format == .gif)
        #expect(try mark("image", mime: " IMAGE/PNG ")?.format == .png)
        // Another type, a type with parameters and no type keep the folded session update.
        #expect(try mark("image", mime: "image/jpeg") == nil)
        #expect(try mark("image", mime: "image/svg+xml") == nil)
        #expect(try mark("image", mime: "image/png; q=1") == nil)
        #expect(try mark("image", mime: "") == nil)
        // Audio is not marked: there is no player to reuse.
        #expect(try mark("audio", mime: "audio/wav") == nil)
        // The other types carry no format.
        #expect(try mark("resource", mime: "application/pdf")?.format == nil)
    }

    // MARK: Image identity and bytes

    @Test func theImageIsTheExactBytesOfTheRecordAtTheCursor() throws {
        let pngMark = try #require(try mark("image", mime: "image/png"))
        let found = try find(pngMark, [
            observation(cursor: "c-2", content: image(ResultImageTests.teal.base64EncodedString())),
            observation(content: image(png.base64EncodedString(), extra: #","uri":"https://example.com/x.png","annotations":{"priority":1}"#)),
            observation(cursor: "c-4", content: image(ResultImageTests.teal.base64EncodedString()))
        ])
        #expect(found == .image(ResultImages(images: [ResultImages.Image(format: .png, data: png)], unkept: [])))

        let gifMark = try #require(try mark("image", mime: "image/gif"))
        #expect(!gif.isEmpty)
        #expect(try find(gifMark, [observation(content: image(gif.base64EncodedString(), mime: "image/gif"))])
                == .image(ResultImages(images: [ResultImages.Image(format: .gif, data: gif)], unkept: [])))
    }

    @Test func noOtherRecordIsReadInTheImagesPlace() throws {
        let pngMark = try #require(try mark("image", mime: "image/png"))
        let encoded = png.base64EncodedString()
        // A neighbour holds the image while the cursor holds a link.
        #expect(try find(pngMark, [
            observation(content: #"{"type":"resource_link","uri":"https://example.com/plan","name":"plan"}"#),
            observation(cursor: "c-4", content: image(encoded))
        ]) == nil)
        // Another session, two records at the cursor, and a record that states another type.
        #expect(try find(pngMark, [observation(content: image(encoded), params: "s-2")]) == nil)
        #expect(try find(pngMark, [observation(content: image(encoded)), observation(content: image(encoded))]) == nil)
        #expect(try find(pngMark, [observation(content: image(gif.base64EncodedString(), mime: "image/gif"))]) == nil)
        #expect(try find(pngMark, []) == nil)
    }

    @Test func bytesThatAreNotAWholeImageOfTheStatedFormatKeepTheNamedFallback() throws {
        let pngMark = try #require(try mark("image", mime: "image/png"))
        let unkept = ReplyAttachment.image(ResultImages(images: [], unkept: [.png]))
        let encoded = png.base64EncodedString()
        // A GIF labelled PNG, no bytes, bytes cut short, text that is not base64.
        #expect(try find(pngMark, [observation(content: image(gif.base64EncodedString()))]) == unkept)
        #expect(try find(pngMark, [observation(content: image(""))]) == unkept)
        #expect(try find(pngMark, [observation(content: image(String(encoded.prefix(encoded.count / 2))))]) == unkept)
        #expect(try find(pngMark, [observation(content: image("not base64!"))]) == unkept)
        // Over the encoded bound: never decoded.
        let over = String(repeating: "A", count: ResultImages.Limits().encodedBytes + 4)
        #expect(try find(pngMark, [observation(content: image(over))]) == unkept)
        #expect(ResultImages.unkeptSentence(.png) == "Image (image/png). Commander did not keep it.")
    }

    // MARK: Blob

    @Test func aBlobIsNamedByItsAddressTypeAndDecodedSize() throws {
        let resource = try #require(try mark("resource", mime: "application/pdf"))
        let bytes = Data((0..<300).map { UInt8($0 % 256) })
        let found = try find(resource, [observation(content: blob(bytes.base64EncodedString()))])
        let expected = ReplyAttachment.Blob(uri: "file:///tmp/lease.pdf", mimeType: "application/pdf", size: 300)
        #expect(found == .blob(expected))
        #expect(expected.row.sizeText == "300 bytes" && expected.row.caption() == "application/pdf")
        #expect(expected.row.name == expected.uri)
        #expect(try find(resource, [observation(content: blob("AAAA", mime: nil))])
                == .blob(ReplyAttachment.Blob(uri: "file:///tmp/lease.pdf", size: 3)))
    }

    @Test func aMalformedOrOversizedBlobKeepsTheFallback() throws {
        let resource = try #require(try mark("resource", mime: "application/pdf"))
        #expect(try find(resource, [observation(content: blob(nil))]) == nil)
        #expect(try find(resource, [observation(content: blob(""))]) == nil)
        #expect(try find(resource, [observation(content: blob("not base64!"))]) == nil)
        let over = String(repeating: "A", count: ReplyAttachment.blobEncodedLimit + 4)
        #expect(try find(resource, [observation(content: blob(over))]) == nil)
        #expect(try find(resource, [observation(content: blob("AAAA", uri: " "))]) == nil)
    }

    // MARK: Order

    @Test func aReadImageEndsTheGroupWhereItArrived() throws {
        let messages = [try prose(1, "Draw it.", role: "user"), try prose(2, "Here it is."),
                        try chunk(3, type: "image", mime: "image/png"), try prose(4, "Done.")]
        let entries = TranscriptEntry.displayed(TranscriptEntry.entries(from: messages), mode: .pretty)
        let pngMark = try #require(entries[2].replyAttachment)
        var facts = ActivityFacts.none
        let read = ReplyAttachment.image(ResultImages(images: [ResultImages.Image(format: .png, data: png)], unkept: []))
        facts.replyAttachment = { $0 == pngMark ? read : nil }
        #expect(ActivityConversation.items(ConversationActivity.items(entries), facts: facts).map(\.id)
                == ["w:1", "w:2", "w:3", "w:4"])
        // Without the record the chunk stays a folded session update.
        #expect(ActivityConversation.items(ConversationActivity.items(entries), facts: .none).map(\.id)
                == ["w:1", "w:2", "w:3#group", "w:4"])
    }
}
