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
  | `review start\|finding\|checklist\|submit` | ✖ | ✔ | ✖ |
  | Task, feature, plan, merge, memory and other work commands | ✔ | ✖ | ✖ |
  | `lazy off` | ✔ | ✖ | ✖ |
  | `approve`, `deny`, `resolve`, `stop --clear`, `uninstall`, `key rotate`, `hooks install --replace`, `adapter remove`, `vault import`, `mandate grant`, `check accept`, `evidence key`, `mcp pin`, `remote trust`, `lazy on`, `lazy run`, `ui` | ✖ | ✖ | ✖ (the human channel) |

  `<command> --help` only prints and passes for every role. When the word that names the command is a variable
  (`agentready "$x"`), the guard asks (`GR-SELF-12`).

- **Shell commands.** The command is split at `;`, `&&`, `||`, `|`, `&` and newlines, quotes respected, in POSIX shell,
  PowerShell or cmd. Every command inside it is judged as if it stood alone: substitutions (`$(…)`, backticks, `<(…)`,
  `>(…)`, PowerShell `(…)` and `{…}`), function bodies, here-documents and `echo`/`printf` text fed to a shell or to a
  group of commands (`{ echo 'rm x'; } | (bash)`), and what the programs of the next section run. The text is read as
  the shell reads it: a backslash at the end of a line joins the next one to it, the commands in a here-document without
  quotes around its end word run, and a redirection behind `bash -c`, `eval` or `xargs` counts for the command inside.
  Git's global options (`-C`, `--git-dir`, `-c key=value`) are stripped, option clusters (`-Df`) expanded, a prefix of a
  long option read as the option (git takes `--har` for `--hard` and `--no-verif` for `--no-verify`), and free text such
  as a commit message or a log pattern is never matched, so `git commit -m "no --no-verify here"` passes. Bash's `$'…'`
  escapes are decoded, and PowerShell's `<# … #>` comments skipped. PowerShell aliases (`rm`, `iwr`, `iex`, …) are
  resolved. A command that cannot be read with confidence is denied.
- **Variables and patterns.** When the line itself shows what a variable, an alias, a brace list or a simple
  substitution stands for, the command is also judged with it filled in: `a=rm; $a -rf x`, `{rm,-rf,x}`,
  `git $(echo push) --force`, `Set-Alias z Remove-Item; z x` and `set c=del& call %c% x` are denied. A variable that is
  exported first counts for the commands after it (`export HOME=/tmp/x; git commit`), as it does in front of a shell
  (`HOME=/tmp/x sh -c 'git commit'`). A file pattern counts as every guarded file it can match
  (`echo x > .agentready/con*.yaml`), and a program written as a pattern (`/bin/r?`) is asked about.
- **Folders.** A `cd`, `pushd` or `Set-Location` earlier in the line moves the folder that later relative paths are
  read from, so `cd .agentready && echo x > config.yaml` is a write to the vault's `config.yaml`, and a `git switch`
  or `git checkout` moves the branch a later merge or push is judged on. `~`, `$HOME` and
  the temporary folder's variable (`$TMPDIR`, `$env:TEMP`, `%TEMP%`) are filled in; a write whose target still holds
  a variable, or follows a `cd` to one, is asked about (`GR-PATH-DYNAMIC`).
