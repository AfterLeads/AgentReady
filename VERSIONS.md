# VERSIONS — toolchain and tool pins

Resolved from the latest stable releases at the official sources per `blueprint/12-AGENT-WORKFLOW.md` §7
(cooldown, licence and vulnerability check included). Checked 2026-11-28; re-checked at the start of Phases 04,
08 and 12 in a `chore/pNN-deps-refresh` feature proposed by PCR.

| Tool | Required | Checked version | Released | Source | Date checked |
|---|---|---|---|---|---|
| git | ≥ 2.34 | 2.55.0.windows.5 · latest stable v2.56.1.windows.1 recommended | 2026-08-20 | git-scm.com | 2026-11-28 |
| Go | latest stable | 1.27.4 | 2026-11-10 | go.dev/dl | 2026-11-28 |
| golangci-lint | latest stable | 2.15.0 | 2026-10-16 | golangci-lint.run | 2026-11-28 |
| govulncheck | latest stable | v1.10.0 (golang.org/x/vuln) | 2026-11-17 | proxy.golang.org | 2026-11-28 |
| gh | optional | 2.92.0 | 2026-04-28 | cli/cli | 2026-11-28 |

CI workflow actions are pinned by commit when CI is introduced (AR-FEAT-0003).
