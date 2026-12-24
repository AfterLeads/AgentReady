# Repository checks

AgentReady has five built-in checks that look at the files of the repository itself rather than run a command. Each
one is a gate: name it in a gate's `run`, put the gate in a gate profile, and `agentready verify` runs it like any
other gate, with the same evidence, logs and results (see [verification.md](verification.md)). The checks read files
and change nothing; they make no network call.

```yaml
gates:
  - {id: files, run: "builtin:files", tags: [hygiene]}
  - {id: conflicts, run: "builtin:conflicts", tags: [hygiene]}
  - {id: portability, run: "builtin:portability", tags: [hygiene]}
  - {id: text, run: "builtin:text", tags: [hygiene]}
  - {id: actions, run: "builtin:workflows", tags: [security]}
gate_profiles:
  task: [unit, files, conflicts]
  merge: [unit, files, conflicts, portability, text]
```

A check looks at every file git lists in the working tree, tracked or not, except those that `.gitignore` excludes
and those that `checks.ignore` names. With `isolated: true` the gate looks at a clean checkout of the head commit
instead. A gate passes when its check finds nothing; otherwise it fails and its log lists each finding as
`file:line: rule: message`, with the first one in the summary.

| Gate | Rule | Finds |
|---|---|---|
| `builtin:files` | `forbidden` | A file whose path or name matches `checks.files.forbidden`, such as `.env` or a private key |
| | `large` | A file larger than `checks.files.max_kb` |
| `builtin:conflicts` | `conflict-marker` | A merge conflict left in a file: a line starting `<<<<<<<` up to its `>>>>>>>`, or a start with no end |
| `builtin:portability` | `case-clash` | Two paths that differ only in case; on Windows and macOS one replaces the other |
| | `long-path` | A path longer than 200 characters, which Windows may fail to check out |
| | `reserved-name` | A file or folder named as a Windows device, such as `con`, `aux`, `nul`, `com1` or `lpt1`, with any extension |
| | `trailing-dot-space` | A name that ends in a dot or a space, which Windows drops |
| | `invalid-character` | A name with `< > : " \| ? * \` or a control character |
| `builtin:text` | `line-endings` | A file with both CRLF and LF line endings |
| | `bom` | A file that starts with a UTF-8 byte-order mark |
| | `trailing-space` | Spaces or tabs at the end of a line (the first such line is reported). Markdown is left alone, where two spaces are a line break |
| | `final-newline` | A last line with no newline |
| | `mixed-indent` | Some lines indented with tabs and others with spaces. Go, Markdown and makefiles are left alone, where tabs have a meaning of their own |
| `builtin:workflows` | `permissions` | A job of a GitHub Actions workflow with no `permissions`, in the job or the workflow, so it gets the repository's default token rights |
| | `write-all` | `permissions: write-all` on a workflow or a job |
| | `unpinned-action` | An action or reusable workflow not pinned to a full commit hash (with `checks.workflows.pin_actions`); local actions and digest-pinned Docker images are fine |
| | `script-injection` | A `run` script, or an `actions/github-script` script, that expands a value an outsider chooses, such as `${{ github.event.issue.title }}`, `${{ github.event['comment']['body'] }}`, the whole `${{ toJSON(github.event) }}` or `${{ github.head_ref }}`. Numbers, ids and hashes are safe; pass the rest through `env:` |
| | `untrusted-checkout` | A `pull_request_target` or `workflow_run` workflow that checks out or fetches the pull request's code, which then runs with the workflow's secrets |
| | `persist-credentials` | `actions/checkout` without `persist-credentials: false`, which leaves the token in `.git/config` for every later step |
| | `unreadable` | A workflow file that is not valid YAML |

`builtin:workflows` reads `.yml` and `.yaml` files in `.github/workflows/`. `builtin:text` and `builtin:conflicts` skip binary files (a NUL byte in the first 8000 bytes, as git decides) and files
larger than 8 MB.

## Documentation checks

`run: "builtin:docs"` checks the documentation of the work in hand. The work is the current branch since it left its
target (a feature's target, or the default branch), with the changes not yet committed. On the target itself only
the required files and review dates are checked.

| Rule | Finds |
|---|---|
| `required` | A file of `docs.required` that is missing or has less than 50 characters of content |
| `coupling` | Work that changes a file matching an entry's `when` and no file matching its `need`. A commit trailer `Docs-Not-Needed: <reason of 10 or more characters>` (the name is `docs.not_needed_trailer`) in any commit of the work excuses it |
| `changelog` | Work with a commit of a type `docs.changelog.types` names (`breaking` for `type!:` or a `BREAKING CHANGE:` footer) that does not change `docs.changelog.file` |
| `stale` | A Markdown file of `docs.globs` whose front-matter key `docs.stale_key` holds a date more than `docs.stale_days` days ago |

```yaml
docs:
  globs: ["docs/**", README.md, CHANGELOG.md]
  required: [README.md, SECURITY.md]
  coupling:
    - {when: ["internal/api/**"], need: ["docs/api.md"]}
    - {when: ["cmd/**"], need: ["docs/reference/**", README.md]}
  not_needed_trailer: Docs-Not-Needed
  changelog: {file: CHANGELOG.md, types: [feat, fix, breaking]}
  stale_days: 180
  stale_key: last_reviewed
