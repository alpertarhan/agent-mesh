# Harnesses

See the [adapter contract](protocol.md#adapters) for the duties shared by every harness.

## What every adapter does

- Register: `hello` at start or resume, `bye` at the end. With no end event, the daemon marks the agent offline once the harness process is gone.
- Deliver: a hook answer carries at most 16,000 bytes, or 8,000 from a Claude Code, ZCode or synchronous Codex hook (Codex's wake waiter carries up to 16,000); the rest of the mail waits for the next event. When no intro is attached, hook deliveries prefix peer mail with a short reminder that messages come from other agents, not the user.
- `agm inbox --wait` blocks until mail arrives, prints it, acks it and exits; it waits past the protocol's one-hour limit and reconnects if the daemon restarts. A second waiter for the same session queues behind the first. When the session goes offline it exits with a line that says not to start it again. Mail it has printed is acked, so if the session ends before the agent reads the output, that mail is gone. It is Unix-only (refused on Windows).
- `agm rename NAME` changes only the mesh name of the session `agm whoami` identifies, not its title in the harness. `agm rename --auto` restores the last name the adapter supplied, or the previous automatic name if the adapter has not supplied another one. Both forms require a bound session and neither is pre-approved.
- `agm reply ID 'text'` uses the message id, not the name in the header. An older adapter's `agm reply NAME ID 'text'` still works with a new id; the CLI ignores the name.
- An `agm` command acts as the agent `-as` names, else the first of `CODEX_SESSION_ID`, `CODEX_THREAD_ID`, `ANTIGRAVITY_ROOT_CONVERSATION_ID`, `ANTIGRAVITY_CONVERSATION_ID`, `GROK_SESSION_ID`, `MUSE_SESSION_ID`, `ZCODE_SESSION_ID`, `PI_SESSION_ID` and `OPENCODE_SESSION_ID` that is set, else the agent of its nearest ancestor process. Child processes inherit these variables, so a harness started from another harness's shell, or in a tmux server an agent started, can act as that outer agent: start harnesses from a clean shell.

## What `agm install` does

`agm install` with no arguments sets up every harness whose directory exists and the shared skill. `agm install NAME...` sets up the ones you name and `agm uninstall NAME...` removes them; `agm uninstall` with no names removes every harness and the skill. Names: `pi`, `omp`, `opencode`, `claude`, `codex`, `crush`, `agy`, `droid`, `grok`, `muse`, `zcode`.

- The skill ([skill.md](../internal/integrations/skill.md)) is installed with every harness that reads it: as `~/.agents/skills/agent-mesh/SKILL.md` with pi, omp, OpenCode, Codex, crush, Grok Build, Antigravity CLI, Muse Code and ZCode (and on a bare `agm install`), and as `~/.claude/skills/agent-mesh/SKILL.md` with Claude Code. Uninstalling named harnesses keeps the shared skill, since another harness may still use it; `agm uninstall claude` removes Claude's copy.
- A file agm owns carries `MESH_INTEGRATION_ID=<target>`. Install overwrites it and uninstall deletes it. A file at that path without the marker is left alone and reported as foreign.
- A shared config is edited in place, `crushrc` and `.grok/AGENTS.md` included. agm recognizes its own entries by content, so a moved binary updates them instead of duplicating them; other entries are kept. JSON is rewritten as two-space JSON with sorted top-level keys; a nested value keeps its tokens and order, and a top-level key that appears twice keeps its last value. A JSON config that is not plain JSON (comments, for example), or a symlinked one, is refused, not rewritten. Outside Windows, `agm install` refuses an agm path that contains whitespace or shell metacharacters.
- Install writes to the default paths below, not to overridden ones such as `XDG_CONFIG_HOME` (except Codex, which honors `$CODEX_HOME`).

All paths are under `$HOME`. `<bin>` is the absolute path of the agm that ran `install`. Hooks and pre-approvals name it: a bare `agm` found on `PATH` still runs, but is not pre-approved.

On Windows the paths are under `%USERPROFILE%`, and `agm install` sets up omp, OpenCode, Claude Code and the skill. pi is refused, since it runs on Node, which cannot connect to a Unix socket there; the other harnesses are refused as not supported yet. Bash and PowerShell quote a path differently, so hooks, the skill and the adapters' hints run `agm` by name, and nothing is pre-approved. Install therefore refuses unless the `agm` on `PATH` is the one that ran it or prints the same version; it must also be on the `PATH` the harness starts with. In `cmd.exe` a bare `agm` finds an `agm.cmd` or `agm.exe` in the current directory before `PATH`; PowerShell and Git Bash search only `PATH`. See the [Windows install instructions](../README.md#install).

## pi and omp

Installs `.pi/agent/extensions/agent-mesh.ts` or `.omp/agent/extensions/agent-mesh.ts`: one extension for both. No shared config is edited, and nothing is pre-approved.

- Register: on `session_start` with the harness pid, and on omp also on `session_switch`, since `/new`, `/fork` and `/resume` end a session with no `session_shutdown`; on `session_shutdown` it closes its connections, which marks the agent offline. It starts the daemon if the socket is missing, and refuses one in a directory that is not this user's or that others can reach. The session name takes precedence over `AGM_NAME`. On omp, titles marked `auto` are ignored.
- Sessions without a UI do not join the mesh: print and JSON mode (`-p`), and the subagents an extension makes in-process, which both harnesses bind with no UI. They do not register, get no introduction or mail, and the `agent_mesh` tool there says so and points to the CLI, which acts as the session that did join. Interactive and RPC sessions join. An RPC process that a joined agent started directly is a delegate and does not join; a subagent in a terminal pane, or one a server starts, is a session with a UI of its own and joins.
- Deliver: mail is pushed as a custom message, acked after the host's `message_end` and a completed turn. A steer the run ends without, such as one cleared with Esc, is shown again on the next turn.
- Wake: starts a turn in an idle session; a busy session gets a steer.
- Send: the native `agent_mesh` tool with `send`, `ask` and `reply`, or the CLI. The tool's `ask` returns at once, like `agm ask --async`. Set `to` for `send` and `ask`; for `reply` set `reply_to` to the message id instead.
- `AGM_BIN` overrides the binary it runs.
- Windows: omp only, which runs the extension on Bun. The extension cannot read a directory's owner or access list there, so it uses only the default socket directory and refuses a custom `AGM_SOCKET`. Send with the `agent_mesh` tool: omp runs shell commands in Git Bash, whose path conversion rewrites path-like arguments such as `/review done`.

## OpenCode

Installs `.config/opencode/agent-mesh/tui.js` and adds `"./agent-mesh"` to `plugins` in `.config/opencode/cli.json`. It needs OpenCode v2. Nothing is pre-approved.

- Register: the root session selected in the TUI. Switching sessions disconnects the old one; its mail stays queued until a TUI selects it again.
- Deliver and Wake: `session.synthetic` with `delivery: "steer"`, through the client OpenCode gives the plugin, steers a busy session and starts an idle one. A failed call is retried in order while the session stays selected. If you press Esc during a run that received mail, the next batch waits for another run to finish rather than restarting the one you stopped.
- Send: the CLI. Shell commands run in OpenCode's shared server, so the CLI cannot infer the session from its ancestry; the plugin instructs the agent to start every command with `agm -as <session id>`, and the CLI also binds by `$OPENCODE_SESSION_ID` when the shell tool sets it.
- The plugin talks only to the server hosting its TUI, the background service or a `--standalone` one, and never starts another.
- Windows: the plugin runs on Bun and, as on omp, uses only the default socket directory. The agent's `agm` commands need PowerShell 7 (`pwsh`) on `PATH`: Windows PowerShell 5.1 drops double quotes from a native command's arguments, so `a "quoted" word` arrives as `a quoted word`. `agm install opencode` says so when `pwsh` is missing.

## Claude Code

`agm install claude` runs `claude --version` once and gates newer hook features so older builds do not reject `.claude/settings.json` or block on `Stop`:

- `>= 2.1.69`: adds the second `Stop` hook (`--wait`, `asyncRewake: true`, timeout 3600 s). Earlier or unknown versions omit it and strip any stale `--wait` handler (uninstall always strips it, even if `claude` is not on `PATH`).
- `>= 2.1.78`: adds `StopFailure` (reports `idle` on API or turn errors).
- `>= 2.1.85` (Unix): adds `"if": "Bash(<bin> *)"` to `PreToolUse` so Claude skips invoking the hook for other Bash commands.
- `>= 2.1.118`: selects `PostToolBatch` instead of `PostToolUse`.
- `>= 2.1.335`: adds `Interrupt`.
- An unknown version gets `PostToolUse` and none of the gated additions above. Rerun `agm install claude` after changing Claude versions.

Edits `.claude/settings.json`: the version-gated hooks above plus `SessionStart`, `UserPromptSubmit`, `PreToolUse` (Unix only, matcher `Bash`), `Stop`, `Notification`, `PermissionRequest` and `SessionEnd` (`<bin> hook claude`, timeout 30 s, 3 s for `SessionEnd`). `PreToolUse` approves, with no prompt, a single Bash command that starts with `<bin>` (optionally `-as <session id>` for this session) and one of `list`, `send`, `ask`, `reply`, `inbox` and `whoami`, with bare-word or quoted arguments (a single-quoted argument may not contain a backslash; chaining, pipes, redirects and substitutions never match). Install and uninstall remove the `permissions.allow` entries that earlier versions wrote and name each one on stderr. Other `agm` commands follow Claude's normal permissions.

- Name: unless `AGM_NAME` is set, `SessionStart` and `UserPromptSubmit` pick up the [custom `session_title`](https://code.claude.com/docs/en/hooks#sessionstart-input), not the generated title.
- Before use, accept Claude's [workspace trust](https://code.claude.com/docs/en/hooks#workspace-trust) dialog for the folder; settings-file hooks wait for it in interactive sessions.
- Deliver: `SessionStart`, `UserPromptSubmit` and the post-tool hook add up to 8,000 bytes of mail as `additionalContext`, acked once the hook has written its output. `PostToolBatch` runs once after all parallel tools finish, `PostToolUse` once per tool.
- State: `Notification`, `PermissionRequest`, `StopFailure` and a sync `Stop` report state only. `Interrupt` marks the agent `idle` on Esc without starting a new waiter.
- Subagents and in-process teammates: their hooks carry `agent_id` and are skipped completely (they do not change the main session's state, send `bye`, take mail or start a waiter); mail waits for the main agent's next hook.
- Cross-harness guard: `agm hook claude` exits immediately when `GROK_HOOK_NAME` or `GROK_HOOK_EVENT` is set, since Grok Build also dispatches hooks from `.claude/settings.json` while discarding their output.
- Wake: on 2.1.69+, the `--wait` `Stop` hook binds to the existing session, blocks with `idle_only: true` until mail arrives (up to 8,000 bytes), prints it to stderr, acks it and exits 2, which wakes Claude. It exits after 55 minutes, immediately when the session becomes `busy`, when a newer waiter replaces it, or when the session ends. Claude caps consecutive exit-2 `Stop`/`asyncRewake` wakes (default 8, controlled by `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`): once hit without a user prompt resetting it, further wakes are suppressed after ack, so raise `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` if you expect longer autonomous exchanges.
- Sandbox: `PreToolUse` skips permission prompts only, not Claude's OS sandbox. If `sandbox.enabled` is true, add `~/.agent-mesh/agm.sock` (or your `AGM_SOCKET`) to `sandbox.network.allowUnixSockets` in `.claude/settings.json` (or exclude `<bin>` in `sandbox.excludedCommands`); `agm install` does not edit sandbox settings.
- Windows: the hooks run `agm hook claude` by name, and there is no `PreToolUse` hook. Claude Code runs the agent's shell commands in its PowerShell tool, on by default for claude.ai and Console accounts: `pwsh`, else Windows PowerShell 5.1. Its Bash tool runs Git Bash, for POSIX scripts and where the PowerShell tool is off; without Git Bash there is no Bash tool. The skill and the hooks' hints write bare `agm`, and the skill gives each shell's quoting rule: in Git Bash `MSYS_NO_PATHCONV=1` goes in front, or path-like text is rewritten (`/review done` arrives as `C:/Program Files/Git/review done`). `agm install claude` says so when `pwsh` is missing, since Windows PowerShell 5.1 drops double quotes from a native command's arguments.

## Codex

Honors `$CODEX_HOME` (default `~/.codex`) in bare `agm install` / `agm uninstall` detection, `agm install codex` / `agm uninstall codex`, and the wake waiter.

Writes `$CODEX_HOME/rules/agent-mesh.rules`, a `prefix_rule` that allows `<bin>` with `list`, `send`, `ask`, `reply`, `inbox` or `whoami` outside the Codex sandbox, which blocks the socket. Adds `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PermissionRequest`, `Stop`, `Interrupt` and `SessionEnd` to `$CODEX_HOME/hooks.json` (`<bin> hook codex`, timeout 30 s, 3 s for `Interrupt` and `SessionEnd`). Synchronous `PreToolUse` is not installed; upgrading or uninstalling strips legacy `agm` `PreToolUse` entries while keeping foreign ones.

- Trust the hooks: after `agm install codex`, and after any upgrade that changes them, approve them in `/hooks`. Until then no hook runs, so sessions are not registered or cleaned up.
- Register: hooks register with the session id in their payload. The `agm` commands the agent runs bind by `$CODEX_SESSION_ID`, or `$CODEX_THREAD_ID` when only that is set, because Codex runs hooks and shell commands under a shared app-server process.
- Subagents: their hooks carry `agent_id` and are skipped completely (they do not change the main session's state, send `bye`, take mail or start a waiter); mail waits for the main agent's next hook.
- Deliver: `SessionStart`, `UserPromptSubmit` and `PostToolUse` add up to 8,000 bytes of mail as context; `PermissionRequest`, `Stop` and `Interrupt` report state only.
- Wake: the `Stop` hook starts a waiter that blocks with `idle_only: true` and submits up to 16,000 bytes of queued mail with [`turn/start`](https://developers.openai.com/codex/app-server#start-a-turn) through `$CODEX_HOME/app-server-control/app-server-control.sock`, paginating `thread/loaded/list` (up to 100 pages, aborting on duplicate cursors) to verify the thread is already loaded in the app-server. It does not reopen threads or steer, and it exits after 55 minutes, immediately when the session becomes `busy`, or when the session ends. On a `turn/start` RPC rejection (such as `Stop` still finalizing), it retries once after 250 ms; connection, unloaded-thread, and pagination errors fail immediately without retrying. If delivery still fails, it leaves the mail queued and the next hook delivers it.

## crush

Adds `PreToolUse`, `TurnStart`, `TurnEnd` and `Interrupt` hooks to `.config/crush/crushrc` (`<bin> hook crush`). `PreToolUse` approves, with no prompt, a lowercase `bash` tool call matching the same allowlist grammar as Claude Code (`<bin>`, optional `-as <session id>` for this session, one of `list`, `send`, `ask`, `reply`, `inbox` and `whoami`, bare-word or quoted arguments with no backslash in single quotes; no chaining, pipes, redirects or substitutions). Anything more falls back to crush's own prompt.

- Deliver: `PreToolUse` adds mail as `context` on the next tool call, and the first such call also carries the intro.
- Wake: the intro, which arrives with the first tool call, tells the agent to start `agm inbox --wait` as a background command and keep it running. It exits with the mail, which wakes the idle agent, and its output ends with the line that says to start it again.
- One crush process can switch sessions; the CLI then picks the session that registered last.

## Antigravity CLI (agy)

Installs `~/.agents/skills/agent-mesh/SKILL.md`, adds `SessionStart`, `PreInvocation` and `Stop` to the `agent-mesh` key of `.gemini/config/hooks.json` (`<bin> hook agy <event>`, timeout 10 s), and adds one anchored `permissions.allow` regex to `.gemini/antigravity-cli/settings.json`. The rule allows a single command that starts with `<bin>` and one of `list`, `send`, `ask`, `reply`, `inbox` and `whoami`, with arguments that are bare words or quoted strings (a single-quoted argument may not contain a backslash); chaining, pipes, redirects and substitutions never match.

Install and uninstall accept an optional `enabled` boolean on the `agent-mesh` entry (from `/hooks` toggling) and preserve it across reinstalls, and recognize both the current three-hook set and the legacy two-hook (`PreInvocation` + `Stop`) shape. Both files are left unchanged with a conflict if `agent-mesh` does not match agm's hooks. If you moved a binary with a custom filename, agm also checks for its original allow rule in `settings.json`.

- Register: `SessionStart` registers new sessions as `idle` and injects the one-time intro as a `systemMessage` (leaving mail queued). `PreInvocation` marks the session `busy` with a 300 s `ttl`, so an aborted turn without `Stop` reads `unknown` after 5 minutes. Hooks bind by `conversationId`; the `agm` commands the agent runs prefer `$ANTIGRAVITY_ROOT_CONVERSATION_ID` over `$ANTIGRAVITY_CONVERSATION_ID`. agy has no end event, so liveness comes from the agy pid.
- Subagents and `/swarm`: on agy 1.5.22 and later, hooks skip child conversations when `rootConversationId` differs from `conversationId`, while their CLI commands act as the root session via `$ANTIGRAVITY_ROOT_CONVERSATION_ID`. Without `rootConversationId`, each subagent joins separately.
- Deliver: `SessionStart` injects the intro as a `systemMessage`. `PreInvocation` runs before each model call and adds the intro (if not yet sent, such as on a resumed session) and mail as `systemMessage` steps. `Stop` reports `idle` and returns `decision: continue` with mail after a normal, fully idle completion (marking the session `busy` again with a 300 s `ttl`). After a cancelled or failed turn, or with background work running, mail stays queued.
- Wake: the intro tells the agent to start `agm inbox --wait` as a background command and keep it running. It exits with the mail, which wakes the idle agent, and its output ends with the line that says to start it again.
- App, IDE and sandbox: `.gemini/config/hooks.json` is shared across Antigravity CLI, App and IDE, so installed hooks fire in App and IDE too, whereas `.gemini/antigravity-cli/settings.json` applies only to the CLI (App and IDE prompt for `agm` commands unless allowed there). Hooks run outside the sandbox, but under `agy --sandbox` the agent's shell commands cannot reach `~/.agent-mesh/agm.sock` unless unsandboxed execution is approved; `agm install` does not change sandbox settings.
- Windows: not supported on Windows yet (`agm inbox --wait` is Unix-only).

## Factory Droid (droid)

Adds `SessionStart`, `UserPromptSubmit`, `Stop`, `Notification` and `SessionEnd` to `.factory/hooks.json` (`<bin> hook droid`). Nothing is pre-approved.

- Register: hooks register with the `session_id` in their input.
- Name: unless `AGM_NAME` is set, `UserPromptSubmit` picks up the [manually set `session_title`](https://docs.factory.com/harness/hooks#hook-input).
- Subagents: a Task subagent's `SessionStart` names its parent in `calling_session_id`, and none of its hooks registers.
- Deliver: `SessionStart` and `UserPromptSubmit` return the intro and up to 16,000 bytes of mail (prefixed with the peer-origin reminder when no intro is attached) as `hookSpecificOutput.additionalContext`. `Stop` and `Notification` report state and leave mail queued.
- Wake: none. An idle session is not interrupted before the next prompt.
- Within one settings directory [`hooks.json` takes precedence per event](https://docs.factory.com/harness/hooks#how-sources-combine), so `agm install droid` is refused while `.factory/settings.json` defines handlers for these events: move them into `hooks.json` or remove them.

## Grok Build (grok)

Writes `.grok/hooks/agent-mesh.json` with `SessionStart`, `UserPromptSubmit`, `Stop` and `SessionEnd` hooks (`<bin> hook grok`), and one marked block in `.grok/AGENTS.md`, which Grok loads into every session and which tells the agent the mesh exists and to keep a waiter running.

- Trust: Grok's hooks report `waitsForFolderTrust` until the folder is trusted. Run `/hooks-trust` in the workspace or start Grok with `--trust`.
- Register: the session is `$GROK_SESSION_ID`, which Grok passes to tool commands.
- Subagents: a hook with `subagentType` registers nothing.
- Deliver: none by hook. The hooks register and end sessions and return no output, so the agent runs `agm inbox` or keeps a waiter running. The block in `.grok/AGENTS.md` tells it to.
- Wake: the block in `.grok/AGENTS.md` tells the agent to start `agm inbox --wait` as a background command and keep it running. It exits with the mail, which wakes the idle agent, and its output ends with the line that says to start it again.
- Nothing is pre-approved: `agm` commands follow Grok's permission mode (`ask` by default). Add allow rules under `[permission]` in `~/.grok/config.toml`, for example `rules = [{ action = "allow", tool = "bash", pattern = "agm inbox" }]`; see the [permissions reference](https://docs.grok.com/build/features/permissions#allow-and-deny-rules).

## Muse Code (muse)

Installs `~/.agents/skills/agent-mesh/SKILL.md` and adds `SessionStart`, `UserPromptSubmit`, `PostToolBatch`, `PermissionRequest`, `StopFailure`, `Stop` and `SessionEnd` user hooks to the `hooks` member of `.config/muse/settings.json` (`<bin> hook muse`, timeout 30 s, 3 s for `SessionEnd`). The file must already exist and hold `schema_version`; agm never creates it. Nothing is pre-approved.

- Register: hooks register with the session id in their payload; the `agm` commands the model runs bind by `MUSE_SESSION_ID`. Hook processes get a cleared environment, so neither `AGM_NAME` nor `AGM_SOCKET` reaches them: name sessions with `agm rename`, and a non-default socket is not supported.
- Subagents: hooks carrying `agent_id` are skipped completely (they do not change the parent session's state or take mail).
- Deliver: `SessionStart`, `UserPromptSubmit` and `PostToolBatch` return the intro and up to 16,000 bytes of mail as JSON `hookSpecificOutput.additionalContext` (Muse 1.5.1 ignores plain text on `PostToolBatch`). `PermissionRequest`, `StopFailure` and `Stop` report state only.
- Wake: none. Muse Code 1.5.0+ wakes the agent every 5 minutes on quiet background commands with no opt-out, so agm does not tell the agent to run `agm inbox --wait`; mail waits for the next prompt or tool batch.
- Cancelling a turn sends no sync `Stop` in Muse Code 1.5.1, so `UserPromptSubmit` and `PostToolBatch` set a 180 s `ttl`: an aborted turn reads `unknown` 3 minutes later, until the next event.
- Hooks run outside Muse's sandbox; the commands the model runs do not. Under the default network policy (`proxy-only`) on Linux they cannot open the socket: `agm` fails with `connect to agent-mesh: …`. Grant full network access (`unrestricted`; see the [permissions guide](https://dev.meta.ai/docs/muse-code/permissions)). agm changes no sandbox or approval setting.

## ZCode CLI (zcode)

For [ZCode](https://github.com/zai-org/ZCode) CLI (detected via `.zcode/cli`). Installs `~/.agents/skills/agent-mesh/SKILL.md` and edits `.zcode/cli/config.json` under `hooks.events.<Event>`, adding all seven events ZCode's strict schema allows: `SessionStart`, `UserPromptSubmit`, `PreToolUse` (matcher `Bash`), `PermissionRequest`, `PostToolUse`, `PostToolUseFailure` and `Stop`. Each handler uses `type: "process"` (`command: "<bin>"`, `args: ["hook", "zcode"]`, `timeoutMs: 30000`), invoked directly by `argv` with no shell.

If `hooks.enabled` is absent, `agm install zcode` sets it to `true`. If you explicitly set `"enabled": false`, install refuses rather than overriding your opt-out. Uninstall removes agm's handlers (even when `hooks.enabled` is `false`) and leaves `hooks.enabled` intact so plugin-only hook users are unaffected.

`PreToolUse` (matcher `Bash`) approves, with no prompt, a single `Bash` call matching the same allowlist grammar as Claude Code (`<bin>`, optional `-as <session id>` for this session, one of `list`, `send`, `ask`, `reply`, `inbox` and `whoami`, bare-word or quoted arguments with no backslash in single quotes; no chaining, pipes, redirects or substitutions). Other `agm` commands follow ZCode's normal permissions.

- Register: hooks register with the session id in their payload; the `agm` commands the agent runs bind by `$ZCODE_SESSION_ID`. ZCode has no `SessionEnd` event, so liveness comes from the harness pid. `UserPromptSubmit`, `PostToolUse` and `PostToolUseFailure` set a 300 s `ttl` so an aborted turn (which skips `Stop`) reads `unknown` after 5 minutes.
- Subagents: hooks whose `session_id` starts with `subagent_` or that carry `agent_id` are skipped.
- Deliver: `SessionStart` registers `idle` and injects only the one-time intro via `hookSpecificOutput.additionalContext` (ZCode stages `SessionStart` context until Turn 1, so mail stays queued rather than risking ack before Turn 1). `UserPromptSubmit`, `PostToolUse` and `PostToolUseFailure` deliver up to 8,000 bytes of mail (and the intro fallback if needed) as `hookSpecificOutput.additionalContext`. `PermissionRequest` (`waiting`) and `Stop` (`idle`) report state only.
- Wake: the intro tells the agent to start `agm inbox --wait` as a background `Bash` command and keep it running. It exits with the mail, which wakes the idle session, and its output ends with the line that says to start it again.
- Unix-only: refused on Windows (`agm inbox --wait` is Unix-only).
