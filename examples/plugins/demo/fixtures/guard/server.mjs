// QA guard plugin (items 6.4, 6.6, 6.7). No dependencies.
//   - write tool write_note (qa.guard.note_write@1): writes one file under AGENT_COMMANDER_PLUGIN_DATA/notes.
//     Commander holds every call for the owner's approval before it reaches this process.
//   - veto hooks: block a run start whose task contains "[qa:block-run]", and a qa.guard.note_write
//     call whose title contains "BLOCK". A run start whose task contains "[qa:slow-run]", or a tool
//     call whose arguments contain "SLOW", gets no answer for seven seconds, past the five second
//     deadline, so Commander blocks it itself (fail closed) and offers Allow once and Disable this
//     hook. Everything else is allowed at once.
//   - observe hook: records each run start's outcome.
//   - a declarative page listing every hook message and tool call received.
// The decisions are pure functions of the subject and answer at once: a veto that is late, crashes
// or answers outside hook-decision blocks the operation (fail closed).
import { createInterface } from "node:readline";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const ID = "qa.guard";
const PAGE = `${ID}.log_page`;
const SOURCES = { figures: `${ID}.figures`, events: `${ID}.events` };
const MCP_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
const RUN_MARKER = "[qa:block-run]";
const SLOW_RUN_MARKER = "[qa:slow-run]";
const TOOL_MARKER = "BLOCK";
const SLOW_MARKER = "SLOW";
const SLOW_MS = 7000;

// The log is kept in the plugin's data folder, so it survives the process being stopped (a missed
// hook deadline stops it, and an idle plugin is stopped after fifteen minutes).
const DATA = process.env.AGENT_COMMANDER_PLUGIN_DATA ?? process.cwd();
const STATE = join(DATA, "guard-log.json");
let { events, counts, next } = (() => {
  try { return JSON.parse(readFileSync(STATE, "utf8")); } catch { return { events: [], counts: { allowed: 0, blocked: 0, observed: 0, written: 0 }, next: 1 }; }
})();
const save = () => { try { writeFileSync(STATE, JSON.stringify({ events, counts, next })); } catch {} };

const LATE = Symbol("late"); // an answer sent after the hook deadline
const send = (message) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
const rpcError = (code, message) => Object.assign(new Error(message), { code });
const push = (source, value) => send({ method: "agentcommander/page/data", params: { source, value } });

function record(title, detail, tone) {
  const id = `g${next++}`;
  events.unshift({ id, title: title.slice(0, 200), detail: detail.slice(0, 900), time: new Date().toISOString(), tone });
  events.length = Math.min(events.length, 50);
  save();
  push(SOURCES.figures, figures());
  push(SOURCES.events, { items: events });
}

function figures() {
  return {
    facts: [
      { label: "Allowed", value: String(counts.allowed), tone: "working" },
      { label: "Blocked", value: String(counts.blocked), tone: counts.blocked ? "failure" : "neutral" },
      { label: "Observed", value: String(counts.observed) },
      { label: "Notes written", value: String(counts.written) },
    ],
  };
}

function tree() {
  return {
    title: "QA guard log",
    nodes: [
      {
        kind: "page_header",
        kicker: "QA fixture · items 6.4, 6.6, 6.7",
        title: "QA guard log",
        subtitle: `Blocks a run whose task contains ${RUN_MARKER}, and a note whose title contains ${TOOL_MARKER}. Everything else is allowed.`,
        actions: [{ label: "Clear log", symbol: "trash", command: `${ID}.clear` }],
      },
      { kind: "fact_column", source: SOURCES.figures },
      { kind: "live_list", source: SOURCES.events, empty: "No hook message yet. Start a run or call a tool." },
    ],
  };
}

function decide({ hook, operation, subject = {} }) {
  if (operation === "run.start" && hook === `${ID}.block_runs`) {
    const task = String(subject.task ?? "");
    if (task.includes(RUN_MARKER)) return { decision: "block", reason: `The task contains ${RUN_MARKER}, so QA guard refused this run start.` };
  }
  if (operation === "run.start" && hook === `${ID}.block_runs` && String(subject.task ?? "").includes(SLOW_RUN_MARKER)) {
    return { late: true };
  }
  if (operation === "tool.call" && hook === `${ID}.block_tools` && JSON.stringify(subject.arguments ?? {}).includes(SLOW_MARKER)) {
    return { late: true };
  }
  if (operation === "tool.call" && hook === `${ID}.block_tools`) {
    const title = String(subject.arguments?.title ?? "");
    if (subject.tool === `${ID}.note_write` && title.includes(TOOL_MARKER)) {
      return { decision: "block", reason: `The note title "${title.slice(0, 60)}" contains ${TOOL_MARKER}, so QA guard refused the call.` };
    }
  }
  return { decision: "allow" };
}

