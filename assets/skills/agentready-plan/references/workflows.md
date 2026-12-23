# Workflows: what each one does at each stage

The person never names a workflow. You choose it (SKILL.md, "Choose the workflow"), say which in one line, record
it with `agentready new plan --workflow <workflow> --reason "…"`, and switch it with `agentready plan workflow` when
the size changes. Every workflow keeps every check, the independent review and the person's approval; under profile
lazy, the interview, the question hunt and the production bar too. A workflow changes what you write, never what is
checked.

`agentready plan check` refuses only what contradicts the shape (PLC-09): more phases or features than it has room
for, or a feature of a kind it excludes. It warns when a smaller workflow may fit (PLC-10); the reviewer weighs it.

## Plan shapes

| Workflow | Signals | Stages that matter most | Decompose into |
|---|---|---|---|
| `quick` Quick change | small, clear; nothing to reproduce | Orient, a short Understand of the one spot, Specify one requirement | 1 phase, 1 feature, 1 or 2 tasks |
| `bugfix` Bug fix | wrong-behaviour a test can show | Understand: find where it breaks and how to reproduce it; Clarify: expected behaviour | 1 phase; features of kind `fix`; tasks whose first step writes the test that reproduces the bug |
| `feature` One feature | new-capability in existing code | Understand the area it joins; Clarify its rules, errors and limits | 1 phase; 1 feature or 2 to 3 vertical slices |
| `release` Several features | several, or a fix and a feature together | Understand every area touched; Specify each capability | phases by what ships together; an epic per area; features as vertical slices |
| `product` New product | new-product in an empty project | Clarify widely (users, data, where it runs, money); Research the stack | Bootstrap phase first (repository, toolchain, CI, guardrails), then phases that each end in something a person can use |
| `refactor` Same behaviour | same-behaviour: restructure, rename, upgrade, migrate, speed up, tests, CI | Understand the behaviour that must not change; inventory with evidence | a constraint requirement stating what stays the same, verified by test; features of kinds refactor, perf, test, build, ci, chore or docs; small steps, each releasable |

### Quick change
- One requirement, one or two criteria, a verification method each. No new specifications unless the change touches
  an interface that has one.
- When exploring shows a new screen, a new rule or several places, switch to `feature`.

### Bug fix
- The requirement states the expected behaviour. Name what must not change as a second criterion or a constraint.
- When an approved requirement already covers the behaviour, the code is wrong, not the plan: the fix still needs a
  plan of its own, citing that requirement's criterion. When the behaviour was never specified, write a new
  requirement with `baseline: partial`.
- Every fix feature has a criterion verified by test (`plan check` warns otherwise, in every workflow); the task's
  first step writes that test, and it fails before the fix.
- When the cause turns out to be a missing capability, switch to `feature`.

### One feature
- One branch per slice; each slice has its own criteria and human test. More than three slices is `release`.

### Several features
- Order phases so that each ends with something the person can try. A fix inside keeps the bug fix rules.

### New product
- Built from nothing: `agentready new plan --workflow product` scaffolds the Bootstrap phase in an empty project.
  A separate product next to existing code belongs in its own folder and vault; ask the person.
- Later phases may stop at feature level and are elaborated one phase ahead (`agentready plan elaborate`).

### Same behaviour
- First tasks write characterisation tests of what must stay; the constraint's criterion names them.
- New non-functional or transition requirements (migration, rollback, cutover, a measured speed target) are fine;
  a new capability for users is not: that part is a `feature` or `release`.
- Speed work measures first: the first task records today's number, the requirement states the target.

## Routes (no plan of their own)

| Workflow | When | Do |
|---|---|---|
| `change` | the words change what an approved plan holds | `agentready pcr open --plan <plan> --reason "…"`, change the items, `agentready pcr propose` |
| `adopt` | plan documents written elsewhere (Spec Kit, OpenSpec, requirement tables) | `agentready adopt import <file>`, `agentready adopt check`, then plan the imported requirements in the shape that fits |
| `investigate` | a question, or the right build depends on an unknown | research with sources in `analysis/research.md`, a decision record with `agentready new adr` for the person to decide; then choose again |
| `clarify` | no goal a test could decide | one question with three or four concrete options; without an answer, `investigate` |

## Switching
- Before approval: `agentready plan workflow <workflow> --plan <plan> --reason "…"`, then `agentready plan check`.
- After approval the approval sealed the workflow: switch it inside a change request (`agentready pcr open`, switch,
  `agentready pcr propose`), which needs a new review and the person's approval.
- Tell the person every switch in one line.
