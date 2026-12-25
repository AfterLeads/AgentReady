---
name: agentready-context
description: Understand how this project is run with AgentReady, where memory, specifications, plans, records and state live and what the rules are. Read-only. Use when you are new to the project or the user asks how the system works.
allowed-tools: Read Grep Glob Bash(agentready context:*) Bash(agentready status:*) Bash(agentready version:*)
license: 0BSD
metadata:
  purpose: Read-only orientation
  when: You are new to the project, or the user asks how it is run
  who: anyone
---
# AgentReady context

## Before anything else
1. Run `agentready version`. If the command is not found, tell the user that the AgentReady engine is not
   installed and that the AgentReady README explains how to install it; then stop.
2. Run `agentready status`. If it reports that there is no vault, tell the user that the project is not set up yet
   and that a human sets it up with the engine's init command; then stop.

## What to do
1. Read `.agentready/AGENTREADY.md`: where things are, the skills and the enforced rules.
2. Run `agentready context --orient`. It prints the layout, the plans, the work in progress, what is ready, the
   memory files and the key commands in at most 120 lines, and it changes nothing.
3. Read `.agentready/memory/INDEX.md` and the files its loading map lists for `always`.
4. Tell the user, in at most ten lines, what you now understand: what the project is, how work is planned and
   checked, where to look for what, and what is waiting for a human.

## Where things are
Everything is under `.agentready/`: `memory/` (what the project knows; start at `INDEX.md`), `config.yaml`
(settings and policy), `specs/` (requirements, specifications, decisions), `plans/` (plans, features, tasks),
`records/` (reviews, approvals, requests, handoffs), `views/` (progress and traceability) and `kit/` (skills and
role definitions). The engine owns all status; files under `state/` are never edited by hand.

## Prohibitions
This skill does not ask you to do any work. Do not start, resume, plan, implement, review, commit or run any command
that changes state. If the user wants work done, they will invoke another skill.
