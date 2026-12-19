# Requirements, specifications and plans

Everything an agent or a person plans with AgentReady is a plain text file inside the vault (`.agentready/`).
AgentReady reads these files, checks them, and computes what can be worked on next. You can edit every file by
hand; the commands below only save typing and keep identifiers unique.

## Where things live

| Folder (inside `.agentready/`) | What | Created by |
|---|---|---|
| `specs/requirements/` | Requirements (`AR-REQ-…`) and measurable non-functional requirements (`AR-NFR-…`) with their acceptance criteria (`AR-AC-…`) | `agentready new req`, `agentready new nfr` |
| `specs/design/` | Specifications (`AR-SPEC-…`) of nine types: architecture, technical, data, api, ui, test-strategy, security, operations, integration | `agentready new spec --type …` |
| `specs/decisions/` | Architecture decision records (`AR-ADR-…`) | `agentready new adr` |
| `specs/registers/` | `questions.yaml`, `assumptions.yaml`, `risks.yaml`, `parameters.yaml`, `glossary.yaml`, `inventory.yaml` | the register commands, or by hand |
| `plans/<plan>/` | `plan.yaml` (roadmap of phases and epics), `PLAN.md`, `features/`, `tasks/` | `agentready new plan\|phase\|epic\|feature\|task` |
| `views/TRACEABILITY.md` | The traceability matrix | `agentready trace` (generated; do not edit) |

Every requirement, specification, decision, feature and task is a Markdown file with YAML frontmatter between two
`---` lines. Keys are checked strictly: a misspelt key is an error with its line number.

## A typical session

```sh
agentready new plan --title "Version 1" --goal "A usable first release"
agentready new req --title "Session limit" --priority must \
  --ac "Given 5 sessions, when a user signs in again, then the oldest session is revoked."
agentready new phase --title "Core" --exit "A user can sign in and out"
agentready new epic --phase AR-PHASE-0002 --title "Accounts"
agentready new feature --epic AR-EPIC-0002 --title "Session limit"
agentready new task --feature AR-FEAT-0001 --title "Revoke the oldest session"
# edit the files: requirements, acceptance, scope, steps
agentready lint          # schema, references and file format, with file:line
agentready plan check    # allocation, coverage, scopes and dependency cycles
agentready trace         # requirement → criterion → feature → task, drift, and the matrix view
agentready impact AR-REQ-0001   # what a change to this requirement would affect
agentready next          # what is ready, and why everything else is not
```

`--ac`, `--exit` and `--option` take one whole value per flag, so a criterion may contain commas. Repeat the flag for
more values.

Before proposing, set `status: approved` on every requirement the plan's features close. The human approves them
together with the revision, and a task becomes ready only when its requirements are approved (R3). `plan check`
warns about a requirement a feature closes that is still `draft` or `proposed` (PLC-08), and a plan review cannot
pass while that warning stands; after the approval a requirement can change only through a change request.

## Traceability, status, impact and drift

`agentready trace` follows each requirement to its criteria, the features and tasks that verify them, their commits,
tests and runs, writes `views/TRACEABILITY.md` and lists the gaps (exit 1 when there are any).

Requirement status `implemented` and `verified` is derived, never written: a criterion is `implemented` once every
feature that verifies it is merged, and `verified` once it also has passing evidence: a passing test named after it
in a clean run at the head of a protected branch or, for a criterion not verified by test, an `evidence add` note.
Behaviour that already exists (`baseline: existing` or `partial`) becomes `verified` through a passing test at the
protected head alone. A requirement takes the least advanced status of its criteria; the matrix and
`trace --json` (`requirements`) show it. Writing `status: verified` or `implemented` by hand is the lint error
`REQ-DERIVED`.

The drift report is part of `trace` and never fails it:

| Rule | Drift |
|---|---|
| DRF-01 | Approved plan files changed since their baseline (`plan status` lists them). |
| DRF-02 | A criterion verified by test whose features are merged but that has no passing test at the protected head. |
| DRF-03 | A tracked file outside the vault that cites a requirement, criterion, specification, decision, feature or task the vault does not define, or one that is deprecated, with its file and line. Text files up to 1 MiB are read. |

`agentready impact <ID…>` lists what changing items would affect. A requirement reaches its criteria and the
requirements that depend on it; a specification or decision reaches the requirements and tasks that cite it; a
feature or task reaches its own criteria (naming one criterion does not pull in its siblings). From there it lists
the specifications, features, tasks and tests that trace to them, and the reviews that are not stale and the
approvals pending or approved for those features and their plans. An unknown identifier is refused (`AR-E0712`).

## Several plans, elaboration and planning stages

