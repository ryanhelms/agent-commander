// Scripted ACP endpoint for a disposable headless coordinator. The Mac
// rehearsal exercises its scoped API through the forwarded service socket.
import { writeFileSync } from 'node:fs';
import { isAbsolute } from 'node:path';
import { createInterface } from 'node:readline';

const [credentialPath] = process.argv.slice(2);
if (!credentialPath || !isAbsolute(credentialPath)) {
  console.error('Expected an absolute fixture credential path.');
  process.exit(1);
}

const sessionId = `headless-rehearsal-${process.pid}`;
let activePrompt;

function send(message) {
  process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...message }) + '\n');
}

function reply(id, result) {
  send({ id, result });
}

function fail(id, code, message) {
  send({ id, error: { code, message } });
}

createInterface({ input: process.stdin }).on('line', (line) => {
  let request;
  try {
    request = JSON.parse(line);
  } catch {
    fail(null, -32700, 'Invalid fixture ACP JSON.');
    return;
  }
  const { id, method, params } = request;
  switch (method) {
    case 'initialize':
      reply(id, { protocolVersion: 1, agentCapabilities: { loadSession: false }, authMethods: [] });
      break;
    case 'session/new': {
      const commander = params?.mcpServers?.find((server) => server.name === 'commander');
      const credential = commander?.env?.find(({ name }) => name === 'AGENT_COMMANDER_TOKEN')?.value;
      if (typeof credential !== 'string' || !credential) {
        fail(id, -32602, 'The fixture coordinator received no Commander credential.');
        break;
      }
      try {
        writeFileSync(credentialPath, credential, { encoding: 'utf8', flag: 'wx', mode: 0o600 });
      } catch {
        fail(id, -32603, 'Could not publish the fixture coordinator credential.');
        break;
      }
      reply(id, { sessionId });
      break;
    }
    case 'session/prompt':
      // Keep the run active until the rehearsal stops it or closes ACP stdin.
      activePrompt = id;
      break;
    case 'session/cancel':
      if (activePrompt !== undefined) {
        reply(activePrompt, { stopReason: 'cancelled' });
        activePrompt = undefined;
      }
      break;
    default:
      if (id !== undefined) fail(id, -32601, 'Unsupported fixture ACP method.');
  }
});
