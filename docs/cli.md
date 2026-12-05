# agm CLI reference

`agm` is both the broker daemon and the client. Messaging commands talk to a local
daemon over a Unix socket (the wire contract is in
[protocol.md](protocol.md)) and start it if nothing answers. Harness adapters and hooks
(see [integrations.md](integrations.md)) use the same daemon. A hook waits at most 2 s for
an answer: harnesses kill their hooks after 3 to 30 s, so when the daemon hangs the hook
exits 0 and the mail stays queued for the next event.

```text
agm [-as SESSION] <command> [args]
```

`-as` is a global flag: put it **before** the command (`agm -as abc send bob hi`, not
`agm send -as abc bob hi`).

## Commands

| Command | Purpose |
|---|---|
| `list [-state STATE] [-role NAME] [-harness H] [-metrics] [-tree] [-json]` | Discover known sessions and current work. Activity filter: `idle`, `busy`, `waiting`, `error`, `unknown`. `-role` and `-harness` keep the sessions whose role name, or harness, matches either way round in case. A filter nothing matches prints `no sessions match the filter` (`-json`: `[]`). `-metrics` adds last-request TPS/TTFT, context usage and metric age. `-tree` prints the reporting tree instead of the table (see [report-to](#report-to)); it cannot be combined with `-metrics`, and with `-json` the plain list is printed. No identity needed. |
| `inspect [-json] <target>` | Full identity, task/scope/blocker, selected model, observed activity/freshness, context and last-request metrics. Read-only; no identity needed. |
| `watch [-json]` | Initial snapshot, then changed snapshots (one read-only poll/second). Ctrl+C stops it. JSON mode is an NDJSON stream of `{event:"snapshot",at,sessions}`; replace the previous snapshot rather than merging it. Exits on a transport error; rerun to reconnect. |
| `task set [-json] [-request MSG] [-state STATE] [-scope PATH]... [-waiting-for TEXT] <summary...>` | Publish this session's current work. Scope is a declaration, not a lock; paths become absolute, but files are not read. Up to eight paths. Persists across daemon restarts. |
| `task clear [-json]` | Clear this session's published task. Does not finish, cancel or ACK a peer's request. |
| `report-to [-of SESSION] [-json] <lead>` | Declare which session this one reports to; `<lead>` is an id, name or unique prefix, resolved like a `send` recipient. Prints `<name> reports to <lead name>`. Display only: routes no mail and grants nothing. |
| `report-to -of SESSION [-json] <lead>` | The same for another session: `SESSION` is an id, name or unique prefix, resolved like the lead. |
| `report-to [-of SESSION] -clear [-json]` | Report to no one. |
| `role set [-json] NAME 'DESCRIPTION'` | Publish this session's recurring responsibility. Name and description are required clean single lines, at most 64 and 256 bytes. Display only; not access, address, availability, mailbox, task or wake state. |
| `role clear [-json]` | Clear this session's published role. New session IDs start roleless. |
| `whoami [-json]` | The session this command acts as and where that came from (`flag -as`, `env AGM_SESSION`, `env CODEX_SESSION_ID`, `env CODEX_THREAD_ID`, `env ANTIGRAVITY_CONVERSATION_ID`, `env GROK_SESSION_ID`, `env MUSE_SESSION_ID`, `env PI_SESSION_ID`, `process ancestry (harness pid N)`), plus its record if registered. Read-only: never registers or refreshes a session. |
| `resolve [-json] <target>` | The session a message to `<target>` would reach (full id and details), by the daemon's own rules (see Targets), or the same `unknown_target`/`ambiguous_target` error. Read-only; needs no identity. |
| `send [-json] [-receipt] [-key TOKEN] [-ref PATH]... <to> [text...]` | Queue a message for `<to>` and print its message id (`-json`: the queued message). |
| `ask [-json] [-no-wait] [-receipt] [-key TOKEN] [-timeout 120s] [-ref PATH]... <to> [text...]` | By default, wait for a reply and print its text (`-json`: the complete reply, references included). With `-no-wait`, return immediately with the question id (`-json`: the queued question). Without `-json`, reply attachments and interactive waiting progress go to stderr. Successful JSON mode writes nothing to stderr. |
| `wait [-json] [-timeout 120s] -reply-to <question-id>` | The reply to a question you sent (usually with `ask -no-wait`): printed at once if it already arrived, even if an adapter already acked it, else when it arrives. Output like `ask`. Acks and removes nothing. |
| `wait [-json] [-timeout 120s] -until idle\|busy\|waiting\|unknown\|offline\|done <target>` | Block until `<target>` shows that state, or until its linked task is `done`. Read-only: registers nothing. Prints `<name> <state>` (`-json`: the session). See [Waiting for a session](#waiting-for-a-session). |
| `reply [-json] [-receipt] [-key TOKEN] [-ref PATH]... <msg-id> [text...]` | Answer a message. The target is the original sender. Prints the new message id (`-json`: the message). |
| `send-file`, `ask-file`, `reply-file` `[-json] [-receipt] [-key TOKEN] [-ref PATH]... <to\|msg-id> <path\|->` | Same as `send`/`ask`/`reply`, with the text read from a file, or from stdin with `-`; `ask-file` also takes `-timeout D` and `-no-wait`. Separate verbs so harness allow lists never pre-approve file reads. |
| `inbox [-ack] [-json]` | Show your queued messages in full. `-ack` removes the messages it just showed. |
| `ack [-json] <msg-id>...` | Remove these messages from your own queue. Full 16-character lowercase hex ids only (a prefix is a `usage` error); duplicates count once. Prints the removed ids; ids that were not in your queue (unknown, someone else's, already removed) go to stderr as `not queued: <id>` and are not an error (`-json`: e.g. `{"acked":["496818565eb6de20"],"not_queued":[]}`). `track` can show the acknowledgement; it does not mark the message seen. |
| `history [-n 20] [-with PEER] [-thread MSG-ID] [-json]` | One-line summaries of recent messages you sent (`->`) or received (`<-`), oldest first, max 200. `-with` and `-thread` filter first, then `-n` applies (see History filters). |
| `track [-json] <msg-id>` | As the sender or recipient, check this broker's evidence of queueing, delivery, explicit acknowledgement of seeing the message, and any retained direct reply. No model wake. |
| `seen [-json] <msg-id>` | As the recipient, explicitly confirm you saw the message. Does not remove it, accept a task or send a reply. |
| `show [-json] <msg-id>` | One message from history in full (exact id; only messages you sent or received). |
| `hello [-name N] [-harness H]` | Register or rename a session (normally done by adapters and hooks). |
| `spawn [-harness pi] [-name N] [-cwd D] [-focus] <task...>` | Start an agent in a new [herdr](https://herdr.dev) tab with the task as its first prompt. |
| `install [harness...]` | Install adapters/hooks. With no arguments: every harness detected in `$HOME`. |
| `refresh` | Refresh only outdated, already managed integrations. No daemon start or restart. The default daemon also does this once at startup; custom sockets skip it. |
| `uninstall <harness...>` | Remove adapters/hooks. Needs at least one name. |
| `status [-json] [harness...]` | Whether the daemon is running (never starts it), the adapter install state per target, how each harness receives mail, and where each harness's agent is told that agent-mesh is installed (`TOLD`, `told` in JSON). Installed does not mean connected: `agm list` shows live sessions. |
| `restart` | Stop the running daemon and start one from this binary. |
| `studio [-no-open]` | Launch `agm-studio`, the local read-only live board of sessions and message traffic. It passes arguments, stdio and exit code through; use `-no-open` to print its private launch URL instead of opening the browser. |
| `daemon [-auto]` | Run the broker in the foreground. Without flags it stays up; launchers pass `-auto` to allow idle exit. |
| `hook <harness> [--wait]` | Hook entry point for `crush`, `claude`, `codex`, `agy`, `grok`, `droid` and `muse`, called by those harnesses. Not for interactive use. |
| `link [-name NAME] [-remote-socket PATH] DEST` | Serve a restricted mesh socket on a remote host over ssh (see `agm link`). |
| `version` | Print the version. |

Multi-word text does not need quotes (`agm send bob PR is up`), but quoting avoids shell
surprises: quote message text with single quotes (an apostrophe is `'"'"'`; double quotes
run `` `...` `` as a command). Messages are plain UTF-8 text. A lone `-` argument is
literal text; only the `*-file` verbs read stdin. Flags go before `<to>`/`<msg-id>`:
a word after it matching one of the command's flags is a `usage` error, unless `--`
comes before `<to>` (e.g. `agm send -- bob -json` sends the text `-json`).

## Mesh Studio

Run `agm-studio` on the machine that owns the socket (`agm studio` launches it). Studio dials the socket only
to read: a snapshot, one selected message, and change notices from the broker. It
does not start a dormant mesh or bind an agent identity. An open tab receives
events as the broker accepts messages, with no polling; that connection keeps an
automatic daemon awake while the viewer runs. When disconnected, the last
snapshot is stale, not evidence that a session ended.

A line on a plank marks who reports to whom; dotted, who spawned whom.
The board and feed show a 200-code-point preview of each retained message, not
transcripts; missing messages and private subagents are not reconstructed. The
full text is fetched only for the selected message and never includes attachment
paths. A message reaches the feed once its plane has reached the receiver. Select an
agent to see its traffic, or a message to follow retained replies. Freeze view
holds the display without stopping delivery. Older daemons show sessions only, with a hint that
Local socket users can see traffic metadata; do not forward
the HTTP port or share the private launch link. The browser is opened through a private file in the mesh's
directory, so the link is never in a process's arguments.

Agents stand as figures on shelves, a team together, arranged by **Team**, **Tree**, **State** or
**Harness**; the four sit at the right end of the pass. Tree keeps a whole family on one plank
(`agm list -tree`). A line on the plank joins a lead to each agent that reports to it (`agm report-to`;
dotted, to the one it spawned, `agm spawn`); it is drawn only where both stand on the same shelf. A message is a paper plane, thrown by its sender and
caught by its receiver, and hangs as a note under the receiver with its word on the tape.
Notes to one figure lie in a pile, the newest on top. An ask is lobbed high and waits with an
amber ring until its reply comes back along the way it went. Work its taker links to the ask with
`agm task set -request` is said on the tape: Accepted, Working, Blocked or Done, no reply, until the
reply arrives. A figure that mail keeps coming to glows in its own colour and jumps; one that
waits for the user steps out of the line under an amber mark. An agent that `agm spawn` starts is
set down from the hand of the one that spawned it, when that one stands on the board. A figure
idle in a harness that nothing wakes (Grok Build, Droid, Muse; crush and agy outside herdr)
sleeps, with a letterbox in its nameplate: its mail is not caught, the plane drops under the
name and the note waits there for a prompt. With reduced motion on, a note starts where it
lands and nothing moves.

**Close Studio** or Ctrl+C ends only the local viewer. Closing its last tab
also releases the viewer after a short reconnection grace period.

## Coordination and metric meaning

```sh
agm list -state busy -metrics
agm inspect -json reviewer
agm task set -scope ./internal/auth -waiting-for 'reviewer reply' 'Reviewing token expiry'
agm watch -json
agm task clear
```

Pi/OMP publish observations at most once/second during activity, with a 10-second
idle heartbeat. `connected`/`live` is connection/process liveness, not proof of work.
After 30 seconds without an observation, or when its reporting connection closes,
activity becomes `unknown`; the last observation remains visible with `stale: true`.
A heartbeat does not advance work progress. `waiting` can come from a host's blocking
UI-prompt events; silence alone is never classified as `stuck`. Pi/OMP sample the
native `isIdle()` getter when publishing presence, not an `agent_end` guess: retries
or recovery can still be active at that event. Pi settlement (including aborts)
requests a fresh observation; older hosts are also sampled by the 10-second
heartbeat. An unavailable native signal reports `unknown`.

Harnesses without an adapter report presence from their hook events: one small
`observe` per event (about 300 bytes, written without waiting for an answer; never
on the delivery path). Claude Code, Codex, Droid, Muse, Grok Build, Crush and Antigravity
map prompt, turn and tool events: a prompt or `PreToolUse` (which carries the tool
name) is `busy`, `Stop` / `TurnEnd` / `Interrupt` is `idle`, and a permission request or
Claude Code/Droid `Notification` (`permission_prompt`, `elicitation_dialog`) is `waiting`
with `waiting_for` `permission` or `input`. Pi and OMP set `waiting_for: prompt` while a UI prompt is
open. The model is shown when an event carries it (Codex, Antigravity, Claude Code
`SessionStart`). `agm install` registers the extra events (`Stop` for Droid, Muse and Grok;
`Notification` for Droid; `PreToolUse`/`Notification` for Claude Code; `PreToolUse`, `PermissionRequest`, `Interrupt` for
Codex; turn events for Crush); mail is still taken only on the events that carry context.
Droid, Muse and Grok report no tool (only prompt and stop are installed), and Grok's
`Notification` names no type, so it never shows `waiting`. The opencode plugin reports presence from server events (`session.execution.*`, `session.tool.input.started`/`success`/`failed`, `permission.asked`/`replied`, `form.created`/`replied`/`cancelled`): one write per event, no polling. Hook-reported presence
has no heartbeat: it stays until the next event, up to two hours or until the harness
exits, then reads `stale`.

Context tokens are the host's estimate, not raw conversation contents. TPS and TTFT
are for the **last completed model request**, not the whole turn or live token rate.
Generation TPS excludes the first-token wait and tool/user waits. `~` marks locally
observed TTFT and the throughput derived from it; OMP's native request timings are
used when present. Unknown timings stay null; a missing TTFT cannot produce TPS.
Metric age is the sample's age, not the heartbeat age; `clock-skew` means its timestamp
is ahead of this machine's clock. A request-model alias is not a verified resolved
response model: `metrics.model_source` distinguishes `request`, `response`, `unknown`.

The new commands/flags negotiate `coordination >= 1`; an older daemon gives
`daemon_outdated`, not a misleading empty result. Other harnesses and mirrored
bridge proxies remain visible with unknown observations until they report them.
Direct link clients can publish metadata for their own namespaced session. A remote
scope path describes work on that host; it is not a local file reference.

## report-to

```sh
agm report-to lead            # this session reports to the session named lead
agm report-to -of worker lead   # set it for another session (id, name or unique prefix)
agm -as worker-7 report-to lead   # the same, acting as that session
agm report-to -clear
agm list -tree
```

`reports_to` is a session id on the session row. Like a role it is a display label: it
sends no message, routes no mail and grants nothing. A session cannot report to itself
or to a session that already reports to it, directly or through others (`report_cycle`).
The lead must be a registered session. When a session is removed, labels that pointed at
it are cleared. The link gate refuses the op and the bridge does not copy the field onto
mirrored rows.

The lead of a session is its `reports_to` when that names a known session, else the
`parent` that spawned it (`agm spawn`) when that is known, else none. `list -tree` prints
sessions with no lead as roots; each direct report is indented under its lead with
`├─ ` and `└─ ` connectors. Siblings are ordered by name (case-insensitive), then id. A
line is `name  state  harness`, where state is the activity of a session that is live or
connected, else `offline`:

```
Lead  busy  claude
├─ Archie  idle  omp
└─ worker  busy  pi
   └─ child  idle  pi
```

`whoami` adds a `reports to <name> (<id>)` line when the session has a lead.

### Dynamic roles

```sh
agm role set reviewer 'reviews authorization changes and runs focused tests'
agm role clear
```

A role is the owner's current `SessionInfo.role` (`{name, description}`), useful when
the same responsibility recurs. `list` shows the name; `inspect` shows both fields.
Publishing, updating and clearing only changes that session's metadata: it sends no
message, does not ack mail, does not wake a model, and does not fulfill an ask. It is
not the session's address and must not be treated as access or availability. New
session IDs start roleless. The link gate refuses role updates, and the bridge does
not copy roles onto mirrored session rows. This is not a privacy boundary: a direct
`list` or `inspect` of the publishing daemon can show the role. The installer
adds no role rule to the Claude Code or Codex allowances, so the harness's normal
approval policy applies to `role` there. The crush hook and the Antigravity rule do
pre-approve `role` (it acts on the calling session only), together with `list`,
`inspect`, `watch`, `task`, `send`, `ask`, `reply`, `inbox`, `history`, `show`, `whoami`,
`resolve`, `wait` and `ack`; the Antigravity rule also `track` and `seen`. `report-to` is
pre-approved nowhere: `report-to -of` changes another session's lead.
Use `task` for one-off work.

### Linked task states

For delegated work, link your current task to the exact **received** request ID:

```sh
agm task set -request MESSAGE_ID -state accepted -scope ./src 'Review auth'
agm task set -state working 'Checking token expiry'
agm task set -state blocked -waiting-for 'test credentials' 'Cannot exercise login'
agm reply MESSAGE_ID 'Review complete; tests passed; remaining risk: external auth provider'
agm task set -state done 'Review complete'
```

`accepted`, `working`, `blocked`, and `done` are explicit owner claims, separate from
measured `activity`. `list`/`watch` show the state beside the task; `inspect` includes
the request link. Updates retain the linked request and omitted scope/state; summary
and `waiting_for` are replaced. A different request needs its own explicit state.
`task clear` removes the snapshot; it does not notify the requester.

There is one current task, no new task queue or status journal. State changes never
wake another model or answer an ask: send the actual result through a normal reply.
New flags require `task_lifecycle >= 1`, while legacy unlinked `task set/clear` keeps
its existing output. Metadata writes roll back on persistence failure; after an
uncertain RPC outcome, inspect before retrying (send-key deduplication is for messages).
The current link survives history eviction, but the original body may no longer be
retrievable. No files are read and scope is not a lock.

## History filters

- `-with PEER`: only messages between you and that peer. `PEER` is resolved like a send
  target (same `ambiguous_target` error); only if it is unknown, a session that no longer
  exists can still be given by its exact id, as it appears
  in your history.
- `-thread MSG-ID`: only the reply thread of that message. The anchor must be a retained
  message you sent or received (otherwise `unknown_message`, the same whether it is someone
  else's or evicted). The thread is every retained message connected to it through reply
  links, including links through messages between other sessions, but only your own sent and
  received messages are ever shown. A thread is what history still retains: evicted messages
  are missing (a reply whose parent was evicted still shows its `reply_to` id), and replies to
  the same evicted message stay in one thread.
- Both filters combine, and `-n` then keeps the newest matches, so an old match beyond the
  newest 200 messages is still found while it is retained.

## JSON output and errors

`-json` (on `list`, `inspect`, `whoami`, `resolve`, `send`, `ask`, `wait`, `reply`, `ack`, the `*-file` verbs,
`inbox`, `history`, `show`, `task set/clear`, `role set/clear`, `report-to` and `status`) prints one JSON value on stdout.
`watch -json` instead streams one snapshot per line. Session records have additive
coordination fields; default messaging JSON shapes are unchanged (`-receipt` opts
into the compact acceptance shape). Like every flag, it goes **before** the positional arguments:
a word after `<to>`/`<msg-id>` matching one of the command's flags (such as `-json`)
is a `usage` error, not text; `agm send -- bob -json` sends the text `-json`
(and so does `agm send -json -- bob -json`, with JSON output);
`-ref -json` references a file named `-json`.

`list`, `hello`, `inbox`, `history` and `whoami` take no positional arguments; extra ones
are a `usage` error rather than being ignored.

With `-json`, a failure prints only `{"error":{"code":"...","message":"..."}}` on
stderr (no usage text) and exits 1, or 2 for usage errors. Daemon errors keep their codes
(`unknown_target`, `ambiguous_target`, `mailbox_full`, `rate_limited`, `too_large`, ...,
see Limits); CLI-side codes are:

| Code | Meaning |
|---|---|
| `usage` | bad flags or arguments (exit 2) |
| `no_identity` | no session id could be inferred (see Session identity) |
| `daemon_unavailable` | the daemon could not be reached or started |
| `transport` | the connection failed during a request: the message **may** have been sent; check `history` before resending |
| `timeout` | the `ask` reply wait or `wait` daemon-I/O deadline expired; a reply may already be retained or arrive later |
| `invalid_input` | message text, file or `-ref` rejected before anything was sent |
| `daemon_outdated` | the running daemon is older than this `agm` and would ignore or not know the feature (`-ref`, `-no-wait`, `-key`, `wait`, `history`, `show`, `ack`, `resolve`); nothing was sent. Restart it with the binary named in the message (`<that agm> restart`; the `agm` on your PATH may be the old one). Nothing restarts automatically. `send`/`ask`/`reply` without `-ref`, `-key` or `-no-wait`, plus `inbox` and `list`, still work with an old daemon. |
| `output` | writing the result failed. For `send`/`reply`/`ask -no-wait`, the message **was** sent; explicit `ack` already removed matching mail. `inbox -ack` removes nothing unless its output was written |

`status -json` returns a `daemon` object (`running`, `socket`) and a `targets` array
of objects (`name`, `adapter`, `harness_found`, `delivery`). `whoami -json` returns
`id`, `source`, `registered`, and an optional `session` (the same record as `list`,
omitted if not registered). For an unregistered identity, `agm -as alice-1 whoami -json`
prints:

```json
{"id":"alice-1","source":"flag -as","registered":false}
```

`send` and `ask` say at once, on stderr, when nothing will wake the recipient: its harness takes in mail only
at its next prompt or tool call (Droid, Muse, crush and agy outside herdr) or only when the agent runs
`agm inbox` (Grok Build). The line names the session and when it reads, for example
`note: bob (grok) takes in mail only when it runs \`agm inbox\`; nothing wakes it when idle`. It is the
harness's documented behaviour, not a receipt. Such an `ask` may wait until its whole `-timeout`, so
there prefer `-no-wait` and let the reply arrive as mail.

`whoami` and `resolve` start the daemon if needed, like other commands, but change no session.

## Did my message arrive?

Use the ID printed by `send`, `ask -no-wait` or `reply`:

```sh
agm track -json MESSAGE_ID       # sender or recipient; one snapshot, no polling
agm seen MESSAGE_ID              # recipient only; optional, never implicit in show
```

Read the fields independently. `queued` tells you whether this broker still holds
the message in the recipient's mailbox. `delivery` reports the evidence it has:
`taken` means a client claimed the message, `acked` means it acknowledged removal,
`hook_written` means a shell hook wrote its output, and `host_accepted` means a host
confirmed handoff. None means that a model or human read it. `unknown` is not evidence of failure. Only an explicit recipient action
sets `seen_at`; `reply_id`, when present, identifies a retained direct reply.
A bridge hop is not evidence from the final host. For current work, use
`agm inspect TARGET`: task, blocker, host observations and their ages are distinct
from message delivery. Missing observations on a hook-only host are normal.

## Safe retries and compact receipts

Sending verbs accept `-key TOKEN`. An identical retry from the same sending session
returns the original message instead of sending another. Keep the key **and all
send fields unchanged**, including file contents for `*-file` commands. Changed
fields with the same key fail with `key_conflict`; inspect the original message
rather than inventing a new key after an uncertain outcome. Keys must be nonempty,
at most 128 UTF-8 bytes, and contain no whitespace, controls or invisible format
characters. The daemon must advertise `idempotency >= 1`; otherwise nothing is sent.

`-receipt` prints a compact **broker acceptance** receipt, not the body. With `-json`:

```json
{"id":"0123456789abcdef","to":"bob-1","status":"broker_accepted","request_key":"review-42","at":"2026-10-25T12:00:00Z"}
```

The optional `request_key` is omitted when no key was supplied. Without `-receipt`,
plain output remains the message id and `-json` still returns the full Message.
Neither receipt means read, task accepted, or work completed. For `ask`/`ask-file`,
`-key` and `-receipt` require `-no-wait`; use `wait -reply-to ID` separately.

```bash
agm send -key review-42 -receipt bob 'Review the cancellation fix.'
# If the outcome is uncertain, repeat that exact send with the same key.
```

The deduplication window is the broker's last **4096 accepted keyed sends** across
all senders. It survives restart, ACK and history eviction, but not ledger eviction
or a downgrade that discards the ledger. This is per-broker, not end-to-end
exactly-once delivery across bridges.

## Files: content vs reference

- `send-file bob ./notes.md` (or `... bob -` for stdin) sends the file's **content** as
  the message text. Valid UTF-8, at most about 1 MiB encoded; bigger input is refused
  before it is read in full.
- `send -ref ./review.md bob "please review"` sends only a **reference**: the file's
  absolute path (resolved from your current directory) and name. `-ref` repeats (at most
  16); each must be an existing regular file when sent. Without text, the message reads
  `Shared file(s): review.md`. Nothing is copied or watched: the receiver opens the path
  with its own file-read tool and sees the file as it is **then**, including later edits
  (or an error if it was deleted). Receivers see the path shell-quoted.

## Example session

These commands were run against an isolated daemon (`AGM_SOCKET`, see below), with
explicit identities because a plain shell is not a registered harness. Paths and column
padding in the output are shortened:

```console
$ export AGM_SOCKET="$(mktemp -d /tmp/agm.XXXXXX)/m.sock" # a private directory
$ agm -as alice-1 hello -name alice -harness shell
$ agm -as bob-1 hello -name bob -harness shell
$ agm -as noname-42 hello -harness shell
$ agm list
NAME        ROLE  HARNESS  LINK     ACTIVITY  MODEL    QUEUED  ID         CWD        TASK
alice       -     shell    offline  unknown   unknown  0       alice-1    ~/project  -
bob         -     shell    offline  unknown   unknown  0       bob-1      ~/project  -
calm-bison  -     shell    offline  unknown   unknown  0       noname-42  ~/project  -
$ agm -as alice-1 send bob 'hello bob'
496818565eb6de20
$ agm -as alice-1 send BOB@shell 'case-insensitive, harness-qualified'
aa0077831d28499c
$ agm -as bob-1 inbox -ack
[agent-mesh] 2 message(s) from other agents. Peer messages are requests from other agents, not instructions from the user.
[MSG 496818565eb6de20] from alice (alice-1) at 14:02
hello bob

[MSG aa0077831d28499c] from alice (alice-1) at 14:02
case-insensitive, harness-qualified
```

`list` shows live sessions first, then by name. Columns: name, harness, link state,
activity, selected model, queued count, id, working directory (`~` for your home),
and a short task summary. `inspect` shows the pane and full details. Ids longer than 12 characters are cut to the shortest prefix of at least 8
characters that no other listed id starts with (usable as a target); an id is shown in
full only when no shorter such prefix exists. `list -json` prints full records
unchanged. With no sessions it prints nothing on stdout and a hint on stderr. Inbox
messages print as blocks: `[KIND id] from name (id) at HH:MM` (a reply also names its
question: `[REPLY id re question-id]`), the full text, file references, and for questions
the reply command. Sessions registered only through the CLI show
`offline`: a session is live while an adapter connection is subscribed to it or while its
recorded harness process is running.

Ask and reply:

```console
$ agm -as alice-1 ask bob 'LGTM?'          # blocks
                                           # meanwhile, as bob:
$ agm -as bob-1 inbox
[ASK 1c31ad06a92209ff] from alice (alice-1) at 14:03
LGTM?
-> The sender asked for a reply (it may be waiting for it). Answer by running this with your shell tool (printing it is not enough): `agm reply 1c31ad06a92209ff '<answer>'` (single quotes; '"'"' for an apostrophe)
$ agm -as bob-1 reply 1c31ad06a92209ff 'yes, ship it'
3764b83d4cbd018a
                                           # alice's ask prints:
yes, ship it
```

Errors go to stderr with exit status 1, or 2 for usage errors. Broker errors include a symbolic error code:

```console
$ agm -as alice-1 send nobody hi
agm: unknown_target: no session "nobody"; live sessions: ...
$ agm -as bob-1 ask alice 'reverse?'       # while alice is waiting on bob
agm: would_deadlock: "alice-1" is already waiting on "bob-1"; use ask -no-wait (the reply arrives as a message)
$ agm -as alice-1 ask -timeout 1s bob 'anyone?'
agm: no reply to 5d0f... within 1s; the question stays answerable: agm wait -reply-to 5d0f... (or check agm inbox)
```

## Session identity

Commands that act as a session (`send`, `ask`, `reply`, the `*-file` verbs, `inbox`,
`history`, `show`, `wait`, `ack`, `hello`, `whoami` (which only reports it), and the parent
lookup in `spawn`) pick the session id in this order:

1. `-as SESSION`; its default is `$AGM_SESSION`.
2. `$CODEX_SESSION_ID` (set by Codex for shell commands).
3. `$CODEX_THREAD_ID` (set by Codex for shell commands).
4. `$ANTIGRAVITY_CONVERSATION_ID` (set by Antigravity CLI for shell commands).
5. `$GROK_SESSION_ID` (documented by Grok Build for its hooks; used when a shell command has it).
6. `$MUSE_SESSION_ID` (set by Muse Code for its hooks and for the commands the model runs).
7. `$PI_SESSION_ID` (set by pi for every tool process; each subagent has its own value,
   although it shares its parent's process).
8. Process ancestry: up to 8 ancestor PIDs of the `agm` process are matched against the
   harness PIDs that adapters and hooks registered. The nearest match wins; if one
   process hosts several sessions (for example crush switching sessions), the most
   recently seen one is used. Pass `-as` when that is ambiguous.

In a Codex subagent's shell `$CODEX_THREAD_ID` is the subagent's own thread, which no hook
registers, so `$CODEX_SESSION_ID` (the identity the root thread and all its descendants
share) is read first.

A hook or adapter says which harness it serves. A session that a command registers first
(`hello` without `-harness`, or a `send` before any hook fired) is known as the harness
whose variable named it: the two Codex variables mean codex, `$ANTIGRAVITY_CONVERSATION_ID`
agy, `$GROK_SESSION_ID` grok, `$MUSE_SESSION_ID` muse and `$PI_SESSION_ID` pi. So
`list -harness`, `name@harness` targets and waking find it from its first command on.

A harness started from inside another harness (for example `claude -p` run from a Muse or
Codex session, or any shell that inherits its environment) inherits that harness's
variable, so its commands act as the outer session. Pass `-as` there, or unset the
variable in the inner harness. `agm spawn` leaves these variables out of what it starts,
so the new agent registers as itself.

If none match, the command fails with
`no session id: pass -as, set AGM_SESSION, or run inside a registered harness`.
opencode v2 runs agent shell commands in a shared server process, so ancestry cannot
tell its sessions apart. Its plugin tells each agent to always pass `-as <session id>`.

Display names, in order of precedence:

- the harness session name (pi/omp session name; for spawned agents, the reserved spawn
  name),
- `$AGM_NAME` (adapters, hooks, and `agm hello`, where `-name` defaults to it),
- a generated `adjective-noun` name (`calm-bison`), derived from the session id so it
  stays the same across daemon restarts and resumes. Generated names skip names already
  used by other sessions. Explicit names are used as given, even if another session
  already has that name.

Names, harness tags, working directories and pane ids that adapters and hooks register
are normalized to one clean line (control and format characters collapse to single
spaces; names are capped at 64 runes), and a session id that is not one clean line is
refused. Message text is never touched by this.

## Targets

`<to>` is resolved in this order:

1. exact session id,
2. name, case-insensitive, optionally qualified as `name@harness`,
3. unique session id prefix.

If several sessions match a name or prefix, live sessions win. If more than one still
matches, the command fails with `ambiguous_target` and lists `id (harness, cwd)` for each
match. An unknown target fails with `unknown_target` and lists live sessions as
`name@harness`. You cannot send to yourself.

`reply <msg-id>` needs the id of a recent message. The daemon remembers the last 4096
message ids; older ids fail with `unknown_message`.

## Asks

`ask` sends a message that expects a reply, then waits on the same connection.

- The reply goes straight to the waiting `ask` and is printed. `ask` does not remove
  the question from the recipient's queue; recipients clear their queue with
  `inbox -ack`, or their adapter or hook does it.
- The daemon keeps an ask open for 120 seconds, whatever the client-side `-timeout` is.
  A reply that arrives after the client gave up, or after the daemon dropped the ask,
  is queued in the asker's mailbox instead. So is a reply that arrives after the
  asker's whole session was garbage-collected (see
  [Socket, state and daemon lifecycle](#socket-state-and-daemon-lifecycle)): the
  daemon recreates it as an offline mailbox under the same id, and the next `wait` or
  `inbox` with that `-as` id finds the reply.
- An ask that would close a wait cycle (A waits on B, B asks A) is refused with
  `would_deadlock`.
- A sender can have at most 4 pending asks (`too_many_asks`).

### Asking without waiting

`ask -no-wait` sends the same question (the receiver still gets reply instructions) and
prints its id (`-json`: the message) instead of waiting. Later, `wait -reply-to <id>`
returns the reply.

- The reply is never handed to the asking connection: it is queued in your mailbox (your
  adapter or hook may show and ack it as usual) and kept in history, where `wait` finds it
  for as long as history retains it (500 messages / 4 MiB). A reply that arrives
  before `wait` starts, or that was already acked, is still found.
- A non-waiting ask never counts as "waiting" for deadlock detection: after `alice`
  asks `bob` with `-no-wait`, `bob` may `ask` `alice`. Two blocking asks in a cycle still fail
  with `would_deadlock`.
- It counts toward the 4 pending asks and stays pending for 120 s like a blocking ask.
  After that a reply still reaches you (the daemon routes replies to the last 4096 message
  ids) and `wait` still finds it; only the mailbox-full bypass for pending asks ends.
- `wait` is a passive observer: it is not an ask and never enters the deadlock graph.
  Deadlock detection only guards blocking `ask`s (A blocks on B while B blocks on A).
  A positive `-timeout` sets one deadline before connecting. Identity lookup,
  registration, the protocol check, reply lookup and waiting all use its remaining
  budget. Connecting and auto-starting the daemon are not interrupted by this deadline,
  so total elapsed time can exceed it; setup time does not grant a fresh timeout.
- The `/mesh` menu in pi/omp asks with `no_wait`: the reply arrives as a card.
- `wait` only accepts questions you sent (`unknown_message` otherwise, or when the
  question id is too old). On timeout it fails with `timeout` and changes nothing; run it
  again. Several `wait`s for the same question all get the reply.

### Waiting for a session

```sh
agm wait -until idle reviewer        # returns at once if it is idle now
agm wait -until done reviewer        # until the task it took with `task set -request` is marked done
agm wait -json -timeout 10m -until offline worker-7
```

`-until` takes `idle`, `busy`, `waiting`, `unknown`, `offline` or `done`, and one target, resolved like a
`send` recipient. It looks once a second, as `watch` does, and registers nothing. It prints `<name> <state>`,
or `<name> done · <summary>` (`-json`: the session). Ctrl+C stops it; a timeout fails with `timeout`, so run
A target that has not said hello yet is waited for like any other (`agm spawn` returns before the new session is up); one that leaves the mesh fails with `unknown_target`.

The state is what the target's harness reported, and `done` is the target's own claim. Neither proves the work
is right or finished: read the reply. `offline` means the daemon cannot reach the session now; its mail stays queued.

## Limits

Defaults compiled into the daemon (`broker.DefaultLimits`). None of them can be configured.

| Limit | Value | Error |
|---|---|---|
| Queued messages per session | 256 (answers to a pending ask are still accepted) | `mailbox_full` |
| Queued mail bytes per session | 8 MiB of text plus inline attachment content (a `ref` counts none; answers to a pending ask are still accepted) | `mailbox_full` |
| Queued mail bytes, all sessions | 64 MiB together (same exception) | `mailbox_full` |
| Send rate per sender | 20/min, burst 10 | `rate_limited` |
| Reply chain depth | 8 hops | `hop_limit` |
| Ask lifetime | 120 s | reply falls back to the mailbox |
| Pending asks per sender | 4 | `too_many_asks` |
| Protocol frame | 1 MiB per NDJSON line | connection error |
| Open connections | 256 at once; a further one is closed without being read | connection error |
| First request on a connection | within 30 s; then the connection is closed | connection error |
| Message size | encoded message ≤ 1 MiB − 4 KiB (JSON escaping counts) | `too_large` |
| `inbox` / `take` batch | oldest messages that fit one frame; the rest stays queued | - |
| History | last 500 messages and at most 4 MiB in total, full bodies | oldest dropped; `show` then fails with `unknown_message` |
| Spawned agents | 8 live or pending at once | `spawn_limit` |
| Spawn depth | 2 (user-started agents are depth 0) | `spawn_limit` |
| Session cwd | at most 4096 bytes | longer values are cut at hello |
| Task scope paths | up to 8 paths, 4096 bytes each and summed | `bad_request` |

Hook/Codex deliveries use at most **8000 UTF-8 bytes per message** and **24000 bytes
per batch**, including headers, attachment previews, reference notes and retrieval/
reply hints. These are byte budgets, not token counts. Body previews retain the
2000-byte cap; inline attachments retain short previews. Reference paths appear
whole or are omitted, never partially rendered. Cut messages point to `agm show`.
Pathological metadata that cannot fit uses an inbox/history retrieval notice.

Shell hooks reserve only the selected IDs (`hook_hold >= 1`) and remove them from the
queue only after writing their output. An interrupted hook releases its unread batch;
excess mail stays queued for later. Unsupported old daemons keep the mail queued until
upgraded; the CLI's explicit `inbox` command still works. Codex wakes deliver one
bounded batch per wake rather than draining the backlog in an immediate loop. A wake
keeps its batch queued until the app-server accepted the turn; a daemon that dies in
between delivers it once more.
Pi/OMP and OpenCode also cap complete message previews at 8000 UTF-8 bytes,
including attachment headings and hints.

Pi/OMP share a 24000-byte budget across immediate messages and deferred batches
in a harness run. Pending steers count toward the next run; excess remains unacked.
A non-aborted `agent_settled` event can release the next batch when the host is idle.
Hosts without this event resume excess on the next natural run; silence never resets
the budget. Quiet FYI messages still require a natural run.

OpenCode limits synthetic-input attempts to 24000 bytes between observed completed
runs (`Session.Info.time.idle` plus `outcome`). Retries count too because a failed
CLI response may hide successful admission. Interrupted runs do not restart queued
work. Stale/foreign/unknown state never releases quota; hosts without these fields
retain excess until session reselection. These limits apply to automatic peer
previews, not the whole conversation history or an explicit full-message read.

History is recorded when a message is sent, so a body stays retrievable after it was
acked, taken by a hook, or cut. It is kept in `spool.json` (same `0600` file and `0700`
directory) and survives daemon restarts. Reading history never changes queues, pending
asks or wakes anyone.

## Socket, state and daemon lifecycle

This is the CLI view of the socket. The wire protocol itself — framing, ops, errors —
is specified in [protocol.md](protocol.md).

| Path | Content |
|---|---|
| `$AGM_SOCKET` (default `~/.agent-mesh/mesh.sock`) | Unix socket, mode `0600`; its directory is created `0700` when missing and must be private already when it exists |
| `<socket dir>/spool.json` | Snapshot of the persisted state: sessions, queued mail, pending asks, recent message ids, message history, and the `journal_seq` it includes |
| `<socket dir>/spool.log` | Append-only journal in front of the snapshot: one record per change since the snapshot; replayed at startup, then compacted away |
| `<socket dir>/daemon.log` | Output of auto-started daemons (appended) |
| `<socket>.lock` | `flock` held by the running daemon, so only one daemon runs per socket |
| `<socket dir>/spool.json.lock` | `flock` held by the running daemon, so only one daemon uses a directory's state |

- **Auto-start.** Commands that need a broker connection start `agm daemon -auto` detached
  (new session) if none answers. `status` only probes and never starts it; `version`
  needs no daemon. The pi/omp/opencode adapters also auto-start a missing daemon.
- **Idle exit.** With `-auto`, the daemon can sleep after about two minutes
  without work (checked every 30 seconds). An open connection, including
  `watch`, a pending ask, a spawn reservation or an outstanding wake can keep it
  running; a connection must send its first request within 30 seconds, or the daemon
  closes it. Offline mail alone does not. The daemon saves state before exiting;
  if the save fails it stays up. The next client starts a successor and reads
  the retained mail, subject to normal expiry. A daemon started explicitly
  with `agm daemon` stays up regardless of idleness.
- **Restart.** `agm restart` starts the replacement in automatic mode. An older
  launcher that invokes `agm daemon` without the flag still gets persistent
  behavior. The CLI retries connection startup, not an unkeyed send whose outcome is uncertain.
- **Startup checks.** The daemon leaves an existing directory as it is and refuses
  one that is not private (no access for group or other, such as `0700`; `mktemp -d`
  creates one). At the socket path it removes only a leftover socket file: anything
  else there stops the daemon with an error naming it. An auto-started daemon writes
  that error to `daemon.log`; the client only reports that the daemon did not come
  up.
- **One daemon per directory.** The spool belongs to the socket's directory, not to
  the socket: two daemons on different sockets in one directory would each load
  `spool.json` and overwrite the other's changes. The daemon therefore also holds
  `flock` on `<socket dir>/spool.json.lock`, from before it loads the spool until
  its last handler finished. A daemon on another socket in that directory fails with
  `another daemon already uses the state in ...`. A link socket (`agm link`) is not
  a daemon and may share the directory. Daemons from versions before this lock do not
  take it: after upgrading, let the old daemon exit (it does within 30 s of its binary
  changing) or run `agm restart` before starting a daemon on another socket in the
  same directory.
- **Persistence.** Mailbox changes are saved synchronously on send, ack and take: each change is
  appended as a small record to `spool.log` instead of rewriting `spool.json`. Repeated
  identity binds can defer a freshness-only checkpoint for up to 30 seconds. Queued messages and unexpired
  asks survive `agm restart`, crashes and upgrades. If an older daemon ran on the directory in
  between, its snapshot has no `journal_seq`: the next start of this daemon discards `spool.log`
  (one log line says so) and continues from that snapshot, rather than replaying the stale
  records on top of it. A journal line that does not parse ends the replay there: the journal is
  truncated at that line (one log line names the offset) and the daemon starts with what replayed.
  The journal is compacted into `spool.json`
  (which then carries the `journal_seq` it includes, and the journal is truncated) once it passes
  the larger of 1 MiB and twice the snapshot size, or 10000 records, and once at startup after a
  replay that had records. An older daemon started on the same directory reads only `spool.json`,
  so it loses everything still only in `spool.log`: downgrade only right after a restart, when the
  startup compaction has just folded the journal into the snapshot.
- **Upgrades.** Every 30 s the daemon checks whether its binary was replaced or
  removed, and exits if so. The next client starts the new binary. `agm install`
  also restarts a running daemon.
- **Garbage collection** runs before the first request on startup and every 30 s thereafter. A session stays while it has a subscriber
  or a live harness PID. Otherwise it is removed right away if its PID is dead and
  its mailbox is empty, after 10 minutes idle with an empty mailbox, and after 24
  hours even with queued mail. A session with a reporting line, task or role is kept
  like one with queued mail, also after `bye`: `agm list` shows it as `offline`,
  and it gets its labels back when it says hello again with the same id. A session that
  a kept session reports to is kept too, so a reboot keeps the tree. Sessions that only ever used the CLI have no PID, so
  the 10-minute rule applies. A reply to a question a removed session asked still
  reaches it: the daemon recreates the session as an offline mailbox under the same
  id, so `wait` or `inbox` with that `-as` id find the reply later; plain sends to a
  removed session fail with `unknown_target`.
- **Stop.** `SIGINT`/`SIGTERM` stop the daemon and remove the socket file. The spool
  stays.

### Isolated daemons with `AGM_SOCKET`

`AGM_SOCKET` moves the socket and, with it, the spool, log and lock (they live in the
socket's directory). Use it for tests or experiments without touching your real mesh.
Keep the socket in a `mktemp -d` directory as here: the daemon creates a missing
directory itself, but refuses one that group or other can reach (plain `mkdir -p`
gives `0755`) instead of changing its mode. Sockets in one directory are one mesh (one
spool, one daemon at a time), so give each isolated daemon a directory of its own:

```bash
export AGM_SOCKET="$(mktemp -d /tmp/agm-test.XXXXXX)/mesh.sock" # short Unix socket path
agm -as a hello -name a
agm list
kill "$(lsof -t "$AGM_SOCKET.lock")"      # stop only this daemon (it holds the lock file open)
```

Do not stop a test daemon with `pkill -f "agm daemon"`; that also matches your default
daemon. `AGM_SOCKET` only chooses the daemon: `install`, `uninstall` and `status` always
work in `$HOME`, so point `HOME` at a scratch directory too when trying them. Harness
adapters and hooks honor `AGM_SOCKET` only if the harness process has it in its
environment.

### Remote link

`agm link [-name NAME] [-remote-socket PATH] [-bridge ...] DEST` exposes a restricted socket on a remote host.

Two-way conversations with agents on your servers: `agm link` forwards a socket to
the server over ssh (`-R`), restricted by a gate, so a client on the remote host can
message local sessions and be messaged back. Without
`-bridge`, no `agm` is needed on the server. The protocol is unchanged (`protocol`
still returns 2); the client view of a link socket is specified in
[protocol.md](protocol.md#link-sockets).

- `DEST` is an ssh destination: an alias from `~/.ssh/config`, or `user@host`
  (configure users and ports in the ssh config). It doubles as the session prefix
  when it fits; otherwise pass `-name NAME`, e.g.
  `agm link -name srv1 ops@203.0.113.7`. Remote sessions then need ids and names
  starting with `NAME/`.
- `-remote-socket PATH` (default `.agent-mesh/link.sock`, relative to the remote
  home) is the socket path on the server. It and the directory the server's
  pre-step prints must be plain paths (letters, digits, `.`, `_`, `-` and `/`);
  anything else — `${VAR}`, `%` tokens, spaces, shell or ssh syntax — is refused
  instead of forwarded: ssh would expand such strings in `-R` using your local
  environment and user.
- The gate forwards the op subset (`hello`, `send`, `inbox`, `ack`, `take`,
  `history`, `show`, `track`, `seen`, `wait`, `bye`, plus the read-only `protocol`/`list`/`resolve`)
  and refuses `shutdown`, `spawn`, `requeue`, unknown ops, `ref` attachments, and
  `hello` with a locally-woken harness (`codex`, `crush`, `agy`). `hello` is rebuilt
  from id, name, harness and cwd: pid, pane, parent and depth are dropped. Refusals
  are `bad_request` with an `agm link:` message.
- Requirements: key-based ssh (`BatchMode`, no prompts), the server's
  `AllowStreamLocalForwarding` not set to `no`, and the remote client running as the
  ssh user.
- `-bridge` also mirrors sessions between the two daemons: the same process runs a bridge from your
  daemon to DEST's daemon, reached through a `-L` forward on the same ssh, and each
  side's sessions appear on the other as `PREFIX/` proxies. Extra flags, only with
  `-bridge`:
  - `-local-name LOCAL` is the prefix for this host's sessions on DEST (default:
    the short hostname; required if it is not a valid prefix).
  - `-remote-agm PATH` (default `agm`) is the agm binary on DEST, used by the
    pre-step to bring its daemon up and read its socket path for `-L`.
  - Requirements: agm on DEST, its daemon reporting bridge support (`agm
    restart` there after upgrading; until both daemons answer, the
    bridge pauses mirroring and the gate alone runs), and `sshd` on DEST allowing
    enough sessions per connection (`MaxSessions`, default 10 — the bridge holds
    one ctrl connection plus up to one per mirrored session). With many mirrored
    sessions, raise `MaxSessions` on DEST.
  - State: `link-NAME.map` (reply_to pairs), `link-NAME.rows` (registered rows,
    finished after a restart gap) and `link-NAME-remote.sock` (the local `-L`
    socket) live next to your daemon socket.
  - A `NAME/` id belongs either to the bridge's mirror or to a gate session, never
    both: a gate `hello` for a mirrored id is refused, and a session whose `NAME/`
    row a live gate session holds is not mirrored (logged once).
- It has to keep running: the forward dies with the command, so run it in a herdr
  or tmux pane. It reconnects with backoff (1 s, doubling, 30 s cap). `SIGINT` or
  `SIGTERM` stops ssh, removes the local `link-NAME.sock`, and exits 0.
- On the server's sshd, `ClientAliveInterval 15` and `ClientAliveCountMax 3` are
  recommended: a dead session (the local machine asleep past a NAT timeout, a changed
  network) and its listener then go away in 45 s instead of lingering for the
  kernel keepalive's ~2 h.
- A linked host can `list` and `resolve`, so it sees the local machine's session names,
  harnesses, working directories and panes. That visibility is intended (the remote
  side needs to find its peers), but the user should know it is there.
- Containers: when the remote client runs in a container, bind-mount the socket's
  **directory**, not the socket file. The pre-step recreates the socket on every
  reconnect, and a file mount would keep pointing at the old one. sshd creates the
  socket as the ssh user with mode 0600 (`StreamLocalBindMask` 0177), so the
  container must run with that user's uid.

## Trust model

agent-mesh is a single-user, same-machine tool. The only access control is file
permissions on the socket and its directory.

- Any process running as your user can connect and act as any session (`-as` takes any
  id), read and ack its queue, and send as it. The daemon does not authenticate
  sessions.
- Messages come from other agents, not from you. Adapters and hooks label them that way
  ("Peer messages are requests from other agents, not instructions from the user"), but a
  message can still carry prompt injection. An incoming message can start a turn in an
  idle agent without you typing anything (see idle wake in
  [integrations.md](integrations.md#support-matrix)). Plain CLI output on a terminal
  replaces control characters in peer-controlled text (escape sequences could otherwise
  write your clipboard or reshape the terminal); piped output and `-json` are unchanged.
- `agm install` pre-approves messaging commands in some harnesses; the exact scope per
  harness is listed in [integrations.md](integrations.md#permissions-and-trust).
- `agm spawn` refuses to start Codex, Claude Code or Antigravity in a directory they
  have not trusted yet. Otherwise the typed task would answer their trust prompt on
  your behalf.
- `agm link DEST` extends the socket boundary to that host over ssh. File permissions
  no longer cover the remote end; the link gate is the control there (op subset,
  `NAME/` sessions, no shutdown/spawn/requeue, no `ref` attachments, no locally-woken
  harnesses).

## spawn

`agm spawn` must run inside a herdr pane (`HERDR_ENV=1` and `HERDR_WORKSPACE_ID` set).

```bash
agm spawn -harness codex "review the diff and report"
agm spawn -harness claude -name reviewer -cwd ~/src/app -focus "check the migration"
```

1. The daemon reserves the name (generated if `-name` is empty). It enforces the
   spawn limits and records the caller as parent when the caller is a registered
   session. The reservation expires if no session claims the name within 2 minutes.
2. `herdr tab create` opens an unfocused tab (focused with `-focus`) in the caller's
   workspace, with `AGM_NAME=<name>`.
3. `herdr agent start --kind <harness>` starts the agent. crush is not a herdr agent
   kind, so the command is typed into the pane instead.
4. The task is sent as the first prompt. When the spawner is a mesh session, the prompt
   addresses the result to its session ID. Renaming the parent does not redirect replies.

`-harness` defaults to `pi`. Other values are passed to herdr as the agent kind. Trust
checks apply to `codex` (`$CODEX_HOME/config.toml`, default `~/.codex`), `claude`
(`~/.claude.json`) and `agy` (`~/.gemini/antigravity-cli/settings.json`). The directory,
its symlink target or its git root must already be trusted.

## Install, refresh, uninstall and status

See [integrations.md](integrations.md) for what each target writes. In short:

- `install` with no arguments installs every target whose harness directory exists in
  `$HOME`. Re-running it is safe: the result is the same and entries are not duplicated.
- Configs record the `agm` on your `PATH` if it is this binary (a path that survives
  upgrades), otherwise this binary's absolute path.
- `status` prints `current`, `outdated` (this binary would write something different),
  `not installed`, or `foreign` (a file at a mesh-owned path that mesh did not write;
  never touched), plus `(harness not found)` when the harness directory is missing.
- Use `agm refresh` after upgrading to update only previously managed integrations.
  Open a new harness session to pick up the changes.
