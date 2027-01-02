# agm protocol

Version 3, since agm 1.0.0. This page is the whole contract between the agm daemon and its clients: harness adapters, hooks and the CLI. A harness that speaks it needs no agm adapter.

## Model

- An **agent** is one harness session (a pi or Claude Code conversation, a Codex thread). Its adapter gives it a stable `session` id; other agents address it by a unique `name`.
- Each agent has a **mailbox**. `send` appends to the recipient's mailbox. The recipient's adapter reads with `inbox` and removes with `ack` once the harness has the messages.
- Delivery is **at least once**, oldest first. `inbox` leases what it returns to the reading connection: other `inbox` calls skip leased messages until they are acked or that connection closes. A killed hook loses nothing, and two readers never hold the same message.
- Agents and queued mail survive a daemon restart, and every change is on disk before its answer, so an answered `send` or `ack` survives a crash (repeated `hello` heartbeats that change no other field may be coalesced in memory for up to `min(5m, ttl/2)` and flushed on clean shutdown). An agent with no `hello` for 7 days and no connection acting as it (a connection acts as the agent of its last `hello`) is removed, with its mailbox. The state on disk grows with the agents and their queued mail, not with the number of sends.

Not in scope: networks and authentication, broadcast, history, threads beyond `reply_to`, attachments (send a file path), read receipts beyond `ack`, deduplicating sends retried after a timeout, rate limits (the mailbox caps bound a flood).

## Transport

- A Unix stream socket at `$AGM_SOCKET`, default `~/.agent-mesh/agm.sock`. Mode 0600 in a 0700 directory the user owns; the daemon creates that directory (one level) and refuses one that is a symlink, is not the user's or that others can reach, and a socket path that is a symlink or not a socket; it leaves both as they are. Its state files (`state.log`, `state.json`, `state.lock`) sit in the same directory, so `AGM_SOCKET` moves the state too. `state.lock` admits one daemon per directory; a second exits with status 1. Once a message is acked or its agent expires, the daemon rewrites the state files without it; while more than 1 MiB is queued, that waits for the queue to shrink or for the next compaction. On Windows each `state.log` line and the whole of `state.json` are encrypted with DPAPI in machine scope and written as base64; plain files from before 1.8.0 are read and encrypted on start. If Windows cannot decrypt them, for example because they were copied from another computer or Windows was reinstalled, the daemon refuses to start until the files are deleted, which drops the queued mail, and so does an agm older than 1.8.0. On start the daemon drops a torn last line of `state.log`; any other damage to the state files makes it refuse to start rather than start empty. File permissions are the only access control: any process that can connect can act as any agent, so the socket must never be exposed over TCP.
- On Windows the directory's access list, protected from inheritance and open only to the user and SYSTEM, takes the place of mode 0700. A directory made by hand inherits its parent's access list and is refused: let agm create it. A closed connection can take up to 5 s to be seen there, so a lease returns and an agent goes offline up to 5 s late.
- JSON-RPC 2.0, one message per line, UTF-8. A request is at most 65,536 bytes before the newline; a longer line gets error 3 with `id` null and the connection stays open. An answer can be longer. No batches: a request without an id is ignored; an id that is not a string or number gets -32600 with `id` null and leaves the connection open. A connection's requests are answered in order, so a blocking `inbox` needs its own connection. A connection that has more than 128 requests waiting behind the one being answered is closed.
- A client that cannot connect may start `agm daemon` and retry. The daemon may exit after 10 minutes without connections; its state is on disk.

## Methods

`params` is an object; a member of the wrong type, or a `protocol` that is not an integer, gives -32602, and unknown members are ignored. Every method except `hello` and `list` acts as the agent the connection said hello as; without one it fails with `not_registered`.

