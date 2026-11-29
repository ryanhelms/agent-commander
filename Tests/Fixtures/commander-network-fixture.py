#!/usr/bin/env python3
"""Review fixture for the Commander network tray (increments 1 to 5).

Stands in for `commander-network tray VERB` so the panel can be previewed without a relay:

    AGENT_COMMANDER_NETWORK_PANEL=1 \
    COMMANDER_NETWORK_BIN="$PWD/Tests/Fixtures/commander-network-fixture.py" \
    swift run AgentCommander          # debug builds only

To run the cockpit itself against it, give the run a home of its own instead of the panel switch:

    AGENT_COMMANDER_HOME="$(mktemp -d)" \
    COMMANDER_NETWORK_BIN="$PWD/Tests/Fixtures/commander-network-fixture.py" \
    COMMANDER_NETWORK_FIXTURE_STATE="$AGENT_COMMANDER_HOME/network-fixture.json" \
    swift run AgentCommander          # debug builds only

The home must be an absolute path outside the live app's Application Support folder; otherwise the
bundled helper is used and the fixture is ignored.

It starts with three servers: ryan-mac (online, admin, with friends and one friend request),
studio-relay (online, not admin; fixture-sam is a friend on both, so the two rows are linked) and
team-relay (certificate changed). The feed has events on both online servers, three of them unseen.
Profile, presence, invite and membership changes are kept like the rest. To try a join link, open
`agentcommander://join?server=https%3A%2F%2Flab.example&pin=<pin>&code=fixture&from=fixture-sam`
with the pin the probe of lab.example shows; `join` then adds that server. Changes are kept in a scratch file so add, rename, favorite, trust, sign-in
and remove can be exercised; delete that file, or set COMMANDER_NETWORK_FIXTURE_STATE to a new
path, to start again. Every name, host and fingerprint here is made up. Nothing touches a network.

The friend request on ryan-mac is from fixture-priya and carries `requestedAt`, twelve minutes ago.
`accept` and `decline` take `{"server", "handle"}` (or the row's `id`, which is the handle) and
answer it; it then leaves `status` and the server's `incoming` count. Answering it twice is refused.

Increment 3: ryan-mac starts with two approvals waiting (one Consult, one Hand off), an access request
from fixture-jonas, a shared directory where sam-agent is granted and jonas-ios and mei-docs are only
offered, two hand-offs you sent (one done with a report, a patch and a branch; one waiting on its
owner), threads, and an audit log. Consult answers at once; a prompt containing "wait" stays pending
and one containing "deny" is denied. Share, approve, deny, request access, withdraw, comment and
apply are all kept in the scratch file. Apply writes nothing: it only checks the folder exists.
A patch answers `{"applied": name}`. The report answers `{"saved": path}`, under `Result.md`, or
under `Result.md.1a2b3c4d` when the folder already holds a `Result.md`.

COMMANDER_NETWORK_FIXTURE_APPROVALS controls the outcome for approval ap-3 on s-fixture-home.
The default, normal, lets the decision succeed. Choose expired to list an expired request,
relay-error or unauthorized to refuse the decision and keep the row, or answered-elsewhere
to remove the row when the decision is attempted. Use a fresh scratch state for each scenario.

COMMANDER_NETWORK_FIXTURE_NOW fixes the clock every time here is measured from: seconds since
1970. A headless picture sets it, with the same instant as the model's clock, so a countdown shows
the same figure on every run. Without it the fixture reads the real clock.

`threads` lists the threads you take part in on a server, newest first, at most 50: every `sent`
row (hand-offs, a review as agent.review, a fan-out as agent.fanout with `children`, and one consult),
with `peer` and `handle` empty, then what friends sent you. A received row always carries `comments`
(0 for none) and carries `lastCommentAt` only above 0. An approval still waiting is a received row too.

Increment 4: relay-worker starts handed over to fixture-sam with about 24 minutes left, and a
suggestion from fixture-sam waits in approvals. sam-agent offers Watch, Suggest and Review; its
trace starts with a few lines and gains one on each `watch` call. "Live remote work" also has a
finished review (two findings; `review-post` checks the URL and posts nothing) and a fan-out to
sam-agent and mei-agent with both answers in. A suggestion stays pending unless its text contains
"approve"; a review whose title contains "wait" stays pending; a fan-out prompt containing "wait"
leaves its last worker pending. `sent` rows of a fan-out carry `children` here. `handovers` rows carry
`handle` and `server` beside `user`, as the device agent sends them, and `handback` takes the friend's
handle or that account ID under `handle`.

Increment 6: Remote starts off with two paired devices. `remote-enable` serves nothing: it answers a
tailnet-shaped address with a new eight-character code that lasts ten minutes. `remote-devices`,
`remote-revoke`, `remote-rename` and `remote-disable` keep their state in the scratch file, and
`remote-devices` returns `pairing` while the code is unused and under ten minutes old. These verbs name no
server and refuse any field they don't know, as the device agent does.

Tailnet (design/COMMANDER-NETWORK-TAILNET.md): `tailnet-status`, `tailnet-relays` and `tailnet-join`
answer for a made-up tailnet, fixture-lab (MagicDNS suffix tail.example). No `tailscale` CLI runs.
COMMANDER_NETWORK_FIXTURE_TAILNET picks where this Mac starts:

    running   (the default) on fixture-lab with three tagged relays: studio-relay is online and
              already in the list (`added`, as the tailnet name of the saved studio-relay server),
              build-relay is online and attic-relay is offline. A relay you add turns `added` too.
    empty     on fixture-lab with no tagged relay.
    missing   the CLI isn't installed: `installed` is false and a join is refused.
    off       installed, not on a tailnet. `tailnet-join` with an `authKey` joins at once (a key
              containing "bad" is refused); without one it answers the browser join's short reply,
              `{"state": "needsLogin", "authURL": …}`, and the login is then pending.
    pending   a browser login is already open: `loginPending` with an `authURL`.
    error     every tailnet verb is refused, as when the CLI's output can't be read.

A pending login turns into `running` on the third `tailnet-status` read after it began. A join while
running is refused, as the device agent refuses it. The state is kept in the scratch file and starts
again when the variable changes. These verbs name no server and refuse any field they don't know.

Relay discovery (design/COMMANDER-NETWORK-DISCOVERY.md): `relay-discover`, `relay-discover-seen` and
`relay-join` answer for made-up relays. Nothing is browsed or dialled.
COMMANDER_NETWORK_FIXTURE_DISCOVERY picks what is nearby:

    nearby    (the default) build-relay on the tailnet (verified, open, joins with no pin), den-mini
              on the local network (invite only, its fingerprint needs confirming, and the pin it
              advertises matches), attic-relay on the tailnet (unreachable), and studio-relay, which
              is already in the list. The first three are `new` until `relay-discover-seen`.
    none      both sources ran and found nothing.
    offnet    this Mac is not on a tailnet: only den-mini is listed, and it can't be reached.

`relay-join` adds the relay as `server-add` would. It refuses a relay that needs confirming unless
`pin` is the observed pin, and never accepts another pin. The seen marks are kept in the scratch file.

Membership requests (design/COMMANDER-NETWORK-DISCOVERY.md): COMMANDER_NETWORK_FIXTURE_ACCESS makes
every `login` to a server that isn't signed in a refused one, and picks what follows. Unset, a
sign-in succeeds as before.

    requestable  the refusal can be followed by `membership-request`, which is taken (pending) and
                 approved on the third `membership-request-status` read after it.
    pending      a request made about two hours ago is still waiting.
    approved     a request was approved five minutes ago; the next `login` is admitted.
    denied       a request was declined three hours ago; asking again is refused for a day.
    full         `membership-request` is refused because the relay's queue is full.

After a refusal `status` carries `accessRequest` and the refusal as `error`. `membership-request`
without a refusal is refused ("sign in first…"), and on a signed-in server too ("already a member…").
`admin-requests` lists two people waiting on ryan-mac's admin and is refused on any other server;
`admin-request-decide` takes one off the list. Each refuses any field it doesn't know.

Increment 5: ryan-mac has two groups (relay-team, which you own, and ios-crew), two workspaces
(Relay reconnect on a merge queue with claims, a board and three queued branches; iOS onboarding on
pull requests), a host you lend (studio-mac) and two that friends lend (jonas-mac-mini is granted,
mei-gpu-box only offered), a knowledge library of four items with versions, reputation figures and
endorsements, a directory search and an admin policy. A grant may name `group` in place of `handle`.
`host.run` answers with exit 0; a command or argument containing "fail" exits 1 and one containing
"wait" stays pending. Sharing knowledge whose content looks like a secret is refused. A claim that
overlaps a live one is refused with its holder. `queue-merge` merges each queued branch, except one
whose name contains "fail" (tests fail) or "conflict". `queue-remove` takes one entry out by its
workspace and branch. `workspace-prs` lists three open pull requests for iOS onboarding; set
COMMANDER_NETWORK_FIXTURE_PRS to "empty" for none or "fail" for the signed-out `gh` refusal, and a
workspace whose repository is not on GitHub is refused as the device refuses it. jonas-mac-mini and studio-mac publish `capabilities.commands` (run-ios-ui-tests
allows extra arguments, build-release doesn't); mei-gpu-box publishes only `tools`, as an older
device does. `knowledge-install` writes nothing. Suspending
"fixture-nobody" or revoking device "d-unknown" is refused as not found.

After increment 5 (design/demos/main-window-5/TRAY-API.md): `admin-members` lists ryan-mac's five
members and six devices for its admin, with what was suspended or revoked here, and is refused on
studio-relay. `workspace-combined` lists a workspace's members with their published agents and
claim holders; `branch` is "" and `checks` null, as the device sends them. Workspaces and knowledge
items carry `ownerHandle`. Each host in `status.resources` carries `capabilities.commands`. `me`
carries the policy's `knowledgeDefault` and `knowledgeWidest`. `workspace-edit` changes a workspace
you own (Relay reconnect) and is refused for one you don't; `workspace-leave` takes you out of iOS
onboarding and is refused for the one you own. A refused claim carries `holder`, `agent` and
`claim` beside `error`, and so does a claim or edit of a card someone else holds (card-3).

Probe an address containing "fail" to see a failed step, or "trusted" for a certificate the system
already trusts. Any other address passes and asks for its fingerprint to be confirmed.
"""
import base64
import hashlib
import json
import os
import sys
import tempfile
from datetime import datetime, timedelta, timezone

STATE = os.environ.get("COMMANDER_NETWORK_FIXTURE_STATE") or os.path.join(
    tempfile.gettempdir(), "commander-network-fixture-state.json")


def clock():
    fixed = os.environ.get("COMMANDER_NETWORK_FIXTURE_NOW")
    try:
        return datetime.fromtimestamp(float(fixed), timezone.utc) if fixed else datetime.now(timezone.utc)
    except ValueError:
        return datetime.now(timezone.utc)


def now(delta_minutes=0):
    moment = clock() + timedelta(minutes=delta_minutes)
    return moment.strftime("%Y-%m-%dT%H:%M:%SZ")


def key(seed):
    digest = hashlib.sha256(seed.encode()).digest()
    pin = "sha256/" + base64.b64encode(digest).decode()
    return pin, ":".join(f"{byte:02X}" for byte in digest)


