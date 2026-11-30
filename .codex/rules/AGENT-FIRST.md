# Agent-first operation

Agent Commander is an agent-first program. Developers should run their work from the assistant client they are already using, including Claude Desktop, Claude Code, Codex Desktop, and Codex CLI. Every routine development action in Commander must be available to authorized agents through a supported interface such as MCP, CLI, or the service API. The Commander app may offer the same actions for inspection and optional direct use.

Use AI agents connected through ACP to coordinate work, choose the next authorized action, and advance development across sessions. Agents should check results, recover from routine failures, and continue within their assigned scope. A blocked agent workflow is a product defect. Fix and verify the agent path before asking people to rely on it.

Route meaningful progress, results, blockers, and decisions to the assistant client the developer is using. Preserve the task and evidence needed to act there. When a decision or approval requires the developer, let them act from that client and resume the workflow after the answer.

Verify new and changed workflows end to end from a supported assistant client, including ACP handoffs and delivery of results or decisions. The developer must be able to finish the workflow without opening Agent Commander to take a required action.
