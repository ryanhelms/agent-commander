# AC Chat inbox (issue #400)

The native SwiftUI inbox for AC Chat. It reads, searches and joins. It sends nothing.

**Status.** The sources compile and `swift test --filter ChatInbox` passes: 27 tests in 3 suites, with the picture suite skipped. The running window has not been through native QA yet, and no picture is checked in.

## Where it is

The inbox is a mode of the main window's rail, after Plugins and before Settings. It is no longer a page of People.

| Layout | What shows |
| --- | --- |
| Mode rail | An envelope cell. Its tooltip and accessibility label are "Inbox". |
| Grouped sidebar, Needs you first | An "Inbox" row with the envelope. |

A click on the cell or the row opens the AC Chat page from any feature. So does ⌥⌘7. Settings moved from ⌥⌘7 to ⌥⌘8. Needs you and People are unchanged.

## Two data sources: the review fixture and the live window

| | Review fixture | Live window |
| --- | --- | --- |
| Reached by | A `--design-preview` launch | A normal launch |
| Source | `ChatInboxFixture`, compiled in | None yet |
| Shows | Sample messages | "Agent Commander can’t read AC Chat messages here yet. Your agents still send and receive them. To read one now, ask Codex or Claude." |
| Reads from this Mac | Nothing | Nothing |

The live window never shows sample messages. Its page lists nothing until a production source is connected. The Topics and Conversations choice still works there and is kept.

A production source enters at one seam: `ShellContext.chatSource`, one `ChatInboxSource` with one call, `snapshot()`. The source hands over only the accounts, relays and messages the owner authorized. No view reads a mailbox, a file or a relay.

## Build and test

Run these from the worktree root.

```sh
swift build --product AgentCommander
swift test --filter ChatInbox
```

The second command runs the rule tests (`ChatInboxTests`) and the rail and route tests (`ChatInboxNavigationTests`). It skips the pictures.

## Launch the standalone review build

The review build is the debug binary from `swift build`, started with a design-preview route. It is separate from the user-facing `dist/Agent Commander.app`: it does not rebuild or reload that app, and a design-preview launch never starts the live subscription.

Quit any open Agent Commander first, or the launch is handed to the open window when "only one instance" is on. Coordinate that quit with the session that owns the live app. Then:

```sh
AGENT_COMMANDER_PREVIEW_CHAT_RESET=1 .build/debug/AgentCommander --design-preview chat-inbox
```

| Launch | What it shows |
| --- | --- |
| `--design-preview chat-inbox` | The sample inbox on the rail's Inbox cell, with the topic "Lease renewal backoff" open |
| `--design-preview chat-inbox-empty` | Signed in, no message yet |
| `--design-preview chat-inbox-unavailable` | No source: the page as the live window shows it today |
| `--design-preview shell-a`, `shell-b`, `shell-c` | Each sidebar with the Inbox listed. Opened from there, the sample inbox starts with nothing chosen |

| Environment switch | Effect |
| --- | --- |
| `AGENT_COMMANDER_PREVIEW_CHAT_RESET=1` | Forgets the last-used view and the joins first, so the launch behaves as a first visit: Topics, nothing joined |
| `AGENT_COMMANDER_PREVIEW_CHAT_SEARCH=<text>` | Starts with that search |
| `AGENT_COMMANDER_PREVIEW_WINDOW=1280x800` | Sets the window size, as for every preview |
| `AGENT_COMMANDER_PREVIEW_GALLERY=hidden` | Leaves the gallery control out of the toolbar |

The review build keeps the last-used view (`chat.inbox.view`) and the joins (`chat.inbox.joins`) in its own defaults domain, `local.agentcommander.design-preview.chat-inbox`. The live window keeps the same two keys in the app's own defaults. To remove the review domain afterwards:

```sh
defaults delete local.agentcommander.design-preview.chat-inbox
```

## Capture the target states

This command writes one PNG per state into this folder, at 1280 × 800 points, without opening a window:

```sh
CHAT_RENDER_DIR=design/demos/ac-chat-inbox swift test --filter ChatInboxRender
```

It has not been run yet, so no picture is checked in. The states it draws:

