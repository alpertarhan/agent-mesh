# Mesh Studio design system

Recorded from the build: `src/style.css` (tokens and every component style), `src/board/*`, `src/layout.ts`,
`src/useStudio.ts`, `src/Feed.tsx`, `src/Inspector.tsx`, `src/main.tsx`. Where this file and the code differ, the code wins.

## World and direction

The material comes from the repository's brand image, `docs/assets/header.png`: a navy field, aluminium housings with a
dark display window, black ribbed cables with metal ferrules, amber and cyan signals travelling the cables. The
composition comes from the first railway sketch: named stations, traffic travelling between them, the message board
below. Rails became cables.

The direction was pinned by the user (2026-11-27, no seed, no comp):

> "demiryolu tasarımı base alınarak demiryolu yerine sinir ağları gibi kabloya benzeyen şekilde daha profesyonelleştirilebilir ve daha immersive- interaktif hale getirilebilir. agent-mesh ile daha uyumlu bir tasarım çizgisine oturtulabilir."

That is: keep the railway composition, make the connections read like neural-network cabling, more professional, more
immersive and interactive, closer to agent-mesh. The brief is `.impeccable/brief-mesh-studio.md`.

## The room

The board is the room: it fills the window, and everything else floats over it on one grid. The rail (top, 48px), the tape
(the message feed, bottom) and the tray (the inspector, right) each keep a 12px margin from the window's edge, a 10px
radius, a hairline border and one soft shadow. The layout controls and the Key are a small floating group at the top
right under the rail, on the same margin. Nothing resizes the board: the tray opening changes nothing; only a change of the
window or of the tape's height refits it.

