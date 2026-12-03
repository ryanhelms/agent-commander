# Isolated worker integration

Status: **not integrated**. The gateway and standalone Git tests use disposable
fixtures. They do not establish production worker isolation or authorization.
The current service has no authoritative run attachment scope or authenticated
initiating principal. The selected macOS direction uses a signed broker and
independently isolated workers; the Docker adapter in this branch remains a
fixture, not the selected production trust boundary. Do not add an isolation
switch to the current path until the end-to-end conditions below are met.

The smallest first deployment can limit an isolated coding assignment to one
explicitly selected project attachment and one supported model provider. It
must fail closed for unsupported attachment selections, providers, resume and
remote placement. This is an initial increment; the requested project model
still requires runs to access all of their authorized attachments.

The operation inventory records `worker-gateway-stdio` as a registered command
with an opaque, unresolved CLI surface. It is internal transport, not a
verified public operation, and its absence from usage text is not an access
control. The checked-in inventory is self-editable and does not establish the
independent no-new-gap parity gate; a tested internal-command classification
and the remaining operation bindings are still required.

## Authority and storage

1. **`internal/service/runs.go`, `launch_admission.go`, `provider_session.go`:**
   Construct the initiating principal from authenticated transport, resolve
   the workspace, project, attachment, checkout and host from service-owned
   records, and evaluate current policy before reservation and again at
   dispatch. A worker actor comes from its verified credential and active
   run/session lease, never input fields. Freeze the permitted attachment set,
   including the distinction between omitted and explicitly empty scope, and
   persist the reservation, principal, policy revision and a single-use
   execution lease atomically. Extend the launch spec with trusted stable IDs
   and a service-derived placement capability; a path alone grants nothing.
   Check current authority again on result delivery. Owner-local legacy paths
   keep their existing semantics until their migration is explicit.