```

Once a gate in a profile runs `builtin:docs`, removing a required file, a coupling or a changelog type, raising
`stale_days` or setting it to `0` is a weakening.

## Running the checks yourself

`agentready check` runs every check over the working tree and prints what it finds; it is what an agent or a person
runs before asking for a gate. Name checks to run only those, and pass `--staged` to judge exactly what the next commit
holds (the index, checked out to a temporary folder) instead of the working tree. The documentation check runs by
default only when a gate runs `builtin:docs`, because it judges a branch against its target.

```sh
agentready check
agentready check secrets workflows --staged
agentready check --format sarif > checks.sarif
```

`check` exits 1 when any finding is new, and changes nothing. `--format` writes the report as `text` (the default),
`json`, `sarif` (SARIF 2.1.0, for code scanning: new findings are errors, findings in the baseline are notes marked
`unchanged`), `junit` (one test case per finding, for CI test reports) or `markdown` (for a pull request comment).

To run checks on every commit, name them in `checks.pre_commit`: the pre-commit hook then runs them over the staged
files and refuses a commit with a new finding (`AR-E0968`).

## The OpenSSF Baseline report

`agentready report baseline` checks the repository against Level 1 of the OpenSSF Open Source Project Security
Baseline (OSPS Baseline, version 2025-10-10). Each control is `met`, `not met`, or `manual` when only a person or the
hosting service can tell, such as two-factor sign-in or a public repository. It reads the committed files (README,
CONTRIBUTING, SECURITY, LICENSE, dependency manifests, compiled or binary files), the `workflows` and `secrets` checks
(findings covered by an exception or the accepted baseline do not count) and the local branch rules. It changes
nothing and sends nothing anywhere; `--json` gives the controls with the files behind each result.

## Baseline and exceptions

A repository that adopts the checks usually has findings already. Two things keep them from blocking new work while
they wait to be fixed:

- **The baseline.** `agentready check accept --reason "…"` records every current finding as accepted, by check, rule,
  file and count. From then on `check` and the check gates fail only on findings beyond those. The baseline is
  replaced as a whole each time, so a finding that was fixed leaves it and is new again if it comes back. Accepting
  findings is a human decision: it runs only in the human channel and is recorded as `checks.accepted`.
- **Exceptions.** An entry of `checks.exceptions` excuses one check's findings, or one rule's, in the files its globs
  match, until the end of the day `until` names. It needs a reason. Once the date passes the exception excuses
  nothing, and `check` names it so that it is renewed or removed.

```yaml
checks:
    exceptions:
        - {check: "builtin:files", rule: large, paths: ["assets/video/**"], until: "2027-03-31", reason: "moving to LFS"}
```

A gate's summary counts what the baseline and the exceptions covered, so nothing is hidden. Adding an exception is a
weakening of the approved policy once a gate runs that check.

## Settings

| Key | Default | Meaning |
|---|---|---|
| `checks.files.max_kb` | `1024` | The largest file `builtin:files` accepts, in KB. `0` turns the size check off |
| `checks.files.forbidden` | `.env`, `.env.local`, `.env.*.local`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `id_rsa`, `id_ecdsa`, `id_ed25519`, `*.kdbx`, `*.keystore`, `*.jks` | Globs matched against both the path and the file name |
| `checks.text.rules` | all five | The rules `builtin:text` applies |
| `checks.workflows.pin_actions` | `true` | `builtin:workflows` asks for every action and reusable workflow pinned to a full commit hash |
| `checks.exceptions` | none | Findings excused until a date: `{check, rule, paths, until: YYYY-MM-DD, reason}` |
| `checks.pre_commit` | none | The checks the pre-commit hook runs over the staged files, e.g. `[secrets, conflicts]` |
| `checks.ignore` | `vendor/**`, `node_modules/**`, `**/testdata/**`, `**/*.min.js`, `**/*.min.css` | Globs every check skips |

Globs use `*` within a name, `**` for any number of folders and a trailing `/` for everything below a folder.

Once a gate in a gate profile runs one of these checks, its settings are part of the approved policy (see
[requests.md](requests.md)): raising `max_kb` or setting it to `0`, taking an entry out of `forbidden` or `rules`, or
adding one to `ignore` or `exceptions`, taking one out of `pre_commit`, or turning `pin_actions` off is a weakening that needs a human's approval.
