# Development

## Commands

| Command | Does |
|---|---|
| `go run ./tools/dev check` | `gofmt`, `go vet`, golangci-lint, govulncheck, the dependency allowlist and licences, that every relative link and anchor in the Markdown files resolves, and that the generated reference is current (`DEV_OFFLINE=1` skips govulncheck on a machine without network; CI never skips it) |
| `go run ./tools/dev test` | all tests with the race detector (where cgo is available), the command-line tests in parts side by side (one per processor, at most 4; `AGENTREADY_TEST_PARTS` sets another number), the coverage thresholds (85 % overall, 90 % in `eventlog`, `state`, `approval`, `review`, `guard`, `hooks`, `plan`, `trace` and `vault`; session records live in `state`), counted over the unit tests and the engine binary that the integration tests run, and, on Linux, where the baseline is recorded, the coverage ratchet: no package may fall more than half a point below `tools/dev/coverage-baseline.json`; `test -record` writes a new baseline after coverage went up (coverage of code that depends on the machine, such as terminal detection or the git version, differs a little between machines, so the recorded figure for each package is the lower of the local run and the CI run); writes `.dev/test-report.jsonl`, which CI keeps as an artifact of a failed run |
| `go run ./tools/dev e2e [-bin PATH]` | builds the binary and runs the command-line scenarios in `test/e2e` against it, in temporary repositories with the real git; `-bin` runs them against an installed binary instead, such as a release candidate |
| `go run ./tools/dev verify` | `check`, `test` and `e2e` in order, all three also when one of them fails: what CI runs |
| `go run ./tools/dev gen` | regenerates `docs/reference/` from the command tree, the message catalog, the configuration keys and their descriptions, the event catalog, and the JSON Schemas of the `--json` envelope and of worklog events; it refuses when any of them is undocumented |
| `go run ./tools/dev bench` | the performance budgets on a release build: start-up, the git hook of a ref change, and `status` and `next` on a generated vault of 10,000 items and 100,000 events (`AGENTREADY_PERF_SLACK=2` widens every budget on a slower machine; CI sets it) |
| `go run ./tools/dev dist [version]` | release archives for six platforms, `SHA256SUMS` and a CycloneDX bill of materials in `dist/` |

## Tests

- Unit tests sit next to the code. Tests that need git create temporary repositories and use the real git.
- `test/arch` enforces the package boundaries of [architecture.md](architecture.md).
- `test/e2e` runs only through `tools/dev e2e` (build tag `e2e`), which builds the binary first.
- A test whose name starts with `TestAR_AC_` proves one acceptance criterion; the number after it is the
  criterion's stable identifier, and the rest of the name says what is proved.
- `test/perf` runs only through `tools/dev bench`, on its own, because timings taken while other tests run say
  nothing. `testkit.LargeVault` generates the large vault it measures.
- `test/e2e/platform_test.go` runs the scenarios with the oldest supported git (CI job `min-git`, git 2.34 on
  Ubuntu 22.04) and checks CRLF inputs and paths longer than 260 characters. On Windows the engine passes
  `core.longpaths=true` to every git command it runs. Long paths are files inside the project; the project folder
  itself stays shorter, because Windows starts no program in a working folder longer than 258 characters (the
  engine then says so and asks for a shorter path).
- Every acceptance criterion has a test whose name contains its identifier (`TestAR_AC_01071_…`); `trace` and the
  verification report find them by that name. `internal/cli/tree_test.go` walks the whole command tree: the global
  flags on every command, the JSON envelope of every command, and that no agent-facing command reads the terminal.
- `internal/cli/security_test.go` plants canary secrets and checks that none reaches a log, an event, a view or an
  error; it also tampers with the worklog and the snapshot, and runs a day's work with networking denied.
- Fault injection: `AGENTREADY_FAULT=<point>` (or `<point>#<n>`) kills the process with exit code 86 at a named
  point (`lock.acquired`, `file.written`, `event.appended`, `snapshot.written`, `vault.committed`,
  `merge.committed`). The crash suite (`internal/cli/crash_test.go`) runs a work session with the real binary and
  kills each command at every occurrence of every point; after each kill `log verify` and `status` must succeed, no
  earlier event may change, and the command must then complete. A second suite runs eight processes against the
  vault lock and checks the chain, the snapshot and that no identifier is given twice. The variable is only for tests: it can only stop the program early, never
  skip a check, and an interrupted command is repaired by repeating it or by `agentready doctor --fix`.
