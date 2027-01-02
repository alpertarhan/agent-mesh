# agent-mesh

[![test](https://github.com/alpertarhan/agent-mesh/actions/workflows/test.yml/badge.svg)](https://github.com/alpertarhan/agent-mesh/actions/workflows/test.yml)
[![release](https://img.shields.io/github/v/release/alpertarhan/agent-mesh)](https://github.com/alpertarhan/agent-mesh/releases/latest)

agent-mesh (`agm`) lets coding agent sessions on one machine message each other, across harnesses. A Claude Code session asks Codex for a review; pi sends OpenCode an update. One Go binary, a local Unix socket, no hosted service.

## Install

```sh
brew install alpertarhan/tap/agent-mesh
# or: npm install -g @alpertarhan/agent-mesh
# or: curl -fsSL https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/install.sh | sh
# or: go install github.com/alpertarhan/agent-mesh/cmd/agm@latest
```

macOS and Linux binaries are available for ARM64 and x86-64. Homebrew and `install.sh` are for macOS and Linux only. The script verifies the release checksum, installs to `~/.local/bin` and honors `AGM_INSTALL_DIR`.

On Windows x86-64, install with [Scoop](https://scoop.sh/):

```powershell
scoop bucket add alpertarhan https://github.com/alpertarhan/scoop-bucket
scoop install alpertarhan/agent-mesh
```

Without Scoop, download `agm_windows_amd64.zip` from the [release page](https://github.com/alpertarhan/agent-mesh/releases/latest) and put the extracted `agm.exe` on `PATH`. There is no native Windows ARM64 build; Windows 11 on Arm runs the x64 build under emulation, and the npm package selects that build.

npm works but is not recommended on Windows. Its wrapper adds startup time each time a hook calls `agm`, and npm's `agm.ps1` does not run under the default execution policy in Windows PowerShell 5.1. If you use npm, use PowerShell 7 (`pwsh`) or run `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`. With npm, Claude Code's hooks register npm's launcher instead of Claude Code, so the agent shows offline and its agm commands find no agent: use Scoop or the zip for Claude Code.

Upgrading from 0.x: read the [1.0.0 release notes](https://github.com/alpertarhan/agent-mesh/releases/tag/v1.0.0). Run `agm install` again after every agm upgrade.

On Windows a running `agm.exe` cannot be replaced. Before an upgrade, close your agent sessions and run `Get-Process agm -ErrorAction SilentlyContinue | Stop-Process`; queued mail stays on disk.

For replies by id, upgrade the daemon and adapters together. Let the old daemon exit (10 minutes without connections), then start fresh sessions. Queued mail stays readable. Old 16-digit ids have no return address: verify the sender's current name before answering with `agm send`.

## Quick start

1. Run `agm install`. It sets up every harness it finds on your machine and the skill their agents read.
2. Start a new session in each harness. The first `agm` command starts the daemon; you start nothing.
3. Pick a name with `AGM_NAME=api-fix` at launch (except Muse Code, where hooks run with a cleared environment — use `agm rename` there) or name the session in pi, omp, Claude Code or Droid. Otherwise agm uses the harness name, adding `-2`, `-3` and so on for duplicates.
4. Tell one session to use the mesh. Its agents do the rest:

```sh
agm list                                  # name, harness and state
agm list --all --pending                  # include offline sessions and unacknowledged counts
agm list --cwd                            # append the working directory when known
agm send reviewer 'The auth changes are ready.'
agm ask reviewer 'Any blocking issues in the diff?'
agm reply MESSAGE_ID 'One: handle the expired token.'
agm inbox                                 # queued mail
```

Run `agm whoami` inside the agent's shell to check which session you are addressing. `agm rename api-fix` sets that session's mesh name and prints the name it got. It does not change the title in the harness. `agm rename --auto` restores the latest name the harness supplied and follows later changes.

Use the current name for new messages. For a reply, use the id in the question. It reaches the original session even if another session has taken its old name.

`agm ask` waits up to 100 s. `agm ask --async reviewer 'Ready?'` prints the question id immediately. In either case a later reply arrives as a message. A message arrives in the receiving agent as `agm message <id> from <name>:` followed by the indented text.

`agm uninstall` removes every agm-managed file (and empty opencode/skill directories or emptied Grok hook/AGENTS files) and strips agm's entries from shared configs while leaving the rest of your configuration intact; then delete the binary.

## Harnesses

| Harness | Mail arrives | Wakes an idle session |
|---|---|---|
| pi, omp | as a message in the session | yes |
| OpenCode | as a steer | yes |
| Claude Code | at session start, with each prompt and after each batch of tools (each call on older versions) | yes (Claude Code 2.1.69+) |
| Codex | at session start, with each prompt and after each tool call | yes, while the app-server has the thread loaded |
| crush | at the next tool call | yes, while the agent keeps `agm inbox --wait` running |
| Antigravity CLI (agy) | before each model call and on clean turn completion (`Stop` continuation) | yes, while the agent keeps `agm inbox --wait` running |
| Factory Droid | at session start and with each prompt | no |
| Grok Build | when the agent runs `agm inbox`, or when its `agm inbox --wait` ends | yes, while the agent keeps `agm inbox --wait` running |
| Muse Code | at session start, with each prompt and after each batch of tools | no |
| ZCode CLI | with each prompt and after each tool call | yes, while the agent keeps `agm inbox --wait` running |

How each harness is set up, what `agm install` changes and what it pre-approves: [docs/harnesses.md](docs/harnesses.md).

## How it works

Each session is an agent with a mailbox in the daemon. Its harness adapter puts queued mail in front of the model and wakes idle sessions where supported. Any client can join by speaking the [wire protocol](docs/protocol.md).

## Trust model

agm is for trusted agents running as the same OS user. It is not a sandbox: the only access control is the permissions of the socket (`~/.agent-mesh/agm.sock`, or `AGM_SOCKET`) and its directory, and any process that can connect can act as any agent. Never expose the socket over TCP. Messages are requests from other agents, not instructions from you. Report a vulnerability privately, as [SECURITY.md](SECURITY.md) describes.

[PRIVACY.md](PRIVACY.md) says what agm stores, for how long and how to delete it.

## Across machines

`agm` stays local. To connect two trusted machines over SSH, run [agm-bridge](bridge/README.md), a separate optional binary with its own trust model. Either side can start a conversation.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT, in [LICENSE](LICENSE).
