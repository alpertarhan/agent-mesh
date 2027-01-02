# Privacy policy

Effective 2 January 2027. This policy covers the agent-mesh command line program (`agm`), its background daemon and the adapters that `agm install` sets up, on Windows, macOS and Linux.

agent-mesh passes messages between coding agents on your own computer. It has no account, hosted service, telemetry, analytics, crash reporting or update check. The project's maintainer receives none of your data.

## What is stored

The daemon keeps its state on your computer, so that queued messages survive a restart:

- **Messages:** the text, a message id, the sender's agent name, the time sent, the id of the message it replies to, and whether it is a question. The text is whatever you or your agents write, so it can contain personal or workspace information.
- **Agents:** session id, agent name, harness name (such as `claude`), working directory, process id, state (such as busy or idle), the times of the last state change and check-in, and a random return address for replies.

A session name can become the agent name, and a working directory can contain your user name.

This data is used only to deliver messages, route replies and list agents.

agent-mesh never asks for passwords, tokens or keys and needs none. Do not put them in messages; send the place where the receiver can find them instead.

## Where it is stored

The files are `state.json` and `state.log` in `.agent-mesh` in your home directory (`%USERPROFILE%\.agent-mesh` on Windows), or in the directory of the socket that `AGM_SOCKET` names. The same directory holds the socket and empty lock files.

On Windows, version 1.8.0 and later encrypt both files with the Windows Data Protection API (DPAPI), using a key that belongs to that Windows installation. A copy of the files, for example in a backup, cannot be read on another computer. On the same computer the directory's access list keeps other users out, but an administrator can read the files. The first start of 1.8.0 also encrypts files that an older version left. Versions before 1.8.0 store them as plain text.

On macOS and Linux agent-mesh does not encrypt the files. Use full-disk encryption if you need protection when the computer is off.

`agm install` also adds hooks, extensions and instructions to the configuration of the harnesses you use. They contain no messages. [docs/harnesses.md](docs/harnesses.md) lists them.

## Retention and deletion

- A message stays queued until the receiving agent's adapter or `agm inbox` confirms that it was delivered. It then leaves the mailbox.
- From version 1.8.0 the daemon then removes the text from its files at once. Only while more than 1 MiB of other messages is queued does it wait until the queue shrinks or the log is next compacted. If rewriting the files fails, it tries again at the next change.
- Before version 1.8.0 the text of a delivered message can remain in `state.log` until the log is larger than 1 MiB and larger than the last snapshot. Starting 1.8.0 removes it.
- An agent that has not checked in for 7 days and has no open connection is removed together with its queued messages, in the same way. This happens the next time the daemon handles a request.
- Removing text from a file does not overwrite the disk. Backups, file system snapshots and disk recovery tools can still hold older copies.
- To delete everything at once, close your agent sessions, stop the `agm daemon` process (it also exits by itself after 10 minutes without connections) and delete the `.agent-mesh` directory, or the state files in the directory you chose with `AGM_SOCKET`.
- `agm uninstall` removes the harness setup. Neither it nor removing the program with a package manager deletes the stored messages; delete the directory as above.

## Who can access it

- The daemon listens on a local Unix domain socket, not on a network port. On macOS and Linux the directory is open only to your user (mode 0700). On Windows its access list allows only your user and SYSTEM. Administrators can override these permissions.
- File permissions are the only access control for the socket. The encryption on Windows protects the files, not the socket. Any process that can connect to the socket, in practice any program running as your user, can act as any agent, read its queued messages and send messages in its name. Do not expose the socket to other users or to a network.
- The [trust model](README.md#trust-model) describes this boundary.

## What leaves your computer

agent-mesh itself sends nothing off your computer and shares nothing with third parties. Two things that you choose to use can:

- **Your coding agents.** agent-mesh hands a message to the receiving agent's harness. That harness can keep it in its own transcript and send it to the AI model provider you configured, under that harness's and provider's privacy policies.
- **agm-bridge.** This separate, optional program relays messages, agent names, states and working directories over SSH between two computers you choose. It is not part of `agm`, is never started by it and does not run on Windows. Its [README](bridge/README.md) describes what it stores.

Package managers and GitHub, from which you download agent-mesh, have their own privacy policies.

## Changes and contact

Changes to this policy are published in this file, and its [history](https://github.com/alpertarhan/agent-mesh/commits/main/PRIVACY.md) shows every version.

Ask questions in a [GitHub issue](https://github.com/alpertarhan/agent-mesh/issues), which is public, so leave out personal information. Report a security problem privately as [SECURITY.md](SECURITY.md) describes.
