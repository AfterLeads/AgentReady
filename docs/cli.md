# Command-line interface

`agentready` is a single static binary. Every command shares the same global flags, the same
three-part refusal format, the same exit-code table and the same `--json` output envelope.

## Global flags

Global flags may appear anywhere on the command line (before or after the command name), until
`--` ends flag parsing:

| Flag | Purpose |
|---|---|
| `--json` | Emit one compact JSON envelope on standard output and nothing on standard error (`--json=false` selects plain text) |
| `--vault <path>` | Operate on the named vault directory instead of discovering from the working directory (also `AGENTREADY_VAULT`) |
| `--session <id>` | Act as the named session (`AR-SES-<number>`, also `AGENTREADY_SESSION`) |
| `--quiet` | Shorten human-readable output to its essential lines |
| `--no-color` | Omit ANSI colour from terminal refusals |
| `-h`, `--help` | Print the command's purpose, explanation, flags and examples |

Agent-facing commands never read from standard input. Human-only commands require standard input
and standard output to be terminals and exit 5 otherwise.

## JSON envelope (`--json`)

Every command supports `--json` and writes one JSON object per invocation:

```json
{
  "ok": true,
  "command": "status",
  "version": "0.0.0",
  "api": 1,
  "data": {},
  "warnings": [],
  "error": null
}
```

On refusal, `ok` is `false`, `data` is `null`, and `error` carries `code`, `category`, `what`,
`why`, `do` and `details`. The published JSON Schemas for the envelope, help and every command's
`data` live under [`reference/schemas/`](reference/schemas/) and are kept current by
`go run ./tools/dev gen`.

## Exit codes and refusals

| Code | Category | Meaning |
|---|---|---|
| 0 | — | Command succeeded |
| 1 | `blocked` | Blocked by a gate, guard, rule or failed check |
| 2 | `usage` | Bad arguments, unknown command or flag, or missing input |
| 3 | `invalid` | Vault or configuration invalid, unsupported version or missing project vault |
| 4 | `environment` | Environment problem (git repository or vault could not be created or committed) |
| 5 | `human` | Human action required (human-only command without a terminal, or uncommitted owner files) |
| 6 | `network` | Network required but unavailable |
| 7 | `conflict` | Conflict (vault lock held, or worktree already has a live session) |
| 8 | `cancelled` | Cancelled by the user |
| 9 | `notfound` | Unknown identifier or path |
| 10 | `internal` | Internal engine defect |

In plain-text mode, every refusal is printed on standard error in three labelled lines: `What:`,
`Why:` and `Do:` (with a command to copy).

## Commands

### `agentready version`

Prints `<binary> <version>` on the first line, followed by the Go toolchain version and
`<os>/<arch>` platform. When injected at build time via `-ldflags` (`-X main.version=…`,
`-X main.commit=…`, `-X main.buildTime=…`), the commit and build time follow. `--quiet` prints
only the first line.

### `agentready init [--dry-run] [--mode new|existing]`

Initialises a project folder with a private `.agentready/` vault:

- Detects whether the project is `new` (empty working tree outside `.git/` and `.agentready/`, and
  no non-empty commit tree) or `existing`. `--mode` asserts the detected mode and exits 2 on a
  mismatch.
- If the folder holds files that no commit holds yet (either no git repository or a repository
  without commits), stops with exit 5 without writing anything so the owner can commit first.
- `--dry-run` lists every path that would be written and creates neither a repository nor a file.
- Creates a git repository on the resolved default branch when none exists, builds the canonical
  vault layout step by step, adds `/.agentready/` to `.git/info/exclude`, records
  `vault.initialised` and `init.step.completed` events, and makes one commit in the vault's own
  repository.
- Keeps existing `config.yaml` and `memory/*` files untouched; replaces a differing
  `AGENTREADY.md` only after copying it into `.agentready/state/backups/`.
- Idempotent and resumable: running `init` again keeps the recorded mode and default branch,
  completes any missing steps after an interruption, or reports `No changes`.

### `agentready status`

Read-only summary of the project vault: effective profile, vault path, recorded initialisation
mode and default branch, live session in the main worktree (if any), worklog event count, pending
human items and the suggested next command. Makes no lock or vault commit.

### `agentready session start | end | list | show`

Tracks agent sessions in the worklog:

- `agentready session start --tool <tool> --model <model> --role <role>` starts a session
  (`implementer`, `reviewer` or `explorer`) in the main worktree. Only one session may be live per
  worktree at a time (a second start exits 7 and names the holder). Every event recorded while a
  session is live carries that session's id, tool, model and role.
- `agentready session end [--note <text>]` closes the live session (or the one named with
  `--session`).
- `agentready session list` lists all recorded sessions; `agentready session show <id>` shows one.

## Automatic vault commits

Every state-changing command makes exactly one commit in `.agentready/`'s own git repository using
the engine's fixed identity (unsigned and without hooks), so vault commits do not depend on the
user's git configuration. Read-only commands make no vault commit.
