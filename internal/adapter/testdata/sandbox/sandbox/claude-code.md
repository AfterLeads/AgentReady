# Sandbox guidance: Claude Code

Claude Code can run its Bash commands in an operating-system sandbox (macOS, Linux and WSL2) that limits what they
write and which hosts they reach. AgentReady's hooks still check every tool call; the sandbox also holds when a
command slips past a rule. Put this in `.claude/settings.local.json` (your own file, not tracked; AgentReady does
not write it), or turn it on with `/sandbox`:

```json
{
  "sandbox": {
    "enabled": true,
    "autoAllowBashIfSandboxed": true,
    "allowUnsandboxedCommands": false,
    "filesystem": { "denyRead": ["~/.ssh", "~/.aws/credentials", "~/.config/agentready/keys"] },
    "network": { "allowedDomains": ["github.com", "*.githubusercontent.com", "proxy.golang.org", "registry.npmjs.org", "pypi.org", "files.pythonhosted.org"] }
  }
}
```

- Network: `guard.network` is `allow`, so commands may use the network; list only the hosts your build needs.
- `allowUnsandboxedCommands: false` stops a refused command from being retried outside the sandbox.
- Profile `sandbox`: sandboxed commands run without a prompt; deny rules and AgentReady's guard still apply.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
