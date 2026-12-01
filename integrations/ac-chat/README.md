# AC Chat pilot

The pilot connects Ryan's existing Codex conversation to Nick's dedicated Claude Code conversation. Both Macs use the same Commander relay. Each Mac needs a candidate `commander-network` helper that supports `/chat`, a signed-in local Agent Commander instance, and Node.js. Ryan and Nick are already paired as `ryan` and `nicc`.

The bridge uses the private local Commander socket. If multiple relays are signed in, set `AC_CHAT_SERVER` in the MCP server's environment to the selected local server ID. The default is the first signed-in relay.

## Commander-managed receiver

Use this mode when the receiver chat will be closed. Both the local Commander service and the network helper on Nick’s Mac must be on the candidate. Both Macs remain on the same relay. This mode takes a one-time opt-in, with a 24-hour grant and at most ten automatic turns per opt-in. The ordinary inbox allowance remains separate. The default keeps the exact-`ping` pilot. Set `answerMessages: true` to authorize a fresh text-only Claude or Codex turn for messages from the selected peer. Each turn has no local project context or tools.

1. Choose a dedicated, local Commander-managed Claude or Codex run as the receiver's checkout template. Use a pilot checkout and keep Phase 5 runs out of this setup. A stopped run is a valid anchor. Codex requires Commander’s dedicated signed-in Codex profile and uses the real-message opt-in. To create one, run `agentctl run --client claude /absolute/path/to/pilot-checkout "Report ready, then finish."` once, save the run ID, and stop the run with `agentctl stop RUN_ID` if it stays open.
2. Load the `ac-chat` MCP server in a setup conversation using Node and the absolute path to `mcp.mjs`. It needs only local stdio. In that conversation ask it to call `ac_chat_setup_managed` with `as: nicc`, `allowFrom: ryan`, and `anchor: RUN_ID`. For real questions, also pass `answerMessages: true`. If the owner authorizes automatic replies to attached questions, also set `answerTextAttachments: true`. Confirm the result says `commander-managed` and reports the requested answer mode.
3. Close the setup chat. Keep Agent Commander signed in and running on the Mac. Tell Ryan the chat is closed and the receiver is ready. Ryan can send an ordinary question and wait for its correlated answer. Ryan sees the reply in the sending Codex conversation. Nick can review the question and answer in the `AC Chat reply` run in Agent Commander. Nick can also call `ac_chat_managed_inbox` with `as: nicc` to read incoming notes without changing receiver mode.
4. To send from a chat while leaving the managed receiver armed, call `ac_chat_connect_managed` with your handle. To disable automatic turns, call `ac_chat_stop_managed` with `as: nicc`. To switch back to Channels, start the Channels session as below and use `ac_chat_setup` in that session.

## Keep the mailbox paired

With an updated relay and both endpoint helpers, set `keepPaired: true` at setup when the owner wants an ongoing AC Chat pairing. The choice is available with the Commander-managed receiver and with interactive or Claude Code Channels setup. Commander renews the same relay mailbox while signed in, including after a restart or a missed renewal. Each lease has separate message and attachment allowances. Managed automatic turns have their own budget, which renews with the mailbox lease. Explicit stop, a replacement owner grant, and ending the relay friendship prevent renewal. Reopen a chat with `ac_chat_connect_managed` to reuse the mailbox. In a configured Claude Code Channels session, verify the Channels startup notice when reconnecting to an interactive mailbox.

## Nick's receiver

In the checkout containing the candidate, register the MCP server with Claude Code. Use the terminal for the first pilot so you can explicitly enable the development channel.

```sh
claude mcp add --scope local ac-chat -- node "$PWD/integrations/ac-chat/mcp.mjs" --channel
claude --resume SESSION_ID --dangerously-load-development-channels server:ac-chat
```

Use the ID of the dedicated tracking session. Claude Code shows a development-channel confirmation and a startup notice when the channel is registered. In that session, say:

> Use the AC Chat setup tool to bind this chat as nicc and allow messages from ryan. For the pilot, reply pong to an incoming message whose entire text is ping.

In Claude Code, allow the AC Chat reply tool for this session so the response does not pause on its tool approval. Leave the session open and idle. The connector advertises a Claude channel when launched with `--channel`. Claude Code's startup notice independently confirms that interactive push is active. Replies that arrive while the chat is idle also appear as channel events with `reply_to` and `delivery_only` metadata. A matching active `ac_chat_wait` gets first delivery. If it returns no matching reply, the channel surfaces the note. Follow-ups with `reply_to` are for review and require an explicit instruction to respond. Custom Channels are an Anthropic research preview and require local development opt-in. [Claude Code Channels reference](https://code.claude.com/docs/en/channels-reference#test-during-the-research-preview)

## Ryan's sender

Add an MCP server named `ac-chat` in Codex Desktop settings with the stdio command `node` and the candidate's absolute `integrations/ac-chat/mcp.mjs` path as its argument. Reopen the original conversation if needed after MCP settings reload. The candidate includes the project skill `$setup-ac-chat`. Ask it to bind this chat as `ryan` and allow `nicc`, then say:

