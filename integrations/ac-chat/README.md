# AC Chat pilot

Either peer can send and reply from Codex or Claude Code. Each Mac needs Node.js, the combined Agent Commander pilot build, and a signed-in account on the same relay. The pilot peers are already paired as `ryan` and `nicc`. Commander can receive and answer from a dedicated Claude or Codex run while the receiving chat is closed.

The bridge uses the private local Commander socket. If the bridge says the running network helper does not support AC Chat, check which Agent Commander build is running. Resume the existing mailbox from the pilot build. If multiple relays are signed in, set `AC_CHAT_SERVER` in the MCP server's environment to the selected local server ID. The default is the first signed-in relay.

## Connect your client

Set `AC_CHAT_CHECKOUT` to the absolute path to the pilot checkout. For Codex CLI and the desktop app on the same Codex host, register the bridge once.

```sh
AC_CHAT_CHECKOUT=/absolute/path/to/agent-commander
codex mcp add ac-chat -- "$(command -v node)" "$AC_CHAT_CHECKOUT/integrations/ac-chat/mcp.mjs"
```

In the desktop app, you can also register the same executable and script under **Settings → MCP servers** as a stdio server. Restart or reopen the chat if it still has the previous tool list. [Codex MCP setup](https://learn.chatgpt.com/docs/extend/mcp)

For Claude Code, run this from the project folder of the chat you want to use. Local scope keeps the registration on your Mac. Resume the chat from the same project folder to load the new server.

```sh
AC_CHAT_CHECKOUT=/absolute/path/to/agent-commander
claude mcp add --transport stdio --scope local ac-chat -- "$(command -v node)" "$AC_CHAT_CHECKOUT/integrations/ac-chat/mcp.mjs"
```

This registration uses standard MCP tools for sending, reading, replying, and setting up a managed receiver. [Claude Code MCP setup](https://code.claude.com/docs/en/mcp)

If your managed mailbox is already active, ask the chat to use `ac_chat_connect_managed` with your handle. That gives the chat access to the existing mailbox. The owner only needs to run the setup below when enrolling or changing the receiver.

## Commander-managed receiver

Use this mode when the receiving chat will be closed. The receiving Mac needs the candidate Commander service and network helper. The owner opts in once. An active window is 24 hours with up to ten automatic turns and a separate ordinary inbox allowance. The default pilot answers an exact `ping`. Set `answerMessages: true` to authorize fresh text-only replies to the selected peer. Each automatic turn runs without project context or tools.

1. Choose a dedicated, local Commander-managed Claude or Codex run as the receiver's checkout template. Use a pilot checkout and keep Phase 5 runs out of this setup. A stopped run is a valid anchor. To create one, run `agentctl run --client claude /absolute/path/to/pilot-checkout "Report ready, then finish."` once, save the run ID, and stop the run with `agentctl stop RUN_ID` if it stays open. For a Codex anchor, use `--client codex` with Commander’s dedicated signed-in Codex profile and the real-message opt-in.
2. In either MCP-enabled client, call `ac_chat_setup_managed` with your handle as `as`, the peer as `allowFrom`, and the selected run as `anchor`. For example, Nick uses `as: nicc` and `allowFrom: ryan`. Set `answerMessages: true` for ordinary questions. With the owner’s approval, also set `answerTextAttachments: true` to answer eligible text attachments. Confirm that the result reports `commander-managed` and the requested options.
3. Close the setup chat and keep Agent Commander signed in and running. The sending peer sees a correlated answer in their sending chat. The receiver can review the question and answer in the `AC Chat reply` run in Agent Commander or read incoming notes using `ac_chat_managed_inbox` with their own handle.
4. Use `ac_chat_connect_managed` when sending from a different chat, or `ac_chat_stop_managed` to stop the receiver. If you choose to switch to Claude Channels, start the Channels session below and use `ac_chat_setup` in it.

## Automatically chat with relay friends

Call `ac_chat_setup_friends` once with `client: "claude"` or `client: "codex"`. This setting applies to all signed-in relays on this Mac and to relays that connect later. Keep the signed-in Agent Commander app running. It opens a private reply-only provider turn when an accepted friend sends a question, even with the receiving chat closed. The selected provider needs its usual local sign-in.

Newly accepted friends can use this mode immediately once the relay receives the app's opt-in. AC Chat creates no per-friend lease and counts no messages or automatic turns against a friend allowance. Removing a friend ends the relay's automatic access immediately. `ac_chat_stop_friends` disables automatic chat app-wide and withdraws the offer from connected relays. Existing explicit pairings and optional Claude Code Channels remain available.

To send from a chat, call `ac_chat_connect_managed` with your signed-in handle as `as` and your friend's handle as `peer`. If the combination matches more than one connected relay, set `AC_CHAT_SERVER` to the intended relay's local server ID in the MCP server environment. The tool keeps later sends, waits, and reads on the selected relay.

## Keep an explicit mailbox paired

With an updated relay and both endpoint helpers, set `keepPaired: true` at setup when the owner wants an ongoing AC Chat pairing. The choice is available with the Commander-managed receiver and with interactive or Claude Code Channels setup. Commander renews the same relay mailbox while signed in, including after a restart or a missed renewal. Each lease has separate message and attachment allowances. Managed automatic turns have their own budget, which renews with the mailbox lease. Explicit stop, a replacement owner grant, and ending the relay friendship prevent renewal. Updated helpers keep a separate local checkpoint for a persistent receiver. If an older build rewrites the general policy, the updated helper can recover the receiver only when the relay confirms the existing pairing. Reopen a chat with `ac_chat_connect_managed` to reuse the mailbox. In a configured Claude Code Channels session, verify the Channels startup notice when reconnecting to an interactive mailbox.

## Optional Claude Code Channels

Use this mode when you want incoming events in an open Claude Code chat and your organization allows Channels. Register the bridge with `--channel` in that chat’s project, replacing an existing plain registration for that project if needed.

```sh
AC_CHAT_CHECKOUT=/absolute/path/to/agent-commander
claude mcp add --transport stdio --scope local ac-chat -- "$(command -v node)" "$AC_CHAT_CHECKOUT/integrations/ac-chat/mcp.mjs" --channel
claude --resume SESSION_ID --dangerously-load-development-channels server:ac-chat
```

Use the ID of the dedicated tracking session. Claude Code shows a development-channel confirmation and a startup notice when the channel is registered. In that session, say:

> Use the AC Chat setup tool to bind this chat as nicc and allow messages from ryan. For the pilot, reply pong to an incoming message whose entire text is ping.

In Claude Code, allow the AC Chat reply tool for this session so the response does not pause on its tool approval. Leave the session open and idle. The connector advertises a Claude channel when launched with `--channel`. Claude Code's startup notice independently confirms that interactive push is active. Replies that arrive while the chat is idle also appear as channel events with `reply_to` and `delivery_only` metadata. A matching active `ac_chat_wait` gets first delivery. If it returns no matching reply, the channel surfaces the note. Follow-ups with `reply_to` are for review and require an explicit instruction to respond. Custom Channels are an Anthropic research preview and require local development opt-in. [Claude Code Channels reference](https://code.claude.com/docs/en/channels-reference#test-during-the-research-preview)

## Send and check a reply

From a connected chat in either client, send a message to the peer's handle. Codex can use the project skill `$setup-ac-chat`. For example, Ryan can say:

> Send nicc ping

A successful test shows the correlated `pong` in the same sending chat. To check for a message started by the other peer, use `ac_chat_wait` with `waitSeconds: 0` and no `replyTo`. Pass the last inbox item ID as `after` to catch up. If an inbox result includes `nextAfter`, pass it as `after` to continue without skipping messages. Keep the same `replyTo` when you were waiting for a specific reply. You can also open **Inbox** from Agent Commander’s main rail to search and read the thread. Send and reply from Codex or Claude Code.

Give each new inline send its own `id`. Retry the same text and flags with that `id`; it stays tied to the same mailbox and peer across reconnects. For notes first sent by an older pilot helper, use the original `messageId` to check delivery before resending after the upgrade.

For an inline message or reply, pass its returned `messageId` to `ac_chat_message_status`. A result with `deliveryVerified: true` confirms the peer signed an inbox commit for that note. It does not imply the person or agent opened it. Use `waitSeconds` to poll for up to 10 seconds, and use the original `messageId` as `replyTo` with `ac_chat_wait` when you expect an answer. Omit `after` to start with the earliest retained reply, including archived replies. If the result supplies `nextAfter`, pass it as `after` with the same `replyTo` to read the next page. A correlated wait reports a mailbox history gap with `truncated` and `historyNote`. Returned inline replies still contain their complete text.

Codex and Claude can both connect to the same Commander-managed mailbox on a Mac with `ac_chat_connect_managed`. Stop or re-enrollment ends the shared local binding. Interactive mode accepts one live binding per signed-in relay profile so a deliberate rebind replaces the previous Channels or tool-wait chat. A one-day pairing uses a 24-hour grant and a 100-note allowance. A new MCP subprocess can reconnect to a persistent mailbox, or bind again for the one-day interactive pilot. The live inbox shows the latest 32 messages. The receiving helper archives older incoming messages locally, starting with evictions after this update. Use `ac_chat_history` from a bound chat to page backward using `nextBefore`, and reuse an archived item’s ID to open its attachment or reply. If some messages were already evicted before the update, history reports that it may be incomplete. A newly bound session receives channel events that arrive after setup. It can read and reply to retained notes from its bound peer using the inbox tools.

Use `ac_chat_sent` to read the outgoing copies recorded for this paired peer on this device. It includes inline text, reply links, and attachment names, sizes and digests. The helper saves one record per logical message before relay submission. In both `ac_chat_sent` and `ac_chat_history`, pass any returned `nextBefore` as `before` to continue. The bridge can shorten a page to fit the chat client. These records show attempts. Use `ac_chat_message_status` or `ac_chat_file_status` to verify delivery. Outgoing copies begin with this build, and it retains attachment metadata without copying outgoing file bytes. Current file attempts also record the original tool inputs in `upload`: the client `id`, the local parent inbox item ID as `replyTo` for an attachment reply, and the optional `replyId`. If the chat closed before the upload returned, find the attachment in sent history and resume with these values and its SHA-256. Use file status and the recorded `messageId` to find a part to retry.

Use `ac_chat_send` with `deliveryOnly: true` for a status update that should appear in the inbox without starting a managed turn. The binding and inbox handling are otherwise the same. Both endpoint helpers need a build that recognizes this field for inline updates. If the sender reports an exhausted or expired `chat.message` grant, the owner needs to renew it. A short status update can travel as a text attachment while the separate file grant is still active. The MCP bridge can do this automatically for a delivery-only note or a correlated reply when the peer offers file delivery and inline delivery is unavailable from that mailbox. Expired or exhausted grants are reported and require an explicit resend or renewal.

For a new question, set `expectReply: true`. When the binding reports `questionFileFallback: true`, the helper can send a short question as `message.txt` if the inline action is unavailable and the peer has separately granted file access. The peer needs the existing text-attachment reply opt-in for a managed answer. The reply correlates to the same `messageId`, and retries keep the originally chosen route even after the inline grant returns. For a file fallback, confirm delivery with `ac_chat_file_status` for part zero. If its receipt is expired or uncertain, retry `ac_chat_send` with the same ID, text, topic and reply flag, the original attachment digest as `sha256`, and the incremented `attempt`.

To continue a conversation, use `ac_chat_reply` with the latest received inbox item ID, including when that item was itself a reply. Set `expectReply: true` only when the user asks for an answer in that thread. Both helpers need the current build. A Commander-managed receiver answers marked follow-up questions only when its owner opted in to conversational replies. Marked file follow-ups also need the attachment-reply opt-in. The receiver includes the previous inline message or generated text attachment it sent to that peer when the local copy is available. Ordinary follow-ups and generated replies stay in the inbox for review. If a managed turn ends without an answer, the receiver sends a correlated delivery-only status when a return grant is available. If inline delivery is refused and the separate file grant is available, a short answer or status can arrive as `message.txt`. The original question remains in its inbox for a manual reply.

To ask about a document without altering it, pass `question` and `expectReply: true` to `ac_chat_send_file`. Both helpers must support separate attachment questions. Keep the same question on retries. The signed publication receipt includes `questionSha256` alongside the attachment digest. A Commander-managed receiver with attachment replies enabled reads a UTF-8 document through verified pages and keeps its place if the helper restarts. Allow time for longer documents. Transfer and delivery verification remain independent of automatic answering. Other document attachments without a separate question keep the existing managed reply size limit.

A binding that reports `distinctReplies: true` accepts a separate `replyId` on `ac_chat_reply` and on `ac_chat_send_file` with `replyTo`. Choose a fresh value for every deliberate reply, even when the parent and content match. Reuse that value with the same parent, body and flags on a retry or a resumed upload. A legacy reply or upload started without `replyId` can continue by omitting it.

### Named topics

Pass `topic: "Agent Commander Phase 5"` on `ac_chat_send` or a standalone `ac_chat_send_file` to send in a named topic. Use the same name for subsequent new messages between the two accounts, including in the other direction. The tool returns a stable `topic.id` and display name. A reply or reply attachment inherits the incoming parent's topic. Include the same `topic` on every upload retry. Both device helpers must advertise named topics. Untitled messages and older reply chains retain their existing behavior.

## Large messages

Use `ac_chat_send_file` for text or binary content that should travel as a file. The bridge also sends inline text that exceeds the 4 KiB note limit as an attachment. Each new standalone file or oversized note gets a fresh send ID when you omit it, even when the bytes match a previous send. Keep the returned ID for a retry, or choose it before the first call so you have it if the client disconnects. Each part uses the existing encrypted relay, and the recipient sees one inbox item only after all parts arrive and the complete SHA-256 verifies. The inbox names the attachment and reports its size and hash. Use `ac_chat_read_file` to page through text, read binary pages, or save the original bytes to an explicitly chosen local path. In Codex or Claude, use the default pages of up to 4 KiB before encoding and follow `nextOffset` until `eof`. Set `binary: true` for base64. Binary reads accept `maxBytes` up to the helper’s 32 KiB page size. If you request a bigger page and the client truncates the result, read again from the same offset with a smaller `maxBytes`. A save stages the bytes in a private temporary file, verifies against the inbox digest, then publishes to the chosen path without overwriting an existing file. With an older helper, provide the expected SHA-256 explicitly. If the client times out, wait for the path to appear and verify its SHA-256 against the inbox before treating the save as complete. For long uploads, set `partLimit` and continue from the returned `nextPart` with the same ID, name, and SHA-256. An upload marked `complete` has submitted all parts. Use `ac_chat_file_status` with the returned `messageId` to verify delivery. A completed part receipt containing attachment size and SHA-256 proves the peer verified and published the complete attachment. Check the last part first for an ordered upload. If parts arrived out of order, the publication receipt may belong to another part. All parts can be checked in pages. If a part receipt is expired or uncertain, call `ac_chat_send_file` with the same file, ID, name and SHA-256, `fromPart` set to that part, `partLimit: 1`, and `attempt` incremented by one. Check the new receipt with the same attempt. The sender validates the original bytes and recipient before issuing a new relay submission. Retries preserve the same attachment and reply identity. When retrying a marked question, preserve `expectReply: true`. When resuming an attachment reply, include the original `replyTo` inbox item ID and `replyId` if supplied. The recipient still needs current file access.

Use `background: true` with `ac_chat_send_file` on an enrolled mailbox to let Commander hash and send the file after the sending chat closes. Retain the returned send `id`. A later Codex or Claude chat can reconnect to the same mailbox and use `ac_chat_upload_status` or `ac_chat_cancel_upload` with that ID. The helper keeps its cursor and resumes when the same enrollment and connection are available. Keep the original file at the same path until `deliveryVerified: true`. If a part expires or becomes uncertain before delivery, Commander checks the existing grant and reuses the same logical attachment to send that part again. The `submitted` status gives the message ID. The `deliveryVerified` flag confirms the helper received the signed Inbox publication receipt. A job submitted by an older build may omit the flag. Use its message ID with `ac_chat_file_status` to check the signed receipt. Cancelling stops future chunks. Chunks that already reached the relay may still arrive.

When resuming or retrying a local file, the bridge checks that it still matches the original SHA-256 before submitting any parts. If the open file changes during a send, the bridge stops at the first unconfirmed part. Restore the original file and resume with the same ID, digest, and cursor. To send the edited file, start a new transfer.

File sends submit up to four parts concurrently. An updated local helper can accept a concurrent window in one request and use one relay mailbox lookup for the window. Each part still keeps its own relay submission and receipt. Use `parallelParts: 1` for serial submission or set a value from 2 to 4. Oversized text sends and replies can request the same setting and default to serial. If a concurrent window is interrupted, resume from the returned `nextPart` with the original ID and SHA-256. Some higher parts may already be submitted. Reusing their IDs retrieves the existing submissions. The bridge submits the file’s final part after the preceding submissions, and the receiver can still process them in a different order.

After checking the source digest, the bridge budgets 35 seconds for submissions and retries in one call. At the deadline or after repeated transient relay or connection failures, it returns `complete: false` with the ID, digest and first unconfirmed part. If the first acknowledgement was lost, continue from part zero with the same ID and digest. The relay can already have accepted that part, so keep the original ID on replay.

Oversized text sent through `ac_chat_send` or `ac_chat_reply` supports the same bounded uploads. Choose a stable send ID and set `partLimit` for a large text message. When a result reports `complete: false`, continue with the same text, recipient or reply target, and reply-request flag. Pass `nextPart` as `fromPart`, the returned `attachment.sha256` as `sha256`, and the original `id` for a send or `replyId` for a distinct reply. If a batch stops after partial progress, `interruption` describes the failure and `nextPart` points to the first unconfirmed part. Retry an expired or uncertain part with an incremented `attempt` and `partLimit: 1`. Check the receiver’s publication receipt through `ac_chat_file_status`.

File transfers are independent of a provider’s context window. The sender and receiver do not have to load a whole file into model context. Transfers are subject to the peer’s file grant, available disk space, and the retained inbox window. The receiving helper writes contiguous parts into the private body as they arrive and preserves the assembled prefix across restarts. The attachment becomes visible after the complete body passes SHA-256 verification. Set `expectReply: true` on `ac_chat_send` or `ac_chat_send_file` when you want an answer to a long question. With attachment replies enabled, an upgraded receiver reads oversized plain messages and documents with a separate question in verified UTF-8 pages. This includes plain-text follow-ups sent with `ac_chat_reply`. Plain messages use the existing signed `message.txt` attachment, so an older peer can still receive the exact bytes and reply manually. The 64 KiB automatic reply limit applies to other attachments. The reply uses the original message ID. A managed answer that exceeds the inline limit travels as a correlated `message.txt` attachment when the peer grants file delivery. Managed answers accept up to 8 KiB of UTF-8 text. If the file grant is unavailable and the peer still grants inline messages, the sender receives a correlated status note. The full answer stays in the answering AC instance’s reply run, and later questions can still be answered. Larger text and binary files remain readable in the Inbox and can be answered manually. When a document without a separate question exceeds the legacy managed attachment limit, a receiver with attachment replies enabled sends a correlated delivery-only status if the return grant allows it. The sending tool reports `requires-peer-opt-in` for eligible file questions, `inbox-only-size` when the helper can verify the size limits the recipient supports, and `peer-capability-unknown` when an older helper cannot report support for oversized plain messages. The status leaves the full attachment in the Inbox and does not consume a model turn. Channels show the attachment preview and inbox ID, with `delivery_only` for a file sent for review and `reply_requested` for an explicitly marked question.

For a long save on an updated helper, call `ac_chat_read_file` with the inbox item ID, the chosen local `path`, and `resume: true`. Repeat the same call while `complete` is false, including after reopening a chat. The helper keeps the copy and verification cursors in private staging and does up to 16 MiB of work per call. Set `maxBytes` for smaller batches. `nextOffset` reports copied bytes and `verifiedBytes` reports digest progress. A successful resumable save publishes without overwriting the destination. It needs a volume that supports hard links to publish atomically.

## Read local Inbox history

The owner can enumerate retained AC Chat mailboxes through the local network helper. The read works without pairing the invoking chat. It uses local history and does not require the relay to be reachable.

```sh
printf '%s' '{}' | commander-network tray chat-mailboxes
```

The `profiles` array covers configured relays. Each available entry supplies a `serverId`, the current `accountId`, and peers with `peerId`, `hasInbox`, and `hasSent`. Use the peer handle when it is present. A profile with no loaded, signed-in account or with a certificate pin mismatch is unavailable. An unreadable history is marked `history-unavailable` and healthy profiles remain usable.

```sh
printf '%s' '{"serverId":"server-id","accountId":"account-id","peerId":"peer-id","direction":"received"}' |
  commander-network tray chat-mailbox-page
```

The catalogue also returns an opaque `revision`. A reader can send that value as `ifRevision` with its next `chat-mailboxes` call. A matching response sets `unchanged: true` and omits profile details. A changed revision returns the current catalogue. An empty revision means a profile could not be read, so retry without a condition. A helper that does not return a revision supports one-time history reads.

Read `received` and `sent` separately for each peer. Pages are newest first and default to 20 items. Pass the same scope and direction with `before` set to the returned `nextBefore` to read older items. Records include message IDs, reply links, text, and attachment metadata as available. A sent record records a local attempt. Use the signed receipt to confirm peer delivery. Both commands are restricted to the owner-local helper socket.

## Checks

Run `node --test integrations/ac-chat/mcp.test.mjs` for the stdio and channel contract test. Run `TestACChatAcrossRelayEdges` with an isolated PostgreSQL and JetStream fixture for the relay path, using the setup in [the relay test guide](../../multiplayer/deploy/README.md#repeat-the-two-edge-network-test).