- **Paths.** Edits (and the targets of `>`, `tee`, `cp`, `mv`, `sed -i`, `Set-Content`, …) are checked in this order:
  outside the project (ask; directories in the guard's temp list pass), git's own files and hooks, AgentReady's own
  files (`state/`, `records/`, `views/`, `tmp/chat-cards.json`, `kit/` except `kit/overrides/`, the `revisions/` and
  `changes/` of a plan, `config.yaml`, `memory/ACTIVE.md`, `AGENTREADY.md`, adapter files, the key directory, and git
  commands that change the vault's own repository, run there or pointed at it with `-C`, `--git-dir` or `--work-tree`),
  `guard.protected_paths`, approved specification and plan items while no change request is open, the role, the agent
  tools' own settings (`.claude/settings.json`, `.codex/config.toml`, `opencode.json`, `.opencode/plugins/`, `.mcp.json`
  and the like, where a tool reads its hooks, permissions, plugins and MCP servers, and the folders of its commands,
  prompts, agents and tools such as `.opencode/commands/` and `.claude/commands/`, whose text is sent as the person's:
  ask, `GR-AGENT-03`), and finally the scope of the active task or feature (`scope.enforcement`: `warn` passes with a
  warning, `block` denies). The scope includes the patterns that approved `scope` requests added to the feature
  (`agentready request scope <pattern>…`, also spelled `agentready scope request`). With `block`, the `pre-commit` hook
  applies the same scope and the same rule to the staged paths (`AR-E0961`), so a write the guard refused cannot arrive
  through a commit instead. Reading `.env`, keys and certificates is denied. The key directory is denied to the file
  tools and to any shell command that names it, by its path, `~`, `$HOME` or a relative path. Moving, linking or
  replacing a folder counts as doing it to the guarded files inside it, so `mv .agentready x` is denied; a copy that
  fills such a folder is asked about (`GR-PATH-FILL`).
- **Searches.** A command that a search runs on what it finds is judged by the files the search can reach.
  `find . -name config.yaml -exec sed -i … {} +` and `grep -rl … --include=config.yaml . | xargs sed -i …` are writes to
  the vault's `config.yaml` and denied; a change of every file, every `*.md` or every `*.yaml` below the project asks
  (`GR-PATH-FILL`). `find ~/.ssh -type f -exec cat {} +` is a read of the keys and denied. A recursive read, a copy or a
  container's mount of a folder above the key directory or a credentials folder, such as `grep -r x ~`, asks
  (`GR-SEC-03`); name the folder inside it that you need.
- **AgentReady itself.** The program is recognised by its name, by a path or a link that leads to the binary that
  runs the hook, by `go run …/cmd/agentready`, and by its commands when another name comes before them
  (`/tmp/ar approve AR-APR-0001`). Copying, linking, moving or renaming it is denied (`GR-SELF-09`), and so is ending
  its processes by name (`GR-SELF-10`).
- **Agent tools started by the agent.** What reaches a tool as the person's message can approve a card, so an agent may
  not write such messages. Denied are: a tool's own service (`opencode serve|web|api|attach|acp`, `GR-AGENT-05`),
  continuing a session (`opencode run --session …`, `claude --resume|--continue`, `codex exec resume`, `GR-AGENT-06`),
  and text that reads as a decision (`approve AR-APR-0001`), as an argument, on standard input or in any other tool's
  call (`GR-AGENT-04`). For other tools it does not matter what the tool is called; only file tools are left out,
  because a document may mention the commands. Any other run without a person (`claude -p`, `opencode run`,
  `codex exec`) is asked about (`GR-AGENT-07`), and denied in a folder outside the project. Commands that change the
  tool's installation or settings (`plugin`, `mcp add`, `upgrade`, `uninstall`, `machine`: `GR-AGENT-08`) and programs
  that type into another window (`GR-AGENT-09`, `GR-AGENT-10`; `tmux send-keys` to an agent's window, `GR-AGENT-11`) are
  asked about too. `--version`, `models`, `auth list` and `mcp list` pass. A session started in the project has the
  project's hooks, so its calls are judged as well.
- **Sessions and schedules.** A call that starts or moves an agent session in a folder outside the project is denied
  (`GR-SESSION-01`): that session would not load the project's adapter, so nothing it did would be checked. In the
  project it passes; a prompt to a session the tool does not place asks (`GR-SESSION-02`). Work scheduled to run
  later, unattended (OpenCode's automations, Claude Code's `CronCreate`, `ScheduleWakeup` and `RemoteTrigger`), asks
  (`GR-SCHEDULE-01`), whatever `guard.network` says; Claude Code's `SendMessage` is a prompt to another session. While
  `agentready stop` is in force both are denied.

## Commands inside other programs

Many programs run a command of their caller's. The guard reads that command out of the arguments, the script or the
text on standard input and judges it as if it had been typed; `awk 'BEGIN{system("rm x")}'` is denied as `rm x` is.

| Program | What is read |
|---|---|
| Shells and launchers | `sh -c`, `bash --rcfile`, `eval`, `trap`, `.`, `cmd /c`, `start`, `powershell -Command`, `Invoke-Expression`, `sudo`, `env -S`, `env -C`, `nohup`, `timeout`, `nice`, `setsid`, `flock`, `unshare`, `chroot`, `watch`, `script -c`, `expect`, `busybox`, `wsl`, `agentready run` |
| Programs that run one for each item | `xargs`, `parallel`, `find -exec`, `fd -x`, `entr`, `forfiles`, cmd's `for`, `ForEach-Object` |
| Text tools, editors and pagers | `awk` (`system`, pipes, `print >`), `sed` (`e`, `w`, `-i`), `vim`/`ex`/`ed` (`:!`, `:w`, `system()`), `emacs --eval`, `less +!`, `LESSOPEN`, `PAGER`, `EDITOR` |
| Archives and copies | `tar --checkpoint-action`, `--to-command` and `-I`, `zip -TT`, `rsync -e`, `ssh -o ProxyCommand`, `scp -S`, `sort --compress-program`, `split --filter` |
| Terminals, services and schedules | `tmux`, `screen`, `systemd-run`, `at`, `batch`, `crontab -`, `schtasks`, `Register-ScheduledTask`, `Start-Process`, `Start-Job`, WMI |
| Git | `rebase --exec`, `bisect run`, `submodule foreach`, `filter-branch`, `difftool -x`, `grep -O`, `-c alias.x=!…`, `--upload-pack`, a patch given on standard input |
| Containers | the command of `docker exec`, of a compose service and of `docker run` with a mounted folder; a container without one deletes only its own files. An option the guard does not know asks, because the command could start behind it |
| Databases, debuggers and builds | `sqlite3 .shell`, `psql \!`, `mysql system`, `gdb -ex shell`, `make SHELL=…`, `make --eval` and a makefile on standard input, `just --command`, `go test -exec`, `npx`, `npm exec -c`, `pnpm dlx`, `uvx` |
| Inline code | `python -c`, `node -e`, `perl -e`, `ruby -e`, `php -r`, `lua -e`, `osascript -e` and the like, also as a here-document: the commands they run and the files they open, write and delete, when the code shows them as text, also through an import under another name, a variable or an argument (`sys.argv[1]`); .NET calls such as `[IO.File]::WriteAllText(…)` |

A command that is there but cannot be read, because it is computed or put together only when it runs, is asked about
(`GR-RX-09`; `GR-RX-06` to `GR-RX-08` when it is the program's name; `GR-RX-04` when a shell, `python3`, `node`, `perl`
or another interpreter takes it from a pipe). A program that a file on the disk holds is not read; see
[limits.md](limits.md).

## The rule table

The rules live in the engine at `assets/rules/guard.yaml`: each has an id, a category, a match, a decision, a
reason and an alternative.

| Category | Examples denied | Instead |
|---|---|---|
| `delete` | `rm`, `rmdir`, `del`, `Remove-Item`, `trash`, `find -delete`, `xargs rm`, `rsync --delete`, `robocopy /MIR`, `git rm` (not `--cached`), inline scripts that delete | `agentready request delete-file <path> --reason …` |
| `git-destructive` | `git reset --hard`, `checkout -- <path>`, `checkout <commit> <path>`, `restore` without `--staged`, `clean`, `stash drop`, `branch -D`, `tag -d`, `rebase`, `filter-*`, `gc --prune`, `config --unset` and `rename-section`, identity changes, `read-tree`, `checkout-index` (`commit --amend`, `stash --all`, `sparse-checkout` and a `checkout` of a word that looks like a file ask) | `git restore --staged`, `agentready feature update`, `agentready request …` |
| `git-protected` | pushing to a protected branch, `push --force\|--mirror\|--delete\|:ref\|+ref`, merging on a protected branch, moving, renaming or replacing one with `fetch`, `pull`, `branch` or `symbolic-ref`, `send-pack`, `gh pr merge\|review`, `glab mr merge\|approve`, and the same through `gh api` | `agentready merge`, `agentready push` |
| `hook-bypass` | `--no-verify`, `git commit -n`, `core.hooksPath`, `git config --edit`, writes under `.git/hooks`, `HUSKY=0`; git settings that run a program on later commands (`alias.*`, `core.fsmonitor`, `core.pager`, diff and filter drivers, a stored `core.editor`), redirect a push (`push.default`) or include another configuration file (`include.path`), settings passed through `GIT_CONFIG_*` variables, other programs or hooks for git (`--exec-path=`, `--template=`, `GIT_EXEC_PATH`), another home folder for git or AgentReady (`HOME=/tmp/x git commit`), and `gh alias set`. An editor, pager or ssh command given for one command (`GIT_EDITOR=…`, `GIT_SSH_COMMAND=…`, `-c core.editor=…`, `-c core.pager=…`) is judged as the command it runs; one read from a variable with `--config-env` is denied | fix the check, or ask for a policy change with `agentready request policy …` |
| `self-protection` | the human-channel commands above, under any name of the program; copying, linking or moving the program, ending its processes; setting, unsetting, un-exporting (`export -n`) or clearing (`env -i`) `AGENTREADY_*` variables or the agent marker `CLAUDECODE` | relay the card to the human |
| `privilege` | `sudo`, `su`, `doas`, `pkexec`, `runas`, `Start-Process -Verb RunAs` | ask the human |
| `remote-exec` | `curl … \| sh`, `bash -c "$(curl …)"`, `iwr … \| iex`, encoded PowerShell; a shell or another interpreter fed text the guard cannot read (`… \| base64 -d \| sh`, `… \| python3`) and a program whose name is computed (`$X …`, `%X% …`, `!X! …`, PowerShell's `& $x …`) ask, as does any program told to run a command the guard cannot read | download, show the human, ask |
| `system` | `mkfs`, `format`, `diskpart`, `dd of=/dev/…`, `shutdown`, recursive `chmod`/`chown` on `/` | ask the human |
| `packages-system` | `apt`, `brew`, `winget`, `choco`, `scoop`, global `npm -g` | ask the human |
| `packages-project` | `npm install <pkg>` (and npm's short forms such as `npm i`, `npm inst`), `pip install <pkg>`, `uv add`, `cargo add`, `go get`, `dotnet add package`; a package given by a URL or a git remote (`npm install https://…/pkg.tgz`, `pip install git+https://…`, `pip install -e git+https://…`) counts as a new dependency, a local path (`npm install ./packages/x`) does not | listed in `deps.preapproved`, or `agentready request command --reason … -- <install command>` |
| `secrets-read` | `cat .env`, reading `*.pem`, `*.key`, `id_rsa*`, `.git-credentials`, `.pgpass`, key stores, and the places tools keep credentials: `~/.aws/credentials`, `~/.kube/config`, `~/.docker/config.json`, `~/.config/gh/hosts.yml`, `~/.config/gcloud/`, `~/.azure/`, `~/.ssh/`, and the agent tools' sign-ins, sessions and service password (`~/.codex/auth.json`, `~/.claude/.credentials.json`, OpenCode's `auth.json`, `service.json` and database) (`.env.example`, `*.pub`, `known_hosts` and `~/.ssh/config` pass); searching, listing or archiving those folders (`grep -r … ~/.ssh`, `tar … ~/.aws`), a search pattern that matches a secret file (Grep's glob `**/.env*`), a diff of one (`git diff .env`), and handing one to `agentready import` | use the example file |
| `agent-bypass` | starting an agent tool with its own safety switched off: `--dangerously-skip-permissions`, `--yolo`, `--approval-mode=yolo`, `--permission-mode bypassPermissions`, `--sandbox danger-full-access` and the like; the tool's service, a session to continue and text that reads as a decision (see above). Other runs, `crontab`, `at`, `schtasks` and programs started at sign-in ask | start the agent without that option; let the person write to their session |
| `mcp` | with `guard.require_mcp_pins` on, a call to an MCP server that is not pinned, changed since it was pinned, or named in no project settings file (`GR-MCP-01`; see [MCP servers](adapters.md#mcp-servers)) | a human checks it and runs `agentready mcp pin` |
| `network` | `curl`, `wget`, `ssh`, `rsync`, `Invoke-WebRequest`, `gh api`, installing the declared dependencies (`npm ci`/`install`, `pip install -r`, `poetry install`, `bundle install`), `go mod download` | follows `guard.network`: `ask` by default, `allow` with profile `sandbox`; an explicit `guard.network` wins |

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
`guard.allowlist_only: true` only commands an allow rule names pass. Three files in `internal/guard/testdata` are
replayed by the tests on every change: `corpus.txt` (over 390 commands across the three shells, with the false-positive
traps such as `echo rm -rf x` and `git log --grep=reset`), `detours.txt` (over 1,900 commands: ways around a rule, and
their harmless neighbours) and `ordinary.txt` (over 400 everyday commands that must stay as they are).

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
