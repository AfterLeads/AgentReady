# Parallel protocol

1. `agentready next --parallel <n>` returns up to n units of independent features whose scopes do not overlap.
2. For each unit: `agentready feature start <feature> --worktree` creates the branch in its own worktree.
3. Start one implementer subagent per worktree with exactly: the worktree path, the feature identifier and the
   instruction "follow agentready-start for this feature only; stop at the review request".
4. Poll `agentready status`. For each feature that requested review, start a Reviewer agent with the skill
   `agentready-review` and the review identifier.
5. Relay every approval card to the user unchanged.
6. Perform the merges yourself, one at a time, in the order `agentready next` gives: `agentready merge <feature>`.
   Before each, `agentready feature status <feature>` lists the files it would conflict in with the target and with
   the other features in flight.
7. After a merge, `agentready worktree retire <feature>` removes its worktree (or files a request the user approves).
   `agentready worktree list` shows every worktree with its sessions and leases.

A subagent that needs a path outside its scope files a scope request and stops. Units never share scope paths.
