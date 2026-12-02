import Foundation
import Testing
@testable import AgentCommander

// A queued durable workspace hand-off on /tray/approvals (issue #250):
//   1. `workspaceHandoff` is read leniently; a missing or unreadable marker leaves an ordinary approval.
//   2. Needs you offers Decline and Start for such a row only, and reads its outcome as
//      "Start requested" or "Declined".
//   3. Start and Decline send the same approve and deny calls with the row's ID alone, and their
//      result and failure copy promises no immediate run.

@MainActor @Suite struct WorkspaceHandoffApprovalTests {
    private static func list(_ json: String) throws -> [MultiplayerApproval] {
        try JSONDecoder().decode(MultiplayerApprovalList.self, from: Data(json.utf8)).approvals
    }

    @Test func theMarkerIsReadLenientlyAndDefaultsToAnOrdinaryApproval() throws {
        let approvals = try Self.list(#"""
        {"approvals":[
          {"id":"plain","peer":"bo","resource":"r","action":"agent.handoff"},
          {"id":"handoff","peer":"bo","resource":"r","action":"agent.handoff","workspaceHandoff":true},
          {"id":"off","peer":"bo","resource":"r","action":"agent.handoff","workspaceHandoff":false},
          {"id":"odd","peer":"bo","resource":"r","action":"agent.handoff","workspaceHandoff":"yes"}
        ]}
        """#)
        // A value that isn't a Boolean keeps the row listed, as an ordinary approval.
        #expect(approvals.map(\.id) == ["plain", "handoff", "off", "odd"])
        #expect(approvals.map(\.workspaceHandoff) == [false, true, false, false])
    }

    @Test func onlyAHandoffReadsStartAndDecline() {
        let plain = MultiplayerApproval(id: "a", peer: "bo", resource: "r", action: MultiplayerSharePolicy.handoff)
        let handoff = MultiplayerApproval(id: "b", peer: "bo", resource: "r", action: MultiplayerSharePolicy.handoff,
                                          workspaceHandoff: true)
        #expect(plain.approveTitle == "Approve" && plain.denyTitle == "Deny" && plain.question == "Approve this action?")
        #expect(handoff.approveTitle == "Start" && handoff.denyTitle == "Decline" && handoff.question == "Start this hand-off?")
        #expect(plain.outcomeTitle(.approved) == "Approved" && plain.outcomeTitle(.denied) == "Denied")
        #expect(handoff.outcomeTitle(.approved) == "Start requested" && handoff.outcomeTitle(.denied) == "Declined")
        // Start asks for scheduling. Nothing it says promises the hand-off runs now.
        #expect(!handoff.answered(true).localizedCaseInsensitiveContains("now"))
        #expect(plain.answered(true) == "Approved. It runs on this Mac now.")
        // VoiceOver tells same-headline hand-offs apart by their summary; others keep the headline.
        let alpha = MultiplayerApproval(id: "c", peer: "bo", resource: "r", action: MultiplayerSharePolicy.handoff,
                                        summary: "Alpha", workspaceHandoff: true)
        #expect(alpha.spokenSubject == "\(alpha.headline): Alpha")
        #expect(plain.spokenSubject == plain.headline && handoff.spokenSubject == handoff.headline)
    }

    @Test func needsYouOffersDeclineAndStartAndSettlesOneRow() throws {
        let now = ShellLiveTests.now
        var network = ShellLiveTests.inboxNetwork
        let handoff = MultiplayerPending(server: "srv-studio", item: MultiplayerApproval(
            id: "ap-h", peer: "mira", resource: "res-relay", action: MultiplayerSharePolicy.handoff,
            summary: "Run the integration tests", arrived: now.addingTimeInterval(-10), workspaceHandoff: true))
        network.approvals.append(handoff)

        let inbox = NeedsYouLiveInbox.inbox(pending: [], network: network, now: now)
        let row = try #require(inbox.items.first { $0.id == LiveShell.id(handoff) })
        #expect(row.verbs == [.decline, .start] && row.verbs.last?.isPrimary == true)
        #expect(row.verbs.filter(\.isPrimary).count == 1)
        #expect(row.detail == "relay-worker on studio: Run the integration tests", "the request's own words are kept")
        #expect(NeedsYouVerb.start.title == "Start" && NeedsYouVerb.start.decision == .startRequested)
        // Every other approval keeps Deny and Approve.
        for other in inbox.items where other.kind == .networkApproval && other.id != row.id {
            #expect(other.verbs == [.deny, .approve])
        }

        // The network's answer settles this row alone, in the hand-off's own words.
        network.answers[LiveShell.id(handoff)] = .approved
        var settled = NeedsYouLiveInbox.inbox(pending: [], network: network, now: now)
        #expect(settled.items.first { $0.id == row.id }?.decision == .startRequested)
        #expect(NeedsYouDecision.startRequested.title == "Start requested")
        #expect(settled.items.filter { $0.kind == .networkApproval && $0.isPending }.count == 2)
        network.answers[LiveShell.id(handoff)] = .denied
        settled = NeedsYouLiveInbox.inbox(pending: [], network: network, now: now)
        #expect(settled.items.first { $0.id == row.id }?.decision == .declined)

        // An ordinary approval's answer still reads Approved.
        let plain = try #require(network.approvals.first)
        network.answers[LiveShell.id(plain)] = .approved
        settled = NeedsYouLiveInbox.inbox(pending: [], network: network, now: now)
        #expect(settled.items.first { $0.id == LiveShell.id(plain) }?.decision == .approved)
    }

    @Test func startAndDeclineSendTheRowIDAloneWithTheirOwnCopy() async throws {
        let listing = MultiplayerFixture.output(#"""
        {"ok":true,"data":{"approvals":[
          {"id":"wh-1","peer":"fixture-bo","resource":"res-1","action":"agent.handoff","workspaceHandoff":true,
           "summary":"{\"text\":\"ship the queue\"}"}]}}
        """#)
        let (model, helper) = MultiplayerShareModelTests.model([.approvals: [listing],
                                                                .approve: [MultiplayerShareFixture.empty],
                                                                .deny: [MultiplayerFixture.output(#"{"ok":false,"error":"no such request"}"#)]])
        model.open()
        await model.settle()
        let pending = try #require(model.share.pendingApprovals.first)
        #expect(pending.item.workspaceHandoff)

        let declined = await model.decide(pending.item, on: "s-home", approve: false)
        #expect(helper.lastInput(.deny) == ["id": "wh-1", "server": "s-home"])
        #expect(declined == .failed(id: "wh-1", server: "s-home", reason: "Couldn’t decline the hand-off. No such request."))
        #expect(model.share.approvals["s-home"]?.count == 1, "a refused answer keeps the row")

        let started = await model.decide(pending.item, on: "s-home", approve: true)
        #expect(helper.lastInput(.approve) == ["id": "wh-1", "server": "s-home"])
        #expect(started == .done(id: "wh-1", server: "s-home", message: "Start requested. The hand-off runs when it is scheduled."))
        model.close()
    }
}
