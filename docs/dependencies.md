# Dependency checks

Two things watch the project's dependencies. The pre-commit hook asks for a dependency record when a commit adds or
changes one (see [requests.md](requests.md#dependencies)), and the guard stops an agent from installing a package
whose name imitates a popular one (see [guard.md](guard.md)). `agentready deps check` looks at what is already
locked: every package version the lockfiles pin, direct and indirect.

```sh
agentready deps check       # advisories and look-alike names for every locked version
agentready deps review      # what changed in the lockfiles, and what deserves a look
agentready deps settings    # whether the package managers wait before they install new releases
agentready deps sbom        # a software bill of materials, SPDX or CycloneDX
```

It reads `go.sum`, `package-lock.json`, `npm-shrinkwrap.json`, `yarn.lock` (classic and Berry), `pnpm-lock.yaml`,
`Cargo.lock`, `poetry.lock`, `uv.lock`, `composer.lock`, `Gemfile.lock` and requirements files of exact pins
(`name==version`), anywhere in the project except where `checks.ignore` and `node_modules/` say not to look. The
project's own packages (workspace members, local folders) are left out. It exits 1 when it finds anything.

## What it checks

`deps check` never uses the network. AgentReady makes no network calls at all; its one listener is the local
settings page of `agentready ui`, which answers only this computer.

| Check | Needs | What it reports |
|---|---|---|
| Look-alike names | nothing | a locked npm, PyPI or crates.io package whose name imitates a popular one (`deps.lookalike_ignore` leaves a name alone) |
| Known vulnerabilities | an advisory database | each advisory that covers the exact locked version |
| Malicious packages | an advisory database | a version listed as published to do harm (`MAL-` advisories) |

## Advisory databases

The advisories come from a local copy of the [OSV](https://osv.dev) database that you download yourself and point
`deps.advisories` at. OSV publishes one `all.zip` per ecosystem; `deps check` reads the zip as it is, a folder of OSV
records (`*.json`, at any depth), or a single record:

```sh
curl -fLo osv/npm.zip https://osv-vulnerabilities.storage.googleapis.com/npm/all.zip
curl -fLo osv/go.zip https://osv-vulnerabilities.storage.googleapis.com/Go/all.zip
```

```yaml
deps:
    advisories: [osv/npm.zip, osv/go.zip]
```

Relative paths are relative to the project root. Keep the downloads out of git (add the folder to `.gitignore`) and
refresh them as often as you want the check to be current; a scheduled CI job that downloads them and runs
`agentready deps check` is the usual setup. Ecosystem names in the URL are OSV's: `npm`, `Go`, `crates.io`, `PyPI`,
`Packagist`, `RubyGems`.

A version is affected when the record lists it, when a range of semantic versions covers it (Go, npm and crates.io,
and any `SEMVER` range), or when the range covers every version, as malicious package records do. If a database
cannot be read, or holds a record that is not valid OSV, the check fails (`AR-E0969`): no package is reported clean
against a database that was not read. With no database set, `deps check` checks look-alike names only and says so.

## Reviewing lockfile changes

`agentready deps review` compares the lockfiles at `--base` (by default where the work left its target branch) with
the working tree and lists every package added, removed, upgraded or downgraded. Each version a lockfile pins counts:
a second version of a package nested beside the first (as npm does) is listed and checked on its own. It names what
deserves a look:

| Risk | Fails the review | Meaning |
|---|---|---|
| `changed-hash` | yes | the same version now has another checksum; a registry never changes a published version |
| `unusual-source` | yes | the package comes from a git repository, plain http, a local file or a host that is not a package registry |
| `moved-source` | yes | the same package now comes from another registry |
| `install-scripts` | no | a new or changed version runs install scripts (npm `hasInstallScript`, pnpm `requiresBuild`, when the lockfile records it) |
| `downgrade` | no | an older version than before |

It exits 1 (`AR-E0985`) when a change has a risk that fails the review.

## Package-manager settings

Most malicious releases are found and pulled within days of publishing, and most package managers can wait that long
before they install a new version. `agentready deps settings` checks that each package manager whose lockfile the
project has waits at least `deps.min_release_days` (7 by default), reading the setting beside the lockfile or at the
project root, in the package manager's own unit:

| Package manager | File | Setting | 7 days |
|---|---|---|---|
| npm (11.10 and later) | `.npmrc` | `min-release-age` (days) | `min-release-age=7` |
| pnpm (10.16 and later) | `pnpm-workspace.yaml` | `minimumReleaseAge` (minutes) | `minimumReleaseAge: 10080` |
| Yarn Berry (4.10 and later) | `.yarnrc.yml` | `npmMinimalAgeGate` (a duration) | `npmMinimalAgeGate: "7d"` |
| Bun (1.3 and later) | `bunfig.toml`, `[install]` | `minimumReleaseAge` (seconds) | `minimumReleaseAge = 604800` |
| uv (0.9.17 and later) | `pyproject.toml` `[tool.uv]`, or `uv.toml` | `exclude-newer` (a duration) | `exclude-newer = "7 days"` |
| Cargo | `.cargo/config.toml`, `[registry]` | `global-min-publish-age` (a duration) | `global-min-publish-age = "7 days"` |

Each missing or short setting is listed with the line to add, and the command exits 1 (`AR-E0986`). Yarn classic, Go,
Composer, Bundler and Poetry are left out. `deps.min_release_days: 0` checks nothing.

## Software bill of materials

`agentready deps sbom` writes every locked package version as an SPDX 2.3 JSON document (`--format cyclonedx` for
CycloneDX 1.6) on standard output, with each package's purl and, where the lockfile records one, its checksum. The
same lockfiles give the same document apart from its creation time:

```sh
agentready deps sbom > sbom.spdx.json
agentready deps sbom --format cyclonedx > sbom.cdx.json
```

## When an advisory does not apply

A VEX statement in `deps.vex` says that an advisory does not affect the project, and why:

```yaml
deps:
    vex:
        - {id: CVE-2026-1234, package: lodash, status: not_affected, reason: "the vulnerable function is never called"}
        - {id: GHSA-xxxx-yyyy-zzzz, status: fixed, reason: "patched in our fork"}
```

`id` matches the advisory's id or any of its aliases; `package` (optional) limits the statement to one package
(`name`, `ecosystem/name` or `name@version`). A silenced advisory is still listed, with the statement's reason.

Both settings are part of the approved policy: dropping an advisory database and adding a VEX statement are
weakenings that need a human's approval (see [requests.md](requests.md)).

## Settings

| Key | Default | Meaning |
|---|---|---|
| `deps.advisories` | none | Local OSV copies to match the locked packages against |
| `deps.min_release_days` | `7` | How long `deps settings` expects each package manager to wait before installing a new release |
| `deps.vex` | none | Statements that an advisory does not affect the project |
