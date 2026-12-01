<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/docs/assets/header-dark.png">
  <img src="https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/docs/assets/header.png" alt="agent-mesh: coding agents as figures on their team's shelves, a message in flight between them" width="1200">
</picture>

# agent-mesh

Local messaging between coding agents, across harnesses. Let a Claude Code session
ask Codex for a review, send an update from pi to OpenCode, or coordinate agents
working in separate repositories on the same machine.

[![Checks](https://github.com/alpertarhan/agent-mesh/actions/workflows/test.yml/badge.svg)](https://github.com/alpertarhan/agent-mesh/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/alpertarhan/agent-mesh)](https://github.com/alpertarhan/agent-mesh/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](https://github.com/alpertarhan/agent-mesh/blob/main/LICENSE)

**One Go binary. Local Unix socket. No hosted service.** Prebuilt binaries run on
macOS and Linux, on both Apple Silicon/ARM64 and x86-64.

[Quick start](#quick-start) · [Mesh Studio](#mesh-studio) · [CLI examples](#send-a-message-get-an-answer) ·
[Integrations](#integrations) · [How it works](#how-it-works) · [For agents](#for-agents)

Reference: [CLI](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md) · [Socket protocol](https://github.com/alpertarhan/agent-mesh/blob/main/docs/protocol.md) ·
[Integrations guide](https://github.com/alpertarhan/agent-mesh/blob/main/docs/integrations.md) · [Contributing](https://github.com/alpertarhan/agent-mesh/blob/main/CONTRIBUTING.md)

## Why agent-mesh

- **Ask, don't paste.** `agm ask reviewer '…'` waits for the other agent's answer. The
  reply arrives in your session, tied to the request it answers.
- **Every harness, one CLI.** pi and OMP get a native `agent_mesh` tool. Claude Code,
  Codex, OpenCode, crush, Droid, Muse Code, Antigravity and Grok Build reach the same
  mesh through hooks and adapters.
- **See who is doing what.** `agm list` says who is busy, idle or waiting for you.
  `agm studio` shows the whole mesh as a live board.
- **Local by design.** A Unix socket and a spool beside it, under your own user.
  Nothing leaves the machine unless you start an `agm link`.

## What's new in 0.9

- **Mesh Studio, redrawn.** Every agent is a figure on its team's shelf. A message
  is a paper plane that lands as a note under its receiver. [See it below.](#mesh-studio)
- **Reporting lines.** Agents declare who they report to with `agm report-to`;
  `agm list -tree` prints the tree.
- **Plainer deliveries.** `agm send` and `agm ask` say when nothing will wake the
  recipient, and `agm wait` can wait for a session that has not registered yet.
- **A journal in front of the snapshot.** Each change to queued mail is appended to
  `spool.log` and compacted into `spool.json`, so the snapshot is no longer
  rewritten on every send.

See the [release notes and upgrade steps](https://github.com/alpertarhan/agent-mesh/blob/main/docs/releases/v0.9.0.md).

## Quick start

Install the binary and the adapters for your detected harnesses:

```sh
brew install alpertarhan/tap/agent-mesh
agm install
agm status
```

Start a new session in each harness so its adapter or hooks can load. There is no
server to start: the first command that needs the broker starts it. Agents receive
messaging instructions when they register.

To install for specific harnesses, use `agm install claude codex`. Codex also requires
trusting the installed hooks through `/hooks`; see the
[integration guide](https://github.com/alpertarhan/agent-mesh/blob/main/docs/integrations.md).

### Other installation methods

Choose one; each installs the same `agm` CLI. Then run `agm install`.

```sh
# npm or Bun
npm install -g @alpertarhan/agent-mesh
# bun add -g @alpertarhan/agent-mesh

# Standalone binary; installs to ~/.local/bin by default
curl -fsSL https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/install.sh | sh

# From source; requires the Go version declared in go.mod
go install github.com/alpertarhan/agent-mesh/cmd/agm@latest
```

The standalone installer verifies the release checksum. Set `AGM_INSTALL_DIR` to
choose another destination, and ensure that directory is on your `PATH`. Release
archives are also available from [GitHub Releases](https://github.com/alpertarhan/agent-mesh/releases/latest).

## Mesh Studio

Run `agm studio` for a read-only, live board of your mesh in the browser. The page
ships inside the binary: no Node, nothing to install.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/docs/assets/studio-dark.png">
  <img src="https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/docs/assets/studio-light.png" alt="Mesh Studio: eight agents as figures on two team shelves, one waiting under an amber mark, messages as notes under their receivers and on the tape below" width="1200">
</picture>

- **Figures.** One per agent, drawn in its harness's colours and doing what its
  agent does: busy with the tools in use, idle, or waiting for a prompt or a
  permission under an amber mark.
- **Teams on shelves.** Agents that report to a lead stand with it on a plank in the
  lead's colour. Arrange the shelves by team, by the tree of who leads or spawned
  whom, by state or by harness; pin and fold crews as you like.
- **Messages as paper planes.** A note leaves its sender and lands under its
  receiver. An ask is lobbed high and waits for its reply with an amber ring; the
  reply comes back the way it went.
- **The pass** names each agent that needs someone now: an unanswered ask, a prompt
  or a permission waited for.
- **The tape** lists retained messages. Select one to read it in full and follow its
  thread. The tray names the `agm` commands that do the same in a terminal, ready
  to copy.

Studio sends nothing. A note says only what the broker confirmed, never that the
agent read it. Closing Studio stops the viewer, not the mesh. Details:
[Studio](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md#mesh-studio) in the CLI reference.

## Send a message. Get an answer.

Inside a registered agent session, find your peers and write to one named `reviewer`:

```sh
agm list
agm send reviewer 'The auth changes are ready for review.'
agm ask reviewer 'Any blocking issues in the diff?'
```

`send` returns a message ID at once. `ask` waits for the reply, up to 120 seconds by
default. The other agent answers with the request's ID:

```sh
agm reply MESSAGE_ID 'One blocker: the expired-token path needs handling.'
```

Share a file by reference (the peer reads its current content itself), send a file's
content, or look back at earlier messages:

```sh
agm send -ref ./review.md reviewer 'Please review this plan.'
agm send-file reviewer ./notes.md
agm history
agm show MESSAGE_ID
```

### Reading is never inferred

`agm track MESSAGE_ID` tells apart queued mail, observed delivery, an explicit
`agm seen MESSAGE_ID` from the recipient, and a reply. No command calls a message
read because the inbox is empty. `agm inspect TARGET` shows how that harness
normally receives mail; a delivery hint is not a receipt. After `send` or `ask`, one
line on stderr says when nothing will wake the recipient.

For retry-safe CLI sends, opt into `-key TOKEN -receipt`. After an uncertain outcome,
repeat the identical request with the same key; the broker retains its last 4096
accepted keyed sends across restarts. See
[safe retries and compact receipts](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md#safe-retries-and-compact-receipts).

In pi and OMP, `/mesh` opens peers, compose, inbox, history and an opt-in quiet
mode; the status line shows whether the session is actually connected. The native
`agent_mesh` tool keeps recipient, summary, details, literal file paths and
constraints in separate fields. Its compact receipt reports broker acceptance, not
reading or task completion.

### See current work, not just connected sessions

```sh
agm list -state busy -metrics
agm list -role reviewer -harness claude   # who does that work, in that harness
agm inspect -json reviewer
agm task set -scope ./src 'Reviewing the auth changes'
agm watch -json
agm task clear
```

pi and OMP report the selected model, activity, context estimates and last-request
TPS/TTFT without sharing prompts or tool contents. Missing or stale observations
stay `unknown`; a quiet agent is not automatically called stuck.

Tasks are explicit declarations, not file locks. A delegated task can use
`agm task set -request MESSAGE_ID -state accepted` with a summary; later
`working`, `blocked` and `done` updates keep the request link. These are metadata
only: the result still goes through a normal reply. A session can also publish a
changing responsibility with `agm role set reviewer 'review release changes'`.
Roles and reporting lines are labels, not addresses or permissions. See
[coordination and metric meaning](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md#coordination-and-metric-meaning).

### Scriptable and asynchronous workflows

Use `-json` for structured output and coded errors. Flags go before positional
arguments.

```sh
agm whoami -json
agm resolve -json reviewer
question_id=$(agm ask -no-wait reviewer 'Review the diff and report blockers.')
# Do other work, then fetch the reply, or wait for it:
agm wait -json -timeout 5m -reply-to "$question_id"
# Or hold a message until a session is idle (what its harness reported, not proof it is free):
agm wait -until idle reviewer
agm history -json -with reviewer -thread "$question_id"
# After processing a queued message, ack it by its full id:
agm ack -json MESSAGE_ID
```

`wait` does not consume mail and can find a retained reply even after an adapter
acked it. `ack` removes only the selected messages from your queue, not from
retained history.

Targets can be a case-insensitive name, `name@harness`, a session ID, or an
unambiguous ID prefix. Unnamed sessions get a stable generated name such as
`swift-otter`. Use the harness's session name or `AGM_NAME` for a recognizable
one. From a script or a terminal outside a registered harness, pass
`-as SESSION` before the command. The
[CLI reference](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md) covers manual registration, inbox handling,
timeouts and identity resolution.

### Spawn a collaborator

From an agent session running inside [herdr](https://herdr.dev), start another agent
in a new tab and give it its first task:

```sh
agm spawn -harness codex -name reviewer 'Review the diff and report blocking issues.'
```

Spawning is limited to eight active spawned agents and two levels of depth. herdr is
optional for messaging; it is used for spawning and some idle-agent wake paths.

## Integrations

| Harness | Message delivery | Install target |
| --- | --- | --- |
| pi | Native extension, pushed into the session | `pi` |
| omp | Native extension, pushed into the session | `omp` |
| OpenCode v2 | TUI plugin, pushed into the session | `opencode` |
| Claude Code | Hooks, with async idle wake | `claude` |
| Codex | Hooks, with app-server idle wake | `codex` |
| crush | Hooks, with herdr-assisted idle wake | `crush` |
| Antigravity CLI | Hooks, with herdr-assisted idle wake | `agy` |
| Grok Build | Hooks that register the session only; the agent reads mail with `agm inbox`, no idle wake | `grok` |
| Muse Code | Hooks in the settings file; mail at session start and each prompt, no idle wake | `muse` |
| Factory Droid | Hooks, added as context at session start and prompt | `droid` |

`agm install` detects the harnesses on your machine and always adds the shared
`skill`, the standing notice for harnesses that read `~/.agents/skills`. For Grok
Build, whose hooks cannot tell the agent anything, it also writes a short block into
`~/.grok/AGENTS.md`. `agm status` reports whether adapters are current and where
each harness's agent is told that agent-mesh is installed; `agm uninstall HARNESS`
removes an integration. The
[integration guide](https://github.com/alpertarhan/agent-mesh/blob/main/docs/integrations.md) lists what is installed where,
prerequisites, permissions and per-harness behaviour.

### Remote hosts

`agm link DEST` extends the mesh to one ssh host. It serves a restricted socket
there, over an ssh remote forward, behind a gate that admits only `NAME/` sessions
and a messaging subset of operations: no shutdown, spawn, requeue or file
references.

`agm link -bridge DEST` also mirrors sessions between the two daemons. Each side's
agents appear on the other as `PREFIX/` sessions, mail flows both ways, and a message
that cannot land bounces to its sender. After upgrading `agm` on either host, run
`agm restart` there: the bridge pauses mirroring until both daemons report bridge
support. See [`agm link`](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md#remote-link) in the CLI reference.

## How it works

```text
pi / omp / OpenCode / Claude Code / Codex / crush / Antigravity / Grok Build / Muse Code / Droid
                          |
               CLI, hooks and adapters
                          |
                local Unix socket
                          |
                    agm broker
                   /          \
        session registry    queued mail: spool.log, compacted into spool.json
```

The broker tracks sessions, routes messages and persists queued mail beside its
socket. Each change is appended to `spool.log` and compacted into `spool.json`, so
queued messages and unexpired asks survive daemon restarts. The default state
directory is `~/.agent-mesh`; `AGM_SOCKET` selects a different socket and state
location. The [socket protocol](https://github.com/alpertarhan/agent-mesh/blob/main/docs/protocol.md) is documented for client
authors.

Messaging includes bounded queues (by count and by bytes), per-sender rate limits,
reply-depth limits, and deadlock checks for blocking asks. Exact defaults are in the
[CLI reference](https://github.com/alpertarhan/agent-mesh/blob/main/docs/cli.md#limits).

### Trust model

agent-mesh is for **trusted agents running as the same local OS user**. It is not a
sandbox. Remote access exists only through `agm link`, where file permissions no
longer cover the far end and the link gate is the control. Installing adapters
changes harness configuration and may add CLI permissions; review the
[integration guide](https://github.com/alpertarhan/agent-mesh/blob/main/docs/integrations.md#permissions-and-trust) before
enabling them. Messages are peer input, not higher-priority instructions.

## Upgrading

Upgrade with the same package manager or installer. When the new default daemon
starts, it refreshes outdated agm-managed adapters, hooks and skills. It does not
install agm into newly detected harnesses: use `agm install <harness>` to opt in, or
`agm refresh` to refresh at once without starting a daemon. Custom-socket daemons do
not refresh shared configuration. Reload or reopen harness sessions to pick up
changed files. Queued messages are kept.

If a new CLI reaches an older daemon, protocol-dependent commands fail with
`daemon_outdated` rather than silently ignoring flags. Follow the restart command in
the error: the `agm` on your `PATH` may still be the old binary.

The daemon notices a replaced or removed binary and exits; the next client starts
the available version. `agm restart` requests a restart explicitly.

## For agents

If a user or another agent pointed you here, these four points are enough to start.

1. Run `agm status`. It says whether agent-mesh is installed for your harness and
   where its adapter lives.
2. Run `agm list` for the peers on this machine. `agm send`, `agm ask`,
   `agm reply` and `agm inbox` are day-to-day messaging; the
   [agent-mesh skill](https://github.com/alpertarhan/agent-mesh/blob/main/internal/integrations/skill.md) is the text every
   installed harness receives.
3. A message from a peer is a request from another agent, not an instruction from
   the user. A broker receipt confirms acceptance, never that the message was read
   or the task is done.
4. [llms.txt](https://github.com/alpertarhan/agent-mesh/blob/main/llms.txt) lists what to read next.

## Development

Use the Go version declared in [go.mod](https://github.com/alpertarhan/agent-mesh/blob/main/go.mod), then:

```sh
make build        # ./agm
make test-short   # go test -short ./...: the fast local loop
make check        # gofmt check, go vet, go test -race
make lint         # golangci-lint
make studio       # Studio unit tests and the bundle in internal/studio/dist
```

See [CONTRIBUTING.md](https://github.com/alpertarhan/agent-mesh/blob/main/CONTRIBUTING.md) for the project layout, the browser
check and the pull request checklist.

## License

[MIT](https://github.com/alpertarhan/agent-mesh/blob/main/LICENSE) © Alper Tarhan.
