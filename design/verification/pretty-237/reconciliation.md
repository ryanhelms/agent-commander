# Pretty #72 reconciliation for #237

This gives every approved Pretty item in [#72](https://github.com/ryanhelms/agent-commander/issues/72) one row, as [slice 4 of the plan](../../REMAINING-UI-IMPLEMENTATION-PLAN.md) requires. Each row says whether the item is built on `develop`, built on this branch, or not built, and what evidence backs it.

How this was produced: #72 and its 62 comments were read with `gh issue view` on 2026-11-28. Each claim was then checked against the source on this branch, which includes `develop` through #236 and #240. Nothing here was verified in the running app in this pass. Evidence is quoted from #72 with the provider version it names. A row says "none" where no session or fixture exists.

## What this branch adds

| Change | File | State |
|---|---|---|
| One request block for every surface that draws Pretty, sized by role. It has one disclosure. A long choice wraps and is never cut. Long text and a long choice list scroll inside the block. | [FocusedPrettyConsole.swift](../../../Sources/AgentCommander/FocusedPrettyConsole.swift): `PrettyRequestLayout`, `PrettyBoundedScroll`, `PrettyRequestText`, `PrettyRequestForm` | Built. In use on the focused worker and the PiP, which already drew the form. |
| The same block, read-only, for a surface that links to a request: choices as rows, one action that opens the request where it is answered. | Same file: `PrettyRequestForm(context: nil, open:)`, `PrettyACPConsole.linkedRequest`, `openLinkedRequest` | Built, not yet in use. A wall tile and the coordinator pass nothing, so they draw as before. See [follow-on 1](#follow-on-work-outside-the-pretty-files). |
| Tests for the limits, the words and the laid-out size with 200 lines of text and 300-character choices. | [PrettyRequestBlockTests.swift](../../../Tests/AgentCommanderTests/PrettyRequestBlockTests.swift) | Passing: see [Test state](#test-state). |

What the block fixed: the form cut the request's text at 10 lines (6 in the PiP) with no way to read the rest, and cut each choice at 2 lines.

What the block keeps: the reply still goes by exact request ID through `ReplyContext`, a choice still sends its exact ID, and `WorkerInputRoute` still decides who answers. The disclosure is a button that changes its own block. It sets no keyboard focus, edits no draft, changes no console mode, and sits outside the transcript's scroll view. Terminal and Console rendering are untouched.

One behaviour to check in the app: opening the disclosure makes the block taller, so the transcript above it gets shorter. A reader who scrolled up keeps the same top line. A reader at the end keeps the end in view under the existing follow rule (`PrettyScrollEnd`).

## Design-pattern precheck

- **Behaviour affected:** how a pending request is drawn. Not how it is answered.
- **Decision record read:** [Focused Pretty console](../../PATTERN-DECISIONS.md#focused-pretty-console) and [Pretty conversation](../../PATTERN-DECISIONS.md#pretty-conversation). The native controls carry the request ID and the offered choice ID to the existing reply command (Request-Reply with a Correlation Identifier). The service owns validation and delivery.
- **Result:** the existing decision fits and is reused unchanged. The block adds layout values and a view. It adds no command, route, store or subscription. No decision changes, so the record needs no edit.

## Inventory

State values: **develop** (merged, with its PR), **here** (this branch), **not built**. Evidence values: **real** (a real provider session, version named), **fixture** (a scripted ACP peer or replay), **none**.

### Main view, from #70

| Item | State | Evidence |
|---|---|---|
| Request form in the approved block language, not the pinned legacy form | develop, restyled; **here** for long text and choices | Real: live PiP reply with Claude ACP 0.109.1 (#97). The new disclosure and wrapping: none yet |
| One request block on coordinator, focused worker, tile and PiP | **here** for the component; tile and coordinator not wired | None |
| Coordinator composer (message box, queue, Remove, Stop) | develop (#71) | Real: live Queue, Remove and Stop (#71) |
| Result wells: search, web, change, media | develop: change (#133), PNG (#126), file (#236) | Real: Claude ACP edit replay, PNG Read, multiline Read |
| Result well: terminal output | not built | See capability table: no terminal content reaches Commander |
| Table drill-down: a roster row opens its worker card | **here**: `RosterDrillDown`, `ResultRosterWorkers` | Unit: [RosterDrillDownTests](../../../Tests/AgentCommanderTests/RosterDrillDownTests.swift), with the `projectStatus` field set (`internal/mcpbridge/server.go`). Native: not yet run |
| Named ID chips, shown exactly | develop | Fixture and real Commander tool records |
| Truncation, property by property | develop (#115) | Real: Claude ACP Read at a 1,024-byte limit. Fixture: structured result |
| ACP plan joined by event identity, with the count-only fallback | develop (#92, #166) | Fixture: negotiated ACP peer, two plans, replacement, removal |

### Jobs and requests, from #71

| Item | State | Evidence |
|---|---|---|
| Exit summaries masked everywhere, speech included | develop (#74) | Fixture: native masking and Reveal replay |
| Answered Commander question: one line with the linked request and answer | develop (#125) | Real: Claude ACP `commander_ask` and `commander_wait` |
| "You chose: …" under a provider's own answered question | not built | Stock Claude could not expose `AskUserQuestion` after entering Plan mode. Managed Codex reported that `request_user_input` requires Plan mode. Neither run produced a native answered choice. [Evidence](native-pretty-only.md#real-stock-claude-child-activity) |
| Exact-request plan Allow and Reject, with the plan shown before the decision | develop (#113), real ACP tool identity fixed here | Two-worker decision fixture. In the real stock Claude profile, the native reject option reached the exact request. The corrected service preserved the Markdown and the same tool ID in a fresh live run. The corrected native plan document remains to be checked. [Evidence](native-pretty-only.md#real-plan-permission) |
| Timeout line | develop (#92) | Real: Claude Code Bash timeout |
| API error line ("The model request failed") | **here**: `ProviderSignalMark` | Fixture only. Go: `TestClaudeProviderSignalsUseTypedLegacyFrames`, `TestAGUIProviderSignalPromotesAnAddressedConsoleRow`. Unit: [PrettyProviderSignalTests](../../../Tests/AgentCommanderTests/PrettyProviderSignalTests.swift). Not observed in the recorded real runs. Native: not yet run |
| Hook message lines | **here**: `ProviderSignalMark` | Fixture only, the same tests as the API error line. A real stock Claude ACP transcript showed hook notices only as assistant text, which is not a typed signal ([native-pretty-only.md](native-pretty-only.md)). A hook that blocks a call is also covered by the known-failure table. Native: not yet run |
| `followup_task` and `wait_agent` sentences | develop | Fixture only. Managed Codex disables sub-agents |
| Network submit background line | **here**: `NetworkOperationLine` | Fixture only. The service keeps a `network_operations` record by operation ID (Go: `internal/service/network_operation_test.go`). Unit: [NetworkOperationJobTests](../../../Tests/AgentCommanderTests/NetworkOperationJobTests.swift). No real network submit was recorded. Native: not yet run |
| `Monitor` and `CronCreate` rows | develop | Fixture only |

### ACP section H

| Item | State | Evidence |
|---|---|---|
| Tool content `diff` | develop (#133) | Real: Claude ACP edit replay |
| Tool content `terminal` | not built | Absent capability on the managed path, see below |
| Tool `locations`, "Open at line" | develop (#127) | Real: Claude ACP Read, line 9 opened in Xcode |
| Tool `kind` | develop (#179) | Real: `kind=read`. Other kinds: fixture |
| Result image, PNG | develop (#126) | Real: Claude ACP Read of a PNG |
| Result image, GIF, as a still of its first frame | **here**: `ResultImages` | A stock Claude ACP 0.109.1 Read supplied a one-pixel GIF. The service retained the original bytes. Pretty displayed the first-frame thumbnail and `image/gif`. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) · [ResultImageTests](../../../Tests/AgentCommanderTests/ResultImageTests.swift) |
| Other content blocks: audio, blob resource, an image other than PNG or GIF, an image in a reply | not built | None. Lives in `ResultImages.swift` and `ReplyAttachments.swift` |
| Reply resource link and text resource | develop (#149) | Fixture |
| Stop reasons | develop (#80) | Real: `end_turn`, `cancelled`. Fixture: refusal and both limits |
| Permission option kinds: order, primary, the "always" line | **here**: `PermissionOptionKind`, `PrettyRequestForm` | Real Claude ACP sent allow-once and reject-once. The native choices preserved both exact labels and sent the original reject ID. Once-only policy filtered always choices. Tests cover ordering and always-choice cases. [Evidence](native-pretty-only.md#real-plan-permission) |
| Elicitation after-reply line | develop (#131) | Fixture |
| Elicitation card restyled as a request block | **here**, inline in the focused worker's request area (`ElicitationRequestArea`) | Fixture: [ElicitationInlineTests.swift](../../../Tests/AgentCommanderTests/ElicitationInlineTests.swift). Native verification is open. See follow-on 3 |
| `plan_update`, `plan_removed` | develop (#166) | Fixture |
| Notices by severity | develop (#161) | Fixture |
| Compaction divider | develop (#145) | Real stock Claude ACP sent running and completed updates during `/compact`. Pretty displayed the divider and revealed the provider-written summary. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| `subagent_update`, declined child permission | **here**: `ACPChildJobs` | Stock Claude sent running and completed updates for one native child. Pretty showed one completed child job. Declined child permission is fixture-only. Go: `internal/provider/acp_activity_test.go`. Unit: [ACPChildActivityTests](../../../Tests/AgentCommanderTests/ACPChildActivityTests.swift), including a declined line that stays after later prompts. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| Session messages | develop (#176) | Stock Claude sent incoming messages during its native child runs. Pretty displayed the message with the child identity and the returned test marker. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| Suggestion chips | **here**: `PromptSuggestionStore`, `PrettySuggestionChips` | An isolated native fixture passed the supplied, absent, withdrawn and replacement states, draft focus, and explicit Send. Go: `TestACPPromptSuggestionsKeepTextInLiveSourceOnly`. Unit: [PromptSuggestionTests](../../../Tests/AgentCommanderTests/PromptSuggestionTests.swift). The pinned Go SDK v0.1.20 does not advertise the capability. [Native fixture](native-pretty-only.md#focused-prompt-suggestions-on-bf94dec) |
| History gap row, live | **here**: `HistoryGapMark` | The service emits an `output` event with a live reference of kind `agentacp.gap`. Go: `TestLiveACPObservationGapReference`. Unit: [PrettyHistoryGapTests](../../../Tests/AgentCommanderTests/PrettyHistoryGapTests.swift). No real session in this verification has shown one |
| History gap row, from provider history | **here**: `HistoryGapMark` | The replayed gap is an `output` event with the provider's reason as its text and a `provider` reference of kind `agentacp.gap` with no cursor (`internal/provider/history.go`, `obs.GetGap()`). It names no original record, so the row links to none. Go: `TestConsoleHistoryPreservesGapWithoutLinkingAnotherRecord`. Unit: [PrettyHistoryGapTests](../../../Tests/AgentCommanderTests/PrettyHistoryGapTests.swift). The same text without the reference stays a plain line. No real session has shown one |

### Detail lifecycle, from #69

| Item | State | Evidence |
|---|---|---|
| Provider batch end to end | develop | Real: 20 batches, Claude Code 2.1.332, claude-agent-acp 0.109.1 |
| Legacy thought timing | develop (#114) | Real: 882 ms and 626 ms, zero text bytes |
| ACP turn end | develop (#80) | Real: `end_turn`, `cancelled` |
| Retention and refresh | develop (#204, #207, #208) | Fixture, and a real 1,024-byte Read |

### Independent verification

| Item | State | Evidence |
|---|---|---|
| Scroll start, follow and hold | done | Native, synthetic stream |
| PiP failures, expansion, request focus, running TUI | done | Native, Claude ACP 0.109.1 |
| Tab, Shift-Tab, Space, Return, Left, Right, Option-click | done (#105, #107) | Native |
| VoiceOver speech and one-time announcements | open | Computer Use could not attach to VoiceOver |
| Reduce Motion, Increase Contrast | open | None recorded in #72 |
| Real Claude over ACP | done for the rows marked real | Claude Code 2.1.332, claude-agent-acp 0.109.1 |
| Managed Codex over ACP | done for completion only | codex-cli 0.171.0, codex-acp 2.9.0, dedicated profile |

## Provider capability table

Result values follow the plan. **Supplied**: a real session sent it. **Absent capability**: a real session shows the provider never sends it on this path. **Fixture missing**: no real session has checked it, so the item stays open.

| Provider | Field | Result | Session or fixture |
|---|---|---|---|
| Claude ACP (claude-agent-acp 0.109.1, Claude Code 2.1.332) | Tool kind | Supplied | Real Read, `kind=read` |
| Claude ACP | Tool location | Supplied | Real Read, path and line |
| Claude ACP | Diff content | Supplied | Real edit, replayed (#133) |
| Claude ACP | PNG content block | Supplied | Real Read |
| Claude ACP, stock profile | GIF content block | Supplied | Real Read of a disposable GIF, to the typed history and the native Pretty first-frame thumbnail. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| Claude ACP | Terminal content | Absent capability | Real captures hold none, and Commander's client advertises no `terminal` capability |
| Claude ACP | Stop reason `end_turn`, `cancelled` | Supplied | Real runs |
| Claude ACP | Stop reason refusal, limits | Fixture missing | Synthetic only |
| Claude ACP | Request text and choices (ID, label) | Supplied | Real Commander reply and stock Claude plan permission. [Evidence](native-pretty-only.md#real-plan-permission) |
| Claude ACP, stock profile | Permission option kinds | Supplied | The real permission carried allow-once, allow-always and reject-once. Commander forwarded the once-only choices. The native form submitted the exact reject option. [Evidence](native-pretty-only.md#real-plan-permission) |
| Claude ACP, stock profile | Compaction | Supplied | Real `/compact` after reattach produced typed updates and a provider summary in native Pretty. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| Claude ACP, stock profile | Informational notices, incoming session messages, sub-agent updates | Supplied | The enabled stock profile sent all three in a native Agent run. [Evidence](native-pretty-only.md#real-stock-claude-child-activity) |
| Claude ACP, stock profile | Plan from `ExitPlanMode` | Supplied | The native Pretty document showed the proposed heading and two steps, and the actual permission request accepted the exact `reject` option. [Evidence](native-pretty-only.md#native-plan-child-activity-and-gif-on-1e1ed45) |
| Claude ACP | Plan updates (`plan_update`, `plan_removed`) | Supplied to direct ACP client | A real v1 client advertising `plan` received both events for one ID. The control received legacy `plan`. The new events remain unverified through Commander. [Evidence](native-pretty-only.md#focused-prompt-suggestions-on-bf94dec) |
| Claude ACP | Reply resources, elicitation, declined child permission | Fixture missing | Negotiated fixtures only |
| Claude ACP | Suggestions | Absent capability on the pinned Commander path | The pinned SDK cannot advertise `session.promptSuggestions`, which Claude ACP 0.109.1 requires. [Pipeline fixture for chips and fallback](native-pretty-only.md#focused-prompt-suggestions-on-bf94dec) |
| Claude ACP | History gap | Fixture missing | None |
| Claude, older runner | API error, hook signals (`metadata.providerSignal`) | Fixture missing | Go and unit fixtures only. Hook text seen in a real transcript was assistant text, not a typed signal |
| Claude, older runner (Claude Code 2.1.332) | Thought timing | Supplied | Real, two runs |
| Claude, older runner | Thought text | Absent capability | Real, zero bytes in both runs |
| Managed Codex ACP (codex-cli 0.171.0, codex-acp 2.9.0) | `end_turn`, `cancelled`, Commander reply, tool kind, session binding | Supplied | Real, dedicated signed-in profile. Exact reply delivered, a separate request was cancelled by interrupt, and Commander tool calls reported `kind=execute`. [Evidence](native-pretty-only.md#focused-prompt-suggestions-on-bf94dec) |
| Managed Codex ACP | Shell and sub-agents | Absent capability | The managed policy disables them. The run reported its shell unavailable |
| Managed Codex ACP | Every other field above | Fixture missing | Not checked |

The plan's end gate needs no row to read "fixture missing". These rows do, so the gate is not met.

## Test state

The focused tests passed on 2026-11-28 on this shared working tree: 16 tests, the 7 new ones and the 9 existing focused-console ones.

```sh
swift test --filter 'PrettyRequestBlock|FocusedPrettyConsole|requestBlock|aBoundedRegion'
```

Other lanes were editing the tree at the time, and several earlier attempts failed to compile in their files. The run above used the first clean build. The full suite and the suites the plan names were not run:

```sh
swift test --filter 'PrettyRender|PrettyRecords|FocusedPrettyConsole'
```

## Native fixture steps

Use a headless fixture service, not the user's live run. Drive a scripted ACP peer as [focused-pretty.md](../focused-pretty.md) does.

1. **Long permission.** Send one permission request whose text is 200 lines and whose five choices are 300 characters each. Open the worker in Pretty.
2. **Focused worker.** Expect 10 lines of text, then "Show all". Expect every choice in full, wrapped, with the list scrolling inside the block. Press "Show all": the text scrolls inside the block and the link reads "Show less".
3. **Safety.** Before step 2, type a draft in the message box, scroll the transcript up, and note the mode tab and the focused control. After opening, scrolling and closing the block, all four are unchanged.
4. **PiP.** Send the same request from a background run. Expect 6 lines, the same link, and choices in full. Opening it must not make the panel key or move focus.
5. **Reply.** Press the last choice. The peer receives that choice's exact ID, and no other request changes.
6. **Free-form.** Send a question with no choices and 200 lines. Expect the same disclosure above the reply field. A typed draft survives open and close.
7. **Blocked states.** Stop the service, then reconnect a worker's host. The block stays, input is disabled and one line says why.
8. **Short request.** A one-line question shows no link.
9. **Keyboard.** With Keyboard navigation on, Tab reaches the link once. Space, Return, Right and Left work as on a transcript line.
10. Compare the focused worker with [focused-worker.png](../../concepts/focused-worker.png) and the PiP with [attention-pip.png](../../concepts/attention-pip.png), and with the request panels of the [Pretty mockup](../../mockups/pretty-conversation.html).

## Follow-on work outside the Pretty files

1. **Wire the linked block.** In `Organisms.swift`, the wall tile's `PrettyACPConsole(worker:session:density:stories:)` call (near line 188) and the coordinator's (near line 997) each add `linkedRequest:` and `openLinkedRequest:`. Both parameters are stored properties, so the calls set them after `init` or the convenience `init(worker:…)` gains the two arguments. The tile passes `worker.request` and `actions.openRequest`. Check tile height first: at `.compact` the block shows 4 lines of text plus its choices.
2. **Specification text.** `DESIGN.md`, "The frame", needs the block's rule: one disclosure; 10, 4 and 6 closed lines; opened text up to 280, 150 and 132 pt; choices up to 300, 160 and 150 pt; a choice wraps and is never cut. Its component list and [ATOMIC-DESIGN.md](../../system/ATOMIC-DESIGN.md) need `PrettyRequestLayout`, `PrettyBoundedScroll` and `PrettyRequestText`. The parts table also lists the session message as both built and not built; it is built.
3. **Elicitation as a request block.** Done here, without the popover. `CockpitView.elicitationAccess` hands the panel to the focused variant only. `WorkerTile.conversation` passes it to `PrettyACPConsole(inputRequests:)`, which draws `ElicitationRequestArea` after the request block. A worker without a Pretty session draws it after `RequestPrompt`. A wall tile's **Input requests…** opens the worker, then the area. Leaving the worker closes the area (`ElicitationAccess.keptOpen`). When the service is offline, the host is disconnected or the agent is not running, the decisions are disabled with one line (`ElicitationAccess.unavailableReason`). Still open:
   - **No arrival signal.** The area appears only after the owner opens it. The model reads only while it is open, and the service sends no event when a request arrives. Showing a new request by itself needs a service signal: a pending count on the worker, or a console event. Starting a read whenever a worker is focused would add a poll, which this slice may not change.
   - **Native check.** Open a form request and a URL request on a focused ACP worker. Fill a field, scroll the transcript up, then answer. The transcript keeps its top line, the URL asks before it opens, and the reply names the exact worker and request. Repeat with the host disconnected and the service stopped. Compare the area with the request block in [focused-worker.png](../../concepts/focused-worker.png). The wall ([coordinator-wall.png](../../concepts/coordinator-wall.png)) and the PiP ([attention-pip.png](../../concepts/attention-pip.png)) must look as before.

   Design-pattern precheck: only where the card is drawn changed. The read trigger, the scope check, the drafts and the reply path (Request-Reply with the request ID as its Correlation Identifier) are unchanged, so [PATTERN-DECISIONS.md](../../PATTERN-DECISIONS.md) needs no edit.
4. **Permission option kinds.** Go: keep the option's kind on `service.QuestionChoice`. Swift: decode it in `ServiceClient.swift`. The block then orders by kind and adds the "always" line.
5. **Service records** for the network submit line, the ACP sub-agent line, the API error line, hook messages and suggestion texts. Done here; each still needs a real session and a native check (see the inventory).
6. **Renderers in other files:** audio, blob and images other than PNG or GIF (`ResultImages.swift`, `ReplyAttachments.swift`). No real session has sent one. GIF and the roster drill-down are built.
7. **Real sessions** for every "fixture missing" row, managed Codex first.
8. **History gap reference.** The live and replayed paths have Go coverage. `internal/provider/history.go` gives the replayed gap a `provider` reference of kind `agentacp.gap` with no cursor. `HistoryGapMark` accepts exactly `live` or `provider`. A gap in a real provider run is still unverified here.
9. **Native check of the roster drill-down.** Open a `commander_status` result in Pretty, open and close two rows that share a name, and check Tab, Space, Return and VoiceOver on the row.

## Roster drill-down and gap row: design-pattern precheck

- **Behaviour affected:** what an opened run roster draws, which shortened values its notice still names, and how a live or replayed gap line is drawn and grouped. No command, route, store or subscription.
- **Decision record read:** [Pretty conversation](../../PATTERN-DECISIONS.md#pretty-conversation) and [Tool details for the Pretty transcript](../../PATTERN-DECISIONS.md#tool-details-for-the-pretty-transcript).
- **Result:** the drill-down is local view state over the opened record, keyed by the worker's exact ID. The gap is read from its reference alone, as `NoticeMark` reads a notice. Both reuse the existing decisions, so the record needs no edit.
