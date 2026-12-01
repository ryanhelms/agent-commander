import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

function client(t, socket, channel) {
  const script = fileURLToPath(new URL('./mcp.mjs', import.meta.url));
  const process = spawn(globalThis.process.execPath, [script, ...(channel ? ['--channel'] : [])], {
    env: { ...globalThis.process.env, AC_CHAT_SOCKET: socket },
    stdio: ['pipe', 'pipe', 'inherit'],
  });
  const replies = createInterface({ input: process.stdout })[Symbol.asyncIterator]();
  t.after(async () => {
    if (process.exitCode === null && process.signalCode === null) {
      const closed = once(process, 'exit');
      process.kill();
      await closed;
    }
  });
  let sequence = 0;
  const receive = async () => JSON.parse((await replies.next()).value);
  return {
    receive,
    async call(method, params = {}) {
      const id = ++sequence;
      process.stdin.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
      const response = await receive();
      assert.equal(response.id, id);
      assert.equal(response.error, undefined);
      return response.result;
    },
  };
}

test('existing chats bind locally, get a channel notification and correlate a reply', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-'));
  const socket = join(dir, 'mcp.sock');
  let pendingPing;
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    let data;
    if (req.url === '/chat/bind') {
      data = { token: 'private-' + input.as, handle: input.as, peer: input.allowFrom };
    } else if (req.url === '/chat/bind-managed') {
      assert.deepEqual(input, { as: 'nicc', allowFrom: 'ryan', anchor: 'pilot-run', answerMessages: true });
      assert.equal(req.headers.authorization, undefined);
      data = { handle: 'nicc', peer: 'ryan', receiveMode: 'commander-managed' };
    } else if (req.url === '/chat/inbox-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = { from: 'ryan', messages: [{ text: 'What is six times seven?' }] };
    } else if (req.url === '/chat/unbind-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = {};
    } else if (req.url === '/chat/send') {
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      assert.equal(input.to, 'nicc');
      assert.equal(input.text, 'ping');
      data = { messageId: 'request' };
    } else if (req.url === '/chat/reply') {
      assert.equal(req.headers.authorization, 'Bearer private-nicc');
      assert.equal(input.messageId, 'inbox-note');
      assert.equal(input.text, 'pong');
      data = { messageId: 'response' };
    } else if (req.headers.authorization === 'Bearer private-ryan') {
      const peerPing = { id: 'peer-ping', from: 'nicc', text: 'ping' };
      const pong = { id: 'reply', from: 'nicc', text: 'pong', replyTo: 'request' };
      if (input.replyTo === 'request' || input.after === 'peer-ping') {
        data = { messages: [pong] };
      } else {
        assert.equal(input.replyTo, undefined);
        assert.equal(input.after, undefined);
        data = { messages: [peerPing, pong] };
      }
    } else if (!input.after) {
      pendingPing = res;
      return;
    } else {
      server.once('close', () => res.end());
      return;
    }
    res.end(JSON.stringify({ ok: true, data }));
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const sender = client(t, socket, false);
  const receiver = client(t, socket, true);
  const init = await receiver.call('initialize');
  assert.deepEqual(init.capabilities.experimental['claude/channel'], {});
  const setup = (who, as, allowFrom) => who.call('tools/call', { name: 'ac_chat_setup', arguments: { as, allowFrom } });
  for (const [who, as, peer] of [[sender, 'ryan', 'nicc'], [receiver, 'nicc', 'ryan']]) {
    const result = await setup(who, as, peer);
    assert.equal(result.isError, undefined);
    assert.doesNotMatch(JSON.stringify(result), /private-/);
    if (who === receiver) assert.match(JSON.parse(result.content[0].text).idleDelivery, /startup notice/);
  }
  const send = await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: 'ping' } });
  assert.equal(JSON.parse(send.content[0].text).messageId, 'request');
  assert.ok(pendingPing, 'channel started waiting immediately after bind');
  pendingPing.end(JSON.stringify({ ok: true, data: {
    messages: [{ id: 'inbox-note', from: 'ryan', text: 'ping', messageId: 'request' }],
  } }));
  const event = await receiver.receive();
  assert.equal(event.method, 'notifications/claude/channel');
  assert.deepEqual(event.params, { content: 'ping', meta: { message_id: 'inbox-note', from: 'ryan' } });
  const reply = await receiver.call('tools/call', { name: 'ac_chat_reply', arguments: { messageId: 'inbox-note', text: 'pong' } });
  assert.equal(JSON.parse(reply.content[0].text).messageId, 'response');
  const result = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { replyTo: 'request' } });
  assert.equal(JSON.parse(result.content[0].text).messages[0].text, 'pong');
  const managed = await receiver.call('tools/call', {
    name: 'ac_chat_setup_managed', arguments: { as: 'nicc', allowFrom: 'ryan', anchor: 'pilot-run', answerMessages: true },
  });
  assert.equal(JSON.parse(managed.content[0].text).receiveMode, 'commander-managed');
  const managedInbox = await receiver.call('tools/call', {
    name: 'ac_chat_managed_inbox', arguments: { as: 'nicc' },
  });
  assert.equal(JSON.parse(managedInbox.content[0].text).messages[0].text, 'What is six times seven?');
  const stopped = await receiver.call('tools/call', {
    name: 'ac_chat_stop_managed', arguments: { as: 'nicc' },
  });
  assert.deepEqual(JSON.parse(stopped.content[0].text), {});
  const inbox = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { waitSeconds: 0 } });
  assert.deepEqual(JSON.parse(inbox.content[0].text).messages.map(note => note.text), ['ping', 'pong']);
  const after = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { after: 'peer-ping', waitSeconds: 0 } });
  assert.deepEqual(JSON.parse(after.content[0].text).messages.map(note => note.text), ['pong']);
});
