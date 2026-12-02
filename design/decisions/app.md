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

The static scene list gathers the cockpit, Settings, and menu bar scenes in their existing order. The system plugins receive application launch and external links through the shared registry. Single-instance admission remains a shell startup policy for the regular app. A build stamped for native QA registers each launch without handing it off, so QA apps with the shared bundle identifier can connect to their own worktree's socket.

Window sessions supply their toolbar items, readouts, environment values, and sheet slots. The shared window places them using its existing chrome. A sheet slot specifies its attach order because plugin registration order differs from the established order for competing sheets. Readouts preserve their separate positions in the native title bar and the combined strip in drawn chrome. The Network session retains the server, hosting, and presence controls and their existing visibility rules.

A contributed sheet can bind dismissal to its own presentation identity. Harnesses captures the original session and endpoint-scoped action, then handles dismissal through the lifecycle of that sheet’s content. A delayed callback for one presentation cannot end another service’s session. Plugins keep slot dismissal. The contribution tests exercise both paths. [Surface host](../../Sources/AgentCommander/ShellWindowSurfaces.swift) · [Harnesses sheet](../../Sources/AgentCommander/HarnessSystemPlugin.swift) · [Contribution tests](../../Tests/AgentCommanderTests/WindowSurfaceTests.swift)

## Exact Network approval and Teams Knowledge reviews

The Network and Teams system plugins translate their own URLs into `CommanderOpenRequest` through `NetworkApprovalLink` and `TeamsKnowledgeLink`. An approval address carries a server and an approval ID. A Knowledge address carries a server, item ID and optional version. Both decoders reject extra keys. Forwarding the request to the existing router selects the target and grants no authority. An accepted link keeps its target while the selected page loads the visible catalog. A missing or inaccessible item goes from Looking to Not found and offers no action. Each open has an independent request generation, so a previous wait cannot settle the current link.

The existing page selection holds the item, its Beside or Full presentation, and the row to restore on close. Approval and Knowledge rows use the cockpit's `WindowFocus`. Back, Close and Escape return focus by exact row ID. Approval decisions pass through `NetworkPageActions` and `NetworkAnswerQueue`. The send-time guard checks that the approval is still waiting and has not expired. The existing result state drops duplicate presses while a decision runs.

Knowledge holds the version in `TeamsPagesSelection`. The page reads versions only for a listed item. A retry is scoped to the open item and keeps the requested version. Install is disabled while a named version is unavailable. The confirmation names the selected version, and the action rereads versions and confirms that target before installation. The existing network model still checks permissions.

Network Hand-offs reuses the same Adapter and Command. `NetworkHandoffLink` translates `agentcommander://network/handoffs?server=<id>&handoff=<id>` and the Network plugin's one `open(urls:)` forwards the last Network link, approval or hand-off, to the router. An accepted link moves only the window's route to that hand-off and records it as linked. The page reads it from the person's own sent list on the named server, so a hand-off someone else sent reads exactly as a missing one: Looking, then Not found, with the link's two IDs and no action. Check status, Get result, Apply and Post stay the inspector's buttons with their existing confirmations. `NetworkPagesSelection.handoffReview` holds Beside or Full per request and the row to restore; the rows are `WindowFocus.handoffRows`. Status: implemented; the build, the tests and the native check are still to run. `NetworkHandoffLinkTests` covers the codec, the router, the wait and the return row.

Threads uses the existing window router for `agentcommander://network/threads?server=<id>&thread=<id>`. A linked thread waits for the named relay's visible thread list, bound to the authenticated viewer. Only an exact listed request opens the existing Beside or Full review and reads the thread. An unresolved link shows a status without offering comment actions. The URL holds only the server and request IDs. `NetworkThreadLinkTests` and `NetworkThreadReviewTests` cover the link and viewer-scoped thread opening.

Fan-out uses the same window router and waits on the authenticated viewer’s sent list on the link’s named relay. Its comparison is the existing feature-owned review, with child and winner actions still guarded by the listed request and current viewer. The link carries only relay and request IDs. `NetworkFanoutLinkTests` and `NetworkFanoutReviewTests` exercise the codec and list boundary.

