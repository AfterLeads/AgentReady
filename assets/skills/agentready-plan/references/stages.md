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

Adding an acceptance criterion to a requirement that exists: append it to the requirement's `acceptance:` list with
the next free `AR-AC-…` number after the highest one in use; AgentReady reserves numbers written by hand, so a
later `new` command never reuses it.

## Registers
`assumptions.yaml`, `risks.yaml` and `questions.yaml` are written by `agentready assumption add`, `risk add` and
`question add`. Two registers in `specs/registers/` are written by hand, as YAML lists:

```yaml
# glossary.yaml: every capitalised term used in requirements (spec check warns CNS-11 otherwise)
- {term: Location, definition: "The HTTP header that carries the target of a redirect.", aliases: [location header]}
# parameters.yaml: the one place for a number or an enumerated fact
- {key: code_length, value: 7, unit: characters, description: "length of a short code", source: "clarify, 2026-12-21"}
```

Write `{{param:code_length}}` in a statement or criterion instead of the number; lint refuses a reference to a
parameter that does not exist (PRM-UNKNOWN), and spec check flags a stated number that differs from the parameter
(CNS-03).

## Existing projects
A requirement whose behaviour already exists carries `baseline: existing` (`partial` when only some criteria are
met); its first task writes characterisation tests instead of new code.

## Several plans
Plans are independent and share `specs/`. `agentready next` orders work by plan priority, then roadmap order.
