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

## Live ACP smoke checks

Separate QA cockpits ran Claude Code 2.1.332 through Claude ACP 0.109.1 and managed Codex through Codex ACP 2.9.0. The isolated services used the existing pinned harness installation and a dedicated test profile for Codex. Both native windows showed the original prompt, provider output, the outstanding request, and Pretty's scoped reply field. I used that field to reply to each request. Both runs finished and the service reported their requests answered. This exercises the transcript and reply workflow for both providers. It does not close the provider capability checklist in the reconciliation.

## Remote Watch

The Watch QA window opened the fixture agent through a cold Directory link. We opened Watch from the beside and full resource details. Both showed the same six shared events as a Pretty transcript with assistant text plus the original status and tool labels. The panel showed that the stream was read-only. Closing Watch restored the same selected resource and presentation. This is fixture coverage of the actual native Watch workflow and its shared transcript renderer.

## Older recorded output

The Recorded History QA window reopened the same completed test run that was visible in the primary `develop` cockpit before the Pretty-only reload. The original transcript contained `SCROLL-QA-001` through `SCROLL-QA-150`. The reopened Pretty transcript exposed all 150 numbered lines in order through accessibility. It offered no Display mode selector.

## Integration with develop b1d44ce

The Integration QA window showed Pretty on the coordinator and worker wall. The unbound sample worker showed Unformatted output inside Pretty. Neither the title bars nor the toolbar exposed a transcript view selector. Close and Escape both returned accessibility keyboard focus to the coordinator in the assignment fixture.

The Handoff QA window opened a synthetic queued workspace hand-off by its exact Network approval link. The review offered Start and Decline. Start changed that approval to Start requested and left the other two approvals waiting. This exercised the integrated native review against fixture data.

Both QA windows used separate bundle identities. The primary app and system settings were left alone.
