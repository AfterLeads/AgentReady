# Closing a phase

A plan's roadmap is a list of phases. A phase is finished only when its gate says so: `agentready phase close`
checks the phase's Definition of Done from evidence, asks the human when the policy wants that, and then marks the
finish in both repositories with an annotated tag.

## The Definition of Done

`agentready report dod --phase <phase>` shows every condition with what holds and what is missing; without
`--phase` it shows every phase. It only reads.

| Condition | Holds when | What to do when it does not |
|---|---|---|
| P1 | every feature of the phase is merged into the target branch | finish the features: `agentready next` |
| P2 | the phase profile passes at the head of the target branch, on a clean working tree, and every level and environment in `evidence.phase` has passing evidence at that head | switch to the target branch and run `agentready verify --profile phase`; bring in results from elsewhere with `agentready evidence import <report> --level <level> --environment <env>` |
| P3 | every exit criterion of the phase has evidence | `agentready evidence add --exit <phase>#<n> --note "<what shows it>"` |
| P4 | no blocker finding and no escalation is open on the phase, its features or their tasks | fix the finding; a human resolves the escalation |
| P5 | the human approved the gate (only with `approval.phase_gate: human`) | `agentready phase close` asks for it |

**The phase profile** is `gate_profiles.phase` in `config.yaml`, or the profile a phase names with `profile:` in
the plan. A profile with no gates never passes: a phase is closed only on something that ran. Only a run at the
current head of the target branch counts, so a new commit on that branch after the run needs a new run.