def seed():
    return {"servers": [
        {"id": "s-fixture-home", "url": "https://ryan-mac.tail.internal", "name": "ryan-mac", "favorite": True,
         "autoConnect": True, "pin": key("ryan-mac")[0], "lastUsedAt": now(-5), "state": "online",
         "signedIn": True, "handle": "fixture-ryan", "lastSeen": now(), "error": ""},
        {"id": "s-fixture-studio", "url": "https://studio.example", "name": "studio-relay", "favorite": False,
         "autoConnect": True, "pin": "", "lastUsedAt": now(-60), "state": "online",
         "signedIn": True, "handle": "fixture-ryan", "lastSeen": now(), "error": ""},
        {"id": "s-fixture-team", "url": "https://relay.team.example", "name": "team-relay", "favorite": False,
         "autoConnect": True, "pin": key("team-relay")[0], "lastUsedAt": now(-180), "state": "certChanged",
         "signedIn": False, "handle": "", "lastSeen": now(-120), "error": ""},
    ], "presence": "auto", "seen": 4,
        "profiles": {"s-fixture-home": {"handle": "fixture-ryan", "displayName": "Ryan (fixture)",
                                        "statusMessage": "Shipping the relay", "avatar": AVATAR},
                     "s-fixture-studio": {"handle": "fixture-ryan", "displayName": "", "statusMessage": "", "avatar": ""}},
        "membership": {"mode": "allowlist",
                       "allowedEmails": ["sam@example.test", "jonas@example.test", "mei@example.test", "ryan@example.test"],
                       "admins": ["ryan@example.test"], "memberCount": 4},
        "invites": 0,
        "resources": {"s-fixture-home": [
            {"id": "res-1", "name": "relay", "kind": "repo", "actions": REPO_ACTIONS},
            {"id": "res-2", "name": "relay-worker", "kind": "agent", "actions": AGENT_ACTIONS,
             "capabilities": {"harness": "claude", "model": "opus", "slots": 2, "tools": ["gh", "xcodebuild"],
                              "environments": ["ios-simulator"]}},
            {"id": "res-3", "name": "studio-mac", "kind": "host", "actions": ["host.run"],
             "capabilities": {"tools": ["run-relay-benchmarks"], "environments": ["apple-silicon", "128gb"],
                              "commands": [{"name": "run-relay-benchmarks", "allowArgs": False, "environment": "apple-silicon"}]}}]},
        "groups": {"s-fixture-home": [
            {"id": "grp-relay", "name": "relay-team", "owner": "u-ryan", "ownerHandle": "fixture-ryan",
             "members": ["fixture-ryan", "fixture-sam", "fixture-mei"]},
            {"id": "grp-ios", "name": "ios-crew", "owner": "u-jonas", "ownerHandle": "fixture-jonas",
             "members": ["fixture-jonas", "fixture-ryan"]}]},
        "workspaces": {"s-fixture-home": [
            {"id": "ws-relay", "owner": "u-ryan", "group": "grp-relay", "name": "Relay reconnect",
             "goal": "Make reconnects survive a lease renewal without dropping queued requests.",
             "repository": "github.com/example/relay", "base": "main", "integration": "queue",
             "claims": [
                 {"id": "cl-1", "kind": "paths", "key": "Sources/Relay/Lease.swift,Tests/Relay", "holder": "fixture-sam/sam-agent",
                  "expiresAt": now(42)},
                 {"id": "cl-2", "kind": "card", "key": "card-2", "holder": "fixture-ryan/relay-worker", "expiresAt": now(55)},
                 {"id": "cl-3", "kind": "issue", "key": "#212", "holder": "fixture-mei/mei-agent", "expiresAt": now(18)},
                 {"id": "cl-5", "kind": "card", "key": "card-3", "holder": "fixture-sam/sam-agent", "expiresAt": now(37)}]},
            {"id": "ws-ios", "owner": "u-jonas", "group": "grp-ios", "name": "iOS onboarding",
             "goal": "Ship the three-screen first-run flow behind a flag.",
             "repository": "github.com/example/commander-ios", "base": "develop", "integration": "pull_request",
             "claims": [{"id": "cl-4", "kind": "issue", "key": "#48", "holder": "fixture-jonas/jonas-ios",
                         "expiresAt": now(30)}]}]},
        "cards": {"ws-relay": [
            {"id": "card-1", "title": "Bound the renewal wait with a deadline", "state": "open", "assignee": "", "result": "",
             "body": "`relay.renewed()` has no deadline. Pass a 2 second timeout so a lost renewal fails the test."},
            {"id": "card-2", "title": "Key lease waiters by lease ID", "state": "claimed",
             "assignee": "fixture-ryan/relay-worker", "result": "",
             "body": "## Why\n\n`renewed()` resumes every waiter, including ones for an older lease.\n\n"
                     "## Done when\n\n- Waiters are keyed by lease ID\n- `LeaseTests` cover two overlapping leases"},
            {"id": "card-3", "title": "Replay queued requests after reconnect", "state": "claimed",
             "assignee": "fixture-sam/sam-agent", "result": "", "body": ""},
            {"id": "card-4", "title": "Add a reconnect soak test to CI", "state": "open", "assignee": "", "result": "", "body": ""},
            {"id": "card-5", "title": "Reproduce the CI flake locally", "state": "done", "assignee": "fixture-sam/sam-agent",
             "result": "Reproduced in 1 of 5 runs. The link drops before the renewal lands. Branch `collab/repro-flake`.",
             "body": ""},
            {"id": "card-6", "title": "Write down the lease state machine", "state": "done", "assignee": "fixture-mei/mei-agent",
             "result": "See `docs/lease-states.md` in pull request 207.", "body": ""}],
            "ws-ios": [
            {"id": "card-7", "title": "Welcome screen copy", "state": "open", "assignee": "", "result": "", "body": ""}]},
        "queue": [
            {"workspace": "ws-relay", "branch": "collab/repro-flake", "checkout": "/Users/fixture/relay",
             "test": ["swift", "test"], "added": now(-190), "state": "merged", "output": ""},
            {"workspace": "ws-relay", "branch": "collab/soak-test", "checkout": "/Users/fixture/relay",
             "test": ["swift", "test"], "added": now(-75), "state": "failed",
             "output": "Test Case 'ReconnectSoakTests.testThousandRenewals' started.\n"
                       "ReconnectSoakTests.swift:61: error: expected 1000 renewals, got 997\n"
                       "Executed 212 tests, with 1 failure (0 unexpected) in 48.201 seconds"},
            {"workspace": "ws-relay", "branch": "collab/lease-waiters", "checkout": "/Users/fixture/relay",
             "test": ["swift", "test"], "added": now(-12), "state": "queued", "output": ""},
            {"workspace": "ws-relay", "branch": "collab/replay-queue", "checkout": "/Users/fixture/relay",
             "test": ["swift", "test"], "added": now(-4), "state": "queued", "output": ""}],
        "knowledge": {"s-fixture-home": [
            {"id": "kn-skill", "owner": "u-sam", "kind": "skill", "name": "relay-triage", "visibility": "group:grp-relay",
             "version": 3, "createdAt": now(-300),
             "content": "# Relay triage\n\nUse this when a relay test flakes.\n\n1. Read the failing test and the lease code.\n"
                        "2. Run the test 20 times: `swift test --filter Reconnect`.\n3. Report the failure rate before changing anything.\n"},
            {"id": "kn-mcp", "owner": "u-ryan", "kind": "mcp", "name": "github-issues", "visibility": "friend:fixture-sam",
             "version": 1, "createdAt": now(-1500),
             "content": "{\n  \"mcpServers\": {\n    \"github\": {\n      \"command\": \"gh-mcp\",\n"
                        "      \"env\": {\"GITHUB_TOKEN\": \"${GITHUB_TOKEN}\"}\n    }\n  }\n}"},
            {"id": "kn-prompt", "owner": "u-mei", "kind": "prompt", "name": "Review for races", "visibility": "server",
             "version": 2, "createdAt": now(-2900),
             "content": "Review this diff for **data races** only. For each one, name the two accesses and the missing guard."},
            {"id": "kn-notes", "owner": "u-ryan", "kind": "instructions", "name": "Commit style", "visibility": "private",
             "version": 1, "createdAt": now(-5000),
             "content": "Write commit subjects in the imperative. Keep them under 60 characters."}]},
        "knowledgeVersions": {
            "kn-skill": [
                {"version": 1, "visibility": "private", "createdAt": now(-9000),
                 "content": "# Relay triage\n\nRead the failing test first."},
                {"version": 2, "visibility": "friend:fixture-ryan", "createdAt": now(-4000),
                 "content": "# Relay triage\n\n1. Read the failing test and the lease code.\n2. Run the test 20 times."}],
            "kn-prompt": [
                {"version": 1, "visibility": "friend:fixture-ryan", "createdAt": now(-6000),
                 "content": "Review this diff for data races."}]},
        "reputation": {
            "dir-sam-agent": {"completed": 41, "accepted": 33, "rejected": 4, "medianSeconds": 412.0},
            "dir-jonas-mini": {"completed": 18, "accepted": 15, "rejected": 1, "medianSeconds": 96.0},
            "res-2": {"completed": 12, "accepted": 9, "rejected": 2, "medianSeconds": 1840.0},
            "res-3": {"completed": 3, "accepted": 3, "rejected": 0, "medianSeconds": 55.0}},
        "endorsements": {
            "dir-sam-agent": [{"handle": "fixture-mei", "skill": "swift concurrency"},
                              {"handle": "fixture-jonas", "skill": "swift concurrency"},
                              {"handle": "fixture-jonas", "skill": "flaky tests"}],
            "dir-jonas-mini": [{"handle": "fixture-sam", "skill": "ios ui tests"}]},
        "policy": {"knowledgeDefault": "private", "knowledgeWidest": "server", "reputationVisibility": "friends",
                   "directory": True, "maxGrantDays": 30, "maxBudgetTokens": 0, "retentionDays": 90},
        "suspended": [], "revokedDevices": [],
        "grants": {"s-fixture-home": [
            {"id": "g-1", "handle": "fixture-sam", "kind": "agent", "resource": "res-2", "capability": "agent.ask",
             "maxUses": 10, "expiresAt": now(60 * 20), "approval": "ask", "budgetTokens": 200000, "attribution": "owner"},
            {"id": "g-2", "handle": "fixture-sam", "kind": "agent", "resource": "res-2", "capability": "agent.handoff",
             "maxUses": 10, "expiresAt": now(60 * 20), "approval": "ask", "budgetTokens": 200000, "attribution": "owner"},
            {"id": "g-3", "handle": "fixture-sam", "kind": "agent", "resource": "res-2", "capability": "agent.suggest",
             "maxUses": 10, "expiresAt": now(60 * 20), "approval": "ask", "budgetTokens": 200000, "attribution": "owner"},
            {"id": "g-4", "handle": "fixture-jonas", "kind": "agent", "resource": "res-2", "capability": "agent.ask",
             "maxUses": 5, "expiresAt": now(60 * 20), "approval": "ask", "budgetTokens": 50000, "attribution": "owner"}]},
        "handovers": {"s-fixture-home": [{"user": "u-sam", "handle": "fixture-sam", "server": "s-fixture-home",
                                          "resource": "res-2", "until": now(24)}]},
        "remote": {"running": False, "url": "", "code": "", "devices": [
            {"id": "RD7K2MQA", "name": "Ryan’s iPhone", "paired": now(-60 * 24 * 3), "expires": now(60 * 24 * 27)},
            {"id": "RD3XW9PT", "name": "iPad mini", "paired": now(-60 * 24 * 21), "expires": now(60 * 24 * 9)}]},
        "approvals": {"s-fixture-home": [
            {"id": "ap-3", "peer": "fixture-sam", "resource": "res-2", "action": "agent.suggest",
             "summary": json.dumps({"text": "Pin the lease clock in the test instead of sleeping for the renewal."}),
             "arrived": now(-1), "expires": now(60 * 24 - 1)},
            {"id": "ap-1", "peer": "fixture-sam", "resource": "res-2", "action": "agent.ask",
             "summary": json.dumps({"text": "Why does the reconnect test flake on CI but pass locally?"}),
             "arrived": now(-3), "expires": now(60 * 24 - 3)},
            {"id": "ap-2", "peer": "fixture-sam", "resource": "res-2", "action": "agent.handoff",
             "summary": json.dumps({"title": "Run tests on relay", "task": "Run the relay test suite and report failures."}),
             "arrived": now(-14), "expires": now(60 * 24 - 14)}]},
        "access": {"s-fixture-home": [
            {"id": "ar-1", "resource": "res-1", "owner": "u-ryan", "ownerHandle": "fixture-ryan", "requester": "u-jonas",
             "requesterHandle": "fixture-jonas", "actions": ["issue.read", "issue.comment"],
             "note": "I want to triage the open relay issues this week.", "status": "pending", "createdAt": now(-50)},
            {"id": "ar-2", "resource": "dir-mei-docs", "owner": "u-mei", "ownerHandle": "fixture-mei", "requester": "u-ryan",
             "requesterHandle": "fixture-ryan", "actions": ["issue.read"], "note": "", "status": "pending",
             "createdAt": now(-600)}]},
        "sent": {"s-fixture-home": [
            {"request": "rq-fanout-1", "child": "", "resource": "dir-sam-agent", "action": "fanout:agent.ask",
             "title": "Where should the retry budget live?", "at": now(-21), "status": "ok",
             "value": {"text": FANOUT_ANSWERS["dir-sam-agent"]},
             "children": [{"id": "c-fan-1", "resource": "dir-sam-agent", "action": "agent.ask", "status": "ok",
                           "value": {"text": FANOUT_ANSWERS["dir-sam-agent"]}},
                          {"id": "c-fan-2", "resource": "dir-mei-agent", "action": "agent.ask", "status": "ok",
                           "value": {"text": FANOUT_ANSWERS["dir-mei-agent"]}}]},
            {"request": "rq-review-1", "child": "c-review-1", "resource": "dir-sam-agent", "action": "review.request",
             "title": "Wait for lease renewal before dropping the link", "at": now(-33), "status": "ok", "value": REVIEW},
            {"request": "rq-handoff-2", "child": "c-2", "resource": "dir-sam-agent", "action": "agent.handoff",
             "title": "Add a retry to the avatar upload", "at": now(-8), "status": "pending", "value": None},
            {"request": "rq-handoff-1", "child": "c-1", "resource": "dir-sam-agent", "action": "agent.handoff",
             "title": "Fix flaky reconnect test", "at": now(-95), "status": "ok",
             "value": {"run": "run-fixture-1", "worker": "w-fixture-1"}}]},
        "threads": {"rq-handoff-1": [
            {"id": "cm-1", "author": "fixture-ryan", "authorKind": "person", "at": now(-94),
             "text": "The flake shows up about one run in five on CI. Logs attached to the hand-off."},
            {"id": "cm-2", "author": "sam-agent", "authorKind": "agent", "at": now(-70),
             "text": "Reproduced. The test races the lease renewal. I am adding a wait on the renewal event."},
            {"id": "cm-3", "author": "fixture-sam", "authorKind": "person", "at": now(-40),
             "text": "Looks right to me. Take the patch when it lands."}]},
        "consults": {"s-fixture-home": [
            {"request": "rq-consult-1", "resource": "dir-mei-agent", "action": "agent.ask",
             "title": "How should the lease renewal back off?", "at": now(-52)}]},
        "received": {"s-fixture-home": [
            {"request": "rq-in-9", "resource": "res-2", "action": "agent.ask", "title": "Explain the lease renewal path",
             "at": now(-200), "peer": "u-sam", "handle": "fixture-sam"},
            {"request": "rq-in-8", "resource": "res-2", "action": "agent.handoff", "title": "Bisect the reconnect flake",
             "at": now(-1400), "peer": "u-sam", "handle": "fixture-sam"}]},
        "audit": [
            {"request": "rq-in-9", "peer": "fixture-sam", "resource": "res-2", "action": "agent.ask", "started": now(-200),
             "ended": now(-199), "outcome": "ok", "tokens": 18400, "summary": "Explained the lease renewal path."},
            {"request": "rq-in-8", "peer": "fixture-sam", "resource": "res-2", "action": "agent.handoff", "started": now(-1400),
             "ended": now(-1360), "outcome": "ok", "tokens": 96200, "summary": "Run run-fixture-0 finished with a patch."},
            {"request": "rq-in-7", "peer": "fixture-jonas", "resource": "res-1", "action": "git.push", "started": now(-2900),
             "ended": now(-2900), "outcome": "denied", "tokens": 0, "summary": "Denied by you."},
            {"request": "rq-in-6", "peer": "fixture-sam", "resource": "res-2", "action": "agent.ask", "started": now(-4300),
             "ended": now(-4300), "outcome": "budget_exhausted", "tokens": 0, "summary": ""}]}


