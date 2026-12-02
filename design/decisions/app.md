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

## Phase 5 Plugins inventory ownership

The Plugins window session reads its inventory from the plugin store and builds both the inventory page and the grant context. The shell passes checkout paths and names with its existing selected item binding. The plugin owns the checkout ordering and duplicate handling. The composition root registers the session's tally as the Plugins navigation input and connects the window to the existing place rules. Blocked hooks open their plugin in Installed, a withdrawn third-party place returns to Installed, and the MQTT feed follows its panel's visibility, topic, and address. See `SystemPluginList.swift`, `PluginsSystemPlugin.swift`, `PluginsTests`, `PluginPlaceTests` and `WindowSurfaceTests`.

## Phase 5 Teams window destinations

The window-opening Command still checks that the requested server and item exist and that navigation lists the workspace place. The system plugin composition root calls the direct functions in `TeamsWindowRoutes.swift`. Teams maps its tray pages to requests, derives the workspace place, and converts the request's typed workspace band and item to its own selection state. The generic router still brings the window forward, queues the request until attachment, and falls back to the entry place without selecting a missing item. `CommanderWindowRouterTests` exercises that fallback and verifies that a card link selects the exact workspace and card while preserving another server's selection. `MultiplayerOpenInWindowTests` covers whether each tray page opens in the window or stays in the tray.

The Teams page and incoming routes share one window-owned session from initialization. The shell receives an ordered projection with each workspace's server-qualified ID, name, and claim count. Teams retains the source order and chooses the first available workspace after a selected place disappears. The router test covers a queued card, warm Knowledge link, and drafts that survive navigation.

## Phase 5 Needs You inbox ownership

Needs You builds the live inbox, count, and review using the window's current values. Its observable page session holds the review selection, per-request mode, and transient decision state. The composition root registers that session when window presentation state is created so a link can immediately open the exact request ID during cold startup. The eight-second grace and the connecting state still determine when an unlisted request is shown as missing.

The page builder reads the window's existing focus and draft bindings. A reply passes the unmodified text or choice ID to the workspace intent. Acceptance clears that request's shared draft and records the result. Refusal keeps the draft and shows the failure. Harness sign-in and plugin hook decisions go to their owners. Network intents still execute Network actions and hold approval and access outcomes. The Needs You session holds the friend outcome for the same interval.

The implemented flow is in [NeedsYouWindowSession.swift](../../Sources/AgentCommander/NeedsYouWindowSession.swift) and [SystemPluginList.swift](../../Sources/AgentCommander/SystemPluginList.swift). [NeedsYouReviewTests](../../Tests/AgentCommanderTests/NeedsYouReviewTests.swift) exercises cold and warm routes, connection grace, and the shared draft through refusal and acceptance. [ShellLiveTests](../../Tests/AgentCommanderTests/ShellLiveTests.swift) covers inbox projection, and [NeedsYouReviewFocusTests](../../Tests/AgentCommanderTests/NeedsYouReviewFocusTests.swift) covers keyboard return.

The Needs You window session supplies the Input requests command and popover through the worker tile's action accessory. The tile places the command in both menu variants and anchors the panel beside the action button. Needs You opens the panel after the menu dismisses and stops its inspection when it closes or the run changes. The same store resolves the worker's bound session, polls while open, and handles decisions. [ElicitationTests](../../Tests/AgentCommanderTests/ElicitationTests.swift) covers session filtering, drafts, refusals and replies that finish after the panel closes.

Needs You supplies the write approval's call card to the Attention drawer and the PiP the same way, as a value in a slot (item 6.5, implemented). The reply context every reply surface already takes has an optional detail slot. Needs You fills it where it builds the drawer and both PiP stacks ([NeedsYouOverlays.swift](../../Sources/AgentCommander/NeedsYouOverlays.swift), [FloatingAttentionPanel.swift](../../Sources/AgentCommander/FloatingAttentionPanel.swift)) with `NeedsYouToolCallCard.slot`. A surface draws what the slot returns in place of the request's text and above the unchanged reply; an empty slot, or nil for a request, draws the text. The kernel's surfaces name no Needs You type, and the slot is read-only, so reply routing, focus and drafts are untouched. A direct reference from the drawer to the card was rejected because it gives the kernel a feature's type. The plugin's labels are put on the service's choices by the shared request model (`QuestionToolCall.labelled`), since every answering surface, in and out of Needs You, reads the same choices. [`PluginPlatformAppTests`](../../Tests/AgentCommanderTests/PluginPlatformAppTests.swift) covers the labels, the decoder's fallbacks and the slot.
