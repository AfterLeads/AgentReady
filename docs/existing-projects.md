# Existing projects: detection, history, the inventory and adoption

AgentReady plans changes to a project that already exists without assuming a rebuild. Three tools give the planner
the facts: `detect` says what the project is, `detect --history` says how it has been changing, and the inventory
records which capabilities already exist. When the project already has a plan of its own (a PRD, a requirements list,
a test plan), `adopt` brings it in without losing an identifier.

## detect

```sh
agentready detect               # languages, types, package manager, CI, hook manager, agent configuration, gates
agentready detect --json        # the same, with the evidence and the signatures that matched
```

`detect` reads file names and file contents only; it never runs project code. Its facts come from a catalog of
signatures embedded in the binary (`internal/detect/signatures/*.yaml`):

| Kind | What it decides | Examples |
|---|---|---|
| `stack` | languages and the gates to propose | `go.mod` → Go with `go build`, `go vet` and `go test -json` with coverage; `package.json` → JavaScript or TypeScript with its `build`, `lint`, `typecheck`, `test` and `test:e2e` scripts; `pyproject.toml` → Python with pytest |
| `type` | project types | CLI, website, API, mobile, data, infrastructure, monorepo, documentation |
| `tool` | package manager, CI, hook manager, existing agent configuration | `pnpm-lock.yaml` → pnpm; `.github/workflows/` → CI; `.husky/` → husky; `AGENTS.md`, `CLAUDE.md`, `.claude/` |

A signature matches when every `all` probe holds, at least one `any` probe holds and no `none` probe holds. A probe
is one of `file` (a glob), `dir`, `contains` (a file contains a text) or `json` (a JSON file has a dotted key). Two
types are decided after the signatures: `library` when a language was found and no other type, `documentation` when
nothing else was found and there are Markdown files.

The gates `detect` finds are proposals. `init` writes them into `.agentready/config.yaml` with `confirm: true`, so a
person checks each one before it counts (see [verification.md](verification.md)).

## History analysis

```sh
agentready detect --history             # the last 90 days
agentready detect --history --days 30 --json
```

| Fact | How it is read |
|---|---|
| Hotspots | the ten files changed most often in the window (merge commits are not counted twice) |
| Last activity | the date of the newest commit that touched each top-level directory (`.` for files at the root) |
| Commit style | the share of subjects in the Conventional Commits form: `conventional` from 80%, `mixed` from 30%, `free` below; the types in use, most used first |
| Branch patterns | the prefixes of local and remote branch names (`feat/*`, `fix/*`), most used first; `main`, `master`, `develop` and `trunk` are left out |
| Merge style | `linear` with no merge commits, `merge-commits` when merges are about one in four commits or more, `mixed` otherwise |

The analysis reads git and changes nothing. A planner uses it to put the hotspots first in the inventory and to follow
the project's own conventions in new branches and commit messages.

## The inventory

`specs/registers/inventory.yaml` lists the project's capabilities with a classification and the paths that show it:

```yaml
- id: CAP-SIGNIN
  capability: Sign in with a password
  classification: existing          # existing | partial | missing | deprecated
  evidence: [internal/auth/signin.go, internal/auth/signin_test.go]
  requirements: [AR-REQ-0001]
  notes: Hashes use bcrypt.
```

- `lint` requires a capability and a valid classification; an `existing` or `partial` capability needs evidence
  paths (INV-EVIDENCE).
- Plans target gaps and improvements. A requirement that describes behaviour already present carries
  `baseline: existing` and needs no feature (PLC-01 leaves it out).
- `plan check` reports PLC-07 when a feature closes a requirement of an `existing` capability (or a requirement with
  `baseline: existing`) and has no `rebuild_reason`. Recording the reason in the feature makes it part of the plan,
  so the plan's approval approves it.

## Adopting an existing plan

