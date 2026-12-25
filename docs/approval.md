# Approval

Only a person approves. An agent asks for an approval and shows the card; the human reads it and decides in their
own terminal. Every decision is sealed with a key that lives outside the repository, so an edited or forged record
is ignored and reported.

## The flow

```sh
# the agent, after a PASS review and a passing feature verify
agentready approval request --feature AR-FEAT-0001

# the human, in their own terminal
agentready approve AR-APR-0001
agentready deny AR-APR-0001 --note "the error message shows the password"
```

1. `approval request --feature F` checks that every task is done (F1), a feature verify passed at head on a clean
   tree (F2), the latest review is PASS at head (F3) and nothing blocks the feature (F5). It then records a pending
   approval bound to the branch, head commit, tree, target, plan revision and plan hash, the covered tasks, the
   review and the runs, and prints the card.
2. The agent shows the card to the human and carries on with other ready work.
3. The human runs `approve` or `deny`. The card is shown again, then a four-character code to type back.
4. An approval marks every covered task approved and makes F4 pass in `feature status`. A denial becomes a blocker
   finding of the `human` lens on the latest review, so the next round has to answer it.

Asking again for the same feature, head and plan shows the approval that is still pending or valid instead of
making a new one.

## The card

```
AgentReady approval needed — AR-APR-0007 (merge AR-FEAT-0001 → main)
What    : branch feat/p01-sign-in @ 744d64e · 4 commits · 6 files (+120 −8)
Covers  : AR-TASK-0001, AR-TASK-0002 · closes AR-REQ-0001, AR-REQ-0002
Review  : AR-REV-0003 PASS (round 2) · 0 blocker · 0 major · 1 minor
Verify  : AR-RUN-0012 PASS at 744d64e · gate feature passed · coverage 84.2 %
Test it : 1. open the sign-in page and enter a known user  Expected: the dashboard opens
        : 2. enter a wrong password three times  Expected: the form asks to wait a minute
Approve : in your own terminal →  agentready approve AR-APR-0007
Deny    : in your own terminal →  agentready deny AR-APR-0007 --note "what you saw"
Expires : 2026-12-14 09:00 UTC — any new commit on the branch cancels this request
```

"Test it" comes from the feature's `human_test` steps (at most ten are shown). Text that an agent wrote — a title, a
reason, a test step — always stays on its own line: line breaks, escape sequences and other control characters in it,
and the Unicode controls that reorder text, are shown as `\x..` or `\u....` escapes, on the card and in every
question the human channel asks, so that nothing can draw over the lines you decide on. With
`approval.require_human_test: true`, a feature needs either steps or `human_test: {none: "<reason>"}`; the reason is
shown instead of steps.

## The human channel

`approve`, `deny`, `resolve` and `key rotate` run only when all of these hold:

- standard input and output are an interactive terminal, and `--json` is not set;
- no agent marker is in the environment: `AGENTREADY_AGENT`, `AGENTREADY_SESSION` (a shell that carries a session
  pointer acts for that session) or the mark an agent tool leaves on what it starts (`CLAUDECODE`, `GEMINI_CLI`,
  `CURSOR_AGENT`, `CODEX_SANDBOX`, `CODEX_THREAD_ID`, `CLINE_ACTIVE`, `OPENCODE`);
- the human types back the random code shown (alphabet `ACDEFHJKMNPRTVWXY3479`).

Otherwise the command exits 5 and records nothing. Pressing Enter without a code cancels (exit 8).

**On Windows.** PowerShell, Command Prompt and Windows Terminal (with any shell, Git Bash included) are terminals.
Git Bash's own window, MinTTY, passes pipes to Windows programs, so it is not: there the command says so
(`AR-E0404`); run it in one of the others, or in Git Bash as `winpty agentready approve <ID>`.

