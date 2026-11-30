// QA web panel plugin (item 6.8). No dependencies. MCP over stdio, plus the one panel command
// the manifest declares: qa.panel.ping, which the panel sends through the host bridge as
// agentCommander.command("qa.panel.ping", {...}). Logs go to stderr (plugin.log).
import { createInterface } from "node:readline";

const ID = "qa.panel";
const MCP_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
let pings = 0;

const send = (message) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
const rpcError = (code, message) => Object.assign(new Error(message), { code });

function handle({ method, params = {} }) {
  switch (method) {
    case "initialize":
      return {
        protocolVersion: MCP_VERSIONS.includes(params.protocolVersion) ? params.protocolVersion : MCP_VERSIONS[0],
        capabilities: { experimental: { agentcommander: { api: "1" } } },
        serverInfo: { name: ID, version: "1.0.0" },
      };
    case "ping":
      return {};
    case "agentcommander/page/command": {
      if (params.command !== `${ID}.ping`) throw rpcError(-32602, `unknown command ${params.command}`);
      pings += 1;
      const note = typeof params.args?.note === "string" ? params.args.note.slice(0, 200) : "";
      console.error(`ping ${pings} from page ${params.page}: ${note}`);
      return { pong: pings, page: params.page, note, at: new Date().toISOString() };
    }
    default:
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
    if (message.id !== undefined) send({ id: message.id, result: result ?? {} });
  } catch (error) {
    if (message.id !== undefined) send({ id: message.id, error: { code: error.code ?? -32603, message: error.message } });
  }
});
input.on("close", () => process.exit(0));
