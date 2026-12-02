# Harnesses

The Harnesses mode lists the AI harnesses this Mac can run, shows whether each one is installed and signed in, and signs one in with its own login command. Issue: ryanhelms/agent-commander#60.

## Increment 1 (this change)

- The service owns the harness catalog, the status probes and the change watches (`internal/harness`).
- The cockpit reads one live stream and draws the Harnesses mode from it.
- Sign in and Install run the harness's own command in a dedicated tmux session. The cockpit attaches to it with the native terminal viewer. Credentials never pass through Commander.
- Status changes reach the cockpit within about 2 s of a login or logout, without running any status command on a timer (see "How status stays current").

Later increments: SSH and headless hosts, update checks with the latest version, usage limits, catalog delivery through the signed adapter catalog refresh, worker sign-in warnings for additional launch paths, and Add your own harness (built on the ACP profile registry).

Codex runs in Commander only with `AGENT_COMMANDER_CODEX_PROFILE` set to a dedicated profile. Without it, the page reports Codex sign-in as unknown and says why.

## API (owner socket only)

Every route refuses an `Authorization` header and hosted callers, like the other owner-only routes.

| Route | Does |
|---|---|
| `GET /v1/harnesses` | Returns the current list. |
| `GET /v1/harnesses/events` | Server-sent events. The first frame is the full list; a frame follows each change. A `: heartbeat` comment every 10 s. |
| `POST /v1/harnesses/{id}/check` | Starts or joins a fresh probe for this harness and returns its status. |
| `POST /v1/harnesses/{id}/login` | Starts the harness's login command in its own tmux session and returns a terminal attachment. |
| `POST /v1/harnesses/{id}/install` | Installs an absent harness using its catalog command and returns a terminal attachment. A configured native executable takes precedence over the catalog installer. |
| `PUT /v1/harnesses/{id}/settings` | Body `{"enabled": bool, "default_model": "…"}`. Saves settings for launch admission, then returns this harness's status. |

The local service checks the saved Enable setting before creating a managed run or worker with a Harnesses entry. A disabled entry refuses a new launch. The service also refuses a fresh managed launch when the native CLI confirms that sign-in has lapsed. Existing sessions can continue or reattach, and the owner can still sign in or change the setting. A separate host applies its own settings. The saved default model applies to fresh local managed Claude and Codex runs and workers. Resumed sessions continue under their provider's resume policy.

A list frame and `GET /v1/harnesses` share this shape:

```json
{
  "harnesses": [
    {
      "id": "claude",
      "name": "Claude Code",
      "vendor": "Anthropic",
      "kind": "agent",
      "group": "vendor",
      "website": "https://claude.com/claude-code",
      "managed": true,
      "verified": true,
      "installed": true,
      "executable": "/Users/me/.local/bin/claude",
      "version": "2.1.332",
      "auth": {
        "state": "signed_in",
        "account": "me@example.com",
        "plan": "max",
        "method": "claude.ai",
        "expires_at": "2026-12-23T09:55:41Z",
        "source": "status_command",
        "detail": ""
      },
      "acp": { "adapter": "claude-agent-acp", "installed": true, "mode": "acp" },
      "install": { "available": true, "display": "npm install -g @anthropic-ai/claude-code" },
      "login": { "available": true, "display": "claude auth login" },
      "settings": { "enabled": true, "default_model": "" },
      "models": ["opus", "sonnet", "haiku"],
      "checked_at": "2026-11-26T22:40:00Z",
      "changed": "auth"
    }
  ]
}
```

Field values:

- `kind`: `agent` (a coding harness) or `runner` (a local model runner such as Ollama).
- `group`: `vendor`, `open_source`, `ide` or `runner`. The cockpit may use it to order Available.
- `managed`: Commander can start runs with it today (Claude Code and Codex).
- `run_blocker`: present only on a managed harness that cannot start a run now. It holds the launcher's own reason, for example a missing adapter or Codex profile. The cockpit shows it in the inspector, and the New run sheet disables the harness whenever it is present, whatever `auth.state` says.
- `verified`: the probe was checked against the real CLI. An unverified harness reports sign-in from its credential files only, and `auth.source` says so.
- `auth.state`: `signed_in`, `signed_out`, `expired`, `not_required` (runners), `unknown` (installed, but no way to tell), or `not_installed`.
- `auth.source`: `status_command`, `credential_file`, `environment` (an API key variable is set) or `none`.
- `plugin`, `plugin_version` and `accent`: present only on a harness a third-party plugin contributes (see "Harnesses from plugins"). `accent` is the contributed default accent, `#RRGGBB`.
- `acp.mode`: `acp`, `legacy` (Claude Code in tmux without its adapter), `adapter_missing` (Commander needs the adapter to run this harness and cannot find it) or `unsupported` (no ACP adapter in the catalog). The service looks for an adapter where `internal/provider` does: `AGENT_COMMANDER_CLAUDE_ACP` or `AGENT_COMMANDER_CODEX_ACP`, then `AGENT_ACP_HARNESS_DIR`, then `PATH`.
- `changed`: present only in a stream frame, on the harnesses that changed since the previous frame: `installed`, `auth`, `version`, `settings`, or `plugin` when a plugin's harness changes its name, models, accent or version. The cockpit raises a Needs you item and a macOS notification when a confirmed sign-in is followed by `signed_out` or `expired`. An `unknown` result carries forward the previous sign-in or active alert until the next conclusive result. A malformed Claude response or a Codex configuration error is unknown. Codex launch admission still requires a successful native status check.

A terminal attachment, from login and install:

```json
{ "harness_id": "codex", "purpose": "login", "socket_path": "/private/tmp/tmux-501/ac-…-login", "session_id": "$3" }
```

