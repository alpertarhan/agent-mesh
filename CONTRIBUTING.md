# Contributing

Bug reports, fixes and new harness integrations are welcome. For anything larger than a
small fix, open an issue first so the change can be discussed before you write it.

## Requirements

- Go 1.27.1, the version in `go.mod` (CI installs it from there). No third-party Go modules.
- Make for the commands below, or run their underlying Go commands directly.
- macOS or Linux. CI runs on `ubuntu-latest` and `macos-latest`.
- Node 22.18+ (or 23.6+) to run the pi/omp and opencode adapter checks
  (`TestAdapterScripts`, scripts in `internal/integrations/testdata`); without it they are skipped.

## Commands

```bash
make build    # ./agm
make test     # go test -race ./...
make test-short  # go test -short ./...: the fast local loop, about a minute; tests that wait on real time are skipped
make fmt      # gofmt -w .
make vet      # go vet ./...
make lint     # golangci-lint with .golangci.yml (errcheck, govet, gosec, staticcheck, unused); a separate binary
make check    # gofmt check, go vet, go test -race; CI then runs the Studio steps below, make build and the browser check
make clean    # remove ./agm
```

### Studio

The React/TypeScript source is in `studio/`. Shipped assets and third-party
license notices in `internal/studio/dist/` are checked in so a normal Go build
(including `go install`) works offline without a separate frontend build.
After a UI change run `make studio`, commit the rebuilt directory with its
source, and run `make build`. CI checks that the bundle matches the source.

For the browser smoke test use Node 24+, run `npx playwright install chromium`
inside `studio/`, then `npx playwright test e2e/studio.spec.ts` there with the
freshly built `../agm`. The spec uses a disposable home, socket and daemon.

The README's images, the header and the Studio screenshots in `docs/assets/`, are
rendered from a demo mesh by `AGM_ASSETS=1 npx playwright test e2e/assets.spec.ts`.
Without the variable that spec only writes under `test-results/`.

