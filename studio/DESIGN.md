# Mesh Studio design system

Recorded from the build: `src/style.css` (tokens and every component style), `src/board/*`, `src/layout.ts`,
`src/Feed.tsx`, `src/Inspector.tsx`, `src/main.tsx`. Where this file and the code differ, the code wins.

Mode: Operate. One screen, read by an engineer who runs many agents at once and returns to it between other work.

## World: the crew shelf

A workshop shelf. Every agent is a small figure standing on its team's shelf, on a plank in the colour of the team's
lead, with its name hanging on the plank's front. A message is a paper plane that leaves the sender and lands as a note
under the receiver's feet. The retained messages are a roll of tape at the foot of the window. By day the ground is
pale and the nameplates are white; at night the shelves and the nameplates go dark navy, and only the notes stay white.

The first world (housings, cables and racks, 2026-11-27) was replaced on 2026-11-30: with 8 to 20 agents its cables
crossed, everything read as interleaved, and the React Flow canvas was more than half the script, spent to pan and zoom a
board that never needed either. The second (labels on rails and riding tickets, 2026-11-30) read as a rail timetable at
45 agents: each label shrank to 92px and hid its state in a stamp, and the board looked like a form. The palette, the
radii and the easing curve are those of alpertarhan.dev.

## The room

Document flow, one column, no pan, no zoom. The window is the room: its height is shared between the shelves and the
tape, and each scrolls inside itself. Below 900px the page scrolls again.

- **Bar** (sticky, 56px, one row from 1260px): brand mark; find (an agent or a message; Enter selects the best-named
  agent and scrolls to its figure); the kind keys (All, Asks with the count awaiting a reply, Replies, Sends); the
  harness listbox; the status lamp and text ("Live · 8 agents", "Frozen · 3 new since", "Mesh offline"); Needs you,
  with a count; Key; Freeze; Close Studio. Below 900px the bar scrolls away with the page instead of eating a third of
  the window.
- **The pass** (44px, a 4px amber top edge when something waits): one line, one chip per agent that needs someone, its
  reason and age: "Studio UI is waiting for a prompt · 1s", "Docs has 2 asks unanswered · 4m". What does not fit
  sits behind a count ("+18 more") that opens the rest; a chip selects that agent. At the line's right end the
  arrangement keys: Team, Tree, State, Harness. By tree a lead stands with all that hang under it, depth first
    (`agm list -tree`); in Team and Tree a line on the plank runs from a lead to each under it, dotted to a spawned
    one, where both stand on the same shelf. By state the crews are Waiting (whose plank is amber), Busy, Idle, No signal
  and Offline; by harness the fullest crews come first, then alphabetically. On a phone the keys take a line of their own.
- **Away strip** (40px, under the bar, only when there is something to tell): back at a tab that was hidden for two
  minutes or more, "Away 47m · 2 messages arrived · 1 agent came to need you", a chip for each agent that came to
  need someone, Newest message, and a dismiss key. Quick switches stay silent.
- **Shelves**: figures fill each shelf from the left, 92px at the narrowest, 4px between figures, 28px between crews.
  Every agent that has reports leads a crew with the agents that report to it and lead nobody; an agent that has
  reports of its own leads its own crew and says whom it is under; agents with no lead and no reports close the line
  together. A crew splits only when it is alone wider than the shelf, and its lead stands only on the first piece.
  A crew named by a caption instead of a lead keeps 64px for it at its left end, a tab on the plank's front edge; a
  caption takes the place of part of a figure when the crew is cut. Pinned agents stand in a crew named Pinned at the
  front, whatever the arrangement. A crew of two or more folds behind its lead (else its first agent) and shows "+3" at
  the plank's right end; the key shows when the crew is pointed at or keyboarded into, always on a touch screen. The
  arrangement, the pins and the folds are the reader's own, kept in the browser. Every figure on a shelf is as wide as
  the others, 180px at most, so a small crew alone on a shelf leaves the rest of it empty.
  One shelf is 160px: 8px of room, a figure 50px tall (56px for a lead), a plank 7px thick, a nameplate 43px, and
  50px below it where a note hangs.
- **Tape** (till roll): header 48px (title, count, the note, the height key); rows of 44px. A thread followed from
  the tray takes the note's place in the header: Following, the pair, the count, the newest row (click opens it) and
  Stop following; a new message in the thread lights the line again. An ask nobody has answered for ten minutes or more
  is taped on amber. Three heights: collapsed,
  the heading alone; normal, which fills what the room leaves, from the heading and one row up to five; tall, 46% of
  the window. Spare room is shared equally between the room and the tape; short of room, the room keeps its shelves
  and the tape its heading and one row, then each scrolls inside itself.
