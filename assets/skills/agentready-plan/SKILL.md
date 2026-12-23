---
name: agentready-plan
description: Create or change plans and specifications with AgentReady, from a request, an existing codebase, a change or existing plan documents, through nine checked stages up to a human approval request. Never implements. Use when the user wants something planned, specified, extended, changed or adopted.
metadata:
  purpose: Plans and specifications
  when: The user wants something planned, extended, changed, or existing plan documents adopted
  who: implementer
---
# AgentReady plan

Argument: what the user wants, a change to an approved plan, or the documents to adopt.

## Before anything else
1. Run `agentready version`. If the command is not found, tell the user that the AgentReady engine is not
   installed; then stop.
2. Run `agentready status`. If there is no vault, ask the user whether to run `agentready init` here, and run it
   only on their yes.
3. Run `agentready session start --tool <your tool> --model <your model> --role implementer`.

## Choose the mode
- `new`: nothing exists yet. `existing`: code exists; analyse and improve it, never assume a rebuild.
- `extend`: the vault already has plans; this is a further plan (`agentready new plan`).
- `change`: an approved item must change; work through a change request (`agentready pcr open`).
- `adopt`: plan documents exist elsewhere; import them (`agentready adopt import`, then `agentready adopt check`).
Say which mode you chose and why in one line.

## The nine stages, in order
Finish each stage before the next and record it with `agentready plan stage <stage> --plan <plan> --note "…"`. Stage details and
templates are in `references/stages.md`; what the self-check and the review reject is in `references/quality-bar.md`.

1. **Orient.** `agentready detect`; read `memory/INDEX.md` and the existing plans (`agentready plan list`).
2. **Understand** (existing mode). Explore read-only; where your tool has subagents, give each explorer one area
   (components, entry points, data, integrations, tests, CI, conventions, history). Record capabilities in the
   inventory with evidence paths, then `agentready memory seed`.
3. **Clarify.** Ask the user questions in batches of at most five, each with a recommended answer and its
   consequence. What stays open becomes `agentready question add` (with the default applied) or
   `agentready assumption add`; never guess silently.
4. **Research.** Verify external facts against primary sources: versions, limits, licences, APIs. Record the source
   of each fact.
5. **Specify.** One statement per requirement, with criteria a test can decide and a verification method;
   measurable non-functional requirements; numbers in the parameters register; the specifications the project type
   needs; decisions with their alternatives; risks. Check with `agentready lint`.
6. **Decompose.** Phases with exit criteria, then epics, then features as vertical slices (one branch, criteria, a
   human test), then atomic tasks whose first step writes the tests for their criteria. Later phases may stop at
   feature level. Check with `agentready plan check`.
7. **Self-check and propose.** Set `status: approved` on every requirement the plan's features close: the human
   approves them with the revision, and a task is ready only when its requirements are approved. Fix until
   `agentready lint`, `agentready trace`, `agentready spec score`, `agentready spec check` and
   `agentready plan check` are clean, then `agentready plan propose --reason "…"` (in change mode
   `agentready pcr propose`).
8. **Independent review.** `agentready review request --plan <plan>`; hand the review to the Reviewer agent (a
   separate agent or session; you never review your own plan). Fix its findings, propose again and request the next
   round until the verdict is PASS.
9. **Approval request.** `agentready approval request --plan <plan>`; show the user the card exactly as printed and
   stop. Only a human approves.

## Under profile lazy
`agentready status` names the profile. Under `lazy` the engine later approves routine work for the person, so the
plan carries more of what they want:
- **Clarify** is the interview: `agentready interview status` lists every area of the product and of each feature.
  Ask about every open area; there is no cap on questions. Record each with `agentready interview settle <area>
  [--feature <feature>] --by answer|assumption|n/a --note "…"`: `assumption` only after the person saw it.
- Ask the six production questions (sign-in, personal data, payments, public, several customers, uploads) and record
  them with `agentready production answers …`.
- Anything you are unsure of goes to the person with `agentready interview ask --topic <area> "…"`, never a guess.
- Before proposing, hand the question hunt to the Reviewer agent: it reads the plan and every settled area afresh,
  asks each new question with `interview ask`, and records `agentready interview round --found <n>`. Repeat until a
  round finds none; `agentready plan propose` refuses until then (AR-E0713).
- After the person approves the plan, `agentready lazy next` names every next step and `agentready lazy run` drives
  them.

## Rules
- Never implement: no product code, no tests, no branches. The plan skill ends at the approval request.
- Ask in batches of at most five questions; record what stays open.
- Verify external facts and record their sources.
- Use engine commands for every item; when a command refuses, do what its `Do:` line says.
- End with `agentready session end`.