def load():
    try:
        with open(STATE) as handle:
            return json.load(handle)
    except (OSError, ValueError):
        return seed()


# A 2 by 2 pixel PNG, so an avatar can be drawn.
AVATAR = ("data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAFElEQVR4nGOw2Pvjv9e9hv8MMAYA"
          "YSsLJ1I7NOIAAAAASUVORK5CYII=")
REPO_ACTIONS = ["git.commit", "git.head", "git.push", "issue.close", "issue.comment", "issue.read"]
AGENT_ACTIONS = ["agent.ask", "agent.handoff", "agent.result", "agent.status", "agent.suggest", "agent.watch",
                 "review.request", "thread.comment", "thread.read"]
REVIEW = {"summary": "The wait fixes the race, but the test can now hang for the full default timeout when the renewal "
                     "never arrives. Bound the wait and assert on the timeout path.",
          "findings": [
              {"file": "Tests/ReconnectTests.swift", "line": 43, "severity": "important",
               "text": "relay.renewed() has no deadline. Pass a 2 second timeout so a lost renewal fails the test instead of hanging CI."},
              {"file": "Sources/Relay/Lease.swift", "line": 118, "severity": "important",
               "text": "renewed() resumes every waiter, including ones for an older lease. Key the continuation by lease ID."},
              {"file": "Tests/ReconnectTests.swift", "line": 12, "severity": "nit",
               "text": "The helper makeRelay() is now unused in this file."}]}
FANOUT_ANSWERS = {
    "dir-sam-agent": "Keep the budget in the client. It already owns the deadline, so one place decides when to stop, "
                     "and the relay stays stateless.",
    "dir-mei-agent": "Put it in the relay. Three clients retry today and each counts differently; a shared budget on the "
                     "lease makes them agree and shows up in one metric.",
}
TRACE = [
    (-190, "status", "Turn started"),
    (-171, "message", "Reading the reconnect test and the relay client before touching anything."),
    (-152, "tool", "rg -n \"renew\" Sources/Relay"),
    (-118, "tool", "swift test --filter ReconnectTests"),
    (-96, "message", "Reproduced: 1 of 5 runs fails. The link drops before the lease renewal lands."),
    (-61, "tool", "apply_patch Tests/ReconnectTests.swift"),
    (-40, "tool", "swift test --filter ReconnectTests  (40 runs)"),
    (-22, "message", "40 of 40 pass with the wait in place. Checking the timeout path next."),
    (-9, "tool", "rg -n \"timeout\" Tests/ReconnectTests.swift"),
    (-2, "message", "The wait has no deadline. Adding one so a lost renewal fails fast."),
    (0, "status", "Waiting for input"),
]
TRACE_START = 6
DIRECTORY = {
    "s-fixture-home": [
        {"id": "dir-sam-agent", "owner": "u-sam", "handle": "fixture-sam", "device": "d-sam", "kind": "agent",
         "name": "sam-agent", "actions": AGENT_ACTIONS, "grantedActions": AGENT_ACTIONS,
         "capabilities": {"harness": "codex", "model": "gpt-5.2-codex", "slots": 3, "tools": ["gh", "docker"],
                          "environments": ["gpu", "linux"]}},
        {"id": "dir-mei-agent", "owner": "u-mei", "handle": "fixture-mei", "device": "d-mei", "kind": "agent",
         "name": "mei-agent", "actions": AGENT_ACTIONS,
         "grantedActions": ["agent.ask", "agent.watch", "thread.comment", "thread.read"],
         "capabilities": {"harness": "claude", "model": "fable", "slots": 2, "tools": ["gh"], "environments": ["linux"]}},
        {"id": "dir-jonas-ios", "owner": "u-jonas", "handle": "fixture-jonas", "device": "d-jonas", "kind": "agent",
         "name": "jonas-ios", "actions": AGENT_ACTIONS, "grantedActions": [],
         "capabilities": {"harness": "claude", "model": "opus", "slots": 1, "tools": ["xcodebuild"],
                          "environments": ["ios-simulator"]}},
        {"id": "dir-mei-docs", "owner": "u-mei", "handle": "fixture-mei", "device": "d-mei", "kind": "repo",
         "name": "mei-docs", "actions": ["issue.comment", "issue.read"], "grantedActions": []},
        {"id": "dir-jonas-mini", "owner": "u-jonas", "handle": "fixture-jonas", "device": "d-jonas", "kind": "host",
         "name": "jonas-mac-mini", "actions": ["host.run"], "grantedActions": ["host.run"], "listed": True,
         "capabilities": {"tools": ["run-ios-ui-tests", "build-release"], "environments": ["ios-simulator", "xcode-16"],
                          "commands": [{"name": "run-ios-ui-tests", "allowArgs": True, "environment": "ios-simulator"},
                                       {"name": "build-release", "allowArgs": False, "environment": "xcode-16"}]}},
        {"id": "dir-mei-gpu", "owner": "u-mei", "handle": "fixture-mei", "device": "d-mei", "kind": "host",
         "name": "mei-gpu-box", "actions": ["host.run"], "grantedActions": [], "listed": True,
         "capabilities": {"tools": ["train-eval", "render-batch", "run-benchmarks"], "environments": ["gpu", "linux", "cuda-12"]}}],
    "s-fixture-studio": [
        {"id": "sh-1", "owner": "u-sam", "handle": "fixture-sam", "device": "d-sam", "kind": "agent",
         "name": "sam-agent", "actions": AGENT_ACTIONS, "grantedActions": ["agent.ask", "thread.read", "thread.comment"]}],
}
REPORT = ("## sam-agent\n\nThe reconnect test raced the lease renewal. It now waits for the renewal event "
          "before it drops the link. 40 runs in a row pass.")
PATCH = ("--- a/Tests/ReconnectTests.swift\n+++ b/Tests/ReconnectTests.swift\n@@ -41,3 +41,4 @@\n"
         "     relay.drop()\n+    try await relay.renewed()\n     #expect(client.isOnline)\n")
CONTACT_SAM = hashlib.sha256(b"sam@example.test").hexdigest()

FRIENDS = {
    "s-fixture-home": [("f-1", "fixture-sam", "busy", "2 agents running"), ("f-2", "fixture-jonas", "online", ""),
                       ("f-3", "fixture-mei", "away", ""), ("f-4", "fixture-noor", "offline", "")],
    "s-fixture-studio": [("g-1", "fixture-sam", "busy", "2 agents running"), ("g-2", "fixture-dev", "dnd", ""),
                         ("g-3", "fixture-priya", "online", "Reviewing")],
}


def events():
    rows = [
        ("s-fixture-home", 7, -3, "approval.pending", "fixture-sam", "res-2", "agent.ask"),
        ("s-fixture-home", 6, -50, "access.requested", "fixture-jonas", "res-1", ""),
        ("s-fixture-home", 5, -1, "friend.request", "fixture-priya", "", ""),
        ("s-fixture-studio", 9, -10, "grant.received", "fixture-sam", "res-9", "Run tests on relay"),
        ("s-fixture-home", 4, -35, "friend.accepted", "fixture-jonas", "", ""),
        ("s-fixture-studio", 8, -160, "member.joined", "fixture-dev", "", ""),
        ("s-fixture-home", 3, -1500, "grant.revoked", "fixture-mei", "res-2", ""),
    ]
    return [{"server": server, "seq": seq, "at": now(minutes), "kind": kind, "actor": actor,
             "resource": resource, "detail": detail} for server, seq, minutes, kind, actor, resource, detail in rows]


def contacts(state):
    online = {s["id"] for s in state["servers"] if s["state"] == "online"}
    linked, single = [], []
    for server, friends in FRIENDS.items():
        if server not in online:
            continue
        for _, handle, presence, message in friends:
            row = {"server": server, "handle": handle, "presence": presence, "online": presence != "offline",
                   "statusMessage": message, "hasAvatar": handle == "fixture-sam"}
            if handle == "fixture-sam":
                linked.append(row)
            else:
                single.append({"contactKey": "", "displayName": "", "rows": [row]})
    head = [{"contactKey": CONTACT_SAM, "displayName": "Sam Rivera", "rows": linked}] if linked else []
    return {"contacts": head + single}


def effective(state):
    return "busy" if state.get("presence", "auto") == "auto" else state["presence"]


def save(state):
    # Concurrent readers must see the old snapshot or the new one in full.
    with tempfile.NamedTemporaryFile(mode="w", dir=os.path.dirname(os.path.abspath(STATE)), delete=False) as handle:
        path = handle.name
        try:
            json.dump(state, handle)
            handle.close()
            os.replace(path, STATE)
        finally:
            if os.path.exists(path):
                os.unlink(path)


def pending(state):
    """The home server's friend request, until it is accepted or declined. The id is the handle, as
    the device agent sends it, and requestedAt is when it came."""
    if "fixture-priya" in state.get("answered", []):
        return []
    return [{"id": "fixture-priya", "handle": "fixture-priya", "requestedAt": now(-12)}]


def hosted(row):
    """A resource as `status` lists it: a host always carries its enrolled commands, even none."""
    if row.get("kind") != "host":
        return row
    capabilities = dict(row.get("capabilities") or {})
    capabilities.setdefault("commands", [])
    return dict(row, capabilities=capabilities)


def status(state, server):
    profile = state.get("profiles", {}).get(server["id"], {})
    home = server["id"] == "s-fixture-home"
    return {
        "online": True, "signedIn": True, "handle": profile.get("handle") or server["handle"],
        "displayName": profile.get("displayName", ""), "statusMessage": profile.get("statusMessage", ""),
        "hasAvatar": bool(profile.get("avatar")),
        "friends": [{"id": ident, "user": "u-" + handle.split("-", 1)[-1], "handle": handle, "online": presence != "offline"}
                    for ident, handle, presence, _ in FRIENDS.get(server["id"], [])],
        "incoming": pending(state) if home else [],
        "outgoing": [], "grants": share(state, "grants").get(server["id"], []),
        "resources": [hosted(row) for row in share(state, "resources").get(server["id"], [])],
        "shared": [{"id": row["id"], "name": row["name"], "kind": row["kind"], "owner": row["handle"],
                    "actions": row["grantedActions"], "capabilities": row.get("capabilities")}
                   for row in DIRECTORY.get(server["id"], []) if row["grantedActions"]],
        "directory": [dict(row, endorsements=share(state, "endorsements").get(row["id"], []))
                      for row in DIRECTORY.get(server["id"], [])],
    }


