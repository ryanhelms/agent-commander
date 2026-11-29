# Network work pages: Hand-offs, Threads, Audit and Fan-out (#237, slice 3)

The lane owns `NetworkPagesWork.swift`, `NetworkWorkReview.swift` and `NetworkWorkReviewTests.swift`. The design text is in DESIGN.md ("Linked work on the network"), design/PATTERN-DECISIONS.md ("Opening a window page") and design/system/ATOMIC-DESIGN.md ("Work-page components").

## What the pages do

- **One selected item.** The window's route (`NetworkPagesContent.sharePage`) holds the one open item. `NetworkWorkReviewStore` keeps only three things: how each item is shown, the row focus returns to, and a link target the route can't hold yet. On Audit, the selected item is the resource the log is narrowed to.
- **Beside or full, per item.** The pages use the Needs you and Approvals template: `ReviewDetailLayout`, `ObjectDetailBar`, `ReviewRowOpening` and `ReviewRowReturn`.
- **Named Back and focus return.** Back reads "‹ Hand-offs", "‹ Threads" or "‹ Fan-out". Back, close and Escape return the keyboard to the row, and Space reopens the item.
- **Warm, cold and unavailable.** A linked item first reads "Looking". It then opens through the page's own route, or reads "Not found". An item that left while open reads "No longer listed". Putting away a "Not found" note leaves the open item as it was.
- **Workflows unchanged.** Apply, Check status, Get result, Post to PR, Post comment, Choose winner and New fan-out keep their actions and confirmations.
- **Row geometry unchanged.** The columns and row padding are the same as in `develop`.

## Shared wiring (made by the network-sharing lane)

- `CommanderLinkCodec.swift`: `network/threads?server=<id>&thread=<request>` → `.thread(request:, title: "")`.
- `CommanderWindowRouter.swift`: `pageAwaits` is true for `.handoff`, `.thread`, `.fanout` and a non-empty `.audit`. `show(in:model:)` calls `NetworkWorkReviewStore.launch.open(linked:on:)` for an awaited item.

## Not yet verified

The native app was not driven from this lane, so the following are still outstanding:

- beside and full captures at 1280 × 800 and 800 × 540;
- cold and warm links from Terminal (`open 'agentcommander://network/handoffs?…'`);
- the comparison with the approved screenshots.

## Native checks on 2026-11-28

The isolated Work QA cockpit opened the linked hand-off on a cold launch. Its Thread action opened the thread for the same request. A warm Fan-out link opened the selected result with both replies. Audit opened on the named server with the selected resource's entries. A Shared link to a grant opened the exact resource and marked the requested grant in the details. The Watch QA cockpit opened the exact Directory resource from a cold link. Watch opened in both detail layouts and kept that resource selected after Close.

The People Teams QA cockpit opened the named person on a cold launch, matching the requested server when the same person appeared on two servers. The Teams workspace showed Board, Combined view, Integration, and Claims. Groups, Hosts, Directory, and Admin each opened with fixture content. The warm Knowledge link displayed version 1 of an item whose latest version was 3. A link to version 99 showed the unavailable version and disabled Install. No fixture grants, memberships, or knowledge items were changed.

These runs used the native app with synthetic relay responses. The final layout, focus, accessibility, and unavailable-target matrix remains the merge gate.

The later Knowledge Cold QA build also opened version 1 directly from a cold launch. A link to an item missing from the library showed Looking, then Not found, without an Install action.

On November 29, 2026 the separate Review QA window used the `f5ec39d-dirty` app and the synthetic relay-error fixture. A cold link opened approval `ap-3` beside the queue. Approve reported “The relay could not record this decision. Try again.” The same approval stayed selected and all three approvals remained waiting. This records the relay-error workflow on that build. It remains to be checked on the final integrated build.

### Native detail and focus check on November 29

The isolated Agent Commander Branch Gate window ran the branch candidate stamped `5f26088-dirty` with the network fixture. The People list showed Sam Rivera on ryan-mac and studio-relay. Selecting the studio-relay row opened that server's identity beside the list. Full view kept that exact identity. Escape closed it and accessibility reported focus on the original studio-relay row.

Teams Groups opened ios-crew beside the list. Its full view kept the same group and member list. Escape returned accessibility focus to ios-crew. Teams Knowledge opened relay-triage at version 3. Selecting version 1 changed the privacy label to Only you and named version 1 on Install. Those selections persisted in full view, and Escape focused relay-triage in the list.

These checks used the default theme and window size. No installation, membership change or other fixture action was submitted. The final revision and full accessibility and visual matrix remain open.

### Native network and tray checks on `1e1ed45`

In the isolated Final QA window, the relay-error fixture opened approval `ap-3` from a cold link. Approve reported the relay error, kept `ap-3` selected, and kept all three approvals waiting. Full view opened the same request. Escape returned keyboard focus to that approval's row. Teams Hosts and Directory each returned focus to their exact host row after Escape. Teams Admin named the member and device in the Suspend and Revoke confirmations. **Keep member** and **Keep device** left both active.

The isolated Tray QA window generated a pairing code using the fixture, renamed its fixture phone, revoked only that phone, and kept the other device paired. The separate Loopback Tray QA window used the real bundled device helper for all Remote commands, with a loopback listener and disposable state. A phone user-agent client used the code made by the native tray. The tray showed the new **Phone** entry and the previously unauthenticated client reached the API after pairing. In the native tray I renamed the entry, confirmed the named revocation and turned Remote off. The same client's revoked cookie returned HTTP 401. This run used a loopback HTTP client and synthetic relay rows. No physical phone, live relay or system setting was changed.

### Native reviews on `bf94dec`

In the isolated Board Retest QA window, the first Escape cancelled **Release** and the same claimed card stayed open. The second returned keyboard focus to that card's exact Board row. Space reopened it. Switching from beside to full presentation while Release was waiting preserved the confirmation. Escape then cancelled it first and returned focus on the next press.

Quiet Groups and Knowledge kept their exact selections in full view and restored focus on Escape. Knowledge version 1 stayed selected and named on Install. I restored the isolated app's Console theme. In People, two rows showed Sam Rivera on separate relays. The studio-relay review kept that identity in full view and restored focus to the studio-relay row. The hand-off linked its exact thread, Fan-out kept both worker replies in full view, Audit narrowed the log to the selected worker, and Shared opened the chosen resource with its grants. The isolated Add Server fixture passed its five checks and saved only the synthetic `lab.example` server.

### Native checks after the page-aside integration

The signed Combined Asides QA window ran the local integration candidate with [#255](https://github.com/ryanhelms/agent-commander/pull/255). Board Release opened the named confirmation in the trailing aside. Escape cancelled Release, a second Escape returned focus to the exact card, and Space reopened it. In Shared, the named revoke confirmation opened inside the resource aside. **Keep grant** left the grant available. Full view kept Sam Rivera on the selected studio relay and kept Knowledge version 1 selected and named on Install. Escape returned focus to each exact row. These checks used isolated relay data and made no system settings changes. The final build still needs the remaining matrix checks.