| File | State |
| --- | --- |
| `01-topics-first-launch-console.png` | First visit: Topics, nothing open, the reader's note |
| `02-topic-open-console.png`, `02-topic-open-black-glass.png` | A reply chain with received and sent messages, an attachment chip and a message whose text is kept in a file, shown as a document chip that opens the text |
| `03-topic-attachment-open-console.png` | The same topic with the sample preview of `backoff-notes.md` open |
| `04-missing-parent-console.png` | "Reconnect flake, fixed?": the history gap, then the missing-parent placeholder, then the reply |
| `05-joined-across-the-gap-console.png` | "Reconnect flake" joined with "Reconnect flake, fixed?": topic markers, the gap between them, every reply kept |
| `06-conversation-console.png` | Conversations: everything with sam in Work on studio-relay, three topics in order |
| `07-search-match-console.png` | Search "backoff": matching rows, the highlight in the text and on the attachment name, the "Not searched" line |
| `08-search-no-results-console.png` | A search that finds nothing |
| `09-one-account-and-relay-console.png` | The filter on Personal on studio-relay |
| `10-empty-console.png` | No message yet |
| `11-narrow-reader-console.png` | 800 × 540: the reader covers the list and leads back |
| `12-unavailable-console.png`, `12-unavailable-black-glass.png` | No source: the live window's page today |

## What to try in the window

1. **The rail.** From Agents, Network, People or Settings, click the envelope cell or press Tab to it and then Space. The AC Chat page opens. In `shell-a` and `shell-c` the row reads "Inbox".
2. **First visit and restore.** Launch with `AGENT_COMMANDER_PREVIEW_CHAT_RESET=1`: the view is Topics. Choose Conversations, go to People, come back: still Conversations. Quit and launch again without the switch: still Conversations.
3. **Needs you and People.** Both open as before. People lists no AC Chat row.
4. **Colliding handles.** "sam" is three rows in Conversations: Work on studio-relay, Work on lab-relay and Personal on studio-relay. Each carries its account badge. "mei" and "priya" carry none.
5. **Missing parent and gap.** Open "Reconnect flake, fixed?". It starts with the gap and the placeholder for `m-2041`.
6. **Join.** In that topic, choose Join topic › Reconnect flake. The two read as one and the list shows one row marked "2 joined". Quit and launch again without the reset switch: they are still joined, and each message still says what it replies to. Separate takes them apart, and that is kept too. "Saturday ride route" offers no join: its only topic is with another sam.
7. **Search.** ⌘F, then:
   - "ride-route": one match, an attachment's name.
   - "lease-trace-summary": one match, the name of the file that holds a message's text.
   - "heartbeat": one match, in the text of `m-2107`. The file `lease-trace-summary.txt` also says "heartbeat", and it is not a match, because search doesn't read a file's text.
   - "standup": nothing.
8. **Keyboard.** Return or the down arrow leaves the search box for the rows. The arrows move the open row. Escape closes it.
9. **Attachments and file text.** In "Lease renewal backoff", press `backoff-notes.md` to open its sample preview. Press `lease-trace-summary.txt` on the last message to read that message's text. `renewal-trace.json` has no preview.
10. **Unavailable.** Launch `chat-inbox-unavailable`: no row, the note above, the search box off, and the view choice still kept.

## Sample data (review fixture only)

| Account | Relay | Person | Topics |
| --- | --- | --- | --- |
| Work (`ryan`) | studio-relay | sam | Reconnect flake · Reconnect flake, fixed? (its parent `m-2041` is missing) · Lease renewal backoff |
| Work (`ryan`) | lab-relay | mei | Fixture names for the relay tests |
| Work (`ryan`) | lab-relay | sam | Avatar upload retry (sent, no reply) |
| Personal (`ryan-h`) | studio-relay | sam | Saturday ride route |
| Personal (`ryan-h`) | studio-relay | priya | One message with no topic |

Known history gap: Work on studio-relay with sam, from nine to six days before the launch.

## Not built yet

- A production `ChatInboxSource`. Until one is given to `ShellContext.chatSource`, the live page is unavailable.
- Sending, replying, marking read and unread counts.
- A count on the rail's Inbox cell.
- Joins on a relay or on another Mac. A join is kept on this Mac only.