Optional installed-SDK checks use `AGM_PI_SDK` and `AGM_OMP_SDK` package-directory
paths. Pi runs with Node, OMP with Bun. These exercise real SDK lifecycles with a
fake model stream and an isolated HOME/broker, not live providers; see
[the verification guide](docs/coordination.md#re-run-the-optional-installed-sdk-checks).
The normal suite skips SDKs that were not explicitly configured.

Release builds set `agm version` with `-ldflags "-X main.version=..."`. Other builds
report the module version Go records at build time (for example `v0.2.0+dirty` in a
modified checkout), or `dev` when there is none.

## Layout

```
cmd/agm/                  CLI and daemon entry point
  main.go                 command dispatch and usage text
  client.go               daemon connection, auto-start, restart, protocol check
  errors.go               CLI error codes, -json output and errors
  input.go, format.go     message text/-ref/stdin input; human output formats
  hook.go                 hook dispatch and delivery for supported harnesses
  install.go              integration install, refresh, uninstall and status
  spawn.go, trust.go      `agm spawn` in herdr tabs, directory trust checks
  wake.go                 waking idle sessions (Codex app-server, herdr nudge)
cmd/agm-studio/           separate Studio host binary (links net/http)
internal/broker/          router, NDJSON socket protocol, session names, spool
  history.go              message history, show, filters, reply wait
internal/codex/           delivery into Codex through its app-server
internal/integrations/    install targets per harness and the embedded adapters
  integrations.go         target table: detect dir, owned file, edits to shared config
  text.go                 canonical agent-facing wording (hooks, CLI, injected adapters)
  context.js              shared UTF-8 byte budgets embedded into standalone adapters
  pi.ts, opencode.js      adapters for pi/omp and opencode (embedded with go:embed)
  skill.md                the agent-mesh skill (embedded)
  testdata/               Node checks for the pi/omp and opencode adapters
docs/cli.md               commands, identity, state and limits
docs/protocol.md          the daemon socket protocol, for adapter and tool authors
docs/integrations.md      harness setup, delivery and permissions
docs/agents.md            how a team uses the mesh: names, leads, workers, attention per harness
docs/coordination.md      observation/task semantics and isolated SDK verification
docs/releases/            user-facing stable release notes and upgrade steps
docs/assets/              README artwork
npm/                      npm/bun package wrapper around the release binaries
install.sh                curl installer (downloads the latest GitHub release)
```

## Changing an integration

Harness integrations live in `internal/integrations`, with hook handling in
`cmd/agm/hook.go`.

- A target may fully own one file, and may add or remove only its own entries in shared
  config files (recognized by content). Unchanged files must not be rewritten;
  `agm install` still restarts a running daemon. `agm uninstall` must leave the user's
  own configuration intact.
- Add or update a test in `internal/integrations/integrations_test.go`; tests use a
  temporary directory as `$HOME`.
- To try a change without touching your real setup, run the built binary with a
  throwaway home, which also moves the daemon socket and spool:

  ```bash
  make build
  HOME=$(mktemp -d) ./agm status
  ```

- Say in the pull request which harnesses and versions you exercised by hand.

## Pull requests

- Keep each pull request to one change, and run `make check` before pushing.
- The `cmd/agm` package needs roughly 13 minutes under `-race` (its bridge probes
  time real round-trip windows on purpose), so `make check` and CI pass
  `-timeout 30m`. A plain `go test ./cmd/agm/` panics at Go's default 10-minute
  cap: pass `-timeout 25m` (or more, as the package grows) when running it
  yourself. While iterating, `make test-short` skips the tests that wait on
  real time (they call `slowTiming`) and takes about a minute; the adapter
  checks are most of it.
- Add or update tests for behavior changes.
- Document shipped behavior in the relevant guide. Use `README.md` for getting
  started, `docs/cli.md` for commands, `docs/integrations.md` for host behavior and
  `docs/protocol.md` for wire changes. Keep working plans, audit notes, transcripts
  and machine-specific measurements out of commits.

## Releases

Maintainers release by pushing an unused semantic-version tag such as `v0.6.0`.
Never move or reuse a published tag. Before pushing one:

1. Run `make check` with Node available so adapter checks are not skipped, then
   `goreleaser check` and `goreleaser build --snapshot --clean` to check all four builds
   without publishing.
2. Open a pull request. Merge after its Linux and macOS checks pass, then wait
   for the test workflow on the exact merge commit on `main`. The release workflow does **not** wait for the test workflow.
3. Create an annotated tag at the tested commit and push that tag. Stable releases
   use a tag without a prerelease suffix. Keep user-facing notes in
   `docs/releases/<tag>.md`; apply them to the GitHub release after its assets publish.

`.github/workflows/release.yml` then:

- builds `agm` and `agm-studio` for darwin and linux (amd64, arm64) with GoReleaser,
  publishes the GitHub release with checksums and build provenance attestations, and
  updates the AUR package when its key is configured;
- pushes a formula bump branch to `alpertarhan/homebrew-tap` (the formula installs
  both binaries);
- publishes only the core `agm` binaries to npm as `@alpertarhan/agent-mesh`;
  Studio stays in the release archives and install.sh so npm downloads are not doubled.

The Homebrew job only pushes the bump branch: also wait for the tap's separate
`bottles` workflow to finish. It builds and tests bottles before publishing the formula
on the tap's `main`. An absent `AUR_KEY` means AUR publication is intentionally skipped.

After publication:

- Confirm the tag's test and release workflows, and the tap's `bottles` workflow, passed.
- Verify the release archives against `checksums.txt` and their provenance with
  `gh attestation verify <archive> -R alpertarhan/agent-mesh`.
- Check the published binary's `agm version` and smoke-test with a scratch `HOME` and
  `AGM_SOCKET`, not the live mesh. Check the npm version and `latest` tag, and that its
  four bundled binaries match the GitHub archives.
- Review the generated GitHub release notes (`changelog: use: github-native`) and add
  user-facing highlights and upgrade instructions where needed.

`npm/package.json` deliberately stays at `0.0.0`: the release job sets its version
from the tag. Do not bump it manually. Repository docs can be updated on `main`
without changing an existing release; the embedded skill and adapters only reach
installed users through a new build and `agm refresh` (or `agm install` for new targets).
