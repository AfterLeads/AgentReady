# AGENTS.md — AgentReady

Guidance for AI coding agents and human contributors.

## What this project is
AgentReady is a tool-agnostic, specification-driven operating framework for AI coding agents: plan sets,
specifications, persistent execution state, universal memory, independent review and human approval, enforced by a
single static binary (`agentready`) written in Go.

## Build and test (identical on Windows, Linux and macOS)
- `go run ./tools/dev check` — formatting, vet, lint, dependency and architecture rules
- `go run ./tools/dev test` — all tests with coverage thresholds
- `go run ./tools/dev verify` — everything (run before asking for review)
- Never add operating-system-specific code outside `internal/platform`. Use `go run ./tools/dev`, not shell scripts.

## Layout
`cmd/agentready` (main) · `internal/*` (engine packages with enforced boundaries) · `assets/` (embedded templates,
skills, rules) · `docs/` (user documentation; `docs/reference` is generated) · `tools/dev` (automation) ·
`test/` (end-to-end scenarios and fixtures).

## Rules
1. Never commit to the default branch. Create branches from its tip: `<type>/<short-slug>`.
2. Conventional Commits, small and atomic.
3. Changes reach the default branch only through a reviewed, approved `--no-ff` merge.
4. Never delete files, branches or tags and never rewrite history.
5. Dependencies: only discussed and approved ones, latest stable (at least 7 days old), pinned, with a permissive
   licence.
6. Every change includes tests and documentation; `go run ./tools/dev verify` must pass.
7. Verify every API and flag against official documentation for the pinned version; never invent.
8. No secrets in the repository; no telemetry; no network calls outside documented features.
