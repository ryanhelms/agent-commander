# App restyle toward the conversation language: proposal

**Option C was chosen on 2026-11-26** and is being recorded in DESIGN.md as an approved target. Nothing is in tokens.json or Swift. Mockup: [app-restyle.html](app-restyle.html). The Pretty transcript itself is already approved in DESIGN.md ("Pretty transcript"); this covers everything else.

**Recommendation:** option C, built as a third theme beside Console and Black glass, so nothing ships until each surface has been compared.

## Agent transcripts are Pretty, and look the same in every theme

User direction, 2026-11-28, in two steps. First: agent consoles keep their production look in every theme. Then, superseding part of that: "Pretty view is going to be the only view that terminals use", and the Console and Terminal views are removed. DESIGN.md holds both rules ("Pretty is the only transcript view" and "Quiet theme"). Neither is built.

"Console" names two things. The Console colour theme stays and stays the default. The Console transcript view goes.

- **Pretty only:** the coordinator, worker tiles, group zoom, the focused worker, the PiP, and any inspector, Review detail or recorded session that shows a transcript.
- **Unchanged in Console, Black glass and Quiet:** those consoles' frames, title bars, status lines, controls, type and provider colours, and the Pretty transcript as it ships.
- **What Quiet restyles:** the app round the consoles. Navigation, page headers, tabs, tables, forms, Review details and the tray.
- **Removed:** every Console, Terminal or Pretty choice (toolbar "Display" menu, title-bar menu, action list, Settings), the standalone Terminal viewer, the inline Terminal well on a console, and the fall-through from Pretty to Console.
- **Kept:** Source, Provider Session, the operational controls, the provider accent, and the CLI, tmux, API and provider behaviour. A terminal well stays for setup, install and sign-in output only.
- **Rejected reference:** the All agents gallery of large coloured-header cards. The design preview now lists agents in the existing table with an Open button.

### What the mockup shows now

| Figure | Capture | Crop |
|---|---|---|
| Coordinator and worker wall | [all-pretty.jpg](../verification/console-modes/all-pretty.jpg) | The coordinator and both tiles; the toolbar is left out |
| Focused worker | [pretty-focused.jpg](../verification/console-modes/pretty-focused.jpg) | The focused console only. The coordinator beside it was in Console view and is left out |
| PiP | [pretty-pip.png](../verification/console-modes/pretty-pip.png) | The panel |

- The captures were checked in on 2026-11-23, when a console could also show Console or Terminal. They show the Pretty look. They do not show the finished change, and no capture of it exists.
- **Historic in the captures:** the speech-bubble button in each title bar opened the view choices. After the change it holds the accent, Source and Provider Session. The toolbar's "Display" menu is cropped out.
- **Removed from the mockup:** the standalone Terminal viewer figure, the Console-view wall, focused worker and PiP from [terminal-cockpit](../verification/terminal-cockpit/README.md), and the sentence that the Console, Terminal and Pretty renderers all stay. Those captures remain in the repository as records of earlier builds.
- **Retired earlier:** the proposed worker tile (12 pt corners, "Needs you" request block) and the "Terminal mode: what can change" pair with its restyled well.

### What the finished change must show

- No view selector: toolbar, title bar, action list, context menu or Settings.
- No second window for an agent's transcript.
- No fall-through: plain text shows as "Unformatted output" inside Pretty, and an empty transcript shows Pretty's empty state.
- A history from before the change opens in Pretty with all its text.
- Source, Provider Session and the operational controls are reachable from the console.
- A terminal well appears only for setup, install and sign-in output.
- Providers, the CLI, tmux and the API behave as before.
- Console is still the default colour theme.

## What the current language costs, and what the target does instead

Measured against the Console theme (`Theme.console` in `ThemeTokens.swift`) and the capture `design/demos/main-window-6/fit-1280-teams-workspace-console.png`.

| Today | Cost to the reader | Target |
|---|---|---|
| Mono for headings, labels, states, counts and buttons (`heading` 11.5, `state` 10.5, `label` 9.5, `control` 12) | Words set in mono at 9.5 to 11.5 pt read slowly; real data (a branch, an ID) no longer stands out, because everything looks like data | System face for words. Mono only for values a person would copy: IDs, paths, branches, commands, times, counts in a table |
| Uppercase crumbs and lowercase mono labels | Two label styles, both low in legibility | Sentence case throughout |
| A border round every region; joined cells; 2 pt corners | Every edge has the same weight, so nothing leads the eye | One surface step for the content area, hairlines only between scanned rows, space between groups |
| State words in coloured mono, plus coloured chips | Five inks compete on one row | Lamp and word in body type; chips in secondary ink; colour reserved for state |
| 11 to 13 pt body on `#090A0D` | Small type on near-black with bright rules is tiring in long sessions | 13 pt body on a slightly lifted ground with softer rules. Agent consoles keep their own type and ground |

