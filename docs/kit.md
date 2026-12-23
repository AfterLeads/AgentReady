# Skills and agent roles

AgentReady ships five skills and three agent role definitions. They are written once, in the engine, and copied to
the vault's `kit/` folder by `init` and `kit export`. Adapters for particular tools (Claude Code, OpenCode, Cursor,
Codex) render them into each tool's own format; a tool without skill support reads the files directly.

## The five skills

| Skill | Use it to | Who |
|---|---|---|
| `agentready-context` | understand how the project is run (read-only) | anyone |
| `agentready-plan` | create or change plans and specifications, through nine checked stages up to an approval request | implementer |
| `agentready-start` | carry out planned work: the loop from `session start` to `phase close`, stopping at every human gate | implementer |
| `agentready-resume` | recover after an interruption: the recovery report first, no new work before reconciliation | implementer |
| `agentready-review` | review someone else's work independently, running the verification yourself | reviewer |

Every skill opens with the same two checks: `agentready version` (is the engine installed?) and `agentready status`
(is there a vault?). Skills name engine commands only; they never tell an agent to edit state files.

## The four roles

`agents/agentready-implementer.md`, `agentready-reviewer.md`, `agentready-explorer.md` and `agentready-tester.md`
define the roles an agent tool can start as subagents. The reviewer and the explorer are read-only. The tester writes
test files only: it writes acceptance tests from the specification and seals them (Lazy mode, docs/lazy.md); the
guard refuses any other write, a commit or a review from it, and OpenCode's own permissions allow it to edit only the
files `tests.globs` names (or the built-in test patterns). The implementer is the only role that changes the product.

### Roles per tool

Adapters write each role in the format its tool reads. The reviewer and the explorer get read and search tools and a
short list of read-only shell commands (`git log|diff|show|status|ls-files|blame`, `agentready context|status|version`,
and for the reviewer `agentready session|review|verify|run`); the implementer keeps every tool under the guard. The
reviewer preloads `agentready-review` and takes `review.model` when it is set; the others inherit the tool's model.

| Tool | File | How read-only is expressed | Skill |
|---|---|---|---|
| Claude Code | `.claude/agents/<role>.md` | `tools: Read, Grep, Glob, Bash` and `disallowedTools: Edit, Write, NotebookEdit` | `skills:` preloads it |
| OpenCode | `.opencode/agents/<role>.md` | `mode: subagent` and ordered `permissions`: deny edits and shell, then allow the read-only commands | first line of the prompt |
| Cursor | `.cursor/agents/<role>.md` | `readonly: true` | first line of the prompt |
| Any other tool | `.agentready/kit/agents/<role>.md` | the role text itself | named in the file |

Shell access stays a guarded tool: a read-only role's shell commands are also checked by the guard and the git
hooks.

## Where they live

```
.agentready/kit/
  skills/INDEX.md                 generated: every skill, its commands, its file, and where things are
  skills/<skill>/SKILL.md         the skill
  skills/<skill>/references/*.md  detail the skill points to
  agents/<role>.md                the role definitions
  overrides/                      yours: never written or removed by the engine
```

`AGENTREADY.md` at the top of the vault lists the five skills and the reading order for each role.

## Commands

| Command | What it does |
|---|---|
| `agentready kit lint` | Checks the vault's kit: names (1–64 lowercase characters, equal to the directory), descriptions (1–1024 characters), bodies (at most 500 lines), that every file under `references/` is named and every named file exists, that every engine command a skill names exists, the two opening checks, and the structure rules below. Exits 3 (`AR-E1102`) when anything is wrong. `--embedded` checks the engine's own copy. |
| `agentready kit export` | Makes `kit/skills` and `kit/agents` equal to the engine's kit, regenerates the index, removes skill and role files the engine no longer ships, and commits the vault. `--check` changes nothing and exits 1 (`AR-E1101`) when the copies differ. |
| `agentready doctor` | Warns when the vault's kit differs from the engine's and suggests `kit export`; `doctor --fix` exports it. |

Structure rules `kit lint` enforces:

- **context** is read-only: its allowed tools are only `Read`, `Grep`, `Glob` and `agentready context|status|version`;
  it names no command that changes state; words such as "resume", "implement" or "create a plan" appear only in its
  Prohibitions section.
- **plan** has the nine stages in order (Orient, Understand, Clarify, Research, Specify, Decompose, Self-check and
  propose, Independent review, Approval request), the rule to ask in batches of at most five questions and the rule
  never to implement.
- **start** has the loop commands in order, "Stop at every human gate", what may and may never be delegated, and the
  parallel protocol (`agentready next --parallel`, `--worktree`).
- **resume** runs `session start` and `resume` before it reconciles and carries on, forbids new work before the
  report is clean, and never discards anything.
- **review** runs the verification itself and never passes to be helpful.

## Changing a skill

Edit the asset under `assets/skills/` in the engine's source, run `go test ./internal/cli -run Kit` (the embedded
kit must lint clean), then `go run ./tools/dev gen`. In a project, `kit export` brings the new version into the vault.
A local edit to a file under `kit/skills` or `kit/agents` is overwritten by the next export; keep local guidance in
`kit/overrides/`.

## Choices made

- The skills are embedded in the binary (`go:embed`), so the engine and its kit always match; the vault copy exists
  for tools that read files and for people.
- The lint structure rules look for fixed phrases. That keeps them exact and cheap; a rewording of a skill has to
  keep those phrases or update the rule with it.
