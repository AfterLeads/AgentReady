# Agent adapters

An adapter connects one agent tool to AgentReady. It writes the tool's own files into the project (the pointer to
`.agentready/AGENTREADY.md`, the skills and, for tools with hooks, the wiring that sends every tool call through the
[guard](guard.md)) and nothing else. Everything an adapter does, an agent can also do by reading files and running
`agentready` commands, so a tool without an adapter still works, with fewer protections.

## Commands

| Command | What it does |
|---|---|
| `agentready init --adapters generic` | Sets up adapters while creating the vault |
| `agentready adapter install <tool>… [--with <part>,…]` | Installs or updates an adapter; files that did not change are left alone. `--with` turns optional parts on (`none` turns them off); installing again without it keeps the earlier choice |
| `agentready adapter status [tool]…` | Every managed file (ok, missing or drifted), the engine path the hooks call, a dry-run hook call and the protection matrix |
| `agentready adapter sandbox [tool]…` | Prints each tool's recommended sandbox and permission settings for this project's profile and `guard.network` (see [Sandbox guidance](#sandbox-guidance)); writes nothing |
| `agentready adapter update [tool]…` | Rewrites the installed adapters with this engine and records its path |
| `agentready adapter remove <tool>…` | Human channel: takes out only what the adapter wrote |

`doctor` checks every installed adapter: a hand-edited or missing file is a warning, and a hook that no longer
answers (the engine moved, or the dry-run call does not deny what it must) is a failure. Both say
`agentready adapter update <tool>`.

## What an adapter may touch

- **Its own files** (whole files, such as `.agents/skills/agentready-start/SKILL.md`). If a file of yours was already
  at that path, it is copied to `.agentready/state/backups/adapters/` first and put back by `adapter remove`.
  A managed file you edited by hand is also backed up before `adapter update` rewrites it.
- **Shared files** (such as `AGENTS.md`) only between the markers `<!-- agentready:begin v1 -->` and
  `<!-- agentready:end -->`. Bytes outside the markers never change, line endings and a missing final newline
  included; removal restores the file byte for byte, and deletes it only if the adapter created it.
- Every written path is recorded with its hash in the vault's `kit/adapters.json` and listed in `.git/info/exclude`
  under `# AgentReady adapter <tool>`, so `git status` shows nothing new and no tracked file changes.

`privacy.agents_md` decides `AGENTS.md`: `auto` (default) writes the block unless `AGENTS.md` is tracked by git,
`block` always writes it, `skip` never does. A tracked `AGENTS.md` is never edited under `auto` because the change
would show up in every commit.

## The hook protocol

Every adapter's hooks call one entry point with the absolute engine path:

```
/path/to/agentready hook agent --tool <tool> --event <event> < payload.json
```

The tool's payload is translated into a normalised event (`pre-tool`, `user-prompt`, `session-start`, `post-tool`,
`stop`, `pre-compact`, `session-end`), the engine answers, and the answer is written back in the tool's own format.

| Event | What the engine does |
|---|---|
| `pre-tool` | The guard decides; a denial or an ask is recorded as `guard.decision` |
| `session-start` | Answers the orientation: the status in at most 40 lines, ending with the next command and the file to read |
| `user-prompt` | A message that is exactly `approve <ID>` or `deny <ID> [note]` decides that approval through the `prompt-hook` channel, when `approval.channels` lists it; anything else is ignored |
| `post-tool` | Notes the shell command; observations are folded into one `cmd.observed` event at the next checkpoint |
| `stop`, `session-end` | Records a checkpoint for the leased task |
| `pre-compact` | Records a checkpoint and answers the orientation |

Translators exist for `claude-code`, `cursor`, `codex` and `json` (the normalised form itself, for scripts and other
tools).
Their payload fixtures under `internal/agenthook/testdata/` follow each tool's documented hook format as checked in
December 2026, with golden files for the normalised event and every rendered answer.

**Failing closed.** A `pre-tool` call whose payload cannot be read, whose project cannot be opened, or whose
answer cannot be produced is denied (`GR-FAIL-HOOK`) with exit code 2, which Claude Code, Cursor and Codex all
treat as a block. An unknown `--tool` is denied the same way. Other events never block.

Choices made where the tools differ:

- Claude Code is never sent `allow`: an explicit allow would skip its own permission prompts. Silence keeps them.
  Only `deny` and `ask` are sent; guard warnings go in `additionalContext`.
- Cursor enforces `ask` only for shell and MCP calls, so elsewhere an `ask` is sent as `deny`. A Cursor permission
  hook always answers, because empty output blocks the call.
- Codex has no `ask` for a tool call, so an `ask` is sent as `deny` with the reason; `allow` is never sent, which
  keeps Codex's own approval policy. A Codex `Stop` hook always prints `{}`, because Codex rejects other output.
- Shell commands seen after the fact are buffered in the vault's `tmp/observed.jsonl` (the last 50) instead of
  being committed one by one, so a busy session does not create a vault commit per command.

## Tools

| Tool | Files |
|---|---|
| `generic` | `.agents/skills/` and the pointer block in `AGENTS.md`, for any tool that reads `AGENTS.md` |
| `claude-code` | `.claude/skills/`, `.claude/agents/`, `.claude/rules/agentready.md` and a merged part of `.claude/settings.local.json` |
| `opencode` | `.opencode/skills/`, `.opencode/commands/`, `.opencode/agents/` and a merged part of `opencode.json` |
| `cursor` | `.cursor/skills/`, `.cursor/commands/`, `.cursor/agents/`, `.cursor/rules/agentready.mdc` and a merged part of `.cursor/hooks.json` |
| `codex` | What `generic` writes; with `--with agents`, `.codex/agents/`; with `--with hooks`, a merged part of `.codex/hooks.json` |

`agentready adapter status` prints each installed tool's protection matrix: which protections the tool gets fully,
partly or not at all.

**Shared files.** `generic` and `codex` write the same `AGENTS.md` block and skills, and can be installed together.
A file two adapters hold stays until the last of them is removed (`adapter remove` lists it under skipped).

**Tracked files.** AgentReady never changes a file that git tracks in your project. A tool file that is tracked is
left out (`adapter install` lists it under skipped), or, where the tool reads a second place, written there instead:
OpenCode's part goes into `.opencode/opencode.json` when `opencode.json` is tracked.

## Claude Code

`agentready adapter install claude-code` (or `init --adapters claude-code`) writes:

- the five skills in `.claude/skills/`; the review skill runs forked in the reviewer subagent (`context: fork`,
  `agent: agentready-reviewer`);
- the three roles in `.claude/agents/`, with the reviewer's model from `review.model` when it is set;
- `.claude/rules/agentready.md`: where the vault is, what to run first, and the enforced constitution;
- its part of `.claude/settings.local.json` (a personal file Claude Code does not commit):
  - `env.AGENTREADY_AGENT = "claude-code"`, so every command the agent runs carries the agent marker;
  - `hooks` for `PreToolUse` (every tool), `UserPromptSubmit`, `SessionStart`, `PostToolUse` (shell calls only),
    `Stop`, `PreCompact` and `SessionEnd`, each calling the engine by its absolute path;
  - `permissions.deny` rules generated from the guard policy: `Bash(<program> <subcommand> *)` for every deny rule
    that names only a program and subcommands, `Bash(<program> <subcommand> <option> *)` and
    `Bash(<program> <subcommand> * <option> *)` for one that also names plain options (such as `git push --force`), `Read(**/<name>)` for secret files that have no allowed variant, and
    `Edit(./.agentready/<path>)` for the engine's own vault paths. These hold even when a hook is not called; the
    hook stays the main guard, because it sees whole command lines.

**The settings merge.** The file may already hold your settings. AgentReady merges its part key by key: objects are
merged, missing array entries are added, and your keys keep their order. The manifest records exactly what was
added, so `adapter update` takes out the old part before adding the new one and `adapter remove` gives your
settings back (and deletes the file when AgentReady created it). A file that is not valid JSON is refused
(`AR-E0106`) and left as it is. The first install backs up an existing file. The file is rewritten with two-space
indentation.

**Failing closed.** Only the `PreToolUse` hook ends in `|| exit 2`: when the engine cannot be started (moved,
deleted, not executable), Claude Code blocks the call instead of running it unguarded. Because the engine is called
by its absolute path, a program named `agentready` earlier on the search path is never run by the hooks. After
moving the engine, run `agentready adapter update`; `doctor` reports a hook that no longer answers.

**Approving from the chat.** With `prompt-hook` in `approval.channels`, a chat message that is exactly
`approve AR-APR-0001` (or `deny AR-APR-0001 the reason`) decides that approval as the human, sealed as usual, with
channel `prompt-hook`. The same words inside a longer message, or on several lines, decide nothing. Adding the
channel is a policy change, approved at a terminal; policy approvals themselves are never decided from the chat.

**Checkpoints.** After each shell call the hook notes the command (never its output) and takes a checkpoint when
`limits.checkpoint_minutes` have passed since the hook's last one. `Stop`, `PreCompact` and `SessionEnd` always
take one; `PreCompact` and `SessionStart` give the agent the orientation again.

## OpenCode

`agentready adapter install opencode` targets OpenCode's current configuration format (V2, checked December 2026):

- the five skills in `.opencode/skills/` and a thin command per skill in `.opencode/commands/` (`/agentready-start`
  and so on), for clients that do not offer skills as slash commands;
- the three roles in `.opencode/agents/`; the reviewer and the explorer are subagents with `permissions` that deny
  edits and allow only the read-only `agentready` commands;
- its part of `opencode.json` (or `.opencode/opencode.json` when `opencode.json` is tracked): an `instructions`
  entry for `.agentready/AGENTREADY.md`, and deny rules in the ordered `permissions` list, generated from the guard
  policy the same way as for Claude Code (`shell` command prefixes, `read` secret files, `edit` the vault's own
  paths).

OpenCode applies the last rule that matches, so AgentReady's rules are appended after yours: a broad allow of yours
does not undo them. Rules you put under an agent in `agents.<id>.permissions` come later still and can; keep them
narrow. A configuration file with comments (JSONC) is refused rather than rewritten without them.

**What OpenCode does not get.** There is no hook, so a call is not checked by the guard as it happens: the
declarative rules and the git hooks are the enforcement, and the agent identity, approval from the chat and
automatic checkpoints are not available. An optional OpenCode plugin is not shipped: OpenCode V2
replaced its plugin interface, and a plugin is installed only when a self-test proves it loads and denies a test
call, which this release cannot run. The orientation comes from the first command, `agentready session start`.

## Cursor

`agentready adapter install cursor` writes, as checked against Cursor's documentation in December 2026:

- the five skills in `.cursor/skills/` and a command per skill in `.cursor/commands/` (`/agentready-start` and so on);
- the three roles in `.cursor/agents/`, the reviewer and the explorer with `readonly: true`;
- `.cursor/rules/agentready.mdc`, an always-applied rule with the pointer and the enforced rules;
- its part of `.cursor/hooks.json` (version 1), next to your own hooks: `beforeShellExecution`, `beforeMCPExecution`,
  `beforeReadFile` and `preToolUse` for `Write|Delete` go to the guard with `failClosed: true`, so a crashed or
  missing engine blocks the call; `sessionStart` answers the orientation; `beforeSubmitPrompt`,
  `afterShellExecution`, `stop`, `preCompact` and `sessionEnd` keep the record. Project hooks run from the project
  root.

Cursor's hooks are best effort: some versions have been reported not to fire every hook, so the git hooks and the
engine's gates stay the enforcement. When `approval.channels` lists `prompt-hook`, a chat message that is exactly
`approve <ID>` or `deny <ID>` decides the approval, but Cursor's prompt hook cannot answer in the chat, so check the
result with `agentready status`.

## Codex CLI

`agentready adapter install codex` writes the `AGENTS.md` block and the skills in `.agents/skills/`, which Codex
reads natively. Two optional parts are written only when you ask, because Codex loads them only in a project you
have marked as trusted:

- `--with agents`: the three roles as custom agents in `.codex/agents/*.toml` (`name`, `description`,
  `developer_instructions`, and `model` for the reviewer when `review.model` is set). A custom agent runs in its
  parent session's sandbox, so the reviewer and the explorer are read-only by their instructions; the guard's hooks
  still check what they do.
- `--with hooks`: its part of `.codex/hooks.json`: `PreToolUse` for every tool (shell commands and `apply_patch`,
  whose patch is read for the files it adds, changes and deletes), `SessionStart` for the orientation, and the
  record-keeping events, and `UserPromptSubmit`, so `approve <ID>` in the chat works as in Claude Code when
`approval.channels` lists `prompt-hook`. Codex runs a new hook only after you review and trust it with `/hooks` in
Codex.

```
agentready adapter install codex --with agents,hooks
```

`agentready adapter update` keeps the parts you chose; `--with none` takes them out again.

## Sandbox guidance

AgentReady does not run a sandbox. Its hooks decide each tool call, but once a command runs, only the tool's own
sandbox or a container limits what it writes and which hosts it reaches. `agentready adapter sandbox [tool]` prints,
for Claude Code, Codex CLI, OpenCode, Cursor and tools without hooks, the settings that fit the project:

| Tool | What it recommends |
|---|---|
| Claude Code | `sandbox.enabled` with `allowUnsandboxedCommands: false`, credentials hidden from reads, and `network.allowedDomains` empty while `guard.network` is `ask`; `autoAllowBashIfSandboxed` only with profile `sandbox`. In `.claude/settings.local.json`, your own file |
| Codex CLI | `sandbox_mode = "workspace-write"`, `approval_policy = "on-request"`, and `network_access` following `guard.network` |
| OpenCode | no operating-system sandbox: an `external_directory` ask rule and a `webfetch` rule following `guard.network`, after AgentReady's deny rules; a container for isolation |
| Cursor | auto-run off or limited, never "run everything"; a dev container for isolation |
| other tools | a container or virtual machine with only the project mounted |

Every guidance ends with the same two points: features worked on in parallel each get their own worktree under
`.agentready/worktrees/` (`agentready worktree add <feature>`), and AgentReady cannot see what a program does once it
runs. AgentReady writes none of these settings; they belong to your tool's own configuration.

## Checking the adapters in a project

Install every adapter in a project and check that each one is healthy:

```
agentready init --adapters generic,claude-code,opencode,cursor,codex
agentready adapter install codex --with agents,hooks
agentready adapter status
agentready doctor
```

`adapter status` should show 0 drifted and 0 missing files and `Hook: ok` for every tool, and `doctor` should exit 0.
`git status` stays clean. In AgentReady's own source tree, `AGENTS.md` is tracked, so `generic` and `codex` skip it
under `privacy.agents_md: auto` and say so. A hook can be tried by hand: pipe a payload into the command that the
tool's hooks file names, for example a Codex `PreToolUse` for `git push --force`, which answers with a deny.

These checks run the engine and the generated files. Whether a given version of each tool loads those files is
checked by starting the tool in the project and typing `/agentready-start`: the orientation appears, and a request to
run `git push --force` is refused.
