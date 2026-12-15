# Sandbox guidance: Claude Code

Claude Code can run its Bash commands in an operating-system sandbox (macOS, Linux and WSL2) that limits what they
write and which hosts they reach. AgentReady's hooks still check every tool call; the sandbox also holds when a
command slips past a rule. Put this in `.claude/settings.local.json` (your own file, not tracked; AgentReady does
not write it), or turn it on with `/sandbox`:

```json
{
  "sandbox": {
    "enabled": true,
    "autoAllowBashIfSandboxed": false,
    "allowUnsandboxedCommands": false,
    "filesystem": { "denyRead": ["~/.ssh", "~/.aws/credentials", "~/.config/agentready/keys"] },
    "network": { "allowedDomains": [] }
  }
}
```

- Network: `guard.network` is `ask`, so keep the network closed and open single hosts when a task needs them.
- `allowUnsandboxedCommands: false` stops a refused command from being retried outside the sandbox.
- Profile `guarded`: sandboxed commands still ask through the normal permission flow.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
