import Foundation
import Testing
@testable import AgentCommander

// The New run form keeps what the person wrote while they are elsewhere in the window:
//   1. Leaving and returning for the same service and project brings the fields back.
//   2. Another project or another service gets a clean form, and the earlier fields are dropped.
//      A service is its host's exact destination (nil for this Mac), never its display name.
//   3. When the service in use changes, the form closes, its fields go and it can start nothing.
//   4. A form left from an earlier opening can't write to, or discard, the fields held now.
//   5. Cancel and a started run leave a clean form.
//   6. A form nobody wrote in follows the directory it is opened with.

@MainActor @Suite struct NewRunDraftTests {
    static let relay = NewRunProject(id: "p-1", name: "Relay", path: "/code/relay")
    static let cockpit = NewRunProject(id: "p-2", name: "Cockpit", path: "/code/cockpit")

    /// Opens the form and writes in it, as the form's own `keep` does.
    private func write(_ ui: CockpitPresentationState, _ fresh: NewRunDraft, endpoint: String? = nil) -> NewRunDraft {
        ui.composeRun(fresh, endpoint: endpoint)
        var written = ui.newRunDraft
        written.title = "Retries"
        written.task = "Tighten the retry budget."
        written.operationID = "op-1"
        ui.keepNewRunDraft(written, form: ui.newRunFormID)
        return written
    }

