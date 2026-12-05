# Mesh Studio

## Platform
web

## Job
Watch a mesh of 8-45 coding agents exchange messages, live, without asking each agent. Studio is one screen: agents as
figures standing on their team's shelf, messages as paper planes that land as notes under the receiver, the retained
messages as a tape below, and a tray for the selection. It observes; it never impersonates, sends, binds, starts or wakes anything.

## Confirmed by the user
- The first look is the live flow: ask, reply and send as it happens on the board.
- A short preview (200 code points) on the board and in the feed; the full text only for the selected message.
- Sized for 8 to 45 agents.
- Interface in English.
- No external assets at runtime. Geist and Geist Mono ship inside the binary (OFL 1.1); other scripts use the system font.
- Visual direction: see DESIGN.md.
- Asked after the first live look (2026-11-27): wiring that does not read as interleaved, layout presets, more life in
  messaging and smooth transitions, and a board that agrees with the agm commands.
- Asked after the first critique (2026-11-28): an attention layer, a board that fills its width, readable cables, quieter row states, and focus returning to the row.
- Asked on 2026-11-30: a clearer and more animated board, something more definite than the React Flow canvas (3D was one
  idea, not a requirement), fast and light on resources. The answer is the rails and tickets of DESIGN.md.
- Asked on 2026-11-30, after the first rails: a less prototype-like board, more life in the ride of a message, the colours
  of alpertarhan.dev and a Geist-like typeface, still light on resources.
- Asked on 2026-11-30, after the rails at 45 agents: an immersive picture of harnesses and agents that stays readable at
  that size and agrees with agm. The answer is the crew shelf of DESIGN.md; plain DOM and SVG, no canvas library.
- Asked on 2026-11-30, after the shelf: figures that resemble each harness's brand. Each is drawn in the brand's colours
  with a head and a chest mark that recall it; no logo file is shipped.
- Asked on 2026-11-30, after the brand-coloured figures: a more interactive board. All of it is in the browser: shelves
  arranged by team, by the tree of who leads whom, by state or by harness, with a line on the plank from a lead to its reports, crews folded, agents pinned, a card over a pointed figure, terminal commands with
  a copy key, marks for what waits unmarked (a clock, a pulsing gauge, an amber tape row), a followed thread, and a strip
  for what arrived while the tab was hidden.

## Behaviour that is product truth
- **Live, not polled.** The browser holds an event stream from the Studio host; the host watches the broker. There is no
  browser polling or refresh interval.
- **A message reaches the tape when its note lands.** The board flies a paper plane from the sender to the receiver (about
  1.4s); the tape row, queue counts and totals update when it lands. The first snapshot is history and flies nothing.
- **Freeze and resume.** Freeze holds the display, notes included; Resume shows how many messages arrived meanwhile. Freezing does not stop delivery.
- **Full text on demand.** Only the selected message's full text is fetched; it never includes attachment paths (attachments show as a count).
- **Older daemon.** Studio needs `studio_watch` (v0.8.0 and later). An older daemon shows its sessions once, with a hint that traffic needs a daemon from the current build, and the board does not update.
- **Offline.** If no daemon is running Studio says so and never starts one; it returns when the mesh does.
- **The reader's arrangement is the reader's own.** The arrangement keys, the pins and the folds live in the browser's
  local storage; nothing about them is told to the daemon or the host.
- **Away.** While its tab is hidden Studio keeps counting: the rows that reach the tape and the agents that come to
  need someone are told on return, after two minutes or more, until dismissed.
- **It still sends nothing.** The tray's commands are text to copy and run by the user; Studio never runs them.

## Trust and constraints
Never infer delivery from movement, activity or parentage. Delivery is what the broker confirmed: a reply, or a seen mark.
Absent host evidence is unknown. A traffic snapshot is bounded local metadata (the daemon retains the newest 200
messages), not an audit or transcript. No fonts or other assets fetched at runtime, no telemetry, no background recorder. Closing Studio must not kill
agents. The board can be used by keyboard and without animation (`prefers-reduced-motion`).

## Stack
Same Go distribution, separate local process; embedded Vite/React/TypeScript frontend with no graph or canvas library: the
figures, shelves and notes are plain DOM and SVG.
