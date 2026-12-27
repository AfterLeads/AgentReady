# Changelog

All notable changes are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.2.0] - 2026-12-27

The install scripts set up `PATH` themselves, and one command removes AgentReady from the computer again. Projects set
up with 1.1.0 go on as they are; nothing in them has to be changed.

### Added
- `agentready uninstall --global` removes AgentReady from the computer: it takes the git hooks and the agent tools'
  files out of every project it knows, takes back the installer's `PATH` change and deletes the program, also a copy
  from `go install`. It is for a person at a terminal, lists everything first and asks once. Work under way in any
  project stops it before anything changes, and a project that fails keeps the program in place, because that project's
  hooks still need it. Your files, every `.agentready` folder and the approval key stay; `--delete-key` also deletes
  the key, after its path is typed. `--dry-run` only lists, and `--search <folder>` finds projects that it cannot know:
  copies, and those set up before 1.1.0 and not used since. On Windows, which does not delete a program that is in use,
  the file is moved into the temporary folder and named. See [docs/install.md](docs/install.md#remove).
- `agentready --version` prints the same as `agentready version`.
- Every changing command notes in AgentReady's own folder for your account where its project is, so that `uninstall
  --global` finds it.
- `scripts/install.sh --no-modify-path`, `scripts/install.ps1 -NoModifyPath` and `AGENTREADY_NO_MODIFY_PATH=1` leave
  `PATH` alone; `AGENTREADY_INSTALL_DIR` chooses the folder.
- [docs/install.md](docs/install.md): installing, updating and removing, with everything the installers change and how
  to undo it by hand.

### Changed
- The install scripts put the program's folder on your `PATH`, so that `agentready` runs from any folder and there is
  no command left to paste. `install.ps1` puts it in front of your account's `Path` and keeps every other entry exactly
  as it is written, and the window that is open finds the program at once. `install.sh` adds one marked line to the
  startup files of bash, zsh, ksh, mksh, fish and other POSIX shells. Installing again adds nothing twice. On a build
  machine no setting changes; on GitHub Actions the later steps of the job find the program.
- Both scripts name every other version of `agentready` on the `PATH`, and say which one runs.
- Both scripts replace the program that is there only when the new one runs on the computer.
- `install.sh` stops when it runs with `sudo` and would install into another person's home folder.
- `agentready init` refuses your home folder, a folder such as Desktop, Documents or Downloads in it, and the top of a
  drive, and no longer suggests committing what is in them. A project needs a folder of its own; a repository that you
  made of such a folder on purpose still works.
- `agentready uninstall` outside a project with AgentReady exits 9 and says how to remove the program (it was 3).
- golang.org/x/term 0.49.0, golangci-lint 2.16.0 and govulncheck 1.11.0, which waited until 1.1.0 was out.

### Fixed
- The command that `install.ps1` 1.1.0 asked you to paste filled in the variables of the other entries of your `Path`
  (`%USERPROFILE%\bin`) and stored them as plain text.
- `irm … | iex` left strict mode and "stop at the first error" switched on in the window it ran in.
- `install.ps1` could not replace an `agentready.exe` that was running, and took a 32-bit PowerShell on 64-bit Windows
  for an unsupported processor.
- A download of `install.sh` that breaks off in the middle runs nothing, and with the `wget` of BusyBox (Alpine) it finds
  the latest release.
- `agentready uninstall` in a project whose folder was moved left the git hooks in place, and in a copy of a project it
  took out the hooks of the original.
- A project whose `.agentready` folder was deleted by hand, or cannot be opened, refused every commit, and `agentready
  uninstall` could not help. It now takes the hooks out.
- `agentready uninstall` left hooks behind in `.git/hooks` when `core.hooksPath` was set later, stopped at a damaged
  record of the hooks or the agent tools' files, and dropped lines that somebody had added to one of AgentReady's hooks.
  It now keeps those lines beside the hook.
- `agentready uninstall` that was cut off could lose a hook that `hooks install --replace` had replaced.
- When the history that AgentReady keeps in `.agentready/.git` was deleted or damaged, for example by a power cut, the next
  command recorded its changes in your project instead: a commit on your branch, a protected one too, with everything
  that you had staged. AgentReady now stops there, and `agentready init` starts recording again. `agentready doctor` names
  the damage.
- When git could not read your own settings file, `agentready init` spoke of an internal error. It now names the line.
- When `.agentready/config.yaml` was lost, `agentready init` put the default settings in its place and said "No changes": a
  project in Lazy mode quietly lost it, and your checks were gone. It now brings back the version that AgentReady saved
  last, and says so.
- Installing an adapter made an agent tool's settings file readable for everybody on the computer when it was private.
- A hook that does not find the program also says what to do when AgentReady was removed on purpose. Projects set up with
  an earlier version get the new text with `agentready hooks repair`.

## [1.1.0] - 2026-12-25

The first published release; 1.0.0 and 1.0.1 were tagged, but their archives were never published. Lazy mode, the
settings page, chat commands, guard rule packs, more adapters, repository and dependency checks, the importer for
RepoWill projects, everyday commands, messages in Arabic, signed merge evidence and GitHub rulesets.

### Added
- Chat commands: `/agentready-lazy on|off|report|seen`, `/agentready-status`, `/agentready-approve`, `/agentready-deny`,
  `/agentready-answer` and `/agentready-stop` in Claude Code, OpenCode, Cursor, Gemini CLI, and, typed as a message, in
  Codex CLI, GitHub Copilot and Cline. AgentReady reads them from the message the person typed, before the agent sees
  it, and writes the answer itself. The command files do nothing by themselves, and a subagent's prompt, a run without a
  person or a command that arrives while the agent works is refused for everything that is the person's alone.
  Approving takes the same command twice: the first shows AgentReady's own card. See
  [docs/adapters.md](docs/adapters.md#chat-commands).
- `agentready lazy on`, `lazy off` and `lazy status` switch Lazy mode with every setting it needs, in one change, and put
  back what was there before. Changing only `profile: lazy` in the file left it half on, because the settings that
  `init` writes win over the profile; `status`, `config validate`, `doctor` and the settings page now say so. When
  somebody else than the person switches it off, the stricter settings stay. `agentready mandate grant` gives a plan that
  was approved before a mandate, and `approval.lazy_at_terminal` keeps the switch at the terminal.
- The settings page has a Lazy mode switch, lists the chat commands and where they work, says when work is stopped, when
  a git remote is not trusted and when Lazy mode is only half on, offers to load again when the file has changed, and
  explains the agent tools in Arabic too. Choosing a profile keeps the values you chose yourself, and going back to the
  first one leaves nothing of the others behind.
- `agentready remote trust [<remote>]` records, by a person, the address that protected branches follow; `init` records
  the remotes it finds and prints them, and `hooks status` and `doctor` show them.
- `LICENSE-0BSD`: the text of the licence of everything AgentReady writes into a project, named in the skills, the hook
  shims, the plugins and the workflow file.
- Plan mode chooses the workflow itself: the person describes what they want and never names a workflow, a size or
  how to split it. The planning agent picks one of six plan shapes (quick change, bug fix, one feature, several
  features, new product, same behaviour) or four routes (a change request, an import of plan documents, an
  investigation, one question back), says which in one line and records it with `agentready new plan --workflow
  <workflow> --reason "…"`. `agentready plan suggest` adds the project's facts to the signals the agent read in the
  person's words, in any language, and applies the rules in order, with one question when two workflows are close;
  `agentready plan workflows` lists them and `agentready plan workflow` switches one. The workflow is part of the
  plan's hashed revision, the approval card shows it with its reason and how to ask for another size, and an
  approved plan's workflow changes only through a change request. `plan check` refuses a plan whose structure
  contradicts its workflow (PLC-09) or, before its approval, one that names none (PLC-11), and warns when a smaller
  workflow may fit or a fix has no criterion verified by test (PLC-10); the plan reviewer weighs the size. Every
  workflow keeps every check, the review and the person's approval. Under `profile: lazy` product areas the person
  settled in an earlier approved plan carry over to the next plan's interview, and the card lists them and every
  area settled as not applying. See [docs/planning.md](docs/planning.md#choosing-the-workflow).
- Lazy mode tester: a fourth agent role, `agentready-tester`, writes acceptance tests from the specification and
  seals them. It may write test files only: the guard refuses any other write, a commit or a review from it, and
  OpenCode's permissions allow it to edit only test files. With one model family, `lazy next` gives the tester the
  sealing step (the feature's own tests, then one hidden test per criterion), `tests seal --hidden` takes hidden
  tests out of the working tree, and a failing hidden test becomes the implementer's step to fix the product
  without seeing the test.
- Lazy mode, first stage: `profile: lazy` sets phase approval with the new `mandate` approval channel, blocks
  changes outside a task's scope and over budget, and asks for a plan completeness of 95. The `lazy` keys hold the
  mandate (risk tiers approved without a person or listed for a checkpoint, how separate reviewers must be, reviewers
  for wide changes, the planted fault score, approvals before a checkpoint, tripwires). They are validated, on the
  settings page in English and Arabic, and part of the guarded policy under `profile: lazy`, so loosening them needs
  a policy request. Under `profile: lazy` a plan approval also grants a mandate: the card says what it allows,
  the person's approval at the terminal seals it into the approval record, `config.yaml` can narrow it but never
  widen it, `agentready mandate show` shows whether it holds and `agentready mandate revoke` ends it. Before a
  merge into the phase branch, the mandate decides from recorded evidence (the change's risk tier, acceptance
  criteria with passing tests, how separate and how many the reviewers are, weakened tests, planted faults when
  required): it approves, approves and lists the merge for the person, or asks the person through a feature
  approval. `agentready mandate checkpoint` is the person's look at what it approved: accepted merges earn their
  area trust (wider changes merge without a listing after 8 in a row, 12 with one model family), and a turned-down
  merge drops its area a level. The mandate also approves housekeeping a person can undo (deleting a feature's own
  files, or the branch of a merged feature), and repeated guard denials set the emergency stop. `agentready feature mutate` plants faults in a feature's new lines,
  one at a time, on a fresh checkout and lists the lines its tests do not check; the mandate needs the share caught
  to reach `lazy.mutation_min`. `agentready tests seal` lets a reviewer session seal acceptance tests the implementer
  cannot change (a changed one stops the mandate), with a hidden share kept in the vault that `agentready tests
  run-sealed` runs on a fresh checkout of the head. Under `profile: lazy` a plan is proposed only after its interview
  is done (`agentready interview status`, `settle`, `round`): every area of the product and of each feature settled,
  with no cap on questions, and every assumption listed on the plan's approval card. `agentready production bar` lists what a real product of
  the project's kind needs (picked from its types and six answers recorded with `production answers`); each item is
  met by evidence or waived by a person at their terminal, and under `profile: lazy` the plan's last phase cannot
  close while one is open. `agentready lazy next` names the one next step of a Lazy mode run and who takes it: the
  agent, a fresh reviewer session or the person; `agentready lazy run --tool claude-code|opencode|codex` runs those
  steps in fresh sessions of the tool, with its fixed headless command, until one needs the person. See [docs/lazy.md](docs/lazy.md).
- Lazy mode second opinion: when a change needs more independent reviewers than passed it (`lazy.reviewers_t2`),
  `review request` accepts another round at the same head and `lazy next` asks for it, instead of sending the merge
  to the person.
- Lazy mode rescue: after three runs of one step that changed nothing, across driver runs, the step goes to the
  person; `agentready lazy rescue` shows the diagnosis (the last exit, the end of the tool's output, what is still
  missing) and `--hint`, in the person's terminal, gives the agent fresh tries with the hint in its prompt.
- Lazy mode questions: `agentready interview ask --topic <area>` records a question for the person, from the question
  hunt or from an agent during the build instead of guessing; the run waits and `interview answer`, in the person's
  terminal, settles it. Only a reviewer session or a person records a round of the hunt.
- Lazy mode access matrix: `agentready production matrix` crosses roles (logged out and another customer's user
  included) with resources and actions, `production cell` gives each cell its outcome and test; under profile lazy
  the access and tenant items of the production bar are met only by a complete matrix whose tests appear in the code.
- `adopt import` reads plans written with GitHub Spec Kit (user stories with their acceptance scenarios, FR- and
  SC- items, identifiers carrying the feature's number) and OpenSpec (requirements and scenarios, removed ones left
  out), and lists each open question the source marked. See [docs/existing-projects.md](docs/existing-projects.md).
- Lazy mode run fixes found by a scripted trial of a whole run: a phase condition that needs a change to the
  settings is now the person's step (`agentready ui`), and the phase profile step names the switch to the phase
  branch before `verify --profile phase`.
- Lazy mode checkpoint report and inbox: `agentready lazy report` (also `--markdown`) shows every merge approved
  without you since your last look, the ones to look at first on top, with the evidence and how to try each;
  `agentready lazy inbox` lists what waits on you, what blocks the run first; the overview of `agentready ui` shows
  both as the Lazy mode cockpit.
- The settings page: `agentready ui` opens every setting of `config.yaml` in the browser, each with a plain
  explanation in English and Arabic, its default and a mark when it protects the project. Proposed checks are
  confirmed with a button instead of deleting `confirm: true`, checks are added and removed, profiles fill in their
  settings, agent tool adapters are installed and removed, and a project without AgentReady can be set up from it.
  The page validates before it saves, writes `.agentready/config.yaml` in the project root, refuses to overwrite a
  file changed since it loaded, repairs a broken file and lists recent saves with Undo. A save that loosens
  protection waits for a code typed in the terminal that runs `agentready ui`; the command refuses to start for an
  agent. The page is served on 127.0.0.1 only, on a free port, with a one-time key, while the command runs, and
  loads nothing from the network. See [docs/settings-page.md](docs/settings-page.md).
- The guard denies starting an agent tool with its own safety switched off (`--dangerously-skip-permissions`,
  `--yolo`, `--approval-mode=yolo`, `--sandbox danger-full-access` and the like), and denies reading the places tools
  keep credentials (`~/.aws/credentials`, `~/.kube/config`, `~/.docker/config.json`, `~/.config/gh/hosts.yml`,
  `~/.config/gcloud/`, `~/.ssh/`, `.git-credentials`, key stores). Opt-in rule packs `guard.packs: [cloud, database,
  containers]` deny deleting cloud resources, dropping databases and pruning containers or cluster resources, and ask
  before infrastructure and cluster changes.
- OpenCode live guard: `adapter install opencode --with plugin` writes `.opencode/plugins/agentready.ts` for the
  OpenCode major version installed (1.x or 2.x). Every tool call goes through the guard before it runs and is blocked
  when the engine cannot answer; the orientation, approval from the chat and checkpoints work as for Claude Code. The
  plugin is written only when its self-test passes, and `adapter status` and `doctor` report the self-test. A new
  `opencode` hook translator reads its calls.
- Stop gates: `gate_profiles.stop` names gates that run when the agent ends its turn; their failures go back to the
  agent (Claude Code, Codex, Cursor, OpenCode) so it carries on, at most `limits.stop_rounds` rounds in a row (default
  3) and never the same failures twice. They record no run and decide nothing.
- Claude Code settings: the adapter wires `ConfigChange`, which blocks a change to the settings that removes or alters
  the hooks and rules AgentReady installed (`GR-ADAPTER-01`), and `InstructionsLoaded`, which warns when AgentReady's
  instruction file was changed. The `Stop` hook waits up to 600 seconds for the stop gates, in Codex too.
- Look-alike package names: a new npm, PyPI or crates.io package whose name is one small step from a popular package
  (a typo, other separators, a look-alike letter or an added word) is denied by `GR-DEP-02`, naming the package it
  resembles. The popular names ship with AgentReady; `deps.lookalike_protect` adds the project's own names and
  `deps.lookalike_ignore` leaves deliberate ones alone.
- Copilot, Gemini CLI, Cline and Windsurf adapters: `adapter install gemini|copilot|cline|windsurf` writes each tool's
  rules, skills and hooks (Cline's on macOS and Linux), and `hook agent` reads their payloads, so their tool calls go
  through the guard.
- MCP servers: `agentready mcp list` lists the servers the project's agent tools start, with a fingerprint and pin
  state; `agentready mcp pin` (human) records them as checked, and `guard.require_mcp_pins` denies calls to servers
  that are not pinned or changed since (`GR-MCP-01`); `doctor` warns about them.
- Repository checks run as built-in gates: `builtin:files` (forbidden and large files), `builtin:conflicts` (merge
  conflict markers), `builtin:portability` (names that break on Windows or macOS) and `builtin:text` (line endings,
  byte-order marks, trailing spaces, final newlines, mixed indentation), set under `checks` (see docs/checks.md).
- Commit rules: `git.commit.identity` limits who may author (and commit) changes, `git.commit.atomic` limits a
  commit's files and lines and can require `docs` and `test` commits to touch only documentation or tests, and
  `git.commit.signing` (`off`, `any`, `ssh`, `gpg`) refuses a commit git would not sign; `doctor` checks the identity
  and signing ahead of time (see docs/hooks.md).
- `builtin:workflows` checks GitHub Actions workflows: jobs without permissions, `write-all`, actions not pinned to a
  commit hash (`checks.workflows.pin_actions`), scripts that expand values an outsider sets, `pull_request_target`
  workflows that run the pull request's code, and checkouts that keep the token.
- Secrets: rules for 24 more services with fixed credential formats (Slack and Discord webhooks, Stripe, npm, PyPI,
  GitLab, Vault and others), `secrets scan --history` for secrets any commit added, and a `builtin:secrets` gate that
  scans the working tree.
- `builtin:docs` checks the documentation of a branch's work: required files (`docs.required`), documentation that
  must change with code (`docs.coupling`, excused by a `Docs-Not-Needed:` trailer with a reason), changelog entries
  for chosen commit types (`docs.changelog`) and review dates (`docs.stale_days`).
- 'agentready check' runs the repository checks over the working tree or, with --staged, over exactly what the next
  commit holds, and writes its report as text, JSON, SARIF 2.1.0, JUnit or Markdown. A baseline accepted by a human
  ('check accept') and dated checks.exceptions keep known findings from failing checks and gates while they wait to be
  fixed.
- Gates take paths: a gate whose globs match nothing the branch changed is skipped and counts as passed, and it always
  runs on the target branch, where what changed is unknown. checks.pre_commit names checks the pre-commit hook runs
  over the staged files, refusing a commit with a new finding (AR-E0968).
- 'agentready deps check' checks every package version the lockfiles pin, offline: look-alike names always, and known
  vulnerabilities and malicious packages from local copies of the OSV database that deps.advisories names. AgentReady
  never downloads them and makes no network calls. deps.vex statements silence advisories that do not affect the
  project.
- 'agentready deps review' lists what changed in the lockfiles since the work's base and fails on a version whose
  checksum changed or a package from an unusual or moved source; install scripts and downgrades are listed for a
  reviewer. 'agentready deps settings' checks that npm, pnpm, Yarn Berry, Bun, uv and Cargo wait deps.min_release_days
  (7) before installing a new release, and gives the line to add. 'agentready deps sbom' writes an SPDX 2.3 or
  CycloneDX 1.6 bill of materials of the locked packages.
- 'agentready import repowill [folder]' maps a RepoWill project's rules (.repowill/policy.toml) to config.yaml:
  protected branches and paths, branch and commit rules, identities, gates and their profiles, check exceptions,
  dependency and docs settings. It lists every setting it does not carry over, writes nothing without --write (which a
  human confirms), and never touches the RepoWill files.
- 'agentready undo' reverses the engine's last change that recorded its inverse (a clean feature update, an import
  into config.yaml) while nothing has changed since; 'undo --list' shows what can be undone, and each undo can itself
  be undone. Importing config needs a person.
- 'merge <feature> --preview' shows the commits, files, conflicts, gates, blockers and merge message without changing
  anything.
- 'agentready overlap' and 'feature status' name the other features in flight that change the same files.
- 'agentready explain <code>' shows what a message means, why it appears and how to fix it; 'status --line' prints one
  line for an agent tool's status bar.
- Merge commits carry an 'AgentReady-Evidence' trailer: the hash of the evidence manifest (the run, review and
  approval records) kept with the merge run.
- A gate with 'inputs' reuses its passing result while the files they match, its settings and the AgentReady version
  are unchanged; failures always run again and 'verify --fresh' runs everything. Giving a gate inputs is a policy
  weakening.
- 'agentready mcp serve' offers AgentReady to agent tools over MCP on standard input and output (no port): read-only
  views and filing requests, each through the matching command and its rules.
- 'agentready checkpoint list' and 'agentready checkpoint restore <checkpoint>' put a checkpoint's files back on top
  of the same commit, after a checkpoint of what they replace; 'agentready undo' reverses a restore.
- Commits made in an agent session get a trace note under refs/notes/agentready (session, tool, model, task); the
  setting evidence.trace_notes turns it off.
- Every message has an Arabic text: with AGENTREADY_LANG=ar, refusals and 'agentready explain' are shown in Arabic;
  --json stays in English.
- The progress page ('agentready report view') also lists the gates with their latest results, the branches in flight
  with the files they share, and the rules in effect; it stays a file, with no server.
- Merge commits now carry their evidence in a git note under refs/notes/agentready-evidence. With evidence.sign on,
  the note is signed with an Ed25519 key that a person makes with agentready evidence key. agentready evidence verify
  checks the notes, with or without a vault, so CI can check them too.
- agentready remote protect --rulesets protects a branch with a GitHub repository ruleset, updated in place when
  applied again. agentready remote check reports where GitHub's rules have drifted from the merge mode. agentready ci
  init writes a pinned, read-only GitHub Actions workflow that checks the evidence of every merge.
- agentready report baseline checks the repository against Level 1 of the OpenSSF OSPS Baseline, offline.
  gate_profiles.release lists gates that must pass in a release run at the commit before agentready release tag tags
  it.

### Fixed
- `agentready version` names the release when AgentReady was installed with `go install …@latest`; before, it said
  `0.1.0-dev`, like a build from an unreleased commit.
- **Git hooks: a protected branch follows only what the trusted remote confirms.** The hooks believed `origin/main`, which
  anyone with a shell can point at another commit. They now ask the remote itself, at the address a person trusted, with
  settings that `git -c`, variables, an included file or another home folder cannot change. Variables given for one
  command no longer change the key, the vault or the git program a hook uses; taking a branch out of
  `git.protected_branches` frees it only after the policy change is approved; `git gc` works; and the check of the
  message sees the lines that `git commit -m` keeps. A remote added after `init` needs one `agentready remote trust`.
- **Guard: commands hidden inside other programs.** `awk`, `sed`, `vim`, `find -exec`, `tar`, `ssh`, `tmux`, containers,
  databases, inline code, here-documents and many more run a command of their caller's; the guard now reads and judges
  it, fills in variables and aliases, and asks when it cannot read one. AgentReady is recognised under another name, the
  person's commands (`lazy on`, `mandate grant`, `remote trust` and so on) are denied to an agent while their `--help`
  passes, and the agent tools' own command lines, services, sessions and texts that read as a decision are judged. The
  sign-ins of agent tools count as secrets, `pip install -e git+…` as a new dependency, and `SHELLOPTS` and
  `BASH_FUNC_…` are refused. A here-document with a commit message is no longer denied, and matching a pattern with many
  `**` no longer takes exponential time.
- **OpenCode.** The plugin takes nothing from its environment: `AGENTREADY_BIN` could put another program in the engine's
  place. A plugin that is in place stays when its self-test fails later. For OpenCode 1.x, `opencode.json` and the agent
  files are written in that version's form (before, 1.x did not start), `adapter status` and `doctor` say when the files
  are for another version, AgentReady's rules always stand last, and taking the adapter out gives back your file as it
  was.
- **Saving settings.** Every save, from the page, the chat or the terminal, refuses (`AR-E1206`) when `config.yaml`
  changed in between, and a save that cannot be recorded puts the file back. `agentready undo` of a settings change that
  loosens protection shows what loosens and takes the person's code as the approval; before, it asked for the code and
  then refused.
- When git could not read one of its own settings files, or refused a folder that belongs to another user ("dubious
  ownership", common on Windows drives), AgentReady said "no vault found" and advised `agentready init`. It now names
  git's reason (`AR-E0304`). A command that a message tells you to run quotes its arguments, so Git Bash keeps the
  backslashes of a Windows path.
- Taking an adapter out of a JSON settings file gives it back exactly: a value that stood where the adapter's belongs, a
  rule you had twice and characters such as `&&` come back as they were.
- The scan of the vault took a long computer or user name for a secret, such as `payments-worker-7d9f8b6c5d-x2x4z` or
  one with a UUID in it, as build servers, containers and cloud desktops have. `agentready secrets scan` then failed on
  AgentReady's own worklog, and a person with such a user name could not approve anything (`AR-E0617`). These names are
  now left out where AgentReady writes them into its records; everything beside them is scanned as before.
- A test of the secret scan failed now and then, because it drew its secrets at random. They are now the same in every
  run.
- The project's own tests never passed on GitHub's runners. `tools/dev test` ran all command-line tests in one process,
  which took longer than its limit on Windows and longer than the job's on macOS; it now runs them in parts side by
  side, and a job's limit is well above the tests' own. A run that is stopped at its limit says so and names the test,
  and one run shows every failure instead of only the first. What Windows does to a lock file that is being deleted is
  tested on every system, a time limit is not held against the race detector, and the coverage baseline, which is
  recorded on Linux, is compared only there (the thresholds hold everywhere). On macOS the tests take a folder's two
  names (`/var`, `/private/var`) for one. git's own upkeep (`gc`) is off in the tests: it runs in the background and
  could still write into a test's folder while the folder was being deleted. Every test runs under the same long
  computer and user name, tests of a wait use Go's simulated clock (`testing/synctest`), the time of the git hook is
  measured with the other speed limits instead of beside other tests, and a download that fails on a GitHub runner is
  tried again.
- A project with no code yet got `gates: []` from `init`. Every task must name a gate that exists, and only a human may
  change `config.yaml`, so the agent's first plan failed `lint` with "gate is not defined" and the agent could not fix
  it. When detection finds no command to run, `init` now writes the built-in repository checks (`files`, `conflicts`,
  `portability`, `text`) and the secrets scan as gates, in every profile but `stop`; they need no confirmation, and the
  human adds the build and test commands beside them later.
- `agentready help adapter install` names the OpenCode live guard plugin under `--with` and shows
  `adapter install opencode --with plugin` among its examples; before, the help named only Codex's parts.
- `agentready init` adopted `config.yaml` as the approved policy itself, though the documentation says the first
  changing command after it does. So confirming the proposed gates or choosing `profile: lazy` right after `init`
  needed a `policy` request. `init` now leaves the policy alone, also when it runs again to continue a setup.
- `agentready lazy run` passed a step's instructions to the agent tool as the last word of its command line. On
  Windows an agent tool installed with npm is a `.cmd` file that `cmd.exe` runs, and `cmd.exe` cuts a word at its
  first line break and reads characters such as `&` and `|` in it, so the tool got only the first line and text
  from the plan could reach the shell. The instructions now go on the tool's standard input for every tool
  (`codex exec -` reads them there), the command line holds only fixed words, and `--dry-run` shows the two apart.
- A full review of every command, document and message (December 2026) fixed the following.
  - **The guard.** `agentready run -- <command>` now has its command judged; before, anything passed through it.
    The guard follows `cd`, `~` and variables in shell paths; decodes bash `$'…'` escapes; reads `>(…)`
    substitutions (no more endless analysis) and here-strings (`<<<`); sees through piped scripts, shell options,
    functions, PowerShell assignments (`$a = Remove-Item x`), `<# … #>` comments, computed programs (`& $x …`) and
    cmd forms that hid the command; reads Windows names without trailing dots, spaces and stream suffixes; reads a
    prefix of a git long option as the option; judges a merge or push on the branch the line switched to; checks
    where a copy into a folder lands and the files a grep reads; judges `git -c core.pager=…` as the program it
    runs, and finds the program of `Start-Process` after a flag with a value such as `-WorkingDirectory`. It now denies: git settings that run programs or skip the hooks (also from `--config-env`), git changes
    to the vault's repository and path checkouts, every human-channel command, shell reads, searches and archives
    of the key directory, credential folders (`~/.ssh`, `~/.aws`) and secret file patterns (`**/.env*`), a file
    call that names no file, and `export -n`, `printf -v` and the like on `AGENTREADY_*` variables or the agent
    marker. It asks before an agent changes its tool's own settings and about a cmd program named by `!X!`.
    Installing from a URL or git remote, or with npm's short forms (`npm inst`), counts as a new dependency.
  - **Agent tools.** Argument lists stay whole and shell calls are judged in their own folder; OpenCode plugins
    take no approval from a subagent's prompt; `mcp serve` runs its tools on the vault and session it was given;
    `mcp list` reads Codex's MCP tables whole, so a changed server loses its pin, and matches a tool call to every
    server whose name it can carry; the Codex tester names the project's `tests.globs`; the Claude Code sandbox
    guidance denies reads of the real key folder; turning off an adapter's guard part needs the human channel.
  - **Approvals, requests and the policy.** A gate's `env`, `isolated` and coverage report, `git.merge.mode` and
    `gate_profiles.release` are part of the approved policy, so changing them needs a policy request. `phase close`
    checks the policy before it merges into a protected branch. Approval cards and every human-channel question
    show control characters in agent-written text as escapes, so they cannot redraw the card. A sealed approval
    copied under another approval's identifier, a plan revision record changed or deleted outside AgentReady
    (AR-E0863, reported as drift) and a tag named like a feature branch or its target no longer count. A reviewer
    cannot withdraw or soften the finding a human's denial creates. `pr sync` records a merge only when its merge
    commit is on the remote's target. `request delete-branch` refuses a protected branch in other capitals,
    `request delete-file` refuses `.GIT` and `.git.` and takes paths literally (`web/[i].tsx`), `request scope`
    refuses patterns that cover the whole project in any spelling and the vault or `.git` in any case, and approved
    scope and dependency records no longer expire. A phase tag name that starts with a dash and a branch name like
    `@{-1}` are refused.
  - **Verification and evidence.** A gate fails on coverage values that are not a percentage, a go package that
    failed without a failing test, a TAP bail-out or short plan; keeps its exit code in the summary; runs once when
    named twice. `evidence import` refuses a report in which no test ran; `evidence verify` refuses a revision that
    git would read as an option. Secrets are redacted in `agentready run`'s stored record and in gate and imported
    reports kept in the vault. An added line starting with `++ ` no longer hides later lines from the secrets scan,
    the skipped-test check or the planted-fault check. The skipped-test check sees table-driven, Mocha, Rust and
    NUnit skips; a repeated D6 or D7 failure counts as a repeat. `builtin:secrets` reads text files over 8 MB; the
    checks pass over links to named pipes and devices; the baseline report finds compiled programs over 1 MB; the
    workflows check sees `toJSON(github.event)` and indexed event fields; `deps review` checks every version a
    lockfile pins, and a lockfile rides along with its manifest only when the manifest's dependencies change. On
    Windows a gate's command line reaches `cmd.exe` as written. Runs past AR-RUN-9999 sort by number. `agentready
    run` exits 1, not 124, when a signal ends the command. `production cell` refuses a test name with a line break.
    `check accept` counts the reason's length in characters.
  - **Lazy mode.** `lazy next` names only commands that exist, goes on when no mandate holds, and merges a feature
    the person approved. The production answers are the person's step. Agent tool settings, MCP server files and
    names in another case are T3, the tier reads every changed path as written, and the mandate never approves
    deleting a secrets file. A new seal asks for a new run of the hidden tests; a visible sealed test sealed on
    Windows is not seen as changed. Tripwires and the unseen-merge count hold the sealed mandate, the question hunt
    must follow the last settled area, and an agent can no longer reset its denial tripwire or its rescue count.
  - **The vault and setup.** `doctor --fix`, `resume` and `state rebuild` never rebuild the snapshot from a
    worklog whose hash chain is broken (`state rebuild` refuses with AR-E1001). Only one writer takes over a dead
    holder's lock, and `resume` removes a stale merge lock only while it names the dead holder. Checkpoint restore
    and a restored vault keep line endings under `core.autocrlf`. An import right after `init` adopts the rules it
    writes. `context` never reads a file outside `.agentready/memory/`. `detect` works in a folder whose name holds
    `[`, `*` or `?`, and `detect --history` compares times across time zones. `config explain` warns (AR-W0201)
    when config.yaml does not validate. `init` asks you to add checks when it proposed none.
  - **Planning and memory.** `memory add`, `promote`, `supersede` and `seed` never reuse an AR-MEM identifier
    already in the memory files. New items keep `<`, `>` and `&` as typed. `lint` warns (ITM-FILE) about item files
    it would otherwise ignore. Progress views count approved tasks as approved.
  - **The command line.** `agentready help` lists every command (Lazy mode, interview, production, ci, remote and
    tests were missing). A group run alone (`agentready log`) names the missing subcommand; `help <unknown>` and a
    flag before any command are usage errors. `explain` covers the warning codes, the internal error and the rules
    of memory lint, kit lint and secrets scan. `-v` adds a refusal's values and the build facts. A human-channel
    refusal names the command with its flags. `kit lint --embedded` runs outside a project. Help and docs text that
    named missing commands, flags or the wrong number of roles is corrected.
- On Windows the same folder can reach AgentReady under two names: short 8.3 names (`C:\Users\RUNNER~1`) in the
  working directory or `%TEMP%`, long ones from git. Paths were compared as written, so a project under a short-named
  folder failed eight checks on the Windows release runner: `request delete-file` called its own files outside the
  working tree, a key inside the repository was not refused, and the guard took a write into the vault for a write
  in the temporary directory and allowed it. Paths are now compared in the file system's own spelling (links
  resolved, short names expanded, stored case), on macOS too, where `/var` is a link to `/private/var`. A path on a
  Windows network share is compared as written, so a check never waits on a server.
- The hook fast path's speed test measures what AR-NFR-0002 sets: the median of 50 runs, within 100 ms on Linux and
  macOS and 200 ms on Windows. It took the mean of 5 runs against 100 ms everywhere, so one run that waited on a busy
  Windows machine failed the export.
- On Windows, a command that wanted the project lock could fail with `AR-E0106` ("being used by another
  process") instead of waiting: while another process released the lock, its deletion held the file open, and an
  open of the file meanwhile is refused with a sharing violation. That is now treated as the lock being busy, so the
  command waits as for a held lock, and releasing the lock tries again while a reader has the file open for a moment.
  Windows also refuses every open of a file that is being deleted with "Access is denied"; that is tried again about
  twenty times in a row (some two seconds) and then reported as `AR-E0106`, so a real permission problem still stops
  the command. The lock is
  still taken only by creating the file when no other exists.
- Found in a live run of the whole journey in OpenCode 2.6.6 with a reasoning model in charge: OpenCode's reviewer
  subagent shares the implementer's folder, so its commands without `--session` acted as the implementer and
  `review start` refused with "start a separate session" although it had one. `session start` now says to pass
  `--session` when another session is live in the worktree, the refusal names the live reviewer session, and the
  review skill says to name the session on every command.
- The reviewer and explorer roles may run `agentready help` and `agentready explain`; the reviewer also runs the
  plan checks (`lint`, `trace`, `plan check`, `spec check`, `spec score`, `finding list`) that its plan lenses ask
  about. The roles say to run one command per call: a piped or chained command was refused without a reason.
- `agentready review --help` and `agentready help review finding` list the commands of the group instead of
  "unknown command"; `explain` names the command that reports a check rule such as `CNS-11` or `PLC-08`.
- A PASS refused for an unconfirmed finding says how to confirm it (`review finding update … --status confirmed`),
  and a failed checklist item says that a finding of an earlier round does not count.
- The approval card counts findings a reviewer confirmed as fixed apart (`· 1 fixed`), so a PASS no longer reads as
  an open major.
- The D8 refusal of `task done` says that documentation paths are allowed in every task whatever its scope, and
  that waiving documentation on a task of an approved plan goes through a change request (the guard denies the edit).
- The entropy rule of the secret scan no longer flags an alphabet constant written out in order, such as the
  base62 digits of a short-code generator or the base64 digits; random keys of the same characters are still caught,
  also when glued to an alphabet.
- A Go project whose main package serves HTTP (`ListenAndServe`, `http.Server{`, Gin, Echo or Fiber) is detected as
  an API service instead of a command-line tool, so its API specification uses the general template, not the
  command-line one. `contains` probes in signatures take a glob.
- `doctor` no longer calls `.agentready/analysis/` an unexpected entry: the plan skill writes its research there and
  `adopt import` its ledger.
- `doctor` warns when the OpenCode adapter runs without its live guard plugin, with the command that adds it; the
  plan skill documents `glossary.yaml`, `parameters.yaml` with `{{param:…}}`, and how to add a criterion.

- On Windows, `verify`, `undo` and checkpoints no longer fail when an untracked file has a name Windows reserves (such
  as `aux.txt`): git there refuses to index it, so the snapshot of the working tree leaves it out, and
  `builtin:portability` still reports it.
- With OpenCode 2.x the plugin no longer blocks every `edit` as "names no file", and checks `write` and `edit` calls
  that name their file `path` (1.x says `filePath`); a `shell` call's `workdir` is now the folder its relative paths
  are judged from.
- With OpenCode 2.x run the usual way, through its background service, the plugin no longer blocks every tool call
  with "no vault found": the service runs in a folder of its own, and the plugin now starts the engine in the
  project's folder (1.x too).
- With OpenCode 2.6 the plugin reads the text of a chat message again (2.6 sends it as `{text, files}`), so
  `approve <ID>` typed in the chat works where `approval.channels` lists `prompt-hook`.
- OpenCode 2.x Code Mode (the `execute` tool) no longer gets past the guard: a script asks first, because its `fetch`
  reaches the network (`GR-NET-FETCH`), as `webfetch` does; moving the session or starting one in a folder outside
  the project, where the project's plugin does not load, is denied (`GR-SESSION-01`); a prompt to another session
  asks (`GR-SESSION-02`); removing a worktree is a delete (`GR-DEL-PATCH`); and creating, changing or resuming an
  automation asks (`GR-SCHEDULE-01`), because its shell command or script later runs unattended without the guard.
- A plan whose requirements were left `draft` could be approved and then never start: its tasks wait for approved
  requirements (R3), and an approved revision's requirements change only through a change request. `plan check` now
  warns about a requirement a feature closes that is not approved (PLC-08), a plan review cannot pass while it
  stands, and the planning skill marks the requirements approved before it proposes the plan.
- `import repowill` maps a RepoWill `windsurf` agent to the windsurf adapter instead of skipping it.
- `undo` of an import that weakened the approved policy is no longer refused for that weakening: the policy check
  judges the config.yaml the undo puts back. The import plan now says when the settings would weaken the policy.
- In Git Bash's own window (MinTTY), which Windows programs do not see as a terminal, the human commands now say so
  and name the way out (`AR-E0404`: PowerShell, Windows Terminal or `winpty`) instead of calling the person an agent.

## [1.0.0]

Tagged on 2026-12-22, and on 2026-12-23 as 1.0.1 with the first Windows fixes, which are listed under 1.1.0. Neither was
published as a release.

### Added
- Module skeleton: the `agentready` binary with `version` and `help`, the JSON envelope, stable exit codes and the
  message catalog in which every refusal says what happened, why, and what to do.
- Development automation `go run ./tools/dev check|test|e2e|verify|gen|bench|dist`, an architecture test that
  enforces the package boundaries, and CI on Linux, macOS and Windows.
- Kernel: `init` sets up the private vault (its own git repository, excluded from the project through
  `.git/info/exclude`), detects the project's languages and checks, writes `AGENTREADY.md`, the configuration and
  the memory templates, and can be repeated safely after an interruption.
- `status`, `detect`, `doctor [--fix]`, `config get|validate|explain`, `session start|end|list|show`,
  `stop [--clear]`, `log show|verify` and `state rebuild`.
- The worklog: daily JSON Lines files chained with SHA-256, written under the vault lock with an fsync; a torn last
  line after a crash is repaired automatically and recorded.
- The human channel: `stop --clear` needs an interactive terminal without an agent marker and a typed four-character
  code.
- Works in SHA-1 and SHA-256 repositories; needs git 2.34 or newer.
- Planning items: requirements and measurable non-functional requirements with acceptance criteria, nine
  specification types with their required sections and a component registry, decision records, and the question,
  assumption, risk, parameter, glossary and inventory registers.
- `new req|nfr|spec|adr|plan|phase|epic|feature|task` scaffolds items from built-in templates (overridable per
  project type); `lint` checks schema, references and file format with file and line; identifiers written by hand
  are reserved, and deleting an item AgentReady created is reported.
- `question add|answer|list`, `assumption add|validate`, `risk add|update`; edits keep the file's comments.
- `plan list|show|check`: allocation of approved requirements, criteria covered by tasks, declared and
  non-overlapping scopes, and dependency cycles named member by member.
- `next [--parallel N]`: ready work in plan and roadmap order with every unmet Definition-of-Ready condition, and
  independent units for parallel work.
- `trace`: requirement to criterion to feature to task, its gaps, and the `views/TRACEABILITY.md` matrix.
- Plan revisions: `plan propose --reason` records a manifest of every file the plan rests on, tagged in the vault;
  `plan status` shows the lifecycle and drift, `plan diff [--patch]` compares revisions, and `plan show --rev N
  --file F` shows earlier content. Drift blocks only the features and tasks that rest on a drifted file.
- `feature start [--worktree]`: branch name policy, readiness, fetch and fast-forward of the base, the branch in this
  working tree or in a separate worktree.
- `task ready|start|show`, `step done [--skip-reason]`: Definition of Ready with every unmet condition, leases with
  renewal, expiry and recorded takeover, steps in order, and the four task facets.
- `checkpoint [--note]`: resume points at each step, at session end and on request, each with a work-in-progress
  commit under `refs/agentready/wip/` that leaves the index, working tree and branch untouched.
- `run -- <command>`: runs a command without a shell and records it with its exit code, duration and capped
  output; the exit code is the command's own.
- `verify [--profile P] [--gate g]`: runs the configured gates with timeouts that stop the whole process tree,
  reads JUnit XML, `go test -json` and TAP reports to find the acceptance criteria that passing tests name (with a
  fallback scan of test files), reads Go cover profiles, LCOV and Cobertura for thresholds and a no-decrease ratchet
  against the default branch, and stores the run with its logs. Runs on a dirty tree are not evidence.
- Last known good per branch, shown by `status`; flaky gates are recorded with the tests whose results differ and a
  known-issue note in the inbox.
- `env check`: the configured tools against their pinned versions; every run records the versions.
- A gate without a command is a configuration error.
- `task done`: the Definition of Done checked in order (lease and steps, clean tree, linked commits, scope and size,
  gates at head, criteria covered by tests or evidence notes, no placeholder or newly skipped test, documentation,
  verified facts, budgets), each refusal recorded with its reason and the next step; done tasks keep their evidence
  run, commits and changed files, and repeating `task done` changes nothing.
- Commits are linked to tasks through the `Refs:` trailer or `task attribute`.
- `evidence add|list|import`: notes for criteria verified by other methods, facts with their source, tracked
  exceptions, and imported JUnit, `go test -json` or TAP reports.
- `task block|unblock` with a kind and a condition; `next`, `status` and the progress view say why a task waits.
- Attempt limits and repeated identical failures open an escalation that only a human resolves.
- Budgets for attempts, time, commands and changed files and lines, warned as `AR-W0830` or enforced with
  `budgets.mode: block`.
- `feature verify` runs the feature profile at head on a clean tree; `feature status` lists the review
  prerequisites with the command that meets each.
- `views/PROGRESS.md` and task counts in `status`.
- The trace lists each criterion's passing tests and evidence runs, and existing behaviour verified by a passing
  test at the protected head closes its gap.
- Independent review: `review request` (feature rounds with merge base, head, changed files, delta and carried
  findings; plan reviews bound to the proposed revision), `review start` with a single-use role token and the
  separation check, lens checklists with the adversarial questions, `review finding add|update`, `finding
  resolve|list`, `review submit` with the verdict rules, multi-reviewer lens aggregation, stale verdicts, the round
  limit with escalation, `review show|list`, `verify --review`, and the review record `records/reviews/<id>.md`.
- `feature status` includes F3, the latest review PASS at head.
- Human approval: `approval request --feature|--plan` binds a request to branch, head, tree, target, plan revision
  and hash, tasks, reviews and runs and prints the approval card with the human test script; `approve`, `deny
  --note` and `resolve --decision extend:<n>|replan|takeover|cancel` run only through the human channel;
  `approval list|show`; `key rotate`.
- Decisions are sealed with HMAC-SHA-256 and a per-user key kept outside every repository with owner-only
  permissions; a missing or wrong seal is ignored and reported by `doctor`.
- Approvals are invalidated by a new commit, a plan revision that changes the feature's items, a plan item changed
  after a plan-revision request, expiry or key rotation. A plan-revision approval makes the revision the baseline.
- A denial becomes a blocker finding of the `human` lens; `feature status` includes F4.
- Action requests: `request delete-file|delete-branch|delete-tag|command|policy` record the exact effect, the exact
  command, the risk and the reason and execute nothing; `request run` carries an approved request out exactly once
  after checking that the repository still matches (exit 5 pending, 1 used or denied, 7 changed); `request
  list|show|cancel`. Deleted branches keep their tip as `archive/<branch>`, deleted tags are kept in the request
  record, untracked files go to the vault's `state/backups/`, and ref deletions run behind one-time tokens.
- The approved policy: the guarding part of `config.yaml` is adopted at the first changing command, a stricter one
  is adopted at once, and a weaker one refuses every changing command (`AR-E0930`, listing each weakening) until a
  `policy` request is approved by a human at a terminal; `doctor` reports the policy's state.
- Git hooks: `hooks install [--replace]|status|repair` and the shims for `pre-commit`, `commit-msg`,
  `pre-merge-commit`, `reference-transaction`, `pre-push` and `post-commit`, installed by `init` (skip with
  `--no-hooks`). The shims call the engine by absolute path and block when it is missing; existing hooks are backed
  up and chained; husky, lefthook and pre-commit get the lines to add. See [docs/hooks.md](docs/hooks.md).
- Commits on protected branches, staged vault files, secrets in added lines, deletions without an approved request,
  messages outside `git.commit` and task commits without their `Refs:` trailer are refused; `--no-verify`, resets,
  force moves and deletions of protected branches and tag deletions are refused by `reference-transaction`; pushes
  to `refs/agentready/`, deletions, force pushes and commits on a protected branch that are not accounted for are
  refused by `pre-push`. Each refusal is recorded as `hook.blocked`.
- Protection bases per protected branch, recorded at the first installation, at `--replace` and when a newly
  protected branch's policy is adopted.
- The secret scanner with rules for private keys, cloud and provider tokens, JWTs, quoted credentials, URLs with
  credentials and high-entropy strings, the inline marker `agentready:allow-secret <rule>` and the hash allowlist
  `kit/overrides/secrets-allow.yaml`.
- `post-commit` links commits to the tasks named in their trailer and renews the session's lease.
- `doctor` checks the hooks and repairs them with `--fix`.
- `merge <feature>`: re-checks every prerequisite, builds a merge commit with two parents in the target's worktree,
  verifies the merged tree, records the merge with review and approval trailers, consumes the approval and pushes
  when `git.push` is `auto`; a conflict or a failing check leaves everything as it was.
- `feature update <feature>` merges the target into the feature branch (never a rebase) and marks the review and
  approval stale; `push [branch]` pushes without force; `task done` pushes the feature branch when `git.push` is
  `auto`. `feature status` adds F6 (trial merge) and F7 (rollback note for high-risk and migration features).
- `resume [--check]`: the consistency check C1 to C13 over git, the worklog, the snapshot, the baseline and the files,
  safe repairs after a checkpoint (never a reset, restore, clean or stash), and a recovery report per task with its
  class, the step to continue with, the uncommitted files, the commits since the checkpoint, the last passing and
  failing runs and one recommended command. Uncommitted and unattributed changes are shown first.
- Integrity escalations: a protected-branch commit that nothing accounts for, or a linked commit that left its
  branch, stops `task start`, `feature start` and `merge` (exit 5) until a human restores the repository or runs
  `resolve <escalation> --decision accept`; `session start` names it.
- `session end` writes a handoff record (`records/handoffs/AR-HO-*`) with the feature, task, step, branch, last known
  good, next step and what waits on a human, adds the session digest to `memory/history/`, and leaves the working tree
  untouched. `memory/ACTIVE.md` is regenerated from the state at every checkpoint.
- `resume` takes over an expired lease on work in its worktree and records the takeover; a live lease is left alone.
- Crash and concurrency suites: every command of a work session is killed at every write point (lock, each vault
  file, each event, snapshot, vault commit) and the next command succeeds with no event lost or duplicated; eight
  processes contending for the vault lock leave a valid chain, a consistent snapshot and unique identifiers.
- `vault log [--tags]`, `vault export <file>` (a git bundle of the whole vault) and `vault import <file>` (human
  channel): restores the vault in a fresh clone, fast-forwards an existing vault and refuses, changing nothing, a
  bundle that has diverged or uses the same identifiers for other work.
- `report progress --since <tag> [--to <tag>]` shows what moved between two tagged states of the vault.
- `doctor --fix` also recreates missing vault directories, rebuilds a missing snapshot and reinstalls missing hook
  shims; it deletes nothing and commits its repairs.
- `uninstall [--purge]` (human channel) removes the hooks and adapter files, restores what they replaced and keeps
  the vault; `--purge` moves the vault beside the project after a second typed confirmation.
- [docs/vault.md](docs/vault.md).
- The phase gate: `report dod [--phase P]` evaluates the phase Definition of Done from evidence (features merged,
  the phase profile at the target head, evidence for every exit criterion, no open blocker or escalation);
  `approval request --phase P` asks the human with a card that shows the phase summary; `phase close P` creates the
  annotated tag named by `git.tags.phase` at the head that passed, records `phase.closed`, tags the vault
  `phase/<P>` and reminds to back up. `evidence add --exit <phase>#<n>` records evidence for an exit criterion.
  `status` and `PROGRESS.md` show closed phases with their tags. [docs/phases.md](docs/phases.md).
- Specification quality: `spec score [plan]` applies the completeness rules CMP-01 to CMP-11 to every item a plan
  rests on and scores the plan; `plan propose` is refused below `planning.min_completeness` and lists the defects.
  `spec check [plan]` lints requirement statements for exactly one normative keyword in the RFC 2119 or EARS style
  (`planning.requirement_style`) and reports conflicting glossary definitions and undefined capitalised terms.
  `planning.ambiguous_terms` extends the ambiguous-term list. [docs/specification.md](docs/specification.md).
- Consistency checks in `spec check`: duplicate and near-duplicate requirements, literals that contradict a
  parameter (with both locations), requirements without criterion, feature or task, features and tasks without
  requirement, foreign and uncovered criteria, cited superseded decisions, dependencies on deprecated requirements
  and contradiction candidates (requirements sharing an area and a subject tag). A plan review records the
  candidate pairs; `review pair judge` records the reviewer's judgement, and the consistency part cannot pass while
  a pair is unjudged or judged conflicting without a finding.
- Impact and drift: `impact <ID…>` lists the requirements, criteria, specifications, features, tasks, tests,
  reviews and approvals a change would affect. `trace` derives each requirement's status (`implemented` once its
  features are merged, `verified` with passing evidence at the protected head) and reports drift: approved plan files
  changed since the baseline, merged criteria without a passing test at the head, and tracked files citing unknown
  or deprecated identifiers. [docs/planning.md](docs/planning.md).

- Plan change requests: `pcr open|propose|cancel|show`. Once a plan has an approved baseline it changes only
  through a change request; `plan propose` is refused and names `pcr open`. Edits are attributed to the open request
  and reported as under change, not drift; tasks that rest on them wait for the decision. The proposal records the
  diff against the base revision, the checks and the impact in `changes/AR-PCR-*.md`; its plan review covers the
  changed items and their impact set; approval makes it the baseline and a denial restores the base content.
  [docs/execution.md](docs/execution.md#change-requests).
- Rolling-wave elaboration and planning stages: `plan elaborate <phase>` accepts tasks written for a feature-level
  phase as the new baseline at once when they are all it adds, and otherwise proposes them as a change request;
  `plan stage <stage>` records the end of each of the nine planning stages, and `resume` names the next one after an
  interruption. Several plans share one specification baseline, and a feature may wait for a feature of another
  plan. [docs/planning.md](docs/planning.md#several-plans-elaboration-and-planning-stages).
- Existing projects: `detect` reads a data-driven signature catalog (stacks, types and tools) and lists the
  signatures that matched; `detect --history` reports hotspots, the last activity per directory, the commit style,
  branch patterns and the merge style; `plan check` reports PLC-07 when a feature rebuilds an existing inventory
  capability without a `rebuild_reason`. [docs/existing-projects.md](docs/existing-projects.md).
- Plan adoption: `adopt import` turns the requirement and criteria tables of a project's own Markdown documents into
  draft items whose aliases keep the source identifiers; `adopt check` lists every identifier that no item carries
  and that was not dropped, with its file and line, and compares the counts; `adopt drop` records a deliberate drop.
- Memory core: `init` creates the seven standard memory files and the components, integrations and history folders;
  `memory add` writes an entry with an identifier, provenance and a confidence class and refuses secrets and
  oversized entries; `memory list` filters by file, tag and confidence; `memory lint` checks the entries and the
  index; `memory seed` turns detection, history and inventory facts into verified entries that cite existing paths.
  [docs/memory.md](docs/memory.md).
- Memory lint and budgets: `memory lint` also reports contradictions between entries with one key, duplicate titles,
  paths and identifiers that no longer exist or are deprecated, broken links, tags outside the vocabulary of
  INDEX.md and files, entries or an index over budget with a consolidation hint; it lists entries due for review or
  expired without failing; `memory stats` shows the memory against its budgets.
- Memory consolidation: `memory note` puts an observation in the inbox, `memory candidates` lists the open notes,
  `memory promote` files one as an entry that keeps the note's session and date, `memory discard` closes one with a
  reason, and `memory supersede` replaces an entry and moves the old one to `history/` with a link to its successor;
  `session end` reports untriaged notes and appends a digest of 3 to 8 lines.
- Memory search and context: `memory search` ranks live entries with BM25 and honours tag and confidence filters;
  `context --task|--feature|--role|--activity` prints the reading list from the loading map, the task's components and
  tags and related entries, drops expired entries and stops at `memory.context_budget_lines`; `context --orient` gives
  a newcomer the plans, work in progress, what is ready, the memory files and where everything is in at most 120 lines.
- Secrets in the vault: every vault commit is scanned and refused while a file holds a possible secret (the change
  stays in the working files until the value is removed or allowlisted); `secrets scan` reads the vault, or the
  project with `--project`, reports rule, place and hash only, and honours the allowlist and the inline marker.
- Skills and roles: the five canonical skills (`agentready-context`, `-plan`, `-start`, `-resume`, `-review`) and
  three agent roles are embedded in the engine and written to the vault's `kit/` with a generated index; `kit lint`
  checks their limits, references, commands and structure, `kit export [--check]` keeps the vault's copy equal to
  the engine's, and `doctor` warns when it differs.
- The guard: a data-driven rule table (`assets/rules/guard.yaml`) and a command analyzer for POSIX shell, PowerShell
  and cmd that splits, unwraps and normalises commands; a path guard for engine-owned, protected, approved and
  out-of-scope files; the role matrix; the stop sentinel; failing closed on unreadable input, errors and timeouts.
- Agent roles per tool: the reviewer, implementer and explorer are rendered for Claude Code, OpenCode, Cursor and
  any other tool; the reviewer and explorer are read-only, the reviewer preloads its skill and takes `review.model`.
- Model diversity: `review.model_diversity` warns (default) or refuses (`require`, `AR-E0917`) a reviewer that runs
  on the same model as a session that worked on the subject.
- Agent adapters: `hook agent` is the single hook entry point for every tool (Claude Code, Cursor and a normalised
  JSON form), translating payloads into events and answers back into each tool's format, and denying a pre-tool call
  it cannot decide. `adapter install|status|update|remove` write, check and take out an adapter's files from the
  manifest in `kit/adapters.json`, with backups, marker blocks in shared files and `.git/info/exclude` entries;
  `doctor` reports drift and a hook that no longer answers. The generic adapter writes `.agents/skills/` and the
  `AGENTS.md` pointer block. The session-start orientation stays within 40 lines.
- Claude Code adapter: skills (the review skill forked into the reviewer subagent), the three agent roles, a rules
  file with the constitution, and a key-level merge into `.claude/settings.local.json` that adds the hooks, the agent
  marker and deny rules generated from the guard policy, and takes exactly that back out again. The pre-tool hook
  fails closed when the engine is gone. A chat message that is exactly `approve <ID>` or `deny <ID>` decides an
  approval through the `prompt-hook` channel when the project accepts it. Post-tool hooks record observed commands
  without their output and take interval checkpoints.
- OpenCode adapter (configuration format V2): skills, one command per skill, the three roles as agents (reviewer
  and explorer as subagents that cannot edit), and a key-level merge into `opencode.json` with the `instructions`
  entry and deny rules generated from the guard policy, appended after the user's rules. The optional plugin is not
  shipped yet.
- Cursor adapter: skills, one command per skill, the three roles as subagents (reviewer and explorer read-only), an
  always-applied rule, and a key-level merge into `.cursor/hooks.json` whose permission hooks fail closed.
- Codex CLI adapter: the `AGENTS.md` block and skills, plus custom agents (`--with agents`) and hooks
  (`--with hooks`) on request; the hook translator reads shell calls and `apply_patch` patches. `adapter install
  --with` turns an adapter's optional parts on or off, and later installs and updates keep the choice.
- Adapters that write the same file (`generic` and `codex`) share it: it stays until the last of them is removed.
- Identifiers created under a change request whose files a denial or cancel removes are retired: never reused, and
  no longer reported as missing.
- `worktree add | list | retire`: a feature gets its own worktree (a started one for its existing branch); the list
  shows each worktree's feature, uncommitted files, merge state, live sessions and leases; `retire` removes only a
  clean worktree whose head is merged, with `git worktree remove` and never `--force`. With
  `worktrees.cleanup: request` it files a `worktree-remove` request that `request run` carries out after approval.
- `feature status` lists the files a merge would conflict in, with the target and with every other feature in flight.
- Integration-branch mode (`approval.granularity: phase`, profile `phase-gated`): the first feature of a phase creates
  `integration/<plan>-phase-<nn>` from the protected branch; features branch from it and merge into it after a PASS
  review without an approval of their own; the hooks refuse direct commits on it; `phase close` asks for one
  phase-gate approval bound to its head, then merges it into the protected branch with `--no-ff`.
- `release tag <version> [--branch B]`: an annotated tag on a protected branch, named by `git.tags.release`.
- Pull-request mode (`git.merge.mode: pr`): `pr create` pushes the branch and opens or updates its pull request
  through the GitHub CLI with an identifier-only body; `pr sync` records a human's merge as the approval (channel
  `github-pr`) when the merged head is the reviewed head and the merge is a merge commit, and records anything
  else as an integrity violation.
- `remote protect [--apply]`: the GitHub branch protection that matches the local rules, explained with the plan
  limits, applied only through an approved request of kind `remote-protect`.
- `report release-notes --from <tag> [--to <tag>]`: the features merged between two tags, grouped by kind, with
  identifiers only unless `privacy.public_titles` is on.
- `rollback plan <feature>`: the revert procedure for a merged feature's merge commit and a `rollback` request; after
  approval `request run` stages `git revert -m 1 --no-commit` on a feature branch that contains the merge.
- Autonomy profiles `guarded`, `phase-gated` and `sandbox` with a documented effective policy; `sandbox` also
  approves the phase gate automatically. Moving to a weaker profile needs an approved `policy` request.
- `triggers`: the human intervention triggers (`approval`, `request`, `escalation`, `integrity`, `stop`,
  `environment`) that decide which pending items `status` lists; removing one weakens the policy.
- `request waiver --gate G (--task T | --feature F)`: a human-approved, one-time skip of one configured gate, bound
  to the branch tip, voided by a new commit and never applied to a tree with uncommitted changes.
- `request scope <pattern>…` (also `scope request`): an approved request widens a feature's scope for the guard,
  the pre-commit hook and the Definition of Done; with `scope.enforcement: block` the pre-commit hook now refuses
  staged paths outside the scope by the guard's rule.
- Budgets in block mode block the task and open an escalation of kind `budget`, which a human resolves with
  `accept`, `replan`, `takeover` or `cancel`.
- Token usage that a tool reports (a `usage` object in a stop or session-end hook payload, or
  `session usage --input-tokens N --output-tokens N`) is added up on the session and shown by `session show`.
- `report audit [--since N|DATE] [--type …]`: the audit trail of guard denials, requests, decisions, hook blocks,
  escalations, integrity findings, policy changes and the stop, with the worklog's integrity.
- Dependency policy: the `pre-commit` hook refuses a manifest or lockfile change that brings in a dependency without
  a record; `request dependency` records one dependency at one version under an allowed licence, or the exact content
  of one manifest or lockfile. It reads go.mod, package.json, composer.json, Cargo.toml, pyproject.toml and
  requirements files, and pairs lockfiles with their manifests.
- `adapter sandbox [tool]…`: the recommended sandbox and permission settings of Claude Code, Codex CLI, OpenCode,
  Cursor and tools without hooks, following the profile and `guard.network`, with what AgentReady cannot enforce.
- Profile `sandbox` now allows network commands (`guard.network: allow`) unless `guard.network` is written.
- Isolated gates: `isolated: true` runs a gate in a temporary checkout of the head commit, so untracked and changed
  files cannot sway it.
- The built-in documentation gate `run: "builtin:docs-links"` checks relative Markdown links and their anchors.
- Test levels and environments: `evidence.phase` lists the levels and environments a phase needs; `evidence import`
  takes `--level` and `--head`, and P2 names whatever still has no passing evidence at the head.
- Redaction: secret values are replaced by `[redacted <rule>]` in hook answers, worklog events, recorded commands,
  gate logs, refusals and warnings.
- `doctor` and `resume --check` compare the snapshot with a rebuild from the worklog, so a hand edit of `state.json`
  that kept its sequence number is reported; `resume` rebuilds it.
- Security suites: canary secrets across outputs, the vault and its history; a working day with networking denied;
  an architecture test that the binary links no network code; tampered worklog, snapshot and approval records.

- Performance budgets measured on a release build by `tools/dev bench` and in CI: start-up, and `status` and `next`
  on a generated vault of 10,000 items and 100,000 events.
- A cache of parsed items in `state/cache/`, keyed by a fingerprint of the item files, so commands on a large vault
  no longer parse every file.
- `migrate` upgrades the vault format step by step after tagging a backup, and refuses a vault from a newer engine.
- `init --dry-run` lists every file and folder it would write; a repeated `init` says "No changes" when everything is
  in place.
- `doctor` warns when another `agentready` comes first on the search path.
- `session start` records the host, shown by `session show`.
- CI runs every test and the end-to-end scenarios with git 2.34, the oldest supported version, and a manual run can
  ask for all three platforms while the repository is private. New tests cover CRLF inputs and paths longer than 260
  characters, and every acceptance criterion has a test named after it.

- `report dod --level release`: the release Definition of Done (every must requirement verified, no trace gap,
  every phase closed, the operations release checklist ticked, nothing blocking), exiting 1 until it holds.
- `docs/getting-started.md`: a first walk-through from an empty folder to an approved feature.
- Every configuration key has a description, shown by `config explain` and in the configuration reference.
- JSON Schemas for the `--json` envelope and for worklog events in `docs/reference/schemas/`.
- The reference generator refuses to write an incomplete reference: a command without a purpose line or two
  examples, a configuration key without a description, an event type without documentation or a schema field
  without a description.
- `tools/dev test` enforces 85 % overall and 90 % in the critical packages, and a coverage ratchet against
  `tools/dev/coverage-baseline.json` (`-record` writes a new baseline). Coverage counts the engine binary that
  the integration tests run, so code reached only from git hooks is measured too. Measured at this release:
  86.1 % overall, and every critical package at 90 % or more.
- `report view` writes `views/PROGRESS.html`, a self-contained progress page in English and Arabic with a
  language switch that stays in place, a right-to-left layout for Arabic, and no network access; `status`,
  `task done` and `feature verify` keep it current in the language it was last written in.
- Install scripts for Linux and macOS (`scripts/install.sh`, POSIX shell) and Windows (`scripts/install.ps1`) that
  download a release (or read it from a `file://` location, such as a mirror on disk), check its SHA-256 checksum
  against `SHA256SUMS` and install nothing on a mismatch.
- `tools/dev dist` scans the release first (dependency licences and `govulncheck`), and tests check the checksums,
  the bill of materials and each platform binary's size budget.
- A release workflow: on a version tag it scans and builds the release set, attests the archives' provenance and
  creates a draft release for a maintainer to publish; a manual run is a dry run that keeps the set as a workflow
  artifact. Issue templates for bugs and feature requests, and a pull-request template.
- A release-candidate workflow (`rc`) installs the candidate with the install scripts on Linux, macOS and Windows
  and runs the end-to-end scenarios against the installed binary; `tools/dev e2e -bin PATH` runs them against any
  installed binary.

### Changed
- `git.merge.after_merge: archive` tags the merged branch and files a `delete-branch` request instead of deleting
  the branch itself; the branch goes only after a human approves.
- Removing an adapter keeps a setting the user already had with the same value in a merged JSON file.
- Generated tool deny rules now also cover guard rules that name plain options, such as `git push --force` and
  `git reset --hard`. Adapters never change a file that git tracks; they write the tool's alternative place or
  leave the file out and say so.
- Guard denials name the commands that exist in this version (`request delete-file <path>`, `request command -- <command>`,
  `request policy`, `pcr open`, `merge <feature>`); a test keeps every named command real.
- `session end --json` returns `{session, handoff}` instead of the session alone.
- One-time ref tokens are sealed with the approval key and expire by the wall clock.
- A delete-file request is used up by the commit that contains the deletion.
- `protected_branches` alone decides which branches are protected.
- The emergency stop now refuses every changing command, `run`, `verify`, `evidence`, `checkpoint`, `session end`,
  `state rebuild`, `approve` and `doctor --fix` included; only reading commands, `doctor` and `stop --clear` run.
  A `state/STOP` file written by hand counts as a stop.
- A wrong confirmation code on the human channel exits 5 (`AR-E0403`); pressing Enter without a code still cancels
  (exit 8). `AGENTREADY_SESSION` in the environment counts as an agent marker.
- Reviewer and explorer sessions may share a worktree with its implementer session; a worktree still has only one
  writing session.
- `uninstall` and `vault import`, both human-only, also run during an emergency stop.
- Plan revision tags in the vault are annotated tags whose message is the reason of the revision.
- Every changing command commits the vault, also when it did not name a commit message.
- A phase-gate approval is bound to the head of the branch the phase profile ran on, and its card names that branch.

- `status` reads only the tail of the worklog, catching up the snapshot reads only the daily files after it, and
  `next` groups tasks by feature in one pass: on a large vault `status` went from about 4.8 s to 0.3 s and `next`
  from 2.1 s to 0.2 s.
- `doctor` exits 1 when a check fails (it exited 4).
- A configuration error names `config.yaml`, the line and the column, for unknown keys and for YAML syntax errors.
- Counts in messages use the right form: "1 error", "2 entries".
- On Windows every git command the engine runs uses `core.longpaths=true`.

### Fixed
- Windows: a command started in a working folder longer than 258 characters failed with "The directory name is
  invalid", which Windows gives for that folder length; the engine now names the folder and its length and asks for
  a shorter path. The long-path scenario keeps the project folder shorter and puts the long paths inside it, a source
  file over 300 characters and the vault, as real projects have them.
- Windows: the guard read a path that starts with a slash (`/tmp/x`, the key folder written as `/home/…`) as a
  folder of the project and allowed it; it is absolute now, Git Bash and Cygwin drive paths (`/c/…`,
  `/cygdrive/c/…`) name the drive, and case is ignored, as the file system does (macOS too), so `.GIT/hooks` or the
  key folder in other case is still caught.
- Windows: a timed-out command left children running when their parent had already exited (as Git Bash starts
  them); commands now run in a job object and the whole job is stopped. Whether a process is alive is asked of
  Windows directly, not read from `tasklist` output in the system's language.
- The secret scan took a long folder name inside a Windows path (such as the engine path in `kit/adapters.json`)
  for a random value, so `adapter install` and `adapter update` could not commit; Windows paths count as paths now,
  as slash paths always did.
- The network check of the binary failed on Windows because `golang.org/x/sys/windows` imports `net` for its types;
  it now checks every released system and, where `net` comes only from there, that no code of `net` is linked.
- CI runs the checks on Windows as well as Linux while the repository is private.
- Windows: every command started slowly, because the engine looked through every thread on the system to resume the
  process it had just put in its job object; it now resumes the process directly. Commands also ask git about half
  as often: the top level and the common git directory are remembered while they still hold, the branch, the commit
  and the changed files come from one `git status`, and a vault commit checks for an empty change only when its diff
  is empty. On Windows the test export ran out of time because of this slowness, not because git stopped answering.
- The export runs the command-line tests in several parts side by side (`AGENTREADY_TEST_SHARD`), so it finishes
  sooner, above all on Windows.
- Windows: a program named by its path that is a POSIX script (it starts with `#!`), such as a stand-in for `gh` in
  `AGENTREADY_GH`, could not start, because Windows starts only files with a program extension; it now runs through
  the `sh` of Git for Windows, as Git Bash runs it.
- The scope test sent the agent hook a payload with a Windows path that was not valid JSON; it now sends the path as
  the agent does, and the guard's Windows path tests cover a blocking scope. The hook itself already denied a payload
  it could not read.
- `impact` with an unknown identifier pointed to a `show` command that does not exist.
- With git older than 2.38, which has no `merge-tree --write-tree`, the trial merge behind `feature status` and
  prerequisite F6 found no conflicts; it now merges in a temporary index and reports them as a newer git does.
- The trial merge reported an unknown branch or commit as a conflicting merge; it now reports the error.
- A git command the engine runs from a hook no longer uses the repository variables the hook inherited from another
  worktree: from a linked worktree, the vault commit had written into that worktree's index.
- `vault export` and `vault import` no longer refuse a vault whose only uncommitted change is a regenerated view
  (commands such as `merge` rewrite `views/PROGRESS.md` after their commit); they commit the views first.
- The worklog keeps reading order and sequence order the same when the clock steps back (a corrected system clock,
  or a git hook and the engine with different clocks): such an event joins the newest daily file.
