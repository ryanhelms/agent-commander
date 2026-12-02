# Agent Commander app pattern decisions

This chapter is part of the [canonical pattern decision record](../PATTERN-DECISIONS.md). Record app-specific decisions here. Shared and service decisions live in the main record.

Follow the [shared pattern rules](../../.codex/rules/DESIGN-PATTERNS.md) when adding or changing a decision. The app owns its [kernel owner map](../../internal/kernelcheck/owners.app.txt) and [allow-list](../../internal/kernelcheck/allowlist.app.txt). The service owns the generated Swift exemption.

## Phase 5 shared vocabulary

The native shell and declarative page renderer share direct, theme-resolved components for status lamps, avatars, bands, fields, and output wells. The `Theme` prefix distinguishes this vocabulary from existing cockpit components that draw differently. Each component retains its dimensions, accessibility labels, and focus behavior. Network-specific row actions stay in the Network feature.

The kernel also owns the existing JSON value, event framing and retry timing, declarative settings validation, and bounded display text. Feature owners continue to supply their own projection data, routes, decisions, and event subscriptions. A direct call to the shared type or function is sufficient for these responsibilities. [Phase 5 plan](https://github.com/ryanhelms/agent-commander/pull/372) · [Baseline captures and keyboard observations](../verification/phase5-baseline/README.md)

## Phase 5 window sessions

The cockpit window keeps one session registry for its lifetime. Each system plugin supplies its own session through the composition root, where the window also registers page builders. The shell reads page builders by contributed page ID and carries navigation input under plugin IDs. The result keeps the existing window, routes, and third-party page renderer.

The Agents session owns selected-run restoration and the active run or project link lookup. It reuses the existing `selectedRun` preference and cancels lookup on a newer link or window close. A service generation change drops the previous catalog response so the lookup can continue against the selected host. Inbox polling remains owner-local and visibility-scoped. Scene and toolbar extraction, overlay focus, and visual wall changes follow in their own items.

## Phase 5 scene and surface composition

The static scene list gathers the cockpit, Settings, and menu bar scenes in their existing order. The system plugins receive application launch and external links through the shared registry. Single-instance admission remains a shell startup policy.

Window sessions supply their toolbar items, readouts, environment values, and sheet slots. The shared window places them using its existing chrome. A sheet slot specifies its attach order because plugin registration order differs from the established order for competing sheets. Readouts preserve their separate positions in the native title bar and the combined strip in drawn chrome. The Network session retains the server, hosting, and presence controls and their existing visibility rules.

A contributed sheet can bind dismissal to its own presentation identity. Harnesses captures the original session and endpoint-scoped action, then handles dismissal through the lifecycle of that sheet’s content. A delayed callback for one presentation cannot end another service’s session. Plugins keep slot dismissal. The contribution tests exercise both paths. [Surface host](../../Sources/AgentCommander/ShellWindowSurfaces.swift) · [Harnesses sheet](../../Sources/AgentCommander/HarnessSystemPlugin.swift) · [Contribution tests](../../Tests/AgentCommanderTests/WindowSurfaceTests.swift)

## Phase 5 workspace overlays and keyboard focus

The workspace window owns one keyboard focus target. Feature scopes address a target by plugin and key. The window remembers where to return focus separately from the control currently receiving it. A reply inside a pane returns to that pane. Replies in the drawer or stack use the previous workspace target, which can be a remote tile. The floating request panel is a separate native window and owns its own keyboard focus.

The Needs You page binds the same window target. Its rows and its review's free-form reply field each use a scope of their own, keyed by the full request ID, so neither is read as a workspace reply. The list still decides when a closed review returns the keyboard to a row. It drops a waiting return when the page leaves, because the window's target outlives the page. VoiceOver focus stays the list's and the review's own state. A page drawn alone in a preview, render or test gets a `WindowFocusHolder`; the live shell always hands its target down. Source: `NeedsYouPage.swift`, `NeedsYouReview.swift`, `ShellWindowFocus.swift`. Test: `NeedsYouReviewFocusTests`. Status: implemented, native walkthrough pending.

Needs You supplies the drawer, in-window stack, and floating companion. The workspace template places the side and floating overlays in its existing slots, including their sizing and ordering. The window shell starts the companion once per live window. Production keyboard and visual comparison is tracked against the Phase 5 baseline.

## Phase 5 window service ownership

One `ServiceConnection` keeps the selected endpoint and service generation for a cockpit window. The action and read clients share that endpoint so waiting for one stream does not delay another request. A disconnect keeps the visible snapshot. Reconnecting starts new subscriptions. Switching endpoints also clears data owned by the previous service and fences its in-flight results.

Agents owns run and worker models, selection, and run operations. Needs You owns request handling. Harnesses and Plugins own their feeds. The composition root assembles these stores and passes a presentation snapshot and ID-addressed intents to the window. The shared transport keeps its routes and wire formats, and the native-session binding remains a shared value used by the console and request surfaces.

The composition root builds the Hosts context on each read from the Hosts model and the connection state (plugin platform item 5.11, implemented in `CommanderWindowServices.swift`). `CommanderHostsTests` covers handoffs between services. `TestKernelNamesNoFeature` checks the kernel boundary.

The Agents and Needs You writer calls capture the selected endpoint before queueing a mutation. The transport checks it under the endpoint lock at process launch and sends to the captured socket. A switch invalidates queued writes even if the same socket is selected again. Reconnecting to the same service retains the selection. Detached elicitation replies use the same launch check and can finish after their panel closes. This preserves the existing worker generations and idempotency keys. The host-switch tests hold the writer behind a request and verify socket selection and reply behavior.

## Phase 5 People window session

People owns the live presence choices, the local profile, and the invite panel. Its window session contributes the profile and admin visibility through the existing composition root. The shell renders the profile's label and lamp and passes back the chosen ID, so the optimistic choice and the device’s confirmed state use the same presentation. Teams reads the admin visibility from the composed navigation input. Fixtures supply that input directly. See `PeopleSystemPlugin.swift`, `SystemPluginList.swift` and `PeopleWindowSessionTests` for plugin platform item 5.8.

## Phase 5 Agents wall page ownership

The Agents page contribution assembles the wall from the current run and its window bindings. The cockpit supplies one focus target, the overlay slots, and the existing tile builder through `WindowRunWorkspace`. Agents owns layout, group rendering, the open group path, collapse and scroll state, and which local pane receives focus on return or regroup. The window keeps the keyboard target, inline reply return anchors, and remote tile callbacks. The preview and live shell resolve the same page contribution. The group zoom, wall identity, workspace mount, and command dispatch suites cover this boundary. Native walkthrough pending. [Page contribution](../../Sources/AgentCommander/AgentsSystemPlugin.swift) · [Wall assembly](../../Sources/AgentCommander/AgentsWall.swift)

## Phase 5 project page and folder selection

Agents and Projects also assemble project pages and handle local and headless folder selection. The cockpit keeps the window's prompt bindings and routes commands through the existing composition root. The feature retains catalog lookup, active and earlier run ordering, and the existing New Run handoff for older services. See `AgentsProjects.swift`, `ProjectsTests` and `CockpitCommandDispatchTests`.

The Agents contribution owns the typed project catalog. The shell uses stable project keys and names for navigation and sends folder commands through the Agents window session. The selected run's record takes precedence over its directory when choosing a project row. A service without a project catalog still hands folder opening to New Run through the feature's existing legacy route.

For external links, Agents validates the run or project URL at launch and resolves its exact target on the current service once the window receives it. The shell's router queues the accepted URL alongside its existing page request and consent queues. Each keeps its latest pending item. The router delivers the page request, Agents URL, and then contributed-link consent when the window attaches. This keeps link parsing and target lookup in Agents and preserves the launch order. Implemented in `AgentsSystemPlugin.swift` and `CommanderWindowRouter.swift` with regression coverage in `ProjectsTests` and `AgentsWindowSessionTests`. Native verification is pending.

## Phase 5 Agents console inspection

Agents keeps the Source and Provider Session panel IDs in the existing window presentation session. Its window modifier follows the selected worker for each panel, and both the coordinator and worker consoles receive access from that same session. An inspection only appears on its own worker. A dismissal from an older console cannot close another worker's panel, and reattach still targets the worker named by the panel. The compact request surface reveals the worker before opening Source through the same session. This uses the existing feature intents and keeps the window's rendering and inspection routes. Implemented in `AgentsConsoleInspectors.swift` with focused tests in `AgentsConsoleInspectorTests`. Native walkthrough pending.

The Agents presentation session also holds its typed console intents. The live window binds them to its Agents store, and previews bind their own fixture data. Main and floating consoles read records through the existing detail, attachment, and tool-location access. Source, Provider Session, and file-context follow-up keep their worker scope. The shell still gives the window its common run, service, and Needs You actions. [Inspector tests](../../Tests/AgentCommanderTests/AgentsConsoleInspectorTests.swift) · [Worker control tests](../../Tests/AgentCommanderTests/AgentsConsoleControlsTests.swift)

The same presentation session supplies background work navigation to the window's consoles. The stack reads the current connection state, zooms a named worker in the current run, and hands an exact pending request to the window's existing reply and focus route. The floating companion keeps its own connection-only access. `BackgroundWorkTests` covers the scoped navigation and offline state.

Agents binds the worker console’s control and follow-up actions to the displayed worker before the shell supplies window actions. The existing Harness availability check still gates control, while Stop stays on its own confirmation route. File context reads the worker’s own checkout and session capabilities. The Agents workspace geometry keeps the worker-region rule and remembers the same divider position. Its window reads the persisted position without overwriting it on launch. The scene list passes its existing disclosure store into the companion context so the floating console shares the same record expansion state across cockpit reopens. [Console control tests](../../Tests/AgentCommanderTests/AgentsConsoleControlsTests.swift) · [Split tests](../../Tests/AgentCommanderTests/WorkspaceLayoutTests.swift) · [Companion tests](../../Tests/AgentCommanderTests/WindowOverlayTests.swift)

Agents owns the coordinator console and its terminal composer in `AgentsCoordinatorConsole.swift`. The live wall and gallery use the same presentation with their existing inputs. The console continues to route waiting requests through the window, draw through the existing terminal host, and show the same assignment and source disclosures. The composer still keeps a refused draft and clears it only after an accepted send. `WorkspaceMountTests` covers the coordinator's identity as the worker region opens and closes. Native walkthrough pending.

The worker tile and its action menu use the same Agents ownership boundary in `AgentsWorkerConsole.swift`. Wall and focused variants receive the same worker presentation and targeted callbacks. The window still controls action-menu placement and request routing. The move preserves the existing console host, provider disclosures, inline request handling, and shared focus. Native walkthrough pending. [Wall mount tests](../../Tests/AgentCommanderTests/WorkspaceLayoutTests.swift) · [Worker controls tests](../../Tests/AgentCommanderTests/AgentsConsoleControlsTests.swift)

The Agents transcript translator builds entries from the existing AG-UI messages in `ConversationChunks.swift`. It uses exact tool-call IDs to attach the last matching result to its call and keeps unmatched results in message order. The same file owns the entry and tool result types, live reply boundaries, and the recent-context limit. [Chunk tests](../../Tests/AgentCommanderTests/ConversationChunkTests.swift) · [Tool result tests](../../Tests/AgentCommanderTests/ToolResultRecordTests.swift)

The Agents window session supplies source inspection from the live store and the console displays it only for the selected worker. Agents owns the console-specific follow-up, interrupt, approval, and availability projections. Needs You owns the attention stack shared by the focused panel and picture-in-picture.

Agents builds a typed snapshot for each worker console, including queued and interrupted work, reported progress, and input ownership. The shared worker presentation carries that snapshot as an equatable value, so console-only changes still update the worker views and empty details remain absent. Agents selects the receipt's exact blocking request and the window opens it through its existing route. [Worker snapshot tests](../../Tests/AgentCommanderTests/AgentsConsoleControlsTests.swift) · [Follow-up routing test](../../Tests/AgentCommanderTests/FollowUpReceiptTests.swift)

Agents also stores the transcript in that worker snapshot and builds a typed console snapshot for each pending request. The request's console keeps the recent entries, current turn, provider data, and exact approval anchor resolved from the full transcript. The shell retains request identity, fallback evidence, and the fields used for Needs You review and reply. The same snapshot drives the asking worker's console in the picture-in-picture view, and a console-only change still changes the request's presentation value. [Request console tests](../../Tests/AgentCommanderTests/FocusedPrettyConsoleTests.swift)

The window router uses the wall review destination from the composition root for both opening a hand-off and naming its landing breadcrumb. The wall keeps the canonical place and the router retains its existing fallback for unavailable reviews. [Window route tests](../../Tests/AgentCommanderTests/CommanderWindowRouterTests.swift)

## Phase 5 New Run ownership

Agents assembles the form and keeps one draft seed in the window's presentation sessions. The mounted form keeps edits and the launch key across service updates. The cockpit keeps navigation state for the return place and hands off through `SystemPluginList.swift`. The form reads the selected host and live Harnesses readiness on each render. A successful launch shows the selected run's wall. Cancel returns to the original place, and a failed launch stays in the form. The project launch regression is in `ProjectsTests`. Native verification is pending. [Form and launch transitions](../../Sources/AgentCommander/RunViews.swift)

## Phase 5 Plugins inventory ownership

The Plugins window session reads its inventory from the plugin store and builds both the inventory page and the grant context. The shell passes checkout paths and names with its existing selected item binding. The plugin owns the checkout ordering and duplicate handling. The composition root registers the session's tally as the Plugins navigation input and connects the window to the existing place rules. Blocked hooks open their plugin in Installed, a withdrawn third-party place returns to Installed, and the MQTT feed follows its panel's visibility, topic, and address. See `SystemPluginList.swift`, `PluginsSystemPlugin.swift`, `PluginsTests`, `PluginPlaceTests` and `WindowSurfaceTests`.
