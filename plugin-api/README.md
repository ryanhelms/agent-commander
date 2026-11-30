# Plugin contract

JSON Schema (draft 2020-12) for the [plugin platform](../design/PLUGIN-PLATFORM.md). Go and Swift types are generated from these files; SDK types will be. The host validates a schema 2 `plugin.json` against `manifest-v2.schema.json`, then applies the rules below in [`internal/plugins`](../internal/plugins/schema2.go). Schema 1 keeps its Go validator.

```bash
go test ./plugin-api
```

## Generated types

```bash
make generate
```

[`gen`](gen/main.go) writes [`contract_gen.go`](contract_gen.go) and [`PluginContract.generated.swift`](../Sources/AgentCommander/PluginContract.generated.swift). Commit both with the schema change; `TestGeneratedTypesAreCurrent` fails in CI otherwise. Shapes with `anyOf` or `oneOf` stay raw JSON, and the types check no patterns or conditions: validate against the schema first.

## Generated tool and tray verb enums

`make generate` also writes [`ContractCatalog.generated.swift`](../Sources/AgentCommander/ContractCatalog.generated.swift), which holds the app's `CommanderTool` and `MultiplayerVerb` enums ([`gen/catalog.go`](gen/catalog.go)). The same drift test covers it.

To add an MCP tool:

1. Register it in `internal/mcpbridge`.
2. Run `make generate`. It asks the bridge which tools each role gets, rewrites `catalog/mcp-tools.json` to match, and writes the enum. A new tool goes last, with a case name made from its name (`commander_stop_worker` becomes `stopWorker`). Edit `case` in the catalog to choose another; later runs keep it.
3. Give the tool its label, symbol, domain and sentences in `CommanderToolCatalog.swift` and `ActivitySentence.swift`. The app does not compile until you do, so no tool reaches Pretty with words nobody chose.
4. Commit the Go change, the catalog and the generated file together.

A tool the bridge no longer registers leaves the catalog and the enum the same way.

To add a tray verb, add its entry to `catalog/tray-verbs.json` by hand in the same change as the helper code, then run `make generate`. Only entries with `"app": true` become `MultiplayerVerb` cases. `doc` is the case's documentation comment.

Behaviour stays hand-written, in extensions: `CommanderToolCatalog.swift` and `MultiplayerContract.swift`.

## Files

| File | Describes |
| --- | --- |
| `manifest.schema.json` | `plugin.json`, either version |
| `manifest-v1.schema.json` | Schema 1, as the host reads it today |
| `manifest-v2.schema.json` | Schema 2 |
| `common.schema.json` | Shared definitions |
| `nav-mode`, `nav-group`, `nav-place` | One entry of `nav.modes`, `nav.groups`, `nav.places` |
| `page`, `theme`, `layout`, `command`, `route`, `event`, `tool`, `state-section` | One entry of `pages`, `themes`, `layouts`, `commands`, `routes`, `events`, `tools`, `state.sections` |
| `theme-tokens.schema.json` | The token file a theme points at |
| `contribution.schema.json`, `contribution-snapshot.schema.json` | One registry entry, and the snapshot `GET /v1/plugins/contributions` and its event stream carry |
| `mcp-tools.schema.json`, `catalog/mcp-tools.json` | The `mcpbridge` tools and the roles that get each. `make generate` rewrites the catalog |
| `tray-verbs.schema.json`, `catalog/tray-verbs.json` | The verbs `commander-network tray` serves; `app` marks those the app sends |
| `page-tree`, `page-node`, `page-action`, `page-data`, `page-tree-node` | The declarative page vocabulary: a tree of host components and the data they draw |
| `page-request`, `page-render-result`, `page-command`, `page-data-update` | The `agentcommander/page/*` messages |
| `page-view`, `page-source` | The page and data frames the owner routes send the app |
| `service-routes.schema.json`, `catalog/service-routes.json` | Every service route: shapes, the auth classes the service enforces at registration, what its handler checks after that (`today`), and where that is still looser than the class (`gap`) |

## Changing the contract

- Every schema has `examples/<name>/valid/` and `examples/<name>/invalid/`. The test needs at least one of each.
- Run `make generate` in the same change as a new or removed tool. Add a tray verb to its catalog in the same change as the helper code. The tests fail otherwise.
- Register a service route and add its entry to `catalog/service-routes.json` in the same change.
- Add a theme role to `theme-tokens.schema.json` in the same change as `design/system/tokens.json`.

## Rules the host checks, not these schemas

