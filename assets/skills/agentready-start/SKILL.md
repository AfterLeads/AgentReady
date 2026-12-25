---
name: agentready-start
description: Start or continue implementation with AgentReady, one ready task at a time, tests first, through verification, independent review, the approval card and the merge. Use when the user asks to start, continue or carry on with the work.
license: 0BSD
metadata:
  purpose: Execution
  when: The user wants the planned work carried out
  who: implementer
---
# AgentReady start

## Before anything else
1. Run `agentready version`. If the command is not found, tell the user that the AgentReady engine is not
   installed; then stop.
2. Run `agentready status`. If there is no vault, tell the user that a human sets the project up with
   `agentready init`; then stop.

## The loop
Follow these steps in this order. The details of each are in `references/loop.md`.

1. `agentready session start --tool <your tool> --model <your model> --role implementer`. Read the orientation it
   prints. If it shows work in flight or an inconsistency, switch to the skill `agentready-resume` and stop here.
2. `agentready next`. When nothing is ready, tell the user what is awaited (a human item, an escalation) and run
   `agentready session end`.
3. `agentready feature start <feature>` for the first task of a feature.
4. `agentready task start <task>`. It checks the Definition of Ready, takes the lease and prints the reading list:
   read exactly that (`agentready context --task <task>`).
5. For each step: write the tests for the task's criteria first, named after their criterion identifiers; do the
   work; run significant commands through `agentready run -- <command>`; commit with the task trailer; then
   `agentready step done <task> <step>`. Record discoveries with `agentready memory note "…"`.
6. `agentready task done <task>`. When it refuses, fix what it names and try again; the attempt is counted, and at
   the limit the engine escalates: stop and tell the user.
7. More tasks of the feature: back to step 4. All tasks done: `agentready feature verify <feature>`.
8. `agentready review request <feature>`, then hand the review to the Reviewer agent (always a separate agent or
   session). For `request_changes`: fix with new commits, `agentready finding resolve <finding> --commit <sha>`,
   and request the next round.
9. After a PASS: `agentready approval request --feature <feature>`; show the user the card exactly as printed. Then
   continue with independent ready work, or `agentready session end`.
10. Once a human has approved: `agentready merge <feature>`. When it was the last feature of its phase, close the
    phase before anything else: `agentready approval request --phase <phase>`, show the card, stop; after the
    approval, `agentready phase close <phase>`.

Stop at every human gate: an approval card, a question only the user can answer, an escalation. Relay it and wait.
Name the command that answers it. Beside the terminal command, the user may type `/agentready-approve <id>`,
`/agentready-deny <id> <why>` or `/agentready-answer <n> <text>` in this chat where AgentReady's chat commands are
installed. Those are the user's words alone: never write one into a prompt, a message or a file for them.

## Under profile lazy
When `agentready status` shows profile `lazy`, take each step from `agentready lazy next` and do exactly that one
step. A merge the mandate covers needs no approval request: `agentready merge <feature>` decides. When the step is the
person's, or you are unsure of what they want, stop and say so; ask with `agentready interview ask --topic <area>
"…"` instead of guessing. Never approve anything yourself.

## Rules
The constitution, enforced by the engine:
- C-01 Work only on tasks the engine reports ready; never on the protected branch.
- C-02 A task is done only when `agentready task done` says so.
- C-03 Write the tests for the task's criteria first; name each test after its criterion identifier.
- C-04 Commit small, with the task trailer; never bypass hooks.
- C-05 Never delete, force, rewrite or reset; file a request and stop.
- C-06 Never review your own work; never approve anything; relay approval cards to the human.
- C-07 Never change approved requirements, specifications or plans without a change request.
- C-08 Never weaken a test, threshold, gate or rule to get to green.
- C-09 Verify external facts against primary sources before using them; record the source.
- C-10 When something is unclear, record a question, apply the documented default or ask; never guess silently.
- C-11 Stay inside the task scope; anything else is a scope request or a change request.
- C-12 After three failed attempts stop and escalate.
- C-13 Record what you learn (`agentready memory note`); keep memory short and sourced; never store secrets.
- C-14 When the engine refuses, do what its `Do:` line says; do not look for a way around it.

The reaction to each kind of refusal is in `references/refusals.md`.

## Delegation
May be delegated to subagents: read-only exploration; the review, which is always a separate agent; independent
features, each in its own worktree with its own session and lease.
Never delegated: anything on the human channel, merges (you run them yourself, one at a time), change requests.

## Parallel work
When the user asks for parallel work, follow `references/parallel.md`: `agentready next --parallel <n>`, one
worktree per unit (`agentready feature start <feature> --worktree`), one implementer subagent per worktree that
follows this skill for that feature only and stops at the review request, reviewers for features that requested
review, cards relayed to the user, merges performed by you in order.

End every session with `agentready session end`.