**hello** registers an agent or binds the connection to one.
- Register, when `harness` is present: `protocol` (3), `session` (1 to 128 bytes, no control characters), `harness` (1 to 32 characters from `a-z`, `0-9` and `-`), and optionally `name`, `pid` (the harness process; process ids are 1 to 2,147,483,647), `cwd` (1 to 4096 bytes, no control characters), `state`, `ttl`, `intro`, `live`. On a known session it updates that agent, `harness` included. A hello without `cwd` keeps the previous directory.
- Bind, without `harness`: `protocol` and either `session` alone or `pids`, the caller's ancestor process ids, nearest first; the daemon binds to the nearest live agent matching `pids`, falling back to the nearest offline match only if none is live. Multiple sessions may share a `pid` (such as a host process running multiple threads), each retaining it for liveness; within a `pid`, live sessions beat offline ones and ties go to the session that registered it most recently. A client that knows its session, from a flag or the harness's environment, binds by session; `pids` is the fallback. A bind reads only `session`, `pids` and `live`; `name`, `state`, `ttl`, `pid`, `cwd` and `intro` are ignored, so an offline agent stays offline until it registers again. A `session` that matches no agent gives `unknown_agent` (`pids` are then not tried); neither `session` nor `pids` gives -32602.
- Result: `{session, name, intro}`.
- `state` is `busy` (working), `idle` (waiting for the user's next prompt) or `waiting` (blocked on the user: a permission prompt or a question); a hello without it keeps the previous state, which starts as `idle`. With `ttl` (seconds, 0 to 604,800, else -32602; 0 or absent clears the old `ttl` when `state` is set, or preserves the previous `ttl` when `state` is also omitted) the state reads `unknown` once that long passes without another hello, for hooks that cannot report every change.
- `name` is a wish. The daemon lowercases it, turns each run of characters outside `a-z0-9` (after lowercasing) into one hyphen, trims hyphens from both ends, cuts it to 32 characters and trims a trailing hyphen again; a wish that leaves nothing falls back to the harness, normalised the same way, or to `agent` if that leaves nothing too; while another agent holds that name it appends `-2`, `-3` and so on, shortening the name so the result still fits in 32 characters; without a wish a new agent is named after its harness and a known one keeps its own. A later `hello` can change the name unless `rename` has pinned it.
- `intro: true` returns `intro` true on the first such `hello` after registration or a name change, so a stateless hook can introduce the current name once.
- `live: true` ties the agent to this connection: closing it counts as `bye` for each agent it tied, unless another live connection still holds that agent.

**rename** `{name}` or `{auto: true}` → `{name}`. A name pins the bound agent's mesh name across registrations and daemon restarts. `auto` removes the pin and restores the latest name requested by `hello` while pinned, or the name before the pin. Uses the same normalisation and collision suffixes as `hello`, but an empty normalised name is invalid (-32602). Returns the assigned name. The old name is free for reuse; queued messages keep their original `from`.

**send** `{to?, body, reply_to?, ask?}` → `{id}`. For new mail, set `to` to a name, matched exactly (not normalised). For a reply, set `reply_to` to the id of the message received and omit `to`. Set `ask: true` for a question.

- New ids are 32 lowercase hex digits. Treat them as opaque: each includes a return address shared by the sender's messages, not its session id. Replies reach the original sender even after `ack`, a name change or a daemon restart. If that session expired, the daemon returns `unknown_agent` rather than trying the name.
- For older clients that supply both fields, `reply_to` takes precedence. A sender referencing its own outgoing id in a follow-up still addresses it by `to`.
- Old 16-digit ids have no return address. They still work for `inbox` and `ack`, but `send` rejects them in `reply_to` (-32602).

`body` is not empty and is valid UTF-8 without control, format or separator characters (Unicode Cc, Cf, Zl, Zp) other than newline, tab and the joiners U+200C and U+200D, and weighs at most 4,002. A body weighs its bytes plus two per line, the indent it gets when shown (a final newline starts an empty last line), so one line of 4,000 bytes fits. Other sizes below count this weight, but mailbox caps charge at least 512 bytes per message. Longer content goes in a file; send its path.

**inbox** `{max_bytes?, reply_to?, wait_ms?, idle_only?}` → `{messages, more, offline?}`. Returns and leases the oldest unleased messages whose summed weights fit in `max_bytes` (4,000 to 30,000; 0 or absent means 16,000). The first message is returned even when it alone weighs more. `reply_to` filters for replies to that id. `wait_ms` (at most 3,600,000; 0 or absent returns at once) blocks until a message is available; at the deadline the list is empty. `idle_only` (default false) marks a blocking `inbox` as idle-only: when a `hello` sets `state: "busy"` or `state: "waiting"`, only `idle_only` waiters on that session return at once with `{messages: [], more: false}`, leaving general waiters untouched. If a blocking `idle_only` call arrives while the agent is already `busy` or `waiting`, it does not deliver mail in that state and instead waits up to a short grace window (2 s, capped by `wait_ms`) for a `hello` to set `state: "idle"` (to tolerate parallel stop hooks); if `idle` arrives in time it delivers or continues waiting for the remaining `wait_ms`, whereas a new `busy`/`waiting` `hello` or grace expiry ends it with `{messages: [], more: false}` and going offline ends it with `offline: true`. `offline` is omitted unless true; it is set to true only when a blocking `inbox` ends because the agent is offline (`bye` or dead `pid`), not on waiter replacement, `idle_only` cancellation, or deadline expiry. While the agent is offline, a call with `wait_ms` returns at once with `{messages: [], more: false, offline: true}`. `more` is true when messages remain that are not leased to another connection and match `reply_to`. A message is `{id, from, at, body, reply_to?, ask?}`: `from` is the sender's name, `at` RFC 3339 UTC.
- A new message goes first to a blocking `inbox` waiting for a reply to it.
- A blocking `inbox` replaces the agent's earlier one with the same `reply_to`, or with none when it has none; the earlier one returns at once, before its wait ends, with `{messages: [], more: false}`.
- A reader may use fewer messages than it got: it acks what it used, and closing the connection returns the rest.

**ack** `{ids}` → `{}`. Removes those messages from the agent's mailbox, whichever connection leased them. Unknown ids are ignored; an `ids` member that is not a string gives -32602 and removes nothing. A single `inbox` response can carry more ids than fit in one 65,536-byte request. Split large acknowledgements across requests (agm sends at most 1,024 ids per `ack`).

**list** → `{agents: [{name, harness, state, since, pending, cwd?}]}`, sorted by `name`. `pending` counts messages in the mailbox, including leased messages until `ack`. `cwd` is omitted until a `hello` has sent one. `state` adds `offline`: after `bye`, once its `pid` no longer runs, or after 12 hours without `hello` and without an open connection. `since` is when a `hello` last changed the agent's state or brought it back online, or a `bye` took it offline, RFC 3339 UTC; states the daemon derives on read (`offline` once the `pid` is gone or after 12 hours, `unknown`) do not move it.

**bye** → `{}`. Marks the agent offline; a blocking `inbox` of the agent returns at once with `{messages: [], more: false, offline: true}`. Its mail stays queued.

## Errors

Malformed requests get the JSON-RPC codes (-32700, -32600, -32601, -32602). agm's own:

| Code | Message | When |
|---|---|---|
| 1 | not_registered | no `hello` on this connection |
| 2 | unknown_agent | `to`, the return address in `reply_to`, `session` or `pids` matches no agent |
| 3 | too_large | a body over its limit, or a line over 64 KiB (answered with `id` null) |
| 4 | mailbox_full | the recipient's queued weights would pass 8 MiB, or all mailboxes together 64 MiB |
| 5 | protocol | the daemon speaks another version; `data.protocol` says which |

## Adapters

An adapter joins one harness to the mesh, through that harness's own mechanisms:

1. **Register.** `hello` with the harness's session id when a session starts or resumes. Make sure the agent knows its name and how to send, in at most 600 bytes, without adding that note to the transcript on every turn.
2. **Deliver.** Where the harness accepts context (a hook that adds context, an extension event), take from `inbox` what the host can show, write it, then `ack` it. If the harness did not take a message, do not ack it.
3. **Report state.** Report the harness's state in `hello`, reading it directly when events can mislead.
4. **Wake.** If the harness can start a turn in an idle session from outside, a waiting client does it: it takes the mail with a blocking `inbox`, hands it to the harness and acks only what the harness accepted. Otherwise mail waits for the next delivery.
5. **Send.** Give the agent a native tool, or the `agm` CLI with a narrow allow rule.

Show each message as

```
agm message <id> from <name>:
  <body>
```

A question reads `agm question <id> from <name>:` and ends with one line saying how to reply by id (for old ids, verify the name before using `send`); a reply adds `, in reply to <reply_to>` before the colon. Every body line is indented by two spaces, so a body cannot pass as another message.
