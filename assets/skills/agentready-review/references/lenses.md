# Review lenses

Every item is answered `pass`, `fail` or `na` with a note; a `fail` needs a finding. The lenses a review requires
are listed by `agentready review show <review>`.

## Feature lenses
- **spec:** every task done and nothing outside its scope changed; behaviour matches each cited requirement and
  specification section; every criterion has a test that would fail if the behaviour were wrong; nothing
  contradicts an accepted decision.
- **tests:** tests assert behaviour, not implementation; failure and edge cases covered; no test skipped, deleted or
  weakened; coverage did not decrease; the tests fail when the change is reverted (spot check).
- **quality:** readable and consistent with the conventions; errors handled, not swallowed; no dead code,
  placeholder or duplicated logic; precise names; justified complexity.
- **architecture:** package and component boundaries respected; no new dependency direction; follows the
  architecture specification and decisions.
- **security:** input validated; no secret in code, logs or tests; least privilege; no injection through shell,
  path or query; failure is closed.
- **performance:** no avoidable quadratic work, unbounded growth or blocking call on a hot path; budgets respected.
- **regression:** the full suite passes; existing behaviour unchanged where not intended; interfaces still hold.
- **dependencies:** each new or changed dependency is necessary, maintained, licensed from the allowlist, pinned and
  recorded.
- **docs:** user documentation, reference and changelog updated; examples run; memory candidates recorded.
- **git:** right base and branch name; atomic commits with trailers; no unrelated change; nothing from the vault.
- **data:** reversible migration or a recorded rollback; constraints and indexes match the data specification.
- **api:** contract matches the API specification; errors and authorisation as specified; compatible or versioned.
- **ui:** every specified state exists (empty, loading, error, success); keyboard and screen-reader basics;
  responsive rules.

## Plan lenses
completeness, consistency (every contradiction candidate judged), feasibility, testability, traceability, risk,
simplicity, workflow fit (the plan's workflow matches the request and the plan; every fix has a criterion verified by a
test that reproduces it first; a same-behaviour plan states what must not change and adds no capability for users).
