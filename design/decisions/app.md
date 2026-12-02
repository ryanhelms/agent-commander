# Agent Commander app pattern decisions

This chapter is part of the [canonical pattern decision record](../PATTERN-DECISIONS.md). Record app-specific decisions here. Shared and service decisions live in the main record.

Follow the [shared pattern rules](../../.codex/rules/DESIGN-PATTERNS.md) when adding or changing a decision. The app owns its [kernel owner map](../../internal/kernelcheck/owners.app.txt) and [allow-list](../../internal/kernelcheck/allowlist.app.txt). The service owns the generated Swift exemption.

## Phase 5 shared vocabulary

The native shell and declarative page renderer share direct, theme-resolved components for status lamps, avatars, bands, fields, and output wells. The `Theme` prefix distinguishes this vocabulary from existing cockpit components that draw differently. Each component retains its dimensions, accessibility labels, and focus behavior. Network-specific row actions stay in the Network feature.

The kernel also owns the existing JSON value, event framing and retry timing, declarative settings validation, and bounded display text. Feature owners continue to supply their own projection data, routes, decisions, and event subscriptions. A direct call to the shared type or function is sufficient for these responsibilities. [Phase 5 plan](https://github.com/ryanhelms/agent-commander/pull/372) · [Baseline captures and keyboard observations](../verification/phase5-baseline/README.md)

Client identity is implemented through a narrow adapter selected from the compiled-in contribution registry. Harnesses owns product artwork, accent treatment, and accent registration. `AgentAvatar` draws the supplied style and uses the terminal symbol when there is no artwork. The same adapter supplies custom display names through the existing locked lookup on any actor, while mark styling and accent registration stay on the main actor. `AgentClient` owns the built-in labels and the `Agent` and raw ID fallbacks. `HarnessContributionTests` covers name normalization, removal, and identity publication. [Client identity contract](../../Sources/AgentCommander/Atoms.swift) · [Display names](../../Sources/AgentCommander/Components.swift) · [Harnesses adapter](../../Sources/AgentCommander/HarnessMark.swift) · [Harness contribution tests](../../Tests/AgentCommanderTests/HarnessContributionTests.swift)

`ConsoleTitleBar` draws the fill and bottom rule supplied by the same identity adapter. Harnesses resolves both from a single read of its observable accent store and applies the existing Increase Contrast treatment. The title bar uses neutral chrome and a contrast-aware border if no identity source is registered. `HarnessContributionTests` covers contributed accents, overrides, and the return to an allocated accent after removal. [Title bar](../../Sources/AgentCommander/Molecules.swift) · [Harnesses adapter](../../Sources/AgentCommander/HarnessMark.swift) · [Harness contribution tests](../../Tests/AgentCommanderTests/HarnessContributionTests.swift)

The same adapter supplies the client outline for the worker, coordinator, and PiP consoles. The shared surface atom owns the fill, shadow, pixel alignment, and attention layers. It uses the neutral console border roles when no identity source is registered. Title-bar control ink resolves separately from the identity using the console palette. [Surface and control ink](../../Sources/AgentCommander/Atoms.swift) · [Harnesses adapter](../../Sources/AgentCommander/HarnessMark.swift)

## Phase 5 window sessions

The cockpit window keeps one session registry for its lifetime. Each system plugin supplies its own session through the composition root, where the window also registers page builders. The shell reads page builders by contributed page ID and carries navigation input under plugin IDs. The result keeps the existing window, routes, and third-party page renderer.

The Harnesses session supplies its navigation tally and projects its sign-in alerts into typed Needs You rows and review details. The inbox passes its clock to Harnesses for the waiting time and retains control of ordering and review. Harnesses shows empty counts until the session has data. The composition root resolves a sign-in inbox item to the Harnesses sign-in place and preserves its exact harness ID for opening the inspector or taking the sign-in action. [Composition root](../../Sources/AgentCommander/SystemPluginList.swift) · [Harnesses tests](../../Tests/AgentCommanderTests/HarnessesTests.swift)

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

## Phase 5 Harnesses console restrictions

Harnesses interprets the worker's provider availability and projects a console restriction with its display text, notices, and reserved-input cue. The shared console renders that projection, keeps Stop and source inspection available, and uses one ordinary input gate. This keeps a held lease distinct from usable input while the service checks the previous session. [Projection](../../Sources/AgentCommander/ProviderAvailability.swift) · [Console](../../Sources/AgentCommander/Organisms.swift) · [Control and display tests](../../Tests/AgentCommanderTests/ProviderAvailabilityTests.swift)