def share(state, name):
    """One of the increment 3 tables, filled from the seed when an older scratch file lacks it."""
    if name not in state:
        state[name] = seed()[name]
    return state[name]


def answer(request):
    """What a friend's device sends back for one request."""
    action, payload = request.get("capability"), request.get("payload") or {}
    if action == "agent.ask":
        text = payload.get("text", "")
        if "wait" in text:
            return "pending", None
        if "deny" in text:
            return "denied", None
        files = len(payload.get("context") or [])
        return "ok", {"text": "Fixture answer. The worker read your prompt%s and would look at the lease renewal first: "
                              "the test drops the link before the renewal lands." % (" and %d file(s)" % files if files else "")}
    if action == "agent.handoff":
        return "ok", {"run": "run-fixture-%d" % (abs(hash(payload.get("title", ""))) % 900 + 100), "worker": "w-fixture"}
    if action == "agent.suggest":
        if "approve" in payload.get("text", ""):
            return "ok", {"text": "Fixture answer. The owner approved it and the worker took the suggestion."}
        return "pending", None
    if action == "host.run":
        command, args = payload.get("command", ""), payload.get("args") or []
        text = " ".join([command] + args)
        if "wait" in text:
            return "pending", None
        if "fail" in text:
            return "ok", {"command": command, "exitCode": 1, "seconds": 41,
                          "output": "Test Suite 'OnboardingUITests' started.\n"
                                    "OnboardingUITests.swift:88: error: -[OnboardingUITests testSkipFlow] : "
                                    "XCTAssertTrue failed - the Skip button never appeared\n"
                                    "Executed 14 tests, with 1 failure (0 unexpected) in 39.870 seconds\n** TEST FAILED **"}
        return "ok", {"command": command, "exitCode": 0, "seconds": 37,
                      "output": "Test Suite 'OnboardingUITests' started.\n"
                                "Executed 14 tests, with 0 failures (0 unexpected) in 36.412 seconds\n** TEST SUCCEEDED **"}
    if action == "review.request":
        return ("pending", None) if "wait" in payload.get("title", "") else ("ok", REVIEW)
    if action in ("agent.status", "agent.result"):
        done = payload.get("run") == "run-fixture-1"
        value = {"run": payload.get("run"), "state": "completed" if done else "running", "title": "Hand-off",
                 "summary": "40 runs in a row pass." if done else "Reading the test and the relay client.", "updatedAt": now()}
        if action == "agent.result":
            value["artifacts"] = [{"kind": "report", "name": "Result", "content": REPORT},
                                  {"kind": "patch", "name": "reconnect-wait.patch", "content": PATCH},
                                  {"kind": "branch", "name": "handoff/fix-flaky-reconnect"}] if done else []
        return "ok", value
    return "ok", {}


def seconds(delta):
    moment = clock() + timedelta(seconds=delta)
    return moment.strftime("%Y-%m-%dT%H:%M:%SZ")


def live(state, verb, request):
    """Increment 4: watch, control hand-over, fan-out and posting a review."""
    server = find(state, request)["id"]
    if "handovers" not in state:
        # Kept at once, so the countdown runs down instead of starting again on each call.
        state["handovers"] = seed()["handovers"]
        save(state)
    held = state["handovers"].setdefault(server, [])
    held[:] = [row for row in held if row["until"] > now()]
    if verb == "handovers":
        return {"handovers": held}
    if verb in ("handover", "handback"):
        handle, resource = request.get("handle") or "", request.get("resource") or ""
        # The tray may name the holder by handle or, for handback, by the account ID `handovers` lists.
        by_id = verb == "handback" and any(row["user"] == handle and row["resource"] == resource for row in held)
        if not by_id and not any(friend[1] == handle for friend in FRIENDS.get(server, [])):
            raise ValueError("unknown friend")
        user = handle if by_id else "u-" + handle.split("-", 1)[-1]
        held[:] = [row for row in held if not (row["user"] == user and row["resource"] == resource)]
        if verb == "handback":
            save(state)
            return {}
        minutes = request.get("minutes") or 0
        if not resource or not 1 <= minutes <= 240:
            raise ValueError("handover needs a friend, a resource and 1–240 minutes")
        held.append({"user": user, "handle": handle, "server": server, "resource": resource, "until": now(minutes)})
        save(state)
        return {"handle": handle, "resource": resource, "until": now(minutes)}
    if verb == "watch":
        entry = [row for row in DIRECTORY.get(server, []) if row["id"] == request.get("resource")]
        if not entry or "agent.watch" not in entry[0]["grantedActions"]:
            return {"id": "c-watch", "resource": request.get("resource"), "action": "agent.watch", "status": "denied"}
        after = request.get("after") or ""
        start = int(after) if after.isdigit() else 0
        end = TRACE_START if start == 0 else min(start + 1, len(TRACE))
        # A line read live is stamped now; the first page keeps its history.
        rows = [{"at": seconds(delta if start == 0 else 0), "kind": kind, "text": text} for delta, kind, text in TRACE[start:end]]
        return {"id": "c-watch", "resource": request.get("resource"), "action": "agent.watch", "status": "ok",
                "value": {"events": rows, "cursor": str(end), "state": "awaiting_input" if end == len(TRACE) else "running"}}
    if verb == "fanout":
        targets, payload = request.get("targets") or [], request.get("payload")
        if not 2 <= len(targets) <= 32 or not isinstance(payload, dict):
            raise ValueError("fan-out needs 2–32 targets and a JSON payload")
        ident = "rq-%s" % hashlib.sha256(json.dumps(request, sort_keys=True).encode() + now().encode()).hexdigest()[:10]
        children = []
        for index, target in enumerate(targets):
            waits = "wait" in payload.get("text", "") and index == len(targets) - 1
            text = FANOUT_ANSWERS.get(target.get("resource"), "Fixture answer from %s." % target.get("resource"))
            children.append({"id": "c-%s-%d" % (ident[3:], index), "resource": target.get("resource"),
                             "action": target.get("action"), "status": "pending" if waits else "ok",
                             "value": None if waits else {"text": text}})
        share(state, "sent").setdefault(server, []).insert(0, {
            "request": ident, "child": "", "resource": targets[0].get("resource"), "action": "fanout:" + (targets[0].get("action") or ""),
            "title": request.get("name") or "Fan-out", "at": now(), "status": children[0]["status"],
            "value": children[0]["value"], "children": children})
        save(state)
        # The device agent answers with the submission: its children carry `result`, not `value`.
        return {"request": ident, "children": {"id": ident, "children": [
            dict({key: child[key] for key in ("id", "resource", "action", "status")},
                 **({"result": child["value"]} if child["value"] else {})) for child in children]}}
    if verb == "review-post":
        if not (request.get("pr") or "").startswith("https://"):
            raise ValueError("name the pull request URL")
        rows = [row for row in share(state, "sent").get(server, []) if row["request"] == request.get("request")]
        if not rows or not (rows[0].get("value") or {}).get("summary"):
            raise ValueError("that request has no review result yet")
        return {"posted": request["pr"]}
    raise ValueError("unknown tray operation")


REMOTE_URL = "http://100.64.0.7:8780"


def remote(state, verb, request):
    """Increment 6: the web view's switch, pairing code and paired devices. Nothing is served."""
    allowed = {"remote-enable": {"listen"}, "remote-revoke": {"device"},
               "remote-rename": {"device", "name"}}.get(verb, set())
    if set(request) - allowed:
        raise ValueError("invalid request")
    if "remote" not in state:
        state["remote"] = seed()["remote"]
    held = state["remote"]
    if verb == "remote-enable":
        alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
        code = "".join(alphabet[byte % 32] for byte in os.urandom(8))
        held.update(running=True, url=REMOTE_URL, code=code, expiresAt=now(10))
        save(state)
        return {"url": REMOTE_URL, "code": code, "expiresAt": held["expiresAt"],
                "pairURL": "%s/pair?code=%s" % (REMOTE_URL, code)}
    if verb == "remote-disable":
        held.update(running=False, url="", code="", expiresAt="")
        save(state)
        return {}
    if verb == "remote-revoke":
        kept = [row for row in held["devices"] if row["id"] != request.get("device")]
        if len(kept) == len(held["devices"]):
            raise ValueError("unknown device")
        held["devices"] = kept
        save(state)
        return {}
    if verb == "remote-rename":
        name = str(request.get("name", "")).strip()
        if not name or len(name.encode()) > 64:
            raise ValueError("give the device a name of 1–64 characters")
        row = next((row for row in held["devices"] if row["id"] == request.get("device")), None)
        if row is None:
            raise ValueError("unknown device")
        row["name"] = name
        save(state)
        return {}
    listed = {"devices": held["devices"], "url": held["url"], "running": held["running"]}
    # The code on show, so a tray that restarts can draw the same QR code. Timestamps sort as text.
    if held["running"] and held.get("code") and held.get("expiresAt", "") > now():
        listed["pairing"] = {"code": held["code"], "expiresAt": held["expiresAt"],
                             "pairURL": "%s/pair?code=%s" % (held["url"], held["code"])}
    return listed


TAILNET_NAME = "fixture-lab"
TAILNET_SUFFIX = "tail.example"
TAILNET_LOGIN = "https://login.tail.example/a/f1x7ur3c0de"
TAILNET_MODES = ("running", "empty", "missing", "off", "pending", "error")
# (name, online, the saved server this relay is the tailnet name of)
TAILNET_RELAYS = [("studio-relay", True, "s-fixture-studio"), ("build-relay", True, ""), ("attic-relay", False, "")]
TAILNET_PENDING_READS = 3


def tailnet(state, verb, request):
    """The tailnet this Mac is on, a join, and the tagged relays. No CLI runs."""
    allowed = {"tailnet-join": {"loginServer", "authKey", "hostname"}, "tailnet-relays": {"tag"}}.get(verb, set())
    if set(request) - allowed:
        raise ValueError("invalid request")
    start = os.environ.get("COMMANDER_NETWORK_FIXTURE_TAILNET", "running")
    if start not in TAILNET_MODES:
        start = "running"
    held = state.get("tailnet")
    if not held or held.get("start") != start:
        held = state["tailnet"] = {"start": start, "mode": start, "reads": 0, "relays": start != "empty"}
        save(state)
    mode = held["mode"]
    if mode == "error":
        raise ValueError("tailscale status: unreadable output: unexpected end of JSON input")

    def answer():
        if held["mode"] == "missing":
            return {"installed": False, "backendState": "", "running": False, "tailnet": "", "magicDNSSuffix": "",
                    "self": None, "authURL": "", "loginPending": False}
        on = held["mode"] in ("running", "empty")
        waiting = held["mode"] == "pending"
        return {"installed": True, "backendState": "Running" if on else "NeedsLogin", "running": on,
                "tailnet": TAILNET_NAME if on else "", "magicDNSSuffix": TAILNET_SUFFIX if on else "",
                "self": {"hostName": "fixture-mac", "dnsName": "fixture-mac." + TAILNET_SUFFIX,
                         "addresses": ["100.64.0.7"], "online": True, "tags": []} if on else None,
                "authURL": TAILNET_LOGIN if waiting else "", "loginPending": waiting}

    if verb == "tailnet-status":
        if mode == "pending":
            held["reads"] += 1
            if held["reads"] >= TAILNET_PENDING_READS:
                held.update(mode="running", reads=0)
            save(state)
        return answer()
    if verb == "tailnet-join":
        server = str(request.get("loginServer", "")).strip()
        if not server.startswith("https://") or len(server) <= len("https://"):
            raise ValueError("the login server must be an https:// URL")
        if mode == "missing":
            raise ValueError("the Tailscale CLI is not installed")
        if mode == "pending":
            raise ValueError("a tailnet login is already in progress")
        if mode in ("running", "empty"):
            raise ValueError("this Mac is already on tailnet %s; leave it in Tailscale first" % TAILNET_NAME)
        secret = str(request.get("authKey", "")).strip()
        if secret:
            if "bad" in secret:
                raise ValueError("tailscale login: invalid key: API key does not exist")
            held.update(mode="running", reads=0)
            save(state)
            return answer()
        held.update(mode="pending", reads=0)
        save(state)
        return {"state": "needsLogin", "authURL": TAILNET_LOGIN}
    tag = str(request.get("tag", "") or "tag:relay").strip()
    if not tag.startswith("tag:") or len(tag) == len("tag:"):
        raise ValueError('a relay tag starts with "tag:"')
    if mode not in ("running", "empty"):
        raise ValueError("this Mac is not on a tailnet")
    saved = {server["id"] for server in state["servers"]} | {server["url"] for server in state["servers"]}
    relays = []
    for index, (name, online, known) in enumerate(TAILNET_RELAYS if held.get("relays") and tag == "tag:relay" else []):
        dns = "%s.%s" % (name, TAILNET_SUFFIX)
        relays.append({"name": name, "dnsName": dns, "url": "https://" + dns, "addresses": ["100.64.0.%d" % (21 + index)],
                       "online": online, "os": "linux", "added": known in saved or "https://" + dns in saved})
    return {"relays": relays}


