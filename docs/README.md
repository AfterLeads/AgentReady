# Documentation

User documentation for AgentReady lives here.

- [`cli.md`](cli.md) — command-line interface: global flags, `--json` envelope, exit codes,
  refusals, `version`, `init`, `status` and `session`.
- [`config.schema.json`](config.schema.json) — published JSON Schema of `.agentready/config.yaml`
  (`tools/dev gen` writes it from the Go configuration model).
- `reference/schemas/` — the JSON Schema of the `--json` envelope and of the output of every
  command; `tools/dev gen` writes them from the Go types and `tools/dev check` verifies they stay
  current.
- `reference/` — the generated command reference (`tools/dev gen` writes it once the reference
  feature delivers the generator; `tools/dev check` verifies it stays current).

The repository layout, the build commands and the boundaries are documented in the root
[`AGENTS.md`](../AGENTS.md) and [`CONTRIBUTING.md`](../CONTRIBUTING.md).
