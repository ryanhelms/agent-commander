import Foundation
import Testing
@testable import AgentCommander

// The New run form keeps its draft for the launch (design/REMAINING-UI-IMPLEMENTATION-PLAN.md,
// "Bounded setup"). Each test has a store of its own: nothing here reads or writes the launch's
// drafts, user defaults or the running app.
//
//   1. Leaving and returning shows the same name, task and chosen directory.
//   2. The window's defaults stay the window's: a new default directory is shown, and a project's
//      folder is always the project's.
//   3. A draft belongs to the form it was typed in: a project's, a headless host's, or the free form.
//   4. A started run, a cleared draft and an emptied form keep nothing.

@MainActor struct NewRunDraftStoreTests {
    static let relay = NewRunProject(id: "p-relay", name: "Relay", path: "/code/relay")
    static let beacon = NewRunProject(id: nil, name: "Beacon", path: "/code/beacon")

    @Test func aFormWithNothingKeptOpensOnTheWindowsDraft() {
        let store = NewRunDraftStore()
        #expect(store.restored(NewRunDraft(path: "/code/relay"), typedDirectoryHost: nil) == nil)
        #expect(store.restored(NewRunDraft(project: Self.relay), typedDirectoryHost: nil) == nil)
    }

    @Test func leavingAndReturningShowsTheSameNameTaskAndChosenDirectory() {
        let store = NewRunDraftStore()
        let opened = NewRunDraft(path: "/code/relay")
        store.keep(title: "Retry policy", task: "Plan the retry budget.\nKeep writes safe.", path: "/code/other",
                   opened: opened, typedDirectoryHost: nil)
        // The form reopens on the same default: everything typed and chosen is back.
        let back = store.restored(opened, typedDirectoryHost: nil)
        #expect(back == NewRunDraft(title: "Retry policy", path: "/code/other", task: "Plan the retry budget.\nKeep writes safe."))
        // Reading a draft does not use it up.
        #expect(store.restored(opened, typedDirectoryHost: nil) == back)
    }

    @Test func aNewDefaultDirectoryIsShownWithTheKeptNameAndTask() {
        let store = NewRunDraftStore()
        store.keep(title: "", task: "Tighten the retry budget.", path: "/code/other",
                   opened: NewRunDraft(path: "/code/relay"), typedDirectoryHost: nil)
        // Another run was selected, or a folder was opened: the form opens on that directory.
        let back = store.restored(NewRunDraft(path: "/code/beacon"), typedDirectoryHost: nil)
        #expect(back == NewRunDraft(path: "/code/beacon", task: "Tighten the retry budget."))
    }

    @Test func aProjectsFormKeepsItsOwnDraftAndItsOwnFolder() {
        let store = NewRunDraftStore()
        let opened = NewRunDraft(project: Self.relay)
        store.keep(title: "Retry", task: "Plan it.", path: Self.relay.path, opened: opened, typedDirectoryHost: nil)
        let back = store.restored(opened, typedDirectoryHost: nil)
        #expect(back?.task == "Plan it." && back?.title == "Retry" && back?.project == Self.relay)
        // Another project's form, and the free form, show none of it.
        #expect(store.restored(NewRunDraft(project: Self.beacon), typedDirectoryHost: nil) == nil)
        #expect(store.restored(NewRunDraft(path: Self.relay.path), typedDirectoryHost: nil) == nil)
        // A project without a catalog ID is known by its folder.
        store.keep(title: "", task: "Beacon work.", path: Self.beacon.path, opened: NewRunDraft(project: Self.beacon), typedDirectoryHost: nil)
        #expect(store.restored(NewRunDraft(project: Self.beacon), typedDirectoryHost: nil)?.task == "Beacon work.")
        #expect(store.restored(opened, typedDirectoryHost: nil)?.task == "Plan it.")
        // The folder is the project's, whatever path was kept.
        #expect(NewRunDraftStore.context(project: Self.relay, typedDirectoryHost: "studio") == "project:p-relay")
    }

    @Test func aHeadlessHostsDraftStaysOnThatHost() {
        let store = NewRunDraftStore()
        let opened = NewRunDraft(path: "")
        store.keep(title: "", task: "Run on the studio host.", path: "/srv/relay", opened: opened, typedDirectoryHost: "studio")
        #expect(store.restored(opened, typedDirectoryHost: "studio") == NewRunDraft(path: "/srv/relay", task: "Run on the studio host."))
        // This Mac's form, and another host's, never show that host's path.
        #expect(store.restored(opened, typedDirectoryHost: nil) == nil)
        #expect(store.restored(opened, typedDirectoryHost: "lab") == nil)
    }

    @Test func aStartedRunAClearedDraftAndAnEmptiedFormKeepNothing() {
        let store = NewRunDraftStore()
        let opened = NewRunDraft(path: "/code/relay")
        store.keep(title: "Retry", task: "Plan it.", path: "/code/relay", opened: opened, typedDirectoryHost: nil)
        // The run started, or the person chose Clear draft.
        store.discard(opened, typedDirectoryHost: nil)
        #expect(store.restored(opened, typedDirectoryHost: nil) == nil)
        // Everything typed was deleted again, with the directory as it opened.
        store.keep(title: "Retry", task: "Plan it.", path: "/code/relay", opened: opened, typedDirectoryHost: nil)
        store.keep(title: "  ", task: "\n", path: "/code/relay", opened: opened, typedDirectoryHost: nil)
        #expect(store.restored(opened, typedDirectoryHost: nil) == nil)
        // A chosen directory alone is worth keeping.
        store.keep(title: "", task: "", path: "/code/other", opened: opened, typedDirectoryHost: nil)
        #expect(store.restored(opened, typedDirectoryHost: nil)?.path == "/code/other")
        // One form's start leaves another form's draft alone.
        let project = NewRunDraft(project: Self.relay)
        store.keep(title: "", task: "Project work.", path: Self.relay.path, opened: project, typedDirectoryHost: nil)
        store.discard(opened, typedDirectoryHost: nil)
        #expect(store.restored(project, typedDirectoryHost: nil)?.task == "Project work.")
    }
}
