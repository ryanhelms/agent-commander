# Plugin platform demo

From the checkout root on macOS, use the normal `make app` prerequisites, plus Python 3, Node and tmux. The build uses this checkout and ad hoc signing. The demo uses a scripted ACP agent, local plugins and a Unix socket.

```sh
demo=examples/plugins/demo/demo.py
"$demo" start
demo_home=…  # Paste the Demo home path printed by start.
"$demo" install "$demo_home"
"$demo" verify "$demo_home"
```

`verify` exercises the API, including one approved sample note, and returns page sharing to off. To do the walkthrough, run the app command printed by `start` in another terminal. It launches the demo bundle with its own bundle identifier and home.

| Feature | Walkthrough |
| --- | --- |
| Web panel | In **Plugins**, open **QA web panel**. Click **Say ready** and **Send qa.panel.ping**. The panel prints the bridge responses. |
| Write approval | Run `"$demo" scenario "$demo_home" write`. Within five minutes, open **Needs you**, select the pending tool call, review the arguments and click **Allow** or **Refuse**. **QA guard log** shows whether the note was written. |
| Observe and veto hooks | Run `"$demo" scenario "$demo_home" block-tool` or `"$demo" scenario "$demo_home" block-run`. Open **Needs you** for the block and **Plugins → QA guard log** for the decisions and observed run outcomes. For a timeout, use `slow-run`, click **Allow once** on that block, then repeat `slow-run` within ten minutes. |
| Pretty results | Run `"$demo" scenario "$demo_home" render`. In **Agents**, open the new run, select its coordinator. Its console is Pretty, the only console view. Expand the tool results to see a table, link list, key-value list, diff, tree and image. The links are sample data. |
| Toolbar readouts | Look for **QA sync** and **QA build** in the main toolbar. Click **QA sync** to open the board and watch the readout change. |
| Shared declarative page | Open **Plugins → QA shared notes**. Then open **Plugins → Installed**, select **QA surfaces**, and toggle **Share its pages with people** in the inspector. This walkthrough shows the owner's page and setting. A recipient view requires a relay, another account and a Watch grant. |

Quit the demo app before stopping. `stop` leaves the isolated files for inspection. `purge` stops the demo and removes its home, including the bundle and notes.

```sh
"$demo" stop "$demo_home"
"$demo" purge "$demo_home"
```

## Provisional mockups awaiting the owner's approval

The [implementation plan](../../../design/PLUGIN-PLATFORM-IMPLEMENTATION.md#decisions-taken-for-the-single-branch-build) lists the declarative page renderer and navigation templates (3.2, 3.6), install consent and Browse/Updates (4.6, 6.3), blocked operations and the web panel (6.7, 6.8), wall tiles and PiP rows (6.10), and recommendations (7.4). The Pretty, composer, context-menu and shell contributions (6.9, 6.11, 6.13) also await approval. The walkthrough covers a subset of these surfaces.

## Decisions awaiting the owner's review

- **Page sharing (7.5).** Sharing is off by default and the owner opts in per plugin. Anyone holding a Watch grant on any one of the owner's shared workers can see the shared plugin's declarative pages. Page commands also require a current Control hand-over.
- **Plugin deploy (7.1).** Deploy sends the existing enabled, consented package as-is. The headless host checks identity, digest, consent and the pinned key for a release. It accepts backend contributions and requires a separate project grant for tools. Deploy only installs.
- **Hook Allow once (6.6).** After a hook failure, this lets the next identical operation pass that hook once within ten minutes. Restart clears the allowance. A hook's explicit veto has no Allow once action. Tool write approval still applies.

## Phase 5 remaining work

At the time of this demo, the kernel check allow-list had **407 entries**. See the current [app allow-list](../../../internal/kernelcheck/allowlist.app.txt) and [service allow-list](../../../internal/kernelcheck/allowlist.service.txt). Item 5.17 remains open. Agents and Projects, Needs you, Network and the tray, and Plugins, Settings and Appearance still meet the cockpit code that phase 5 needs to move (5.2, 5.4, 5.6, 5.13). Service state and composition references also remain. The MQTT entries are an exception pending 3.13–3.15. See the [phase 5 breakdown](../../../design/PLUGIN-PLATFORM-IMPLEMENTATION.md#phase-5-stopped-at-the-cockpit-screen-re-planning-needed-plan-only).

## Verification and open checks

- Passed headlessly on macOS: `start`, `install`, `verify`, `scenario slow-run`, `stop` and `purge`, including the app bundle build.
- The demo app command printed by `start` has not been run, so the demo window itself is unverified.
- The walkthrough clicks have not been run against this demo. The plan still records open checks **1.11** (mode and app-menu parity with approved captures) and **2.6** (themes, layouts, accessibility options, transcript modes, tray and PiP). The **Multiplayer tray** and **Pretty render** comparisons remain open.
- The local demo leaves signed release staging, consent, update and rollback, host deployment, relay delivery and recipient permissions for separate verification. See [earlier visual checks and their limits](../../../design/PLUGIN-PLATFORM-IMPLEMENTATION.md#visual-checks-so-far).
