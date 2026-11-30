# Plugin platform: phase 5 and the remaining work, in two lanes

Status: proposed. Plan only; no product code. Written against `develop` at `30a8bd9`. Tracking: [#358](https://github.com/ryanhelms/agent-commander/issues/358). It replaces the "re-planning needed" steps in the [implementation plan](PLUGIN-PLATFORM-IMPLEMENTATION.md#phase-5-stopped-at-the-cockpit-screen-re-planning-needed-plan-only). The owner has authorized the redesign.

**Two developers, A and B, each with their own coding agents.** Lane A owns the Mac app. Lane B owns everything else. They have no files in common.

Items marked `N1` to `N17` have no issue yet. They get one when the owner approves the batch.

## 1. Before the lanes start

Do these in order. Nothing in lane A starts until all three are done.

| Order | What | Why | Who |
| --- | --- | --- | --- |
| 1 | **Decide PR [#241](https://github.com/ryanhelms/agent-commander/pull/241)** (issue [#237](https://github.com/ryanhelms/agent-commander/issues/237)): merge it, close it, or cut it into pieces that lane A takes after the redesign. | It is a draft touching about 100 files, including every file the redesign moves. | Owner |
| 2 | **`N1` Make Pretty the only transcript view.** Remove Terminal and Console; keep views pluggable. | It deletes code the redesign would otherwise move, and edits the same files. | Its own session (in progress) |
| 3 | **`N2` Split the shared files by lane** (section 4). | Both lanes would otherwise edit the same allow-list. | Lane B, first PR |

`N1` also makes three older statements obsolete, and its PR rewrites them: "Console, Terminal and Pretty unchanged" in [#291](https://github.com/ryanhelms/agent-commander/issues/291), "Console stays frozen" in item 6.9, and architecture open point 4. The harness sign-in sheet is not a transcript view, so it and SwiftTerm stay. Whether the read-only terminal route and `agentctl terminal observe` stay is the owner's open question.

## 2. The cockpit redesign

### What blocks phase 5

407 kernel references to features remained when phase 5 stopped. Most sit in three files that share one object graph: `CockpitView.swift`, `ShellLive.swift` and `CockpitModel.swift`. `CockpitScreen` (about 1,900 lines) holds the wall, the request drawer and stack, keyboard focus, key handling and the data reactions. `CockpitPresentationState` holds the selection and page state of every feature.

### Target

```
Kernel (names no feature)                 System plugins
┌──────────────────────────────┐          ┌───────────────────────────────┐
│ ServiceConnection            │          │ Agents: wall, zoom, groups,   │
│ WindowShell: frame, places,  │◄─────────│   runs model, composer        │
│   toolbar, page router       │ session  │ Needs you: drawer, stack, PiP │
│ one focus order              │ per      │ Network, People, Teams, Hosts │
│ overlay host                 │ window   │ Harnesses, Plugins, Settings  │
│ command dispatch             │          └───────────────────────────────┘
└──────────────────────────────┘
```

Plugins never import each other's screens. They meet through two kernel values: the existing open request (`CommanderOpenRequest`) and a new neutral attention entry (who asks, which target, urgency, verbs).

### Five seams, added in this order

Each step keeps the app working and shows no visible change.

| Step | Seam | What it replaces | Risk |
| --- | --- | --- | --- |
| 1 | A command carries its ID, handler and enablement. The kernel keeps only the mode keys. | Feature cases in `CockpitCommand`; the `perform` switch | Low to medium |
| 2 | `makeWindowSession(host)` on `CommanderSystemPlugin`: the session owns its selection, model, follow task, navigation figures, pages and fallback place. | Feature fields in `ShellContext`, `ShellNavigationState`, `CockpitPages`, `CockpitPresentationState` | Medium: restore and links can break silently |
| 3 | A session supplies its toolbar items, environment, sheets and link handlers. Scenes are listed in one root file, as `SystemPlugins.all` is, because SwiftUI scenes are static types. | `AgentCommander.swift` and `SingleInstanceLaunch.swift` naming features | Medium |
| 4 | An overlay host with layers (inline, drawer, floating, sheet, panel) and **one focus order the shell owns**. A focus target is (plugin ID, opaque key). | The drawer, stack and PiP inside `CockpitScreen`; three `@FocusState` values | High |
| 5 | The wall moves into the Agents session. | The rest of `CockpitScreen`; run types in `Components.swift` and `Organisms.swift` | High |

Rejected: marking `CockpitView.swift` as a feature file (the check forbids it, and nothing would move); a message bus between plugins (direct calls through the host are enough).

### Decisions this plan takes, open to the owner

- `AGUIValue`, `AGUIEventStreamParser`, `AGUIStreamError` and the stream's sleep are kernel types: a JSON value and an event-stream parser.
- The generic lamp, avatar, band, field and output-well components that the shell and page renderer draw join the kernel vocabulary under neutral names.
- The plugin settings form types the page renderer draws are kernel types.

### Service half

`Worker`, `Run`, `Question`, `LaunchSpec`, `database` and the `service` struct name features. Each feature registers a **state section**; the kernel marshals the sections into the same top-level keys of `state.json`. The file format, the whole-state rollback, the HTTP API and the JSON feed do not change. The workspace feed's `runs` member comes from the Agents section. The alternative, embedding feature structs in `database`, keeps the format but still names every feature, so it is rejected.

### Gate for steps 4 and 5

`N5` records the current keyboard focus order and captures first. Steps 4 and 5 merge only after a visual and keyboard check against it, in the running app. Do not use VoiceOver.

The kernel check does not see types declared inside kernel files. So each item below also names the declarations that must be gone.

## 3. Items

Roles: **UI** = Claude (loads `frontend-design`; SwiftUI views and design). **Eng** = Codex (everything else, including non-UI Swift). **Verify** = Codex through Computer Use, by the developer who did not write the change.

"Check passes" means: `make test` and `make test-native` pass, and the allow-list entries the item names are deleted, not moved.

### Lane A: the Mac app

| Item | Role | After | Acceptance | Verification |
| --- | --- | --- | --- | --- |
| `N6` Shared vocabulary | UI + Eng | `N2` | The decisions above are applied; no entry for them remains in `PluginPage*`, `NetworkPageMolecules`, `ThemeAtoms`, `ContributionMirror`, `ServiceClient` | Check passes; gallery renders unchanged |
| `N7` Step 1: commands | Eng + UI | `N6` | `CockpitCommand` has no feature case; every key does what it did | Shortcut tests unchanged; each key pressed in the app |
| `N8` Step 2: window sessions | Eng + UI | `N7` | `ShellContext`, `ShellNavigationState` and `CockpitPages` have no feature member; follow tasks live in sessions | Selection restore and every `agentcommander://` link, cold and warm |
| `N9` Step 3: toolbar, scenes, environment, links | UI | `N8` | `AgentCommander.swift` and `SingleInstanceLaunch.swift` have no entry | Menu bar item, Settings, sheets and second-launch handoff |
| `N10` Step 4: overlay host and focus order | UI | `N9`, `N5` | Drawer, stack and PiP are drawn by Needs you through the host; the shell holds the only focus order | Keyboard order and captures match `N5`, in both themes and at minimum width |
| `N11` Split the window model | Eng | `N8` | `CockpitModel`, `CockpitContent` and `CockpitActions` name no feature or are gone; `Run` and `Worker` leave `ServiceClient.swift` | Check passes; reconnect and host switch in the app |
| [#315](https://github.com/ryanhelms/agent-commander/issues/315) 5.2, step 5: the wall | UI | `N10`, `N11` | No 5.2 entry (151 today) | Wall, zoom, groups, split, keyboard and captures match `N5` |
| [#317](https://github.com/ryanhelms/agent-commander/issues/317) 5.4 Needs you | UI | `N10` | No 5.4 entry (23) | Drawer, queue, PiP, link to a request |
| [#319](https://github.com/ryanhelms/agent-commander/issues/319) 5.6 Network and tray | UI | `N10` | No 5.6 entry (72) | Network pages, tray, remote tiles on the wall |
| [#321](https://github.com/ryanhelms/agent-commander/issues/321) 5.8 People | UI | `N9` | No 5.8 entry (11) | Presence, admin, invite window |
| [#322](https://github.com/ryanhelms/agent-commander/issues/322) 5.9 Teams | UI | `N9` | No 5.9 entry (8) | Workspace pages and tray links |
| [#324](https://github.com/ryanhelms/agent-commander/issues/324) 5.11 Hosts | UI | `N9` | No 5.11 entry (3) | Host switch changes every request's service |
| [#326](https://github.com/ryanhelms/agent-commander/issues/326) 5.13 Plugins, Settings, Appearance | UI | `N10` | No 5.13 entry (38) | Install, consent, grant, enable, Preferences |
| `N12` Harness entries, app half | UI + Eng | `N9` | No Harnesses entry under `Sources/` | Sign-in sheet, accents, adapter updates |
| [#329](https://github.com/ryanhelms/agent-commander/issues/329) 5.16 one client | Eng | all lane A moves | No 5.16 entry (16); the client is generated from the route table. **The owner line changes from Claude to Codex** | Check passes; every stream reconnects |
| `N13` New run offers Codex (defect) | UI + Eng | #315, `N3` | The New run form can start a Codex coordinator when its profile is ready, and says why when it is not | Start one from the app |
| [#305](https://github.com/ryanhelms/agent-commander/issues/305) 3.14 remove MQTT panel | UI | [#304](https://github.com/ryanhelms/agent-commander/issues/304) | No `adag.mqtt` in `Sources/` | Then #306 |
| [#336](https://github.com/ryanhelms/agent-commander/issues/336) 6.5 request kinds | UI | #317 | The drawer and PiP draw a tool approval as its call card | A write call from a fixture plugin |
| [#341](https://github.com/ryanhelms/agent-commander/issues/341) 6.10 wall tiles and work lists | UI | #315 | Plugin tiles have their own group and focus; `wall.work_lists` draws | Fixture plugin on a run with workers |
| [#344](https://github.com/ryanhelms/agent-commander/issues/344) 6.13 search and onboarding | UI | `N8` | The live window places search providers and onboarding steps, after an approved mockup | One fixture per point |
| [#72](https://github.com/ryanhelms/agent-commander/issues/72), [#19](https://github.com/ryanhelms/agent-commander/issues/19), [#51](https://github.com/ryanhelms/agent-commander/issues/51), #237 | UI + Eng | #315 | Their own criteria. #51's boxes are ticked: check and close it. Service work they need goes to lane B as a new issue | Their own |

Left out of 6.9 and 6.11 when they closed, and not planned here: the result symbol in a Pretty activity line, and keyboard selection in the slash command list.

### Lane B: service, tools, relay, releases and verification

| Item | Role | After | Acceptance | Verification |
| --- | --- | --- | --- | --- |
| `N2` Split shared files | Eng | `N1` | Section 4 files exist; the kernel check reads them; `KERNELCHECK_PRUNE=1` rewrites each separately | `make test` |
| `N3` Managed Codex coding workers (defect) | Eng | `N2` | A Codex worker can edit, test and commit in its own worktree inside Commander, with the same limits as a Claude coding worker | A real coding assignment, with refusals for paths and network outside its limits |
| `N4` State sections | Eng | `N2` | `Worker`, `Run`, `Question`, `LaunchSpec` are not declared in kernel files; `state.json` is byte-compatible | Load, mutate and reload a recorded older state; rollback test |
| [#316](https://github.com/ryanhelms/agent-commander/issues/316) 5.3 Agents service | Eng | `N4` | No 5.3 entry (26) | Route table unchanged; run, reattach and restart |
| [#318](https://github.com/ryanhelms/agent-commander/issues/318) 5.5 Needs you service | Eng | `N4` | No 5.5 entry (1) | Elicitation tests |
| [#323](https://github.com/ryanhelms/agent-commander/issues/323) 5.10 Teams service | Eng | `N4` | No 5.10 entry (1) | Older state with a hand-off loads |
| `N14` Harness entries, service half | Eng | `N4` | No Harnesses entry under `internal/` | Claude, Codex and a plugin harness launch |
| [#327](https://github.com/ryanhelms/agent-commander/issues/327) 5.14 tools and companions | Eng | `N4` | No 5.14 entry (1); composition roots name no integration | Grants and companion probe |
| [#328](https://github.com/ryanhelms/agent-commander/issues/328) 5.15 `agentctl` start-up point | Eng | `N4` | No 5.15 entry (2) | `agentctl serve`, local and hosted |
| [#330](https://github.com/ryanhelms/agent-commander/issues/330) 5.17 close the check | Eng | both lists empty | Allow-lists are empty and the test refuses a new entry | `make test` |
| `N15` Network from a terminal (defect) | Eng | none | An owner can read the board and hand-off status without a managed coordinator, with owner auth and no new grant to agents | Read both from a terminal |
| `N16` Terminal test leaves tmux servers (defect) | Eng | `N1` | After `AGENT_COMMANDER_TEST_TMUX=1` tests, no `ac-*` tmux server or fixture model process remains, also on failure. Obsolete if `N1` removes the test | Run it, then list processes |
| [#303](https://github.com/ryanhelms/agent-commander/issues/303) 3.12, [#333](https://github.com/ryanhelms/agent-commander/issues/333) 6.2 | Eng | none | A template plugin installs from its release; the app lists the index | Release install and Browse |
| [#304](https://github.com/ryanhelms/agent-commander/issues/304) 3.13 | Eng, other repository | owner's word | Its own criteria | Conformance suite |
| [#347](https://github.com/ryanhelms/agent-commander/issues/347) 7.1 | Eng | none | A tool plugin runs on a Linux host and is called from the Mac | The SSH path on a lab host |
| [#354](https://github.com/ryanhelms/agent-commander/issues/354) to [#357](https://github.com/ryanhelms/agent-commander/issues/357) L.1 to L.4 | Eng | #330, and a decision each | Their own | Their own |
| [#193](https://github.com/ryanhelms/agent-commander/issues/193), [#245](https://github.com/ryanhelms/agent-commander/issues/245), [#247](https://github.com/ryanhelms/agent-commander/issues/247), [#370](https://github.com/ryanhelms/agent-commander/issues/370), [#50](https://github.com/ryanhelms/agent-commander/issues/50), [#54](https://github.com/ryanhelms/agent-commander/issues/54), [#56](https://github.com/ryanhelms/agent-commander/issues/56), [#58](https://github.com/ryanhelms/agent-commander/issues/58), [#60](https://github.com/ryanhelms/agent-commander/issues/60) | Eng | none | Their own. App work they need goes to lane A | Their own |

Verification items, all lane B:

| Item | When | Open points it must settle |
| --- | --- | --- |
| `N5` Baseline record | now, before `N6` | Keyboard focus order, captures of every mode, tray and PiP |
| [#285](https://github.com/ryanhelms/agent-commander/issues/285) 1.11 | before `N7` | The app-menu differences (failed) |
| [#291](https://github.com/ryanhelms/agent-commander/issues/291) 2.6 | after `N1` | Theme, layout and accessibility-setting matrix; tray |
| [#300](https://github.com/ryanhelms/agent-commander/issues/300) 3.9 | now | Recorded PASS: confirm and close |
| [#313](https://github.com/ryanhelms/agent-commander/issues/313) 4.7 | after [#303](https://github.com/ryanhelms/agent-commander/issues/303) | Signed release install |
| [#346](https://github.com/ryanhelms/agent-commander/issues/346) 6.15 | after lane A moves | The NOT CHECKED rows for 6.3, 6.4, 6.6, 6.8, 6.10, 6.11, 6.13 |
| [#353](https://github.com/ryanhelms/agent-commander/issues/353) 7.7 | after #347 | Two machines, including the recipient view of 7.4 |
| [#331](https://github.com/ryanhelms/agent-commander/issues/331) 5.18 | last | Every mode against `N5` |
| [#306](https://github.com/ryanhelms/agent-commander/issues/306) 3.15 | after #305 | MQTT page |

Not planned and without issues, because each needs a new decision first: host enable, disable, update and remove; Linux release assets for host deploys; history for plugin harnesses; delivery of `publish` events; state sections for third parties; release attestations; use of agent packs and of version-control entries.

## 4. Files: one owner each

| Lane A only | Lane B only |
| --- | --- |
| `Sources/` except `*.generated.swift` | `cmd/`, `internal/` except the two app files below, `harness/`, `multiplayer/` |
| `Tests/AgentCommanderTests/`, `Package.swift` | `plugin-api/`, and `Sources/**/*.generated.swift` |
| `DESIGN.md`, `design/system/`, `design/mockups/`, `.codex/rules/DESIGN.md` | `go.mod`, `Makefile`, `.github/`, `packaging/`, `deploy/` |
| `internal/kernelcheck/allowlist.app.txt`, `owners.app.txt` | `kernelcheck_test.go`, `allowlist.service.txt`, `owners.service.txt` |
| `design/decisions/app.md` | `design/PATTERN-DECISIONS.md`, `design/PLUGIN-PLATFORM*.md`, `CHANGELOG.md`, `AGENTS.md`, other `.codex/rules/`, `README.md` |

`N2` creates the split allow-lists, owner files and `design/decisions/app.md`. `N1` lands before the split and is the one change allowed to cross it.

Rules at the boundary:

- **The contract is frozen for phase 5.** Lane B's refactors keep routes and JSON identical. A contract change is its own lane B PR, merged only with `make generate` and `make test-native` passing.
- **A lane never edits the other's file.** It opens an issue, or states the exact text in its PR (changelog entries).

## 5. Merge order

| Wave | Lane A | Lane B |
| --- | --- | --- |
| 0 | #241 decision, then `N1` | `N2`, `N5` |
| 1 | `N6`, `N7` | `N3`, `N4`, `N15`, `N16` |
| 2 | `N8`, `N9` | #316, #318, #323, `N14` |
| 3 | `N10`, `N11` | #327, #328, #303, #333 |
| 4 | #315, #317, #319, #321, #322, #324, #326, `N12` | #347, #353 |
| 5 | #329, then follow-ups | #330, #346, #331 |

Dependencies across lanes: `N1` and `N2` before everything; `N5` before `N10`; `N3` before `N13`; #330 needs both allow-lists empty; #305 needs #304.

Lane A is one chain: its items edit the same files until wave 4, so its agents work one item at a time. Lane B's items after `N4` run in parallel.

## 6. Coordinate over Commander, and record what fails

The work is also the test of Agent Commander between two people. Email starts it once. After that, requests travel Commander to Commander.

### Who runs where

- **Coordinator and workers are Codex**, except UI work, which is Claude.
- **Today Commander cannot do that for engineering.** A managed Codex session is read-only: no shell, no network, no file writes. Coding workers require Claude. So until `N3` lands, each developer runs a Codex coordinator in Commander for coordination, research and review, runs Codex engineering outside Commander in the item's agentflow worktree, and uses a Commander Claude worker only for UI.
- The New run form starts Claude Code or a plugin harness only, so start the Codex coordinator from a terminal (not tried while planning):

```bash
agentctl run --client codex /path/to/checkout "Coordinate lane work and answer the other developer"
```

It needs the dedicated Codex profile in the README ("Opt in to managed Codex"), set before the service starts.

### Set up once, on both Macs

1. Reload the same `develop` revision. Check it with the `app.build` action.
2. Share the coordinator's agent resource, anchored on this repository, and grant the other developer `agent.message`, `agent.handoff`, `agent.status`, `agent.result` and `app.build`.
3. Create one Teams workspace for the work, with a board card per item and a claim for your lane.

### Per item

1. Take the card. Start the issue's worktree.
2. Open the PR into `develop`.
3. Send a hand-off asking the other developer to verify, with the full commit as the expected evidence.
4. They run the verification and return the result over the hand-off.
5. The author merges after CI passes and the result is on the PR.

### Record defects as they happen

Every refusal, missing control, stale state, unexplained delay or manual workaround gets an issue linked to the coordination tracking issue (`N17`), with: what you tried, what happened, the build revision, and the receipt state. Leave out names, handles, paths, hosts and addresses. If Commander cannot carry a message, post it on the PR and file that failure.

Found while planning (not yet exercised end to end):

| Finding | Item |
| --- | --- |
| Managed Codex cannot write code; coding workers require Claude | `N3` |
| The New run form cannot start a Codex coordinator | `N13` |
| Board and hand-off tools exist only inside a managed coordinator | `N15` |
| Tmux servers from the opt-in terminal test were still running days later (cause not confirmed) | `N16` |
