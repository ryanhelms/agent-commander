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

The Agents and Needs You writer calls capture the selected endpoint before queueing a mutation. The transport checks it under the endpoint lock at process launch and sends to the captured socket. A switch invalidates queued writes even if the same socket is selected again. Reconnecting to the same service retains the selection. Detached elicitation replies use the same launch check and can finish after their panel closes. This preserves the existing worker generations and idempotency keys. The host-switch tests hold the writer behind a request and verify socket selection and reply behavior.

## Phase 5 main-window frame roles

The mode rail, the navigation's rows, groups and counts, the canvas corner and a page's crumb read one role group of the theme, `Theme.Shell`. Three forms that differ between themes are `style` roles: `readoutForm`, `tabForm` and `crumbCase`. This is a direct approach: more roles on the existing `Theme` value, read where they are drawn. No view asks which theme is active, and there is no second appearance registry. It was chosen over a per-theme view (a Strategy per surface), which would let the three themes drift apart in layout and accessibility. Issue [#390](https://github.com/ryanhelms/agent-commander/issues/390), Quiet rollout step 2.

- **Earlier themes and plugin themes.** Console and Black glass hold in the new roles the values the frame already drew with. A third-party token file cannot name the roles yet, so `Theme.Shell.contract` derives them from the roles it has, and the forms default to cells and the crumb as given. The derivation equals what Console and Black glass hold, so one test covers both: an installed theme's frame and the two shipped themes' frames are what they were.
- **Selection.** `ShellSelectable` takes where the row is (`Place`: page, navigation or rail). Navigation rows and mode cells read the `shell` roles. A row on a page keeps the surface roles, so tables and trees are unchanged until their own step.
- **Density.** The layout engine still owns density. The rail's cell is the theme's, and compact holds it to 28 pt (`LayoutDensity.railCell(in:)`). Rail and list widths, row height and key bindings are unchanged.
- **Tabs.** `ShellTabBar` is the one implementation of a page's tabs. `TeamsBandTabs` maps its bands onto it and keeps its identifiers and labels.
- **Crumb wording.** `PageCrumb` rewrites only a part written in capitals. A page that has the parts apart passes them (`PageHeader(crumbs:)`) and they are shown as named.

Source: `ThemeTokens.swift`, `ThemeContributions.swift`, `ThemeEnvironment.swift`, `ShellMolecules.swift`, `ShellModeRail.swift`, `ShellSidebarGrouped.swift`, `ShellTemplate.swift`, `WorkspaceMolecules.swift`, `TeamsPageMolecules.swift`. Tests: `ThemeTests` (token file, the Quiet frame, inks on their washes, Increase Contrast, crumb wording), `ThemeContributionsTests` (the contract frame), `LayoutContributionsTests` (rail cell and density). Status: implemented; the Swift tests, the captures and the native comparison have not been run for this change.
