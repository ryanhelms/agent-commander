import Foundation

// ATOMIC LEVEL: Values (the New run form's kept draft).
// What the person typed into the New run form, kept while the app runs so that leaving the page
// and returning shows it again (design/REMAINING-UI-IMPLEMENTATION-PLAN.md, "Bounded setup").
// It is a Memento of the form's three fields and nothing else: it is never written to disk, never
// sent, and a run that starts removes it.
//
// A draft belongs to the context the form was opened in, so one form's text never appears in
// another's:
//   a project's form            by the project's ID, or its folder where it has no ID
//   a headless host's form      by that host: its directory is a path on that host
//   the form with a chosen dir  one draft
//
// The defaults the window opens the form with stay the window's. A project's folder is always the
// project's. The directory of the free form is restored only while the form opens on the same
// default it had when the draft was kept: after another run is selected, or a folder is opened,
// the form shows that new directory with the kept name and task.

@MainActor
final class NewRunDraftStore {
    /// The drafts of this launch.
    static let launch = NewRunDraftStore()

    private struct Kept {
        var title: String
        var task: String
        var path: String
        /// The directory the form was opened on when the draft was kept.
        let openedPath: String
    }

    private var kept: [String: Kept] = [:]

    init() {}

    /// The context a form's draft belongs to.
    static func context(project: NewRunProject?, typedDirectoryHost: String?) -> String {
        if let project { return "project:" + (project.id ?? project.path) }
        if let typedDirectoryHost { return "host:" + typedDirectoryHost }
        return "directory"
    }

    /// The form as it reopens: `opened` with what was kept for its context. Nil when nothing is kept.
    func restored(_ opened: NewRunDraft, typedDirectoryHost: String?) -> NewRunDraft? {
        guard let kept = kept[Self.context(project: opened.project, typedDirectoryHost: typedDirectoryHost)] else { return nil }
        var draft = opened
        draft.title = kept.title
        draft.task = kept.task
        if opened.project == nil, kept.openedPath == opened.path { draft.path = kept.path }
        return draft
    }

    /// Keeps the form's fields as they are now. A form with nothing typed and its directory as it
    /// was opened keeps nothing.
    func keep(title: String, task: String, path: String, opened: NewRunDraft, typedDirectoryHost: String?) {
        let context = Self.context(project: opened.project, typedDirectoryHost: typedDirectoryHost)
        let isBlank = title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && task.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        if isBlank, opened.project != nil || path == opened.path {
            kept[context] = nil
        } else {
            kept[context] = Kept(title: title, task: task, path: path, openedPath: opened.path)
        }
    }

    /// Removes the draft of a form's context: its run started, or the person cleared it.
    func discard(_ opened: NewRunDraft, typedDirectoryHost: String?) {
        kept[Self.context(project: opened.project, typedDirectoryHost: typedDirectoryHost)] = nil
    }
}
