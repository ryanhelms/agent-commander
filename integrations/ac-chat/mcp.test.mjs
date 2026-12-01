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
    } else if (req.url === '/chat/connect-managed') {
      assert.deepEqual(input, { as: 'nicc' });
      data = { token: ['private', input.as].join('-'), handle: input.as, peer: 'ryan', receiveMode: 'commander-managed' };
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
      assert.equal(input.deliveryOnly, true);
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
  const send = await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: 'ping', deliveryOnly: true } });
  assert.equal(JSON.parse(send.content[0].text).messageId, 'request');
  assert.ok(pendingPing, 'channel started waiting immediately after bind');
  pendingPing.end(JSON.stringify({ ok: true, data: {
    messages: [{ id: 'inbox-note', from: 'ryan', text: 'ping', messageId: 'request', deliveryOnly: true }],
  } }));
  const event = await receiver.receive();
  assert.equal(event.method, 'notifications/claude/channel');
  assert.deepEqual(event.params, { content: 'ping', meta: { message_id: 'inbox-note', from: 'ryan', delivery_only: 'true' } });
  const reply = await receiver.call('tools/call', { name: 'ac_chat_reply', arguments: { messageId: 'inbox-note', text: 'pong' } });
  assert.equal(JSON.parse(reply.content[0].text).messageId, 'response');
  const result = await sender.call('tools/call', { name: 'ac_chat_wait', arguments: { replyTo: 'request' } });
  assert.equal(JSON.parse(result.content[0].text).messages[0].text, 'pong');
  const managed = await receiver.call('tools/call', {
    name: 'ac_chat_setup_managed', arguments: { as: 'nicc', allowFrom: 'ryan', anchor: 'pilot-run', answerMessages: true },
  });
  assert.equal(JSON.parse(managed.content[0].text).receiveMode, 'commander-managed');
  const connection = await receiver.call('tools/call', {
    name: 'ac_chat_connect_managed', arguments: { as: 'nicc' },
  });
  assert.doesNotMatch(JSON.stringify(connection), /private-/);
  assert.equal(JSON.parse(connection.content[0].text).receiveMode, 'commander-managed');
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

test('large files and oversized text travel as assembled attachments', { timeout: 10000 }, async t => {
  const { createHash } = await import('node:crypto');
  const { readFile, writeFile } = await import('node:fs/promises');
  const dir = await mkdtemp(join(tmpdir(), 'ac-chat-file-'));
  const socket = join(dir, 'mcp.sock');
  const uploads = new Map(); // id -> { file, parts: [] }
  let transientPart;
  const inbox = [];
  let pendingWait;
  const deliver = note => {
    inbox.push(note);
    if (pendingWait) {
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
      data = { token: 'private-' + input.as, handle: input.as, peer: input.allowFrom };
    } else if (req.url === '/chat/file-part') {
      const replying = req.headers.authorization === 'Bearer private-nicc';
      assert.equal(req.headers.authorization, replying ? 'Bearer private-nicc' : 'Bearer private-ryan');
      assert.equal(input.to, replying ? 'ryan' : 'nicc');
      if (replying) replyParts.push(input.replyTo);
      else assert.equal(input.replyTo, undefined);
      const { name, size, sha256, index, data: part } = input.file;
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
      if (upload.parts.filter(Boolean).length === count) {
        const bytes = Buffer.concat(upload.parts);
        assert.equal(createHash('sha256').update(bytes).digest('hex'), sha256);
        upload.bytes = bytes;
        deliver({
          id: 'item-' + input.id, from: replying ? 'nicc' : 'ryan', text: '', messageId: 'logical-' + input.id,
          attachment: upload.file, ...(replying && { replyTo: 'logical-' + input.replyTo }),
        });
      }
      data = { messageId: 'logical-' + input.id, submission: { id: 'sub-' + index } };
    } else if (req.url === '/chat/read-file') {
      assert.equal(req.headers.authorization, 'Bearer private-nicc');
      const upload = uploads.get(input.messageId.slice('item-'.length));
      const page = upload.bytes.subarray(input.offset, input.offset + 32768);
      data = { data: page.toString('base64'), offset: input.offset, nextOffset: input.offset + page.length, size: upload.bytes.length };
    } else if (req.url === '/chat/wait') {
      const fresh = inbox.filter(note => !input.after || inbox.indexOf(note) > inbox.findIndex(n => n.id === input.after));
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
  const sent = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send_file',
    arguments: { to: 'nicc', path: source, id: initial.id, sha256: digest, fromPart: initial.nextPart },
  })).content[0].text);
  assert.equal(sent.parts, 4);
  assert.equal(sent.complete, true);
  assert.deepEqual(sent.attachment, { name: 'blob.bin', size: original.length, sha256: digest });

  const event = await receiver.receive();
  assert.equal(event.method, 'notifications/claude/channel');
  assert.match(event.params.content, /ac_chat_read_file messageId item-file-/);
  assert.equal(event.params.meta.attachment_name, 'blob.bin');
  assert.equal(event.params.meta.attachment_size, String(original.length));
  const itemId = event.params.meta.message_id;

  const firstPage = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, binary: true },
  })).content[0].text);
  assert.equal(firstPage.nextOffset, 32768);
  assert.ok(Buffer.from(firstPage.data, 'base64').equals(original.subarray(0, 32768)));

  const target = join(dir, 'received.bin');
  const saved = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: target, sha256: digest },
  })).content[0].text);
  assert.deepEqual(saved, { path: target, size: original.length, sha256: digest });
  assert.ok((await readFile(target)).equals(original));
  const wrong = await receiver.call('tools/call', {
    name: 'ac_chat_read_file', arguments: { messageId: itemId, path: join(dir, 'bad.bin'), sha256: '0'.repeat(64) },
  });
  assert.equal(wrong.isError, true);

  // Oversized inline text (multi-byte characters across part boundaries) takes the same path.
  const longText = 'Größe ✓ <&> '.repeat(6000);
  const textSent = JSON.parse((await sender.call('tools/call', {
    name: 'ac_chat_send', arguments: { to: 'nicc', text: longText },
  })).content[0].text);
  assert.equal(textSent.largeText, true);
  assert.equal(textSent.attachment.name, 'message.txt');
  const textEvent = await receiver.receive();
  const textItem = textEvent.params.meta.message_id;
  let collected = '';
  let position = 0;
  for (;;) {
    const page = JSON.parse((await receiver.call('tools/call', {
      name: 'ac_chat_read_file', arguments: { messageId: textItem, offset: position, maxBytes: 10000 },
    })).content[0].text);
    collected += page.text;
    position = page.nextOffset;
    if (page.eof) break;
  }
  assert.equal(collected, longText);

  // A long reply goes through file parts with top-level replyTo set to the inbox item ID.
  const longReply = 'answer line\n'.repeat(5000);
  const replied = JSON.parse((await receiver.call('tools/call', {
    name: 'ac_chat_reply', arguments: { messageId: textItem, text: longReply },
  })).content[0].text);
  assert.equal(replied.largeText, true);
  assert.equal(replied.parts, Math.ceil(Buffer.byteLength(longReply) / 32768));
  assert.deepEqual([...new Set(replyParts)], [textItem]);

  // Text that fits the 4096-byte JSON limit stays inline; escapes count toward that limit.
  await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: 'x'.repeat(4094) } });
  const escaped = await sender.call('tools/call', { name: 'ac_chat_send', arguments: { to: 'nicc', text: '<'.repeat(700) } });
  assert.equal(JSON.parse(escaped.content[0].text).largeText, true);
  assert.deepEqual(inlineSends, ['x'.repeat(4094)]);
});
