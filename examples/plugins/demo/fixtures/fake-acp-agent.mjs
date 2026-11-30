// Scripted ACP agent. It calls the bundled Commander MCP server over stdio.
import {appendFileSync, readFileSync} from 'node:fs';
import {spawn} from 'node:child_process';
import {createInterface} from 'node:readline';

const [scenarioPath] = process.argv.slice(2);
const scenarios = JSON.parse(readFileSync(scenarioPath, 'utf8'));
// A log beside the scenarios file. Never stdout: stdout carries ACP.
const logPath = scenarioPath.replace(/\.json$/, '') + '.agent.log';
const log = (text) => { try { appendFileSync(logPath, `${new Date().toISOString()} ${process.pid} ${text}\n`); } catch {} };

// The commander MCP server session/new named, started on first use.
let commanderSpec = null;
let mcp = null;

function startCommander() {
  if (mcp) return mcp;
  if (!commanderSpec) throw new Error('session/new named no commander MCP server (is omit_commander_mcp set?)');
  const env = {...process.env};
  for (const pair of commanderSpec.env ?? []) env[pair.name] = pair.value;
  const child = spawn(commanderSpec.command, commanderSpec.args ?? [], {env, stdio: ['pipe', 'pipe', 'pipe']});
  const pending = new Map();
  let next = 1;
  createInterface({input: child.stdout}).on('line', (line) => {
    let message;
    try { message = JSON.parse(line); } catch { return; }
    if (message.id !== undefined && pending.has(message.id)) {
      const {resolve} = pending.get(message.id);
      pending.delete(message.id);
      resolve(message);
    }
  });
  child.stderr.on('data', (chunk) => log(`commander stderr: ${String(chunk).trim().slice(0, 500)}`));
  child.on('exit', (code) => {
    log(`commander server exited ${code}`);
    for (const {resolve} of pending.values()) resolve({error: {message: 'commander MCP server exited'}});
    pending.clear();
    mcp = null;
  });
  const request = (method, params) => new Promise((resolve) => {
    const id = next++;
    pending.set(id, {resolve});
    child.stdin.write(JSON.stringify({jsonrpc: '2.0', id, method, params}) + '\n');
  });
  const notify = (method, params) => child.stdin.write(JSON.stringify({jsonrpc: '2.0', method, params}) + '\n');
  mcp = (async () => {
    const init = await request('initialize', {protocolVersion: '2025-06-18', capabilities: {},
      clientInfo: {name: 'qa-fixture-agent', version: '1.0.0'}});
    if (init.error) throw new Error(`initialize: ${init.error.message}`);
    notify('notifications/initialized', {});
    return {request, child};
  })();
  return mcp;
}

// One commander_call_tool call, reported to Commander as a real harness reports an MCP call.
async function callPluginTool(sessionId, step, n) {
  const toolCallId = `qa-plugin-${n}`;
  const input = {id: step.call.id, version: step.call.version ?? 1, arguments: step.call.arguments ?? {}};
  // The input also goes in as display content: Commander's console takes a call's detail from its
  // content, and Pretty reads the plugin tool's ID from that detail.
  update(sessionId, {sessionUpdate: 'tool_call', toolCallId, title: 'mcp__commander__commander_call_tool',
    kind: 'other', status: 'in_progress', rawInput: input,
    content: [{type: 'content', content: {type: 'text', text: JSON.stringify(input)}}]});
  let text = '';
  let failed = false;
  try {
    const server = await startCommander();
    const answer = await server.request('tools/call', {name: 'commander_call_tool', arguments: input});
    if (answer.error) {
      failed = true;
      text = answer.error.message ?? 'The call failed.';
    } else {
      failed = answer.result?.isError === true;
      text = (answer.result?.content ?? []).filter((c) => c.type === 'text').map((c) => c.text).join('\n');
    }
  } catch (error) {
    failed = true;
    text = String(error.message ?? error);
  }
  log(`call ${input.id} -> ${failed ? 'failed' : 'completed'}: ${text.slice(0, 400)}`);
  update(sessionId, {sessionUpdate: 'tool_call_update', toolCallId, status: failed ? 'failed' : 'completed',
    rawOutput: text, content: [{type: 'content', content: {type: 'text', text}}]});
}

async function runScenario(sessionId, promptText) {
  const name = Object.keys(scenarios).find((key) => promptText.includes(`[qa:${key}]`));
  log(`prompt ${JSON.stringify(promptText.slice(0, 200))} -> scenario ${name ?? '(none)'}`);
  if (!name) {
    say(sessionId, `No [qa:NAME] marker in the task. Known scenarios: ${Object.keys(scenarios).join(', ')}.`);
    return;
  }
  let n = 0;
  for (const step of scenarios[name]) {
    if (step.say) say(sessionId, step.say);
    if (step.think) update(sessionId, {sessionUpdate: 'agent_thought_chunk', content: {type: 'text', text: step.think}});
    if (step.call) await callPluginTool(sessionId, step, ++n);
    await pause(15);
  }
}

const emit = (message) => process.stdout.write(JSON.stringify({jsonrpc: '2.0', ...message}) + '\n');
const result = (id, body) => emit({id, result: body});
const failure = (id, code, message) => emit({id, error: {code, message}});
const update = (sessionId, body) => emit({method: 'session/update', params: {sessionId, update: body}});
const say = (sessionId, text) => update(sessionId, {sessionUpdate: 'agent_message_chunk', content: {type: 'text', text}});
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const sessionId = `demo-${process.pid}`;
const input = createInterface({input: process.stdin});
let activePrompt;
input.on('line', (line) => {
  const message = JSON.parse(line);
  switch (message.method) {
    case 'initialize':
      result(message.id, {protocolVersion: 1, agentCapabilities: {loadSession: false}, authMethods: []});
      break;
    case 'session/new':
      commanderSpec = (message.params.mcpServers ?? []).find((server) => server.name === 'commander');
      result(message.id, {sessionId});
      break;
    case 'session/prompt': {
      const id = message.id;
      activePrompt = id;
      const text = message.params.prompt.filter((block) => block.type === 'text').map((block) => block.text).join(' ');
      runScenario(sessionId, text).catch((error) => say(sessionId, `Scenario failed: ${error.message}`))
        .finally(() => {
          if (activePrompt !== id) return;
          activePrompt = undefined;
          result(id, {stopReason: 'end_turn'});
        });
      break;
    }
    case 'session/cancel':
      if (activePrompt !== undefined) {
        result(activePrompt, {stopReason: 'cancelled'});
        activePrompt = undefined;
      }
      break;
    default:
      if (message.id !== undefined) failure(message.id, -32601, `Unsupported method: ${message.method}`);
  }
});
input.on('close', () => process.exit(0));
