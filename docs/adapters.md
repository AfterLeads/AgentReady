# Agent adapters

An adapter connects one agent tool to AgentReady. It writes the tool's own files into the project (the pointer to
`.agentready/AGENTREADY.md`, the skills and, for tools with hooks, the wiring that sends every tool call through the
[guard](guard.md)) and nothing else. Everything an adapter does, an agent can also do by reading files and running
`agentready` commands, so a tool without an adapter still works, with fewer protections.

## Commands

| Command | What it does |
|---|---|
| `agentready init --adapters generic` | Sets up adapters while creating the vault |
| `agentready adapter install <tool>… [--with <part>,…]` | Installs or updates an adapter; files that did not change are left alone. `--with` turns optional parts on (`none` turns them off); installing again without it keeps the earlier choice. Turning off a part an installed adapter has (Codex's hooks, OpenCode's plugin) takes a protection away, so it needs the human channel, like `adapter remove` |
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
`stop`, `pre-compact`, `session-end`, `config-change`, `instructions-loaded`), the engine answers, and the answer is
written back in the tool's own format.

| Event | What the engine does |
|---|---|
| `pre-tool` | The guard decides; a denial or an ask is recorded as `guard.decision` |
| `session-start` | Answers the orientation: the status in at most 40 lines, ending with the next command and the file to read |
| `user-prompt` | Answers a [chat command](#chat-commands) the person typed, and keeps the message from the agent where the tool allows it; anything else passes |
| `post-tool` | Notes the shell command; observations are folded into one `cmd.observed` event at the next checkpoint |
| `stop`, `session-end` | Records a checkpoint for the leased task; `stop` also runs the stop gates (below) |
| `pre-compact` | Records a checkpoint and answers the orientation |
| `config-change` | Blocks a change to a settings file an adapter wrote when the change removes or alters the adapter's part (`GR-ADAPTER-01`); other changes pass |
| `instructions-loaded` | Warns the person when an instruction file an adapter wrote no longer holds the AgentReady part as installed |

Translators exist for `claude-code`, `cursor`, `codex`, `opencode` (the AgentReady plugin's calls), `gemini`,
`copilot`, `cline` and `json` (the normalised form itself, for scripts and other tools).
Their payload fixtures under `internal/agenthook/testdata/` follow each tool's documented hook format as checked in
December 2026, with golden files for the normalised event and every rendered answer.

**Failing closed.** A `pre-tool` call whose payload cannot be read, whose project cannot be opened, or whose
answer cannot be produced is denied (`GR-FAIL-HOOK`) with exit code 2, and the tool's own denial is printed too
(Copilot, Cline). The hook files of Copilot and Cline also deny when the engine cannot be started at all. An unknown `--tool` is denied the same way. Other events never block.

**Stop gates.** `gate_profiles.stop` names gates the `stop` event runs when the agent ends its turn, in the working
tree as it is (uncommitted work included). Their failures, with the last lines of each gate's output, go back to
the agent so that it carries on: as `{"decision":"block","reason":…}` for Claude Code and Codex, a
`followup_message` for Cursor, `{"decision":"deny","reason":…}` for Gemini CLI's `AfterAgent`, and
`{"decision":"feedback","reason":…}` for OpenCode and the `json` form. Copilot and Cline have no hook that sends an
agent back to work, so they get no stop gates. The same
failures are not sent twice in a row (the agent made no progress), at most `limits.stop_rounds` rounds (default 3)
go back before the user writes again, and the user's next message starts the count again. A stop gate gives feedback
and decides nothing: it records no verification run, and `task done` still runs `gate_profiles.task`. Pick fast
gates (a build, a linter, unit tests); the `Stop` hook waits up to 600 seconds. With no stop gates, `stop` only
takes the checkpoint.

Choices made where the tools differ:

- Claude Code is never sent `allow`: an explicit allow would skip its own permission prompts. Silence keeps them.
  Only `deny` and `ask` are sent; guard warnings go in `additionalContext`.
- Cursor enforces `ask` only for shell and MCP calls, so elsewhere an `ask` is sent as `deny`. A Cursor permission
  hook always answers, because empty output blocks the call.
- Codex has no `ask` for a tool call, so an `ask` is sent as `deny` with the reason; `allow` is never sent, which
  keeps Codex's own approval policy. A Codex `Stop` hook always prints JSON, `{}` or the stop gates' feedback,
  because Codex rejects other output.
- Gemini CLI and Cline have no `ask` for a tool call either, so an `ask` is a denial (Cline: `cancel`) with the
  reason. Copilot gets `deny` and `ask` as they are.
- Shell commands seen after the fact are buffered in the vault's `tmp/observed.jsonl` (the last 50) instead of
  being committed one by one, so a busy session does not create a vault commit per command.

## Chat commands

In a tool with hooks you steer AgentReady from the chat. The command is read from the message you type, before the
agent sees it, and AgentReady writes the answer itself, so it costs no model call where the tool lets a hook answer.

| Command | What it does | Who |
|---|---|---|
| `/agentready-lazy` | How Lazy mode stands and what waits on you | anyone |
| `/agentready-lazy on` | Switches Lazy mode on, with every setting it needs | only you |
| `/agentready-lazy off` | Switches it off and puts your earlier settings back | anyone; the stricter settings go back only for you |
| `/agentready-lazy report`, `seen` | What was merged for you since your last look; `seen` shows it, and the same command again records that you looked | anyone; `seen` only you |
| `/agentready-status` | The project's state, what waits on you and the next step | anyone |
| `/agentready-approve [ID]` | Lists what waits; with an ID, shows AgentReady's own card of it, and the same command again within 30 minutes approves it | only you |
| `/agentready-deny ID <what you saw>` | Denies it; the agent gets your words | only you |
| `/agentready-answer [n] [text]` | Lists the agent's open questions, or answers one | only you |
| `/agentready-stop [why]` | Stops all agent work at once; clearing it is yours, at the terminal | anyone |

**Why an agent cannot use them.** The command files do nothing by themselves: only the tool's own hook for a typed
message starts anything. A message counts as yours only when the tool says that a person typed it: a subagent's prompt,
a run without a person, another agent tool's session and, in OpenCode, a command that arrives while the agent is
running a tool are refused for everything that is yours alone. The guard denies an agent the commands and tools that
would write such a message ([guard.md](guard.md)). A program the agent wrote, running as you outside a sandbox, can still
call the hook; see [limits.md](limits.md) for what lowers that risk.

**What stays at your terminal**, because it widens what the engine may do or undoes a safeguard: approving a plan that
grants a Lazy mode mandate (you can turn it down in the chat), `mandate grant`, any other policy approval, `stop --clear`, turning a merge down,
`remote trust` and `key rotate`. `approve`, `deny` and `seen` work in the chat only while `approval.channels` lists
`prompt-hook`; without it the command shows the card and names the terminal command.

| Tool | How you type them |
|---|---|
| Claude Code, Gemini CLI | `/agentready-…` from the command list |
| OpenCode (with the plugin) | `/agentready-…` from the command list; a command without anything after it takes Enter twice, once to pick it and once to send it |
| Codex CLI (with hooks) | without the slash: `agentready-lazy on`, because Codex keeps `/` for its own commands |
| Cursor | `/agentready-…`; some versions do not run every hook, so check with `agentready status` when no answer comes |
| GitHub Copilot | as a message; the agent passes the answer on, so `approve`, `deny` and `seen` are done at the terminal |
| Cline | as a message, on macOS and Linux |

Except in OpenCode, the older messages `approve AR-APR-0001` and `deny AR-APR-0001 the reason` work the same way.

## Tools

| Tool | Files |
|---|---|
| `generic` | `.agents/skills/` and the pointer block in `AGENTS.md`, for any tool that reads `AGENTS.md` |
| `claude-code` | `.claude/skills/`, `.claude/agents/`, `.claude/rules/agentready.md` and a merged part of `.claude/settings.local.json` |
| `opencode` | `.opencode/skills/`, `.opencode/commands/`, `.opencode/agents/`, a merged part of `opencode.json` and, with `--with plugin`, `.opencode/plugins/agentready.ts` |
| `cursor` | `.cursor/skills/`, `.cursor/commands/`, `.cursor/agents/`, `.cursor/rules/agentready.mdc` and a merged part of `.cursor/hooks.json` |
| `codex` | What `generic` writes; with `--with agents`, `.codex/agents/`; with `--with hooks`, a merged part of `.codex/hooks.json` |
| `gemini` | `.agents/skills/`, the pointer block in `GEMINI.md` and a merged part of `.gemini/settings.json` (its hooks) |
| `copilot` | `.github/skills/`, `.github/instructions/agentready.instructions.md` and `.github/hooks/agentready.json` |
| `cline` | `.agents/skills/`, `.clinerules/agentready.md` and executable hook scripts in `.clinerules/hooks/` |
| `windsurf` | `.agents/skills/` and the always-on rule `.windsurf/rules/agentready.md` |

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
- the four roles in `.claude/agents/`, with the reviewer's model from `review.model` when it is set;
- `.claude/rules/agentready.md`: where the vault is, what to run first, and the enforced constitution;
- its part of `.claude/settings.local.json` (a personal file Claude Code does not commit):
  - `env.AGENTREADY_AGENT = "claude-code"`, so every command the agent runs carries the agent marker;
  - `hooks` for `PreToolUse` (every tool), `UserPromptSubmit`, `SessionStart`, `PostToolUse` (shell calls only),
    `Stop` (with a 600-second timeout for the stop gates), `PreCompact`, `SessionEnd`, `ConfigChange` (the project
    and local settings files) and `InstructionsLoaded`, each calling the engine by its absolute path;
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

**Approving from the chat.** With `prompt-hook` in `approval.channels`, `/agentready-approve AR-APR-0001` shows
AgentReady's own card, and the same command again approves it, sealed as usual, with channel `prompt-hook`. The first
message only shows the card, so that you decide on what AgentReady says and not on what the agent says about it; a card
that changed in between is shown again. The same words inside a longer message, or on several lines, decide nothing.
Adding the channel is a policy change, approved at a terminal; policy approvals themselves are never decided from the
chat. See [Chat commands](#chat-commands).

**Checkpoints.** After each shell call the hook notes the command (never its output) and takes a checkpoint when
`limits.checkpoint_minutes` have passed since the hook's last one. `Stop`, `PreCompact` and `SessionEnd` always
take one; `PreCompact` and `SessionStart` give the agent the orientation again.

**Settings changed during a session.** When a settings file changes while Claude Code runs, `ConfigChange` asks the
engine. A change that removes or alters what the adapter put there (its hooks, deny rules or environment) is
blocked for the running session with the reason; your own keys change freely. To take AgentReady out, run
`agentready adapter remove claude-code`. When Claude Code loads `.claude/rules/agentready.md` or another instruction
file the adapter wrote and AgentReady's part is missing or changed, `InstructionsLoaded` shows you a warning and the
command that restores it.

## OpenCode

`agentready adapter install opencode` writes the files for the major version that `opencode --version` reports, 1.x or
2.x (checked December 2026). When OpenCode is not found it writes them for 2.x and says so; OpenCode 1.x does not
start with that form, so run `agentready adapter update opencode` in a terminal that finds OpenCode. After a change of
OpenCode's major version, `adapter status` and `doctor` ask for the same update.

- the five skills in `.opencode/skills/` and a thin command per skill in `.opencode/commands/` (`/agentready-start`
  and so on), for clients that do not offer skills as slash commands;
- the four roles in `.opencode/agents/`; the reviewer and the explorer are subagents with `permissions` (1.x:
  `permission`) that deny
  edits and allow only the read-only `agentready` commands (with `help` and `explain`; the reviewer also runs the
  plan checks). A rule matches a whole command, so these roles run one command per call, without pipes or `&&`. A
  subagent shares its parent's folder, so the reviewer passes `--session <its id>` on every command: without it a
  command acts for the implementer's session;
- its part of `opencode.json` (or `.opencode/opencode.json` when `opencode.json` is tracked): an `instructions`
  entry for `.agentready/AGENTREADY.md`, and deny rules, generated from the guard policy the same way as for Claude
  Code (`shell` command prefixes, `read` secret files, `edit` the vault's own paths). They go into the ordered
  `permissions` list of 2.x, or into the `permission` patterns per tool of 1.x.

OpenCode applies the last rule that matches, so AgentReady's rules are appended after yours: a broad allow of yours
does not undo them. A single word of yours for a tool of 1.x (`"bash": "ask"`) stays as the first of its patterns, and
taking the adapter out gives your file back as it was. Rules you put under an agent in `agents.<id>.permissions` come
later still and can; keep them narrow. A configuration file with comments (JSONC) is refused rather than rewritten
without them.

**The live guard plugin.** OpenCode has no command hooks; it loads plugins. `agentready adapter install opencode
--with plugin` adds `.opencode/plugins/agentready.ts`, which calls `agentready hook agent --tool opencode` by the
engine's absolute path:

- every tool call goes through the guard before it runs; when the engine cannot answer in 15 seconds, the call is
  blocked. A call the guard asks about shows OpenCode's own permission prompt on 2.x where it has one, and is
  blocked with the reason on 1.x, whose plugins cannot ask;
- each model request carries the orientation, and a compaction keeps it (`pre-compact` also takes a checkpoint);
- the [chat commands](#chat-commands) are commands of the plugin itself: OpenCode hands them over before a model is
  called, and AgentReady's answer appears in the chat. Other text, such as a plain `approve <ID>`, the prompt of a
  subagent's session or a command that arrives while the agent runs a tool, decides nothing;
- when the agent ends its turn, the stop gates run and their failures go back to it; a subagent's session counts
  for the session that started it.

**OpenCode 2.x.** Plugins run inside OpenCode's background service (or a private server with `--standalone`), whose
own folder is not the project's; the plugin starts the engine in the project's folder, so plain `opencode` in the
project is guarded the same way. Its Code Mode tool, `execute`, runs a script that can `fetch` and call OpenCode's
own tools: the script asks first, as `webfetch` does, and each tool it calls comes to the guard on its own. A call
that moves the session, or starts one, in a folder outside the project is denied, because that folder does not load
the project's plugin; a prompt to another session asks; removing a worktree is a delete; creating, changing or
resuming an automation asks, because its shell command or script later runs unattended, outside the guard. Run
OpenCode without `--auto`: that switch answers every question with yes, AgentReady's included (its denials still
hold).

OpenCode 1.x and 2.x load plugins differently, so the plugin is written for the major version `opencode --version`
reports. It is written only when its self-test passes: OpenCode answers its version, and the engine at its recorded
path denies a write to the vault's `config.yaml` and allows a read of `README.md` when called as the plugin calls it.
Otherwise a new plugin is left out, one that is in place stays (so that nobody switches the live guard off by making
the test fail), and the install says why. `adapter status` runs the self-test again and shows it as `Plugin`; `doctor`
warns when it fails. After installing or upgrading OpenCode, run `agentready adapter update opencode`. `--with none`
turns the plugin off (a human decision, asked at the terminal like `adapter remove`).

**Without the plugin.** A call is not checked by the guard as it happens: the declarative rules and the git hooks
are the enforcement, and the agent identity, approval from the chat and automatic checkpoints are not available.
The orientation comes from the first command, `agentready session start`.

## Cursor

`agentready adapter install cursor` writes, as checked against Cursor's documentation in December 2026:

- the five skills in `.cursor/skills/` and a command per skill in `.cursor/commands/` (`/agentready-start` and so on);
- the four roles in `.cursor/agents/`, the reviewer and the explorer with `readonly: true`;
- `.cursor/rules/agentready.mdc`, an always-applied rule with the pointer and the enforced rules;
- its part of `.cursor/hooks.json` (version 1), next to your own hooks: `beforeShellExecution`, `beforeMCPExecution`,
  `beforeReadFile` and `preToolUse` for `Write|Delete` go to the guard with `failClosed: true`, so a crashed or
  missing engine blocks the call; `sessionStart` answers the orientation; `beforeSubmitPrompt`,
  `afterShellExecution`, `stop`, `preCompact` and `sessionEnd` keep the record. Project hooks run from the project
  root.

Cursor's hooks are best effort: some versions have been reported not to fire every hook, so the git hooks and the
engine's gates stay the enforcement. The same holds for the [chat commands](#chat-commands): when no answer comes, check
with `agentready status`.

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
  record-keeping events, and `UserPromptSubmit` for the [chat commands](#chat-commands), typed without the slash. Codex
  runs a new hook only after you review and trust it with `/hooks` in Codex.

```
agentready adapter install codex --with agents,hooks
```

`agentready adapter update` keeps the parts you chose; `--with none` takes them out again (a human decision, asked at
the terminal like `adapter remove`).

## Gemini CLI, GitHub Copilot, Cline and Windsurf

- **Gemini CLI** runs the hooks in `.gemini/settings.json`: `BeforeTool` for every tool (shell commands, file writes,
  edits and reads), `BeforeAgent` (the [chat commands](#chat-commands)), `SessionStart` (orientation), `AfterAgent`
  (stop gates) and the record-keeping events. Skills come from `.agents/skills/`, and the pointer block goes into
  `GEMINI.md` unless git tracks it; the orientation then still arrives with `SessionStart`.
- **GitHub Copilot** (the coding agent and Copilot CLI) runs `.github/hooks/agentready.json`, whose hooks have a
  bash and a PowerShell form so they run on every platform. The rules go into an instructions file of their own,
  which leaves the project's `copilot-instructions.md` alone.
- **Cline** runs the hook scripts in `.clinerules/hooks/`, named after its events, on macOS and Linux; Cline has no
  hooks on Windows, where it gets the rule and the skills only.
- **Windsurf** gets the always-on rule, which names the skill files. It has no hooks AgentReady uses, so the guard
  does not see its tool calls; the git hooks and the engine's gates still apply.

## MCP servers

An agent tool starts every MCP server its settings name, and the server runs with the project's access. `agentready
mcp list` reads the MCP settings of the project's tools (`.mcp.json`, `.cursor/mcp.json`, `.roo/mcp.json`,
`.gemini/settings.json`, `.vscode/mcp.json`, `opencode.json`, `.opencode/opencode.json`, `.codex/config.toml`) and
lists each server with how it starts and a fingerprint of that: the command and its arguments or the URL, the folder
it starts in, its variables and headers. Values of variables and headers whose names look like credentials are left out of
the fingerprint (only their names are shown), so a rotated token needs no new pin. No server is started.

`agentready mcp pin [<server>…]` is a human's record that they checked a server. With `guard.require_mcp_pins: true`,
a tool call to a server that is not pinned, changed since it was pinned, or named in no project settings file is
denied (`GR-MCP-01`). The calls the guard can attribute to a server are those of Claude Code, Codex and Cline
(`mcp__<server>__<tool>`) and Cursor (by the server's URL or command). `agentready doctor` warns about servers that
are not pinned. Turning the setting off weakens the policy and needs a human's approval.

### AgentReady as an MCP server

`agentready mcp serve` lets an agent tool use AgentReady through MCP. It speaks JSON-RPC over standard input and
output, one message per line, and opens no port. Its tools are read-only views (`status`, `next`, `feature_status`,
`merge_preview`, `overlap`, `undo_list`, `explain`, `request_list`) and `request`, which files a request for a human to
decide (`delete-file`, `delete-branch`, `delete-tag`, `scope` or `command`). Each tool runs the matching command with
`--json` in the same process and returns its result, so every role, session and refusal of that command holds; an
argument that starts with `-` is refused, so no tool can pass a flag. Nothing a human decides can be done through it.

```sh
claude mcp add agentready -- agentready mcp serve
```

Pin it like any other server (`agentready mcp pin agentready`) when `guard.require_mcp_pins` is on.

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
