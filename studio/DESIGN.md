# Mesh Studio design system

Recorded from the build: `src/style.css` (tokens and every component style), `src/board/*`, `src/layout.ts`,
`src/Feed.tsx`, `src/Inspector.tsx`, `src/main.tsx`. Where this file and the code differ, the code wins.

Mode: Operate. One screen, read by an engineer who runs many agents at once and returns to it between other work.

## World: the pass

A kitchen in prep. Agents are paper labels hung by a ring on steel rods; a message is a ticket that rides the rod from
the label that sent it to the label that receives it, hooks onto the loop under that label and hangs there until it
leaves. The retained messages are a till roll at the foot of the window. By day the ground is pale and the labels are
white; at night the steel and the labels go dark navy, and only the tickets stay white.

The first world (housings, cables and racks, 2026-11-27) was replaced on 2026-11-30: with 8 to 20 agents its cables
crossed, everything read as interleaved, and the React Flow canvas was more than half the script, spent to pan and zoom a
board that never needed either. The palette, the radii and the easing curve are those of alpertarhan.dev.

## The room

Document flow, one column, no pan, no zoom. The window is the room.

- **Bar** (sticky, 56px): brand mark; find (an agent or a message; Enter selects the best-named agent and scrolls to its
  label); the kind keys (All, Asks with the count awaiting a reply, Replies, Sends); the harness listbox; the status
  lamp and text ("Live · 8 agents", "
  Frozen · 3 new since", "Mesh offline"); Needs you, with a count; Key; Freeze; Close Studio.
  Below 900px the bar scrolls away with the page instead of eating a third of the window.
- **The pass** (48px, a 4px amber top edge when something waits): one chip per agent that needs someone, its reason and
  age: "Studio UI is waiting for a prompt · 1s", "Docs has 2 asks unanswered · 4m". A chip selects that agent.
- **Rails**: labels fill each rod from the left, 136px at the narrowest, 5px between labels, 24px between groups. Every
  agent that has reports leads a group with the agents that report to it and lead nobody; an agent that has reports of
  its own leads its own group and says whom it is under; agents with no lead and no reports close the line together.
  A group splits only when it is alone wider than the rod. The rods run 14px above the labels and 68px below them: a
  hanging ticket is 68px tall and hangs 9px up under its label. The top rod has 12px of room above it, because a ticket
  tilts as it rides.
- **Tape** (till roll): header 48px (title, count, the note, the height key); three heights, collapsed, normal (five rows
  of 44px) and tall (46% of the window). It stays at the foot of the window when the rails are short.
- **Tray**: 424px wide, over the tape at the lower right, at most 72% of the window high; a sheet across the foot on a
  phone. Closed by Escape and by its close button; Escape hands focus back to the tape row, else to what opened it.

## Label

White paper, 12px corners, a 1px edge that is the first ring of its shadow. One length of tag for the whole rod: every
label on a rod is as tall as the tallest among them, and no shorter than 112px, so a label with a name, a state and a
harness leaves room at the foot. A ring at the top left reaches over the rod; a wire loop at the bottom left is where
a ticket hooks on. Reading down:

1. **Name**, 15px at 600, two lines at most; 19px at 650 on a lead's own label.
2. **Stamp**, with a blip before the word: Busy (an amber blip in a 1px box) with its age in monospace ("48s", "4m",
   "1h 20m"); Idle (a hollow blip in a light box); Waiting (an amber box with dark print). **No signal**, a broken
   dashed blip and plain text, for an agent that is reachable but reports nothing; **Offline**, a grey blip, and the
   whole label at 55%.
3. **The line**: the task it declared, or amber with the reason when blocked or waiting.
4. **Under**: the lead it reports to ("under Release lead").
5. **Small print**: harness, model, the first tool in use and how many more ("codex · bash +2").
6. **Gauge**: context in use, a 2px blue line at the foot, amber from 80%.
7. **Queue**: messages waiting in its inbox, a blue bead strung on the rod at the label's right end; none, no bead.

Hover: the face of the label dips 2px on its ring; the pointer target does not move. A pointed tape row rims its two
labels in blue. Selected: a 2px blue outline 2px out. Filtered out (needs-you, harness, a pointed row): 45% opacity.

## Ticket

White paper, 68px tall, 320px wide, 10px corners, a ring at the top left through the label's loop. Line 1: the kind as
a dot (grey send, blue reply, amber ask), the sender, an arrow, the receiver, over a dotted rule. Line 2: the preview,
two lines at most. The stamp at the right, tilted, in capitals, says what the broker confirmed: Sent, Seen, Awaiting
reply, Replied. Seen and Replied print in blue; Awaiting reply prints in dark amber and outlines the ticket in amber.

On the move a ticket is a slim strip, 200 by 30px at 80%, that names only whom it is for ("→ Docs"): the ride itself
shows where it left. It rises from the sender's loop onto the rod, rides the rod tilted 5 degrees, turns down the rod's
right end to the receiver's rod when it must, drops onto the loop and opens to full size. What it says is printed in
0.32s as it lands, and the label dips on its ring.

Tickets under neighbouring labels fan out 148px apart, so each shows whom it is for, and slide aside when a new one
lands. The newest lies on top. At most 12 are on the rails at once.

## Palette

Navy ink on pale grounds, royal blue for what is live and chosen, amber only for what needs someone, red for errors.
Tokens on `:root`, day and night by `prefers-color-scheme` (the same screen is read at a desk by day and late at
night).

| Token | Day | Night | Role |
|---|---|---|---|
| `--ground` | #f7f9fc | #0e1727 | Ground |
| `--ground-2` | #eef3fa | #17233a | Hovered and selected tape rows |
| `--sheet` | #ffffff | #1a2942 | Labels, controls, tape, tray |
| `--navy` | #1c3a60 | #dfe8f6 | Rings, loops, the brand mark |
| `--ink` | #17314b | #e8eef8 | Text |
| `--ink-2` | #566583 | #a9b7ce | Secondary text, stamps |
| `--ink-3` | #8593aa | #718099 | Blips and glyphs only: text in it would fall under 4.5:1 |
| `--rule` | #d8e0ec | #273752 | Hairlines |
| `--edge` | #c3d0e3 | #344764 | Label and control edges |
| `--blue` | #315ccb | #7da2f4 | Live, selected, focus ring, queue beads, reply dots |
| `--blue-deep` | #24479f | #a3c0f8 | A selected tape route |
| `--blue-soft` | #e9effb | #1c2c4c | The active kind key |
| `--amber` | #e3a94f | #e3a94f | Needs you: the Waiting stamp, the pass's top edge and chips, asks |
| `--amber-ink` | #7a4a05 | #f2c979 | Amber text on paper |
| `--amber-soft` | #fbf3e2 | #3a2f16 | The needs-you button |
| `--danger` | #b4232a | #ffb4b0 | Errors |
| `--rod` | #cbd7e8 | #4a5f80 | The rods, with a light top and a dark bottom line |
| `--fresh` | #eff3fc | #213252 | A tape row new to the screen |

Elevation is declared once, as three shadows (`--lift-1` for labels and controls, `-2` on hover, `-3` for the tray),
whose first ring is the edge. Tickets are white with navy print in both hours. Body text meets 4.5:1 on its surface in
both hours; nothing is drawn in grey alone.

## Type

Geist and Geist Mono travel inside the binary (SIL Open Font License 1.1, `licenses/geist-OFL.txt`), in the latin and
latin-ext cuts only, so other scripts fall back to the system font. Nothing is fetched at runtime. 14px body, 13px
controls, tape rows and ticket lines, 12px stamps, state, age and small print, 15px names, 19px a lead's name, 22px
the tape's title and the tray's heading. Geist Mono for times, ids and commands only. Tracking no tighter than -0.02em.
Tabular numerals everywhere a number sits in a column.

## Motion

One law: 0.4s, `cubic-bezier(0.16, 1, 0.3, 1)`, from the state already on screen. The authored moment is the ride of a
ticket, 1.4s in all: a tenth lifting onto the rod, gliding until 72%, dropped by 84%, settled by the end. It hangs
20s, then fades in 0.4s. The first snapshot is history and rides nothing. Frozen or reconnecting, the clock stops:
tickets hold where they are and nothing new rides; Resume restarts it. Offline clears them. A row new to the tape is
tinted for 3s. The tray rises into place.

Under `prefers-reduced-motion` a ticket starts where it lands, nothing swings, and no transition runs.

## States

Empty and waiting states say what is known and what to do: "Mesh offline. … run agm daemon, and the board returns.",
"No agents yet.", "Tickets ride the rails with the first message.", "Nothing waits for you." An older daemon shows
that traffic needs a daemon from the current build. Errors sit in a red-tinted line under the bar and name the recovery.

## Keyboard and pointers

Every label, ticket at rest, tape row, pass chip and control is a button, and a ticket's button sits where the ticket
is seen. Arrow keys walk the tape rows; Escape closes the tray, the needs-you filter and the Key, each in turn. Focus is
a 2px blue ring 2px out. Text selection, the caret, scrollbars and accents take the palette. Nothing on screen moves its
own pointer target.
