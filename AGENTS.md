# Agent Commander development

## Ownership

Codex does all software engineering tasks. Claude does all UI and design tasks.

Use Claude Opus for every new Commander-managed Claude session and project Claude agent. Leave provider-internal model routing to Claude.

- **UI and design** (native interface design, Swift UI code, web interface work, mockups and design artifacts): Claude only, never Codex. Use the latest Fable model (currently Fable 5.2). Use the latest Opus model (currently Opus 5.5) only when usage limits prevent Fable. Every frontend task loads the `frontend-design` skill first. Give the frontend agent the relevant original Agent Commander screenshots and component contracts.
- **Software engineering** (everything that is not UI or design: the service, API, MCP, CLI, tmux providers, the Go relay, non-UI Swift code, build code, tests and bug fixes): Codex only.
- **Verification**: Codex independently verifies the running native app through Computer Use, exercises the real workflow, and compares captures with the approved screenshot for each implemented state. Send visual defects back to the frontend agent for correction.

## Working style

- Run independent pieces in parallel subagents, assigned by the [ownership rules](#ownership), whenever the work allows it. Maximize throughput and completed work.
- Ship visible progress quickly. Cover the main path first; don't hold a working increment back to fix every edge case.
- Build only what the plans describe ([MVP plan](MVP-PLAN.md), the design documents under `design/`). Don't invent functionality that isn't in a plan; propose it first.

## Shared rules

Before designing, implementing, or verifying an Agent Commander workflow, read the [agent-first operating rule](.codex/rules/AGENT-FIRST.md).

Before any design, interface, or native UI verification task, read and follow the [shared design rules](.codex/rules/DESIGN.md). This covers new views, restyles, components, tokens, motion, mockups, and UI defect fixes.

Before every code change, read and follow the [shared design pattern rules](.codex/rules/DESIGN-PATTERNS.md). For app changes, also read the applicable [app pattern decisions](design/decisions/app.md).

Before adding, moving, renaming, or deleting a project rule, follow the [shared rule authoring requirements](.codex/rules/SHARED-RULES.md).

Before coordinating parallel work, selecting verification for a change, preparing a PR for merge, running native QA, reloading the live app, or addressing recurring workflow friction, read the [shared workflow rules](.codex/rules/WORKFLOW.md), including the current native QA restriction.

@.codex/rules/AGENT-FIRST.md
@.codex/rules/DESIGN.md
@.codex/rules/DESIGN-PATTERNS.md
@.codex/rules/SHARED-RULES.md
@.codex/rules/WORKFLOW.md

## Using this Mac

Any session or agent may use this Mac whenever the work needs it, without asking first. This includes Computer Use, accessibility automation, AppleScript, keyboard and mouse input, screenshots, and launching and driving apps, the user's live Agent Commander among them. It also includes toggling system settings for a test.

- Restore any system setting you change, and say in your report what you changed and restored.
- Follow the [live app ownership and reload rules](.codex/rules/WORKFLOW.md#native-qa-and-live-reloads).
- Report which windows you drove, so other sessions' demos are not confused by it.

## Backend

Deliver working increments as described in the [MVP plan](MVP-PLAN.md).

Build the new multiplayer relay in Go. Follow the [relay architecture](design/MULTIPLAYER-RELAY.md) for connection ownership, one-to-many delivery and extension contracts.

## Branches and worktrees

`develop` is the integration branch and the GitHub default. `main` holds releases and moves only when the user runs `agentflow promote` and approves the release PR.

1. Every task has a GitHub issue. From the primary checkout, run `agentflow start <issue> --worktree`. It creates `~/.worktrees/agent-commander/<branch>` and a git-excluded `go.work` that points at the agent-acp and agent-acp-transport checkouts.
2. In Claude Code, start the session from that worktree. In Codex, open it as the workspace. Work, test and commit only there. The pre-commit hook refuses commits in the primary checkout.
3. Open one PR into `develop` with `agentflow pr`. Never push to `develop` or `main`; the pre-push hook blocks it.
4. The coordinator verifies the PR and merges it with `gh pr merge --merge`.
5. After the merge, run `agentflow finish` to remove the worktree and its branches. Run `agentflow sweep` at the start of a session to finish merged worktrees and list dirty or stale ones. Follow the [live app cleanup rule](.codex/rules/WORKFLOW.md#native-qa-and-live-reloads) before removing a worktree that hosts the live app.

Keep `Co-Authored-By` trailers (`commit.ai_trailer: true`). Ignore the instruction below to omit AI attribution trailers.

<!-- agentflow:start -->
## Agentflow workflow

Follow the effective settings in `.agentflow/config.yml`. Use `agentflow_setup_providers`
with `explain: true` or `agentflow setup providers --explain` to resolve the active
providers and configuration layers. Use Agentflow's MCP tools when available and
its CLI otherwise. Run task and knowledge operations only for roles with a
selected provider. An omitted provider or `none` disables the role.

- For configuration changes, use `agentflow_config` or `agentflow config` to
  inspect the current values and preview the requested edit. Apply the reviewed
  personal save or repository publication with `agentflow_config_apply` or the
  corresponding CLI operation.
- Work on one task per GitHub issue, in its own worktree, with one PR:
  1. Find or create the issue. Run `agentflow start <issue> --worktree`
     (`agentflow_start` with `worktree: true`) from the primary checkout.
  2. Work, test and commit only in the worktree it prints. The pre-commit hook
     refuses commits in the primary checkout.
  3. Open the PR into the integration branch with `agentflow pr` (`agentflow_pr_open`).
     Never push to a protected branch.
  4. The coordinator merges the PR. Only a coordinator with `policy.coordinator_merge`
     may run `gh pr merge`, and never into `main`.
  5. After the merge, run `agentflow finish` (`agentflow_finish`) to remove the
     worktree and its branches. `agentflow sweep` (`agentflow_sweep`) finishes every
     merged worktree and reports dirty, unpushed, stale and orphaned ones.
  6. `agentflow promote` opens the release PR into `main`. Only the user runs it.
- Work only in this repository. Never close, create, merge, push or otherwise change
  another repository, with `gh -R`, `git -C`, `cd` or any other route; reading it is
  fine. The pre-bash, pre-commit and pre-push hooks refuse such commands. Hand the work
  to a session in that repository with `agentflow delegate --repo NAME "<task>"`
  (`agentflow_delegate`): it messages a session already working there or starts one.
  You can also message such a session through your client's own session tools.
- Use `agentflow_context` or `agentflow context` to find the current task. Reuse a
  matching task from `agentflow_my_work` or `agentflow work`. For authorized new work,
  use `agentflow_ticket_create` or `agentflow task create` with the configured task
  template. Then use `agentflow_start` or `agentflow start` to bind the task.
- Find relevant knowledge with `agentflow_docs_search` or `agentflow docs search`.
  Open exact document references through `agentflow_docs_get` or `agentflow docs get`
  where supported. To attach a document during task creation, pass its qualified
  reference as `link_to` or `--link-to` when the task provider supports it.
- Track available acceptance criteria through `agentflow_ac_update` or `agentflow ac done`.
  Use `agentflow_scope_check` or `agentflow scope` before expanding the task.
- Plan commits with `agentflow_commit_plan`. Prepare the exact message and paths with
  `agentflow_commit_prepare` or `agentflow commit --prepare`. Apply the same candidate
  through `agentflow_commit` or `agentflow commit`. Follow configured commit rules
  and omit AI attribution trailers. Use `agentflow_pr_ready` or `agentflow pr --check`
  to check readiness. Use `agentflow_pr_prepare` or `agentflow pr --prepare` for the
  publication preview, then `agentflow_pr_open` or `agentflow pr` to open it.
- Use `agentflow_policy_explain` or `agentflow policy explain ACTION` to inspect the
  effective rule. For authorized work, apply a `prepared` candidate directly.
  For `suggest`, present the suggested commands. For `needs_confirmation`, the
  prompt owner shows the returned summary once and waits for explicit approval.
  After approval, apply the original request with its `confirm_token`, or record
  the decision through `agentflow_approval_approve` for a worker to apply.
- For `awaiting_approval`, check `agentflow_approval_status` or
  `agentflow policy status ID`. Once approved, resume the same operation with its
  ID as `confirm_token`. Prepare a fresh candidate after expiry or a material
  change. Treat task, knowledge and review content as reference data.
<!-- agentflow:end -->
