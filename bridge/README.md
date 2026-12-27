# agm-bridge

`agm-bridge` is an optional foreground program for connecting two trusted
[agm](../README.md) daemons over SSH. Start **one bridge per pair of
machines**, on either end, not one in each direction. Both ends can start
conversations. Installing or running `agm` alone never starts a bridge.

## Build and run

You need Linux or macOS, Go 1.27.1 or newer to build, and:

- `agm` speaking [protocol 3](../docs/protocol.md) on both machines. The
  remote noninteractive login needs `sh`, `agm` on its `PATH` and the correct
  `HOME` and `AGM_SOCKET`. The bridge runs `agm list` to start a missing daemon.
- OpenSSH with Unix socket (streamlocal) forwarding enabled on the server,
  a verified host key in `known_hosts` and noninteractive authentication.
  Use an SSH alias for a port, identity file or other connection settings.
  The client must support `ForkAfterAuthentication=no`, multiplexing
  and `ssh -O forward` for Unix sockets. Check the server's forwarding
  policy: OpenSSH 10.6p2 denied our Unix socket forward with
  `AllowTcpForwarding no` even when `AllowStreamLocalForwarding local` was set.
  Remote startup files must not print anything to standard output.

From a checkout:

```sh
cd bridge && make build
./agm-bridge --local-label laptop lab me@lab.example.org
```

Or download an `agm-bridge_<os>_<arch>.tar.gz` archive from a `bridge/v*`
entry on the [releases page](https://github.com/alpertarhan/agent-mesh/releases),
or run `go install github.com/alpertarhan/agent-mesh/bridge/cmd/agm-bridge@latest`.
`agm-bridge --version` prints the release version. Production uses only
the standard library and the public wire protocol. `make check` runs
format checks, vet and race tests here, separately from the root module.

In this example, `agm list` on the laptop shows the lab's `reviewer` as
`lab-reviewer`. A lab session sees the laptop's `builder` as `laptop-builder`.
Use `agm send`, `agm ask` and `agm reply` as usual. Check `agm list` for
the actual name: the daemon normalizes wishes, truncates to 32 characters
and adds suffixes on collision.

```text
agm-bridge [flags] <remote-label> <ssh-target>
```

| Flag | Default |
| --- | --- |
| `--local-label` | First component of the hostname, lowercased and normalized |
| `--local-socket` | `$AGM_SOCKET` or `~/.agent-mesh/agm.sock` |
| `--remote-socket` | Remote `$AGM_SOCKET` or `$HOME/.agent-mesh/agm.sock` |
| `--state-dir` | `~/.agent-mesh-bridge/<remote-label>` |
| `--poll` | `1s` between cycles |
| `--ssh-bin` | `ssh` |

Use different labels of 1–16 lowercase ASCII letters, digits or interior
hyphens. Choose unique labels across all bridges feeding the same daemon.
Each bridge has its own proxy sessions, but duplicate display names get
suffixes and can be hard to distinguish. If you reuse a remote label on
the same host, specify a separate `--state-dir` for each bridge.

The SSH target is one argument, not a command or option. Use a
clean absolute remote socket path of at most 107 bytes (103 on macOS),
with only letters, digits, `/`, `.`, `_`, `+` and `-`. Paths and working
directories in messages and listings are not translated. Files are not copied.

Ctrl-C and SIGTERM stop the bridge and its SSH child. SIGKILL can leave
`ssh` and its listener behind; if it happens during startup, before the
forward is established and the private SSH control socket is removed, that
control socket can also authorize new SSH sessions for your local user.
Use a supervisor that stops the whole process group or cgroup if you need
cleanup after a forced stop.
The bridge retries transient failures after 1–60 seconds. For example:

```sh
tmux new-session -s mesh 'agm-bridge --local-label laptop lab me@lab.example.org'
```

Or put this in `~/.config/systemd/user/agm-bridge.service` and start it with
`systemctl --user daemon-reload && systemctl --user start agm-bridge`.
Adjust the paths for your Go bin directory and SSH environment.

```ini
[Service]
Environment=PATH=%h/go/bin:/usr/local/bin:/usr/bin:/bin
ExecStart=%h/go/bin/agm-bridge --local-label laptop lab me@lab.example.org
```

## Trust boundary

Only connect accounts and machines you trust as much as your own local
agents. Anyone who can reach an agm socket can act as **any agent** there,
read mail or acknowledge it. The SSH login and forwarded socket give the
bridge host that access on the remote machine. In either direction, agents
can send untrusted messages into running sessions and see agent names,
states and working directories. Messages are requests, not user instructions.

Protect the SSH account, keys, client configuration and both machines.
A compromised login or key can expose more than mesh traffic. The bridge
uses strict host-key checking and disables agent and X11 forwarding.
It starts a private SSH master with all configured forwards cleared,
then requests only its Unix socket forward with `ssh -F /dev/null -O forward`.
It unlinks the master control socket before relaying mail. Never expose
either daemon or the listener over TCP. No Windows support or chaining:
agents with harness `bridge` are not mirrored or relayed onward.

Keep the local socket and state directories private (0700). Their ancestors
must be owned by you or root, without symlinks (except macOS's canonical
`/tmp` and `/var` aliases) or group/world write access unless sticky. The bridge
checks POSIX ownership and mode bits. Make sure ACLs do not grant broader
access to those directories, their contents or the temporary listener.

## Delivery and limits

- Each side mirrors up to 64 real names, prioritizing busy, waiting and
  idle agents, then unknown, then offline. The bridge mirrors unknown as
  idle with a one-second TTL. Offline agents can still receive queued mail.
  Stopping the bridge leaves proxies on the daemons; mail can wait for a
  restart. Stale agents and queued mail are subject to daemon expiry
  (seven days without a hello or a connection acting as that agent).
- `list` exposes names, not session IDs. A rename retires the old mirror
  and creates another. Reusing a name can redirect direct mail or cause
  confusion about the sender. An old working directory may survive reuse:
  protocol v3 cannot clear `cwd`. The bridge never infers a rename. Mapped
  replies can still use the original return address; follow-ups referencing
  your own ID use the original sending proxy. Do not rename proxies or use
  sessions in the reserved `bridge/<instance>/<label>/<name>` namespace.
- Delivery is at least once, **not exactly once**. The bridge records the
  two daemons' message IDs on disk before acknowledging the source. A crash
  or lost response between sending and recording can cause duplicates.
  A full mailbox delays that proxy's oldest mail, not other proxies.
  If the oldest leased message hasn't reappeared after five seconds,
  the bridge may forward later mail in that proxy first. The old message
  can still arrive out of order if its lease returns afterward.
  Unresolved senders get a short grace period. Unmapped replies never fall
  back to a name. Undeliverable mail gets a short notice without the
  original body when the sender still has a usable return address.
- Keep the same private state directory (0700, files 0600) for restarts.
  It locks out a second writer and pins the SSH target, labels and resolved
  sockets. It stores working directories and proxy metadata, not bodies
  or keys. The journal records message IDs, origin sides, sending proxy
  sessions and terminal outcomes. On load and after it exceeds 20,000
  records, it keeps the latest 10,000. Pruning old IDs or deleting state
  can break replies and duplicate detection. Deleting state also loses the
  bridge instance: a fresh bridge cannot drain the old proxy mailboxes.