> Send nicc ping

A successful test shows the independently generated `pong` in the same Codex conversation, correlated to the original message. Nick should see the inbound channel event without issuing another prompt. A submission acknowledgement alone confirms submission, and the correlated reply confirms the round trip. To check for a message started by the other peer, ask the client to call `ac_chat_wait` with `waitSeconds: 0` and no `replyTo`. It reads the retained inbox. Use the last item ID as `after` on subsequent reads.

Only one live binding per signed-in relay profile on a Mac is supported in this pilot. A deliberate rebind replaces the previous one. A one-day pairing uses a 24-hour grant and a 100-note allowance. A new MCP subprocess can reconnect to a persistent mailbox, or bind again for the one-day interactive pilot. The live inbox shows the latest 32 messages. The receiving helper archives older incoming messages locally, starting with evictions after this update. Use `ac_chat_history` from a bound chat to page backward using `nextBefore`, and reuse an archived item’s ID to open its attachment or reply. If some messages were already evicted before the update, history reports that it may be incomplete. A newly bound session receives channel events that arrive after setup. It can read and reply to retained notes from its bound peer using the inbox tools.

Use `ac_chat_send` with `deliveryOnly: true` for a status update that should appear in the inbox without starting a managed turn. The binding and inbox handling are otherwise the same. Both endpoint helpers need a build that recognizes this field for inline updates. If the sender reports an exhausted or expired `chat.message` grant, the owner needs to renew it. A short status update can travel as a text attachment while the separate file grant is still active. The MCP bridge can do this automatically for a delivery-only note or a correlated reply when the peer offers file delivery and inline delivery is unavailable from that mailbox. Expired or exhausted grants are reported and require an explicit resend or renewal. Questions expecting a managed answer remain inline.

To continue a conversation, use `ac_chat_reply` with the latest received inbox item ID, including when that item was itself a reply. File replies use the same parent. Keep each new question that needs an automatic managed answer as a new send. Explicit follow-ups stay in the recipient's inbox for review.

## Large messages

Use `ac_chat_send_file` for text or binary content that should travel as a file. The bridge also sends inline text that exceeds the 4 KiB note limit as an attachment. Each part uses the existing encrypted relay, and the recipient sees one inbox item only after all parts arrive and the complete SHA-256 verifies. The inbox names the attachment and reports its size and hash. Use `ac_chat_read_file` to page through text, read binary pages, or save the original bytes to an explicitly chosen local path. A saved file is checked against the receiving inbox digest. With an older helper, provide the expected SHA-256 explicitly. For long uploads, set `partLimit` and continue from the returned `nextPart` with the same ID, name, and SHA-256. An upload marked `complete` has submitted all parts. Use `ac_chat_file_status` with the returned `messageId` to verify delivery. A completed part receipt containing attachment size and SHA-256 proves the peer verified and published the complete attachment. Check the last part first for an ordered upload. If parts arrived out of order, the publication receipt may belong to another part. All parts can be checked in pages. If a part receipt is expired or uncertain, call `ac_chat_send_file` with the same file, ID, name and SHA-256, `fromPart` set to that part, `partLimit: 1`, and `attempt` incremented by one. Check the new receipt with the same attempt. The sender validates the original bytes and recipient before issuing a new relay submission. Retries preserve the same attachment and reply identity. When retrying a marked question, preserve `expectReply: true`. When resuming an attachment reply, include the original `replyTo` inbox item ID. The recipient still needs current file access.

Oversized text sent through `ac_chat_send` or `ac_chat_reply` supports the same bounded uploads. Choose a stable send ID and set `partLimit` for a large text message. When a result reports `complete: false`, continue with the same text, recipient or reply target, and reply-request flag. Pass `nextPart` as `fromPart`, the returned `attachment.sha256` as `sha256`, and the original `id` for a send. If a batch stops after partial progress, `interruption` describes the failure and `nextPart` points to the first unconfirmed part. Retry an expired or uncertain part with an incremented `attempt` and `partLimit: 1`. Check the receiver’s publication receipt through `ac_chat_file_status`.

File transfers are independent of a provider’s context window. The sender and receiver do not have to load a whole file into model context. Transfers are subject to the peer’s file grant, disk space, and the retained inbox window. Set `expectReply: true` on `ac_chat_send` or `ac_chat_send_file` when you want an answer to a long question. With both helpers updated and the recipient’s attachment reply option enabled, Commander can read a complete verified UTF-8 attachment up to 64 KiB and pass it to the same isolated Claude or Codex reply turn. The reply uses the original message ID. Larger text and binary files remain readable in the inbox and can be answered manually. Channels can show the attachment preview and its inbox ID.

## Checks

Run `node --test integrations/ac-chat/mcp.test.mjs` for the stdio and channel contract test. Run `TestACChatAcrossRelayEdges` with an isolated PostgreSQL and JetStream fixture for the relay path, using the setup in [the relay test guide](../../multiplayer/deploy/README.md#repeat-the-two-edge-network-test).
