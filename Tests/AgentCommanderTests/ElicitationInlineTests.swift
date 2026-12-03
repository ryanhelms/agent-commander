import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AgentCommander

// Input requests drawn inline in the focused worker's request area: which worker's reading is
// drawn, when it closes, why answering is unavailable, the exact IDs a reply names, the area's
// laid-out height with a long form, and the focused worker's height on a short surface. A
// scripted service stands in for the socket. The views are laid out off screen.

private let bound = NativeSession(harnessInstance: "h-1", sessionID: "s-1")
private let scope = ElicitationScope(workerID: "w-1", session: bound)

private func form(_ id: String, fields: Int = 1) throws -> Elicitation {
    let properties = (0..<fields).map { #""f\#($0)":{"type":"string","title":"Field \#($0)"}"# }.joined(separator: ",")
    return Elicitation(id: id, workerID: "w-1", session: bound, mode: .form, message: "Who?",
                       requestedSchema: try AGUIValue(json: #"{"type":"object","properties":{"# + properties + "}}"))
}

private func link(_ id: String) -> Elicitation {
    Elicitation(id: id, workerID: "w-1", session: bound, mode: .url, message: "Sign in",
                url: "https://auth.example.com/device?code=ABCD", urlHost: "auth.example.com")
}

private actor Recorder {
    struct Reply: Equatable {
        let workerID: String
        let id: String
        let body: String
    }

    private(set) var lists: [String] = []
    private(set) var replies: [Reply] = []
    let items: [Elicitation]

    init(_ items: [Elicitation]) { self.items = items }

    func list(_ workerID: String) -> [Elicitation] {
        lists.append(workerID)
        return items
    }

    func reply(_ workerID: String, _ id: String, _ body: Data) {
        replies.append(Reply(workerID: workerID, id: id, body: String(decoding: body, as: UTF8.self)))
    }
}

@MainActor private final class Opened {
    var urls: [URL] = []
}

@MainActor private func makeModel(_ recorder: Recorder, opened: Opened = Opened()) -> ElicitationModel {
    ElicitationModel(
        service: .init(list: { workerID in await recorder.list(workerID) },
                       reply: { workerID, id, body in await recorder.reply(workerID, id, body) }),
        pollInterval: .seconds(3600), openExternally: { url in opened.urls.append(url) })
}

/// The access the cockpit builds for the focused worker `w-1`, over a model's reading.
@MainActor private func access(_ model: ElicitationModel, presented: Bool = true,
                               unavailable: String? = nil) -> ElicitationAccess {
    let panel = ElicitationAccess.Panel(
        isPresented: .constant(presented), inspection: model.inspection,
        refresh: { model.refresh() },
        edit: { id, field, value in model.edit(id, field: field, value: value) },
        reply: { id, action in model.reply("w-1", elicitationID: id, action: action) },
        open: { id in _ = model.open("w-1", elicitationID: id) },
        copy: { _ in })
    return ElicitationAccess(workerID: "w-1", workerName: "Lease tests", client: .claude, session: bound,
                             open: {}, panel: panel, unavailable: unavailable)
}

/// A surface that owns a reply context, as the cockpit's focused worker does.
private struct ReplyHost<Content: View>: View {
    @ViewBuilder let content: (ReplyContext) -> Content
    @FocusState private var leaf: WindowFocusTarget?
    @State private var drafts: [String: String] = [:]

    var body: some View {
        content(ReplyContext(
            draft: { id in Binding(get: { drafts[id] ?? "" }, set: { drafts[id] = $0 }) },
            focus: WindowFocus($leaf).replies, sending: [], isOnline: true, send: { _ in }))
    }
}

@MainActor @Suite struct ElicitationInlineTests {
    @Test func theFocusedWorkerDrawsOnlyItsOwnOpenReading() async throws {
        let model = makeModel(Recorder([try form("e-1")]))
        #expect(ElicitationRequestArea.shown(nil) == nil)
        // Closed: nothing is drawn, and nothing was read.
        #expect(ElicitationRequestArea.shown(access(model, presented: false)) == nil)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        #expect(ElicitationRequestArea.shown(access(model))?.inspection?.items.map(\.id) == ["e-1"])
        // Another worker's reading is never drawn on this one.
        model.inspect("w-2", scope: ElicitationScope(workerID: "w-2", session: bound))
        #expect(ElicitationRequestArea.shown(access(model)) == nil)
        // A wall tile carries no panel, so it draws nothing inline.
        let tile = ElicitationAccess(workerID: "w-1", workerName: "Lease tests", client: .claude,
                                     session: bound, open: {})
        #expect(ElicitationRequestArea.shown(tile) == nil)
    }

    @Test func leavingTheFocusedWorkerClosesItsRequests() async throws {
        #expect(ElicitationAccess.keptOpen("w-1", focused: "w-1") == "w-1")
        #expect(ElicitationAccess.keptOpen("w-1", focused: "w-2") == nil)
        #expect(ElicitationAccess.keptOpen("w-1", focused: nil) == nil)
        #expect(ElicitationAccess.keptOpen(nil, focused: "w-1") == nil)
        // Closing drops the reading, so nothing is read out of view.
        let recorder = Recorder([try form("e-1")])
        let model = makeModel(recorder)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        model.inspect(ElicitationAccess.keptOpen("w-1", focused: nil), scope: nil)
        #expect(model.inspection == nil && model.loadTask == nil)
        model.refresh()
        #expect(await recorder.lists == ["w-1"])
    }

    @Test func unavailableNamesTheFirstCauseToFix() {
        #expect(ElicitationAccess.unavailableReason(isOnline: true, isDisconnected: false, agentAllowsControl: true) == nil)
        #expect(ElicitationAccess.unavailableReason(isOnline: false, isDisconnected: true, agentAllowsControl: false)
                == "Commander is not connected to the service. Answer when it reconnects.")
        #expect(ElicitationAccess.unavailableReason(isOnline: true, isDisconnected: true, agentAllowsControl: false)
                == "This worker's host is disconnected. Answer when it reconnects.")
        #expect(ElicitationAccess.unavailableReason(isOnline: true, isDisconnected: false, agentAllowsControl: false)
                == "This worker's agent is not running. Answer when it is back.")
    }

    @Test func theCardNamesWhoAsksAndFallsBackToTheKind() {
        #expect(ElicitationCard.askerTitle(asker: "Lease tests", kind: "Form request") == "Lease tests asks")
        #expect(ElicitationCard.askerTitle(asker: nil, kind: "Link request") == "Link request")
        #expect(ElicitationCard.askerTitle(asker: "", kind: "Request") == "Request")
    }

    @Test func theInlineAreaRepliesByExactIDsAndKeepsTheDraft() async throws {
        let recorder = Recorder([try form("e-7f3a-full-id")])
        let model = makeModel(recorder)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        // A field typed while answering is unavailable stays in the model's draft for later.
        let unavailable = access(model, unavailable: "This worker's host is disconnected. Answer when it reconnects.")
        unavailable.panel?.edit("e-7f3a-full-id", "f0", .text(" Ada "))
        #expect(model.inspection?.draft(for: "e-7f3a-full-id").values["f0"] == .text(" Ada "))
        // Once it is available, the same area sends the draft for this worker and request.
        access(model).panel?.reply("e-7f3a-full-id", .accept)
        await model.replyTask?.value
        #expect(await recorder.replies == [.init(workerID: "w-1", id: "e-7f3a-full-id",
                                                 body: #"{"action":"accept","content":{"f0":" Ada "}}"#)])
    }

    @Test func theInlineAreaOpensOnlyTheRequestsOwnAddressAndSendsNothing() async throws {
        let recorder = Recorder([link("e-url")])
        let opened = Opened()
        let model = makeModel(recorder, opened: opened)
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        // The area's open intent names this worker and the exact request. Opening is the owner's
        // act in the browser: no reply goes to the agent.
        access(model).panel?.open("e-url")
        #expect(opened.urls.map(\.absoluteString) == ["https://auth.example.com/device?code=ABCD"])
        access(model).panel?.open("e-missing")
        #expect(opened.urls.count == 1)
        #expect(await recorder.replies.isEmpty)
    }

    @Test func aLongFormScrollsInsideTheArea() async throws {
        let model = makeModel(Recorder([try form("e-long", fields: 14)]))
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        let long = try await height(access(model))
        let shortModel = makeModel(Recorder([try form("e-short")]))
        shortModel.inspect("w-1", scope: scope)
        await shortModel.loadTask?.value
        let short = try await height(access(shortModel))
        // The header and padding sit outside the bounded region; the requests stop at its limit.
        #expect(long <= ElicitationRequestArea.maxHeight + 60)
        #expect(short < long)
        #expect(short > 80)
    }

    /// Issue #72's compact height, with input requests open. The focused worker with its title
    /// bar, assignment, status line and message box must take no more than the surface offers:
    /// with a 14-field form alone, and with it under a pending request of 200 lines and five long
    /// choices. 583 pt is what a 1280 × 800 cockpit leaves the worker; 375 pt is what the
    /// smallest window (800 × 540) leaves it.
    @Test func theFocusedWorkerStaysInsideItsSurfaceWithInputRequestsOpen() async throws {
        let model = makeModel(Recorder([try form("e-long", fields: 14), link("e-url")]))
        model.inspect("w-1", scope: scope)
        await model.loadTask?.value
        let question = (1...200).map { "Line \($0): go test ./internal/service" }.joined(separator: "\n")
        let choices = (1...5).map { QuestionChoice(id: "c\($0)", label: "\($0). " + String(repeating: "x", count: 345)) }
        let pending = RequestPresentation(
            id: "q-72", shortID: "q-72", question: question, workerID: "w-1", workerName: "Lease tests",
            workerIsCoordinator: false, client: .claude, runID: "r-1", runTitle: "Retry policy", project: "Relay",
            host: "build-01", platform: HostPlatform(serviceHost: "local"), inputHolder: "Retry policy",
            contextTail: [], choices: choices)
        for request in [nil, pending] as [RequestPresentation?] {
            for (width, offered) in [(900, 583), (420, 583), (420, 375)] as [(CGFloat, CGFloat)] {
                let taken = try await heightTaken(by: focusedWorker(request, access(model)), width: width, offered: offered)
                #expect(taken <= offered + 0.5,
                        "\(request == nil ? "input requests alone" : "under a request") at \(width) × \(offered): took \(taken)")
            }
        }
    }

    /// The focused worker as the cockpit draws it, with its input requests open.
    private func focusedWorker(_ request: RequestPresentation?, _ access: ElicitationAccess) -> some View {
        let worker = WorkerPresentation(
            id: "w-1", shortID: "w-1", name: "Lease tests", client: .claude, host: "build-01", platform: .localMac,
            location: "issue-72", locationIsBranch: true, task: "Review the retry policy and report what fails.",
            output: "", error: nil, state: request == nil ? .working : .needsInput, isCoordinator: false,
            lineage: ["Retry policy", "Lease tests"], control: .held, request: request, startedAt: nil,
            session: bound)
        let accessory = WorkerActionAccessory(
            title: "Input requests…", symbol: "list.bullet.rectangle",
            accessibilityLabel: "Structured input requests", open: access.open,
            inlineContent: { inset in
                guard let panel = ElicitationRequestArea.shown(access) else { return nil }
                return AnyView(ElicitationRequestArea(access: access, panel: panel, inset: inset))
            })
        return ReplyHost { reply in
            WorkerTile(worker: worker, variant: .focused, reply: reply,
                       actions: WorkerTileActions(sendInput: { _ in true }), actionAccessory: accessory)
        }
    }

    /// The height a view takes on a surface of `offered` at `width`, once it has settled.
    private func heightTaken(by view: some View, width: CGFloat, offered: CGFloat) async throws -> CGFloat {
        _ = NSApplication.shared
        let controller = NSHostingController(rootView: view.frame(width: width))
        controller.sizingOptions = []
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: width, height: offered),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentViewController = controller
        window.setContentSize(NSSize(width: width, height: offered))
        for _ in 0..<8 {
            controller.view.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(60))
        }
        let taken = controller.sizeThatFits(in: NSSize(width: width, height: offered)).height
        window.contentViewController = nil
        return taken
    }

    /// The area's laid-out height at the focused worker's width, once its regions have settled.
    private func height(_ access: ElicitationAccess) async throws -> CGFloat {
        _ = NSApplication.shared
        guard let panel = access.panel else { return 0 }
        let host = NSHostingView(rootView: ElicitationRequestArea(access: access, panel: panel)
            .frame(width: 720).frame(maxHeight: .infinity, alignment: .top))
        let window = NSWindow(contentRect: NSRect(x: -4000, y: -4000, width: 720, height: 1400),
                              styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        for _ in 0..<5 {
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(60))
        }
        return host.fittingSize.height
    }
}
