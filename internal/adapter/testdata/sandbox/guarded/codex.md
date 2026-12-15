# Sandbox guidance: Codex CLI

Codex runs commands in its own sandbox. Keep it at `workspace-write` with approvals on request, in
`~/.codex/config.toml` or for one run with `codex --sandbox workspace-write --ask-for-approval on-request`:

```toml
approval_policy = "on-request"
sandbox_mode = "workspace-write"

[sandbox_workspace_write]
network_access = false
```

- Network: `guard.network` is `ask`, so keep the network closed and open single hosts when a task needs them.
- Never use `danger-full-access` or `--yolo` outside a throwaway machine: they remove the sandbox and the prompts.
- Codex keeps `.git` read-only inside the workspace; AgentReady's commits and merges go through `agentready`.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