2. **`internal/authorization`, `internal/workspacepolicy`,
   `internal/repositories` (#484):** Connect the existing pure evaluator to a
   trusted snapshot publisher and the repository catalog. Verify the provider
   instance and native repository identity, bind the host checkout by
   filesystem identity, and recheck these facts at preparation and dispatch.
   Never use a URL, alias, path or repository metadata as a grant. The current
   catalog and evaluator do not authenticate callers or validate a checkout.
3. **`multiplayer/hostkit/privatestore`, `internal/service/system_plugins.go` (#484):**
   Bind policy, attachment and lease state to the protected store with a
   complete authoritative checkout inventory, explicit enrollment and crash
   recovery. The owner-local store assumes a trusted same-user owner; workers
   must separately be unable to access it. No credentials, grants, policies or
   other security state go into a checkout or tracked files.
4. **Client-flow session:** Construct the authenticated external principal and
   operation identity in its shared adapter. Pass it to the workspace evaluator;
   do not use a software-client discovery token as repository or run authority.
   Approval evidence must bind the effective inputs, target, actor, recipient,
   scope and policy revision, and must be re-evaluated at execution and sharing.

## Worker placement and transport

5. **`internal/provider/local.go`, `internal/worktrees/isolated.go`:** Add a
   separate isolated launch branch driven only by the verified capability.
   Revalidate source identity and history-read permission, prevent concurrent
   source changes, and prepare a fresh standalone checkout for the selected
   attachment. The complete reachable history is exposed to that worker, so
   it must be covered by its read grant. Use private scratch and apply CPU,
   memory, decompression, disk and time limits. Reject unsupported shallow,
   promisor, grafted or alternate-object sources as the current primitive does.
6. **`internal/provider/local.go`, `runner.go`, `acp.go`,
   `stdio_worker_gateway.go`:** Keep the trusted tmux runner, its owner socket
   and `POST /v1/workers/{worker}/native-session` binding on the host. The
   runner creates a fresh per-worker gateway and launches only the adapter in
   a broker-controlled, independently verified guest. Send ACP over a separate
   stream; bridge Commander MCP through the existing pinned stdio gateway and
   worker bearer.
   Route all worker operations through current authorization, including result
   sharing; the existing forward enforces only today's route classes. Configure
   the guest working directory and Commander MCP executable explicitly.
   Do not expose the host socket, state, ACP broker, service jobs, other
   attachments, container engine socket or host home. Disable shared ACP
   broker use for this first placement until it has an equivalent boundary.
7. **`internal/provider/codex_managed.go`, `codex_policy.go`,
   `harness_claude.go`, provider runtime packaging:** Implement one reviewed
   Linux guest provider image and mediated provider connection. Current Codex
   uses a dedicated host login profile and Claude uses host configuration;
   neither is a scoped guest credential. Do not mount a host profile or pass
   ambient credentials to a worker. The provider connection must authenticate
   the assigned worker, limit the model endpoint and operation to its current
   grant, support revocation, and prevent worker shell commands from reusing
   provider credentials or bypassing egress controls. Supply a separate,
   minimal runtime home. Do not treat prompts or adapter tool settings as OS
   isolation. Prove real provider connectivity for the selected provider.
8. **`internal/provider/stdio_worker_gateway_path_linux.go`, guest launcher:**
   Enforce and inspect the actual filesystem, process and network boundaries,
   including the guest's effective identity, runtime image and executable
   identities. Protect against mount retargeting and verify effective mount
   permissions, including nested mounts. Where the guest uses Linux containers,
   also verify no-new-privileges, dropped capabilities, a read-only system root
   and private temporary storage. The current socket checks do not establish a
   guest boundary.

## Commit, result and lifecycle

9. **`internal/service/integration.go`, `runs.go`,
   `internal/worktrees/isolated_return.go`:** Adapt `commander_commit` to the
   isolated placement. Do not call today's host-side `worktrees.Commit` on a
   guest-writable `.git`: guest-controlled Git configuration or attributes can
   execute a filter on the host. Execute Git within the worker boundary or use
   a separately reviewed constrained Git service. On result, bind the submitted
   bundle to the recorded assignment, evaluate current write and result-share
   authority, and use the existing return verifier before integration. The
   verifier checks branch, revision, integrity, base ancestry and that every
   newly reachable commit descends from the recorded base. These history checks
   do not authorize the repository, sender or result. Receipt now requires a
   deadline and an explicitly cancellation-aware source, but a future caller
   must verify its source honors that contract. Receipt preserves an observed
   cancellation and its cause; no error implies host object writes were rolled
   back. Quota decompression and execution, and pin
   accepted objects against pruning until integration or cleanup. Do not
   advance the coordinator checkout until the existing tested integration.
   `ProduceStandalone` now implements the guest-side bundle production and a
   bounded sink contract, but it is not called by a production launch. Its
   caller must provide a verified guest, exclusive checkout and scratch,
   transport framing, quotas and current authorization. A successful send is
   not proof of host receipt or acceptance; any failed send can be partial.
   `CommitStandalone` reuses the selected-file commit behavior inside that
   guest with the bounded Git runner; its children receive a minimal fixed
   environment and Git stderr is withheld. The launcher must still pin the
   executable, prevent guest access to credentials, and handle partial or
   uncertain effects before a retry. It is not wired to `commander_commit`.
10. **`internal/provider/local.go`, `runner.go`, `internal/service/agents_plugin.go`,
    `provider_session.go`, `control.go`:** Make one lease own container,
    streams, gateway, scratch and checkout. Stop and revocation must fence
    future requests, kill the actual guest and remove its resources. Persist
    enough non-secret identity for crash recovery; distinguish already started,
    stopped and unknown outcomes to avoid duplicate workers. Reattach must
    reauthenticate a live matching guest and policy revision or be unavailable.
    Handle failed admission, partial launch, lost runner, daemon restart and
    cancellation without leaving a credential-bearing orphan. Do not assume
    killing a tmux pane also stops a Docker container.

## macOS XPC bootstrap investigation

On macOS arm64 27.0.1 (build 26A434), two disposable XPC listener probes used
unique temporary launchd service names and ad-hoc-signed test executables. They
did not change the Commander app or its signing configuration, invoke Keychain,
or install a persistent listener. Each service was booted out, its absence
checked with `launchctl print`, and its temporary files removed. The second
probe also used a separate timeout and parent-death cleanup watchdog, stopped
after removal was confirmed. The first probe used normal `finally` cleanup,
without an independent watchdog.

* A listener requiring a custom entitlement rejected a client without that
  entitlement. Two separately built ad-hoc clients carrying the custom entitlement
  were killed with signal 9 before reporting a reply. The cause was not established;
  this is not evidence that entitlement-based signing works or fails generally.
* A listener requiring one ad-hoc executable's exact code-directory hash
  accepted two independent invocations of that executable and rejected a
  differently compiled ad-hoc executable. This demonstrates an artifact check
  on this host, not a trusted signing identity or a per-launch identity.

The local SDK documents per-message XPC requirement enforcement, code-signing
requirements from macOS 12, and entitlement/team/lightweight requirements from
macOS 14.4; the current app targets macOS 26. The requirement APIs cannot simply
be stacked on one connection. Team identity requires an Apple-issued signing
identity, while the current default build uses ad-hoc signing and has no runner
entitlement. Signed release behavior and compatible development provisioning
remain untested. An entitlement alone must not be assumed to identify Commander.

Before using XPC for bootstrap, specify and test mutual service/runner identity,
an authenticated mapping from each accepted process to the service-created
run and active one-shot worker lease, and fencing across stop, reattach, process
exit, restart and PID reuse. Apple's guidance says an XPC message's sender can
change when endpoints are forwarded, and its
[connection PID accessor](https://developer.apple.com/documentation/xpc/xpc_connection_get_pid%28_%3A%29)
can become stale or be reused. A matching binary can also be launched more than
once, so a connection PID is not a worker lease. See Apple's
[XPC communication guidance](https://developer.apple.com/br/documentation/browserenginekit/using-xpc-to-communicate-with-browser-extensions).
Verify how inherited or forwarded XPC rights affect per-message enforcement,
prove sandboxed workers cannot invoke the
trusted runner or access the owner service, and test the actual packaged service
and development builds. Until then, XPC does not provide worker authorization,
OS isolation, or permission to deliver launch credentials.

## Disposable lifecycle supervision probe

On macOS arm64 with Docker 29.8.2 and the cached arm64
`golang:1.26-bookworm` image, a synthetic service passed a configuration pipe
and service-liveness pipe to a separate supervisor. The supervisor launched a
non-root, network-disabled, read-only container with dropped capabilities and
no-new-privileges. The container's initial process had a child. A separate
fixture watchdog was active before startup; it checked the unique test label
and full container IDs before signaling or removing containers.

The first attempt timed out waiting for its container-ID marker and reached no
lifecycle assertion; its cleanup found no remaining fixture containers. In one
successful retry:

* Killing an independent tmux fixture left the container running. Killing the
  synthetic service closed its liveness pipe; the supervisor observed EOF and
  killed the container. This tmux fixture was not a production terminal relay.
* A fresh synthetic service started a different container after the first was
  confirmed stopped. This was not native-session reattachment or a durable
  lease. Killing the second container's PID 1 stopped the container and caused
  the supervisor's `docker wait` to report the runner exit.
* Killing the third supervisor left its container running while the service was
  still alive. The test then explicitly killed it. A separate supervisor is
  therefore insufficient by itself to prevent an orphan.

All fixture containers were removed and a label-filtered query returned none;
the temporary files were removed and the watchdog was stopped. This probe does
not prove authorization, adoption after service restart, Docker-daemon outage or
uncertain-kill recovery. In particular, killing a container on service EOF
cannot preserve its live provider session through restart. Reattachment needs a
verified durable provider session and fresh authority, or an independently
durable supervisor and authenticated adoption protocol; otherwise it must remain
unavailable or unknown.

## Claude MCP descriptor compatibility

Disposable offline probes exercised the real Claude Code 2.1.334 CLI on macOS
arm64 27.0.1 and Linux arm64. A new pipe containing synthetic MCP configuration
was passed to each invocation as an inherited descriptor and named with
`/dev/fd/<n>`; the macOS probe also checked an unlinked temporary file. On each
platform, two fresh invocations connected a local fake MCP server. A synthetic
session created in the temporary home then resumed with the legacy
`--resume`/`--input-format stream-json` initialization request: the fake server
started and the CLI returned the expected successful control response. A
malformed descriptor configuration failed before server startup. On macOS, a
missing descriptor also failed with `EBADF`. During a deliberately stalled MCP
startup, SIGINT ended the CLI within two seconds on both platforms and the fake
MCP child was no longer alive. These observations do not test a blocked pipe
writer or every descendant and failure path.

The macOS tests used the installed CLI copied into a temporary directory, an
empty home and environment, a noninteractive stdin, and a sandbox denying
network access, user-home file access and Keychain service lookups. Denials of
network and user-home access were checked. The Linux binary was fetched directly
from the public npm registry package
`@anthropic-ai/claude-code-linux-arm64@2.1.334`, without npm configuration or
install scripts. Its archive matched registry SHA-512 integrity
`usyLSi9ubwuQgJJTG6yJ0jJZ4V6eGT/13gBTf+eSch45BN6FuF/WbFxr4ZKlT6YWFOctwAm7YApglGWXHuIheQ==`;
the extracted executable's SHA-256 was
`a15c00ae43f61525d9820ba3b7c723093228dcb5ed26c1285ca9760f7c95adf9`.
It ran as a non-root user in a disposable network-disabled container with a
read-only root, temporary home, no credential mounts, dropped capabilities and
no-new-privileges. Temporary files and the container were removed after testing.
Registry integrity verifies the downloaded bytes against that registry record;
it is not an independently verified publisher signature.

The fresh offline invocations reached MCP initialization and then exited without
a model turn; no real credentials or login were used. These checks do not prove
credentialed tool calls, other Claude versions, Linux x86, all reattach and
retry paths, or production worker isolation. A pipe removes this MCP config
file but does not remove the separate token-bearing `launch.json`, nor the
credential passed to the intended MCP process. Do not infer current policy
enforcement or source-control safety for other artifacts from these tests.

## Required evidence before enabling

Use a real service run and the production launch path, not only a test-created
container. Confirm that the permitted selected repository is available and an
unselected repository, owner socket, host state and host credentials cannot be
read, even by direct syscalls and symlink or mount escapes. Verify that the
actual provider adapter can use only its mediated endpoint and cannot pass that
authority to a shell. Exercise a Commander MCP call, host-only native session
binding, guest commit, validated return and tested integration. Revoke access
between reservation, dispatch, tool invocation and delivery; each later action
must fail closed. Test process death, service restart, stop, cleanup and retry
with no duplicate execution or surviving guest. Test separate workers, other
projects and credentials, provider outage, oversized or malicious bundles,
policy changes, a denied checkout, and unavailable authority. Verify no
credential, permission or policy material appears in source-controlled files.
