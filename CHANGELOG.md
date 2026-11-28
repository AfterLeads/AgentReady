# Changelog

All notable changes to AgentReady are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Vault foundation: `internal/platform` (atomic writes, canonical text form, fault-injection points)
  and `internal/vault` (canonical layout from embedded templates, worktree-aware discovery, the
  vault lock with stale takeover, and the engine-identity vault commits). (AR-FEAT-0101)
- Repository bootstrap: guardrails (five git hooks and the gated merge), the development tool
  (`tools/dev` with `check`, `test`, `verify`, `gen`) and the CI workflow on Linux, Windows and
  macOS. The `version` command prints the version. (AR-FEAT-0003)