# Comments on a request a friend sent you. An older scratch file gains them on first read.
RECEIVED_COMMENTS = {"rq-in-9": [
    {"id": "cm-in-1", "author": "fixture-sam", "authorKind": "person", "minutes": -198,
     "text": "Thanks. Does the backoff reset after a clean renewal?"},
    {"id": "cm-in-2", "author": "relay-worker", "authorKind": "agent", "minutes": -197,
     "text": "Yes. One clean renewal sets it back to the base interval."}]}
SENT_ACTIONS = {"review.request": "agent.review"}


def thread_rows(state, request):
    table = share(state, "threads")
    if request not in table:
        table[request] = [{"id": row["id"], "author": row["author"], "authorKind": row["authorKind"],
                           "at": now(row["minutes"]), "text": row["text"]} for row in RECEIVED_COMMENTS.get(request, [])]
    return table[request]


def thread_list(state, server):
    """What the device's `threads` verb answers: sent rows, then received ones, newest first."""
    rows = []
    for row in share(state, "sent").get(server, []) + share(state, "consults").get(server, []):
        action = row["action"]
        entry = {"request": row["request"], "resource": row["resource"], "title": row.get("title") or action,
                 "at": row["at"], "direction": "sent", "peer": "", "handle": "",
                 "action": "agent.fanout" if action.startswith("fanout:") else SENT_ACTIONS.get(action, action)}
        if row.get("children"):
            entry["children"] = [{"request": child["id"], "resource": child["resource"]} for child in row["children"]]
        rows.append(entry)
    waiting = [{"request": row["id"], "resource": row["resource"], "action": row["action"],
                "title": (json.loads(row.get("summary") or "{}").get("title")
                          or json.loads(row.get("summary") or "{}").get("text") or row["action"]),
                "at": row["arrived"], "peer": "u-" + row["peer"].replace("fixture-", ""), "handle": row["peer"]}
               for row in share(state, "approvals").get(server, [])]
    for row in waiting + share(state, "received").get(server, []):
        comments = thread_rows(state, row["request"])
        entry = dict(row, direction="received", comments=len(comments))
        if comments:
            entry["lastCommentAt"] = max(comment["at"] for comment in comments)
        rows.append(entry)
    rows.sort(key=lambda row: row["at"], reverse=True)
    return rows[:50]


def sharing(state, verb, request):
    server = find(state, request)["id"]
    if verb == "threads":
        return {"threads": thread_list(state, server)}
    if verb == "approvals":
        rows = share(state, "approvals").get(server, [])
        if server == "s-fixture-home" and os.environ.get("COMMANDER_NETWORK_FIXTURE_APPROVALS") == "expired":
            rows = [dict(row, expires=now(-1)) if row["id"] == "ap-3" else row for row in rows]
        return {"approvals": rows}
    if verb in ("approve", "deny"):
        rows = share(state, "approvals").setdefault(server, [])
        hit = [row for row in rows if row["id"] == request.get("id")]
        if not hit:
            raise ValueError("That request is no longer waiting.")
        if server == "s-fixture-home" and hit[0]["id"] == "ap-3":
            scenario = os.environ.get("COMMANDER_NETWORK_FIXTURE_APPROVALS")
            if scenario == "answered-elsewhere":
                rows.remove(hit[0])
                save(state)
                raise ValueError("That request was already answered.")
            error = {
                "expired": "That request has expired.",
                "relay-error": "The relay could not record this decision. Try again.",
                "unauthorized": "This account can no longer answer the request.",
            }.get(scenario)
            if error:
                raise ValueError(error)
        rows.remove(hit[0])
        share(state, "audit").insert(0, {"request": hit[0]["id"], "peer": hit[0]["peer"], "resource": hit[0]["resource"],
                                         "action": hit[0]["action"], "started": now(), "ended": now(),
                                         "outcome": "ok" if verb == "approve" else "denied",
                                         "tokens": 12300 if verb == "approve" else 0,
                                         "summary": "Approved by you." if verb == "approve" else "Denied by you."})
        save(state)
        return {}
    if verb == "audit":
        rows = [row for row in share(state, "audit")
                if (not request.get("resource") or row["resource"] == request["resource"])
                and (not request.get("handle") or row["peer"] == request["handle"])]
        return {"entries": rows[:200]}
    if verb == "resource-add":
        rows = share(state, "resources").setdefault(server, [])
        if not any(row["id"] == request.get("id") for row in rows):
            kind = request.get("kind")
            rows.append({"id": request.get("id"), "name": request.get("name"), "kind": kind,
                         "actions": AGENT_ACTIONS if kind == "agent" else ["host.run"] if kind == "host" else REPO_ACTIONS})
        save(state)
        return {"id": request.get("id")}
    if verb == "grant":
        if request.get("approval") not in ("", None, "ask", "auto"):
            raise ValueError("approval must be ask or auto")
        own = [row for row in share(state, "resources").get(server, []) if row["id"] == request.get("resource")]
        if not own or request.get("capability") not in own[0]["actions"]:
            raise ValueError("unsupported local resource or capability")
        rows = share(state, "grants").setdefault(server, [])
        handles = [request.get("handle")]
        if request.get("group"):
            # A grant to a group is expanded to one grant per member, the owner aside.
            group = [g for g in share(state, "groups").get(server, []) if g["id"] == request["group"]]
            if not group or group[0]["ownerHandle"] != "fixture-ryan":
                raise ValueError("only the group's owner can share with it")
            handles = [member for member in group[0]["members"] if member != "fixture-ryan"]
        elif not request.get("handle"):
            raise ValueError("name a friend or a group")
        for handle in handles:
            ident = "g-%s-%s-%s" % (request["resource"], handle, request["capability"])
            rows[:] = [row for row in rows if row["id"] != ident]
            rows.append({"id": ident, "handle": handle, "kind": own[0]["kind"], "resource": request["resource"],
                         "capability": request["capability"], "maxUses": request.get("maxUses", 100),
                         "expiresAt": request.get("expiresAt") or now(60 * 24), "approval": request.get("approval", "ask"),
                         "budgetTokens": request.get("budgetTokens", 0), "attribution": request.get("attribution", "owner")})
        for row in share(state, "access").get(server, []):
            if row["resource"] == request["resource"] and row["requesterHandle"] == request.get("handle"):
                row["status"] = "granted"
        save(state)
        return {}
    if verb == "revoke":
        rows = share(state, "grants").setdefault(server, [])
        rows[:] = [row for row in rows if row["id"] != request.get("id")]
        save(state)
        return {}
    if verb == "send":
        if not request.get("resource") or not request.get("capability") or not isinstance(request.get("payload"), dict):
            raise ValueError("send needs a resource, capability and JSON payload")
        status, value = answer(request)
        ident = "rq-%s" % hashlib.sha256(json.dumps(request, sort_keys=True).encode() + now().encode()).hexdigest()[:10]
        row = {"request": ident, "child": "c-" + ident[3:], "resource": request["resource"], "action": request["capability"],
               "title": request.get("name") or request["capability"], "at": now(), "status": status, "value": value}
        share(state, "sent").setdefault(server, []).insert(0, row)
        save(state)
        return {"request": ident, "id": row["child"], "status": status, "value": value}
    if verb in ("sent", "handoffs"):
        rows = [row for row in share(state, "sent").get(server, []) if verb == "sent" or row["action"] == "agent.handoff"]
        return {verb: rows[:50]}
    if verb in ("thread", "comment"):
        rows = thread_rows(state, request.get("request") or "")
        if verb == "comment":
            if not (request.get("text") or "").strip():
                raise ValueError("Write a comment first.")
            rows.append({"id": "cm-%d" % (len(rows) + 10), "author": "fixture-ryan", "authorKind": "person", "at": now(),
                         "text": request["text"]})
            save(state)
        return {"request": request.get("request"), "comments": rows}
    if verb == "apply-artifact":
        if not os.path.isdir(request.get("checkout") or ""):
            raise ValueError("name the absolute path of a local checkout")
        if request.get("artifact") not in (0, 1):
            raise ValueError("this artifact kind is not applied automatically; fetch the branch from the owner's repository")
        if request.get("artifact") == 1:
            return {"applied": "reconnect-wait.patch"}
        taken = os.path.exists(os.path.join(request["checkout"], "Result.md"))
        return {"saved": os.path.join(request["checkout"], "Result.md.1a2b3c4d" if taken else "Result.md")}
    if verb == "relay":
        path, method = request.get("path") or "", (request.get("method") or "").upper()
        if not path.startswith("/v1/access-requests"):
            return teams_relay(state, server, method, path, request.get("body") or {})
        rows = share(state, "access").setdefault(server, [])
        if method == "GET":
            return {"requests": rows}
        if method == "POST":
            body = request.get("body") or {}
            entry = [row for row in DIRECTORY.get(server, []) if row["id"] == body.get("resource")]
            if not entry or not body.get("actions"):
                raise ValueError("provide a resource and 1-32 distinct actions")
            ident = "ar-%d" % (len(rows) + 10)
            rows.insert(0, {"id": ident, "resource": entry[0]["id"], "owner": entry[0]["owner"],
                            "ownerHandle": entry[0]["handle"], "requester": "u-ryan", "requesterHandle": "fixture-ryan",
                            "actions": sorted(body["actions"]), "note": body.get("note", ""), "status": "pending",
                            "createdAt": now()})
            save(state)
            return {"id": ident}
        if method == "DELETE":
            ident = path.rsplit("/", 1)[-1]
            if not any(row["id"] == ident and row["status"] == "pending" for row in rows):
                raise ValueError("not found")
            rows[:] = [row for row in rows if row["id"] != ident]
            save(state)
            return {}
    raise ValueError("unknown tray operation")



SECRET = __import__("re").compile(
    r"(?i)(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9-]{20,}|xox[abpr]-[A-Za-z0-9-]{10,}|"
    r"AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|(password|passwd|secret|token|api[_-]?key)\s*[=:]\s*[\"']?[^\s\"'${}]{6,})")
SECRET_REFUSAL = "this item seems to contain a secret; replace it with a ${NAME} placeholder before sharing"


class Refusal(ValueError):
    """A refusal that carries fields beside its sentence, as a refused claim does."""

    def __init__(self, message, **fields):
        super().__init__(message)
        self.fields = fields


def owned(row):
    """A workspace or knowledge row with its owner's handle, as the relay sends it."""
    return dict(row, ownerHandle="fixture-" + row.get("owner", "")[2:] if row.get("owner", "").startswith("u-") else "")


def joined(state, server):
    """The server's workspaces the person hasn't left."""
    left = state.get("leftWorkspaces", [])
    return [row for row in share(state, "workspaces").setdefault(server, []) if row["id"] not in left]


DEVICES = [("d-ryan-mac", "fixture-ryan", None), ("d-ryan-studio", "fixture-ryan", -190), ("d-sam", "fixture-sam", None),
           ("d-jonas", "fixture-jonas", None), ("d-mei", "fixture-mei", -45), ("d-noor", "fixture-noor", None)]


def admin_members(state, server):
    """`admin-members`: every member and every device that isn't revoked. Only ryan-mac's admin."""
    if server != "s-fixture-home":
        raise ValueError("only a relay admin can list members and devices")
    friends = FRIENDS.get(server, [])
    suspended = share(state, "suspended")
    members = [{"handle": "fixture-ryan", "suspended": False, "admin": True}] + [
        {"handle": handle, "suspended": handle in suspended, "admin": False} for _, handle, _, _ in friends]
    offline = {handle for _, handle, presence, _ in friends if presence == "offline"}
    revoked = share(state, "revokedDevices")
    devices = []
    for ident, owner, seen in DEVICES:
        if ident in revoked:
            continue
        # noor's device never opened a session: offline with no last seen.
        online = seen is None and owner not in offline
        devices.append({"id": ident, "name": "", "owner": owner, "online": online,
                        "lastSeen": None if seen is None else now(seen)})
    return {"members": sorted(members, key=lambda row: row["handle"]),
            "devices": sorted(devices, key=lambda row: (row["owner"], row["id"]))}


