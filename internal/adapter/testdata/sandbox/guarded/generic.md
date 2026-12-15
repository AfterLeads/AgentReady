# Sandbox guidance: other tools

A tool without hooks gets AgentReady's instructions and git hooks only. Run it in a container, a dev container or
a virtual machine with only the project mounted, and give it no credentials it does not need.

- Network: `guard.network` is `ask`, so keep the network closed and open single hosts when a task needs them.
- Mount `.agentready/` with the project: the engine keeps its state there.

## Parallel work

Features worked on in parallel each get their own git worktree under `.agentready/worktrees/`
(`agentready worktree add <feature>`), so two agents never write in the same directory.

## What AgentReady cannot enforce

AgentReady tags network commands and asks or allows by `guard.network`, but it cannot see what a program does once
it runs: a build script, a test or an allowed tool may still open connections. Only the tool's sandbox or a
container limits that.
