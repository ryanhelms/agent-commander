import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { EventEmitter, once } from 'node:events';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

function client(t, socket, channel, nodeArgs = [], env = {}) {
  const script = fileURLToPath(new URL('./mcp.mjs', import.meta.url));
  const process = spawn(globalThis.process.execPath, [...nodeArgs, script, ...(channel ? ['--channel'] : [])], {
    env: { ...globalThis.process.env, ...env, AC_CHAT_SOCKET: socket },
    stdio: ['pipe', 'pipe', 'inherit'],
  });
  const replies = createInterface({ input: process.stdout })[Symbol.asyncIterator]();
  const close = async () => {
    if (process.exitCode === null && process.signalCode === null) {
      const closed = once(process, 'exit');
      process.kill();
      await closed;
    }
  };
  t.after(close);
  let sequence = 0;
  const notices = [];
  const read = async () => JSON.parse((await replies.next()).value);
  return {
    close,
    receive: async () => notices.shift() ?? read(),
    async call(method, params = {}) {
      const id = ++sequence;
      process.stdin.write(JSON.stringify({ jsonrpc: '2.0', id, method, params }) + '\n');
      let response = await read();
      while (response.method) {
        notices.push(response);
        response = await read();
      }
      assert.equal(response.id, id);
      assert.equal(response.error, undefined);
      return response.result;
    },
  };
}

