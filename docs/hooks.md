# Git hooks

`agentready init` installs six git hooks. They are the layer that still works when an agent, or a person, uses git
directly instead of `agentready` commands. Each hook is a few lines of shell (a *shim*) that calls the engine at its
absolute path; the checks themselves live in the binary.

```sh
agentready hooks status     # every hook: ok, missing, modified or engine-missing
agentready hooks install    # install, or chain a hook that is already there
agentready hooks repair     # rewrite a missing or changed shim
```

`agentready doctor` warns when the hooks are not installed (`init --no-hooks`) and fails, naming `agentready hooks
repair`, when a shim is missing or changed; `doctor --fix` repairs it.

## What each hook checks

| Hook | Refuses | Message |
|---|---|---|
| `pre-commit` | a commit on a protected branch (`main` and any branch in `git.protected_branches`) | `AR-E0950` |
| | files of the vault (`.agentready/`) in the index | `AR-E0951` |
| | a secret in the lines the commit adds (see [Secrets](#secrets)) | `AR-E0952` |
| | a deleted tracked file that no approved `request delete-file` covers | `AR-E0953` |
| | a manifest or lockfile change without a dependency record (see [requests.md](requests.md#dependencies)) | `AR-E0963` |
| | with `scope.enforcement: block`, a staged path outside the active scope (see [guard.md](guard.md)) | `AR-E0961` |
| `commit-msg` | a message outside `git.commit` (conventional commits by default, header length, sign-off) | `AR-E0954` |
| | on the branch of a started feature, a message whose `Refs:` trailer names no active or done task of that feature | `AR-E0955` |
| `pre-merge-commit` | a merge commit on a protected branch | `AR-E0950` |
| `reference-transaction` | creating, moving or rewriting a protected branch, deleting it, or deleting a tag | `AR-E0956` |
| `pre-push` | a push to `refs/agentready/`, a deletion, a force push, and commits on a protected branch that are not accounted for | `AR-E0957` |
| `post-commit` | nothing: it links the commit to the tasks named in its trailer and renews the session's lease | — |

Merge commits that git writes (`Merge branch …`, `Merge pull request …`) pass the message policy. A `fixup!` or
`squash!` commit must be folded with `git rebase --autosquash` before it is kept.

### Why `--no-verify` does not get past

`git commit --no-verify` skips `pre-commit` and `commit-msg`, but not `reference-transaction`, which git runs for
every ref update. That hook refuses any change to a protected branch that is not a fast-forward to the
remote-tracking branch (`git pull`) or an update the engine itself makes with a one-time token. Resets, `git branch
-f`, `git update-ref` and deletions of a protected branch are refused the same way.

### Tokens

When the engine itself changes a guarded ref (an approved `request delete-branch` or `delete-tag`, and later
`agentready merge`), it writes a one-time token to the vault's `state/tokens/`, sealed with the approval key (HMAC-
SHA-256), and passes its identifier in `AGENTREADY_TOKEN` to the one git command. The hook accepts the update only
if the token file exists, is sealed, unexpired (at most 120 seconds, wall clock), unconsumed and names exactly that
ref and those object names. The environment variable alone is never trusted.

### Protection base and accounted commits

The first installation records a *protection base* for every protected branch: its tip at that moment
(`protection.started`). A branch added to `git.protected_branches` later gets its base when the policy is adopted.
A later `hooks install` or `hooks repair` never moves a base; `hooks install --replace` records it again.

`pre-push` accepts the history of a protected branch up to its base, commits already on the remote, and merge commits
made by `agentready merge`. Anything else reached the branch while the hooks were not in force and is refused with
`AR-E0957`; a human decides what to do with it.

## Existing hooks and hook managers

A hook that is already in the hooks directory is backed up to the vault (`state/backups/hooks/`), renamed to
`<name>.agentready-chained` and run first: if a blocking chained hook fails, the commit is refused (`AR-E0960`) before
AgentReady's checks run. `agentready hooks install --replace` retires the existing hooks instead (they stay in the
backups); it changes what protects the repository, so it runs only through the human channel and records the
protection bases again.

AgentReady never edits tracked files or `core.hooksPath`. With **husky**, **lefthook** or the **pre-commit**
framework, `hooks status` prints the lines to add to the manager's configuration so that it calls AgentReady too.
When `core.hooksPath` points into the repository's own tracked files, git runs those hooks and not the shims:
`doctor` warns about it. A `core.hooksPath` outside the repository is refused (`AR-E0958`).

## Secrets

`pre-commit` scans the lines a commit adds for private keys, AWS keys, GitHub and other provider tokens, JSON Web
Tokens, quoted passwords and API keys, URLs with embedded credentials, and long high-entropy strings (outside
lockfiles and hexadecimal hashes). The refusal names the rule, the file and line, and the SHA-256 hash of the value;
the value itself is never printed or logged.

For a value that is not a secret:

- add `agentready:allow-secret <rule>` on the same line (for example in a test fixture), or
- have the human add an entry to the vault's `kit/overrides/secrets-allow.yaml`:

  ```yaml
  allow:
    - path: testdata/*.json      # a path or a glob
      rule: SEC-JWT
      hash: sha256:…             # from the refusal message
  ```

The same rules guard the vault (AR-REQ-0614):

- `memory add`, `memory note` and `memory promote` refuse an entry that holds a secret before anything is written
  (`AR-E0612`).
- Every vault commit the engine makes is scanned. When a file of the vault, edited by hand, holds a secret, the
  command's change is kept in the working files but not committed (`AR-E0617`, naming rule, file, line and hash);
  once the value is removed or allowlisted, the next command commits it. The worklog and the snapshot under `state/`
  are left out of this check, because the engine writes them from what it has already checked and a hash-chained
  log cannot be edited; `secrets scan` still reads them.
- `agentready secrets scan` reads every file of the vault, and `agentready secrets scan --project` every tracked and
  untracked file of the project that git does not ignore. Each finding is printed as rule, place and hash; the
  command exits 1 (`AR-E0618`) while anything is found and honours the allowlist and the inline marker.

### Redaction

Some text quotes what an agent or a person passed in, and it leaves the program or lands in the worklog: a guard
reason names the command it checked, the post-tool hook records shell commands, a gate prints its output, and a
refusal repeats a bad argument. Before any of these is written, every value a named rule recognises is replaced by
`[redacted <rule>]`, for example `curl -H 'Authorization: token [redacted SEC-GITHUB-TOKEN]'`. That covers:

| Where | What is redacted |
|---|---|
| Hook answers | the reason and context an agent tool receives, on standard output and standard error |
| Worklog events | every string of an event's subject and data, before it is hashed into the chain |
| Recorded commands | the post-tool journal and the `cmd.observed` events folded from it |
| Gate logs | each gate's output, before it is stored under `state/runs/` |
| Refusals and warnings | what, why, do and details, in text and in `--json` |

Redaction uses the named rules only (private keys, AWS keys, GitHub tokens, provider tokens, JWTs, quoted secret
assignments, URLs with credentials). The entropy rule stays with the scans: it would also take digests, signatures
and other random-looking values the program needs. Item files and memory are not rewritten: a secret there is refused
as described above, because silently changing someone's text would hide the problem.

## When the engine moves

Each shim names the engine by its absolute path and never searches the `PATH`. If the binary is gone, every blocking
hook refuses with a message that names the missing path, and `hooks status` shows `engine-missing`; `agentready
hooks repair`, run with the engine at its new place, rewrites the shims. `AGENTREADY_ENGINE` (an absolute path)
overrides the path the shims are written with, for packaged installs.

## Bypass for a human

If AgentReady blocks all work because of a bug, a human can run one git command without any hook:

```sh
git -c core.hooksPath=/dev/null <command>      # NUL on Windows
```

Every bypass is visible afterwards: `pre-push` refuses commits on a protected branch that are not accounted for, and
the event log records each refusal (`hook.blocked`) with its code. See [limits.md](limits.md).

## Environment

| Variable | Meaning |
|---|---|
| `AGENTREADY_ENGINE` | absolute path written into the shims (default: the running binary) |
| `AGENTREADY_TOKEN` | set by the engine for its own guarded git commands; useless without the sealed token file |
| `AGENTREADY_IN_ENGINE` | set for git commands the engine runs, so that `post-commit` does not record what the engine records itself; it allows nothing |