Audit links identify a resource on a relay. A cold link can wait for the current viewer’s resource list. The window reads the existing filtered Audit query only for a listed target, keeps the viewer scope through retries, and discards records from a superseded read. The resource toolbar and listed log rows copy the canonical address. `NetworkAuditLinkTests` and `NetworkAuditScopeTests` cover the codec and read scope.

Shared grant links use the existing router and viewer-scoped resource review. The window binds to the listed grant on the named relay, then shows that grant inside its resource review. The row and review copy the exact address. Revoke still uses the existing confirmation and verifies that the linked grant and viewer remain selected. `NetworkGrantLinkTests` and `NetworkSharedReviewTests` exercise the codec and viewer scope.

Groups and Hosts use the existing window router and the exact relay-scoped review key. A linked group requires a group list read for the current relay session and account. Linked hosts resolve against that session’s current resources and offers. Links retain their original viewer, copy the exact address, and arm neither a group confirmation nor a hosted command. `TeamsReviewLinkTests` covers the codec and account binding.

Workspace links wait in a Teams place that appears only for the link. The current viewer’s relay-scoped list must contain the workspace before the window selects its own place. Board cards load in that workspace with the same viewer scope. Links carry workspace, band and card identity only. `TeamsWorkspaceLinkTests` covers the codec, cold navigation and the scoped board read.

People uses the same Adapter and Command. `PeopleFriendLink` reads exactly one server and one handle through `CommanderLinkQuery`. The People plugin sends the request to the window router, and the page resolves it against the visible friends for the named server. The typed target keeps a friend separate from an incoming request and distinguishes the same handle on two servers. The window keeps review mode per target. A missing or hidden friend has only the link’s values and no actionable detail. The listed friend’s Share button uses the existing grant form. `PeopleFriendLinkTests` covers cold/warm dispatch, exact server scope and independent waits. Implemented, with native checks tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

`NetworkApprovalLinkTests`, `TeamsKnowledgeLinkTests`, and the review focus tests cover these transitions. The signed fixture verified cold and warm opens, exact keyboard return, unavailable state and version Retry. Verification is tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

## Phase 5 workspace overlays and keyboard focus

The workspace window owns one keyboard focus target. Feature scopes address a target by plugin and key. The window remembers where to return focus separately from the control currently receiving it. A reply inside a pane returns to that pane. Replies in the drawer or stack use the previous workspace target, which can be a remote tile. The floating request panel is a separate native window and owns its own keyboard focus.

The Needs You page binds the same window target. Its rows and its review's free-form reply field each use a scope of their own, keyed by the full request ID, so neither is read as a workspace reply. The list still decides when a closed review returns the keyboard to a row. It drops a waiting return when the page leaves, because the window's target outlives the page. VoiceOver focus stays the list's and the review's own state. A page drawn alone in a preview, render or test gets a `WindowFocusHolder`; the live shell always hands its target down. Source: `NeedsYouPage.swift`, `NeedsYouReview.swift`, `ShellWindowFocus.swift`. Test: `NeedsYouReviewFocusTests`. Status: implemented, native walkthrough pending.

Needs You supplies the drawer, in-window stack, and floating companion. The workspace template places the side and floating overlays in its existing slots, including their sizing and ordering. The window shell starts the companion once per live window. Production keyboard and visual comparison is tracked against the Phase 5 baseline.

## Preferences section navigation

Preferences keeps its stacked sections in contribution order. Each section supplies a navigation title with its stable contribution ID. The page uses the same visible sections for the stack and the native Jump to section menu. Selecting an item scrolls to its section without changing a preference.

Source: `ShellPreferences.swift` and `SetupPages.swift`. Regression evidence: `PreferenceSectionsTests`. Signed verification is tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

## Teams Admin section reads

