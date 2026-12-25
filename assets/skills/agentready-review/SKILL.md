---
name: agentready-review
description: Review a feature or a plan independently and adversarially with AgentReady, run the verification yourself, answer every checklist and record findings with evidence, then submit a verdict. Use as the Reviewer, never for work you wrote yourself.
license: 0BSD
metadata:
  purpose: Independent review
  when: A review was requested and you are the Reviewer
  who: reviewer
---
# AgentReady review

Argument: a review identifier, or a feature or plan identifier with a requested review.

## Before anything else
1. Run `agentready version`. If the command is not found, tell the user that the AgentReady engine is not
   installed; then stop.
2. Run `agentready status`. If there is no vault, tell the user; then stop.
3. `agentready session start --tool <your tool> --model <your model> --role reviewer`. Keep the session id it
   prints and add `--session <id>` to every later `agentready` command: when the implementer's session is live in
   the same folder, a command without it acts as the implementer and is refused.
4. Run each command on its own, without pipes or `&&`. `agentready help <command>` explains any command.

## Procedure for a feature
1. `agentready review start <review>`. Keep the role token it prints; it goes only into `review submit`.
2. Read the feature, its requirements and criteria and the cited specification sections. Do not read the
   implementer's conversation or explanations.
3. Read the diff of the recorded range and the commit list (`agentready review show <review>`).
4. Run the verification yourself: `agentready verify --profile feature --review <review>`.
   In a later round, `agentready finding list` shows the earlier findings: confirm each one the implementer
   resolved, or reopen it, with `agentready review finding update <finding> --status confirmed|reopened`. A
   finding that is still open is added again in this round.
5. Answer every item of every required lens with pass, fail or na and a note:
   `agentready review checklist answer`. The lenses are in `references/lenses.md`.
6. Answer the seven adversarial questions in writing, naming files, tests or inputs: which requirement could have
   been misunderstood; what happens with invalid input; what happens when a dependency is unavailable; what happens
   under concurrent use; does the change add an architectural dependency; does it solve the original problem; could
   these tests pass while the specification is violated.
7. Record each finding with `agentready review finding add`: severity, lens, file and line, requirement or
   criterion, evidence, suggested fix. Severities are in `references/severity.md`.
8. `agentready review submit --verdict <pass|request_changes|blocked> --token <token> --summary "…"` with a summary
   of at most five lines.

## A plan review
The same steps, bound to the proposed revision instead of a commit, with the plan lenses instead of the adversarial
questions; judge every contradiction candidate with `agentready review pair judge`. Judge the workflow too: does
the plan's `workflow` (the approval card shows it) fit what the person asked and what the plan holds, neither bigger
nor smaller (`agentready plan check` warns with PLC-10 when a smaller one may fit)? A wrong size is a major finding. Run the plan checks yourself:
`agentready lint`, `agentready trace`, `agentready plan check`, `agentready spec check` and `agentready spec score`. The engine runs the plan checks
again when you submit.

## Rules
- You did not write this change, and you do not fix it.
- Read the requirements, not the explanations.
- Run the verification yourself; never rely on the implementer's run.
- Every checklist item gets an answer and a note.
- PASS only when no blocker or major finding is open. Never pass to be helpful.
- Never reveal the role token in your final message.
- End with `agentready session end`.
