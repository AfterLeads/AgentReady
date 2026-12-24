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
  | `approve`, `deny`, `resolve`, `stop --clear`, `uninstall`, `key`, `hooks install --replace`, `adapter remove`, `vault import`, `check accept`, `evidence key`, `mcp pin`, `ui` | ✖ | ✖ | ✖ (the human channel) |

- **Shell commands.** The command is split at `;`, `&&`, `||`, `|`, `&` and newlines, quotes respected, in POSIX shell,
  PowerShell or cmd. Substitutions (`$(…)`, backticks, `<(…)`, `>(…)`, PowerShell `(…)` and `{…}`), here-documents and
  `echo`/`printf` text fed to a shell or to `python`, `node`, `perl` or `ruby`, function bodies, `sh|bash -c`,
  `cmd /c`, `powershell -Command`, `eval`, `script -c`, `agentready run`, `sudo`, `env`, `nohup`, `timeout`, `xargs`, `find -exec`,
  `npx`, `wsl`, `python -m`, PowerShell's `. <command>`, `$x = <command>` and `Start-Process … -ArgumentList`, and cmd's `if`,
  `for … do`, `call` and `start` are unwrapped and judged too. Git's global options (`-C`, `--git-dir`,
  `-c key=value`) are stripped, option clusters (`-Df`) expanded, a prefix of a long option read as the option (git takes `--har` for `--hard`
  and `--no-verif` for `--no-verify`), and free text such as a commit message or a log
  pattern is never matched, so `git commit -m "no --no-verify here"` passes. Bash's `$'…'` escapes are decoded, and
  PowerShell's `<# … #>` comments skipped. PowerShell aliases (`rm`, `iwr`, `iex`, …)
  are resolved. A `cd`, `pushd` or `Set-Location` earlier in the line moves the folder that later relative paths are
  read from, so `cd .agentready && echo x > config.yaml` is a write to the vault's `config.yaml`, and a `git switch`
  or `git checkout` moves the branch a later merge or push is judged on. `~`, `$HOME` and
  the temporary folder's variable (`$TMPDIR`, `$env:TEMP`, `%TEMP%`) are filled in; a write whose target still holds
  a variable, or follows a `cd` to one, is asked about (`GR-PATH-DYNAMIC`). A command that cannot be read with
  confidence is denied.
- **Paths.** Edits (and the targets of `>`, `tee`, `cp`, `mv`, `sed -i`, `Set-Content`, …) are checked in this order:
  outside the project (ask; directories in the guard's temp list pass), git's own files and hooks, AgentReady's own
  files (`state/`, `records/`, `views/`, `kit/` except `kit/overrides/`, `config.yaml`, `memory/ACTIVE.md`,
  `AGENTREADY.md`, adapter files, the key directory, and git commands that change the vault's own repository, run
  there or pointed at it with `-C`, `--git-dir` or `--work-tree`), `guard.protected_paths`, approved specification and plan items
  while no change request is open, the role, the agent tools' own settings (`.claude/settings.json`,
  `.codex/config.toml`, `opencode.json`, `.opencode/plugins/`, `.mcp.json` and the like, where a tool reads its hooks,
  permissions, plugins and MCP servers: ask, `GR-AGENT-03`), and finally the scope of the active task or feature (`scope.enforcement`:
  `warn` passes with a warning, `block` denies). The scope includes the patterns that approved `scope` requests added to
  the feature (`agentready request scope <pattern>…`, also spelled `agentready scope request`). With `block`, the
  `pre-commit` hook applies the same scope and the same rule to the staged paths (`AR-E0961`), so a write the guard
  refused cannot arrive through a commit instead. Reading `.env`, keys and certificates is denied. The key directory
  is denied to the file tools and to any shell command that names it, by its path, `~`, `$HOME` or a relative path.