Policy, membership requests and the member/device roster start together and publish separately. The window holds independent policy and roster reads by relay and signed-in account, with a generation for each read. Only the matching, newest response can change that section. The existing membership poll reports its scoped load state to Admin, clears rows when the read fails and discards an older read once the relay confirms a decision. Its route and decision commands are unchanged. Retry reads only its named section. Policy and roster can show their last read values while their controls wait for a successful read. A policy refresh updates untouched fields of the current account’s draft and leaves local edits in place. Changing server or account dismisses the old policy draft and confirmation.

Source: `TeamsPagesLive.swift`, `TeamsPagesModel.swift`, `TeamsPagesTools.swift`, `MultiplayerMembershipRequests.swift`. Regression evidence: `TeamsAdminReadTests` and `MembershipRequestAdminTests`. Signed verification is tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

## Owner Network operation activity

The owner workspace feed supplies Network operation lifecycle evidence alongside the runs from the same revision. Pretty uses it only for the exact local coordinator, run and operation named by its call. It displays the typed aggregate state without carrying individual receipts into the background line. Missing, degraded, malformed or ambiguous records leave the existing call and receipt display. Processing stops spinning when the observation ages out and reads as last known. Older services and remote views retain their existing receipt display.

## Bounded Invite and Share forms

Invite and Share keep their existing Network hosts inside a bounded inspector. Their fields scroll within the form and the existing footer keeps the actions in reach. The host keeps the same draft and reports refusals through the existing confirmation and action flow.

## Network Directory review

Network Directory reviews the exact relay and offered resource beside the list or in Full. Watch and the other existing composers stay with that review. Closing a composer keeps the resource selected, and closing the review returns focus to its row. An unavailable offer exposes no resource actions. A hosted result cannot replace the current selection or close a different resource’s composer.

## Network Shared review

Shared reviews a listed resource beside its collection or in Full, with a remembered layout and keyboard return to the exact relay and resource row. The resizable aside retains its own scroll. The grant form returns to the same review. Revoke names its grant and checks that the current relay account and listed resource still match before sending.

## Network Fan-out review

Fan-out reviews the exact sent request beside its list or in Full, keeps the layout for each request and returns focus to its listed row. The dedicated window reads the current relay account’s sent list, including a just-confirmed send while the list catches up. Winner selection and opening a child thread require the current Fan-out and its exact child. The tray keeps its existing sent view.

## Network Threads review

Threads opens the exact relay and request from the authenticated account’s Threads list. Each thread remembers its Beside or Full view. Closing returns focus to the listed row. A new Consult opens after its receipt appears in that same list. Thread details, drafts and deferred actions stay bound to the selected relay, account and request. Refresh keeps the latest readable list for the same account, and the relay comment action checks the selection again before dispatch.

## Teams Board review

Open a Board card to review it beside the compact list when both fit, or in Full when space is tight. The Board remembers the layout for each card. Back or Escape returns keyboard focus to that card, or to the first card if it has left the Board. During Release confirmation, the first Back or Escape keeps the claim and leaves the review open. Card changes use the existing Teams host.

## Claims from Teams Combined view

Selecting a claim in Combined view uses the workspace’s current listed claim. A card claim opens the listed card on the Board. Other claims, and claims whose card has left the Board, open the same workspace’s Claims band and reveal the exact row. The action only changes the review selection.

## Teams Groups review

Teams Groups reviews the exact group and relay beside its compact list or in Full. The window remembers the mode per group and returns focus to its listed row when closed. An unavailable group shows the reviewed IDs while the detail is open. Group creation and membership actions use the existing form and confirmations.

## Teams Hosts review

Teams Hosts reviews a listed lent or offered host beside the compact tables or in Full. The window remembers the mode per host and keeps the same run form mounted while the layout changes. Back, Close, Escape and the form’s Cancel return focus to the exact host row while it remains listed. The Host inspector and existing Run, Request and Share actions keep their authorities.

## Teams Directory search

