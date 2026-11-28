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
