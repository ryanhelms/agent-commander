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
- A layout names a host `template`. A `template_file` is refused until plan item 3.6 defines its format.

## Not here yet

| Part | Plan item |
| --- | --- |
| `agentcommander/*` messages and the declarative page vocabulary | 3.1 |
| Declarative layout template format | 3.6 |
| Veto and plugin-to-plugin call capabilities | 6.6, 6.12 |
