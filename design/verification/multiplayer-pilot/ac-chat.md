# Two-Mac AC Chat acceptance

Track the live result in [#428](https://github.com/ryanhelms/agent-commander/issues/428) and the accompanying PR checklist. Use the existing relay and authorized mailboxes. Each participant controls the build and receive settings on their own Mac.

## Observe renewal

- [ ] Each participant records the running helper revision and the start and end of the current 24-hour window in UTC. Record whether the receiver is Commander-managed and configured to keep the pairing.
- [ ] Keep the current helper and enrollment running through the last hour of each window. Compare the before and after records and confirm that the same local pairing has a newer 24-hour window. Record the observation time. Keep pairing IDs, credentials and local paths out of shared evidence.
- [ ] After renewal, verify both Macs are running the same checkpoint-capable helper revision and that the existing enrollment still connects. Compare the pairing locally before and after the upgrade.

The recorded pre-renewal baseline for this pilot is December 2, 2026 at 04:50:21 UTC for nicc and 06:53 UTC for Ryan. Presence on the relay only establishes that the helper is online. The isolated two-edge restart test covers recovery of an expired checkpoint. [Pairing tests](../../../multiplayer/internal/device/chat_pairing_test.go)

## Exchange a fresh question

- [ ] From Ryan’s current Codex chat, send nicc a new, short question with a unique topic and an answer that can be checked. Nick confirms that his dedicated receiving chat is closed and that his owner-approved managed receiver is armed.
- [ ] Capture the send ID. Use `ac_chat_message_status` to verify the signed remote Inbox receipt, then use `ac_chat_wait` with the send ID as `replyTo`. Record the elapsed time, original message ID and correlated answer ID. A delivery-only status remains visible while waiting for an answer.
- [ ] Verify that the question and answer appear in the same Inbox topic and that searching for an answer phrase finds the exchange.
- [ ] Repeat with a fresh short question in the other provider direction, recording the sender client and the managed receiving provider. Keep both tests within the existing payload ceiling.

A verified receipt establishes remote mailbox delivery. The correlated answer establishes that the managed responder completed a turn. Optional Claude Code Channels has its own verification. [AC Chat tools](../../../.agents/skills/setup-ac-chat/SKILL.md)
