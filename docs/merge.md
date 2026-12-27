# Merging

A feature reaches its target branch (`main` unless the feature names another) only through `agentready merge`. The
command checks every prerequisite again, builds the merge in the target's worktree, verifies the merged tree, and
records a merge commit with two parents. It never rebases, squashes or fast-forwards, and it never forces a push.

```sh
agentready feature status AR-FEAT-0001   # F1 to F7: what still stands between the feature and a merge
agentready merge AR-FEAT-0001            # merge it with a merge commit, verify, record, push when configured
agentready feature update AR-FEAT-0001   # bring the new commits of the target into the feature branch
agentready push                          # push the current branch to git.remote, never with force
```

## Prerequisites

`agentready feature status` lists every prerequisite with what to run when one fails. `merge` refuses while any of
F1 to F5 or F7 fails.

| | Holds when | When it fails |
|---|---|---|
| F1 | every task of the feature is done or attributed | finish or block the tasks |
| F2 | the feature's gate profile passed at the branch head | `agentready verify --feature` |
| F3 | a passing review covers the branch head | `agentready review request` |
| F4 | an approval covers the branch head and is still valid; not required towards a phase integration branch | the approval card, in your own terminal (exit 5) |
| F5 | no blocker finding or open escalation is left | resolve them |
| F6 | a trial merge into the target has no conflict | `agentready feature update` |
| F7 | a high-risk or migration feature has a rollback note | `agentready evidence add --task <t> --note "rollback: …"` |

F6 is shown so you see a conflict early; `merge` itself checks for conflicts again when it builds the merge.

## What `merge` does