def combined(state, server, ident):
    """`workspace-combined`: each member of the workspace's group with their workers."""
    found = [row for row in joined(state, server) if row["id"] == ident]
    if not found:
        raise ValueError("no workspace %s in your groups" % ident)
    workspace = found[0]
    group = [row for row in share(state, "groups").get(server, []) if row["id"] == workspace["group"]]
    presence = dict({handle: mood != "offline" for _, handle, mood, _ in FRIENDS.get(server, [])}, **{"fixture-ryan": True})
    published = {"fixture-ryan": [(row["id"], row["name"], row.get("capabilities") or {}, True)
                                  for row in share(state, "resources").get(server, []) if row["kind"] == "agent"]}
    for row in DIRECTORY.get(server, []):
        if row["kind"] == "agent":
            published.setdefault(row["handle"], []).append((row["id"], row["name"], row.get("capabilities") or {}, False))
    members = []
    for handle in sorted(group[0]["members"] if group else []):
        claims = [claim for claim in workspace["claims"] if claim["holder"].split("/")[0] == handle]
        workers = []
        for resource, name, capabilities, own in published.get(handle, []):
            # The device links only the caller's own claims to a published agent.
            mine = [claim for claim in claims if own and claim["holder"].split("/", 1)[-1] == name]
            claims = [claim for claim in claims if claim not in mine]
            workers.append({"id": resource, "name": name, "resource": resource, "agent": name if mine else "",
                            "harness": capabilities.get("harness", ""), "model": capabilities.get("model", ""),
                            "state": "working" if mine else "online" if presence.get(handle) else "offline",
                            "branch": "", "checks": None, "claims": mine})
        for holder in sorted({claim["holder"] for claim in claims}):
            agent = holder.split("/", 1)[-1]
            workers.append({"id": holder, "name": agent, "resource": "", "agent": agent, "harness": "", "model": "",
                            "state": "working", "branch": "", "checks": None,
                            "claims": [claim for claim in claims if claim["holder"] == holder]})
        for worker in workers:
            worker["claims"] = [{"id": claim["id"], "kind": claim["kind"], "key": claim["key"],
                                 "expiresAt": claim["expiresAt"]} for claim in worker["claims"]]
        members.append({"handle": handle, "online": presence.get(handle, False), "workers": workers})
    return {"workspace": ident, "members": members}


def workspace_change(state, server, verb, request):
    """`workspace-edit` for the owner and `workspace-leave` for a member."""
    ident = request.get("workspace") or request.get("id") or ""
    found = [row for row in joined(state, server) if row["id"] == ident]
    if not found:
        raise ValueError("no workspace %s in your groups" % ident)
    workspace = found[0]
    owner = workspace["owner"] == "u-ryan"
    if verb == "workspace-leave":
        if owner:
            raise ValueError("the owner cannot leave workspace %s" % ident)
        workspace["claims"] = [claim for claim in workspace["claims"] if not claim["holder"].startswith("fixture-ryan/")]
        state.setdefault("leftWorkspaces", []).append(ident)
        save(state)
        return {}
    if not owner:
        raise ValueError("only the owner can edit workspace %s" % ident)
    fields = {field: request[field].strip() for field in ("name", "goal", "repository", "base", "integration")
              if isinstance(request.get(field), str) and request[field].strip()}
    if "integration" in fields and fields["integration"] not in ("queue", "pull_request"):
        raise ValueError("integration must be queue or pull_request")
    if not any(workspace[field] != value for field, value in fields.items()):
        raise ValueError("nothing to change")
    workspace.update(fields)
    save(state)
    return owned(workspace)


def overlaps(kind, a, b):
    if kind != "paths":
        return a == b
    left, right = [p.strip().rstrip("/") + "/" for p in a.split(",")], [p.strip().rstrip("/") + "/" for p in b.split(",")]
    return any(x.startswith(y) or y.startswith(x) for x in left for y in right)


def teams_relay(state, server, method, path, body):
    """Increment 5: the relay's team routes, as the device's `relay` verb reaches them."""
    from urllib.parse import unquote, urlsplit
    split = urlsplit(path)
    parts = [unquote(part) for part in split.path.strip("/").split("/")][1:]
    head = parts[0] if parts else ""
    friends = [handle for _, handle, _, _ in FRIENDS.get(server, [])]
    if head == "groups":
        rows = share(state, "groups").setdefault(server, [])
        if method == "GET":
            return {"groups": rows}
        if method == "POST":
            name = (body.get("name") or "").strip()
            if not name or len(name.encode()) > 128:
                raise ValueError("provide a group name of 1–128 bytes")
            ident = "grp-%s" % hashlib.sha256((name + now()).encode()).hexdigest()[:8]
            rows.append({"id": ident, "name": name, "owner": "u-ryan", "ownerHandle": "fixture-ryan", "members": ["fixture-ryan"]})
            save(state)
            return {"id": ident}
        group = [row for row in rows if row["id"] == (parts[1] if len(parts) > 1 else "")]
        if not group:
            raise ValueError("not found")
        if group[0]["ownerHandle"] != "fixture-ryan":
            raise ValueError("forbidden")
        if len(parts) == 2 and method == "DELETE":
            rows.remove(group[0])
        elif len(parts) == 4 and parts[2] == "members":
            handle = parts[3]
            if handle == "fixture-ryan":
                raise ValueError("the group owner is a permanent member")
            if method == "PUT":
                if handle not in friends:
                    raise ValueError("only friends can be added to a group")
                if handle not in group[0]["members"]:
                    group[0]["members"].append(handle)
            else:
                group[0]["members"] = [member for member in group[0]["members"] if member != handle]
        save(state)
        return {}
    if head == "workspaces":
        rows = share(state, "workspaces").setdefault(server, [])
        if len(parts) == 1 and method == "GET":
            return {"workspaces": [owned(row) for row in joined(state, server)]}
        if len(parts) == 1 and method == "POST":
            if not all((body.get(field) or "").strip() for field in ("name", "goal", "repository", "base", "group")):
                raise ValueError("provide a name, goal, repository, base and group")
            if body.get("integration") not in ("queue", "pull_request"):
                raise ValueError("integration must be queue or pull_request")
            ident = "ws-%s" % hashlib.sha256((body["name"] + now()).encode()).hexdigest()[:8]
            rows.append({"id": ident, "owner": "u-ryan", "group": body["group"], "name": body["name"], "goal": body["goal"],
                         "repository": body["repository"], "base": body["base"], "integration": body["integration"],
                         "claims": []})
            save(state)
            return {"id": ident}
        workspace = [row for row in joined(state, server) if row["id"] == (parts[1] if len(parts) > 1 else "")]
        if not workspace:
            raise ValueError("not found")
        workspace = workspace[0]
        cards = share(state, "cards").setdefault(workspace["id"], [])
        if parts[2:3] == ["claims"]:
            if method == "POST":
                kind, key, holder = body.get("kind"), (body.get("key") or "").strip(), body.get("holder") or ""
                if kind not in ("issue", "paths", "card") or not key:
                    raise ValueError("claim kind must be issue, paths or card")
                if not holder.startswith("fixture-ryan/"):
                    raise ValueError("holder must be handle/agent")
                for claim in workspace["claims"]:
                    if claim["kind"] == kind and overlaps(kind, key, claim["key"]):
                        handle, _, agent = claim["holder"].partition("/")
                        raise Refusal("relay HTTP 409: overlapping claim held by %s" % claim["holder"],
                                      holder=handle, agent=agent, claim=claim["id"])
                claim = {"id": "cl-%s" % hashlib.sha256((key + now()).encode()).hexdigest()[:8], "kind": kind, "key": key,
                         "holder": holder, "expiresAt": now(60)}
                workspace["claims"].append(claim)
                save(state)
                return claim
            hit = [claim for claim in workspace["claims"] if claim["id"] == parts[3] and claim["holder"].startswith("fixture-ryan/")]
            if not hit:
                raise ValueError("not found")
            workspace["claims"].remove(hit[0])
            for card in cards:
                if hit[0]["kind"] == "card" and card["id"] == hit[0]["key"]:
                    card.update(state="open", assignee="")
            save(state)
            return {}
        if parts[2:3] == ["cards"]:
            if len(parts) == 3 and method == "GET":
                return {"cards": cards}
            if len(parts) == 3 and method == "POST":
                if not (body.get("title") or "").strip():
                    raise ValueError("provide a card title")
                card = {"id": "card-%s" % hashlib.sha256((body["title"] + now()).encode()).hexdigest()[:8],
                        "title": body["title"].strip(), "body": body.get("body", ""), "state": "open", "assignee": "", "result": ""}
                cards.append(card)
                save(state)
                return card
            card = [row for row in cards if row["id"] == parts[3]]
            if not card:
                raise ValueError("not found")
            card = card[0]
            if method == "GET":
                return card
            if body.get("state") not in (None, "open", "claimed", "done"):
                raise ValueError("state must be open, claimed or done")
            if card["state"] == "claimed" and not card["assignee"].startswith("fixture-ryan/"):
                handle, _, agent = card["assignee"].partition("/")
                held = [claim["id"] for claim in workspace["claims"] if claim["kind"] == "card" and claim["key"] == card["id"]]
                raise Refusal("relay HTTP 409: overlapping claim held by %s" % card["assignee"],
                              holder=handle, agent=agent, claim=held[0] if held else "")
            was = card["state"]
            card["state"] = body.get("state", was)
            if "result" in body:
                card["result"] = body["result"]
            if "assignee" in body:
                card["assignee"] = body["assignee"]
            elif was == "claimed" and card["state"] == "open":
                card["assignee"] = ""
            claims = workspace["claims"]
            claims[:] = [claim for claim in claims if not (claim["kind"] == "card" and claim["key"] == card["id"])]
            if card["state"] == "claimed":
                claims.append({"id": "cl-%s" % card["id"], "kind": "card", "key": card["id"], "holder": card["assignee"],
                               "expiresAt": now(60)})
            save(state)
            return card
    if head == "knowledge":
        rows = share(state, "knowledge").setdefault(server, [])
        versions = share(state, "knowledgeVersions")
        if len(parts) == 1 and method == "GET":
            return {"items": [owned(row) for row in rows]}
        if len(parts) == 3 and parts[2] == "versions":
            item = [row for row in rows if row["id"] == parts[1]]
            if not item:
                raise ValueError("not found")
            older = [dict(item[0], **version) for version in versions.get(parts[1], [])]
            return {"versions": [owned(row) for row in older + [item[0]]]}
        if SECRET.search(body.get("content") or ""):
            raise ValueError(SECRET_REFUSAL)
        widest = ["private", "friend", "group", "server"]
        scope = (body.get("visibility") or "private").split(":")[0]
        if scope not in widest:
            raise ValueError("use private, friend:<handle>, group:<id> or server")
        if widest.index(scope) > widest.index(share(state, "policy")["knowledgeWidest"]):
            raise ValueError("forbidden")
        if method == "POST":
            if body.get("kind") not in ("prompt", "skill", "instructions", "mcp", "summary") or not (body.get("name") or "").strip() \
                    or not (body.get("content") or "").strip():
                raise ValueError("provide a knowledge kind, name and content")
            item = {"id": "kn-%s" % hashlib.sha256((body["name"] + now()).encode()).hexdigest()[:8], "owner": "u-ryan",
                    "kind": body["kind"], "name": body["name"].strip(), "content": body["content"],
                    "visibility": body.get("visibility") or "private", "version": 1, "createdAt": now()}
            rows.insert(0, item)
            save(state)
            return owned(item)
        item = [row for row in rows if row["id"] == (parts[1] if len(parts) > 1 else "")]
        if not item or item[0]["owner"] != "u-ryan":
            raise ValueError("not found")
        item = item[0]
        versions.setdefault(item["id"], []).append({key: item[key] for key in ("version", "visibility", "createdAt", "content")})
        item.update({key: body[key] for key in ("name", "content", "visibility") if body.get(key)})
        item.update(version=item["version"] + 1, createdAt=now())
        save(state)
        return owned(item)
    if head == "reputation" and method == "GET":
        figures = share(state, "reputation").get(parts[1] if len(parts) > 1 else "")
        if parts[1:2] == ["dir-mei-gpu"]:
            raise ValueError("forbidden")
        figures = figures or {"completed": 0, "accepted": 0, "rejected": 0, "medianSeconds": None}
        return dict(figures, resource=parts[1])
    if head == "outcomes" and method == "POST":
        if not body.get("resource") or not body.get("request") or not isinstance(body.get("accepted"), bool):
            raise ValueError("provide a resource, request and accepted flag")
        figures = share(state, "reputation").setdefault(body["resource"], {"completed": 1, "accepted": 0, "rejected": 0,
                                                                              "medianSeconds": None})
        figures["accepted" if body["accepted"] else "rejected"] += 1
        save(state)
        return {}
    if head == "endorsements" and method == "POST":
        if not body.get("resource") or not (body.get("skill") or "").strip():
            raise ValueError("provide a resource and skill")
        if not any(row["id"] == body["resource"] and row["grantedActions"] for row in DIRECTORY.get(server, [])):
            raise ValueError("forbidden")
        rows = share(state, "endorsements").setdefault(body["resource"], [])
        entry = {"handle": "fixture-ryan", "skill": body["skill"].strip()}
        if entry not in rows:
            rows.append(entry)
        save(state)
        return {}
    if head == "directory" and method == "GET":
        if not share(state, "policy")["directory"]:
            raise ValueError("forbidden")
        from urllib.parse import parse_qs
        query = (parse_qs(split.query).get("q") or [""])[0].lower()
        listed = [row for row in DIRECTORY.get(server, []) if row.get("listed")]
        hits = [row for row in listed if query in json.dumps([row["name"], row["handle"], row["actions"],
                                                                row.get("capabilities")]).lower()]
        handles = sorted({handle for handle in friends + ["fixture-ryan"]
                          if query in handle and (query or any(row["handle"] == handle for row in listed))})
        return {"handles": handles, "resources": [
            {"id": row["id"], "handle": row["handle"], "name": row["name"], "kind": row["kind"], "actions": row["actions"],
             "capabilities": row.get("capabilities"), "endorsements": share(state, "endorsements").get(row["id"], [])}
            for row in hits]}
    if head == "admin":
        if server != "s-fixture-home":
            raise ValueError("forbidden")
        if parts[1:] == ["policy"] and method == "PUT":
            policy = share(state, "policy")
            unknown = set(body) - set(policy)
            if unknown:
                raise ValueError("invalid policy setting")
            merged = dict(policy, **body)
            widest = ["private", "friend", "group", "server"]
            if merged["knowledgeDefault"] not in widest or merged["knowledgeWidest"] not in widest \
                    or widest.index(merged["knowledgeDefault"]) > widest.index(merged["knowledgeWidest"]):
                raise ValueError("knowledgeDefault must be an allowed scope within knowledgeWidest")
            if merged["retentionDays"] < 1 or merged["maxGrantDays"] < 0 or merged["maxBudgetTokens"] < 0:
                raise ValueError("grant limits must be nonnegative and retentionDays must be positive")
            policy.update(merged)
            save(state)
            return policy
        if len(parts) == 4 and parts[1] == "members" and parts[3] in ("suspend", "unsuspend") and method == "POST":
            if parts[2] not in friends:
                raise ValueError("not found")
            rows = share(state, "suspended")
            rows[:] = [handle for handle in rows if handle != parts[2]] + ([parts[2]] if parts[3] == "suspend" else [])
            save(state)
            return {}
        if len(parts) == 3 and parts[1] == "devices" and method == "DELETE":
            if parts[2] == "d-unknown":
                raise ValueError("not found")
            share(state, "revokedDevices").append(parts[2])
            save(state)
            return {}
    raise ValueError("that relay route is not available to the tray")


