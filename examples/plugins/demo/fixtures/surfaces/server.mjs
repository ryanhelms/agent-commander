// QA surfaces plugin (items 6.9 to 6.13). No dependencies.
//   - six read tools whose results Pretty draws in the shape the manifest declares
//   - the board page: its data sources feed the wall tiles and lists, the PiP rows, the toolbar readout and the
//     onboarding step, and its tree names every command the app's surfaces send (the host sends a
//     page only commands its rendered tree names)
//   - a "Received" list on the board that shows every press that reached this process, with its args
// Logs go to stderr (plugin.log); stdout carries only protocol messages.
import { createInterface } from "node:readline";

const ID = "qa.surfaces";
const PAGE = `${ID}.board`;
const S = {
  figures: `${ID}.figures`, open: `${ID}.open_count`, sync: `${ID}.sync`, pip: `${ID}.pip`,
  onboarded: `${ID}.onboarded`, received: `${ID}.received`, selected: `${ID}.selected`,
  buildChecks: `${ID}.build_checks_snapshot`,
};
const MCP_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
const TICK_MS = 4000;
const BADGE = "iVBORw0KGgoAAAANSUhEUgAAABgAAAAYCAIAAABvFaqvAAAAJUlEQVR4nGP4QCXAMEIM0lsQRRIaNWjUoFGDRg2ilUGUgGFsEABaq6w9YyONagAAAABJRU5ErkJggg==";

const ISSUES = [
  { key: "QA-101", summary: "Invoice due date is not shown in the API", status: "open", owner: "Billing", opened: "2026-11-20" },
  { key: "QA-102", summary: "Retry budget is off by one", status: "in progress", owner: "Platform", opened: "2026-11-22" },
  { key: "QA-103", summary: "Login fails after sleep", status: "open", owner: "Accounts", opened: "2026-11-25" },
  { key: "QA-104", summary: "Dark theme contrast on badges", status: "closed", owner: "Design", opened: "2026-11-27" },
];

let open = 3;
let ticks = 0;
let ticker = null;
let onboarded = false;
let buildChecks = "running";
let selected = null;
const received = [];
let next = 1;

const send = (message) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
const rpcError = (code, message) => Object.assign(new Error(message), { code });
const push = (source, value) => send({ method: "agentcommander/page/data", params: { source, value } });
const now = () => new Date().toLocaleTimeString("en-GB", { hour12: false });

// ---- data sources -------------------------------------------------------------------------------

const values = {
  [S.figures]: () => ({ facts: [
    { label: "Open issues", value: String(open), tone: open > 3 ? "attention" : "working" },
    { label: "Ticks", value: String(ticks) },
    { label: "Onboarded", value: onboarded ? "Yes" : "No", tone: onboarded ? "working" : "neutral" },
    { label: "Presses received", value: String(received.length) },
  ] }),
  // A figure source: title is the figure, detail the line, tone the tone.
  [S.open]: () => ({ title: String(open), detail: `open QA issues · tick ${ticks} at ${now()}`, tone: open > 3 ? "attention" : "working" }),
  [S.sync]: () => ({ title: ticks % 2 ? "Syncing" : "Synced", detail: `last at ${now()}`, tone: ticks % 2 ? "focus" : "working" }),
  [S.pip]: () => ({ title: `${open} waiting`, detail: `QA queue · tick ${ticks}`, tone: open > 3 ? "attention" : "neutral" }),
  // The wall tile, list and PiP row follow this same snapshot.
  [S.buildChecks]: () => {
    const passed = buildChecks === "passed";
    const tone = passed ? "working" : "attention";
    const rows = buildChecks === "empty" ? [] : [{
      id: "merge_candidate", title: "Merge candidate", detail: "Retry policy",
      state: passed ? "Passed" : "Running", tone, opens: `${ID}.board_place`,
    }];
    return { title: passed ? "3 / 3" : "2 / 3", tone, value: { rows } };
  },
  // An onboarding source: the step is done when value is true.
  [S.onboarded]: () => ({ value: onboarded }),
  [S.received]: () => (selected ? { items: received, selection: selected } : { items: received }),
  [S.selected]: () => {
    const issue = ISSUES.find((i) => i.key === selected);
    if (!issue) return { fields: [], text: selected ? `Selected item: ${selected}` : "Nothing selected. An open handler or URL link selects an issue here." };
    return { fields: [{ label: "Issue", value: issue.key }, { label: "Status", value: issue.status }, { label: "Owner", value: issue.owner }], text: issue.summary };
  },
};

function pushAll() {
  for (const [source, value] of Object.entries(values)) push(source, value());
}

function startTicker() {
  if (ticker) return;
  ticker = setInterval(() => {
    ticks += 1;
    open = 3 + (ticks % 3); // 3, 4, 5, 3, ...: the tile's figure and tone change visibly
    for (const source of [S.figures, S.open, S.sync, S.pip]) push(source, values[source]());
  }, TICK_MS);
}

