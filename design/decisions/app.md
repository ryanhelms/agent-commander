# Agent Commander app pattern decisions

This chapter is part of the [canonical pattern decision record](../PATTERN-DECISIONS.md). Record app-specific decisions here. Shared and service decisions live in the main record.

Follow the [shared pattern rules](../../.codex/rules/DESIGN-PATTERNS.md) when adding or changing a decision. The app owns its [kernel owner map](../../internal/kernelcheck/owners.app.txt) and [allow-list](../../internal/kernelcheck/allowlist.app.txt). The service owns the generated Swift exemption.

## Phase 5 shared vocabulary

The native shell and declarative page renderer share direct, theme-resolved components for status lamps, avatars, bands, fields, and output wells. The `Theme` prefix distinguishes this vocabulary from existing cockpit components that draw differently. Each component retains its dimensions, accessibility labels, and focus behavior. Network-specific row actions stay in the Network feature.

The kernel also owns the existing JSON value, event framing and retry timing, declarative settings validation, and bounded display text. Feature owners continue to supply their own projection data, routes, decisions, and event subscriptions. A direct call to the shared type or function is sufficient for these responsibilities. [Phase 5 plan](https://github.com/ryanhelms/agent-commander/pull/372) · [Baseline captures and keyboard observations](../verification/phase5-baseline/README.md)

## Phase 5 main-window frame roles

The mode rail, the navigation's rows, groups and counts, the canvas corner and a page's crumb read one role group of the theme, `Theme.Shell`. Three forms that differ between themes are `style` roles: `readoutForm`, `tabForm` and `crumbCase`. This is a direct approach: more roles on the existing `Theme` value, read where they are drawn. No view asks which theme is active, and there is no second appearance registry. It was chosen over a per-theme view (a Strategy per surface), which would let the three themes drift apart in layout and accessibility. Issue [#390](https://github.com/ryanhelms/agent-commander/issues/390), Quiet rollout step 2.

- **Earlier themes and plugin themes.** Console and Black glass hold in the new roles the values the frame already drew with. A third-party token file cannot name the roles yet, so `Theme.Shell.contract` derives them from the roles it has, and the forms default to cells and the crumb as given. The derivation equals what Console and Black glass hold, so one test covers both: an installed theme's frame and the two shipped themes' frames are what they were.
- **Selection.** `ShellSelectable` takes where the row is (`Place`: page, navigation or rail). Navigation rows and mode cells read the `shell` roles. A row on a page reads the `page` roles (see "Phase 5 page region roles" below).
- **Density.** The layout engine still owns density. The rail's cell is the theme's, and compact holds it to 28 pt (`LayoutDensity.railCell(in:)`). Rail and list widths, row height and key bindings are unchanged.
- **Tabs.** `ShellTabBar` is the one implementation of a page's tabs. `TeamsBandTabs` maps its bands onto it and keeps its identifiers and labels.
- **Crumb wording.** `PageCrumb` rewrites only a part written in capitals. A page that has the parts apart passes them (`PageHeader(crumbs:)`) and they are shown as named.

Source: `ThemeTokens.swift`, `ThemeContributions.swift`, `ThemeEnvironment.swift`, `ShellMolecules.swift`, `ShellModeRail.swift`, `ShellSidebarGrouped.swift`, `ShellTemplate.swift`, `WorkspaceMolecules.swift`, `TeamsPageMolecules.swift`. Tests: `ThemeTests` (token file, the Quiet frame, inks on their washes, Increase Contrast, crumb wording), `ThemeContributionsTests` (the contract frame), `LayoutContributionsTests` (rail cell and density). Status: verified with 114 focused native tests, shell captures, and theme and page switching in the signed isolated preview.

## Phase 5 page region roles

A page's regions read one more role group of the theme, `Theme.Page`, and one `style` form, `labelCase`: the outline round a table, the board or a list and its detail, the rule between a region's heading, body and foot, the foot's fill, a table's header ink, a page row's selection, and a board card's corner and fills. It is the same direct approach as the frame roles above: more roles on the existing `Theme` value, read where they are drawn, with no per-theme view and no second registry. Issue [#390](https://github.com/ryanhelms/agent-commander/issues/390), Quiet rollout step 3.

- **Two atoms carry it.** `themeRegion` is the raised panel where the theme outlines its regions and nothing where it does not. `ThemeRegionRule` is the rule a theme with open regions leaves out. A view states that it is a region; it does not test the theme. `themePanel` stays for a card that must keep its outline in every theme.
- **The tray's bands on a page.** `ThemeBand` is the tray's molecule and the tray keeps its grid in every theme. A region puts `\.isInPageRegion` in the environment, and a band there takes the page's region rule. This was chosen over a second band component, which would fork the tray's forms that the inspectors host as they are.
- **Earlier themes and plugin themes.** Console and Black glass hold the values their pages already drew with. A third-party token file cannot name the group, so `Theme.pageRoles` is nil for it and `Theme.page` gives `Theme.Page.contract(of:)`, derived from its own panel, footer, selection, marker and tile roles; `labelCase` defaults to the label as written. The group is an optional stored value so the theme contribution code (`ThemeContributions.swift`) did not change in this step. When the token contract gains the group, read it there and make it a plain stored role like `shell`.
- **Selection.** A selected page row in Quiet keeps the 2 pt `focus` marker with its wash, because the wash alone is about 1.2:1 against the content surface. Nothing inside a selectable row or board card is drawn in `tertiary`.
- **Workspace facts.** The Teams page supplies its repository, base, landing method, group and owner to `TeamsFacts`. The staged `style.factsForm` uses the Quiet sentence when all values are present. Earlier and contributed themes use the default labelled form. A single attributed text preserves inline identifiers across wrapping and accessibility. Source is `TeamsPageMolecules.swift` and `TeamsPagesWorkspace.swift`. `TeamsRenderTests` covers copy, wrapping and the fallback forms.
- **Label case.** `Style.LabelCase` only capitalises a label's first letter. Pages keep the lower-case labels Console draws.

Source: `ThemeTokens.swift`, `ThemeAtoms.swift`, `ThemeEnvironment.swift`, `ThemeVocabulary.swift`, `ShellMolecules.swift`, `NetworkPageMolecules.swift`, `TeamsPageMolecules.swift`, `WorkspaceOrganisms.swift`, `WorkspaceMolecules.swift`, `CommanderHostsPage.swift`, `HarnessesPage.swift`, `SetupPages.swift`. Tests: `ThemeTests` and `ThemeContributionsTests` cover the token file, the Console and Black glass contract, and contrast. Status: 179 focused tests passed. Offscreen captures cover pages in all three themes, Hosts, and Harnesses. The signed isolated preview confirmed Quiet on Teams Claims and Network Approvals and preserved the Network selection when Console was restored.

## Phase 5 tray typography

The tray root keeps its existing theme and resolves `type` and `pageType` from Quiet when Quiet is selected. `MultiplayerPanel` uses the stored appearance choice. Components continue to resolve their local roles from the environment. Console and Black glass use the same base tray they already used. Issue [#390](https://github.com/ryanhelms/agent-commander/issues/390), Quiet rollout step 6.

Source: `MultiplayerTray.swift`. `MultiplayerTrayThemeTests` checks that the Quiet tray takes Quiet type and preserves the other tokens, including the status marks and grid. The signed tray stage exercised the Network tab with Quiet enabled.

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