def teams(state, verb, request):
    """Increment 5: the device's own team verbs."""
    server = find(state, request)["id"]
    if verb == "admin-members":
        return admin_members(state, server)
    if verb == "workspace-combined":
        return combined(state, server, request.get("workspace") or request.get("id") or "")
    if verb in ("workspace-edit", "workspace-leave"):
        return workspace_change(state, server, verb, request)
    if verb == "knowledge-share":
        return teams_relay(state, server, "POST", "/v1/knowledge", request.get("item") or {})
    if verb == "knowledge-install":
        item = request.get("item") or {}
        if not item.get("name"):
            raise ValueError("invalid knowledge item")
        name = item["name"].replace(" ", "-")
        if item.get("kind") == "skill":
            return {"installed": "~/.claude/skills/%s/SKILL.md" % name}
        if not (request.get("destination") or "").startswith("/"):
            raise ValueError("choose where to save this item")
        return {"installed": request["destination"]}
    if verb == "workspace-prs":
        found = [row for row in joined(state, server) if row["id"] == request.get("workspace")]
        if not request.get("workspace"):
            raise ValueError("name a workspace")
        if not found:
            raise ValueError("unknown workspace %s" % request["workspace"])
        repository = found[0]["repository"]
        if not repository.startswith("github.com/"):
            raise ValueError("pull requests can only be listed for GitHub repositories, not %s" % repository)
        slug = repository[len("github.com/"):]
        mode = os.environ.get("COMMANDER_NETWORK_FIXTURE_PRS", "")
        if mode == "fail":
            raise ValueError("gh could not list pull requests for %s; check that gh is installed and signed in" % slug)
        rows = [] if mode == "empty" or found[0]["integration"] != "pull_request" else [
            {"number": 212, "title": "Add the three-screen first-run flow behind a flag", "author": "fixture-jonas",
             "state": "open", "branch": "onboarding/first-run-flow"},
            {"number": 209, "title": "Remember which onboarding screen the person left on", "author": "fixture-ryan",
             "state": "open", "branch": "collab/onboarding-resume"},
            {"number": 207, "title": "Document the lease states", "author": "fixture-sam", "state": "open",
             "branch": "docs/lease-states"}]
        for row in rows:
            row["url"] = "https://github.com/%s/pull/%d" % (slug, row["number"])
        return {"workspace": found[0]["id"], "repository": slug, "pullRequests": rows}
    rows = share(state, "queue")
    if verb == "queue-add":
        if not (request.get("checkout") or "").startswith("/") or not request.get("branch") or not request.get("workspace"):
            raise ValueError("queue-add needs a workspace, a branch and the absolute checkout path")
        rows.append({"workspace": request["workspace"], "branch": request["branch"], "checkout": request["checkout"],
                     "test": request.get("testCommand") or [], "added": now(), "state": "queued", "output": ""})
    if verb == "queue-remove":
        found = [row for row in rows if row["workspace"] == request.get("workspace") and row["branch"] == request.get("branch")]
        if not found:
            raise ValueError("no queued branch %s in that workspace" % (request.get("branch") or ""))
        rows.remove(found[0])
    if verb == "queue-merge":
        for row in rows:
            if row["state"] != "queued" or (request.get("workspace") and row["workspace"] != request["workspace"]):
                continue
            if "conflict" in row["branch"]:
                row.update(state="conflict", output="CONFLICT (content): Merge conflict in Sources/Relay/Lease.swift")
            elif "fail" in row["branch"]:
                row.update(state="failed", output="Executed 212 tests, with 2 failures (0 unexpected) in 47.9 seconds")
            else:
                row.update(state="merged", output="")
    save(state)
    return {"queue": rows}


ACCESS_MODES = ("requestable", "pending", "approved", "denied", "full")
REFUSED = "this relay did not admit your account."
ASKABLE = " You can ask the relay's admins to let you in."
MEMBERSHIP_REQUESTS = [
    ("mr-noor", "noor@lab.example", "I'm on the relay team from next sprint. Sam said to ask here.", -25),
    ("mr-jules", "jules@example.org", "", -300),
]


def refuse_login(state, server):
    """A sign-in the relay turns away, as COMMANDER_NETWORK_FIXTURE_ACCESS says. True when refused."""
    mode = os.environ.get("COMMANDER_NETWORK_FIXTURE_ACCESS", "")
    if mode not in ACCESS_MODES or server["signedIn"]:
        return False
    asked = state.setdefault("access", {})
    row = asked.get(server["id"])
    if row and row["state"] == "approved":
        # Approval admits the person once, on their next sign-in.
        row["state"] = "admitted"
        return False
    if row and row["state"] in ("pending", "denied"):
        return True
    row = {"mode": mode, "state": "requestable", "note": "", "reads": 0}
    if mode == "pending":
        row.update(state="pending", id="mr-you", note="I work with Sam on the relay.", createdAt=now(-125))
    elif mode == "approved":
        row.update(state="approved", id="mr-you", createdAt=now(-125), decidedAt=now(-5))
    elif mode == "denied":
        row.update(state="denied", id="mr-you", createdAt=now(-300), decidedAt=now(-180))
    asked[server["id"]] = row
    return True


def access_status(state, server):
    """What `status` adds for a server whose sign-in was refused."""
    row = state.get("access", {}).get(server["id"])
    if not row or row["state"] == "admitted" or server["signedIn"]:
        return {}
    word = row["state"]
    return {"accessRequest": word, "error": REFUSED + (ASKABLE if word == "requestable" else "")}


def membership(state, verb, request):
    """A person's request to join after a refused sign-in, and an admin's list and answer."""
    allowed = {"membership-request": {"server", "note"}, "membership-request-status": {"server"},
               "admin-requests": {"server"}, "admin-request-decide": {"server", "id", "decision"}}[verb]
    if set(request) - allowed:
        raise ValueError("invalid request")
    server = find(state, request)
    if verb in ("admin-requests", "admin-request-decide"):
        if server["id"] != "s-fixture-home" or not server["signedIn"]:
            raise ValueError("only a relay admin can list membership requests")
        decided = state.setdefault("membershipDecided", [])
        waiting = [{"id": ident, "email": email, "note": note, "status": "pending", "createdAt": now(minutes)}
                   for ident, email, note, minutes in MEMBERSHIP_REQUESTS if ident not in decided]
        if verb == "admin-requests":
            return {"requests": waiting}
        if request.get("decision") not in ("approve", "deny"):
            raise ValueError("decision must be approve or deny")
        if not any(row["id"] == request.get("id") for row in waiting):
            raise ValueError("no pending membership request with that ID")
        decided.append(request["id"])
        save(state)
        return {}
    row = state.setdefault("access", {}).get(server["id"])

    def shown():
        out = {"id": row.get("id", ""), "status": row["state"], "note": row.get("note", ""), "createdAt": row.get("createdAt", "")}
        if row.get("decidedAt"):
            out["decidedAt"] = row["decidedAt"]
        return out

    if verb == "membership-request-status":
        if not row or row["state"] in ("requestable", "full"):
            return {"status": ""}
        if row["state"] == "pending" and row.get("mode") == "requestable":
            row["reads"] = row.get("reads", 0) + 1
            if row["reads"] >= 3:
                row.update(state="approved", decidedAt=now())
            save(state)
        return shown()
    if server["signedIn"]:
        raise ValueError("already a member of this relay")
    if not row or row["state"] == "admitted":
        raise ValueError("sign in first; a request must follow a refused sign-in from this Mac within 15 minutes")
    if row["state"] == "denied":
        raise ValueError("the relay's admins declined a request from this account in the last day")
    if row.get("mode") == "full":
        row["state"] = "full"
        save(state)
        raise ValueError("the relay has too many pending requests; ask an admin directly")
    if row["state"] == "requestable":
        row.update(state="pending", id="mr-you", note=(request.get("note") or "").strip()[:280], createdAt=now(), reads=0)
        save(state)
    return shown()


def summary(server, state=None):
    live = server["state"] == "online" and server["id"] in FRIENDS
    home = live and server["id"] == "s-fixture-home"
    friends = sum(1 for friend in FRIENDS.get(server["id"], []) if friend[2] != "offline") if live else 0
    unseen = 0
    if state is not None and live:
        unseen = sum(1 for event in events()[:max(len(events()) - state.get("seen", 0), 0)] if event["server"] == server["id"])
    extra = {"presence": effective(state)} if state is not None and live else {}
    return dict(server, friendsOnline=friends, incoming=len(pending(state or {})) if home else 0, unseen=unseen, **extra)


def find(state, request):
    for server in state["servers"]:
        if server["id"] == request.get("server"):
            return server
    raise ValueError("No server with that ID.")


def presented(url):
    """The key a host presents now. team-relay presents a different key from its pinned one."""
    host = url.split("://")[-1].strip("/")
    return key(host + "/rotated" if "relay.team.example" in host else host)


def probe(request):
    url = (request.get("url") or "").strip()
    if not url:
        raise ValueError("Enter the server's address.")
    full = url if "://" in url else "https://" + url
    host = full.split("://")[-1].strip("/")
    pin, fingerprint = presented(full)
    trusted = "trusted" in host
    steps = [
        {"step": "dns", "ok": True, "detail": f"{host.split(':')[0]} resolves to 100.64.0.12"},
        {"step": "tcp", "ok": True, "detail": "100.64.0.12:443 in 4 ms"},
        {"step": "tls", "ok": True, "pin": pin, "fingerprint": fingerprint, "systemTrusted": trusted,
         "detail": "Trusted by the system" if trusted else "Issued by the relay's own CA. macOS does not already trust it, so you pin it."},
        {"step": "relay", "ok": True, "detail": "commander-relay 0.4.0 (fixture), compatible"},
    ]
    if "fail" in host:
        steps.append({"step": "signin", "ok": False, "clientId": "fixture.apps.example", "clientConfigured": False,
                      "detail": "The relay signs in with Google, but this Mac has no Desktop OAuth client file for this relay's client ID. Ask the admin for the file, add it, then check again."})
    else:
        steps.append({"step": "signin", "ok": True, "detail": "https://accounts.example", "clientId": "fixture.apps.example",
                      "clientConfigured": True})
    result = {"url": full, "steps": steps}
    for server in load()["servers"]:
        if server["url"].split("://")[-1].strip("/") == host:
            result["existing"] = server["id"]
    return result