- A third-party contribution ID, tool ID and extension point ID starts with its plugin ID.
- IDs are unique, and referenced places, pages, modes and data sources exist.
- A plugin-defined contribution matches its owner's schema, and the owner is in `requires`.
- Size limits in bytes, and that a package path stays inside the package.
- Only system plugins use `native` pages and `order` on a mode.
- `write` tools are refused until plan item 6.4.
- A theme's token file matches `theme-tokens.schema.json`. Install refuses a file that misses a role and names each missing role, such as `color.live`. A token file is at most 32 KiB, and a manifest has at most 16 themes. A manifest leaves a theme's `tokens` out; the contribution snapshot fills it with the file's contents.
- A declarative page declares `capabilities.ui` `page` and a panel `panel`; a declarative page without a `source` file has a `runtime`; a static tree file matches `page-tree.schema.json` at install. Every node's `source` is one its page declares.
- A layout names a host `template`. A `template_file` is refused until plan item 3.6 defines its format.

## Declarative pages

A `declarative` pages entry is drawn by Commander from a page tree (`page-tree.schema.json`). The tree is a static `source` file in the package, checked at install, or the plugin renders it. Either way the plugin declares `capabilities.ui: ["page"]` and lists the data sources the page binds in the entry's `sources`; each source ID starts with the plugin ID. A page without a `source` file needs a `runtime`.

### Messages on the MCP pipe

The messages share the plugin's stdio connection with MCP. The host advertises `"experimental": {"agentcommander": {"api": "1"}}` in `initialize`.

| Method | Direction | Kind | Params | Result |
| --- | --- | --- | --- | --- |
| `agentcommander/page/render` | host to plugin | request | `page-request` | `page-render-result`: the tree, and the current value of sources it binds |
| `agentcommander/page/command` | host to plugin | request | `page-command` | any JSON object |
| `agentcommander/page/open`, `page/close` | host to plugin | notification | `page-request` | — |
| `agentcommander/page/data` | plugin to host | notification | `page-data-update` | — |
| `agentcommander/page/changed` | plugin to host | notification | `page-request` | — |

- **Principal.** The pipe is the plugin's identity; it holds no credential. A call from the plugin acts as the plugin, limited to what its manifest declared. A method that does not exist is refused with `-32601`, a notification sent as a request with `-32600`, and a method whose capability the plugin lacks with `-32003`. Each refusal is logged.
- **Commands.** The host sends only a command the rendered tree names: an action's, a control's, a submit's or a node's `command`. Args are at most 16 KiB.
- **Data.** A `page/data` value replaces the source's value. The host keeps the last value of each source for the app.
- **Budget.** An update is dropped when its params exceed 64 KiB, when its source has no token left (10 a second, bursts of 20, per source), when no page declares the source, or when the value is not valid `page-data`. Each drop is counted in the source's `dropped` and written to the service log, at most one line per source a second, with a count of the lines held back.
- **Limits.** A render result or static tree is at most 256 KiB and 256 nodes; an aside holds no aside. Render and command each have five seconds. A process restart clears the data and raises the page's `revision`.

### Components

Every node has a `kind`. Data comes inline in `data`, or from the source named by `source`. Once the source has a value, that value replaces `data` whole: a field it leaves out is empty, never the inline one. The service may leave out an empty array, so read a missing `items` as no items. Until the source's first value, `data` draws.

| `kind` | Reads | A press sends |
| --- | --- | --- |
| `page_header` | `kicker`, `title`, `subtitle`, `actions` | each action's `command` with its `args` |
| `data_table` | `columns`, data `rows`, `selection`, `empty` | `command` with `{"id"}` of the row |
| `fact_column` | data `facts`, drawn as a strip of label and value columns | — |
| `callout` | `symbol`, `title`, `detail`, `tone` | — |
| `setting_row` | `title`, `detail`, `control` (`toggle`, `button` or `menu` with `options`), data `value` | the control's `command` with `{"value"}` |
| `filter_chips` | `chips`, data `value` (option by chip ID) | `command` with `{"chip", "option"}` |
| `schema_form` | `schema`, `submit`, data `value` | the submit's `command` with `{"value"}` of the form |
| `tree` | data `nodes` (`page-tree-node`), `selection` | `command` with `{"id"}` of the node |
| `live_list` | data `items`, `selection`, `empty` | `command` with `{"id"}` of the item |
| `inspector` | data `fields` and `text`, `format` | — |
| `log_tail` | data `lines`, `format` | — |
| `aside` | `title`, `children` | — |

Data `title`, `detail` and `tone` update a header or callout while it is shown.

## Not here yet

| Part | Plan item |
| --- | --- |
| Plugin-class HTTP routes and event subscriptions | 3.5 |
| Pages over the relay (device auth class) | 7.5 |
| Declarative layout template format | 3.6 |
| Veto and plugin-to-plugin call capabilities | 6.6, 6.12 |