```sh
agentready adopt import docs/requirements.md docs/acceptance.md --dry-run   # what would be imported
agentready adopt import docs/requirements.md docs/acceptance.md             # import, then the loss check
agentready adopt drop PRD-17 --reason "replaced by PRD-23"                  # leave one out on purpose
agentready adopt check                                                      # rerun the loss check
```

- `adopt import` reads the Markdown tables of the documents. A table with an identifier column (ID, Key, Ref, …)
  becomes requirements; a table that also has a parent column (Requirement, Parent, Covers, …) whose every cell names
  an identifier becomes acceptance criteria of those requirements. The text column is chosen by name (Requirement,
  Description, Criterion, …) or is the longest one; Title and Priority (MoSCoW, High/Medium/Low, P0–P3) are optional.
- Each row becomes a draft requirement or criterion with `source: {type: doc, ref: "<file>:<line>"}` and the source
  identifier in `aliases`, so `PRD-1` keeps resolving to its new item in links, `trace` and conversation.
- The loss check lists every identifier that appears in the documents (outside code fences) and says which item
  carries it, or that it was dropped with a reason. Any other identifier is unmapped: the command names its file and
  line, exits 1 (AR-E0851) and writes `analysis/adoption.md` in the vault, with the counts of requirements and
  criteria in the source and in the vault side by side.
- Importing again skips the rows already adopted, so a document can grow and be imported again.
- Identifiers that start with `AR-` are this tool's own and are never imported. `--ids` takes another pattern when
  the documents use identifiers of a different shape, such as `REQ_12`; the check reuses it.
- The adopted items are drafts. They go through the usual planning: lint, specification, features and approval.

### Plans from Spec Kit and OpenSpec

A plan written with GitHub Spec Kit or OpenSpec is read as its own lists, so it can move to AgentReady without
rewriting it as tables:

```sh
agentready adopt import specs/003-sign-in/spec.md specs/004-billing/spec.md
agentready adopt import openspec/specs/billing/spec.md openspec/changes/add-export/specs/billing/spec.md
```

- Spec Kit (`spec.md`): each user story becomes a requirement with its priority (P1 is must, P2 should, P3 could)
  and its acceptance scenarios as criteria; each `FR-` and `SC-` item becomes a requirement, must when it says MUST.
  Every feature numbers its `FR-001` anew, so identifiers carry the feature's number: `SK003-FR-001`,
  `SK003-US-1`, `SK003-US-1-AC-2`. Each `[NEEDS CLARIFICATION: …]` is listed as an open question; under profile lazy
  ask it with `agentready interview ask`, because the run will not guess.
- OpenSpec (`spec.md` under `openspec/specs/<capability>/` or a change's `specs/`): each `### Requirement:` becomes a
  requirement, must when it says SHALL or MUST, and each `#### Scenario:` under it a criterion with its WHEN and
  THEN steps; identifiers are `OS-<CAPABILITY>-<n>`. Requirements under `## REMOVED Requirements` are left out and
  listed.
- Tasks lists (`tasks.md`) are not imported: in AgentReady the agent writes tasks against the plan's features, each
  with its scope.

## Choices made where the design left room

- The signature catalog lives in `internal/detect/signatures/` and is embedded in the binary, so detection needs no
  files on disk and a release always carries the catalog it was tested with.
- When several package-manager lockfiles are present, the first in the catalog wins (pnpm, yarn, bun, then npm).
- Terraform files add the language `hcl` and a `terraform validate` gate proposal; `plan` gates need credentials and
  are left to the person.
- Monorepo member projects are not listed yet; `detect` reports the type and the planner reads the workspace file.
- Adoption reads Markdown tables only. Other formats (spreadsheets, issue trackers) are exported to Markdown first;
  the importer keeps no format-specific code.
- A criterion whose requirement was adopted earlier is not attached to it automatically, because that would edit
  an item that may already be approved. The loss check names it, and it is added by hand with its alias.
- The adoption ledger (`analysis/adoption.json`) keeps the sources, the identifier pattern and the drops; it lives in
  the vault, so it never enters the product repository.