test('a running pre-pilot helper explains a missing AC Chat route', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-legacy-helper-'));
  const socket = join(dir, 'mcp.sock');
  const server = createServer((req, res) => {
    req.resume();
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('404 page not found\n');
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const mcp = client(t, socket, false);
  const unconnected = await mcp.call('tools/call', { name: 'ac_chat_wait', arguments: { waitSeconds: 0 } });
  assert.equal(unconnected.isError, true);
  assert.match(unconnected.content[0].text, /ac_chat_connect_managed to reuse an existing AC Chat pairing/);
  const reply = await mcp.call('tools/call', { name: 'ac_chat_connect_managed', arguments: { as: 'ryan' } });
  assert.equal(reply.isError, true);
  assert.match(reply.content[0].text, /running Agent Commander network helper does not support this AC Chat operation/);
  assert.match(reply.content[0].text, /reconnect to the existing mailbox/);
});

test('automatic friend chat is configured app-wide and connects to one peer at a time', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-friends-'));
  const socket = join(dir, 'mcp.sock');
  const requests = [];
  const helper = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const input = JSON.parse(Buffer.concat(chunks));
    requests.push({ path: req.url, input, server: req.headers['x-commander-server'], token: req.headers.authorization });
    let data;
    if (req.url === '/chat/bind-friends') {
      data = { enabled: true, client: input.client };
    } else if (req.url === '/chat/unbind-friends') {
      data = { enabled: false };
    } else if (req.url === '/chat/connect-managed') {
      const peer = input.peer ?? 'nicc';
      data = { token: 'private-' + peer, handle: input.as, peer, receiveMode: 'commander-managed', keepPaired: true,
        ...(input.peer && { friendMode: true, server: 'relay-for-' + peer, backgroundUploads: true }) };
    } else if (req.url === '/chat/read-file') {
      data = { data: Buffer.from('ok').toString('base64'), offset: 0, nextOffset: 2, size: 2 };
    } else {
      data = { messages: [] };
    }
    res.end(JSON.stringify({ ok: true, data }));
  });
  helper.listen(socket);
  await once(helper, 'listening');
  t.after(async () => {
    helper.closeAllConnections();
    await new Promise(resolve => helper.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const mcp = client(t, socket, false, [], { AC_CHAT_SERVER: 'relay-secondary' });
  const call = (name, args) => mcp.call('tools/call', { name, arguments: args });
  const read = result => {
    assert.equal(result.isError, undefined);
    return JSON.parse(result.content[0].text);
  };
  assert.deepEqual(read(await call('ac_chat_connect_managed', { as: 'ryan' })), {
    handle: 'ryan', peer: 'nicc', receiveMode: 'commander-managed', keepPaired: true,
  });
  assert.equal((await call('ac_chat_setup_friends', { client: 'other' })).isError, true);
  assert.deepEqual(read(await call('ac_chat_setup_friends', { client: 'codex' })), { enabled: true, client: 'codex' });
  assert.equal((await call('ac_chat_wait', { waitSeconds: 0 })).isError, true);

  for (const peer of ['nicc', 'alice']) {
    const connected = await call('ac_chat_connect_managed', { as: 'ryan', peer });
    assert.doesNotMatch(JSON.stringify(connected), /private-/);
    assert.deepEqual(read(connected), {
      handle: 'ryan', peer, receiveMode: 'commander-managed', keepPaired: true, friendMode: true, backgroundUploads: true,
    });
    read(await call('ac_chat_wait', { waitSeconds: 0 }));
  }

  assert.deepEqual(read(await call('ac_chat_stop_friends', {})), { enabled: false });
  assert.equal((await call('ac_chat_wait', { waitSeconds: 0 })).isError, true);

  const auto = client(t, socket, false, [], { AC_CHAT_SERVER: '' });
  const autoCall = (name, args) => auto.call('tools/call', { name, arguments: args });
  read(await autoCall('ac_chat_connect_managed', { as: 'ryan', peer: 'nicc' }));
  read(await autoCall('ac_chat_send', { to: 'nicc', text: 'ping', id: 'send-1' }));
  assert.equal(read(await autoCall('ac_chat_read_file', { messageId: 'received-note' })).text, 'ok');
  const path = join(dir, 'message.txt');
  read(await autoCall('ac_chat_send_file', { to: 'nicc', path, id: 'upload-1', background: true }));
  read(await autoCall('ac_chat_connect_managed', { as: 'ryan', peer: 'alice' }));
  read(await autoCall('ac_chat_wait', { waitSeconds: 0 }));

  assert.deepEqual(requests, [
    { path: '/chat/connect-managed', input: { as: 'ryan' }, server: 'relay-secondary', token: undefined },
    { path: '/chat/bind-friends', input: { client: 'codex' }, server: undefined, token: undefined },
    { path: '/chat/connect-managed', input: { as: 'ryan', peer: 'nicc' }, server: 'relay-secondary', token: undefined },
    { path: '/chat/wait', input: { waitSeconds: 0 }, server: 'relay-secondary', token: 'Bearer private-nicc' },
    { path: '/chat/connect-managed', input: { as: 'ryan', peer: 'alice' }, server: 'relay-secondary', token: undefined },
    { path: '/chat/wait', input: { waitSeconds: 0 }, server: 'relay-secondary', token: 'Bearer private-alice' },
    { path: '/chat/unbind-friends', input: {}, server: undefined, token: undefined },
    { path: '/chat/connect-managed', input: { as: 'ryan', peer: 'nicc' }, server: undefined, token: undefined },
    { path: '/chat/send', input: { to: 'nicc', text: 'ping', id: 'send-1' }, server: 'relay-for-nicc', token: 'Bearer private-nicc' },
    { path: '/chat/read-file', input: { messageId: 'received-note', offset: 0 }, server: 'relay-for-nicc', token: 'Bearer private-nicc' },
    { path: '/chat/queue-file', input: { to: 'nicc', id: 'upload-1', uploadPath: path, uploadName: 'message.txt' },
      server: 'relay-for-nicc', token: 'Bearer private-nicc' },
    { path: '/chat/connect-managed', input: { as: 'ryan', peer: 'alice' }, server: undefined, token: undefined },
    { path: '/chat/wait', input: { waitSeconds: 0 }, server: 'relay-for-alice', token: 'Bearer private-alice' },
  ]);
});

test('existing chats bind locally, get a channel notification and correlate a reply', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-'));
  const socket = join(dir, 'mcp.sock');
  let pendingPing;
  let statusChecks = 0;
  const burst = Array.from({ length: 6 }, (_, i) => ({ id: 'burst-' + i, from: 'nicc', text: String(i).repeat(3950) }));
  const thread = burst.map(note => ({ ...note, replyTo: 'thread-with-many-replies' }));
  const records = burst.toReversed().map((note, i) => ({ ...note, id: 'archive-' + i, messageId: 'sent-' + i }));
  const sentRecords = records.map((note, i) => i === 0 ? {
    ...note, text: '', attachment: { name: 'resume.txt', size: 5200, sha256: 'a'.repeat(64) },
    upload: { id: 'client-transfer', replyTo: 'parent-inbox-item', replyId: 'reply-attempt-id' },
  } : note);

  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    let data;
    if (req.url === '/chat/bind') {
      data = { token: 'private-' + input.as, handle: input.as, peer: input.allowFrom, threadedQuestions: true, distinctReplies: true, namedTopics: true };
    } else if (req.url === '/chat/bind-managed') {
      assert.deepEqual(input, { as: 'nicc', allowFrom: 'ryan', anchor: 'pilot-run', answerMessages: true, answerTextAttachments: true, keepPaired: true });
      assert.equal(req.headers.authorization, undefined);
      data = { handle: 'nicc', peer: 'ryan', receiveMode: 'commander-managed', keepPaired: true, answerTextAttachments: true };
    } else if (req.url === '/chat/connect-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = { token: ['private', input.as].join('-'), handle: input.as, peer: 'ryan', receiveMode: 'commander-managed', fileExport: true };
    } else if (req.url === '/chat/export-file') {
      assert.equal(req.headers.authorization, 'Bearer private-nicc');
      assert.deepEqual(input, { messageId: 'saved-note', savePath: join(dir, 'resuming.bin'), batchBytes: 32768 });
      data = { path: input.savePath, size: 40000, nextOffset: 32768, verifiedBytes: 0, complete: false, verified: false };
    } else if (req.url === '/chat/inbox-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = { from: 'ryan', messages: [{ text: 'What is six times seven?' }] };
    } else if (input.limit === 4 && ['/chat/history', '/chat/sent'].includes(req.url)) {
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      const key = req.url === '/chat/sent' ? 'messageId' : 'id';
      const all = req.url === '/chat/sent' ? sentRecords : records;
      const offset = input.before ? all.findIndex(note => note[key] === input.before) + 1 : 0;
      assert.ok(!input.before || offset > 0, 'continuation uses the correct record identity');
      const messages = all.slice(offset, offset + input.limit);
      data = {
        messages,
        incomplete: req.url === '/chat/history',
        ...(offset + messages.length < records.length && { nextBefore: messages.at(-1)[key] }),
      };
    } else if (req.url === '/chat/sent') {
      assert.deepEqual(input, { limit: 20 });
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      data = { to: 'nicc', messages: [{ messageId: 'request', text: 'ping', attemptedAt: '2026-12-01T05:00:00Z' }] };
    } else if (req.url === '/chat/history') {
      assert.deepEqual(input, { before: 'older-page', limit: 20 });
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      data = { from: 'nicc', messages: [{ id: 'old-note', text: 'Earlier message' }], incomplete: true };
    } else if (req.url === '/chat/unbind-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = {};
    } else if (req.url === '/chat/send') {
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      assert.equal(input.to, 'nicc');
      assert.equal(input.text, 'ping');
      assert.equal(input.topic, 'Phase 5');
      assert.equal(input.deliveryOnly, true);
      data = { messageId: 'request' };
    } else if (req.url === '/chat/message-status') {
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      assert.deepEqual(input, { messageId: 'request' });
      data = ++statusChecks === 1
        ? { messageId: 'request', status: 'pending', deliveryVerified: false }
        : { messageId: 'request', status: 'completed', deliveryVerified: true, inboxId: 'inbox-note' };
    } else if (req.url === '/chat/reply') {
      assert.equal(req.headers.authorization, 'Bearer private-nicc');
      assert.equal(input.messageId, 'inbox-note');
      if (input.text === 'pong') {
        assert.equal(input.expectReply, undefined);
        data = { messageId: 'response' };
      } else {
        assert.deepEqual(input, { messageId: 'inbox-note', text: 'Can you explain?', expectReply: true, replyId: 'separate-question' });
        data = { messageId: 'question-in-thread' };
      }
    } else if (req.headers.authorization === 'Bearer private-ryan' && input.replyTo === 'thread-with-many-replies') {
      assert.equal(input.waitSeconds, 0);
      const offset = input.after ? thread.findIndex(note => note.id === input.after) + 1 : 0;
      assert.ok(!input.after || offset > 0);
      data = { messages: thread.slice(offset), truncated: !input.after };
    } else if (req.headers.authorization === 'Bearer private-ryan' && input.after?.startsWith('burst-')) {
      assert.equal(input.waitSeconds, 0);
      const offset = burst.findIndex(note => note.id === input.after) + 1;
      data = { messages: burst.slice(offset), truncated: false };
    } else if (req.headers.authorization === 'Bearer private-ryan') {
      const peerPing = { id: 'peer-ping', from: 'nicc', text: 'ping' };
      const pong = { id: 'reply', from: 'nicc', text: 'pong', replyTo: 'request' };
      if (input.replyTo === 'request' || input.after === 'peer-ping') {
        data = { messages: [pong], ...(input.replyTo === 'request' && { truncated: true }) };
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
    assert.equal(JSON.parse(result.content[0].text).namedTopics, true);
    if (who === receiver) assert.match(JSON.parse(result.content[0].text).idleDelivery, /startup notice/);
  }
  const send = await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: 'ping', deliveryOnly: true, topic: 'Phase 5' } });
  assert.equal(JSON.parse(send.content[0].text).messageId, 'request');
  assert.equal(typeof JSON.parse(send.content[0].text).id, 'string');
  const outbox = await sender.call('tools/call', { name: 'ac_chat_sent', arguments: {} });
  assert.equal(JSON.parse(outbox.content[0].text).messages[0].text, 'ping');
  assert.ok(pendingPing, 'channel started waiting immediately after bind');
  pendingPing.end(JSON.stringify({ ok: true, data: {
    messages: [{ id: 'inbox-note', from: 'ryan', text: 'ping', messageId: 'request', deliveryOnly: true, topic: { id: 'topic-id', name: 'Phase 5' } }],
  } }));
  const event = await receiver.receive();
  assert.equal(event.method, 'notifications/claude/channel');
  assert.deepEqual(event.params, { content: 'ping', meta: { message_id: 'inbox-note', from: 'ryan', delivery_only: 'true', topic_id: 'topic-id', topic_name: 'Phase 5' } });
  const receipt = await sender.call('tools/call', {
    name: 'ac_chat_message_status', arguments: { messageId: 'request', waitSeconds: 2 },
  });
  assert.deepEqual(JSON.parse(receipt.content[0].text), {
    messageId: 'request', status: 'completed', deliveryVerified: true, inboxId: 'inbox-note',
  });
  assert.equal(statusChecks, 2);
  const reply = await receiver.call('tools/call', { name: 'ac_chat_reply', arguments: { messageId: 'inbox-note', text: 'pong' } });
  assert.equal(JSON.parse(reply.content[0].text).messageId, 'response');
  const threaded = await receiver.call('tools/call', {
    name: 'ac_chat_reply', arguments: { messageId: 'inbox-note', text: 'Can you explain?', expectReply: true, replyId: 'separate-question' },
  });
  assert.deepEqual(JSON.parse(threaded.content[0].text), { messageId: 'question-in-thread', replyId: 'separate-question' });

  const result = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { replyTo: 'request' } });
  const retainedReply = JSON.parse(result.content[0].text);
  assert.equal(retainedReply.messages[0].text, 'pong');
  assert.equal(retainedReply.truncated, true);
  assert.match(retainedReply.historyNote, /mailbox has a history gap.*inline reply returned here is complete/);
  assert.equal(retainedReply.nextAfter, undefined);
  const managed = await receiver.call('tools/call', {
    name: 'ac_chat_setup_managed', arguments: { as: 'nicc', allowFrom: 'ryan', anchor: 'pilot-run', answerMessages: true, answerTextAttachments: true, keepPaired: true },
  });
  assert.equal(JSON.parse(managed.content[0].text).receiveMode, 'commander-managed');
  assert.equal(JSON.parse(managed.content[0].text).keepPaired, true);
  assert.equal(JSON.parse(managed.content[0].text).answerTextAttachments, true);
  const connection = await receiver.call('tools/call', {
    name: 'ac_chat_connect_managed', arguments: { as: 'nicc' },
  });
  assert.doesNotMatch(JSON.stringify(connection), /private-/);
  assert.equal(JSON.parse(connection.content[0].text).receiveMode, 'commander-managed');
  const savePath = join(dir, 'resuming.bin');
  const exportResult = await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: 'saved-note', path: savePath, resume: true, maxBytes: 32768 },
  });
  const exportProgress = JSON.parse(exportResult.content[0].text);
  assert.equal(exportProgress.path, savePath);
  assert.equal(exportProgress.nextOffset, 32768);
  assert.equal(exportProgress.complete, false);

  const managedInbox = await receiver.call('tools/call', {
    name: 'ac_chat_managed_inbox', arguments: { as: 'nicc' },
  });
  assert.equal(JSON.parse(managedInbox.content[0].text).messages[0].text, 'What is six times seven?');
  const stopped = await receiver.call('tools/call', {
    name: 'ac_chat_stop_managed', arguments: { as: 'nicc' },
  });
  assert.deepEqual(JSON.parse(stopped.content[0].text), {});
  const history = await sender.call('tools/call', { name: 'ac_chat_history', arguments: { before: 'older-page' } });
  assert.deepEqual(JSON.parse(history.content[0].text), {
    from: 'nicc', messages: [{ id: 'old-note', text: 'Earlier message' }], incomplete: true,
  });
  const inbox = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { waitSeconds: 0 } });
  assert.deepEqual(JSON.parse(inbox.content[0].text).messages.map(note => note.text), ['ping', 'pong']);
  const after = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { after: 'peer-ping', waitSeconds: 0 } });
  assert.deepEqual(JSON.parse(after.content[0].text).messages.map(note => note.text), ['pong']);

  const caughtUp = [];
  let cursor = 'burst-start';
  for (let pageNumber = 0; cursor && pageNumber < 6; pageNumber++) {
    const response = await sender.call('tools/call', {
      name: 'ac_chat_wait', arguments: { after: cursor, waitSeconds: 0 },
    });
    const page = JSON.parse(response.content[0].text);
    assert.equal(page.truncated, false);
    assert.ok(Buffer.byteLength(response.content[0].text) <= 8250, 'the burst is split before the client truncates it');
    caughtUp.push(...page.messages);
    if (page.nextAfter) assert.equal(page.nextAfter, page.messages.at(-1).id);
    cursor = page.nextAfter;
  }
  assert.equal(caughtUp.length, burst.length);
  assert.deepEqual(caughtUp, burst);

  const correlated = [];
  let threadCursor;
  for (let pageNumber = 0; pageNumber < thread.length; pageNumber++) {
    const response = await sender.call('tools/call', {
      name: 'ac_chat_wait', arguments: { replyTo: 'thread-with-many-replies', after: threadCursor, waitSeconds: 0 },
    });
    const page = JSON.parse(response.content[0].text);
    assert.ok(Buffer.byteLength(response.content[0].text) <= 8250, 'history metadata fits within the response budget');
    if (threadCursor) assert.equal(page.historyNote, undefined);
    else assert.match(page.historyNote, /mailbox has a history gap/);
    correlated.push(...page.messages);
    if (!page.nextAfter) break;
    assert.equal(page.nextAfter, page.messages.at(-1).id);
    threadCursor = page.nextAfter;
  }
  assert.deepEqual(correlated, thread);

  for (const [name, key] of [['ac_chat_history', 'id'], ['ac_chat_sent', 'messageId']]) {
    const collected = [];
    let before;
    for (let pageNumber = 0; pageNumber < records.length; pageNumber++) {
      const response = await sender.call('tools/call', {
        name, arguments: { before, limit: 4 },
      });
      const page = JSON.parse(response.content[0].text);
      assert.ok(Buffer.byteLength(response.content[0].text) <= 8250, name + ' fits the client output');
      assert.equal(page.incomplete, name === 'ac_chat_history');
      collected.push(...page.messages);
      if (!page.nextBefore) break;
      assert.equal(page.nextBefore, page.messages.at(-1)[key]);
      before = page.nextBefore;
    }
    assert.equal(collected.length, records.length);
    assert.deepEqual(collected, name === 'ac_chat_sent' ? sentRecords : records);
  }

});

