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

`develop` is the integration branch and the GitHub default. `main` holds releases and moves only when the user approves and merges a release PR.

1. Every task has a GitHub issue. Create its branch and worktree at `~/.worktrees/agent-commander/<branch>`, with a git-excluded `go.work` that points at the agent-acp and agent-acp-transport checkouts.
2. In Claude Code, start the session from that worktree. In Codex, open it as the workspace. Work, test and commit only there, not in the primary checkout.
3. Open one PR into `develop` with `gh pr create`. Never push to `develop` or `main`.
4. The coordinator verifies the PR and merges it with `gh pr merge --merge`.
5. After the merge, remove the worktree and its branches with `git worktree remove` and `git branch -d`. Follow the [live app cleanup rule](.codex/rules/WORKFLOW.md#native-qa-and-live-reloads) before removing a worktree that hosts the live app.

Keep `Co-Authored-By` trailers in commits.
