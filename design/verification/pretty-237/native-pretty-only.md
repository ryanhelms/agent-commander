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

## Provider checks on November 29, 2026

The disposable Provider QA cockpit used the native app build stamped `f5ec39d-dirty` and a separate local Commander service. A managed Codex ACP run opened an exact request in Pretty. I entered a distinct QA reply in the native field and observed the same text in the provider's completed reply. The service recorded the request as answered. The complete typed history contained 54 records, including prompt completion, session metadata, usage updates and tool calls.

A separate real Claude ACP run read a disposable marker, delegated two read-only Commander workers and completed. Its typed history contained 123 records, including read and search tools, command discovery, usage updates and prompt completion. This managed coordinator offered no write tool, so the run could not exercise an ACP write-permission request. It produced no observed compaction, elicitation or provider child-session update. The two Commander workers do not establish provider child-session support.

Both runs used isolated state. This evidence covers these workflows on the recorded build. The final-head native and provider checks remain open.

### Managed provider policy probes

On November 29, the isolated Provider QA window displayed a live request from a real Claude coordinator over ACP. Opening the request focused its Pretty reply field. Submitting `cedar` returned keyboard focus to the working coordinator and the service then reported the run complete with that exact answer. This was a Commander free-form request.

The same managed Claude profile exposed Read, Grep and Glob. It withheld the native Agent/Task and AskUserQuestion tools, which the live child and choice probes confirmed. The attempted edit produced only reads and the Commander result, left its disposable file unchanged, and emitted no ACP permission request. The permission-kind tests use fixture observations and do not replace that live check.

In an isolated Codex ACP 2.9.0 managed run, the provider reported `request_user_input` was unavailable in Default mode. It reported native child tools were listed and their use was prohibited in this managed session. The typed history confirmed no native question or child request was emitted. This is limited to that managed path.

The pinned Go SDK (v0.1.20) can advertise child sessions, notices and compaction in ACP v1. Its initialize configuration has no prompt-suggestions capability. Claude ACP 0.109.1 documents that it sends suggestions only when the client advertises `session.promptSuggestions`. The private-source and display checks exercise fixture input for that capability.

The isolated Provider QA window was the only cockpit used for the live reply in this pass. No system settings changed.

The registered stock Claude ACP path supplied a real `image/gif` block from reading a disposable one-pixel GIF. The typed live history records the media type and original bytes. Its transcript also included hook notices as assistant text. That text alone does not establish a typed ACP hook event. Stock Bash and Edit completed without a permission prompt on the disposable workspace.

### Real plan permission

The registered stock Claude ACP 0.109.1 profile entered plan mode and emitted `ExitPlanMode`, shown as “Approve Plan” in the provider title. Its exact `acp.permission_request` offered four choices. Commander's once-only policy retained `exit-plan-default` with `allow_once` and `reject` with `reject_once`. The two always choices did not reach the form.

The isolated Agent Commander Plan QA window showed the two remaining verbatim labels. I chose “No, keep planning.” The service recorded the addressed request as answered with the exact option ID `reject`, and the coordinator completed. On the tested build, the transcript showed the approval line and form but did not render the plan as a document. The service had used the display title in place of the provider's tool name. This exposed a remaining plan-rendering defect for the final pass.

A fresh stock Claude run through the rebuilt Go service reported the pending plan as `ExitPlanMode` on the same tool ID as the permission request. The latest owner-only detail for that ID held the plan Markdown, and the request still carried the two typed once-only choices. This rechecks the live provider-to-service path for the correction. The revised document still needs a native visual pass.

### Real stock Claude child activity

With session activity enabled on an isolated stock Claude ACP 0.109.1 service, Claude used the native Agent tool for a disposable echo-only task. The provider sent `subagent_update` for running and then idle with `end_turn`, two informational notices and two incoming `session_message` records. The owner workspace projected one opaque child ID for the running and completed states. The child returned the expected test marker. A declined child permission remains fixture-only, and the native child line still needs its visual pass.

An independent stock Claude probe entered native Plan mode, then searched for the native AskUserQuestion tool. The provider reported the tool unavailable even after entering that mode, and the scoped history had no such call or result. This leaves the shape of a provider-owned answered choice unverified.

### Native plan, child activity and GIF on `1e1ed45`

The isolated Stock Claude QA window ran a fresh stock Claude ACP 0.109.1 session using the signed `1e1ed45` build. Pretty displayed the proposed `ExitPlanMode` document with its heading and two numbered steps. I chose **No, keep planning** in the native attention panel. The service recorded the exact `reject` answer and the coordinator completed.

The isolated Claude Activity QA window ran the same app revision in Quiet with session activity enabled. A fresh stock Claude session exposed one completed background job and a message from that child with the requested test marker. Expanding the real `Read` tool result for a disposable GIF exposed the first-frame thumbnail and `image/gif` in the native accessibility tree.

In a separate direct ACP v1 probe, the same adapter completed one turn with `clientCapabilities.session.promptSuggestions` advertised and one without it. Neither turn supplied a suggestion update. The advertised probe used a direct ACP client, so it does not verify negotiation through Commander's pinned SDK. It does not establish that Claude never generates suggestions.

After reattaching the live Claude coordinator in the isolated Activity QA window, I sent `/compact` from the native composer. Pretty showed the running indicator and then **Conversation compacted**. Opening the disclosure showed the actual provider-written summary with the original QA marker and intent. The scoped service output recorded typed `compaction_update` events for the running and completed phases.

### Focused prompt suggestions on `bf94dec`

The isolated Suggestions QA window used a local scripted ACP peer with a held, focused worker. The composer initially had no chips. A two-item update displayed exactly two chips. Clicking one filled the addressable worker's draft and left its prompt count unchanged. An empty update removed the chips but preserved the draft. After clearing that draft, a later update showed just its replacement chip. Selecting it populated the editor and restored focus there. Return sent that exact text to the worker, whose provider reply echoed it. The chip stayed retired after sending. This fixture covers native rendering, replacement, withdrawal and explicit delivery. Live Claude suggestion delivery is tracked separately.

A separate disposable Commander service used the development SDK from [agent-acp #6](https://github.com/ryanhelms/agent-acp/pull/6). A wire trace of the installed Claude ACP 0.109.1 process observed the real v1 initialize frame with `clientCapabilities.session.promptSuggestions: true`. The provider completed three coding turns without a `prompt_suggestions_update`. The focused native composer stayed available with no chips. Positive live delivery and a packaged Commander SDK pin remain open. The adapter’s documentation describes when Claude Code can skip a prediction. [Claude ACP documentation](https://github.com/agentclientprotocol/claude-agent-acp/blob/main/docs/air-extensions.md#predicted-follow-up-prompt)

An independent disposable provider pass recorded managed Codex ACP 2.9.0 accepting the exact Commander reply `AC241-REPLY-OK` and returning `end_turn`. Interrupting a separate pending worker produced a typed `cancelled` result, returned it to idle, and cancelled that request. The live Commander tool records also reported `kind=execute`. A direct stock Claude ACP 0.109.1 probe advertising `plan` received `plan_update` for `plan-mode` after allow-once and `plan_removed` for the same ID after `/clear`. The control without that capability received the legacy `plan` update. The direct probe establishes provider behavior. The new plan-event form still needs verification through Commander.