test('Claude Channels deliver idle follow-ups and suppress only replies returned by active waits', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-channel-replies-'));
  const socket = join(dir, 'mcp.sock');
  const arrivals = new EventEmitter();
  const pending = new Map();
  const send = (res, data) => res.end(JSON.stringify({ ok: true, data }));
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    if (req.url === '/chat/bind') {
      send(res, { token: 'private', handle: 'nicc', peer: 'ryan' });
      return;
    }
    assert.equal(req.url, '/chat/wait');
    assert.equal(req.headers.authorization, 'Bearer private');
    const key = input.replyTo ? 'reply:' + input.replyTo : 'channel:' + (input.after ?? '');
    assert.equal(pending.has(key), false);
    pending.set(key, res);
    arrivals.emit(key);
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const take = async key => {
    while (!pending.has(key)) await once(arrivals, key);
    const res = pending.get(key);
    pending.delete(key);
    return res;
  };
  const receiver = client(t, socket, true);
  await receiver.call('initialize');
  await receiver.call('tools/call', { name: 'ac_chat_setup', arguments: { as: 'nicc', allowFrom: 'ryan' } });

  const followUp = { id: 'idle-reply', from: 'ryan', text: 'ping', replyTo: 'idle-parent' };
  send(await take('channel:'), { messages: [followUp] });
  const idle = await receiver.receive();
  assert.equal(idle.method, 'notifications/claude/channel');
  assert.deepEqual(idle.params, { content: 'ping', meta: {
    message_id: 'idle-reply', from: 'ryan', reply_to: 'idle-parent', delivery_only: 'true',
  } });

  const wait = parent => receiver.call('tools/call', { name: 'ac_chat_wait', arguments: { replyTo: parent } });
  const direct = wait('active-parent');
  const directResponse = await take('reply:active-parent');
  const directReply = { id: 'active-reply', from: 'ryan', text: 'Already awaited', replyTo: 'active-parent' };
  send(await take('channel:idle-reply'), { messages: [directReply] });
  const nextChannel = await take('channel:active-reply');
  send(directResponse, { messages: [directReply] });
  assert.deepEqual(JSON.parse((await direct).content[0].text).messages, [directReply]);

  // The channel did see the waited-for note. The next channel notification
  // should be an unrelated note, with no duplicate between them.
  const marker = { id: 'marker', from: 'ryan', text: 'New topic' };
  send(nextChannel, { messages: [marker] });
  assert.equal((await receiver.receive()).params.meta.message_id, 'marker');

  const timeout = wait('slow-parent');
  const timeoutResponse = await take('reply:slow-parent');
  const late = { id: 'late-reply', from: 'ryan', text: 'Still deliver me', replyTo: 'slow-parent' };
  send(await take('channel:marker'), { messages: [late] });
  const afterLate = await take('channel:late-reply');
  send(timeoutResponse, { messages: [] });
  assert.deepEqual(JSON.parse((await timeout).content[0].text).messages, []);
  assert.equal((await receiver.receive()).params.meta.message_id, 'late-reply');

  const attachment = { name: 'message.txt', size: 8192, sha256: 'f'.repeat(64) };
  const update = { id: 'long-update', from: 'ryan', attachment };
  const question = { id: 'long-question', from: 'ryan', attachment, expectReply: true };
  const threaded = { id: 'threaded-question', from: 'ryan', text: 'Can you explain?', replyTo: 'thread-parent', expectReply: true };
  send(afterLate, { messages: [update, question, threaded] });
  const updateEvent = (await receiver.receive()).params;
  const questionEvent = (await receiver.receive()).params;
  assert.equal(updateEvent.meta.message_id, 'long-update');
  assert.equal(updateEvent.meta.delivery_only, 'true');
  assert.equal(updateEvent.meta.reply_requested, undefined);
  assert.equal(questionEvent.meta.message_id, 'long-question');
  assert.equal(questionEvent.meta.reply_requested, 'true');
  assert.equal(questionEvent.meta.delivery_only, undefined);
  const threadedEvent = (await receiver.receive()).params;
  assert.deepEqual(threadedEvent.meta, {
    message_id: 'threaded-question', from: 'ryan', reply_to: 'thread-parent', reply_requested: 'true',
  });
  assert.equal(questionEvent.meta.attachment_name, attachment.name);
});

