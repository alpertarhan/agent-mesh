# The socket protocol

`agm` is a daemon (`agm daemon`) plus clients that talk to it over a local Unix socket:
the `agm` CLI itself, the pi/omp and opencode adapters, and the harness hooks. This
document is the wire contract for writing such a client. The CLI view of the same
behavior (commands, identity, limits) is in [cli.md](cli.md); what each installed
adapter does with the protocol is in [integrations.md](integrations.md).

The implementation lives in `internal/broker/{proto,server,broker,history}.go`; a test
fails when an operation or error code is added there without being documented here.
The protocol version is 2 (see [Versioning](#versioning)).

## Transport

- A Unix stream socket at `$AGM_SOCKET`, default `~/.agent-mesh/mesh.sock`. The daemon
  sets the socket to mode `0600`. A missing socket directory is created `0700`; an
  existing one must be private already (no access for group or other) or the daemon
  refuses to start without touching it.
- One daemon per socket, and per directory. The daemon holds an exclusive `flock` on
  `<socket>.lock` for its life; a second daemon on that socket fails to start
  (`daemon already running`). It also holds `<socket dir>/spool.json.lock`, because
  the spool belongs to the directory: a daemon on another socket there fails with
  `another daemon already uses the state in ...`. A leftover socket file without a
  lock holder is removed at startup; anything else at the socket path is left alone
  and the daemon refuses to start.
- **There is no authentication.** A session id is a claim, not a credential: any process
  that can connect can act as any session, read and ack its queue, and send as it.
  Socket file permissions are the only boundary, which is why the daemon listens on a
  Unix socket only and must never be bridged to TCP or another machine. See
  [Trust model](cli.md#trust-model).
- Auto-start is client behavior, not part of the protocol: a client dials, and if that
  fails starts `agm daemon` detached (logging to `<socket dir>/daemon.log`) and retries
  for a few seconds. The daemon has no opinion about it.
- `SIGINT`/`SIGTERM` stop the daemon and remove the socket file; any connection can
  request the same with `shutdown`. Queued mail and other state survive in
  `<socket dir>/spool.json` plus the append-only journal `<socket dir>/spool.log` in
  front of it: each accepted change is appended as one small record, and at startup
  the daemon replays the records newer than the snapshot's `journal_seq` (a torn
  last line is ignored), then compacts them into the snapshot. A snapshot without
  `journal_seq` was written by an older daemon and is newer than every record: the
  journal behind it is discarded (one log line) instead of replayed. A journal line
  that does not parse ends the replay: the file is truncated at that offset (one log
  line) and startup continues with the records before it. The journal is also
  compacted once it passes the larger of 1 MiB and twice the snapshot size, or
  10000 records. An older daemon on the same directory reads only the snapshot and
  loses what is still only in the journal. State files, restarts and the daemon's
  30 s tick are described in [cli.md](cli.md#socket-state-and-daemon-lifecycle).

For experiments, run an isolated daemon with `AGM_SOCKET` in a temp directory
([cli.md](cli.md#isolated-daemons-with-agm_socket)); never test against `~/.agent-mesh`.

## Framing

One JSON object per line (NDJSON), UTF-8, in both directions. A line is at most
1 MiB (`MaxFrame`), newline included; one byte more gets the connection closed
without a response, so clients must refuse to send such a line at all (the CLI
suggests `-ref` instead).

Three frame shapes:

```text
{"id":1,"op":"send","to":"bob","text":"hi"}                    client → daemon: Request
{"id":1,"result":{"id":"36a3...","from":"alice",...}}           daemon → client: Response
{"id":1,"result":null,"error":{"code":"unknown_target","message":"no session \"bob\"; ..."}}
{"event":"message","message":{"id":"36a3...","from":"alice",...}}  daemon → client: Event
```

- `Request.id` is chosen by the client (an integer, `int64`) and echoed in the
  matching `Response`. Use distinct ids per connection and **match responses by id**:
  events have no id and can arrive between responses, including before the response
  of the request that caused them (the `hello` mailbox replay is pushed before the
  `hello` response). Ignore frames that are neither a response to a pending id nor a
  known event kind.
- One Response per Request, in request order, while the connection stays open:
  requests on one connection are processed serially (use several connections for
  concurrency). The daemon also closes connections *without* answering: a line over
  the frame limit, a full output queue, a newer exclusive subscriber, and `bye` from
  a subscribed connection (below).
- A Response carries `result`, `error`, or both. If `error` is present, the request
  failed: ignore `result`, which a failed request may also carry (`null` or a zero
  value, e.g. from `resolve`; some failures carry none, e.g. `inbox` before `hello`).
  On success, `result` is absent for ops that return nothing (`hook_commit`,
  `requeue`, `bye`, `shutdown`); an op with nothing to show returns `null` (empty
  `inbox`, `take`, `hook_hold` or `history`, a still-pending `wait`). `error` is `{"code","message"}`:
  match on `code`; the message is human-readable and not stable.
- Events arrive only on connections registered to receive them (`hello` with
  `subscribe` or `wait`, a blocking ask, or the `wait` op). The only event kind today
  is `message`; future kinds must be ignored by clients.
- Each connection has a 256-line output queue. The daemon never blocks on a slow
  reader: a client that stops reading is disconnected. Reconnect and catch up with
  `inbox`/`history`/`show`.
- A line that is not valid JSON gets a `bad_request` Response with `id` 0. Valid
  JSON with a wrongly typed field is also `bad_request`, echoing the `id` if the
  `id` field itself parsed as an integer. An unknown op gets `bad_request` after
  `hello` and `not_registered` before it (the session check comes first).

### Request fields

Everything a Request can carry (`id` and `op` aside; the `send` fields are top-level,
not nested):

| Field | Used by | Meaning |
|---|---|---|
| `session` | `hello`, `spawn` | a [SessionInfo](#types); on `spawn` only its `name` is read |
| `subscribe` | `hello` | make this connection a subscriber |
| `wait` | `hello` | exclusive subscriber (see [Session binding](#session-binding)) |
| `to` | `send`, `resolve` | target: id, id prefix, name, or `name@harness` |
| `text` | `send` | the body; required (non-blank) |
| `attachments` | `send` | see [Attachment](#types) |
| `reply_to` | `send` | id of the message being answered |
| `expects_reply` | `send` | make this a question |
| `no_wait` | `send` | question whose reply is queued, not pushed |
| `request_key` | `send` | optional sender-scoped retry key; requires `idempotency >= 1` |
| `ids` | `ack`, `wait`, `show`, `take`, `hook_hold`, `track`, `seen` | message ids (one each for `wait`/`show`/`track`/`seen`); selection for `take` requires `take_ids >= 1` |
| `messages` | `requeue` | messages to put back |
| `limit` | `history` | max entries (default 20, max 200) |
| `with` | `history` | only messages with this peer |
| `thread` | `history` | only this message's reply thread |
| `presence` | `observe` | bounded full observation; requires `coordination >= 1` |
| `progress` | `observe` | true only for actual work progress, not a heartbeat |
| `detached` | `observe` | hook report: the observation outlives the connection (expires after 2 hours or when the harness exits) and an omitted `model` keeps the previous one |
| `task` | `task` | self-declared task; an empty object clears it |
| `role` | `role` | self-declared role; an empty object clears it |
| `lead` | `report_to` | the session id to report to; empty clears |

## Session binding

A connection starts anonymous. `hello` binds it to exactly one session id and creates
or refreshes that session's record; non-empty `session` fields overwrite the stored
ones, so a reconnecting adapter just says `hello` again. The result is
`{"id": "…", "new": true|false}`: `new` is true when this call created the record. A
daemon from before the field omits it; read that as false.

- Before `hello`, only `protocol`, `list`, `resolve`, `studio_traffic`, `studio_watch`, `studio_show`, `spawn` and `shutdown` work;
  everything else fails with `not_registered`.
- A bound connection stays bound: a later `hello` with a different session id fails
  with `bad_request` (`connection already bound`). Open a new connection to act as
  another session; one session per connection.
- `subscribe: true` makes the connection a subscriber: new mail for the session is
  pushed as `message` events, and the current mailbox is replayed first. Subscribing
  does not consume anything: mail stays queued until `ack`ed, so a crashing client
  loses nothing. Any number of subscribers may coexist.
- `wait: true` (implies `subscribe`) asks to be the **exclusive** subscriber: the
  daemon closes the previous exclusive subscriber's connection. Background waiters
  that a harness might spawn repeatedly (the Claude Code `--wait` hook) use this.
- `bye` ends the session: its subscribers are closed (the calling connection too, if
  it subscribed; it may close before the `bye` response), and the session is removed
  if its mailbox is empty and it has no `reports_to`, task or role; otherwise it is
  kept as an offline row (PID cleared) so mail and labels survive for a resumed
  session until garbage collection. Other sessions' `reports_to` pointing at it stay. A connection that did not
  subscribe survives its own `bye` and stays bound: if the session was removed, its
  later ops fail with `not_registered` until it says `hello` again with the same id;
  while queued mail still keeps the session, they keep working.
- Disconnecting (however it happens) drops this connection's subscriptions, `wait`
  registrations, and exclusive-subscriber status. Asks that were blocking on this
  connection fall back to delivering the reply to your mailbox. The session record
  itself stays until [GC](#limits-and-lifetimes-clients-observe).
- A session is live while it has a subscriber, an active presence owner, or a recorded `pid` that
  answers; a bound connection that did not subscribe is not liveness, and neither is
  a connection parked in the `wait` op (see
  [GC](#limits-and-lifetimes-clients-observe)).
  Adapters record the harness process; hooks record the nearest non-shell ancestor.
  A name sent in `hello` is used as given (collisions are possible; resolution prefers
  live sessions). Without a name the daemon derives a stable `adjective-noun` name
  from the session id.

## Operations

State-changing: `hello`, `send`, `ack`, `take`, `hook_hold`, `hook_commit`, `requeue`, `bye`, `shutdown`, `spawn`,
`observe` (ephemeral), and `task`/`role`/`report_to`/`seen` (durable).
The rest only read (or, for `wait`, register a watcher).

### `protocol`

The daemon's protocol version and capabilities. No request fields. Result:
`{"protocol":2,"bridge":1,"coordination":1,"idempotency":1,"take_ids":1,"hook_hold":1,"task_lifecycle":1,"role":1,"report_to":1,"delivery_tracking":1,"studio_traffic":1,"studio_watch":1}`. Read-only and works before `hello`. Check it before
relying on any field or op newer than protocol 1 (see [Versioning](#versioning)).
`bridge` reports the daemon's bridge behaviors (rows with `/` in their id are kept
until `MailTTL`, never `IdleTTL`, and are never woken locally); a daemon that does
not report it — v0.4.x, or an upgraded binary nobody restarted — is too old for
`agm link -bridge`, which pauses mirroring until both daemons report it. Unknown
result fields are ignorable: the number is the version, not the field count.

### `hello`

Binds the connection and registers or refreshes the session. Request: `session`
(`id` required), `subscribe`, `wait`, `presence_only` (this hello only reports presence, as a hook does on an
event that cannot carry context: it does not count as having told the agent about the mesh). Result:
`{"id":"<session id>","new":true|false}` (`new` is true when nothing has told the agent about the mesh yet:
the session is new, or every hello so far was `presence_only`). Errors:
`bad_request` (no session, blank id, an id that is not one clean line of at most
256 bytes, or the connection is already bound to another
id). Effects: may replay the mailbox as events, and may close a previous exclusive
subscriber.

### `list`

All sessions, sorted by id. Result: an array of [SessionInfo](#types) (with the
output-only `live`, `queued`, `last_seen`, `told`)

### `resolve`

The session a `send` to `to` would reach, resolved by the same rules. Result: one
SessionInfo. Errors: as for `send` targets (`unknown_target`, `ambiguous_target`,
`bad_request` for an empty target). Read-only, works before `hello`.

### `studio_traffic`

Requires `studio_traffic >= 1`. No request fields and no session: works before
`hello`, binds nothing and ignores `session`. Result: an array of the newest
[TrafficEntry](#trafficentry) objects, at most 200, oldest first, one per message the
daemon routed and still retains. Retention is that of `history` (the last 500 messages
or 4 MiB, reloaded after a restart): the op stores nothing of its own. An entry holds
`id`, `from`, `to`, `at`, `expects_reply`, `reply_to`, a `preview` of the text (its first
200 code points on one line) and, once the recipient marked the message `seen`,
`seen_at`: never a name, an attachment or a path. Local only: `agm link` refuses the op.
Read-only.

### `studio_watch`

Requires `studio_watch >= 1`. No request fields and no session: works before `hello`
and binds nothing. Result: `true`. From then on the daemon pushes
`{"event":"studio_changed"}` on this connection after anything that changed what `list`
and `studio_traffic` report; a `hello` that only refreshes `last_seen` changes nothing.
A ping carries no data: read `list` and `studio_traffic` again. The daemon forgets the
watcher when the connection closes, and an open connection counts as work for
`agm daemon -auto`. Local only: `agm link` refuses the op.

### `studio_show`

Requires `studio_watch >= 1`. `ids` holds exactly one full message id. Works before
`hello`, binds nothing. Result: the retained message in full, or `unknown_message` when
the daemon no longer retains it. Local only: `agm link` refuses the op. Read-only.

### `role`

Requires a bound session and `role >= 1`. Sets the caller's self-declared
`SessionInfo.role`: required `name` (one clean line, at most 64 bytes) and required
`description` (one clean line, at most 256 bytes). An empty role object clears it.
The broker persists it and rolls a failed write back. It changes no routing,
mailbox, task, wake or skill state. New session IDs start with no role. Errors:
`bad_request`, `not_registered`, `persistence_failed`. No response body.

### `report_to`

Requires `report_to >= 1` and a bound session. Sets the caller's `SessionInfo.reports_to` to the full id in
`lead` (one clean line, at most 256 bytes); an empty `lead` clears it. The target must be a
registered session other than the caller, and following `reports_to` from it, else the spawning
`parent`, must not lead back to the caller.
persists the change and rolls a failed write back. It is a display label: it changes no
routing, mailbox, task or wake state. When a session is removed, labels that point at it
are cleared. Errors: `bad_request` (self, or a malformed `to`), `not_registered` (the
caller or the target), `report_cycle`, `persistence_failed`. No response body. Clients
resolve names and prefixes with `resolve` first.

### `send`

Routes one message. Result: the created [Message](#types); its `id` is what the
receiver quotes in `reply_to`. State-changing. Variants:

- **Plain message**: `to` + `text`. Queued for the target and pushed to its
  subscribers.
- **Question (blocking ask)**: add `expects_reply: true`. The `send` Response returns
  at once with the question; only your client blocks. The daemon keeps the question
  open for 120 s, and the reply is later pushed **to the asking connection** as a
  `message` event whose `reply_to` is the question id. It is not queued in your
  mailbox while that connection lives; if the connection is gone by then, it falls
  back to your mailbox. Any client-side timeout is your own: after it, or after the
  daemon drops the ask, a reply is delivered to your mailbox.
- **Question with `no_wait: true`**: requires `expects_reply`. The reply is never
  handed straight to the asking connection the way a blocking ask's is: it always
  goes through your mailbox and history, where the `wait` op finds it. A subscribed
  connection of yours still gets it pushed like any other mail.
- **Reply**: `reply_to` set to a recent message id; `to` may be empty and then means
  the original sender. A reply always reaches its asker when `to` is empty or is the
  asker's exact id: it is routed by that exact id, never by name or prefix, and if the
  asker's session was garbage-collected meanwhile, the daemon recreates it as an
  offline mailbox with a generated name and queues the reply there; an open `wait`
  still gets the push. The usual checks still apply (`hop_limit`, `too_large`, the
  rate limit), and plain sends to a missing session still fail with `unknown_target`.
  The reply's `hop` is the original's plus one; past 8 the chain fails with
  `hop_limit`. `reply_to` must be one of the last 4096 routed message ids.

Optional `request_key` makes retries idempotent after negotiating `idempotency >= 1`.
Use a nonempty token of at most 128 UTF-8 bytes, without whitespace, controls or
invisible format characters. Keys are scoped to the sending session. Repeating the
same key and identical send fields returns the original Message, including its id
and timestamp, without another queue entry, push, history entry, rate charge or ask
renewal. Changing any send field with that key fails with `key_conflict`. Envelope
request ids are not part of this comparison. Keyed questions require `no_wait: true`;
use `wait` separately rather than retrying a blocking ask.

The broker retains the last **4096 accepted keyed sends**, across senders, in FIFO
order. Keys and message acceptance are committed together and survive restart,
ACK, history eviction and recipient removal. The ledger retains fingerprints and
message headers, not extra body copies; the identical retry supplies the body.
Failed sends do not reserve a key. Once a key is evicted it can create a new message:
this is a bounded per-broker guarantee, not global exactly-once delivery. In
particular, bridge forwarding remains at-least-once. An accepted send is not proof
that the receiver read it or completed a task. Clients must probe the capability;
older daemons silently ignore this field. Downgrading a daemon can discard its ledger.

`attachments` ride along: `file`, `snippet` and `context` carry inline `content`; `ref`
carries only an absolute `path` (at most 4096 bytes, no content, at most 16 per
message) and the **receiver reads that file itself**, seeing its content at read time.
The CLI only produces `ref` attachments (`agm -ref`); the other types are rendered by
receivers as inline attachments. Malformed refs fail with `bad_request`.

Checks and errors, as a client must handle them: `bad_request` (blank text, sending to
yourself, bad refs, `no_wait` without `expects_reply`), `unknown_message` (unknown
`reply_to`), `unknown_target`/`ambiguous_target` (unresolvable `to`; several matches
list `id (harness, cwd)`, live sessions preferred), `mailbox_full` (256 queued or
8 MiB of text plus inline attachment content for the target, or 64 MiB across all
mailboxes; a reply to a question the target is still waiting on is still accepted),
`rate_limited` (20 messages/min per sender, burst 10), `too_many_asks` (4 questions
pending, `no_wait` ones included), `would_deadlock` (a blocking ask that closes a wait
cycle; `no_wait` asks never do), `too_large` (encoded message event over 1 MiB − 4 KiB
with JSON escaping included; share big content as a `ref`), `persistence_failed`
(storage failed before publishing; retry after recovery), `key_conflict` (the
sender already used this request key with different send fields).

An accepted `send` is queued, pushed, archived in history, remembered for reply
routing, and counted against the rate limit, in that one request. One exception: a
reply handed straight to a blocking asker's live connection is pushed but not queued.

### `inbox`

Your oldest queued messages that fit one response frame (at least one if any are
queued). Result: array of Messages. Does not remove anything; an empty mailbox yields
`result: null`. Pair with `ack` after handling each message. Read-only. Messages
reserved for a delivery in flight (the Codex idle wake) are left out.

### `ack`

Removes messages from **your** mailbox. Request: `ids`. Result: the ids actually
removed (ids that were unknown, foreign, reserved for a delivery in flight or already
gone are silently ignored, not an error). The removal is saved before the result is
returned: a failed save answers `persistence_failed` and the mailbox is exactly as it
was, so the mail is still queued. An acknowledgement is visible through `track`; it is not an explicit `seen` confirmation.
State-changing.

### `take`

Like `inbox`, but atomically removes the returned batch (oldest first, one
frame-sized batch; the rest stays queued for the next `take`). Concurrent deliverers
cannot take the same queue entry twice; failed handoffs must requeue it. The removal
is saved before the batch is returned: a failed save answers `persistence_failed`,
nothing is taken and the mailbox is exactly as it was. Entries reserved for a delivery
in flight (the Codex idle wake) are not returned. This is not an end-to-end
exactly-once or power-loss guarantee. State-changing.

After negotiating `take_ids >= 1`, a nonempty `ids` array selects only those entries
from the caller's mailbox, still in mailbox order. Unknown, foreign, duplicate or
already-consumed ids do not add results. Unselected entries stay queued without a
consume/requeue window. **Omitting ids or supplying an empty array retains the
legacy whole-frame take**, so clients must not issue a selection request for an
empty set. Older daemons ignore this field.

### `hook_hold`

Requires `hook_hold >= 1` and a bound connection. Request: a nonempty `ids` array
selecting messages from the connection's own mailbox. Result: up to one frame
of available messages in mailbox order, or `null` if none match. Unknown, foreign,
duplicate or already held IDs do not add results. Held messages stay queued and
on disk but are not available to other deliverers. The hold ends on
[`hook_commit`](#hook_commit), disconnect, or a 30-second connection read timeout.
A daemon restart drops all holds. Older daemons without this capability leave
shell hook mail queued rather than consuming it with `take`.

Errors: `not_registered` (no registered session), `bad_request` (no IDs or this
connection already has an active hold).

### `hook_commit`

After writing the batch to its host, a shell hook commits its active hold on the
same bound connection. No request fields beyond `id` and `op`; no result. The
broker removes the batch and records `hook_written`, which confirms only the
hook's write, not receipt by the host.

Errors: `not_registered` (no registered session), `bad_request` (no active hold on
this connection), `persistence_failed` (the broker could not save the removal;
the hold is released and the mail stays queued).

### `history`

One-line [summaries](#types) of messages you sent or received, oldest first, newest
`limit` (default 20, max 200) after filtering (and possibly fewer than `limit`, so
the response fits one frame). Filters: `with` (a peer, resolved like
a target; a peer that no longer exists can be given by its exact id as it appears in
your history) and `thread` (the reply thread of one retained message you sent or
received). Read-only. Errors: `unknown_target`/`ambiguous_target` (bad `with`),
`unknown_message` (bad thread anchor).

### `track`

Capability `delivery_tracking:1`. With one exact message ID in `ids`, returns the
bound participant's local queue and delivery evidence, optional explicit
`seen_at` and latest retained direct `reply_id`. Only retained history is tracked.
`queued` can be true after redelivery; `delivery` is the last committed claim
(`taken`), acknowledgement (`acked`), shell hook write (`hook_written`), or confirmed
host handoff (`host_accepted`); otherwise `unknown`. A hook write or bridge hop does
not prove model consumption.

### `seen`

Same request and result as `track`, but only the original recipient can use it.
Persists the first explicit seen timestamp before returning success. Repeating
it is idempotent. It does not ack, reply, change tasks, or wake either party.

### `show`

One full message, by exact id, that you sent or received, from retained history or
your mailbox. Request: exactly one id in `ids`. Result: a Message. Read-only. Errors:
`unknown_message` (not yours, evicted, or wrong form).

### `wait`

The reply to a question **you** sent, usually with `no_wait`. Request: exactly one id
in `ids`. If a reply already arrived and is still retained (in history, or queued
anywhere for you), it is the result; nothing is acked or removed, even if the mail
was delivered and acked long ago. Otherwise the result is `null`: the connection is
registered, and the reply is pushed as a `message` event when it arrives. That is
also what happens when the reply was evicted from history and is no longer queued:
the `wait` then blocks until the client gives up. Lookup and registration are
atomic, so no reply is missed in between. Several `wait`s for the same question all
get the reply. Read-only. Errors: `unknown_message` (not your question, or beyond
the 4096 remembered ids).

### `requeue`

Puts messages back at the **front** of your mailbox after you `take` them and then
fail to deliver them. Request: `messages` (as returned by `take`). No result; silently
ignored if the session is gone. State-changing.

### `bye`

Ends your session (see [Session binding](#session-binding)). No request fields. A
subscribed connection is closed by its own `bye`, possibly before the response is
written — a client must not read the `bye` result on a subscribed connection: it
may never arrive, and that is not an error. An unsubscribed connection gets
`{"id":N}` and stays bound. State-changing.

### `shutdown`

Asks the daemon to exit (what `agm restart` sends). No fields, no result; works
before `hello`. The response usually arrives, then the daemon closes every
connection; treat the close as confirmation. State-changing.

### `spawn`

Reserves a name for an agent the caller is about to start, and records the caller as
its parent if the connection is bound to a session (otherwise the parent is the
user). The reserved name comes from `session.name`; empty gets a generated one.
Result: `{"name":"...","depth":N}`; `depth` is always at least 1: 1 for a user
spawn or a caller at depth 0 (user-started sessions are depth 0), the caller's
depth plus 1 below that. Errors: `spawn_limit` (8 spawned agents live or pending, or
more than 2 levels deep), `name_taken`, `not_registered` (the bound session was
garbage-collected). The reservation expires after 2 minutes; the session that then
says `hello` with that name is linked to the parent. State-changing; works before
`hello`.

### `observe`

Requires a bound session and `coordination >= 1` in the `protocol` result.
Replaces that session's ephemeral `presence`; it never writes the message spool.
`presence.state` is `idle`, `busy`, `waiting`, `error`, or `unknown`. Optional fields
are `provider`, `model`, up to eight `active_tools`, `waiting_for` (at most 80 characters, kept only
while `state` is `waiting`; for example `prompt`, `permission`, `input`), `context: {tokens, window}`,
and `metrics` for the last completed model request. No prompts, tool arguments or
transcripts belong in this observation.

Metrics contain `output_tokens`, positive `duration_ms`, nullable `ttft_ms`,
`ttft_source` (`native`, `observed`, or `unknown`), `observed_at`, and optional
`provider`/`model`. `model_source` is `response`, `request`, or `unknown`; a request
alias must not be presented as a verified resolved response model.
The daemon derives `tps` from output tokens divided by
post-first-token seconds; an unknown/zero generation window gives null TPS.
The metric timestamp describes the completed request, not the latest heartbeat.

The daemon sets `updated_at`, `state_since`, and `progress_at`. Only state changes
or `progress: true` advance progress. Presence expires after 30 seconds without an
observation or immediately when its owning connection detaches. `list`/`resolve`
then report `activity: "unknown"` and `presence.stale: true`, even if the harness PID
is alive. A new observation replaces all optional observation fields; task data is
separate. No response body. Errors: `bad_request`, `not_registered`.

### `task`

Requires a bound session and `coordination >= 1`. Sets the caller's explicitly
published task: `summary` (up to 500 visible characters), up to eight absolute,
single-line `scope` paths (4096 bytes each, 4096 bytes summed), and optional `waiting_for` (256 visible
characters). Scope paths are metadata: no files are read and no locks are taken.
An empty task object clears it. The broker sets `updated_at` and persists the task;
a failed write rolls it back. `hello` cannot overwrite another connection's task
via session fields. No response body. Errors: `bad_request`, `not_registered`,
`unknown_message`, `persistence_failed`.

With `task_lifecycle >= 1`, optional `state` is one of `accepted`, `working`,
`blocked`, `done`, paired with `request_id` (an exact, single-line message id, up to
256 bytes). A new link must name a retained message addressed to this session.
Unknown/foreign requests are rejected without changing metadata. This is one current
task snapshot, not a registry or status journal. States are explicit owner claims;
no automatic transitions or mandatory sequence is inferred from harness activity.

For the same linked task, omitted request/state/scope fields retain their previous
values. A different request needs an explicit state. Summary and `waiting_for` are
replaced on each update. The validated current link survives history-body eviction;
this does not extend message-history retention or guarantee a later `show` succeeds.
An empty object explicitly clears the whole snapshot.

Task changes never send a message, acknowledge queued mail, wake a model, or fulfill
an ask. Even `done` still requires a normal result reply. They persist atomically
with rollback on write failure. Message send keys do not deduplicate task updates:
after an uncertain task RPC, inspect the current metadata before retrying.

## Types

### SessionInfo

Identity fields are peer-supplied and printed everywhere, so `hello` reduces
`name`, `harness`, `cwd` and `pane` to one clean line (every whitespace, control and
format rune becomes a space, runs collapse, ends trim) and caps them; a name that is
empty afterwards means "no name" (the generated name applies). `id` must itself be
one clean line of at most 256 bytes, or `hello` fails with `bad_request`: ids are
identities and are never rewritten.

```json
{"id":"alpha-7","name":"alpha","harness":"pi","cwd":"~/app","pid":4213,"pane":"p3",
 "parent":"","depth":0,"last_seen":"2026-09-30T14:40:37+03:00","live":true,"queued":0}
```

| Field | Direction | Meaning |
|---|---|---|
| `id` | input (required) | session id; free-form, treated as an identity claim |
| `name` | input/output | display name, one clean line, at most 64 runes; empty input keeps the stored or generated one |
| `harness` | input/output | harness tag, one clean line, at most 32 runes, kept in lower case (e.g. `pi`, `omp`, `opencode`, `claude`, `codex`, `crush`, `agy`, `grok`) |
| `cwd` | input/output | working directory, one clean line, at most 4096 bytes; shown by `agm list` |
| `pid` | input/output | owning harness process; non-zero input overwrites, `0` keeps |
| `pane` | input/output | herdr pane, one clean line, at most 64 runes |
| `parent`, `depth` | output only | set by the daemon from `spawn` reservations |
| `last_seen` | output only | in-memory freshness used by GC; unchanged `hello` calls checkpoint it at most once per session per 30 seconds, while changes to registered identity fields are saved immediately (best effort) |
| `live`, `queued` | output only | subscriber, observing connection or live PID; queued message count |
| `connected` | output only | subscribed or observing connection attached |
| `activity` | output only | current reported state, or `unknown` when absent/stale |
| `presence` | output only | ephemeral observation including freshness and last-request metrics |
| `task` | output only | explicitly published, persisted work summary/scope/blocker |
| `role` | output only | explicitly published, persisted recurring responsibility (`{name, description}`) |
| `reports_to` | output only | session id this session reports to (`report_to`); a display label; garbage collection keeps a lead while a kept session reports to it, and readers ignore a lead that is not listed (it said `bye`) |
| `told` | output only | agent-mesh has been said to this agent in its own context (a `hello` other than `presence_only`), so no hook need introduce it |

### Message

```json
{"id":"36a30994e4632aa5","from":"beta-9","from_name":"polar-lemur","to":"alpha-7",
 "text":"auth diff is ready - review?","expects_reply":true,"hop":0,
 "at":"2026-09-30T14:40:37.998235+03:00"}
```

`id` is 16 hex characters, daemon-generated. `from_name` is the sender's display name
at send time. `attachments` and `reply_to` appear when used; `hop` counts reply-chain
depth (0 for a new conversation). `at` is the daemon's clock (RFC 3339).

### Attachment

```json
{"type":"ref","name":"review.md","path":"/home/alper/app/review.md"}
{"type":"snippet","name":"diff","content":"...","language":"diff"}
```

`type`: `file`, `snippet`, `context` (inline `content`) or `ref` (`path` only, receiver
reads it). `name` is a display name.

### Summary

One `history` entry: `id`, `dir` (`in`/`out` from your perspective), `from`,
`from_name`, `to`, `to_name`, `reply_to`, `expects_reply`, `at`, `bytes` (encoded
size), `preview` (the whole body on one line, runs of whitespace collapsed to single
spaces, cut at 160 code points with `…` appended when cut) and `refs` (names of `ref`
attachments).

### TrafficEntry

One `studio_traffic` entry: `id`, `from` and `to` (session ids), `at` (the daemon's
clock), `expects_reply` (`false` unless set), `reply_to` (empty for a new
conversation), `preview` (the first 200 code points of the text on one line) and
`seen_at` (only after the recipient's `seen`). No name, attachment or path.

### Error

`{"code":"...","message":"..."}`; see the table below.

## Error codes

| Code | Meaning |
|---|---|
| `bad_request` | malformed frame or JSON, unknown op, missing/blank fields, self-send, bad refs, `no_wait` without `expects_reply`, invalid `request_key` or a keyed blocking ask, `hello` without a session, a dirty (not one clean line, or over 256 bytes) session id, re-binding a connection, `wait`/`show` without exactly one id |
| `not_registered` | the op needs a session, but the connection has not said `hello` (or the session is gone) |
| `unknown_target` | no session matches `to`; the message lists live sessions |
| `ambiguous_target` | several sessions match; the message lists `id (harness, cwd)`, so use an id |
| `unknown_message` | `reply_to`/`wait`/`show`/`thread` id that is unknown, too old, or not yours |
| `mailbox_full` | the recipient has 256 messages or 8 MiB queued, or all mailboxes together hold 64 MiB (replies to its pending asks excepted) |
| `rate_limited` | the sender exceeded 20 messages/min (burst 10) |
| `hop_limit` | the reply chain exceeded 8 hops |
| `too_many_asks` | the sender already has 4 pending questions (with or without `no_wait`) |
| `would_deadlock` | a blocking ask would close a wait cycle; use `no_wait` |
| `spawn_limit` | 8 spawned agents already live or pending, or nesting deeper than 2 |
| `name_taken` | a live session or pending spawn already uses that name |
| `too_large` | the encoded message exceeds 1 MiB − 4 KiB |
| `persistence_failed` | a send/task update could not be saved; no message was published and task changes are rolled back; retry after storage recovers |
| `report_cycle` | `report_to` would make a session report, directly or through others, to itself |
| `key_conflict` | the sender already used this `request_key` for a different request; inspect the original message instead of blindly using a new key |

## Limits and lifetimes clients observe

The daemon's compiled-in defaults, unchanged from the [CLI tables](cli.md#limits):

| Bound | Value | On violation |
|---|---|---|
| Frame | 1 MiB per NDJSON line, newline included | connection closed (no response) |
| Message | 1 MiB − 4 KiB encoded (push event, escaping included) | `too_large` |
| Mailbox | 256 queued or 8 MiB per session; 64 MiB across all sessions | `mailbox_full` |
| Send rate | 20/min per sender, burst 10 | `rate_limited` |
| Reply chain | 8 hops | `hop_limit` |
| Pending asks | 4 per sender, 120 s each | `too_many_asks`; late replies go to the mailbox |
| Reply routing | last 4096 message ids remembered | `unknown_message` |
| History | 500 messages / 4 MiB, full bodies | `show` fails with `unknown_message`; an evicted reply is beyond `wait` too |
| Connection queue | 256 outgoing lines | slow readers are disconnected |
| Connections | 256 open at once; a further one is closed without being read | connection closed (no response) |
| First request | within 30 s of connecting | connection closed (no response) |
| Spawn | 8 live or pending, 2 levels, reservation 2 min | `spawn_limit` / `name_taken` |

A sweep runs every 30 s and removes sessions with no subscriber, no observing
connection and no live recorded PID: at the next sweep if the recorded PID is dead and the mailbox is empty, after
10 minutes idle with an empty mailbox, and after 24 hours even with queued mail. A
session with a `reports_to`, task or role is kept like one with queued mail, and so is
any session a kept session reports to, up the line.

Two consequences for clients:

- A bound connection that neither subscribed nor reported observations is not liveness, and neither is a
  connection blocked in the `wait` op. The CLI records no PID, so a CLI-only session
  is removed 10 minutes after its last `hello` or disconnect (empty mailbox; with
  queued mail it survives up to the 24-hour rule), even while one of its connections
  sits in `wait`.
- Once removed, the id resolves to nothing for plain sends (`unknown_target` at the
  sender). A reply to a question that session asked is the exception: it recreates
  the session as an offline mailbox and is delivered normally, so an open `wait`
  still gets its reply pushed.

Clients should expect a session to disappear after disconnecting, and simply say
`hello` again.

Mail leaves a mailbox only through a save that includes its removal (`take`, `ack`),
so a message is either queued on disk or handed over, never lost between the two.
The other side of that rule: a handover whose removal was not saved, because the daemon
died or the write failed, is delivered again. Dedup by message id. The Codex idle wake
keeps the same rule from its side: it reserves one batch (in memory, so a restart ends
the reservation), hands it to the app-server and removes it only after `turn/start` was
accepted. A daemon that dies between the two delivers that batch once more, and a hook
firing on the started turn does not see the reserved batch.

## Link sockets

`agm link` serves the mesh on a remote host over ssh (`-R`), for clients on the
remote host. The gate speaks this same protocol with three
restrictions; `protocol` still returns 2.

- **Op subset.** `protocol`, `hello`, `list`, `resolve`, `send`, `inbox`, `ack`,
  `take`, `hook_hold`, `hook_commit`, `history`, `show`, `track`, `seen`, `wait`,
  `bye`, `observe` and `task` are forwarded; `role` and `report_to` are not.
  Metadata mutations act only on the bound namespaced identity; scope paths are
  remote declarations, never local file reads. `shutdown`, `spawn`,
  `requeue` and unknown ops are refused. Daemon frames pass through unchanged.
- **Prefix rule.** Every session on a linked host needs an id starting with `NAME/`
  (the link's `-name`, with something after the slash). The display name must
  start with `NAME/` too after the usual one-clean-line normalization; an empty
  name becomes the id (the gate sets it), so a remote session never gets a
  local-looking generated name.
- **Stripped `hello`.** The gate rebuilds the session from `id`, `name`, `harness`
  and `cwd` only: `pid`, `pane`, `parent`, `depth` and the output fields are dropped;
  a remote pid and pane mean nothing locally. A `harness` the daemon would wake
  locally (`codex`, `crush`, `agy`) is refused, as are `ref` attachments (paths do
  not cross hosts); content attachments pass.
- **Refusals** come back on the same stream as `bad_request` with an `agm link:`
  message, and nothing is forwarded. Invalid JSON gets the same error with id 0.
  A refusal is written at once, so it can arrive before the answers to earlier
  requests: match responses by id. A request that grows past one frame when the
  gate re-encodes it (unescaped `<`, `>` and `&` stay one byte, but U+2028/U+2029
  and invalid UTF-8 still grow) is refused as `too_large` instead
  (`agm link: request too large after re-encoding`); genuinely oversized messages
  get the daemon's own `too_large`, exactly as for a direct client.

## The bridge as a client

`agm link -bridge` runs a bridge in the link process: a plain client of two daemons
(the local one directly, the remote one through the same ssh tunnel), no wire
changes. It mirrors sessions whose id has no `/` as `PREFIX/` proxy rows, relays
mail both ways under the sender's proxy identity, and maps `reply_to` pairs across
restarts in `link-NAME.map`. Two behaviors a client of the bridge will observe:

- **Delivery is at-least-once.** Sends are persisted before delivery; temporary
  `persistence_failed` responses are retried rather than bounced. Each relay
  carries its source message id as `request_key`, so a resend after a lost answer
  (a dropped tunnel, a crash between the far send and the map write) gets the
  original back from a daemon with `idempotency >= 1`; an older daemon, or a resend
  past the far daemon's key window, can still deliver a message twice. A resend the
  far daemon refuses with `key_conflict` already landed and is acked, not bounced.
  A `reply_to` whose pair the restarted bridge no longer
  knows is sent unlinked with a one-line note instead of dropped. And a relay over
  a link slower than roughly 16 KiB/s is not retried while bytes keep arriving
  (its deadline is progress-based), so a stalled-but-alive tunnel delays rather
  than duplicates.
- **The bridge finishes what it registered.** Rows it created are tracked in
  `link-NAME.rows`; if a session ends while no running bridge holds its proxy (a
  restart gap, an upgrade, a crash), the restarted bridge answers for that row's
  queued mail — each message bounces to its sender, asks get their bounce as a
  reply — acks it, and byes the row away. A row leaves the set only when a fresh
  far list shows it gone, never because a `bye` returned: a bye does not delete a
  row that still holds mail.

## Versioning

- `{"op":"protocol"}` returns `{"protocol":2,"bridge":1,"coordination":1,"idempotency":1,"take_ids":1,"hook_hold":1,"task_lifecycle":1,"role":1,"report_to":1,"delivery_tracking":1,"studio_traffic":1,"studio_watch":1}`. Call it first, on every
  connection, before using anything newer than protocol 1.
- **Older daemons silently ignore unknown request fields.** Sending a newer field to
  an old daemon looks successful while doing nothing (a `ref` would vanish, filters
  would not filter). This is why the CLI fails with `daemon_outdated` instead, and why
  `Protocol` is bumped whenever a request gains fields or ops that an older daemon
  would silently ignore, so new clients can refuse to use them there. A refusal
  restarts nothing: restart the daemon yourself (`agm restart`). Separately, the
  daemon exits on its own within 30 s when its binary was replaced or removed, and
  the next client then starts the new one
  ([cli.md](cli.md#socket-state-and-daemon-lifecycle)).
- Protocol 2 added: `ref` attachments, `history`/`show`, `resolve`, `no_wait` and
  `wait`, history filters, and the `ack` result. Protocol-1 daemons predate the
  `protocol` op itself: they answer an unknown op with `bad_request` (after `hello`)
  or `not_registered` (before it).
- Coordination is separately negotiated with `coordination >= 1`: old clients keep
  protocol 2, while new clients refuse unsupported metadata operations rather than
  silently losing fields. Presence/metadata support is distinct from bridge support.
- Idempotent sends are separately negotiated with `idempotency >= 1`. Protocol 2
  remains compatible with clients that do not send a `request_key`.
- Linked task fields require `task_lifecycle >= 1`; old daemons may silently ignore
  them, so clients must negotiate before publishing a task state/request link.
- Selected queue consumption requires `take_ids >= 1`. Without it, use legacy
  operations explicitly; never assume an old daemon honors `take.ids`.
- The Studio ops are separately negotiated: `studio_traffic >= 1` for the snapshot and
  `studio_watch >= 1` for previews, change pings and `studio_show`. A daemon without a
  capability answers that op with `bad_request` (unknown op), so check `protocol` first.
- New event kinds and response fields may be added without a bump: clients must
  ignore frames they do not recognize. Unknown request fields are accepted and
  silently dropped (not stored, forwarded or echoed).

## Worked example

Run for real against an isolated daemon (`AGM_SOCKET` in a temp directory), with two
raw connections: A subscribes as `alpha`; B registers and asks A a question; A receives
the event and replies; the reply is pushed to B's waiting connection. Timestamps are
shortened; ids are as printed. The last `inbox` shows that a `send` does not consume
the recipient's mailbox.

```console
$ export AGM_SOCKET="$(mktemp -d /tmp/agm-proto.XXXXXX)/m.sock"
$ agm daemon &                          # a real client would auto-start it
A -> {"id":1,"op":"protocol"}
A <- {"id":1,"result":{"protocol":2}}
A -> {"id":2,"op":"hello","session":{"id":"alpha-7","name":"alpha","harness":"demo","cwd":"~/app"},"subscribe":true}
A <- {"id":2,"result":{"id":"alpha-7"}}
B -> {"id":1,"op":"hello","session":{"id":"beta-9","harness":"demo"}}
B <- {"id":1,"result":{"id":"beta-9"}}
B -> {"id":2,"op":"send","to":"alpha","text":"auth diff is ready - review?","expects_reply":true}
B <- {"id":2,"result":{"id":"36a30994e4632aa5","from":"beta-9","from_name":"polar-lemur","to":"alpha-7",
      "text":"auth diff is ready - review?","expects_reply":true,"hop":0,"at":"14:40:37"}}
A <- {"event":"message","message":{"id":"36a30994e4632aa5","from":"beta-9","from_name":"polar-lemur",
      "to":"alpha-7","text":"auth diff is ready - review?","expects_reply":true,"hop":0,"at":"14:40:37"}}
A -> {"id":3,"op":"send","reply_to":"36a30994e4632aa5","text":"yes, one comment on line 12"}
A <- {"id":3,"result":{"id":"0f81ebac8655f7c0","from":"alpha-7","from_name":"alpha","to":"beta-9",
      "text":"yes, one comment on line 12","reply_to":"36a30994e4632aa5","hop":1,"at":"14:40:37"}}
B <- {"event":"message","message":{"id":"0f81ebac8655f7c0","from":"alpha-7","from_name":"alpha","to":"beta-9",
      "text":"yes, one comment on line 12","reply_to":"36a30994e4632aa5","hop":1,"at":"14:40:37"}}
A -> {"id":4,"op":"inbox"}
A <- {"id":4,"result":[{"id":"36a30994e4632aa5","from":"beta-9","from_name":"polar-lemur","to":"alpha-7",
      "text":"auth diff is ready - review?","expects_reply":true,"hop":0,"at":"14:40:37"}]}
```

B never sent a name, so the daemon generated one (`polar-lemur`, stable for that id).
B's reply arrived as an event on the same connection that asked; it was not queued in
B's mailbox. A's question stays queued until A `ack`s it (`agm -as alpha-7 inbox -ack`
from a plain shell would show and clear it).
