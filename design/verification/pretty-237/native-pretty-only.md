# Pretty-only native verification

On 2026-11-28 the native Agent Commander Pretty QA window showed the coordinator and worker wall in Console, Quiet, and Black glass. The API compatibility worker showed legacy text under “Unformatted output” and ACP-bound fixtures with no events showed Pretty's empty state. Group zoom opened Failure paths and Timeout cases in Pretty. The focused worker and the in-window picture-in-picture fixture showed Pretty with their existing reply controls. The browser mockup was refreshed and checked against the native reference captures for the coordinator wall, focused worker, and PiP.

The primary Agent Commander cockpit was reloaded from the PR #241 worktree with the Commander service and the network helper. The reload also restarted the installed host relay from its existing primary-checkout path. The primary cockpit ran a dedicated local Claude coordinator in tmux. Its transcript showed 120 numbered lines followed by a pending local request. The coordinator was focused using ⌘1 and its transcript was scrolled above the end using the accessibility Scroll Up action.

| Observation | Before | After Close | After Escape |
|---|---|---|---|
| Accessibility keyboard focus | Active coordinator | Same coordinator | Same coordinator |
| Transcript vertical scrollbar, normalized value | 0.6573498964803313 | 0.6573498964803313 | 0.6573498964803313 |
| tmux session, pane, process | `$46`, `%46`, PID 81314 | | `$46`, `%46`, PID 81314 |

The pending request was still active after both dismissals. The live toolbar exposed no Display mode selector. The coordinator's options contained Inspect Source and Provider Session. The run's test request was answered after verification. No system settings changed.

The running primary build reported `g1ec46c8-dirty`. This verifies the branch build used for the test. The exact final PR head and the rest of the native matrix still require verification.