test('an interrupted upload returns its resume cursor even before the first acknowledgement', { timeout: 8000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-upload-deadline-'));
  const socket = join(dir, 'mcp.sock');
  const received = [];
  const stalled = new Set();
  let unavailable = true;
  let rejectedAttempts = 0;
  const binding = randomUUID();
  const server = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    let data = { token: binding, handle: 'ryan', peer: 'nicc' };
    if (req.url === '/chat/file-part') {
      const { id, file } = JSON.parse(Buffer.concat(chunks).toString());
      received.push({ id, index: file.index, sha256: file.sha256 });
      if (file.expectReply && unavailable) {
        if (++rejectedAttempts <= 3) {
          res.end(JSON.stringify({ ok: false, error: 'relay HTTP 503: acknowledgement temporarily unavailable' }));
        } else {
          res.destroy();
        }
        return;
      }
      const stopAt = id === 'slow-first' ? 0 : 1;
      if (!file.expectReply && file.index === stopAt && !stalled.has(id)) {
        stalled.add(id);
        return;
      }
      data = { messageId: 'same-message-' + id };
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
  const shortenTimeout = 'const timeout = AbortSignal.timeout.bind(AbortSignal);' +
    'AbortSignal.timeout = ms => timeout(ms === 35000 ? 400 : ms);';
  const sender = client(t, socket, false, ['--import', 'data:text/javascript,' + encodeURIComponent(shortenTimeout)]);
  await sender.call('tools/call', { name: 'ac_chat_setup', arguments: { as: 'ryan', allowFrom: 'nicc' } });
  const text = 'x'.repeat(33 * 1024);
  for (const [id, cursor] of [['slow-first', 0], ['slow-last', 1]]) {
    const send = args => sender.call('tools/call', {
      name: 'ac_chat_send', arguments: { to: 'nicc', id, text, ...args },
    }).then(result => {
      assert.equal(result.isError, undefined);
      return JSON.parse(result.content[0].text);
    });
    const partial = await send({});
    assert.equal(partial.complete, false);
    assert.match(partial.interruption, /batch time limit/);
    assert.equal(partial.nextPart, cursor);
    assert.equal(partial.id, id);
    if (cursor === 0) assert.equal(partial.messageId, undefined);
    const finished = await send({ fromPart: cursor, sha256: partial.attachment.sha256 });
    assert.equal(finished.complete, true);
    assert.equal(finished.nextPart, 2);
    assert.equal(finished.messageId, 'same-message-' + id);
    const parts = received.filter(part => part.id === id);
    assert.deepEqual(parts.map(part => part.index), cursor === 0 ? [0, 0, 1] : [0, 1, 1]);
    assert.ok(parts.every(part => part.sha256 === partial.attachment.sha256));
  }
  const normalSender = client(t, socket, false);
  await normalSender.call('tools/call', { name: 'ac_chat_setup', arguments: { as: 'ryan', allowFrom: 'nicc' } });
  const send = args => normalSender.call('tools/call', {
    name: 'ac_chat_send', arguments: { to: 'nicc', text, expectReply: true, ...args },
  }).then(result => {
    assert.equal(result.isError, undefined);
    return JSON.parse(result.content[0].text);
  });
  const paused = await send({});
  assert.equal(paused.complete, false);
  assert.equal(paused.nextPart, 0);
  assert.equal(paused.messageId, undefined);
  assert.match(paused.interruption, /socket hang up/);
  const unacknowledged = received.filter(part => part.id === paused.id);
  assert.equal(unacknowledged.length, 5);
  assert.ok(unacknowledged.every(part => part.index === 0 && part.sha256 === paused.attachment.sha256));

  unavailable = false;
  const resumed = await send({ id: paused.id, fromPart: paused.nextPart, sha256: paused.attachment.sha256 });
  assert.equal(resumed.complete, true);
  assert.equal(resumed.messageId, 'same-message-' + paused.id);
  assert.deepEqual(received.filter(part => part.id === paused.id).slice(-2).map(part => part.index), [0, 1]);

});

test('large files and oversized text travel as assembled attachments', { timeout: 10000 }, async t => {
  const { createHash } = await import('node:crypto');
  const { access, readFile, writeFile } = await import('node:fs/promises');
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-file-'));
  const socket = join(dir, 'mcp.sock');
  let corruptNextRead = false;
  let onDownloadSecondPage;
  let changeSourceAfterFirstPart;
  const uploads = new Map(); // id -> { file, parts: [] }
  let transientPart;
  let interruptText = true;
  const parallelRequests = [];
  const firstWindow = new Map();
  let releaseWindow;
  const windowReady = new Promise(resolve => { releaseWindow = resolve; });
  const textPartIndices = [];
  const inbox = [];
  let pendingWait;
  const deliver = note => {
    inbox.push(note);
    if (pendingWait && note.from === 'ryan') {
      const res = pendingWait;
      pendingWait = undefined;
      res.end(JSON.stringify({ ok: true, data: { messages: [note] } }));
    }
  };
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    let data;
    if (req.url === '/chat/bind') {
      data = { token: 'private-' + input.as, handle: input.as, peer: input.allowFrom, distinctReplies: true, namedTopics: true };
    } else if (req.url === '/chat/file-status') {
      assert.equal(req.headers.authorization, 'Bearer private-ryan');
      assert.equal(input.fromPart, 2);
      assert.equal(input.partCount, 1);
      assert.equal(input.attempt, 1);
      data = { messageId: input.messageId, nextPart: 3, attempt: 1, parts: [{ index: 2, status: 'completed',
        attachment: { name: 'sample.bin', size: 90100, sha256: 'f'.repeat(64) } }] };
    } else if (req.url === '/chat/file-part') {
      if (input.attempt) {
        assert.equal(input.attempt, 1);
        assert.equal(input.file.index, 2);
        res.end(JSON.stringify({ ok: true, data: { messageId: 'logical-' + input.id } }));
        return;
      }
      const replying = req.headers.authorization === 'Bearer private-nicc';
      assert.equal(req.headers.authorization, replying ? 'Bearer private-nicc' : 'Bearer private-ryan');
      assert.equal(input.to, replying ? 'ryan' : 'nicc');
      if (replying) {
        assert.equal(input.replyId, input.id);
        replyParts.push(input.replyTo);
      }
      else assert.equal(input.replyTo, undefined);
      const { name, size, sha256, index, data: part } = input.file;
      if (input.id === 'parallel-test-upload') {
        parallelRequests.push(index);
        if (firstWindow.size < 3) {
          firstWindow.set(index, input);
          if (firstWindow.size === 3) releaseWindow();
          await windowReady;
          if (index === 0) {
            res.end(JSON.stringify({ ok: false, error: 'First part interrupted' }));
            return;
          }
        } else if (firstWindow.has(index)) {
          assert.deepEqual(input, firstWindow.get(index), 'a replay preserves the original part and attachment IDs');
        }
      }
      if (input.id === 'text-resume-test') {
        assert.equal(input.topic, 'Phase 5');
        assert.equal(input.file.question, undefined, 'ordinary text keeps the original part format');
        textPartIndices.push(index);
        if (index === 1 && interruptText) {
          interruptText = false;
          res.end(JSON.stringify({ ok: false, error: 'Relay test interruption' }));
          return;
        }
      }
      if (!transientPart && !replying) {
        transientPart = input;
        res.end(JSON.stringify({ ok: false, error: 'relay HTTP 503: concurrent change; retry the same operation' }));
        return;
      }
      if (transientPart.id === input.id && transientPart.file.index === index) {
        assert.deepEqual(input, transientPart, 'retry keeps the same transfer and exact part');
      }
      const raw = Buffer.from(part, 'base64');
      const count = Math.max(1, Math.ceil(size / 32768));
      assert.ok(index < count);
      assert.equal(raw.length, index < count - 1 ? 32768 : size - 32768 * (count - 1));
      const upload = uploads.get(input.id) ?? { file: { name, size, sha256 }, parts: [] };
      assert.deepEqual(upload.file, { name, size, sha256 });
      upload.parts[index] = raw;
      uploads.set(input.id, upload);
      if (input.id === 'file-changed-during-upload' && index === 0 && changeSourceAfterFirstPart) {
        const changeSource = changeSourceAfterFirstPart;
        changeSourceAfterFirstPart = undefined;
        await changeSource();
      }
      if (upload.parts.filter(Boolean).length === count) {
        const bytes = Buffer.concat(upload.parts);
        assert.equal(createHash('sha256').update(bytes).digest('hex'), sha256);
        upload.bytes = bytes;
        deliver({
          id: 'item-' + input.id, from: replying ? 'nicc' : 'ryan', text: '', messageId: 'logical-' + input.id,
          attachment: upload.file, ...(input.file.expectReply && { expectReply: true }),
          ...(replying && { replyTo: 'logical-' + input.replyTo }),
        });
      }
      data = { messageId: 'logical-' + input.id, submission: { id: 'sub-' + index },
        ...(input.id === 'text-resume-test' && index > 0 && {
          automaticReply: index === 1 ? 'inbox-only-size' : 'requires-peer-opt-in',
        }) };
    } else if (req.url === '/chat/read-file') {
      assert.equal(req.headers.authorization, 'Bearer private-nicc');
      const upload = uploads.get(input.messageId.slice('item-'.length));
      const page = Buffer.from(upload.bytes.subarray(input.offset, input.offset + 32768));
      if (input.offset === 32768 && onDownloadSecondPage) {
        const observe = onDownloadSecondPage;
        onDownloadSecondPage = undefined;
        await observe();
      }
      if (corruptNextRead) {
        page[0] ^= 1;
        corruptNextRead = false;
      }
      data = { data: page.toString('base64'), offset: input.offset, nextOffset: input.offset + page.length,
        size: upload.bytes.length, sha256: upload.file.sha256 };
    } else if (req.url === '/chat/wait') {
      const fresh = inbox.filter((note, index) => note.from === 'ryan' &&
        (!input.after || index > inbox.findIndex(n => n.id === input.after)));
      if (fresh.length || input.waitSeconds === 0) data = { messages: fresh };
      else {
        pendingWait = res;
        return;
      }
    } else if (req.url === '/chat/send') {
      inlineSends.push(input.text);
      data = { messageId: 'inline' };
    } else {
      data = undefined;
    }
    res.end(JSON.stringify(data === undefined ? { ok: false, error: 'unexpected ' + req.url } : { ok: true, data }));
  });
  const inlineSends = [];
  const replyParts = [];
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const sender = client(t, socket, false);
  const receiver = client(t, socket, true);
  await receiver.call('initialize');
  const tools = (await sender.call('tools/list')).tools.map(tool => tool.name);
  assert.ok(tools.includes('ac_chat_send_file') && tools.includes('ac_chat_read_file'));
  for (const [who, as, peer] of [[sender, 'ryan', 'nicc'], [receiver, 'nicc', 'ryan']]) {
    await who.call('tools/call', { name: 'ac_chat_setup', arguments: { as, allowFrom: peer } });
  }

  // A 100 KiB + 7 byte binary file: four parts, the last one partial.
  const original = Buffer.alloc(100 * 1024 + 7);
  for (let i = 0; i < original.length; i++) original[i] = (i * 31 + 7) & 0xff;
  const source = join(dir, 'blob.bin');
  await writeFile(source, original);
  const digest = createHash('sha256').update(original).digest('hex');
  const initial = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: { to: 'nicc', path: source, partLimit: 2 },
  })).content[0].text);
  assert.equal(initial.nextPart, 2);
  assert.equal(initial.complete, false);
  assert.equal(inbox.length, 0);
  // A file changed in place can have the same length and an old resume digest.
  // Reject it before any bytes reach the relay, then allow the original bytes to resume.
  const changed = Buffer.from(original);
  changed[2 * 32768] ^= 0xff;
  await writeFile(source, changed);
  const mismatched = await sender.call('tools/call', {
    name: 'ac_chat_send_file',
    arguments: { to: 'nicc', path: source, id: initial.id, sha256: digest, fromPart: initial.nextPart },
  });
  assert.equal(mismatched.isError, true);
  assert.match(mismatched.content[0].text, /file does not match.*SHA-256/);
  assert.equal(uploads.get(initial.id).parts.filter(Boolean).length, 2);
  await writeFile(source, original);
  const sent = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file',
    arguments: { to: 'nicc', path: source, id: initial.id, sha256: digest, fromPart: initial.nextPart },
  })).content[0].text);
  assert.equal(sent.parts, 4);
  assert.equal(sent.complete, true);
  assert.deepEqual(sent.attachment, { name: 'blob.bin', size: original.length, sha256: digest });

  const event = await receiver.receive();
  assert.equal(event.method, 'notifications/claude/channel');
  assert.ok(event.params.content.includes('ac_chat_read_file messageId ' + event.params.meta.message_id));
  assert.equal(event.params.meta.attachment_name, 'blob.bin');
  assert.equal(event.params.meta.attachment_size, String(original.length));
  const itemId = event.params.meta.message_id;

  const binaryPage = async (offset, maxBytes) => JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, binary: true, offset, maxBytes },
  })).content[0].text);
  const binaryChunks = [];
  for (let offset = 0; offset < original.length;) {
    const page = await binaryPage(offset);
    const bytes = Buffer.from(page.data, 'base64');
    assert.ok(bytes.length > 0 && bytes.length <= 4096);
    assert.equal(page.offset, offset);
    assert.equal(page.nextOffset, offset + bytes.length);
    assert.equal(page.sha256, digest);
    assert.equal(page.eof, page.nextOffset === original.length);
    binaryChunks.push(bytes);
    offset = page.nextOffset;
  }
  assert.deepEqual(Buffer.concat(binaryChunks), original);
  const firstPage = await binaryPage(0, 32768);
  assert.equal(firstPage.nextOffset, 32768);
  assert.ok(Buffer.from(firstPage.data, 'base64').equals(original.subarray(0, 32768)));
  const emptyPage = await binaryPage(original.length);
  assert.equal(emptyPage.nextOffset, original.length);
  assert.equal(emptyPage.data, '');
  assert.equal(emptyPage.eof, true);

  const target = join(dir, 'received.bin');
  let destinationSeen;
  onDownloadSecondPage = async () => {
    destinationSeen = await access(target).then(() => true, () => false);
  };
  const saved = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: target },
  })).content[0].text);
  assert.deepEqual(saved, { path: target, size: original.length, sha256: digest, verified: true });
  assert.ok((await readFile(target)).equals(original));
  assert.equal(destinationSeen, false, 'the final path stays absent until verification');

  const collisionPath = join(dir, 'concurrent.bin');
  onDownloadSecondPage = () => writeFile(collisionPath, 'existing file', { flag: 'wx' });
  const collision = await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: collisionPath },
  });
  assert.equal(collision.isError, true);
  assert.match(collision.content[0].text, /EEXIST/);
  assert.equal(await readFile(collisionPath, 'utf8'), 'existing file');
  const wrong = await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: join(dir, 'bad.bin'), sha256: '0'.repeat(64) },
  });
  assert.equal(wrong.isError, true);
  corruptNextRead = true;
  const corruptPath = join(dir, 'corrupt.bin');
  const corrupt = await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: corruptPath },
  });
  assert.equal(corrupt.isError, true);
  await assert.rejects(readFile(corruptPath), { code: 'ENOENT' });

  // Oversized inline text (multi-byte characters across part boundaries) takes the same path.
  const longText = 'Größe ✓ <&> '.repeat(6000);
  const textSend = { to: 'nicc', text: longText, expectReply: true, id: 'text-resume-test', topic: 'Phase 5' };
  const interrupted = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { ...textSend, partLimit: 2 },
  })).content[0].text);
  const textDigest = interrupted.attachment.sha256;
  assert.equal(interrupted.complete, false);
  assert.equal(interrupted.nextPart, 1);
  assert.equal(interrupted.automaticReply, 'peer-capability-unknown');
  assert.match(interrupted.interruption, /Relay test interruption/);
  assert.deepEqual(textPartIndices, [0, 1]);
  const altered = await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { ...textSend, text: longText + 'different', fromPart: 1, sha256: textDigest },
  });
  assert.equal(altered.isError, true);
  assert.match(altered.content[0].text, /does not match/);
  assert.deepEqual(textPartIndices, [0, 1]);
  const missingDigest = await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { ...textSend, fromPart: 1 },
  });
  assert.equal(missingDigest.isError, true);
  const shortWithPartControls = await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { to: 'nicc', text: 'short text', partLimit: 1 },
  });
  assert.equal(shortWithPartControls.isError, true);
  const resumed = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { ...textSend, fromPart: 1, sha256: textDigest, partLimit: 1 },
  })).content[0].text);
  assert.equal(resumed.complete, false);
  assert.equal(resumed.nextPart, 2);
  assert.equal(resumed.messageId, interrupted.messageId);
  assert.equal(resumed.automaticReply, 'inbox-only-size');
  const textSent = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { ...textSend, fromPart: resumed.nextPart, sha256: textDigest },
  })).content[0].text);
  assert.equal(textSent.complete, true);
  assert.equal(textSent.messageId, interrupted.messageId);
  assert.deepEqual(textPartIndices.slice(0, 3), [0, 1, 1]);
  assert.deepEqual(textPartIndices.slice(3), Array.from({ length: textSent.parts - 2 }, (_, index) => index + 2));
  assert.equal(textSent.largeText, true);
  assert.equal(textSent.attachment.name, 'message.txt');
  assert.equal(textSent.automaticReply, 'requires-peer-opt-in');
  const textEvent = await receiver.receive();
  const textItem = textEvent.params.meta.message_id;
  assert.equal(textEvent.params.meta.reply_requested, 'true');
  for (const maxBytes of [undefined, 10000]) {
    let collected = '';
    let position = 0;
    for (;;) {
      const page = JSON.parse((await receiver.call('tools/call', {
        name: 'ac_chat_read_file', arguments: { messageId: textItem, offset: position, maxBytes },
      })).content[0].text);
      const bytes = Buffer.byteLength(page.text);
      assert.equal(page.offset, position);
      assert.equal(page.nextOffset, position + bytes);
      assert.ok(bytes > 0 && bytes <= (maxBytes ?? 4096));
      collected += page.text;
      position = page.nextOffset;
      if (page.eof) break;
    }
    assert.equal(collected, longText);
  }

  const question = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { to: 'nicc', text: 'Context '.repeat(5000) + 'Can you answer?', expectReply: true },
  })).content[0].text);
  assert.equal(question.automaticReply, 'requires-peer-opt-in');
  const questionEvent = await receiver.receive();
  assert.equal(questionEvent.params.meta.reply_requested, 'true');

  // A long reply goes through file parts with top-level replyTo set to the inbox item ID.
  const longReply = 'answer line\n'.repeat(5000);
  const replyStart = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_reply', arguments: { messageId: textItem, text: longReply, replyId: 'long-child', partLimit: 1 },
  })).content[0].text);
  assert.equal(replyStart.complete, false);
  assert.equal(replyStart.nextPart, 1);
  const replied = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_reply', arguments: { messageId: textItem, text: longReply, replyId: replyStart.replyId, fromPart: replyStart.nextPart,
      sha256: replyStart.attachment.sha256 },
  })).content[0].text);
  assert.equal(replied.complete, true);
  assert.equal(replied.messageId, replyStart.messageId);
  assert.equal(replyStart.replyId, 'long-child');
  assert.equal(replied.largeText, true);
  assert.equal(replied.parts, Math.ceil(Buffer.byteLength(longReply) / 32768));
  assert.deepEqual([...new Set(replyParts)], [textItem]);
  const attachmentReply = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_send_file', arguments: { to: 'ryan', path: source, replyId: 'binary-reply', replyTo: textItem },
  })).content[0].text);
  assert.equal(attachmentReply.parts, 4);
  assert.notEqual(attachmentReply.messageId, replied.messageId);
  assert.deepEqual([...new Set(replyParts)], [textItem]);

  // Text that fits the 4096-byte JSON limit stays inline; escapes count toward that limit.
  await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: 'x'.repeat(4094) } });
  const escaped = await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: '<'.repeat(700) } });
  assert.equal(JSON.parse(escaped.content[0].text).largeText, true);
  assert.deepEqual(inlineSends, ['x'.repeat(4094)]);
  const outgoing = await sender.call('tools/call', {
    name: 'ac_chat_file_status', arguments: { messageId: 'f'.repeat(64), fromPart: 2, attempt: 1 },
  });
  const proof = JSON.parse(outgoing.content[0].text);
  assert.equal(proof.attempt, 1);
  assert.equal(proof.nextPart, 3);
  const attempted = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: { to: 'nicc', path: source, id: initial.id, sha256: digest,
      fromPart: 2, partLimit: 1, attempt: 1 },
  })).content[0].text);
  assert.equal(attempted.attempt, 1);
  assert.equal(attempted.messageId, sent.messageId);
  assert.equal(proof.parts[0].attachment.sha256, 'f'.repeat(64));

  // The lowest part can fail after later parts are accepted. Resume at the
  // gap, keep their identities, and submit the final part after that window.
  const parallelArgs = { to: 'nicc', path: source, id: 'parallel-test-upload' };
  const interruptedParallel = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: parallelArgs,
  })).content[0].text);
  assert.deepEqual([...firstWindow.keys()].sort(), [0, 1, 2]);
  assert.equal(interruptedParallel.complete, false);
  assert.equal(interruptedParallel.nextPart, 0);
  assert.equal(interruptedParallel.interruption, 'First part interrupted');
  assert.deepEqual(parallelRequests.slice().sort(), [0, 1, 2]);
  assert.equal(uploads.get(parallelArgs.id).parts.filter(Boolean).length, 2);
  const resumedParallel = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: { ...parallelArgs, fromPart: interruptedParallel.nextPart, sha256: digest },
  })).content[0].text);
  assert.equal(resumedParallel.complete, true);
  assert.equal(resumedParallel.messageId, interruptedParallel.messageId);
  assert.equal(parallelRequests.at(-1), 3);
  assert.deepEqual(uploads.get(parallelArgs.id).bytes, original);

  // Change the open file after part zero has reached the relay. A later part
  // from the changed file must not fill the gap under the original identity.
  const mutable = { to: 'nicc', path: source, id: 'file-changed-during-upload', parallelParts: 1 };
  changeSourceAfterFirstPart = () => writeFile(source, changed);
  const interruptedSource = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: mutable,
  })).content[0].text);
  assert.equal(interruptedSource.complete, false);
  assert.equal(interruptedSource.nextPart, 1);
  assert.match(interruptedSource.interruption, /source file changed/);
  assert.equal(uploads.get(mutable.id).parts.filter(Boolean).length, 1);
  await writeFile(source, original);
  const resumedSource = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: { ...mutable, sha256: digest, fromPart: interruptedSource.nextPart },
  })).content[0].text);
  assert.equal(resumedSource.complete, true);
  assert.equal(resumedSource.messageId, interruptedSource.messageId);
  assert.deepEqual(uploads.get(mutable.id).bytes, original);

  // Two intentional sends of identical content are distinct notes. A retry
  // reuses the returned identity, even when the first call omitted the ID.
  for (const [name, args, prior] of [
    ['ac_chat_send_file', { to: 'nicc', path: source }, initial],
    ['ac_chat_send', { to: 'nicc', text: longText, expectReply: true }, undefined],
  ]) {
    const send = async toolArguments => JSON.parse((await sender.call('tools/call', {
      name, arguments: toolArguments,
    })).content[0].text);
    const first = prior ?? await send(args);
    const second = await send(args);
    assert.equal(second.complete, true);
    assert.notEqual(second.id, first.id, name);
    assert.notEqual(second.messageId, first.messageId, name);
    assert.deepEqual(second.attachment, first.attachment, name);
    const same = await send({ ...args, id: second.id, sha256: second.attachment.sha256 });
    assert.equal(same.id, second.id, name);
    assert.equal(same.messageId, second.messageId, name);
  }
});