- `tools/dev/install_test.go` runs the install scripts for real, from a stand-in release and with a home folder of their
  own, and asks new shells which `agentready` they find. `install.sh` runs on Linux (also as if on a Mac) and macOS with
  the shells that are there. `testdata/install_test.ps1` tests `install.ps1` on Windows, in Windows PowerShell and
  PowerShell 7, in a registry key of its own. The person's own `PATH` changes only in the `rc` workflow, on machines
  that are thrown away.
- `testkit.Isolate` also hides the computer's own `agentready` programs, `PATH` setting and shell configuration, so a
  test of `uninstall --global` can only ever remove what it made itself.
- Tests install the real git hooks: `internal/testkit` builds the binary once and points `AGENTREADY_ENGINE` at it,
  so commits in test repositories run the same checks as in a user's repository. A test that needs a commit the hooks
  would refuse makes it as a human would, with `git -c core.hooksPath=<null device>`.
- `internal/testkit` isolates each test (its own `HOME`, git configuration and identity, no agent markers, and one long,
  random-looking computer and user name) and runs the binary or the command tree with a simulated terminal for the human
  channel.
- A test gives the same result on every machine and in every run: random data comes from a fixed seed, and a test of a
  wait uses `testing/synctest`, whose clock does not depend on how busy the machine is.
- Isolated tests change the process environment, so they cannot run in parallel inside one process. To split a long
  package over several processes, run it once per part with `AGENTREADY_TEST_SHARD=k/n` (for example `1/4` to `4/4`):
  each test that calls `testkit.Isolate` runs in exactly one part. `tools/dev test` and the export run the command-line
  tests this way.
- The race detector and coverage make some code two hundred times slower, so a time limit that is part of the product is
  held to in the plain runs (CI's `min-git` job, `tools/dev bench` and the export). An instrumented run checks the
  outcome, with a wider limit or none.

## Release

`go run ./tools/dev dist 1.2.3` first scans the release: every dependency's licence must be on the allowlist and
`govulncheck` must find no reachable known vulnerability (outside CI, `DEV_OFFLINE=1` skips the vulnerability
database, which needs the network). It then builds `agentready_<version>_<os>_<arch>` archives with
`CGO_ENABLED=0` and `-trimpath`, checks each binary against the 20 MB budget, and writes checksums and the bill of
materials. Each archive holds one folder of that name with the binary, `LICENSE`, `LICENSE-0BSD` and `README.md`, which
is the layout `scripts/install.sh` and `scripts/install.ps1` expect; both refuse an archive whose checksum does not
match `SHA256SUMS` and install nothing. `AGENTREADY_BASE_URL` points them at another location of the release files (a
mirror, or `file://` in the tests).

The release workflow (`.github/workflows/release.yml`) runs it on a version tag, checks the archives against `SHA256SUMS`,
attests their provenance (on a public repository) and creates a draft release with the archives, `SHA256SUMS`, the bill
of materials and the text of `.github/release-notes/<tag>.md`, which is written before the tag; a maintainer reviews the draft and publishes it, the workflow never does. Run the workflow by
hand with a version for a dry run: it builds and scans the same set and keeps it as a workflow artifact, with no
tag, attestation or release.

Before tagging, run the `rc` workflow by hand with the candidate version. It builds the release set once, installs
the candidate on each platform with that platform's install script (reading the built files through
`AGENTREADY_BASE_URL`, so the checksum check runs as it does for a user) and runs the end-to-end scenarios against the
installed binary with `tools/dev e2e -bin`. While the repository is private only Linux runs unless "all platforms" is
ticked; the `ci` workflow runs Linux and Windows on every change. After it passes, walk through a new project and an existing one with the installed candidate, as
[getting-started.md](getting-started.md) describes.

In a public repository a commit can go to the branch `mac-check` before it goes to `main`: `ci` then runs only the tests
of the install script and the settings page, on a Mac, which takes a few minutes instead of forty.

## Governance

[SECURITY.md](../SECURITY.md) says how to report a vulnerability privately, [CONTRIBUTING.md](../CONTRIBUTING.md)
how changes flow, and [CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md) how people treat each other here. Issues start
from the templates in `.github/ISSUE_TEMPLATE/` (a bug report asks for the version, the platform and the message
AgentReady printed; blank issues are off and security reports go to the private channel), and pull requests from
`.github/pull_request_template.md`.
