---
name: agentready-plan
description: Create or change plans and specifications with AgentReady from what the person describes, choosing the workflow (quick change, bug fix, feature, several features, new product, same behaviour, change, import, investigation) itself, through nine checked stages up to a human approval request. Never implements. Use when the user wants something planned, specified, extended, changed or adopted.
license: 0BSD
metadata:
  purpose: Plans and specifications
  when: The user describes something to build, fix or change, in their own words, or points to plan documents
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

## Choose the workflow
The person says what they want in their own words; they never have to name a workflow, a size or how to split it.
Choosing is your job, every time, before any plan file exists. `references/workflows.md` holds each workflow's
recipe for the stages.
1. Run `agentready resume`. When a plan is still being planned and the words are about it, continue that plan.
2. Read the words (in any language) and note every signal that fits: wrong-behaviour, new-capability, several,
   new-product, same-behaviour, question, changes-approved, documents, vague, small.
3. Run `agentready plan suggest --signal <signal> … "<their words>"`. It adds what the engine knows of the project
   (code, approved plans, plan documents from other tools) and applies the rules below.
4. Decide; the first rule that matches wins:
   - The person named a size or a workflow ("just fix it", "a full plan"): use it.
   - `vague` (no goal a test could decide): ask one question with three or four concrete options you found while
     orienting; with no answer, `investigate`.
   - A question, or the right build depends on something nobody knows: `investigate` (research note and decision
     record, no plan), then choose again.
   - It changes what an approved plan holds: `change` (`agentready pcr open`). New scope next to an approved plan
     is a new plan.
   - Plan documents written elsewhere: `adopt` (`agentready adopt import`), then choose a shape for the rest.
   - What users see must stay the same (restructure, rename, upgrade, migrate, speed up, tests, CI): `refactor`.
   - Otherwise the smallest shape that holds every part: `quick` < `bugfix` < `feature` < `release` < `product`.
     `product` only for an empty project or a separate product, never for a change to existing code. A fix and a
     feature asked together are one `release` in which the fix keeps the bug fix rules; two plans when the fix is
     urgent.
5. When `plan suggest` prints a question, or your reading differs from its pick, ask that one question first, as the
   first question of your Clarify batch, with your recommended answer. Otherwise do not stop to ask.
6. Tell the person in one line, in their language: "I'll treat this as <name>: <reason>. Say 'bigger', 'smaller' or
   name another to change it." Never ask them to choose from the list.
7. Create the plan with it: `agentready new plan --title "…" --workflow <workflow> --reason "<one line>"`. The plan's
   mode (new or existing code) follows the project.
8. Check the size again after Understand, after Clarify and after Decompose. When what you found, or
   `agentready plan check` (PLC-09, PLC-10), disagrees with the workflow, switch it with
   `agentready plan workflow <workflow> --reason "…"` and tell the person in one line.
`agentready plan workflows` lists the catalogue. The approval card shows the workflow and its reason, so the person
can still say no to the size.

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
6. **Decompose.** In the workflow's shape (`references/workflows.md`): phases with exit criteria, then epics, then
   features as vertical slices (one branch, criteria, a human test), then atomic tasks whose first step writes the
   tests for their criteria. Later phases may stop at feature level. Check with `agentready plan check`.
7. **Self-check and propose.** Set `status: approved` on every requirement the plan's features close: the human
   approves them with the revision, and a task is ready only when its requirements are approved. Fix until
   `agentready lint`, `agentready trace`, `agentready spec score`, `agentready spec check` and
   `agentready plan check` are clean, then `agentready plan propose --reason "…"` (in change mode
   `agentready pcr propose`).
8. **Independent review.** `agentready review request --plan <plan>`; hand the review to the Reviewer agent (a
   separate agent or session; you never review your own plan). Fix its findings, propose again and request the next
   round until the verdict is PASS.
9. **Approval request.** `agentready approval request --plan <plan>`; show the user the card exactly as printed and
   stop. Only a human approves, and a plan that grants a Lazy mode mandate only at their own terminal.

## Under profile lazy
`agentready status` names the profile. Under `lazy` the engine later approves routine work for the person, so the
plan carries more of what they want:
- **Clarify** is the interview, in every workflow: `agentready interview status` lists every area of the product and of each feature.
  Product areas the person settled in an earlier approved plan carry over and are listed on the card; an area a
  small change does not touch is settled `--by n/a` with a note, which the card shows too.
  Ask about every open area; there is no cap on questions. Record each with `agentready interview settle <area>
  [--feature <feature>] --by answer|assumption|n/a --note "…"`: `assumption` only after the person saw it.
- Ask the six production questions (sign-in, personal data, payments, public, several customers, uploads) and record
  them with `agentready production answers …`.
- Anything you are unsure of goes to the person with `agentready interview ask --topic <area> "…"`, never a guess.
- Before proposing, hand the question hunt to the Reviewer agent: it reads the plan and every settled area afresh,
  asks each new question with `interview ask`, and records `agentready interview round --found <n>`. Repeat until a
  round finds none; an area settled after a round needs another. `agentready plan propose` refuses until then
  (AR-E0713).
- After the person approves the plan, `agentready lazy next` names every next step and `agentready lazy run` drives
  them.

## Rules
- Never implement: no product code, no tests, no branches. The plan skill ends at the approval request.
- Ask in batches of at most five questions; record what stays open.
- Verify external facts and record their sources.
- Use engine commands for every item; when a command refuses, do what its `Do:` line says.
- End with `agentready session end`.
