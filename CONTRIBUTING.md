# Contributing

Open an issue before anything larger than a small fix.

## Build and check

You need the Go version in `go.mod` and make. Node 22.18 or later runs the pi, omp and opencode adapter checks; without it they are skipped. No third-party Go modules.

```sh
make build       # ./agm
make test-short  # fast loop; skips tests that wait on real time
make check       # gofmt, go vet, go test -race: what CI runs
make lint        # golangci-lint, with .golangci.yml
make fmt         # gofmt -w .
```

Run `make check` before you push. Add or update tests for every behavior change.

To try a change without touching your setup, use a throwaway home; it also moves the socket:

```sh
HOME=$(mktemp -d) ./agm list
```

## Layout

```
cmd/agm/                CLI and daemon entry point
internal/mesh/          the daemon
internal/integrations/  the harness adapters, the shared JS and the embedded skill
docs/protocol.md        the contract
```

## Protocol

[docs/protocol.md](docs/protocol.md) is the contract between the daemon and its clients. A change to it needs the owner's approval.

## Integrations

An adapter owns one file at most and edits shared config only through its own entries, recognized by content. `agm uninstall` must leave the user's configuration intact. Tests run with a temporary `$HOME`. Say in the pull request which harnesses and versions you tried by hand.

## Commits and pull requests

- Branch: `<type>/<issue>-<kebab-summary>`, for example `fix/42-mailbox-lease`. Types: feat, fix, refactor, perf, docs, test, build, ci, chore.
- Commits follow Conventional Commits: imperative subject, lower case after the colon, no period, at most 72 characters. The body says why. One logical change per commit.
- One pull request has one purpose, and its title describes every commit in it. The title states the user-visible outcome.
- The body has Summary, Changes (at most five bullets), Testing and Risk and rollback, then `Refs:` with the issue URL.
- Keep plans, transcripts and machine-specific measurements out of commits.
