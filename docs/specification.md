# Specification quality

Two commands tell you how good a plan's specification is before anyone builds from it. `plan propose` runs both,
so a plan that falls short cannot become a revision.

```sh
agentready spec score                 # completeness of the plan (or of the whole vault when it has several plans)
agentready spec score AR-PLAN-0001 --json
agentready spec check                 # requirement syntax, the glossary and consistency
```

## Completeness score

Every item the plan rests on gets a score: 100 minus the weights of the rules it breaks, never below 0. A rule counts
once per item, and its message names every reason. The plan's score is the mean of its items, rounded down to one
decimal. `spec score` lists the items that lost points, worst first in the proposal's report, and exits 1 when the
score is below `planning.min_completeness` (85 by default).

| Rule | Item | Weight | Lost when |
|---|---|---|---|
| CMP-01 | requirement | 30 | it has no acceptance criterion |
| CMP-02 | criterion | 20 | it has no verification method or level |
| CMP-03 | requirement | 15 | its statement uses an ambiguous term (below) |
| CMP-04 | requirement | 15 | its statement is compound: more than one normative keyword, or "and" joining two obligations |
| CMP-05 | criterion | 15 | it is not decidable: "works", "correctly", "as expected" |
| CMP-06 | any | 10 | it holds a placeholder: TBD, TODO, FIXME, XXX, `???`, an unfilled template token such as `{{title}}`, a value or line that is only `<…>`, or an empty specification section |
| CMP-07 | requirement | 10 | it has no source, or it is `inferred` and has no rationale |
| CMP-08 | non-functional requirement | 30 | it lacks a metric, a target or a measurement |
| CMP-09 | feature | 20 | it has no human test and no reason for none, no scope, or no criteria |
| CMP-10 | task | 20 | it has no scope, steps or criteria, or its first step is not a test step although a criterion is verified by test |
| CMP-11 | requirement | 10 | its statement writes a parameter's value as a literal next to the parameter's words; write `{{param:key}}` |

The items of a plan are its features and tasks, the requirements its features name and every requirement and
specification of the plan's project, and the criteria of those requirements. Deprecated requirements do not count.

### Ambiguous terms

fast, quick, slow, easy, simple, user-friendly, intuitive, flexible, robust, efficient, scalable, appropriate,
adequate, reasonable, as needed, if possible, etc., and/or, some, several, many, few, often, usually, normally,
minimal, maximal, state of the art. Three more count only when nothing makes them precise: "secure" with no control
after it ("secure against replay by …" is fine), "support" with no object, and "handle" with no outcome ("handle a
timeout by retrying once" is fine; "handle errors gracefully" is not).

Add your own with `planning.ambiguous_terms` in the configuration:

```yaml
planning:
  ambiguous_terms: [promptly, seamless]
```

## Requirement syntax

Each requirement statement has exactly one normative keyword. `planning.requirement_style` chooses the style:

- `rfc2119` (default): MUST, MUST NOT, SHALL, SHALL NOT, SHOULD, SHOULD NOT, MAY in any case, and REQUIRED,
  RECOMMENDED, OPTIONAL in capitals (in lower case they are ordinary words, as RFC 8174 says).
- `ears`: the Easy Approach to Requirements Syntax, `[When|While|Where|If … then] the <system> shall <response>`.
  The keyword is "shall", a subject comes before it, and an `If` trigger has its `then`.

| Rule | Reported when |
|---|---|
| SYN-01 | the statement has no normative keyword |
| SYN-02 | the statement has more than one; split it into one requirement per obligation |
| SYN-03 | (EARS) the statement does not follow the pattern |

Syntax findings are warnings: they cost points through CMP-04 but do not stop a proposal on their own. Text in
backticks and `{{param:…}}` tokens is ignored.

## Glossary

`specs/registers/glossary.yaml` defines the project's terms:

```yaml
- term: Vault
  definition: The private git repository that holds the plan and the worklog.
  aliases: [vault repository]
```

`spec check` (and `lint`) report two entries that define the same term or alias differently: an error, which also
refuses `plan propose`. `spec check` also warns about a term defined twice with the same definition, and about a
capitalised term in a requirement statement or criterion that the glossary does not define, such as "the Plan
Reviewer approves" with no "Plan Reviewer" entry. Words at the start of a sentence, acronyms, identifiers, quoted
and code text, days, months and the words of the EARS and Given/When/Then patterns do not count. Define the term, or
write it in lower case.

## Consistency

`spec check` also finds what contradicts itself or falls through the graph. Errors refuse `plan propose`
(AR-E0711); warnings never do.

| Rule | Severity | Reported when |
|---|---|---|
| CNS-01 | error | two requirements have the same statement (case, punctuation and spacing ignored) |
| CNS-02 | warning | two requirements of one area share at least 85% of their words (the Jaccard index of their word sets) |
| CNS-03 | error | a number within three words of a parameter's key words differs from the parameter's value; the finding names the requirement's line and the parameter's line |
| CNS-04 | warning | a requirement has no criterion, no feature or no task |
| CNS-05 | warning | a feature names no requirement, or no criterion of a task belongs to a requirement |
| CNS-06 | error / warning | a feature lists a criterion of a requirement it does not name (error), or a criterion no task of the feature covers (warning) |
| CNS-07 | error | a requirement or task cites a decision that is superseded or rejected |
| CNS-08 | warning | a requirement depends on a deprecated requirement |
| CNS-09 | warning | two requirements share an area and a `subject` tag: a contradiction candidate |
| CNS-10 | — | tests or code citing an unknown or deprecated identifier: reported by `agentready trace` as drift `DRF-03`, because it reads the project's files, not the vault ([planning.md](planning.md#traceability-status-impact-and-drift)) |

Parameters are declared once in `specs/registers/parameters.yaml` and written as `{{param:key}}`:

```yaml
- key: auth.max_active_sessions
  value: 5
```

"The system shall allow at most 3 active sessions" is CNS-03 (3 is not 5); "at most 5 active sessions" costs CMP-11
(write the parameter instead). The words of a key are its parts of four letters or more, apart from generic words
such as max, min and limit, and a plural matches its singular.

The graph rules look at every feature and task of the vault, so a requirement that another plan builds is not
reported as unbuilt.

### Contradiction candidates

Whether two requirements contradict each other is a judgement a machine cannot make, so AgentReady lists the pairs
worth judging and the plan reviewer decides. Give a requirement `subject` tags for the things it talks about:

```yaml
area: auth
subject: [session, limit]
```

A plan review records the candidate pairs of its revision. The part that holds the consistency lens judges each one:

```sh
agentready review pair judge --pair AR-REQ-0004,AR-REQ-0009 --judgement consistent --note "0009 narrows 0004 to admins"
agentready review pair judge --pair AR-REQ-0004,AR-REQ-0011 --judgement conflicting --note "5 versus 3 sessions"
```

The part cannot pass while a pair is not judged, and a pair judged conflicting needs a finding of the consistency
lens, so the implementer fixes it before the next round. The review record lists every pair with its judgement.

## In a proposal

`plan propose` runs, in order: lint, plan check, trace, `spec check` and `spec score`. It stops at the first that
fails and prints its findings; a score below the minimum is refused with AR-E0710 and the list of defects. A
proposal that passes prints its score:

```text
AR-PLAN-0001 revision 1 proposed (6 items, sha256:2f1c…)
  completeness 96.5 (minimum 85)
```