`TeamsPagesState` binds each read to a submitted query, relay and signed-in account. A generation counter holds only the newest answer, including a repeated query. Changing the selected relay invalidates the old generation. The live boundary checks the relay and account before and after its read, and the page displays results only for the current scope. The same-account, same-relay last success stays in the search state as a distinct snapshot and is marked as earlier results on failure. Retry uses the failed request and leaves the current draft field alone. The selected result’s endorsement and access actions keep their existing authorities. Endorsement completion updates its own search snapshot without replacing a newer failure or draft.

Teams Directory shows the selected resource from those results beside the compact list or in Full. The window remembers each resource’s layout. Close, Back and Escape return focus to the exact row when the current results still list it. The search page stays mounted and keeps its draft and scroll. Earlier results remain available for review after a failed search.

Source: `TeamsPagesModel.swift`, `TeamsPagesLive.swift`, `TeamsPagesTools.swift`, `TeamsPagesPreview.swift`. Regression evidence: `TeamsDirectorySearchTests` controls the reply order and covers cross-server and account changes, Retry and a stale row’s endorsement. Native checks are tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

## Project run details

The Agents system plugin supplies the window session and exact navigation key through its project page contribution. Within that session, each project has a selected run and per-run presentation. The state lives for the window and is scoped to the selected service. A reconnect keeps it, while switching services drops the previous selection and presentation. The inspector reads the named run from the project’s current list; if it leaves the list, only its selected ID remains. The overview stays mounted underneath the detail so its scroll and exact Details focus can return. Both presentations use the Needs You review bar, width rule, fact lines and existing row return modifier. The row, Open coordinator and Open worker use the project’s existing wall actions, and Copy link uses the existing wall address. The global run chooser is a separate surface.