- **Console rail:** the brand; the search box; the switch bank (All, Asks with its count, Replies, Sends: latching keys,
  lit white while on); the harness selector (a real listbox: a button and a popup list, arrow keys, Home, End, Enter, Escape;
  it shows the badge and name of the chosen harness, "All harnesses" by default); the status lamp and text ("Live · 14 agents ·
  41 messages", "Frozen · n new since"); "N need you"; the Freeze latch; Close Studio. Fixed minimum widths, so nothing
  wraps at 1440. Below 900px the rail scrolls sideways.
- **Tape:** three heights, switched by one button: collapsed (header only), normal (header and three rows, the default)
  and tall (45% of the window).
- **Tray:** 360px, closed by Escape and by its close button.
- **Free rectangle:** the part of the window between the rail and layout controls above and the tape below (1416 x 604 at
  1440 x 900 with the tape normal; `.free` in the board measures it). Fit, label placement and the layouts' aspect
  all use it.
- **N need you:** the number of housings that need someone: a reported state of waiting, or a blocked task (`needsYou` in
  `model.ts`). A housing that is linked but reports nothing shows neither and is not counted. Pressing it dims every other
  housing and rims those in amber, and the camera brings them into the free rectangle (see Motion); Escape or a second press
  clears it. The asks button in the rail counts unanswered asks, a different thing.
- **The rack room:** the Harness layout is a room of racks, one frame per harness, each with a faceplate (see Layout). Cables
  that leave a rack arch outside the room, 14px past the racks above or below; Fit counts the cables' own extent (as in every layout), so none runs
  under the tape.
- **Amber asks:** an ask nobody has answered is amber at its receiver (the ring and its age on the cable) and in the feed
  ("awaiting reply"); a waiting housing and a blocked task are amber too. Nothing else on the board is amber.
- **The camera follows a choice:** selecting a housing or a message, or pressing need you, moves the view only as far as it must
  for the housings chosen to lie whole in the free rectangle (less the tray's 372px when it opens), at the current zoom and never
  below the Fit floor. Already whole and in view: nothing moves. Under reduced motion it jumps.
- **A feed row lights its route:** pointing at or focusing a row in the tape lights its cable (core in the signal colour, label
  in front) and rims both housings in white, steadily, with no motion. Leaving the row puts everything back.

## Palette

Dark only (`color-scheme: dark`). Tokens are CSS custom properties on `:root`.

| Token | Hex | Role |
|---|---|---|
| `--bg` | #112e3f | Top bar, brand ground |
| `--board` | #0c2230 | Board surface, body |
| `--panel` | #0f2836 | Feed and inspector |
| `--raised` | #15344a | Row and button hover |
| `--selected` | #1a4058 | Selected row (with a 1px white rim, so it differs from the hovered row, `--raised`) |
| `--rule` | #23465a | Hairlines between regions |
| `--ink` | #eaf1f2 | Text |
| `--dim` | #a6bcc6 | Secondary text, placeholders |
| `--amber` (`--ask`) | #ffb020 | Needs you: the ring of an unanswered ask, the waiting lamp, blocked, the context fuse from 80%, the need-you lamp |
| `--cyan` (`--reply`, `--send`) | #4fdcec | Traffic: the pulse in flight, cable heat, the send and reply lamps, the seen blip, the busy lamp |
| `--white` | #f4f7f2 | Power and selection: the link lamp, the live dot, the selection ring, the keyboard focus ring, text selection, the caret |
| `--steel` | #7d93a0 | The fuse at rest, a lamp that is off |

Three inks only. A kind is told apart by its written word, not its colour: ask, reply and send are all cyan in flight. Amber appears only where someone is needed.

Fixed neutrals outside the tokens: housing aluminium #dfe4e6 to #97a4aa, display window #0a1318, cable sheath #1c242b,
cable core #2b3942 (`--cable-busy` #6a8594 on a cable with 30 or more retained messages, linear from 2; #a9bac3 when attended, in the signal colour while a packet takes it), ferrule #cdd5d8, board dots #244f68, form controls #0d2433 with #2b546c borders. A cable that carried a message in the last 60s (`data-live`) draws its core 2px wide in the signal colour.
Notice bar is amber on dark brown (#ffd98a on #3a2a0c).

Signal colour is set per element through `--signal` (classes `.ask`, `.reply`, `.send`; all cyan). Colour never stands alone: a kind
is always written next to its dot. The Key names the parts of a housing; there is no legend row on the board.

## Typography

System stacks only; no external fonts or assets.

- `--sans`: ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, Helvetica Neue, Arial. Base 14px/1.45.
- `--mono`: ui-monospace, SF Mono, JetBrains Mono, Menlo, Consolas. Used only for times (feed, thread rows, inspector) and ids.
- `time` and `.count` use tabular numerals so columns hold still.
- Sizes in use: 12-14px body and data, 14px for everything drawn on the board (12px on screen at the Fit floor of 0.86), 16px agent name, state word and brand, 22px tray and board-note headings (weight 600,
  tracking -0.02em), 24px for the queue count on a housing. Nothing on screen is under 12px.

## Agent housing (`AgentNode`)

A 196 x 104 px case (`NODE_W` x `NODE_H`), radius 12, brushed metal with four screws drawn as a radial-gradient background, finished per harness (see Finish and badge). About 168 x 89 px on screen at the Fit zoom (0.86) with 14 agents. Three layers:

- **Body** (the aluminium). Top row: the name (16px, one line, ellipsis) and, at the right, the link lamp (7px, neutral white, never a signal colour): lit while the session is live or connected. Bottom row, engraved at 14px: the harness in small caps at the left (blank without one; the badge sits before it) and the model (`presence.model`, blank without one) at the right. Both shrink with an ellipsis. The queue number (24px; "queued" under it, 14px) sits at the right of the display, in light ink on the metal, and only when it is not zero: with none, the display takes the room. The number re-keys on change and ticks in from above.
- **Display** (what is happening now): near-black #0a1318 window, inset shadow, three lines.
  1. The hero: a 9px lamp, the state word at 16px, then its age (`state_since`, monospace 14px, tabular): "busy 12m". The word "unknown" and an absent age are left out; the role is in the tray. The word keeps its width and never truncates: the age gives way, and when it does not fit beside the word it is left out whole (its tooltip on the line still says it), never shown clipped. The queue number sits in a fixed 50px box, so a three-digit count (345) does not narrow the display. The lamp is cyan while busy (glow breathing), amber while waiting or while the task is blocked, steel when idle. Waiting and blocked also get a 1.5px amber rim inside the display.
  2. The task (`agm task`): its summary; for a blocked task, "blocked · " and what it waits for (`waiting_for`, else the summary) in amber. A waiting agent that reports why (`presence.waiting_for`) shows that reason in amber. The full text is the tooltip.
  3. The tools in use (`presence.active_tools`): plain names separated by middle dots, each with a small lit lamp.
  Empty lines stay empty; there is no filler. The context fuse (2px, along the bottom of the display) is the share of the window in use (`agm observe`), steel grey at rest, amber from 80%.
- **Finish and badge.** `data-harness` on the housing selects a finish: the metal takes a desaturated, mid-dark tint of the harness's brand colour, so the amber and cyan signals stay the loudest thing on the board, with name, engraving and queue in a light ink. shell, unknown and any harness without an entry get the bare brushed finish. No texture. An 18px badge (our own drawing for the harness, an `img` from the map in `board/Badges.tsx`, files in `board/badges/`, bundled by Vite, `aria-hidden`; ) sits before the engraved name. Every badge is an original drawing for Mesh Studio, with no vendor artwork; `board/badges/NOTICE.md` records that and the ownership of the harness names. The engraving is the short harness name, so Claude Code reads CLAUDE. Nothing here animates.
- **Jack and plug**: the cable's end seats 9px outside the case. Connection level shows on all three layers:
  - *mailbox only* (neither live nor connected): link lamp off, display off (blank glass), and the plug of every cable at that housing sits withdrawn 8px.
  - *linked* (live or connected, but no presence or stale presence): link lamp on, display shows one dim line, "no signal".
  - *observed* (fresh presence): link lamp and display on as above.
  The accessible name says the level: "no signal from its harness" or "not connected, messages queue up", else the state.
- Every name or task that truncates shows its whole text as a tooltip (housing name, engraving, model, task line, a rack's name, a feed row's route) and in the tray (name, task, model, and what a waiting agent waits for).
- Tooltips name the command behind each value: state (`agm list`), queue (`agm inbox`), context (`agm observe`), task (`agm task`). The inspector's CLI row gives the read-only command for what it shows: `agm inspect`, `agm show`, `agm track`, `agm wait -reply-to`, `agm history -with`.
- A housing plugs in (fade and scale from 0.9) when it appears, shrinks to 0.92 and lifts while it glides (`FLY` in `layout.ts`; it settles back on landing), lifts 2px on hover, takes a 3px white ring when selected, a 3px white outline on keyboard focus (Enter or Space selects it and opens its tray), an amber 3px rim in the need-you view, and fades to 0.38 opacity when dimmed.
- Every piece of housing text is 14px or more (the name 16px), so it stays at 12px or more on screen down to a Fit zoom of 0.86.
- React Flow needs handles; they are 1px invisible jacks. The visible jacks are the cable ferrules.

## Cable (`CableEdge`)

One cable per unordered pair of known agents that exchanged a message. It joins the two housings at jacks 9px outside
each case: left/right sides when the pair is more horizontal than vertical, top/bottom when |dy| > 1.15 |dx|. It leaves each
jack straight, then bows (bezier control length 110-280px, half the span); a cable whose jacks are closer than 140px is one straight line. Facing jacks are the default. When
another housing stands between the two, the cable bridges: over or under a horizontal run, left or right of a vertical
one, taking the side with fewer housings in the way (a tie goes toward the middle of the board), with control points
120-260px along the arch. A cable is dark at rest: it lights, 2.25px in the signal colour, only while a packet takes it
and for 2.2 s after the packet docks, so colour means something is happening now.

A cable is clickable but not a Tab stop (`tabIndex` -1, as are its labels): what it says is carried by the housing at each end, whose `aria-describedby` points to a visually hidden line such as "Talks to frontend (61 messages), Overseer (2 messages)." (none for an agent without cables). A cable that has focus lights its core in the signal colour; it has no focus outline.

Layers, bottom to top, all the same path:

1. **shadow** #04090c, 13px wide.
2. **sheath** #1c242b, 9px.
3. **ribs** #0b1014, 9px, dash 2 5: the ribbed jacket.
4. **core** #35424a, 1.5px: brightens to #a9bac3 on hover, focus-light (`hot`) and selection; 2.25px in the signal colour while a packet takes it and for 2.2 s after it docks (`data-lit`).
5. **hit** path, transparent, 26px: the click target.
6. **ferrule** at both ends: a #cdd5d8 metal sleeve (13 x 11, radius 2.5) and a dark collar, rotated to the cable's exit angle.

At rest the core is a little lighter the more messages are retained on the cable (the `--cable-busy` token: unchanged at 0-2, quiet but clearly lighter at 30 or more), never a signal colour; the focusable cable is named "Cable: A to B · 21 messages, newest 2 min ago · last was an ask" (accessible name and tooltip), which implies no direction or delivery. Housing labels riding a packet are not drawn while housings glide. Counts (asks, replies, sends) live in the inspector, not on the cable. A cable carries no arrowhead: direction is shown
only by a pulse in flight, and a line is never a delivery claim.

An unanswered ask waits at its receiver: a 22px amber ring just inside that jack, pulsing every 2.2 s, with the count
when more than one is owed (`agm wait`) and, beside it, how long the oldest has waited ("48s", "4m", "1h 20m"; monospace, tabular). It closes when the reply comes back.

Spawn lineage (Teams only; Flow and Harness draw no trace): for a pair joined by `agm spawn` that carries no cable yet, a faint dashed trace (#2f5569, 1.5px,
dash 2 8) joins parent and child under the cables. It shows who started whom and keeps a quiet mesh reading as a
network. It is not a message route: it takes no label, no pulse and no hit area.

### Cable label

The label is a printed sleeve strapped to its cable: a small dark pill (#07151d, 8px radius, border tinted with the
latest message's signal) with a dot and the latest message's preview, one line, ellipsis. At most three rest on the
board, the newest messages first, for 20 s after each reached Studio; then they fade (320 ms). While a packet rides the
cable its label travels with it instead. A sleeve is placed on the first free stretch of its cable, middle first, then
outward, and shrinks through 230 and 210px (about 24 characters) before it gives up: a sleeve is never squeezed narrower, since the feed carries the preview. It never covers a housing, another sleeve, the ring of an unanswered ask with its age, or a label riding a packet (sampled along its cable). The
cable of a hovered or selected agent, cable or message always shows its label, in front and opened to 330px. Labels
render above the housings. A resting label is accepted only where its whole rectangle lies inside the free rectangle with 8px to spare (in flow coordinates, re-placed when the camera comes to rest); if no width fits it is not shown, while a pointed-at or selected label keeps its fallback. Below zoom 0.5 labels hide so a far view reads as wiring only. Dimmed cables drop their
label to 0.22.

## THE PULSE

The signature. When a message reaches Studio after the first snapshot and is under 15 s old, a packet leaves the sender,
travels the cable and docks at the receiver.

- Parts: a bright pip (4.5px, white fill, signal stroke) with a 12px halo at 0.45 opacity; a tail (8px, signal colour, up
  to 130px or 45% of the cable) that fades to 40% by the end; a rounded rider label with the preview (46 characters max)
  that travels offset 14px from the cable; a dock ring at the receiver (r 9, expands to 2.8x over 1s, starts after the travel).
- Timing: `TRAVEL_MS = 1400`, smoothstep easing, driven by one `requestAnimationFrame` loop per cable that exists only while
  that cable has packets. Once docked, the pip, tail and rider fade out over 400ms (`FADE_MS`) instead of vanishing; the dock ring finishes by itself, and a pulse is removed after the travel plus 1.1 s.
- The feed waits: a live update reaches the screen (feed row, queue count, status counts) once `TRAVEL_MS` has passed, so
  the row appears as the pulse docks. A new row is lit for about 3.5 s.
- The first snapshot is retained history and spawns no pulse. Nothing travels while frozen or offline.
- Reduced motion: no travel and no delay. Pulses are placed at the receiver and the feed updates at once.

## Focus and dim

Hovering or selecting an agent, a cable or a message names a set of agents (the agent; both ends of the cable; sender and
receiver of the message). Housings outside the set fade to 0.38. Cables touching the set are `hot` (core lit); others drop
to 0.2. The search box dims housings that match neither by name, id nor message preview; the kind filter dims cables with no
message of that kind. The harness selector dims every housing of another harness and filters the feed to the messages with
an end in that harness; the choice is not remembered. "N need you" dims every housing that does not need someone and rims the
rest in amber. One mechanism does all of it. Hover wins over selection while the pointer is on an element.

## Motion

- **Thesis:** motion is evidence. Nothing moves unless a message travels, an agent changes state, the user points at
  something or the layout changes. There is no ambient traffic and no fake signal.
- **THE PULSE** is the authored moment (1.4 s travel). The cable lights ahead of its packet and cools 2.2 s after the
  packet docks. A message picked in the feed replays as a quieter ghost along its cable. The rider label follows its cable (it
  is placed by the same transform every frame).
- **Continuity:** housings glide for 640 ms when the layout changes; the viewport refits, and the camera follows a choice, over the same
  time. A resize of the window or a change of the tape's height refits in 250 ms. A label lands on its cable in 320 ms and fades in 320 ms.
- **Feedback:** focus on hover and selection 150-300 ms; the queue count ticks in from above; the lamp's glow breathes
  while the agent works and while it waits; an unanswered ask's ring pulses every 2.2 s; a receiver that confirms seeing
  a message blinks its screen once (900 ms); a feed row rises in as it lands (220 ms). Routine transitions use
  `--ease-out` cubic-bezier(0.16, 1, 0.3, 1).
- **The first snapshot is history:** no pulse, no seen blink, no fresh tint on a row.
- **Budget:** one frame loop per cable, only while packets travel on it; one loop per glide. CSS loops run only on small
  elements (the lamp's glow layer, the waiting ring) and never repaint a housing.
- `prefers-reduced-motion: reduce`: glides and refits jump, pulses are placed at their end, the loops stop (the rule that
  stops the lamp's breathing is as specific as the one that starts it, and comes after it), CSS transitions collapse to
  0.01ms; colour and state changes remain.

## Layout (`layout.ts`, `MeshBoard`)

Three presets, chosen top right and remembered. All are deterministic and depend only on ids, links and lineage, never
on arrival order. Columns are 328px apart (NODE_W + 132) and rows 154px (NODE_H + 58) before spacing. Flow and Teams aim for
the shape of the free rectangle: a bounding box about 2.1 to 1 (`ASPECT`).

- **Flow** (default): agents are listed breadth-first from the busiest, partners sorted by degree, and dealt into
  columns from the middle out (middle, right, left, further right...). Every column count, and every row length for the agents
  below, is tried; the one whose box is nearest 2.1 to 1 once spaced out wins, so 14 agents take 4 columns of 4 and 8 take 3.
  The busiest agent sits in the middle of the middle column; later columns order their agents by the rows of their partners.
  Agents with no traffic fill free cells of the grid, then sit in rows of at most six below; an incomplete last row is centred on the cluster, as in type setting (14 agents: 4, 4, 4, then 2 under the middle columns). Spacing out moves rows apart
  (up to 1.5x) when the box is too wide, or columns (up to 1.3x) when it is too tall, never beyond what the free rectangle
  holds at the Fit floor. Swaps that shorten the cables come last.
- **Teams:** who started whom (`agm spawn`). Parents sit above the agents they spawned, children ordered by id, roots by
  subtree size. Agents with neither parent nor child on the board go to the rows block, ordered so that agents that
  talk to each other sit side by side; its row length is chosen like Flow's. A wide spawn tree is not wrapped: it can be wider
  than the window and pans.
- **Harness (the rack room):** one rack per harness, largest first, a column of at most three housings and more columns for a longer group, racks wrapped into rows to fill the free rectangle (the plan counts the 19px a cable arches past the room). Within a column agents that talk to each other sit together. Each rack is a frame under the cables and an engraved faceplate over them: badge, the harness, "n agents", and three counts: busy (cyan), waiting (amber) and **not reporting** (connected without a fresh report, or not connected; the housing's display says "no signal" for the same fact). A count of none is dimmed. Frames and faceplates take no pointer or focus and cannot be dragged; they count as board content for Fit. Cables between neighbours meet through the gap; every other cable leaves by a side jack and arches outside the room.
- **Gliding:** when the layout changes (a preset switch, an agent starts or stops carrying traffic, Arrange), housings
  nobody has dragged glide to their place over 640 ms (`GLIDE_MS`); the cables follow every frame because the
  positions are animated in state. Dragged housings keep their place. Each housing has its own lane and start (`glidePlan`):
  it arcs away from the middle of the board, one trip takes 30% of the glide, and the housings with the longest way to go start
  first. Starts and arcs are searched, in a few fixed orders, so that at most two pairs of housings overlap at once, counted at
  the flying size (0.92). Measured on 14 agents: 1 pair from Flow to Teams and 2 from Flow to Harness, in six runs of six,
  and 0 under reduced motion, where housings jump straight to the end.
- **Saved positions:** a drag is stored in `localStorage` (`studio.positions.<preset>`) per agent id; the chosen preset is
  `studio.preset`.
- **Long cables:** a bridging cable whose ends are three or more columns apart (a horizontal run with a housing in the way) arches clear of the whole cluster, above or below it (24px past the nearest row at its peak), instead of passing between rows. Teams does not space its rows to the full height of the free rectangle once there are cables, so those arches fit (about 116px more at Fit's floor). A cable shorter than 140px between its jacks is straight.
- **Fit** frames the union of the housings, the racks and every drawn cable (the bounds of its path, one rule for all three layouts) in the free rectangle (see The room): zoom from 0.86 to 1.25. A cluster that is larger at 0.86
  keeps that zoom, is centred and the board pans. The board keeps fitting on resize until the user pans or zooms; a change of the
  tape's height always refits. The tray never refits it. **Arrange** clears the saved positions of the current preset and returns to it.
- The layout switch, Fit, Arrange and the Key button sit top right under the rail as one floating group. The Key's "?" opens a
  key under them: one housing drawn with the real parts (body, name, harness engraving, model tag, display, lamp, state and age, task line, tool line, fuse, queue number, jack and plug, the amber ring, a short cable), each marked by a numbered dot on the specimen (drawn at 1.5x) and named in a two-column list beside it by the same number and one sentence. It is a dialog without an overlay: focus moves into it, Escape or a click outside closes it (and only it) and returns focus to the button, and cable labels are hidden while it is open.
- The layout controls, Freeze and the Key are hidden while the mesh has no agents.

## Keyboard order

A "Skip to messages" link is the first stop of the page: invisible until focused, then drawn in the rail's style, and it moves focus to the feed's stop. Tab then visits the rail (search, the message kinds, the harness selector, need you, Freeze, Close Studio), the housings, the layout controls (Flow, Teams, Harness, Fit, Arrange), the Key's "?" button and the tape. Enter or Space on a housing selects it and opens its tray; Escape closes the tray (and clears the need-you view). Focus rings are white, never amber.

## Feed (the tape)

Docked at the bottom, newest first, in three heights (collapsed, normal, tall) switched by the button at its right. A row rises in (220 ms) when its pulse docks. Row columns: time (mono), route, kind with dot, preview
(200 code points, one line), delivery state (replied in cyan, awaiting reply in amber, seen in quiet text, unseen as a muted en dash named "unseen"). The count reads "n" or
"n of total" when filtered. The harness selector, the search and the kind keys filter it, and so does "Show conversation" on a message: a chip in the header ("A and B") shows that only the messages between the pair, both ways, are listed; its X clears it. The rows are one Tab stop (roving tabindex): Tab lands on the selected row, else the first; ArrowUp and ArrowDown move between rows, Home and End jump to the ends, Enter and Space select; new rows never take focus. Selecting a row selects the message everywhere. On narrow screens (<= 900px) it starts collapsed and
drops the kind and state columns. Offline it says no mesh is running on this socket and names `agm daemon`; with no agents it says "No agents yet."

## Inspector (the tray)

A 360px tray over the right side of the board, between the layout controls and the tape (a sheet at 48% height on narrow screens), closed with the X or Escape; Escape returns focus to the selected feed row, or to the element that had focus before it opened. It floats: the board does not resize or refit. Three modes:

- **Message:** kind in signal colour, route, sent time, the full text (`pre-wrap`), delivery and reply facts, "Show conversation", the CLI commands and the thread
  list. The full text is fetched when the message is selected; until then the preview shows. Attachments show as a count, never paths.
- **Agent:** name, id and harness, state with its age, the reason when its task is blocked, queue, role, task, parent, model, context use, the CLI command and its recent messages.
- **Cable:** the pair, counts of asks, replies and sends, last time, the CLI command and the retained messages along it.

The CLI commands stand one per row, full width, each in monospace on one line; a long one scrolls sideways and is never split.

## States

- **Connecting / reconnecting:** the status lamp is steel; the board note says what it is reading. Reconnect backs off 1 s to 5 s.
- **Offline:** "Mesh offline", steel lamp; the board and the tape say no mesh is running on this socket and that `agm daemon` starts one. Studio never starts a daemon.
- **No agents:** a note says agents appear when they register; Freeze, the layout controls and the Key are hidden.
- **Older daemon:** sessions only, with a hint in the board that traffic needs a restarted daemon.
- **No cables yet:** hint "Cables appear with the first message."
- **Frozen:** the Freeze latch is lit and the status reads "Frozen · n new since". Pressing it again resumes.
- **Expired link or closed:** a plain private-view or "Studio closed" page.
- Empty messages: "No message matches." or a sentence naming why there are none.

## Browser surfaces

Text selection is white with dark text; the caret and focus ring (2px, offset 2px) are white; scrollbars are thin with a
#2f566b thumb. The React Flow credit (its licence asks for it) is a quiet 12px link in the tape header, left of the height button; it is not drawn in the canvas.

## Not canonized

- The chip in the tape header and the "no message" hints use pill shapes (radius 999) only for transient chips; panels and controls use 8px.
- In a narrow gap a label stops at 210px or is not shown, and is shown whole only when it is pointed at. Bridges arch high over
  the top row on a busy board. This is a known limit, not a rule.