## What to keep, because it carries meaning

| Keep | Why |
|---|---|
| Lamp plus word for every state | Colour is never the only signal |
| Harness and model chips, server swatches, avatars | Identity at a glance on the wall |
| Ownership cues ("Input: Retry policy", who holds input) | Says who may type |
| Attention ink means "needs you" and nothing else | The PiP and Needs-you depend on it |
| One primary action per region; `danger` for destructive | Existing rule, unchanged |
| Native controls, focus rings, ⌘ shortcuts, VoiceOver labels | Behaviour, not style |
| Reduce Motion, Reduce Transparency, Increase Contrast overrides | Already in tokens |
| Mono for real data and plain logs | It is data |
| Row rules in data tables and the board | Scanned surfaces need alignment |
| Agent consoles and their Pretty transcript, exactly as built | They are the product's established look; a theme does not touch them |

## What not to copy

Anthropic's typeface, the Claude mark, the orange accent as a brand colour (`harness.claude` stays, as the Claude harness's identity only), their spinner glyph, and their window layout. The target is the reading quality, drawn with the system face and this app's own inks.

## Three options

| | A. Quiet console | B. Conversation everywhere | C. Two speeds (recommended) |
|---|---|---|---|
| Idea | Keep every grid and box; change type only | Drop rules and boxes on every surface | Conversation language where people read; row rules stay where people scan |
| Type | System face for words, sizes up one step | Same as C | System 13 body, 12 labels, 20 page title; mono 12 for values |
| Corners | 2 pt (unchanged) | 12 pt surfaces, 8 pt controls | 12 pt panels, 7 pt controls, 5 pt chips |
| Dividers | Unchanged | None; space only | Hairline at 8% white between table rows and under tab bars; none round regions |
| Ground | Unchanged | One flat surface | Window `#16171B`, content `#1D1E23`, well `#101114` (proposed) |
| Cost | Small: token values in `Theme.console` | Large; dense tables and the wall lose alignment | Medium: a third theme plus a few role additions |
| Risk | Still reads as boxed and busy | Twenty workers on a wall become hard to scan | Two rule sets to keep apart; stated per surface below |
| Gain | Legibility of labels | Closest to the screenshots | Most of B's calm where it matters, none of its scanning loss |

Why C: the screenshots the user likes are a single reading column. The app also has surfaces a reader scans, not reads: the combined view, the board, claims. Those need rules and columns. C gives each what it needs and uses one type scale and one corner set for both. Agent consoles are neither kind: they keep their own look.

## Option C by surface

