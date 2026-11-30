# Writing an Agent Commander plugin

A plugin gives Commander's coordinators new read tools. It is a folder with a `plugin.json` manifest and a program that serves [MCP](https://modelcontextprotocol.io) over stdio. Write the program in any language. [hello](hello) is a complete example in plain Node with no dependencies. A plugin can also add only themes and layouts, with no program; [harbor](harbor) is that example. [Design and security model](../../design/PLUGINS.md) · [Plugin author guide](../../plugin-api/GUIDE.md): write, test, sign and release a plugin

## Try the example

```sh
agentctl plugin install examples/plugins/hello
agentctl plugin grant example.hello.echo@1 --project /absolute/path/to/checkout --settings '{"greeting":"Howdy"}'
agentctl plugin grant example.hello.project_files@1 --project /absolute/path/to/checkout
```

A running service applies each change at once; no restart is needed. Start a new coordinator in that checkout and ask it to list its project extensions. It finds both tools through `commander_list_tools` and calls them with `commander_call_tool`. A coordinator that was already running keeps the tools it started with.

## Try the appearance example

[harbor](harbor) adds a theme and two layouts and has no program: a compact mode rail, and Harbor deck, a declarative template that pins the inbox over the mode rail's list. Its manifest uses schema 2 and leaves out `runtime`, so install copies the folder, checks the theme and the template, and starts nothing.

```sh
agentctl plugin install examples/plugins/harbor
agentctl plugin list
```

Install refuses a theme that misses a token role, and names each missing role. Nothing needs a grant: a running service publishes the theme and layouts at once, and `GET /v1/plugins/contributions` lists them. To uninstall:

```sh
agentctl plugin remove example.harbor
```

The service withdraws its contributions.

To make your own appearance plugin, start from a copy of the folder:

- **Manifest.** `plugin.json` has `"schema": 2` and `"api": "1"`, and no `runtime`. Each theme and layout ID starts with the plugin ID.
- **Theme.** `contributes.themes` lists each theme's `id`, `title` and `file`. The file holds every role in [theme-tokens.schema.json](../../plugin-api/theme-tokens.schema.json), up to 32 KiB. A color is `#RRGGBB`, a color role of the same theme, or either with `@opacity`. Keep each ink at 4.5:1 or more on every fill it is drawn on.
- **Layout.** `contributes.layouts` names a host `template` (`grouped-sidebar`, `mode-rail` or `needs-you-first`) and a `density` (`comfortable` or `compact`). In place of `template`, `template_file` names a declarative template such as [layouts/deck.json](harbor/layouts/deck.json): one or two columns of the host's parts (`mode-rail`, `brand`, `mode-title`, `inbox`, `mode-places`, `all-places`, `profile`), matching [layout-arrangement.schema.json](../../plugin-api/layout-arrangement.schema.json). The format is provisional. Commander draws every part, and always shows every mode, Needs you and Settings.

## Try the page example

[pages](pages) contributes a Feed place and its declarative page. Commander draws its page from a tree the plugin renders: a header with an Add entry action, figures, a live list that gains an entry every five seconds while the page is open, and an inspector for the selected entry. It is plain Node with no dependencies.

```sh
agentctl plugin conformance --press examples/plugins/pages
agentctl plugin install examples/plugins/pages
```

The [conformance suite](../../plugin-api/README.md#conformance-suite) checks a plugin against the contract. Run it on your own plugin folder before you install or release it.

## Write your own tools

1. Write an MCP server that lists your tools with JSON Schema inputs (`"type": "object"`, no remote `$ref`) and answers `tools/call`. An official SDK handles the protocol, or copy the hand-written loop in [hello/server.mjs](hello/server.mjs).
2. Read the project scope from the call's `_meta`:
   - `_meta["agentcommander/scope"]`: `run_id`, `worker_id` and `project_path`, the resolved checkout the tool was granted to.
   - `_meta["agentcommander/settings"]`: the settings from the grant, already validated against your `settings_schema`.
3. Return structured content or a JSON text block, under 64 KiB, within five seconds. Return `isError: true` with a short message when you decline; the agent sees the message.
4. Write `plugin.json`:

| Field | Meaning |
| --- | --- |
| `schema` | `1` for this table. Schema 2 adds pages, themes, layouts and harnesses; see the [author guide](../../plugin-api/GUIDE.md#2-manifest). |
| `id` | Dotted lowercase, such as `acme.jira`. Your tool IDs must start with it. |
| `version` | Your release, such as `1.2.0`. |
| `name`, `description` | Shown in `agentctl plugin list`. |
| `command` | The program and its arguments. Use a path inside the folder, such as `bin/server`, or a program on `PATH`, such as `node` or `python3`. |
| `env_allow` | Host variables your plugin may read, such as `JIRA_TOKEN`. Everything else is removed. |
| `contributes.tools` | One entry per tool: `mcp_tool` (your MCP name), `id`, integer `version`, `action: "read"`, and optional `description` to override the MCP one. |
| `settings_schema` | Optional JSON Schema for per-project settings. Without it, grants cannot carry settings. |

5. Install it with `agentctl plugin install ./your-plugin`. Install runs your server once to read its tools, so fix anything it reports and install again. Raise a tool's `version` when its input or meaning changes; grants name the exact version. Installing a release that no longer serves an existing grant (a tool's version raised or a tool dropped, or settings the new schema refuses) fails and lists those grants: revoke them, install, then grant again. `data` and `plugin.log` can't be used as a release version.

## What your plugin gets

- **Its own process.** Started on first use, restarted after it exits or misses a deadline, and stopped after fifteen idle minutes. After an upgrade, the old version's process keeps serving the coordinators that started with it, and stops when the last of them ends.
- **A clean environment:** `PATH`, `TMPDIR`, locale, your `env_allow` variables, and `AGENT_COMMANDER_PLUGIN_ID`, `AGENT_COMMANDER_PLUGIN_VERSION`, `AGENT_COMMANDER_PLUGIN_DIR` (your installed files) and `AGENT_COMMANDER_PLUGIN_DATA` (a private writable folder, also `HOME`). It never sees Commander's token or sockets.
- **A log.** Anything you write to stderr goes to `plugins/<id>/plugin.log` in the Commander state directory (`~/Library/Application Support/Agent Commander`, or `$AGENT_COMMANDER_HOME`). Never write logs to stdout; it carries the protocol.
- **Pinned files.** Install records a digest of your folder. If the installed files change, Commander refuses to run the plugin until you reinstall. Keep caches and state in `AGENT_COMMANDER_PLUGIN_DATA`.