After the command exits, its terminal keeps the output visible until Return closes the session. The service rechecks the harness when that specific tmux session ends, even if another session has already taken its name.

A managed Codex sign-in session is keyed by the selected profile's resolved path and physical directory identity. The service adopts only a session for that profile. Before invoking Codex, the tmux pane verifies that its working directory and `CODEX_HOME` still refer to that same private directory.

## How status stays current

On macOS, the service subscribes to FSEvents for credentials, configured harness paths, and installation directories. A Keychain change wakes the monitor to re-read the default Claude Code item's modification date. That query reads only attributes. When `CLAUDE_CONFIG_DIR` selects another Claude account, the status and sign-in commands use that configuration and the watcher follows its credential file. A Keychain event asks Claude Code to check the selected account. It also asks Codex to check its configured managed profile, which can use Keychain storage. The monitor compares the current fingerprints and rechecks the harnesses they affect.

The service also uses native vnode notifications for managed Claude and Codex credential files, harness and ACP executables, and executable search directories. File watches detect in-place changes, including permission changes. Directory watches detect creation, removal, and atomic replacement and let the monitor attach to the new file. These watches open metadata-only descriptors and still use fingerprint checks before starting a probe. The test suite verifies native stream registration and checks status changes from real file events. To diagnose delivery from the host's FSEvents daemon separately, run `AGENT_COMMANDER_FSEVENTS_DIAGNOSTIC=1 go test ./internal/harness -run '^TestDarwinStatusWatcherFSEventsDaemonDelivery$' -count=1`.

A one-shot deadline handles the next stored token expiry or an event deferred during the minimum interval between probes. The same status stream also carries changes after a login or install session ends and when the cockpit asks for an activation check. Headless builds retain periodic file comparisons.

For a signed-in managed Codex profile, the service reads the optional ChatGPT email and plan through the local Codex App Server. The status stream publishes sign-in before that bounded metadata read. It fingerprints the configured credential files and the identity and permissions of the profile directory. App Server database and log writes leave the credential fingerprint alone. The next signed-out frame clears the account fields. The request asks Codex to use its current account information and leaves token refresh to Codex.

The native sign-in check uses the same resolved managed directory for its working directory and `CODEX_HOME`. If that directory is unavailable, the service skips the auth command. If the directory changes during the sign-in check, the result is unknown until the monitor rechecks. If it changes during the optional account lookup, the service discards the account result.

When the native probe confirms that a managed profile has lost sign-in, the owner run views and cockpit workspace flag workers whose live tmux runners use that physical profile. The runner records an opaque profile identity tied to its pane and process. An inconclusive check within the same profile preserves the last conclusive state. A replacement profile starts with its own observation. Successful sign-in clears the flag. The service keeps warnings out of persisted worker state and worker-scoped views, and preserves any worker error. It rechecks pane liveness only while a warning is visible, without polling credentials.

This covers managed Codex and directly launched local Claude ACP with the verified npm adapter version 0.109.1. Before marking a Claude runner, Commander confirms first-party stored sign-in through the adapter's native CLI and verifies that managed settings leave its probe environment equivalent to the session environment. The Claude profile identity includes both the physical directory and the exact default or explicit selector because the selector can affect the Keychain item name.

## Catalog

`internal/harness/harnesses.json` is embedded in the service. Each entry names its binaries, install command, login command, status probe, credential locations and ACP adapter. Moving it into the signed adapter catalog refresh is a later increment.

## Harnesses from plugins

The Harnesses system plugin (`commander.harnesses`, `internal/service/harnesses_plugin.go`) declares the `harnesses.entries` extension point with [harness-entry.schema.json](../plugin-api/harness-entry.schema.json). A third-party plugin adds a harness by contributing an entry. The harness runs through an ACP adapter shipped in the plugin's package:

```json
{
  "contributes": {
    "harnesses.entries": [{
      "id": "acme.echo.agent",
      "name": "Echo",
      "accent": "#2DD4BF",
      "binaries": ["echo-cli"],
      "acp": { "command": "bin/echo-acp", "args": ["--stdio"] }
    }]
  }
}
```

- **ID.** It starts with the plugin's ID and a dot, so it never names Claude, Codex, a catalog harness or another plugin's harness. When two plugins contribute the same ID, neither gets it. The Plugins page reports both refusals as the plugin's problem.
- **Listing.** The list and the stream carry the entry while the plugin is enabled and its files match their pinned digest. The service runs nothing to check it. It looks up `binaries` on `PATH` for `installed`; with no `binaries`, `installed` follows the adapter. `acp.installed` says whether the adapter is an executable file in the package. `auth.state` is `unknown` (Commander does not read the harness's sign-in) or `not_installed`. Install and Sign in are unavailable, because an entry carries no install, login or status command and no credential paths.
- **Settings.** `PUT /v1/harnesses/{id}/settings` accepts a contributed ID and checks `default_model` against the entry's `models`. The settings stay in `harness-settings.json`.
- **Runs.** A run names the harness ID as its client. Only an owner launch on this Mac starts it. A coordinator cannot start one, a coding assignment is refused, and an SSH host still runs Claude. The runner starts the adapter through `agentctl plugin-acp`. That checks the plugin again (enabled, the same version and digest the session was bound to, the adapter inside the package after symbolic links resolve), then starts the adapter with a plugin process's environment: the base allowlist, the plugin's `env_allow`, `HOME` set to the plugin's data directory, and none of Commander's token, socket or other `AGENT_COMMANDER_*` settings. Like every registered ACP profile, the adapter is offered the Commander MCP server with the worker's own token. Disabling or removing the plugin stops a running adapter within about a second. An update leaves a running adapter alone: the next launch uses the new version, and a reattach to a session the old version wrote is refused.
- **History.** A plugin's session has the harness instance `local-profile-<id>` and no history reader yet.

