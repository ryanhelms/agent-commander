# Remaining UI slices: implementation plan

This plan covers issue [#237](https://github.com/ryanhelms/agent-commander/issues/237): the review findings that are still open after the wall, group zoom, assignment sheet and Needs you shipped, plus the approved Quiet rollout, as the user narrowed it on 2026-11-28, the rest of the approved Pretty work, and the user's later direction the same day that Pretty is the only transcript view. It is one issue, one branch and one cumulative draft PR. The acceptance lists track the work and the running-app checks required before merge.

## Decisions taken

The user granted autonomy on design decisions. These are settled for this work; each stays inside what the approved documents allow.

| Decision | Reason |
|---|---|
| Console stays the default theme. Quiet is a third choice in Settings | The default changes only by a separate user decision, rollout step 7. [Quiet theme](../DESIGN.md#quiet-theme-two-speeds-approved-target-not-yet-built) |
| Agent consoles are the visual baseline in every theme, Quiet included: coordinator, worker tile, focused worker, group zoom and PiP. Quiet restyles only the app chrome round them, navigation, standalone pages, Review details and the tray | User direction, 2026-11-28. It supersedes the earlier visual plan for these surfaces. [Quiet theme](../DESIGN.md#quiet-theme-two-speeds-approved-target-not-yet-built) |
| Pretty is the only view of an agent's transcript. The Console and Terminal views, every control that chooses a view, and the standalone Terminal viewer are removed. Source, Provider Session and the operational controls stay | User direction, 2026-11-28: "Pretty view is going to be the only view that terminals use". It supersedes every line in earlier drafts of this plan that kept or froze Console mode or Terminal mode. [Pretty is the only transcript view](../DESIGN.md#pretty-is-the-only-transcript-view) |
| The gallery's All agents and Smart View pages list agent metadata. Open takes you to the existing console | The former colored-header `AgentConsoleCard` prototype has been retired. The directories are preview fixtures |
| Pretty keeps its `PrettyMetrics` sizes (13 pt body) and its own `Palette` and `Term` inks, in all three themes. Its functional work (content, request evidence) uses the existing styling | Same direction. The 14 pt transcript question is closed: not built |
| Needs you is the behavioural reference for every detail view: one open item, "Beside" or "Full" kept per item, a named Back, focus returned to the row | It is merged (#216) and specified. [Layout patterns](../DESIGN.md#4-layout-patterns), [Behaviour](../DESIGN.md#5-behaviour) |
| One link codec over the existing window router. No second router, no new authority | The router is already the one receiver of an open request. [Opening a window page](PATTERN-DECISIONS.md#opening-a-window-page) |
| The tray takes the Quiet type roles only when the person chose Quiet. Its grid, colours and behaviour stay as they are | Rollout step 6 is "the type change only". The wider question of the tray following the theme stays open. [Open work](../DESIGN.md#6-open-work) |
| The phone remote gets behaviour fixes only | The approved Quiet spec names native surfaces. [Remote increment](COMMANDER-NETWORK-INCREMENT-6.md) |
| A terminal well remains only for setup, install and sign-in output. Its size, padding, ground and ANSI colours stay as built | It is a plain log, not an agent's transcript. The well restyle is withdrawn, so the SwiftTerm palette and line-height checks are not needed. [Quiet theme](../DESIGN.md#quiet-theme-two-speeds-approved-target-not-yet-built) |

## Boundaries

- **Not redone.** Adaptive wall (#228), group zoom (#230), assignment sheet and focus (#227), Needs you review (#216), Projects (#95), Plugins (#159, #186), workspace hand-offs (#232) and Pretty source formatting (#236) are baselines. Their geometry, interaction and copy change only where a row in the matrix says so.
- **Not reopened.** API, relay, provider and MCP features. Removing the Console and Terminal views changes what the native app draws and nothing in the CLI, tmux providers, API or MCP. A slice that needs data the service does not expose records the gap and proposes the endpoint before any build. No core workflow in this plan is waived on those grounds.
- **No longer frozen.** Earlier drafts froze Console mode rendering and the provider's bytes in Terminal mode. Slice 4 now removes both views. The [design rules](../.codex/rules/DESIGN.md) still state the freeze; the lead updates that shared rule in the change that removes the views, following the [rule authoring requirements](../.codex/rules/SHARED-RULES.md).
- **Agent consoles keep their production look in all three themes.** Live agent tiles; console frames, title bars, status lines and controls; typography; provider colours; the Pretty transcript. With Quiet chosen they draw as they do in Console on `develop`. The tray already pins the console theme at its root (`MultiplayerPanel(model:theme:)`); the agent consoles do the same, and no component branches on the theme.
- **Agent discovery.** Keep the gallery directories separate from `LiveShell.navigation`. Verify that opening a listed agent lands in its existing console.
- **Unchanged.** Fresh startup, the launch experience, `agentcommander://join` invites, saved mode and layout preferences, and the primary window layout outside the Quiet cosmetics.
- **Tracked elsewhere, linked not duplicated.** Pretty remainder: [#72](https://github.com/ryanhelms/agent-commander/issues/72). Tray: [#19](https://github.com/ryanhelms/agent-commander/issues/19). Harnesses: [#60](https://github.com/ryanhelms/agent-commander/issues/60). Work done here is reported on those issues; no sub-issue and no sub-PR is opened.
- **No new mockups.** Every visual change cites an approved screenshot, the approved restyle mockup or a DESIGN.md section. A change with no approved reference is proposed first, not built. [AGENTS.md](../AGENTS.md)

## Order and ownership

| Step | Slice | Depends on | Frontend (Claude Fable) | Backend (Codex) | QA (Codex, Computer Use) |
|---|---|---|---|---|---|
| A | 1. Baseline matrix and foundations | none | Theme tokens, shell | none | Console and Black glass unchanged |
| B | 2. Routes, selection, Network Approvals | A (step 1 tokens only) | Link codec, detail template, Approvals | Fixture relay states for approvals | Links cold and warm, decisions |
| C | 3. Remaining review findings | B | Agents, Network, People, Teams, setup, in parallel by mode | Fixture data; phone remote scroll (slice 4) can start here | Each page as it lands |
| D | 4. Pretty only, Pretty remainder and Quiet steps 4 and 6 | A, and B for the request block | View removal, Pretty content and request block in existing styling, Review details, tray type | Provider fixture records, shown and omitted; plain, legacy and empty transcript fixtures | Agent consoles in Quiet match production Pretty; no view selector, viewer window or fall-through; old histories readable |
| E | 5. End gate | all | Fix defects sent back | Go and phone checks, CI | Full matrix pass |

- Slices in step C touch different files per mode and run as parallel subagents. `ThemeTokens.swift`, `Templates.swift` and `CommanderWindowRouter.swift` have one owner at a time.
- [Open work](../DESIGN.md#6-open-work) says a separate tray session edits `Sources/AgentCommander/Multiplayer*.swift`. This plan has not verified that claim. Before slice 3 starts, the lead checks open PRs and worktrees for a session that owns those files. If one exists, shared tray components change only by agreement with it. If none exists, the lead owns the files and removes the stale line from DESIGN.md in the same change.
- The integration lead (Codex) owns every commit, the draft PR, merges of `develop` into the branch and the final merge. Frontend agents load the `frontend-design` skill first and do not commit. [AGENTS.md](../AGENTS.md)
- After each slice the lead runs `make reload` in this worktree so the active workspace can demo the branch build. The PR stays a draft until slice 5 passes.
- Before each code change, run the pattern check. Slices 2 and 3 reuse the Command (`CommanderOpenRequest`) and add one Adapter (the link codec); record that in the decision record in the same change. [Design pattern rules](../.codex/rules/DESIGN-PATTERNS.md)

## Slice 1: baseline matrix and foundations

### Surface matrix

"Quiet" means the cosmetic treatment the Quiet table gives that surface, drawn only when Quiet is chosen. "Interaction" means a behaviour change in this plan. A surface marked "Quiet only" gets no behaviour change. "No restyle" means an agent console: it shows Pretty and looks the same in all three themes. A reference screenshot that shows a Console or Terminal view records an earlier build. Use it for frame and layout, not for the transcript view.

**Agents**

| Surface | Source | Shipped baseline | Scope here | Reference |
|---|---|---|---|---|
| Needs you list and review | [NeedsYouPage.swift](../Sources/AgentCommander/NeedsYouPage.swift), [NeedsYouReview.swift](../Sources/AgentCommander/NeedsYouReview.swift) | #216 | Quiet only, on the list and the Review detail. It is the pattern others copy | [attention-queue.png](concepts/attention-queue.png) |
| Runs: wall, coordinator, group zoom | [WallGeometry.swift](../Sources/AgentCommander/WallGeometry.swift), [GroupZoom.swift](../Sources/AgentCommander/GroupZoom.swift), [Templates.swift](../Sources/AgentCommander/Templates.swift) | #228, #230, #227 | No restyle. Pretty only (slice 4). Detail affordance on run and worker facts. No geometry change | [coordinator-wall.png](concepts/coordinator-wall.png) |
| Focused worker | [FocusedPrettyConsole.swift](../Sources/AgentCommander/FocusedPrettyConsole.swift) | Pretty main view | No restyle. Pretty only, with no view switch. Slice 4 request block in existing styling | [focused-worker.png](concepts/focused-worker.png) |
| PiP and side panel | [FloatingAttentionPanel.swift](../Sources/AgentCommander/FloatingAttentionPanel.swift) | Shipped | No restyle. Pretty only. Slice 4 request block in existing styling | [attention-pip.png](concepts/attention-pip.png) |
| Projects and project page | [Projects.swift](../Sources/AgentCommander/Projects.swift), [WorkspacePages.swift](../Sources/AgentCommander/WorkspacePages.swift) | #95 | Interaction: run detail beside or full. New project flow unchanged | [project.png](concepts/project.png) |
| New run | [RunViews.swift](../Sources/AgentCommander/RunViews.swift), [ShellLive.swift](../Sources/AgentCommander/ShellLive.swift) | Shipped | Interaction: draft kept; Quiet form | [start-run.png](concepts/start-run.png) |
| Hosts | [CommanderHostsPage.swift](../Sources/AgentCommander/CommanderHostsPage.swift) | Shipped | Quiet form; recovery states bounded | [hosts.png](concepts/hosts.png) |

**Network and People**

| Surface | Source | Shipped baseline | Scope here | Reference |
|---|---|---|---|---|
| Servers, Add server | [NetworkPagesServers.swift](../Sources/AgentCommander/NetworkPagesServers.swift) | Add server opens the tray's form | Required workflow. Add server opens on the first click from the empty page and from the populated page. It completes, or it shows its error with the draft intact | [Network pages](../DESIGN.md#4-layout-patterns) |
| Directory, Shared and grants | [NetworkPagesSharing.swift](../Sources/AgentCommander/NetworkPagesSharing.swift) | Shipped | Interaction: selection, exact resource links; Quiet tables | same |
| Approvals | `NetworkApprovalTable`, `NetworkApprovalsPage` in [NetworkPagesSharing.swift](../Sources/AgentCommander/NetworkPagesSharing.swift) | Table with inspector | Interaction: first real slice (slice 2) | [attention-queue.png](concepts/attention-queue.png) |
| Hand-offs, Threads, Audit, Fan-out | [NetworkPagesWork.swift](../Sources/AgentCommander/NetworkPagesWork.swift) | Shipped; durable hand-offs #232 | Interaction: exact links, selection return. Workflow unchanged | [Network pages](../DESIGN.md#4-layout-patterns) |
| People | [PeoplePage.swift](../Sources/AgentCommander/PeoplePage.swift) | Shipped | Interaction: one selected inspector | same |

**Teams**

| Surface | Source | Shipped baseline | Scope here | Reference |
|---|---|---|---|---|
| Workspace: Board, Integration, Claims | [TeamsPagesWorkspace.swift](../Sources/AgentCommander/TeamsPagesWorkspace.swift) | Shipped | Interaction: one inspector; Quiet board cards | [Teams pages](../DESIGN.md#4-layout-patterns) |
| Workspace: Combined view | same | Full-width table | Interaction: explicit target links on each row | same |
| Groups, Hosts, Directory | [TeamsPagesTools.swift](../Sources/AgentCommander/TeamsPagesTools.swift) | Shipped | Interaction: one inspector; stale search and retry | same |
| Knowledge | same | Shipped | Interaction: actions name the exact version | same |
| Admin, listed for an admin only, with policy, membership requests, and the Members and devices inspector | same, [MultiplayerMembershipRequests.swift](../Sources/AgentCommander/MultiplayerMembershipRequests.swift) | Shipped, with Suspend for a member and Revoke for a device | Interaction: sections load and fail independently. Suspend and Revoke keep their named confirmations | same |

**Other modes and surfaces**

| Surface | Source | Shipped baseline | Scope here | Reference |
|---|---|---|---|---|
| Harnesses, with the places Needs sign-in (listed only while a harness needs it), Installed and Available | [HarnessesPage.swift](../Sources/AgentCommander/HarnessesPage.swift), [Harnesses.swift](../Sources/AgentCommander/Harnesses.swift) | Shipped, with open work in #60 | Quiet form and a bounded recovery sheet on each of the three places. No capability change | [Harnesses API](HARNESSES.md) |
| Plugins, with the places Problems and Installed and the MQTT panel | [PluginsPage.swift](../Sources/AgentCommander/PluginsPage.swift), [Plugins.swift](../Sources/AgentCommander/Plugins.swift), [MQTTPanel.swift](../Sources/AgentCommander/MQTTPanel.swift) | #159, #186 | Quiet only, on each of the three places | [Plugins API](PLUGINS.md) |
| Settings | `PreferencesPage` in [SetupPages.swift](../Sources/AgentCommander/SetupPages.swift), [SingleInstanceSettings.swift](../Sources/AgentCommander/SingleInstanceSettings.swift) | Two theme cards | Third theme card; section navigation | [preferences.png](concepts/preferences.png) |
| Setup and recovery | [SetupPages.swift](../Sources/AgentCommander/SetupPages.swift) | Shipped | Quiet form; bounded recovery. Confirm in this slice which pages are live and which are gallery fixtures | [first-run.png](concepts/first-run.png), [recovery.png](concepts/recovery.png) |
| Terminal view on a console, and the standalone Terminal viewer | [NativeTerminalWell.swift](../Sources/AgentCommander/NativeTerminalWell.swift), [NativeTerminalComponents.swift](../Sources/AgentCommander/NativeTerminalComponents.swift) | Shipped | Removed in slice 4 | [Pretty is the only transcript view](../DESIGN.md#pretty-is-the-only-transcript-view) |
| Console view and the view controls | [ConsoleDisplay.swift](../Sources/AgentCommander/ConsoleDisplay.swift) | Shipped | Removed in slice 4. Source, Provider Session and the accent stay on the title-bar button | same |
| Setup, install and sign-in well | [HarnessTerminal.swift](../Sources/AgentCommander/HarnessTerminal.swift) | Shipped | No restyle. A plain log, as built | [Quiet theme](../DESIGN.md#quiet-theme-two-speeds-approved-target-not-yet-built) |
| Tray | [MultiplayerPanel.swift](../Sources/AgentCommander/MultiplayerPanel.swift), [MultiplayerTray.swift](../Sources/AgentCommander/MultiplayerTray.swift) | Triage tray | Quiet type only, plus the audited triage fixes in slice 4 | [Triage tray plan](MAIN-WINDOW-INCREMENT-6-PLAN.md) |
| Tray Remote band, with the pairing code and this Mac's paired phones and tablets | [MultiplayerRemote.swift](../Sources/AgentCommander/MultiplayerRemote.swift) | Shipped in the tray | Stays in the tray. Quiet type only, and slice 4 tests its controls there | same |
| Phone remote | [remote/index.html](../multiplayer/internal/device/remote/index.html), [remote.go](../multiplayer/internal/device/remote.go) | Shipped | Interaction: return scroll and triage navigation only | [Remote increment](COMMANDER-NETWORK-INCREMENT-6.md) |

### Foundations

1. **Quiet step 1.** Add the third `ThemeID` with the approved values. Add `tertiary` and the lamp-with-body-type status mark to all three themes. Mirror the values in [tokens.json](system/tokens.json). No view changes. [ThemeTokens.swift](../Sources/AgentCommander/ThemeTokens.swift)
2. **Measure before building views.** The contrast of the new inks is unmeasured. Measure `foreground`, `secondary`, `tertiary` and `live` on `window`, `panel` and `well`, and adjust any that fail before step 2.
3. **Find theme branches.** List every view that tests which theme is active. A component reads a role and never branches; fix or record each one.
4. **Settings.** Add the Quiet choice card beside the two existing ones. The stored key stays `appearance.theme`; a missing or unknown value still resolves to Console.
5. **Quiet step 2, shell first.** Mode rail, sidebar, page header and tabs, per the "By surface" table. [ShellModeRail.swift](../Sources/AgentCommander/ShellModeRail.swift), [ShellTemplate.swift](../Sources/AgentCommander/ShellTemplate.swift), [ShellMolecules.swift](../Sources/AgentCommander/ShellMolecules.swift)
6. **Pretty constraints, restated for every later slice.** Slices 1 to 3 do not touch the Console or Terminal views; slice 4 removes them. No slice restyles them first. Pretty keeps its rules, its 13 pt body and its own inks in every theme. No agent console takes a Quiet value: tile, frame, title bar, status line, controls, type and provider colours stay as on `develop`.

### Acceptance

- [ ] The matrix above is checked against the running navigation that `LiveShell.navigation` builds. Every place has a row, and live pages are told apart from gallery fixtures. The check names each place in `NetworkPlace`, `TeamsPlace`, `TeamsBand` and `PluginPlace`, the three Harnesses places, and the Members and devices inspector in Teams Admin. It confirms that `AllAgentsPage` is reachable only from the design previews.
- [ ] `ThemeID` has three cases; every role, `tertiary` included, has a value in all three themes and in `tokens.json`. `ThemeTests` passes.
- [ ] Measured contrast for each new ink is recorded in the PR, with any adjusted value written back to DESIGN.md.
- [ ] Captures of Console and Black glass before and after are identical for the shell, one Network page, one Teams page and the wall. `ThemeRenderTests` and `ShellRenderTests` pass.
- [ ] A fresh launch with no stored preference opens in Console, in the same place and layout as on `develop`.
- [ ] Choosing Quiet restyles the mode rail, sidebar, page header and tabs and nothing else yet. Hot counts, ⌘ numbers and VoiceOver markers are unchanged.
- [ ] With Quiet chosen, captures of the coordinator, a worker tile, the focused worker, group zoom and the PiP, each in Pretty, are identical to their Console-theme captures on `develop`. This check is repeated after every later slice.
- [ ] The Quiet subsection of DESIGN.md no longer says "not yet built" for the parts built, in the same commit.

## Slice 2: routes, selection and Network Approvals

### Shared mechanics

Build these from the window router and the Needs you review. Add nothing that either already does.

1. **A typed destination.** Extend `CommanderOpenRequest` only where a place has no item case today. Every Network and Teams destination carries its server ID, and the link resolves against the identity this Mac already holds on that server. Source keys Network and Teams items by server and ID (`TeamsKey`), so the grammar has no account key. An account key is added only if slice 2 confirms in source that one Mac can hold more than one identity on a server. [CommanderWindowRouter.swift](../Sources/AgentCommander/CommanderWindowRouter.swift)
2. **One link codec.** An Adapter beside `NeedsYouRequestLink` that turns an `agentcommander://` address into a `CommanderOpenRequest` and back. The canonical example is `agentcommander://network/approvals?server=<id>&approval=<id>`. This grammar is settled here and written into DESIGN.md in this slice. [NeedsYouRequestLink.swift](../Sources/AgentCommander/NeedsYouRequestLink.swift)
   - The host names the mode and the path names one place. Both come from an allowlist built from the places in the surface matrix.
   - The query holds only the keys its place declares. Those are `server`, the item's own ID key and, where the place has one, a band or a version.
   - Each value is percent-encoded once as a URL component when the link is written and decoded once when it is read.
   - The codec rejects the whole address for any of these forms. An unknown mode or place. An extra path segment. An unknown key, a duplicate key or a key its place does not declare. A missing or empty required value. Malformed percent-encoding. User info, a port or a fragment.
   - A rejected address opens nothing and changes nothing.
   - The existing `needs-you`, `run`, `project` and `join` addresses keep their grammar and behaviour.
3. **A link only navigates.** It never answers, starts, stops, grants or changes the service or server in use. No address carries a credential, a token, a permission, a decision or an answer, and the codec declares no key for one. A link is checked against what the network lists for the signed-in person. A target the person cannot see behaves exactly as a missing one, and nothing about it is shown.
4. **Cold, warm and unavailable.** Warm: the window comes forward on the place with the item open. Cold: the link waits for the window and the first read. Unavailable: the place opens alone with a load note that names what was asked for. Reuse the "Looking", then "Not found" sequence and its timing from Needs you; a target listed later still opens. [Behaviour](../DESIGN.md#5-behaviour)
5. **A detail template.** One selected item per page, held in the window's own state. "Beside" or "Full" is chosen per item and kept for that item. Below the width where both fit, the full view shows and the choice is left out. Back names where it returns. Promote the Needs you layout to a shared template rather than copying it. [Templates.swift](../Sources/AgentCommander/Templates.swift), [NeedsYouReviewModel.swift](../Sources/AgentCommander/NeedsYouReviewModel.swift)
6. **Selection, scroll and focus.** The list never scrolls away under an open item. Closing returns keyboard focus and VoiceOver to the row. When the row has left, the outcome stays readable until the detail is closed, then focus goes to the first row. A passive update never moves the keyboard. Reuse `NeedsYouRowReturn`.
7. **Copy link.** The detail and the row's context menu write the item's link, with words from `landingCrumbs`.

### Network Approvals

The first page on the template. Keep `NetworkApprovalTable` and `NetworkApprovalsPage`; change their composition, not their actions.

- A row's one action is Review. It opens the approval beside the table, or full, using the request block the Needs you review draws for a network approval.
- Approve and Deny are the same shared actions the row and Needs you use, through `NetworkAnswerQueue`. No second path to the relay.
- Before an answer is sent, the page reads the approval again from the live list. One that is answered, expired, withdrawn or no longer the person's to answer is not sent, and the detail says which.
- While an answer for this approval is in flight its controls are off; a second press cannot send a second decision. The held outcome (Approved, Denied) shows in place of the verbs for the network's own hold.
- The grant sheet opened from Review stays the existing bounded sheet, and returning from it shows the same approval.

### Acceptance

- [ ] A link to an approval opens it on a warm start and on a cold start, on the named server, without moving the tray's route.
- [ ] A link to an approval that is gone, on a server the person has left, or with a malformed ID opens the Approvals place (or nothing, for a malformed address) with the stated note, and reveals nothing about the target.
- [ ] No link in any state sends an answer, opens a form with a pre-filled decision, or changes the server in use. `CommanderWindowRouterTests` and new codec tests cover every destination.
- [ ] Codec tests cover every rejected form in the grammar, and each one opens nothing. An address with a credential, permission, decision or answer key is rejected as an unknown key.
- [ ] `agentcommander://join`, `needs-you`, `run` and `project` links behave as on `develop`. `NeedsYouRequestLinkTests` passes unchanged.
- [ ] Cross-run routes are verified in the running app. A link, a Needs you row and a tray row that target a run, worker or request outside the open run each open the right run. The wall, split, group zoom and assignment sheet behave as on `develop`, and this slice changes none of their code.
- [ ] Approvals shows the review beside the table at 1280 × 800 and as the full view at 800 × 540, with the choice kept per approval.
- [ ] Close, the named Back and Escape return focus to the same row; Space reopens it. `NeedsYouReviewFocusTests` still passes, and equivalent tests cover Approvals.
- [ ] Fixture states verified in the running app: waiting, success, expired, relay error, unauthorized, and answered elsewhere. Two fast presses send one answer.
- [ ] The rendered page is compared with [attention-queue.png](concepts/attention-queue.png) for structure (list, hairline, request, footer actions) and differences that matter are recorded.
- [ ] DESIGN.md "Linked from outside" and the decision record describe the codec, in the same change.

## Slice 3: remaining review findings

Each item applies the slice 2 template and links. Where a page already shows a collection beside an inspector, the work is selection, focus return, the presentation choice and the link; the organism in the inspector is reused as it is.

### Agents, Runs and Projects

- A run's and a worker's facts (provider session, source, record fields, ownership) open as a detail beside the list or full, on the project page and the runs list. On the wall they stay behind the existing affordances: tile controls, the source inspector, the provider-session panel and the assignment sheet.
- The wall, the split, group zoom and the assignment sheet keep their geometry, keys and focus rules. The only wall change is the request block from slice 4, drawn in the tile's existing styling.
- The new project workflow and "Open folder…" are unchanged.

### Network

- Servers. The populated page selects a server into the inspector. The empty page states that no server is added and offers Add server as its one action. Add server is a required workflow. Its first click opens the existing bounded form from the empty page and from the populated page. The form may be the sheet either host already presents, the page's or the tray's, as long as it opens from both states. The flow then adds the server, or it shows the error with the draft intact so the person can correct it and retry. [MultiplayerServers.swift](../Sources/AgentCommander/MultiplayerServers.swift), [MultiplayerTailnet.swift](../Sources/AgentCommander/MultiplayerTailnet.swift)
- Directory, Shared, Hand-offs, Threads, Audit and Fan-out: exact links to a hand-off, thread, fan-out, grant and audited resource; selection and focus return; denser rows only by the Quiet table rules, with columns and row height kept.
- Every answer, revoke and apply keeps its current workflow, confirmation and authorization.

### People and Teams

- One selected inspector per page: choosing a row replaces the inspector's content, and a form in the inspector belongs to the selected row.
- Knowledge: Share, Delete and every other action name and act on the exact version shown. A version that changed since it was read is read again before the action, and the confirmation names it.
- Access and Combined view: each row links to its explicit target (the grant, the card, the claim, the workspace) by server and ID.
- Admin: policy, membership requests and each other section read, fail and retry by themselves. One section's error does not blank another.
- Directory search: a result set is tied to its query. A late answer for an older query is dropped; a failed search shows a load note with Retry and keeps the last good results marked stale.

### Bounded setup

Native sheets and inspector forms with a fixed width, a height limit and their own scroll, as `CoordinatorAssignmentSheet` and `HarnessSessionSheet` are drawn. Capabilities stay as they are.

- New run keeps its draft when the person leaves and returns in the same launch.
- Invite and Share use their existing forms, bounded. [MultiplayerSocialViews.swift](../Sources/AgentCommander/MultiplayerSocialViews.swift), [MultiplayerShareViews.swift](../Sources/AgentCommander/MultiplayerShareViews.swift)
- Hosts and Harnesses recovery (connect failed, sign-in needed, install failed) reads as two sentences with one next action, and install or sign-in output sits in a terminal well. [Local Claude recovery plan](LOCAL-CLAUDE-RECOVERY-PLAN.md)
- Settings gets section navigation over the existing stacked sections. Plugins gets styling only.
- Quiet step 3 lands with these pages: tables, board, claims, Hosts, Harnesses and setup forms.

### Acceptance

- [ ] Every "Interaction" row in the matrix has: one selection, the per-item presentation choice where the page has a detail, a named Back, and focus returned to the row.
- [ ] A link exists and round-trips for: run, project, approval, hand-off, thread, fan-out, grant, audited resource, workspace with band and card, group, host, knowledge item and version, and person. Each has a cold, warm and unavailable test.
- [ ] Servers shows a stated empty state and a populated state. From each, the first click on Add server opens the form. The flow ends with the server added, or with its error shown and the draft intact. Both endings are verified in the running app from both states.
- [ ] A Knowledge action taken after the item changed acts on the version the confirmation names, verified against a fixture that changes mid-flow.
- [ ] An Admin section's failure leaves the other sections usable; a stale directory answer never replaces a newer one.
- [ ] The wall, split, group zoom and assignment sheet pass `WallRenderTests`, `GroupZoomTests`, `CoordinatorAssignmentFocusTests` and `CoordinatorAssignmentTests` unchanged.
- [ ] Every Network and Teams page still fits 1280 × 800, and Teams fits 1440 × 900. `NetworkFitTests`, `NetworkRenderTests` and `TeamsRenderTests` pass.
- [ ] Every delete, remove, release, suspend and revoke still waits for a confirmation that names its target.

## Slice 4: Pretty only, Pretty remainder, Quiet steps 4 and 6, tray and phone

### Pretty is the only transcript view

The rule is in [DESIGN.md](../DESIGN.md#pretty-is-the-only-transcript-view). This is the build order. It runs before the rest of slice 4, so the request block and new Pretty content are built once, for one view.

1. **Pattern check first.** The view choice is launch-scoped presentation state in `ConsoleModeStore`. Removing it is a deletion, not a new pattern. Record the removal in the [decision record](PATTERN-DECISIONS.md) in the same change, and keep the store's other state (which lines are open).
2. **Close the gaps in Pretty before removing anything.** For a console with no provider session, confirm on fixtures that Pretty shows plain and legacy text as "Unformatted output", shows its empty state with nothing to draw, and drops no text the Console view showed. Fix any gap in Pretty, in its existing styling.
3. **Remove the fall-through.** A console never switches from Pretty to another renderer.
4. **Remove the choices.** The toolbar "Display" menu, the "Display — This Console" items and "Follow All Consoles" in the title-bar menu and the action list, the override state, and any Settings entry. The title-bar button keeps the accent, Source and Provider Session, and its accessibility name stops saying "Display mode".
5. **Remove the Terminal view and the viewer window.** The inline Terminal slot on the coordinator, wall, focused worker and PiP, the standalone viewer and the actions that open it. Keep the setup, install and sign-in well.
6. **Remove the Console view's rows** once nothing draws them. Keep any value or parser Pretty also reads.
7. **Cover every surface.** Coordinator, wall tile (local and remote), opened group, focused worker, PiP (in-window and floating), the inspectors and Review details that show a transcript, and a recorded or reopened session.
8. **Update the documents in the same change.** DESIGN.md (drop "not yet built" from the section, and correct the sentences that describe Console or Terminal mode as current), [ATOMIC-DESIGN.md](system/ATOMIC-DESIGN.md), the [design rules](../.codex/rules/DESIGN.md) and the file list in `ThemeTests`.

Out of scope: the Go service, the relay, `agentctl`, tmux providers and the phone remote's own page. A preview launch argument that names a removed view is deleted or ignored, and the lead says which in the PR.

**Acceptance, checked in the running app in all three themes:**

- [ ] **No selector.** No control chooses a transcript view: not in the toolbar, a title bar, an action list, a context menu, the menu bar or Settings. VoiceOver finds no "Display mode" control.
- [ ] **No alternate window.** No action opens an agent's transcript in a standalone Terminal viewer, and no such window is restored from a previous launch.
- [ ] **No fall-through.** On each surface in step 7, a fixture with only plain text, one with a legacy history and one with nothing each stay in Pretty. Plain text reads as "Unformatted output"; the empty one shows Pretty's empty state.
- [ ] **Old histories read.** A session recorded before this change opens with every prompt, reply and output line readable. The text is compared with the same session's Console view on `develop`, and nothing is missing.
- [ ] **Source and Provider Session reachable.** From the coordinator and from a worker, the source inspector, a line's Source and record fields, and Provider Session open by pointer and by keyboard.
- [ ] **Controls reachable.** Reply, the request form, the message box, stop, take and hand back input, the assignment button, the accent choice and the worker's action list work as on `develop`.
- [ ] **Plain logs only outside transcripts.** A terminal well appears for setup, install and sign-in output and nowhere else. No agent console shows one.
- [ ] **Providers unchanged.** A Claude Code worker and a Codex worker start, run in tmux, take a reply and stop as on `develop`. `make test` passes with no Go change from this step.
- [ ] **Pretty unchanged.** Captures of the coordinator, wall tile, focused worker and PiP in Pretty match their Pretty captures from `develop`: frame, title bar, status line, type and inks.
- [ ] **Console theme is still the default.** A fresh launch with no stored preference opens in it.

### Pretty and request context

All Pretty work here is the scope of [#72](https://github.com/ryanhelms/agent-commander/issues/72), done on this branch and reported there. No parallel implementation.

**Reconciliation checklist for #72.** Before any Pretty code, the lead reads #72 and its approved spec and gives every approved item one row. Each row says built on `develop`, built here, or absent from the provider. The items below are the minimum, and any approved item in #72 that they miss gets a row too.

- [ ] Tool call wells and result wells
- [ ] Named IDs, shown exactly
- [ ] Truncation, checked property by property
- [ ] Lifecycle states and queue details
- [ ] Provider verification of each item, for each provider
- [ ] Accessibility, covering VoiceOver labels and order, keyboard reach, Reduce Motion and Increase Contrast
- [ ] A real Claude session over ACP
- [ ] A managed Codex session over ACP
- [ ] Each remaining part named below

- **Remaining parts.** The network submit's background line and ACP `subagent_update`; the ACP edge cases (terminal content, the other content blocks, permission option kinds, the elicitation restyle, session message, suggestion chips, gap row); "You chose: …" under an answered question; the API error line; hook message lines; Approve and Reject on the plan document. [Pretty transcript](../DESIGN.md#pretty-transcript), [spec](mockups/pretty-conversation.md), [edge cases](mockups/pretty-conversation-edge-cases.md)
- **One request block.** The coordinator, focused worker, wall tile and PiP draw the same request block, sized by role, in the type, inks and corners those consoles already use. It has one disclosure: closed shows the question and the choices; open shows the full evidence. Long evidence scrolls inside the block; a long choice wraps and is never cut.
- **Safety.** Opening, closing or scrolling a request never moves keyboard focus, never scrolls the transcript under it, and never loses a draft. `WorkerInputRoute` still decides who answers.
- **Provider data.** For each provider, record which fields it supplies (evidence, choices, option kinds, terminal content, sub-agent updates). Each field gets one of three results. Supplied means a real session sent it and the part is built. Absent capability means a real Claude ACP or managed Codex ACP session, with the provider version named, shows that the provider never sends it, and the fallback is drawn in place of a guess. Fixture missing means nobody has checked yet. That result leaves the item open, blocks the end gate and is never recorded as an absent capability. Fixtures cover the supplied case and the absent case for each field.
- **Renderer.** Pretty gains content only: no change to its type, inks, spacing or frame. Nothing is built for the Console or Terminal view, which the step above removes.

### Quiet rollout

| Step | Surfaces | Check |
|---|---|---|
| 4 | Needs you list and Review detail, and the other Review details. No agent console | Wall, group zoom, focused worker and PiP in Quiet identical to their Console captures |
| 5 | Withdrawn: the Terminal well is not restyled | Every agent console shows Pretty with no view selector in all three themes. The setup, install and sign-in well looks as on `develop` |
| 6 | Tray: type only | Tray grid, colours and behaviour identical |

On the surfaces Quiet reaches, existing controls are restyled; none is added, removed or moved. Step 7 (the default theme) is the user's and is out of scope.

### Tray

- **Quiet styling:** the type change only, drawn when Quiet is chosen. `MultiplayerTrayThemeTests` covers both states.
- **Audited triage:** only what the review found: a triage row opens its exact window page through `CommanderOpenRequest`, and the label comes from `landingCrumbs`. Where this overlaps [#19](https://github.com/ryanhelms/agent-commander/issues/19), the fix is made once here and noted there.
- **Paired phones and tablets.** Teams Admin lists a relay's members and devices, with Suspend and Revoke. This Mac's own paired phones stay in the tray's Remote band (`MultiplayerRemoteBand`), and no window page duplicates them. Slice 4 tests the band's switch, pairing code, Rename and Revoke in the running app in all three themes.
- **No new tray policy:** what stays in the tray and what opens the window is as the triage tray plan decided. [Triage tray plan](MAIN-WINDOW-INCREMENT-6-PLAN.md)

### Phone remote

- Returning from a detail view restores the list's scroll position; today every view change scrolls to the top. An approval answered on the phone keeps its place with its outcome.
- Where the page cannot know the earlier position (a reload, a new session), it opens at the top. No native theme port, no shell redesign, no new view. [remote/index.html](../multiplayer/internal/device/remote/index.html)

### Acceptance

- [ ] Every row of the #72 reconciliation checklist is closed, and #72 lists the result of each. An item is built from its spec section, or it is recorded as an absent provider capability with the real session that showed it. No item is closed on a missing fixture.
- [ ] The tray's Remote band turns on, pairs a phone, renames it and revokes it as on `develop`. In Teams Admin, Suspend and Revoke still wait for their named confirmations.
- [ ] The request block is one component in the coordinator, focused worker, tile and PiP. A fixture with 200 lines of evidence and a 300-character choice is fully readable in each.
- [ ] With a draft typed and the transcript scrolled, a request arriving, opening and closing leaves the draft, the scroll position and keyboard focus as they were.
- [ ] A provider capability table is in the PR. Its columns are provider, field, result (supplied, absent capability or fixture missing) and fixture name. Real Claude ACP and managed Codex ACP sessions back every row, and no row reads fixture missing. `PrettyRenderTests`, `PrettyRecordsTests` and `FocusedPrettyConsoleTests` pass.
- [ ] The Pretty-only acceptance list above passes. Tests for the removed views and the viewer window are removed with them, and the PR lists each one.
- [ ] In Quiet, the coordinator, a worker tile, the focused worker, group zoom and the PiP match their Pretty captures in the Console theme from `develop`, apart from the new request block, the new Pretty content and the removed view choices. Frames, title bars, status lines, controls, type and provider colours are identical. The wall and PiP are also compared with [coordinator-wall.png](concepts/coordinator-wall.png) and [attention-pip.png](concepts/attention-pip.png).
- [ ] The request block and new Pretty content use only type, inks and corners already in those consoles. The diff adds no Quiet role to a console or a tile.
- [ ] Verify the All agents and Smart View gallery directories show metadata and open the existing console. Verify the live navigation and console appearances against the production baseline.
- [ ] The tray in Console is pixel-identical to `develop`; in Quiet only type differs.
- [ ] On the phone, Back from a watched worker and from an approval returns to the same scroll position. `go test ./...` in `multiplayer` passes, with a test for the remote page's behaviour where `remote_test.go` can reach it.

## Slice 5: end gate

No view is called done from this plan, a preview or a render test alone. Each is verified in the built app from this branch.

### What is checked for every "Interaction", "Quiet" and "No restyle" row

| Dimension | Values |
|---|---|
| Window size | 800 × 540 (least), 1280 × 800 (default), 1600 × 1000 (wide) |
| Theme | Console, Black glass, Quiet |
| Data state | Empty, loading, error, stale, pending, completed; reconnecting where the surface has a connection |
| Content | Large content, a long choice, a long name, many rows |
| Access | Allowed, unauthorized, signed out, target gone |
| Accessibility | VoiceOver labels and order, full keyboard navigation, Reduce Motion, Reduce Transparency, Increase Contrast |

### Evidence

- True local app fixtures: `--design-preview <state>` launches and the relay fixtures under [Tests/Fixtures](../Tests/Fixtures/commander-relay-fixture.py). Live relay and provider runs where a fixture cannot show the state.
- For each visual change: a before capture from `develop`, an after capture, the approved reference beside them, and the tokens used. Stored under [design/verification](verification/README.md) with a manifest.
- QA is independent: Codex drives the running app through Computer Use, reports which windows it drove, and restores any system setting it changed. Visual defects go back to the frontend agent. [AGENTS.md](../AGENTS.md)
- DESIGN.md, [ATOMIC-DESIGN.md](system/ATOMIC-DESIGN.md) and the [decision record](PATTERN-DECISIONS.md) are updated in the commits that change a component, token, motion or decision.

### Final checks, in order

1. `make test-native` (Swift), `make test` (Go service and relay), and the phone remote checks. [Makefile](../Makefile)
2. Merge the latest `develop` into the branch; rerun step 1.
3. CI green on the draft PR. [build.yml](../.github/workflows/build.yml)
4. `make reload` in this worktree, with `SERVICE=1` or `RELAY=1` if Go changed, and a full QA pass on that build.
5. Mark the PR ready. One merge into `develop`, by the coordinator, after every covered view passes. No covered view and no core workflow is waived.

### Acceptance

- [ ] Every row of the surface matrix has captures and a recorded result for each dimension that applies to it, or a stated reason a dimension does not apply.
- [ ] Console and Black glass captures match `develop` on every surface that got only Quiet work.
- [ ] Every "No restyle" row matches its `develop` Pretty capture in all three themes, apart from the request block and Pretty content added in slice 4 and the view choices removed there.
- [ ] No view selector, alternate transcript window or fall-through exists anywhere in the built app.
- [ ] A fresh launch, a launch from each link kind and a launch from an invite behave as specified.
- [ ] Every fallback taken (an absent provider capability) is listed in the PR with its reason. No fallback stands in for a core workflow, and Add server completes as slice 3 requires.
- [ ] Work done toward #72, #19 and #60 is reported on those issues; no duplicate issue or sub-PR exists.
- [ ] All five issue acceptance criteria on #237 are checked, and the PR is merged once.

## Sources

- [Design specification](../DESIGN.md), with [Pretty is the only transcript view](../DESIGN.md#pretty-is-the-only-transcript-view), [Quiet theme](../DESIGN.md#quiet-theme-two-speeds-approved-target-not-yet-built), [Pretty transcript](../DESIGN.md#pretty-transcript), [Layout patterns](../DESIGN.md#4-layout-patterns) and [Behaviour](../DESIGN.md#5-behaviour)
- [Design rules](../.codex/rules/DESIGN.md), [design pattern rules](../.codex/rules/DESIGN-PATTERNS.md), [AGENTS.md](../AGENTS.md)
- [Component map](system/ATOMIC-DESIGN.md), [tokens](system/tokens.json), [decision record](PATTERN-DECISIONS.md)
- [Original concepts](concepts/index.html): [attention queue](concepts/attention-queue.png), [coordinator wall](concepts/coordinator-wall.png), [PiP](concepts/attention-pip.png), [focused worker](concepts/focused-worker.png)
- [App restyle proposal](mockups/app-restyle.md) and [mockup](mockups/app-restyle.html); [Pretty spec](mockups/pretty-conversation.md) and [mockup](mockups/pretty-conversation.html)
- Earlier plans: [main window redesign](MAIN-WINDOW-REDESIGN-PLAN.md), [triage tray](MAIN-WINDOW-INCREMENT-6-PLAN.md), [MVP](../MVP-PLAN.md)
