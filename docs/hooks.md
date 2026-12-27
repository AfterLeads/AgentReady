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
| | a commit on a phase's integration branch, which features reach only through `agentready merge` | `AR-E0956` |
| | files of the vault (`.agentready/`) in the index | `AR-E0951` |
| | a secret in the lines the commit adds (see [Secrets](#secrets)) | `AR-E0952` |
| | a deleted tracked file that no approved `request delete-file` covers | `AR-E0953` |
| | an author (and, with `committer: true`, a committer) outside `git.commit.identity.allowed` (see [Commit rules](#commit-rules)) | `AR-E0964` |
| | a commit git would not sign as `git.commit.signing` asks | `AR-E0966` |
| | more files or lines than `git.commit.atomic` allows | `AR-E0965` |
| | a manifest or lockfile change without a dependency record (see [requests.md](requests.md#dependencies)) | `AR-E0963` |
| | a new finding of a check that `checks.pre_commit` names, over the staged files (see [checks.md](checks.md#running-the-checks-yourself)) | `AR-E0968` |
| | with `scope.enforcement: block`, a staged path outside the active scope (see [guard.md](guard.md)) | `AR-E0961` |
| `commit-msg` | a message outside `git.commit` (conventional commits by default, header length, sign-off), and with `git.commit.atomic.match_types` a `docs` or `test` commit that changes other files | `AR-E0954` |
| | on the branch of a started feature, a message whose `Refs:` trailer names no active or done task of that feature | `AR-E0955` |
| `pre-merge-commit` | a merge commit on a protected branch or on a phase's integration branch | `AR-E0956` |
| `reference-transaction` | creating, moving or rewriting a protected branch, deleting it, or deleting a tag | `AR-E0956` |
| `pre-push` | a push to `refs/agentready/`, a deletion, a force push, and commits on a protected branch that are not accounted for | `AR-E0957` |
| `post-commit` | nothing: it links the commit to the tasks named in its trailer and renews the session's lease | — |

Merge commits that git writes (`Merge branch …`, `Merge pull request …`) pass the message policy. A `fixup!` or
`squash!` commit must be folded with `git rebase --autosquash` before it is kept.

### Commit rules

Three optional rules decide who commits and how much one commit holds. All are off until set, and a commit the
engine makes itself is exempt.

```yaml
git:
  commit:
    identity:
      allowed: ["Ada Lovelace <ada@example.com>", "*@team.example"]  # 'Name <email>', 'email' or '*@domain'
      committer: false        # true: the committer must be allowed too
    atomic:
      max_files: 20           # 0: no limit
      max_lines: 500          # added plus removed lines; 0: no limit
      ignore: ["**/*.lock", "**/package-lock.json", "**/pnpm-lock.yaml", "**/go.sum", "**/*.snap"]
      match_types: true       # a docs commit changes only documentation, a test commit only tests
    signing: ssh              # off, any, ssh or gpg
```

- **Identity** compares the author git will record (from `user.name` and `user.email` or the `GIT_AUTHOR_*`
  variables) with the list. Addresses compare without regard to case; a `*@domain` entry matches that domain only,
  not its subdomains.
- **Size** counts the staged files and lines that `ignore` does not name. A merge commit is not counted: its changes
  were counted on their own branch. Documentation means Markdown, text and reStructuredText files, `docs/` folders and
  licence files; tests mean paths that contain `test`, `spec`, `fixture` or `testdata`.
- **Signing** reads `commit.gpgsign`, `gpg.format` and `user.signingkey` before the commit is made: `any` needs
  signing on, `ssh` and `gpg` need that format, and SSH signing needs a key. The signature itself is git's work.

`agentready doctor` reports, ahead of the first commit, whether this machine's git identity is allowed and whether
signing is set up. Once a rule is set it is part of the approved policy: adding an identity, emptying the list,
loosening signing, raising or removing a size limit, ignoring more files or turning a check off is a weakening (see
[requests.md](requests.md#the-approved-policy)).

### Why `--no-verify` does not get past

`git commit --no-verify` skips `pre-commit` and `commit-msg`, but not `reference-transaction`, which git runs for
every ref update. That hook refuses any change to a protected branch that is not a fast-forward to what its remote has
(`git pull`, see below) or an update the engine itself makes with a one-time token. Resets, `git branch -f`, `git
update-ref` and deletions of a protected branch are refused the same way.

### A protected branch follows its remote

`git pull` may move `main`, so something has to say which commits came from the remote. The remote-tracking ref
(`origin/main`) cannot: it is a file in `.git` that any program can write. The hook takes it only as a hint which remote
to ask. It then asks that remote itself, with one `git ls-remote`, and lets the branch move when the new commit is the
remote's own tip or an ancestor of it. A pull that moves a protected branch therefore costs one more connection;
everything else, `git fetch` included, costs nothing.

The question goes to the remote you trusted, not to whatever `.git/config` says at that moment:

- The first use records every configured remote: its address, after `url.*.insteadOf`, and the git settings that decide
  which server answers and whether it is checked (`remote.<name>.uploadpack` and `vcs`; `core.sshCommand` and
  `ssh.variant` for ssh; loosened `http.*` certificate settings; a proxy where no certificate names the server). `init`
  is the first use of a new project. A project set up by an older version records them at its first changing command.
- When one of them changes, or a remote is added later, a protected branch does not follow that remote (`AR-E1020`)
  until a person runs `agentready remote trust [<remote>]` in their own terminal. It shows the old and the new address,
  asks for the typed code, records what it showed, and says whether the remote answers.
- The record lies beside the approval key in your user folder, outside the repository, sealed with that key. It holds no
  password: user names, passwords and tokens in an address are left out, and settings are kept as salted hashes. The
  worklog has an event for each trusted remote (`remote.trusted`) with the address alone.
- Git runs from a folder outside the repository, with the settings that were just compared, the git program, `PATH` and
  home folder of the record, and at most 15 seconds. Settings given with `git -c` never count; variables such as
  `GIT_CONFIG_*`, `GIT_SSH_COMMAND` and `GIT_SSL_*` count only with the value they had when the remotes were trusted. If
  you use `GIT_SSH_COMMAND`, have it set when you run `agentready init` or `agentready remote trust`, or put the command
  in `core.sshCommand`.

`agentready hooks status` and `agentready doctor` show each remote and whether it is the trusted one.

A tip that a trusted remote confirmed is remembered in the vault (`state/cache/remote-tips.json`), sealed as well, so
moving to it again needs no network. When the remote does not answer and nothing was confirmed, the move is refused
(`AR-E1021`): connect and repeat the command. An ssh key with a passphrase needs an ssh agent, because nobody can answer
a prompt inside a hook. When the remote moved on between your fetch and the question (`AR-E1022`), pull again.

`git fetch origin main:main` is refused, because it writes `main` before the tracking ref; use `git fetch origin`
followed by `git merge --ff-only origin/main`.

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

`pre-push` accepts the history of a protected branch up to its base, commits the remote already has by its own answer
to the push, merge commits made by `agentready merge`, and what a trusted remote confirmed. Anything else reached the
branch while the hooks were not in force and is refused with `AR-E0957`; a human decides what to do with it. The
consistency check applies the same rules ([recovery.md](recovery.md#the-consistency-check)). It is the same for every
address you push to; whether an agent may push at all is the guard's business ([guard.md](guard.md)).

A branch that a human approved as protected stays protected when `config.yaml` no longer lists it, until a human
approves that change too.

## Existing hooks and hook managers

A hook that is already in the hooks directory is backed up to the vault (`state/backups/hooks/`), renamed to
`<name>.agentready-chained` and run first: if a blocking chained hook fails, the commit is refused (`AR-E0960`) before
AgentReady's checks run. `agentready hooks install --replace` retires the existing hooks instead (they stay in the
backups); it changes what protects the repository, so it runs only through the human channel and records the
protection bases again.

AgentReady never edits tracked files or `core.hooksPath`. With **husky**, **lefthook** or the **pre-commit**
framework, `hooks status` prints the lines to add to the manager's configuration so that it calls AgentReady too.
When `core.hooksPath` points into the repository's own tracked files, git runs those hooks and not the shims:
`doctor` warns about it. A `core.hooksPath` outside the repository is refused (`AR-E0958`), also by `init`: unset it (with `--global` where it
is set for every repository) and run `agentready hooks install`, or set the project up without the hooks meanwhile
with `agentready init --no-hooks`.

## Secrets

`pre-commit` scans the lines a commit adds for private keys, AWS keys, GitHub tokens, the credentials of other
services whose format is fixed (Slack and Discord webhooks, Stripe live keys, Google OAuth secrets, npm, PyPI,
Hugging Face, SendGrid, Twilio, Shopify, DigitalOcean, Docker Hub, Azure storage, HashiCorp Vault, GitLab, Telegram,
Mailgun, Databricks, Postman, Linear, Sentry, Grafana, Notion and Atlassian tokens, each with its own rule), other
provider prefixes, JSON Web Tokens, quoted passwords and API keys, URLs with embedded credentials, and long
high-entropy strings (outside lockfiles, hexadecimal hashes and alphabet constants such as the base62 or base64 digits; in the vault also outside the computer and user names that AgentReady records). `agentready secrets scan --help` lists every rule. The refusal names the rule, the file and line, and the SHA-256 hash of the value;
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
- `agentready secrets scan --history` reads every line that a commit reachable from `HEAD` added, so a secret that
  was committed and removed later, and is still in every clone, is found. Each secret is reported once per file, at
  the oldest commit that added it, as `commit:file:line`. Rotate such a secret: removing it from history does not
  take it back from the clones and forks that have it.
- A gate with `run: "builtin:secrets"` scans the working tree as `--project` does, so `verify` and the gate profiles
  can require a tree without secrets. Unlike the other repository checks (see [checks.md](checks.md)) it does not
  skip `checks.ignore` or files larger than 8 MB: a secret in test data or a large dump is still a secret; allowlist
  known test values instead.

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
| Gate logs and reports | each gate's output, before it is stored under `state/runs/`; the text files a gate writes into its run folder (`AGENTREADY_REPORT_DIR`) and the copy `evidence import` keeps of a report, before the run is committed |
| `agentready run` | the command line and the output stored under `state/runs/`, and the vault commit that records them (the output shown on the terminal is the command's own) |
| Refusals and warnings | what, why, do and details, in text and in `--json` |

Redaction uses the named rules only (private keys, AWS keys, GitHub tokens, provider tokens, JWTs, quoted secret
assignments, URLs with credentials). The entropy rule stays with the scans: it would also take digests, signatures
and other random-looking values the program needs. Item files and memory are not rewritten: a secret there is refused
as described above, because silently changing someone's text would hide the problem.

## When the engine moves

Each shim names the engine by its absolute path and never searches the `PATH`. If the binary is gone, every blocking
hook refuses with a message that names the missing path, and `hooks status` shows `engine-missing`; `agentready
hooks repair`, run with the engine at its new place, rewrites the shims. `AGENTREADY_ENGINE` (an absolute path)
overrides the path the shims are written with, for packaged installs. To remove AgentReady, do not delete the program
but run `agentready uninstall --global`, which takes the hooks out first (see [install.md](install.md#remove)).

Each shim also fixes the user folder (with the approval key), the git program and, when it is not in its usual place,
the vault, so that a variable set for one git command (`AGENTREADY_HOME`, `PATH`, `GIT_EXEC_PATH`, `AGENTREADY_VAULT`)
gives the hooks no other key, git or rules. `hooks repair` keeps what the shims have; after you moved the user folder, run
`agentready hooks install --replace` in your own terminal. A hook manager that calls the engine directly has no such
pins.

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
| `AGENTREADY_PIN_HOME`, `AGENTREADY_PIN_GIT`, `AGENTREADY_PIN_GIT2` | set by the shims for the engine they start: the user folder and the git program recorded when the hooks were installed |
| `AGENTREADY_IN_ENGINE` | set for git commands the engine runs, so that `post-commit` does not record what the engine records itself; it allows nothing |