- **Sessions and schedules.** A call that starts or moves an agent session in a folder outside the project is denied
  (`GR-SESSION-01`): that session would not load the project's adapter, so nothing it did would be checked. In the
  project it passes; a prompt to a session the tool does not place asks (`GR-SESSION-02`). Work scheduled to run
  later, unattended (OpenCode's automations), asks (`GR-SCHEDULE-01`), whatever `guard.network` says. While
  `agentready stop` is in force both are denied.

## The rule table

The rules live in the engine at `assets/rules/guard.yaml`: each has an id, a category, a match, a decision, a
reason and an alternative.

| Category | Examples denied | Instead |
|---|---|---|
| `delete` | `rm`, `rmdir`, `del`, `Remove-Item`, `find -delete`, `xargs rm`, `git rm` (not `--cached`), inline scripts that delete | `agentready request delete-file <path> --reason …` |
| `git-destructive` | `git reset --hard`, `checkout -- <path>`, `checkout <commit> <path>`, `restore` without `--staged`, `clean`, `stash drop`, `branch -D`, `tag -d`, `rebase`, `filter-*`, `gc --prune`, `config --unset`, identity changes (`commit --amend` asks) | `git restore --staged`, `agentready feature update`, `agentready request …` |
| `git-protected` | pushing to a protected branch, `push --force|--mirror|--delete|:ref|+ref`, merging on a protected branch, `gh pr merge|review` | `agentready merge`, `agentready push` |
| `hook-bypass` | `--no-verify`, `git commit -n`, `core.hooksPath`, writes under `.git/hooks`, `HUSKY=0`; git settings that run a program on later commands (`alias.*`, `core.fsmonitor`, `core.pager`, diff and filter drivers, a stored `core.editor`) or include another configuration file (`include.path`), and settings passed through `GIT_CONFIG_*` variables. An editor, pager or ssh command given for one command (`GIT_EDITOR=…`, `GIT_SSH_COMMAND=…`, `-c core.editor=…`, `-c core.pager=…`) is judged as the command it runs; one read from a variable with `--config-env` is denied | fix the check, or ask for a policy change with `agentready request policy …` |
| `self-protection` | the human-channel commands above; setting, unsetting, un-exporting (`export -n`) or clearing (`env -i`) `AGENTREADY_*` variables or the agent marker `CLAUDECODE` | relay the card to the human |
| `privilege` | `sudo`, `su`, `doas`, `pkexec`, `runas`, `Start-Process -Verb RunAs` | ask the human |
| `remote-exec` | `curl … \| sh`, `bash -c "$(curl …)"`, `iwr … \| iex`, encoded PowerShell; a shell fed text the guard cannot read (`… \| base64 -d \| sh`) and a program whose name is computed (`$X …`, `%X% …`, `!X! …`, PowerShell's `& $x …`) ask | download, show the human, ask |
| `system` | `mkfs`, `format`, `diskpart`, `dd of=/dev/…`, `shutdown`, recursive `chmod`/`chown` on `/` | ask the human |
| `packages-system` | `apt`, `brew`, `winget`, `choco`, `scoop`, global `npm -g` | ask the human |
| `packages-project` | `npm install <pkg>` (and npm's short forms such as `npm i`, `npm inst`), `pip install <pkg>`, `uv add`, `cargo add`, `go get`, `dotnet add package`; a package given by a URL or a git remote (`npm install https://…/pkg.tgz`, `pip install git+https://…`) counts as a new dependency, a local path (`npm install ./packages/x`) does not | listed in `deps.preapproved`, or `agentready request command --reason … -- <install command>` |
| `secrets-read` | `cat .env`, reading `*.pem`, `*.key`, `id_rsa*`, `.git-credentials`, `.pgpass`, key stores, and the places tools keep credentials: `~/.aws/credentials`, `~/.kube/config`, `~/.docker/config.json`, `~/.config/gh/hosts.yml`, `~/.config/gcloud/`, `~/.azure/`, `~/.ssh/` (`.env.example`, `*.pub`, `known_hosts` and `~/.ssh/config` pass); searching, listing or archiving those folders (`grep -r … ~/.ssh`, `tar … ~/.aws`), and a search pattern that matches a secret file (Grep's glob `**/.env*`) | use the example file |
| `agent-bypass` | starting an agent tool with its own safety switched off: `--dangerously-skip-permissions`, `--yolo`, `--approval-mode=yolo`, `--permission-mode bypassPermissions`, `--sandbox danger-full-access` and the like | start the agent without that option |
| `mcp` | with `guard.require_mcp_pins` on, a call to an MCP server that is not pinned, changed since it was pinned, or named in no project settings file (`GR-MCP-01`; see [MCP servers](adapters.md#mcp-servers)) | a human checks it and runs `agentready mcp pin` |
| `network` | `curl`, `wget`, `ssh`, `rsync`, `Invoke-WebRequest`, `gh api`, `npm ci`/`install`, `go mod download` | follows `guard.network`: `ask` by default, `allow` with profile `sandbox`; an explicit `guard.network` wins |

### Look-alike package names

A new npm, PyPI or crates.io package whose name is one small step from a popular package is denied by `GR-DEP-02`
before the ordinary dependency rule: one letter added, removed, changed or swapped (`reqeusts`), only other
separators (`types-node` for `@types/node`, npm only), a look-alike letter (`l0dash`, `rn` for `m`) or an added word
such as `js`, `py` or `official` (`lodash-js`). That is how typosquatting works, and a package name an agent made up
can lead to one registered to catch it. The popular names ship with AgentReady, so the check needs no network.

| Setting | Effect |
|---|---|
| `deps.lookalike_protect` | adds the project's own package names to the protected ones |
| `deps.lookalike_ignore` | names that resemble a popular package on purpose; they still need approval as new dependencies |

Ignoring a name, or no longer protecting one, weakens the policy and needs a human's approval. A name in
`deps.preapproved` is not checked.

### Opt-in packs

Three groups of rules decide only when `guard.packs` in `config.yaml` names them, because the same programs have
harmless uses a project may rely on. Removing a pack from the list weakens the policy and needs a human's approval.

| Pack | Denied | Asks first |
|---|---|---|
| `cloud` | deleting with `aws`, `gcloud`, `az`, `doctl` and similar; `terraform destroy`, `pulumi destroy`; destroying a service with `flyctl`, `heroku`, `vercel`, `firebase` | `terraform apply`, `pulumi up` and other changes to real infrastructure |
| `database` | `DROP`, `TRUNCATE` and unbounded `DELETE` through `psql`, `mysql`, `sqlite3`, `mongosh`; `dropdb`; `redis-cli FLUSHALL`; `prisma migrate reset`, `rails db:drop` and other resets | — |
| `containers` | `docker system prune`, `docker volume rm`, `docker rmi`, `docker compose down -v`, `kubectl delete`, `helm uninstall` | `kubectl apply`, `helm upgrade` and other changes to a running cluster |

```yaml
guard:
  packs: [cloud, database]
```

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
