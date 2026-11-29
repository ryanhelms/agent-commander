# Workflow rules

## Coordination and PR verification

When several sessions work on the same issue, name one coordinator before parallel edits begin. Assign workers distinct scopes. The coordinator owns integration, the current verification status, and the merge under the existing Agentflow policy. When the coordinator changes, explicitly transfer ownership to the incoming session.

For a PR with multiple manual checks, keep one checklist in the PR. Record the commit tested, which checks passed, links to relevant evidence, remaining blockers, and the next action. Use that checklist as the handoff and update it before transferring ownership. Distinguish fixture results from live-provider results when both matter.

When the PR head changes during verification, rerun the affected manual checks and run a final smoke test against the current head. Before merging, confirm that the checklist is complete and CI passed on the current PR head.

## Native QA and live reloads

Use isolated builds or fixtures first for native QA. Designate one session to control the live Agent Commander app, including `make reload` and any `make dev` watcher. Coordinate a handoff with the current owner before another session takes over. The watcher’s session retains reload ownership while it runs.

The primary checkout's `dist/Agent Commander.app` is the user-facing cockpit. Its name is **Agent Commander** and its bundle identifier is `local.agentcommander.cockpit`. Use `make run` there for the initial build or to reopen the existing bundle.

When a change is ready for the user to test, the reload owner runs `make reload` from the checkout that holds the change without asking again. Preserve the developer's chosen `CODE_SIGN_IDENTITY`. Add `SERVICE=1` for Go service changes in `cmd/`, `internal/`, `harness/`, or `go.mod`. Add `RELAY=1` for relay changes in `multiplayer/` or `commander-relay`. If the relay runs under launchd, verify it after the restart with `commander-relay host status`. Coordinate other quits or relaunches, including changes to launch arguments or environment, with the user first.

From a cloud session, reload on the user's Mac through Remote Control. Run `cd` into the chosen checkout and `make reload` with any options as separate commands so the shell allow rule matches.

Verify the running app's checkout and built revision after the reload. Report the branch or revision and any service or relay restart. If a step fails, report the failing step, its error, and what is running. If the app still runs from a merged worktree, launch and verify the primary checkout's merged `develop` build before that worktree is removed by `agentflow finish` or `agentflow sweep`.

## Improving the workflow

When routine work exposes repeated friction or a shared rule causes an observed failure, record the evidence, the cause if known, and the smallest useful correction in the PR checklist or issue if the PR is not open yet. If the correction fits the current task's authorized scope, apply it and verify that it addresses the friction. Otherwise, leave a concrete proposal for a separate decision. Update or remove overlapping guidance so both clients follow one rule. Follow the [shared rule authoring requirements](SHARED-RULES.md) and the existing policy for permission, approval, and release changes.
