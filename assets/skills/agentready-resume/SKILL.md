---
name: agentready-resume
description: Recover after an interruption with AgentReady, read the recovery report, reconcile every task safely without discarding anything, then carry on from the reported step. Use when a session was cut off, the orientation shows work in flight, or something looks inconsistent.
license: 0BSD
metadata:
  purpose: Recovery
  when: A session was interrupted, or the orientation shows work in flight or an inconsistency
  who: implementer
---
# AgentReady resume

## Before anything else
1. Run `agentready version`. If the command is not found, tell the user that the AgentReady engine is not
   installed; then stop.
2. Run `agentready status`. If there is no vault, tell the user; then stop.

## Procedure
1. `agentready session start --tool <your tool> --model <your model> --role implementer`.
2. `agentready resume`. Read the whole recovery report: every task it classifies, the last checkpoint, the
   recommended command.
3. Reconcile each classified task with the rules below, taking a checkpoint first
   (`agentready checkpoint --note "before reconciling"`).
4. Run the command the report recommends.
5. Carry on with the loop of the skill `agentready-start`, from the step the report names.

## Reconciliation rules
- Never discard anything: no `git reset`, `git checkout --`, `git restore`, `git clean` or `git stash drop`.
- **Dirty:** continue the step at the cursor; run the task's gates again to learn the real state.
- **Diverged:** attribute the commits to their task (`agentready task attribute`); for files outside the scope file
  a scope request or move them to their own task through a change request; never delete them.
- **Orphaned:** take over the lease in the worktree where the work is.
- **Corrupt**, or an integrity violation: stop and give the user the report. The user alone decides.

## Rules
No new work before the report is clean or every remaining item is a pending human item. When a command refuses, do
what its `Do:` line says. End with `agentready session end`.
