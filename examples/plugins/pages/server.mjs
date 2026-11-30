// A declarative page plugin with no dependencies: MCP over stdio plus the
// agentcommander/page/* messages. Commander draws the page from the tree
// below; this process only answers and pushes data.
import { createInterface } from "node:readline";

const ID = "example.pages";
const PAGE = `${ID}.feed`;
const SOURCES = { figures: `${ID}.figures`, entries: `${ID}.entries`, selected: `${ID}.selected` };
const MCP_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
const MAX_ENTRIES = 50;
const TICK_MS = 5000;

const entries = [];
let next = 1;
let selected = null;
let ticker = null;

function send(message) {
  process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
}

// Sets one data source's value. The host keeps the last value of each source.
function push(source, value) {
  send({ method: "agentcommander/page/data", params: { source, value } });
}

function addEntry(title) {
  const id = `e${next++}`;
  entries.unshift({ id, title, detail: `Added as entry ${id}`, time: new Date().toISOString() });
  entries.length = Math.min(entries.length, MAX_ENTRIES);
  return id;
}

function figures() {
  return {
    facts: [
      { label: "Entries", value: String(entries.length) },
      { label: "Ticking", value: ticker ? "Yes" : "No", tone: ticker ? "working" : "neutral" },
    ],
  };
}

function list() {
  return selected ? { items: entries, selection: selected } : { items: entries };
}

function inspector() {
  const entry = entries.find((e) => e.id === selected);
  if (!entry) return { fields: [], text: "" };
  return { fields: [{ label: "ID", value: entry.id }, { label: "Added", value: entry.time }], text: entry.detail };
}

function pushAll() {
  push(SOURCES.figures, figures());
  push(SOURCES.entries, list());
  push(SOURCES.selected, inspector());
}

function tree() {
  return {
    title: "Feed",
    nodes: [
      {
        kind: "page_header",
        kicker: "Example",
        title: "Feed",
        subtitle: "A new entry arrives every few seconds while this page is open.",
        actions: [{ label: "Add entry", symbol: "plus", command: `${ID}.add`, args: { title: "Added by hand" } }],
      },
      { kind: "fact_column", source: SOURCES.figures },
      { kind: "live_list", source: SOURCES.entries, command: `${ID}.select`, empty: "No entries yet" },
      { kind: "aside", title: "Entry", children: [{ kind: "inspector", source: SOURCES.selected, format: "plain" }] },
    ],
  };
}

function command({ command, args = {} }) {
  switch (command) {
    case `${ID}.add`: {
      const id = addEntry(typeof args.title === "string" ? args.title.slice(0, 200) : "Entry");
      pushAll();
      return { added: id };
    }
    case `${ID}.select`: {
      if (!entries.some((e) => e.id === args.id)) throw rpcError(-32602, `no entry ${args.id}`);
      selected = args.id;
      push(SOURCES.entries, list());
      push(SOURCES.selected, inspector());
      return { selected };
    }
    default:
      throw rpcError(-32602, `unknown command ${command}`);
  }
}

function rpcError(code, message) {
  return Object.assign(new Error(message), { code });
}

function handle({ method, params = {} }) {
  switch (method) {
    case "initialize":
      return {
        // Answer the offered MCP version when it is known, else the newest one.
        protocolVersion: MCP_VERSIONS.includes(params.protocolVersion) ? params.protocolVersion : MCP_VERSIONS[0],
        capabilities: { experimental: { agentcommander: { api: "1" } } },
        serverInfo: { name: ID, version: "1.0.0" },
      };
    case "ping":
      return {};
    case "agentcommander/page/render":
      if (params.page !== PAGE) throw rpcError(-32602, `no page ${params.page}`);
      return { tree: tree(), data: { [SOURCES.figures]: figures(), [SOURCES.entries]: list(), [SOURCES.selected]: inspector() } };
    case "agentcommander/page/command":
      return command(params);
    case "agentcommander/page/open":
      if (params.page === PAGE && !ticker) {
        ticker = setInterval(() => {
          addEntry("Tick");
          pushAll();
        }, TICK_MS);
        addEntry("Opened");
        pushAll();
      }
      return undefined;
    case "agentcommander/page/close":
      if (params.page === PAGE && ticker) {
        clearInterval(ticker);
        ticker = null;
        push(SOURCES.figures, figures());
      }
      return undefined;
    default:
      // Notifications such as notifications/initialized and
      // notifications/cancelled need no reply; an unknown request gets -32601.
      if (method.startsWith("notifications/")) return undefined;
      throw rpcError(-32601, `method not found: ${method}`);
  }
}

const input = createInterface({ input: process.stdin });
input.on("line", (line) => {
  if (!line.trim()) return;
  let message;
  try {
    message = JSON.parse(line);
  } catch {
    return;
  }
  if (!message.method) return; // a reply to a request this plugin never sends
  try {
    const result = handle(message);
    if (message.id !== undefined) send({ id: message.id, result: result ?? {} });
  } catch (error) {
    if (message.id !== undefined) send({ id: message.id, error: { code: error.code ?? -32603, message: error.message } });
  }
});
// Commander closes stdin to stop the plugin; exit even while the ticker runs.
input.on("close", () => process.exit(0));