DISCOVERY_MODES = ("nearby", "none", "offnet")


def discovery(state, verb, request):
    """The relays nearby, the seen marks, and adding one to the list. Nothing is browsed or dialled."""
    allowed = {"relay-discover": {"refresh"}, "relay-discover-seen": {"relays"},
               "relay-join": {"relay", "pin", "name"}}[verb]
    if set(request) - allowed:
        raise ValueError("invalid request")
    mode = os.environ.get("COMMANDER_NETWORK_FIXTURE_DISCOVERY", "nearby")
    if mode not in DISCOVERY_MODES:
        mode = "nearby"
    seen = state.setdefault("discovery", {"seen": []})["seen"]

    def relay(name, url, sources, reachable=True, verified=False, membership="open", error="", advertised=False,
              contact=""):
        pin, fingerprint = presented(url)
        saved = next((server for server in state["servers"] if server["url"] == url), None)
        row = {"id": "r-" + hashlib.sha256(url.encode()).hexdigest()[:12], "name": name, "url": url,
               "sources": sources, "reachable": reachable, "systemTrusted": False, "added": saved is not None,
               "lastSeen": now()}
        if reachable:
            row.update(pin=pin, fingerprint=fingerprint, version="0.4.0", mode="host", membership=membership,
                       issuer="https://accounts.example", clientId="fixture.apps.example")
            if contact:
                row["adminContact"] = contact
            if verified:
                row.update(verified="tailnet", tailnetNode=name)
            if advertised:
                row.update(advertisedPin=pin, advertisedPinMatches=True)
        else:
            row["error"] = error
        if saved:
            row.update(serverId=saved["id"], next="done" if saved["signedIn"] else "sign-in")
        elif not reachable:
            row["next"] = "unreachable"
        else:
            row["next"] = "add" if verified else "confirm"
        row["new"] = not saved and row["id"] not in seen
        return row

    den = ("den-mini", "https://den-mini.local:8443", ["bonjour"])
    if mode == "none":
        relays = []
    elif mode == "offnet":
        relays = [relay(*den, reachable=False, error="dial tcp 100.64.0.31:8443: connect: no route to host")]
    else:
        relays = [
            relay("build-relay", "https://build-relay.%s" % TAILNET_SUFFIX, ["tailnet"], verified=True),
            relay(*den, membership="invite", advertised=True, contact="ops@lab.example"),
            relay("attic-relay", "https://attic-relay.%s" % TAILNET_SUFFIX, ["tailnet"], reachable=False,
                  error="dial tcp 100.64.0.23:443: i/o timeout"),
            relay("studio-relay", "https://studio.example", ["tailnet", "bonjour"], verified=True),
        ]
    if verb == "relay-discover":
        tailnet_source = ({"name": "tailnet", "ok": False, "detail": "this Mac is not on a tailnet"}
                          if mode == "offnet" else {"name": "tailnet", "ok": True})
        return {"relays": relays, "sources": [tailnet_source, {"name": "bonjour", "ok": True}], "refreshedAt": now()}
    if verb == "relay-discover-seen":
        for row in relays:
            if (not request.get("relays") or row["id"] in request["relays"]) and row["id"] not in seen:
                seen.append(row["id"])
        save(state)
        return {}
    row = next((row for row in relays if row["id"] == request.get("relay")), None)
    if row is None:
        raise ValueError("unknown relay; refresh discovery")
    if row["added"]:
        raise ValueError("That server is already in your list.")
    if not row["reachable"]:
        raise ValueError("the relay is unreachable")
    sent = request.get("pin") or ""
    if row["next"] == "confirm" and not sent:
        raise ValueError("confirm the certificate fingerprint %s to add this relay" % row["fingerprint"])
    if sent and sent != row["pin"]:
        raise ValueError("the server's certificate does not match the pin")
    server = {"id": "s-" + hashlib.sha256(row["url"].encode()).hexdigest()[:8], "url": row["url"],
              "name": request.get("name") or row["name"], "favorite": False, "autoConnect": True, "pin": row["pin"],
              "lastUsedAt": now(), "state": "signedOut", "signedIn": False, "handle": "", "lastSeen": "", "error": ""}
    state["servers"].append(server)
    save(state)
    return summary(server)


def run(verb, request):
    state = load()
    if verb in ("relay-discover", "relay-discover-seen", "relay-join"):
        return discovery(state, verb, request)
    if verb in ("remote-enable", "remote-disable", "remote-devices", "remote-revoke", "remote-rename"):
        return remote(state, verb, request)
    if verb in ("tailnet-status", "tailnet-join", "tailnet-relays"):
        return tailnet(state, verb, request)
    if verb in ("membership-request", "membership-request-status", "admin-requests", "admin-request-decide"):
        return membership(state, verb, request)
    if verb == "servers":
        ordered = sorted(state["servers"], key=lambda s: (not s["favorite"], s.get("lastUsedAt") or ""), reverse=False)
        favorites = sorted([s for s in ordered if s["favorite"]], key=lambda s: s.get("lastUsedAt") or "", reverse=True)
        others = sorted([s for s in ordered if not s["favorite"]], key=lambda s: s.get("lastUsedAt") or "", reverse=True)
        return {"servers": [summary(s, state) for s in favorites + others]}
    if verb == "server-probe":
        return probe(request)
    if verb == "server-add":
        checked = probe(request)
        host = checked["url"].split("://")[-1]
        server = {"id": "s-" + hashlib.sha256(checked["url"].encode()).hexdigest()[:8], "url": checked["url"],
                  "name": request.get("name") or host.split(":")[0].split(".")[0], "favorite": False,
                  "autoConnect": True, "pin": request.get("pin") or "", "lastUsedAt": now(), "state": "signedOut",
                  "signedIn": False, "handle": "", "lastSeen": "", "error": ""}
        if any(s["id"] == server["id"] for s in state["servers"]):
            raise ValueError("That server is already in your list.")
        state["servers"].append(server)
        save(state)
        return summary(server)
    if verb == "server-remove":
        find(state, request)
        state["servers"] = [s for s in state["servers"] if s["id"] != request.get("server")]
        save(state)
        return {}
    if verb in ("server-update", "server-trust", "login", "logout", "status"):
        server = find(state, request)
        if verb == "server-update":
            for field in ("name", "favorite", "autoConnect"):
                if field in request:
                    server[field] = request[field]
        elif verb == "server-trust":
            server.update(pin=request.get("pin") or "", state="signedOut")
        elif verb == "login":
            if not refuse_login(state, server):
                server.update(state="online", signedIn=True, handle="fixture-ryan", lastUsedAt=now(), lastSeen=now())
        elif verb == "logout":
            server.update(state="signedOut", signedIn=False, handle="")
        else:
            if server["id"] in FRIENDS and server["state"] == "online":
                return status(state, server)
            online = server["state"] == "online"
            return dict({"online": online, "signedIn": server["signedIn"], "handle": server["handle"], "friends": [],
                         "incoming": [], "outgoing": [], "grants": [], "resources": [], "shared": []},
                        **access_status(state, server))
        save(state)
        return summary(server, state) if verb.startswith("server-") else {}
    if verb == "contacts":
        return contacts(state)
    if verb == "activity":
        feed = events()
        unseen = max(len(feed) - state.get("seen", 0), 0)
        after = request.get("after")
        return {"events": [] if after == "fixture-%d" % len(feed) else feed, "cursor": "fixture-%d" % len(feed),
                "unseen": unseen}
    if verb == "activity-seen":
        state["seen"] = len(events())
        save(state)
        return {}
    if verb == "join":
        link = request.get("link") or ""
        if not link.startswith("agentcommander://join?"):
            raise ValueError("That is not an invite link.")
        from urllib.parse import parse_qs, urlsplit
        fields = {name: values[0] for name, values in parse_qs(urlsplit(link).query).items()}
        url = fields.get("server", "")
        url = url if "://" in url else "https://" + url
        host = url.split("://")[-1]
        server = {"id": "s-" + hashlib.sha256(url.encode()).hexdigest()[:8], "url": url,
                  "name": host.split(":")[0].split(".")[0], "favorite": False, "autoConnect": True,
                  "pin": fields.get("pin", ""), "lastUsedAt": now(), "state": "connecting", "signedIn": False,
                  "handle": "", "lastSeen": "", "error": ""}
        if any(s["id"] == server["id"] for s in state["servers"]):
            raise ValueError("That server is already in your list.")
        state["servers"].append(server)
        save(state)
        return summary(server, state)
    if verb in ("profile", "presence", "avatar", "me", "membership", "membership-set", "invite-create"):
        server = find(state, request)
        admin = server["id"] == "s-fixture-home"
        profile = state.setdefault("profiles", {}).setdefault(
            server["id"], {"handle": server["handle"], "displayName": "", "statusMessage": "", "avatar": ""})
        if verb == "profile":
            avatar = request.get("avatar")
            if avatar and (len(avatar) > 64 * 1024 or not avatar.startswith(("data:image/png;base64,", "data:image/jpeg;base64,"))):
                raise ValueError("The avatar must be a PNG or JPEG of at most 64 KiB.")
            for field in ("handle", "displayName", "statusMessage", "avatar"):
                if field in request:
                    profile[field] = request[field]
            server["handle"] = profile["handle"]
            save(state)
            return {}
        if verb == "presence":
            state["presence"] = request.get("presence", "auto")
            save(state)
            return {"presence": effective(state), "auto": state["presence"] == "auto"}
        if verb == "avatar":
            own = request.get("handle") == profile["handle"]
            source = profile.get("avatar") if own else (AVATAR if request.get("handle") == "fixture-sam" else "")
            if not source:
                raise ValueError("No avatar.")
            head, data = source.split(",", 1)
            return {"contentType": head[5:].split(";")[0], "data": data}
        if verb == "me":
            policy = share(state, "policy")
            return {"admin": admin, "mode": state["membership"]["mode"] if admin else "open",
                    "knowledgeDefault": policy["knowledgeDefault"], "knowledgeWidest": policy["knowledgeWidest"]}
        if verb in ("membership", "membership-set"):
            if not admin:
                raise ValueError("Only an admin can see membership settings.")
            if verb == "membership-set":
                if not request.get("admins"):
                    raise ValueError("The relay keeps at least one admin.")
                state["membership"].update(mode=request.get("mode", "open"),
                                           allowedEmails=request.get("allowedEmails", []),
                                           admins=request.get("admins", []))
                save(state)
            return state["membership"]
        state["invites"] = state.get("invites", 0) + 1
        save(state)
        code = "fixture-invite-%d" % state["invites"]
        from urllib.parse import quote
        link = "agentcommander://join?server=%s&pin=%s&code=%s&from=%s" % (
            quote(server["url"], safe=""), quote(server["pin"], safe=""), code, quote(profile["handle"], safe=""))
        return {"link": link, "code": code, "expiresAt": now(60 * int(request.get("ttlHours", 168))),
                "maxUses": request.get("maxUses", 5), "uses": 0}
    if verb == "search":
        return {"handle": request.get("handle", "")}
    if verb in ("accept", "decline"):
        find(state, request)
        handle = request.get("handle") or request.get("id") or ""
        if handle not in [row["handle"] for row in pending(state)]:
            raise ValueError("no pending friend request from " + handle)
        state.setdefault("answered", []).append(handle)
        save(state)
        return {}
    if verb in ("approvals", "approve", "deny", "audit", "resource-add", "grant", "revoke", "send", "sent", "handoffs",
                "thread", "threads", "comment", "apply-artifact", "relay"):
        return sharing(state, verb, request)
    if verb in ("watch", "handover", "handback", "handovers", "fanout", "review-post"):
        return live(state, verb, request)
    if verb in ("queue", "queue-add", "queue-merge", "queue-remove", "workspace-prs", "knowledge-share",
                "knowledge-install", "admin-members", "workspace-combined", "workspace-edit", "workspace-leave"):
        return teams(state, verb, request)
    return {}


def main():
    if len(sys.argv) != 3 or sys.argv[1] != "tray":
        print(json.dumps({"ok": False, "error": "usage: tray VERB"}))
        return 2
    try:
        request = json.loads(sys.stdin.read() or "{}")
        print(json.dumps({"ok": True, "data": run(sys.argv[2], request)}))
        return 0
    except ValueError as problem:
        print(json.dumps(dict(getattr(problem, "fields", {}), ok=False, error=str(problem))))
        return 0


if __name__ == "__main__":
    sys.exit(main())