    @Test func theDraftReturnsForTheSameServiceAndProject() {
        let ui = CockpitPresentationState()
        let written = write(ui, NewRunDraft(project: Self.relay))
        let form = ui.newRunFormID
        // Away to another page and back.
        ui.showProject("p-1")
        #expect(!ui.composingRun && ui.newRunDraft == written)
        let revision = ui.newRunDraftRevision
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: nil)
        #expect(ui.composingRun && ui.newRunDraft == written && ui.newRunDraftRevision == revision)
        // The same fields, so the same form and the same operation.
        #expect(ui.newRunFormID == form && ui.newRunDraft.operationID == "op-1")
        // The project was renamed meanwhile: the fields stay, under the name recorded now.
        ui.composingRun = false
        let renamed = NewRunProject(id: "p-1", name: "Relay 2", path: "/code/relay")
        ui.composeRun(NewRunDraft(project: renamed), endpoint: nil)
        #expect(ui.newRunDraft.task == written.task && ui.newRunDraft.title == "Retries")
        #expect(ui.newRunDraft.operationID == "op-1" && ui.newRunDraft.project == renamed)
        #expect(ui.newRunDraftRevision == revision + 1 && ui.newRunFormID == form)
    }

    @Test func aDirectoryDraftKeepsItsOwnDirectory() {
        let ui = CockpitPresentationState()
        var written = write(ui, NewRunDraft(path: "/code/relay"))
        written.path = "/code/chosen"
        ui.keepNewRunDraft(written, form: ui.newRunFormID)
        ui.composingRun = false
        // Reopened while another run is on the wall: the chosen directory stays.
        ui.composeRun(NewRunDraft(path: "/code/other"), endpoint: nil)
        #expect(ui.newRunDraft == written)
        // The same folder opened again by name: the same fields, form and operation.
        let form = ui.newRunFormID
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/chosen"), endpoint: nil, directory: true)
        #expect(ui.newRunDraft == written && ui.newRunFormID == form)
    }

    @Test func anotherOpenedFolderIsAnotherProject() {
        let ui = CockpitPresentationState()
        let written = write(ui, NewRunDraft(path: "/code/relay"))
        let old = ui.newRunFormID
        // No catalog, so neither form has a project ID. The folder the person opens by name is
        // the project: another folder gets a clean form on it, and the earlier fields are gone.
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/opened"), endpoint: nil, directory: true)
        #expect(ui.composingRun && ui.newRunDraft == NewRunDraft(path: "/code/opened"))
        #expect(ui.newRunFormID != old && !ui.newRunDraftIsWritten)

        // The person writes for the new folder while a start for the old one is still in flight.
        var next = ui.newRunDraft
        next.task = "Port the opened folder."
        ui.keepNewRunDraft(next, form: ui.newRunFormID)
        // The old start completes, or its form writes or cancels: none of it reaches the new draft.
        #expect(!ui.showsNewRunForm(old, on: nil))
        #expect(!ui.finishNewRun(form: old))
        ui.keepNewRunDraft(written, form: old)
        #expect(ui.composingRun && ui.newRunDraft == next)

        // The first folder's fields do not come back when it is opened again.
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/relay"), endpoint: nil, directory: true)
        #expect(ui.newRunDraft == NewRunDraft(path: "/code/relay"))
    }

    @Test func anotherProjectGetsACleanForm() {
        let ui = CockpitPresentationState()
        _ = write(ui, NewRunDraft(project: Self.relay))
        ui.composingRun = false
        ui.composeRun(NewRunDraft(project: Self.cockpit), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(project: Self.cockpit))
        // The first project's fields are gone, not waiting.
        ui.composingRun = false
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(project: Self.relay))

        // A project's draft never becomes a directory draft.
        _ = write(ui, NewRunDraft(project: Self.relay))
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/relay"), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(path: "/code/relay"))
    }

    @Test func aServiceIsItsExactDestination() {
        let ui = CockpitPresentationState()
        // The same project ID on a host is another project than this Mac's.
        _ = write(ui, NewRunDraft(project: Self.relay))
        ui.composingRun = false
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: "ryan@build-host")
        #expect(ui.newRunDraft == NewRunDraft(project: Self.relay) && ui.newRunDraftEndpoint == "ryan@build-host")

        // Two hosts are two services, however alike their destinations are: another account on
        // the same machine, another port, another letter case.
        for other in ["ops@build-host", "ryan@build-host:2222", "ryan@Build-Host", "build-host"] {
            let written = write(ui, NewRunDraft(project: Self.relay), endpoint: "ryan@build-host")
            ui.composingRun = false
            ui.composeRun(NewRunDraft(project: Self.relay), endpoint: other)
            #expect(ui.newRunDraft == NewRunDraft(project: Self.relay), "kept for \(other)")
            #expect(ui.newRunDraft != written && ui.newRunDraftEndpoint == other)
            ui.discardNewRunDraft()
        }

        // The exact destination again brings the fields back.
        let written = write(ui, NewRunDraft(path: "/srv/relay"), endpoint: "ryan@build-host")
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/srv/other"), endpoint: "ryan@build-host")
        #expect(ui.newRunDraft == written)
        // And a host's directory draft never opens on this Mac.
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/relay"), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(path: "/code/relay") && ui.newRunDraftEndpoint == nil)
    }

    @Test func aServiceChangeClosesTheFormAndDropsItsFields() {
        let ui = CockpitPresentationState()
        let written = write(ui, NewRunDraft(project: Self.relay))
        let form = ui.newRunFormID
        #expect(ui.showsNewRunForm(form, on: nil))
        // The service changed and the window has not reacted yet: the form already starts nothing.
        #expect(!ui.showsNewRunForm(form, on: "ryan@build-host"))

        ui.serviceEndpointChanged()
        #expect(!ui.composingRun && ui.newRunDraft == NewRunDraft() && !ui.newRunDraftIsWritten)
        #expect(!ui.showsNewRunForm(form, on: nil) && !ui.showsNewRunForm(form, on: "ryan@build-host"))

        // The old project's ID is not waiting for the new service, nor for the old one again.
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: "ryan@build-host")
        #expect(ui.newRunDraft == NewRunDraft(project: Self.relay) && ui.newRunDraft != written)
        ui.serviceEndpointChanged()
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(project: Self.relay))
    }

    @Test func anEarlierFormCannotWriteOrDiscard() {
        let ui = CockpitPresentationState()
        let stale = write(ui, NewRunDraft(project: Self.relay))
        let old = ui.newRunFormID
        // The service changed, and the person opened the form there and wrote in it.
        ui.serviceEndpointChanged()
        let current = write(ui, NewRunDraft(project: Self.relay), endpoint: "ryan@build-host")
        let form = ui.newRunFormID
        #expect(form != old)

        // The old form's edit is not taken, though it names the same project.
        var late = stale
        late.task = "Written in the old form."
        ui.keepNewRunDraft(late, form: old)
        #expect(ui.newRunDraft == current)
        // Its run starting, or its Cancel, leaves the new form open with its fields.
        #expect(!ui.finishNewRun(form: old))
        #expect(ui.composingRun && ui.newRunDraft == current && ui.newRunFormID == form)
        #expect(ui.showsNewRunForm(form, on: "ryan@build-host") && !ui.showsNewRunForm(old, on: "ryan@build-host"))

        // The same holds without a service change: cancel, then open another project's form.
        #expect(ui.finishNewRun(form: form))
        let next = write(ui, NewRunDraft(project: Self.cockpit))
        ui.keepNewRunDraft(current, form: form)
        #expect(!ui.finishNewRun(form: form) && ui.newRunDraft == next && ui.composingRun)
    }

    @Test func projectsWithoutAnIDAreTheSameOnlyByDirectory() {
        let a = NewRunProject(id: nil, name: "relay", path: "/code/relay")
        #expect(a.isSame(as: NewRunProject(id: nil, name: "Relay", path: "/code/relay")))
        #expect(!a.isSame(as: NewRunProject(id: nil, name: "relay", path: "/code/other")))
        #expect(!a.isSame(as: Self.relay) && !Self.relay.isSame(as: a))
        #expect(!Self.relay.isSame(as: Self.cockpit))
    }

    @Test func cancelAndAStartedRunLeaveACleanForm() {
        let ui = CockpitPresentationState()
        _ = write(ui, NewRunDraft(project: Self.relay))
        #expect(ui.finishNewRun(form: ui.newRunFormID))
        #expect(!ui.composingRun && ui.newRunDraft == NewRunDraft() && !ui.newRunDraftIsWritten)
        ui.composeRun(NewRunDraft(project: Self.relay), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(project: Self.relay))
    }

    @Test func aFormNobodyWroteInFollowsWhereItIsOpened() {
        let ui = CockpitPresentationState()
        ui.composeRun(NewRunDraft(path: "/code/relay"), endpoint: nil)
        ui.composingRun = false
        ui.composeRun(NewRunDraft(path: "/code/other"), endpoint: nil)
        #expect(ui.newRunDraft == NewRunDraft(path: "/code/other"))
    }

    @Test func fieldsOfAnotherProjectAreNotTaken() {
        let ui = CockpitPresentationState()
        ui.composeRun(NewRunDraft(project: Self.cockpit), endpoint: nil)
        ui.keepNewRunDraft(NewRunDraft(task: "For Relay.", project: Self.relay), form: ui.newRunFormID)
        #expect(ui.newRunDraft == NewRunDraft(project: Self.cockpit) && !ui.newRunDraftIsWritten)
    }
}
