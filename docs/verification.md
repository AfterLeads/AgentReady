# Verification gates

A gate is one of the project's own checks: a build, a linter, a test suite. `agentready verify` runs gates and
stores the result as a run. Runs are the evidence that a task is done and that a feature may be reviewed and merged.

## Declaring gates

Gates live in `.agentready/config.yaml`. `agentready init` proposes them from what `detect` finds; check them, then
remove `confirm: true` from each one you keep. When `detect` finds no command to run (a folder with no code yet), `init` writes the
built-in repository checks `files`, `conflicts`, `portability`, `text` and `secrets` instead, so a task can name a
gate from the first plan; they need no confirmation.

```yaml
gates:
  - {id: build, run: "go build ./...", tags: [build]}
  - {id: lint, run: "golangci-lint run", tags: [lint], timeout_seconds: 300}
  - {id: unit, run: 'go test -json -coverprofile="${AGENTREADY_REPORT_DIR:-.}/cover.out" ./...', parser: gotest,
     tags: [unit], coverage: {format: gocover, report: cover.out, min: 70, ratchet: true}}
gate_profiles:
  task: [build, unit]
  feature: [build, lint, unit]
  merge: [build, lint, unit]
  phase: [build, lint, unit]
tests: {globs: ["**/*_test.go"], criterion_pattern: "AR[-_]AC[-_][0-9]{4,}"}
env:
  tools:
    - {name: go, version_cmd: "go version", pin: "1.27"}
```

