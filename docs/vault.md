# The vault: history, backups, repairs and removal

The vault (`.agentready/`) is its own git repository. Every changing command commits it with a message that names
the command, so the vault repository is a complete history of the project's records. This page covers what you can
do with that history, how to back the vault up and move it, how `doctor --fix` repairs it, and how to remove
AgentReady from a project.

## History and tagged states

```sh
agentready vault log            # the latest 20 vault commits, with their tags
agentready vault log --limit 0  # all of them
agentready vault log --tags     # only the tagged states
```

Each plan revision gets an annotated tag `plan/<plan>/r<NNNN>` whose message is the reason given to
`plan propose`; a phase closure gets one too (`phase close`). Tags are the states you compare:

```sh
agentready report progress --since plan/AR-PLAN-0001/r0001
agentready report progress --since plan/AR-PLAN-0001/r0001 --to plan/AR-PLAN-0001/r0002 --json
```

The report lists the plans, phases, features and tasks whose status moved, the acceptance criteria verified since,
and the items created, with the number of worklog events in between. `--since` and `--to` also take a vault commit.

## Backup and transfer

```sh
agentready vault export ../backups/project-vault.bundle
```

writes the whole vault repository (every commit, the worklog, the records and the tags) to one git bundle. It
waits for a running command, so the bundle is always a complete state; it never overwrites a file and never writes
into the vault itself. Keep the bundle wherever you keep backups.

`agentready vault import <file>` is for the human (human channel: a terminal and the typed code):

- **In a project without a vault**, for example a fresh clone of the product repository on another machine, it
  restores the vault exactly as exported, adds the exclude entry and recreates the empty directories. The hooks
  are not part of the vault: run `agentready doctor` and `agentready hooks install` afterwards.
- **In a project with a vault**, it takes the bundle only when the bundle continues this vault's history, by
  fast-forward. A bundle that equals the vault or is older than it changes nothing.
- **A bundle that has diverged is refused, and nothing changes** (exit 7): `AR-E0113` when both sides allocated the
  same identifiers after they parted, `AR-E0112` otherwise. Two worklogs cannot be merged without breaking the hash
  chain, so AgentReady never joins them silently; keep the vault you have, or import into a fresh clone.

An import records no event, so the vault ends up identical to the bundle.

## doctor --fix

`agentready doctor` checks the environment and the vault; `--fix` repairs what is safe to repair and never deletes
anything:

| Problem | Repair |
|---|---|
| An interrupted last worklog line | removed and recorded (`log.repaired`) |
| A vault directory is missing | recreated |
| `state/state.json` is missing or behind the worklog | rebuilt from the worklog |
| `state/state.json` differs from a rebuild (it was edited by hand) | rebuilt from the worklog |
| The exclude entry for the vault is missing | written again |
| A hook shim is missing or changed | rewritten with the engine's current path |

Each repaired check is marked `(fixed)`, and the repairs are committed to the vault repository. What `--fix` cannot
repair (a broken hash chain, vault files tracked by the product, a lock held by a running command) is reported with
what to do. While the hash chain is broken the snapshot is neither compared with a rebuild nor rebuilt: a rebuild
would take in whatever was changed in the worklog, so the snapshot is kept until the worklog is restored.

`doctor` exits 0 when every check passes or only warns, and 1 when a check fails (`AR-E0601`), so a script can
use it as a gate; git older than 2.34 is a failure. Among the warnings: a vault directory that is missing, a snapshot
that differs from a rebuild, and another `agentready` that comes first on the search path (the hooks would then run a different
version than the one you are typing).

## Upgrading the vault format

The vault records its format in `VERSION`. A newer engine that changes the format reads an older vault only after
`agentready migrate`, which first commits the vault and tags that state `backup/format-<n>-<time>`, then applies
each step in order and commits it on its own. A step that fails stops the migration with `AR-E0121` and leaves the
earlier steps committed; `git -C .agentready checkout <backup tag> -- .` restores the vault as it was. A vault
written by a newer engine is refused (`AR-E0103`) rather than guessed at. Format 1 is the first format, so today
`migrate` only reports that the vault is current.

## Removing AgentReady

```sh
agentready uninstall
```

is for the human. It is refused while a session is live, a task lease is held or a worktree that AgentReady
created exists. It then:

- removes the hook shims; a hook that was there before AgentReady gets its name back, and one that
  `hooks install --replace` retired comes back from `state/backups/hooks/`;
- removes the adapter files recorded in `kit/adapters.json` and restores what they replaced; a file you changed
  after the adapter wrote it is copied to `state/backups/adapters/` before it is removed;
- removes the exclude entries AgentReady wrote, except the vault's own.

The vault and the user-level key stay. A later `agentready init` continues with the same vault and installs the
hooks again.

```sh
agentready uninstall --purge
```

also takes the vault out of the project after a second confirmation in which you type the vault's path. The vault
is moved beside the project to `<project folder>.agentready-<UTC timestamp>`, never deleted, and its exclude entry
is removed. Without the second confirmation nothing changes. To use the vault again, move it back to
`.agentready/` and run `agentready init`.

When only `config.yaml` was lost, `agentready init` brings the version back that AgentReady saved last, and says so. When
`.agentready/.git` was lost or damaged, commands that change something stop until `agentready init` has started a new one or
put the old one right; nothing is ever recorded in the project's repository instead.

When the `.agentready` folder was deleted by hand, or a file in it is broken so that AgentReady cannot open it, the hooks
refuse every commit; `agentready uninstall` in that project then takes the hooks out, and names the agent tools' files
that still call AgentReady.

Lines that you added to one of AgentReady's hooks are kept beside it, in a file whose name ends in `.agentready-edited`.

To remove AgentReady from the whole computer, with the program and the `PATH` change, use `agentready uninstall
--global`: see [install.md](install.md#remove).

## Speed on large vaults

Commands that read the plan do not parse every item file each time. The parsed items are kept in
`state/cache/items.gob`, which git ignores, keyed by the engine's build and by a fingerprint of the path, size,
modification time and mode of every file under `specs/` and `plans/`. Any change to a file changes the
fingerprint, and the cache is then rebuilt from the files. A cache is only written when the newest file is more than
two seconds old, so that a file changed again within the same clock tick cannot be missed. Deleting the cache is
always safe. `status` reads the snapshot and only the tail of the worklog, so a long history does not slow it down.

On a vault of 10,000 items and 100,000 events, `status` and `next` take about 0.3 s and 0.2 s on a developer
machine (the budget is 0.5 s each), and `agentready version` starts in about 5 ms (the budget is 30 ms, 60 ms on
Windows). `go run ./tools/dev bench` measures these on a release build.

## Choices made

- Every changing command now commits the vault, also when it did not name a commit message itself; the command's
  name is the message. This keeps exports and progress reports exact.
- Duplicate identifiers are found from the identifier counters: identifiers that both sides allocated after their
  common state are duplicates.
- The adapter manifest format (`kit/adapters.json`: per tool, the version and every written file with its hash
  and backup) is fixed here so that `uninstall` can undo what the adapters will write.
- `doctor` failures exit 1 (blocked) rather than 4 (environment): a failed check is something to fix before work
  goes on, and scripts already treat 1 as "not yet".
- `migrate` tags a backup before the first step instead of copying the vault: the vault is a git repository, so the
  tag keeps every file and costs nothing.
- The items cache is keyed by file metadata rather than content hashes: hashing 10,000 files on every command would
  cost more than parsing them. Size and nanosecond modification times change with every save, and the two-second
  window covers file systems with coarse timestamps.
