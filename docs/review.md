# Independent review

A feature is reviewed by a session that did not build it, against checklists the engine chooses, with evidence the
reviewer produces itself. A plan revision is reviewed the same way, with the plan lenses. Nothing in a review lets
anyone approve: approval belongs to the human (see the approval commands).

## The flow

```sh
# implementer, once every task is done and the feature verify passes at head
agentready review request AR-FEAT-0001

# reviewer, in its own context: a subagent or a separate session with role reviewer
agentready session start --tool <tool> --model <model> --role reviewer
agentready review start AR-REV-0001 --session AR-SES-0002          # prints the role token once
agentready verify --review AR-REV-0001 --session AR-SES-0002       # the reviewer's own run (profile feature)
agentready review show AR-REV-0001                                  # range, commits, runs, checklists
agentready review checklist answer --lens tests --item 2 --result pass --note "every criterion has a named test" --session AR-SES-0002
agentready review checklist answer --lens adversarial --item 3 --note "the store returns ErrUnavailable; covered by TestAR_AC_0042" --session AR-SES-0002
agentready review finding add --severity major --lens tests --file internal/auth/expiry.go --line 42 \
  --ac AR-AC-0007 --text "expiry is not tested at the boundary" --fix "add a test at exactly 3600 s" --session AR-SES-0002
agentready review submit --verdict request_changes --token art_… --summary "one major finding" --session AR-SES-0002

# implementer: fix, resolve each finding with its commit, verify, request the next round
agentready finding resolve AR-FND-0001 --commit 3f2a91c --note "boundary test added"
agentready feature verify AR-FEAT-0001
agentready review request AR-FEAT-0001
```

A reviewer that shares the implementer's worktree (a subagent does) names itself with `--session` or
`AGENTREADY_SESSION`. A worktree has one writing session; reviewer and explorer sessions may work beside it.

## Requesting a round

`review request <feature>` needs F1 (every task done) and F2 (a passing feature verify at the current head on a
clean tree). The round records:

| Field | What |
|---|---|
| `merge_base`, `head`, `branch` | the range under review: the merge base with the target branch and the branch head |
| `files` | the files changed in that range |
| `delta` | from round 2: the files changed since the previous round's head |
| `tasks`, `requirements`, `criteria` | the feature's scope |
| `plan_revision` | the plan baseline the feature was built against |
| `lenses`, `why` | the required lenses and why each is required |
| `carried` | findings of earlier rounds that are still open, resolved or reopened |

A subject has one open round at a time. A new round is refused while the last one is still open, after a PASS at an
unchanged head, and after REQUEST_CHANGES at an unchanged head (fix something first). When the branch has moved,
the earlier review becomes **stale**: its verdict no longer counts.

### Required lenses

| Lens | Required when |
|---|---|
| the configured defaults | always (`review.required_lenses`: spec, tests, quality, regression, git, docs) |
| the feature's own | the feature declares `lenses` |
| `dependencies` | a dependency manifest or lock file changed (go.mod, package.json, Cargo.lock, pyproject.toml, requirements*.txt, *.csproj, …) |
| `security` | a changed path matches `review.security_globs`, or the feature risk is medium or high |
| `architecture` | a changed path belongs to a registered component the feature does not declare |
| `data`, `api`, `ui` | a task or requirement of the feature cites a specification of that type |

Every feature review also has the **adversarial checklist**, seven questions answered in writing: which requirement
could have been misunderstood, invalid input, an unavailable dependency, concurrent use, a new architectural
dependency, whether it solves the original problem, and whether the tests could pass while the specification is
violated.

## Reviewer parts and the role token

`review start <review>` refuses a session that worked on a task of the feature (started, stepped, linked, checkpointed
or finished it) and, for a plan review, the session that proposed the revision. It also refuses while an escalation
on the subject is open. It records the reviewer's tool and model and prints a role token once; only its SHA-256 hash
is stored. `review submit` needs the token, and a submitted part cannot submit again.

### Model diversity

A reviewer on another model family finds more of what the implementer missed. `review.model_diversity` compares the
reviewer session's recorded model (case ignored) with the model of every session that worked on the feature's tasks,
or that proposed the plan revision:

| Setting | When the models match, or the reviewer's model is not recorded |
|---|---|
| `off` | nothing |
| `warn` (default) | `review start` goes ahead and prints a `Warning` line (`warnings` in JSON); the `review.started` event records `same_model` |
| `require` | `review start` is refused with `AR-E0917`; start the reviewer with another `--model` |

Relaxing the setting is a policy change a human approves, like every other weakening of the review policy.

Without `--lens` a part takes every required lens that no other part holds. With `--lens`, several reviewers split
the lenses; the review is PASS only when every required lens has passed, and the part that completes the coverage
answers the adversarial checklist. A REQUEST_CHANGES or BLOCKED part decides the review at once.

## Findings

A finding has a severity, a lens of the part, a location (a file with an optional line, or a plan item), the text,
and optionally the criterion, the evidence and a suggested fix. Severities: **blocker** violates a requirement,
criterion, global rule or safety rule, or breaks the build; **major** is wrong or missing behaviour, a missing test or
an architecture violation; **minor** is maintainability; **nit** is cosmetic.

| Status | Set by |
|---|---|
| open | `review finding add` |
| resolved | the implementer's `finding resolve --commit` (a commit on the feature branch after its base) |
| confirmed, reopened | the reviewer of the next round, `review finding update --status` |
| withdrawn | a reviewer, for a finding that was wrong; never a finding of the `human` lens, which a reviewer can neither withdraw nor lower in severity |

A blocker or major finding that is open, reopened or resolved but not yet confirmed stops a PASS. Findings keep their
identifiers across rounds and keep their history.

## Verdicts

| Verdict | Requires |
|---|---|
| `pass` | no blocking finding on the subject; every item of the part's lenses answered, and a finding of that lens for every `fail`; the adversarial questions answered when the part completes the review; a clean tree; the head unchanged since the request; a passing run by this reviewer session at that head (`verify --review`) |
| `request_changes` | at least one blocking finding |
| `blocked` | a summary saying why the review cannot be done; an escalation is opened for the human |

The summary is at most five lines. A refusal lists every unmet condition.

## Plan reviews

`review request --plan <plan>` reviews the proposed revision with the plan lenses (completeness, consistency,
feasibility, testability, traceability, risk, simplicity). The record holds the revision number and manifest hash and
the changed items (all items for a first revision). A newer proposed revision makes it stale. At `pass` the engine
runs the plan checks again in place of the reviewer's verification run.

The review also lists the revision's contradiction candidates: requirement pairs that share an area and a subject
tag. The part that holds the consistency lens judges each with `review pair judge --pair A,B --judgement
consistent|conflicting --note …`; it cannot pass while a pair is unjudged, and a conflicting pair needs a finding of
the consistency lens. See [specification.md](specification.md#contradiction-candidates).

## The record

Each review is written to `records/reviews/<review>.md` in the vault after every change: YAML frontmatter (range,
lenses, runs, findings, commits, reviewers) followed by the report a human reads, with the commits of the range, the
reviewer's runs with every gate command, the findings and every checklist answer.

## Feature status

`feature status` includes F3: the latest round is PASS at the current head, with no blocking finding. After a PASS
the feature still needs a human approval (F4); see [approval.md](approval.md). A human denial becomes a blocker
finding of the `human` lens on the latest round.

## Exit codes

| Code | When |
|---|---|
| 0 | done |
| 1 | not ready for review, an open round, a refused verdict, a stale review, a missing token, a session that cannot review |
| 2 | a missing or wrong flag (severity, result, verdict, a finding without its location) |
| 3 | an unknown lens or item, a finding that cannot move to that status, a commit not on the feature branch |
| 5 | the round limit was reached, or the subject waits on an escalation |

## Choices made where the design left room

- Reviewer and explorer sessions may share a worktree with its one implementer session, because a reviewer subagent
  runs in the same checkout; a command without `--session` in such a worktree resolves to the implementer.
- The round limit (`limits.review_rounds`) counts rounds that ended without PASS since the last PASS. Reaching it
  opens one escalation of kind `review_rounds`; an `extend:n` decision raises the limit by n for that feature.
- A resolved blocker or major finding still stops a PASS until a reviewer confirms it, so a fix is always looked at.
- A plan review of a change request covers the items that differ from the previous revision; their impact set is
  for the reviewer to follow through the traceability view.