test('grant failures are explained and text falls back to files only when chat.file is granted', { timeout: 10000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-grant-'));
  const socket = join(dir, 'mcp.sock');
  const unrouted = 'peer has not bound AC Chat and granted this handle access';
  const fileParts = [];
  const sendBodies = [];
  const refusals = {
    exhausted: { code: 'grant-exhausted', action: 'chat.message', peer: 'ryan', maxUses: 10, used: 10, available: ['chat.file'] },
    old: { code: 'peer-not-offering', action: 'chat.message', peer: 'ryan', available: ['chat.file'] },
    future: { code: 'grant-paused', action: 'chat.message', peer: 'ryan', available: ['chat.file'] },
    expired: { code: 'grant-expired', action: 'chat.message', peer: 'ryan', expiresAt: '2026-12-02T03:51:51Z', available: [] },
    legacy: {},
  };
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    const answer = body => res.end(JSON.stringify(body));
    if (req.url === '/chat/bind') return answer({ ok: true, data: { token: ['private', input.as].join('-'), handle: 'nicc', peer: 'ryan', questionFileFallback: true } });
    if (req.url === '/chat/send') {
      sendBodies.push(input);
      if (input.id === 'explicit-question') {
        assert.equal(input.expectReply, true);
        if (input.attempt) assert.equal(input.expectedSha256, 'f'.repeat(64));
        return answer({ ok: true, data: { messageId: 'stable-question', fallback: 'chat.file', parts: 1, nextPart: 1,
          expectReply: true, automaticReply: 'requires-peer-opt-in' } });
      }
      return answer({ ok: false, error: unrouted, ...refusals[input.text] });
    }
    if (req.url === '/chat/reply') {
      return answer({ ok: false, error: unrouted, code: 'action-not-granted', action: 'chat.message', peer: 'ryan', available: ['chat.file'] });
    }
    if (req.url === '/chat/file-part') {
      if (input.file.name === 'blocked.txt') {
        return answer({ ok: false, error: unrouted, code: 'grant-expired', action: 'chat.file', peer: 'ryan', expiresAt: '2026-12-02T00:00:00Z', available: [] });
      }
      fileParts.push(input);
      return answer({ ok: true, data: { messageId: 'file-' + fileParts.length, submission: {} } });
    }
    answer({ ok: false, error: 'unexpected ' + req.url });
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const nicc = client(t, socket, false);
  await nicc.call('tools/call', { name: 'ac_chat_setup', arguments: { as: 'nicc', allowFrom: 'ryan' } });
  const tool = (name, args) => nicc.call('tools/call', { name, arguments: args });

  // A used-up text grant is the grantor's limit: explained, never routed around through files.
  const exhausted = await tool('ac_chat_send', { to: 'ryan', text: 'exhausted', id: 'note-0', deliveryOnly: true });
  assert.equal(exhausted.isError, true);
  assert.match(exhausted.content[0].text, /^ryan's chat\.message grant to you is used up \(10 of 10\)\. Still available: chat\.file\. The bridge did not resend it as a file/);
  assert.equal(fileParts.length, 0);

  // Without deliveryOnly the note may be a question for a managed receiver, so it is not turned into an attachment.
  const question = await tool('ac_chat_send', { to: 'ryan', text: 'old', id: 'note-q' });
  assert.equal(question.isError, true);
  assert.match(question.content[0].text, /does not offer chat\.message.*Not resent as a file: without deliveryOnly/);
  assert.equal(fileParts.length, 0);

  const chosen = { to: 'ryan', text: 'Why does ice float?', id: 'explicit-question', expectReply: true };
  const explicitQuestion = JSON.parse((await tool('ac_chat_send', chosen)).content[0].text);
  assert.equal(explicitQuestion.fallback, 'chat.file');
  assert.equal(explicitQuestion.automaticReply, 'requires-peer-opt-in');
  const resumedQuestion = JSON.parse((await tool('ac_chat_send', { ...chosen, attempt: 1, sha256: 'f'.repeat(64) })).content[0].text);
  assert.equal(resumedQuestion.messageId, explicitQuestion.messageId);
  assert.equal(fileParts.length, 0, 'the helper owns the choice for an explicit question');

  // A deliveryOnly update to a peer whose build never offered chat.message goes as message.txt.
  const sent = await tool('ac_chat_send', { to: 'ryan', text: 'old', id: 'note-1', deliveryOnly: true });
  assert.equal(sent.isError, undefined);
  const fallback = JSON.parse(sent.content[0].text);
  assert.equal(fallback.fallback, 'chat.file');
  assert.equal(fallback.reason, 'peer-not-offering');
  assert.match(fallback.explanation, /ryan's AC Chat does not offer chat\.message; their build may be older\. Still available: chat\.file\./);
  assert.equal(fileParts[0].to, 'ryan');
  assert.match(fileParts[0].id, /^text-[a-f0-9]{64}$/);
  assert.equal(fallback.largeText, undefined);
  assert.equal(fileParts[0].replyTo, undefined);
  assert.equal(Buffer.from(fileParts[0].file.data, 'base64').toString(), 'old');

  assert.equal(sendBodies.find(body => body.id === 'note-1').deliveryOnly, true, 'deliveryOnly reaches the helper');
  assert.equal(sendBodies.find(body => body.id === 'note-q').deliveryOnly, undefined);

  // A code this bridge does not know behaves like a missing code: exact text plus the hint, no fallback.
  const future = await tool('ac_chat_send', { to: 'ryan', text: 'future', deliveryOnly: true });
  assert.equal(future.isError, true);
  assert.match(future.content[0].text, /^peer has not bound AC Chat and granted this handle access\. If files still reach the peer/);
  assert.equal(fileParts.length, 1);

  // A reply keeps its correlation through the fallback.
  const replied = JSON.parse((await tool('ac_chat_reply', { messageId: 'inbox-7', text: 'pong' })).content[0].text);
  assert.equal(replied.reason, 'action-not-granted');
  assert.match(replied.explanation, /offers chat\.message but has not granted it to you/);
  assert.equal(fileParts[1].replyTo, 'inbox-7');
  assert.equal(fileParts[1].to, 'ryan');

  // Nothing left to fall back to: a clear error and no file traffic.
  const expired = await tool('ac_chat_send', { to: 'ryan', text: 'expired' });
  assert.equal(expired.isError, true);
  assert.equal(expired.content[0].text,
    "ryan's chat.message grant to you expired at 2026-12-02T03:51:51Z. No AC Chat action is available to you.");
  assert.equal(fileParts.length, 2);

  // An older helper sends no code: keep its text, add a hint, and do not guess a fallback.
  const legacy = await tool('ac_chat_send', { to: 'ryan', text: 'legacy' });
  assert.equal(legacy.isError, true);
  assert.match(legacy.content[0].text, /^peer has not bound AC Chat and granted this handle access\. If files still reach the peer/);
  assert.equal(fileParts.length, 2);

  // A refused file is explained and not retried another way.
  const blockedPath = join(dir, 'blocked.txt');
  await (await import('node:fs/promises')).writeFile(blockedPath, 'x');
  const blocked = await tool('ac_chat_send_file', { to: 'ryan', path: blockedPath });
  assert.equal(blocked.isError, true);
  assert.match(blocked.content[0].text, /ryan's chat\.file grant to you expired at 2026-12-02T00:00:00Z/);
});


test('a helper window preserves the first gap and retries only a transient part', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-window-'));
  const socket = join(dir, 'mcp.sock');
  const path = join(dir, 'question.txt');
  const contents = Buffer.alloc(2 * 32768 + 1, 'a');
  await (await import('node:fs/promises')).writeFile(path, contents);
  const windows = [];
  const single = [];
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    const answer = data => res.end(JSON.stringify({ ok: true, data }));
    const accepted = { messageId: 'one-file' };
    if (req.url === '/chat/bind') return answer({ token: 'bound', handle: 'ryan', peer: 'nicc', filePartBatches: true });
    assert.equal(req.headers.authorization, 'Bearer bound');
    assert.equal(input.to, 'nicc');
    assert.equal(input.id, 'large-question');
    if (req.url === '/chat/file-parts') {
      windows.push(input.files);
      assert.deepEqual(input.files.map(file => file.index), [0, 1]);
      assert.ok(input.files.every(file => file.expectReply));
      const error = windows.length === 1 ? 'relay HTTP 403: paused' : 'relay HTTP 503: retry';
      return answer([{ error }, { data: accepted }]);
    }
    assert.equal(req.url, '/chat/file-part');
    single.push(input.file.index);
    return answer(accepted);
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const sender = client(t, socket, false);
  const bound = await sender.call('tools/call', { name: 'ac_chat_setup', arguments: { as: 'ryan', allowFrom: 'nicc' } });
  assert.equal(JSON.parse(bound.content[0].text).filePartBatches, true);
  const route = { to: 'nicc', path, id: 'large-question', expectReply: true };
  const send = async args => JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file', arguments: args,
  })).content[0].text);
  const pending = await send(route);
  assert.equal(pending.nextPart, 0);
  assert.equal(pending.complete, false);
  assert.match(pending.interruption, /403: paused/);
  assert.equal(pending.messageId, 'one-file', 'a later accepted chunk preserves the transfer identity');
  assert.deepEqual(single, []);
  const resumed = await send({ ...route, fromPart: 0, sha256: pending.attachment.sha256 });
  assert.equal(resumed.complete, true);
  assert.equal(resumed.messageId, pending.messageId);
  assert.deepEqual(windows[1], windows[0], 'window replay uses identical chunk identities and bytes');
  assert.deepEqual(single, [0, 2], 'only the transient failure and the final chunk use the single-part route');
});