function summary(subject = {}) {
  const parts = [];
  for (const key of ["project_path", "client", "task", "tool", "tool_version", "tool_action"]) {
    if (subject[key] !== undefined) parts.push(`${key}: ${String(subject[key]).slice(0, 160)}`);
  }
  if (subject.arguments) parts.push(`arguments: ${JSON.stringify(subject.arguments).slice(0, 300)}`);
  return parts.join("\n");
}

function writeNote(args, meta) {
  const title = typeof args.title === "string" ? args.title.slice(0, 120) : "Untitled";
  const text = typeof args.text === "string" ? args.text.slice(0, 4000) : "";
  const dir = join(DATA, "notes");
  mkdirSync(dir, { recursive: true });
  counts.written += 1;
  const file = join(dir, `note-${counts.written}.md`);
  writeFileSync(file, `# ${title}\n\n${text}\n`);
  const scope = meta?.["agentcommander/scope"] ?? {};
  record(`Wrote note ${counts.written}: ${title}`, `run ${scope.run_id ?? "?"}, project ${scope.project_path ?? "?"}`, "working");
  return { written: true, note: counts.written, title, file: `notes/note-${counts.written}.md` };
}

function handle({ method, params = {} }) {
  switch (method) {
    case "initialize":
      return {
        protocolVersion: MCP_VERSIONS.includes(params.protocolVersion) ? params.protocolVersion : MCP_VERSIONS[0],
        capabilities: { tools: {}, experimental: { agentcommander: { api: "1" } } },
        serverInfo: { name: ID, version: "1.0.0" },
      };
    case "ping":
      return {};
    case "tools/list":
      return {
        tools: [{
          name: "write_note",
          description: "Write a short note into the QA guard plugin's data folder.",
          inputSchema: {
            type: "object",
            required: ["title"],
            additionalProperties: false,
            properties: { title: { type: "string", maxLength: 120 }, text: { type: "string", maxLength: 4000 } },
          },
        }],
      };
    case "tools/call": {
      if (params.name !== "write_note") return { isError: true, content: [{ type: "text", text: `unknown tool ${params.name}` }] };
      const result = writeNote(params.arguments ?? {}, params._meta);
      return { content: [{ type: "text", text: JSON.stringify(result) }], structuredContent: result };
    }
    case "agentcommander/hook/check": {
      const decision = decide(params);
      if (decision.late) {
        record(`Answering ${params.operation} late on purpose (${params.hook})`,
          `No answer for ${SLOW_MS / 1000} s, past the 5 s deadline.\n` + summary(params.subject), "attention");
        return LATE;
      }
      if (decision.decision === "block") counts.blocked += 1; else counts.allowed += 1;
      record(`${decision.decision === "block" ? "Blocked" : "Allowed"} ${params.operation} (${params.hook})`,
        (decision.reason ? decision.reason + "\n" : "") + summary(params.subject), decision.decision === "block" ? "failure" : "neutral");
      return decision;
    }
    case "agentcommander/page/render":
      if (params.page !== PAGE) throw rpcError(-32602, `no page ${params.page}`);
      return { tree: tree(), data: { [SOURCES.figures]: figures(), [SOURCES.events]: { items: events } } };
    case "agentcommander/page/command":
      if (params.command !== `${ID}.clear`) throw rpcError(-32602, `unknown command ${params.command}`);
      events.length = 0;
      save();
      push(SOURCES.events, { items: events });
      return { cleared: true };
    default:
      if (method === "agentcommander/hook/observed") {
        counts.observed += 1;
        const by = params.blocked_by ? `\nblocked by ${params.blocked_by.plugin}: ${params.blocked_by.reason}` : "";
        record(`Observed ${params.operation}: ${params.outcome}`, summary(params.subject) + by, params.outcome === "blocked" ? "attention" : "neutral");
        return undefined;
      }
      if (method.startsWith("notifications/") || method === "agentcommander/page/open" || method === "agentcommander/page/close") return undefined;
      throw rpcError(-32601, `method not found: ${method}`);
  }
}

const input = createInterface({ input: process.stdin });
input.on("line", (line) => {
  if (!line.trim()) return;
  let message;
  try { message = JSON.parse(line); } catch { return; }
  if (!message.method) return;
  try {
    const result = handle(message);
    if (result === LATE) {
      setTimeout(() => send({ id: message.id, result: { decision: "allow" } }), SLOW_MS);
      return;
    }
    if (message.id !== undefined) send({ id: message.id, result: result ?? {} });
  } catch (error) {
    if (message.id !== undefined) send({ id: message.id, error: { code: error.code ?? -32603, message: error.message } });
  }
});
input.on("close", () => process.exit(0));