| Field | Meaning |
|---|---|
| `id` | A short lower-case name, unique among the gates |
| `run` | The command line, run from the repository root with `sh -c` (on Windows without `sh`, `cmd /C`), or a built-in gate: `builtin:docs-links` (below), `builtin:secrets` (see [hooks.md](hooks.md#secrets)) or one of the repository checks in [checks.md](checks.md). Required |
| `timeout_seconds` | How long the gate may run; default 600. On timeout the whole process tree is stopped |
| `parser` | `none` (exit code only), `junit`, `gotest` or `tap` |
| `report` | The file the parser reads. Empty: standard output is parsed |
| `coverage` | `format` (`gocover`, `lcov`, `cobertura`), `report`, `min` (a percentage), `ratchet` |
| `env` | Extra environment variables for the gate. Once the gate is in the approved policy, any change to them is a weakening ([requests.md](requests.md#the-approved-policy)) |
| `tags`, `environment` | Labels: the kind of check (its test level among them), and where it ran. A phase can require both |
| `isolated` | `true` runs the gate in a temporary checkout of the head commit instead of the working tree; switching it off again is a weakening |
| `paths` | Globs that limit the gate to work that changes a matching file (see [Path-scoped gates](#path-scoped-gates)) |

A gate without a command, an unknown parser or an unknown coverage format is a configuration error that names the
gate.

Every gate gets `AGENTREADY=1`, `AGENTREADY_RUN` (the run's identifier) and `AGENTREADY_REPORT_DIR` (the run's own
folder). A report or coverage file is looked for in that folder first, then relative to the repository root, so a
gate can write its reports into the run folder and keep the working tree clean. The gates `detect` proposes do this, with
`${AGENTREADY_REPORT_DIR:-.}` so that they also work when run by hand.

## Running

```sh
agentready verify                                   # the task profile
agentready verify --profile feature --feature AR-FEAT-0001
agentready verify --gate unit --gate lint           # just these gates
```

Gates run one after another. The result table shows each gate with its result (`PASS`, `FAIL`, `TIMEOUT` or
`ERROR`), its time and a summary: the exit code, the test counts and the coverage. Logs and the run record are in
`.agentready/state/runs/<run>/`. `verify` exits 1 when any gate did not pass.

A parsed report can only add failures to the exit code: a gate whose command exits 0 still fails when its report
cannot be read, lists a failing test, shows a Go package that failed without a failing test (it did not build, or a
test panicked), holds a TAP `Bail out!`, or reports fewer or more top-level TAP tests than its plan (`1..N`). This
catches a failure whose exit code a pipe (`go test -json ./... | tee report.json`) would hide.

- **Clean tree only counts.** A run on a tree with uncommitted changes is stored and marked dirty. It is
  information, not evidence: commit, then verify again.
- **Last known good.** A passing run of every configured gate on a clean tree records the head as the branch's last
  known good. `status` shows it.
- Nothing is retried automatically.

## Acceptance criteria and tests

A criterion is covered when its identifier appears in the name of a passing test and no test naming it failed. A
skipped test covers nothing. Hyphens and underscores are equivalent, so `TestAR_AC_0001_SignIn` covers
`AR-AC-0001`. The identifier pattern is `tests.criterion_pattern`.

For a gate with `parser: none`, the identifiers found in the files matching `tests.globs` count as covered when the
gate passes.

## Coverage

The coverage value is the share of covered statements (Go cover profile) or lines (LCOV, Cobertura), rounded to two
decimals. A value below `min` fails the gate, and so does a report that cannot be read or whose value is not a
percentage from 0 to 100 (a line rate of `NaN`, more lines hit than found). With `ratchet: true` the value may not be lower than the same gate's
value at the last known good of the default branch; when there is none yet, the ratchet passes.

## Flaky gates

When a gate gives a different result than its latest earlier run on the same head and the same clean tree, the gate
is flaky. The run records it with the tests whose results differ, `flaky.detected` goes into the worklog, and a
known-issue note goes into the memory inbox (`state/inbox.jsonl`) for a person to triage.

## Tool versions

Every run records the version of each tool in `env.tools`. `agentready env check` compares them with their pins and
exits 1 when one differs. A pin such as `1.27` accepts every `1.27.x`; an empty pin accepts any version. Without
`version_cmd`, `<name> --version` is used.

## Isolated gates

A gate with `isolated: true` runs in a fresh working tree of the head commit, made with `git worktree add --detach`
in the system's temporary folder and removed afterwards. Untracked files, ignored build output and uncommitted
changes in your working tree cannot make it pass or fail, so it shows what a clean checkout of the commit does. The
run records `isolated: true` for the gate. Its reports and coverage files are looked for in the run's folder and then
in that checkout. An isolated gate needs a commit; before the first one it ends with `ERROR`.

## Path-scoped gates

A gate with `paths` runs only when the work changes a file they match. On a branch, the work is what the branch
changed since it left its target (a feature's target, or the default branch), with the files not yet committed. When
none of those matches, the gate is not run: it is recorded as passed with `skipped: true` and a summary that names its
globs. On the target branch itself, where what changed is not known, the gate always runs, so skipping never hides a
failure.

```yaml
gates:
  - {id: web, run: "npm test", paths: ["web/**", "package.json", "package-lock.json"]}
```

Once a gate is in the approved policy, giving it `paths` or dropping one of its globs is a weakening that needs a
human's approval; adding a glob, or removing `paths`, is not.

## Reusing a passing result

A gate with `inputs` runs once and reuses its passing result while nothing it depends on has changed: the content
of every file its globs match, the gate's settings and the AgentReady version. A run that reuses a result says so in
the gate's summary and names the run in `reused`. Failures are never reused, `agentready verify --fresh` runs every
gate, and an isolated gate always runs (it cannot also have `inputs`).

```yaml
gates:
  - {id: unit, run: "go test ./...", inputs: ["**/*.go", "go.mod", "go.sum", "testdata/**"]}
```

List every file the gate reads: a file outside the inputs does not make the gate run again. Giving a gate `inputs`,
or dropping one of its globs, is a weakening that needs a human's approval; adding a glob, or removing `inputs`, is
not.

## The documentation gate

`run: "builtin:docs-links"` checks the Markdown files that `docs.globs` names, tracked or not: every relative link
must point to a file or folder that exists, and every `#anchor` into a Markdown file must match one of its headings or
an explicit `id` or `name` attribute. Headings are named as GitHub names them: lower case, punctuation dropped, spaces
as hyphens, and `-1`, `-2` for a repeated heading. Links with a scheme (`https:`, `mailto:`), links inside code blocks
and code spans, and anchors into files other than Markdown are not checked. The log lists each broken link as
`file:line: target: reason`.

```yaml
gates:
  - {id: docs, run: "builtin:docs-links", tags: [docs]}
```

## Test levels and environments

A gate's `tags` name its level: `unit`, `integration`, `e2e`, `regression`, `security` or `performance` (also
`build`, `format`, `lint`, `typecheck`, `docs`, `rollback`). Its `environment` says where it ran. Results gathered
elsewhere come in with `evidence import`, which takes the same labels and the commit that was tested:

```sh
agentready evidence import out/e2e.xml --environment windows --level e2e --head 3f2a91c
```

`evidence.phase` in `config.yaml` lists the levels and environments a phase needs before it can close:

```yaml
evidence:
  phase: {levels: [e2e, security], environments: [linux, windows]}
```

Each one needs a gate that passed at the head the phase closes on, in a verification run on a clean tree or in an
import for that commit. Removing an entry weakens the policy and needs the human's approval.

## Choices made where the design left room

- A gate's timeout defaults to 600 seconds, the value `detect` proposes.
- The run's total time is the gates' time together.
- `verify` without `--profile` or `--gate` runs the `task` profile; `--gate` alone is recorded as the `custom`
  profile.
- Flakiness is judged against the latest earlier run of the same gate only, so one old failure does not mark every
  later run.
- The known-issue note's identifier is `flaky-<run>-<gate>`.
- An isolated gate's working tree lives outside the repository, so it never shows up in `git status`.
- An imported report without `--head` counts for the commit checked out when it was imported.
- The documentation gate reads the files on disk, including ones not yet committed, so it can run on a working tree;
  isolate it to check the commit alone.