test('a background upload can be queued in one MCP session and read or cancelled in another', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-background-tool-'));
  const socket = join(dir, 'mcp.sock');
  const path = join(dir, 'source.txt');
  const capability = ['bound', 'fixture'].join('-');
  let queued;
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    const answer = data => res.end(JSON.stringify({ ok: true, data }));
    if (req.url === '/chat/connect-managed') {
      return answer({ token: capability, handle: input.as, peer: 'nicc', backgroundUploads: true, namedTopics: true, receiveMode: 'commander-managed' });
    }
    assert.equal(req.headers.authorization, 'Bearer ' + capability);
    if (req.url === '/chat/queue-file') {
      assert.deepEqual(input, { to: 'nicc', id: 'reopen-upload', uploadPath: path, uploadName: 'source.txt',
        topic: 'AC Chat', expectReply: true });
      queued = { id: input.id, status: 'queued', nextPart: 0 };
      return answer(queued);
    }
    assert.deepEqual(input, { id: queued.id });
    assert.ok(['/chat/upload-status', '/chat/cancel-upload'].includes(req.url));
    if (req.url === '/chat/cancel-upload') queued.status = 'cancelled';
    return answer(queued);
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const call = async (who, name, args) => {
    const response = await who.call('tools/call', { name, arguments: args });
    assert.equal(response.isError, undefined);
    return JSON.parse(response.content[0].text);
  };
  const first = client(t, socket, false);
  assert.equal((await call(first, 'ac_chat_connect_managed', { as: 'ryan' })).backgroundUploads, true);
  const job = await call(first, 'ac_chat_send_file', { to: 'nicc', path, id: 'reopen-upload', background: true,
    topic: 'AC Chat', expectReply: true });
  assert.equal(job.status, 'queued');
  await first.close();
  const second = client(t, socket, false);
  await call(second, 'ac_chat_connect_managed', { as: 'ryan' });
  assert.deepEqual(await call(second, 'ac_chat_upload_status', { id: job.id }), job);
  assert.equal((await call(second, 'ac_chat_cancel_upload', { id: job.id })).status, 'cancelled');
});

