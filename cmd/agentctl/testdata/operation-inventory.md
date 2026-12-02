# Operation inventory snapshot

`operation-inventory.json` records the actual `agentctl` top-level command
registrations, registered service routes and authorization metadata, managed
MCP coordinator and worker catalogs, complete advertised schemas, and verified
system route bindings. `TestOperationInventoryMatchesBaseline` produces it
from the same registration functions used by the service and clients. The
snapshot includes hidden commands as well as commands in usage text.

Every CLI command is marked opaque: its nested dispatch and options cannot yet
be enumerated from its function. MCP-to-operation adapters are not verified.
Missing output schemas are shown as `null` and remain unresolved; error, retry
and progress behavior is not derived across interfaces.
Dynamic plugin generations, frontend offerings, remote network resources,
MCP constructors and modes, and assignment-filtered ACP views remain explicit
unresolved scopes. Empty fixture state is not evidence that those scopes have
no operations.

This snapshot detects changes in the registrations and schemas it records. It
does **not** detect hidden option changes inside an opaque parser, compare
authorized capabilities across surfaces, or enforce a protected-base
no-new-gaps ratchet. Updating the file can accept additions; inspect the change
and do not describe a matching snapshot as parity. Structured dispatch and a
separately protected comparison against the target base remain future work.

To regenerate after reviewing a deliberate registration change:

```sh
COMMANDER_UPDATE_OPERATION_INVENTORY=1 go test ./cmd/agentctl -run '^TestOperationInventoryMatchesBaseline$'
```
