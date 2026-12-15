# Planning stages in detail

| # | Stage | Output | Check |
|---|---|---|---|
| 1 | Orient | project type and stack facts | — |
| 2 | Understand | `specs/registers/inventory.yaml` with existing, partial, missing or deprecated and evidence paths; seeded memory | `agentready lint` |
| 3 | Clarify | `questions.yaml`, `assumptions.yaml` | — |
| 4 | Research | `analysis/research.md`; integration memory | — |
| 5 | Specify | `specs/**` | `agentready lint` |
| 6 | Decompose | `plans/<plan>/**` | `agentready plan check` |
| 7 | Self-check and propose | clean reports, a proposed revision | all five checks, run again by the proposal |
| 8 | Independent review | a PASS review of that revision | `agentready review submit` rules |
| 9 | Approval request | the approval card | a PASS review, then the human |

## Item templates
Scaffold every item with its `new` command, for example `agentready new req` or `agentready new feature` (also
`nfr`, `spec`, `adr`, `plan`, `phase`, `epic` and `task`), and fill in the generated file; never invent identifiers.

## Existing projects
A requirement whose behaviour already exists carries `baseline: existing` (`partial` when only some criteria are
met); its first task writes characterisation tests instead of new code.

## Several plans
Plans are independent and share `specs/`. `agentready next` orders work by plan priority, then roadmap order.
