# Versions

Every toolchain, module, tool and CI action is pinned. A version is taken only when it is a stable release that is at
least seven days old (the newest that is younger waits), its licence is on the allowlist and `govulncheck` reports
nothing. Check again before each release.

Checked on 2026-12-10 against the official sources (go.dev and the Go module proxy, the projects' release pages).

## Toolchain and modules

| Name | Version | Released | Source | Licence | Notes |
|---|---|---|---|---|---|
| Go toolchain | 1.27.5 (`go 1.27.0`, `toolchain go1.27.5` in `go.mod`) | 2026-12-04 | go.dev/dl | BSD-3-Clause | Taken inside the seven-day wait because govulncheck reports an `encoding/json` vulnerability in 1.27.4 that 1.27.5 fixes: a known vulnerability outranks the wait |
| `golang.org/x/term` | v0.48.0 | 2026-11 | proxy.golang.org | BSD-3-Clause | terminal detection and code entry; v0.49.0 (2026-12-09) is inside the wait |
| `golang.org/x/sys` | v0.51.0 | 2026-12-02 | proxy.golang.org | BSD-3-Clause | used directly on Windows (job objects for process trees); also a dependency of `x/term` |
| `go.yaml.in/yaml/v4` | v4.0.0 | 2026-11-04 | proxy.golang.org | MIT and Apache-2.0 | configuration and front matter |
| `github.com/bmatcuk/doublestar/v4` | v4.10.7 | 2026 | proxy.golang.org | MIT | `**` path patterns; allowed, and added to `go.mod` with the first package that uses it |
| `github.com/google/go-cmp` | v0.7.0 | 2025 | proxy.golang.org | BSD-3-Clause | tests only |

The allowlist that `go run ./tools/dev check` enforces is in `tools/dev/main.go`; the two lists must agree.

## Tools

| Name | Version | Source | Used by |
|---|---|---|---|
| golangci-lint | v2.15.0 | github.com/golangci/golangci-lint releases | `tools/dev check`, CI (v2.16.0 of 2026-12-09 is inside the wait) |
| govulncheck (`golang.org/x/vuln`) | v1.10.0 | proxy.golang.org | `tools/dev check`, CI (v1.11.0 of 2026-12-10 is inside the wait) |
| git | 2.34 or newer | git-scm.com | the product at run time and every test |

## CI actions (pinned by commit)

| Action | Version | Commit |
|---|---|---|
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` |
| `actions/setup-go` | v7.1.0 | `d8cbb8045d7f43706b9177cceb36c1f91a6644d5` |
| `golangci/golangci-lint-action` | v9.3.0 | `ba0d7d2ec06a0ea1cb5fa41b2e4a3ab91d21278a` |