**Required levels and environments** come from `evidence.phase` in `config.yaml` (see
[Verification gates](verification.md#test-levels-and-environments)). P2 names each one that still has no gate that
passed at the head, from a run of the gates or from an imported report for that commit.

**Exit criteria** are the sentences under `exit_criteria:` in the plan. They are numbered from 1 in the order they
are written, so the second criterion of `AR-PHASE-0001` is `AR-PHASE-0001#2`. An exit criterion that is the
identifier of an acceptance criterion counts once that criterion is verified; any other needs a note recorded with
`evidence add --exit`.

## The release Definition of Done

`agentready report dod --level release` checks the whole project before a release. It only reads, and it exits 1
until every condition holds.

| Condition | Holds when | What to do when it does not |
|---|---|---|
| R1 | every `must` requirement (not deprecated) is verified | `agentready trace` shows what each one still needs |
| R2 | the trace has no gap | `agentready trace` lists the gaps |
| R3 | every phase of every plan is closed, and there is at least one phase | `agentready report dod --phase <phase>` for the first open one |
| R4 | every line of the release checklist is ticked | tick each line once its evidence exists |
| R5 | no blocker finding and no escalation is open | `agentready status` |

**The release checklist** is the Markdown task list under the heading `Build and release` in each operations
specification (`agentready new spec --type operations`). Write one line per release step, `- [ ] …`, and tick it
(`- [x] …`) when its evidence exists:

```markdown
## Build and release

- [x] binaries built for every platform with checksums
- [ ] installation tested on a clean machine
```

A project without an operations specification, or one whose specification has no checklist lines under that
heading, is not ready: an empty checklist would pass without anything being checked.

## Closing

```
agentready phase close AR-PHASE-0001
```

1. When P1 to P4 do not all hold, the command exits 1 and names each condition that is missing, with the command
   that helps.
2. With `approval.phase_gate: human` (the default) the first call creates a phase-gate approval, prints its card
   and exits 5. The card shows the target branch and head, the merged features and each exit criterion with its
   evidence. The human approves in their own terminal with `agentready approve <approval>`. The approval is bound to
   the head: a new commit on the target branch, or a new plan baseline, cancels it.
3. The next call closes the phase:
   - creates the annotated tag named by `git.tags.phase` at the head that passed the phase profile;
   - records the `phase.closed` event with the tag, the head, the run and the approval, which is used up;
   - updates `views/PROGRESS.md` and commits the vault, then tags the vault `phase/<phase>`;
   - reminds you to back up the vault with `agentready vault export <file>`.
4. Closing a closed phase again changes nothing and exits 0.

`agentready status` lists each phase: closed with its tag, or open with how many features are merged. A phase
whose features are all merged is to be closed before other work: until it is, `agentready next` reports work that
depends on it as not ready.

## Integration-branch mode

With `approval.granularity: phase` (set by `profile: phase-gated`) a phase gets its own integration branch,
`integration/<plan>-phase-<nn>` in lower case, for example `integration/ar-plan-0001-phase-01`.

1. The first `feature start` of the phase creates the branch from the tip of the protected branch and records
   `integration.created`. Every feature of the phase branches from it and targets it.
2. After a PASS review a feature merges into the integration branch with `agentready merge`, without an approval of
   its own: F4 reads "not required towards the integration branch". `approval request --feature` is refused with
   `AR-E0922`. The hooks refuse a direct commit or merge commit on an integration branch, as on a protected branch.
3. The phase gate works on the integration branch: P2 needs the phase profile to pass at its head (run
   `agentready verify --profile phase` with it checked out), and the one phase-gate approval is bound to that head
   (`<integration> @ <head> → main` on the card).
4. `phase close` then merges the integration branch into the protected branch with `--no-ff`, behind a one-time
   token, tags the integration head that passed and records the merge commit in `phase.closed`. With `git.push:
   auto` the protected branch is pushed.

## Release tags

```
agentready release tag v1.2.0                  # the tip of the default branch
agentready release tag v1.2.1 --branch release # another protected branch
```

The name must match `git.tags.release` (default `^v\d+\.\d+\.\d+$`), and the branch must be protected; anything
else is refused before a tag is made. The tag is annotated and records `release.tagged`. Tagging the same commit
again changes nothing; a tag of that name on another commit is never moved (`AR-E0852`). With `git.push: auto` the
tag is pushed.

### Release gates

When `gate_profiles.release` lists gates, a release is tagged only at a commit where they passed: switch to the
branch with a clean working tree, run `agentready verify --profile release`, then tag. Without that passing run the
tag is refused (`AR-E0997`); with it, `release.tagged` names the run. Put the gates a release needs and a merge does
not here, such as the end-to-end suite or the build of every platform. An empty list tags without a release run.
The release gates are part of the approved policy: taking one out of the list, or changing its command, needs an
approved `request policy` ([requests.md](requests.md#the-approved-policy)).

## Release notes

`agentready report release-notes --from v1.0.0 --to v1.1.0` lists the features whose merge commit lies between two
tags (`--to` defaults to the default branch), grouped by kind: features, fixes, performance, refactoring,
documentation, tests, build, CI and maintenance, then any other kind. Each line names the feature, its pull request
in pull-request mode, its merge commit and its requirements. Like commit messages, the notes carry identifiers only;
titles appear with `privacy.public_titles`. It reads only, so you can paste or edit the result before publishing.

## The tag name

`git.tags.phase` (default `phase-{nn}-done`) may use three placeholders:

| Placeholder | Becomes |
|---|---|
| `{nn}` | the phase's number in its plan's roadmap, two digits (`01`) |
| `{phase}` | the phase identifier (`AR-PHASE-0001`) |
| `{plan}` | the plan identifier (`AR-PLAN-0001`) |

A phase tag is never moved. When a tag of that name already points elsewhere (for example a second plan whose
first phase is also `01`), the close is refused; put `{plan}` or `{phase}` into the pattern so that every phase
gets its own tag.

## Choices made

- Evidence for a free-text exit criterion is a note naming `<phase>#<n>`; the plan does not give exit criteria
  identifiers of their own.
- `{nn}` counts a phase's position in its own plan's roadmap, as the default tag name suggests.
- With `approval.phase_gate: auto` (the `sandbox` profile) the gate needs no approval and `approval request
  --phase` is refused as unnecessary.
- In integration-branch mode the protected branch must still be an ancestor of the integration head when the phase
  closes, so that what reaches it is exactly the tree that passed the phase profile; if it moved, the close stops
  (`AR-E0818`) and the new commits are brought in through a feature first.
- The release checklist lives in the operations specification as Markdown task lines, because that specification
  already holds the build and release procedure; no separate file or command is needed to keep it.
- A release tag needs no approval of its own: it only names a commit that already reached a protected branch through
  review and approval.