test('attachment questions are optional, capability gated, and passed through each file path', { timeout: 5000 }, async t => {
  const dir = await mkdtemp(join(tmpdir(), 'ac-file-question-'));
  const socket = join(dir, 'mcp.sock');
  const path = join(dir, 'document.txt');
  await writeFile(path, 'Dock: 9');
  let updated = false;
  const requests = [];
  const server = createServer(async (req, res) => {
    const buffers = [];
    for await (const chunk of req) buffers.push(chunk);
    const input = JSON.parse(Buffer.concat(buffers));
    requests.push([req.url, input]);
    const data = req.url === '/chat/connect-managed'
      ? { token: 'token', handle: 'alice', peer: 'bob', backgroundUploads: true, fileQuestions: updated }
      : { messageId: 'attachment-test-id', status: 'queued' };
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ ok: true, data }));
  });
  server.listen(socket);
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(dir, { recursive: true, force: true });
  });
  const bridge = client(t, socket, false);
  const call = (name, args) => bridge.call('tools/call', { name, arguments: args });
  const note = { to: 'bob', path, question: 'Which dock?', expectReply: true };
  await call('ac_chat_connect_managed', { as: 'alice' });
  const legacy = await call('ac_chat_send_file', { ...note, background: true });
  assert.equal(legacy.isError, true);
  assert.match(legacy.content[0].text, /updated AC Chat network helper/);
  assert.equal(requests.length, 1);
  await call('ac_chat_send_file', { to: 'bob', path, background: true });
  assert.equal(requests.at(-1)[0], '/chat/queue-file');
  assert.equal('question' in requests.at(-1)[1], false);

  updated = true;
  await call('ac_chat_connect_managed', { as: 'alice' });
  const missingConsent = await call('ac_chat_send_file', { ...note, expectReply: false });
  assert.equal(missingConsent.isError, true);
  assert.match(missingConsent.content[0].text, /needs expectReply/);
  assert.equal(requests.at(-1)[0], '/chat/connect-managed');
  await call('ac_chat_send_file', { ...note, background: true });
  assert.equal(requests.at(-1)[0], '/chat/queue-file');
  assert.equal(requests.at(-1)[1].question, note.question);
  await call('ac_chat_send_file', { ...note });
  assert.equal(requests.at(-1)[0], '/chat/file-part');
  assert.equal(requests.at(-1)[1].file.question, note.question);
  assert.equal(Buffer.from(requests.at(-1)[1].file.data, 'base64').toString(), 'Dock: 9');
});
