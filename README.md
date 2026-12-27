# AgentReady

**A private planning, evidence and approval engine for AI coding agents.**

AgentReady sits beside your project and keeps AI coding agents (Claude Code, OpenCode, Cursor, Codex and any agent
that can run commands) on a plan you approved. Agents write the specifications, plans and code; AgentReady decides
when work is really done, reviewed and approved, and keeps a tamper-evident record of how it got there.

- **Evidence over declaration.** A task is done only when AgentReady itself ran your project's checks for the exact
  commit, with a clean tree.
- **Three independent gates.** Done (the implementing agent), reviewed (a separate reviewer agent), approved (you, in
  your own terminal, with a typed code). No agent can approve its own work.
- **Private by default.** Everything lives in `.agentready/`, a separate local git repository that your project
  repository never tracks.
- **Crash-safe and resumable.** Every command can be interrupted and repeated; a new session picks up exactly where
  the last one stopped.
- **Tool-agnostic.** Thin adapters connect the agent tools; an agent that can only read files and run commands can
  still follow the whole workflow.

## Install

AgentReady is one static binary for Linux, macOS and Windows (amd64 and arm64). It needs
[git](https://git-scm.com/downloads) 2.34 or newer.

On Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh
```

On Windows, open the Start menu, type `PowerShell`, press Enter and paste this:

```powershell
irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1 | iex
```

Both install the latest release into a folder of your own (`~/.local/bin`, `%LOCALAPPDATA%\agentready\bin`), after
checking its SHA-256 checksum, and put that folder on your `PATH`, so there is nothing else to set up. On Linux and
macOS, open a new terminal afterwards. [docs/install.md](docs/install.md) says exactly what they change and how to undo
it, and has the options: a certain version, another folder, leaving `PATH` alone, build machines.

From source, with Go installed:

```sh
go install github.com/afterleads/agentready/cmd/agentready@latest
```

**Update:** run the install command again, then `agentready adapter update` in each project.

## Uninstall

To remove AgentReady from your computer:

```sh
agentready uninstall --global
```

It lists what goes and asks once. Then it takes AgentReady out of every project it knows, takes back the `PATH` change
and deletes the program. If one of your projects is missing in the list, for example a copy of a folder or one from
before version 1.1.0, add `--search <the folder with your projects>`. To take AgentReady out of one project and keep the
program, run this in the project:

```sh
agentready uninstall
```

Both are for you, not for an agent, and both keep your files and each project's `.agentready` folder. Do not just delete
the program: the git hooks in your projects need it and would stop every commit. `--global` came with version 1.2.0; if
updating still gives you 1.1.0, 1.2.0 is not out yet, so keep the program until then.
[docs/install.md](docs/install.md#remove) has the details.

## Quick start

```sh
cd my-project
agentready init          # create the private vault, the configuration and the git hooks
agentready status        # where things stand and what needs you
agentready help          # every command, grouped by purpose
```

New here? [docs/getting-started.md](docs/getting-started.md) walks through a first project step by step.

`agentready init --dry-run` lists every file and folder `init` would write and changes nothing. Running `init`
again is safe: it finishes an interrupted setup, and says "No changes" when everything is already in place.

## Documentation

| Document | For |
|---|---|
| [docs/install.md](docs/install.md) | Installing, updating and removing AgentReady: the options, what the installers change on your computer and how to undo it, `uninstall --global` |
| [docs/getting-started.md](docs/getting-started.md) | Your first project, step by step: from an empty folder to an approved feature |
| [docs/settings-page.md](docs/settings-page.md) | The settings page (`agentready ui`): every setting in your browser, in English and Arabic, with checks, saves you can undo and a code for changes that loosen protection |
| [docs/lazy.md](docs/lazy.md) | Lazy mode (`/agentready-lazy on` in your agent tool, or `agentready lazy on`): far fewer approvals on a large plan, with the engine approving routine steps under a mandate by risk tier |
| [docs/planning.md](docs/planning.md) | Writing requirements, specifications and plans; what makes work ready |
| [docs/existing-projects.md](docs/existing-projects.md) | Existing projects: `detect` and its signature catalog, the history analysis, the inventory and rebuild reasons, adopting an existing plan |
| [docs/specification.md](docs/specification.md) | Specification quality: the completeness score, requirement syntax (RFC 2119 or EARS), the glossary, consistency and contradiction candidates |
| [docs/execution.md](docs/execution.md) | Plan revisions and drift, starting features and tasks, checkpoints and restoring them, trace notes, recorded runs |
| [docs/verification.md](docs/verification.md) | Gates, test and coverage reports, last known good, flaky gates, tool pins |
| [docs/completion.md](docs/completion.md) | Finishing a task: the Definition of Done, evidence, blocks, budgets, escalation, feature status, the progress view and the English and Arabic progress page (`report view`) |
| [docs/review.md](docs/review.md) | Independent review: rounds, required lenses, the role token, findings, verdicts, plan reviews, the review record |
| [docs/approval.md](docs/approval.md) | Human approval: the card, the human channel, the key and seal, invalidation, plan approvals, escalation decisions |
| [docs/requests.md](docs/requests.md) | Requests for deletions and commands, the approved policy and its weakening, the emergency stop |
| [docs/hooks.md](docs/hooks.md) | The git hooks: what each refuses, tokens and protection bases, chaining and hook managers, secrets |
| [docs/merge.md](docs/merge.md) | Merging a feature with a merge commit, previews and overlaps, evidence notes and `evidence verify`, GitHub branch protection and rulesets, `remote check`, `ci init` |
| [docs/phases.md](docs/phases.md) | Closing a phase: the Definition of Done from evidence, exit criteria, the human gate, the phase tag, release tags and release gates |
| [docs/vault.md](docs/vault.md) | The vault's history and tagged states, `report progress`, backup and transfer with `vault export\|import`, `doctor --fix`, `uninstall` |
| [docs/memory.md](docs/memory.md) | The universal memory: files, the entry format, provenance and confidence, `memory add\|list\|lint\|stats\|seed`, the inbox and superseding, `memory search` and `context` |
| [docs/kit.md](docs/kit.md) | The five skills and four agent roles, `kit lint` and `kit export`, changing a skill |
| [docs/dependencies.md](docs/dependencies.md) | Checking the locked packages: look-alike names, and known vulnerabilities and malicious packages from a local copy of OSV |
| [docs/import.md](docs/import.md) | Bringing a RepoWill project's rules over to config.yaml |
| [docs/checks.md](docs/checks.md) | The built-in repository checks: forbidden and large files, conflict markers, portable names, text hygiene, GitHub Actions security, documentation that must change with the code, the OpenSSF Baseline report |
| [docs/guard.md](docs/guard.md) | How the guard judges an agent's tool call: the rule table, roles, paths, failing closed |
| [docs/adapters.md](docs/adapters.md) | Agent adapters: what they write, the marker blocks and backups, the hook protocol, `adapter status` and its protection matrix, MCP pins and `mcp serve` |
| [docs/recovery.md](docs/recovery.md) | Ending a session and the handoff, `memory/ACTIVE.md`, `resume`, the consistency check, integrity escalations, `undo`, `explain` and messages in Arabic |
| [docs/architecture.md](docs/architecture.md) | How AgentReady is built and why |
| [docs/limits.md](docs/limits.md) | What AgentReady can and cannot prevent |
| [docs/reference/commands.md](docs/reference/commands.md) | Every command (generated) |
| [docs/reference/messages.md](docs/reference/messages.md) | Every message code with what to do (generated) |
| [docs/reference/exit-codes.md](docs/reference/exit-codes.md) | Exit codes for scripts (generated) |
| [docs/reference/config.md](docs/reference/config.md) | Every configuration key with its default (generated) |
| [docs/reference/events.md](docs/reference/events.md) | Every worklog event type (generated) |
| [docs/development.md](docs/development.md) | Building, testing and releasing |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to contribute |

## Project status

AgentReady is under active development. This table lists what works today and is updated with every change;
[CHANGELOG.md](CHANGELOG.md) says what came with which release.

| Area | Status |
|---|---|
| Binary, help, JSON output, exit codes, message catalog | ✅ |
| Setup and kernel: `init`, `detect`, `status`, `doctor`, `config`, `session`, `stop`, `log`, `state rebuild` | ✅ |
| Requirements, specifications, decisions, registers, plans: `new`, `lint`, `plan list\|show\|check`, `next`, `trace` | ✅ |
| Execution: plan revisions and drift, `feature start`, `task ready\|start\|show`, `step done`, leases, `checkpoint`, `run` | ✅ |
| Verification: `verify` with JUnit, `go test -json` and TAP reports, coverage and ratchet, last known good, flaky gates, `env check` | ✅ |
| Completion: `task done` with the Definition of Done, `evidence`, `task block\|unblock\|attribute`, budgets and escalation, `feature verify\|status`, `PROGRESS.md` | ✅ |
| Review: `review request\|start\|submit\|show\|list`, checklists, findings, `finding resolve\|list`, `verify --review`, plan reviews | ✅ |
| Approval: `approval request\|list\|show`, `approve`, `deny`, `resolve`, `key rotate`, sealed records, F4 | ✅ |
| Requests and policy: `request delete-file\|delete-branch\|delete-tag\|command\|policy\|list\|show\|run\|cancel`, the approved policy, the emergency stop | ✅ |
| Git hooks: `hooks install\|status\|repair`, commit and push checks, secret scan of commits, hook managers | ✅ |
| Merge: `merge`, `push`, `feature update`, trial merge and rollback prerequisites (F6, F7) | ✅ |
| Recovery: `resume [--check]`, the consistency check (C1 to C13), integrity escalations | ✅ |
| Session end: handoff records, `memory/ACTIVE.md`, session digests, lease takeover | ✅ |
| Crash safety: every command killed at every write point recovers; concurrent processes on the lock | ✅ |
| Vault durability: annotated tags, `vault log\|export\|import`, `report progress --since`, `doctor --fix`, `uninstall [--purge]` | ✅ |
| Install scripts that set up `PATH`, `uninstall --global` | ✅ |
| Phase gate: `report dod`, `phase close` with its approval and tags, `evidence add --exit` | ✅ |
| Specification quality: `spec score` with the proposal gate, `spec check` (syntax, glossary, consistency, parameters), contradiction candidates judged in plan reviews | ✅ |
| Impact and drift: `impact <ID…>`, the drift report in `trace`, derived requirement status | ✅ |
| Change requests: `pcr open\|propose\|cancel\|show`, items under change, scoped plan review, restore on denial | ✅ |
| Several plans, rolling-wave `plan elaborate`, resumable planning stages (`plan stage`) | ✅ |
| The agent chooses the plan's workflow from a plain description (`plan suggest`, `plan workflow`), shown on the approval card | ✅ |
| Existing projects: data-driven `detect` signatures, `detect --history`, the inventory and the rebuild check | ✅ |
| Plan adoption | ✅ |
| Memory core: `memory add\|list\|lint\|seed`, provenance and confidence, the index and its loading map | ✅ |
| Memory lint and budgets: contradictions, stale references, broken links, the tag vocabulary, due dates, `memory stats` | ✅ |
| Memory consolidation: `memory note\|candidates\|promote\|discard\|supersede`, richer session digests | ✅ |
| Memory search and `context --orient\|--task\|--feature\|--role` within the budget | ✅ |
| Secrets: `secrets scan` of the vault or the project, refused memory writes and vault commits | ✅ |
| Skills and roles: five skills, four agent roles, `kit lint\|export`, the skill index | ✅ |
| Agent roles per tool and the model-diversity policy | ✅ |
| Guard: the rule table, the command analyzer for POSIX shell, PowerShell and cmd, the path guard and the role matrix | ✅ |
| Agent adapters: the hook protocol (`hook agent`), `adapter install\|status\|update\|remove`, the generic adapter | ✅ |
| Claude Code adapter: skills, subagents, rules file, hooks, generated deny rules and approval from the chat | ✅ |
| Chat commands in the agent tool: `/agentready-lazy`, `-status`, `-approve`, `-deny`, `-answer`, `-stop`, answered by AgentReady before the agent sees them | ✅ |
| OpenCode adapter: skills, commands, subagents, the instructions entry and generated permission rules | ✅ |
| Cursor adapter: skills, commands, subagents, an always-applied rule and fail-closed hooks | ✅ |
| Codex CLI adapter: `AGENTS.md` block and skills, with optional custom agents and hooks | ✅ |
| Gemini CLI, GitHub Copilot, Cline and Windsurf adapters | ✅ |
| Lazy mode: the mandate, risk tiers, sealed tests, the planted-fault score, checkpoints, `lazy next\|run\|report\|inbox` | ✅ |
| Settings page in English and Arabic (`agentready ui`) | ✅ |
| Repository checks (`check`), dependency checks (`deps check\|review\|settings\|sbom`) and MCP server pins (`mcp list\|pin`) | ✅ |
| Messages in Arabic, `explain`, `undo` | ✅ |
| Merge evidence in git notes (`evidence verify`), GitHub rulesets (`remote protect\|check`), `ci init` | ✅ |
| English and Arabic dashboard | planned |

## License

Apache-2.0 (see [LICENSE](LICENSE)). Every file AgentReady writes into your project (skills, agent definitions,
adapter files, hook shims, templates) is licensed 0BSD (see [LICENSE-0BSD](LICENSE-0BSD)), so your
repository carries no obligation.
