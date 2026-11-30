# Plugin author guide

This guide takes you from an empty folder to a signed release that Commander installs. It is for developers who write a plugin against the [contract](README.md). You need `agentctl`, Node for the examples, and OpenSSL 3 or later to sign a release.

- [Build a page plugin](#1-build-a-page-plugin) and run it through the conformance suite.
- [Manifest](#2-manifest): every field of `plugin.json`.
- [Tools](#3-tools), [themes and layouts](#4-themes-and-layouts), and [harnesses](#5-harnesses): add what your plugin needs.
- [Test](#6-test-with-the-conformance-suite) it.
- [Release](#7-release) it as a signed GitHub release.
- Users [install, consent, update and roll back](#8-install-consent-update-and-roll-back).

This guide does not cover plugin HTTP routes or event subscriptions yet. Plan item 3.5 is building them. Until it lands, do not rely on `contributes.routes`, `contributes.events` or `capabilities.events`.

## 1. Build a page plugin

This builds the [fixture page plugin](../examples/plugins/pages): a Feed place whose page has a header with an **Add entry** action, two figures, a live list that gains an entry every five seconds while the page is open, and an inspector for the selected entry. Commander draws the page; your process answers requests and pushes data.

Make a folder named `feed` and put two files in it.

Save this as `feed/plugin.json`:

```json
{
  "schema": 2,
  "id": "example.pages",
  "version": "1.0.0",
  "api": "1",
  "name": "Page example",
  "description": "A dependency-free declarative page: a header with an action, figures, a live list and an inspector.",
  "runtime": { "command": ["node", "server.mjs"] },
  "capabilities": { "ui": ["page"] },
  "contributes": {
    "pages": [
      {
        "id": "example.pages.feed",
        "title": "Feed",
        "kind": "declarative",
        "sources": ["example.pages.figures", "example.pages.entries", "example.pages.selected"]
      }
    ],
    "nav.places": [
      { "id": "example.pages.place", "title": "Feed", "mark": { "symbol": "list.bullet.rectangle" }, "page": "example.pages.feed" }
    ]
  }
}
```

Save this as `feed/server.mjs`:

```js
// A declarative page plugin with no dependencies: MCP over stdio plus the
// agentcommander/page/* messages. Commander draws the page from the tree
// below; this process only answers and pushes data.
import { createInterface } from "node:readline";

const ID = "example.pages";
const PAGE = `${ID}.feed`;
const SOURCES = { figures: `${ID}.figures`, entries: `${ID}.entries`, selected: `${ID}.selected` };
const MCP_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
const MAX_ENTRIES = 50;
const TICK_MS = 5000;

const entries = [];
let next = 1;
let selected = null;
let ticker = null;

function send(message) {
  process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
}

// Sets one data source's value. The host keeps the last value of each source.
function push(source, value) {
  send({ method: "agentcommander/page/data", params: { source, value } });
}

function addEntry(title) {
  const id = `e${next++}`;
  entries.unshift({ id, title, detail: `Added as entry ${id}`, time: new Date().toISOString() });
  entries.length = Math.min(entries.length, MAX_ENTRIES);
  return id;
}

function figures() {
  return {
    facts: [
      { label: "Entries", value: String(entries.length) },
      { label: "Ticking", value: ticker ? "Yes" : "No", tone: ticker ? "working" : "neutral" },
    ],
  };
}

function list() {
  return selected ? { items: entries, selection: selected } : { items: entries };
}

function inspector() {
  const entry = entries.find((e) => e.id === selected);
  if (!entry) return { fields: [], text: "" };
  return { fields: [{ label: "ID", value: entry.id }, { label: "Added", value: entry.time }], text: entry.detail };
}

function pushAll() {
  push(SOURCES.figures, figures());
  push(SOURCES.entries, list());
  push(SOURCES.selected, inspector());
}

function tree() {
  return {
    title: "Feed",
    nodes: [
      {
        kind: "page_header",
        kicker: "Example",
        title: "Feed",
        subtitle: "A new entry arrives every few seconds while this page is open.",
        actions: [{ label: "Add entry", symbol: "plus", command: `${ID}.add`, args: { title: "Added by hand" } }],
      },
      { kind: "fact_column", source: SOURCES.figures },
      { kind: "live_list", source: SOURCES.entries, command: `${ID}.select`, empty: "No entries yet" },
      { kind: "aside", title: "Entry", children: [{ kind: "inspector", source: SOURCES.selected, format: "plain" }] },
    ],
  };
}

function command({ command, args = {} }) {
  switch (command) {
    case `${ID}.add`: {
      const id = addEntry(typeof args.title === "string" ? args.title.slice(0, 200) : "Entry");
      pushAll();
      return { added: id };
    }
    case `${ID}.select`: {
      if (!entries.some((e) => e.id === args.id)) throw rpcError(-32602, `no entry ${args.id}`);
      selected = args.id;
      push(SOURCES.entries, list());
      push(SOURCES.selected, inspector());
      return { selected };
    }
    default:
      throw rpcError(-32602, `unknown command ${command}`);
  }
}

function rpcError(code, message) {
  return Object.assign(new Error(message), { code });
}

function handle({ method, params = {} }) {
  switch (method) {
    case "initialize":
      return {
        // Answer the offered MCP version when it is known, else the newest one.
        protocolVersion: MCP_VERSIONS.includes(params.protocolVersion) ? params.protocolVersion : MCP_VERSIONS[0],
        capabilities: { experimental: { agentcommander: { api: "1" } } },
        serverInfo: { name: ID, version: "1.0.0" },
      };
    case "ping":
      return {};
    case "agentcommander/page/render":
      if (params.page !== PAGE) throw rpcError(-32602, `no page ${params.page}`);
      return { tree: tree(), data: { [SOURCES.figures]: figures(), [SOURCES.entries]: list(), [SOURCES.selected]: inspector() } };
    case "agentcommander/page/command":
      return command(params);
    case "agentcommander/page/open":
      if (params.page === PAGE && !ticker) {
        ticker = setInterval(() => {
          addEntry("Tick");
          pushAll();
        }, TICK_MS);
        addEntry("Opened");
        pushAll();
      }
      return undefined;
    case "agentcommander/page/close":
      if (params.page === PAGE && ticker) {
        clearInterval(ticker);
        ticker = null;
        push(SOURCES.figures, figures());
      }
      return undefined;
    default:
      // Notifications such as notifications/initialized and
      // notifications/cancelled need no reply; an unknown request gets -32601.
      if (method.startsWith("notifications/")) return undefined;
      throw rpcError(-32601, `method not found: ${method}`);
  }
}

const input = createInterface({ input: process.stdin });
input.on("line", (line) => {
  if (!line.trim()) return;
  let message;
  try {
    message = JSON.parse(line);
  } catch {
    return;
  }
  if (!message.method) return; // a reply to a request this plugin never sends
  try {
    const result = handle(message);
    if (message.id !== undefined) send({ id: message.id, result: result ?? {} });
  } catch (error) {
    if (message.id !== undefined) send({ id: message.id, error: { code: error.code ?? -32603, message: error.message } });
  }
});
// Commander closes stdin to stop the plugin; exit even while the ticker runs.
input.on("close", () => process.exit(0));
```

Run it through the suite. Every check should print `PASS`:

```sh
agentctl plugin conformance --press feed
```

Then install it:

```sh
agentctl plugin install ./feed
```

The Feed place appears in the Plugins mode, in a section named after the plugin. Pages need no grant. To make it your own, replace `example.pages` with your own plugin ID everywhere, in both files.

### Rules the suite checks

Your process must follow these rules, whatever language it is in.

- **Write only protocol messages to stdout,** one JSON object per line. Write logs to stderr.
- **Answer `initialize`** with the MCP version it offers when you know it, and advertise `"experimental": {"agentcommander": {"api": "1"}}`.
- **Answer `ping`** with `{}`.
- **Answer an unknown request with error `-32601`.** The host sends `server/discover` first.
- **Never answer a notification.** Any method that starts with `notifications/`, and `agentcommander/page/open` and `page/close`, get no reply.
- **Answer each request within five seconds.**
- **Exit within two seconds of stdin closing.**
- **Push data only to declared sources.** Each source ID starts with your plugin ID and appears in a page's `sources`. Push at most 10 updates a second per source (bursts of 20), each at most 64 KiB.
- **Keep a rendered tree within 256 KiB and 256 nodes,** and each command result a JSON object within 16 KiB.

A page that never changes needs no process. Name a static tree file in the page's `source` instead, and leave out `runtime`. Install checks the file against [`page-tree.schema.json`](page-tree.schema.json). See [Declarative pages](README.md#declarative-pages).

The component kinds, what each reads and what a press sends are listed under [Components](README.md#components). The messages are listed under [Messages on the MCP pipe](README.md#messages-on-the-mcp-pipe).

## 2. Manifest

`plugin.json` sits at the root of the folder. Write schema 2; the host still reads [schema 1](../examples/plugins/README.md#write-your-own-tools), which only carries tools. The full shape is [`manifest-v2.schema.json`](manifest-v2.schema.json).

| Field | Required | Meaning |
| --- | --- | --- |
| `schema` | yes | `2` |
| `id` | yes | Dotted lowercase, such as `acme.feed`. Every contribution, tool and source ID starts with it. |
| `version` | yes | Your release, such as `1.2.0`. `data` and `plugin.log` are reserved. |
| `api` | yes | `"1"`, the contract version this host speaks. |
| `name`, `description` | `name` | Shown in `agentctl plugin list` and the Plugins page. |
| `runtime` | no | `command`: the program and its arguments, as a path inside the folder (`bin/server`) or a program on `PATH` (`node`). `env_allow`: host variables your process may read. Leave `runtime` out for a plugin with no process. |
| `capabilities` | no | What install shows for consent: `ui` (`page`, `panel`), `network` hosts, `events` topics. A declarative page needs `"ui": ["page"]`. |
| `contributes` | no | Your contributions, by extension point. The sections below cover each. |
| `settings_schema` | no | JSON Schema for the per-project settings a tool grant carries. |

Install refuses a manifest the schema refuses, and also these, which the schema cannot see:

- An ID that does not start with your plugin ID, or one used twice.
- A reference to a place, page, mode or source that does not exist.
- A file path that leaves the folder.
- A `native` page or a mode `order`. Only system plugins use them.

## 3. Tools

A tool lets a coordinator agent call your process, in the projects where the user granted it. [hello](../examples/plugins/hello) is a complete example.

Add the tools to the manifest:

```json
{
  "schema": 2,
  "id": "acme.lookup",
  "version": "1.0.0",
  "api": "1",
  "name": "Lookup",
  "runtime": { "command": ["node", "server.mjs"] },
  "contributes": {
    "tools": [{ "mcp_tool": "echo", "id": "acme.lookup.echo", "version": 1, "action": "read" }]
  },
  "settings_schema": { "type": "object", "properties": { "greeting": { "type": "string" } } }
}
```

Your process must also do the following:

- **Answer `tools/list`** with each `mcp_tool`, and an `inputSchema` of `"type": "object"` that has no remote `$ref`.
- **Answer `tools/call`** within five seconds with a result under 64 KiB, as structured content or one JSON text block. To decline, return `isError: true` with a short message; the agent sees it.
- **Read the scope from the call's `_meta`:** `agentcommander/scope` holds `run_id`, `worker_id` and `project_path`; `agentcommander/settings` holds the grant's settings.

Then follow these rules:

- **Only `read` tools install.** `write` waits for plan item 6.4.
- **Raise a tool's `version`** whenever its input or meaning changes. Grants name the exact version.
- **Installing grants nothing.** The user grants each tool per checkout:

```sh
agentctl plugin grant acme.lookup.echo@1 --project /path/to/checkout --settings '{"greeting":"Howdy"}'
```

An upgrade that no longer serves an existing grant fails and names it. That happens when a tool's version is raised or the tool is dropped, or when the new `settings_schema` refuses a grant's settings. Revoke the grant, install, and grant again.

## 4. Themes and layouts

Copy [harbor](../examples/plugins/harbor): it has a theme and a layout, and no runtime.

```json
"contributes": {
  "themes": [{ "id": "acme.feed", "title": "Feed", "file": "themes/feed.json" }],
  "layouts": [{ "id": "acme.feed.compact", "title": "Feed compact", "template": "mode-rail", "density": "compact" }]
}
```

- **A theme file holds every role in [`theme-tokens.schema.json`](theme-tokens.schema.json),** at most 32 KiB. Install names each missing role. A manifest has at most 16 themes.
- **A color is `#RRGGBB`,** or a color role of the same theme, either with an optional `@opacity`. Keep each ink at 4.5:1 or more on every fill it is drawn on.
- **A layout names a host `template`:** `grouped-sidebar`, `mode-rail` or `needs-you-first`. Its `density` is `comfortable` or `compact`. In place of `template`, `template_file` names a declarative template: a JSON file of at most 4 KiB that arranges the host's navigation parts (`layout-arrangement.schema.json`, provisional). See [the example](../examples/plugins/harbor/layouts/deck.json) and the rules in [README.md](README.md).
- **Themes and layouts need no grant.** They appear as soon as the plugin installs.

## 5. Harnesses

A plugin can add a coding harness that runs through an ACP adapter in its own package. The entry goes under `harnesses.entries`, the point the Harnesses system plugin owns. It needs no `requires` entry.

```json
"contributes": {
  "harnesses.entries": [
    {
      "id": "acme.echo.agent",
      "name": "Echo",
      "binaries": ["echo-cli"],
      "acp": { "command": "bin/echo-acp", "args": ["--stdio"] }
    }
  ]
}
```

- **The harness `id` starts with your plugin ID and a dot,** so it can never name Claude, Codex or another plugin's harness. Install refuses an entry with another ID.
- **`acp.command` is an executable file inside the package.** Set the owner executable bit (`chmod u+x bin/echo-acp`).
- **Shipping an adapter asks for process consent,** even without a `runtime`.
- **`binaries` names the CLI the adapter drives.** Commander looks for it on `PATH` to show whether the harness is installed, and never runs it.
- **The adapter gets a plugin process's environment,** so `HOME` is your plugin's data folder.

The other fields (`vendor`, `kind`, `group`, `website`, `accent`, `models`) are in [`harness-entry.schema.json`](harness-entry.schema.json). The harness appears under **Harnesses › Available**, and starts only from a launch on this Mac. It has no history reader yet.

## 6. Test with the conformance suite

Run the suite on your folder before every install and release:

```sh
agentctl plugin conformance path/to/plugin
agentctl plugin conformance --press path/to/plugin
```

- **`--press`** also sends each page header action and button control, with the args the tree gives. A press can change your plugin's state, so it is off by default.
- **The suite installs nothing.** It copies the folder as install does and runs the copy with a scratch data folder.
- **Each check prints `PASS`, `FAIL` or `SKIP` on stderr,** with each problem under it. The JSON report goes to stdout, and the command exits 1 when a check fails. In CI, check the exit code.
- **A plugin with no runtime** passes `handshake` on its manifest alone and skips the rest.

[Conformance suite](README.md#conformance-suite) lists what each check needs to pass.

While the plugin runs inside Commander, its stderr goes to `plugins/<id>/plugin.log` in the Commander data folder. That folder is `~/Library/Application Support/Agent Commander`, or `$AGENT_COMMANDER_HOME`. The cockpit's Plugins page shows the end of the log. To try a plugin without touching your own data, set `AGENT_COMMANDER_HOME` to an empty folder.

## 7. Release

A release is a GitHub release with four kinds of assets. [Release layout](../design/PLUGIN-PLATFORM.md#release-layout) has every limit.

| Asset | Content |
| --- | --- |
| One archive per platform | `.tar.gz`, `.tgz` or `.zip`, with `plugin.json` at its root |
| `plugin-release.json` | The statement you sign: the repository, tag, plugin and each archive's SHA-256 and size |
| `plugin-release.json.sig` | The Ed25519 signature over the exact bytes of the statement |
| `publisher.pem` | Your Ed25519 public key |

The steps below release `feed` as `acme/commander-feed` at tag `v1.0.0`. A starter repository with a release workflow is planned (plan item 3.12) but does not exist yet.

### Check your OpenSSL

```sh
openssl version
```

You need OpenSSL 3.0 or later. The `openssl` that ships with macOS is LibreSSL, which cannot make Ed25519 keys. On a Mac, install OpenSSL with Homebrew and use it for the steps below:

```sh
brew install openssl
export PATH="$(brew --prefix openssl)/bin:$PATH"
```

### Make your publisher key once

Keep the private key outside every repository. Never commit it. In CI, store it as an encrypted secret.

```sh
KEYDIR="$HOME/.config/plugin-keys"
mkdir -p "$KEYDIR" && chmod 700 "$KEYDIR"
openssl genpkey -algorithm ed25519 -out "$KEYDIR/publisher.key"
chmod 600 "$KEYDIR/publisher.key"
```

Commander pins this key on the first install. A release signed by another key stops the update for every user, so back the key up. Print the fingerprint users will see and publish it, for example in your README:

```sh
echo "sha256:$(openssl pkey -in "$KEYDIR/publisher.key" -pubout -outform DER | shasum -a 256 | cut -d' ' -f1)"
```

### Pack the archive

Pack the folder's contents, not the folder, so `plugin.json` sits at the archive root. `COPYFILE_DISABLE=1` keeps macOS from adding `._` files. The command packs everything in `feed`, so keep only the plugin's files there: `dist`, `.git` and your key stay outside it.

```sh
mkdir -p dist
COPYFILE_DISABLE=1 tar -czf dist/acme-feed-1.0.0.tar.gz -C feed .
```

- **The archive holds only files and folders.** Links, absolute paths and `..` are refused. A Node plugin leaves out `node_modules/.bin`.
- **Only the owner executable bit is kept.**
- **A plugin that runs a compiled program** needs one archive per platform: `darwin-arm64`, `darwin-amd64`, `linux-arm64` or `linux-amd64`. A Node plugin or a theme needs one archive for `any`.

### Write the statement

Write `plugin-release.json` with your archive's SHA-256 and size:

```sh
ARCHIVE=acme-feed-1.0.0.tar.gz
SHA256=$(shasum -a 256 "dist/$ARCHIVE" | cut -d' ' -f1)
SIZE=$(wc -c < "dist/$ARCHIVE" | tr -d ' ')
cat > dist/plugin-release.json <<EOF
{
  "schema": 1,
  "repository": "acme/commander-feed",
  "tag": "v1.0.0",
  "id": "example.pages",
  "version": "1.0.0",
  "assets": [
    { "platform": "any", "name": "$ARCHIVE", "sha256": "$SHA256", "size": $SIZE }
  ]
}
EOF
```

- **`repository` and `tag` name the release** that will carry the statement.
- **`id` and `version` match `plugin.json`** in the archive.
- **Add one `assets` entry per archive.** No two may share a platform.
- **Use only the fields shown.** Install refuses an unknown field.

### Sign it

```sh
openssl pkey -in "$KEYDIR/publisher.key" -pubout -out dist/publisher.pem
openssl pkeyutl -sign -rawin -inkey "$KEYDIR/publisher.key" -in dist/plugin-release.json -out dist/plugin-release.json.sig
openssl pkeyutl -verify -rawin -pubin -inkey dist/publisher.pem -in dist/plugin-release.json -sigfile dist/plugin-release.json.sig
```

The last command prints `Signature Verified Successfully`. Do not edit or reformat `plugin-release.json` after you sign it. The signature covers its exact bytes. Change it, and sign again.

### Publish it

Upload every file in `dist` to a release with the same tag:

```sh
gh release create v1.0.0 dist/* --repo acme/commander-feed --title v1.0.0 --notes "Feed 1.0.0"
```

Users install it with:

```sh
agentctl plugin install acme/commander-feed@v1.0.0
```

For the next version, raise `version` in `plugin.json`, pack a new archive, write and sign a new statement with the new tag, and publish a new release. Sign every release with the same key.

## 8. Install, consent, update and roll back

These are the commands users run. Downloads go through the GitHub CLI (`gh`) with the user's own sign-in, so private repositories work and Commander holds no GitHub token.

| Command | Does |
| --- | --- |
| `agentctl plugin install OWNER/REPO[@TAG]` | Downloads the latest or named release and checks its signature and checksums. It stages the release and runs nothing from it. |
| `agentctl plugin staged` | Lists staged releases, their publisher key, and what each asks for. |
| `agentctl plugin consent ID --key FINGERPRINT [--digest DIGEST]` | Trusts the key and capabilities shown, pins the key, and installs. With `--digest`, it installs only the package that was shown. |
| `agentctl plugin discard ID` | Deletes a staged release. |
| `agentctl plugin update ID [TAG]` | Stages the latest or named release of a plugin installed from GitHub. |
| `agentctl plugin updates [--check] [ID]` | Shows the last update check. With `--check`, it reads the newest release of each plugin installed from GitHub and verifies its signed statement. It downloads no archive and installs nothing. |
| `agentctl plugin rollback ID` | Returns to the previous installed version. |
| `agentctl plugin install ./folder` | Installs a local folder, for development. |
| `agentctl plugin list`, `remove ID` | Lists installed plugins; uninstalls one and withdraws its grants. |

### First install

`install` prints the publisher key, what the plugin asks for, and the exact `consent` command to run. Check the fingerprint against the one the publisher published, then run that command. A running service applies the install at once, with no restart.

### Update

An update installs at once when the pinned key signed it and it asks for nothing new. It stays staged and waits for `consent` in these cases:

- It adds a capability, an environment variable or a process.
- It is older than the installed version.

An update signed by another key stops, and nothing is staged. To trust a new key, the user removes the plugin and installs it again.

Commander checks for updates only when the user asks: `agentctl plugin updates --check`, or the Updates page. Nothing checks on a timer. A newer release signed by the pinned key raises a notice; one signed by another key raises a notice that the update is stopped.

### Roll back

Commander keeps one previous version. `rollback` switches to it, and a second `rollback` switches back. It refuses in these cases:

- No previous version is kept.
- The previous version's files changed.
- The previous version is signed by another key, or came from a local folder.

A local-folder install over a plugin installed from GitHub is refused, because it would drop the pinned key. Remove the plugin first.

### Enable and disable

The Plugins page in the cockpit enables and disables a plugin. `agentctl` has no command for it.
