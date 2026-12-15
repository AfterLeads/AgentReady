# Sandbox guidance: OpenCode

OpenCode has no operating-system sandbox. AgentReady writes its deny rules into `opencode.json`; add these rules
in your own configuration after them, and run OpenCode in a container or dev container when you need isolation:

```jsonc
"permissions": [
  { "action": "external_directory", "resource": "*", "effect": "ask" },
  { "action": "webfetch", "resource": "*", "effect": "allow" }
]
```

- Network: `guard.network` is `allow`, so commands may use the network; list only the hosts your build needs.
- OpenCode 2 reads and edits outside the project without asking unless `external_directory` asks; the rule above
  brings the prompt back.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