function receivedPress(command, args) {
  const id = `p${next++}`;
  received.unshift({ id, title: `${command}`, detail: JSON.stringify(args ?? {}).slice(0, 900), time: new Date().toISOString(), tone: "focus" });
  received.length = Math.min(received.length, 40);
  console.error(`press ${command} ${JSON.stringify(args ?? {})}`);
  push(S.received, values[S.received]());
  push(S.figures, values[S.figures]());
}

// ---- page tree ----------------------------------------------------------------------------------

function button(title, detail, command, label = "Press") {
  return { kind: "setting_row", title, detail, control: { type: "button", command, label } };
}

function tree() {
  return {
    title: "QA surfaces board",
    nodes: [
      {
        kind: "page_header",
        kicker: "QA fixture · items 6.9 to 6.13",
        title: "QA surfaces board",
        subtitle: "Feeds the wall tile, PiP row, toolbar readout and onboarding step. Every press from those surfaces is listed under Received.",
        actions: [
          { label: "Add an open issue", symbol: "plus", command: `${ID}.bump` },
          { label: "Finish setup", symbol: "checkmark.circle", command: `${ID}.finish_setup` },
        ],
      },
      { kind: "fact_column", source: S.figures },
      { kind: "live_list", source: S.received, command: `${ID}.select`, empty: "No press received yet." },
      { kind: "aside", title: "Selected issue", children: [{ kind: "inspector", source: S.selected, format: "plain" }] },
      {
        kind: "aside",
        title: "Commands the app's surfaces send",
        children: [
          button("Composer attachment", "Sent by Add › QA issue in the Pretty message box as {query} or {choice}.", `${ID}.attach`),
          button("Slash command /qa-find", "Sent with {text}; the answer {insert} replaces the typed text.", `${ID}.find`),
          button("Context action on a run", "Sent with {run}.", `${ID}.ctx_run`),
          button("Context action on a worker", "Sent with {run, worker}.", `${ID}.ctx_worker`),
          button("Context action on a tool result", "Sent with {worker, tool}.", `${ID}.ctx_result`),
          button("Context action on a place", "Sent with {place}.", `${ID}.ctx_place`),
          button("Open handler", "Sent with {item} after an open or a confirmed link.", `${ID}.open_item`),
          button("Search provider", "Sent with {query}.", `${ID}.search_query`),
          button("Build checks running", "Publish the running merge candidate.", `${ID}.checks_running`),
          button("Build checks passed", "Publish the same candidate with its passed state.", `${ID}.checks_passed`),
          button("Empty merge candidates", "Publish a work list without rows.", `${ID}.checks_empty`),
        ],
      },
    ],
  };
}

// ---- commands -----------------------------------------------------------------------------------

function command({ command: name, args = {} }) {
  if (!name?.startsWith(`${ID}.`)) throw rpcError(-32602, `unknown command ${name}`);
  receivedPress(name, args);
  switch (name) {
    case `${ID}.bump`:
      open += 1;
      pushAll();
      return { open };
    case `${ID}.finish_setup`:
      onboarded = !onboarded;
      pushAll();
      return { onboarded };
    case `${ID}.checks_running`:
    case `${ID}.checks_passed`:
    case `${ID}.checks_empty`:
      buildChecks = name.slice(`${ID}.checks_`.length);
      push(S.buildChecks, values[S.buildChecks]());
      return { state: buildChecks };
    case `${ID}.select`:
      return { selected: args.id ?? null };
    case `${ID}.attach`: {
      if (typeof args.choice === "string") {
        const issue = ISSUES.find((i) => i.key === args.choice);
        if (!issue) return { choices: [] };
        return { attachment: { title: `${issue.key}: ${issue.summary}`,
          text: `${issue.key} (${issue.status}, owner ${issue.owner}, opened ${issue.opened})\n${issue.summary}\nAttached by the QA surfaces plugin.` } };
      }
      const query = typeof args.query === "string" ? args.query.toLowerCase() : "";
      return { choices: ISSUES.filter((i) => !query || `${i.key} ${i.summary}`.toLowerCase().includes(query))
        .map((i) => ({ id: i.key, title: `${i.key} ${i.summary}`, detail: `${i.status} · ${i.owner}` })) };
    }
    case `${ID}.find`: {
      const text = typeof args.text === "string" ? args.text.trim().toLowerCase() : "";
      const issue = ISSUES.find((i) => text && `${i.key} ${i.summary}`.toLowerCase().includes(text)) ?? ISSUES[0];
      return { insert: `Please look at ${issue.key}: "${issue.summary}" (${issue.status}).` };
    }
    case `${ID}.ctx_run`:
    case `${ID}.ctx_worker`:
    case `${ID}.ctx_result`:
    case `${ID}.ctx_place`:
      return { noted: true };
    case `${ID}.open_item`: {
      const item = typeof args.item === "string" ? args.item.slice(0, 256) : "";
      selected = item || null;
      push(S.selected, values[S.selected]());
      push(S.received, values[S.received]());
      return { selected };
    }
    case `${ID}.search_query`: {
      const query = typeof args.query === "string" ? args.query.toLowerCase() : "";
      return { results: ISSUES.filter((i) => !query || `${i.key} ${i.summary}`.toLowerCase().includes(query))
        .map((i) => ({ id: i.key, title: `${i.key} ${i.summary}`, detail: i.status, item: i.key })) };
    }
    default:
      throw rpcError(-32602, `unknown command ${name}`);
  }
}

