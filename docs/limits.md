# Limits: what AgentReady can and cannot prevent

AgentReady combines guidance, interception, git hooks, gates inside its own commands, and detection. It is honest
about where each layer ends.

| Bypass | Prevented? | What happens instead |
|---|---|---|
| An agent edits files directly instead of using commands | Partly: the guard denies protected paths where the tool supports hooks | The vault history and the consistency check (`agentready resume --check`) show unexplained changes |
| `git commit --no-verify` on a protected branch | Yes: the `reference-transaction` hook still runs and refuses the update | — |
| A person runs git with hooks disabled (`git -c core.hooksPath=/dev/null …`) | No: anyone with a shell can do this | `pre-push` refuses commits on a protected branch that are not accounted for; the consistency check opens an escalation |
| An agent marks a task done without evidence | Yes: only `task done` changes the status, and it runs the gates itself | — |
| An agent approves its own work | Yes: approvals need an interactive terminal without an agent marker and a typed code; decisions are sealed with a key outside the repository (see [approval.md](approval.md)) | A forged or edited decision fails its seal and is reported |
| An agent weakens `config.yaml` (removes a gate, raises a limit) | Yes: every changing command refuses until a human approves a `policy` request (see [requests.md](requests.md)) | Editing the record of the approved policy fails its hash and is reported by `doctor` |
| An agent deletes a branch or tag through `agentready` without approval | Yes: deletions go through requests the human approves, carried out once | Deleted branches are kept as `archive/<branch>` tags |
| An agent deletes a tracked file with `rm` or `git rm` and commits | Yes: `pre-commit` refuses a deletion that no approved `request delete-file` covers (see [hooks.md](hooks.md)) | — |
| An agent deletes a protected branch or a tag with `git branch -D`, `git tag -d` or `git update-ref -d` | Yes: `reference-transaction` refuses it | — |
| An agent deletes an unprotected feature branch with `git branch -D` | Yes where the tool has hooks: the guard denies it and names `agentready request delete-branch` (see [guard.md](guard.md)) | The tip stays in the reflog |
| An agent commits a credential | Partly: `pre-commit` refuses known token formats and high-entropy strings in the added lines; memory writes and vault commits are scanned the same way, and `secrets scan` checks the vault or the project on demand | An allowlisted value is visible in the vault's `kit/overrides/secrets-allow.yaml` |
| An agent merges a feature into `main` with plain git | Yes: `reference-transaction` refuses an update of a protected branch without the one-time token that `agentready merge` holds | — |
| An agent force-pushes over the remote target | Partly: AgentReady never forces a push, and `pre-push` refuses a force push unless the hooks are bypassed | Branch protection on the forge |
| Someone edits the event log | No | `agentready log verify` detects edited, deleted and reordered events through the hash chain |
| An agent reaches the network | Partly: the guard tags network commands (`curl`, `ssh`, `gh api`, package downloads, web fetches) and asks or allows by `guard.network` | A build script, a test or another allowed program can still open connections; only the tool's sandbox or a container stops that (`agentready adapter sandbox`) |
| An agent adds or upgrades a dependency | Yes: `pre-commit` refuses a manifest or lockfile change that `deps.preapproved` or an approved `request dependency` does not cover | AgentReady reads the common manifests; for the others it accepts only an approved exact content, and it does not check the licences of indirect dependencies |
| An agent writes outside its task's scope | With `scope.enforcement: block`, yes: the guard denies the write where the tool has hooks and `pre-commit` refuses the commit by the same rule; widening it takes an approved `scope` request | With `warn`, a warning; `task done` refuses a path outside the scope in D4 either way |
| An agent overspends tokens | No: AgentReady cannot see tokens; it records the usage a tool reports | Attempts, time, commands and change size are budgets; in block mode they block the task |
| The AgentReady binary is moved or replaced | — | Hooks call the engine by absolute path and block when it is missing; `agentready hooks repair` fixes the path |

## Emergency override for a human

If AgentReady itself blocks all work because of a bug, a human may run one git command without hooks:

```sh
git -c core.hooksPath=/dev/null <command>
```

The consistency check reports afterwards what that command changed, by design. Please report the bug.