| Surface | Change | Stays |
|---|---|---|
| Mode rail | 28 pt cells with 8 pt corners; selected cell is a soft `focus` wash; no cell borders | Hot counts, ⌘ numbers, leading marker for VoiceOver |
| Sidebar | No rules between groups; group names in 12 pt tertiary ink; selected row is a 7 pt-corner wash | Counts (mono), place marks, row height 28 pt |
| Page header | Sentence-case crumb in tertiary ink; 20 pt title; readout strip becomes figures in a line, no cells; facts ("repository", "base") as one sentence with mono values | The same figures and their tones |
| Tabs | Text tabs on one hairline, 2 pt `focus` under the selected one | Counts, ⌘ numbers |
| Data tables, board, claims | System face for names, mono for values, header labels in sentence case, row rules at 8% | Columns, row height, selection behaviour, inline confirms |
| Coordinator wall | The page round the tiles only: header, section heading, group controls. Tile restyle withdrawn | Every tile and the coordinator console exactly as built; group nesting, tile controls, attention edge |
| Focused worker | None. The 760 pt column and restyled frame are withdrawn | The whole Pretty console as built; source inspector, record fields. No view switch |
| PiP | None. The 11.5 pt variant is withdrawn | The whole PiP as built; conversation height, arrival motion, attention edge |
| Needs-you | The Review page round each request: header, list rows, queue order in a quiet count | The request's Pretty evidence as built; routing by exact request ID, keyboard next/previous |
| Setup, Hosts, Harnesses | Forms as labelled lines without band boxes; one primary button per page; install and sign-in output in the existing terminal well (a plain log, never an agent's transcript) | Field boxes, secret field, state labels, confirm wells |
| Network and Teams pages | As data tables and page header above; cards on the board get 8 pt corners and keep the 2 pt state rule | Badges, claims, holder cues, inline confirms |
| Tray | Last. It proved the Console language and is a dense, glanceable surface: adopt the type change only (option A) and keep its grid | Everything else |

| Foundation | Proposed |
|---|---|
| Type | System: 20 semibold title, 13 body, 13 medium control, 12 label. Mono: 12 values. No uppercase, no tracking. Transcript and terminal type are not part of the theme |
| Colour | Foreground `#ECEDF1`, secondary `#A6A9B4`, tertiary `#7E818C` (new role), hair 8% white. `focus`, `working`, `attention`, `failure` unchanged |
| Corners | 12 panel, 7 control, 5 chip |
| Spacing | Existing scale (4, 8, 12, 16, 24, 32). Page gutter 24, row padding 9 |
| Status lamps | 7 pt dot plus the word in body type. Spinner unchanged |
| Motion | Unchanged durations. Disclosure chevron turns 90° in `fast`; nothing animates by itself except the spinner and the countdown |

## Terminal and Console modes: history, now being removed

This section is a record. It explains why the earlier proposals treated the two modes as they did. Both modes are now being removed, so nothing here is a plan for new work. The facts describe the source before the removal.

Checked in the code on 2026-11-26:

| Fact | Where |
|---|---|
| Terminal mode is SwiftTerm's `LocalProcessTerminalView` running `agentctl` in a pseudo-terminal and drawing what the provider's TUI prints. It observes only. | `NativeTerminalWell.swift` (header comment, `NativeTerminalObserverView`) |
| Commander sets the default ground, default ink, selection, caret and the font (system mono at a given size). | `NativeTerminalWell.swift` lines 76 to 85; `HarnessTerminal.swift` lines 68 to 72 |
| The session runs with `TERM=xterm-256color` and `COLORTERM=truecolor`, so the TUI chooses its own 24-bit colours. | `NativeTerminalViewer.swift` lines 139 to 140 |
| Console mode is Commander's own SwiftUI transcript with its own palette (`Term` in `DesignTokens.swift`). | `ConsoleDisplay.swift`, `ConsoleScrollback` |

| Terminal mode | Can Commander change it? |
|---|---|
| Font face and size, default ink and ground, caret, selection | Yes, done today |
| Padding round the well, the title bar, the status line, the surrounding tile | Yes |
| The 16 ANSI colours | Likely, through SwiftTerm's palette call; the app does not set it today and I did not verify the call in the pinned version |
| Line height | Not verified in SwiftTerm |
| The TUI's layout, boxes, glyphs, wording, 24-bit colours | No. They are the provider's output |

What happened to each proposal:

1. 2026-11-26: Terminal mode would get a calmer well (12.5 pt, more padding, softer ground, matched ANSI colours) and a new frame.
2. 2026-11-28: withdrawn. The well, its frame and both modes would stay as built in every theme.
3. 2026-11-28, later: the user chose to remove Terminal mode and Console mode. Pretty keeps its rendering and is the only view.

## Rollout, using the existing Theme mechanism

| Step | What | Check |
|---|---|---|
| 1 | Add a third `ThemeID` (working name `quiet`) with the values above; add the `tertiary` colour role and the lamp-with-body-type status mark to all three themes. No view changes | `ThemeTests`; every view still reads roles only |
| 2 | Main-window frame: mode rail, sidebar, page header, tabs | Capture against the demo images, both old themes unchanged |
| 3 | Data tables, board, claims, Hosts, Harnesses, setup forms | Same |
| 4 | The pages round the wall, the focused worker and Needs-you. No tile, console, PiP or transcript styling | Tiles, focused worker and PiP show Pretty and match their production Pretty captures in all three themes |
| 5 | Withdrawn: the Terminal well is not restyled | Every agent console shows Pretty with no view selector in all three themes. The setup, install and sign-in well is identical in all three |
| 6 | Tray: type change only | Tray captures |
| 7 | Decide the default theme; update DESIGN.md to describe it; keep the Console theme selectable | The user's call |

Views that branch on a theme, if any exist, must be found in step 1; DESIGN.md says none should.

## Not verified

- The main-window "before" is drawn from one demo image and the Console theme's token values, not captured.
- The Pretty captures are the checked-in ones from 2026-11-23. No new capture of the running app was taken. None exists under Quiet or after the Pretty-only change, because neither is built.
- The mockup page was not opened in a browser after the 2026-11-28 edit, so the three crops are computed, not seen.
- What the title-bar menu button holds after the change (accent, Source, Provider Session) is read from `ConsoleDisplay.swift` and is the target, not a tested result.
- The tray captures were not reviewed.
- Contrast of the proposed inks was not measured.