Source: `WorkspacePages.swift`, `WorkspaceOrganisms.swift`, `AgentsProjectRunDetails.swift`, `AgentsStore.swift`, `AgentsSystemPlugin.swift`. Regression evidence: `ProjectRunDetailsTests`. Signed verification is tracked in [PR #460](https://github.com/ryanhelms/agent-commander/pull/460).

## New run draft retention

The New run form's fields are window presentation state (`CockpitPresentationState.newRunDraft`), a Memento the form writes on each change through `keep` and reads when it opens. Nothing stores them: they last for the window in this launch. `composeRun` is the one place the form opens. It gives the kept fields back only for the same service and the same project (catalog ID; a directory draft only for a directory draft). With no catalog ID, opening the ordinary New run form keeps the draft whatever directory it would suggest, and Open folder keeps it only for the same directory: a different folder named there is a different project and gets a clean form with a new `newRunFormID`. Any other service or project gets a clean form and the kept fields are dropped, so a draft is never shown or sent elsewhere. Cancel and a started run discard the fields. A form nobody wrote in is not kept, so it still opens on the open run's directory.

A service is identified by the exact `destination` of the `CommanderHostEntry` in use, nil for this Mac. `CockpitScreen.activeEndpoint` reads it from the existing Hosts context; the context's `serviceName` is a display string and identifies nothing. The Hosts extraction and the endpoint services are unchanged. When `activeEndpoint` changes, `serviceEndpointChanged` closes the form and drops its fields. The change is observed after a render, so each start also checks `showsNewRunForm` first and throws `CancellationError` when the form is not the one showing or its endpoint is not the one in use; the form already reads that as nothing started.

Each clean opening and each discard gives the fields a new `newRunFormID`. The form's closures carry the number they were built with. `keepNewRunDraft` and `finishNewRun` (Cancel, and a started run) ignore an earlier number, so a form whose start was still in flight cannot write to, close or clear a later draft. The folder registration callback compares the endpoint it started on with the one in use and drops a stale answer.

The operation ID is kept with the fields, so sending the same fields again, also after leaving and returning, is the same operation. Any change to what the start request carries (run name, task, directory or harness) replaces it.

No endpoint or runner changed. A direct state transition was enough; no durable store or per-project map was added. Source: `CockpitView.swift` (`composeRun`, `showsNewRunForm`, `keepNewRunDraft`, `finishNewRun`, `serviceEndpointChanged`, `activeEndpoint`, `requireCurrentForm`, `register(folder:)`), `RunViews.swift` (`NewRunDraft`, `NewRunView.keep`, `edited`). Test: `NewRunDraftTests`. Verified in 50 focused tests and in the signed isolated app at `c77edd1`. The title and task survived navigation, and Cancel cleared both.

## Phase 5 window service ownership

One `ServiceConnection` keeps the selected endpoint and service generation for a cockpit window. The action and read clients share that endpoint so waiting for one stream does not delay another request. A disconnect keeps the visible snapshot. Reconnecting starts new subscriptions. Switching endpoints also clears data owned by the previous service and fences its in-flight results.

Agents owns run and worker models, selection, and run operations. Needs You owns request handling. Harnesses and Plugins own their feeds. The composition root assembles these stores and passes a presentation snapshot and ID-addressed intents to the window. The shared transport keeps its routes and wire formats, and the native-session binding remains a shared value used by the console and request surfaces.

The composition root builds the Hosts context on each read from the Hosts model and the connection state (plugin platform item 5.11, implemented in `CommanderWindowServices.swift`). `CommanderHostsTests` covers handoffs between services. `TestKernelNamesNoFeature` checks the kernel boundary.

The Agents and Needs You writer calls capture the selected endpoint before queueing a mutation. The transport checks it under the endpoint lock at process launch and sends to the captured socket. A switch invalidates queued writes even if the same socket is selected again. Reconnecting to the same service retains the selection. Detached elicitation replies use the same launch check and can finish after their panel closes. This preserves the existing worker generations and idempotency keys. The host-switch tests hold the writer behind a request and verify socket selection and reply behavior.

## Phase 5 People window session

People owns the live presence choices, the local profile, and the invite panel. Its window session contributes the profile and admin visibility through the existing composition root. The shell renders the profile's label and lamp and passes back the chosen ID, so the optimistic choice and the device’s confirmed state use the same presentation. Teams reads the admin visibility from the composed navigation input. Fixtures supply that input directly. See `PeopleSystemPlugin.swift`, `SystemPluginList.swift` and `PeopleWindowSessionTests` for plugin platform item 5.8.

## Phase 5 Network page ownership

The Network feature owns its page scaffold, composer, and answer controls in `NetworkPageTemplate.swift`. Shared page components use the existing theme vocabulary for a progress spinner, color swatch, and state label. The tray supplies the same implementations through its existing names. The contribution cache and Network helper share `ShellStateLocation.swift` for resolving live and fixture directories. `ContributionMirrorTests` covers a fixture override that resolves into live state. Network render tests exercise the extracted page controls and shared appearance.

The Network feature declares `NetworkSystemPlugin` in `NetworkSystemPlugin.swift`, with its navigation, page contribution, and mode key, as the other system plugins do (direct reuse of the registry, page router, and command table; implemented). The values, registration order, page ID, guards, and placeholder fallback are unchanged. `WindowSessions.networkSession` lives in the composition root, `SystemPluginList.swift`, with its signature unchanged. The shell's four readers in `ShellLive.swift` (`network`, `networkActions`, `wall`, `wallActions`) still call it, and a feature-file extension would make that call a new kernel reference. `ShellPagesTests`, `ShellContributionsTests`, `CockpitShortcutTests`, and `TestKernelNamesNoFeature` cover the move.

Network also owns the direct projection from its live model to `ShellNetwork`. The composition root connects the existing window readers to the Network projection, which still reads the observed properties at each use. The shell applies the shared bounded display sanitizer when looking up a resource name. `NetworkPagesLiveTests` covers approval counts and friend requests, and the existing Teams and membership request tests exercise workspace and admin counts.

The window router still sets the destination and calls the Network item handler through the composition root. `NetworkWindowRoutes.swift` uses the existing Network page actions and selects the first wall hand-off matching both the server and resource. `CommanderWindowRouterTests` covers worker selection and server scope. `NetworkPagesLiveTests` exercises window requests that open a hand-off, thread, and audit log while the tray stays on its current route.

The live Network session builds its page, actions, snapshot and wall in `NetworkWindowSession.swift`. The Network session creates the window’s page state. The composition root supplies the shared model, a callback for the panel, and a reader for the current run’s worker IDs. The session is installed once per window. The snapshot and wall still read current values whenever they draw, and approval countdowns remain in the page.

The Network session supplies its observed hosting summary and saved-server state to Network's toolbar. The generic shell keeps the shared chrome contract. The host menu appears only when the service supplies hosting controls. The toolbar tests cover host visibility and the profile separator under both sidebar placements.

The Network snapshot projects the server facts the shell reads: identity, display name, online status, and the handle used for the fixed profile. The full server summaries stay in Network. The server projection test checks name and health parity with the live model and verifies that the fixed profile still uses the first signed-in handle.

The Network window session interprets inbox IDs and opens exact approval reviews from the inbox and wall. It returns the destination place to the shell and changes only its own page selection. The live fixture checks both entry points, including a shared approval ID on different servers, worker and malformed IDs, and the tray's existing route.

The Network session owns the live window's viewer on the shared model. A repeated appearance or disappearance does not consume another window's viewer, and reopening takes a new viewer. Repo and worker Share actions take the window's Network model, preserving the shared tray grant flow and the existing fallback for a fixed preview. The live page tests check independent window lifetimes and menu availability for both resource types.

Network supplies the remote wall band, the read-only worker zoom, and the control and suggestion dock through the window composition root. Each surface keeps the session's existing hand-off and review routing, and the band keeps its own hold on the wall feed. The window still places the surfaces and owns keyboard return to an available tile or local pane. The live Network and wall tests cover focus key order, exact routes, and the unchanged remote work and control projections. [Network wall surfaces](../../Sources/AgentCommander/NetworkWallSurfaces.swift) · [Live tests](../../Tests/AgentCommanderTests/NetworkPagesLiveTests.swift)

The live Network session binds the window route catalog and Network item handlers to the same shared model and the same typed page state. The composition root connects Teams’ resource Share action to the Network session, which prepares the grant for the supplied resource and server and opens Shared in that window. The tray keeps its route and another window keeps its own selection. The live tests cover valid and missing routes, exact grant drafts, and independent window selections. [Network window session](../../Sources/AgentCommander/NetworkWindowSession.swift) · [Live tests](../../Tests/AgentCommanderTests/NetworkPagesLiveTests.swift)

The tray converts a page to the existing window-opening Command before it calls the router. Network’s exhaustive adapter handles its own pages and passes Teams cases through the composition root to Teams. The router keeps only the resulting place, server, and item, so it can still reopen the window and deliver the last waiting request. Watch and Control keep their separate window links, and composers stay in the tray. [Network route adapter](../../Sources/AgentCommander/NetworkWindowRoutes.swift) · [Teams route adapter](../../Sources/AgentCommander/TeamsWindowRoutes.swift) · [Routing tests](../../Tests/AgentCommanderTests/CommanderWindowRouterTests.swift)

Network supplies the inbox's approval, access and friend rows and their review details from its window session's typed inbox snapshot. Its window session resolves an answer against the exact request ID and server, opens the existing Access Review grant sheet, and returns the Network action to run. Needs You keeps pending actions, failures and transient outcomes; only friend requests need a window-held outcome because the Network model already holds answered approvals and access requests. The Network action specifies the same hold as the Network model. The existing inbox and live page tests cover the projection, exact routing and hold behavior. [Network inbox adapter](../../Sources/AgentCommander/NetworkInbox.swift) · [Live tests](../../Tests/AgentCommanderTests/NetworkPagesLiveTests.swift)

The shell reads the waiting approval count and Teams navigation reads the workspace ID, name, and claim count. Network keeps the requests, retained answers, and resource names in its inbox snapshot. Needs You asks its own window session for rows at the page’s current time, so countdowns continue to update. The live fixture checks that another window cannot read that request's row or detail.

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
