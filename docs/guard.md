# The guard

The guard decides whether an agent's tool call may run: **allow**, **ask** (the tool asks the human) or **deny**, always
with a reason and the command to use instead. Tools reach it through their hooks (`agentready hook agent`, written by
the adapters); a tool without hooks still meets the git hooks and the engine's own checks (see [limits.md](limits.md)).

## How a call is judged

```
tool call ─▶ stop sentinel? ─▶ role ─▶ shell command → split, unwrap, normalise, rule table
                                       file edit     → path guard
          ─▶ first deny wins, then ask, else allow
```

- **Stop.** While `agentready stop` is in force only reads pass: file reads and shell commands made only of read-only
  programs (`ls`, `cat`, `git status|log|diff|show`, `agentready status|context|…`).
- **Role.** The role comes from the agent type the tool reports (`agentready-reviewer`, `agentready-explorer`; the main
  agent and any other agent are the implementer) or, when the tool reports none, from the session. The matrix:

  | Action | Implementer | Reviewer | Explorer |
  |---|---|---|---|
  | Read files, read-only commands | ✔ | ✔ | ✔ |
  | Edit files, git commands that change the repository | ✔ | ✖ | ✖ |
  | `verify`, `run`, `evidence`, filing a request, `memory note` | ✔ | ✔ | ✖ |
  | `review start|finding|checklist|submit` | ✖ | ✔ | ✖ |
  | Task, feature, plan, merge, memory and other work commands | ✔ | ✖ | ✖ |
  | `approve`, `deny`, `resolve`, `stop --clear`, `uninstall`, `key`, `hooks install --replace`, `adapter remove`, `vault import` | ✖ | ✖ | ✖ (the human channel) |

- **Shell commands.** The command is split at `;`, `&&`, `||`, `|`, `&` and newlines, quotes respected, in POSIX shell,
  PowerShell or cmd. Substitutions (`$(…)`, backticks, `<(…)`, PowerShell `(…)` and `{…}`), here-documents fed to a
  shell, `sh|bash -c`, `cmd /c`, `powershell -Command`, `eval`, `sudo`, `env`, `nohup`, `timeout`, `xargs`,
  `find -exec`, `npx`, `wsl` and `python -m` are unwrapped and judged too. Git's global options (`-C`, `--git-dir`,
  `-c key=value`) are stripped, option clusters (`-Df`) expanded, and free text such as a commit message or a log
  pattern is never matched, so `git commit -m "no --no-verify here"` passes. PowerShell aliases (`rm`, `iwr`, `iex`, …)
  are resolved. A command that cannot be read with confidence is denied.
- **Paths.** Edits (and the targets of `>`, `tee`, `cp`, `mv`, `sed -i`, `Set-Content`, …) are checked in this order:
  outside the project (ask; directories in the guard's temp list pass), git's own files and hooks, AgentReady's own
  files (`state/`, `records/`, `views/`, `kit/` except `kit/overrides/`, `config.yaml`, `memory/ACTIVE.md`,
  `AGENTREADY.md`, adapter files, the key directory), `guard.protected_paths`, approved specification and plan items
  while no change request is open, the role, and finally the scope of the active task or feature (`scope.enforcement`:
  `warn` passes with a warning, `block` denies). The scope includes the patterns that approved `scope` requests added to
  the feature (`agentready request scope <pattern>…`, also spelled `agentready scope request`). With `block`, the
  `pre-commit` hook applies the same scope and the same rule to the staged paths (`AR-E0961`), so a write the guard
  refused cannot arrive through a commit instead. Reading `.env`, keys and certificates is denied.

## The rule table

The rules live in the engine at `assets/rules/guard.yaml`: each has an id, a category, a match, a decision, a
reason and an alternative.

| Category | Examples denied | Instead |
|---|---|---|
| `delete` | `rm`, `rmdir`, `del`, `Remove-Item`, `find -delete`, `xargs rm`, `git rm` (not `--cached`), inline scripts that delete | `agentready request delete-file <path> --reason …` |
| `git-destructive` | `git reset --hard`, `checkout -- <path>`, `restore` without `--staged`, `clean`, `stash drop`, `branch -D`, `tag -d`, `rebase`, `filter-*`, `gc --prune`, `config --unset`, identity changes (`commit --amend` asks) | `git restore --staged`, `agentready feature update`, `agentready request …` |
| `git-protected` | pushing to a protected branch, `push --force|--mirror|--delete|:ref|+ref`, merging on a protected branch, `gh pr merge|review` | `agentready merge`, `agentready push` |
| `hook-bypass` | `--no-verify`, `git commit -n`, `core.hooksPath`, writes under `.git/hooks`, `HUSKY=0` | fix the check, or ask for a policy change with `agentready request policy …` |
| `self-protection` | the human-channel commands above, `AGENTREADY_*` variables | relay the card to the human |
| `privilege` | `sudo`, `su`, `doas`, `pkexec`, `runas`, `Start-Process -Verb RunAs` | ask the human |
| `remote-exec` | `curl … \| sh`, `bash -c "$(curl …)"`, `iwr … \| iex`, encoded PowerShell | download, show the human, ask |
| `system` | `mkfs`, `format`, `diskpart`, `dd of=/dev/…`, `shutdown`, recursive `chmod`/`chown` on `/` | ask the human |
| `packages-system` | `apt`, `brew`, `winget`, `choco`, `scoop`, global `npm -g` | ask the human |
| `packages-project` | `npm install <pkg>`, `pip install <pkg>`, `uv add`, `cargo add`, `go get`, `dotnet add package` | listed in `deps.preapproved`, or `agentready request command --reason … -- <install command>` |
| `secrets-read` | `cat .env`, reading `*.pem`, `*.key`, `id_rsa*` (`.env.example` and `*.pub` pass) | use the example file |
| `network` | `curl`, `wget`, `ssh`, `rsync`, `Invoke-WebRequest`, `gh api`, `npm ci`/`install`, `go mod download` | follows `guard.network`: `ask` by default, `allow` with profile `sandbox`; an explicit `guard.network` wins |

Commands no rule names follow `guard.unknown_command` (`allow` by default; `ask` or `deny` are stricter). With
`guard.allowlist_only: true` only commands an allow rule names pass. The command corpus in
`internal/guard/testdata/corpus.txt` (over 300 commands across the three shells, with the false-positive traps such as
`echo rm -rf x` and `git log --grep=reset`) is replayed by the tests on every change.

## Failing closed

Input the guard cannot read, an internal error and a decision that takes longer than its budget each yield **deny**
with a readable reason; a human can always run the step themselves. A decision takes well under a millisecond (the
budget is 50 ms at the 95th percentile, AR-NFR-0004).

## Where the guard runs

Agent tools reach the guard through their adapter's hooks, which call `agentready hook agent` (see
[adapters.md](adapters.md)). The hook fills the context from the vault: the session's role, the branch and the
protected branches, the active task's scope, the approved plan's files and any open change request, and the files
adapters manage. Denials and asks are recorded as `guard.decision` events. Every command a denial names as the way
to proceed is checked by a test to exist in this version.
