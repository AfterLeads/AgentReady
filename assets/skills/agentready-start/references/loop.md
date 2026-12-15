# The execution loop in detail

```
session start ─▶ orientation ─▶ work in flight or inconsistent? ─▶ skill agentready-resume
      │
      ▼
   next ──▶ nothing ready: say what is awaited and end the session
      │
      ▼
feature start ─▶ task start (Definition of Ready, lease, reading list)
      │
      ▼   each step: tests first ─▶ work ─▶ commit with trailer ─▶ step done (checkpoint)
      ▼
  task done (Definition of Done) ── refused ─▶ fix ─▶ again (attempt counted; at the limit: escalation, stop)
      │
      ▼   all tasks done ─▶ feature verify ─▶ review request ─▶ Reviewer (separate agent)
      │                     request_changes ─▶ fix, finding resolve ─▶ next round
      ▼ pass
  approval request ─▶ show the card ─▶ independent ready work, or session end
      │ approved by a human
      ▼
  merge ─▶ post-merge verification ─▶ memory consolidation ─▶ next
```

## The task trailer
Every commit of a task carries `Refs: <task>` in its message trailer, for example:

```
feat(auth): refresh tokens before they expire

Refs: AR-TASK-0012
```

## Definition of Done (what `task done` checks)
Every step done or skipped with a reason; the task's gates pass at the head; tests named after every criterion pass;
documentation updated or waived with a reason; nothing outside the task scope changed; the tree is clean.

## Memory
`agentready memory note "…"` for anything worth keeping; the session end lists the notes still to be triaged
(`agentready memory candidates`, `agentready memory promote`, `agentready memory discard`).
