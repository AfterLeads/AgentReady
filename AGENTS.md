# Guide for coding agents

This repository is AgentReady, a Go command-line tool. Read [CONTRIBUTING.md](CONTRIBUTING.md) first.

- Build and check: `go run ./tools/dev verify` (format, vet, lint, tests with coverage, end-to-end scenarios).
- Quick loop: `go test ./internal/<package>/...`.
- Layout: `cmd/agentready` (main), `internal/<package>` (see [docs/architecture.md](docs/architecture.md) for the
  layers and what each package may import), `assets/` (embedded data: templates, skills, rules, messages),
  `test/e2e` (scenarios against the built binary), `tools/dev` (automation), `docs/` (user documentation;
  `docs/reference` is generated).
- Never read the clock or randomness directly: use the `core.Clock` and `core.Random` interfaces.
- Never write files except through `internal/platform`, which writes atomically.
- After changing commands, messages or configuration keys, run `go run ./tools/dev gen` and commit the result.
- Commits follow Conventional Commits; branches are `type/topic`; nothing is committed to `main` directly.
