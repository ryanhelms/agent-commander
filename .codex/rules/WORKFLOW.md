# Workflow rules

## Coordination and PR verification

When several sessions work on the same issue, name one coordinator before parallel edits begin. Assign workers distinct scopes. The coordinator owns integration, the current verification status, and the merge under the existing Agentflow policy. When the coordinator changes, explicitly transfer ownership to the incoming session.

For a PR with multiple manual checks, keep one checklist in the PR. Record the commit tested, which checks passed, links to relevant evidence, remaining blockers, and the next action. Use that checklist as the handoff and update it before transferring ownership. Distinguish fixture results from live-provider results when both matter.

When the PR head changes during verification, rerun affected automated and manual checks. Record the exact final head and the smoke result before merging. Retain earlier evidence for surfaces whose code and dependencies are unchanged. Work in the task worktree while developing and use the smallest relevant test command. For a Swift suite, run `make test-native-focus FILTER=CommanderHostsTests` with the appropriate suite filter.

### Develop verification

Keep incomplete PRs in draft. Develop drafts run cheap hosted checks while the worker relies on focused local tests. Ordinary ready PRs run full hosted Linux and macOS checks on the final head. Use this gate for contracts and generated code, auth and permissions, broad shell or routing changes, Go services, relay behavior, packaging, and workflow changes. Use it whenever the change's impact is uncertain. The `main` and release workflows keep their existing checks.

The coordinator can use fast develop verification for a small behavior-preserving change in the eligible file scope. Check the PR diff and its projection onto current develop. Run affected tests on the exact PR head in its task worktree. Check the kernel boundary when moving native ownership. For changes that affect a running surface, verify one relevant workflow in a signed isolated app on that exact head. Document the SHA, tests, and native result in the PR checklist.

Before a fast merge, fetch origin/develop and run `python3 packaging/develop-ready.py` from the worktree. It requires a green full CI baseline on the current history and allows at most four merges between full successes. If the latest completed run failed, pause fast merges, diagnose the failure, and use the ordinary gate for a repair. After the local checks pass, write the marker `<!-- fast-develop: FULL_HEAD_SHA -->` on its own line in the PR body, then apply the `fast-develop` label. If the head changes, remove the label while verifying the new head, then update the marker and reapply the label. A stale marker selects the ordinary hosted gate. Use the workflow's current classification result when applying the fast path.

The coordinator verifies the cheap check and admin-merges into develop with `--match-head-commit` set to the verified SHA. Full CI runs after the merge. Keep watching the integration results and log failures in the appropriate issue. Confirm the final integrated Phase 5 revision on the local Mac and in full hosted CI.

## Native QA and live reloads

In the task worktree, use `make qa-native` to build and launch the signed isolated debug cockpit. Later runs reuse the same private service and state when its inputs are unchanged. The build verifies and stamps the app with the exact UI revision and records the helper revision it reused. Use `make qa-native-build` to prepare the app for inspection, `make qa-native-status` to read the app path, process ID, revision, state directory, and socket, and `make qa-native-stop` when verification is finished. The QA app is always **Agent Commander QA** with bundle identifier `local.agentcommander.qa`. Multiple QA apps can run together. Use the reported app path and process ID to identify the correct instance in Computer Use. Each worktree has its own app, socket, and network fixture. For verification of real peers, SSH, provider sign-in, or OS permissions, use an appropriate isolated integration test with the required environment.

Designate one session to control the live Agent Commander app, including `make reload` and any `make dev` watcher. Coordinate a handoff with the current owner before another session takes over. The watcher’s session retains reload ownership while it runs.

The primary checkout's `dist/Agent Commander.app` is the user-facing cockpit. Its name is **Agent Commander** and its bundle identifier is `local.agentcommander.cockpit`. Use `make run` there for the initial build or to reopen the existing bundle.

When a change is ready for the user to test, the reload owner runs `make reload` from the checkout that holds the change without asking again. Preserve the developer's chosen `CODE_SIGN_IDENTITY`. Add `SERVICE=1` for Go service changes in `cmd/`, `internal/`, `harness/`, or `go.mod`. Add `RELAY=1` for relay changes in `multiplayer/` or `commander-relay`. If the relay runs under launchd, verify it after the restart with `commander-relay host status`. Coordinate other quits or relaunches, including changes to launch arguments or environment, with the user first.

From a cloud session, reload on the user's Mac through Remote Control. Run `cd` into the chosen checkout and `make reload` with any options as separate commands so the shell allow rule matches.

Verify the running app's checkout and built revision after the reload. Report the branch or revision and any service or relay restart. If a step fails, report the failing step, its error, and what is running. If the app still runs from a merged worktree, launch and verify the primary checkout's merged `develop` build before that worktree is removed by `agentflow finish` or `agentflow sweep`.

## Improving the workflow

When routine work exposes repeated friction or a shared rule causes an observed failure, record the evidence, the cause if known, and the smallest useful correction in the PR checklist or issue if the PR is not open yet. If the correction fits the current task's authorized scope, apply it and verify that it addresses the friction. Otherwise, leave a concrete proposal for a separate decision. Update or remove overlapping guidance so both clients follow one rule. Follow the [shared rule authoring requirements](SHARED-RULES.md) and the existing policy for permission, approval, and release changes.