A vault may hold several plans, each with its own lifecycle and revisions (`plan list` shows them all). They share
one specification baseline: every plan's manifest hashes the files under `specs/`, so a requirement means the same
thing in each. A feature may depend on a feature of another plan; it becomes ready only once that feature is merged.

Phases beyond `planning.task_horizon_phases` may stop at feature level (`plan check` notes PLC-05). At the start of
such a phase the agent writes its tasks and runs:

```sh
agentready plan elaborate AR-PHASE-0003
```

When the difference from the baseline only adds task files of features in that phase and the plan checks pass, the
result is the new baseline revision at once (`plan.elaborated`). Anything else, such as a changed requirement,
criterion or feature scope, or a task of another phase, opens and proposes a change request with the reasons listed,
which then needs a plan review and a human approval. With `planning.elaboration_approval: human` every elaboration
is a change request.

Planning runs in nine stages: orient, understand (existing projects only), clarify, research, specify, decompose,
propose, review and approval. The agent records the end of each:

```sh
agentready plan stage clarify --plan AR-PLAN-0001 --note "5 questions answered"
```

After an interruption `agentready resume` lists every plan whose planning stopped between stages and recommends the
next stage. An approved plan has finished planning, whatever was recorded.

## Identifiers

Identifiers look like `AR-REQ-0001`. They are allocated under the vault lock, never reused, and never renumbered.
A file you write by hand with an unused, well-formed identifier is accepted, and the next allocation of that kind is
higher. An identifier AgentReady created stays reserved: deleting its file is a lint error (`ITM-PERM`); deprecate
the item instead (`status: deprecated` with `deprecated_reason`).

## Questions, assumptions and risks

```sh
agentready question add --question "Which mail provider?" --blocks AR-FEAT-0004
agentready question answer AR-Q-0001 --answer "Postmark"      # records who answered and when
agentready assumption add --text "One account per user" --basis "interviews" --risk-if-false "merge flow"
agentready assumption validate AR-ASM-0001 --outcome invalidated --note "shared accounts are common"
agentready risk add --description "Provider rate limits" --likelihood medium --impact high --mitigation "queue"
agentready risk update AR-RISK-0001 --status mitigated
```

An open question that blocks an item keeps that item from being ready. Register edits keep the comments of the
file.

## When is a task ready?

`agentready next` evaluates the Definition of Ready for every open task, in plan priority and roadmap order, and
names every unmet condition:

| Code | Condition |
|---|---|
| R1 | The plan has an approved revision and the feature is in its roadmap |
| R2 | Dependencies are done (tasks of the same feature) or merged (other features); a phase dependency is closed |
| R3 | Every requirement behind the task's criteria is approved |
| R4 | No open question blocks the task, its feature or its requirements |
| R5 | Every criterion has a verification method and a test level |
| R6 | The task declares scope paths and steps |
| R7 | No open escalation concerns the task or its feature |
| R8 | The task is not leased by another session |
| R9 | Work is not stopped |

`next --parallel N` picks up to N tasks from different features with no dependency path between them and with
scopes that cannot overlap, and reports the overlaps that kept features apart.

## Exit codes

`lint` exits 3 when there are errors (the items are invalid). `plan check` and `trace` exit 1 when they find
problems (the work is blocked until they are fixed). Warnings never change the exit code. See
[reference/exit-codes.md](reference/exit-codes.md).

## Choices made where the design left room

- A feature without tasks is a warning, not an error: tasks are elaborated just in time, one phase ahead.
- Registers are YAML lists of entries; an empty or missing register file is an empty register.
- Risk statuses are `open`, `mitigated`, `accepted` and `closed`. An assumption records its `outcome` note when it
  is validated or invalidated.
- A phase may name its verification profile with `profile:` (default `phase`).
- Templates are built into the binary. Override any of them by placing a file of the same name in
  `.agentready/kit/overrides/templates/`, or in `…/templates/<project type>/` for one project type.
- Default feature branches are `<kind>/p<phase number>-<slug>`, for example `feat/p02-session-limit`; they must
  match `git.branch_pattern`.
- PLC-07 (see [existing-projects.md](existing-projects.md)) is an error rather than a warning: rebuilding something
  that works is the costliest planning mistake, and the remedy (a one-line reason) is cheap.
- Planning stages are recorded by `plan stage`, an explicit command the planning skill runs at the end of each stage,
  because a stage's end (questions answered, research done) is not visible to the engine otherwise. Recording a
  stage again keeps its first place.
- `plan elaborate` judges "adds tasks only" per file: every added file must define exactly one task, of a feature in
  the named phase; any changed or removed file makes it a change request.
