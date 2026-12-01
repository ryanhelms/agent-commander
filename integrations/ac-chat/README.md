# AC Chat pilot

The pilot connects Ryan's existing Codex conversation to Nick's dedicated Claude Code conversation. Both Macs use the same Commander relay. Each Mac needs a candidate `commander-network` helper that supports `/chat`, a signed-in local Agent Commander instance, and Node.js. Ryan and Nick are already paired as `ryan` and `nicc`.

The bridge uses the private local Commander socket. If multiple relays are signed in, set `AC_CHAT_SERVER` in the MCP server's environment to the selected local server ID. The default is the first signed-in relay.

## Nick's receiver

In the checkout containing the candidate, register the MCP server with Claude Code. Use the terminal for the first pilot so you can explicitly enable the development channel.

```sh
claude mcp add --scope local ac-chat -- node "$PWD/integrations/ac-chat/mcp.mjs" --channel
claude --resume SESSION_ID --dangerously-load-development-channels server:ac-chat
```

Use the ID of the dedicated tracking session. Claude Code shows a development-channel confirmation and a startup notice when the channel is registered. In that session, say:

> Use the AC Chat setup tool to bind this chat as nicc and allow messages from ryan. For the pilot, reply pong to an incoming message whose entire text is ping.

In Claude Code, allow the AC Chat reply tool for this session so the response does not pause on its tool approval. Leave the session open and idle. The connector advertises a Claude channel when launched with `--channel`. Claude Code's startup notice independently confirms that interactive push is active. Custom Channels are an Anthropic research preview and require local development opt-in. [Claude Code Channels reference](https://code.claude.com/docs/en/channels-reference#test-during-the-research-preview)

## Ryan's sender

Add an MCP server named `ac-chat` in Codex Desktop settings with the stdio command `node` and the candidate's absolute `integrations/ac-chat/mcp.mjs` path as its argument. Reopen the original conversation if needed after MCP settings reload. The candidate includes the project skill `$setup-ac-chat`. Ask it to bind this chat as `ryan` and allow `nicc`, then say:

> Send nicc ping

A successful test shows the independently generated `pong` in the same Codex conversation, correlated to the original message. Nick should see the inbound channel event without issuing another prompt. A submission acknowledgement alone confirms submission, and the correlated reply confirms the round trip. To check for a message started by the other peer, ask the client to call `ac_chat_wait` with `waitSeconds: 0` and no `replyTo`. It reads the retained inbox. Use the last item ID as `after` on subsequent reads.

Only one live binding per signed-in relay profile on a Mac is supported in this pilot. A deliberate rebind replaces the previous one. The pilot grant expires in 24 hours or after 100 deliveries. A new MCP subprocess requires setup again. The mailbox retains the latest 32 messages. A newly bound session receives channel events that arrive after setup. It can read and reply to retained notes from its bound peer using the inbox tools.

## Checks

Run `node --test integrations/ac-chat/mcp.test.mjs` for the stdio and channel contract test. Run `TestACChatAcrossRelayEdges` with an isolated PostgreSQL and JetStream fixture for the relay path, using the setup in [the relay test guide](../../multiplayer/deploy/README.md#repeat-the-two-edge-network-test).
