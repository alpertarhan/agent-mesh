# Mesh Studio design system

Recorded from the build: `src/style.css` (tokens and every component style), `src/board/*`, `src/layout.ts`,
`src/Feed.tsx`, `src/Inspector.tsx`, `src/main.tsx`. Where this file and the code differ, the code wins.

Mode: Operate. One screen, read by a engineer who runs many agents at once and returns to it between other work.

## World: the pass

A kitchen in prep. Agents are paper labels hung by a ring on steel rods; a message is a ticket that rides the rod from
the label that sent it to the label that receives it, drops onto that label's hook and hangs there until it leaves. The
retained messages are a till roll at the foot of the window. By day the ground is warm paper; at night the steel goes
dark, the labels go dark with it, and only the tickets stay white.

The first world (housings, cables and racks, 2026-11-27) was replaced on 2026-11-30: with 8 to 20 agents its cables
crossed, everything read as interleaved, and the React Flow canvas was more than half the script, spent to pan and zoom a
board that never needed either.

## The room

Document flow, one column, no pan, no zoom. The window is the room.

- **Bar** (sticky, 56px): brand mark; find (an agent or a message; Enter selects the best-named agent and scrolls to its
  label); the kind keys (All, Asks with the count awaiting a reply, Replies, Sends); the harness listbox; the status
  lamp and text ("Live · 8 agents", "Frozen · 3 new since", "Mesh offline"); "N needs you"; Key; Freeze; Close Studio.
  Below 900px the bar scrolls away with the page instead of eating a third of the window.
- **The pass** (48px, amber top edge when something waits): one line per agent that needs someone, its reason and age:
  "Studio UI is waiting for a prompt · 1s", "Compiler has 2 asks unanswered · 4m". A button selects that agent.
- **Rails**: labels fill each rod from the left, 136px at the narrowest, 5px between labels, 24px between groups. Every
  agent that has reports leads a group with the agents that report to it and lead nobody; an agent that has reports of
  its own leads its own group and says whom it is under; agents with no lead and no reports close the line together.
  A group splits only when it is alone wider than the rod. The rods run 14px above the labels and 44px below them: a
  hanging ticket is 50px tall and sits 10px up under its label.
- **Tape** (till roll): header 46px (title, count, pair chip, the note, the height key); three heights, collapsed,
  normal (five rows of 45px), tall (46% of the window). It stays at the foot of the window when the rails are short.
- **Tray**: 420px wide, over the tape at the lower right, at most 72% of the window high; a sheet across the foot on a
  phone. Closed by Escape and by its close button; Escape hands focus back to the tape row, else to what opened it.

## Label

124px tall, 1px rule, 3px corners, a ring at the top left that reaches over the rod. Reading down:

1. **Name**, 14px at 650, two lines at most (22px for a lead's own label).
2. **Stamp**: Busy, Idle or Waiting, 12px caps in a 1px box; Waiting is an amber stamp with dark print. **No signal**
   (dashed box) for an agent that is reachable but reports nothing; **Offline** greys the whole label.
3. **Age** of that state in monospace ("48s", "4m", "1h 20m").
4. **The line**: the task it declared, or amber with the reason when blocked or waiting.
5. **Small print**: harness, model, the first tool in use and how many more ("codex · bash +2"); "under Release lead".
6. **Gauge**: context in use, a 2px ink line, red from 80%.
7. **Queue**: messages waiting in its inbox, a red number top right; none, no number.

Hover: the label swings 2px down on its ring; the pointer target does not move. A pointed tape row rims its two labels.
Selected: a 3px inset ink outline. Filtered out (needs-you, harness, a pointed row): 38% opacity.

## Ticket

White, 50px, up to 336px wide, a ring top left. Line 1: sender, arrow, receiver, the kind in caps (ask in red). Line 2:
the preview. The stamp at the right says what the broker confirmed: Sent, Seen, Awaiting reply, Replied; it lands with
one 0.4 s stamp motion and replays when the word changes. An ask is the one ticket outlined in red.

Tickets under neighbouring labels fan out 72px apart so each shows whom it is for; the newest lies on top. At most 12
are on the rails at once.

## Palette

Three inks: ink for everything, amber for what needs you, red for mail that waits. Tokens on `:root`, day
and night by `prefers-color-scheme` (picked from the use scene: the same screen is read at a desk by day and late at
night).

| Token | Day | Night | Role |
|---|---|---|---|
| `--paper` | #f6f2ea | #15181a | Ground |
| `--sheet` | #fffdf9 | #1e2225 | Labels, controls, tape, tray |
| `--sheet-off` | #efeae1 | #272c30 | No-signal and offline labels, the selected row |
| `--ink` | #141516 | #e9e5dd | Text, selection, focus ring |
| `--ink-2` | #55595c | #a7adb1 | Secondary text |
| `--ink-3` | #62676b | #949aa0 | No signal, offline, placeholders |
| `--rule` | #ddd6ca | #2b3135 | Hairlines |
| `--rule-strong` | #c9c2b6 | #3d454a | Label and control edges |
| `--steel` | #aab2b7 | #5a646b | The rods, with a light top and a dark bottom line |
| `--red` | #c8321e | #ff735c | Queue numbers, asks |
| `--amber` | #ffb020 | #ffb020 | Needs you: the Waiting stamp, the pass's top edge, the pass links |
| `--amber-ink` | #7a3e00 | #ffcf8a | Amber text on paper |
| `--amber-soft` | #ffd48a | #f5c25a | The needs-you button |
| `--ticket` | #ffffff | #ffffff | Tickets, in both hours |

Body text meets 4.5:1 on its surface in both hours; nothing is drawn in grey alone.

## Type

System sans, 14px body, 13px controls and secondary lines, 12px stamps, state and small print, 22px a lead's name, the
tape's title and the tray's heading, 28px a full-page note. Monospace for times, ids and commands only. Tracking no
tighter than -0.02em. Tabular numerals everywhere a number sits in a column.

## Motion

One law: 0.4s, `cubic-bezier(0.16, 1, 0.3, 1)`, from the state already on screen. The authored moment is the
ticket: it appears on the sender's rod, rides it (ease-in-out, 78% of 1.8s), turns down the rod's right end to the
receiver's rod when it must, and drops onto the hook. It hangs 20s, then fades in 0.4s. The first snapshot is history
and rides nothing. Frozen or reconnecting, the clock stops: tickets hold where they are and nothing new rides; Resume
restarts it. Offline clears them. A row new to the tape is tinted for 3s. The tray rises 12px into place.

Under `prefers-reduced-motion` a ticket starts where it lands, nothing swings, and no transition runs.

## States

Empty and waiting states say what is known and what to do: "Mesh offline. … run agm daemon, and the board returns.",
"No agents yet.", "Tickets ride the rails with the first message.", "Nothing waits for you." An older daemon shows
that traffic needs a daemon from the current build. Errors sit in a red-tinted line under the bar and name the recovery.

## Keyboard and pointers

Every label, ticket at rest, tape row, pass link and control is a button. Arrow keys walk the tape rows; Escape closes
the tray, the needs-you filter and the Key, each in turn. Focus is a 2px ink ring 2px out. Text selection, the caret,
scrollbars and accents take the palette. Nothing on screen moves its own pointer target.