// ---- tools --------------------------------------------------------------------------------------

const TOOLS = [
  { name: "search_issues", description: "Search the QA fixture's issues.", properties: { query: { type: "string", maxLength: 200 } } },
  { name: "list_links", description: "List links about an issue.", properties: { issue: { type: "string", maxLength: 32 } } },
  { name: "issue_facts", description: "Read one issue's fields.", properties: { issue: { type: "string", maxLength: 32 } } },
  { name: "issue_revision", description: "Read an issue's last edit.", properties: { issue: { type: "string", maxLength: 32 } } },
  { name: "component_tree", description: "Read the component tree.", properties: {} },
  { name: "status_badge", description: "Read the build badge.", properties: {} },
];

function callTool(name, args = {}) {
  const issue = ISSUES.find((i) => i.key === args.issue) ?? ISSUES[0];
  switch (name) {
    case "search_issues": {
      const query = typeof args.query === "string" ? args.query.toLowerCase() : "";
      const issues = ISSUES.filter((i) => !query || `${i.key} ${i.summary} ${i.status}`.toLowerCase().includes(query))
        .map(({ key, summary, status }) => ({ key, summary, status }));
      return { issues, total: issues.length };
    }
    case "list_links":
      return { links: [
        { title: `${issue.key} in the tracker`, url: `https://localhost/demo/issues/${issue.key}`, note: "Opens only when you click it" },
        { title: "Runbook", url: "https://localhost/demo/runbook", note: "https link" },
        { title: "Not a web link (must not be a link)", url: "file:///etc/hosts", note: "Commander refuses non-https" },
      ] };
    case "issue_facts":
      return { key: issue.key, status: issue.status, owner: issue.owner, opened: issue.opened, summary: issue.summary };
    case "issue_revision":
      return { field: `${issue.key}.summary`, old: "Invoice due date missing", new: issue.summary };
    case "component_tree":
      return { components: [
        { name: "billing", note: "3 modules", children: [
          { name: "invoice.py", note: "model", children: [] },
          { name: "serializers.py", note: "API", children: [] },
          { name: "tests", note: "2 files", children: [{ name: "test_invoice.py", note: "", children: [] }] },
        ] },
        { name: "migrations", note: "1 pending", children: [{ name: "0042_add_invoice_due_date.sql", note: "", children: [] }] },
      ] };
    case "status_badge":
      return { caption: "Build badge (a 24×24 PNG held in the result)", png: BADGE };
    default:
      return null;
  }
}

// ---- protocol -----------------------------------------------------------------------------------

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
      return { tools: TOOLS.map((t) => ({ name: t.name, description: t.description,
        inputSchema: { type: "object", additionalProperties: false, properties: t.properties } })) };
    case "tools/call": {
      const result = callTool(params.name, params.arguments ?? {});
      if (!result) return { isError: true, content: [{ type: "text", text: `unknown tool ${params.name}` }] };
      return { content: [{ type: "text", text: JSON.stringify(result) }], structuredContent: result };
    }
    case "agentcommander/page/render":
      if (params.page !== PAGE) throw rpcError(-32602, `no page ${params.page}`);
      startTicker();
      return { tree: tree(), data: Object.fromEntries(Object.entries(values).map(([source, value]) => [source, value()])) };
    case "agentcommander/page/command":
      if (params.page !== PAGE) throw rpcError(-32602, `no page ${params.page}`);
      return command(params);
    case "agentcommander/page/open":
      if (params.page === PAGE) { startTicker(); pushAll(); }
      return undefined;
    default:
      if (method.startsWith("notifications/") || method === "agentcommander/page/close") return undefined;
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
    if (message.id !== undefined) send({ id: message.id, result: result ?? {} });
  } catch (error) {
    if (message.id !== undefined) send({ id: message.id, error: { code: error.code ?? -32603, message: error.message } });
  }
});
// Exit when Commander closes stdin, even while the ticker runs.
input.on("close", () => process.exit(0));
