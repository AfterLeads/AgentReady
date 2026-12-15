# Sandbox guidance: Cursor

Cursor's hooks are best effort, so lean on its own controls as well:

- Keep the agent's auto-run off, or limited to an allowlist or to Cursor's sandboxed mode where your version offers it.
- Do not allow "run everything" for the project.
- Network: `guard.network` is `allow`, so commands may use the network; list only the hosts your build needs.
- Open the project in a dev container when you need isolation that Cursor cannot give.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