- **Tray**: 424px wide, 24px from the right and bottom edges, at most 72% of the window high; a sheet across the foot on
  a phone. Closed by Escape and by its close button; Escape hands focus back to the tape row, else to what opened it.
  Under the facts, the commands that do the same in a terminal, each with a Copy key: for an agent `agm inspect` and
  `agm send <id> '<message>'`; for a message `agm show`, `agm track`, and for an unanswered ask `agm reply` and
  `agm wait -reply-to`. Studio copies the text and sends nothing itself. Beside them the quiet keys: Pin to the front
  shelf, Follow this thread, Show conversation.
## Figure

Each agent is a small figure, 48 by 50px, standing on the plank; a lead is 54 by 56px and carries a pennant. It is drawn
in the colours of its harness's brand, with a head and a chest mark that recall it. Each is an original drawing made
here; no logo file is shipped.

- **Claude Code**: Crunchy orange, two eye stalks and claws, the sunburst on a book-cloth ivory chest.
- **Codex**: near black, a square head, the knot in white on the blue of its icon.
- **pi**: its pixel pi, block by block: a coral head on a blue body with yellow limbs; the same three blocks on the
  chest.
- **oh-my-pi**: the pixel figure in a magenta to periwinkle gradient, on dark plum.
- **OpenCode**: black, a screen for a face in a white bezel with a grey bar, its framed window on the chest.
- **Crush**: a violet body with mint limbs under a pink pixel heart with a face; a mint lightning bolt on the chest.
- **Grok Build**: black and white, a white X on the chest.
- **Muse Code**: Meta blue, an infinity loop in white on a slate chest.
- **Droid**: black, a helmet for a head with two antennae, a seven-petal pinwheel in off-white.
- **Antigravity**: white with a thin edge, under an arch in blue, green, yellow and red; the same arch on the chest.
- **Any other harness**: grey-blue with a prompt mark.

How it stands is how it is. **Busy**: at a laptop, arms forward, three thoughts rising. **Idle**: arms down, blinking.
**Waiting**: one arm raised. **No signal**: standing as idle, though it has said nothing. **Offline**: an outline of
itself only, in grey, with z's above it, and its name stays. A figure near black keeps a thin lit edge at night.

The nameplate hangs over the front of the plank. Reading down:

1. **Name**, 12px at 600, two lines at most, broken at its hyphens; 650 on a lead.
2. **The line**: the task it declared, or amber with what it waits for, or why it is blocked, and for how long.
3. **Gauge**: context in use, a 2px hairline at the foot, blue, amber and pulsing from 80%.
4. **Queue**: mail waiting in its inbox, a blue bead at the top right, 99 at most.
5. **Clock**: idle with a task on its plate for twenty minutes or more, a small clock at the top left: it may be
   finished without saying so.

The figure's label says all of it in words for a screen reader: name, id, state, harness, model, whom it is under, tools
in use, context, the agm command that tells the same, and the clock's reason.

**The card** (272px wide) rises 160ms after the pointer comes to a figure and leaves with it; it stands aside while
the tray is open and never holds the pointer. Name; the state and for how long; id, harness, model, inbox, context and
tools on one line; the task; the newest three tape rows the agent is in, each with its time, from or to whom, and the
preview; "Enter opens the tray". It stands under the nameplate, centred on the figure and kept inside the window, or
over the figure when the window ends below. It goes by the figure's place on screen, so it follows a walking figure.

What waits for the user steps out of the line: a tenth larger, 4px up, with a drop shadow and an amber "!" at its head.
Hover: the figure rises 3px; the pointer target does not move. A pointed tape row rims its two nameplates in blue.
Selected: a blue ring on the plank under the figure, and a 2px blue outline on its nameplate. Filtered out (needs-you,
harness, a pointed row): 42% opacity.
## Note

White paper, 46px tall, 6px corners, held to the wall by a strip of masking tape 54 by 12px; as wide as its receiver's
place, never under 260px nor over 300px. Line 1: the kind as a dot (grey send, blue reply, amber ask), the sender's
name (12px at 600), and at the right the word in capitals (10px at 700) saying what the broker confirmed: Sent, Seen,
Awaiting reply, Replied. Lines 2 and 3: the preview, 200 code points at most. Seen and Replied print in blue on blue
tape; Awaiting reply in dark amber on amber tape, with an amber edge. The name on a note is the sender's: the figure
above it is whom it is for.

On the move it is a paper plane, 18 by 12px. It leaves the sender's head, arcs over the shelf and comes down on the
tape of the note it becomes: 1.4s, fourteen points of one curve, each with the plane's heading. The paper unfolds from
its tape in 0.3s, and the receiver hops once.

A note sits centred under its receiver and inside the board. Notes are placed newest first, and one that would lie
under a newer note at a neighbour is not placed: nothing overlaps, so every note can be read whole. At most 12 hang
at once.
## Palette

