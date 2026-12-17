# Bringing a RepoWill project over

`agentready import repowill` reads the rules of a project set up with RepoWill (`.repowill/policy.toml`) and maps
them to AgentReady's settings in `config.yaml`. Set the project up with `agentready init` first, then:

```sh
agentready import repowill                  # show what would change; writes nothing
agentready import repowill --write          # apply it (a human confirms at the terminal)
agentready import repowill ../old --write   # read the rules from another folder
```

The plan lists each setting it sets (`set`), each one it does not carry over and why (`skip`), and what is left to do
by hand (`next`). `--write` rewrites `config.yaml` in AgentReady's layout and commits it in the vault; an agent cannot
run it. The `.repowill` folder is never changed or deleted: remove it yourself once you are happy.

## What maps to what

| RepoWill | AgentReady |
|---|---|
| `project.name` | `project.name` |
| `identity.name`, `identity.email`, `identity.allowed` | `git.commit.identity.allowed` (as `Name <email>`) |
| `identity.check_committer`, `identity.signing` | `git.commit.identity.committer`, `git.commit.signing` |
| `workflow.main_branch`, `workflow.protected_branches` | `git.protected_branches` |
| `workflow.branch_naming.pattern` or `.types` | `git.branch_pattern` |
| `workflow.commits.convention`, `.types`, `.custom_pattern` | `git.commit.style`, `git.commit.types`, `git.commit.regex` |
| `workflow.commits.subject_max` | `git.commit.header_max` |
| `workflow.commits.required_trailers` with `Signed-off-by` | `git.commit.signoff` |
| `workflow.commits.atomic_max_files`, `.atomic_max_lines` | `git.commit.atomic.max_files`, `.max_lines` |
| `workflow.merge.after_merge` | `git.merge.after_merge` (`keep`, otherwise `archive`) |
| `workflow.tags.pattern` | `git.tags.release` |
| `protection.protected_paths[].pattern` | `guard.protected_paths` |
| `[[gates]]` with `with.run` | `gates` (`id`, `run`, `tags`, `timeout_seconds`, `paths` from `paths.include`) |
| `[[gates]]` of the secrets, workflow, docs and conflicts kinds | `builtin:secrets`, `builtin:workflows`, `builtin:docs`, `builtin:conflicts` |
| a gate's `stages` | `gate_profiles`: pre-commit → task, pre-push → feature, pre-merge and ci → merge, agent-stop → stop |
| `[[waivers]]` on a check | `checks.exceptions` |
| `dependencies.licenses.allowed` | `deps.licences` |
| `dependencies.lookalike.protect`, `.ignore` | `deps.lookalike_protect`, `deps.lookalike_ignore` |
| `dependencies.versions.min_release_age_days` | `deps.min_release_days` (see [dependencies.md](dependencies.md#package-manager-settings)) |
| `docs.required`, `.staleness_days`, `.staleness_key`, `.not_needed_trailer`, `.coupling`, `.changelog` | the `docs.*` settings of the same meaning |
| `agents.enabled` | a `next` line: `agentready adapter install <tool>` for each |
| `agents.mcp.require_pinned` | `guard.require_mcp_pins` |

Not carried over, each listed in the plan with its reason: the guard modes (`[guards]`, AgentReady's guard cannot be
weakened), warn-only settings (AgentReady's checks block), merge strategies other than a merge commit, `[engine]`,
`[remote]`, `[lock]`, profiles named in `extends`, the online dependency checks (AgentReady makes no network calls;
see [dependencies.md](dependencies.md)), waivers of guards, and `.repowill/local.toml`. A RepoWill baseline is not
carried over: once the checks are set, `agentready check accept --reason "…"` records today's findings (see
[checks.md](checks.md#baseline-and-exceptions)).

Importing twice is safe: lists are merged, a gate whose id is already in `config.yaml` is kept, and a second run with
nothing new says so.