1. Takes the merge lock, so two merges never run at once; a second merge waits up to ten minutes.
2. Fetches the target from `git.remote` and fast-forwards it when the remote is ahead and is the one you trusted
   ([hooks.md](hooks.md#a-protected-branch-follows-its-remote)). When the two have diverged it stops (`AR-E0808`):
   settle the target by hand first.
3. Runs `git merge --no-ff --no-commit` in the worktree where the target is checked out, or switches to the
   target when none is. On a conflict it aborts cleanly (`AR-E0972`) and leaves everything as it was.
4. Runs the `merge` gate profile on the merged tree. When that profile is empty, it runs the feature's profile and
   says so. A failure aborts the merge (`AR-E0973`).
5. Records the merge commit with a one-time token for the target branch, so the hooks let exactly this update
   through. The message names identifiers only (titles only with `privacy.public_titles`) and carries the
   trailers `AgentReady-Feature`, `AgentReady-Review`, `AgentReady-Approval`, `Reviewed-by`, `Approved-by` and
   `AgentReady-Evidence`. The last is the hash of the evidence manifest kept with the merge run
   (`state/runs/<run>/evidence.json`): the run record and the review record, each with the SHA-256 of its file, and
   the canonical hash of what the approval approved and its decision (consuming the approval changes only the rest).
   The same manifest and hash go into a note on the merge commit under `refs/notes/agentready-evidence`
   (see [Evidence notes](#evidence-notes)).
6. Records `merge.completed`, marks the feature integrated and its tasks merged, and consumes the approval: a
   second merge needs a new approval.
7. Pushes the target when `git.push` is `auto` and the remote exists.

When the tree differs from the verified one, or the merged tree's checks fail afterwards, the merge stays (it is
history), the command exits 1 and an escalation of kind `red_target` asks a human how to repair the target.

## Evidence notes

Each merge commit gets a git note under `refs/notes/agentready-evidence`: the evidence manifest, its hash (the same
as the `AgentReady-Evidence` trailer) and, with `evidence.sign` on, an Ed25519 signature of that hash. The note
travels with the history when you push it:

```sh
git push origin refs/notes/agentready-evidence
git fetch origin refs/notes/agentready-evidence:refs/notes/agentready-evidence
```

To sign, a person makes the key once in their own terminal, then turns the setting on (a policy change):

```sh
agentready evidence key --public .agentready-evidence.pub
```

The private key stays in your user folder (`AGENTREADY_HOME`), outside every repository; commit the public file so
anyone can check. While `evidence.sign` is on, a merge whose key is missing or unreadable stops before its commit
(`AR-E0992`); it never goes ahead unsigned. A note that cannot be written is a warning: the commit and its trailer
stand.

`agentready evidence verify [<rev>]` checks the merge commits reachable from `<rev>` (default `HEAD`): every commit
with the trailer needs its note, the note's hash must equal the trailer and its manifest, and the manifest's head must
be a parent of the commit. With `--key <file>` every note must also be signed by that key. It reads git only, so it
runs in CI or in any clone without the vault, and exits 1 (`AR-E0993`) listing each commit that fails.

## Settings

| Key | Values | Default |
|---|---|---|
| `git.merge.mode` | `local` (this command merges) or `pr` (merge on the forge; `merge` refuses with `AR-E0975`) | `local` |
| `git.merge.after_merge` | `keep` the branch, or `archive` it: tag `archive/<branch>` at its tip and file a `delete-branch` request, so the branch goes only after a human approves | `keep` |
| `git.push` | `auto` (push after `task done` and after a merge), `manual` (`agentready push`) or `never` | `auto` |
| `git.remote` | the remote to fetch from and push to | `origin` |
| `evidence.sign` | sign each merge's evidence note with the key `agentready evidence key` made | `false` |
| `gate_profiles.merge` | the gates that must pass on the merged tree | empty: the feature's profile |

## Pull-request mode

With `git.merge.mode: pr` a feature reaches its target through a pull request on GitHub, and the human's merge there
is the approval. AgentReady drives the GitHub CLI (`gh`, signed in with `gh auth login`; `AGENTREADY_GH` names
another binary). Whoever may merge on GitHub then decides, so switching from `local` to `pr` once a policy is approved
weakens it and needs an approved `request policy` ([requests.md](requests.md#the-approved-policy)); protect the branch
on GitHub (below) so that the agent's own account cannot merge.

```sh
agentready pr create AR-FEAT-0001   # push the branch and open or update its pull request
agentready pr sync                  # record the pull requests a human merged since the last sync
agentready pr sync AR-FEAT-0001     # the same for one feature
```

`pr create` needs F1 to F3 and F5 to F7 to hold, as `merge` would; F4 is the human's merge itself. It pushes the
branch, then opens the pull request, or updates the title and body of the feature's open one when the head moved.
At the same head it changes nothing. The title is `feat: AR-FEAT-0001`, and the body lists identifiers only:
branch, plan and phase, requirements, acceptance criteria, tasks, the PASS review and the feature verification at
the head, and the number of human-test steps. Titles appear only with `privacy.public_titles`.

`pr sync` reads each open pull request with `gh pr view`. A merged one is recorded (`pr.merged`, channel
`github-pr`) only when all of these hold:

- the merged head is the head the review covered and `pr create` pushed;
- it was merged into the feature's target;
- the merge is a merge commit whose second parent is that head (GitHub's **Create a merge commit**), and the trusted
  remote itself has that commit on the target. A local `origin/main` or a changed address does not count: after a change
  of address a person runs `agentready remote trust` first (`AR-E1020`).

What `gh` reports is checked against the remote in this way, except who merged and when, which the record repeats as
`gh` gave it.

The feature is then integrated, its tasks approved, and the local target fast-forwarded to the merge when its
worktree is clean. Anything else, such as a squash or rebase merge or a head pushed after the review, records an
integrity violation, opens an escalation and stops further work (`AR-E0857`) until a human resolves it. A closed
pull request is recorded as `pr.closed`; open a new one with `pr create`.

## Protecting the branch on GitHub

The hooks guard the local repository. `agentready remote protect` shows the branch protection that guards the same
rules on GitHub, and with `--apply` files a request (kind `remote-protect`) that runs only after you approve it:

```sh
agentready remote protect                      # print the settings, why each is set, and the plan limits
agentready remote protect --apply --reason "…" # file the request, approve it, then run it with agentready request run
```

| Setting | Value | Why |
|---|---|---|
| `allow_force_pushes` | `false` | history on the protected branch is never rewritten |
| `allow_deletions` | `false` | the branch cannot be deleted by mistake |
| `enforce_admins` | `true` | the rules hold for administrators too |
| `required_linear_history` | `false` | merge commits must stay allowed: every merge is `--no-ff` |
| `required_pull_request_reviews` | 0 approvals, dismiss stale reviews (pr mode only) | changes arrive through pull requests |
| `required_status_checks` | not set | the check names are your CI's; add them on GitHub |

GitHub applies branch protection to a private repository only on a paid plan (Pro, Team or Enterprise); on GitHub
Free it works on public repositories. Changing it needs admin rights on the repository. Either refusal is explained
with `AR-E0859`. A remote that is not on GitHub is refused with `AR-E0858`.

### Rulesets

`--rulesets` uses a repository ruleset instead of classic branch protection. The ruleset is named
`agentready <branch>`, covers `refs/heads/<branch>`, has no bypass actors, and holds the rules `deletion` and
`non_fast_forward`; in pr mode it adds `pull_request` with merge commits as the only allowed merge method. Applying
again updates the same ruleset in place, so it also repairs drift.

```sh
agentready remote protect --rulesets --apply --reason "…"
```

### Checking for drift

`agentready remote check` reads, with `gh`, every ruleset and the classic protection that apply to the branch and
compares them with the merge mode: force pushes and deletions refused, merge commits allowed (no linear-history rule),
and a pull request required in pr mode only. It changes nothing and exits 1 (`AR-E0995`) when GitHub has drifted.

### Checking evidence in CI

`agentready ci init` writes `.github/workflows/agentready.yml`. On each push to the default branch and each pull
request it fetches `refs/notes/agentready-evidence` and runs `agentready evidence verify`, with `--key` when
`.agentready-evidence.pub` is committed. The token is read-only (`contents: read`), the checkout action is pinned to
a full commit hash with `persist-credentials: false`, and AgentReady is installed from its release after the
checksum is checked, so the workflow passes the `workflows` check. An existing file is kept (`AR-E0996`) unless you
pass `--force`; `--dry-run` prints the workflow.

## Rolling back a merged feature

A merge is never undone by rewriting history. `agentready rollback plan` prints the procedure and files a request:

```sh
agentready rollback plan AR-FEAT-0007 --reason "the export corrupts large files"
# after the human approves the request, on a feature branch started from the target:
agentready request run AR-RQ-0012     # stages the revert of the merge commit without committing it
git commit -m "revert: AR-FEAT-0007" -m "Refs: AR-TASK-0031"
```

The plan names the merge commit, the files the revert changes and any later commits on the target that touch the
same files. `request run` stages the revert only on a branch that is not protected and contains the merge commit
(`AR-E0861`) and whose tree is clean; when the revert conflicts it stages nothing and says which files conflict
(`AR-E0862`). The committed revert then takes the normal flow: verify, review, approval and a `--no-ff` merge.

## Keeping a feature current

`agentready feature update` merges the target into the feature branch with a merge commit; it never rebases. The
feature's review and approval then no longer cover the head, so request a new review and approval. On a conflict
the merge is left in progress for you to resolve and commit (`AR-E0976`).

A clean update can be taken back with `agentready undo` while the branch has not moved since: the branch goes back
to where the update found it. The review and approval it made stale stay stale.

## Previewing a merge

`agentready merge <feature> --preview` changes nothing. It lists the commits and files the merge would bring in, the
files that conflict with the target, the gates the merge profile would run, every prerequisite that still blocks it
and the merge message as far as it is known now. It exits 0 when the merge could run now and 1 otherwise
(`AR-E0989`).

## Features that change the same files

`agentready overlap` lists the features in flight whose branches change some of the same files. Shared files may
still merge cleanly, so this is a note on whom to talk to before the second merge; `feature status` shows the same
list under "Also changed by", after the conflicts its trial merges found.

## Choices made here

- The merge profile falls back to the feature's profile when it is empty, so a new project is verified at merge
  without extra set-up.
- A red target after a merge opens an escalation rather than reverting by itself: reverting is a human decision.
- `branch.pushed` records every push AgentReady makes, so the log shows what left the machine.
- In pull-request mode the human's merge on GitHub is the approval channel `github-pr`; it needs no sealed approval
  record, because the merge commit on the forge is the decision and `pr sync` checks it against the reviewed head.
- A squash or rebase merge of a pull request is a violation, not a warning: it loses the reviewed commits.
- `pr sync` runs when you ask for it; AgentReady does not poll GitHub.
- The GitHub calls go through the `gh` CLI, so the token stays where `gh auth` keeps it and AgentReady stores none.
- `remote protect` leaves required status checks out, because only your CI knows their names.
- `after_merge: archive` tags the branch at once but only files the deletion: the never-delete rule holds for branches
  AgentReady made too.
- A rollback is a new feature branch, not a revert straight on the target, so it is verified, reviewed and approved
  like any change.
- Worktrees made for a feature are not removed by the merge itself, because the merge may run inside one; remove it
  afterwards with `agentready worktree retire <feature>` (see [execution.md](execution.md#worktrees-and-parallel-work)).