Navy ink on pale grounds, royal blue for what is live and chosen, amber only for what needs someone, red for errors.
Tokens on `:root`, day and night by `prefers-color-scheme` (the same screen is read at a desk by day and late at
night).

| Token | Day | Night | Role |
|---|---|---|---|
| `--ground` | #f7f9fc | #0e1727 | Ground |
| `--ground-2` | #eef3fa | #17233a | Hovered and selected tape rows |
| `--sheet` | #ffffff | #1a2942 | Nameplates, controls, tape, tray |
| `--navy` | #1c3a60 | #dfe8f6 | A lead's pennant, the brand mark |
| `--ink` | #17314b | #e8eef8 | Text |
| `--ink-2` | #566583 | #a9b7ce | Secondary text |
| `--ink-3` | #8593aa | #718099 | Blips and glyphs only: text in it would fall under 4.5:1 |
| `--rule` | #d8e0ec | #273752 | Hairlines |
| `--edge` | #c3d0e3 | #344764 | Nameplate and control edges, a dark kit's edge at night |
| `--blue` | #315ccb | #7da2f4 | Live, selected, focus ring, queue beads, reply dots |
| `--blue-deep` | #24479f | #a3c0f8 | A selected tape route |
| `--blue-soft` | #e9effb | #1c2c4c | The active kind key |
| `--amber` | #e3a94f | #e3a94f | Needs you: the waiting figure's mark and line, the pass's top edge and chips, asks |
| `--amber-ink` | #7a4a05 | #f2c979 | Amber text on paper |
| `--amber-soft` | #fbf3e2 | #3a2f16 | The needs-you button |
| `--danger` | #b4232a | #ffb4b0 | Errors |
| `--plank` | #cbd7e8 | #4a5f80 | A plain plank, with a light top and a dark bottom line; a crew's plank is mixed with its lead's colour |
| `--fresh` | #eff3fc | #213252 | A tape row new to the screen |

Elevation is declared once, as three shadows (`--lift-1` for nameplates and controls, `-2` on hover, `-3` for the tray),
whose first ring is the edge. Notes are white with navy print in both hours. Body text meets 4.5:1 on its surface in
both hours; nothing is drawn in grey alone.

## Type

Geist and Geist Mono travel inside the binary (SIL Open Font License 1.1, `licenses/geist-OFL.txt`), in the latin and
latin-ext cuts only, so other scripts fall back to the system font. Nothing is fetched at runtime. 14px body, 13px
controls and tape rows, 12px names and a note's sender, 11.5px a nameplate's line and a note's preview, 10px a
note's word, 22px the tape's title and the tray's heading. Geist Mono for times, ids and commands only. Tracking no tighter than -0.02em.
Tabular numerals everywhere a number sits in a column.

## Motion

One law: 0.4s, `cubic-bezier(0.16, 1, 0.3, 1)`, from the state already on screen. The authored moment is the flight of
a note, 1.4s in all. It hangs 20s, then fades in 0.32s. The first snapshot is history and flies nothing. Frozen or
reconnecting, the clock stops: notes hold where they are and nothing new flies; Resume restarts it. Offline empties
the air. A row new to the tape is tinted for 3s. The tray rises into place.

The room is alive at rest, in CSS on transforms only: a figure blinks every 6.4s, each out of step with its neighbours
(the id decides when); a busy figure bobs 0.7px every 1.7s and its three thoughts rise in turn; the amber mark of
what waits bounces 3px every 1.4s.

A figure that changes place walks there from where it stood, 0.46s, by its place before and after, so a re-arranged
shelf glides instead of jumping. A gauge near full pulses every 1.6s. The card and the away strip fade up in 160ms; a
followed thread's line lights for 1.2s at each new message.

Under `prefers-reduced-motion` a note starts where it lands, nobody walks, blinks, bobs, bounces or pulses, and no
transition runs.
## States

Empty and waiting states say what is known and what to do: "Mesh offline. … run agm daemon, and the board returns.",
"No agents yet.", "Notes fly with the first message.", "Nothing waits for you." An older daemon shows
that traffic needs a daemon from the current build. Errors sit in a red-tinted line under the bar and name the recovery.

## Keyboard and pointers

Every figure, note at rest, tape row, pass chip and control is a button, and a note's button sits where the note is
seen. Tab lands on one figure; the arrow keys walk its shelf and step between shelves, Home and End go to the first
and the last; Enter opens the tray. A crew's fold key is a button at the plank's right end. Arrow keys walk the tape
rows; Escape closes the tray, the needs-you filter and the Key, each in turn. Focus is
a 2px blue ring 2px out. Text selection, the caret, scrollbars and accents take the palette. Nothing on screen moves its
own pointer target.
