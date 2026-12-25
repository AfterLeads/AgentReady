# Contributing

Thank you for helping. This file is the short version; [docs/development.md](docs/development.md) has the details.

## Before you start

- Go (the version in `go.mod`), git 2.34 or newer, and optionally golangci-lint and govulncheck (versions in
  [VERSIONS.md](VERSIONS.md)).
- One command checks everything, the same on every platform:

  ```sh
  go run ./tools/dev verify
  ```

## How changes flow

1. Branch from `main` with a name like `feat/<topic>`, `fix/<topic>`, `docs/<topic>` or `chore/<topic>`. Nothing is
   committed to `main` directly.
2. Write [Conventional Commits](https://www.conventionalcommits.org/) (`feat(cli): add status --json`), one logical
   change per commit.
3. Add tests that fail without your change. Never skip, delete or weaken a test or a threshold to get to green.
4. Update the user documentation, `CHANGELOG.md` and, when commands, messages or configuration keys change, the
   generated reference (`go run ./tools/dev gen`).
5. Open a pull request. It is merged with a merge commit (`--no-ff`), never squashed or rebased, after CI passes and a
   review.

## Rules the checks enforce

- Package boundaries (`test/arch`): lower layers never import higher ones; only `internal/platform` touches the
  operating system; only `internal/cli` writes to the terminal; no `panic` outside a documented invariant.
- Dependencies: standard library first. New modules need a decision record and must be added to the allowlist in
  `tools/dev/main.go` and to `VERSIONS.md`. Allowed licences: MIT, Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, 0BSD,
  MPL-2.0, Unlicense, CC0-1.0.
- Every refusal message has What, Why and Do parts (the message catalog test).
- Everything AgentReady writes into a user's project (skills, agent definitions, adapter files, hook shims,
  templates) is licensed 0BSD ([LICENSE-0BSD](LICENSE-0BSD)), so that users' repositories carry no obligation. A new
  kind of generated file says so in a licence field or a comment, unless a tool would hand that text to the model
  as part of a prompt (commands, agent definitions, rules); LICENSE-0BSD covers those all the same.
