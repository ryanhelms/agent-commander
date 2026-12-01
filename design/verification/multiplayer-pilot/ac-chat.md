# Two-Mac AC Chat acceptance

Track the live result in [#428](https://github.com/ryanhelms/agent-commander/issues/428) and the accompanying PR checklist. Use the existing relay and authorized mailboxes. Each participant controls the build and receive settings on their own Mac.

## Observe renewal

- [ ] Each participant records the running helper revision and the start and end of the current 24-hour window in UTC. Record whether the receiver is Commander-managed and configured to keep the pairing.
- [ ] Keep the current helper and enrollment running through the last hour of each window. Compare the before and after records and confirm that the same local pairing has a newer 24-hour window. Record the observation time. Keep pairing IDs, credentials and local paths out of shared evidence.
- [ ] After renewal, verify both Macs are running the same checkpoint-capable helper revision and that the existing enrollment still connects. Compare the pairing locally before and after the upgrade.

The recorded pre-renewal baseline for this pilot is December 2, 2026 at 04:50:21 UTC for nicc and 06:53 UTC for Ryan. Presence on the relay only establishes that the helper is online. The isolated two-edge restart test covers recovery of an expired checkpoint. [Pairing tests](../../../multiplayer/internal/device/chat_pairing_test.go)

### Record the window locally

On each Mac, set `network_relay_dir` to the local relay directory under `~/.agent-commander/network/servers`, or under the configured network state directory. Use that Mac’s server ID from the configured relay list. Set `self` and `peer` to the two enrolled handles. The commands read saved receiver state without contacting the relay or changing the binding.

```sh
pilot_records=$(mktemp -d)

record_window() {
  (umask 077
   jq -es --arg self "$self" --arg peer "$peer" '
     map(.managedChat | select(.handle == $self and .peerHandle == $peer)) |
     if length != 1 then error("expected one matching receiver on this relay") else .[0] end |
     select((.pairingId | length) > 0 and (.anchor | length) > 0 and
            (.windowStartsAt | type) == "string" and (.expiresAt | type) == "string") |
     {pairingId, windowStartsAt, expiresAt}
   ' "$network_relay_dir"/policy-*.json > "$pilot_records/$1.json") &&
  jq 'del(.pairingId)' "$pilot_records/$1.json"
}

compare_windows() {
  jq -en --slurpfile before "$pilot_records/$1.json" \
         --slurpfile after "$pilot_records/$2.json" --arg expected "$3" '
    $before[0] as $old | $after[0] as $new |
    select(($old.pairingId | length) > 0 and ($new.pairingId | length) > 0) |
    {same_pairing: ($old.pairingId == $new.pairingId),
     window: (if $new.windowStartsAt > $old.windowStartsAt and $new.expiresAt > $old.expiresAt
              then "advanced"
              elif $new.windowStartsAt == $old.windowStartsAt and $new.expiresAt == $old.expiresAt
              then "unchanged" else "unexpected" end)} |
    select(.same_pairing and .window == $expected)
  '
}

record_window before
# After natural renewal, in the same shell:
record_window renewed && compare_windows before renewed advanced
# After upgrading the helper:
record_window upgraded && compare_windows renewed upgraded unchanged
```

Share only the printed timestamps and comparison result. If the comparison exits without a result, verify the local receiver before starting the named exchange. Keep the temporary snapshots local.

## Confirm both helpers are ready

After observing renewal, check the source revision or source-tree ID in each running bundle. Use the helper from that bundle when checking the relay. Connect each sending chat to its saved pairing with `ac_chat_connect_managed` and its own relay handle.

Confirm the paired inbox advertises named topics and paging from both sides. On each Mac, set `network_helper` to the running bundle’s `Contents/MacOS/commander-network` and use the other person’s handle for `peer`. This reads the selected relay and prints only the readiness fields.

```sh
printf '%s\n' '{}' | "$network_helper" tray status | jq --arg peer "$peer" '
  .data as $status | {
    local_online: $status.online,
    peer_online: any($status.friends[]?; .handle == $peer and .online),
    named_topics: any($status.shared[]?;
      .owner == $peer and any(.actions[]?; . == "chat.message") and
      any(.capabilities.tools[]?; . == "ac-chat.topics")),
    paging: any($status.shared[]?;
      .owner == $peer and any(.actions[]?; . == "chat.message") and
      any(.capabilities.tools[]?; . == "ac-chat.paged-messages"))
  }'
```

Start the named exchange when all four fields are true on both Macs. Keep the stage pending if a peer is online and its mailbox is still advertising an older capability. Record the readiness fields and observation time in the PR checklist.

## Exchange a fresh question

- [ ] From Ryan’s current Codex chat, send nicc a new, short question with a unique topic and an answer that can be checked. Nick confirms that his dedicated receiving chat is closed and that his owner-approved managed receiver is armed. Use a fresh question in the form “Send nicc ‘What is 37 plus 58?’ in the ‘AC Chat pilot <UTC timestamp>’ topic.” The expected answer is 95.
- [ ] Capture the send ID. Use `ac_chat_message_status` to verify the signed remote Inbox receipt, then use `ac_chat_wait` with the send ID as `replyTo`. Record the elapsed time, original message ID and correlated answer ID. A delivery-only status remains visible while waiting for an answer.
- [ ] Verify that the question and answer appear in the same Inbox topic and that searching for an answer phrase finds the exchange.
- [ ] Repeat with a fresh short question in the other provider direction, recording the sender client and the managed receiving provider. Keep both tests within the existing payload ceiling.

A verified receipt establishes remote mailbox delivery. The correlated answer establishes that the managed responder completed a turn. Optional Claude Code Channels has its own verification. [AC Chat tools](../../../.agents/skills/setup-ac-chat/SKILL.md)