**The prompt hook.** Where `approval.channels` lists `prompt-hook`, you can decide in the chat of your agent tool, with
channel `prompt-hook` (see [Chat commands](adapters.md#chat-commands)). `/agentready-approve <ID>` first shows
AgentReady's own card; the same command again, within 30 minutes and with nothing changed, approves it.
`/agentready-deny <ID> <what you saw>` denies it. The message must come from a person: the prompt of a subagent, a run
without a person and a message inside another agent tool are refused. Policy approvals, and a plan approval that grants
a Lazy mode mandate, are decided only at a terminal. These checks raise the bar; they cannot prove a person against an
agent running as the same operating-system user. See [limits.md](limits.md).

**A pull request.** With `git.merge.mode: pr`, merging the feature's pull request on GitHub with a merge commit is
the decision. `agentready pr sync` records it with channel `github-pr` when the merged head is the reviewed head
(see [merge.md](merge.md#pull-request-mode)); a different head is an integrity violation, not an approval.

## The key and the seal

The key is 32 random bytes, stored in hexadecimal as `approval.key` in the user directory
(`$AGENTREADY_HOME`, otherwise `$XDG_DATA_HOME/agentready` or `~/.local/share/agentready` on Linux, `~/Library/Application Support/agentready` on macOS and
`%LOCALAPPDATA%\agentready` on Windows). The first approval request creates it with permissions `0600`. AgentReady
refuses a key that others can read and a key inside the repository or the vault (`AR-E0920`).

Each record in `records/approvals/<id>.json` carries `mac`: HMAC-SHA-256 over the canonical record without `mac`. The
seal covers the whole record — subject, status, decision, expiry. A record whose seal is missing or wrong is ignored
(`approval show` reports it as `unsealed`) and `doctor` lists it under "approval seals".

`key rotate` (human channel) writes a new key, re-seals every record that the old key verifies, the
[trusted remotes](hooks.md#a-protected-branch-follows-its-remote) of your projects included, and invalidates every
pending or approved approval.

## When an approval stops counting

| Event | Result |
|---|---|
| A new commit on the feature branch | invalidated: the head no longer matches |
| A new plan revision changes an item the feature rests on | invalidated |
| An item changes after a plan-revision approval was requested | invalidated: the proposed revision is no longer what was reviewed |
| The expiry passes (`approval.expiry_hours`, default 72) | expired |
| The key is rotated | invalidated |

The next changing command records the change as an event; `approval show` and `feature status` report it at once.
An approval that no longer counts cannot be approved; ask again.

## Plan revisions

```sh
agentready plan propose --reason "first complete plan"
agentready review request --plan AR-PLAN-0001   # a reviewer passes it
agentready approval request --plan AR-PLAN-0001
agentready approve AR-APR-0002                   # the human
```

A plan approval needs a submitted PASS plan review of the proposed revision with the same hash (`AR-E0924`).
Approving makes the revision the baseline: the plan moves to `approved` and tasks sent to re-planning continue.
Denying sends a first proposal back to draft and marks a later one rejected.

## Phase gates

With `approval.phase_gate: human`, closing a phase needs the human's approval. `agentready phase close P` (or
`agentready approval request --phase P`) creates it once the phase's Definition of Done holds; the card shows the
target branch and head, the merged features and every exit criterion with its evidence. It is bound to that head
and the plan baseline. See [phases.md](phases.md).

## Escalation decisions

When attempts or review rounds run out, an escalation waits for the human:

```sh
agentready resolve AR-ESC-0001 --decision extend:2 --note "one more try"
```

| Decision | Effect |
|---|---|
| `extend:<n>` | n more attempts (or review rounds) for that task or feature; the repeated-failure count restarts |
| `accept` | a budget escalation: the exceeded budgets still warn but no longer block that task; an integrity escalation: the repository is accepted as it is |
| `replan` | the tasks wait for a new approved revision of the plan; the feature is not eligible until then |
| `takeover` | the agent's lease is released and the human continues the task |
| `cancel` | the tasks are cancelled until a plan change removes or replaces them |

`extend` applies to attempt and review-round escalations; a budget escalation (opened when a task goes over a budget
with `budgets.mode: block`) takes `accept`, `replan`, `takeover` or `cancel`. Each decision is stored as a sealed record of kind
`escalation`, and a resolved escalation cannot be decided twice.

## Profiles and policy

`profile` picks one of four presets; it sets defaults, and any key written explicitly in `config.yaml` wins over it.

| Profile | Effective policy |
|---|---|
| `guarded` (default) | every feature needs a human approval at the terminal (`approval.channels: [tty]`, `approval.granularity: feature`, `approval.phase_gate` decided by a human); `git.push: auto` |
| `phase-gated` | as `guarded`, but one approval covers a whole phase (`approval.granularity: phase`): features merge into the phase's integration branch after review, and the phase gate asked for by `phase close` admits the phase |
| `sandbox` | for a throwaway environment only: requests and the phase gate are approved automatically (`approval.channels: [auto]`, `approval.phase_gate: auto`) and every card carries a `SANDBOX` banner; `git.push: never`, so nothing leaves the machine; network commands are allowed (`guard.network: allow`) |
| `lazy` | for people who want far fewer approvals on a large plan: one approval covers a phase, as with `phase-gated`, and inside it the engine approves under the mandate the person sealed with the plan, by risk tier (`approval.channels: [tty, mandate]`, the `lazy` keys); changes outside a task's scope and over budget are blocked (`scope.enforcement: block`, `budgets.mode: block`) and plans need a completeness of 95. Built in stages on a work branch; see [Lazy mode](lazy.md) for what works today |

`status` shows the active profile. Moving to a weaker profile, or weakening any key, is refused at the next changing
command (`AR-E0930`) until a human approves a `policy` request (docs/requests.md); the refusal lists what changes, such
as `profile changes from guarded to sandbox`. A stricter configuration is adopted at once.

### Human intervention triggers

`triggers` lists what puts a pending item in front of the human in `status`. All six are on by default; removing one
weakens the policy.

| Trigger | Pending item |
|---|---|
| `approval` | plan proposals and approvals waiting for a decision |
| `request` | requests and policy requests waiting for a decision |
| `escalation` | open escalations: attempt or review-round limits reached, a blocked review |
| `integrity` | integrity findings: history that AgentReady did not record |
| `stop` | the emergency stop, until a human clears it |
| `environment` | prerequisites of the environment: git hooks that are not installed |

Open questions that block planned work are always listed. `agentready report audit [--since N|DATE] [--type …]`
lists the audit trail: guard denials and asks, approvals requested, decided and used, requests carried out, hook
blocks, escalations, integrity findings, policy changes, the stop, Lazy mode switched on or off and revoked Lazy mode mandates, followed by the result of the same integrity
check as `log verify`.

| Key | Default | Meaning |
|---|---|---|
| `approval.granularity` | `feature` (`phase` with profiles `phase-gated` and `lazy`) | what one approval covers |
| `approval.channels` | `[tty]` (`[auto]` with profile `sandbox`, `[tty, mandate]` with profile `lazy`) | how a decision may be made: `tty`, `prompt-hook`, `auto`, `mandate`; with `git.merge.mode: pr` the merge of a pull request (`github-pr`) decides, whatever this lists |
| `approval.expiry_hours` | `72` | how long a request stays valid |
| `approval.require_human_test` | `true` | the feature needs test steps or a reason for none |

Explicit keys always win over the profile. With profile `sandbox` and channel `auto`, a request is approved
automatically and the card carries a `SANDBOX` banner. With `granularity: phase` a feature request is refused with
`AR-E0922`: features merge into their phase's integration branch after review, and one phase-gate approval, asked
for by `phase close`, covers the whole phase before it reaches the protected branch (docs/phases.md).

## Commands

| Command | Who |
|---|---|
| `approval request --feature F` / `--phase P` / `--plan P` | the implementer |
| `approval list [--subject F\|P]`, `approval show <approval\|feature\|plan>` | anyone |
| `approve <approval>`, `deny <approval> --note …` | the human |
| `resolve <escalation> --decision … [--note …]` | the human |
| `key rotate` | the human |

## Exit codes

| Code | When |
|---|---|
| 0 | done |
| 1 | the feature or plan is not ready for approval |
| 2 | a missing note, an unknown decision, `extend` outside 1–20 |
| 3 | a record whose seal is missing or wrong |
| 4 | the key cannot be used (permissions, location) |
| 5 | not the human channel, or a wrong code |
| 7 | the approval is no longer pending, or the escalation is already resolved |
| 8 | no code was typed |
| 9 | no such approval or escalation |

## Choices made where the design left room

- A plan-revision approval is used up the moment its revision becomes the baseline, so it cannot approve anything
  else.
- The worklog state is authoritative for an approval's status; the sealed record is authoritative for the decision.
  AgentReady re-seals a record on a lifecycle change only if its old seal verifies, so a forged record never gains a
  valid seal.
- Escalation decisions are stored as sealed records of kind `escalation`, beside the approvals.
- `AGENTREADY_SESSION` counts as an agent marker, because `session start` hands it to the agent's environment. An
  agent tool's own mark counts as well, so a terminal opened inside an agent tool is not the human channel.
- A phase-gate approval is used up when `phase close` creates the phase tag.
