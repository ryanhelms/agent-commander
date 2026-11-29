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
| `mcp-tools.schema.json`, `catalog/mcp-tools.json` | The `mcpbridge` tools and the roles that get each |
| `tray-verbs.schema.json`, `catalog/tray-verbs.json` | The verbs `commander-network tray` serves; `app` marks those the Swift enum has |
| `service-routes.schema.json`, `catalog/service-routes.json` | Every service route: shapes, the auth class it should have, and what its handler accepts today (`gap`) |

## Changing the contract

- Every schema has `examples/<name>/valid/` and `examples/<name>/invalid/`. The test needs at least one of each.
- Add a tool or tray verb to its catalog in the same change as the code. The test fails otherwise.
- Register a service route and add its entry to `catalog/service-routes.json` in the same change.
- Add a theme role to `theme-tokens.schema.json` in the same change as `design/system/tokens.json`.

## Rules the host checks, not these schemas

- A third-party contribution ID, tool ID and extension point ID starts with its plugin ID.
- IDs are unique, and referenced places, pages, modes and data sources exist.
- A plugin-defined contribution matches its owner's schema, and the owner is in `requires`.
- Size limits in bytes, and that a package path stays inside the package.
- Only system plugins use `native` pages and `order` on a mode.
- `write` tools are refused until plan item 6.4.

## Not here yet

| Part | Plan item |
| --- | --- |
| Generated tool and tray verb enums | 0.4 |
| `agentcommander/*` messages and the declarative page vocabulary | 3.1 |
| Declarative layout template format | 3.6 |
| Veto and plugin-to-plugin call capabilities | 6.6, 6.12 |
